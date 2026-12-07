package components

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Card creates a rounded elevated surface container with a 1px hairline border
// and resting shadow. Callers may chain layout modifiers before .Children(...).
func Card(pal Palette) ui.Element {
	return ui.Column().Style(
		s.Width(s.Fill),
		s.Radius(RadiusPanel),
		s.Background(pal.Surface),
		s.BorderWidth(1),
		s.BorderColor(pal.Border),
		s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: pal.ShadowSoft}),
	)
}

// Inset creates a muted nested container used for parameter tables, tool
// details, and resolved summaries.
func Inset(pal Palette) ui.Element {
	return ui.Column().Style(
		s.Width(s.Fill),
		s.Radius(12),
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

// Divider renders a subtle 1px horizontal hairline separator.
func Divider(pal Palette) ui.Element {
	return ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.BorderSubtle))
}
