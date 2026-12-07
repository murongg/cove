package coveui

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cove/internal/agent"
)

type stubRoundTripper func(*http.Request) (*http.Response, error)

func (f stubRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func stubJSONResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func waitForAgentPhase(t *testing.T, app *App, prov Provider, want AgentUpdatePhase) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		app.testMu.Lock()
		var got AgentUpdatePhase
		var errMsg string
		if entry := app.AgentUpdates[prov]; entry != nil {
			got = entry.Phase
			errMsg = entry.ErrorMsg
		}
		app.testMu.Unlock()
		if got == want {
			return
		}
		if got == AgentUpdateError && want != AgentUpdateError {
			t.Fatalf("unexpected AgentUpdateError for %s while waiting for %v: %s", prov, want, errMsg)
		}
		time.Sleep(10 * time.Millisecond)
	}
	app.testMu.Lock()
	var got AgentUpdatePhase
	if entry := app.AgentUpdates[prov]; entry != nil {
		got = entry.Phase
	}
	app.testMu.Unlock()
	t.Fatalf("timed out waiting for %s AgentUpdatePhase=%v (last=%v)", prov, want, got)
}

func TestAgentUpdatesSettingsSidebarAndInAppUpgradeFlow(t *testing.T) {
	var mu sync.Mutex
	versions := map[agent.Provider]string{
		agent.ProviderClaude:      "2.1.70",
		agent.ProviderCodex:       "0.174.0",
		agent.ProviderAntigravity: "1.5.25",
	}

	updater := &agent.CLIUpdater{
		HTTPClient: &http.Client{
			Transport: stubRoundTripper(func(r *http.Request) (*http.Response, error) {
				switch r.URL.String() {
				case "https://registry.npmjs.org/@anthropic-ai%2Fclaude-code/latest":
					return stubJSONResp(200, `{"version":"2.1.90"}`), nil
				case "https://registry.npmjs.org/@openai%2Fcodex/latest":
					return stubJSONResp(200, `{"version":"0.175.0"}`), nil
				case "https://api.github.com/repos/google-antigravity/antigravity-cli/releases/latest":
					return stubJSONResp(200, `{"tag_name":"v1.5.25","html_url":"https://github.com/google-antigravity/antigravity-cli/releases/tag/v1.5.25"}`), nil
				default:
					return stubJSONResp(404, `{}`), nil
				}
			}),
		},
		LookPath: func(name string) (string, error) {
			switch name {
			case "npm":
				return "/usr/local/bin/npm", nil
			case "brew":
				return "/opt/homebrew/bin/brew", nil
			default:
				return "", errors.New("not found")
			}
		},
		ProbeVersionFn: func(ctx context.Context, p agent.Provider, binPath string) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			return versions[p], nil
		},
		RunUpdateFn: func(ctx context.Context, plan agent.UpdatePlan, onLog func(string)) error {
			if onLog != nil {
				onLog("Fetching latest package metadata…")
				onLog("Installing updated binary…")
			}
			mu.Lock()
			switch plan.Provider {
			case agent.ProviderClaude:
				versions[agent.ProviderClaude] = "2.1.90"
			case agent.ProviderCodex:
				versions[agent.ProviderCodex] = "0.175.0"
			}
			mu.Unlock()
			if onLog != nil {
				onLog("Done.")
			}
			return nil
		},
	}

	app, tester := newHeadlessApp(false, "zh-Hans")
	app.AgentUpdater = updater
	app.CLIStatus = map[agent.Provider]agent.CLIStatus{
		agent.ProviderClaude:      {Provider: agent.ProviderClaude, Binary: "claude", Installed: true, Path: "/Users/dev/.nvm/versions/node/v20/bin/claude"},
		agent.ProviderCodex:       {Provider: agent.ProviderCodex, Binary: "codex", Installed: true, Path: "/opt/homebrew/Caskroom/codex/0.174.0/codex"},
		agent.ProviderAntigravity: {Provider: agent.ProviderAntigravity, Binary: "agy", Installed: true, Path: "/Users/dev/.antigravity/bin/agy"},
		agent.ProviderOpenCode:    {Provider: agent.ProviderOpenCode, Binary: "opencode", Installed: false},
	}

	var openedURL string
	app.openURLFunc = func(u string) { openedURL = u }

	// Open Settings -> Agents and trigger Check Updates.
	app.SettingsSection = settingsSecAgents
	app.OpenSettings()
	tester.Frame()

	if err := tester.Click("检查更新"); err != nil {
		t.Fatalf("click 检查更新: %v", err)
	}
	waitForAgentPhase(t, app, ProviderClaude, AgentUpdateAvailable)
	waitForAgentPhase(t, app, ProviderCodex, AgentUpdateAvailable)
	waitForAgentPhase(t, app, ProviderAntigravity, AgentUpdateUpToDate)
	tester.Frame()
	tester.Advance(260 * time.Millisecond)

	if !tester.HasText("v2.1.70 → v2.1.90") {
		t.Fatalf("expected Claude version transition text in Settings -> Agents")
	}
	if !tester.HasText("全部更新 (2)") {
		t.Fatalf("expected Update All (2) button when 2 agents have updates")
	}
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, "cove-agent-updates-light-zh.png"), tester.Image())
		app.ThemeMode = 2
		app.Sync()
		tester.Frame()
		tester.Advance(260 * time.Millisecond)
		savePNG(t, filepath.Join(dir, "cove-agent-updates-dark-zh.png"), tester.Image())
		app.ThemeMode = 1
		app.Sync()
		tester.Frame()
	}

	// Open Claude release notes icon button.
	if err := tester.Click("Claude 更新日志"); err != nil {
		t.Fatalf("click Claude release notes: %v", err)
	}
	if !strings.Contains(openedURL, "claude-code") {
		t.Fatalf("expected Claude changelog URL, got %q", openedURL)
	}

	// Close Settings -> sidebar shows quiet agent update pill; clicking it returns to Settings -> Agents.
	app.closeSettings()
	tester.Frame()
	tester.Advance(260 * time.Millisecond)
	if !tester.HasText("2 个 Agent 可更新") {
		t.Fatalf("expected sidebar agent update pill '2 个 Agent 可更新'")
	}
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, "cove-agent-updates-sidebar-zh.png"), tester.Image())
	}
	if err := tester.Click("2 个 Agent 可更新"); err != nil {
		t.Fatalf("click sidebar agent update pill: %v", err)
	}
	tester.Frame()
	if !app.ShowSettings || app.SettingsSection != settingsSecAgents {
		t.Fatalf("expected clicking sidebar pill to open Settings -> Agents, got show=%v sec=%d", app.ShowSettings, app.SettingsSection)
	}

	// Update Claude inside Cove and verify live logs + updated version state.
	if err := tester.Click("更新 Claude"); err != nil {
		t.Fatalf("click 更新 Claude: %v", err)
	}
	waitForAgentPhase(t, app, ProviderClaude, AgentUpdateUpdated)
	tester.Frame()
	tester.Advance(260 * time.Millisecond)
	if !tester.HasText("已更新至 v2.1.90") {
		t.Fatalf("expected '已更新至 v2.1.90' after Claude update")
	}
	if !tester.HasText("已将 Claude Code 更新至 v2.1.90") {
		t.Fatalf("expected localized zh-Hans toast after Claude update")
	}
	if !tester.HasText("npm install -g @anthropic-ai/claude-code@latest") {
		t.Fatalf("expected update command log line in inset")
	}
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, "cove-agent-updated-logs-zh.png"), tester.Image())
	}

	// Collapse logs and verify toggle works.
	if err := tester.Click("Claude 收起日志"); err != nil {
		t.Fatalf("click hide logs: %v", err)
	}
	if app.AgentUpdates[ProviderClaude].LogsOpen {
		t.Fatalf("expected Claude LogsOpen=false after clicking hide logs")
	}

	// Remaining single update (Codex) shows single-agent pill in sidebar.
	app.closeSettings()
	tester.Frame()
	if !tester.HasText("Codex v0.175.0 可更新") {
		t.Fatalf("expected single-agent sidebar pill for Codex v0.175.0")
	}
}

