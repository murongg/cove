package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"cove/internal/process"
)

type acpConfig struct {
	Label            string // Short process label for logs & errors (e.g. "agy acp", "opencode acp")
	ProviderName     string // Human-readable provider name for approval prompts (e.g. "Antigravity", "OpenCode")
	Args             []string
	ExtraEnv         []string
	ModeID           string
	FormatToolCall   func(name string, rawInput json.RawMessage) (label, detail string)
	PreTurnHook      func(sessionID string) any
	FallbackThinking func(sessionID string, preState any) []string
}

type acpMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *acpRPCError    `json:"error,omitempty"`
}

type acpRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type acpSessionResult struct {
	SessionID string `json:"sessionId"`
	Models    *struct {
		AvailableModels []struct {
			ModelID string `json:"modelId"`
			Name    string `json:"name"`
		} `json:"availableModels"`
	} `json:"models"`
}

type acpPromptResult struct {
	StopReason string `json:"stopReason"`
	Usage      *struct {
		InputTokens      int `json:"inputTokens"`
		OutputTokens     int `json:"outputTokens"`
		CachedReadTokens int `json:"cachedReadTokens"`
		ThoughtTokens    int `json:"thoughtTokens"`
		TotalTokens      int `json:"totalTokens"`
	} `json:"usage"`
}

type acpUpdateEnvelope struct {
	SessionID string          `json:"sessionId"`
	Update    json.RawMessage `json:"update"`
}

type acpPlanEntry struct {
	Content string `json:"content"`
	Title   string `json:"title"`
	Status  string `json:"status"`
}

type acpUpdate struct {
	SessionUpdate string          `json:"sessionUpdate"`
	Text          string          `json:"text"`
	Content       json.RawMessage `json:"content"`
	Entries       []acpPlanEntry  `json:"entries"`
	ToolCallID    string          `json:"toolCallId"`
	Name          string          `json:"name"`
	Title         string          `json:"title"`
	Kind          string          `json:"kind"`
	Status        string          `json:"status"`
	Args          json.RawMessage `json:"args"`
	RawInput      json.RawMessage `json:"rawInput"`
	RawOutput     json.RawMessage `json:"rawOutput"`
}

type acpPermissionParams struct {
	SessionID string                `json:"sessionId"`
	ToolCall  acpPermissionToolCall `json:"toolCall"`
	Options   []acpPermissionOption `json:"options"`
}

type acpPermissionToolCall struct {
	ToolCallID string          `json:"toolCallId"`
	Name       string          `json:"name"`
	Title      string          `json:"title"`
	Kind       string          `json:"kind"`
	Args       json.RawMessage `json:"args"`
	RawInput   json.RawMessage `json:"rawInput"`
}

type acpPermissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

type acpToolTracker struct {
	name      string
	label     string
	detail    string
	startedAt time.Time
	ended     bool
}

type acpPendingPerm struct {
	options []acpPermissionOption
	ch      chan string
}

