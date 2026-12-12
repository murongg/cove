package coveui

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"cove/internal/agent"
)

func TestModelPickerStaysInPlaceWhenSwitchingAgents(t *testing.T) {
	app, tester := newHeadlessApp(false, "zh-Hans")
	app.EnabledAgents = map[Provider]bool{ProviderClaude: true, ProviderCodex: true, ProviderOpenCode: true}
	app.ProviderModels = map[Provider][]agent.ModelChoice{
		ProviderCodex: {{ID: "small", Label: "Small"}},
		ProviderOpenCode: {
			{ID: "a", Label: "Model A"}, {ID: "b", Label: "Model B"},
			{ID: "c", Label: "Model C"}, {ID: "d", Label: "Model D"},
			{ID: "e", Label: "Model E"}, {ID: "f", Label: "Model F"},
			{ID: "g", Label: "Model G"},
		},
	}
	app.Sync()
	tester.Frame()
	if err := tester.Click("Claude ▾"); err != nil {
		t.Fatal(err)
	}
	tester.Advance(500 * time.Millisecond)
	title := app.t("handoff.switch")
	start, ok := tester.Find(title)
	if !ok {
		t.Fatal("missing agent switcher")
	}
	check := func(model string) {
		t.Helper()
		if !tester.HasExactText(model) {
			t.Fatalf("missing model %q", model)
		}
		if got, ok := tester.Find(title); !ok || got != start {
			t.Errorf("switcher moved while showing %s: got %+v, want %+v", model, got, start)
		}
	}
	for _, tc := range []struct{ button, model string }{{"Codex ›", "Small"}, {"OpenCode ›", "Model A"}} {
		if err := tester.Click(tc.button); err != nil {
			t.Fatal(err)
		}
		check(tc.model)
		if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
			savePNG(t, filepath.Join(dir, "agent-switch-"+tc.model+".png"), tester.Image())
		}
		tester.Advance(500 * time.Millisecond)
		check(tc.model)
	}
	first, _ := tester.Find("Model A")
	last, ok := tester.Find("Model G")
	if !ok {
		t.Fatal("missing final model")
	}
	tester.Scroll(first.Center(), 0, 1000)
	if got, ok := tester.Find("Model G"); !ok || got.Y >= last.Y {
		t.Fatal("long model list did not scroll")
	}
	app.ProviderModels[ProviderOpenCode] = []agent.ModelChoice{{ID: "updated", Label: "Updated"}}
	app.markOverlays()
	tester.Frame()
	check("Updated")
}

func TestModelPickerKeepsAgentScrollPosition(t *testing.T) {
	_, tester := newHeadlessApp(true, "en")
	if err := tester.Click("Claude ▾"); err != nil {
		t.Fatal(err)
	}
	tester.Advance(500 * time.Millisecond)
	first, _ := tester.Find("Claude ›")
	tester.Scroll(first.Center(), 0, 1000)
	last, ok := tester.Find("CodeBuddy ›")
	if !ok {
		t.Fatal("missing last agent")
	}
	if err := tester.Click("CodeBuddy ›"); err != nil {
		t.Fatal(err)
	}
	if got, ok := tester.Find("CodeBuddy ›"); !ok || got != last {
		t.Fatalf("selected agent moved from %+v to %+v", last, got)
	}
}

