package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestZCodeAppServerTurnStreamingToolsAndApproval(t *testing.T) {
	workDir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	t.Setenv("COVE_TEST_ZCODE_HELPER", "1")
	t.Setenv("COVE_TEST_ZCODE_SCENARIO", "full_turn")

	var (
		mu       sync.Mutex
		events   []Event
		approved bool
		handle   *RunHandle
	)
	handleReady := make(chan struct{})

	h, err := startZCodeAppServerWithArgs(
		context.Background(),
		exe,
		[]string{"-test.run=^TestHelperZCodeServer$"},
		RunRequest{
			Provider:     ProviderZCode,
			WorktreePath: workDir,
			Prompt:       "Inspect workspace and run go test",
			Model:        "account:zai::GLM-5.3",
			Mode:         ModeZCodeBuild,
		},
		func(ev Event) {
			mu.Lock()
			events = append(events, ev)
			needApprove := ev.Kind == EventApproval && !approved
			if needApprove {
				approved = true
			}
			mu.Unlock()
			if needApprove {
				go func(apID string) {
					<-handleReady
					if !handle.ResolveApproval(apID, ApprovalAllowOnce) {
						t.Errorf("ResolveApproval(%q) returned false", apID)
					}
				}(ev.ApprovalID)
			}
		},
	)
	if err != nil {
		t.Fatalf("startZCodeAppServerWithArgs: %v", err)
	}
	handle = h
	close(handleReady)

	select {
	case <-h.Done():
	case <-time.After(10 * time.Second):
		h.Cancel()
		t.Fatal("timed out waiting for ZCode turn to complete")
	}

	mu.Lock()
	defer mu.Unlock()

	var (
		gotSession   string
		gotThinking  strings.Builder
		gotText      strings.Builder
		gotApproval  *Event
		gotToolStart *Event
		gotToolEnd   *Event
		gotUsage     *UsageStats
		gotCompleted bool
		gotDone      bool
	)
	for i := range events {
		ev := events[i]
		switch ev.Kind {
		case EventSession:
			gotSession = ev.SessionID
		case EventThinking:
			gotThinking.WriteString(ev.Text)
		case EventText:
			gotText.WriteString(ev.Text)
		case EventApproval:
			cp := ev
			gotApproval = &cp
		case EventToolStart:
			cp := ev
			gotToolStart = &cp
		case EventToolEnd:
			cp := ev
			gotToolEnd = &cp
		case EventUsage:
			gotUsage = ev.Usage
		case EventTurnCompleted:
			gotCompleted = true
		case EventDone:
			gotDone = true
		case EventError:
			t.Fatalf("unexpected EventError: %s", ev.Err)
		}
	}

	if gotSession != "sess_zcode_001" {
		t.Fatalf("expected session sess_zcode_001, got %q", gotSession)
	}
	if !strings.Contains(gotThinking.String(), "Planning shell check") {
		t.Fatalf("expected streamed thinking text, got %q", gotThinking.String())
	}
	if gotApproval == nil || gotApproval.ApprovalHeadline != "go test ./..." {
		t.Fatalf("expected approval event for go test ./..., got %+v", gotApproval)
	}
	if gotToolStart == nil || gotToolStart.ToolID != "tc-1" || gotToolStart.ToolAction != ToolActionCommand {
		t.Fatalf("expected command ToolStart tc-1, got %+v", gotToolStart)
	}
	if gotToolEnd == nil || gotToolEnd.ToolID != "tc-1" || gotToolEnd.ToolError {
		t.Fatalf("expected clean ToolEnd tc-1, got %+v", gotToolEnd)
	}
	if gotToolEnd.ToolExitCode == nil || *gotToolEnd.ToolExitCode != 0 {
		t.Fatalf("expected exit code 0, got %v", gotToolEnd.ToolExitCode)
	}
	if !strings.Contains(gotText.String(), "mode=build") || !strings.Contains(gotText.String(), "model=GLM-5.3") || !strings.Contains(gotText.String(), "decision=allow") {
		t.Fatalf("unexpected response text: %q", gotText.String())
	}
	if gotUsage == nil || gotUsage.TotalTokens != 320 || gotUsage.InputTokens != 240 || gotUsage.OutputTokens != 80 {
		t.Fatalf("unexpected usage stats: %+v", gotUsage)
	}
	if !gotCompleted || !gotDone {
		t.Fatalf("expected EventTurnCompleted=%v and EventDone=%v", gotCompleted, gotDone)
	}
}