// startACP runs any ACP-compatible local coding agent (`agy acp`, `opencode acp`,
// etc.) over JSON-RPC 2.0 stdio transport, delivering normalized streaming events
// and interactive bidirectional `session/request_permission` approvals.
func startACP(
	ctx context.Context,
	binPath string,
	cfg acpConfig,
	req RunRequest,
	onEvent func(Event),
) (*RunHandle, error) {
	if strings.TrimSpace(cfg.Label) == "" {
		cfg.Label = "acp"
	}
	if strings.TrimSpace(cfg.ProviderName) == "" {
		cfg.ProviderName = "Agent"
	}
	formatTool := cfg.FormatToolCall
	if formatTool == nil {
		formatTool = formatToolCall
	}

	runCtx, cancelCtx := context.WithCancel(ctx)
	cmd := exec.Command(binPath, cfg.Args...)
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
	if len(cfg.ExtraEnv) > 0 {
		env = append(env, cfg.ExtraEnv...)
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
		stdinMu         sync.Mutex
		stdinClosed     bool
		rpcMu           sync.Mutex
		nextRPCID       int64
		pendingRPC      = map[int64]chan acpMessage{}
		permMu          sync.Mutex
		permSeq         int
		pendingPerms    = map[string]*acpPendingPerm{}
		sessionMu       sync.Mutex
		sessionID       string
		suppressUpdates atomic.Bool
		emittedThought  atomic.Bool
		stdoutEOF       = make(chan struct{})
		stdoutFault     = make(chan error, 1)
		done            = make(chan struct{})
	)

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
			sessionMu.Lock()
			sid := sessionID
			sessionMu.Unlock()
			if sid != "" {
				_ = writeJSON(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/cancel",
					"params":  map[string]any{"sessionId": sid},
				})
			}
			closeStdin()
			cancelCtx()
			killProcGroup(cmd)
		})
	}

	resolveApproval := func(approvalID string, decision ApprovalDecision) bool {
		permMu.Lock()
		defer permMu.Unlock()
		p, ok := pendingPerms[approvalID]
		if !ok || runCtx.Err() != nil {
			return false
		}
		id := selectACPOptionID(p.options, decision)
		if id == "" && decision != ApprovalDeny {
			return false
		}
		delete(pendingPerms, approvalID)
		p.ch <- id
		return true
	}

	callRPC := func(callCtx context.Context, method string, params any) (acpMessage, error) {
		rpcMu.Lock()
		nextRPCID++
		id := nextRPCID
		ch := make(chan acpMessage, 1)
		pendingRPC[id] = ch
		rpcMu.Unlock()

		cleanup := func() {
			rpcMu.Lock()
			delete(pendingRPC, id)
			rpcMu.Unlock()
		}

		reqObj := map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"method":  method,
			"params":  params,
		}
		if err := writeJSON(reqObj); err != nil {
			cleanup()
			return acpMessage{}, err
		}

		select {
		case resp := <-ch:
			return resp, nil
		case <-callCtx.Done():
			cleanup()
			return acpMessage{}, callCtx.Err()
		case err := <-stdoutFault:
			cleanup()
			return acpMessage{}, err
		case <-stdoutEOF:
			cleanup()
			return acpMessage{}, fmt.Errorf("%s exited before replying to %s", cfg.Label, method)
		}
	}

	stopWatch := context.AfterFunc(runCtx, cancelAll)

	go func() {
		defer close(done)
		defer cancelCtx()
		defer stopWatch()

		var (
			stderrLines   []string
			stderrMu      sync.Mutex
			toolsMu       sync.Mutex
			tools         = map[string]*acpToolTracker{}
			emittedImages = map[string]bool{}
			ioWG          sync.WaitGroup
		)

		emit := func(ev Event) {
			if onEvent != nil {
				onEvent(ev)
			}
		}
		emitImages := func(paths []string) {
			for _, p := range paths {
				if p == "" || emittedImages[p] {
					continue
				}
				emittedImages[p] = true
				emit(Event{Kind: EventText, Text: markdownImageBlock(p)})
			}
		}

		isExecTool := func(kind, name string) bool {
			return kind == "execute" || name == "run_command" || strings.EqualFold(name, "bash")
		}

		formatACPTool := func(upd acpUpdate, rawIn json.RawMessage) (name, label, detail string) {
			name = firstNonEmpty(upd.Name, upd.Title, "tool")
			// Standard ACP servers (e.g. OpenCode) populate Title + Kind without Name;
			// using Title directly avoids duplicating the path/command already embedded in it.
			if strings.TrimSpace(upd.Name) == "" && strings.TrimSpace(upd.Title) != "" {
				label = truncateLine(upd.Title, 64)
				if len(rawIn) > 0 {
					detail = truncateLine(string(rawIn), 260)
				}
				return name, label, detail
			}
			label, detail = formatTool(name, rawIn)
			if label == name && upd.Title != "" && upd.Title != name {
				label = fmt.Sprintf("%s %s", name, truncateLine(upd.Title, 54))
			}
			return name, label, detail
		}

		handleSessionUpdate := func(raw json.RawMessage) {
			if suppressUpdates.Load() {
				return
			}
			var env acpUpdateEnvelope
			if err := json.Unmarshal(raw, &env); err != nil || len(env.Update) == 0 {
				return
			}
			var upd acpUpdate
			if err := json.Unmarshal(env.Update, &upd); err != nil {
				return
			}

			switch upd.SessionUpdate {
			case "agent_thought_chunk":
				if txt := extractACPTextContent(upd.Content, upd.Text); txt != "" {
					emittedThought.Store(true)
					emit(Event{Kind: EventThinking, Text: txt})
				}

			case "agent_message_chunk":
				if txt := extractACPTextContent(upd.Content, upd.Text); txt != "" {
					emit(Event{Kind: EventText, Text: txt})
				}
				emitImages(extractContentImages(upd.Content))

			case "plan":
				if len(upd.Entries) > 0 {
					steps := make([]PlanStep, 0, len(upd.Entries))
					for _, e := range upd.Entries {
						title := strings.TrimSpace(firstNonEmpty(e.Content, e.Title))
						if title == "" {
							continue
						}
						steps = append(steps, PlanStep{
							Title:  title,
							Status: normalizePlanStatus(e.Status),
						})
					}
					if len(steps) > 0 {
						emit(Event{Kind: EventPlan, PlanSteps: steps})
					}
				}

			case "checkpoint":
				emit(Event{Kind: EventStatus, Text: "Checkpoint saved"})

			case "compact_boundary", "compaction":
				emit(Event{Kind: EventStatus, Text: "Context compacted"})

			case "tool_call":
				id := firstNonEmpty(upd.ToolCallID, upd.Name, upd.Title, "tool")
				rawIn := firstNonEmptyRaw(upd.RawInput, upd.Args)
				name, label, detail := formatACPTool(upd, rawIn)
				var command string
				if isExecTool(upd.Kind, name) {
					command = toolCommand(rawIn)
				}
				if name == "update_steps" {
					if steps := parseUpdateStepsPlan(rawIn); len(steps) > 0 {
						emit(Event{Kind: EventPlan, PlanSteps: steps})
					}
				}
				toolsMu.Lock()
				_, exists := tools[id]
				if !exists {
					tools[id] = &acpToolTracker{
						name:      name,
						label:     label,
						detail:    detail,
						startedAt: time.Now(),
					}
				}
				toolsMu.Unlock()
				if !exists {
					emit(Event{
						Kind:        EventToolStart,
						ToolID:      id,
						ToolKind:    classifyACPToolKind(name, upd.Kind),
						ToolLabel:   label,
						ToolDetail:  detail,
						ToolCommand: command,
					})
					emit(Event{Kind: EventLog, Text: "$ " + label})
				}

			case "tool_call_update":
				id := firstNonEmpty(upd.ToolCallID, upd.Name, upd.Title, "tool")
				rawIn := firstNonEmptyRaw(upd.RawInput, upd.Args)
				name, label, detail := formatACPTool(upd, rawIn)
				var command string
				if isExecTool(upd.Kind, name) {
					command = toolCommand(rawIn)
				}
				if name == "update_steps" {
					if steps := parseUpdateStepsPlan(rawIn); len(steps) > 0 {
						emit(Event{Kind: EventPlan, PlanSteps: steps})
					}
				}

				toolsMu.Lock()
				tr, exists := tools[id]
				if !exists {
					tr = &acpToolTracker{
						name:      name,
						label:     label,
						detail:    detail,
						startedAt: time.Now(),
					}
					tools[id] = tr
				} else {
					if label != "" && label != "tool" {
						tr.label = label
					}
					if detail != "" {
						tr.detail = detail
					}
				}
				status := strings.ToLower(strings.TrimSpace(upd.Status))
				shouldEnd := !tr.ended && (status == "completed" || status == "failed" || status == "cancelled" || status == "error")
				if shouldEnd {
					tr.ended = true
				}
				finalLabel := tr.label
				finalDetailFallback := tr.detail
				elapsed := time.Since(tr.startedAt)
				toolsMu.Unlock()

				if !exists {
					emit(Event{
						Kind:        EventToolStart,
						ToolID:      id,
						ToolKind:    classifyACPToolKind(name, upd.Kind),
						ToolLabel:   finalLabel,
						ToolDetail:  detail,
						ToolCommand: command,
					})
					emit(Event{Kind: EventLog, Text: "$ " + finalLabel})
				}

				if shouldEnd {
					resDetail := firstNonEmpty(extractACPToolOutput(upd.Content, upd.RawOutput), finalDetailFallback)
					exitCode := extractExitCode(resDetail)
					failed := status == "failed" || status == "error" || (exitCode != nil && *exitCode != 0)
					if exitCode == nil && (status == "failed" || status == "error") {
						code := 1
						exitCode = &code
					}
					meta := ""
					if status == "cancelled" {
						meta = "stopped"
					} else if elapsed >= 50*time.Millisecond {
						meta = fmt.Sprintf("%.1fs", elapsed.Seconds())
					}
					emit(Event{
						Kind:         EventToolEnd,
						ToolID:       id,
						ToolLabel:    finalLabel,
						ToolMeta:     meta,
						ToolDetail:   resDetail,
						ToolCommand:  command,
						ToolExitCode: exitCode,
						ToolError:    failed,
					})
					emitImages(extractContentImages(upd.Content))
					emitImages(extractContentImages(upd.RawOutput))
				} else if partial := extractACPToolOutput(upd.Content, upd.RawOutput); partial != "" {
					emit(Event{
						Kind:        EventToolUpdate,
						ToolID:      id,
						ToolLabel:   finalLabel,
						ToolDetail:  partial,
						ToolCommand: command,
					})
				}
			}
		}

		handlePermissionRequest := func(rawID json.RawMessage, rawParams json.RawMessage) {
			var p acpPermissionParams
			if err := json.Unmarshal(rawParams, &p); err != nil {
				_ = writeJSON(map[string]any{
					"jsonrpc": "2.0",
					"id":      rawID,
					"result":  map[string]any{"outcome": map[string]any{"outcome": "cancelled"}},
				})
				return
			}

			permMu.Lock()
			permSeq++
			apID := fmt.Sprintf("acp-ap-%d", permSeq)
			ch := make(chan string, 1)
			pendingPerms[apID] = &acpPendingPerm{options: p.Options, ch: ch}
			permMu.Unlock()

			ev := buildACPApprovalEvent(apID, cfg.ProviderName, p, req.WorktreePath)
			emit(ev)

			// Wait for the user's ApprovalCard click in a separate goroutine so the
			// stdout scanner stays non-blocking and continues processing updates.
			go func(idCopy json.RawMessage) {
				select {
				case optID := <-ch:
					if optID != "" {
						_ = writeJSON(map[string]any{
							"jsonrpc": "2.0",
							"id":      idCopy,
							"result": map[string]any{
								"outcome": map[string]any{
									"outcome":  "selected",
									"optionId": optID,
								},
							},
						})
					} else {
						_ = writeJSON(map[string]any{
							"jsonrpc": "2.0",
							"id":      idCopy,
							"result": map[string]any{
								"outcome": map[string]any{"outcome": "cancelled"},
							},
						})
					}
				case <-runCtx.Done():
					permMu.Lock()
					delete(pendingPerms, apID)
					permMu.Unlock()
				}
			}(append(json.RawMessage(nil), rawID...))
		}

		ioWG.Add(2)
		go func() {
			defer ioWG.Done()
			defer close(stdoutEOF)
			scanLines(stdout, func(line string) {
				line = strings.TrimSpace(line)
				if line == "" {
					return
				}
				var msg acpMessage
				if err := json.Unmarshal([]byte(line), &msg); err != nil {
					emit(Event{Kind: EventLog, Text: line})
					return
				}

				hasID := len(msg.ID) > 0 && string(msg.ID) != "null"
				if msg.Method != "" && hasID {
					switch msg.Method {
					case "session/request_permission":
						handlePermissionRequest(msg.ID, msg.Params)
					default:
						_ = writeJSON(map[string]any{
							"jsonrpc": "2.0",
							"id":      msg.ID,
							"error":   map[string]any{"code": -32601, "message": "method not supported by client: " + msg.Method},
						})
					}
					return
				}
				if msg.Method != "" {
					if msg.Method == "session/update" {
						handleSessionUpdate(msg.Params)
					}
					return
				}
				if hasID {
					if idNum, ok := parseRPCNumericID(msg.ID); ok {
						rpcMu.Lock()
						ch, found := pendingRPC[idNum]
						if found {
							delete(pendingRPC, idNum)
						}
						rpcMu.Unlock()
						if found {
							ch <- msg
						}
					}
				}
			}, func(err error) {
				// A dropped RPC response cannot be matched to its waiting call.
				select {
				case stdoutFault <- err:
				default:
				}
				emit(Event{Kind: EventError, Err: err.Error(), Outcome: TurnInterrupted})
			})
		}()

		go func() {
			defer ioWG.Done()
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

		doneEvent := Event{Kind: EventDone}
		turnErr := func() error {
			initCtx, cancelInit := context.WithTimeout(runCtx, 30*time.Second)
			defer cancelInit()

			initResp, err := callRPC(initCtx, "initialize", map[string]any{
				"protocolVersion":    1,
				"clientCapabilities": map[string]any{},
				"clientInfo": map[string]any{
					"name":    "cove",
					"version": "1.0.0",
				},
			})
			if err != nil {
				return fmt.Errorf("%s initialize failed: %w", cfg.Label, err)
			}
			if initResp.Error != nil {
				return fmt.Errorf("%s initialize: %s", cfg.Label, initResp.Error.Message)
			}
			emit(Event{Kind: EventLog, Text: cfg.Label + " session initialized"})

			cwd := req.WorktreePath
			if cwd == "" {
				if wd, wdErr := os.Getwd(); wdErr == nil {
					cwd = wd
				} else {
					cwd = "."
				}
			}

			var sessRes acpSessionResult
			var sid string
			if strings.TrimSpace(req.SessionID) != "" {
				resumeResp, rErr := callRPC(initCtx, "session/resume", map[string]any{
					"sessionId":  req.SessionID,
					"cwd":        cwd,
					"mcpServers": []any{},
				})
				if rErr == nil && resumeResp.Error == nil {
					_ = json.Unmarshal(resumeResp.Result, &sessRes)
					sid = firstNonEmpty(sessRes.SessionID, req.SessionID)
				} else {
					// Fallback to session/load while suppressing replayed history updates.
					suppressUpdates.Store(true)
					loadResp, lErr := callRPC(initCtx, "session/load", map[string]any{
						"sessionId":  req.SessionID,
						"cwd":        cwd,
						"mcpServers": []any{},
					})
					suppressUpdates.Store(false)
					if lErr == nil && loadResp.Error == nil {
						_ = json.Unmarshal(loadResp.Result, &sessRes)
						sid = firstNonEmpty(sessRes.SessionID, req.SessionID)
					}
				}
			}
			if sid == "" {
				newResp, nErr := callRPC(initCtx, "session/new", map[string]any{
					"cwd":        cwd,
					"mcpServers": []any{},
				})
				if nErr != nil {
					return fmt.Errorf("%s session/new failed: %w", cfg.Label, nErr)
				}
				if newResp.Error != nil {
					return fmt.Errorf("%s session/new: %s", cfg.Label, newResp.Error.Message)
				}
				_ = json.Unmarshal(newResp.Result, &sessRes)
				sid = sessRes.SessionID
				if sid == "" {
					return fmt.Errorf("%s session/new returned empty sessionId", cfg.Label)
				}
			}

			sessionMu.Lock()
			sessionID = sid
			sessionMu.Unlock()
			emit(Event{Kind: EventSession, SessionID: sid})

			var preTurnState any
			if cfg.PreTurnHook != nil {
				preTurnState = cfg.PreTurnHook(sid)
			}

			if cfg.ModeID != "" {
				if modeResp, mErr := callRPC(initCtx, "session/set_mode", map[string]any{
					"sessionId": sid,
					"modeId":    cfg.ModeID,
				}); mErr != nil || modeResp.Error != nil {
					if mErr != nil {
						emit(Event{Kind: EventLog, Text: cfg.Label + " set_mode warning: " + mErr.Error()})
					} else if modeResp.Error != nil {
						emit(Event{Kind: EventLog, Text: cfg.Label + " set_mode warning: " + modeResp.Error.Message})
					}
				}
			}

			if model := strings.TrimSpace(req.Model); model != "" {
				targetModel := model
				eff := strings.TrimSpace(req.Effort)
				needEffortConfig := false
				if eff != "" && !strings.HasSuffix(model, "-"+eff) {
					candidate := model + "-" + eff
					if acpHasModel(sessRes, candidate) {
						targetModel = candidate
					} else {
						needEffortConfig = true
					}
				}
				if modelResp, mErr := callRPC(initCtx, "session/set_model", map[string]any{
					"sessionId": sid,
					"modelId":   targetModel,
				}); mErr != nil || modelResp.Error != nil {
					// Newer ACP servers standardize model selection on session/set_config_option.
					if modelResp.Error != nil {
						if cfgResp, cErr := callRPC(initCtx, "session/set_config_option", map[string]any{
							"sessionId": sid,
							"configId":  "model",
							"value":     targetModel,
						}); cErr == nil && cfgResp.Error == nil {
							mErr = nil
							modelResp.Error = nil
						}
					}
					if mErr != nil {
						emit(Event{Kind: EventLog, Text: cfg.Label + " set_model warning: " + mErr.Error()})
					} else if modelResp.Error != nil {
						emit(Event{Kind: EventLog, Text: cfg.Label + " set_model warning: " + modelResp.Error.Message})
					}
				}
				if needEffortConfig {
					_, _ = callRPC(initCtx, "session/set_config_option", map[string]any{
						"sessionId": sid,
						"configId":  "thought_level",
						"value":     eff,
					})
				}
			}

			promptBlocks := buildACPPromptBlocks(req.Prompt, req.Images)
			promptResp, err := callRPC(runCtx, "session/prompt", map[string]any{
				"sessionId": sid,
				"prompt":    promptBlocks,
			})
			if err != nil {
				return err
			}
			if promptResp.Error != nil {
				return fmt.Errorf("%s", promptResp.Error.Message)
			}

			var pr acpPromptResult
			if err := json.Unmarshal(promptResp.Result, &pr); err != nil {
				return fmt.Errorf("decode ACP prompt result: %w", err)
			}
			switch pr.StopReason {
			case "end_turn", "":
			case "cancelled":
				doneEvent.Outcome = TurnCancelled
			default:
				doneEvent.Outcome = TurnInterrupted
				doneEvent.Text = pr.StopReason
			}
			if pr.Usage != nil {
				if pr.Usage.ThoughtTokens > 0 && !emittedThought.Load() {
					var fallback []string
					if cfg.FallbackThinking != nil {
						fallback = cfg.FallbackThinking(sid, preTurnState)
					}
					if len(fallback) > 0 {
						for _, th := range fallback {
							emit(Event{Kind: EventThinking, Text: th})
						}
					} else {
						emit(Event{
							Kind: EventThinking,
							Text: fmt.Sprintf("Reasoning completed (%d thinking tokens)", pr.Usage.ThoughtTokens),
						})
					}
				}
				if pr.Usage.TotalTokens > 0 {
					emit(Event{
						Kind: EventUsage,
						Usage: &UsageStats{
							InputTokens:    pr.Usage.InputTokens,
							OutputTokens:   pr.Usage.OutputTokens,
							CachedTokens:   pr.Usage.CachedReadTokens,
							ThinkingTokens: pr.Usage.ThoughtTokens,
							TotalTokens:    pr.Usage.TotalTokens,
						},
					})
					emit(Event{Kind: EventLog, Text: fmt.Sprintf("✓ %d tokens", pr.Usage.TotalTokens)})
				}
			}
			if doneEvent.Outcome == "" {
				emit(Event{Kind: EventTurnCompleted})
			}
			return nil
		}()

		// Signal clean EOF to the ACP server so it shuts down promptly after the
		// turn, and force-kill its process group if it lingers beyond 2 seconds.
		closeStdin()
		waitDone := make(chan error, 1)
		go func() {
			ioWG.Wait()
			waitDone <- cmd.Wait()
		}()

		var waitErr error
		select {
		case waitErr = <-waitDone:
		case <-time.After(2 * time.Second):
			killProcGroup(cmd)
			waitErr = <-waitDone
		}

		if runCtx.Err() == nil {
			if turnErr != nil {
				msg := turnErr.Error()
				stderrMu.Lock()
				if summary := summarizeStderr(stderrLines); summary != "" && strings.Contains(msg, "exited before replying") {
					msg = summary
				}
				stderrMu.Unlock()
				emit(Event{Kind: EventError, Err: msg})
			} else if waitErr != nil && !strings.Contains(waitErr.Error(), "signal: killed") {
				// Ignore SIGKILL from post-turn shutdown timeout; report only unexpected crashes.
				stderrMu.Lock()
				summary := summarizeStderr(stderrLines)
				stderrMu.Unlock()
				if summary != "" {
					emit(Event{Kind: EventLog, Text: summary})
				}
			}
		}
		if runCtx.Err() != nil {
			doneEvent.Outcome = TurnCancelled
		}
		emit(doneEvent)
	}()

	return NewInteractiveRunHandle(cancelAll, done, resolveApproval), nil
}

