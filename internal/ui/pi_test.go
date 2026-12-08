package coveui

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cove/internal/agent"
)

func TestPiModelPicker(t *testing.T) {
	for _, dark := range []bool{false, true} {
		app, tester := newHeadlessApp(dark, "en")
		if err := tester.Click("New"); err != nil {
			t.Fatal(err)
		}
		if err := tester.Click("Claude ▾"); err != nil {
			t.Fatal(err)
		}
		tester.Advance(300 * time.Millisecond)
		if err := tester.Click("Pi"); err != nil {
			t.Fatal(err)
		}
		tester.Advance(300 * time.Millisecond)
		if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
			name := "cove-pi-picker-light.png"
			if dark {
				name = "cove-pi-picker-dark.png"
			}
			savePNG(t, filepath.Join(dir, name), tester.Image())
		}
		if err := tester.Click("Default (CLI)"); err != nil {
			t.Fatal(err)
		}
		pane := app.focusedPane()
		tab := pane.Tabs[pane.ActiveTab]
		if tab.NewProvider != ProviderPi || tab.NewMode != agent.ModePiDefault {
			t.Fatalf("agent = %q, permission mode = %q", tab.NewProvider, tab.NewMode)
		}
	}
}

func TestPiStreamPresentation(t *testing.T) {
	app, tester := newHeadlessApp(false, "en")
	th := app.activeThread()
	th.Provider = ProviderPi
	th.ModelLabel = "Pi"
	th.Status = StatusRunning
	path := filepath.Join(t.TempDir(), "mock-tool.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	bitmap := image.NewRGBA(image.Rect(0, 0, 120, 64))
	for y := range bitmap.Bounds().Dy() {
		for x := range bitmap.Bounds().Dx() {
			bitmap.SetRGBA(x, y, color.RGBA{R: uint8(50 + x), G: 110, B: 160, A: 255})
		}
	}
	err = png.Encode(f, bitmap)
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("write tool image: %v, %v", err, closeErr)
	}
	msg := &Message{ID: "mock-pi-stream", ThinkingLive: true}
	th.Messages = []*Message{msg}
	for _, event := range []agent.Event{
		{Kind: agent.EventText, BlockID: "a", Text: "First"},
		{Kind: agent.EventThinking, BlockID: "b", Text: "draft thought"},
		{Kind: agent.EventText, BlockID: "c", Text: "Second"},
		{Kind: agent.EventText, BlockID: "a", Text: "Corrected", ReplaceBlock: true},
		{Kind: agent.EventThinking, BlockID: "b", Text: "final thought", ReplaceBlock: true},
		{Kind: agent.EventStatus, StatusKey: "pi.status.name", StatusArgs: map[string]any{"name": "Mock session"}},
		{Kind: agent.EventToolEnd, ToolID: "mock-tool", ToolLabel: "Synthetic tool", ToolDetail: "Mock details", ToolMeta: "750ms", ToolImages: []string{path}},
	} {
		app.applyAgentEvent(th, msg, event, nil, false)
	}
	if msg.Text != "Corrected\n\nSecond" || len(msg.Reasoning.Steps) != 1 || msg.Reasoning.Steps[0] != "final thought" {
		t.Fatalf("text = %q, reasoning = %+v", msg.Text, msg.Reasoning)
	}
	status, tool := msg.Tools.Items[1], msg.Tools.Items[2]
	if status.Label != "Pi session named Mock session" || tool.Meta != "750ms" || len(tool.Images) != 1 {
		t.Fatalf("status = %+v, tool = %+v", status, tool)
	}
	tool.Open = true
	app.markChat()
	tester.Advance(300 * time.Millisecond)
	if !tester.HasText("Mock details") {
		t.Fatal("expanded tool details were not rendered")
	}
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, "cove-pi-stream-light.png"), tester.Image())
		app.ThemeMode = 2
		app.markChat()
		tester.Advance(300 * time.Millisecond)
		savePNG(t, filepath.Join(dir, "cove-pi-stream-dark.png"), tester.Image())
	}
	if err := tester.Click("Open tool output image"); err != nil || app.LightboxImagePath != path {
		t.Fatalf("tool image did not open in lightbox: %v, %q", err, app.LightboxImagePath)
	}
}
