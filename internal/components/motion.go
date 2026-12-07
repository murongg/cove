package components

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

// Restrained desktop motion timings calibrated for 60-120Hz native macOS UI:
// crisp, immediate response with zero sluggishness or exaggerated bounce.
var (
	// AnimFast drives color, border, opacity, and subtle press feedback.
	AnimFast = ui.Animation{
		Duration: 130 * time.Millisecond,
		Ease:     ui.EaseOut,
	}

	// AnimFade drives non-positional opacity fades (still animates under ReduceMotion).
	AnimFade = ui.Animation{
		Duration:  140 * time.Millisecond,
		Ease:      ui.EaseOut,
		NonMotion: true,
	}

	// AnimSpring drives tactile micro-interactions (chevron rotation, switch thumb, press scale).
	AnimSpring = ui.Animation{
		Spring: ui.SpringOptions{
			Duration: 220 * time.Millisecond,
			Bounce:   0.08,
		},
	}

	// AnimPanel drives smooth enter/exit transitions for overlays and drawers.
	AnimPanel = ui.Animation{
		Spring: ui.SpringOptions{
			Duration: 200 * time.Millisecond,
			Bounce:   0.05,
		},
	}

	// HoverTransition smoothly interpolates background, border, and elevation shadows
	// across hover/active states without shifting layout geometry.
	HoverTransition = ui.ElementTransition{
		Duration: 130 * time.Millisecond,
		Ease:     ui.EaseOut,
		Colors:   true,
		Shadows:  true,
	}

	// ModalBackdropTransition fades modal backdrops in and out gently.
	ModalBackdropTransition = ui.ElementTransition{
		Duration:     150 * time.Millisecond,
		ExitDuration: 110 * time.Millisecond,
		Ease:         ui.EaseOut,
		Enter:        &ui.Motion{Opacity: 0},
		Exit:         &ui.Motion{Opacity: 0},
	}

	// ModalPanelTransition springs centered dialogs into focus with subtle lift and scale.
	ModalPanelTransition = ui.ElementTransition{
		Animation:    &AnimPanel,
		ExitDuration: 110 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Enter:        &ui.Motion{Y: 8, Scale: 0.97, Opacity: 0},
		Exit:         &ui.Motion{Y: 6, Scale: 0.98, Opacity: 0},
	}

	// PopoverDownTransition animates menus and dropdowns opening downward from a trigger.
	PopoverDownTransition = ui.ElementTransition{
		Animation:    &AnimPanel,
		ExitDuration: 100 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Enter:        &ui.Motion{Y: -6, Scale: 0.97, Opacity: 0},
		Exit:         &ui.Motion{Y: -4, Scale: 0.98, Opacity: 0},
	}

	// PopoverUpTransition animates composer popovers opening upward above a trigger.
	PopoverUpTransition = ui.ElementTransition{
		Animation:    &AnimPanel,
		ExitDuration: 100 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Enter:        &ui.Motion{Y: 6, Scale: 0.97, Opacity: 0},
		Exit:         &ui.Motion{Y: 4, Scale: 0.98, Opacity: 0},
	}

	// ToastTransition drops floating toast banners smoothly from the top edge.
	ToastTransition = ui.ElementTransition{
		Animation:    &AnimPanel,
		ExitDuration: 130 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Enter:        &ui.Motion{Y: -10, Scale: 0.96, Opacity: 0},
		Exit:         &ui.Motion{Y: -8, Scale: 0.96, Opacity: 0},
	}

	// FloatingPillTransition lifts floating overlays like the "Scroll to bottom" pill.
	FloatingPillTransition = ui.ElementTransition{
		Animation:    &AnimPanel,
		ExitDuration: 120 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Enter:        &ui.Motion{Y: 8, Scale: 0.94, Opacity: 0},
		Exit:         &ui.Motion{Y: 6, Scale: 0.95, Opacity: 0},
	}

	// DisclosureTransition smoothly reveals collapsible content without zero-height
	// clipping on frame 0 so immediate clicks in keyboard workflows and headless tests
	// remain responsive while still gliding gently in live frames.
	DisclosureTransition = ui.ElementTransition{
		Duration:     160 * time.Millisecond,
		ExitDuration: 110 * time.Millisecond,
		Ease:         ui.EaseOut,
		Enter:        &ui.Motion{Y: -4, Opacity: 0},
		Exit:         &ui.Motion{Y: -3, Opacity: 0},
	}

	// TrayTransition slides bottom drawers (like the Ghostty terminal tray) cleanly up/down.
	TrayTransition = ui.ElementTransition{
		Animation:    &AnimPanel,
		ExitDuration: 130 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Enter:        &ui.Motion{Y: 16, Opacity: 0},
		Exit:         &ui.Motion{Y: 16, Opacity: 0},
	}

	// ChipTransition animates removable chips (e.g. @file tags) entering and leaving.
	ChipTransition = ui.ElementTransition{
		Duration:     140 * time.Millisecond,
		ExitDuration: 100 * time.Millisecond,
		Ease:         ui.EaseOut,
		Colors:       true,
		Enter:        &ui.Motion{Scale: 0.92, Opacity: 0},
		Exit:         &ui.Motion{Scale: 0.92, Opacity: 0},
	}

	// SidePanelLeftTransition glides the left sidebar in and out smoothly on Cmd+B.
	SidePanelLeftTransition = ui.ElementTransition{
		Animation:    &AnimPanel,
		ExitDuration: 140 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Enter:        &ui.Motion{X: -20, Opacity: 0},
		Exit:         &ui.Motion{X: -20, Opacity: 0},
	}

	// SidePanelRightTransition glides the right Diff drawer in and out smoothly on Cmd+D.
	SidePanelRightTransition = ui.ElementTransition{
		Animation:    &AnimPanel,
		ExitDuration: 140 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Enter:        &ui.Motion{X: 24, Opacity: 0},
		Exit:         &ui.Motion{X: 24, Opacity: 0},
	}

	// StatusMorphTransition smoothly morphs pill semantic colors and shadows
	// across Ready, Running, and Waiting states without mid-transition text clipping.
	StatusMorphTransition = ui.ElementTransition{
		Animation: &AnimSpring,
		Colors:    true,
		Shadows:   true,
	}
)

