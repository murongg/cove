package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func startACPSessionFixture(t *testing.T, provider Provider, scenario string) (string, string) {
	t.Helper()
	binDir, worktree := t.TempDir(), t.TempDir()
	bin := BinaryName(provider)
	installFixtureACPBinary(t, binDir, bin)
	t.Setenv("PATH", binDir)
	t.Setenv("COVE_TEST_ACP_BINARY", bin)
	t.Setenv("COVE_TEST_ACP_WORKTREE", worktree)
	t.Setenv("COVE_TEST_ACP_SCENARIO", "session_features_"+scenario)
	path, err := ResolveCLI(bin)
	if err != nil {
		t.Fatal(err)
	}
	return path, worktree
}

func runACPSessionFixture() {
	scenario := os.Getenv("COVE_TEST_ACP_SCENARIO")
	const sid = "mock-acp-session"
	enc := json.NewEncoder(os.Stdout)
	reply := func(id json.RawMessage, result any) {
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
	update := func(sessionID string, payload map[string]any) {
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": sessionID, "update": payload}})
	}
	text := func(sessionID, kind, value string) {
		update(sessionID, map[string]any{"sessionUpdate": kind, "content": map[string]any{"type": "text", "text": value}})
	}
	sc := bufio.NewScanner(os.Stdin)
	var promptID json.RawMessage
	isHistory := scenario == "session_features_history"
	isConfig := scenario == "session_features_config"
	mode, model, window := "default", "mock/short", ""
	configOptions := func() []map[string]any {
		opts := []map[string]any{
			{"id": "mode", "category": "mode", "currentValue": mode},
			{"id": "model", "category": "model", "currentValue": model},
		}
		if model == "mock/long" {
			opts = append(opts, map[string]any{
				"id": "context_window", "type": "select", "currentValue": window,
				"options": []map[string]string{{"value": "200000", "name": "200K"}, {"value": "1000000", "name": "1M"}},
			})
		}
		return opts
	}
	for sc.Scan() {
		var req acpMessage
		if json.Unmarshal(sc.Bytes(), &req) != nil {
			return
		}
		switch req.Method {
		case "initialize":
			caps := map[string]any{"loadSession": true}
			if isHistory {
				caps["sessionCapabilities"] = map[string]any{"list": map[string]any{}}
			}
			reply(req.ID, map[string]any{
				"protocolVersion":   1,
				"agentCapabilities": caps,
				"_meta":             map[string]any{"steering": map[string]bool{"supported": scenario != "session_features_no_steering"}},
			})
		case "session/new":
			reply(req.ID, map[string]any{"sessionId": sid, "configOptions": configOptions()})
		case "session/set_config_option":
			var params struct {
				ConfigID string `json:"configId"`
				Value    string `json:"value"`
			}
			_ = json.Unmarshal(req.Params, &params)
			switch params.ConfigID {
			case "mode":
				mode = params.Value
			case "model":
				model = params.Value
				window = ""
				if model == "mock/long" {
					window = "200000"
				}
			case "context_window":
				if model != "mock/long" {
					return
				}
				window = params.Value
			}
			reply(req.ID, map[string]any{"configOptions": configOptions()})
		case "session/list":
			if !isHistory {
				return
			}
			var params struct {
				Cwd    string `json:"cwd"`
				Cursor string `json:"cursor"`
			}
			_ = json.Unmarshal(req.Params, &params)
			if params.Cwd != os.Getenv("COVE_TEST_ACP_WORKTREE") {
				return
			}
			page := map[string]any{"sessions": []map[string]any{
				{"sessionId": sid, "cwd": params.Cwd, "title": "Mock history"},
			}}
			if params.Cursor == "" {
				page["nextCursor"] = "mock-page-2"
			} else {
				page["sessions"] = []map[string]any{}
			}
			reply(req.ID, page)
		case "session/load":
			var params struct {
				SessionID string `json:"sessionId"`
				Cwd       string `json:"cwd"`
			}
			_ = json.Unmarshal(req.Params, &params)
			if !isHistory || params.SessionID != sid || params.Cwd != os.Getenv("COVE_TEST_ACP_WORKTREE") {
				return
			}
			text("mock-other-session", "user_message_chunk", "Unrelated history")
			text(sid, "user_message_chunk", "Mock question")
			text(sid, "agent_message_chunk", "Mock ")
			text(sid, "agent_message_chunk", "answer")
			reply(req.ID, map[string]any{})
		case "session/prompt":
			promptID = req.ID
			if isConfig {
				text(sid, "agent_message_chunk", "budget="+window)
				update(sid, map[string]any{"sessionUpdate": "config_option_update", "configOptions": configOptions()})
				update("mock-other-session", map[string]any{"sessionUpdate": "current_mode_update", "currentModeId": "other"})
				update(sid, map[string]any{"sessionUpdate": "current_mode_update", "currentModeId": "default"})
				reply(promptID, map[string]string{"stopReason": "end_turn"})
				continue
			}
			text(sid, "agent_message_chunk", "mock turn ready")
			if scenario == "session_features_no_steering" {
				reply(promptID, map[string]string{"stopReason": "end_turn"})
			}
		case "_session/steering":
			var params struct {
				SessionID string `json:"sessionId"`
				Prompt    []struct {
					Text string `json:"text"`
				}
			}
			_ = json.Unmarshal(req.Params, &params)
			if params.SessionID != sid || len(params.Prompt) != 1 || params.Prompt[0].Text != "Change mock target" || promptID == nil {
				reply(req.ID, map[string]string{"outcome": "failed"})
				continue
			}
			outcome := "injected"
			if scenario == "session_features_refused_steering" {
				outcome = "promptRequired"
			}
			reply(req.ID, map[string]string{"outcome": outcome})
			text(sid, "agent_message_chunk", "mock original turn continued")
			reply(promptID, map[string]string{"stopReason": "end_turn"})
		default:
			return
		}
	}
}

func TestACPCLISessionConfig(t *testing.T) {
	for _, tc := range []struct {
		provider               Provider
		model, requested, want string
	}{
		{ProviderOhMyPi, "", "", ""},
		{ProviderCodeBuddy, "mock/long", "1000000", "1000000"},
		{ProviderCodeBuddy, "mock/short", "1000000", ""},
	} {
		t.Run(string(tc.provider)+"/"+tc.model, func(t *testing.T) {
			_, cwd := startACPSessionFixture(t, tc.provider, "config")
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			runner := NewExecRunner()
			defer runner.Close()
			events := make(chan Event, 24)
			h, err := runner.Start(ctx, RunRequest{
				Provider: tc.provider, WorktreePath: cwd, ThreadID: "mock-config-thread",
				Mode: ModePlan, Prompt: "Review mock project", Model: tc.model, ContextWindow: tc.requested,
			}, func(e Event) { events <- e })
			if err != nil {
				t.Fatal(err)
			}
			defer h.Cancel()
			select {
			case <-h.Done():
			case <-ctx.Done():
				t.Fatal("fixture prompt did not finish")
			}
			close(events)
			var text string
			var sawPlan bool
			var lastMode PermissionMode
			var window *ContextWindowConfig
			for e := range events {
				switch e.Kind {
				case EventText:
					text += e.Text
				case EventSessionConfig:
					if e.SessionConfig.Mode != "" {
						lastMode = e.SessionConfig.Mode
						sawPlan = sawPlan || lastMode == ModePlan
						if lastMode == "other" {
							t.Fatal("reported settings for another session")
						}
					}
					if e.SessionConfig.ContextWindow != nil {
						window = e.SessionConfig.ContextWindow
					}
				case EventError:
					t.Fatal(e.Err)
				}
			}
			if !sawPlan || lastMode != "default" || text != "budget="+tc.want {
				t.Fatalf("saw plan=%t, last mode=%q, response=%q, want budget %q", sawPlan, lastMode, text, tc.want)
			}
			if tc.want != "" && (window == nil || window.Current != tc.want || len(window.Choices) != 2) {
				t.Fatalf("missing context options: %+v", window)
			}
		})
	}
}

func TestACPCLIHistory(t *testing.T) {
	for _, tc := range []struct {
		provider  Provider
		scenario  string
		supported bool
	}{
		{ProviderOhMyPi, "history", true},
		{ProviderCodeBuddy, "history", true},
		{ProviderCodeBuddy, "no_history", false},
	} {
		t.Run(string(tc.provider)+"/"+tc.scenario, func(t *testing.T) {
			bin, cwd := startACPSessionFixture(t, tc.provider, tc.scenario)
			runner := NewExecRunner()
			defer runner.Close()
			page, err := runner.ListSessions(t.Context(), tc.provider, bin, cwd, "")
			if !tc.supported {
				if !errors.Is(err, ErrSessionListUnsupported) {
					t.Fatalf("ListSessions() = %v, want unsupported", err)
				}
				return
			}
			if err != nil || len(page.Sessions) != 1 || page.Sessions[0].ID != "mock-acp-session" || page.NextCursor != "mock-page-2" {
				t.Fatalf("first history page = %+v, err = %v", page, err)
			}
			selected := page.Sessions[0]
			page, err = runner.ListSessions(t.Context(), tc.provider, bin, cwd, page.NextCursor)
			if err != nil || len(page.Sessions) != 0 || page.NextCursor != "" {
				t.Fatalf("last history page = %+v, err = %v", page, err)
			}
			msgs, err := runner.LoadSession(t.Context(), tc.provider, bin, cwd, selected.ID)
			if err != nil || len(msgs) != 2 || !msgs[0].IsUser || msgs[0].Text != "Mock question" || msgs[1].IsUser || msgs[1].Text != "Mock answer" {
				t.Fatalf("loaded history = %+v, err = %v", msgs, err)
			}
		})
	}
}

func TestOhMyPiNativeSteering(t *testing.T) {
	for _, tc := range []struct {
		scenario string
		threadID string
		canSteer bool
		injected bool
	}{
		{"steering", "mock-thread", true, true},
		{"steering", "", true, true},
		{"refused_steering", "mock-thread", true, false},
		{"no_steering", "mock-thread", false, false},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			_, worktree := startACPSessionFixture(t, ProviderOhMyPi, tc.scenario)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			runner := NewExecRunner()
			defer runner.Close()
			events := make(chan Event, 24)
			h, err := runner.Start(ctx, RunRequest{
				Provider: ProviderOhMyPi, WorktreePath: worktree, ThreadID: tc.threadID, Prompt: "Inspect mock project",
			}, func(e Event) { events <- e })
			if err != nil {
				t.Fatal(err)
			}
			defer h.Cancel()

			for {
				select {
				case <-ctx.Done():
					t.Fatal("fixture prompt did not start")
				case e := <-events:
					if e.Kind == EventError {
						t.Fatal(e.Err)
					}
					if e.Kind != EventText || e.Text != "mock turn ready" {
						continue
					}
					if h.CanSteer() != tc.canSteer {
						t.Fatalf("CanSteer() = %v, want %v", h.CanSteer(), tc.canSteer)
					}
					if h.Steer("Change mock target", nil) != tc.injected {
						t.Fatalf("Steer did not match expected admission %t", tc.injected)
					}
					awaitFixtureSteeredTurn(t, ctx, h, events, tc.canSteer)
					return
				}
			}
		})
	}
}

func awaitFixtureSteeredTurn(t *testing.T, ctx context.Context, h *RunHandle, events chan Event, wantContinued bool) {
	t.Helper()
	select {
	case <-h.Done():
	case <-ctx.Done():
		t.Fatal("fixture prompt did not finish")
	}
	close(events)
	var continued bool
	for e := range events {
		if e.Kind == EventError || (e.Kind == EventDone && e.Outcome != "") {
			t.Fatalf("original turn failed: %+v", e)
		}
		continued = continued || (e.Kind == EventText && strings.Contains(e.Text, "mock original turn continued"))
	}
	if continued != wantContinued || h.CanSteer() {
		t.Fatalf("original turn continued = %v, want %v; active after turn = %v", continued, wantContinued, h.CanSteer())
	}
}
