package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestZCodeAppServerTurnStreamingToolsAndApproval(t *testing.T) {
	workDir := t.TempDir()
	t.Setenv("ZCODE_HOME", t.TempDir())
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
		gotTitles    []string
		gotThinking  strings.Builder
		gotText      strings.Builder
		gotApproval  *Event
		gotToolStart *Event
		gotToolEnd   *Event
		gotUsage     *UsageStats
		gotCompleted bool
		gotDone      bool
		hooks        []Event
	)
	for i := range events {
		ev := events[i]
		if ev.ToolHookName != "" {
			hooks = append(hooks, ev)
			continue
		}
		switch ev.Kind {
		case EventSession:
			gotSession = ev.SessionID
		case EventSessionInfo:
			gotTitles = append(gotTitles, ev.SessionTitle)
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
	if !slices.Equal(gotTitles, []string{"Run workspace checks", "Workspace audit"}) {
		t.Errorf("unexpected ZCode session titles: %q", gotTitles)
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
	if len(hooks) != 6 {
		t.Fatalf("expected start and end for three visible hook runs, got %+v", hooks)
	}
	for i := 0; i < len(hooks); i += 2 {
		start, end := hooks[i], hooks[i+1]
		if start.Kind != EventToolStart || end.Kind != EventToolEnd || start.ToolID == "" || start.ToolID != end.ToolID || start.ToolHookName != "PreToolUse" || end.ToolHookName != "PreToolUse" {
			t.Errorf("hook lifecycle did not use a single row: %+v, %+v", start, end)
		}
	}
	if hooks[1].ToolError || hooks[1].ToolTarget != "/synthetic/hooks.json" {
		t.Errorf("successful hook lost its source: %+v", hooks[1])
	}
	if !hooks[3].ToolError || !strings.Contains(hooks[3].ToolDetail, "Synthetic failure") {
		t.Errorf("failed hook lost its diagnostics: %+v", hooks[3])
	}
	if hooks[5].ToolError || hooks[5].ToolMeta != "denied" || !strings.Contains(hooks[5].ToolDetail, "Synthetic denial") {
		t.Errorf("blocked hook lost its denial: %+v", hooks[5])
	}
}

func TestZCodeAppServerResumeAndLegacyFallback(t *testing.T) {
	workDir := t.TempDir()
	t.Setenv("ZCODE_HOME", t.TempDir())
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
	var gotSession, gotTitle string
	var gotText strings.Builder
	for _, ev := range events {
		if ev.Kind == EventError {
			t.Fatalf("unexpected error: %s", ev.Err)
		}
		if ev.Kind == EventSession {
			gotSession = ev.SessionID
		}
		if ev.Kind == EventSessionInfo {
			gotTitle = ev.SessionTitle
		}
		if ev.Kind == EventText {
			gotText.WriteString(ev.Text)
		}
	}
	if gotSession != "sess_existing_42" {
		t.Fatalf("expected resumed session sess_existing_42, got %q", gotSession)
	}
	if gotTitle != "Resume workspace checks" {
		t.Errorf("unexpected resumed session title: %q", gotTitle)
	}
	if !strings.Contains(gotText.String(), "resumed=sess_existing_42") || !strings.Contains(gotText.String(), "legacy_sub=1") {
		t.Fatalf("expected legacy fallback + resume echo, got %q", gotText.String())
	}
}

func TestZCodeAppServerTurnFailedAndCancel(t *testing.T) {
	workDir := t.TempDir()
	t.Setenv("ZCODE_HOME", t.TempDir())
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

func TestZCodeAppServerMultimodalImages(t *testing.T) {
	workDir := t.TempDir()
	t.Setenv("ZCODE_HOME", t.TempDir())
	imgPath := filepath.Join(workDir, "shot.png")
	// Minimal valid synthetic PNG header bytes for unit testing.
	if err := os.WriteFile(imgPath, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x01, 0x02}, 0o600); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	for _, tc := range []struct {
		name     string
		scenario string
		wantSub  string
	}{
		{"blocks", "multimodal_blocks", "blocks=2 attachments=1"},
		{"string_fallback", "multimodal_string_fallback", "string_fallback=1 attachments=1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("COVE_TEST_ZCODE_HELPER", "1")
			t.Setenv("COVE_TEST_ZCODE_SCENARIO", tc.scenario)

			var (
				mu   sync.Mutex
				text strings.Builder
			)
			h, err := startZCodeAppServerWithArgs(
				context.Background(),
				exe,
				[]string{"-test.run=^TestHelperZCodeServer$"},
				RunRequest{
					Provider:     ProviderZCode,
					WorktreePath: workDir,
					Prompt:       "Analyze this screenshot",
					Images:       []string{imgPath},
				},
				func(ev Event) {
					if ev.Kind == EventError {
						t.Errorf("unexpected error: %s", ev.Err)
					}
					if ev.Kind == EventText {
						mu.Lock()
						text.WriteString(ev.Text)
						mu.Unlock()
					}
				},
			)
			if err != nil {
				t.Fatalf("startZCodeAppServerWithArgs: %v", err)
			}
			select {
			case <-h.Done():
			case <-time.After(10 * time.Second):
				h.Cancel()
				t.Fatal("timed out waiting for multimodal ZCode turn")
			}
			mu.Lock()
			got := text.String()
			mu.Unlock()
			if !strings.Contains(got, tc.wantSub) {
				t.Fatalf("expected %q in output, got %q", tc.wantSub, got)
			}
		})
	}
}

func TestZCodeAppServerInteractiveUserInput(t *testing.T) {
	workDir := t.TempDir()
	t.Setenv("ZCODE_HOME", t.TempDir())
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	t.Setenv("COVE_TEST_ZCODE_HELPER", "1")
	t.Setenv("COVE_TEST_ZCODE_SCENARIO", "user_input")

	var (
		mu       sync.Mutex
		answered bool
		gotQID   string
		gotQs    []QuestionItem
		text     strings.Builder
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
			Prompt:       "Help choose a strategy",
		},
		func(ev Event) {
			mu.Lock()
			if ev.Kind == EventError {
				t.Errorf("unexpected error: %s", ev.Err)
			}
			if ev.Kind == EventText {
				text.WriteString(ev.Text)
			}
			needAnswer := ev.Kind == EventQuestions && !answered
			if needAnswer {
				answered = true
				gotQID = ev.QuestionID
				gotQs = ev.Questions
			}
			mu.Unlock()
			if needAnswer {
				go func(qid string) {
					<-handleReady
					if !handle.ResolveUserInput(qid, "Native RPC bridge") {
						t.Errorf("ResolveUserInput(%q) returned false", qid)
					}
				}(ev.QuestionID)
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
		t.Fatal("timed out waiting for user-input ZCode turn")
	}

	mu.Lock()
	defer mu.Unlock()
	if gotQID == "" || len(gotQs) != 1 || len(gotQs[0].Options) != 2 {
		t.Fatalf("expected structured question with ID and 2 options, got qid=%q qs=%+v", gotQID, gotQs)
	}
	if !strings.Contains(text.String(), "answer=Native RPC bridge") {
		t.Fatalf("expected echoed answer in turn output, got %q", text.String())
	}
}

func TestZCodeAppServerInFlightSteer(t *testing.T) {
	workDir := t.TempDir()
	t.Setenv("ZCODE_HOME", t.TempDir())
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	for _, tc := range []struct {
		name     string
		scenario string
		wantSub  string
	}{
		{"native_steer", "steer_native", "steered=Focus on unit tests"},
		{"send_fallback", "steer_fallback", "steered_fallback=Focus on unit tests"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("COVE_TEST_ZCODE_HELPER", "1")
			t.Setenv("COVE_TEST_ZCODE_SCENARIO", tc.scenario)

			started := make(chan struct{}, 1)
			var (
				mu   sync.Mutex
				text strings.Builder
			)
			h, err := startZCodeAppServerWithArgs(
				context.Background(),
				exe,
				[]string{"-test.run=^TestHelperZCodeServer$"},
				RunRequest{
					Provider:     ProviderZCode,
					WorktreePath: workDir,
					Prompt:       "Refactor package",
				},
				func(ev Event) {
					if ev.Kind == EventError {
						t.Errorf("unexpected error: %s", ev.Err)
					}
					if ev.Kind == EventText {
						mu.Lock()
						text.WriteString(ev.Text)
						mu.Unlock()
						select {
						case started <- struct{}{}:
						default:
						}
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
				t.Fatal("timed out waiting for turn start")
			}

			if !h.Steer("Focus on unit tests", nil) {
				h.Cancel()
				t.Fatal("expected Steer() to succeed on active ZCode turn")
			}

			select {
			case <-h.Done():
			case <-time.After(10 * time.Second):
				h.Cancel()
				t.Fatal("timed out waiting for steered ZCode turn to finish")
			}
			mu.Lock()
			got := text.String()
			mu.Unlock()
			if !strings.Contains(got, tc.wantSub) {
				t.Fatalf("expected %q in output, got %q", tc.wantSub, got)
			}
		})
	}
}

func TestZCodeAppServerMCPAndHostAuthMode(t *testing.T) {
	workDir := t.TempDir()
	zcodeHome := t.TempDir()
	t.Setenv("ZCODE_HOME", zcodeHome)
	cliDir := filepath.Join(zcodeHome, "cli")
	if err := os.MkdirAll(cliDir, 0o755); err != nil {
		t.Fatal(err)
	}
	settingJSON := `{
  "mcpServers": {
    "docs": { "command": "npx", "args": ["-y", "docs-mcp"] },
    "disabled-srv": { "command": "noop", "disabled": true }
  }
}`
	if err := os.WriteFile(filepath.Join(cliDir, "setting.json"), []byte(settingJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	parsed := ParseZCodeMCPServers([]byte(settingJSON))
	if len(parsed) != 1 || parsed[0]["name"] != "docs" {
		t.Fatalf("unexpected ParseZCodeMCPServers output: %+v", parsed)
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	t.Setenv("COVE_TEST_ZCODE_HELPER", "1")
	t.Setenv("COVE_TEST_ZCODE_SCENARIO", "mcp_and_auth")

	var (
		mu   sync.Mutex
		text strings.Builder
	)
	h, err := startZCodeAppServerWithArgs(
		context.Background(),
		exe,
		[]string{"-test.run=^TestHelperZCodeServer$"},
		RunRequest{
			Provider:     ProviderZCode,
			WorktreePath: workDir,
			Prompt:       "Check MCP and auth",
			AuthMode:     "host",
		},
		func(ev Event) {
			if ev.Kind == EventError {
				t.Errorf("unexpected error: %s", ev.Err)
			}
			if ev.Kind == EventText {
				mu.Lock()
				text.WriteString(ev.Text)
				mu.Unlock()
			}
		},
	)
	if err != nil {
		t.Fatalf("startZCodeAppServerWithArgs: %v", err)
	}
	select {
	case <-h.Done():
	case <-time.After(10 * time.Second):
		h.Cancel()
		t.Fatal("timed out waiting for MCP/auth ZCode turn")
	}
	mu.Lock()
	got := text.String()
	mu.Unlock()
	if !strings.Contains(got, "auth=host") || !strings.Contains(got, "mcp=docs") {
		t.Fatalf("expected auth=host and mcp=docs, got %q", got)
	}
}

func TestZCodeCJSBundleDiscoveryInteractiveAndVersionProbe(t *testing.T) {
	if os.PathSeparator == '\\' {
		t.Skip("POSIX shell stub test")
	}
	bundleDir := t.TempDir()
	cjsPath := filepath.Join(bundleDir, "zcode.cjs")
	if err := os.WriteFile(cjsPath, []byte("// synthetic zcode.cjs\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Without `node` on PATH, zcode.cjs must NOT be reported as runnable.
	t.Setenv("PATH", bundleDir)
	if _, err := ResolveCLI("zcode"); err == nil {
		t.Fatal("expected ResolveCLI(zcode) to fail when zcode.cjs exists without node")
	}

	// With a synthetic `node` stub on PATH, ResolveCLI, BuildInteractiveCommand,
	// and ProbeInstalledVersion must all execute zcode.cjs through node.
	nodeBin := filepath.Join(bundleDir, "node")
	stub := "#!/bin/sh\necho \"zcode 0.16.9\"\n"
	if err := os.WriteFile(nodeBin, []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}

	gotPath, err := ResolveCLI("zcode")
	if err != nil {
		t.Fatalf("ResolveCLI(zcode) with zcode.cjs + node: %v", err)
	}
	if gotPath != cjsPath {
		t.Fatalf("expected %q, got %q", cjsPath, gotPath)
	}

	spec, err := BuildInteractiveCommand(RunRequest{
		Provider:     ProviderZCode,
		WorktreePath: "/tmp/wt",
		Mode:         ModeZCodePlan,
	}, true)
	if err != nil {
		t.Fatalf("BuildInteractiveCommand(zcode.cjs): %v", err)
	}
	if len(spec.Command) < 2 || spec.Command[0] != nodeBin || spec.Command[1] != cjsPath {
		t.Fatalf("expected [node zcode.cjs ...], got %v", spec.Command)
	}

	upd := NewCLIUpdater()
	ver, err := upd.ProbeInstalledVersion(context.Background(), ProviderZCode, cjsPath)
	if err != nil {
		t.Fatalf("ProbeInstalledVersion(zcode.cjs): %v", err)
	}
	if ver != "0.16.9" {
		t.Fatalf("expected probed version 0.16.9, got %q", ver)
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
		sessionID       = "sess_zcode_001"
		selectedModel   string
		selectedMode    string
		legacySub       bool
		createdMCPNames []string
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
			if mcps, ok := params["mcpServers"].([]any); ok {
				for _, item := range mcps {
					if m, ok := item.(map[string]any); ok {
						if name, _ := m["name"].(string); name != "" {
							createdMCPNames = append(createdMCPNames, name)
						}
					}
				}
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
			result := map[string]any{"sessionId": sessionID}
			if scenario == "full_turn" {
				result = map[string]any{"session": map[string]any{
					"sessionId": sessionID, "title": "New session", "titleSource": "default",
				}}
			}
			writeObj(map[string]any{"id": id, "result": result})

		case "session/resume":
			if sid, ok := params["sessionId"].(string); ok && sid != "" {
				sessionID = sid
			}
			writeObj(map[string]any{
				"id": id,
				"result": map[string]any{"session": map[string]any{
					"sessionId": sessionID, "title": "Resume workspace checks", "titleSource": "generated",
				}},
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

		case "session/steer":
			if scenario == "steer_fallback" {
				writeObj(map[string]any{
					"id":    id,
					"error": map[string]any{"code": -32601, "message": "method not found"},
				})
				continue
			}
			steeredText, _ := params["content"].(string)
			writeObj(map[string]any{"id": id, "result": map[string]any{"steered": true}})
			writeObj(map[string]any{
				"method": "session/event",
				"params": map[string]any{
					"sessionId": sessionID,
					"type":      "model.streaming",
					"payload": map[string]any{
						"kind":  "text_delta",
						"delta": "steered=" + steeredText,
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

		case "session/send":
			if isSteer, _ := params["steer"].(bool); isSteer && scenario == "steer_fallback" {
				steeredText, _ := params["content"].(string)
				writeObj(map[string]any{"id": id, "result": map[string]any{"accepted": true}})
				writeObj(map[string]any{
					"method": "session/event",
					"params": map[string]any{
						"sessionId": sessionID,
						"type":      "model.streaming",
						"payload": map[string]any{
							"kind":  "text_delta",
							"delta": "steered_fallback=" + steeredText,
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
				continue
			}
			if scenario == "multimodal_string_fallback" {
				if _, isSlice := params["content"].([]any); isSlice {
					writeObj(map[string]any{
						"id":    id,
						"error": map[string]any{"code": -32602, "message": "content must be string"},
					})
					continue
				}
			}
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
				for _, update := range []struct{ sid, source, title string }{
					{sessionID, "first_input", "Inspect workspace and run go test"},
					{sessionID, "", "Unknown source"},
					{"", "generated", "Missing session"},
					{"sess_child", "generated", "Child task"},
					{sessionID, "generated", "  "},
					{sessionID, "generated", " Run workspace checks "},
				} {
					writeObj(map[string]any{"method": "session/event", "params": map[string]any{
						"sessionId": update.sid, "type": "session.titleUpdated",
						"payload": map[string]any{"source": update.source, "title": update.title, "previousTitle": ""},
					}})
				}
				writeObj(map[string]any{"method": "session/event", "params": map[string]any{
					"sessionId": sessionID,
					"event": map[string]any{
						"type":    "session.titleUpdated",
						"payload": map[string]any{"source": "custom", "title": "Workspace audit", "previousTitle": "Run workspace checks"},
					},
				}})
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
				for _, payload := range []string{
					`{"hookRunId":"hook-success","hookEventName":"PreToolUse","startedAt":1000,"descriptor":{"clientVisible":true,"sourceKind":"project","sourcePath":"/synthetic/hooks.json"}}`,
					`{"hookRunId":"hook-success","hookEventName":"PreToolUse","startedAt":1000,"descriptor":{"clientVisible":true,"sourceKind":"project","sourcePath":"/synthetic/hooks.json"},"outcome":"success","durationMs":12}`,
					`{"hookRunId":"hook-failure","hookEventName":"PreToolUse","startedAt":1000,"descriptor":{"clientVisible":true,"sourceKind":"plugin","pluginName":"Fixture plugin"}}`,
					`{"hookRunId":"hook-failure","hookEventName":"PreToolUse","startedAt":1000,"descriptor":{"clientVisible":true,"sourceKind":"plugin","pluginName":"Fixture plugin"},"outcome":"failed","durationMs":24,"stderrPreview":"Synthetic failure"}`,
					`{"hookRunId":"hook-denial","hookEventName":"PreToolUse","startedAt":1000,"descriptor":{"clientVisible":true,"sourceKind":"project"}}`,
					`{"hookRunId":"hook-denial","hookEventName":"PreToolUse","startedAt":1000,"descriptor":{"clientVisible":true,"sourceKind":"project"},"outcome":"blocked","durationMs":20,"blockReason":"Synthetic denial"}`,
					`{"hookRunId":"untrusted-hook","hookEventName":"PreToolUse","startedAt":1000,"descriptor":{"clientVisible":true,"sourceKind":"project"},"outcome":"blocked","durationMs":0,"blockReason":"Untrusted"}`,
					`{"hookRunId":"internal-hook","hookEventName":"PreToolUse","startedAt":1000,"descriptor":{"clientVisible":false,"sourceKind":"internal"}}`,
					`{"hookRunId":"internal-hook","hookEventName":"PreToolUse","startedAt":1000,"descriptor":{"clientVisible":false,"sourceKind":"internal"},"outcome":"success","durationMs":12}`,
				} {
					writeObj(map[string]any{"method": "session/event", "params": map[string]any{
						"sessionId": sessionID, "type": "session.updated", "payload": json.RawMessage(payload),
					}})
				}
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

			case "hang_until_stop", "steer_native", "steer_fallback":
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

			case "multimodal_blocks":
				blocks, _ := params["content"].([]any)
				atts, _ := params["attachments"].([]any)
				writeObj(map[string]any{
					"method": "session/event",
					"params": map[string]any{
						"sessionId": sessionID,
						"type":      "model.streaming",
						"payload": map[string]any{
							"kind":  "text_delta",
							"delta": fmt.Sprintf("blocks=%d attachments=%d", len(blocks), len(atts)),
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

			case "multimodal_string_fallback":
				atts, _ := params["attachments"].([]any)
				writeObj(map[string]any{
					"method": "session/event",
					"params": map[string]any{
						"sessionId": sessionID,
						"type":      "model.streaming",
						"payload": map[string]any{
							"kind":  "text_delta",
							"delta": fmt.Sprintf("string_fallback=1 attachments=%d", len(atts)),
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

			case "user_input":
				writeObj(map[string]any{
					"id":     "srv-ui-1",
					"method": "interaction/requestUserInput",
					"params": map[string]any{
						"sessionId": sessionID,
						"prompt":    "Choose implementation strategy:",
						"questions": []map[string]any{
							{
								"id":    "q1",
								"title": "Implementation approach",
								"options": []map[string]any{
									{"label": "Native RPC bridge", "description": "Direct stdio protocol"},
									{"label": "ACP adapter", "description": "Use ACP shim"},
								},
								"multiSelect": false,
							},
						},
					},
				})
				ans := "missing"
				if sc.Scan() {
					var uiResp struct {
						Result struct {
							Action  string `json:"action"`
							Content struct {
								Answer string `json:"answer"`
							} `json:"content"`
						} `json:"result"`
					}
					_ = json.Unmarshal([]byte(sc.Text()), &uiResp)
					if uiResp.Result.Action == "accept" {
						ans = uiResp.Result.Content.Answer
					}
				}
				writeObj(map[string]any{
					"method": "session/event",
					"params": map[string]any{
						"sessionId": sessionID,
						"type":      "model.streaming",
						"payload": map[string]any{
							"kind":  "text_delta",
							"delta": "answer=" + ans,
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

			case "mcp_and_auth":
				writeObj(map[string]any{
					"method": "session/event",
					"params": map[string]any{
						"sessionId": sessionID,
						"type":      "model.streaming",
						"payload": map[string]any{
							"kind":  "text_delta",
							"delta": fmt.Sprintf("auth=%s mcp=%s", os.Getenv("ZCODE_APP_SERVER_AUTH_MODE"), strings.Join(createdMCPNames, ",")),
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
			}

		case "session/stop":
			os.Exit(0)
		}
	}
	os.Exit(0)
}
