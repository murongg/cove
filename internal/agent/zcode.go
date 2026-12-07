package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"cove/internal/process"
)

type zcodeRPCMessage struct {
	JSONRPC string          `json:"jsonrpc,omitempty"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *acpRPCError    `json:"error,omitempty"`
}

type zcodeToolTracker struct {
	name      string
	rawInput  json.RawMessage
	argBuf    strings.Builder
	action    ToolAction
	target    string
	summary   string
	label     string
	input     string
	output    string
	command   string
	toolKind  string
	started   bool
	ended     bool
	startedAt time.Time
}

type zcodePendingPerm struct {
	ch chan ApprovalDecision
}

func buildZCodeAppServerArgs(_ RunRequest) []string {
	return []string{"app-server", "--stdio"}
}

func zcodeModeID(req RunRequest) string {
	return string(NormalizePermissionMode(ProviderZCode, req.Mode))
}

func resolveZCodeExec(binPath string, args []string) (string, []string, error) {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(binPath)))
	if ext == ".cjs" || ext == ".js" || ext == ".mjs" {
		nodeBin, err := ResolveCLI("node")
		if err != nil {
			return "", nil, fmt.Errorf("node runtime required to run %s: %w", filepath.Base(binPath), err)
		}
		return nodeBin, append([]string{binPath}, args...), nil
	}
	return binPath, args, nil
}

// startZCodeAppServer runs ZCode over its native headless NDJSON stdio
// protocol (`zcode app-server --stdio`) so Cove streams reasoning/text deltas,
// tool lifecycles, token usage, and interactive permission approvals.
func startZCodeAppServer(ctx context.Context, binPath string, req RunRequest, onEvent func(Event)) (*RunHandle, error) {
	return startZCodeAppServerWithArgs(ctx, binPath, buildZCodeAppServerArgs(req), req, onEvent)
}

func startZCodeAppServerWithArgs(
	ctx context.Context,
	binPath string,
	args []string,
	req RunRequest,
	onEvent func(Event),
) (*RunHandle, error) {
	execBin, execArgs, err := resolveZCodeExec(binPath, args)
	if err != nil {
		return nil, err
	}

	runCtx, cancelCtx := context.WithCancel(ctx)
	cmd := exec.Command(execBin, execArgs...)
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
		stdinMu      sync.Mutex
		stdinClosed  bool
		rpcMu        sync.Mutex
		nextRPCID    int64
		pendingRPC   = map[int64]chan zcodeRPCMessage{}
		permMu       sync.Mutex
		permSeq      int
		pendingPerms = map[string]*zcodePendingPerm{}
		sessionMu    sync.Mutex
		sessionID    string
		turnDoneOnce sync.Once
		turnDone     = make(chan error, 1)
		stdoutEOF    = make(chan struct{})
		stdoutFault  = make(chan error, 1)
		done         = make(chan struct{})
	)

	finishTurn := func(err error) {
		turnDoneOnce.Do(func() {
			turnDone <- err
		})
	}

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
				// `session/stop` is ZCode's out-of-band interrupt that bypasses its FIFO request queue.
				_ = writeJSON(map[string]any{
					"method": "session/stop",
					"params": map[string]any{"sessionId": sid},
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
		delete(pendingPerms, approvalID)
		p.ch <- decision
		return true
	}

	callRPC := func(callCtx context.Context, method string, params any) (zcodeRPCMessage, error) {
		rpcMu.Lock()
		nextRPCID++
		id := nextRPCID
		ch := make(chan zcodeRPCMessage, 1)
		pendingRPC[id] = ch
		rpcMu.Unlock()

		// ZCode v0.16+ validates stdio requests with strict Zod schemas that reject
		// the JSON-RPC 2.0 `"jsonrpc"` envelope key, so omit `"jsonrpc"` on requests.
		payload := map[string]any{
			"id":     id,
			"method": method,
			"params": params,
		}
		if err := writeJSON(payload); err != nil {
			rpcMu.Lock()
			delete(pendingRPC, id)
			rpcMu.Unlock()
			return zcodeRPCMessage{}, err
		}

		select {
		case msg, ok := <-ch:
			if !ok {
				return zcodeRPCMessage{}, io.EOF
			}
			return msg, nil
		case <-stdoutEOF:
			rpcMu.Lock()
			delete(pendingRPC, id)
			rpcMu.Unlock()
			return zcodeRPCMessage{}, io.EOF
		case <-callCtx.Done():
			rpcMu.Lock()
			delete(pendingRPC, id)
			rpcMu.Unlock()
			return zcodeRPCMessage{}, callCtx.Err()
		}
	}

	replyToServer := func(reqMsg zcodeRPCMessage, result any) {
		resp := map[string]any{
			"id":     reqMsg.ID,
			"result": result,
		}
		// Mirror `"jsonrpc"` only when the server's reverse request included it so
		// both v0.16+ strict schemas and older JSON-RPC 2.0 builds accept our reply.
		if reqMsg.JSONRPC != "" {
			resp["jsonrpc"] = reqMsg.JSONRPC
		}
		_ = writeJSON(resp)
	}

	emit := func(ev Event) {
		if onEvent != nil {
			onEvent(ev)
		}
	}

	stopWatch := context.AfterFunc(runCtx, cancelAll)

	var (
		stderrMu    sync.Mutex
		stderrLines []string
		toolsMu     sync.Mutex
		tools       = map[string]*zcodeToolTracker{}
		emittedImgs = map[string]bool{}
		readerWG    sync.WaitGroup
	)

	handleSessionEvent := func(params json.RawMessage) {
		evType, payload := unwrapZCodeSessionEvent(params)
		if evType == "" {
			return
		}
		switch evType {
		case "model.streaming":
			var p struct {
				Kind       string          `json:"kind"`
				Type       string          `json:"type"`
				Delta      string          `json:"delta"`
				Text       string          `json:"text"`
				Thinking   string          `json:"thinking"`
				Reasoning  string          `json:"reasoning"`
				ToolCallID string          `json:"toolCallId"`
				ID         string          `json:"id"`
				Name       string          `json:"name"`
				ToolName   string          `json:"toolName"`
				Arguments  json.RawMessage `json:"arguments"`
				Input      json.RawMessage `json:"input"`
			}
			if json.Unmarshal(payload, &p) != nil {
				return
			}
			kind := strings.ToLower(strings.TrimSpace(firstNonEmpty(p.Kind, p.Type)))
			switch kind {
			case "text_delta", "text":
				if chunk := firstNonEmpty(p.Delta, p.Text); chunk != "" {
					emit(Event{Kind: EventText, Text: chunk})
				}
			case "reasoning_delta", "thinking_delta", "reasoning", "thinking":
				if chunk := firstNonEmpty(p.Delta, p.Reasoning, p.Thinking, p.Text); chunk != "" {
					emit(Event{Kind: EventThinking, Text: chunk})
				}
			case "tool_input_start", "tool_input_delta":
				callID := firstNonEmpty(p.ToolCallID, p.ID)
				if callID == "" {
					return
				}
				toolsMu.Lock()
				tr := tools[callID]
				if tr == nil {
					tr = &zcodeToolTracker{startedAt: time.Now()}
					tools[callID] = tr
				}
				if name := firstNonEmpty(p.Name, p.ToolName); name != "" {
					tr.name = name
				}
				if p.Delta != "" {
					tr.argBuf.WriteString(p.Delta)
				}
				toolsMu.Unlock()
			case "tool_call":
				callID := firstNonEmpty(p.ToolCallID, p.ID)
				name := firstNonEmpty(p.Name, p.ToolName, "tool")
				if callID == "" {
					callID = name
				}
				rawIn := firstNonEmptyRaw(p.Arguments, p.Input)
				if len(rawIn) == 0 {
					toolsMu.Lock()
					if tr := tools[callID]; tr != nil && tr.argBuf.Len() > 0 {
						rawIn = json.RawMessage(tr.argBuf.String())
					}
					toolsMu.Unlock()
				}
				rawIn = normalizeZCodeToolJSON(rawIn)
				if steps := parseACPToolPlan(name, rawIn); len(steps) > 0 {
					emit(Event{Kind: EventPlan, PlanSteps: steps})
				}
				sem := SemanticizeToolCall(name, "", "", rawIn)
				inputStr := formatToolInput(rawIn)
				var command string
				if sem.Action == ToolActionCommand {
					command = toolCommand(rawIn)
				}

				toolsMu.Lock()
				tr := tools[callID]
				if tr == nil {
					tr = &zcodeToolTracker{startedAt: time.Now()}
					tools[callID] = tr
				}
				tr.name = name
				tr.rawInput = rawIn
				tr.action = sem.Action
				tr.target = sem.Target
				tr.summary = sem.Summary
				tr.label = sem.Label
				tr.input = inputStr
				tr.command = command
				tr.toolKind = sem.Kind
				alreadyStarted := tr.started
				tr.started = true
				toolsMu.Unlock()

				if !alreadyStarted {
					emit(Event{
						Kind:        EventToolStart,
						ToolID:      callID,
						ToolKind:    sem.Kind,
						ToolAction:  sem.Action,
						ToolTarget:  sem.Target,
						ToolSummary: sem.Summary,
						ToolLabel:   sem.Label,
						ToolDetail:  inputStr,
						ToolCommand: command,
					})
					emit(Event{Kind: EventLog, Text: "$ " + sem.Label})
				}
			}

		case "tool.updated":
			var p struct {
				ToolCallID string          `json:"toolCallId"`
				ID         string          `json:"id"`
				ToolName   string          `json:"toolName"`
				Name       string          `json:"name"`
				Kind       string          `json:"kind"`
				Status     string          `json:"status"`
				Input      json.RawMessage `json:"input"`
				Arguments  json.RawMessage `json:"arguments"`
				Output     json.RawMessage `json:"output"`
				Result     json.RawMessage `json:"result"`
				Error      json.RawMessage `json:"error"`
				Message    string          `json:"message"`
				ExitCode   *int            `json:"exitCode"`
				DurationMs int64           `json:"durationMs"`
			}
			if json.Unmarshal(payload, &p) != nil {
				return
			}
			callID := firstNonEmpty(p.ToolCallID, p.ID)
			if callID == "" {
				return
			}
			state := strings.ToLower(strings.TrimSpace(firstNonEmpty(p.Kind, p.Status)))
			rawIn := normalizeZCodeToolJSON(firstNonEmptyRaw(p.Input, p.Arguments))
			rawOut := firstNonEmptyRaw(p.Output, p.Result)

			toolsMu.Lock()
			tr := tools[callID]
			if tr == nil {
				tr = &zcodeToolTracker{startedAt: time.Now()}
				tools[callID] = tr
			}
			if name := firstNonEmpty(p.ToolName, p.Name); name != "" {
				tr.name = name
			}
			if tr.name == "" {
				tr.name = "tool"
			}
			if isMeaningfulRawJSON(rawIn) {
				tr.rawInput = rawIn
			} else if len(tr.rawInput) == 0 && tr.argBuf.Len() > 0 {
				tr.rawInput = normalizeZCodeToolJSON(json.RawMessage(tr.argBuf.String()))
			}
			sem := SemanticizeToolCall(tr.name, "", "", tr.rawInput)
			tr.action = sem.Action
			tr.target = sem.Target
			tr.summary = sem.Summary
			tr.label = sem.Label
			tr.toolKind = sem.Kind
			if inStr := formatToolInput(tr.rawInput); inStr != "" {
				tr.input = inStr
			}
			if sem.Action == ToolActionCommand {
				if cmdStr := toolCommand(tr.rawInput); cmdStr != "" {
					tr.command = cmdStr
				}
			}
			if outStr := extractACPToolOutput(nil, rawOut); outStr != "" {
				tr.output = outStr
			}
			if errStr := extractAgyToolError(p.Error); errStr != "" && tr.output == "" {
				tr.output = errStr
			}
			if p.Message != "" && tr.output == "" {
				tr.output = truncateBlock(p.Message, 6000)
			}

			isTerminal := state == "result" || state == "completed" || state == "done" || state == "failed" || state == "error" || state == "denied" || state == "cancelled"
			wasStarted := tr.started
			wasEnded := tr.ended
			if !wasStarted {
				tr.started = true
			}
			if isTerminal {
				tr.ended = true
			}
			snapshot := *tr
			toolsMu.Unlock()

			if steps := parseACPToolPlan(snapshot.name, snapshot.rawInput); len(steps) > 0 {
				emit(Event{Kind: EventPlan, PlanSteps: steps})
			}

			if !wasStarted {
				emit(Event{
					Kind:        EventToolStart,
					ToolID:      callID,
					ToolKind:    snapshot.toolKind,
					ToolAction:  snapshot.action,
					ToolTarget:  snapshot.target,
					ToolSummary: snapshot.summary,
					ToolLabel:   snapshot.label,
					ToolDetail:  snapshot.input,
					ToolCommand: snapshot.command,
				})
				emit(Event{Kind: EventLog, Text: "$ " + snapshot.label})
			}

			if !isTerminal {
				if wasStarted {
					emit(Event{
						Kind:        EventToolUpdate,
						ToolID:      callID,
						ToolKind:    snapshot.toolKind,
						ToolAction:  snapshot.action,
						ToolTarget:  snapshot.target,
						ToolSummary: snapshot.summary,
						ToolLabel:   snapshot.label,
						ToolDetail:  firstNonEmpty(snapshot.output, snapshot.input),
						ToolCommand: snapshot.command,
					})
				}
				return
			}

			if wasEnded {
				return
			}

			exitCode := p.ExitCode
			if exitCode == nil {
				exitCode = extractACPExitCode(rawOut, snapshot.output)
			}
			errText := extractAgyToolError(p.Error)
			failed := state == "failed" || state == "error" || state == "denied" || errText != "" || (exitCode != nil && *exitCode != 0)
			meta := ""
			if state == "denied" {
				meta = "denied"
			} else if p.DurationMs > 0 {
				meta = fmt.Sprintf("%.1fs", float64(p.DurationMs)/1000.0)
			} else if !snapshot.startedAt.IsZero() {
				if d := time.Since(snapshot.startedAt); d >= 100*time.Millisecond {
					meta = fmt.Sprintf("%.1fs", d.Seconds())
				}
			}

			emit(Event{
				Kind:         EventToolEnd,
				ToolID:       callID,
				ToolKind:     snapshot.toolKind,
				ToolAction:   snapshot.action,
				ToolTarget:   snapshot.target,
				ToolSummary:  snapshot.summary,
				ToolLabel:    snapshot.label,
				ToolMeta:     meta,
				ToolDetail:   firstNonEmpty(snapshot.output, errText, snapshot.input),
				ToolCommand:  snapshot.command,
				ToolExitCode: exitCode,
				ToolError:    failed,
			})
			for _, imgPath := range extractContentImages(rawOut) {
				if !emittedImgs[imgPath] {
					emittedImgs[imgPath] = true
					emit(Event{Kind: EventText, Text: markdownImageBlock(imgPath)})
				}
			}

		case "turn.completed":
			var p struct {
				Usage *struct {
					InputTokens    int     `json:"inputTokens"`
					OutputTokens   int     `json:"outputTokens"`
					CachedTokens   int     `json:"cachedTokens"`
					ThinkingTokens int     `json:"thinkingTokens"`
					TotalTokens    int     `json:"totalTokens"`
					CostUSD        float64 `json:"costUsd"`
				} `json:"usage"`
			}
			if json.Unmarshal(payload, &p) == nil && p.Usage != nil {
				total := p.Usage.TotalTokens
				if total == 0 {
					total = p.Usage.InputTokens + p.Usage.OutputTokens
				}
				if total > 0 || p.Usage.CostUSD > 0 {
					emit(Event{
						Kind: EventUsage,
						Usage: &UsageStats{
							InputTokens:    p.Usage.InputTokens,
							OutputTokens:   p.Usage.OutputTokens,
							CachedTokens:   p.Usage.CachedTokens,
							ThinkingTokens: p.Usage.ThinkingTokens,
							TotalTokens:    total,
							CostUSD:        p.Usage.CostUSD,
						},
					})
				}
			}
			emit(Event{Kind: EventTurnCompleted})
			finishTurn(nil)

		case "turn.failed":
			msg := extractZCodeTurnError(payload)
			if msg == "" {
				msg = "ZCode turn failed"
			}
			finishTurn(fmt.Errorf("%s", msg))

		case "turn.cancelled", "turn.aborted":
			finishTurn(context.Canceled)

		case "context.compacted":
			emit(Event{Kind: EventStatus, Text: "Context compacted"})
		}
	}

	handlePermissionRequest := func(msg zcodeRPCMessage) {
		var p struct {
			SessionID   string          `json:"sessionId"`
			Tool        string          `json:"tool"`
			ToolName    string          `json:"toolName"`
			Title       string          `json:"title"`
			Description string          `json:"description"`
			RiskLevel   string          `json:"riskLevel"`
			Input       json.RawMessage `json:"input"`
			Metadata    json.RawMessage `json:"metadata"`
		}
		_ = json.Unmarshal(msg.Params, &p)

		permMu.Lock()
		permSeq++
		apID := fmt.Sprintf("zcode-perm-%d", permSeq)
		waitCh := make(chan ApprovalDecision, 1)
		pendingPerms[apID] = &zcodePendingPerm{ch: waitCh}
		permMu.Unlock()

		rawIn := firstNonEmptyRaw(p.Input, p.Metadata)
		toolName := firstNonEmpty(p.ToolName, p.Tool, "tool")
		headline := firstNonEmpty(toolCommand(rawIn), p.Title, toolName)
		risk := strings.ToLower(strings.TrimSpace(p.RiskLevel))
		if risk != "high" && risk != "medium" && risk != "low" {
			risk = "medium"
			if classifyToolKind(toolName) == "command" {
				risk = "high"
			}
		}

		var params []ApprovalParam
		if toolName != "" {
			params = append(params, ApprovalParam{Key: "Tool", Value: toolName})
		}
		if cmdStr := toolCommand(rawIn); cmdStr != "" {
			params = append(params, ApprovalParam{Key: "Command", Value: cmdStr})
		}
		if req.WorktreePath != "" {
			params = append(params, ApprovalParam{Key: "Workspace", Value: req.WorktreePath})
		}
		if p.Description != "" && p.Description != headline {
			params = append(params, ApprovalParam{Key: "Reason", Value: p.Description})
		}

		emit(Event{
			Kind:             EventApproval,
			ApprovalID:       apID,
			ApprovalHeadline: headline,
			ApprovalRisk:     risk,
			ApprovalNote:     firstNonEmpty(p.Description, "ZCode requested permission to run this tool."),
			ApprovalParams:   params,
		})

		select {
		case decision := <-waitCh:
			switch decision {
			case ApprovalAllowAlways:
				replyToServer(msg, map[string]any{
					"decision": "allow",
					"scope":    "session",
					"remember": true,
				})
			case ApprovalAllowOnce:
				replyToServer(msg, map[string]any{
					"decision": "allow",
				})
			default:
				replyToServer(msg, map[string]any{
					"decision": "deny",
					"reason":   "Denied by user",
				})
			}
		case <-runCtx.Done():
			permMu.Lock()
			delete(pendingPerms, apID)
			permMu.Unlock()
			replyToServer(msg, map[string]any{
				"decision": "deny",
				"reason":   "Cancelled",
			})
		}
	}

	readerWG.Add(2)
	go func() {
		defer readerWG.Done()
		defer close(stdoutEOF)
		scanLines(stdout, func(line string) {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				return
			}
			var msg zcodeRPCMessage
			if err := json.Unmarshal([]byte(trimmed), &msg); err != nil {
				emit(Event{Kind: EventLog, Text: trimmed})
				return
			}

			// Server-to-client response matching a pending client call.
			if msg.Method == "" && len(msg.ID) > 0 {
				if idNum, ok := parseRPCNumericID(msg.ID); ok {
					rpcMu.Lock()
					ch := pendingRPC[idNum]
					delete(pendingRPC, idNum)
					rpcMu.Unlock()
					if ch != nil {
						ch <- msg
					}
				}
				return
			}

			switch msg.Method {
			case "session/event":
				handleSessionEvent(msg.Params)
			case "session/requestRuntimePreferences":
				// ZCode v0.16+ pauses session startup/execution until the host responds
				// to `session/requestRuntimePreferences`; answer immediately to prevent a 15s timeout.
				replyToServer(msg, map[string]any{
					"nativeSearchEnhancementsEnabled":      false,
					"memoryEnabled":                        false,
					"askUserQuestionAutoResolutionEnabled": false,
				})
			case "interaction/requestPermission":
				go handlePermissionRequest(msg)
			case "interaction/requestUserInput":
				if qs := ParseStructuredQuestions(msg.Params); len(qs) > 0 {
					emit(Event{Kind: EventQuestions, Questions: qs})
				}
				replyToServer(msg, map[string]any{"cancelled": true})
			case "session/lifecycle/changed":
				// Lifecycle transition notifications are informational.
			default:
				if len(msg.ID) > 0 && msg.Method != "" {
					replyToServer(msg, map[string]any{})
				}
			}
		}, func(err error) {
			select {
			case stdoutFault <- err:
			default:
			}
			emit(Event{Kind: EventError, Err: err.Error(), Outcome: TurnInterrupted})
		})
	}()

	go func() {
		defer readerWG.Done()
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

	go func() {
		defer close(done)
		defer stopWatch()

		var turnErr error
		modeID := zcodeModeID(req)

		runProtocol := func() error {
			var sid string
			if req.SessionID != "" {
				resp, err := callRPC(runCtx, "session/resume", map[string]any{
					"sessionId": req.SessionID,
				})
				if err == nil && resp.Error == nil {
					sid = firstNonEmpty(extractZCodeSessionID(resp.Result), req.SessionID)
				}
			}
			if sid == "" {
				wsPath := req.WorktreePath
				if wsPath == "" {
					wsPath, _ = os.Getwd()
				}
				resp, err := callRPC(runCtx, "session/create", map[string]any{
					"workspace": map[string]any{
						"workspacePath": wsPath,
						"workspaceKey":  wsPath,
					},
					"mode": modeID,
				})
				if err != nil {
					return fmt.Errorf("zcode session/create failed: %w", err)
				}
				if resp.Error != nil && resp.Error.Code == -32602 {
					// Fallback for ZCode versions expecting a flat string workspace/cwd.
					resp, err = callRPC(runCtx, "session/create", map[string]any{
						"workspace": wsPath,
						"cwd":       wsPath,
						"mode":      modeID,
					})
					if err != nil {
						return fmt.Errorf("zcode session/create failed: %w", err)
					}
				}
				if resp.Error != nil {
					return fmt.Errorf("zcode session/create: %s", resp.Error.Message)
				}
				sid = extractZCodeSessionID(resp.Result)
				if sid == "" {
					return fmt.Errorf("zcode session/create returned empty sessionId")
				}
			}

			sessionMu.Lock()
			sessionID = sid
			sessionMu.Unlock()
			emit(Event{Kind: EventSession, SessionID: sid})

			// Subscribe before sending so no early streaming events are missed.
			subResp, err := callRPC(runCtx, "session/subscribe", map[string]any{
				"sessionId":       sid,
				"deliveryKind":    "desktop-continuous",
				"afterSeq":        0,
				"includeSnapshot": false,
			})
			if err != nil {
				return fmt.Errorf("zcode session/subscribe failed: %w", err)
			}
			if subResp.Error != nil && subResp.Error.Code == -32602 {
				subResp, err = callRPC(runCtx, "session/subscribe", map[string]any{
					"sessionId": sid,
				})
				if err != nil {
					return fmt.Errorf("zcode session/subscribe failed: %w", err)
				}
			}
			if subResp.Error != nil {
				return fmt.Errorf("zcode session/subscribe: %s", subResp.Error.Message)
			}

			if req.SessionID != "" && modeID != "" {
				_, _ = callRPC(runCtx, "session/setMode", map[string]any{
					"sessionId": sid,
					"mode":      modeID,
				})
			}

			sendParams := map[string]any{
				"sessionId": sid,
				"content":   req.Prompt,
				"mode":      modeID,
			}
			if modelID := strings.TrimSpace(req.Model); modelID != "" {
				sel := buildZCodeModelSelection(modelID)
				sendParams["modelSelection"] = sel
				_, _ = callRPC(runCtx, "session/setModel", map[string]any{
					"sessionId":      sid,
					"modelId":        sel["modelId"],
					"modelSelection": sel,
				})
			}

			sendResp, err := callRPC(runCtx, "session/send", sendParams)
			if err != nil {
				return fmt.Errorf("zcode session/send failed: %w", err)
			}
			if sendResp.Error != nil {
				return fmt.Errorf("zcode session/send: %s", sendResp.Error.Message)
			}

			select {
			case err := <-turnDone:
				return err
			case err := <-stdoutFault:
				return err
			case <-stdoutEOF:
				select {
				case err := <-turnDone:
					return err
				default:
					return io.EOF
				}
			case <-runCtx.Done():
				return runCtx.Err()
			}
		}

		turnErr = runProtocol()

		// Terminate the persistent app-server cleanly once this turn finishes.
		closeStdin()
		waitDone := make(chan error, 1)
		go func() {
			readerWG.Wait()
			waitDone <- cmd.Wait()
		}()
		select {
		case <-waitDone:
		case <-time.After(750 * time.Millisecond):
			killProcGroup(cmd)
			<-waitDone
		}

		doneEvent := Event{Kind: EventDone}
		if runCtx.Err() != nil {
			doneEvent.Outcome = TurnCancelled
		} else if turnErr != nil && turnErr != context.Canceled {
			msg := turnErr.Error()
			if turnErr == io.EOF {
				stderrMu.Lock()
				if summary := summarizeStderr(stderrLines); summary != "" {
					msg = summary
				} else {
					msg = "zcode app-server exited before completing the turn"
				}
				stderrMu.Unlock()
			}
			emit(Event{Kind: EventError, Err: msg})
			doneEvent.Outcome = TurnFailed
		}
		emit(doneEvent)
	}()

	return NewInteractiveRunHandle(cancelAll, done, resolveApproval), nil
}

func unwrapZCodeSessionEvent(params json.RawMessage) (string, json.RawMessage) {
	if len(params) == 0 {
		return "", nil
	}
	var env struct {
		Type    string          `json:"type"`
		Payload json.RawMessage `json:"payload"`
		Event   *struct {
			Type    string          `json:"type"`
			Payload json.RawMessage `json:"payload"`
		} `json:"event"`
	}
	if json.Unmarshal(params, &env) != nil {
		return "", nil
	}
	if env.Event != nil && env.Event.Type != "" {
		return env.Event.Type, env.Event.Payload
	}
	return env.Type, env.Payload
}

func extractZCodeSessionID(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var obj struct {
		SessionID string `json:"sessionId"`
		ID        string `json:"id"`
		Session   *struct {
			ID        string `json:"id"`
			SessionID string `json:"sessionId"`
		} `json:"session"`
	}
	if json.Unmarshal(raw, &obj) != nil {
		return ""
	}
	if obj.Session != nil {
		if id := firstNonEmpty(obj.Session.SessionID, obj.Session.ID); id != "" {
			return id
		}
	}
	return firstNonEmpty(obj.SessionID, obj.ID)
}

func extractZCodeTurnError(payload json.RawMessage) string {
	if len(payload) == 0 {
		return ""
	}
	var p struct {
		Message string `json:"message"`
		Reason  string `json:"reason"`
		Error   *struct {
			Message string `json:"message"`
			Code    any    `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(payload, &p) != nil {
		return ""
	}
	if p.Error != nil && strings.TrimSpace(p.Error.Message) != "" {
		return strings.TrimSpace(p.Error.Message)
	}
	return strings.TrimSpace(firstNonEmpty(p.Message, p.Reason))
}

func buildZCodeModelSelection(modelID string) map[string]any {
	modelID = strings.TrimSpace(modelID)
	if prov, id, ok := strings.Cut(modelID, "::"); ok && strings.TrimSpace(prov) != "" && strings.TrimSpace(id) != "" {
		return map[string]any{
			"providerId": strings.TrimSpace(prov),
			"modelId":    strings.TrimSpace(id),
		}
	}
	return map[string]any{
		"modelId": modelID,
	}
}

func normalizeZCodeToolJSON(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	// Tool arguments in streaming events are sometimes JSON-encoded strings (`"{\"command\":\"ls\"}"`).
	if strings.HasPrefix(trimmed, `"`) {
		if unquoted, err := strconv.Unquote(trimmed); err == nil {
			u := strings.TrimSpace(unquoted)
			if strings.HasPrefix(u, "{") || strings.HasPrefix(u, "[") {
				return json.RawMessage(u)
			}
		}
	}
	return raw
}
