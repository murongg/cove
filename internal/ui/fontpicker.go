package coveui

import (
	"slices"
	"strings"

	"cove/internal/components"

	"github.com/egoist/mygo/ui"
)

// FontPickerState tracks the floating searchable font selector popover used in
// Settings -> Appearance for both Interface font and Code font.
type FontPickerState struct {
	Open           bool
	MonospacedOnly bool
	Anchor         ui.Rect
	Query          string
	JustOpened     bool
}

var fallbackFontFamilies = []ui.FontFamily{
	{Name: "Inter", Registered: true},
	{Name: "SF Pro"},
	{Name: "PingFang SC"},
	{Name: "Hiragino Sans GB"},
	{Name: "Helvetica Neue"},
	{Name: "Segoe UI"},
	{Name: "Georgia"},
	{Name: "SF Mono", Monospaced: true},
	{Name: "Menlo", Monospaced: true},
	{Name: "Monaco", Monospaced: true},
	{Name: "JetBrains Mono", Monospaced: true},
	{Name: "Fira Code", Monospaced: true},
	{Name: "Consolas", Monospaced: true},
	{Name: "Courier New", Monospaced: true},
}

func (a *App) openFontPicker(monospaced bool, anchor ui.Rect) {
	if a.FontPicker.Open && a.FontPicker.MonospacedOnly == monospaced {
		a.closeFontPicker()
		return
	}
	a.LangPicker.Open = false
	a.closeModelPicker()
	a.FontPicker = FontPickerState{
		Open:           true,
		MonospacedOnly: monospaced,
		Anchor:         anchor,
		Query:          "",
		JustOpened:     true,
	}
	a.ensureFontFamiliesAsync()
}

func (a *App) closeFontPicker() {
	a.FontPicker.Open = false
	a.FontPicker.Query = ""
	a.FontPicker.JustOpened = false
}

// ensureFontFamiliesAsync loads system font families off the UI thread so the
// first open never stalls a frame on machines with hundreds of installed fonts.
func (a *App) ensureFontFamiliesAsync() {
	if a.listFontFamiliesFunc != nil {
		list := normalizeFontFamilies(a.listFontFamiliesFunc())
		a.fontFamiliesMu.Lock()
		a.fontFamilies = list
		a.fontFamiliesLoaded = true
		a.fontFamiliesMu.Unlock()
		return
	}
	a.fontFamiliesMu.Lock()
	if a.fontFamiliesLoaded || a.fontFamiliesLoading {
		a.fontFamiliesMu.Unlock()
		return
	}
	a.fontFamiliesLoading = true
	a.fontFamiliesMu.Unlock()

	go func() {
		list := normalizeFontFamilies(ui.FontFamilies())
		a.fontFamiliesMu.Lock()
		a.fontFamilies = list
		a.fontFamiliesLoaded = true
		a.fontFamiliesLoading = false
		a.fontFamiliesMu.Unlock()
		if a.Win != nil {
			a.Win.Update(func() {})
		}
	}()
}

func (a *App) availableFontFamilies(monospacedOnly bool) []ui.FontFamily {
	a.fontFamiliesMu.Lock()
	loaded := a.fontFamiliesLoaded
	all := a.fontFamilies
	a.fontFamiliesMu.Unlock()

	if !loaded || len(all) == 0 {
		all = fallbackFontFamilies
	}
	out := make([]ui.FontFamily, 0, len(all))
	for _, f := range all {
		if monospacedOnly && !f.Monospaced {
			continue
		}
		out = append(out, f)
	}
	// If a minimal environment reports zero monospaced system fonts, fall back to
	// the curated monospace list so the code-font picker is never empty.
	if monospacedOnly && len(out) == 0 {
		for _, f := range fallbackFontFamilies {
			if f.Monospaced {
				out = append(out, f)
			}
		}
	}
	return out
}