// LivePulseOpacity returns a gentle breathing opacity (0.48..1.0) for active
// streaming/running labels and schedules the next animation frame while active.
func LivePulseOpacity(c *ui.Context) float32 {
	c.AnimationFrame()
	sec := float64(c.Now().UnixNano()) / 1e9
	wave := 0.5 * (1 + math.Cos(sec*math.Pi*1.35))
	return float32(0.48 + 0.52*wave)
}

// TextShimmer renders single-line text with an Arc UI metallic light-sweep
// shimmer traveling continuously left-to-right across the glyphs. A muted base
// text layer preserves full legibility while an overlaid highlight copy is
// revealed through a GPU LinearGradient alpha mask driven by c.AnimationFrame().
func TextShimmer(c *ui.Context, pal Palette, text string, mono bool, fontSize float32, fontWeight int) ui.Element {
	c.AnimationFrame()
	const periodSec = 1.9
	const halfBand float32 = 0.24
	sec := float64(c.Now().UnixNano()) / 1e9
	phase := float32(math.Mod(sec, periodSec) / periodSec)
	center := -halfBand + phase*(1+2*halfBand)

	stops := make([]ui.GradientStop, 11)
	for i := range stops {
		pos := float32(i) / float32(len(stops)-1)
		var alpha float32
		dist := float32(math.Abs(float64(pos - center)))
		if dist < halfBand {
			alpha = float32(0.5 * (1 + math.Cos(math.Pi*float64(dist/halfBand))))
		}
		stops[i] = ui.GradientStop{
			Color: ui.RGBA(255, 255, 255, alpha),
			At:    pos,
		}
	}

	baseCol := pal.TextMuted
	hiCol := pal.Text
	if pal.Dark {
		hiCol = ui.Hex("#FFFFFF")
	}

	styleText := func(el ui.Element, col ui.Color) ui.Element {
		el.FontSize(fontSize).TextColor(col).SingleLine()
		if mono {
			el.Font(pal.EffectiveMonoFont())
		}
		if fontWeight > 0 {
			el.FontWeight(fontWeight)
		}
		return el
	}

	wrap := ui.Box(c).MinWidth(0)
	wrap.Children(func() {
		styleText(ui.Text(c, text), baseCol)

		// PassThrough prevents the shimmer overlay from intercepting clicks on
		// parent disclosure buttons (e.g. "工作中…" or tool rows).
		shine := ui.Box(c).
			Absolute().
			Left(0).
			Top(0).
			Right(0).
			Bottom(0).
			PassThrough().
			MaskLinearGradient(ui.LinearGradient{
				Angle: 105,
				Stops: stops,
			})
		shine.Children(func() {
			styleText(ui.Text(c, text), hiCol)
		})
	})
	return wrap
}

// ApplyPressScale gives a button or interactive card subtle spring compression
// while held down, returning cleanly to 1.0 on release.
func ApplyPressScale(el ui.Element, pressedScale float32) {
	target := float32(1)
	if el.Pressed() {
		target = pressedScale
	}
	s := el.AnimateTo("press-scale", target, AnimFast)
	if s != 1 {
		el.Scale(s, s)
	}
}

// ApplyHoverFade smoothly interpolates an element's opacity toward target
// (e.g. hover-revealed row actions, tab close buttons, message action bars).
func ApplyHoverFade(el ui.Element, target float32) {
	op := el.AnimateTo("hover-fade", target, AnimFade)
	if op < 0.999 {
		el.Opacity(op)
	}
}

// AnimatedChevron renders a right-pointing chevron SVG that smoothly rotates
// 0° (collapsed) <-> 90° (expanded) with a crisp spring instead of snapping.
func AnimatedChevron(c *ui.Context, chevronRight *ui.SVG, expanded bool, size float32, color ui.Color) ui.Element {
	deg := float32(0)
	if expanded {
		deg = 90
	}
	ic := ui.Icon(c, chevronRight).FontSize(size).TextColor(color)
	angle := ic.AnimateTo("chev-rot", deg, AnimSpring)
	if angle != 0 {
		ic.Rotate(angle)
	}
	return ic
}
