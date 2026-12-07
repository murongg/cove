package coveui

import (
	"fmt"
	"strings"

	"cove/internal/components"

	"github.com/egoist/mygo/ui"
)

// CommandPaletteState holds the state of Cove's global Cmd+K Command Palette.
type CommandPaletteState struct {
	Open       bool
	Query      string
	Selected   int
	JustOpened bool
}

type paletteItem struct {
	id       string
	group    string
	label    string
	subtitle string
	shortcut string
	icon     *ui.SVG
	provider Provider
	hasProv  bool
	run      func(c *ui.Context)
}

// OpenCommandPalette opens the global Cmd+K command palette with fresh selection.
func (a *App) OpenCommandPalette() {
	a.closeTabContextMenu()
	a.closeModelPicker()
	a.LangPicker.Open = false
	a.closeFontPicker()
	a.SimplePicker.Open = false
	a.CommandPalette.Open = true
	a.CommandPalette.Query = ""
	a.CommandPalette.Selected = 0
	a.CommandPalette.JustOpened = true
}

func (a *App) closeCommandPalette() {
	a.CommandPalette.Open = false
	a.CommandPalette.Query = ""
	a.CommandPalette.Selected = 0
	a.CommandPalette.JustOpened = false
}

func (a *App) buildCommandPaletteItems(c *ui.Context) []paletteItem {
	q := strings.ToLower(strings.TrimSpace(a.CommandPalette.Query))
	match := func(fields ...string) bool {
		if q == "" {
			return true
		}
		for _, f := range fields {
			if strings.Contains(strings.ToLower(f), q) {
				return true
			}
		}
		return false
	}

	var items []paletteItem

	// 1. Sessions & Worktrees
	grpSessions := a.t(c, "cmdPalette.groupSessions")
	for _, th := range a.Threads {
		thread := th
		repoName := ""
		if r := a.repoByID(thread.RepoID); r != nil {
			repoName = r.Name
		}
		title, _ := sessionDisplayLabel(thread, thread.shortBranch())
		sub := thread.shortBranch()
		if thread.isQuickChat() {
			sub = a.t(c, "chat.quickChatPill")
		} else if thread.isMainRepo() {
			sub = a.tf(c, "blank.mainDirPill", map[string]any{"branch": thread.shortBranch()})
			if repoName != "" {
				sub = repoName + " · " + sub
			}
		} else if repoName != "" {
			sub = repoName + " · " + sub
		}
		if !match(title, thread.Title, thread.Branch, repoName, string(thread.Provider), thread.ModelLabel) {
			continue
		}
		items = append(items, paletteItem{
			id:       "session-" + thread.ID,
			group:    grpSessions,
			label:    title,
			subtitle: sub,
			provider: thread.Provider,
			hasProv:  true,
			run: func(c *ui.Context) {
				a.ShowSettings = false
				a.selectThread(thread.ID)
			},
		})
	}

	// 2. Quick Actions
	grpActions := a.t(c, "cmdPalette.groupActions")
	actions := []struct {
		id       string
		labelKey string
		shortcut string
		icon     *ui.SVG
		run      func(c *ui.Context)
	}{
		{
			id:       "act-new-chat",
			labelKey: "cmdPalette.newChat",
			shortcut: "⌘T",
			icon:     icons.plus,
			run: func(c *ui.Context) {
				a.ShowSettings = false
				a.openBlankTab(a.focusedPane())
			},
		},
		{
			id:       "act-toggle-sidebar",
			labelKey: "cmdPalette.toggleSidebar",
			shortcut: "⌘B",
			icon:     icons.panelLeft,
			run: func(c *ui.Context) {
				a.ShowSettings = false
				a.SidebarHidden = !a.SidebarHidden
			},
		},
		{
			id:       "act-toggle-diff",
			labelKey: "cmdPalette.toggleDiff",
			shortcut: "⌘D",
			icon:     icons.file,
			run: func(c *ui.Context) {
				a.ShowSettings = false
				a.ShowDiff = !a.ShowDiff
			},
		},
		{
			id:       "act-toggle-split",
			labelKey: "cmdPalette.toggleSplit",
			shortcut: "⌘\\",
			icon:     icons.split,
			run: func(c *ui.Context) {
				a.ShowSettings = false
				a.toggleSplitPane()
			},
		},
		{
			id:       "act-toggle-term",
			labelKey: "cmdPalette.toggleTerminal",
			shortcut: "⌃`",
			icon:     icons.terminal,
			run: func(c *ui.Context) {
				a.ShowSettings = false
				if tab := a.activeTab(); tab != nil {
					a.toggleTerminalTrayForTab(c, tab)
				}
			},
		},
		{
			id:       "act-toggle-theme",
			labelKey: "cmdPalette.toggleTheme",
			icon:     icons.moon,
			run: func(c *ui.Context) {
				pal := a.resolvePalette(c)
				if pal.Dark {
					a.ThemeMode = 1
				} else {
					a.ThemeMode = 2
				}
				a.savePreferences()
			},
		},
		{
			id:       "act-font-size-inc",
			labelKey: "cmdPalette.fontSizeIncrease",
			shortcut: "⌘+",
			icon:     icons.plus,
			run: func(c *ui.Context) {
				a.AdjustFontSize(1)
			},
		},
		{
			id:       "act-font-size-dec",
			labelKey: "cmdPalette.fontSizeDecrease",
			shortcut: "⌘-",
			icon:     icons.minus,
			run: func(c *ui.Context) {
				a.AdjustFontSize(-1)
			},
		},
		{
			id:       "act-font-size-reset",
			labelKey: "cmdPalette.fontSizeReset",
			shortcut: "⌘0",
			icon:     icons.refresh,
			run: func(c *ui.Context) {
				a.ResetFontSize()
			},
		},
		{
			id:       "act-toggle-lang",
			labelKey: "cmdPalette.toggleLang",
			icon:     icons.sliders,
			run: func(c *ui.Context) {
				a.toggleLocale(c)
			},
		},
		{
			id:       "act-check-updates",
			labelKey: "cmdPalette.checkUpdates",
			icon:     icons.refresh,
			run: func(c *ui.Context) {
				a.CheckForUpdates(true)
			},
		},
		{
			id:       "act-check-agent-updates",
			labelKey: "cmdPalette.checkAgentUpdates",
			icon:     icons.arrowDown,
			run: func(c *ui.Context) {
				a.OpenAgentSettingsAndCheckUpdates()
			},
		},
		{
			id:       "act-open-settings",
			labelKey: "cmdPalette.openSettings",
			shortcut: "⌘,",
			icon:     icons.settings,
			run: func(c *ui.Context) {
				a.OpenSettings()
			},
		},
	}
	for _, act := range actions {
		lbl := a.t(c, act.labelKey)
		if !match(lbl, act.shortcut) {
			continue
		}
		fn := act.run
		items = append(items, paletteItem{
			id:       act.id,
			group:    grpActions,
			label:    lbl,
			shortcut: act.shortcut,
			icon:     act.icon,
			run:      fn,
		})
	}

	// 3. Settings sections
	grpSettings := a.t(c, "cmdPalette.groupSettings")
	sections := []struct {
		idx      int
		key      string
		labelKey string
		icon     *ui.SVG
	}{
		{settingsSecGeneral, "general", "settings.nav.general", icons.settings},
		{settingsSecAppearance, "appearance", "settings.nav.appearance", icons.paletteIcon},
		{settingsSecAgents, "agents", "settings.nav.agents", icons.wrench},
		{settingsSecWorktrees, "worktrees", "settings.nav.worktrees", icons.branch},
		{settingsSecNotifications, "notifications", "settings.nav.notifications", icons.bell},
	}
	for _, sec := range sections {
		lbl := a.t(c, sec.labelKey)
		if !match(lbl, grpSettings, sec.key) {
			continue
		}
		secIdx := sec.idx
		items = append(items, paletteItem{
			id:    "set-" + sec.key,
			group: grpSettings,
			label: grpSettings + " · " + lbl,
			icon:  sec.icon,
			run: func(c *ui.Context) {
				a.SettingsSection = secIdx
				a.OpenSettings()
			},
		})
	}

	return items
}

