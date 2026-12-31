package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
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

func TestZCodeAppServerReasoningLevel(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZCODE_HOME", t.TempDir())
	t.Setenv("COVE_TEST_ZCODE_HELPER", "1")
	t.Setenv("COVE_TEST_ZCODE_SCENARIO", "reasoning")
	for _, tc := range []struct {
		name, sessionID, model, effort, want string
	}{
		{"provider default", "", "demo::alpha", "", "demo/alpha=high"},
		{"resume current", "sess_existing", "ALPHA", "", "demo/alpha=low"},
		{"explicit effort", "sess_existing", "demo/alpha", "high", "demo/alpha=high"},
		{"other provider", "sess_existing", "other::alpha", "low", "other/alpha=enabled"},
		{"levels without default", "sess_existing", "demo::beta", "", "demo/beta=max"},
		{"no metadata", "", "demo::plain", "", "demo/plain="},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reply strings.Builder
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			h, err := startZCodeAppServerWithArgs(ctx, exe, []string{"-test.run=^TestHelperZCodeServer$"}, RunRequest{
				Provider:     ProviderZCode,
				WorktreePath: t.TempDir(),
				Prompt:       "Check settings",
				SessionID:    tc.sessionID,
				Model:        tc.model,
				Effort:       tc.effort,
			}, func(ev Event) {
				switch ev.Kind {
				case EventText:
					reply.WriteString(ev.Text)
				case EventError:
					t.Errorf("turn failed: %s", ev.Err)
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			<-h.Done()
			if got := reply.String(); got != tc.want {
				t.Fatalf("model selection = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestZCodeImportedResume(t *testing.T) {
	for _, scenario := range []string{"resume_failure", "resume_mismatch"} {
		t.Run(scenario, func(t *testing.T) {
			t.Setenv("ZCODE_HOME", t.TempDir())
			t.Setenv("COVE_TEST_ZCODE_HELPER", "1")
			t.Setenv("COVE_TEST_ZCODE_SCENARIO", scenario)
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			var failed bool
			req := RunRequest{
				Provider: ProviderZCode, WorktreePath: t.TempDir(),
				SessionID: "original", Prompt: "Sample", RequireResume: true,
			}
			h, err := startZCodeAppServerWithArgs(t.Context(), exe, []string{"-test.run=^TestHelperZCodeServer$"}, req, func(ev Event) {
				if ev.Kind == EventSession || ev.Kind == EventText {
					t.Error("continued in unrelated session")
				}
				if ev.Kind == EventError && strings.Contains(ev.Err, "resume") {
					failed = true
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			defer h.Cancel()
			select {
			case <-h.Done():
				if !failed {
					t.Error("missing resume error")
				}
			case <-time.After(10 * time.Second):
				t.Fatal("timeout")
			}
		})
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
	t.Setenv("PATH", t.TempDir())
	t.Setenv("ZCODE_BUILTIN_PROVIDER_CONFIG_FILE", "")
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

func TestZCodePlanAndAPIModelDiscovery(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PATH", t.TempDir())
	t.Setenv("ZCODE_BUILTIN_PROVIDER_CONFIG_FILE", "")
	t.Setenv("ZCODE_HOME", home)
	dir := filepath.Join(home, "v2")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := `{"config":{
		"defaultModelSelection":{"providerId":"GLM","modelId":"GLM-5.3-Flash"},
		"providerConfigRules":{"providerRules":[
			{"providerId":"GLM","config":{"access":{"type":"api-key"},"personalModelIds":["GLM-5.3-Flash","glm-5.4"]}},
			{"providerId":"account:zai-team-coding-plan","enabled":false,"config":{"modelOrder":["GLM-5.3-Flash"]}},
			{"providerId":"account:bigmodel-individual-coding-plan","config":{"personalModelIds":[],"modelOrder":["GLM-5.3-Flash","GLM-5.3"]}}
		]},
		"modelConfigRules":{"providerModelRules":[
			{"providerId":"account:bigmodel-individual-coding-plan","modelId":"GLM-5.3","config":{"enabled":false}}
		]}
	}}`
	if err := os.WriteFile(filepath.Join(dir, "provider_config.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	info := zcodeSessionInfo{DefaultProvider: "GLM"}
	sel, ok := info.modelSelection(RunRequest{Model: "glm-5.3-flash"})
	if !ok || sel["providerId"] != zcodeChinaPlan || sel["modelId"] != "GLM-5.3-Flash" {
		t.Fatalf("missing session catalog should use configured plan: %v", sel)
	}
	info.AvailableModels = []zcodeModelRef{{ProviderID: "GLM", ModelID: "GLM-5.3-Flash"}}
	if sel, ok := info.modelSelection(RunRequest{Model: "GLM-5.3-Flash"}); !ok || sel["providerId"] != "GLM" {
		t.Fatalf("unavailable plan must not override live catalog: %v", sel)
	}
	choices, err := FetchZCodeModels()
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, ch := range choices {
		if strings.Contains(strings.ToLower(ch.ID), "glm-5.3-flash") || strings.Contains(ch.ID, "::") {
			ids = append(ids, ch.ID)
		}
	}
	want := []string{zcodeChinaPlan + "::GLM-5.3-Flash", "GLM::GLM-5.3-Flash", "GLM::glm-5.4"}
	if !slices.Equal(ids, want) || choices[0].ID != "" || choices[1].ID != want[0] {
		t.Fatalf("unexpected ZCode choices: %+v", choices)
	}
}

func TestZCodeBundledPlanModels(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ZCODE_HOME", home)
	t.Setenv("ZCODE_BUILTIN_PROVIDER_CONFIG_FILE", "")
	write := func(rel, contents string) string {
		t.Helper()
		path := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write("v2/provider_config.json", `{"config":{"providerConfigRules":{"providerRules":[
		{"providerId":"account:bigmodel-individual-coding-plan","config":{"modelOrder":["GLM-5.3","GLM-5.3-Flash"]}},
		{"providerId":"GLM","config":{"personalModelIds":["glm-5.4"],"access":{"type":"api-key"}}}
	]},"modelConfigRules":{"providerModelRules":[
		{"providerId":"account:bigmodel-individual-coding-plan","modelId":"hidden","config":{"enabled":false}}
	]}}}`)
	catalog := `{"config":{"providerConfigRules":{"providerRules":[
		{"providerId":"account:bigmodel-individual-coding-plan","config":{"builtinModelIds":["GLM-5.4","GLM-5.3","hidden"]}},
		{"providerId":"account:zai-team-coding-plan","config":{"builtinModelIds":["other-account"]}},
		{"providerId":"account:bigmodel-start-plan","config":{"builtinModelIds":["other-plan"]}}
	]}}}`
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		// Windows LookPath only resolves PATHEXT shims, matching npm's zcode.cmd layout.
		write("bin/node_modules/zcode-app-cli/vendor/provider/zcode-builtin.json", catalog)
		write("bin/zcode.cmd", "@echo off\r\n")
	} else {
		write("pkg/vendor/provider/zcode-builtin.json", catalog)
		entry := write("pkg/bin/zcode.js", "")
		if err := os.Symlink(entry, filepath.Join(bin, "zcode")); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
	}
	t.Setenv("PATH", bin)
	check := func(want ...string) {
		t.Helper()
		models, err := FetchZCodeModels()
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, m := range models {
			if strings.Contains(m.ID, "::") {
				got = append(got, m.ID)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("qualified models = %v, want %v", got, want)
		}
	}
	check(zcodeChinaPlan+"::GLM-5.3", zcodeChinaPlan+"::GLM-5.3-Flash", zcodeChinaPlan+"::GLM-5.4", "GLM::glm-5.4")
	sel, ok := (zcodeSessionInfo{DefaultProvider: "GLM"}).modelSelection(RunRequest{Model: "glm-5.4"})
	if !ok || sel["providerId"] != zcodeChinaPlan || sel["modelId"] != "GLM-5.4" {
		t.Fatalf("missing session catalog: %v", sel)
	}
	t.Setenv("ZCODE_BUILTIN_PROVIDER_CONFIG_FILE", write("override.json", strings.ReplaceAll(catalog, "GLM-5.4", "GLM-new")))
	check(zcodeChinaPlan+"::GLM-5.3", zcodeChinaPlan+"::GLM-5.3-Flash", zcodeChinaPlan+"::GLM-new", "GLM::glm-5.4")

	// Also verify legacy @zhipu/zcode npm shim discovery.
	t.Setenv("ZCODE_BUILTIN_PROVIDER_CONFIG_FILE", "")
	legacyBin := filepath.Join(home, "legacy-bin")
	if err := os.MkdirAll(legacyBin, 0o700); err != nil {
		t.Fatal(err)
	}
	write("legacy-bin/node_modules/@zhipu/zcode/vendor/provider/zcode-builtin.json", strings.ReplaceAll(catalog, "GLM-5.4", "GLM-legacy"))
	shimName := "zcode"
	shimBody := "#!/bin/sh\n"
	if runtime.GOOS == "windows" {
		shimName = "zcode.cmd"
		shimBody = "@echo off\r\n"
	}
	write(filepath.Join("legacy-bin", shimName), shimBody)
	t.Setenv("PATH", legacyBin)
	check(zcodeChinaPlan+"::GLM-5.3", zcodeChinaPlan+"::GLM-5.3-Flash", zcodeChinaPlan+"::GLM-legacy", "GLM::glm-5.4")
}

func TestZCodeModelDiscoveryEdgeCases(t *testing.T) {
	t.Run("coding plan api-key rule is labeled and prioritized as Coding Plan", func(t *testing.T) {
		cfg := `{"config":{"providerConfigRules":{"providerRules":[
			{"providerId":"GLM","config":{"access":{"type":"api-key"},"personalModelIds":["GLM-5.3"]}},
			{"providerId":"explicit-plan","config":{"access":{"type":"zhipu-coding-plan-api-key"},"personalModelIds":["GLM-5.3"]}}
		]}}}`
		choices := ParseZCodeConfigModels([]byte(cfg))
		if len(choices) != 2 {
			t.Fatalf("choices = %+v, want 2", choices)
		}
		if choices[0].ID != "explicit-plan::GLM-5.3" || choices[0].SourceLabelKey != zcodePlanLabelKey || choices[0].BareID != "GLM-5.3" {
			t.Fatalf("expected coding plan api-key rule first with BareID, got %+v", choices[0])
		}
		if choices[1].ID != "GLM::GLM-5.3" || choices[1].SourceLabelKey != "model.zcode.apiKey" {
			t.Fatalf("expected standard api-key rule second, got %+v", choices[1])
		}
	})

	t.Run("api-key-only config sets BareID without overriding session DefaultProvider", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("PATH", t.TempDir())
		t.Setenv("ZCODE_BUILTIN_PROVIDER_CONFIG_FILE", "")
		t.Setenv("ZCODE_HOME", home)
		dir := filepath.Join(home, "v2")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		cfg := `{"config":{"providerConfigRules":{"providerRules":[
			{"providerId":"GLM","config":{"access":{"type":"api-key"},"personalModelIds":["GLM-5.3-Flash"]}}
		]}}}`
		if err := os.WriteFile(filepath.Join(dir, "provider_config.json"), []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
		choices, err := FetchZCodeModels()
		if err != nil {
			t.Fatal(err)
		}
		if len(choices) < 2 || choices[1].ID != "GLM::GLM-5.3-Flash" || choices[1].BareID != "GLM-5.3-Flash" {
			t.Fatalf("expected API-key-only choice to set BareID, got %+v", choices)
		}
		if matched, _ := choices[1].MatchesModel("GLM-5.3-Flash", ""); !matched {
			t.Fatalf("expected bare saved model to match API-key-only choice")
		}
		// Without session DefaultProvider, bare model resolves to configured API provider.
		if sel, ok := (zcodeSessionInfo{}).modelSelection(RunRequest{Model: "glm-5.3-flash"}); !ok || sel["providerId"] != "GLM" {
			t.Fatalf("expected API-key fallback without session default, got %v", sel)
		}
		// With an explicit session DefaultProvider, non-plan local config must not override it.
		if sel, ok := (zcodeSessionInfo{DefaultProvider: "custom-gw"}).modelSelection(RunRequest{Model: "glm-5.3-flash"}); !ok || sel["providerId"] != "custom-gw" {
			t.Fatalf("non-plan config overrode session DefaultProvider: %v", sel)
		}
	})

	t.Run("case-insensitive same-provider dedup and cross-file disable rules", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("PATH", t.TempDir())
		t.Setenv("ZCODE_BUILTIN_PROVIDER_CONFIG_FILE", "")
		t.Setenv("ZCODE_HOME", home)
		dir := filepath.Join(home, "v2")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		providerCfg := `{"config":{"providerConfigRules":{"providerRules":[
			{"providerId":"account:bigmodel-individual-coding-plan","config":{"modelOrder":["glm-5.4","GLM-5.3"],"builtinModelIds":["GLM-5.4","GLM-5.3"]}},
			{"providerId":"GLM","config":{"access":{"type":"api-key"},"personalModelIds":["GLM-5.1"]}}
		]}}}`
		// Disable rules in the second config file with extra whitespace and different case.
		secondCfg := `{"config":{
			"providerConfigRules":{"providerRules":[{"providerId":"GLM","enabled":false}]},
			"modelConfigRules":{"providerModelRules":[{"providerId":" account:bigmodel-individual-coding-plan ","modelId":" glm-5.3 ","config":{"enabled":false}}]}
		}}`
		if err := os.WriteFile(filepath.Join(dir, "provider_config.json"), []byte(providerCfg), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(secondCfg), 0o600); err != nil {
			t.Fatal(err)
		}
		choices, err := FetchZCodeModels()
		if err != nil {
			t.Fatal(err)
		}
		var qualified []ModelChoice
		for _, ch := range choices {
			if strings.Contains(ch.ID, "::") {
				qualified = append(qualified, ch)
			}
		}
		if len(qualified) != 1 || qualified[0].ID != zcodeChinaPlan+"::glm-5.4" || qualified[0].SourceName != "" {
			t.Fatalf("expected 1 deduped choice without duplicate SourceName, got %+v", qualified)
		}
	})

	t.Run("modelSelection falls back to USERPROFILE when HOME and ZCODE_HOME are unset", func(t *testing.T) {
		profile := t.TempDir()
		dir := filepath.Join(profile, ".zcode", "v2")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		cfg := `{"config":{"providerConfigRules":{"providerRules":[
			{"providerId":"account:bigmodel-individual-coding-plan","config":{"modelOrder":["GLM-5.4"]}}
		]}}}`
		if err := os.WriteFile(filepath.Join(dir, "provider_config.json"), []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
		req := RunRequest{
			Model:       "glm-5.4",
			Environment: []string{"USERPROFILE=" + profile, "PATH=" + t.TempDir()},
		}
		sel, ok := (zcodeSessionInfo{DefaultProvider: "GLM"}).modelSelection(req)
		if !ok || sel["providerId"] != zcodeChinaPlan || sel["modelId"] != "GLM-5.4" {
			t.Fatalf("expected USERPROFILE fallback to resolve Coding Plan, got %v (ok=%v)", sel, ok)
		}
	})
}

func TestZCodeBareModelPrefersOfficialPlan(t *testing.T) {
	available := []zcodeModelRef{
		{ProviderID: "GLM", ModelID: "glm-5.3"},
		{ProviderID: zcodeChinaStartPlan, ModelID: "GLM-5.3"},
		{ProviderID: zcodeGlobalTeamPlan, ModelID: "GLM-5.3"},
	}
	for _, tc := range []struct{ input, provider, model string }{
		{"glm-5.3", zcodeGlobalTeamPlan, "GLM-5.3"},
		{"GLM::glm-5.3", "GLM", "glm-5.3"},
		{"GLM/glm-5.3", "GLM", "glm-5.3"},
	} {
		sel, ok := resolveZCodeModelSelection(tc.input, available, "GLM")
		if !ok || sel["providerId"] != tc.provider || sel["modelId"] != tc.model {
			t.Errorf("%s resolved to %v", tc.input, sel)
		}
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
	for _, mode := range []string{"legacy", "choice", "cancel"} {
		t.Run(mode, func(t *testing.T) { checkZCodeUserInput(t, mode) })
	}
}

func checkZCodeUserInput(t *testing.T, mode string) {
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
				if mode != "legacy" && ev.QuestionRequest == nil {
					t.Error("missing live question responder")
				}
				if mode != "legacy" && ev.QuestionRequest != nil {
					q := ev.QuestionRequest
					if q.Reply([]QuestionAnswer{{Selected: []int{99}}}) || !q.Pending() {
						t.Error("invalid choice consumed the question")
					}
					var answers []QuestionAnswer
					if mode == "choice" {
						answers = []QuestionAnswer{{Selected: []int{1}}}
					}
					if !q.Reply(answers) || q.Pending() || q.Reply(nil) {
						t.Error("expected exactly one response")
					}
					return
				}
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
	want := map[string]string{"legacy": "Native RPC bridge", "choice": "[2] ACP adapter", "cancel": "declined"}
	if !strings.Contains(text.String(), "answer="+want[mode]) {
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

func TestZCodeModelSelectionResolution(t *testing.T) {
	snapshot := json.RawMessage(`{
		"session": {
			"sessionId": "sess_snap_1",
			"title": "Demo",
			"titleSource": "generated",
			"model": {"providerId": "account:bigmodel-individual-coding-plan", "modelId": "GLM-5.1"}
		},
		"settings": {
			"model": {
				"available": [
					{"ref": {"providerId": "custom-other", "modelId": "GLM-5.3"}},
					{"ref": {"providerId": "account:bigmodel-individual-coding-plan", "modelId": "GLM-5.3"}},
					{"ref": {"providerId": "openrouter", "modelId": "openai/gpt-4o"}}
				],
				"current": {"providerId": "account:bigmodel-individual-coding-plan", "modelId": "GLM-5.1"},
				"lastUsed": {"providerId": "account:bigmodel-individual-coding-plan", "modelId": "GLM-5.1"}
			}
		}
	}`)
	info := extractZCodeSessionInfo(snapshot)
	if info.ID != "sess_snap_1" || info.DefaultProvider != "account:bigmodel-individual-coding-plan" || len(info.AvailableModels) != 3 {
		t.Fatalf("unexpected session info: %+v", info)
	}

	// Bare model present in multiple providers prefers the session's default provider.
	sel, ok := resolveZCodeModelSelection("GLM-5.3", info.AvailableModels, info.DefaultProvider)
	if !ok || sel["providerId"] != "account:bigmodel-individual-coding-plan" || sel["modelId"] != "GLM-5.3" {
		t.Fatalf("bare model resolution = %+v, ok=%v", sel, ok)
	}

	// Case-insensitive match returns the server's canonical modelId.
	sel, ok = resolveZCodeModelSelection("glm-5.3", info.AvailableModels, info.DefaultProvider)
	if !ok || sel["providerId"] != "account:bigmodel-individual-coding-plan" || sel["modelId"] != "GLM-5.3" {
		t.Fatalf("case-insensitive resolution = %+v, ok=%v", sel, ok)
	}

	// Model ID containing '/' that exists verbatim in available keeps its real providerId.
	sel, ok = resolveZCodeModelSelection("openai/gpt-4o", info.AvailableModels, info.DefaultProvider)
	if !ok || sel["providerId"] != "openrouter" || sel["modelId"] != "openai/gpt-4o" {
		t.Fatalf("slash model in catalog = %+v, ok=%v", sel, ok)
	}

	// Qualified models with slash IDs resolve only within the selected provider.
	sel, ok = resolveZCodeModelSelection("openrouter::OpenAI/GPT-4O", info.AvailableModels, info.DefaultProvider)
	if !ok || sel["providerId"] != "openrouter" || sel["modelId"] != "openai/gpt-4o" {
		t.Fatalf("explicit :: resolution = %+v, ok=%v", sel, ok)
	}

	// Legacy provider/model syntax can still resolve nested model IDs.
	sel, ok = resolveZCodeModelSelection("openrouter/openai/gpt-4o", info.AvailableModels, info.DefaultProvider)
	if !ok || sel["providerId"] != "openrouter" || sel["modelId"] != "openai/gpt-4o" {
		t.Fatalf("provider/model resolution = %+v, ok=%v", sel, ok)
	}

	// With a live catalog an unavailable model must not be invented.
	for _, model := range []string{"openrouter::anthropic/claude-4", "custom-prov/my-model", "GLM-5.4"} {
		if sel, ok := resolveZCodeModelSelection(model, info.AvailableModels, info.DefaultProvider); ok || sel != nil {
			t.Fatalf("unavailable model %q resolved = %+v, ok=%v", model, sel, ok)
		}
	}

	// Older servers without a catalog keep the legacy default provider fallback.
	sel, ok = resolveZCodeModelSelection("GLM-5.4", nil, info.DefaultProvider)
	if !ok || sel["providerId"] != "account:bigmodel-individual-coding-plan" || sel["modelId"] != "GLM-5.4" {
		t.Fatalf("legacy default provider fallback = %+v, ok=%v", sel, ok)
	}

	// Bare model with no available catalog and no defaultProvider must NOT emit an invalid selection.
	if sel, ok := resolveZCodeModelSelection("GLM-5.3", nil, ""); ok || sel != nil {
		t.Fatalf("expected unresolved bare model to be omitted, got %+v, ok=%v", sel, ok)
	}

	// Local ZCode config fallback resolves default provider when server snapshot omits settings.model.
	home := t.TempDir()
	t.Setenv("ZCODE_HOME", home)
	if err := os.MkdirAll(filepath.Join(home, "v2"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "v2", "provider_config.json"), []byte(`{"config":{"defaultModelSelection":{"providerId":"account:zai-individual-coding-plan","modelId":"GLM-5.3"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	sel, ok = (zcodeSessionInfo{}).modelSelection(RunRequest{Provider: ProviderZCode, Model: "GLM-5.3"})
	if got := sel["providerId"]; !ok || got != "account:zai-individual-coding-plan" {
		t.Fatalf("modelSelection(v2) = %q, want account:zai-individual-coding-plan", got)
	}

	homeCLI := t.TempDir()
	t.Setenv("ZCODE_HOME", homeCLI)
	if err := os.MkdirAll(filepath.Join(homeCLI, "cli"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(homeCLI, "cli", "config.json"), []byte(`{"model":{"main":"example-prov/GLM-5"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	sel, ok = (zcodeSessionInfo{}).modelSelection(RunRequest{Provider: ProviderZCode, Model: "GLM-5"})
	if got := sel["providerId"]; !ok || got != "example-prov" {
		t.Fatalf("modelSelection(cli) = %q, want example-prov", got)
	}
}

func TestZCodeModelSelectionLiveRegistrySafety(t *testing.T) {
	plan := zcodeChinaPlan
	available := []zcodeModelRef{
		{ProviderID: "GLM", ModelID: "GLM-5.3-Flash"},
		{ProviderID: plan, ModelID: "GLM-5.3-Flash"},
		{ProviderID: plan, ModelID: "GLM-5.4"},
	}
	for _, tc := range []struct {
		name, raw       string
		models          []zcodeModelRef
		provider, model string
	}{
		{"exact explicit plan", plan + "::GLM-5.3-Flash", available, plan, "GLM-5.3-Flash"},
		{"canonical case", plan + "::glm-5.3-flash", available, plan, "GLM-5.3-Flash"},
		{"explicit API stays API", "GLM::glm-5.3-flash", available, "GLM", "GLM-5.3-Flash"},
		{"legacy explicit plan", plan + "/glm-5.3-flash", available, plan, "GLM-5.3-Flash"},
		{"missing plan cannot switch to API", plan + "::GLM-5.3-Flash", available[:1], "", ""},
		{"missing legacy plan cannot switch", plan + "/GLM-5.3-Flash", available[:1], "", ""},
		{"missing model cannot switch to API", plan + "::GLM-5.3-Flash", []zcodeModelRef{available[0], available[2]}, "", ""},
		{"missing bare model cannot invent default", "unknown-model", available, "", ""},
		{"empty catalog blocks explicit", plan + "::GLM-5.3-Flash", []zcodeModelRef{}, "", ""},
		{"empty catalog blocks bare", "GLM-5.3-Flash", []zcodeModelRef{}, "", ""},
		{"omitted catalog keeps explicit", plan + "::GLM-5.3-Flash", nil, plan, "GLM-5.3-Flash"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sel, ok := resolveZCodeModelSelection(tc.raw, tc.models, "GLM")
			if tc.provider == "" {
				if ok || sel != nil {
					t.Fatalf("unexpected selection: %v", sel)
				}
				return
			}
			if !ok || sel["providerId"] != tc.provider || sel["modelId"] != tc.model {
				t.Fatalf("selection %v (ok=%v), want %s/%s", sel, ok, tc.provider, tc.model)
			}
		})
	}
	for _, tc := range []struct {
		raw   string
		known bool
	}{
		{`{"settings":{"model":{"available":[]}}}`, true},
		{`{"settings":{"model":{"available":[{}]}}}`, true},
		{`{"settings":{"model":{}}}`, false},
		{`{"sessionId":"legacy"}`, false},
	} {
		info := extractZCodeSessionInfo(json.RawMessage(tc.raw))
		if got := info.AvailableModels != nil; got != tc.known {
			t.Fatalf("catalog present = %v, want %v (%s)", got, tc.known, tc.raw)
		}
	}
	// Even with a locally persisted plan, an explicitly empty live catalog is
	// authoritative and must not repopulate from configuration.
	home := t.TempDir()
	t.Setenv("ZCODE_HOME", home)
	if err := os.MkdirAll(filepath.Join(home, "v2"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "v2", "provider_config.json"), []byte(`{"config":{"providerConfigRules":{"providerRules":[{"providerId":"account:bigmodel-individual-coding-plan","config":{"modelOrder":["GLM-5.3-Flash"]}}]}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	info := extractZCodeSessionInfo(json.RawMessage(`{"settings":{"model":{"current":{"providerId":"GLM","modelId":"GLM-5.3-Flash"},"available":[]}}}`))
	if sel, ok := info.modelSelection(RunRequest{Model: "GLM-5.3-Flash"}); ok || sel != nil {
		t.Fatalf("empty live catalog must not consult configured models, got %v", sel)
	}
}

func TestZCodeAppServerStrictV018Schema(t *testing.T) {
	workDir := t.TempDir()
	t.Setenv("ZCODE_HOME", t.TempDir())
	imgPath := filepath.Join(workDir, "shot.png")
	if err := os.WriteFile(imgPath, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x01, 0x02}, 0o600); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	for _, tc := range []struct {
		name      string
		model     string
		images    []string
		wantSub   string
		allowEver bool
	}{
		{
			name:      "bare_model_and_strict_replies",
			model:     "GLM-5.3",
			wantSub:   "strict_ok provider=account:bigmodel-individual-coding-plan model=GLM-5.3 mode=build perm=allow+rules answer=Use strict schema",
			allowEver: true,
		},
		{
			name:    "explicit_bundled_plan",
			model:   "account:bigmodel-individual-coding-plan::GLM-5.4",
			wantSub: "strict_ok provider=account:bigmodel-individual-coding-plan model=GLM-5.4",
		},
		{
			name:    "explicit_api_key",
			model:   "GLM::GLM-5.3",
			wantSub: "strict_ok provider=GLM model=GLM-5.3",
		},
		{
			name:    "multimodal_strict_attachments",
			model:   "GLM-5.3",
			images:  []string{imgPath},
			wantSub: "strict_ok provider=account:bigmodel-individual-coding-plan model=GLM-5.3 mode=build att_kind=image",
		},
		{
			name:    "bare_model_no_provider_omits_selection",
			model:   "GLM-5.3",
			wantSub: "strict_no_provider_ok mode=build has_sel=false",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("COVE_TEST_ZCODE_HELPER", "1")
			scenario := "strict_v018"
			if tc.name == "bare_model_no_provider_omits_selection" {
				scenario = "strict_v018_no_provider"
			}
			t.Setenv("COVE_TEST_ZCODE_SCENARIO", scenario)

			var (
				mu       sync.Mutex
				text     strings.Builder
				approved bool
				answered bool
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
					Prompt:       "Check strict schema",
					Model:        tc.model,
					Mode:         ModeZCodeBuild,
					Images:       tc.images,
				},
				func(ev Event) {
					mu.Lock()
					if ev.Kind == EventError {
						t.Errorf("unexpected error: %s", ev.Err)
					}
					if ev.Kind == EventText {
						text.WriteString(ev.Text)
					}
					needApprove := ev.Kind == EventApproval && !approved
					if needApprove {
						approved = true
					}
					needAnswer := ev.Kind == EventQuestions && !answered
					if needAnswer {
						answered = true
					}
					mu.Unlock()
					if needApprove {
						go func(apID string) {
							<-handleReady
							dec := ApprovalAllowOnce
							if tc.allowEver {
								dec = ApprovalAllowAlways
							}
							handle.ResolveApproval(apID, dec)
						}(ev.ApprovalID)
					}
					if needAnswer {
						go func(qid string) {
							<-handleReady
							handle.ResolveUserInput(qid, "Use strict schema")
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
				t.Fatal("timed out waiting for strict ZCode turn")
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

func TestZCodeBackgroundShell(t *testing.T) {
	t.Setenv("ZCODE_HOME", t.TempDir())
	t.Setenv("COVE_TEST_ZCODE_HELPER", "1")
	t.Setenv("COVE_TEST_ZCODE_SCENARIO", "background_shell")
	events := make(chan Event, 32)
	req := RunRequest{Provider: ProviderZCode, WorktreePath: t.TempDir(), Prompt: "mock task", MonitorTasks: true}
	h, err := startZCodeAppServerWithArgs(t.Context(), os.Args[0], []string{"-test.run=^TestHelperZCodeServer$"}, req, func(e Event) { events <- e })
	if err != nil {
		t.Fatal(err)
	}
	defer h.Cancel()
	var live, stopped, reply bool
	timeout := time.After(5 * time.Second)
	for {
		select {
		case e := <-events:
			switch e.Kind {
			case EventBackgroundTasks:
				live = len(e.Tasks) == 1 && e.Tasks[0].ID == "server"
			case EventTurnCompleted:
				if live && !stopped {
					if h.StopTask("unrelated") || !h.StopTask("server") {
						t.Fatal("incorrect stop scope")
					}
					stopped = true
				}
			case EventText:
				reply = e.Text == "mock final"
			case EventDone:
				if live || !stopped || !reply {
					t.Fatalf("live=%v stopped=%v reply=%v", live, stopped, reply)
				}
				return
			case EventError:
				t.Fatal(e.Err)
			}
		case <-timeout:
			t.Fatal("did not release shell")
		}
	}
}

func TestZCodeSubagentTurns(t *testing.T) {
	t.Setenv("ZCODE_HOME", t.TempDir())
	t.Setenv("COVE_TEST_ZCODE_HELPER", "1")
	for _, scenario := range []string{"parallel", "merged", "child_failure", "cancel_wait", "server_cancel"} {
		t.Run(scenario, func(t *testing.T) {
			t.Setenv("COVE_TEST_ZCODE_SCENARIO", scenario)
			events := make(chan Event, 32)
			req := RunRequest{Provider: ProviderZCode, WorktreePath: t.TempDir(), Prompt: "Mock request"}
			h, err := startZCodeAppServerWithArgs(t.Context(), os.Args[0], []string{"-test.run=^TestHelperZCodeServer$"}, req, func(e Event) { events <- e })
			if err != nil {
				t.Fatal(err)
			}
			defer h.Cancel()
			timeout := time.After(5 * time.Second)
			var reply string
			completed := 0
			for {
				select {
				case e := <-events:
					switch e.Kind {
					case EventText:
						reply += e.Text
						if scenario == "cancel_wait" {
							h.Cancel()
						}
					case EventTurnCompleted:
						completed++
						if !strings.HasSuffix(reply, "final") {
							t.Fatalf("completed before parent summary, reply %q", reply)
						}
					case EventError:
						t.Fatal(e.Err)
					case EventDone:
						if scenario == "cancel_wait" || scenario == "server_cancel" {
							if e.Outcome != TurnCancelled || completed != 0 {
								t.Fatalf("cancel outcome %q, completions %d", e.Outcome, completed)
							}
						} else if completed != 1 || e.Outcome != "" {
							t.Fatalf("outcome %q, completions %d", e.Outcome, completed)
						}
						if scenario == "parallel" && reply != "waiting\n\nfirst result\n\nfinal" {
							t.Fatalf("unexpected combined reply %q", reply)
						}
						return
					}
				case <-timeout:
					t.Fatal("parent did not settle")
				}
			}
		})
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
		sessionID        = "sess_zcode_001"
		selectedProvider string
		selectedModel    string
		setModel         map[string]any
		selectedMode     string
		legacySub        bool
		createdMCPNames  []string
	)
	isStrict := scenario == "strict_v018" || scenario == "strict_v018_no_provider"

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

		if scenario == "reasoning" {
			switch method {
			case "session/create", "session/resume":
				current := `{"providerId":"demo","modelId":"plain"}`
				if method == "session/resume" {
					current = `{"providerId":"demo","modelId":"alpha","options":{"reasoningLevel":"low"}}`
				}
				writeObj(map[string]any{"id": id, "result": json.RawMessage(`{
					"session":{"sessionId":"sess_existing"},
					"settings":{"model":{"current":` + current + `,"available":[
						{"ref":{"providerId":"other","modelId":"alpha"},"reasoning":{"levels":[{"value":"enabled"}],"defaultLevel":"enabled"}},
						{"ref":{"providerId":"demo","modelId":"alpha"},"reasoning":{"levels":[{"value":"low"},{"value":"high"},{"value":"max"}],"defaultLevel":"high"}},
						{"ref":{"providerId":"demo","modelId":"beta"},"reasoning":{"levels":[{"value":"low"},{"value":"max"}]}},
						{"ref":{"providerId":"demo","modelId":"plain"}}
					]}}
				}`)})
				continue
			case "session/setModel":
				setModel, _ = params["model"].(map[string]any)
			case "session/send":
				if scenario == "reject_mode" {
					writeObj(map[string]any{"id": id, "error": map[string]any{"code": -32602, "message": "unexpected send"}})
					continue
				}
				sel, _ := params["modelSelection"].(map[string]any)
				if sel == nil || !reflect.DeepEqual(setModel, sel) {
					writeObj(map[string]any{"id": id, "error": map[string]any{"code": -32602, "message": "missing or inconsistent model selection"}})
					continue
				}
				options, _ := sel["options"].(map[string]any)
				level, _ := options["reasoningLevel"].(string)
				if sel["modelId"] == "alpha" && level == "" {
					writeObj(map[string]any{"id": id, "error": map[string]any{"code": -32603, "message": "Reasoning level is required"}})
					continue
				}
				writeObj(map[string]any{"id": id, "result": map[string]any{"accepted": true}})
				writeObj(map[string]any{"method": "session/event", "params": map[string]any{
					"sessionId": "sess_existing", "type": "model.streaming",
					"payload": map[string]any{"kind": "text_delta", "delta": fmt.Sprintf("%s/%s=%s", sel["providerId"], sel["modelId"], level)},
				}})
				writeObj(map[string]any{"method": "session/event", "params": map[string]any{
					"sessionId": "sess_existing", "type": "turn.completed", "payload": map[string]any{"outcome": "done"},
				}})
				continue
			}
		}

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
			if strings.HasPrefix(scenario, "registry_") && scenario != "registry_reject_legacy" {
				available := []map[string]any{
					{"ref": map[string]any{"providerId": "GLM", "modelId": "GLM-5.3-Flash"}},
				}
				if scenario == "registry_empty" {
					available = []map[string]any{}
				} else if scenario == "registry_reject_model" {
					available = append(available, map[string]any{"ref": map[string]any{"providerId": zcodeChinaPlan, "modelId": "GLM-5.3-Flash"}})
				}
				result["settings"] = map[string]any{"model": map[string]any{
					"available": available,
					"current":   map[string]any{"providerId": "GLM", "modelId": "GLM-5.3-Flash"},
				}}
			} else if scenario == "full_turn" {
				result = map[string]any{"session": map[string]any{
					"sessionId": sessionID, "title": "New session", "titleSource": "default",
				}}
			} else if scenario == "strict_v018" {
				result = map[string]any{
					"session": map[string]any{
						"sessionId": sessionID, "title": "", "titleSource": "default",
						"model": map[string]any{"providerId": "account:bigmodel-individual-coding-plan", "modelId": "GLM-5.1"},
					},
					"settings": map[string]any{
						"model": map[string]any{
							"available": []map[string]any{
								{"ref": map[string]any{"providerId": "GLM", "modelId": "GLM-5.3"}},
								{"ref": map[string]any{"providerId": "account:bigmodel-individual-coding-plan", "modelId": "GLM-5.3"}},
								{"ref": map[string]any{"providerId": "account:bigmodel-individual-coding-plan", "modelId": "GLM-5.4"}},
								{"ref": map[string]any{"providerId": "account:bigmodel-individual-coding-plan", "modelId": "GLM-5.1"}},
							},
							"current": map[string]any{"providerId": "GLM", "modelId": "GLM-5.1"},
						},
					},
				}
			}
			writeObj(map[string]any{"id": id, "result": result})

		case "session/resume":
			if scenario == "resume_failure" {
				writeObj(map[string]any{"id": id, "error": map[string]any{"code": -32000, "message": "unavailable"}})
				continue
			}
			if sid, ok := params["sessionId"].(string); ok && sid != "" {
				sessionID = sid
			}
			if scenario == "resume_mismatch" {
				sessionID = "different"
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
			if scenario == "reject_mode" {
				writeObj(map[string]any{"id": id, "error": map[string]any{"code": -32602, "message": "plan unavailable"}})
				continue
			}
			if m, ok := params["mode"].(string); ok {
				selectedMode = m
			}
			writeObj(map[string]any{"id": id, "result": map[string]any{}})

		case "session/setModel":
			if strings.HasPrefix(scenario, "registry_") {
				if err := os.WriteFile(os.Getenv("COVE_TEST_ZCODE_SET_MODEL"), []byte("setModel"), 0o600); err != nil {
					os.Exit(96)
				}
				writeObj(map[string]any{"id": id, "error": map[string]any{"code": -32602, "message": "Provider Registry model unavailable"}})
				continue
			}
			if isStrict {
				allowed := map[string]bool{"sessionId": true, "model": true, "expectedRevision": true, "persistAsWorkspaceLastUsed": true}
				for k := range params {
					if !allowed[k] {
						writeObj(map[string]any{"id": id, "error": map[string]any{"code": -32602, "message": fmt.Sprintf("Invalid params — (root): Unrecognized key: %q", k)}})
						goto nextLine
					}
				}
				m, _ := params["model"].(map[string]any)
				prov, _ := m["providerId"].(string)
				mid, _ := m["modelId"].(string)
				if strings.TrimSpace(prov) == "" || strings.TrimSpace(mid) == "" {
					writeObj(map[string]any{"id": id, "error": map[string]any{"code": -32602, "message": "Invalid params — model.providerId/modelId required"}})
					continue
				}
				selectedProvider = prov
				selectedModel = mid
				writeObj(map[string]any{"id": id, "result": map[string]any{}})
				continue
			}
			if m, ok := params["model"].(map[string]any); ok {
				if mid, ok := m["modelId"].(string); ok {
					selectedModel = mid
				}
			} else if m, ok := params["modelId"].(string); ok {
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
			if strings.HasPrefix(scenario, "registry_") {
				if err := os.WriteFile(os.Getenv("COVE_TEST_ZCODE_SEND"), []byte("send"), 0o600); err != nil {
					os.Exit(97)
				}
				writeObj(map[string]any{"id": id, "error": map[string]any{"code": -32602, "message": "unexpected send"}})
				continue
			}
			if scenario == "reject_mode" {
				writeObj(map[string]any{"id": id, "error": map[string]any{"code": -32602, "message": "unexpected send"}})
				continue
			}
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
			if isStrict {
				// Enforce ZCode v0.18.4 strict Ihn schema on session/send.
				allowed := map[string]bool{
					"sessionId": true, "modelSelection": true, "modelSelectionBasis": true,
					"modelExecution": true, "inputId": true, "queryId": true,
					"content": true, "attachments": true, "browserAmbientContext": true,
					"expectedRevision": true, "expectedProviderRevision": true,
					"automationId": true, "offPeakTaskId": true, "offPeakRunType": true,
					"botDeliveryTarget": true, "toolDenylist": true,
				}
				var issues []string
				if _, ok := params["content"].(string); !ok {
					issues = append(issues, "content: Invalid input: expected string")
				}
				if rawSel, exists := params["modelSelection"]; exists {
					sel, ok := rawSel.(map[string]any)
					if !ok {
						issues = append(issues, "modelSelection: Invalid input: expected object")
					} else {
						if prov, _ := sel["providerId"].(string); strings.TrimSpace(prov) == "" {
							issues = append(issues, "modelSelection.providerId: Invalid input: expected string, received undefined")
						}
						if mid, _ := sel["modelId"].(string); strings.TrimSpace(mid) == "" {
							issues = append(issues, "modelSelection.modelId: Invalid input: expected string, received undefined")
						}
					}
				}
				for k := range params {
					if !allowed[k] {
						issues = append(issues, fmt.Sprintf("(root): Unrecognized key: %q", k))
					}
				}
				if len(issues) > 0 {
					writeObj(map[string]any{
						"id":    id,
						"error": map[string]any{"code": -32602, "message": "Invalid params — " + strings.Join(issues, "; ")},
					})
					continue
				}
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
				if prov, ok := sel["providerId"].(string); ok && prov != "" {
					selectedProvider = prov
				}
				if mid, ok := sel["modelId"].(string); ok && mid != "" {
					selectedModel = mid
				}
			}
			writeObj(map[string]any{"id": id, "result": map[string]any{"accepted": true}})

			switch scenario {
			case "parallel", "merged", "child_failure", "cancel_wait", "server_cancel", "background_shell":
				event := func(kind string, payload any) {
					writeObj(map[string]any{"method": "session/event", "params": map[string]any{
						"sessionId": sessionID, "event": map[string]any{"type": kind, "payload": payload},
					}})
				}
				task := func(id, status string) {
					event("session.updated", map[string]string{"taskId": id, "taskKind": "subagent", "status": status})
				}
				resume := func(id string) {
					event("turn.started", map[string]any{"originMeta": map[string]any{
						"backgroundSource": "subagent", "workId": id, "subagentResult": map[string]string{"status": "completed"},
					}})
				}
				event("turn.started", nil)
				if scenario == "background_shell" {
					event("session.updated", map[string]any{"taskId": "server", "taskKind": "bash", "status": "running", "cancellable": true, "command": "mock run"})
					event("turn.completed", nil)
					continue
				}
				event("session.updated", map[string]string{"taskId": "server", "taskKind": "bash", "status": "running"})
				switch scenario {
				case "parallel", "cancel_wait":
					task("a", "running")
					task("a", "running")
					task("b", "running")
					if scenario == "parallel" {
						event("model.streaming", map[string]string{"kind": "text_delta", "delta": "waiting"})
					}
					event("turn.completed", nil)
					if scenario == "cancel_wait" {
						event("model.streaming", map[string]string{"kind": "text_delta", "delta": "waiting"})
						continue
					}
					resume("a")
					task("a", "completed")
					task("b", "completed")
					event("model.streaming", map[string]string{"kind": "text_delta", "delta": "first result"})
					event("turn.completed", map[string]bool{"backgroundSubagentResultConsumed": true})
					resume("b")
				case "server_cancel":
					task("a", "running")
					event("turn.completed", map[string]string{"resultType": "cancelled"})
					continue
				case "merged":
					task("a", "running")
					task("a", "completed")
				case "child_failure":
					writeObj(json.RawMessage(`{"method":"session/event","params":{"sessionId":"child","type":"turn.failed","payload":{"message":"mock child failure"}}}`))
				}
				event("model.streaming", map[string]string{"kind": "text_delta", "delta": "final"})
				event("turn.completed", map[string]bool{"backgroundSubagentResultConsumed": true})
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
					} else if uiResp.Result.Action == "decline" {
						ans = "declined"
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

			case "strict_v018":
				if atts, ok := params["attachments"].([]any); ok && len(atts) > 0 {
					att0, _ := atts[0].(map[string]any)
					attKind, _ := att0["kind"].(string)
					if att0["localPath"] == nil || att0["dataBase64"] == nil || att0["filename"] == nil {
						attKind = "missing_v018_fields"
					}
					writeObj(map[string]any{
						"method": "session/event",
						"params": map[string]any{
							"sessionId": sessionID,
							"type":      "model.streaming",
							"payload": map[string]any{
								"kind":  "text_delta",
								"delta": fmt.Sprintf("strict_ok provider=%s model=%s mode=%s att_kind=%s", selectedProvider, selectedModel, selectedMode, attKind),
							},
						},
					})
				} else {
					// Validate strict Dj permission reply (no scope/remember) and strict cje user-input reply (no root answer/cancelled).
					writeObj(map[string]any{
						"id":     "srv-perm-strict",
						"method": "interaction/requestPermission",
						"params": map[string]any{
							"sessionId": sessionID,
							"toolName":  "Bash",
							"riskLevel": "high",
							"input":     map[string]any{"command": "go test ./..."},
						},
					})
					permSummary := "invalid"
					if sc.Scan() {
						var resp struct {
							Result map[string]any `json:"result"`
						}
						_ = json.Unmarshal([]byte(sc.Text()), &resp)
						allowedKeys := map[string]bool{"decision": true, "reason": true, "modifiedInput": true, "permissionUpdates": true}
						strictOK := true
						for k := range resp.Result {
							if !allowedKeys[k] {
								strictOK = false
							}
						}
						if strictOK && resp.Result["decision"] == "allow" {
							if ups, ok := resp.Result["permissionUpdates"].([]any); ok && len(ups) > 0 {
								permSummary = "allow+rules"
							} else {
								permSummary = "allow"
							}
						}
					}

					writeObj(map[string]any{
						"id":     "srv-ui-strict",
						"method": "interaction/requestUserInput",
						"params": map[string]any{
							"sessionId": sessionID,
							"prompt":    "Select mode:",
							"questions": []map[string]any{
								{
									"id":    "q1",
									"title": "Schema",
									"options": []map[string]any{
										{"label": "Use strict schema"},
									},
								},
							},
						},
					})
					ans := "invalid"
					if sc.Scan() {
						var resp struct {
							Result map[string]any `json:"result"`
						}
						_ = json.Unmarshal([]byte(sc.Text()), &resp)
						allowedKeys := map[string]bool{"action": true, "content": true, "reason": true}
						strictOK := true
						for k := range resp.Result {
							if !allowedKeys[k] {
								strictOK = false
							}
						}
						if strictOK && resp.Result["action"] == "accept" {
							if content, ok := resp.Result["content"].(map[string]any); ok {
								ans, _ = content["answer"].(string)
							}
						}
					}
					writeObj(map[string]any{
						"method": "session/event",
						"params": map[string]any{
							"sessionId": sessionID,
							"type":      "model.streaming",
							"payload": map[string]any{
								"kind":  "text_delta",
								"delta": fmt.Sprintf("strict_ok provider=%s model=%s mode=%s perm=%s answer=%s", selectedProvider, selectedModel, selectedMode, permSummary, ans),
							},
						},
					})
				}
				writeObj(map[string]any{
					"method": "session/event",
					"params": map[string]any{
						"sessionId": sessionID,
						"type":      "turn.completed",
						"payload":   map[string]any{"outcome": "done"},
					},
				})

			case "strict_v018_no_provider":
				_, hasSel := params["modelSelection"]
				writeObj(map[string]any{
					"method": "session/event",
					"params": map[string]any{
						"sessionId": sessionID,
						"type":      "model.streaming",
						"payload": map[string]any{
							"kind":  "text_delta",
							"delta": fmt.Sprintf("strict_no_provider_ok mode=%s has_sel=%v", selectedMode, hasSel),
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

			case "reannounce_interactions":
				for _, srvID := range []string{"server-1", "server-2", "server-3"} {
					writeObj(map[string]any{
						"id":     srvID,
						"method": "interaction/requestPermission",
						"params": map[string]any{
							"sessionId": sessionID,
							"requestId": "req-perm-1",
							"toolName":  "Bash",
							"riskLevel": "high",
							"input":     map[string]any{"command": "go test ./..."},
						},
					})
				}
				writeObj(map[string]any{
					"method": "session/event",
					"params": map[string]any{
						"sessionId": sessionID,
						"type":      "model.streaming",
						"payload":   map[string]any{"kind": "text_delta", "delta": "[perm-ready]"},
					},
				})
				permID := "missing"
				permDecision := "missing"
				if sc.Scan() {
					var resp struct {
						ID     string `json:"id"`
						Result struct {
							Decision string `json:"decision"`
						} `json:"result"`
					}
					_ = json.Unmarshal([]byte(sc.Text()), &resp)
					permID = resp.ID
					permDecision = resp.Result.Decision
				}
				// Stale reannounce arriving after resolution must be ignored.
				writeObj(map[string]any{
					"id":     "server-4",
					"method": "interaction/requestPermission",
					"params": map[string]any{
						"sessionId": sessionID,
						"requestId": "req-perm-1",
						"toolName":  "Bash",
						"riskLevel": "high",
						"input":     map[string]any{"command": "go test ./..."},
					},
				})

				for _, srvID := range []string{"server-5", "server-6", "server-7"} {
					writeObj(map[string]any{
						"id":     srvID,
						"method": "interaction/requestUserInput",
						"params": map[string]any{
							"sessionId": sessionID,
							"requestId": "req-q-1",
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
				}
				writeObj(map[string]any{
					"method": "session/event",
					"params": map[string]any{
						"sessionId": sessionID,
						"type":      "model.streaming",
						"payload":   map[string]any{"kind": "text_delta", "delta": "[q-ready]"},
					},
				})
				qReplyID := "missing"
				qAns := "missing"
				if sc.Scan() {
					var resp struct {
						ID     string `json:"id"`
						Result struct {
							Action  string `json:"action"`
							Content struct {
								Answer string `json:"answer"`
							} `json:"content"`
						} `json:"result"`
					}
					_ = json.Unmarshal([]byte(sc.Text()), &resp)
					qReplyID = resp.ID
					if resp.Result.Action == "accept" {
						qAns = resp.Result.Content.Answer
					}
				}
				// Stale reannounce arriving after resolution must be ignored.
				writeObj(map[string]any{
					"id":     "server-8",
					"method": "interaction/requestUserInput",
					"params": map[string]any{
						"sessionId": sessionID,
						"requestId": "req-q-1",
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
				writeObj(map[string]any{
					"method": "session/event",
					"params": map[string]any{
						"sessionId": sessionID,
						"type":      "model.streaming",
						"payload": map[string]any{
							"kind":  "text_delta",
							"delta": fmt.Sprintf("perm=%s:%s q=%s:%s", permID, permDecision, qReplyID, qAns),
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

		case "session/cancelBackgroundTask":
			if params["sessionId"] != sessionID || params["taskId"] != "server" {
				os.Exit(89)
			}
			writeObj(map[string]any{"id": id, "result": map[string]any{"taskId": "server", "cancelled": true}})
			writeObj(json.RawMessage(`{"method":"session/event","params":{"sessionId":"sess_zcode_001","type":"session.updated","payload":{"taskId":"server","taskKind":"bash","status":"killed"}}}`))
			writeObj(json.RawMessage(`{"method":"session/event","params":{"sessionId":"sess_zcode_001","type":"turn.started","payload":{"originMeta":{"workId":"server","backgroundSource":"bash"}}}}`))
			writeObj(json.RawMessage(`{"method":"session/event","params":{"sessionId":"sess_zcode_001","type":"model.streaming","payload":{"kind":"text_delta","delta":"mock final"}}}`))
			writeObj(json.RawMessage(`{"method":"session/event","params":{"sessionId":"sess_zcode_001","type":"turn.completed","payload":{}}}`))
		case "session/stop":
			os.Exit(0)
		}
	nextLine:
	}
	os.Exit(0)
}

func TestZCodeDeduplicatesReannouncedInteractions(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	workDir := t.TempDir()
	t.Setenv("COVE_TEST_ZCODE_HELPER", "1")
	t.Setenv("COVE_TEST_ZCODE_SCENARIO", "reannounce_interactions")

	var (
		mu              sync.Mutex
		approvalCount   int
		questionCount   int
		approvalID      string
		questionRequest QuestionResponder
		text            strings.Builder
		handle          *RunHandle
	)
	handleReady := make(chan struct{})

	h, err := startZCodeAppServerWithArgs(
		context.Background(),
		exe,
		[]string{"-test.run=^TestHelperZCodeServer$"},
		RunRequest{
			Provider:     ProviderZCode,
			WorktreePath: workDir,
			Prompt:       "Test reannounced interactions",
		},
		func(ev Event) {
			mu.Lock()
			switch ev.Kind {
			case EventError:
				t.Errorf("unexpected error: %s", ev.Err)
			case EventApproval:
				approvalCount++
				if approvalID == "" {
					approvalID = ev.ApprovalID
				}
			case EventQuestions:
				questionCount++
				if questionRequest == nil {
					questionRequest = ev.QuestionRequest
				}
			case EventText:
				text.WriteString(ev.Text)
				if ev.Text == "[perm-ready]" {
					apID := approvalID
					mu.Unlock()
					go func() {
						<-handleReady
						if !handle.ResolveApproval(apID, ApprovalAllowOnce) {
							t.Errorf("ResolveApproval(%q) returned false", apID)
						}
					}()
					return
				}
				if ev.Text == "[q-ready]" {
					qReq := questionRequest
					mu.Unlock()
					if qReq == nil {
						t.Error("missing QuestionRequest before [q-ready]")
						return
					}
					if !qReq.Reply([]QuestionAnswer{{Selected: []int{0}}}) {
						t.Error("QuestionRequest.Reply returned false")
					}
					return
				}
			}
			mu.Unlock()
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
		t.Fatal("timed out waiting for reannounce_interactions turn")
	}

	mu.Lock()
	defer mu.Unlock()
	if approvalCount != 1 {
		t.Fatalf("expected 1 EventApproval after reannounces, got %d", approvalCount)
	}
	if questionCount != 1 {
		t.Fatalf("expected 1 EventQuestions after reannounces, got %d", questionCount)
	}
	got := text.String()
	if !strings.Contains(got, "perm=server-3:allow") {
		t.Fatalf("expected permission reply to latest server-3, got %q", got)
	}
	if !strings.Contains(got, "q=server-7:[1] Native RPC bridge") {
		t.Fatalf("expected user input reply to latest server-7, got %q", got)
	}
}

func TestZCodeResumeRejectedModeStopsSend(t *testing.T) {
	t.Setenv("ZCODE_HOME", t.TempDir())
	t.Setenv("COVE_TEST_ZCODE_HELPER", "1")
	t.Setenv("COVE_TEST_ZCODE_SCENARIO", "reject_mode")
	req := RunRequest{Provider: ProviderZCode, WorktreePath: t.TempDir(), SessionID: "mock-session", Prompt: "Sample", Mode: ModeZCodePlan}
	events := make(chan Event, 32)
	h, err := startZCodeAppServerWithArgs(t.Context(), os.Args[0], []string{"-test.run=^TestHelperZCodeServer$"}, req, func(e Event) { events <- e })
	if err != nil {
		t.Fatal(err)
	}
	<-h.Done()
	close(events)
	var failure string
	for e := range events {
		if e.Kind == EventError {
			failure = e.Err
		}
	}
	if !strings.Contains(failure, "session/setMode") || !strings.Contains(failure, "plan unavailable") {
		t.Fatalf("expected mode failure before send, got %q", failure)
	}
}

func TestZCodeUnavailableSelectionStopsBeforeSend(t *testing.T) {
	for _, tc := range []struct {
		scenario     string
		wantSetModel bool
		wantError    string
	}{
		{"registry_missing_plan", false, "unavailable in the current CLI registry"},
		{"registry_empty", false, "unavailable in the current CLI registry"},
		{"registry_reject_model", true, "session/setModel (request not sent): Provider Registry"},
		{"registry_reject_legacy", true, "session/setModel (request not sent): Provider Registry"},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			t.Setenv("ZCODE_HOME", t.TempDir())
			t.Setenv("COVE_TEST_ZCODE_HELPER", "1")
			t.Setenv("COVE_TEST_ZCODE_SCENARIO", tc.scenario)
			markers := t.TempDir()
			setModelPath := filepath.Join(markers, "set-model")
			sendPath := filepath.Join(markers, "send")
			t.Setenv("COVE_TEST_ZCODE_SET_MODEL", setModelPath)
			t.Setenv("COVE_TEST_ZCODE_SEND", sendPath)
			req := RunRequest{Provider: ProviderZCode, WorktreePath: t.TempDir(), Prompt: "Offline mock request", Model: zcodeChinaPlan + "::GLM-5.3-Flash"}
			events := make(chan Event, 32)
			h, err := startZCodeAppServerWithArgs(t.Context(), os.Args[0], []string{"-test.run=^TestHelperZCodeServer$"}, req, func(e Event) { events <- e })
			if err != nil {
				t.Fatal(err)
			}
			defer h.Cancel()
			select {
			case <-h.Done():
			case <-time.After(10 * time.Second):
				t.Fatal("timed out waiting for model rejection")
			}
			close(events)
			var failure string
			var outcome string
			for e := range events {
				if e.Kind == EventError {
					failure = e.Err
				}
				if e.Kind == EventDone {
					outcome = string(e.Outcome)
				}
				if e.Kind == EventTurnCompleted {
					t.Fatal("rejected model completed a turn")
				}
			}
			if !strings.Contains(failure, tc.wantError) || outcome != string(TurnFailed) {
				t.Fatalf("expected failure before send: error=%q outcome=%q", failure, outcome)
			}
			if _, err := os.Stat(sendPath); !os.IsNotExist(err) {
				t.Fatalf("send must not be called, stat error=%v", err)
			}
			if _, err := os.Stat(setModelPath); tc.wantSetModel && err != nil || !tc.wantSetModel && !os.IsNotExist(err) {
				t.Fatalf("setModel call mismatch: want=%v stat error=%v", tc.wantSetModel, err)
			}
		})
	}
}

func TestZCodeCatalogProbeNeverSends(t *testing.T) {
	for _, scenario := range []string{"registry_missing_plan", "registry_empty"} {
		t.Run(scenario, func(t *testing.T) {
			t.Setenv("COVE_TEST_ZCODE_HELPER", "1")
			t.Setenv("COVE_TEST_ZCODE_SCENARIO", scenario)
			t.Setenv("ZCODE_HOME", t.TempDir())
			markers := t.TempDir()
			sendPath := filepath.Join(markers, "send")
			modelPath := filepath.Join(markers, "model")
			t.Setenv("COVE_TEST_ZCODE_SEND", sendPath)
			t.Setenv("COVE_TEST_ZCODE_SET_MODEL", modelPath)
			var info zcodeSessionInfo
			req := RunRequest{Provider: ProviderZCode, WorktreePath: t.TempDir(), zcodeCatalogProbe: func(v zcodeSessionInfo) { info = v }}
			h, err := startZCodeAppServerWithArgs(t.Context(), os.Args[0], []string{"-test.run=^TestHelperZCodeServer$"}, req, func(Event) {})
			if err != nil {
				t.Fatal(err)
			}
			defer h.Cancel()
			select {
			case <-h.Done():
			case <-time.After(10 * time.Second):
				t.Fatal("probe timed out")
			}
			if info.AvailableModels == nil {
				t.Fatal("explicit registry must not disappear")
			}
			choices := zcodeLiveModelChoices(info)
			for _, c := range choices {
				if strings.HasPrefix(c.ID, zcodeChinaPlan+"::") {
					t.Fatal("unavailable plan must not appear")
				}
			}
			if scenario == "registry_empty" && len(choices) != 0 {
				t.Fatalf("empty registry should remain empty: %v", choices)
			}
			for _, path := range []string{sendPath, modelPath} {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("probe must not change model/send: %v", err)
				}
			}
		})
	}
}
