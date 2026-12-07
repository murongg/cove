package components

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestSegmentedAndButtons(t *testing.T) {
	selected := 0
	primaryClicks := 0
	secondaryClicks := 0
	chipRemoved := false

	pal := NewPalette(false)
	tester := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(UITheme(pal))
		ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
			Segmented(c, pal, &selected, false, "Unified", "Split")
			if PrimaryButton(c, pal, "Confirm", nil) {
				primaryClicks++
			}
			if SecondaryButton(c, pal, "Cancel", nil) {
				secondaryClicks++
			}
			if !chipRemoved {
				if RemovableChip(c, pal, "chip-1", "@file.go", nil) {
					chipRemoved = true
				}
			}
		})
	}, 480, 320)

	if err := tester.Click("Split"); err != nil {
		t.Fatalf("click Split: %v", err)
	}
	if selected != 1 {
		t.Fatalf("expected selected 1, got %d", selected)
	}

	if err := tester.Click("Confirm"); err != nil {
		t.Fatalf("click Confirm: %v", err)
	}
	if primaryClicks != 1 {
		t.Fatalf("expected 1 primary click, got %d", primaryClicks)
	}

	if err := tester.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	if secondaryClicks != 1 {
		t.Fatalf("expected 1 secondary click, got %d", secondaryClicks)
	}

	if err := tester.Click("Remove @file.go"); err != nil {
		t.Fatalf("click removable chip: %v", err)
	}
	if !chipRemoved {
		t.Fatalf("expected chipRemoved true")
	}
}

func TestMenuSubmenuAndColorSwatches(t *testing.T) {
	subOpen := false
	colorIdx := 0
	swatches := []Swatch{
		{Name: "None", Color: ui.Transparent},
		{Name: "Blue", Color: ui.Hex("#3B82F6")},
		{Name: "Green", Color: ui.Hex("#22C55E")},
	}
	pal := NewPalette(true)

	tester := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(UITheme(pal))
		ui.Box(c).Fill().Background(pal.Background).Children(func() {
			MenuCard(c, pal, "m", 16, 16, 220, 100).Children(func() {
				MenuSubmenuTrigger(c, pal, "sub", nil, nil, "More options", &subOpen)
				MenuDivider(c, pal)
				if picked := ColorSwatches(c, pal, "Color", swatches, colorIdx, nil); picked >= 0 {
					colorIdx = picked
				}
			})
		})
	}, 480, 320)

	if err := tester.Click("More options"); err != nil {
		t.Fatalf("click submenu trigger: %v", err)
	}
	if !subOpen {
		t.Fatalf("expected submenu open")
	}

	if err := tester.Click("Color Green"); err != nil {
		t.Fatalf("click green swatch: %v", err)
	}
	if colorIdx != 2 {
		t.Fatalf("expected colorIdx 2, got %d", colorIdx)
	}
}

func TestClampPosition(t *testing.T) {
	bounds := ui.Rect{W: 800, H: 600}
	x, y := ClampPosition(750, 520, 240, 300, 12, bounds)
	if x != 548 || y != 288 {
		t.Fatalf("expected clamped (548, 288), got (%v, %v)", x, y)
	}
}

func TestEmbeddedInterFontRegistered(t *testing.T) {
	found := false
	for _, f := range ui.FontFamilies() {
		if f.Name == "Inter" && f.Registered {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected embedded Inter font family to be registered")
	}
	th := UITheme(NewPalette(false))
	if th.Font != UIFont {
		t.Fatalf("expected UITheme.Font=%q, got %q", UIFont, th.Font)
	}
}

func TestComposeFontStackAndPaletteFonts(t *testing.T) {
	if got := ComposeFontStack("", UIFont); got != UIFont {
		t.Fatalf("ComposeFontStack empty = %q, want %q", got, UIFont)
	}
	if got := ComposeFontStack("   ", MonoFont); got != MonoFont {
		t.Fatalf("ComposeFontStack whitespace = %q, want %q", got, MonoFont)
	}
	if got := ComposeFontStack("Georgia", UIFont); got != "Georgia, "+UIFont {
		t.Fatalf("ComposeFontStack custom = %q, want %q", got, "Georgia, "+UIFont)
	}
	// Avoid duplicating fallback when the caller passes an already-composed stack.
	if got := ComposeFontStack(UIFont, UIFont); got != UIFont {
		t.Fatalf("ComposeFontStack idempotent = %q, want %q", got, UIFont)
	}

	pal := NewPalette(false)
	pal.UIFont = ComposeFontStack("Georgia", UIFont)
	pal.MonoFont = ComposeFontStack("JetBrains Mono", MonoFont)
	if pal.EffectiveUIFont() != "Georgia, "+UIFont {
		t.Fatalf("EffectiveUIFont = %q", pal.EffectiveUIFont())
	}
	if pal.EffectiveMonoFont() != "JetBrains Mono, "+MonoFont {
		t.Fatalf("EffectiveMonoFont = %q", pal.EffectiveMonoFont())
	}
	if th := UITheme(pal); th.Font != pal.EffectiveUIFont() {
		t.Fatalf("UITheme.Font = %q, want %q", th.Font, pal.EffectiveUIFont())
	}

	// Zero-value Palette safely falls back to package defaults.
	var zero Palette
	if zero.EffectiveUIFont() != UIFont || zero.EffectiveMonoFont() != MonoFont {
		t.Fatalf("zero Palette fallbacks broken: ui=%q mono=%q", zero.EffectiveUIFont(), zero.EffectiveMonoFont())
	}
}

func TestSwitchAndNavItem(t *testing.T) {
	enabled := false
	activeNav := "general"
	pal := NewPalette(false)

	tester := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(UITheme(pal))
		ui.Column(c).Fill().Padding(16).Gap(10).Children(func() {
			if NavItem(c, pal, "nav-gen", nil, "General", activeNav == "general") {
				activeNav = "general"
			}
			if NavItem(c, pal, "nav-app", nil, "Appearance", activeNav == "appearance") {
				activeNav = "appearance"
			}
			SettingRow(c, pal, "Enable alerts", "Notify when an agent pauses.", func() {
				Switch(c, pal, "sw-alerts", &enabled, "Toggle alerts")
			})
		})
	}, 520, 320)

	if err := tester.Click("Appearance"); err != nil {
		t.Fatalf("click nav Appearance: %v", err)
	}
	if activeNav != "appearance" {
		t.Fatalf("expected activeNav appearance, got %q", activeNav)
	}

	if err := tester.Click("Toggle alerts"); err != nil {
		t.Fatalf("click switch: %v", err)
	}
	if !enabled {
		t.Fatalf("expected switch toggled true")
	}
	// Advance frames across spring animation to verify smooth settling without panics.
	tester.Advance(60 * time.Millisecond)
	tester.Advance(250 * time.Millisecond)
}

