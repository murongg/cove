package coveui

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cove/internal/bots"
	"cove/internal/config"
	"cove/internal/remote"

	"github.com/egoist/mygo/ui"
)

func TestPanelSizesRestoreAcrossRestarts(t *testing.T) {
	for _, tc := range []struct {
		name  string
		theme int
		show  func(*testing.T, *App)
		reset bool
	}{
		{"sidebar", 1, func(_ *testing.T, a *App) { a.setActivePage("agents") }, true},
		{"changes", 2, func(t *testing.T, a *App) {
			a.activeThread().WorktreePath = t.TempDir()
			a.ShowDiff = true
			a.Sync()
		}, true},
		{"diff-columns", 2, func(t *testing.T, a *App) {
			th := a.activeThread()
			th.WorktreePath = t.TempDir()
			th.Files = []*DiffFile{newDiffFile("example.txt", "example.txt", "modified", "before\n", "after\n")}
			a.SidebarHidden, a.ShowDiff, a.DiffLayout = true, true, 1
			a.Sync()
		}, false},
		{"bots", 1, func(t *testing.T, a *App) {
			mgr, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
			if err != nil {
				t.Fatal(err)
			}
			bot, err := mgr.CreateBot(bots.CreateBotInput{Name: "Test Bot", Provider: "claude"})
			if err != nil {
				t.Fatal(err)
			}
			a.InitBotsManager(mgr)
			a.openBotChat(bot.ID, "")
			a.toggleBotInspectorModule(botInspHome)
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "preferences.json")
			prefs := config.DefaultPreferences()
			prefs.Onboarded, prefs.Locale, prefs.ThemeMode = true, "en", tc.theme
			open := func(prefs config.Preferences) (*App, *ui.Tester) {
				t.Helper()
				a := NewApp()
				t.Cleanup(a.Close)
				a.DisableLiveTerminal()
				a.ApplyPreferences(path, prefs)
				tt := ui.NewTester(a.View, 1320, 840)
				tc.show(t, a)
				tt.Frame()
				return a, tt
			}
			reopen := func(a *App) (*App, *ui.Tester) {
				t.Helper()
				a.Close()
				saved, err := config.Load(path)
				if err != nil {
					t.Fatal(err)
				}
				return open(saved)
			}
			divider := func(tt *ui.Tester) ui.Point {
				t.Helper()
				var x float32
				for _, node := range tt.AccessAll() {
					if node.Name == "Divider" && !node.Offscreen {
						x = max(x, node.Bounds.Center().X)
					}
				}
				if x == 0 {
					t.Fatal("missing panel divider")
				}
				return ui.Point{X: x, Y: 240}
			}

			app, tester := open(prefs)
			start := divider(tester)
			tester.Drag(start, ui.Point{X: start.X - 72, Y: start.Y})
			tester.Frame()
			resized := divider(tester)
			if resized.X >= start.X-30 {
				t.Fatalf("drag moved divider from %.1f to %.1f", start.X, resized.X)
			}
			if tc.name == "diff-columns" {
				app.DiffLayout = 0
				app.Sync()
				tester.Frame()
				app.DiffLayout = 1
				app.Sync()
				tester.Frame()
				if got := divider(tester); math.Abs(float64(got.X-resized.X)) > 1 {
					t.Fatalf("after switching diff layouts divider is at %.1f, want %.1f", got.X, resized.X)
				}
			}
			app, tester = reopen(app)
			if got := divider(tester); math.Abs(float64(got.X-resized.X)) > 1 {
				t.Fatalf("after restart divider is at %.1f, want %.1f", got.X, resized.X)
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "restored-"+tc.name+".png"), tester.Image())
			}

			if !tc.reset {
				return
			}
			tester.ClickCount(divider(tester), 2)
			tester.Frame()
			reset := divider(tester)
			if reset.X <= resized.X+30 {
				t.Fatalf("reset moved divider from %.1f to %.1f", resized.X, reset.X)
			}
			_, tester = reopen(app)
			if got := divider(tester); math.Abs(float64(got.X-reset.X)) > 1 {
				t.Fatalf("after restart divider is at %.1f, want reset to %.1f", got.X, reset.X)
			}
		})
	}
}

