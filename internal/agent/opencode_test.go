package agent

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestOpenCodeACPTurnPermissionsAndEnv(t *testing.T) {
	workDir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	t.Setenv("COVE_TEST_ACP_HELPER", "1")
	t.Setenv("COVE_TEST_ACP_SCENARIO", "opencode_env")

	var (
		mu       sync.Mutex
		events   []Event
		approved bool
		handle   *RunHandle
	)
	var handleReady = make(chan struct{})

	h, err := startOpenCodeACPWithArgs(
		context.Background(),
		exe,
		[]string{"-test.run=^TestHelperACPServer$"},
		RunRequest{
			Provider:     ProviderOpenCode,
			WorktreePath: workDir,
			Prompt:       "Run tests and inspect the repo",
			Model:        "anthropic/claude-sonnet-4-5",
			Mode:         ModeOpenCodeAllowAll,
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
		t.Fatalf("startOpenCodeACPWithArgs: %v", err)
	}
	handle = h
	close(handleReady)

	select {
	case <-h.Done():
	case <-time.After(10 * time.Second):
		h.Cancel()
		t.Fatal("timed out waiting for OpenCode ACP turn to complete")
	}

	mu.Lock()
	defer mu.Unlock()

	var (
		gotSession  string
		gotApproval *Event
		gotText     strings.Builder
		gotDone     bool
	)
	for i := range events {
		ev := events[i]
		switch ev.Kind {
		case EventSession:
			gotSession = ev.SessionID
		case EventApproval:
			cp := ev
			gotApproval = &cp
		case EventText:
			gotText.WriteString(ev.Text)
		case EventDone:
			gotDone = true
		case EventError:
			t.Fatalf("unexpected EventError: %s", ev.Err)
		}
	}

	if gotSession != "acp-sess-101" {
		t.Fatalf("expected session acp-sess-101, got %q", gotSession)
	}
	if gotApproval == nil {
		t.Fatal("expected EventApproval from OpenCode ACP server")
	}
	if !strings.Contains(gotApproval.ApprovalNote, "OpenCode") && !strings.Contains(gotApproval.ApprovalNote, "Create pull request") {
		t.Fatalf("expected OpenCode approval note, got %q", gotApproval.ApprovalNote)
	}
	if !strings.Contains(gotText.String(), `perm={"*":"allow"}`) {
		t.Fatalf("expected OPENCODE_PERMISSION env echoed by helper, got %q", gotText.String())
	}
	if !strings.Contains(gotText.String(), "mode=build") {
		t.Fatalf("expected session/set_mode build, got %q", gotText.String())
	}
	if !strings.Contains(gotText.String(), "model=anthropic/claude-sonnet-4-5") {
		t.Fatalf("expected session/set_model anthropic/claude-sonnet-4-5, got %q", gotText.String())
	}
	if !gotDone {
		t.Fatal("expected EventDone at end of OpenCode ACP turn")
	}
}

func TestOpenCodePlanModeAndEnv(t *testing.T) {
	if got := openCodeACPModeID(RunRequest{Provider: ProviderOpenCode, Mode: ModeOpenCodePlan}); got != "plan" {
		t.Fatalf("expected plan modeId, got %q", got)
	}
	if got := openCodeACPModeID(RunRequest{Provider: ProviderOpenCode, Mode: ModeOpenCodeBuild}); got != "build" {
		t.Fatalf("expected build modeId, got %q", got)
	}
	if env := buildOpenCodeACPEnv(RunRequest{Provider: ProviderOpenCode, Mode: ModeOpenCodeBuild}); len(env) != 0 {
		t.Fatalf("expected no extra env for build mode, got %v", env)
	}
	if env := buildOpenCodeACPEnv(RunRequest{Provider: ProviderOpenCode, Mode: ModeOpenCodePlan}); len(env) != 0 {
		t.Fatalf("expected no extra env for plan mode, got %v", env)
	}
	env := buildOpenCodeACPEnv(RunRequest{Provider: ProviderOpenCode, Mode: ModeOpenCodeAllowAll})
	if len(env) != 1 || env[0] != `OPENCODE_PERMISSION={"*":"allow"}` {
		t.Fatalf("unexpected allow-all env: %v", env)
	}
}

func TestParseOpenCodeModels(t *testing.T) {
	raw := strings.Join([]string{
		"",
		"anthropic/claude-sonnet-4-5",
		"openai/gpt-5",
		"google/gemini-2.5-pro",
		"deepseek/deepseek-reasoner",
		"anthropic/claude-sonnet-4-5", // duplicate
		"not-a-model-line",
		"openrouter/qwen/qwen3-coder",
	}, "\n")

	models := ParseOpenCodeModels(raw)
	if len(models) != 5 {
		t.Fatalf("expected 5 parsed models, got %d: %+v", len(models), models)
	}
	if models[0].ID != "anthropic/claude-sonnet-4-5" || models[0].IconKind != "claude" {
		t.Fatalf("unexpected model[0]: %+v", models[0])
	}
	if models[1].ID != "openai/gpt-5" || models[1].IconKind != "codex" {
		t.Fatalf("unexpected model[1]: %+v", models[1])
	}
	if models[2].ID != "google/gemini-2.5-pro" || models[2].IconKind != "gemini" {
		t.Fatalf("unexpected model[2]: %+v", models[2])
	}
	if models[3].ID != "deepseek/deepseek-reasoner" || models[3].IconKind != "opencode" {
		t.Fatalf("unexpected model[3]: %+v", models[3])
	}
	if models[4].ID != "openrouter/qwen/qwen3-coder" || models[4].IconKind != "opencode" {
		t.Fatalf("unexpected model[4]: %+v", models[4])
	}
}

func TestOpenCodePermissionsAndInteractiveCommand(t *testing.T) {
	choices := PermissionChoices(ProviderOpenCode)
	if len(choices) != 3 {
		t.Fatalf("expected 3 OpenCode permission choices, got %d", len(choices))
	}
	if DefaultPermissionMode(ProviderOpenCode) != ModeOpenCodeBuild {
		t.Fatalf("expected default OpenCode mode build, got %q", DefaultPermissionMode(ProviderOpenCode))
	}
	if got := NormalizePermissionMode(ProviderOpenCode, ModePlan); got != ModeOpenCodePlan {
		t.Fatalf("expected plan normalization -> %q, got %q", ModeOpenCodePlan, got)
	}
	if got := NormalizePermissionMode(ProviderOpenCode, ModeClaudeBypass); got != ModeOpenCodeAllowAll {
		t.Fatalf("expected bypass normalization -> %q, got %q", ModeOpenCodeAllowAll, got)
	}
	if got := NormalizePermissionMode(ProviderClaude, ModeOpenCodeAllowAll); got != ModeClaudeBypass {
		t.Fatalf("expected allow-all -> Claude bypass, got %q", got)
	}

	spec, err := BuildInteractiveCommand(RunRequest{
		Provider:  ProviderOpenCode,
		SessionID: "ses_abc",
		Model:     "deepseek/deepseek-reasoner",
		Mode:      ModeOpenCodePlan,
	}, false)
	if err != nil {
		t.Fatalf("BuildInteractiveCommand(opencode plan): %v", err)
	}
	want := "opencode --session ses_abc"
	if spec.Display != want {
		t.Fatalf("Display = %q, want %q", spec.Display, want)
	}
	if len(spec.Env) != 0 {
		t.Fatalf("expected no env for plan mode, got %v", spec.Env)
	}

	specAllow, err := BuildInteractiveCommand(RunRequest{
		Provider: ProviderOpenCode,
		Mode:     ModeOpenCodeAllowAll,
	}, false)
	if err != nil {
		t.Fatalf("BuildInteractiveCommand(opencode allow-all): %v", err)
	}
	if specAllow.Display != "opencode --auto" {
		t.Fatalf("Display(allow-all) = %q, want %q", specAllow.Display, "opencode --auto")
	}
	if len(specAllow.Env) != 1 || specAllow.Env[0] != `OPENCODE_PERMISSION={"*":"allow"}` {
		t.Fatalf("expected OPENCODE_PERMISSION env in interactive spec, got %v", specAllow.Env)
	}
}

func TestOpenCodeACPConfigFallbackAndTitleOnlyDiffTool(t *testing.T) {
	workDir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	t.Setenv("COVE_TEST_ACP_HELPER", "1")
	t.Setenv("COVE_TEST_ACP_SCENARIO", "opencode_config_fallback")

	var (
		mu     sync.Mutex
		events []Event
	)
	h, err := startOpenCodeACPWithArgs(
		context.Background(),
		exe,
		[]string{"-test.run=^TestHelperACPServer$"},
		RunRequest{
			Provider:     ProviderOpenCode,
			WorktreePath: workDir,
			Prompt:       "Edit main.go",
			Model:        "deepseek/deepseek-reasoner",
			Mode:         ModeOpenCodeBuild,
		},
		func(ev Event) {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
		},
	)
	if err != nil {
		t.Fatalf("startOpenCodeACPWithArgs: %v", err)
	}
	select {
	case <-h.Done():
	case <-time.After(10 * time.Second):
		h.Cancel()
		t.Fatal("timed out waiting for OpenCode ACP turn")
	}

	mu.Lock()
	defer mu.Unlock()
	var (
		toolStart *Event
		toolEnd   *Event
		text      strings.Builder
	)
	for i := range events {
		ev := events[i]
		switch ev.Kind {
		case EventToolStart:
			cp := ev
			toolStart = &cp
		case EventToolEnd:
			cp := ev
			toolEnd = &cp
		case EventText:
			text.WriteString(ev.Text)
		case EventError:
			t.Fatalf("unexpected EventError: %s", ev.Err)
		}
	}
	if !strings.Contains(text.String(), "model=deepseek/deepseek-reasoner") {
		t.Fatalf("expected session/set_config_option model fallback, got %q", text.String())
	}
	if toolStart == nil || toolStart.ToolKind != "edit" || toolStart.ToolLabel != "Edit main.go" {
		t.Fatalf("unexpected title-only ACP toolStart: %+v", toolStart)
	}
	if toolEnd == nil || !strings.Contains(toolEnd.ToolDetail, "main.go\npackage main") {
		t.Fatalf("expected clean diff detail from ACP diff content block, got %+v", toolEnd)
	}
}

func TestOpenCodeACPToolParamsAndOutput(t *testing.T) {
	workDir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	t.Setenv("COVE_TEST_ACP_HELPER", "1")
	t.Setenv("COVE_TEST_ACP_SCENARIO", "opencode_tool_lifecycle")

	var (
		mu     sync.Mutex
		events []Event
	)
	h, err := startOpenCodeACPWithArgs(
		context.Background(),
		exe,
		[]string{"-test.run=^TestHelperACPServer$"},
		RunRequest{
			Provider:     ProviderOpenCode,
			WorktreePath: workDir,
			Prompt:       "Inspect workspace with shell and grep",
			Mode:         ModeOpenCodeBuild,
		},
		func(ev Event) {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
		},
	)
	if err != nil {
		t.Fatalf("startOpenCodeACPWithArgs: %v", err)
	}
	select {
	case <-h.Done():
	case <-time.After(10 * time.Second):
		h.Cancel()
		t.Fatal("timed out waiting for OpenCode ACP tool lifecycle turn")
	}

	mu.Lock()
	defer mu.Unlock()

	var (
		shStart, shUpdate, shEnd       *Event
		grepStart, grepUpdate, grepEnd *Event
		failEnd                        *Event
	)
	for i := range events {
		ev := events[i]
		if ev.Kind == EventError {
			t.Fatalf("unexpected EventError: %s", ev.Err)
		}
		cp := ev
		switch ev.ToolID {
		case "call_sh_1":
			switch ev.Kind {
			case EventToolStart:
				shStart = &cp
			case EventToolUpdate:
				shUpdate = &cp
			case EventToolEnd:
				shEnd = &cp
			}
		case "call_grep_1":
			switch ev.Kind {
			case EventToolStart:
				grepStart = &cp
			case EventToolUpdate:
				grepUpdate = &cp
			case EventToolEnd:
				grepEnd = &cp
			}
		case "call_sh_fail":
			if ev.Kind == EventToolEnd {
				failEnd = &cp
			}
		}
	}

	if shStart == nil {
		t.Fatal("expected EventToolStart for call_sh_1")
	}
	if shStart.ToolKind != "command" {
		t.Fatalf("expected execute tool to classify as command, got %q", shStart.ToolKind)
	}
	if shStart.ToolDetail != "" {
		t.Fatalf("expected empty rawInput {} to not leak into ToolDetail, got detail=%q", shStart.ToolDetail)
	}
	if shUpdate == nil {
		t.Fatal("expected live EventToolUpdate when in_progress rawInput arrives before output")
	}
	if shUpdate.ToolLabel != "go test ./..." || shUpdate.ToolCommand != "go test ./..." {
		t.Fatalf("expected live shell label/command update, got label=%q cmd=%q", shUpdate.ToolLabel, shUpdate.ToolCommand)
	}
	if !strings.Contains(shUpdate.ToolDetail, "command: go test ./...") || !strings.Contains(shUpdate.ToolDetail, "description: Run synthetic test suite") {
		t.Fatalf("expected formatted shell params while running before output, got %q", shUpdate.ToolDetail)
	}
	if shEnd == nil {
		t.Fatal("expected EventToolEnd for call_sh_1")
	}
	if shEnd.ToolLabel != "go test ./..." || shEnd.ToolCommand != "go test ./..." {
		t.Fatalf("expected completed shell to preserve label/command, got label=%q cmd=%q", shEnd.ToolLabel, shEnd.ToolCommand)
	}
	if !strings.Contains(shEnd.ToolDetail, "ok\tpkg/demo\t0.1s") {
		t.Fatalf("expected shell output in ToolDetail, got %q", shEnd.ToolDetail)
	}
	if shEnd.ToolExitCode == nil || *shEnd.ToolExitCode != 0 || shEnd.ToolError {
		t.Fatalf("expected structured exit code 0 without error, got exit=%v err=%v", shEnd.ToolExitCode, shEnd.ToolError)
	}

	if grepStart == nil || grepUpdate == nil || grepEnd == nil {
		t.Fatalf("expected start/update/end for call_grep_1, got start=%v update=%v end=%v", grepStart != nil, grepUpdate != nil, grepEnd != nil)
	}
	if !strings.Contains(grepUpdate.ToolLabel, "TODO|FIXME") {
		t.Fatalf("expected live grep label to include pattern from rawInput, got %q", grepUpdate.ToolLabel)
	}
	if !strings.Contains(grepEnd.ToolLabel, "TODO|FIXME") {
		t.Fatalf("expected completed grep label to keep pattern when final update repeats bare title, got %q", grepEnd.ToolLabel)
	}
	if !strings.Contains(grepEnd.ToolDetail, "internal/ui/sample.go:12: // TODO: synthetic match") {
		t.Fatalf("expected grep return output in ToolDetail, got %q", grepEnd.ToolDetail)
	}

	if failEnd == nil {
		t.Fatal("expected EventToolEnd for call_sh_fail")
	}
	if !failEnd.ToolError || failEnd.ToolExitCode == nil || *failEnd.ToolExitCode != 2 {
		t.Fatalf("expected structured exit=2 to mark ToolError, got exit=%v err=%v", failEnd.ToolExitCode, failEnd.ToolError)
	}
	if !strings.Contains(failEnd.ToolDetail, "checking packages...") || !strings.Contains(failEnd.ToolDetail, "vet diagnostic: synthetic issue") {
		t.Fatalf("expected combined stdout+stderr in ToolDetail, got %q", failEnd.ToolDetail)
	}
}

func TestOpenCodeACPCodeModeExecute(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	t.Setenv("COVE_TEST_ACP_HELPER", "1")
	t.Setenv("COVE_TEST_ACP_SCENARIO", "opencode_codemode_execute")

	for _, tc := range []struct {
		name   string
		pooled bool
	}{
		{name: "unpooled", pooled: false},
		{name: "pooled", pooled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var pool *acpSessionPool
			req := RunRequest{
				Provider:     ProviderOpenCode,
				WorktreePath: t.TempDir(),
				Prompt:       "Inspect workspace in Code Mode",
				Mode:         ModeOpenCodeBuild,
			}
			if tc.pooled {
				pool = newACPSessionPool()
				defer pool.CloseAll()
				req.ThreadID = "thread-cm-" + tc.name
			}

			var (
				mu     sync.Mutex
				events []Event
			)
			h, err := startOpenCodeACPWithArgsAndPool(
				context.Background(),
				pool,
				exe,
				[]string{"-test.run=^TestHelperACPServer$"},
				req,
				func(ev Event) {
					mu.Lock()
					events = append(events, ev)
					mu.Unlock()
				},
			)
			if err != nil {
				t.Fatalf("startOpenCodeACPWithArgsAndPool: %v", err)
			}
			select {
			case <-h.Done():
			case <-time.After(10 * time.Second):
				h.Cancel()
				t.Fatal("timed out waiting for OpenCode ACP Code Mode turn")
			}

			mu.Lock()
			defer mu.Unlock()

			var (
				shellStart, shellUpdate, shellEnd *Event
				jsStart, jsUpdate, jsEnd          *Event
				directStart, directEnd            *Event
			)
			for i := range events {
				ev := events[i]
				if ev.Kind == EventError {
					t.Fatalf("unexpected EventError: %s", ev.Err)
				}
				cp := ev
				switch ev.ToolID {
				case "call_cm_shell":
					switch ev.Kind {
					case EventToolStart:
						shellStart = &cp
					case EventToolUpdate:
						shellUpdate = &cp
					case EventToolEnd:
						shellEnd = &cp
					}
				case "call_cm_js":
					switch ev.Kind {
					case EventToolStart:
						jsStart = &cp
					case EventToolUpdate:
						jsUpdate = &cp
					case EventToolEnd:
						jsEnd = &cp
					}
				case "call_cm_direct":
					switch ev.Kind {
					case EventToolStart:
						directStart = &cp
					case EventToolEnd:
						directEnd = &cp
					}
				}
			}

			if shellStart == nil || shellStart.ToolLabel != "Command" || shellStart.ToolCommand != "" {
				t.Fatalf("unexpected shellStart: %+v", shellStart)
			}
			if shellUpdate == nil {
				t.Fatal("expected EventToolUpdate when Code Mode rawInput arrives")
			}
			if shellUpdate.ToolCommand != "git status --short" || shellUpdate.ToolTarget != "git status --short" || shellUpdate.ToolLabel != "git status --short" {
				t.Fatalf("unexpected shellUpdate: label=%q target=%q cmd=%q", shellUpdate.ToolLabel, shellUpdate.ToolTarget, shellUpdate.ToolCommand)
			}
			if shellEnd == nil || shellEnd.ToolCommand != "git status --short" || shellEnd.ToolTarget != "git status --short" || shellEnd.ToolLabel != "git status --short" {
				t.Fatalf("unexpected shellEnd: %+v", shellEnd)
			}

			const (
				wantJSCmd    = `const files = await tools.glob({ pattern: "**/*.go" }); console.log(files.length);`
				wantJSTarget = `const files = await tools.glob({ pattern: "**/*.go" }); console.log(files.length…`
			)
			if jsStart == nil || jsStart.ToolLabel != "Command" || jsStart.ToolCommand != "" {
				t.Fatalf("unexpected jsStart: %+v", jsStart)
			}
			if jsUpdate == nil {
				t.Fatal("expected EventToolUpdate for non-shell Code Mode snippet")
			}
			if jsUpdate.ToolCommand != wantJSCmd || jsUpdate.ToolTarget != wantJSTarget || jsUpdate.ToolLabel != wantJSTarget {
				t.Fatalf("unexpected jsUpdate: label=%q target=%q cmd=%q", jsUpdate.ToolLabel, jsUpdate.ToolTarget, jsUpdate.ToolCommand)
			}
			if jsEnd == nil || jsEnd.ToolCommand != wantJSCmd || jsEnd.ToolLabel != wantJSTarget {
				t.Fatalf("unexpected jsEnd: %+v", jsEnd)
			}

			if directStart == nil || directStart.ToolCommand != "go vet ./..." || directStart.ToolTarget != "go vet ./..." || directStart.ToolLabel != "go vet ./..." {
				t.Fatalf("unexpected directStart: %+v", directStart)
			}
			if directEnd == nil || directEnd.ToolCommand != "go vet ./..." || directEnd.ToolLabel != "go vet ./..." {
				t.Fatalf("unexpected directEnd: %+v", directEnd)
			}
		})
	}
}

