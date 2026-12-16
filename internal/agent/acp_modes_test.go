package agent

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestCodeBuddyReadOnlyNormalization(t *testing.T) {
	for _, raw := range []PermissionMode{"read-only", "readonly", "Read-Only", ModePlan} {
		if got := NormalizePermissionMode(ProviderCodeBuddy, raw); got != ModePlan {
			t.Errorf("NormalizePermissionMode(codebuddy, %q) = %q, want %q", raw, got, ModePlan)
		}
	}
	if got := NormalizePermissionMode(ProviderCodeBuddy, "accept-edits"); got != ModeCodeBuddyAcceptEdits {
		t.Errorf("accept-edits = %q, want %q", got, ModeCodeBuddyAcceptEdits)
	}
	if got := NormalizePermissionMode(ProviderCodeBuddy, "manual"); got != ModeCodeBuddyManual {
		t.Errorf("manual = %q, want %q", got, ModeCodeBuddyManual)
	}
}

func TestACPCLIWorkspaceModesNormalizationAndSelection(t *testing.T) {
	for _, prov := range []Provider{ProviderCopilot, ProviderQwen, ProviderKiro, ProviderCline} {
		t.Run(string(prov), func(t *testing.T) {
			if !UsesWorkspaceModes(prov) {
				t.Fatalf("UsesWorkspaceModes(%q) = false, want true", prov)
			}
			if got := DefaultPermissionMode(prov); got != ModeAsk {
				t.Fatalf("DefaultPermissionMode(%q) = %q, want %q", prov, got, ModeAsk)
			}
			for _, def := range []PermissionMode{"", ModeAsk, ModeAuto, "opencode:other", PermissionMode(string(prov) + ":")} {
				if got := NormalizePermissionMode(prov, def); got != ModeAsk {
					t.Errorf("NormalizePermissionMode(%q, %q) = %q, want %q", prov, def, got, ModeAsk)
				}
				if id, allow := WorkspaceSelection(prov, def); id != "" || allow {
					t.Errorf("WorkspaceSelection(%q, %q) = (%q, %v), want (\"\", false)", prov, def, id, allow)
				}
			}
			for _, ro := range []PermissionMode{ModePlan, "read-only", "readonly"} {
				if got := NormalizePermissionMode(prov, ro); got != ModePlan {
					t.Errorf("NormalizePermissionMode(%q, %q) = %q, want %q", prov, ro, got, ModePlan)
				}
				if id, allow := WorkspaceSelection(prov, ro); id != "plan" || allow {
					t.Errorf("WorkspaceSelection(%q, %q) = (%q, %v), want (\"plan\", false)", prov, ro, id, allow)
				}
			}
			// Server-supplied "ask" and custom IDs are namespaced so bare ModeAsk stays "keep default".
			for _, rawID := range []string{"act", "reviewer", "ask", "default"} {
				encoded := WorkspaceMode(prov, rawID, false)
				wantEncoded := PermissionMode(string(prov) + ":" + rawID)
				if encoded != wantEncoded {
					t.Errorf("WorkspaceMode(%q, %q) = %q, want %q", prov, rawID, encoded, wantEncoded)
				}
				if got := NormalizePermissionMode(prov, encoded); got != encoded {
					t.Errorf("NormalizePermissionMode(%q, %q) = %q, want %q", prov, encoded, got, encoded)
				}
				if id, allow := WorkspaceSelection(prov, encoded); id != rawID || allow {
					t.Errorf("WorkspaceSelection(%q, %q) = (%q, %v), want (%q, false)", prov, encoded, id, allow, rawID)
				}
			}
			if got := WorkspaceMode(prov, "plan", false); got != ModePlan {
				t.Errorf("WorkspaceMode(%q, plan) = %q, want %q", prov, got, ModePlan)
			}
			perms := WorkspacePermissions(prov, []PermissionOption{{ID: "act", Label: "Act"}, {ID: "plan", Label: "Plan"}})
			if len(perms) != 2 || perms[0].ID != PermissionMode(string(prov)+":act") || perms[1].ID != ModePlan {
				t.Errorf("WorkspacePermissions(%q) = %+v", prov, perms)
			}
		})
	}
}