func TestSidebarResizableAcrossPages(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{"light", false},
		{"dark", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, tt := newHeadlessApp(tc.dark, "en")
			defer a.Close()

			dragDivider := func(page string, deltaX float32) float32 {
				t.Helper()
				div, ok := tt.Find("Divider")
				if !ok {
					t.Fatalf("%s: expected resizable sidebar Divider", page)
				}
				// Drag from inside the content area (below the 40px top bar) to match
				// real pointer drags along the sidebar border.
				start := ui.Point{X: div.Center().X, Y: 200}
				end := ui.Point{X: start.X + deltaX, Y: 200}
				tt.Drag(start, end)
				tt.Frame()
				return a.SidebarWidth
			}

			doubleClickDivider := func(page string) float32 {
				t.Helper()
				div, ok := tt.Find("Divider")
				if !ok {
					t.Fatalf("%s: expected resizable sidebar Divider for reset", page)
				}
				tt.ClickCount(ui.Point{X: div.Center().X, Y: 200}, 2)
				tt.Frame()
				return a.SidebarWidth
			}

			// 1. Agents page: widen sidebar, collapse/reopen preserves width, double-click resets.
			a.setActivePage("agents")
			tt.Frame()
			initial := a.SidebarWidth
			widened := dragDivider("agents", 48)
			if widened <= initial+20 {
				t.Fatalf("agents: dragging divider right did not widen sidebar: got %.1f, initial %.1f", widened, initial)
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "agents-resized-"+tc.name+".png"), tt.Image())
			}

			if err := tt.Click(a.t("tab.toggleSidebarLabel")); err != nil {
				t.Fatalf("agents collapse: %v", err)
			}
			tt.Advance(400 * time.Millisecond)
			if _, ok := tt.Find("Divider"); ok {
				t.Fatal("agents: collapsed sidebar should not show Divider")
			}
			if err := tt.Click(a.t("tab.toggleSidebarLabel")); err != nil {
				t.Fatalf("agents reopen: %v", err)
			}
			tt.Advance(400 * time.Millisecond)
			if math.Abs(float64(a.SidebarWidth-widened)) > 1 {
				t.Fatalf("agents: reopening sidebar changed width from %.1f to %.1f", widened, a.SidebarWidth)
			}

			// 2. Inbox page: inherits width from Agents, can narrow via drag, collapses cleanly.
			a.setActivePage("inbox")
			tt.Frame()
			if math.Abs(float64(a.SidebarWidth-widened)) > 1 {
				t.Fatalf("inbox: expected shared width %.1f, got %.1f", widened, a.SidebarWidth)
			}
			narrowed := dragDivider("inbox", -72)
			if narrowed >= widened-40 {
				t.Fatalf("inbox: dragging divider left did not narrow sidebar: got %.1f, before %.1f", narrowed, widened)
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "inbox-resized-"+tc.name+".png"), tt.Image())
			}

			if err := tt.Click(a.t("tab.toggleSidebarLabel")); err != nil {
				t.Fatalf("inbox collapse: %v", err)
			}
			tt.Advance(400 * time.Millisecond)
			if _, ok := tt.Find("Divider"); ok {
				t.Fatal("inbox: collapsed sidebar should not show Divider")
			}
			if err := tt.Click(a.t("tab.toggleSidebarLabel")); err != nil {
				t.Fatalf("inbox reopen: %v", err)
			}
			tt.Advance(400 * time.Millisecond)

			// 3. Settings page: inherits width from Inbox, can widen via drag and reset on double-click.
			a.OpenSettings()
			tt.Frame()
			if math.Abs(float64(a.SidebarWidth-narrowed)) > 1 {
				t.Fatalf("settings: expected shared width %.1f, got %.1f", narrowed, a.SidebarWidth)
			}
			settingsWidened := dragDivider("settings", 60)
			if settingsWidened <= narrowed+30 {
				t.Fatalf("settings: dragging divider right did not widen sidebar: got %.1f, before %.1f", settingsWidened, narrowed)
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "settings-resized-"+tc.name+".png"), tt.Image())
			}

			resetWidth := doubleClickDivider("settings")
			if math.Abs(float64(resetWidth-defaultSidebarWidth)) > 1 {
				t.Fatalf("settings: double-clicking divider reset width to %.1f, want %.1f", resetWidth, float32(defaultSidebarWidth))
			}

			// 4. Returning to Workspace keeps the shared width.
			a.closeSettings()
			a.setActivePage("")
			tt.Frame()
			if math.Abs(float64(a.SidebarWidth-defaultSidebarWidth)) > 1 {
				t.Fatalf("workspace: expected shared reset width %.1f, got %.1f", float32(defaultSidebarWidth), a.SidebarWidth)
			}
			if ow := tt.OwnedWrites(); len(ow) > 0 {
				t.Fatalf("unexpected signal writes during render: %v", ow)
			}
		})
	}
}