func TestModelPickerAgentSearch(t *testing.T) {
	for _, locale := range []string{"zh-Hans", "en"} {
		t.Run(locale, func(t *testing.T) {
			app, tester := newHeadlessApp(locale == "en", locale)
			if locale == "en" {
				tester.Resize(880, 580)
			}
			thread := app.activeThread()
			thread.Provider = ProviderCodex
			app.EnabledAgents[ProviderGrok] = true
			app.Sync()
			tester.Frame()
			click := func(label string) {
				t.Helper()
				if err := tester.Click(label); err != nil {
					t.Fatal(err)
				}
				tester.Advance(250 * time.Millisecond)
			}
			shot := func(name string) {
				if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
					savePNG(t, filepath.Join(dir, "agent-picker-"+name+"-"+locale+".png"), tester.Image())
				}
			}
			click("Codex ▾")
			shot("models")
			click("Claude ›")
			click("Claude Opus")
			click(app.t("model.newAgentChat"))
			shot("agents")
			left, okLeft := tester.Find("Claude")
			right, okRight := tester.Find("Antigravity")
			if !okLeft || !okRight || left.Y != right.Y || left.X+left.W >= right.X {
				t.Fatalf("expected two columns, got %+v and %+v", left, right)
			}
			if _, found := tester.Find("Codex"); found || tester.HasText("Claude Opus") || app.ModelPicker.SubmenuIdx != -1 {
				t.Fatal("expected only alternative agents and no model submenu")
			}
			tester.Type("oPeN")
			if !tester.HasText("OpenCode") || tester.HasText("Antigravity") {
				t.Fatal("typing should filter the focused agent list case-insensitively")
			}
			tester.Type("xyz")
			if !tester.HasText(app.t("model.noAgentsFound")) {
				t.Fatal("missing empty search feedback")
			}
			click("Clear search")
			if !tester.HasText("Antigravity") {
				t.Fatal("clear should restore all eligible agents")
			}
			click(app.t("model.searchAgents"))
			tester.Type("Claude")
			click(app.t("settings.back"))
			if !tester.HasText("Claude Opus") || app.activeThread() != thread || app.activeTab().pendingSwitch != nil {
				t.Fatal("back should restore the browsed models without changing the session")
			}
			click(app.t("model.newAgentChat"))
			click("CodeBuddy")
			if next := app.activeThread(); next == thread || next.Provider != ProviderCodeBuddy || next.WorktreePath != thread.WorktreePath {
				t.Fatal("expected a new chat in the same workspace after clearing the search")
			}
		})
	}
}

