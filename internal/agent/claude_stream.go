package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"cove/internal/process"
)

type claudeControlRequest struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Request   struct {
		Subtype               string          `json:"subtype"`
		ToolName              string          `json:"tool_name"`
		ToolUseID             string          `json:"tool_use_id"`
		Input                 json.RawMessage `json:"input"`
		PermissionSuggestions json.RawMessage `json:"permission_suggestions"`
		BlockedPath           string          `json:"blocked_path"`
		DecisionReason        string          `json:"decision_reason"`
	} `json:"request"`
}

type claudePendingApproval struct {
	requestID   string
	rawInput    json.RawMessage
	suggestions json.RawMessage
	ch          chan ApprovalDecision
}

type claudePendingQuestion struct {
	requestID string
	rawInput  json.RawMessage
	questions []QuestionItem
	ch        chan string
}

// startClaudeStream runs Claude Code over bidirectional `--input-format stream-json`
// + `--output-format stream-json` + `--permission-prompts host`. This enables:
//   - native multimodal base64 image blocks in user turns
//   - interactive ApprovalCard prompts for `can_use_tool` control requests
//   - live interactive AskUserQuestion replies within the same turn
//   - in-flight steering messages and graceful interrupt requests
func startClaudeStream(ctx context.Context, binPath string, req RunRequest, onEvent func(Event)) (*RunHandle, error) {
	return startClaudeStreamWithArgs(ctx, binPath, buildClaudeStreamArgs(req), req, onEvent)
}