func TestCloseTransientMenusDismissesBotsPopoversAndPageGuards(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{"light", false},
		{"dark", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, tt := newHeadlessApp(tc.dark, "en")
			defer a.Close()

			mgr, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
			if err != nil {
				t.Fatal(err)
			}
			bot, err := mgr.CreateBot(bots.CreateBotInput{
				Name:      "Popover Guard Bot",
				Avatar:    "penguin",
				Provider:  "claude",
				OwnerName: "Owner",
			})
			if err != nil {
				t.Fatal(err)
			}
			st := a.ensureBotsState()
			st.mgr = mgr
			a.setActivePage("bots")
			tt.Frame()

			// Open Bots "+ New" popover and verify OpenSettings dismisses it via closeTransientMenus.
			st.newMenuOpen = true
			a.markBots()
			tt.Frame()
			if !tt.HasText(a.t("bots.menu.newBot")) {
				t.Fatal("expected Bots new menu popover to render on bots page")
			}

			a.OpenSettings()
			tt.Frame()
			if st.newMenuOpen || tt.HasText(a.t("bots.menu.newBot")) {
				t.Fatal("OpenSettings did not dismiss Bots new menu popover")
			}

			// Even if newMenuOpen is mutated while Settings is open, page guard keeps it hidden.
			st.newMenuOpen = true
			a.markBots()
			tt.Frame()
			if tt.HasText(a.t("bots.menu.newBot")) {
				t.Fatal("Bots new menu popover floated over Settings")
			}
			st.newMenuOpen = false
			a.closeSettings()
			tt.Frame()

			// Open Bots context menu popover and verify OpenCommandPalette dismisses it via closeTransientMenus.
			a.openBotContextMenu("bot", bot.ID, ui.Rect{X: 120, Y: 120, W: 80, H: 24})
			tt.Frame()
			if !tt.HasText(a.t("bots.deleteBot")) {
				t.Fatal("expected Bots context menu popover to render on bots page")
			}

			a.OpenCommandPalette()
			tt.Frame()
			if st.ctxMenuKind != "" || st.ctxMenuID != "" || tt.HasText(a.t("bots.deleteBot")) {
				t.Fatal("OpenCommandPalette did not dismiss Bots context menu popover")
			}
			a.closeCommandPalette()
			tt.Frame()

			// Switching to a remote host or another page hides Bots popovers even if flags are set.
			a.setActivePage("inbox")
			st.ctxMenuKind = "bot"
			st.ctxMenuID = bot.ID
			a.markBots()
			tt.Frame()
			if tt.HasText(a.t("bots.deleteBot")) {
				t.Fatal("Bots context menu popover floated over Inbox")
			}

			a.switchHost(remote.Host{URL: "http://127.0.0.1:0", Name: "Synthetic Remote"})
			a.setActivePage("bots")
			st.newMenuOpen = true
			st.ctxMenuKind = "bot"
			st.ctxMenuID = bot.ID
			a.markBots()
			tt.Frame()
			if tt.HasText(a.t("bots.menu.newBot")) || tt.HasText(a.t("bots.deleteBot")) {
				t.Fatal("local Bots popovers floated over remote-bots")
			}
		})
	}
}

func TestNavHistoryVisitsBotsPage(t *testing.T) {
	a, tt := newHeadlessApp(false, "en")
	defer a.Close()

	mgr, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	a.ensureBotsState().mgr = mgr

	a.setActivePage("")
	tt.Frame()
	a.setActivePage("bots")
	tt.Frame()
	a.setActivePage("inbox")
	tt.Frame()

	// Cmd+[ from inbox must land on bots instead of skipping it.
	tt.Key(ui.Cmd, ui.KeyBracketLeft)
	tt.Frame()
	if a.activePage != "bots" {
		t.Fatalf("Cmd+[ from inbox landed on %q, want %q", a.activePage, "bots")
	}

	// Cmd+[ again returns to workspace.
	tt.Key(ui.Cmd, ui.KeyBracketLeft)
	tt.Frame()
	if a.activePage != "" {
		t.Fatalf("Cmd+[ from bots landed on %q, want workspace", a.activePage)
	}

	// Cmd+] returns to bots, then inbox.
	tt.Key(ui.Cmd, ui.KeyBracketRight)
	tt.Frame()
	if a.activePage != "bots" {
		t.Fatalf("Cmd+] from workspace landed on %q, want %q", a.activePage, "bots")
	}

	tt.Key(ui.Cmd, ui.KeyBracketRight)
	tt.Frame()
	if a.activePage != "inbox" {
		t.Fatalf("Cmd+] from bots landed on %q, want %q", a.activePage, "inbox")
	}
}