func TestOpenCodeExplicitVariantsOverrideGuessedEfforts(t *testing.T) {
	for _, raw := range []string{
		"demo/think\ndemo/think#low\ndemo/think#high",
		"demo/think#low\ndemo/think\ndemo/think#high",
	} {
		models := ParseOpenCodeModels(raw)
		if len(models) != 1 || len(models[0].Efforts) != 2 ||
			models[0].Efforts[0].ModelID != "demo/think#low" || models[0].Efforts[1].ModelID != "demo/think#high" {
			t.Errorf("explicit variants for %q: %+v", raw, models)
		}
	}
}

func TestOpenCodeEffortAfterModelSwitch(t *testing.T) {
	for _, tc := range []struct{ effort, want string }{
		{"medium", ""},
		{"high", "high"},
	} {
		t.Run(tc.effort, func(t *testing.T) {
			session := acpSessionResult{SessionID: "session-example", ConfigOptions: []acpConfigOptionEntry{
				{ID: "model", Category: "model"},
				{ID: "effort", Category: "thought_level", Options: []acpConfigSelectOption{{Value: "medium"}}},
			}}
			var switched bool
			var applied string
			call := func(_ context.Context, method string, raw any) (acpMessage, error) {
				params := raw.(map[string]any)
				if method != "session/set_config_option" {
					t.Fatalf("unexpected RPC %q", method)
				}
				switch params["configId"] {
				case "model":
					switched = params["value"] == "demo/think"
					return acpMessage{Result: []byte(`{"configOptions":[{"id":"effort","category":"thought_level","type":"select","currentValue":"default","options":[{"value":"low"},{"value":"high"},{"value":"default"}]}]}`)}, nil
				case "effort":
					applied = params["value"].(string)
				default:
					t.Fatalf("unexpected config: %v", params)
				}
				return acpMessage{}, nil
			}
			err := configureACPSession(t.Context(), call, &session, "opencode", "", RunRequest{
				Provider: ProviderOpenCode, Model: "demo/think", Effort: tc.effort,
			})
			if err != nil || !switched || applied != tc.want {
				t.Fatalf("switched=%v effort=%q want %q, error=%v", switched, applied, tc.want, err)
			}
		})
	}
}