func TestHardcodedACPModeResolution(t *testing.T) {
	cases := []struct {
		provider   Provider
		mode       PermissionMode
		desired    string
		advertised string
		want       string
		wantLogged bool
	}{
		{ProviderAntigravity, ModeAgyAuto, "auto", "AUTO", "AUTO", false},
		{ProviderAntigravity, ModeAgyAcceptEdits, "accept-edits", "custom-write", "", true},
		{ProviderAntigravity, ModeAgyPlan, "plan", "Plan", "Plan", false},
		{ProviderAntigravity, ModeAgyPlan, "plan", "custom-write", "", false},
		{ProviderHermes, ModeHermesAcceptEdits, "accept_edits", "Accept_Edits", "Accept_Edits", false},
		{ProviderHermes, ModeHermesAcceptEdits, "accept_edits", "custom-write", "", true},
		{ProviderKimi, ModeKimiYolo, "yolo", "YOLO", "YOLO", false},
		{ProviderKimi, ModeKimiNeverAsk, "auto", "custom-write", "", true},
		{ProviderKimi, ModeKimiPlan, "plan", "custom-write", "", false},
		{ProviderCursor, ModeCursorAgent, "agent", "Agent", "Agent", false},
		{ProviderCursor, ModeCursorAgent, "agent", "custom-write", "", true},
		{ProviderCursor, ModePlan, "plan", "custom-write", "", false},
		{ProviderCursor, ModeAsk, "ask", "custom-write", "", false},
		{ProviderOhMyPi, ModeOhMyPiStandard, "default", "Default", "Default", false},
		{ProviderOhMyPi, ModeOhMyPiStandard, "default", "custom-write", "", true},
		{ProviderOhMyPi, ModePlan, "plan", "custom-write", "", false},
		{ProviderCodeBuddy, ModeCodeBuddyAcceptEdits, "acceptEdits", "acceptedits", "acceptedits", false},
		{ProviderCodeBuddy, ModeCodeBuddyAcceptEdits, "acceptEdits", "custom-write", "", true},
		{ProviderCodeBuddy, ModePlan, "plan", "custom-write", "", false},
	}
	for _, tc := range cases {
		t.Run(string(tc.provider)+"/"+tc.desired+"/"+tc.advertised, func(t *testing.T) {
			var logged bool
			resolver := resolveACPMode(string(tc.provider), RunRequest{Provider: tc.provider, Mode: tc.mode}, func(ev Event) {
				if ev.Kind == EventLog && strings.Contains(ev.Text, "unavailable") {
					logged = true
				}
			})
			var sess acpSessionResult
			sess.Modes.AvailableModes = []acpConfigSelectOption{{ID: tc.advertised, Name: tc.advertised}}
			if got := resolver(sess, tc.desired); got != tc.want || logged != tc.wantLogged {
				t.Fatalf("resolveACPMode = (%q, logged=%v), want (%q, logged=%v)", got, logged, tc.want, tc.wantLogged)
			}
			// Empty advertised catalog preserves the desired mode verbatim.
			if got := resolver(acpSessionResult{}, tc.desired); got != tc.desired {
				t.Fatalf("empty catalog resolved %q, want %q", got, tc.desired)
			}
		})
	}
}

