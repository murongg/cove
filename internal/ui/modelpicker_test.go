package coveui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"cove/internal/agent"
)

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
			app, tester := newHeadlessApp(tc.dark, "zh-Hans")
			app.LastProvider = ProviderClaude
			app.ProviderModels[ProviderCodex] = []agent.ModelChoice{
				{IconKind: "codex"},
				{ID: "mock-model", Label: "Mock Model", IconKind: "codex"},
			}
			app.RefreshCLIStatus()
			if err := tester.Click(tc.open); err != nil {
				t.Fatalf("open %s: %v", tc.name, err)
			}
			if err := tester.Click(tc.trigger); err != nil {
				t.Fatalf("expected the picker to start on Codex: %v", err)
			}
			if !tester.HasText("Mock Model") {
				t.Fatal("expected the detected Agent's model list")
			}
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