func TestOpenCodeAdvertisedModes(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("COVE_TEST_ACP_HELPER", "1")
	t.Setenv("COVE_TEST_ACP_SCENARIO", "opencode_modes")
	pool := newACPSessionPool()
	defer pool.CloseAll()
	req := RunRequest{Provider: ProviderOpenCode, WorktreePath: t.TempDir(), Prompt: "Sample"}
	for _, tc := range []struct {
		thread  string
		mode    PermissionMode
		want    string
		missing bool
	}{
		{"", ModeOpenCodeBuild, "configured", true},
		{"mock", ModeOpenCodeBuild, "configured", true},
		{"mock", "opencode:Sample-X", "Sample-X", false},
		{"mock", "opencode:deleted", "Sample-X", true},
		{"mock", "opencode:yolo", "yolo", false},
	} {
		req.ThreadID, req.Mode = tc.thread, NormalizePermissionMode(ProviderOpenCode, tc.mode)
		events := make(chan Event, 32)
		h, err := startOpenCodeACPWithArgsAndPool(t.Context(), pool, exe, []string{"-test.run=^TestHelperACPServer$"}, req, func(e Event) { events <- e })
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-h.Done():
		case <-time.After(5 * time.Second):
			h.Cancel()
			t.Fatal("OpenCode turn timed out")
		}
		close(events)
		var text string
		var logged bool
		var current PermissionMode
		for e := range events {
			switch e.Kind {
			case EventSessionConfig:
				current = e.SessionConfig.Mode
				if len(e.SessionConfig.Modes) != 3 || e.SessionConfig.Modes[1].ID != "Sample-X" {
					t.Errorf("missing live catalog: %+v", e.SessionConfig.Modes)
				}
			case EventError:
				t.Errorf("%s: %s", tc.mode, e.Err)
			case EventText:
				text += e.Text
			case EventLog:
				logged = logged || strings.Contains(e.Text, "unavailable")
			}
		}
		if string(current) != tc.want {
			t.Errorf("session mode=%q, want %q", current, tc.want)
		}
		if text != tc.want || logged != tc.missing {
			t.Errorf("%s reply=%q fallback=%t, want %q fallback=%t", tc.mode, text, logged, tc.want, tc.missing)
		}
	}
}