func TestZCodeAppServerResumeAndLegacyFallback(t *testing.T) {
	workDir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	t.Setenv("COVE_TEST_ZCODE_HELPER", "1")
	t.Setenv("COVE_TEST_ZCODE_SCENARIO", "legacy_resume")

	var (
		mu     sync.Mutex
		events []Event
	)
	h, err := startZCodeAppServerWithArgs(
		context.Background(),
		exe,
		[]string{"-test.run=^TestHelperZCodeServer$"},
		RunRequest{
			Provider:     ProviderZCode,
			WorktreePath: workDir,
			SessionID:    "sess_existing_42",
			Prompt:       "Continue work",
			Mode:         ModeZCodePlan,
		},
		func(ev Event) {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
		},
	)
	if err != nil {
		t.Fatalf("startZCodeAppServerWithArgs: %v", err)
	}
	select {
	case <-h.Done():
	case <-time.After(10 * time.Second):
		h.Cancel()
		t.Fatal("timed out waiting for resumed ZCode turn")
	}

	mu.Lock()
	defer mu.Unlock()
	var gotSession string
	var gotText strings.Builder
	for _, ev := range events {
		if ev.Kind == EventError {
			t.Fatalf("unexpected error: %s", ev.Err)
		}
		if ev.Kind == EventSession {
			gotSession = ev.SessionID
		}
		if ev.Kind == EventText {
			gotText.WriteString(ev.Text)
		}
	}
	if gotSession != "sess_existing_42" {
		t.Fatalf("expected resumed session sess_existing_42, got %q", gotSession)
	}
	if !strings.Contains(gotText.String(), "resumed=sess_existing_42") || !strings.Contains(gotText.String(), "legacy_sub=1") {
		t.Fatalf("expected legacy fallback + resume echo, got %q", gotText.String())
	}
}

func TestZCodeAppServerTurnFailedAndCancel(t *testing.T) {
	workDir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	t.Run("turn_failed", func(t *testing.T) {
		t.Setenv("COVE_TEST_ZCODE_HELPER", "1")
		t.Setenv("COVE_TEST_ZCODE_SCENARIO", "turn_failed")

		var (
			mu     sync.Mutex
			events []Event
		)
		h, err := startZCodeAppServerWithArgs(
			context.Background(),
			exe,
			[]string{"-test.run=^TestHelperZCodeServer$"},
			RunRequest{
				Provider:     ProviderZCode,
				WorktreePath: workDir,
				Prompt:       "Trigger provider error",
			},
			func(ev Event) {
				mu.Lock()
				events = append(events, ev)
				mu.Unlock()
			},
		)
		if err != nil {
			t.Fatalf("startZCodeAppServerWithArgs: %v", err)
		}
		select {
		case <-h.Done():
		case <-time.After(10 * time.Second):
			h.Cancel()
			t.Fatal("timed out waiting for failed ZCode turn")
		}

		mu.Lock()
		defer mu.Unlock()
		var gotErr string
		var outcome TurnOutcome
		for _, ev := range events {
			if ev.Kind == EventError {
				gotErr = ev.Err
			}
			if ev.Kind == EventDone {
				outcome = ev.Outcome
			}
		}
		if !strings.Contains(gotErr, "Invalid API parameter") || outcome != TurnFailed {
			t.Fatalf("expected TurnFailed with 'Invalid API parameter', got err=%q outcome=%q", gotErr, outcome)
		}
	})

	t.Run("cancel_sends_stop", func(t *testing.T) {
		t.Setenv("COVE_TEST_ZCODE_HELPER", "1")
		t.Setenv("COVE_TEST_ZCODE_SCENARIO", "hang_until_stop")

		started := make(chan struct{}, 1)
		var (
			mu      sync.Mutex
			outcome TurnOutcome
		)
		h, err := startZCodeAppServerWithArgs(
			context.Background(),
			exe,
			[]string{"-test.run=^TestHelperZCodeServer$"},
			RunRequest{
				Provider:     ProviderZCode,
				WorktreePath: workDir,
				Prompt:       "Long running turn",
			},
			func(ev Event) {
				if ev.Kind == EventText {
					select {
					case started <- struct{}{}:
					default:
					}
				}
				if ev.Kind == EventDone {
					mu.Lock()
					outcome = ev.Outcome
					mu.Unlock()
				}
			},
		)
		if err != nil {
			t.Fatalf("startZCodeAppServerWithArgs: %v", err)
		}
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			h.Cancel()
			t.Fatal("timed out waiting for initial chunk")
		}
		h.Cancel()
		select {
		case <-h.Done():
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for cancelled ZCode turn to exit")
		}
		mu.Lock()
		defer mu.Unlock()
		if outcome != TurnCancelled {
			t.Fatalf("expected TurnCancelled, got %q", outcome)
		}
	})
}

