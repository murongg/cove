package coveui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"cove/internal/agent"
)

func TestAgentsPage(t *testing.T) {
	for _, tc := range []struct {
		name, locale string
		dark         bool
	}{
		{"dark", "zh-Hans", true},
		{"light", "zh-Hans", false},
		{"compact-dark", "en", true},
		{"compact-light", "en", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, tt := newHeadlessApp(tc.dark, tc.locale)
			defer a.Close()
			if tc.locale == "en" {
				tt.Resize(880, 580)
			}
			a.CLIStatus = map[agent.Provider]agent.CLIStatus{
				agent.ProviderClaude: {Installed: true, Path: "/usr/local/bin/claude"},
				agent.ProviderCodex:  {Installed: true, Path: "/usr/local/bin/codex"},
			}
			a.EnabledAgents[ProviderClaude] = true
			a.EnabledAgents[ProviderCodex] = true
			a.Sync()

			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
			}

			click(a.t("agents.title"))
			if a.activePage != "agents" {
				t.Fatalf("expected activePage=agents, got %q", a.activePage)
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "agents-"+tc.name+".png"), tt.Image())
			}

			click("Codex CLI")
			if got := a.selectedAgentProvider().Provider; got != ProviderCodex {
				t.Fatalf("expected selected provider Codex, got %q", got)
			}
			if !tt.HasText("codex") || !tt.HasText(a.t("settings.agents.defaultModel")) {
				t.Fatal("expected Codex CLI details in agent profile")
			}

			// Collapse and reopen the Agents sidebar.
			click(a.t("tab.toggleSidebarLabel"))
			tt.Advance(400 * time.Millisecond)
			if !a.ensureAgentsCollapsed().Peek() {
				t.Fatal("expected agents sidebar to collapse")
			}
			click(a.t("tab.toggleSidebarLabel"))
			tt.Advance(400 * time.Millisecond)
			if a.ensureAgentsCollapsed().Peek() {
				t.Fatal("expected agents sidebar to reopen")
			}

			// Start a new quick chat session for the selected agent.
			click(a.t("chat.tuiNewSession"))
			if a.activePage != "" {
				t.Fatalf("expected new session to return to workspace, got %q", a.activePage)
			}
			tab := a.activeTab()
			if tab == nil || tab.ThreadID != "" || tab.NewProvider != ProviderCodex {
				t.Fatalf("expected blank tab pre-selected with Codex, got %+v", tab)
			}
			if ow := tt.OwnedWrites(); len(ow) > 0 {
				t.Fatalf("unexpected signal writes during render: %v", ow)
			}
		})
	}
}
