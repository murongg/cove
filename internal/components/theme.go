// Package components provides reusable, domain-agnostic Arc UI (uiarc.dev) Pro
// foundation tokens and low-level interactive components built on MyGo's
// native ui package.
package components

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

// Palette holds Arc UI Pro OKLCH tokens for light and dark appearances:
// calm monochrome neutrality, crisp hairlines, and surgical semantic tones.
type Palette struct {
	Dark bool

	Stage         ui.Color // subtle canvas behind cards and sidebars
	Background    ui.Color // primary content background
	Surface       ui.Color // elevated card / composer / menu surface
	SurfaceMuted  ui.Color // inset blocks, segmented tracks, user bubbles
	SurfaceHover  ui.Color
	SurfaceActive ui.Color

	Border       ui.Color
	BorderSubtle ui.Color
	BorderStrong ui.Color

	Text          ui.Color
	TextSecondary ui.Color
	TextMuted     ui.Color

	PrimaryBg   ui.Color // solid monochrome CTA fill
	PrimaryText ui.Color

	Success   ui.Color
	SuccessBg ui.Color
	Warning   ui.Color
	WarningBg ui.Color
	Danger    ui.Color
	DangerBg  ui.Color

	ClaudeBrand ui.Color
	GeminiBrand ui.Color
	ShadowSoft  ui.Color
	ShadowThumb ui.Color

	UIFont   string // effective UI font stack; empty falls back to UIFont
	MonoFont string // effective monospace font stack; empty falls back to MonoFont
}

// EffectiveUIFont returns the palette's UI font stack or the package default.
func (p Palette) EffectiveUIFont() string {
	if s := strings.TrimSpace(p.UIFont); s != "" {
		return s
	}
	return UIFont
}

// EffectiveMonoFont returns the palette's monospace font stack or the package default.
func (p Palette) EffectiveMonoFont() string {
	if s := strings.TrimSpace(p.MonoFont); s != "" {
		return s
	}
	return MonoFont
}

// ComposeFontStack prepends a user-chosen primary family ahead of fallback so
// CJK, symbol, and platform system fallbacks remain intact.
func ComposeFontStack(primary, fallback string) string {
	p := strings.TrimSpace(primary)
	if p == "" || p == fallback {
		return fallback
	}
	if fallback == "" {
		return p
	}
	return p + ", " + fallback
}

// Structural design tokens shared across all components.
const (
	RadiusControl float32 = 10
	RadiusPanel   float32 = 16
	RadiusSurface float32 = 20
	RadiusPill    float32 = 999
	UIFont                = "Inter, Hiragino Sans GB, PingFang SC, system-ui, sans-serif"
	MonoFont              = "SF Mono, Menlo, Monaco, Consolas, monospace"
)

// NewPalette returns the Arc UI Pro neutral OKLCH palette for light or dark mode.
func NewPalette(dark bool) Palette {
	if dark {
		bg := ui.Oklch(0.19, 0, 0)
		surface := ui.Oklch(0.215, 0, 0)
		muted := ui.Oklch(0.255, 0, 0)
		fg := ui.Oklch(0.935, 0, 0)
		succ := ui.Oklch(0.79, 0.14, 162)
		warn := ui.Oklch(0.83, 0.12, 78)
		errC := ui.Oklch(0.71, 0.155, 8)
		return Palette{
			Dark:          true,
			Stage:         ui.Oklch(0.165, 0, 0),
			Background:    bg,
			Surface:       surface,
			SurfaceMuted:  muted,
			SurfaceHover:  fg.Alpha(0.055),
			SurfaceActive: fg.Alpha(0.095),
			Border:        ui.Oklch(0.295, 0, 0),
			BorderSubtle:  ui.Oklch(0.255, 0, 0),
			BorderStrong:  ui.Oklch(0.40, 0, 0),
			Text:          fg,
			TextSecondary: ui.Oklch(0.77, 0, 0),
			TextMuted:     ui.Oklch(0.64, 0, 0),
			PrimaryBg:     ui.Oklch(0.93, 0, 0),
			PrimaryText:   bg,
			Success:       succ,
			SuccessBg:     succ.Alpha(0.14),
			Warning:       warn,
			WarningBg:     warn.Alpha(0.14),
			Danger:        errC,
			DangerBg:      errC.Alpha(0.14),
			ClaudeBrand:   ui.Oklch(0.72, 0.14, 38),
			GeminiBrand:   ui.Oklch(0.74, 0.14, 245),
			ShadowSoft:    ui.RGBA(0, 0, 0, 0.24),
			ShadowThumb:   ui.RGBA(0, 0, 0, 0.28),
			UIFont:        UIFont,
			MonoFont:      MonoFont,
		}
	}

	bg := ui.Oklch(1.0, 0, 0)
	fg := ui.Oklch(0.19, 0, 0)
	succ := ui.Oklch(0.50, 0.12, 162)
	warn := ui.Oklch(0.55, 0.12, 68)
	errC := ui.Oklch(0.53, 0.18, 10)
	return Palette{
		Dark:          false,
		Stage:         ui.Oklch(0.978, 0, 0),
		Background:    bg,
		Surface:       bg,
		SurfaceMuted:  ui.Oklch(0.962, 0, 0),
		SurfaceHover:  fg.Alpha(0.045),
		SurfaceActive: fg.Alpha(0.08),
		Border:        ui.Oklch(0.925, 0, 0),
		BorderSubtle:  ui.Oklch(0.955, 0, 0),
		BorderStrong:  ui.Oklch(0.82, 0, 0),
		Text:          fg,
		TextSecondary: ui.Oklch(0.46, 0, 0),
		TextMuted:     ui.Oklch(0.56, 0, 0),
		PrimaryBg:     ui.Oklch(0.22, 0, 0),
		PrimaryText:   bg,
		Success:       succ,
		SuccessBg:     succ.Alpha(0.11),
		Warning:       warn,
		WarningBg:     warn.Alpha(0.12),
		Danger:        errC,
		DangerBg:      errC.Alpha(0.11),
		ClaudeBrand:   ui.Oklch(0.64, 0.14, 38),
		GeminiBrand:   ui.Oklch(0.58, 0.15, 245),
		ShadowSoft:    ui.RGBA(0, 0, 0, 0.055),
		ShadowThumb:   ui.RGBA(0, 0, 0, 0.075),
		UIFont:        UIFont,
		MonoFont:      MonoFont,
	}
}

// UITheme adapts MyGo's native ui.Theme so built-in widgets (editor.DiffView,
// markdown.View, scrollbars, focus rings) stay cohesive with Palette.
func UITheme(p Palette) *ui.Theme {
	var base *ui.Theme
	if p.Dark {
		base = ui.DarkTheme()
	} else {
		base = ui.LightTheme()
	}
	base.Background = p.Background
	base.Surface = p.SurfaceMuted
	base.SurfaceHover = p.SurfaceHover
	base.SurfacePressed = p.SurfaceActive
	base.Border = p.Border
	base.Text = p.Text
	base.TextMuted = p.TextMuted
	base.Accent = p.PrimaryBg
	base.AccentHover = p.PrimaryBg.Alpha(0.88)
	base.AccentPressed = p.PrimaryBg.Alpha(0.78)
	base.AccentText = p.PrimaryText
	base.Danger = p.Danger
	base.Warning = p.Warning
	base.Success = p.Success
	base.Focus = p.Text.Alpha(0.32)
	base.Radius = RadiusControl
	base.Font = p.EffectiveUIFont()
	base.FontSize = 13
	return base
}