func TestZCodeModesPermissionsAndNormalization(t *testing.T) {
	choices := PermissionChoices(ProviderZCode)
	if len(choices) != 5 {
		t.Fatalf("expected 5 ZCode permission modes, got %d", len(choices))
	}
	if DefaultPermissionMode(ProviderZCode) != ModeZCodeBuild {
		t.Fatalf("expected default ZCode mode build, got %q", DefaultPermissionMode(ProviderZCode))
	}

	cases := []struct {
		in   PermissionMode
		want PermissionMode
	}{
		{ModeZCodeBuild, ModeZCodeBuild},
		{ModeZCodeEdit, ModeZCodeEdit},
		{ModeZCodePlan, ModeZCodePlan},
		{ModeZCodeGuarded, ModeZCodeGuarded},
		{ModeZCodeYolo, ModeZCodeYolo},
		{ModeAsk, ModeZCodeGuarded},
		{ModePlan, ModeZCodePlan},
		{ModeClaudeAcceptEdits, ModeZCodeEdit},
		{ModeClaudeBypass, ModeZCodeYolo},
		{ModeAuto, ModeZCodeBuild},
	}
	for _, tc := range cases {
		if got := NormalizePermissionMode(ProviderZCode, tc.in); got != tc.want {
			t.Errorf("NormalizePermissionMode(zcode, %q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	// Cross-provider reverse normalization from ZCode modes into Claude.
	if got := NormalizePermissionMode(ProviderClaude, ModeZCodeGuarded); got != ModeClaudeManual {
		t.Errorf("expected guarded -> manual for Claude, got %q", got)
	}
	if got := NormalizePermissionMode(ProviderClaude, ModeZCodeEdit); got != ModeClaudeAcceptEdits {
		t.Errorf("expected edit -> acceptEdits for Claude, got %q", got)
	}
}

func TestZCodeConfigModelsDiscovery(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ZCODE_HOME", home)

	v2Dir := filepath.Join(home, "v2")
	if err := os.MkdirAll(v2Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := `{
  "schemaVersion": 1,
  "config": {
    "defaultModelSelection": {
      "providerId": "account:zai-coding-plan",
      "modelId": "GLM-5.3"
    },
    "providerConfigRules": {
      "providerRules": [
        {
          "providerId": "custom-openai",
          "config": {
            "personalModelIds": ["glm-5.3-custom", "GLM-5.3-Flash"]
          }
        }
      ]
    }
  }
}`
	if err := os.WriteFile(filepath.Join(v2Dir, "provider_config.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	models, err := FetchZCodeModels()
	if err != nil {
		t.Fatalf("FetchZCodeModels: %v", err)
	}
	if len(models) < 4 {
		t.Fatalf("expected user + default ZCode models, got %+v", models)
	}
	if models[0].ID != "" {
		t.Fatalf("expected Default (CLI) first, got %+v", models[0])
	}
	if models[1].ID != "account:zai-coding-plan::GLM-5.3" || models[1].Label != "GLM-5.3" {
		t.Fatalf("expected configured default selection first, got %+v", models[1])
	}
	if models[2].ID != "custom-openai::glm-5.3-custom" || models[2].IconKind != "zcode" {
		t.Fatalf("expected personal model second, got %+v", models[2])
	}
}

func TestZCodeInteractiveCommand(t *testing.T) {
	spec, err := BuildInteractiveCommand(RunRequest{
		Provider:     ProviderZCode,
		WorktreePath: "/tmp/demo-wt",
		SessionID:    "sess_abc123",
		Model:        "account:zai::GLM-5.3-Flash",
		Mode:         ModeZCodeGuarded,
	}, false)
	if err != nil {
		t.Fatalf("BuildInteractiveCommand: %v", err)
	}
	want := "zcode --cwd /tmp/demo-wt --resume sess_abc123 --model GLM-5.3-Flash --mode guarded"
	if spec.Display != want {
		t.Fatalf("Display = %q, want %q", spec.Display, want)
	}
}

func TestZCodeCLIUpdater(t *testing.T) {
	if m := DetectInstallMethod("/Applications/ZCode.app/Contents/Resources/glm/zcode.cjs"); m != InstallMethodNative {
		t.Fatalf("expected InstallMethodNative for ZCode.app bundle, got %q", m)
	}

	fakeLook := func(bin string) (string, error) {
		return "/usr/local/bin/" + bin, nil
	}
	plan, err := ResolveUpdatePlan(ProviderZCode, "/usr/local/lib/node_modules/zcode-app-cli/bin/zcode", InstallMethodNpm, fakeLook)
	if err != nil {
		t.Fatalf("ResolveUpdatePlan npm: %v", err)
	}
	if plan.DisplayCommand != "npm install -g zcode-app-cli@latest" {
		t.Fatalf("unexpected npm plan: %q", plan.DisplayCommand)
	}

	planOfficial, err := ResolveUpdatePlan(ProviderZCode, "/usr/local/lib/node_modules/@zhipu/zcode/bin/zcode", InstallMethodNpm, fakeLook)
	if err != nil {
		t.Fatalf("ResolveUpdatePlan @zhipu/zcode: %v", err)
	}
	if planOfficial.DisplayCommand != "npm install -g @zhipu/zcode@latest" {
		t.Fatalf("unexpected official npm plan: %q", planOfficial.DisplayCommand)
	}

	planBrew, err := ResolveUpdatePlan(ProviderZCode, "/opt/homebrew/Caskroom/zcode/0.16.0/zcode", InstallMethodHomebrewCask, fakeLook)
	if err != nil {
		t.Fatalf("ResolveUpdatePlan brew: %v", err)
	}
	if planBrew.DisplayCommand != "brew upgrade --cask zcode" {
		t.Fatalf("unexpected brew cask plan: %q", planBrew.DisplayCommand)
	}

	upd := NewCLIUpdater()
	upd.HTTPClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/repos/zai-org/ZCode/releases/latest" {
				return jsonResponse(http.StatusOK, `{"tag_name":"v0.16.4","html_url":"https://github.com/zai-org/ZCode/releases/tag/v0.16.4"}`), nil
			}
			return jsonResponse(http.StatusNotFound, `{}`), nil
		}),
	}
	ver, relURL, err := upd.CheckLatestVersion(context.Background(), ProviderZCode, "0.16.0")
	if err != nil {
		t.Fatalf("CheckLatestVersion (GitHub): %v", err)
	}
	if ver != "0.16.4" || !strings.Contains(relURL, "v0.16.4") {
		t.Fatalf("unexpected latest version: ver=%q url=%q", ver, relURL)
	}

	// Fallback to npm zcode-app-cli when GitHub releases endpoint fails.
	updFallback := NewCLIUpdater()
	updFallback.HTTPClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/zcode-app-cli/latest" {
				return jsonResponse(http.StatusOK, `{"version":"0.16.5"}`), nil
			}
			return jsonResponse(http.StatusServiceUnavailable, `{}`), nil
		}),
	}
	ver2, _, err := updFallback.CheckLatestVersion(context.Background(), ProviderZCode, "0.16.0")
	if err != nil {
		t.Fatalf("CheckLatestVersion (npm fallback): %v", err)
	}
	if ver2 != "0.16.5" {
		t.Fatalf("expected npm fallback version 0.16.5, got %q", ver2)
	}
}