func TestSearchInputClearButton(t *testing.T) {
	query := "rate-limit"
	pal := NewPalette(false)

	tester := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(UITheme(pal))
		ui.Column(c).Fill().Padding(16).Children(func() {
			SearchInput(c, pal, &query, "Search...", nil)
		})
	}, 420, 140)

	if err := tester.Click("Clear search"); err != nil {
		t.Fatalf("click Clear search: %v", err)
	}
	if query != "" {
		t.Fatalf("expected query cleared, got %q", query)
	}
	if err := tester.Click("Clear search"); err == nil {
		t.Fatalf("expected Clear search button hidden when query is empty")
	}
}

func TestSegmentedAndNavItemSlidingThumbNeverOccludesText(t *testing.T) {
	selected := 0
	activeNav := "General"
	pal := NewPalette(false)

	tester := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(UITheme(pal))
		ui.Column(c).Fill().Background(pal.Stage).Padding(16).Gap(16).Children(func() {
			Segmented(c, pal, &selected, true, "All", "Waiting", "Running")
			ui.Column(c).Width(200).Gap(4).Children(func() {
				for _, name := range []string{"General", "Appearance", "Agents"} {
					if NavItem(c, pal, "nav-"+name, nil, name, activeNav == name) {
						activeNav = name
					}
				}
			})
		})
	}, 360, 260)

	// Helper: assert dark text pixels exist inside the button's rendered bounds
	// (an occluded blank white pill would have zero dark pixels inside its interior).
	assertHasVisibleDarkText := func(label, phase string) {
		t.Helper()
		r, ok := tester.Find(label)
		if !ok {
			t.Fatalf("%s: could not find %q", phase, label)
		}
		img := tester.Image()
		darkPixels := 0
		x0 := max(img.Bounds().Min.X, int(r.X)+3)
		x1 := min(img.Bounds().Max.X, int(r.X+r.W)-3)
		y0 := max(img.Bounds().Min.Y, int(r.Y)+3)
		y1 := min(img.Bounds().Max.Y, int(r.Y+r.H)-3)
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				px := img.RGBAAt(x, y)
				if px.R < 150 && px.G < 150 && px.B < 150 {
					darkPixels++
				}
			}
		}
		if darkPixels < 8 {
			t.Fatalf("%s: label %q appears occluded (only %d dark text pixels inside %+v)", phase, label, darkPixels, r)
		}
	}

	assertHasVisibleDarkText("All", "initial")
	assertHasVisibleDarkText("General", "initial")

	if err := tester.Click("Waiting"); err != nil {
		t.Fatalf("click Waiting: %v", err)
	}
	tester.Advance(60 * time.Millisecond)
	assertHasVisibleDarkText("All", "seg-mid-flight")
	assertHasVisibleDarkText("Waiting", "seg-mid-flight")

	tester.Advance(300 * time.Millisecond)
	assertHasVisibleDarkText("Waiting", "seg-settled-waiting")

	if err := tester.Click("All"); err != nil {
		t.Fatalf("click All: %v", err)
	}
	tester.Advance(300 * time.Millisecond)
	assertHasVisibleDarkText("All", "seg-settled-back-all")

	if err := tester.Click("Agents"); err != nil {
		t.Fatalf("click Agents: %v", err)
	}
	tester.Advance(60 * time.Millisecond)
	assertHasVisibleDarkText("General", "nav-mid-flight")
	assertHasVisibleDarkText("Appearance", "nav-mid-flight")
	assertHasVisibleDarkText("Agents", "nav-mid-flight")

	tester.Advance(300 * time.Millisecond)
	assertHasVisibleDarkText("Agents", "nav-settled-agents")
}

func TestTextShimmerSweepsHighlightAcrossFrames(t *testing.T) {
	pal := NewPalette(true)
	tester := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(UITheme(pal))
		ui.Box(c).Fill().Background(pal.Background).Padding(16).Children(func() {
			TextShimmer(c, pal, "run_command go test ./internal/...", true, 12, 400)
		})
	}, 420, 64)

	tester.Advance(250 * time.Millisecond)
	imgA := tester.Image()
	tester.Advance(700 * time.Millisecond)
	imgB := tester.Image()

	diffPixels := 0
	b := imgA.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if imgA.At(x, y) != imgB.At(x, y) {
				diffPixels++
			}
		}
	}
	if diffPixels < 20 {
		t.Fatalf("expected TextShimmer gradient sweep to animate glyph brightness across frames, got only %d changed pixels", diffPixels)
	}
}