func acpHasModel(res acpSessionResult, modelID string) bool {
	if res.Models == nil {
		return false
	}
	for _, m := range res.Models.AvailableModels {
		if m.ModelID == modelID {
			return true
		}
	}
	return false
}

func buildACPPromptBlocks(prompt string, images []string) []map[string]any {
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
			"type":     "image",
			"mimeType": mime,
			"data":     base64.StdEncoding.EncodeToString(raw),
		})
	}
	return blocks
}

func acpImageMIME(path string) string {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(path))) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	default:
		return ""
	}
}

func firstNonEmptyRaw(vals ...json.RawMessage) json.RawMessage {
	for _, v := range vals {
		trimmed := strings.TrimSpace(string(v))
		if trimmed != "" && trimmed != "null" {
			return v
		}
	}
	return nil
}

func extractACPTextContent(content json.RawMessage, fallback string) string {
	if len(content) > 0 {
		var obj struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(content, &obj) == nil && obj.Text != "" {
			return obj.Text
		}
		var s string
		if json.Unmarshal(content, &s) == nil && s != "" {
			return s
		}
	}
	return fallback
}

func extractACPToolOutput(content json.RawMessage, rawOutput json.RawMessage) string {
	if len(rawOutput) > 0 {
		var s string
		if json.Unmarshal(rawOutput, &s) == nil && strings.TrimSpace(s) != "" {
			return truncateBlock(s, 6000)
		}
		var obj map[string]any
		if json.Unmarshal(rawOutput, &obj) == nil {
			for _, key := range []string{"output", "content", "stdout", "text", "error", "result"} {
				if v, ok := obj[key].(string); ok && strings.TrimSpace(v) != "" {
					return truncateBlock(v, 6000)
				}
			}
		}
	}
	if len(content) > 0 {
		var items []struct {
			Type    string `json:"type"`
			Text    string `json:"text"`
			Path    string `json:"path"`
			NewText string `json:"newText"`
			Content *struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if json.Unmarshal(content, &items) == nil && len(items) > 0 {
			var parts []string
			for _, it := range items {
				if it.Content != nil && it.Content.Text != "" {
					parts = append(parts, it.Content.Text)
				} else if it.Text != "" {
					parts = append(parts, it.Text)
				} else if it.Type == "diff" && strings.TrimSpace(it.Path) != "" {
					if strings.TrimSpace(it.NewText) != "" {
						parts = append(parts, it.Path+"\n"+it.NewText)
					} else {
						parts = append(parts, it.Path)
					}
				}
			}
			if len(parts) > 0 {
				return truncateBlock(strings.Join(parts, "\n"), 6000)
			}
		}
		if txt := extractToolResultText(content); txt != "" {
			return txt
		}
	}
	if len(rawOutput) > 0 {
		return extractToolResultText(rawOutput)
	}
	return ""
}

func buildACPApprovalEvent(apID, providerName string, p acpPermissionParams, worktreePath string) Event {
	tc := p.ToolCall
	toolName := firstNonEmpty(tc.Name, tc.Kind, "tool")
	rawIn := firstNonEmptyRaw(tc.RawInput, tc.Args)

	cmdStr := toolCommand(rawIn)
	var pathStr, summary string
	if len(rawIn) > 0 {
		var m map[string]any
		if json.Unmarshal(rawIn, &m) == nil {
			for _, k := range []string{"Path", "path", "file_path", "filePath", "TargetFile", "AbsolutePath"} {
				if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
					pathStr = strings.TrimSpace(v)
					break
				}
			}
			if v, ok := m["toolSummary"].(string); ok && strings.TrimSpace(v) != "" {
				summary = strings.TrimSpace(v)
			}
		}
	}

	headline := toolName
	switch {
	case cmdStr != "":
		headline = "Run " + truncateLine(cmdStr, 120)
	case strings.TrimSpace(tc.Title) != "" && tc.Title != toolName:
		headline = toolName + " · " + truncateLine(tc.Title, 100)
	case pathStr != "":
		headline = toolName + " " + truncateLine(pathStr, 100)
	}

	note := summary
	if note == "" {
		note = providerName + " requires your confirmation before executing this action."
	}

	var params []ApprovalParam
	params = append(params, ApprovalParam{Key: "Tool", Value: toolName})
	if cmdStr != "" {
		params = append(params, ApprovalParam{Key: "Command", Value: cmdStr})
	}
	if pathStr != "" {
		params = append(params, ApprovalParam{Key: "Path", Value: pathStr})
	}
	if strings.TrimSpace(worktreePath) != "" {
		params = append(params, ApprovalParam{Key: "Worktree", Value: worktreePath})
	}
	if len(params) == 1 && len(rawIn) > 0 {
		params = append(params, ApprovalParam{Key: "Input", Value: truncateLine(string(rawIn), 180)})
	}

	options := []ApprovalDecision{ApprovalDeny}
	for _, decision := range []ApprovalDecision{ApprovalAllowOnce, ApprovalAllowAlways} {
		if selectACPOptionID(p.Options, decision) != "" {
			options = append(options, decision)
		}
	}

	return Event{
		Kind:             EventApproval,
		ToolID:           tc.ToolCallID,
		ApprovalID:       apID,
		ApprovalHeadline: headline,
		ApprovalRisk:     classifyACPApprovalRisk(toolName, tc.Kind, cmdStr),
		ApprovalNote:     note,
		ApprovalParams:   params,
		ApprovalOptions:  options,
	}
}

