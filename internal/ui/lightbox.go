package coveui

import (
	"time"

	"cove/internal/components"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type lightboxViewport struct {
	scroll                         *ui.ScrollState
	view, image                    ui.Element
	width, height, maxW, maxH, fit float32
}

func (v *lightboxViewport) scale(z float32) float32 {
	if z > 0 {
		return z
	}
	return v.fit
}

// The viewport grows around its center until each axis reaches its own limit.
// Use the last painted image for the anchor, even when several inputs arrive before layout.
func (v *lightboxViewport) zoom(a *App, next float32, at ui.Point) {
	if next == 0 {
		v.scroll.ScrollTo(0, 0)
	} else {
		next = min(lightboxMaxZoom, max(min(lightboxMinZoom, v.fit), next))
		if next == a.LightboxZoom {
			return
		}
		img, center := v.image.LayoutBounds(), v.view.LayoutBounds().Center()
		if img.W > 0 && img.H > 0 {
			w, h := v.width*next, v.height*next
			x := (at.X-img.X)*w/img.W - (at.X - center.X) - min(w, v.maxW)/2
			y := (at.Y-img.Y)*h/img.H - (at.Y - center.Y) - min(h, v.maxH)/2
			v.scroll.ScrollTo(x, y)
		}
	}
	a.setLightboxZoom(next)
}

func (v *lightboxViewport) toggle(a *App, at ui.Point) {
	switch {
	case a.LightboxZoom > 0:
		v.zoom(a, 0, at)
	case v.fit < 1:
		v.zoom(a, 1, at)
	default:
		v.zoom(a, 2, at)
	}
}

func (v *lightboxViewport) pointer(a *App, dismiss func()) func(ui.PointerEvent) {
	var start, offset ui.Point
	var moved, double bool
	var cancel func()
	cancelClick := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	ui.OnCleanup(cancelClick)
	v.view.OnPressOutside(cancelClick)
	return func(ev ui.PointerEvent) {
		if ev.Button != 0 {
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			cancelClick()
			start = ev.Window
			offset = ui.Point{X: v.scroll.X(), Y: v.scroll.Y()}
			moved, double = false, ev.Clicks == 2
		case ui.PointerMove:
			dx, dy := start.X-ev.Window.X, start.Y-ev.Window.Y
			if !moved && dx*dx+dy*dy < 9 {
				return
			}
			moved = true
			v.scroll.ScrollTo(offset.X+dx, offset.Y+dy)
		case ui.PointerRelease:
			if moved {
				return
			}
			if double {
				v.toggle(a, ev.Window)
			} else if a.LightboxZoom == 0 {
				// Keep click-to-dismiss at fit, leaving time for a second press.
				cancel = a.uiCtx.After(400*time.Millisecond, dismiss)
			}
		}
	}
}

func (v *lightboxViewport) render(a *App, pal components.Palette, src ui.ImageSource, title string, alpha bool, dismiss func()) {
	z := a.sig.lightboxZoom.Get()
	scale := v.scale(z)
	w, h := max(1, v.width*scale), max(1, v.height*scale)
	body := ui.Box().Key("img-lightbox-body").Style(
		style.Padding(14), style.Background(pal.SurfaceMuted), style.Align(style.Center), style.Justify(style.Center),
	).OnClick(dismiss)
	body.Children(func() {
		// Center the scroll view, not its overflowing child, so both ends stay reachable.
		v.view = ui.ScrollView().Key("img-lightbox-scroll").TrackScroll(v.scroll).Style(
			style.Overflow(style.ScrollBoth), style.Width(min(w, v.maxW)+2), style.Height(min(h, v.maxH)+2),
		)
		if w > v.maxW || h > v.maxH {
			v.view.Style(style.Cursor(style.CursorGrab), style.Pressed(style.Cursor(style.CursorGrabbing)))
		} else {
			v.view.Style(style.Cursor(style.CursorPointer))
		}
		v.view.OnPointer(v.pointer(a, dismiss)).Children(func() {
			frame := ui.Box().Key("img-lightbox-frame").Style(style.Radius(8), style.BorderWidth(1), style.BorderColor(pal.BorderSubtle), style.Overflow(style.Clip), style.NoShrink(true))
			if alpha {
				frame.Draw(func(p *ui.Painter, r ui.Rect) { components.PaintAlphaBackdrop(p, pal, r, 8) })
			}
			frame.Children(func() {
				v.image = ui.Image(func() ui.ImageSource { return src }).Key("img-lightbox-img").Label(title).Style(style.Width(w), style.Height(h))
			})
		})
		if z > 0 {
			visible := ui.NewSignal(true)
			ui.OnCleanup(a.uiCtx.After(700*time.Millisecond, func() { visible.Set(false) }))
			ui.Show(visible, func() {
				ui.Textf("%.0f%%", scale*100).Key("img-lightbox-scale").PassThrough(true).Style(
					style.Position(style.Absolute), style.Left(style.Percent(50)), style.TranslatePercent(-50, 0), style.Bottom(24),
					style.Padding(4, 10), style.Radius(components.RadiusPill), style.Background(pal.PrimaryBg), style.TextColor(pal.PrimaryText),
					style.Font(pal.EffectiveMonoFont()), style.FontSize(11), style.Opacity(0.9), style.Exit(style.Opacity(0)),
					ui.Animate(&ui.Transition{Animation: components.AnimFade, Opacity: true}),
				)
			})
		}
		if len(a.LightboxImages) > 1 {
			a.lightboxEdges(body, pal)
		}
	})
}

func (a *App) lightboxEdges(body ui.Element, pal components.Palette) {
	edge := ui.NewSignal(0)
	body.OnPointerMove(func(x, y float32) {
		switch {
		case x < 56 && a.LightboxIndex > 0:
			edge.Set(-1)
		case x > body.LayoutBounds().W-56 && a.LightboxIndex+1 < len(a.LightboxImages):
			edge.Set(1)
		default:
			edge.Set(0)
		}
	}).OnHover(func(in bool) {
		if !in {
			edge.Set(0)
		}
	})
	ui.Dynamic(func() {
		dir := edge.Get()
		if dir == 0 {
			return
		}
		side, icon, label := style.Right(16), icons.chevronR, a.t("chat.nextImage")
		if dir < 0 {
			side, icon, label = style.Left(16), icons.chevronL, a.t("chat.previousImage")
		}
		components.IconButton(pal, label, icon, false).Key("img-lightbox-edge").Style(
			style.Position(style.Absolute), side, style.Top(style.Percent(50)), style.TranslatePercent(0, -50),
			style.Background(pal.Surface), style.Radius(components.RadiusPill), style.BorderWidth(1), style.BorderColor(pal.Border),
		).OnClick(func() { a.stepLightboxImage(dir); a.markOverlays() })
	})
}