func TestModelPickerHandoffAvailability(t *testing.T) {
	app, tester := newHeadlessApp(false, "en")
	app.EnabledAgents = map[Provider]bool{ProviderClaude: true, ProviderCodex: true}
	app.CLIStatus = map[agent.Provider]agent.CLIStatus{agent.ProviderCodex: {Installed: false}}
	app.Sync()
	tester.Frame()
	if err := tester.Click("Claude ▾"); err != nil {
		t.Fatal(err)
	}
	if tester.HasText(app.t("model.newAgentChat")) {
		t.Fatal("unavailable agents should not expose a new chat action")
	}
	app.closeModelPicker()
	app.CLIStatus = nil
	tester.Frame()
	for _, label := range []string{"Claude ▾", app.t("model.newAgentChat"), "Codex"} {
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	if app.activeThread().Provider != ProviderCodex {
		t.Fatal("the only alternative agent should be selectable")
	}
}

func TestModelCatalogsWaitForWindow(t *testing.T) {
	mockCLIPath(t, ProviderGrok)
	app := NewApp()
	app.DisableLiveTerminal()
	app.HookPort = "0"
	t.Cleanup(app.Close)
	app.EnableLiveRuntime()
	if len(app.modelCatalogs) != 0 {
		t.Fatal("model catalog probes started before the window could serialize UI updates")
	}
}

func TestWorkspaceModelPicker(t *testing.T) {
	for _, provider := range []Provider{ProviderMiMoCode, ProviderOpenCode} {
		t.Run(string(provider), func(t *testing.T) { testWorkspaceModelPicker(t, provider) })
	}
}

func testWorkspaceModelPicker(t *testing.T, provider Provider) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a POSIX shell launcher")
	}
	mockCLIPath(t, provider)
	workspace := t.TempDir()
	t.Chdir(t.TempDir())
	t.Setenv("COVE_TEST_MIMO_WORKSPACE", workspace)
	script := `#!/bin/sh
[ "$*" = models ] || exit 64
if [ . -ef "$COVE_TEST_MIMO_WORKSPACE" ]; then
  printf '%s\n' sample/primary sample/alternate sample/third sample/fourth
else
  printf '%s\n' sample/outside
fi
`
	if err := os.WriteFile(filepath.Join(os.Getenv("PATH"), agent.BinaryName(agent.Provider(provider))), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	for _, newWorktree := range []bool{false, true} {
		agentName := providerDisplayName(provider)
		name, trigger := "chat", agentName+" ▾"
		if newWorktree {
			name, trigger = "new worktree", "Agent "+agentName
		}
		t.Run(name, func(t *testing.T) {
			app, tester := newHeadlessApp(newWorktree, "zh-Hans")
			app.LastProvider = provider
			app.RefreshCLIStatus()
			thread := app.activeThread()
			thread.Provider, thread.ModelID, thread.WorktreePath = provider, "", workspace
			if newWorktree {
				app.repoByID("repo-2").Path = workspace
				if err := tester.Click("在 acme/web-console 新建 Worktree"); err != nil {
					t.Fatal(err)
				}
			}
			app.Sync()
			tester.Frame()
			if err := tester.Click(trigger); err != nil {
				t.Fatal(err)
			}
			frameUntil(t, tester, agentName+" workspace models", func() bool { return tester.HasText("sample/alternate") })
			for _, model := range []string{"sample/primary", "sample/third", "sample/fourth"} {
				if !tester.HasText(model) {
					t.Errorf("picker is missing %q", model)
				}
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				screenshot := "cove-" + string(provider) + "-models-chat-light.png"
				if newWorktree {
					screenshot = "cove-" + string(provider) + "-models-worktree-dark.png"
				}
				tester.Advance(260 * time.Millisecond)
				savePNG(t, filepath.Join(dir, screenshot), tester.Image())
			}
			if err := tester.Click("sample/alternate"); err != nil {
				t.Fatal(err)
			}
			got := thread.ModelID
			if newWorktree {
				got = app.NewWorktree.ModelID
			}
			if got != "sample/alternate" {
				t.Fatalf("selected model = %q, want sample/alternate", got)
			}
			if !newWorktree {
				thread.WorktreePath = t.TempDir()
				app.Sync()
				tester.Frame()
				if err := tester.Click("sample/alternate ▾"); err != nil {
					t.Fatal(err)
				}
				frameUntil(t, tester, "other workspace model", func() bool { return tester.HasText("sample/outside") })
				if tester.HasText("sample/primary") {
					t.Fatal("picker showed a model from the previous worktree")
				}
			}
		})
	}
}

func TestWorkspaceACPModelPicker(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a POSIX shell launcher")
	}
	for _, provider := range []Provider{ProviderCodeBuddy, ProviderOhMyPi, ProviderGrok, ProviderKimi, ProviderDSH, ProviderDroid} {
		t.Run(string(provider), func(t *testing.T) {
			mockCLIPath(t, provider)
			workspace := t.TempDir()
			t.Setenv("COVE_TEST_ACP_WORKSPACE", workspace)
			t.Setenv("XAI_API_KEY", "synthetic-key")
			configDir := t.TempDir()
			t.Setenv("KIMI_CODE_HOME", configDir)
			t.Setenv("DSH_HOME", configDir)
			t.Setenv("FACTORY_HOME", configDir)
			script := `#!/bin/sh
[ . -ef "$COVE_TEST_ACP_WORKSPACE" ] || exit 1
IFS= read -r request || exit 1
case "$*" in
  *grok*|*'agent stdio'*)
    printf '%s\n' '{"jsonrpc":"2.0","id":1,"result":{"authMethods":[{"id":"xai.api_key"}]}}'
    IFS= read -r request || exit 1
    case "$request" in *'"headless":true'*'"methodId":"xai.api_key"'*) ;; *) exit 1 ;; esac
    printf '%s\n' '{"jsonrpc":"2.0","id":2,"result":{}}'
    session_id=3 ;;
  *)
    printf '%s\n' '{"jsonrpc":"2.0","id":1,"result":{}}'
    session_id=2 ;;
esac
IFS= read -r request || exit 1
case "$request" in *'"cwd":"'"$COVE_TEST_ACP_WORKSPACE"'"'*) ;; *) exit 1 ;; esac
printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"mock-session","configOptions":[{"id":"model","options":[{"value":"sample/acp","name":"Workspace Model"}]}]}}\n' "$session_id"
IFS= read -r request
`
			binary := filepath.Join(os.Getenv("PATH"), agent.BinaryName(agent.Provider(provider)))
			if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			app, tester := newHeadlessApp(false, "en")
			app.RefreshCLIStatus()
			thread := app.activeThread()
			thread.Provider, thread.ModelID, thread.WorktreePath = provider, "", workspace
			app.Sync()
			tester.Frame()
			if err := tester.Click(providerDisplayName(provider) + " ▾"); err != nil {
				t.Fatal(err)
			}
			frameUntil(t, tester, "workspace ACP model", func() bool { return tester.HasText("Workspace Model") })
			if err := tester.Click("Workspace Model"); err != nil {
				t.Fatal(err)
			}
			if thread.ModelID != "sample/acp" {
				t.Fatalf("selected model = %q, want sample/acp", thread.ModelID)
			}
		})
	}
}