func TestHardcodedACPNonReadOnlyFallbackAndPlanFailClosed(t *testing.T) {
	t.Setenv("COVE_TEST_ACP_HELPER", "1")
	t.Setenv("COVE_TEST_ACP_SCENARIO", "opencode_modes")

	startProviderWithHelper := func(t *testing.T, pool *acpSessionPool, req RunRequest, onEvent func(Event)) *RunHandle {
		t.Helper()
		args := []string{"-test.run=^TestHelperACPServer$"}
		var h *RunHandle
		var err error
		switch req.Provider {
		case ProviderAntigravity:
			h, err = startAntigravityACPWithArgsAndPool(t.Context(), pool, os.Args[0], args, req, onEvent)
		case ProviderHermes:
			h, err = startHermesACPWithArgsAndPool(t.Context(), pool, os.Args[0], args, req, onEvent)
		case ProviderKimi:
			h, err = startKimiACPWithArgsAndPool(t.Context(), pool, os.Args[0], args, req, onEvent)
		case ProviderCursor, ProviderOhMyPi, ProviderCodeBuddy:
			cfg := acpCLIConfigWithEvents(req, onEvent)
			cfg.Args = args
			h, err = startACPWithPool(t.Context(), pool, os.Args[0], cfg, req, onEvent)
		default:
			t.Fatalf("unexpected provider %q", req.Provider)
		}
		if err != nil {
			t.Fatal(err)
		}
		return h
	}

	// Non-read-only hardcoded modes absent from advertised modes keep the active mode.
	for _, tc := range []struct {
		provider Provider
		mode     PermissionMode
	}{
		{ProviderAntigravity, ModeAgyAuto},
		{ProviderHermes, ModeHermesAcceptEdits},
		{ProviderKimi, ModeKimiNeverAsk},
		{ProviderCursor, ModeCursorAgent},
		{ProviderOhMyPi, ModeOhMyPiStandard},
		{ProviderCodeBuddy, ModeCodeBuddyAcceptEdits},
	} {
		t.Run("fallback/"+string(tc.provider), func(t *testing.T) {
			pool := newACPSessionPool()
			defer pool.CloseAll()
			events := make(chan Event, 32)
			req := RunRequest{Provider: tc.provider, WorktreePath: t.TempDir(), ThreadID: "mock", Prompt: "Sample", Mode: tc.mode}
			h := startProviderWithHelper(t, pool, req, func(e Event) { events <- e })
			select {
			case <-h.Done():
			case <-time.After(5 * time.Second):
				h.Cancel()
				t.Fatal("turn timed out")
			}
			close(events)
			var text string
			var logged bool
			for e := range events {
				switch e.Kind {
				case EventError:
					t.Fatalf("unexpected error: %s", e.Err)
				case EventText:
					text += e.Text
				case EventLog:
					logged = logged || strings.Contains(e.Text, "unavailable")
				}
			}
			if text != "configured" || !logged {
				t.Fatalf("reply=%q logged=%v, want reply=%q logged=true", text, logged, "configured")
			}
		})
	}

	// Read-only plan (and Cursor ask) MUST fail closed before sending any prompt.
	for _, tc := range []struct {
		provider Provider
		mode     PermissionMode
		wantErr  string
	}{
		{ProviderAntigravity, ModeAgyPlan, "plan"},
		{ProviderKimi, ModeKimiPlan, "plan"},
		{ProviderCursor, ModePlan, "plan"},
		{ProviderCursor, ModeAsk, "ask"},
		{ProviderOhMyPi, ModePlan, "plan"},
		{ProviderCodeBuddy, ModePlan, "plan"},
		{ProviderCodeBuddy, "read-only", "plan"},
	} {
		t.Run("fail_closed/"+string(tc.provider)+"/"+string(tc.mode), func(t *testing.T) {
			pool := newACPSessionPool()
			defer pool.CloseAll()
			events := make(chan Event, 32)
			req := RunRequest{Provider: tc.provider, WorktreePath: t.TempDir(), ThreadID: "mock", Prompt: "Inspect", Mode: tc.mode}
			h := startProviderWithHelper(t, pool, req, func(e Event) { events <- e })
			select {
			case <-h.Done():
			case <-time.After(5 * time.Second):
				h.Cancel()
				t.Fatal("turn timed out")
			}
			close(events)
			var failure string
			for e := range events {
				if e.Kind == EventText {
					t.Errorf("prompt must not be sent under writable fallback, got %q", e.Text)
				}
				if e.Kind == EventError {
					failure = e.Err
				}
			}
			if !strings.Contains(failure, tc.wantErr) {
				t.Fatalf("expected fail-closed error mentioning %q, got %q", tc.wantErr, failure)
			}
		})
	}
}

func TestACPPlanCaseInsensitiveAndModelDriftGuard(t *testing.T) {
	sess := acpSessionResult{SessionID: "mock-sess"}
	sess.Modes.AvailableModes = []acpConfigSelectOption{{ID: "Plan", Name: "Plan"}, {ID: "Act", Name: "Act"}}
	req := RunRequest{Provider: ProviderKimi, Mode: ModeKimiPlan, Model: "mock-model"}
	resolved := resolveACPMode("kimi acp", req, nil)(sess, "plan")
	if resolved != "Plan" {
		t.Fatalf("resolved = %q, want Plan", resolved)
	}

	var appliedMode string
	call := func(_ context.Context, method string, params any) (acpMessage, error) {
		switch method {
		case "session/set_mode":
			m := params.(map[string]any)
			appliedMode, _ = m["modeId"].(string)
			return acpMessage{Result: json.RawMessage(`{}`)}, nil
		case "session/set_model":
			return acpMessage{Result: json.RawMessage(`{}`)}, nil
		}
		return acpMessage{Result: json.RawMessage(`{}`)}, nil
	}
	if err := configureACPSession(t.Context(), call, &sess, "kimi acp", resolved, req); err != nil {
		t.Fatalf("case-insensitive Plan failed: %v", err)
	}
	if appliedMode != "Plan" {
		t.Fatalf("appliedMode = %q, want Plan", appliedMode)
	}

	// If switching models silently resets the session to a writable mode, fail closed.
	sessDrift := acpSessionResult{SessionID: "mock-sess"}
	sessDrift.ConfigOptions = []acpConfigOptionEntry{
		{ID: "mode", Category: "mode", CurrentValue: json.RawMessage(`"Act"`), Options: []acpConfigSelectOption{{Value: "Plan"}, {Value: "Act"}}},
		{ID: "model", Category: "model", CurrentValue: json.RawMessage(`"old"`), Options: []acpConfigSelectOption{{Value: "mock-model"}}},
	}
	driftCall := func(_ context.Context, method string, params any) (acpMessage, error) {
		if method == "session/set_config_option" {
			m := params.(map[string]any)
			if m["configId"] == "model" {
				return acpMessage{Result: json.RawMessage(`{"configOptions":[{"id":"mode","category":"mode","currentValue":"Act"}]}`)}, nil
			}
		}
		return acpMessage{Result: json.RawMessage(`{}`)}, nil
	}
	if err := configureACPSession(t.Context(), driftCall, &sessDrift, "kimi acp", "Plan", req); err == nil || !strings.Contains(err.Error(), "plan") {
		t.Fatalf("expected drift guard error, got %v", err)
	}
}

