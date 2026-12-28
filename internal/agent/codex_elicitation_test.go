package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHelperCodexElicitationServer(t *testing.T) {
	if os.Getenv("COVE_TEST_CODEX_ELICITATION") != "1" {
		return
	}
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	write := func(v any) {
		b, _ := json.Marshal(v)
		_, _ = fmt.Fprintln(os.Stdout, string(b))
	}

	readReply := func(wantID int64) codexRPCMessage {
		for sc.Scan() {
			var r codexRPCMessage
			if json.Unmarshal([]byte(sc.Text()), &r) == nil {
				if idNum, ok := parseRPCNumericID(r.ID); ok && idNum == wantID {
					return r
				}
			}
		}
		return codexRPCMessage{}
	}

	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var msg codexRPCMessage
		if json.Unmarshal([]byte(line), &msg) != nil {
			continue
		}
		switch msg.Method {
		case "initialize":
			write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})
		case "thread/start":
			write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"thread": map[string]any{"id": "codex-elicit-1"}}})
		case "skills/list":
			write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"data": []any{}}})
		case "turn/start":
			write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"turn": map[string]any{"id": "turn-1"}}})
			write(map[string]any{"jsonrpc": "2.0", "method": "turn/started", "params": map[string]any{"turn": map[string]any{"id": "turn-1"}}})

			// 1. Computer Use approval with persist ["session", "always"] -> test chooses AllowAlways.
			write(map[string]any{
				"jsonrpc": "2.0",
				"id":      8001,
				"method":  "mcpServer/elicitation/request",
				"params": map[string]any{
					"threadId":   "codex-elicit-1",
					"turnId":     "turn-1",
					"serverName": "cua_repl",
					"mode":       "form",
					"message":    `Allow Computer Use to use "Sample App"?`,
					"_meta": map[string]any{
						"codex_approval_kind": "mcp_tool_call",
						"connector_id":        "computer-use",
						"connector_name":      "Computer Use",
						"persist":             []string{"session", "always"},
						"riskLevel":           "low",
						"tool_call_id":        "call-cua-1",
						"tool_name":           "get_app_state",
						"tool_params_display": []map[string]any{
							{"display_name": "App", "name": "app", "value": "Sample App"},
						},
					},
					"requestedSchema": map[string]any{"type": "object", "properties": map[string]any{}},
				},
			})
			r1 := readReply(8001)

			// 2. Session-only Computer Use approval (e.g. audio) -> test chooses AllowAlways, must persist "session" not "always".
			write(map[string]any{
				"jsonrpc": "2.0",
				"id":      8002,
				"method":  "mcpServer/elicitation/request",
				"params": map[string]any{
					"threadId":   "codex-elicit-1",
					"turnId":     "turn-1",
					"serverName": "cua_repl",
					"mode":       "form",
					"message":    "Allow Computer Use to record system audio?",
					"_meta": map[string]any{
						"codex_approval_kind": "mcp_tool_call",
						"connector_name":      "Computer Use",
						"persist":             []string{"session"},
						"riskLevel":           "high",
						"tool_name":           "start_audio_recording",
					},
					"requestedSchema": map[string]any{"type": "object", "properties": map[string]any{}},
				},
			})
			r2 := readReply(8002)

			// 3. One-shot approval with no persist -> test chooses AllowOnce.
			write(map[string]any{
				"jsonrpc": "2.0",
				"id":      8003,
				"method":  "mcpServer/elicitation/request",
				"params": map[string]any{
					"threadId":        "codex-elicit-1",
					"turnId":          "turn-1",
					"serverName":      "sample_mcp",
					"mode":            "form",
					"message":         "Run sample action?",
					"requestedSchema": map[string]any{"type": "object", "properties": map[string]any{}},
				},
			})
			r3 := readReply(8003)

			// 4. Form elicitation with schema properties -> test answers via EventQuestions.
			write(map[string]any{
				"jsonrpc": "2.0",
				"id":      8004,
				"method":  "mcpServer/elicitation/request",
				"params": map[string]any{
					"threadId":   "codex-elicit-1",
					"turnId":     "turn-1",
					"serverName": "sample_mcp",
					"mode":       "form",
					"message":    "Select environment",
					"requestedSchema": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"env": map[string]any{
								"type":  "string",
								"title": "Target environment",
								"enum":  []string{"staging", "prod"},
							},
						},
						"required": []string{"env"},
					},
				},
			})
			r4 := readReply(8004)

			// 5. URL elicitation -> test denies.
			write(map[string]any{
				"jsonrpc": "2.0",
				"id":      8005,
				"method":  "mcpServer/elicitation/request",
				"params": map[string]any{
					"threadId":      "codex-elicit-1",
					"turnId":        "turn-1",
					"serverName":    "sample_mcp",
					"mode":          "url",
					"elicitationId": "el-url-1",
					"message":       "Verify account in browser",
					"url":           "https://example.test/verify",
				},
			})
			r5 := readReply(8005)

			// 6. Unsupported elicitation mode -> client declines cleanly without JSON-RPC error.
			write(map[string]any{
				"jsonrpc": "2.0",
				"id":      8006,
				"method":  "mcpServer/elicitation/request",
				"params": map[string]any{
					"threadId":    "codex-elicit-1",
					"turnId":      "turn-1",
					"serverName":  "sample_mcp",
					"mode":        "openai/userVerification",
					"challenge":   "synthetic-challenge",
					"title":       "Verify device",
					"description": "Biometric check",
				},
			})
			r6 := readReply(8006)

			// 7. Large (>4 MiB) mcpToolCall completion payload simulating a Retina Computer Use screenshot.
			largePayload := strings.Repeat("A", defaultAgentLineLimit+1024)
			write(map[string]any{
				"jsonrpc": "2.0",
				"method":  "item/completed",
				"params": map[string]any{
					"item": map[string]any{
						"id":        "call-cua-big",
						"type":      "mcpToolCall",
						"server":    "cua_repl",
						"tool":      "js",
						"status":    "completed",
						"arguments": map[string]any{"code": "await cua.getState();", "title": "Inspecting desktop layout"},
						"result": map[string]any{
							"content": []map[string]any{
								{"type": "text", "text": largePayload},
							},
						},
					},
				},
			})

			summary := fmt.Sprintf("r1=%s|r2=%s|r3=%s|r4=%s|r5=%s|r6=%s",
				strings.TrimSpace(string(r1.Result)),
				strings.TrimSpace(string(r2.Result)),
				strings.TrimSpace(string(r3.Result)),
				strings.TrimSpace(string(r4.Result)),
				strings.TrimSpace(string(r5.Result)),
				strings.TrimSpace(string(r6.Result)),
			)
			write(map[string]any{
				"jsonrpc": "2.0",
				"method":  "item/agentMessage/delta",
				"params":  map[string]any{"itemId": "m-elicit", "delta": summary},
			})
			write(map[string]any{
				"jsonrpc": "2.0",
				"method":  "turn/completed",
				"params":  map[string]any{"turn": map[string]any{"id": "turn-1", "status": "completed"}},
			})
		}
	}
}