// TestHelperZCodeServer is a synthetic subprocess implementing ZCode's
// `app-server --stdio` NDJSON protocol for hermetic tests.
func TestHelperZCodeServer(t *testing.T) {
	if os.Getenv("COVE_TEST_ZCODE_HELPER") != "1" {
		return
	}
	scenario := os.Getenv("COVE_TEST_ZCODE_SCENARIO")
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)

	writeObj := func(v any) {
		b, _ := json.Marshal(v)
		_, _ = fmt.Fprintln(os.Stdout, string(b))
	}

	var (
		sessionID     = "sess_zcode_001"
		selectedModel string
		selectedMode  string
		legacySub     bool
	)

	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var raw map[string]any
		if json.Unmarshal([]byte(line), &raw) != nil {
			continue
		}
		// Enforce ZCode v0.16+ strict schema: requests must NOT include "jsonrpc".
		if _, hasJSONRPC := raw["jsonrpc"]; hasJSONRPC {
			if id, ok := raw["id"]; ok {
				writeObj(map[string]any{
					"id":    id,
					"error": map[string]any{"code": -32600, "message": "jsonrpc field rejected by strict schema"},
				})
			}
			continue
		}

		method, _ := raw["method"].(string)
		id := raw["id"]
		params, _ := raw["params"].(map[string]any)

		switch method {
		case "session/create":
			if m, ok := params["mode"].(string); ok {
				selectedMode = m
			}
			if scenario == "full_turn" {
				// Trigger reverse request for runtime preferences during session/create.
				writeObj(map[string]any{
					"id":     "srv-pref-1",
					"method": "session/requestRuntimePreferences",
					"params": map[string]any{"scope": "runtime-materialization"},
				})
				if !sc.Scan() {
					os.Exit(1)
				}
				var prefResp map[string]any
				_ = json.Unmarshal([]byte(sc.Text()), &prefResp)
				if _, hasJ := prefResp["jsonrpc"]; hasJ {
					writeObj(map[string]any{
						"id":    id,
						"error": map[string]any{"code": -32600, "message": "unexpected jsonrpc in preference reply"},
					})
					os.Exit(0)
				}
			}
			writeObj(map[string]any{
				"id":     id,
				"result": map[string]any{"sessionId": sessionID},
			})

		case "session/resume":
			if sid, ok := params["sessionId"].(string); ok && sid != "" {
				sessionID = sid
			}
			writeObj(map[string]any{
				"id":     id,
				"result": map[string]any{"sessionId": sessionID},
			})

		case "session/subscribe":
			if scenario == "legacy_resume" {
				if _, hasDK := params["deliveryKind"]; hasDK {
					writeObj(map[string]any{
						"id":    id,
						"error": map[string]any{"code": -32602, "message": "unknown deliveryKind"},
					})
					continue
				}
				legacySub = true
			}
			writeObj(map[string]any{
				"id":     id,
				"result": map[string]any{"subscribed": true},
			})

		case "session/setMode":
			if m, ok := params["mode"].(string); ok {
				selectedMode = m
			}
			writeObj(map[string]any{"id": id, "result": map[string]any{}})

		case "session/setModel":
			if m, ok := params["modelId"].(string); ok {
				selectedModel = m
			}
			writeObj(map[string]any{"id": id, "result": map[string]any{}})

		case "session/send":
			if m, ok := params["mode"].(string); ok && m != "" {
				selectedMode = m
			}
			if sel, ok := params["modelSelection"].(map[string]any); ok {
				if mid, ok := sel["modelId"].(string); ok && mid != "" {
					selectedModel = mid
				}
			}
			writeObj(map[string]any{"id": id, "result": map[string]any{"accepted": true}})

			switch scenario {
			case "full_turn":
				writeObj(map[string]any{
					"method": "session/event",
					"params": map[string]any{
						"sessionId": sessionID,
						"seq":       1,
						"type":      "model.streaming",
						"payload": map[string]any{
							"kind":  "reasoning_delta",
							"delta": "Planning shell check",
						},
					},
				})
				writeObj(map[string]any{
					"method": "session/event",
					"params": map[string]any{
						"sessionId": sessionID,
						"seq":       2,
						"type":      "model.streaming",
						"payload": map[string]any{
							"kind":       "tool_call",
							"toolCallId": "tc-1",
							"name":       "Bash",
							"arguments":  map[string]any{"command": "go test ./..."},
						},
					},
				})
				// Ask host for interactive permission approval.
				writeObj(map[string]any{
					"id":     "srv-perm-1",
					"method": "interaction/requestPermission",
					"params": map[string]any{
						"sessionId":   sessionID,
						"tool":        "Bash",
						"title":       "Execute shell command",
						"description": "Run go test ./...",
						"riskLevel":   "high",
						"input":       map[string]any{"command": "go test ./..."},
					},
				})
				decision := "unknown"
				if sc.Scan() {
					var permResp struct {
						Result struct {
							Decision string `json:"decision"`
						} `json:"result"`
					}
					_ = json.Unmarshal([]byte(sc.Text()), &permResp)
					decision = permResp.Result.Decision
				}
				writeObj(map[string]any{
					"method": "session/event",
					"params": map[string]any{
						"sessionId": sessionID,
						"seq":       3,
						"type":      "tool.updated",
						"payload": map[string]any{
							"toolCallId": "tc-1",
							"toolName":   "Bash",
							"kind":       "result",
							"output":     map[string]any{"stdout": "PASS\nok cove/internal/agent 0.1s", "exitCode": 0},
							"durationMs": 420,
						},
					},
				})
				writeObj(map[string]any{
					"method": "session/event",
					"params": map[string]any{
						"sessionId": sessionID,
						"seq":       4,
						"type":      "model.streaming",
						"payload": map[string]any{
							"kind":  "text_delta",
							"delta": fmt.Sprintf("Done (mode=%s model=%s decision=%s)", selectedMode, selectedModel, decision),
						},
					},
				})
				writeObj(map[string]any{
					"method": "session/event",
					"params": map[string]any{
						"sessionId": sessionID,
						"seq":       5,
						"type":      "turn.completed",
						"payload": map[string]any{
							"outcome": "done",
							"usage": map[string]any{
								"inputTokens":  240,
								"outputTokens": 80,
								"totalTokens":  320,
							},
						},
					},
				})

			case "legacy_resume":
				subFlag := 0
				if legacySub {
					subFlag = 1
				}
				writeObj(map[string]any{
					"method": "session/event",
					"params": map[string]any{
						"sessionId": sessionID,
						"type":      "model.streaming",
						"payload": map[string]any{
							"kind":  "text_delta",
							"delta": fmt.Sprintf("resumed=%s mode=%s legacy_sub=%d", sessionID, selectedMode, subFlag),
						},
					},
				})
				writeObj(map[string]any{
					"method": "session/event",
					"params": map[string]any{
						"sessionId": sessionID,
						"type":      "turn.completed",
						"payload":   map[string]any{"outcome": "done"},
					},
				})

			case "turn_failed":
				writeObj(map[string]any{
					"method": "session/event",
					"params": map[string]any{
						"sessionId": sessionID,
						"type":      "turn.failed",
						"payload": map[string]any{
							"reason":  "error_provider",
							"message": "Invalid API parameter",
						},
					},
				})

			case "hang_until_stop":
				writeObj(map[string]any{
					"method": "session/event",
					"params": map[string]any{
						"sessionId": sessionID,
						"type":      "model.streaming",
						"payload": map[string]any{
							"kind":  "text_delta",
							"delta": "Working...",
						},
					},
				})
			}

		case "session/stop":
			os.Exit(0)
		}
	}
	os.Exit(0)
}