func normalizeFontFamilies(raw []ui.FontFamily) []ui.FontFamily {
	seen := make(map[string]bool, len(raw))
	out := make([]ui.FontFamily, 0, len(raw))
	for _, f := range raw {
		name := strings.TrimSpace(f.Name)
		// Skip internal/hidden macOS system dot-prefixed families (e.g. ".SF NS").
		if name == "" || strings.HasPrefix(name, ".") {
			continue
		}
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		f.Name = name
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b ui.FontFamily) int {
		if a.Registered != b.Registered {
			if a.Registered {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out
}

func (a *App) renderFontPickerPopover(c *ui.Context, pal components.Palette, winBounds ui.Rect) {
	if !a.FontPicker.Open {
		return
	}
	if c.Shortcut(0, ui.KeyEscape) {
		a.closeFontPicker()
		return
	}

	const cardW float32 = 276
	const estH float32 = 344
	anchor := a.FontPicker.Anchor
	// Right-align to the trigger so the popover stays flush with the right edge
	// of the Settings column instead of jutting out into the margin.
	rawX := anchor.X
	if anchor.W > 0 {
		rawX = anchor.X + anchor.W - cardW
	}
	rawY := anchor.Y + anchor.H + 6
	if rawY < 12 {
		rawY = 46
	}
	px, py := components.ClampPosition(rawX, rawY, cardW, estH, 12, winBounds)

	monoOnly := a.FontPicker.MonospacedOnly
	current := a.UIFont
	fallbackStack := components.UIFont
	if monoOnly {
		current = a.MonoFont
		fallbackStack = components.MonoFont
	}

	ui.Overlay(c, func() {
		if components.MenuBackdrop(c, "font-picker-backdrop", 115) {
			a.closeFontPicker()
			return
		}

		components.MenuCard(c, pal, "font-picker-card", px, py, cardW, 116).Gap(4).Children(func() {
			// Search input at top of popover.
			ui.Box(c).FillWidth().Padding(2, 2, 2, 2).Children(func() {
				searchIn := components.SearchInput(c.Key("font-picker-search-wrap"), pal, &a.FontPicker.Query, a.t(c, "settings.appearance.fontSearchPlaceholder"), icons.search)
				if a.FontPicker.JustOpened {
					searchIn.Focus()
					a.FontPicker.JustOpened = false
				}
			})

			q := strings.ToLower(strings.TrimSpace(a.FontPicker.Query))
			defaultLabel := a.t(c, "settings.appearance.fontDefault")
			showDefault := q == "" || strings.Contains(strings.ToLower(defaultLabel), q) || strings.Contains("default system", q)

			if showDefault {
				isDefault := strings.TrimSpace(current) == ""
				defRow := ui.ButtonBase(c.Key("font-opt-default")).
					FillWidth().
					Padding(7, 10).
					Radius(9).
					Justify(ui.SpaceBetween).
					AlignItems(ui.Center).
					Gap(8).
					Cursor(ui.CursorPointer).
					Label(defaultLabel)
				if isDefault {
					defRow.Background(pal.SurfaceMuted)
				} else if defRow.Hovered() {
					defRow.Background(pal.SurfaceHover)
				}
				defRow.Transition(components.HoverTransition)
				defRow.Children(func() {
					weight := 400
					if isDefault {
						weight = 600
					}
					ui.Text(c, defaultLabel).Font(fallbackStack).FontSize(13).FontWeight(weight).TextColor(pal.Text).SingleLine().Grow(1).MinWidth(0)
					if isDefault {
						ui.Icon(c, icons.check).FontSize(12).TextColor(pal.Text)
					}
				})
				if defRow.Clicked() {
					if monoOnly {
						a.SetMonoFont("")
					} else {
						a.SetUIFont("")
					}
					a.closeFontPicker()
					return
				}
				components.MenuDivider(c, pal)
			}

			families := a.availableFontFamilies(monoOnly)
			var filtered []ui.FontFamily
			for _, f := range families {
				if q == "" || strings.Contains(strings.ToLower(f.Name), q) {
					filtered = append(filtered, f)
				}
			}

			if len(filtered) == 0 {
				ui.Box(c).FillWidth().Padding(18, 10).Center().Children(func() {
					ui.Text(c, a.t(c, "settings.appearance.fontNoMatches")).FontSize(12).TextColor(pal.TextMuted)
				})
				return
			}

			ui.Scroll(c.Key("font-picker-scroll")).FillWidth().MaxHeight(248).Children(func() {
				ui.Column(c).FillWidth().Gap(1).Children(func() {
					for _, fam := range filtered {
						name := fam.Name
						selected := strings.EqualFold(strings.TrimSpace(current), name)
						row := ui.ButtonBase(c.Key("font-opt-"+name)).
							FillWidth().
							Padding(7, 10).
							Radius(9).
							Justify(ui.SpaceBetween).
							AlignItems(ui.Center).
							Gap(8).
							Cursor(ui.CursorPointer).
							Label(name)
						if selected {
							row.Background(pal.SurfaceMuted)
						} else if row.Hovered() {
							row.Background(pal.SurfaceHover)
						}
						row.Transition(components.HoverTransition)
						row.Children(func() {
							weight := 400
							if selected {
								weight = 600
							}
							previewStack := components.ComposeFontStack(name, fallbackStack)
							ui.Text(c, name).
								Font(previewStack).
								FontSize(13).
								FontWeight(weight).
								TextColor(pal.Text).
								SingleLine().
								Grow(1).
								MinWidth(0)
							if selected {
								ui.Icon(c, icons.check).FontSize(12).TextColor(pal.Text)
							}
						})
						if row.Clicked() {
							if monoOnly {
								a.SetMonoFont(name)
							} else {
								a.SetUIFont(name)
							}
							a.closeFontPicker()
							return
						}
					}
				})
			})
		})
	})
}