func startClaudeStreamWithArgs(
	ctx context.Context,
	binPath string,
	args []string,
	req RunRequest,
	onEvent func(Event),
) (*RunHandle, error) {
	runCtx, cancelCtx := context.WithCancel(ctx)
	cmd := exec.Command(binPath, args...)
	if req.WorktreePath != "" {
		st, err := os.Stat(req.WorktreePath)
		if err != nil || !st.IsDir() {
			cancelCtx()
			return nil, fmt.Errorf("worktree directory does not exist: %s", req.WorktreePath)
		}
		cmd.Dir = req.WorktreePath
	}
	env := os.Environ()
	if req.HookURL != "" {
		env = append(env, "COVE_HOOK_URL="+req.HookURL)
	}
	if req.ThreadID != "" {
		env = append(env, "COVE_THREAD_ID="+req.ThreadID)
	}
	cmd.Env = env
	configureProcGroup(cmd)
	process.HideConsoleWindow(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancelCtx()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancelCtx()
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancelCtx()
		return nil, err
	}

	if err := cmd.Start(); err != nil {
		cancelCtx()
		return nil, err
	}

	var (
		stdinMu          sync.Mutex
		stdinClosed      bool
		permMu           sync.Mutex
		permSeq          int
		pendingPerms     = map[string]*claudePendingApproval{}
		questionMu       sync.Mutex
		questionSeq      int
		pendingQuestions = map[string]*claudePendingQuestion{}
		pendingTurns     atomic.Int32
		turnActive       atomic.Bool
		done             = make(chan struct{})
	)
	pendingTurns.Store(1)
	turnActive.Store(true)

	writeJSON := func(v any) error {
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		raw = append(raw, '\n')
		stdinMu.Lock()
		defer stdinMu.Unlock()
		if stdinClosed {
			return io.ErrClosedPipe
		}
		_, err = stdin.Write(raw)
		return err
	}

	closeStdin := func() {
		stdinMu.Lock()
		if !stdinClosed {
			stdinClosed = true
			_ = stdin.Close()
		}
		stdinMu.Unlock()
	}

	var cancelOnce sync.Once
	cancelAll := func() {
		cancelOnce.Do(func() {
			turnActive.Store(false)
			_ = writeJSON(map[string]any{
				"type":       "control_request",
				"request_id": "cove-interrupt",
				"request": map[string]any{
					"subtype": "interrupt",
				},
			})
			closeStdin()
			cancelCtx()
			killProcGroup(cmd)
		})
	}

	resolveApproval := func(approvalID string, decision ApprovalDecision) bool {
		permMu.Lock()
		p, ok := pendingPerms[approvalID]
		if ok && runCtx.Err() == nil {
			delete(pendingPerms, approvalID)
		} else {
			ok = false
		}
		permMu.Unlock()
		if !ok {
			return false
		}
		p.ch <- decision
		return true
	}

	resolveUserInput := func(questionID string, answer string) bool {
		questionMu.Lock()
		q, ok := pendingQuestions[questionID]
		if ok && runCtx.Err() == nil {
			delete(pendingQuestions, questionID)
		} else {
			ok = false
		}
		questionMu.Unlock()
		if !ok {
			return false
		}
		q.ch <- answer
		return true
	}

	steerTurn := func(prompt string, images []string) bool {
		if runCtx.Err() != nil || !turnActive.Load() {
			return false
		}
		msg := buildClaudeUserMessage(prompt, images)
		pendingTurns.Add(1)
		if err := writeJSON(msg); err != nil {
			pendingTurns.Add(-1)
			return false
		}
		return true
	}

	stopWatch := context.AfterFunc(runCtx, cancelAll)

	// Write the initial user prompt (including any native base64 images) immediately.
	if err := writeJSON(buildClaudeUserMessage(req.Prompt, req.Images)); err != nil {
		cancelAll()
		stopWatch()
		close(done)
		return nil, fmt.Errorf("claude stream write prompt: %w", err)
	}

	go func() {
		defer close(done)
		defer cancelCtx()
		defer stopWatch()

		var (
			wg          sync.WaitGroup
			stderrLines []string
			stderrMu    sync.Mutex
		)
		emit := func(ev Event) {
			if onEvent != nil {
				onEvent(ev)
			}
		}

		parseLine := newClaudeParser()

		handleControlRequest := func(cr claudeControlRequest) {
			if cr.RequestID == "" {
				return
			}
			if cr.Request.Subtype != "can_use_tool" {
				_ = writeJSON(map[string]any{
					"type": "control_response",
					"response": map[string]any{
						"subtype":    "error",
						"request_id": cr.RequestID,
						"error":      "unsupported control request subtype: " + cr.Request.Subtype,
					},
				})
				return
			}

			// Route AskUserQuestion directly to Cove's live interactive QuestionCard.
			if strings.EqualFold(cr.Request.ToolName, "AskUserQuestion") {
				if qs := ParseStructuredQuestions(cr.Request.Input); len(qs) > 0 {
					questionMu.Lock()
					questionSeq++
					qID := fmt.Sprintf("claude-q-%d", questionSeq)
					ch := make(chan string, 1)
					pendingQuestions[qID] = &claudePendingQuestion{
						requestID: cr.RequestID,
						rawInput:  append(json.RawMessage(nil), cr.Request.Input...),
						questions: qs,
						ch:        ch,
					}
					questionMu.Unlock()

					emit(Event{
						Kind:       EventQuestions,
						QuestionID: qID,
						Questions:  qs,
					})

					go func(reqID string, rawIn json.RawMessage, items []QuestionItem, ansCh chan string) {
						select {
						case answer := <-ansCh:
							updated := mergeClaudeQuestionAnswers(rawIn, items, answer)
							_ = writeJSON(map[string]any{
								"type": "control_response",
								"response": map[string]any{
									"subtype":    "success",
									"request_id": reqID,
									"response": map[string]any{
										"behavior":     "allow",
										"updatedInput": updated,
									},
								},
							})
						case <-runCtx.Done():
							questionMu.Lock()
							delete(pendingQuestions, qID)
							questionMu.Unlock()
						}
					}(cr.RequestID, append(json.RawMessage(nil), cr.Request.Input...), qs, ch)
					return
				}
			}

			permMu.Lock()
			permSeq++
			apID := fmt.Sprintf("claude-ap-%d", permSeq)
			ch := make(chan ApprovalDecision, 1)
			pendingPerms[apID] = &claudePendingApproval{
				requestID:   cr.RequestID,
				rawInput:    append(json.RawMessage(nil), cr.Request.Input...),
				suggestions: append(json.RawMessage(nil), cr.Request.PermissionSuggestions...),
				ch:          ch,
			}
			permMu.Unlock()

			emit(buildClaudeApprovalEvent(apID, cr, req.WorktreePath))

			go func(reqID string, rawIn, suggestions json.RawMessage, decCh chan ApprovalDecision) {
				select {
				case decision := <-decCh:
					var respBody map[string]any
					if decision == ApprovalDeny {
						respBody = map[string]any{
							"behavior": "deny",
							"message":  "User denied tool execution.",
						}
					} else {
						var updated any = map[string]any{}
						if len(rawIn) > 0 {
							var parsed any
							if json.Unmarshal(rawIn, &parsed) == nil && parsed != nil {
								updated = parsed
							}
						}
						respBody = map[string]any{
							"behavior":     "allow",
							"updatedInput": updated,
						}
						if decision == ApprovalAllowAlways && isMeaningfulRawJSON(suggestions) {
							var sug any
							if json.Unmarshal(suggestions, &sug) == nil && sug != nil {
								respBody["updatedPermissions"] = sug
							}
						}
					}
					_ = writeJSON(map[string]any{
						"type": "control_response",
						"response": map[string]any{
							"subtype":    "success",
							"request_id": reqID,
							"response":   respBody,
						},
					})
				case <-runCtx.Done():
					permMu.Lock()
					delete(pendingPerms, apID)
					permMu.Unlock()
				}
			}(cr.RequestID, append(json.RawMessage(nil), cr.Request.Input...), append(json.RawMessage(nil), cr.Request.PermissionSuggestions...), ch)
		}

		wg.Add(2)
		go func() {
			defer wg.Done()
			scanLines(stdout, func(line string) {
				trimmed := strings.TrimSpace(line)
				if trimmed == "" {
					return
				}
				var cr claudeControlRequest
				if json.Unmarshal([]byte(trimmed), &cr) == nil && cr.Type == "control_request" {
					handleControlRequest(cr)
					return
				}
				parseLine(trimmed, func(ev Event) {
					emit(ev)
					if ev.Kind == EventTurnCompleted || (ev.Kind == EventError && ev.Outcome == "") {
						if pendingTurns.Add(-1) <= 0 {
							turnActive.Store(false)
							// Signal EOF so `claude --input-format stream-json` exits cleanly
							// after completing the final turn.
							closeStdin()
						}
					}
				})
			}, func(err error) {
				emit(Event{Kind: EventError, Err: err.Error(), Outcome: TurnInterrupted})
			})
		}()

		go func() {
			defer wg.Done()
			scanLines(stderr, func(line string) {
				trimmed := strings.TrimSpace(line)
				if trimmed == "" {
					return
				}
				stderrMu.Lock()
				if len(stderrLines) < 20 {
					stderrLines = append(stderrLines, trimmed)
				}
				stderrMu.Unlock()
				emit(Event{Kind: EventLog, Text: trimmed})
			}, func(err error) {
				emit(Event{Kind: EventLog, Text: err.Error()})
			})
		}()

		closeStdinAfter := make(chan error, 1)
		go func() {
			wg.Wait()
			closeStdinAfter <- cmd.Wait()
		}()

		var waitErr error
		select {
		case waitErr = <-closeStdinAfter:
		case <-runCtx.Done():
			killProcGroup(cmd)
			waitErr = <-closeStdinAfter
		}

		turnActive.Store(false)
		if waitErr != nil && runCtx.Err() == nil && !strings.Contains(waitErr.Error(), "signal: killed") {
			msg := waitErr.Error()
			stderrMu.Lock()
			if summary := summarizeStderr(stderrLines); summary != "" {
				msg = summary
			}
			stderrMu.Unlock()
			emit(Event{Kind: EventError, Err: msg})
		}
		doneEv := Event{Kind: EventDone}
		if runCtx.Err() != nil {
			doneEv.Outcome = TurnCancelled
		}
		emit(doneEv)
	}()

	return NewInteractiveRunHandle(cancelAll, done, resolveApproval).
		WithUserInputResolver(resolveUserInput).
		WithSteer(steerTurn).
		WithSteerCheck(func() bool { return turnActive.Load() && runCtx.Err() == nil }), nil
}

