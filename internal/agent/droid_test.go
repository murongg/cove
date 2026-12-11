package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDroidACPArgsAndModeMapping(t *testing.T) {
	if got := buildDroidACPArgs(RunRequest{}); !slices.Equal(got, []string{"exec", "--output-format", "acp"}) {
		t.Fatalf("buildDroidACPArgs = %v, want [exec --output-format acp]", got)
	}
	if BinaryName(ProviderDroid) != "droid" {
		t.Fatalf("BinaryName(ProviderDroid) = %q, want droid", BinaryName(ProviderDroid))
	}

	cases := []struct {
		in       PermissionMode
		wantNorm PermissionMode
		wantACP  string
	}{
		{"", ModeDroidAutoMedium, "auto-medium"},
		{ModeAuto, ModeDroidAutoMedium, "auto-medium"},
		{ModeDroidAutoMedium, ModeDroidAutoMedium, "auto-medium"},
		{"accept-edits", ModeDroidAutoLow, "auto-low"},
		{ModeDroidAutoLow, ModeDroidAutoLow, "auto-low"},
		{ModeAsk, ModeDroidNormal, "normal"},
		{ModeDroidNormal, ModeDroidNormal, "normal"},
		{ModePlan, ModeDroidSpec, "spec"},
		{ModeDroidSpec, ModeDroidSpec, "spec"},
		{ModeDroidAutoHigh, ModeDroidAutoHigh, "auto-high"},
		{"bypass", ModeDroidAutoHigh, "auto-high"},
	}
	for _, tc := range cases {
		if got := NormalizePermissionMode(ProviderDroid, tc.in); got != tc.wantNorm {
			t.Errorf("NormalizePermissionMode(droid, %q) = %q, want %q", tc.in, got, tc.wantNorm)
		}
		if got := droidACPModeID(RunRequest{Mode: tc.in}); got != tc.wantACP {
			t.Errorf("droidACPModeID(%q) = %q, want %q", tc.in, got, tc.wantACP)
		}
	}
}

