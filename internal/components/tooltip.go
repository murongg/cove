package components

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const defaultTooltipDelay = 600 * time.Millisecond

// TooltipGroup coordinates single-active visibility and toolbar warm-up timing
// across a set of placed tooltips (such as buttons in a vertical navigation
// rail). Unlike MyGo's Element.Tooltip, which always opens above its anchor,
// Attach uses ui.AttachTo with an explicit ui.Placement so controls near
// native window titlebar buttons can open tooltips to the side.
type TooltipGroup struct {
	nextID     int
	activeID   int
	lastHidden time.Time
	hideActive func()
}

// Attach wires a placed tooltip onto anchor using MyGo's inverse tooltip
// styling, theme delay, warm-transition window across siblings in g, keyboard
// focus support, and Escape/press dismissal. Pass an optional suppressed signal
// (for example, an anchored popover's open signal) to keep the tooltip hidden
// whenever that overlay is open.
func (g *TooltipGroup) Attach(anchor ui.Element, text string, place ui.Placement, suppressed ...*ui.Signal[bool]) {
	if text == "" {
		return
	}
	c := ui.Current()
	var suppress *ui.Signal[bool]
	if len(suppressed) > 0 {
		suppress = suppressed[0]
	}

	var myID int
	if g != nil {
		g.nextID++
		myID = g.nextID
	}

	visible := ui.NewSignal(false)
	var hovered, focused, dismissed bool
	var cancel func()

	isSuppressed := func() bool {
		return suppress != nil && suppress.Peek()
	}

	stopTimer := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}

	hide := func(recordHidden bool) {
		stopTimer()
		if visible.Peek() {
			visible.Set(false)
			if g != nil && recordHidden {
				g.lastHidden = c.Now()
			}
		}
		if g != nil && g.activeID == myID {
			g.activeID = 0
			g.hideActive = nil
		}
	}

	showNow := func() {
		stopTimer()
		if isSuppressed() {
			return
		}
		if g != nil && g.hideActive != nil && g.activeID != myID {
			g.hideActive()
		}
		visible.Set(true)
		if g != nil {
			g.activeID = myID
			g.hideActive = func() { hide(true) }
		}
	}

	delays := func() (time.Duration, time.Duration) {
		d := c.Theme().TooltipDelay
		switch {
		case d < 0:
			return 0, 0
		case d == 0:
			d = defaultTooltipDelay
		}
		return d, d * 2 / 3
	}

	anchor.Description(text).
		OnHover(func(in bool) {
			hovered = in
			if !in {
				dismissed = false
				if !focused {
					hide(true)
				}
				return
			}
			if dismissed || isSuppressed() || visible.Peek() {
				return
			}
			d, warmFor := delays()
			warm := g != nil && (g.activeID != 0 || (!g.lastHidden.IsZero() && c.Now().Sub(g.lastHidden) <= warmFor))
			if warm || d == 0 {
				showNow()
				return
			}
			stopTimer()
			cancel = c.After(d, func() {
				cancel = nil
				if hovered && !dismissed && !isSuppressed() {
					showNow()
				}
			})
		}).
		OnFocus(func(in bool) {
			focused = in
			if in {
				if anchor.FocusVisible() && !dismissed && !isSuppressed() {
					showNow()
				}
				return
			}
			dismissed = false
			if !hovered {
				hide(true)
			}
		}).
		OnPress(func(down bool) {
			if down {
				dismissed = true
				hide(false)
			}
		}).
		OnKey(func(k ui.KeyEvent) bool {
			if (k.Key == ui.KeyEnter || k.Key == ui.KeySpace) && visible.Peek() {
				dismissed = true
				hide(false)
			}
			return false
		})

	ui.OnCleanup(func() {
		stopTimer()
		if g != nil && g.activeID == myID {
			g.activeID = 0
			g.hideActive = nil
		}
	})

	showCond := visible.Get
	if suppress != nil {
		showCond = func() bool { return visible.Get() && !suppress.Get() }
	}
	ui.Show(showCond, func() {
		ui.AttachTo(anchor, place, func(panel ui.Element) {
			fontSize := c.Theme().FontSize - 1
			if fontSize <= 0 {
				fontSize = 12
			}
			// Hide immediately if the pointer moves onto the tooltip itself (for
			// example while opened via keyboard focus), since AttachTo layers do
			// not expose MyGo's internal layerNoInput flag.
			panel.Role(ui.RoleTooltip).
				OverlayShortcut(0, ui.KeyEscape, func() {
					dismissed = true
					hide(false)
				}).
				OnHover(func(in bool) {
					if in {
						hide(false)
					}
				}).
				Style(
					s.MaxWidth(320),
					s.Padding(4, 8),
					s.Radius(5),
					s.Background(s.Palette.Inverse),
					s.TextColor(s.Palette.InverseText),
					s.FontSize(fontSize),
					s.Shadow(s.BoxShadow{Y: 2, Blur: 8, Color: s.RGBA(0, 0, 0, 0.2)}),
					TooltipStyle(),
				)
			ui.Text(text)
		})
	})
}