// buildClaudeUserMessage constructs a Claude Code `--input-format stream-json`
// user message containing both prompt text and native base64 image blocks.
func buildClaudeUserMessage(prompt string, images []string) map[string]any {
	blocks := []map[string]any{
		{"type": "text", "text": prompt},
	}
	const maxImageBytes = 10 * 1024 * 1024
	for _, imgPath := range images {
		mime := acpImageMIME(imgPath)
		if mime == "" {
			continue
		}
		st, err := os.Stat(imgPath)
		if err != nil || st.IsDir() || st.Size() <= 0 || st.Size() > maxImageBytes {
			continue
		}
		raw, err := os.ReadFile(imgPath)
		if err != nil {
			continue
		}
		blocks = append(blocks, map[string]any{
			"type": "image",
			"source": map[string]any{
				"type":       "base64",
				"media_type": mime,
				"data":       base64.StdEncoding.EncodeToString(raw),
			},
		})
	}
	return map[string]any{
		"type": "user",
		"message": map[string]any{
			"role":    "user",
			"content": blocks,
		},
	}
}

func buildClaudeApprovalEvent(apID string, cr claudeControlRequest, worktreePath string) Event {
	toolName := firstNonEmpty(cr.Request.ToolName, "Tool")
	cmdStr := toolCommand(cr.Request.Input)
	var pathStr, desc string
	if len(cr.Request.Input) > 0 {
		var m map[string]any
		if json.Unmarshal(cr.Request.Input, &m) == nil {
			for _, k := range []string{"file_path", "path", "Path", "notebook_path"} {
				if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
					pathStr = strings.TrimSpace(v)
					break
				}
			}
			if v, ok := m["description"].(string); ok && strings.TrimSpace(v) != "" {
				desc = strings.TrimSpace(v)
			}
		}
	}
	if pathStr == "" && cr.Request.BlockedPath != "" {
		pathStr = cr.Request.BlockedPath
	}

	headline := toolName
	switch {
	case cmdStr != "":
		headline = "Run " + truncateLine(cmdStr, 120)
	case pathStr != "":
		headline = toolName + " " + truncateLine(pathStr, 100)
	}

	note := firstNonEmpty(cr.Request.DecisionReason, desc, "Claude Code requires your confirmation before executing this action.")
	params := []ApprovalParam{{Key: "Tool", Value: toolName}}
	if cmdStr != "" {
		params = append(params, ApprovalParam{Key: "Command", Value: cmdStr})
	}
	if pathStr != "" {
		params = append(params, ApprovalParam{Key: "Path", Value: pathStr})
	}
	if strings.TrimSpace(worktreePath) != "" {
		params = append(params, ApprovalParam{Key: "Worktree", Value: worktreePath})
	}

	options := []ApprovalDecision{ApprovalDeny, ApprovalAllowOnce}
	if isMeaningfulRawJSON(cr.Request.PermissionSuggestions) {
		options = append(options, ApprovalAllowAlways)
	}

	return Event{
		Kind:             EventApproval,
		ToolID:           cr.Request.ToolUseID,
		ApprovalID:       apID,
		ApprovalHeadline: headline,
		ApprovalRisk:     classifyACPApprovalRisk(toolName, "", cmdStr),
		ApprovalNote:     note,
		ApprovalParams:   params,
		ApprovalOptions:  options,
	}
}

func mergeClaudeQuestionAnswers(rawIn json.RawMessage, items []QuestionItem, answer string) map[string]any {
	out := map[string]any{}
	if len(rawIn) > 0 {
		_ = json.Unmarshal(rawIn, &out)
	}
	answers := map[string]string{}
	if len(items) == 1 {
		key := firstNonEmpty(items[0].Prompt, "answer")
		answers[key] = strings.TrimSpace(answer)
	} else {
		// Map per-question answers by splitting numbered blocks when possible,
		// falling back to attaching the combined response to each prompt.
		blocks := strings.Split(strings.TrimSpace(answer), "\n\n")
		for i, q := range items {
			key := firstNonEmpty(q.Prompt, fmt.Sprintf("q%d", i+1))
			if i < len(blocks) {
				b := strings.TrimSpace(blocks[i])
				if nl := strings.IndexByte(b, '\n'); nl >= 0 {
					b = strings.TrimSpace(b[nl+1:])
				}
				answers[key] = b
			} else {
				answers[key] = strings.TrimSpace(answer)
			}
		}
	}
	out["answers"] = answers
	return out
}

// Keep unused time import guarded if refactored later.
var _ = time.Second
