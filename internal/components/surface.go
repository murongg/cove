package components

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Card creates a rounded surface container separated by a crisp 1px hairline
// border (border-first, zero resting shadow per Arc UI). Callers may chain
// layout modifiers before .Children(...).
func Card(pal Palette) ui.Element {
	return ui.Column().Style(
		s.Width(s.Fill),
		s.Radius(RadiusPanel),
		s.Background(pal.Surface),
		s.BorderWidth(1),
		s.BorderColor(pal.Border),
	)
}

// Inset creates a muted nested container used for parameter tables, tool
// details, and resolved summaries with a concentric inner radius.
func Inset(pal Palette) ui.Element {
	return ui.Column().Style(
		s.Width(s.Fill),
		s.Radius(10),
		s.Background(pal.SurfaceMuted),
		s.BorderWidth(1),
		s.BorderColor(pal.BorderSubtle),
	)
}

// ComposerSurface creates the floating rounded composer container pinned at
// the bottom of a chat workspace, subtly elevating its border when focused.
func ComposerSurface(pal Palette) ui.Element {
	return ui.Column().Style(
		s.Width(s.Fill),
		s.Padding(12, 14, 10, 14),
		s.Gap(10),
		s.Radius(RadiusSurface),
		s.Background(pal.Surface),
		s.BorderWidth(1),
		s.BorderColor(pal.Border),
		s.Shadow(s.BoxShadow{Y: 6, Blur: 20, Color: pal.ShadowSoft}),
		s.FocusWithin(
			s.BorderColor(pal.BorderStrong),
			s.Shadow(s.BoxShadow{Y: 8, Blur: 26, Color: pal.ShadowSoft}),
		),
		HoverTransition,
	)
}

// ComposerInputStyle styles a borderless multi-line TextAreaBase inside a
// ComposerSurface. MyGo clips TextAreaBase strictly to its own rect and Inter's
// default line gap is 0, so explicit line-height and small vertical padding keep
// last-line descenders (g, y, p, q, j) and CJK glyph bottoms from being clipped
// across zoom levels, DPI scales, and custom UI fonts.
func ComposerInputStyle(pal Palette) s.Attr {
	return s.Of(
		s.Width(s.Fill),
		s.FontSize(13),
		s.LineHeight(1.45),
		s.Padding(1, 0, 3, 0),
		s.TextColor(pal.Text),
		s.PlaceholderColor(pal.TextMuted),
	)
}

// TooltipStyle clips overflowing tooltip content inside MyGo's inverse tooltip
// container. MyGo clamps tall tooltips to the available viewport room without
// setting Overflow(Clip), which would otherwise let text bleed past the box.
func TooltipStyle() s.Attr {
	return s.Of(s.Overflow(s.Clip))
}

// TooltipSurface supplies the chrome that MyGo leaves to custom tooltip builders.
func TooltipSurface(pal Palette) s.Attr {
	return s.Of(
		s.Radius(8),
		s.Background(pal.SurfaceMuted),
		s.BorderWidth(1),
		s.BorderColor(pal.Border),
		s.Overflow(s.Clip),
	)
}

// Divider renders a subtle 1px horizontal hairline separator.
func Divider(pal Palette) ui.Element {
	return ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.BorderSubtle))
}

// PaintAlphaBackdrop paints a calm monochrome checkerboard inside r clipped to
// radius so transparent images with light or dark foreground glyphs remain
// legible on both light and dark themes.
func PaintAlphaBackdrop(p *ui.Painter, pal Palette, r ui.Rect, radius float32) {
	if p == nil || r.W <= 0 || r.H <= 0 {
		return
	}
	const tile float32 = 8
	p.Clip(r, radius, func() {
		p.Fill(r, pal.AlphaCheckLight, 0)
		for row, y := 0, r.Y; y < r.Y+r.H; row, y = row+1, y+tile {
			h := min(tile, r.Y+r.H-y)
			for col, x := 0, r.X; x < r.X+r.W; col, x = col+1, x+tile {
				if (row+col)&1 == 0 {
					continue
				}
				w := min(tile, r.X+r.W-x)
				p.Fill(ui.Rect{X: x, Y: y, W: w, H: h}, pal.AlphaCheckDark, 0)
			}
		}
	})
}

// LabelledDivider renders a quiet metadata pill with an optional leading icon,
// a horizontal hairline rule, and an optional trailing caption (e.g. a timestamp).
// Long labels elide cleanly without crowding the trailing caption.
func LabelledDivider(pal Palette, key string, icon *ui.SVG, label, trailing string) ui.Element {
	row := ui.Row().Style(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Gap(10),
	)
	if key != "" {
		row.Key(key)
	}
	row.Children(func() {
		ui.Row().Style(
			s.Padding(3, 9),
			s.Gap(5),
			s.Radius(RadiusPill),
			s.Background(pal.SurfaceMuted),
			s.BorderWidth(1),
			s.BorderColor(pal.BorderSubtle),
			s.Align(s.Center),
			s.Shrink(1),
			s.MinWidth(0),
		).Children(func() {
			if icon != nil {
				ui.Icon(icon).Style(s.FontSize(11), s.TextColor(pal.TextMuted), s.NoShrink(true))
			}
			ui.Text(label).Style(
				s.FontSize(11),
				s.FontWeight(WeightMedium),
				s.TextColor(pal.TextSecondary),
				s.SingleLine(true),
				s.MinWidth(0),
				s.Shrink(1),
			)
		})
		ui.Box().Style(s.Grow(1), s.MinWidth(16), s.Height(1), s.Background(pal.BorderSubtle))
		if trailing != "" {
			ui.Text(trailing).Style(
				s.Font(pal.EffectiveMonoFont()),
				s.FontSize(11),
				s.FontFeatures(TabularNums),
				s.TextColor(pal.TextMuted),
				s.SingleLine(true),
				s.NoShrink(true),
			)
		}
	})
	return row
}

// EmptyState renders a calm monochrome centered empty state with an elevated
// icon tile, medium heading, optional secondary copy, and an optional CTA slot.
func EmptyState(pal Palette, key string, icon *ui.SVG, title, subtitle string, actions func()) ui.Element {
	col := ui.Column().Style(
		s.Width(s.Fill),
		s.Grow(1),
		s.MinHeight(0),
		s.Justify(s.Center),
		s.Align(s.Center),
		s.Padding(32, 24, 64, 24),
		s.Gap(12),
	)
	if key != "" {
		col.Key(key)
	}
	col.Children(func() {
		if icon != nil {
			ui.Box().Style(
				s.Width(52),
				s.Height(52),
				s.Radius(14),
				s.Background(pal.Surface),
				s.BorderWidth(1),
				s.BorderColor(pal.Border),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.NoShrink(true),
			).Children(func() {
				ui.Icon(icon).Style(s.FontSize(22), s.TextColor(pal.TextSecondary))
			})
		}
		ui.Column().Style(s.Align(s.Center), s.Gap(6), s.MaxWidth(380)).Children(func() {
			ui.Text(title).Style(
				s.FontSize(16),
				s.FontWeight(WeightMedium),
				s.LetterSpacing(TrackingHeading),
				s.TextColor(pal.Text),
				s.TextAlign(s.Center),
			)
			if subtitle != "" {
				ui.Text(subtitle).Style(
					s.FontSize(13),
					s.TextColor(pal.TextSecondary),
					s.TextAlign(s.Center),
				)
			}
		})
		if actions != nil {
			ui.Row().Style(s.Padding(6, 0, 0, 0), s.Gap(8), s.Align(s.Center)).Children(actions)
		}
	})
	return col
}
