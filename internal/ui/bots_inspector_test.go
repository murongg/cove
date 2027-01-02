package coveui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cove/internal/bots"
	"github.com/egoist/mygo/ui"
)

func TestBotInspectorRightRailAndOnDemandDrawer(t *testing.T) {
	for _, tc := range []struct {
		name   string
		dark   bool
		locale string
	}{
		{"light-zh", false, "zh-Hans"},
		{"dark-en", true, "en"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, tt := newHeadlessApp(tc.dark, tc.locale)
			defer a.Close()

			mgr, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
			if err != nil {
				t.Fatalf("NewManager: %v", err)
			}
			a.InitBotsManager(mgr)

			b, err := mgr.CreateBot(bots.CreateBotInput{
				Name:           "Release Bot",
				Provider:       "claude",
				Model:          "Sonnet 4.6",
				PermissionMode: "Ask for approval",
				AllowedRepos:   []string{"cove"},
				OwnerName:      "Owner",
			})
			if err != nil {
				t.Fatalf("CreateBot: %v", err)
			}
			_, _ = mgr.ConfigureConnector(b.ID, bots.ConnectorConfig{Kind: bots.ConnectorWebhook, Enabled: true}, "")
			_, _ = mgr.AddMemory(b.ID, "Wait for manual approval before pushing release tags.")
			_, _ = mgr.HandleInbound(context.Background(), bots.InboundEvent{
				BotID:        b.ID,
				Connector:    bots.ConnectorWebhook,
				ChannelLabel: "Webhook",
				ExternalKey:  "wh:release",
				SenderID:     "owner",
				SenderName:   "Owner",
				Text:         "Prepare synthetic release notes.",
			})

			a.openBotChat(b.ID, b.Chats[0].ID)
			tt.Frame()

			st := a.ensureBotsState()
			if st.inspectorOpen {
				t.Fatal("expected Bot inspector drawer to start collapsed to the slim right icon rail")
			}
			if _, ok := tt.Find(a.t("bots.insp.whoCanAsk")); ok {
				t.Fatal("drawer content should not render while collapsed")
			}

			// Rail icons are mounted and reachable while collapsed.
			memRailRect, ok := tt.Find(a.t("bots.insp.memory"))
			if !ok {
				t.Fatal("expected Memory rail icon while drawer is collapsed")
			}
			if memRailRect.X < 1200 {
				t.Fatalf("expected right rail icon near right window edge, got X=%.1f", memRailRect.X)
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "planb-collapsed-"+tc.name+".png"), tt.Image())
			}

			// 1. Clicking a rail icon opens the drawer straight to that module.
			tt.ClickAt(memRailRect.Center())
			tt.Frame()
			if !st.inspectorOpen || st.inspectorTab.Peek() != botInspMemory {
				t.Fatalf("expected Memory drawer open after clicking rail icon, got open=%v tab=%d", st.inspectorOpen, st.inspectorTab.Peek())
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "planb-memory-"+tc.name+".png"), tt.Image())
			}

			// 2. Clicking another rail icon switches modules in place.
			if err := tt.Click(a.t("bots.insp.needsTab")); err != nil {
				t.Fatalf("click Needs rail icon: %v", err)
			}
			tt.Frame()
			if !st.inspectorOpen || st.inspectorTab.Peek() != botInspHome {
				t.Fatalf("expected Needs drawer active, got open=%v tab=%d", st.inspectorOpen, st.inspectorTab.Peek())
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "planb-needs-"+tc.name+".png"), tt.Image())
			}

			// 3. Clicking the currently active rail icon collapses the drawer back to the slim rail.
			tt.ClickAt(ui.Point{X: memRailRect.Center().X, Y: memRailRect.Center().Y})
			tt.Frame()
			if !st.inspectorOpen || st.inspectorTab.Peek() != botInspMemory {
				t.Fatalf("expected switching back to Memory via rail coords, got open=%v tab=%d", st.inspectorOpen, st.inspectorTab.Peek())
			}
			tt.ClickAt(memRailRect.Center())
			tt.Frame()
			if st.inspectorOpen {
				t.Fatal("expected clicking active rail icon to collapse the drawer")
			}

			// 4. Cmd+D reopens the last active module, and drawer header close collapses it.
			tt.Key(ui.Cmd, ui.KeyD)
			tt.Frame()
			if !st.inspectorOpen || st.inspectorTab.Peek() != botInspMemory {
				t.Fatalf("expected Cmd+D to reopen last module (Memory), got open=%v tab=%d", st.inspectorOpen, st.inspectorTab.Peek())
			}
			if err := tt.Click(a.t("common.close")); err != nil {
				t.Fatalf("click drawer close button: %v", err)
			}
			tt.Advance(100 * time.Millisecond)
			if st.inspectorOpen {
				t.Fatal("expected drawer close button to collapse inspector")
			}

			// 5. Verify Goals, Automations, Activity, Connectors, Diff, and Security rail icons all open cleanly.
			for _, mod := range []struct {
				label string
				want  int
			}{
				{a.t("bots.goals.title"), botInspGoals},
				{a.t("bots.insp.automationsTab"), botInspAutomations},
				{a.t("bots.insp.connectors"), botInspConnectors},
				{a.t("bots.insp.diff"), botInspDiff},
				{a.t("bots.insp.activityTab"), botInspActivity},
				{a.t("bots.insp.security"), botInspSecurity},
			} {
				if err := tt.Click(mod.label); err != nil {
					t.Fatalf("click rail module %q: %v", mod.label, err)
				}
				tt.Frame()
				if !st.inspectorOpen || st.inspectorTab.Peek() != mod.want {
					t.Fatalf("module %q: got open=%v tab=%d, want open=true tab=%d", mod.label, st.inspectorOpen, st.inspectorTab.Peek(), mod.want)
				}
			}
		})
	}
}