func TestCodexAppServerMCPElicitationAndLargePayload(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	t.Setenv("COVE_TEST_CODEX_ELICITATION", "1")

	var (
		mu        sync.Mutex
		approvals []Event
		toolEnds  []Event
		gotText   string
		gotErrs   []string
		handle    *RunHandle
	)
	handleReady := make(chan struct{})

	h, err := startCodexAppServerWithArgs(
		context.Background(),
		exe,
		[]string{"-test.run=^TestHelperCodexElicitationServer$"},
		RunRequest{
			Provider:     ProviderCodex,
			WorktreePath: t.TempDir(),
			Prompt:       "Use Sample App",
			Mode:         ModeCodexWorkspaceWrite,
		},
		func(ev Event) {
			mu.Lock()
			switch ev.Kind {
			case EventApproval:
				approvals = append(approvals, ev)
				idx := len(approvals)
				apID := ev.ApprovalID
				mu.Unlock()
				go func() {
					<-handleReady
					switch idx {
					case 1, 2:
						handle.ResolveApproval(apID, ApprovalAllowAlways)
					case 3:
						handle.ResolveApproval(apID, ApprovalAllowOnce)
					case 4:
						handle.ResolveApproval(apID, ApprovalDeny)
					}
				}()
				return
			case EventQuestions:
				req := ev.QuestionRequest
				mu.Unlock()
				if req == nil || !req.Reply([]QuestionAnswer{{Selected: []int{0}}}) {
					t.Errorf("failed to reply to MCP form elicitation question")
				}
				return
			case EventToolEnd:
				toolEnds = append(toolEnds, ev)
			case EventText:
				gotText += ev.Text
			case EventError:
				gotErrs = append(gotErrs, ev.Err)
			}
			mu.Unlock()
		},
	)
	if err != nil {
		t.Fatalf("startCodexAppServerWithArgs: %v", err)
	}
	handle = h
	close(handleReady)

	select {
	case <-h.Done():
	case <-time.After(10 * time.Second):
		h.Cancel()
		t.Fatal("timed out waiting for Codex elicitation turn")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(gotErrs) > 0 {
		t.Fatalf("unexpected error events: %v", gotErrs)
	}
	if len(approvals) != 4 {
		t.Fatalf("expected 4 approval events, got %d: %+v", len(approvals), approvals)
	}

	// Verify Computer Use approval metadata & options.
	ap1 := approvals[0]
	if ap1.ToolID != "call-cua-1" || ap1.ApprovalRisk != "low" || !strings.Contains(ap1.ApprovalHeadline, "Sample App") {
		t.Fatalf("unexpected first approval event: %+v", ap1)
	}
	if !slices.Equal(ap1.ApprovalOptions, []ApprovalDecision{ApprovalDeny, ApprovalAllowOnce, ApprovalAllowAlways}) {
		t.Fatalf("expected Always option when persist is advertised, got %v", ap1.ApprovalOptions)
	}
	var sawAppParam bool
	for _, p := range ap1.ApprovalParams {
		if p.Key == "App" && p.Value == "Sample App" {
			sawAppParam = true
		}
	}
	if !sawAppParam {
		t.Fatalf("expected tool_params_display App=Sample App in params, got %+v", ap1.ApprovalParams)
	}

	// Verify session-only approval risk & options.
	ap2 := approvals[1]
	if ap2.ApprovalRisk != "high" || !slices.Contains(ap2.ApprovalOptions, ApprovalAllowAlways) {
		t.Fatalf("unexpected second approval event: %+v", ap2)
	}

	// Verify one-shot approval omits ApprovalAllowAlways when persist is not advertised.
	ap3 := approvals[2]
	if slices.Contains(ap3.ApprovalOptions, ApprovalAllowAlways) {
		t.Fatalf("expected ApprovalAllowAlways omitted when persist is absent, got %v", ap3.ApprovalOptions)
	}

	// Verify URL elicitation includes URL param and omits ApprovalAllowAlways.
	ap4 := approvals[3]
	var sawURLParam bool
	for _, p := range ap4.ApprovalParams {
		if p.Key == "URL" && p.Value == "https://example.test/verify" {
			sawURLParam = true
		}
	}
	if !sawURLParam || slices.Contains(ap4.ApprovalOptions, ApprovalAllowAlways) {
		t.Fatalf("unexpected URL approval event: %+v", ap4)
	}

	// Verify exact JSON-RPC responses received by the mock server.
	parts := strings.Split(gotText, "|")
	if len(parts) != 6 {
		t.Fatalf("unexpected summary text: %q", gotText)
	}
	checkJSON := func(part, prefix string) map[string]any {
		t.Helper()
		raw, ok := strings.CutPrefix(part, prefix)
		if !ok {
			t.Fatalf("missing prefix %q in %q", prefix, part)
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatalf("invalid JSON for %s (%q): %v", prefix, raw, err)
		}
		return out
	}

	m1 := checkJSON(parts[0], "r1=")
	if m1["action"] != "accept" {
		t.Fatalf("r1 action = %v, want accept", m1["action"])
	}
	if meta, _ := m1["_meta"].(map[string]any); meta["persist"] != "always" {
		t.Fatalf("r1 _meta = %v, want persist=always", m1["_meta"])
	}
	if _, ok := m1["content"].(map[string]any); !ok {
		t.Fatalf("r1 content = %#v, want empty object", m1["content"])
	}

	m2 := checkJSON(parts[1], "r2=")
	if meta, _ := m2["_meta"].(map[string]any); meta["persist"] != "session" {
		t.Fatalf("r2 _meta = %v, want persist=session (never always when disallowed)", m2["_meta"])
	}

	m3 := checkJSON(parts[2], "r3=")
	if m3["action"] != "accept" {
		t.Fatalf("r3 action = %v, want accept", m3["action"])
	}
	if _, hasMeta := m3["_meta"]; hasMeta {
		t.Fatalf("r3 should not send _meta on AllowOnce: %v", m3)
	}

	m4 := checkJSON(parts[3], "r4=")
	if m4["action"] != "accept" {
		t.Fatalf("r4 action = %v, want accept", m4["action"])
	}
	if content, _ := m4["content"].(map[string]any); content["env"] != "staging" {
		t.Fatalf("r4 content = %v, want env=staging", m4["content"])
	}

	m5 := checkJSON(parts[4], "r5=")
	if m5["action"] != "decline" {
		t.Fatalf("r5 action = %v, want decline", m5["action"])
	}

	m6 := checkJSON(parts[5], "r6=")
	if m6["action"] != "decline" {
		t.Fatalf("r6 unsupported mode action = %v, want decline", m6["action"])
	}

	// Verify >4 MiB tool completion payload was parsed cleanly with its title summary.
	if len(toolEnds) != 1 {
		t.Fatalf("expected 1 large mcpToolCall completion, got %d", len(toolEnds))
	}
	if toolEnds[0].ToolSummary != "Inspecting desktop layout" {
		t.Fatalf("expected MCP tool title summary, got %q", toolEnds[0].ToolSummary)
	}
}

func TestParseCodexElicitationEdgeCases(t *testing.T) {
	// String persist ("always" / "session") must parse the same as array persist.
	pAlways := parseCodexElicitation(json.RawMessage(`{"serverName":"cua_repl","mode":"form","message":"Allow sample?","_meta":{"persist":"always"},"requestedSchema":{"type":"object","properties":{}}}`))
	if pAlways.kind != codexElicitationApproval || pAlways.alwaysPersist != "always" {
		t.Fatalf("string persist=always failed: %+v", pAlways)
	}
	pSession := parseCodexElicitation(json.RawMessage(`{"serverName":"cua_repl","mode":"form","message":"Allow sample?","_meta":{"persist":"session"},"requestedSchema":{"type":"object","properties":{}}}`))
	if pSession.kind != codexElicitationApproval || pSession.alwaysPersist != "session" {
		t.Fatalf("string persist=session failed: %+v", pSession)
	}

	// URL mode accept must not include a form content object.
	urlResp := codexElicitationApprovalResponse(ApprovalAllowOnce, "", false)
	if urlResp["action"] != "accept" {
		t.Fatalf("unexpected URL accept response: %v", urlResp)
	}
	if _, hasContent := urlResp["content"]; hasContent {
		t.Fatalf("URL accept response must omit content: %v", urlResp)
	}

	// Unsupported nested object schema must decline cleanly instead of emitting empty questions.
	nested := parseCodexElicitation(json.RawMessage(`{"serverName":"sample","mode":"form","message":"Nested","requestedSchema":{"type":"object","properties":{"nested":{"type":"object"}}}}`))
	if nested.kind != codexElicitationDecline {
		t.Fatalf("expected unsupported nested schema to decline, got %+v", nested)
	}

	// Form elicitation dismiss (nil answers) produces decline.
	form := parseCodexElicitation(json.RawMessage(`{"serverName":"sample","mode":"form","message":"Enter token","requestedSchema":{"type":"object","properties":{"label":{"type":"string","title":"Label"}},"required":["label"]}}`))
	if form.kind != codexElicitationForm || form.prepareForm == nil {
		t.Fatalf("expected form elicitation, got %+v", form)
	}
	res, ok := form.prepareForm(nil)
	if !ok {
		t.Fatal("expected nil answers to produce decline response")
	}
	if m, _ := res.(map[string]any); m["action"] != "decline" {
		t.Fatalf("unexpected form dismiss response: %#v", res)
	}
}