func TestAgentUpdateErrorRetryAndCancel(t *testing.T) {
	failOnce := true
	blockCh := make(chan struct{})
	startedCh := make(chan struct{}, 1)

	updater := &agent.CLIUpdater{
		HTTPClient: &http.Client{
			Transport: stubRoundTripper(func(r *http.Request) (*http.Response, error) {
				switch r.URL.String() {
				case "https://registry.npmjs.org/@anthropic-ai%2Fclaude-code/latest":
					return stubJSONResp(200, `{"version":"2.2.0"}`), nil
				case "https://registry.npmjs.org/@openai%2Fcodex/latest":
					return stubJSONResp(200, `{"version":"0.180.0"}`), nil
				default:
					return stubJSONResp(404, `{}`), nil
				}
			}),
		},
		LookPath: func(name string) (string, error) {
			if name == "npm" {
				return "/usr/local/bin/npm", nil
			}
			return "", errors.New("not found")
		},
		ProbeVersionFn: func(ctx context.Context, p agent.Provider, binPath string) (string, error) {
			if p == agent.ProviderClaude {
				if failOnce {
					return "2.1.0", nil
				}
				return "2.2.0", nil
			}
			return "0.170.0", nil
		},
		RunUpdateFn: func(ctx context.Context, plan agent.UpdatePlan, onLog func(string)) error {
			if plan.Provider == agent.ProviderClaude {
				if failOnce {
					failOnce = false
					if onLog != nil {
						onLog("EACCES: permission denied")
					}
					return errors.New("permission denied")
				}
				if onLog != nil {
					onLog("Updated claude to 2.2.0")
				}
				return nil
			}
			select {
			case startedCh <- struct{}{}:
			default:
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-blockCh:
				return nil
			}
		},
	}

	app, tester := newHeadlessApp(false, "en")
	app.AgentUpdater = updater
	app.CLIStatus = map[agent.Provider]agent.CLIStatus{
		agent.ProviderClaude: {Provider: agent.ProviderClaude, Binary: "claude", Installed: true, Path: "/Users/dev/.local/bin/claude"},
		agent.ProviderCodex:  {Provider: agent.ProviderCodex, Binary: "codex", Installed: true, Path: "/Users/dev/.nvm/versions/node/v20/bin/codex"},
	}

	// Open via Command Palette -> filter and click Check Agent Updates.
	app.OpenCommandPalette()
	app.CommandPalette.Query = "agent update"
	app.Sync()
	tester.Frame()
	if err := tester.Click("Check Agent Updates"); err != nil {
		t.Fatalf("click Check Agent Updates in command palette: %v", err)
	}
	waitForAgentPhase(t, app, ProviderClaude, AgentUpdateAvailable)
	waitForAgentPhase(t, app, ProviderCodex, AgentUpdateAvailable)
	tester.Frame()

	// Trigger Claude update -> fails first time -> shows Retry button -> Retry succeeds.
	if err := tester.Click("Update Claude"); err != nil {
		t.Fatalf("click Update Claude: %v", err)
	}
	waitForAgentPhase(t, app, ProviderClaude, AgentUpdateError)
	tester.Frame()
	if !tester.HasText("permission denied") {
		t.Fatalf("expected error detail text in inset")
	}
	if err := tester.Click("Retry Claude update"); err != nil {
		t.Fatalf("click Retry Claude update: %v", err)
	}
	waitForAgentPhase(t, app, ProviderClaude, AgentUpdateUpdated)
	tester.Frame()
	if !tester.HasText("Updated to v2.2.0") {
		t.Fatalf("expected 'Updated to v2.2.0' after retry")
	}

	// Start Codex update -> cancel while running -> returns to AgentUpdateAvailable.
	if err := tester.Click("Update Codex"); err != nil {
		t.Fatalf("click Update Codex: %v", err)
	}
	select {
	case <-startedCh:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for Codex update to start")
	}
	tester.Frame()
	if err := tester.Click("Cancel Codex update"); err != nil {
		t.Fatalf("click Cancel Codex update: %v", err)
	}
	waitForAgentPhase(t, app, ProviderCodex, AgentUpdateAvailable)
	close(blockCh)
}