func (a *App) renderCommandPalette(c *ui.Context, pal components.Palette) {
	if !a.CommandPalette.Open {
		return
	}

	if c.Shortcut(0, ui.KeyEscape) {
		a.closeCommandPalette()
		return
	}

	items := a.buildCommandPaletteItems(c)
	if len(items) == 0 {
		a.CommandPalette.Selected = 0
	} else {
		if a.CommandPalette.Selected < 0 {
			a.CommandPalette.Selected = 0
		}
		if a.CommandPalette.Selected >= len(items) {
			a.CommandPalette.Selected = len(items) - 1
		}
	}

	if len(items) > 0 {
		if c.Shortcut(0, ui.KeyDown) {
			a.CommandPalette.Selected = (a.CommandPalette.Selected + 1) % len(items)
		}
		if c.Shortcut(0, ui.KeyUp) {
			a.CommandPalette.Selected = (a.CommandPalette.Selected - 1 + len(items)) % len(items)
		}
	}

	var runItem *paletteItem

	// Dimmed click-away backdrop with gentle fade.
	backdrop := ui.ButtonBase(c.Key("cmd-palette-backdrop")).
		Absolute().
		Left(0).
		Top(0).
		Fill().
		Background(ui.RGBA(0, 0, 0, 0.24)).
		ZIndex(220).
		Label("Dismiss command palette").
		Transition(components.ModalBackdropTransition)
	if backdrop.Clicked() {
		a.closeCommandPalette()
		return
	}

	// Centered elevated Arc UI Command Palette panel.
	// PassThrough on the outer wrapper lets clicks outside the card reach the backdrop.
	ui.Column(c.Key("cmd-palette-wrap")).
		Absolute().
		Left(0).
		Top(0).
		Fill().
		PassThrough().
		Padding(76, 20, 20, 20).
		AlignItems(ui.Center).
		Justify(ui.Start).
		ZIndex(225).
		Children(func() {
			ui.Column(c.Key("cmd-palette-card")).
				Width(560).
				MaxHeight(460).
				Radius(16).
				Background(pal.Surface).
				Border(1, pal.Border).
				Shadow(0, 20, 48, 0, pal.ShadowSoft).
				Clip().
				Transition(components.ModalPanelTransition).
				Children(func() {
					// Top search input bar.
					ui.Row(c).
						FillWidth().
						Padding(12, 14).
						Gap(10).
						BorderWidth(0, 0, 1, 0).
						BorderColor(pal.BorderSubtle).
						AlignItems(ui.Center).
						Shrink(0).
						Children(func() {
							ui.Icon(c, icons.search).FontSize(14).TextColor(pal.TextMuted).Shrink(0)
							prevQuery := a.CommandPalette.Query
							in := ui.TextInputBase(c.Key("cmd-palette-input"), &a.CommandPalette.Query).
								Placeholder(a.t(c, "cmdPalette.placeholder")).
								PlaceholderColor(pal.TextMuted).
								FontSize(13.5).
								TextColor(pal.Text).
								Grow(1)
							if a.CommandPalette.JustOpened {
								in.AutoFocus()
								a.CommandPalette.JustOpened = false
							}
							if a.CommandPalette.Query != prevQuery {
								a.CommandPalette.Selected = 0
							}
							if in.Submitted() && len(items) > 0 {
								chosen := items[a.CommandPalette.Selected]
								runItem = &chosen
							}
							components.Keycap(c, pal, "Esc", false)
						})

					// Filtered grouped results list.
					ui.Scroll(c.Key("cmd-palette-scroll")).Grow(1).FillWidth().Padding(6).Children(func() {
						ui.Column(c).FillWidth().Gap(2).Children(func() {
							if len(items) == 0 {
								ui.Box(c).FillWidth().Padding(28, 12).Center().Children(func() {
									ui.Text(c, a.t(c, "cmdPalette.empty")).FontSize(12).TextColor(pal.TextMuted)
								})
								return
							}
							lastGroup := ""
							for idx, it := range items {
								item := it
								if item.group != lastGroup {
									padTop := float32(6)
									if lastGroup == "" {
										padTop = 2
									}
									ui.Text(c, item.group).
										FontSize(11).
										FontWeight(500).
										TextColor(pal.TextMuted).
										Padding(padTop, 10, 3, 10).
										SingleLine()
									lastGroup = item.group
								}
								selected := idx == a.CommandPalette.Selected
								row := ui.ButtonBase(c.Key("cp-item-"+item.id)).
									FillWidth().
									Padding(8, 10).
									Radius(9).
									Justify(ui.SpaceBetween).
									AlignItems(ui.Center).
									Gap(10).
									Cursor(ui.CursorPointer).
									Label(item.label).
									Transition(components.HoverTransition)
								if row.Hovered() {
									a.CommandPalette.Selected = idx
									selected = true
								}
								if selected {
									row.Background(pal.SurfaceMuted)
								}
								components.ApplyPressScale(row, 0.99)
								row.Children(func() {
									ui.Row(c).Gap(9).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
										if item.hasProv {
											renderProviderIcon(c, item.provider, 14, pal)
										} else if item.icon != nil {
											icCol := pal.TextMuted
											if selected {
												icCol = pal.Text
											}
											ui.Icon(c, item.icon).FontSize(13).TextColor(icCol).Shrink(0)
										}
										ui.Text(c, item.label).
											FontSize(13).
											FontWeight(400).
											TextColor(pal.Text).
											SingleLine().
											Shrink(1).
											MinWidth(0)
										if item.subtitle != "" {
											ui.Text(c, item.subtitle).
												Font(pal.EffectiveMonoFont()).
												FontSize(11).
												TextColor(pal.TextMuted).
												SingleLine().
												Shrink(1).
												MinWidth(0)
										}
									})
									if item.shortcut != "" {
										components.Keycap(c, pal, item.shortcut, false)
									}
								})
								if row.Clicked() {
									chosen := item
									runItem = &chosen
								}
							}
						})
					})

					// Compact keyboard-hint footer (Arc UI style).
					ui.Row(c).
						FillWidth().
						Padding(8, 14).
						Background(pal.Stage).
						BorderWidth(1, 0, 0, 0).
						BorderColor(pal.BorderSubtle).
						AlignItems(ui.Center).
						Justify(ui.SpaceBetween).
						Shrink(0).
						Children(func() {
							ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
								ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
									components.Keycap(c, pal, "↑↓", false)
									ui.Text(c, a.t(c, "cmdPalette.hintNavigate")).FontSize(11).TextColor(pal.TextMuted).SingleLine()
								})
								ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
									components.Keycap(c, pal, "↵", false)
									ui.Text(c, a.t(c, "cmdPalette.hintRun")).FontSize(11).TextColor(pal.TextMuted).SingleLine()
								})
							})
							ui.Text(c, fmt.Sprintf("%d", len(items))).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.TextMuted).SingleLine()
						})
				})
		})

	if runItem == nil && len(items) > 0 && !c.FocusTakesText() && c.Shortcut(0, ui.KeyEnter) {
		chosen := items[a.CommandPalette.Selected]
		runItem = &chosen
	}

	if runItem != nil && runItem.run != nil {
		fn := runItem.run
		a.closeCommandPalette()
		fn(c)
	}
}