func TestACPCLIAdvertisedModesEndToEnd(t *testing.T) {
	// Cline fixture advertises act and plan; verify FetchWorkspaceModes, picker selection,
	// EventSessionConfig.Modes, and default ModeAsk preservation.
	cwd := startACPSessionFixture(t, ProviderCline, "cline")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cli := DetectCLIs()[ProviderCline]
	modes, err := FetchWorkspaceModes(ctx, ProviderCline, cli.Path, cwd)
	if err != nil {
		t.Fatalf("FetchWorkspaceModes(cline): %v", err)
	}
	if len(modes) != 2 || modes[0].ID != "act" || !modes[0].Current || modes[1].ID != "plan" {
		t.Fatalf("cline workspace modes = %+v", modes)
	}

	runner := NewExecRunner()
	defer runner.Close()
	runTurn := func(mode PermissionMode, prompt string) (reply string, advertised []PermissionOption, errMsg string) {
		events := make(chan Event, 32)
		h, err := runner.Start(ctx, RunRequest{
			Provider: ProviderCline, ThreadID: "mock-cline-modes", WorktreePath: cwd,
			Mode: mode, Prompt: prompt,
		}, func(e Event) { events <- e })
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-h.Done():
		case <-ctx.Done():
			h.Cancel()
			t.Fatal(ctx.Err())
		}
		close(events)
		for e := range events {
			switch e.Kind {
			case EventText:
				reply += e.Text
			case EventSessionConfig:
				if len(e.SessionConfig.Modes) > 0 {
					advertised = e.SessionConfig.Modes
				}
			case EventError:
				errMsg = e.Err
			}
		}
		return reply, advertised, errMsg
	}

	reply, advertised, errMsg := runTurn(ModePlan, "Inspect repo")
	if errMsg != "" || !strings.HasPrefix(reply, "plan ") || len(advertised) != 2 {
		t.Fatalf("cline plan turn: reply=%q err=%q modes=%+v", reply, errMsg, advertised)
	}
	reply, _, errMsg = runTurn(WorkspaceMode(ProviderCline, "act", false), "Apply patch")
	if errMsg != "" || !strings.HasPrefix(reply, "act ") {
		t.Fatalf("cline act turn: reply=%q err=%q", reply, errMsg)
	}

	// Verify Copilot, Qwen, and Kiro apply selected workspace modes and fail closed on missing plan.
	t.Setenv("COVE_TEST_ACP_HELPER", "1")
	t.Setenv("COVE_TEST_ACP_SCENARIO", "opencode_modes")
	for _, prov := range []Provider{ProviderCopilot, ProviderQwen, ProviderKiro} {
		t.Run(string(prov), func(t *testing.T) {
			pool := newACPSessionPool()
			defer pool.CloseAll()
			for _, tc := range []struct {
				mode    PermissionMode
				want    string
				wantErr string
			}{
				{ModeAsk, "configured", ""},
				{WorkspaceMode(prov, "Sample-X", false), "Sample-X", ""},
				{ModePlan, "", "plan"},
			} {
				req := RunRequest{Provider: prov, WorktreePath: t.TempDir(), ThreadID: "mock", Prompt: "Sample", Mode: tc.mode}
				cfg := acpCLIConfigWithEvents(req, nil)
				cfg.Args = []string{"-test.run=^TestHelperACPServer$"}
				events := make(chan Event, 32)
				h, err := startACPWithPool(ctx, pool, os.Args[0], cfg, req, func(e Event) { events <- e })
				if err != nil {
					t.Fatal(err)
				}
				<-h.Done()
				close(events)
				var reply, failure string
				var gotModes []PermissionOption
				for e := range events {
					switch e.Kind {
					case EventText:
						reply += e.Text
					case EventError:
						failure = e.Err
					case EventSessionConfig:
						if len(e.SessionConfig.Modes) > 0 {
							gotModes = e.SessionConfig.Modes
						}
					}
				}
				if tc.wantErr != "" {
					if reply != "" || !strings.Contains(failure, tc.wantErr) {
						t.Fatalf("mode %q: reply=%q err=%q, want err containing %q", tc.mode, reply, failure, tc.wantErr)
					}
					continue
				}
				if failure != "" || reply != tc.want || len(gotModes) != 3 {
					t.Fatalf("mode %q: reply=%q err=%q modes=%+v, want %q", tc.mode, reply, failure, gotModes, tc.want)
				}
			}
		})
	}
}
