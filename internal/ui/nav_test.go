package coveui

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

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