func TestOpenCodeModeCatalog(t *testing.T) {
	for _, id := range []string{"yolo", "allow-all", "Sample-X", "bypassPermissions"} {
		req := RunRequest{Provider: ProviderOpenCode, Mode: PermissionMode("opencode:" + id)}
		if got := openCodeACPModeID(req); got != id || len(buildOpenCodeACPEnv(req)) != 0 {
			t.Errorf("agent %q became %q with env %v", id, got, buildOpenCodeACPEnv(req))
		}
		spec, err := BuildInteractiveCommand(req, false)
		if err != nil || len(spec.Env) != 0 || spec.Display != "opencode" {
			t.Errorf("unexpected TUI override: %+v %v", spec, err)
		}
		req.Mode = PermissionMode("opencode-auto:" + id)
		if openCodeACPModeID(req) != id || len(buildOpenCodeACPEnv(req)) != 1 {
			t.Errorf("explicit override lost for %q", id)
		}
	}
}

func TestOpenCodeLegacyModes(t *testing.T) {
	var session acpSessionResult
	if err := json.Unmarshal([]byte(`{"modes":{"currentModeId":"legacy","availableModes":[{"id":"legacy","name":"Example","description":"Sample mode"},{"id":"legacy"}]}}`), &session); err != nil {
		t.Fatal(err)
	}
	modes := session.workspaceModes()
	if len(modes) != 1 || modes[0].ID != "legacy" || !modes[0].Current || modes[0].Label != "Example" || modes[0].Description != "Sample mode" {
		t.Fatalf("legacy modes=%+v", modes)
	}
	if err := json.Unmarshal([]byte(`{"configOptions":[{"id":"agent","category":"mode","options":[{"options":[{"value":"custom","name":"Custom"}]}]}]}`), &session); err != nil {
		t.Fatal(err)
	}
	if got := session.workspaceModes(); len(got) != 1 || got[0].ID != "custom" {
		t.Fatalf("config modes=%+v", got)
	}
}

