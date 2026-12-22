package coveui

import (
	"embed"
	"strings"

	"cove/internal/bots"
	"cove/internal/components"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

//go:embed brands/connectors/*.svg
var connectorBrandAssets embed.FS

func loadConnectorSVG(name string) *ui.SVG {
	data, err := connectorBrandAssets.ReadFile("brands/connectors/" + name + ".svg")
	if err != nil {
		panic(err)
	}
	return ui.MustParseSVG(data)
}

type botMascot struct {
	ID        string
	DefaultBg string
	SVG       *ui.SVG
}

// botAvatarBgSwatches are 10 curated Cove OKLCH-balanced pastel and dark ink
// backdrops usable with any mascot or custom emoji/monogram badge.
var botAvatarBgSwatches = []string{
	"#CFEAFE", // Sky
	"#CCFBF1", // Mint
	"#DCFCE7", // Sage
	"#FEF3C7", // Cream
	"#FFEDD5", // Peach
	"#FCE7F3", // Rose
	"#F3E8FF", // Lavender
	"#E0E7FF", // Periwinkle
	"#E2E8F0", // Slate
	"#1E293B", // Ink (dark contrast)
}

var botAvatarQuickEmojis = []string{
	"🚀", "⚡", "🔍", "🛡️", "🧪", "📦",
	"🧠", "✨", "🔥", "🎯", "🛠️", "💬",
}

// All 12 mascots share one unified 64x64 transparent rounded-bust composition:
// identical bust curve (x=12..52 resting at y=64), consistent glossy eyes
// (cy=35..36, #0F172A + #FFFFFF highlight), and soft rose cheek blush so every
// mascot pairs harmoniously with any background swatch.
var botMascots = []botMascot{
	{
		ID:        "penguin",
		DefaultBg: "#CFEAFE",
		SVG:       mustSVG(`<svg viewBox="0 0 64 64" xmlns="http://www.w3.org/2000/svg"><path d="M12 56C12 30 20 15 32 15C44 15 52 30 52 56V64H12V56Z" fill="#1E293B"/><path d="M18 52C18 35 23 27 32 27C41 27 46 35 46 52V64H18V52Z" fill="#FFFBEB"/><ellipse cx="18.5" cy="41.5" rx="3.2" ry="1.8" fill="#FB7185" fill-opacity="0.38"/><ellipse cx="45.5" cy="41.5" rx="3.2" ry="1.8" fill="#FB7185" fill-opacity="0.38"/><circle cx="24.5" cy="36" r="3" fill="#0F172A"/><circle cx="39.5" cy="36" r="3" fill="#0F172A"/><circle cx="23.5" cy="35" r="1.05" fill="#FFFFFF"/><circle cx="38.5" cy="35" r="1.05" fill="#FFFFFF"/><path d="M28.5 40.5Q32 46 35.5 40.5Q32 39 28.5 40.5Z" fill="#F59E0B"/></svg>`),
	},
	{
		ID:        "whale",
		DefaultBg: "#CCFBF1",
		SVG:       mustSVG(`<svg viewBox="0 0 64 64" xmlns="http://www.w3.org/2000/svg"><path d="M29 14C29 10 25 9 23 11M35 14C35 10 39 9 41 11M32 16V10" stroke="#0EA5E9" stroke-width="2.2" stroke-linecap="round" fill="none"/><path d="M11 54C11 30 19 16 32 16C45 16 53 30 53 54V64H11V54Z" fill="#0F766E"/><path d="M18 53C18 42 23 37 32 37C41 37 46 42 46 53V64H18V53Z" fill="#F0FDFA"/><ellipse cx="18" cy="41.5" rx="3.2" ry="1.8" fill="#FB7185" fill-opacity="0.38"/><ellipse cx="46" cy="41.5" rx="3.2" ry="1.8" fill="#FB7185" fill-opacity="0.38"/><circle cx="24.5" cy="36" r="3" fill="#0F172A"/><circle cx="39.5" cy="36" r="3" fill="#0F172A"/><circle cx="23.5" cy="35" r="1.05" fill="#FFFFFF"/><circle cx="38.5" cy="35" r="1.05" fill="#FFFFFF"/><path d="M28.5 43Q32 46 35.5 43" stroke="#0F766E" stroke-width="2.2" stroke-linecap="round" fill="none"/></svg>`),
	},
	{
		ID:        "otter",
		DefaultBg: "#FEF3C7",
		SVG:       mustSVG(`<svg viewBox="0 0 64 64" xmlns="http://www.w3.org/2000/svg"><circle cx="16.5" cy="23.5" r="6" fill="#92400E"/><circle cx="47.5" cy="23.5" r="6" fill="#92400E"/><circle cx="16.5" cy="23.5" r="3" fill="#D97706"/><circle cx="47.5" cy="23.5" r="3" fill="#D97706"/><path d="M12 56C12 30 20 16 32 16C44 16 52 30 52 56V64H12V56Z" fill="#B45309"/><ellipse cx="32" cy="43" rx="14" ry="11" fill="#FEF3C7"/><ellipse cx="18.5" cy="41.5" rx="3.2" ry="1.8" fill="#FB7185" fill-opacity="0.38"/><ellipse cx="45.5" cy="41.5" rx="3.2" ry="1.8" fill="#FB7185" fill-opacity="0.38"/><circle cx="24.5" cy="35.5" r="3" fill="#0F172A"/><circle cx="39.5" cy="35.5" r="3" fill="#0F172A"/><circle cx="23.5" cy="34.5" r="1.05" fill="#FFFFFF"/><circle cx="38.5" cy="34.5" r="1.05" fill="#FFFFFF"/><ellipse cx="32" cy="40.5" rx="3.6" ry="2.4" fill="#1C1917"/><path d="M29 44.5Q32 47 35 44.5" stroke="#78350F" stroke-width="2" stroke-linecap="round" fill="none"/></svg>`),
	},
	{
		ID:        "seal",
		DefaultBg: "#E2E8F0",
		SVG:       mustSVG(`<svg viewBox="0 0 64 64" xmlns="http://www.w3.org/2000/svg"><path d="M12 56C12 31 20 16 32 16C44 16 52 31 52 56V64H12V56Z" fill="#64748B"/><ellipse cx="32" cy="45" rx="14.5" ry="11" fill="#F8FAFC"/><ellipse cx="18.5" cy="41.5" rx="3.2" ry="1.8" fill="#FB7185" fill-opacity="0.38"/><ellipse cx="45.5" cy="41.5" rx="3.2" ry="1.8" fill="#FB7185" fill-opacity="0.38"/><circle cx="24.5" cy="35.5" r="3" fill="#0F172A"/><circle cx="39.5" cy="35.5" r="3" fill="#0F172A"/><circle cx="23.5" cy="34.5" r="1.05" fill="#FFFFFF"/><circle cx="38.5" cy="34.5" r="1.05" fill="#FFFFFF"/><ellipse cx="32" cy="40.5" rx="3.5" ry="2.3" fill="#0F172A"/><path d="M27.5 44.5Q30 46.5 32 44.5Q34 46.5 36.5 44.5" stroke="#334155" stroke-width="1.9" stroke-linecap="round" fill="none"/></svg>`),
	},
	{
		ID:        "octopus",
		DefaultBg: "#F3E8FF",
		SVG:       mustSVG(`<svg viewBox="0 0 64 64" xmlns="http://www.w3.org/2000/svg"><path d="M12 54C12 29 20 15 32 15C44 15 52 29 52 54V64H12V54Z" fill="#9333EA"/><circle cx="20" cy="56" r="5" fill="#C084FC" fill-opacity="0.55"/><circle cx="32" cy="57" r="5" fill="#C084FC" fill-opacity="0.55"/><circle cx="44" cy="56" r="5" fill="#C084FC" fill-opacity="0.55"/><ellipse cx="18.5" cy="41.5" rx="3.2" ry="1.8" fill="#FDA4AF" fill-opacity="0.5"/><ellipse cx="45.5" cy="41.5" rx="3.2" ry="1.8" fill="#FDA4AF" fill-opacity="0.5"/><circle cx="24.5" cy="35.5" r="3" fill="#0F172A"/><circle cx="39.5" cy="35.5" r="3" fill="#0F172A"/><circle cx="23.5" cy="34.5" r="1.05" fill="#FFFFFF"/><circle cx="38.5" cy="34.5" r="1.05" fill="#FFFFFF"/><path d="M29 42Q32 45 35 42" stroke="#1E1B4B" stroke-width="2.1" stroke-linecap="round" fill="none"/></svg>`),
	},
	{
		ID:        "owl",
		DefaultBg: "#E0E7FF",
		SVG:       mustSVG(`<svg viewBox="0 0 64 64" xmlns="http://www.w3.org/2000/svg"><path d="M16 14L23 22H14Z" fill="#4338CA"/><path d="M48 14L41 22H50Z" fill="#4338CA"/><path d="M12 56C12 30 20 16 32 16C44 16 52 30 52 56V64H12V56Z" fill="#4F46E5"/><path d="M20 52C20 43 25 39 32 39C39 39 44 43 44 52V64H20V52Z" fill="#E0E7FF"/><circle cx="24.5" cy="34.5" r="7.5" fill="#FFFFFF"/><circle cx="39.5" cy="34.5" r="7.5" fill="#FFFFFF"/><circle cx="24.5" cy="34.5" r="3.2" fill="#0F172A"/><circle cx="39.5" cy="34.5" r="3.2" fill="#0F172A"/><circle cx="23.4" cy="33.4" r="1.1" fill="#FFFFFF"/><circle cx="38.4" cy="33.4" r="1.1" fill="#FFFFFF"/><path d="M29 40.5L32 45L35 40.5H29Z" fill="#F59E0B"/></svg>`),
	},
	{
		ID:        "crab",
		DefaultBg: "#FFEDD5",
		SVG:       mustSVG(`<svg viewBox="0 0 64 64" xmlns="http://www.w3.org/2000/svg"><circle cx="16" cy="21" r="6.5" fill="#EA580C"/><circle cx="48" cy="21" r="6.5" fill="#EA580C"/><path d="M15 16L18 21L13 21Z" fill="#FFEDD5"/><path d="M49 16L46 21L51 21Z" fill="#FFEDD5"/><path d="M11 56C11 33 19 20 32 20C45 20 53 33 53 56V64H11V56Z" fill="#F97316"/><path d="M20 54C20 45 25 41 32 41C39 41 44 45 44 54V64H20V54Z" fill="#FED7AA"/><ellipse cx="18.5" cy="41.5" rx="3.2" ry="1.8" fill="#FB7185" fill-opacity="0.45"/><ellipse cx="45.5" cy="41.5" rx="3.2" ry="1.8" fill="#FB7185" fill-opacity="0.45"/><circle cx="24.5" cy="36" r="3" fill="#0F172A"/><circle cx="39.5" cy="36" r="3" fill="#0F172A"/><circle cx="23.5" cy="35" r="1.05" fill="#FFFFFF"/><circle cx="38.5" cy="35" r="1.05" fill="#FFFFFF"/><path d="M29 42.5Q32 45.5 35 42.5" stroke="#7C2D12" stroke-width="2.1" stroke-linecap="round" fill="none"/></svg>`),
	},
	{
		ID:        "starfish",
		DefaultBg: "#FEF9C3",
		SVG:       mustSVG(`<svg viewBox="0 0 64 64" xmlns="http://www.w3.org/2000/svg"><path d="M32 10L39 24L54 27L44 38L48 64H16L20 38L10 27L25 24L32 10Z" fill="#F59E0B"/><path d="M22 52C22 44 26 40 32 40C38 40 42 44 42 52V64H22V52Z" fill="#FEF3C7"/><ellipse cx="20.5" cy="41" rx="3" ry="1.7" fill="#FB7185" fill-opacity="0.45"/><ellipse cx="43.5" cy="41" rx="3" ry="1.7" fill="#FB7185" fill-opacity="0.45"/><circle cx="25.5" cy="35.5" r="2.9" fill="#0F172A"/><circle cx="38.5" cy="35.5" r="2.9" fill="#0F172A"/><circle cx="24.5" cy="34.5" r="1.05" fill="#FFFFFF"/><circle cx="37.5" cy="34.5" r="1.05" fill="#FFFFFF"/><path d="M29 41.5Q32 44.5 35 41.5" stroke="#78350F" stroke-width="2.1" stroke-linecap="round" fill="none"/></svg>`),
	},
	{
		ID:        "fox",
		DefaultBg: "#FFEDD5",
		SVG:       mustSVG(`<svg viewBox="0 0 64 64" xmlns="http://www.w3.org/2000/svg"><path d="M14 13L27 22L14 33Z" fill="#EA580C"/><path d="M50 13L37 22L50 33Z" fill="#EA580C"/><path d="M16.5 17L23.5 22.5L16.5 28.5Z" fill="#FFF7ED"/><path d="M47.5 17L40.5 22.5L47.5 28.5Z" fill="#FFF7ED"/><path d="M12 56C12 31 20 17 32 17C44 17 52 31 52 56V64H12V56Z" fill="#EA580C"/><path d="M14 48Q23 39 32 44Q41 39 50 48V64H14V48Z" fill="#FFF7ED"/><ellipse cx="19" cy="41.5" rx="3" ry="1.7" fill="#FB7185" fill-opacity="0.38"/><ellipse cx="45" cy="41.5" rx="3" ry="1.7" fill="#FB7185" fill-opacity="0.38"/><circle cx="24.5" cy="35.5" r="3" fill="#0F172A"/><circle cx="39.5" cy="35.5" r="3" fill="#0F172A"/><circle cx="23.5" cy="34.5" r="1.05" fill="#FFFFFF"/><circle cx="38.5" cy="34.5" r="1.05" fill="#FFFFFF"/><path d="M29 40.5L32 43.8L35 40.5Z" fill="#1C1917"/></svg>`),
	},
	{
		ID:        "cat",
		DefaultBg: "#FCE7F3",
		SVG:       mustSVG(`<svg viewBox="0 0 64 64" xmlns="http://www.w3.org/2000/svg"><path d="M14 14L26 22L14 32Z" fill="#334155"/><path d="M50 14L38 22L50 32Z" fill="#334155"/><path d="M16.5 18L22.5 22.5L16.5 27.5Z" fill="#FDA4AF"/><path d="M47.5 18L41.5 22.5L47.5 27.5Z" fill="#FDA4AF"/><path d="M12 56C12 31 20 17 32 17C44 17 52 31 52 56V64H12V56Z" fill="#334155"/><path d="M22 52C22 44 26 40 32 40C38 40 42 44 42 52V64H22V52Z" fill="#F8FAFC"/><ellipse cx="18.5" cy="41.5" rx="3.2" ry="1.8" fill="#FB7185" fill-opacity="0.45"/><ellipse cx="45.5" cy="41.5" rx="3.2" ry="1.8" fill="#FB7185" fill-opacity="0.45"/><circle cx="24.5" cy="35.5" r="3" fill="#0F172A"/><circle cx="39.5" cy="35.5" r="3" fill="#0F172A"/><circle cx="23.5" cy="34.5" r="1.05" fill="#FFFFFF"/><circle cx="38.5" cy="34.5" r="1.05" fill="#FFFFFF"/><path d="M29.5 40.2L32 42.6L34.5 40.2Z" fill="#FB7185"/><path d="M28 44Q30 46 32 44Q34 46 36 44" stroke="#CBD5E1" stroke-width="1.8" stroke-linecap="round" fill="none"/></svg>`),
	},
	{
		ID:        "bear",
		DefaultBg: "#FDE68A",
		SVG:       mustSVG(`<svg viewBox="0 0 64 64" xmlns="http://www.w3.org/2000/svg"><circle cx="17" cy="21" r="7" fill="#78350F"/><circle cx="47" cy="21" r="7" fill="#78350F"/><circle cx="17" cy="21" r="3.6" fill="#D97706"/><circle cx="47" cy="21" r="3.6" fill="#D97706"/><path d="M12 56C12 30 20 16 32 16C44 16 52 30 52 56V64H12V56Z" fill="#92400E"/><ellipse cx="32" cy="44" rx="13" ry="10" fill="#FEF3C7"/><ellipse cx="18.5" cy="41.5" rx="3.2" ry="1.8" fill="#FB7185" fill-opacity="0.38"/><ellipse cx="45.5" cy="41.5" rx="3.2" ry="1.8" fill="#FB7185" fill-opacity="0.38"/><circle cx="24.5" cy="35" r="3" fill="#0F172A"/><circle cx="39.5" cy="35" r="3" fill="#0F172A"/><circle cx="23.5" cy="34" r="1.05" fill="#FFFFFF"/><circle cx="38.5" cy="34" r="1.05" fill="#FFFFFF"/><ellipse cx="32" cy="40" rx="3.6" ry="2.4" fill="#1C1917"/><path d="M29 44.5Q32 47 35 44.5" stroke="#78350F" stroke-width="2" stroke-linecap="round" fill="none"/></svg>`),
	},
	{
		ID:        "robot",
		DefaultBg: "#DBEAFE",
		SVG:       mustSVG(`<svg viewBox="0 0 64 64" xmlns="http://www.w3.org/2000/svg"><line x1="32" y1="10" x2="32" y2="18" stroke="#2563EB" stroke-width="2.6" stroke-linecap="round"/><circle cx="32" cy="9.5" r="3.2" fill="#38BDF8"/><rect x="13" y="18" width="38" height="46" rx="14" fill="#2563EB"/><rect x="18" y="27" width="28" height="17" rx="8" fill="#0F172A"/><circle cx="25.5" cy="35.5" r="3.2" fill="#38BDF8"/><circle cx="38.5" cy="35.5" r="3.2" fill="#38BDF8"/><circle cx="24.5" cy="34.5" r="1.1" fill="#FFFFFF"/><circle cx="37.5" cy="34.5" r="1.1" fill="#FFFFFF"/><rect x="25" y="50" width="14" height="3.2" rx="1.6" fill="#93C5FD"/></svg>`),
	},
}

type botAvatarSpec struct {
	kind     string // "mascot", "badge", "file"
	mascotID string
	badgeTxt string
	filePath string
	bgHex    string
}

func botMascotByID(id string) botMascot {
	for _, m := range botMascots {
		if m.ID == id {
			return m
		}
	}
	return botMascots[0]
}

// parseBotAvatarSpec decodes Bot.Avatar into a structured avatar spec while
// staying 100% backwards-compatible with legacy mascot IDs ("penguin", etc.).
// Supported formats:
//   - "penguin"
//   - "penguin:#FDE68A"
//   - "badge:PR:#1E293B" (or "emoji:🚀:#DBEAFE" / "text:QA:#E0E7FF")
//   - "file:/abs/path/to/avatar.png"
func parseBotAvatarSpec(raw string) botAvatarSpec {
	sRaw := strings.TrimSpace(raw)
	if strings.HasPrefix(sRaw, "file:") {
		return botAvatarSpec{
			kind:     "file",
			filePath: strings.TrimSpace(strings.TrimPrefix(sRaw, "file:")),
			bgHex:    "#E2E8F0",
		}
	}
	for _, pfx := range []string{"badge:", "emoji:", "text:"} {
		if strings.HasPrefix(sRaw, pfx) {
			rest := strings.TrimPrefix(sRaw, pfx)
			glyph := rest
			bg := "#CFEAFE"
			if idx := strings.LastIndex(rest, ":#"); idx > 0 {
				glyph = strings.TrimSpace(rest[:idx])
				bg = strings.TrimSpace(rest[idx+1:])
			}
			if glyph == "" {
				glyph = "🤖"
			}
			return botAvatarSpec{
				kind:     "badge",
				badgeTxt: glyph,
				bgHex:    bg,
			}
		}
	}
	id := sRaw
	bg := ""
	if idx := strings.Index(sRaw, ":#"); idx > 0 {
		id = strings.TrimSpace(sRaw[:idx])
		bg = strings.TrimSpace(sRaw[idx+1:])
	}
	mc := botMascotByID(id)
	if bg == "" {
		bg = mc.DefaultBg
	}
	return botAvatarSpec{
		kind:     "mascot",
		mascotID: mc.ID,
		bgHex:    bg,
	}
}

func encodeBotMascotAvatar(mascotID, bgHex string) string {
	mc := botMascotByID(mascotID)
	bg := strings.TrimSpace(bgHex)
	if bg == "" || strings.EqualFold(bg, mc.DefaultBg) {
		return mc.ID
	}
	return mc.ID + ":" + bg
}

func encodeBotBadgeAvatar(glyph, bgHex string) string {
	g := strings.TrimSpace(glyph)
	if g == "" {
		g = "🚀"
	}
	runes := []rune(g)
	if len(runes) > 3 {
		g = string(runes[:3])
	}
	bg := strings.TrimSpace(bgHex)
	if bg == "" {
		bg = botAvatarBgSwatches[0]
	}
	return "badge:" + g + ":" + bg
}

func avatarTextColorForBg(bgHex string) s.Color {
	if strings.EqualFold(strings.TrimSpace(bgHex), "#1E293B") {
		return s.Hex("#F8FAFC")
	}
	return s.Hex("#0F172A")
}

// renderBotAvatar renders a unified mascot, custom emoji/monogram badge, or
// uploaded local image inside a rounded Cove avatar tile.
func (a *App) renderBotAvatar(pal components.Palette, avatarSpec string, size float32, statusDot *s.Color) {
	spec := parseBotAvatarSpec(avatarSpec)
	radius := size * 0.28
	bg := s.Hex(spec.bgHex)

	ui.Box().Style(
		s.Width(size), s.Height(size), s.Radius(radius), s.Overflow(s.Clip),
		s.Background(bg),
		s.Align(s.Center), s.Justify(s.Center),
		s.BorderWidth(1), s.BorderColor(pal.BorderSubtle), s.NoShrink(true),
	).Children(func() {
		switch spec.kind {
		case "file":
			var imgSrc ui.ImageSource
			if a != nil && spec.filePath != "" {
				entry := a.loadCachedImage(spec.filePath)
				entry.mu.Lock()
				imgSrc = entry.src
				entry.mu.Unlock()
			}
			if imgSrc != nil {
				src := imgSrc
				ui.Image(func() ui.ImageSource { return src }).Style(s.Width(size), s.Height(size))
			} else {
				ui.Icon(icons.bot).Style(s.FontSize(size*0.48), s.TextColor(pal.TextSecondary))
			}
		case "badge":
			runes := []rune(spec.badgeTxt)
			fontSize := size * 0.50
			if len(runes) == 2 {
				fontSize = size * 0.40
			} else if len(runes) >= 3 {
				fontSize = size * 0.32
			}
			ui.Text(spec.badgeTxt).Style(
				s.FontSize(fontSize),
				s.FontWeight(components.WeightMedium),
				s.TextColor(avatarTextColorForBg(spec.bgHex)),
				s.SingleLine(true),
			)
		default:
			mc := botMascotByID(spec.mascotID)
			ui.Image(mc.SVG).Style(s.Width(size), s.Height(size))
		}
		if statusDot != nil {
			ui.Box().Style(
				s.Position(s.Absolute), s.Right(1), s.Bottom(1), s.Width(7), s.Height(7),
				s.Radius(components.RadiusPill), s.Background(*statusDot),
				s.BorderWidth(1), s.BorderColor(pal.Background),
			)
		}
	})
}

// renderBotAvatar package helper delegates to App.renderBotAvatar with nil App
// for contexts where only mascot/badge specs are rendered.
func renderBotAvatar(pal components.Palette, avatarSpec string, size float32, statusDot *s.Color) {
	(*App)(nil).renderBotAvatar(pal, avatarSpec, size, statusDot)
}

type botAppTileSpec struct {
	svg        *ui.SVG
	tileBg     s.Color
	insetRatio float32 // inner padding ratio around mark inside the rounded tile
}

var botAppIcons = map[bots.ConnectorKind]botAppTileSpec{
	bots.ConnectorGitHub:     {svg: loadConnectorSVG("github"), tileBg: s.Hex("#FFFFFF"), insetRatio: 0.16},
	bots.ConnectorVercel:     {svg: loadConnectorSVG("vercel"), tileBg: s.Hex("#09090B"), insetRatio: 0.22},
	bots.ConnectorCloudflare: {svg: loadConnectorSVG("cloudflare"), tileBg: s.Hex("#FFFFFF"), insetRatio: 0.12},
	bots.ConnectorSupabase:   {svg: loadConnectorSVG("supabase"), tileBg: s.Hex("#16221C"), insetRatio: 0.19},
	bots.ConnectorNeon:       {svg: loadConnectorSVG("neon"), tileBg: s.Hex("#0C1714"), insetRatio: 0.19},
	bots.ConnectorNetlify:    {svg: loadConnectorSVG("netlify"), tileBg: s.Hex("#FFFFFF"), insetRatio: 0.17},
	bots.ConnectorGitLab:     {svg: loadConnectorSVG("gitlab"), tileBg: s.Hex("#FFFFFF"), insetRatio: 0.15},
	bots.ConnectorContext7:   {svg: loadConnectorSVG("context7"), tileBg: s.Hex("#052E23"), insetRatio: 0.18},
	bots.ConnectorDeepWiki:   {svg: loadConnectorSVG("mcp"), tileBg: s.Hex("#18181B"), insetRatio: 0.19},
	bots.ConnectorLearn:      {svg: loadConnectorSVG("microsoft"), tileBg: s.Hex("#FFFFFF"), insetRatio: 0.19},
	bots.ConnectorTavily:     {svg: loadConnectorSVG("tavily"), tileBg: s.Hex("#FFFFFF"), insetRatio: 0.15},
	bots.ConnectorFigma:      {svg: loadConnectorSVG("figma"), tileBg: s.Hex("#FFFFFF"), insetRatio: 0.15},
	bots.ConnectorPlaywright: {svg: loadConnectorSVG("playwright"), tileBg: s.Hex("#FFFFFF"), insetRatio: 0.1},
	bots.ConnectorFeishuDocs: {svg: loadConnectorSVG("feishu"), tileBg: s.Hex("#FFFFFF"), insetRatio: 0.15},
	bots.ConnectorSlack:      {svg: loadConnectorSVG("slack"), tileBg: s.Hex("#FFFFFF"), insetRatio: 0.17},
	bots.ConnectorSentry:     {svg: loadConnectorSVG("sentry"), tileBg: s.Hex("#FFFFFF"), insetRatio: 0.17},
	bots.ConnectorDatadog:    {svg: loadConnectorSVG("datadog"), tileBg: s.Hex("#FFFFFF"), insetRatio: 0.14},
	bots.ConnectorPostHog:    {svg: loadConnectorSVG("posthog"), tileBg: s.Hex("#FFFFFF"), insetRatio: 0.12},
	bots.ConnectorLinear:     {svg: loadConnectorSVG("linear"), tileBg: s.Hex("#FFFFFF"), insetRatio: 0.17},
	bots.ConnectorAtlassian:  {svg: loadConnectorSVG("atlassian"), tileBg: s.Hex("#FFFFFF"), insetRatio: 0.18},
	bots.ConnectorNotion:     {svg: loadConnectorSVG("notion"), tileBg: s.Hex("#FFFFFF"), insetRatio: 0.16},
	bots.ConnectorClickUp:    {svg: loadConnectorSVG("clickup"), tileBg: s.Hex("#FFFFFF"), insetRatio: 0.17},
	bots.ConnectorFeishu:     {svg: loadConnectorSVG("feishu"), tileBg: s.Hex("#FFFFFF"), insetRatio: 0.15},
	bots.ConnectorTelegram:   {svg: loadConnectorSVG("telegram"), tileBg: s.Hex("#FFFFFF"), insetRatio: 0.12},
	bots.ConnectorDiscord:    {svg: loadConnectorSVG("discord"), tileBg: s.Hex("#FFFFFF"), insetRatio: 0.16},
	bots.ConnectorGoogle:     {svg: loadConnectorSVG("google"), tileBg: s.Hex("#FFFFFF"), insetRatio: 0.18},
	bots.ConnectorIntercom:   {svg: loadConnectorSVG("intercom"), tileBg: s.Hex("#1F8DED"), insetRatio: 0.20},
	bots.ConnectorZendesk:    {svg: loadConnectorSVG("zendesk"), tileBg: s.Hex("#03363D"), insetRatio: 0.21},
	bots.ConnectorComposio:   {svg: loadConnectorSVG("composio"), tileBg: s.Hex("#0F172A"), insetRatio: 0.18},
	bots.ConnectorWebhook:    {svg: loadConnectorSVG("webhook"), tileBg: s.Hex("#1E293B"), insetRatio: 0.20},
	bots.ConnectorMCP:        {svg: loadConnectorSVG("mcp"), tileBg: s.Hex("#18181B"), insetRatio: 0.19},
}

// renderBotAppIcon draws a crisp rounded brand tile for any connector app using
// its embedded official vector mark with uniform padding and Light/Dark contrast.
func renderBotAppIcon(pal components.Palette, kind bots.ConnectorKind, size float32) {
	spec, ok := botAppIcons[kind]
	if !ok {
		spec = botAppIcons[bots.ConnectorMCP]
	}
	radius := size * 0.26
	inner := size * (1 - 2*spec.insetRatio)
	if inner < 10 {
		inner = size * 0.7
	}
	ui.Box().Style(
		s.Width(size), s.Height(size), s.Radius(radius), s.Overflow(s.Clip),
		s.Background(spec.tileBg),
		s.Align(s.Center), s.Justify(s.Center),
		s.BorderWidth(1), s.BorderColor(pal.BorderSubtle), s.NoShrink(true),
	).Children(func() {
		ui.Image(spec.svg).Style(s.Width(inner), s.Height(inner))
	})
}