func classifyACPToolKind(name, kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "edit", "delete", "move":
		return "edit"
	case "search", "execute", "fetch":
		return "search"
	case "read":
		return "file"
	case "think":
		return "reasoning"
	}
	return classifyToolKind(name)
}

func classifyACPApprovalRisk(toolName, kind, cmd string) string {
	lowCmd := strings.ToLower(cmd)
	lowName := strings.ToLower(toolName)
	lowKind := strings.ToLower(kind)

	for _, tok := range []string{
		"rm ", "rm -", "git push", "git reset", "gh pr ", "gh issue ", "gh release",
		"curl ", "wget ", "sudo ", "chmod ", "chown ", "docker ", "kubectl ", "npm publish",
		"drop table", "delete ",
	} {
		if strings.Contains(lowCmd, tok) {
			return "high"
		}
	}
	if lowKind == "delete" || lowKind == "execute" || strings.Contains(lowName, "command") || strings.Contains(lowName, "bash") || strings.Contains(lowName, "shell") {
		return "high"
	}
	if lowKind == "edit" || strings.Contains(lowName, "edit") || strings.Contains(lowName, "write") || strings.Contains(lowName, "replace") {
		return "medium"
	}
	return "low"
}

func selectACPOptionID(options []acpPermissionOption, decision ApprovalDecision) string {
	var kind string
	switch decision {
	case ApprovalAllowAlways:
		kind = "allow_always"
	case ApprovalAllowOnce:
		kind = "allow_once"
	case ApprovalDeny:
		kind = "reject_once"
	default:
		return ""
	}
	// A differently scoped option must never replace the user's decision.
	for _, option := range options {
		if option.Kind == kind {
			return option.OptionID
		}
	}
	return ""
}

// parseRPCNumericID is kept explicit for clean error handling if callers ever
// need string-or-int matching.
func parseRPCNumericID(raw json.RawMessage) (int64, bool) {
	var n int64
	if json.Unmarshal(raw, &n) == nil {
		return n, true
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if parsed, err := strconv.ParseInt(s, 10, 64); err == nil {
			return parsed, true
		}
	}
	return 0, false
}