func TestOpenCodePlanRequiresReadOnlyMode(t *testing.T) {
	t.Setenv("COVE_TEST_ACP_HELPER", "1")
	t.Setenv("COVE_TEST_ACP_SCENARIO", "opencode_modes")
	pool := newACPSessionPool()
	defer pool.CloseAll()
	for _, thread := range []string{"", "mock"} {
		events := make(chan Event, 32)
		req := RunRequest{Provider: ProviderOpenCode, WorktreePath: t.TempDir(), Prompt: "Inspect sample", Mode: ModeOpenCodePlan, ThreadID: thread}
		h, err := startOpenCodeACPWithArgsAndPool(t.Context(), pool, os.Args[0], []string{"-test.run=^TestHelperACPServer$"}, req, func(e Event) { events <- e })
		if err != nil {
			t.Fatal(err)
		}
		<-h.Done()
		close(events)
		var failure string
		for e := range events {
			if e.Kind == EventText {
				t.Errorf("prompt sent under %q", e.Text)
			}
			if e.Kind == EventError {
				failure = e.Err
			}
		}
		if !strings.Contains(failure, "plan") {
			t.Errorf("expected plan error, got %q", failure)
		}
	}
}

func TestOpenCodePlanRejectsChangedMode(t *testing.T) {
	session := acpSessionResult{ConfigOptions: []acpConfigOptionEntry{{ID: "mode", Category: "mode"}}}
	call := func(context.Context, string, any) (acpMessage, error) {
		return acpMessage{Result: json.RawMessage(`{"configOptions":[{"id":"mode","category":"mode","currentValue":"build"}]}`)}, nil
	}
	if err := configureACPSession(t.Context(), call, &session, "opencode", "plan", RunRequest{Provider: ProviderOpenCode, Mode: ModePlan}); err == nil {
		t.Fatal("accepted a writable mode for plan")
	}
}