func TestResolveDroidACPMode(t *testing.T) {
	// Empty advertised catalog falls back to the canonical mode ID.
	if got := resolveDroidACPMode(acpSessionResult{}, "auto-medium"); got != "auto-medium" {
		t.Fatalf("empty catalog resolve = %q, want auto-medium", got)
	}

	// Matches alternate naming advertised by newer/older Droid ACP servers.
	var sess acpSessionResult
	sess.Modes = &struct {
		AvailableModes []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"availableModes"`
	}{
		AvailableModes: []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}{
			{ID: "default", Name: "Default"},
			{ID: "plan", Name: "Plan"},
			{ID: "medium", Name: "Auto Medium"},
		},
	}
	if got := resolveDroidACPMode(sess, "normal"); got != "default" {
		t.Fatalf("resolve normal against [default plan medium] = %q, want default", got)
	}
	if got := resolveDroidACPMode(sess, "spec"); got != "plan" {
		t.Fatalf("resolve spec against [default plan medium] = %q, want plan", got)
	}
	if got := resolveDroidACPMode(sess, "auto-medium"); got != "medium" {
		t.Fatalf("resolve auto-medium against [default plan medium] = %q, want medium", got)
	}
	// Unmatched mode against an explicit catalog returns "" instead of sending an invalid ID.
	if got := resolveDroidACPMode(sess, "auto-high"); got != "" {
		t.Fatalf("resolve unmatched auto-high = %q, want empty", got)
	}

	// Also resolves modes advertised via ACP configOptions with category="mode".
	sess2 := acpSessionResult{
		ConfigOptions: []acpConfigOptionEntry{
			{
				ID:       "autonomy",
				Category: "mode",
				Options: []acpConfigSelectOption{
					{Value: "auto_low"},
					{Value: "auto_high"},
				},
			},
		},
	}
	if got := resolveDroidACPMode(sess2, "auto-low"); got != "auto_low" {
		t.Fatalf("resolve auto-low via configOptions = %q, want auto_low", got)
	}
	if got := resolveDroidACPMode(sess2, "auto-high"); got != "auto_high" {
		t.Fatalf("resolve auto-high via configOptions = %q, want auto_high", got)
	}
}

func TestDroidInteractiveArgs(t *testing.T) {
	got := droidInteractiveArgs(RunRequest{
		SessionID: "sess-42",
		Model:     "claude-opus-4-6",
		Effort:    "high",
		Mode:      ModeDroidAutoMedium,
	})
	want := []string{"--resume", "sess-42", "--model", "claude-opus-4-6", "--reasoning-effort", "high", "--auto", "medium"}
	if !slices.Equal(got, want) {
		t.Fatalf("droidInteractiveArgs = %v, want %v", got, want)
	}

	if spec := droidInteractiveArgs(RunRequest{Mode: ModeDroidSpec}); !slices.Equal(spec, []string{"--use-spec"}) {
		t.Fatalf("droidInteractiveArgs(spec) = %v, want [--use-spec]", spec)
	}
	if normal := droidInteractiveArgs(RunRequest{Mode: ModeDroidNormal}); len(normal) != 0 {
		t.Fatalf("droidInteractiveArgs(normal) = %v, want empty", normal)
	}
}

func TestDroidACPTurnAndApproval(t *testing.T) {
	workDir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	t.Setenv("COVE_TEST_ACP_HELPER", "1")
	t.Setenv("COVE_TEST_ACP_SCENARIO", "hermes_env")

	var (
		mu       sync.Mutex
		events   []Event
		approved bool
		handle   *RunHandle
	)
	handleReady := make(chan struct{})

	h, err := startDroidACPWithArgs(
		context.Background(),
		exe,
		[]string{"-test.run=^TestHelperACPServer$"},
		RunRequest{
			Provider:     ProviderDroid,
			WorktreePath: workDir,
			Prompt:       "Inspect workspace",
			Model:        "claude-sonnet-4-6",
			Effort:       "high",
			Mode:         ModeDroidSpec,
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
		t.Fatalf("startDroidACPWithArgs: %v", err)
	}
	handle = h
	close(handleReady)

	select {
	case <-h.Done():
	case <-time.After(10 * time.Second):
		h.Cancel()
		t.Fatal("timed out waiting for Droid ACP turn")
	}

	mu.Lock()
	defer mu.Unlock()
	var gotSession string
	var gotApproval *Event
	var gotText strings.Builder
	var gotDone bool
	for _, ev := range events {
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
			t.Fatalf("unexpected error event: %v", ev.Err)
		}
	}
	if gotSession != "acp-sess-101" {
		t.Fatalf("session = %q, want acp-sess-101", gotSession)
	}
	if gotApproval == nil {
		t.Fatal("missing EventApproval from Droid ACP server")
	}
	if !strings.Contains(gotText.String(), "mode=spec") {
		t.Fatalf("expected mode=spec in ACP response, got %q", gotText.String())
	}
	if !strings.Contains(gotText.String(), "model=claude-sonnet-4-6") {
		t.Fatalf("expected model=claude-sonnet-4-6 in ACP response, got %q", gotText.String())
	}
	if !strings.Contains(gotText.String(), "effort=high") {
		t.Fatalf("expected effort=high in ACP response, got %q", gotText.String())
	}
	if !gotDone {
		t.Fatal("missing EventDone")
	}
}

func TestDroidSettingsModelsAndAuth(t *testing.T) {
	home := t.TempDir()
	factoryDir := filepath.Join(home, ".factory")
	if err := os.MkdirAll(factoryDir, 0o755); err != nil {
		t.Fatal(err)
	}
	settingsJSON := `{
		"model": "claude-sonnet-4-6",
		"customModels": [
			{
				"id": "custom:my-claude",
				"model": "claude-opus-4-6",
				"displayName": "Custom Claude Opus",
				"provider": "anthropic",
				"apiKey": "sk-synthetic-test-key"
			},
			{
				"model": "gpt-5.3-codex",
				"displayName": "Custom GPT Codex",
				"provider": "openai"
			},
			{
				"model": "droid-core-v1",
				"provider": "factory"
			}
		]
	}`
	if err := os.WriteFile(filepath.Join(factoryDir, "settings.json"), []byte(settingsJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	parsed := ParseDroidSettingsModels([]byte(settingsJSON))
	if len(parsed) != 4 {
		t.Fatalf("ParseDroidSettingsModels count = %d, want 4 (%+v)", len(parsed), parsed)
	}
	if parsed[0].ID != "claude-sonnet-4-6" || parsed[0].IconKind != "claude" {
		t.Fatalf("parsed[0] = %+v", parsed[0])
	}
	if parsed[1].ID != "custom:my-claude" || parsed[1].Label != "Custom Claude Opus" || parsed[1].IconKind != "claude" {
		t.Fatalf("parsed[1] = %+v", parsed[1])
	}
	if parsed[2].ID != "gpt-5.3-codex" || parsed[2].IconKind != "codex" {
		t.Fatalf("parsed[2] = %+v", parsed[2])
	}
	if parsed[3].ID != "droid-core-v1" || parsed[3].IconKind != "droid" {
		t.Fatalf("parsed[3] = %+v", parsed[3])
	}

	// FetchDroidModels reads $FACTORY_HOME/settings.json and merges Default (CLI).
	t.Setenv("FACTORY_HOME", factoryDir)
	t.Setenv("PATH", t.TempDir())
	models, err := FetchDroidModels(context.Background())
	if err != nil {
		t.Fatalf("FetchDroidModels: %v", err)
	}
	if len(models) < 5 || models[0].ID != "" || models[0].IconKind != "droid" {
		t.Fatalf("unexpected merged models: %+v", models)
	}

	// Auth probe: FACTORY_API_KEY env var takes priority.
	st := probeAuthStatusWithEnv(ProviderDroid, home, func(k string) string {
		if k == "FACTORY_API_KEY" {
			return "fk-synthetic-123"
		}
		return ""
	})
	if st.State != AuthStateAuthenticated || st.Source != "FACTORY_API_KEY" {
		t.Fatalf("env auth status = %+v", st)
	}

	// Auth probe: BYOK apiKey in settings.json.
	st = probeAuthStatusWithEnv(ProviderDroid, home, func(string) string { return "" })
	if st.State != AuthStateAuthenticated || st.Source != "settings.json" {
		t.Fatalf("settings BYOK auth status = %+v", st)
	}

	// Auth probe: clean home returns AuthStateUnknown (OS keyring OAuth fallback).
	cleanHome := t.TempDir()
	st = probeAuthStatusWithEnv(ProviderDroid, cleanHome, func(string) string { return "" })
	if st.State != AuthStateUnknown {
		t.Fatalf("clean home auth status = %+v, want AuthStateUnknown", st)
	}
}

func TestDroidUpdatePlanAndLatestVersion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/droid/latest" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"0.175.0"}`))
	}))
	defer srv.Close()

	u := &CLIUpdater{
		HTTPClient:  srv.Client(),
		NPMRegistry: srv.URL,
	}
	ver, url, err := u.CheckLatestVersion(context.Background(), ProviderDroid, "0.174.0")
	if err != nil {
		t.Fatalf("CheckLatestVersion(droid): %v", err)
	}
	if ver != "0.175.0" || !strings.Contains(url, "factory.ai") {
		t.Fatalf("got ver=%q url=%q", ver, url)
	}

	fakeLook := func(name string) (string, error) { return "/usr/local/bin/" + name, nil }
	plan, err := ResolveUpdatePlan(ProviderDroid, "/Users/dev/.local/bin/droid", InstallMethodNative, fakeLook)
	if err != nil {
		t.Fatalf("ResolveUpdatePlan(droid native): %v", err)
	}
	if plan.Method != InstallMethodNative || plan.Command != "/Users/dev/.local/bin/droid" || !slices.Equal(plan.Args, []string{"update"}) || plan.DisplayCommand != "droid update" {
		t.Fatalf("unexpected native plan: %+v", plan)
	}

	npmPlan, err := ResolveUpdatePlan(ProviderDroid, "/Users/dev/.nvm/versions/node/v22/bin/droid", InstallMethodNpm, fakeLook)
	if err != nil {
		t.Fatalf("ResolveUpdatePlan(droid npm): %v", err)
	}
	if npmPlan.Method != InstallMethodNpm || !slices.Equal(npmPlan.Args, []string{"install", "-g", "droid@latest"}) {
		t.Fatalf("unexpected npm plan: %+v", npmPlan)
	}
}
