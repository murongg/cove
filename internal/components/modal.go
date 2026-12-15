package components

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Modal renders an Arc-styled centered modal dialog with a dimmed backdrop,
// hairline border, and soft floating shadow. Pressing Escape closes open via
// DialogBase's overlay shortcut stack so nested dropdown overlays dismiss first.
func Modal(pal Palette, open *ui.Signal[bool], width float32, title string, body func()) {
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(
			s.Background(s.RGBA(0, 0, 0, 0.28)),
			s.Align(s.Center),
			s.Justify(s.Center),
			ModalBackdropTransition,
		)
		panel.Style(
			s.Width(width),
			s.MaxWidth(s.Percent(92)),
			s.MaxHeight(s.Percent(88)),
			s.Overflow(s.Clip),
			s.Padding(20),
			s.Radius(RadiusSurface),
			s.Background(pal.Surface),
			s.BorderWidth(1),
			s.BorderColor(pal.Border),
			s.Shadow(s.BoxShadow{Y: 16, Blur: 40, Color: pal.ShadowSoft}),
			ModalPanelTransition,
		).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.MinHeight(0), s.Gap(12)).Children(func() {
				if title != "" {
					ui.Text(title).Style(
						s.FontSize(15),
						s.FontWeight(WeightMedium),
						s.LetterSpacing(TrackingHeading),
						s.TextColor(pal.Text),
					)
				}
				if body != nil {
					body()
				}
			})
		})
	})
}

// ModalFields keeps the title and actions visible when the form outgrows the panel.
func ModalFields(body func()) {
	// Reserve panel padding, two gaps and the header and footer rows.
	size := ui.Current().Size()
	height := func() float32 { return size.Get().Height*0.88 - 144 }
	ui.ScrollView().Style(s.Width(s.Fill), s.MinHeight(0), s.MaxHeight(height)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(body)
	})
}