func TestClaudeModelPickerReadsProjectSettings(t *testing.T) {
	mockCLIPath(t, ProviderClaude)
	workspace := t.TempDir()
	userConfig := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", userConfig)
	if err := os.WriteFile(filepath.Join(userConfig, "settings.json"), []byte(`{"availableModels":["example-user"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	projectConfig := filepath.Join(workspace, ".claude")
	if err := os.Mkdir(projectConfig, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, config := range map[string]string{
		"settings.json":       `{"model":"example-shared","availableModels":["example-shared"]}`,
		"settings.local.json": `{"model":"example-local","availableModels":["example-local","example-allowed"]}`,
	} {
		if err := os.WriteFile(filepath.Join(projectConfig, name), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	app, tester := newHeadlessApp(false, "en")
	app.RefreshCLIStatus()
	thread := app.activeThread()
	thread.Provider, thread.ModelID, thread.WorktreePath = ProviderClaude, "", workspace
	app.Sync()
	tester.Frame()
	if err := tester.Click("Claude ▾"); err != nil {
		t.Fatal(err)
	}
	frameUntil(t, tester, "Claude project settings", func() bool {
		return tester.HasText("example-local") && tester.HasText("example-shared") && tester.HasText("example-allowed") && tester.HasText("example-user")
	})
	if tester.HasText("Claude Opus") {
		t.Fatal("picker showed a built-in model excluded by the settings allowlist")
	}
}

func TestCodexModelPickerUsesAppServerCatalog(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a POSIX shell launcher")
	}
	mockCLIPath(t, ProviderCodex)
	workspace := t.TempDir()
	t.Setenv("COVE_TEST_CODEX_WORKSPACE", workspace)
	script := `#!/bin/sh
[ . -ef "$COVE_TEST_CODEX_WORKSPACE" ] || exit 1
IFS= read -r request || exit 1
case "$request" in *'"method":"initialize"'*) ;; *) exit 1 ;; esac
printf '%s\n' '{"id":1,"result":{}}'
IFS= read -r request || exit 1
case "$request" in *'"method":"initialized"'*) ;; *) exit 1 ;; esac
IFS= read -r request || exit 1
case "$request" in *'"method":"model/list"'*) ;; *) exit 1 ;; esac
printf '%s\n' '{"id":2,"result":{"data":[{"id":"synthetic-row","model":"sample-model","displayName":"Custom Catalog Model","defaultReasoningEffort":"low","supportedReasoningEfforts":[{"reasoningEffort":"low"}]}],"nextCursor":null}}'
IFS= read -r request
`
	if err := os.WriteFile(filepath.Join(os.Getenv("PATH"), "codex"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	app, tester := newHeadlessApp(false, "en")
	app.RefreshCLIStatus()
	thread := app.activeThread()
	thread.Provider, thread.ModelID, thread.WorktreePath = ProviderCodex, "", workspace
	app.Sync()
	tester.Frame()
	if err := tester.Click("Codex ▾"); err != nil {
		t.Fatal(err)
	}
	frameUntil(t, tester, "Codex custom catalog", func() bool { return tester.HasText("Custom Catalog Model") })
}

func TestModelPickersShowDetectedAgents(t *testing.T) {
	for _, tc := range []struct {
		name, open, trigger string
		dark                bool
	}{
		{name: "new worktree", open: "在 acme/web-console 新建 Worktree", trigger: "Agent Codex"},
		{name: "blank chat", open: "新建", trigger: "Codex ▾", dark: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mockCLIPath(t, ProviderCodex)
			// The mock CLI cannot serve a catalog, so discovery must use a synthetic cache.
			codexHome := t.TempDir()
			t.Setenv("CODEX_HOME", codexHome)
			catalog := []byte(`{"models":[{"slug":"mock-model","display_name":"Mock Model","visibility":"list"}]}`)
			if err := os.WriteFile(filepath.Join(codexHome, "models_cache.json"), catalog, 0o600); err != nil {
				t.Fatal(err)
			}
			app, tester := newHeadlessApp(tc.dark, "zh-Hans")
			app.LastProvider = ProviderClaude
			app.RefreshCLIStatus()
			if err := tester.Click(tc.open); err != nil {
				t.Fatalf("open %s: %v", tc.name, err)
			}
			if err := tester.Click(tc.trigger); err != nil {
				t.Fatalf("expected the picker to start on Codex: %v", err)
			}
			frameUntil(t, tester, "the detected Agent's model list", func() bool { return tester.HasText("Mock Model") })
			for _, label := range []string{"Claude", "Antigravity", "OpenCode", "Hermes", "ZCode"} {
				if _, found := tester.Find(label); found {
					t.Errorf("found a selector for undetected Agent %s", label)
				}
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				name := "cove-model-picker-detected-worktree.png"
				if tc.dark {
					name = "cove-model-picker-detected-chat.png"
				}
				tester.Advance(260 * time.Millisecond)
				savePNG(t, filepath.Join(dir, name), tester.Image())
			}
		})
	}
}

func TestNewWorktreeOffersSettingsWhenNoAgentIsAvailable(t *testing.T) {
	mockCLIPath(t)
	app, tester := newHeadlessApp(false, "zh-Hans")
	app.RefreshCLIStatus()
	if err := tester.Click("在 acme/web-console 新建 Worktree"); err != nil {
		t.Fatalf("open new worktree: %v", err)
	}
	if !tester.HasText("没有可用的 Agent") {
		t.Fatal("expected an explanation when no CLI is available")
	}
	if err := tester.Click("打开 Agent 设置"); err != nil {
		t.Fatalf("open Agent settings: %v", err)
	}
	if !app.ShowSettings || app.SettingsSection != settingsSecAgents {
		t.Fatal("expected to open the Agent settings section")
	}
}

func TestUnavailableSessionKeepsDraft(t *testing.T) {
	mockCLIPath(t, ProviderCodex)
	app, tester := newHeadlessApp(false, "zh-Hans")
	app.RefreshCLIStatus()
	tab, thread := app.activeTab(), app.activeThread()
	before := len(thread.Messages)
	tab.ComposerInput = "Synthetic draft"
	app.sendMessageInTab(app.focusedPane(), tab)
	app.Sync()
	tester.Frame()
	if tab.ComposerInput != "Synthetic draft" || len(thread.Messages) != before {
		t.Fatal("expected to keep the draft outside the conversation until the CLI is available")
	}
	if !tester.HasText("未检测到 Claude CLI") {
		t.Fatal("expected the composer to name the missing CLI")
	}
}
