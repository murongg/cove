package coveui

import (
	"fmt"
	"strings"

	"cove/internal/agent"
	"cove/internal/components"
	"cove/internal/config"
	"cove/internal/i18n"

	"github.com/egoist/mygo/ui"
)

const (
	settingsSecGeneral       = 0
	settingsSecAppearance    = 1
	settingsSecAgents        = 2
	settingsSecWorktrees     = 3
	settingsSecNotifications = 4
)

func (a *App) closeSettings() {
	a.ShowSettings = false
	a.LangPicker.Open = false
	a.closeFontPicker()
	a.closeModelPicker()
	if a.Win != nil && strings.TrimSpace(a.WorkspaceName) != "" {
		a.Win.SetTitle(strings.TrimSpace(a.WorkspaceName))
	}
	a.savePreferences()
}

func (a *App) renderSettingsPage(c *ui.Context, pal components.Palette) ui.Rect {
	focusSearch := false

	bar := c.TitleBar()
	topH := max(float32(40), bar.Height)
	padL := float32(12)
	if bar.Left > 0 {
		padL = bar.Left + 8
	}

	// Full-height split layout matching native macOS System Settings & Cove's
	// main workspace: the left navigation rail extends seamlessly behind the
	// traffic lights while the right content pane stays open and borderless.
	root := ui.Row(c).Fill().Background(pal.Background).Font(pal.EffectiveUIFont()).FontWeight(300).AlignItems(ui.Stretch)
	winBounds := root.Bounds()
	root.Children(func() {
		// Left navigation sidebar (full window height, seamless under traffic lights).
		ui.Column(c).
			Width(240).
			FillHeight().
			BorderWidth(0, 1, 0, 0).
			BorderColor(pal.BorderSubtle).
			Background(pal.Stage).
			Shrink(0).
			Children(func() {
				// Top 40px draggable chrome bar aligned with macOS traffic lights.
				ui.Row(c).
					Height(topH).
					FillWidth().
					Padding(0, 10, 0, padL).
					AlignItems(ui.Center).
					Gap(6).
					DragWindow().
					Shrink(0).
					Children(func() {
						backBtn := ui.ButtonBase(c.Key("settings-back")).
							Padding(4, 8, 4, 6).
							Radius(7).
							AlignItems(ui.Center).
							Gap(6).
							Cursor(ui.CursorPointer).
							Label(a.t(c, "settings.back"))
						if backBtn.Hovered() {
							backBtn.Background(pal.SurfaceHover)
						}
						backBtn.Children(func() {
							ui.Icon(c, icons.arrowLeft).FontSize(13).TextColor(pal.TextMuted)
							ui.Text(c, a.t(c, "settings.title")).FontSize(13).FontWeight(600).TextColor(pal.Text).SingleLine()
						})
						if backBtn.Clicked() {
							a.closeSettings()
						}
					})

				// Compact sidebar search input with ⌘K hint (matches main sidebar rhythm).
				ui.Box(c).FillWidth().Padding(8, 12, 8, 12).Shrink(0).Children(func() {
					ui.Row(c).
						FillWidth().
						Padding(6, 9).
						Gap(6).
						Radius(9).
						Background(pal.Surface).
						Border(1, pal.Border).
						AlignItems(ui.Center).
						Children(func() {
							ui.Icon(c, icons.search).FontSize(12).TextColor(pal.TextMuted)
							searchIn := ui.TextInputBase(c.Key("settings-search"), &a.SettingsSearch).
								Placeholder(a.t(c, "settings.searchPlaceholder")).
								PlaceholderColor(pal.TextMuted).
								FontSize(12).
								TextColor(pal.Text).
								Grow(1)
							if focusSearch {
								searchIn.Focus()
							}
							components.Keycap(c, pal, "⌘K", false)
						})
				})

				// Section navigation items.
				ui.Column(c).FillWidth().Padding(4, 10, 12, 10).Gap(2).Children(func() {
					type navDef struct {
						id   int
						key  string
						icon *ui.SVG
					}
					items := []navDef{
						{settingsSecGeneral, "settings.nav.general", icons.sliders},
						{settingsSecAppearance, "settings.nav.appearance", icons.paletteIcon},
						{settingsSecAgents, "settings.nav.agents", icons.terminal},
						{settingsSecWorktrees, "settings.nav.worktrees", icons.branch},
						{settingsSecNotifications, "settings.nav.notifications", icons.bell},
					}
					for _, it := range items {
						active := a.SettingsSearch == "" && a.SettingsSection == it.id
						if components.NavItem(c, pal, it.key, it.icon, a.t(c, it.key), active) {
							a.SettingsSection = it.id
							a.SettingsSearch = ""
							a.LangPicker.Open = false
							a.closeFontPicker()
							a.closeModelPicker()
						}
					}
				})
			})

		// Right scrollable settings content with a clean borderless top drag region.
		ui.Column(c).Grow(1).FillHeight().Background(pal.Background).Children(func() {
			ui.Box(c).FillWidth().Height(topH).DragWindow().Shrink(0)

			ui.Scroll(c.Key("settings-scroll")).Grow(1).FillWidth().Padding(6, 44, 32, 44).Children(func() {
				ui.Column(c).FillWidth().AlignItems(ui.Center).Children(func() {
					ui.Column(c).FillWidth().MaxWidth(720).Gap(32).Padding(0, 0, 32, 0).Children(func() {
						q := strings.ToLower(strings.TrimSpace(a.SettingsSearch))
						matchedAny := false

						showSec := func(sec int) bool {
							if q != "" {
								return true
							}
							// Match reference layout: General view shows General followed by
							// Appearance right below; other tabs focus their own section cleanly.
							if a.SettingsSection == settingsSecGeneral {
								return sec == settingsSecGeneral || sec == settingsSecAppearance
							}
							return a.SettingsSection == sec
						}

						if showSec(settingsSecGeneral) {
							if a.renderSettingsGeneral(c, pal, q) {
								matchedAny = true
							}
						}
						if showSec(settingsSecAppearance) {
							if a.renderSettingsAppearance(c, pal, q) {
								matchedAny = true
							}
						}
						if showSec(settingsSecAgents) {
							if a.renderSettingsAgents(c, pal, q) {
								matchedAny = true
							}
						}
						if showSec(settingsSecWorktrees) {
							if a.renderSettingsWorktrees(c, pal, q) {
								matchedAny = true
							}
						}
						if showSec(settingsSecNotifications) {
							if a.renderSettingsNotifications(c, pal, q) {
								matchedAny = true
							}
						}

						if !matchedAny && q != "" {
							ui.Column(c).FillWidth().Padding(40, 0).AlignItems(ui.Center).Children(func() {
								ui.Text(c, a.t(c, "settings.noResults")).FontSize(13).TextColor(pal.TextMuted)
							})
						}
					})
				})
			})
		})
	})
	return winBounds
}

func matchesQuery(q string, fields ...string) bool {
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

func renderSettingsSectionHeader(c *ui.Context, pal components.Palette, title, subtitle string) {
	ui.Column(c).FillWidth().Gap(4).Padding(0, 0, 6, 0).Children(func() {
		ui.Text(c, title).FontSize(14).FontWeight(600).TextColor(pal.Text)
		ui.Text(c, subtitle).FontSize(12).TextColor(pal.TextMuted)
	})
}

func (a *App) renderSettingsGeneral(c *ui.Context, pal components.Palette, q string) bool {
	nameTitle, nameDesc := a.t(c, "settings.general.workspaceName"), a.t(c, "settings.general.workspaceNameDesc")
	langTitle, langDesc := a.t(c, "settings.general.language"), a.t(c, "settings.general.languageDesc")
	edTitle, edDesc := a.t(c, "settings.general.editor"), a.t(c, "settings.general.editorDesc")
	updTitle := a.t(c, "settings.general.updates")
	updDesc := a.tf(c, "settings.general.updatesDesc", map[string]any{"version": a.currentAppVersion()})
	autoUpdTitle, autoUpdDesc := a.t(c, "settings.general.autoUpdate"), a.t(c, "settings.general.autoUpdateDesc")
	obTitle, obDesc := a.t(c, "settings.general.setupGuide"), a.t(c, "settings.general.setupGuideDesc")

	showName := matchesQuery(q, nameTitle, nameDesc)
	showLang := matchesQuery(q, langTitle, langDesc, "english", "中文", "简体", "繁體", "日本語", "한국어", "español", "français", "deutsch", "language", "locale")
	showEd := matchesQuery(q, edTitle, edDesc, "vscode", "cursor", "zed")
	showUpd := matchesQuery(q, updTitle, updDesc, "update", "version", "release", "更新", "版本")
	showAutoUpd := matchesQuery(q, autoUpdTitle, autoUpdDesc, "update", "auto", "更新")
	showOb := matchesQuery(q, obTitle, obDesc, "onboarding", "wizard")
	if !showName && !showLang && !showEd && !showUpd && !showAutoUpd && !showOb {
		return false
	}

	ui.Column(c.Key("sec-general")).FillWidth().Children(func() {
		renderSettingsSectionHeader(c, pal, a.t(c, "settings.nav.general"), a.t(c, "settings.general.subtitle"))

		if showName {
			components.SettingRow(c, pal, nameTitle, nameDesc, func() {
				ui.Box(c).Width(250).Children(func() {
					in := components.TextField(c, pal, "set-ws-name", &a.WorkspaceName, "Cove Workspace")
					if in.Submitted() {
						if a.Win != nil && strings.TrimSpace(a.WorkspaceName) != "" {
							a.Win.SetTitle(strings.TrimSpace(a.WorkspaceName))
						}
						a.savePreferences()
					}
				})
			})
		}

		if showLang {
			components.SettingRow(c, pal, langTitle, langDesc, func() {
				curLabel := a.t(c, "settings.general.langAuto") + " (" + i18n.NativeName(c.Locale()) + ")"
				if a.LocaleOverride != "" {
					curLabel = i18n.NativeName(a.LocaleOverride)
				}
				langTrig := ui.ButtonBase(c.Key("set-lang-trig")).
					MinWidth(188).
					Padding(7, 11).
					Radius(components.RadiusControl).
					Background(pal.Surface).
					Border(1, pal.Border).
					Justify(ui.SpaceBetween).
					AlignItems(ui.Center).
					Gap(10).
					Cursor(ui.CursorPointer).
					Label(langTitle + " " + curLabel)
				if a.LangPicker.Open {
					langTrig.BorderColor(pal.BorderStrong)
				} else if langTrig.Hovered() {
					langTrig.Background(pal.SurfaceHover)
				}
				langTrig.Transition(components.HoverTransition)
				components.ApplyPressScale(langTrig, 0.985)
				langTrig.Children(func() {
					ui.Text(c, curLabel).FontSize(12).FontWeight(500).TextColor(pal.Text).SingleLine()
					ui.Icon(c, icons.chevronD).FontSize(12).TextColor(pal.TextMuted)
				})
				if langTrig.Clicked() {
					a.closeFontPicker()
					a.closeModelPicker()
					a.LangPicker.Anchor = langTrig.Bounds()
					a.LangPicker.Open = !a.LangPicker.Open
				}
			})
		}

		if showEd {
			components.SettingRow(c, pal, edTitle, edDesc, func() {
				prev := a.ExternalEditor
				components.Segmented(c, pal, &a.ExternalEditor, false, "VS Code", "Cursor", "Zed")
				if a.ExternalEditor != prev {
					a.savePreferences()
				}
			})
		}

		if showUpd {
			components.SettingRow(c, pal, updTitle, updDesc, func() {
				switch a.Update.Phase {
				case UpdateReady:
					if components.PrimaryButton(c, pal, a.t(c, "update.restartAndUpdate"), icons.refresh) {
						a.ApplyStagedUpdate()
					}
				case UpdateAvailable:
					ver := ""
					if a.Update.Release != nil {
						ver = a.Update.Release.Version
					}
					if components.PrimaryButton(c, pal, a.tf(c, "update.sidebarPill", map[string]any{"version": ver}), icons.arrowDown) {
						a.Update.ModalOpen = true
					}
				case UpdateDownloading, UpdateVerifying:
					if components.SecondaryButton(c, pal, a.tf(c, "update.sidebarDownloading", map[string]any{"pct": a.updateProgressPct()}), nil) {
						a.Update.ModalOpen = true
					}
				default:
					if components.SecondaryButton(c, pal, a.t(c, "update.checkNow"), icons.refresh) {
						a.CheckForUpdates(true)
					}
				}
			})
		}

		if showAutoUpd {
			components.SettingRow(c, pal, autoUpdTitle, autoUpdDesc, func() {
				autoEnabled := !a.DisableAutoUpdate
				if components.Switch(c, pal, "set-auto-update", &autoEnabled, "Toggle "+autoUpdTitle) {
					a.DisableAutoUpdate = !autoEnabled
					a.savePreferences()
				}
			})
		}

		if showOb {
			components.SettingRow(c, pal, obTitle, obDesc, func() {
				if components.SecondaryButton(c, pal, a.t(c, "settings.general.reopenGuide"), nil) {
					a.ShowSettings = false
					a.OpenOnboarding()
				}
			})
		}
	})
	return true
}

func (a *App) renderSettingsAppearance(c *ui.Context, pal components.Palette, q string) bool {
	themeTitle, themeDesc := a.t(c, "settings.appearance.theme"), a.t(c, "settings.appearance.themeDesc")
	densTitle, densDesc := a.t(c, "settings.appearance.density"), a.t(c, "settings.appearance.densityDesc")
	diffTitle, diffDesc := a.t(c, "settings.appearance.diffLayout"), a.t(c, "settings.appearance.diffLayoutDesc")
	sizeTitle, sizeDesc := a.t(c, "settings.appearance.fontSize"), a.t(c, "settings.appearance.fontSizeDesc")
	uiFontTitle, uiFontDesc := a.t(c, "settings.appearance.uiFont"), a.t(c, "settings.appearance.uiFontDesc")
	monoFontTitle, monoFontDesc := a.t(c, "settings.appearance.monoFont"), a.t(c, "settings.appearance.monoFontDesc")

	showTheme := matchesQuery(q, themeTitle, themeDesc, "light", "dark", "system")
	showDens := matchesQuery(q, densTitle, densDesc, "compact", "comfortable")
	showDiff := matchesQuery(q, diffTitle, diffDesc, "unified", "split", "diff")
	showSize := matchesQuery(q, sizeTitle, sizeDesc, "font", "size", "zoom", "scale", "typography", "字号", "字体", "大小")
	showUIFont := matchesQuery(q, uiFontTitle, uiFontDesc, a.UIFont, "font", "family", "typeface", "interface", "sans", "字体")
	showMonoFont := matchesQuery(q, monoFontTitle, monoFontDesc, a.MonoFont, "font", "code", "mono", "monospace", "terminal", "代码", "等宽", "字体")
	if !showTheme && !showDens && !showDiff && !showSize && !showUIFont && !showMonoFont {
		return false
	}

	ui.Column(c.Key("sec-appearance")).FillWidth().Children(func() {
		renderSettingsSectionHeader(c, pal, a.t(c, "settings.nav.appearance"), a.t(c, "settings.appearance.subtitle"))

		if showTheme {
			components.SettingRow(c, pal, themeTitle, themeDesc, func() {
				// Map ThemeMode (0 System, 1 Light, 2 Dark) to visual order: Light | Dark | System.
				segIdx := 2
				switch a.ThemeMode {
				case 1:
					segIdx = 0
				case 2:
					segIdx = 1
				}
				prev := segIdx
				components.Segmented(c, pal, &segIdx, false,
					a.t(c, "settings.appearance.themeLight"),
					a.t(c, "settings.appearance.themeDark"),
					a.t(c, "settings.appearance.themeSystem"),
				)
				if segIdx != prev {
					switch segIdx {
					case 0:
						a.ThemeMode = 1
					case 1:
						a.ThemeMode = 2
					default:
						a.ThemeMode = 0
					}
					a.savePreferences()
				}
			})
		}

		if showDens {
			components.SettingRow(c, pal, densTitle, densDesc, func() {
				densIdx := 0
				if a.CompactDensity {
					densIdx = 1
				}
				prev := densIdx
				components.Segmented(c, pal, &densIdx, false,
					a.t(c, "settings.appearance.comfortable"),
					a.t(c, "settings.appearance.compact"),
				)
				if densIdx != prev {
					a.CompactDensity = densIdx == 1
					a.savePreferences()
				}
			})
		}

		if showDiff {
			components.SettingRow(c, pal, diffTitle, diffDesc, func() {
				prev := a.DiffLayout
				components.Segmented(c, pal, &a.DiffLayout, false, a.t(c, "diff.unified"), a.t(c, "diff.split"))
				if a.DiffLayout != prev {
					a.savePreferences()
				}
			})
		}

		if showSize {
			curSize := a.EffectiveFontSize()
			components.SettingRow(c, pal, sizeTitle, sizeDesc, func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					if curSize != config.DefaultFontSize {
						if components.GhostButton(c.Key("set-font-size-reset"), pal, a.t(c, "settings.appearance.fontSizeReset"), nil, pal.TextMuted, false) {
							a.ResetFontSize()
						}
					}
					ui.Row(c).
						Padding(2).
						Gap(2).
						Radius(components.RadiusControl).
						Background(pal.Surface).
						Border(1, pal.Border).
						AlignItems(ui.Center).
						Children(func() {
							canDec := curSize > config.MinFontSize
							decBtn := ui.ButtonBase(c.Key("set-font-size-dec")).
								Size(26, 26).
								Radius(7).
								Center().
								Label(a.t(c, "settings.appearance.fontSizeDecrease")).
								Disabled(!canDec)
							if canDec {
								decBtn.Cursor(ui.CursorPointer)
								if decBtn.Hovered() {
									decBtn.Background(pal.SurfaceHover)
								}
								decBtn.Transition(components.HoverTransition)
								components.ApplyPressScale(decBtn, 0.94)
							}
							decBtn.Children(func() {
								fg := pal.Text
								if !canDec {
									fg = pal.TextMuted.Alpha(0.45)
								}
								ui.Icon(c, icons.minus).FontSize(12).TextColor(fg)
							})
							if canDec && decBtn.Clicked() {
								a.AdjustFontSize(-1)
							}

							ui.Box(c).MinWidth(48).Center().Padding(0, 4).Children(func() {
								ui.Text(c, fmt.Sprintf("%d px", curSize)).
									Font(pal.EffectiveMonoFont()).
									FontSize(12).
									FontWeight(500).
									TextColor(pal.Text).
									SingleLine()
							})

							canInc := curSize < config.MaxFontSize
							incBtn := ui.ButtonBase(c.Key("set-font-size-inc")).
								Size(26, 26).
								Radius(7).
								Center().
								Label(a.t(c, "settings.appearance.fontSizeIncrease")).
								Disabled(!canInc)
							if canInc {
								incBtn.Cursor(ui.CursorPointer)
								if incBtn.Hovered() {
									incBtn.Background(pal.SurfaceHover)
								}
								incBtn.Transition(components.HoverTransition)
								components.ApplyPressScale(incBtn, 0.94)
							}
							incBtn.Children(func() {
								fg := pal.Text
								if !canInc {
									fg = pal.TextMuted.Alpha(0.45)
								}
								ui.Icon(c, icons.plus).FontSize(12).TextColor(fg)
							})
							if canInc && incBtn.Clicked() {
								a.AdjustFontSize(1)
							}
						})
				})
			})
		}

		if showUIFont {
			components.SettingRow(c, pal, uiFontTitle, uiFontDesc, func() {
				curLabel := a.UIFont
				if curLabel == "" {
					curLabel = a.t(c, "settings.appearance.fontDefault")
				}
				open := a.FontPicker.Open && !a.FontPicker.MonospacedOnly
				trig := ui.ButtonBase(c.Key("set-ui-font-trig")).
					MinWidth(216).
					MaxWidth(280).
					Padding(7, 11).
					Radius(components.RadiusControl).
					Background(pal.Surface).
					Border(1, pal.Border).
					Justify(ui.SpaceBetween).
					AlignItems(ui.Center).
					Gap(10).
					Cursor(ui.CursorPointer).
					Label(uiFontTitle + " " + curLabel)
				if open {
					trig.BorderColor(pal.BorderStrong)
				} else if trig.Hovered() {
					trig.Background(pal.SurfaceHover)
				}
				trig.Transition(components.HoverTransition)
				components.ApplyPressScale(trig, 0.985)
				trig.Children(func() {
					ui.Text(c, curLabel).
						Font(pal.EffectiveUIFont()).
						FontSize(12).
						FontWeight(500).
						TextColor(pal.Text).
						SingleLine().
						Grow(1).
						MinWidth(0)
					ui.Icon(c, icons.chevronD).FontSize(12).TextColor(pal.TextMuted)
				})
				if trig.Clicked() {
					a.openFontPicker(false, trig.Bounds())
				}
			})
		}

		if showMonoFont {
			components.SettingRow(c, pal, monoFontTitle, monoFontDesc, func() {
				curLabel := a.MonoFont
				if curLabel == "" {
					curLabel = a.t(c, "settings.appearance.fontDefault")
				}
				open := a.FontPicker.Open && a.FontPicker.MonospacedOnly
				trig := ui.ButtonBase(c.Key("set-mono-font-trig")).
					MinWidth(216).
					MaxWidth(280).
					Padding(7, 11).
					Radius(components.RadiusControl).
					Background(pal.Surface).
					Border(1, pal.Border).
					Justify(ui.SpaceBetween).
					AlignItems(ui.Center).
					Gap(10).
					Cursor(ui.CursorPointer).
					Label(monoFontTitle + " " + curLabel)
				if open {
					trig.BorderColor(pal.BorderStrong)
				} else if trig.Hovered() {
					trig.Background(pal.SurfaceHover)
				}
				trig.Transition(components.HoverTransition)
				components.ApplyPressScale(trig, 0.985)
				trig.Children(func() {
					ui.Text(c, curLabel).
						Font(pal.EffectiveMonoFont()).
						FontSize(12).
						FontWeight(500).
						TextColor(pal.Text).
						SingleLine().
						Grow(1).
						MinWidth(0)
					ui.Icon(c, icons.chevronD).FontSize(12).TextColor(pal.TextMuted)
				})
				if trig.Clicked() {
					a.openFontPicker(true, trig.Bounds())
				}
			})
		}

		if showSize || showUIFont || showMonoFont {
			ui.Box(c).FillWidth().Padding(14, 0, 0, 0).Children(func() {
				components.Inset(c.Key("settings-font-preview"), pal).Padding(12, 14).Gap(6).Children(func() {
					ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
						ui.Text(c, a.t(c, "settings.appearance.fontPreview")).FontSize(11).FontWeight(500).TextColor(pal.TextMuted).SingleLine()
						ui.Text(c, fmt.Sprintf("%d px", a.EffectiveFontSize())).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.TextMuted).SingleLine()
					})
					ui.Text(c, a.t(c, "settings.appearance.fontPreviewText")).
						Font(pal.EffectiveUIFont()).
						FontSize(13).
						TextColor(pal.Text)
					ui.Text(c, `git worktree add ~/.worktrees/feat/typography -b feat/typography`).
						Font(pal.EffectiveMonoFont()).
						FontSize(12).
						TextColor(pal.TextSecondary).
						SingleLine()
				})
			})
		}
	})
	return true
}

func (a *App) renderSettingsAgents(c *ui.Context, pal components.Palette, q string) bool {
	if a.Win != nil && !a.agentUpdateChecked {
		a.CheckAgentUpdates(false)
	}
	defaultModelLabel := a.t(c, "settings.agents.defaultModel")
	anyMatch := false
	for _, m := range availableModels {
		modelText, _, _ := a.settingsDefaultModelDisplay(c, pal, m.Provider)
		if matchesQuery(q, m.Name, m.CLI, a.t(c, m.DescKey), defaultModelLabel, modelText, "agent", "model", "default", "update", "version", "更新", "版本") {
			anyMatch = true
			break
		}
	}
	if !anyMatch {
		return false
	}

	availUpdates := a.availableAgentUpdates()
	checkingAny := a.isAnyAgentChecking()

	ui.Column(c.Key("sec-agents")).FillWidth().Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(12).Padding(0, 0, 6, 0).Children(func() {
			ui.Column(c).Gap(4).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, a.t(c, "settings.nav.agents")).FontSize(14).FontWeight(600).TextColor(pal.Text)
				ui.Text(c, a.t(c, "settings.agents.subtitle")).FontSize(12).TextColor(pal.TextMuted)
			})
			ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
				if len(availUpdates) >= 2 {
					if components.PrimaryButton(c.Key("agents-update-all"), pal, a.tf(c, "settings.agents.updateAll", map[string]any{"count": len(availUpdates)}), icons.arrowDown) {
						a.UpdateAllAgents()
					}
				}
				checkLabel := a.t(c, "settings.agents.checkUpdates")
				checkBtn := ui.ButtonBase(c.Key("agents-check-updates")).
					Padding(6, 11).
					Radius(components.RadiusControl).
					Background(pal.Surface).
					Border(1, pal.Border).
					Gap(6).
					AlignItems(ui.Center).
					Cursor(ui.CursorPointer).
					Shadow(0, 1, 2, 0, pal.ShadowSoft).
					Label(checkLabel)
				if !checkingAny && checkBtn.Hovered() {
					checkBtn.Background(pal.SurfaceMuted).BorderColor(pal.BorderStrong)
				}
				checkBtn.Transition(components.HoverTransition)
				if !checkingAny {
					components.ApplyPressScale(checkBtn, 0.975)
				}
				checkBtn.Children(func() {
					if checkingAny {
						ui.Spinner(c).FontSize(12).TextColor(pal.TextMuted)
						ui.Text(c, a.t(c, "settings.agents.checking")).FontSize(12).FontWeight(400).TextColor(pal.TextSecondary).SingleLine()
					} else {
						ui.Icon(c, icons.refresh).FontSize(13).TextColor(pal.TextMuted)
						ui.Text(c, checkLabel).FontSize(12).FontWeight(400).TextColor(pal.Text).SingleLine()
					}
				})
				if !checkingAny && checkBtn.Clicked() {
					a.CheckAgentUpdates(true)
				}
				if components.GhostButton(c.Key("agents-redetect"), pal, a.t(c, "settings.agents.redetect"), nil, pal.TextMuted, false) {
					a.RefreshCLIStatus()
					if a.Win != nil {
						a.refreshModelsForProviderAsync(ProviderAntigravity)
						a.refreshModelsForProviderAsync(ProviderCodex)
						a.refreshModelsForProviderAsync(ProviderOpenCode)
						a.refreshModelsForProviderAsync(ProviderHermes)
					}
				}
			})
		})

		for _, m := range availableModels {
			desc := a.t(c, m.DescKey)
			prov := m.Provider
			modelText, modelIcon, modelIconColor := a.settingsDefaultModelDisplay(c, pal, prov)
			if !matchesQuery(q, m.Name, m.CLI, desc, defaultModelLabel, modelText, "agent", "model", "default", "update", "version", "更新", "版本") {
				continue
			}
			known, installed := a.isCLIInstalled(prov)
			// A missing CLI appears off while its saved preference survives re-detection.
			enabled := installed && a.EnabledAgents[prov]
			pickerOpen := installed && a.ModelPicker.Open && a.ModelPicker.ForSettings && a.ModelPicker.Provider == prov
			updEntry := a.AgentUpdates[prov]

			ui.Column(c.Key("agent-row-"+string(prov))).
				FillWidth().
				Padding(11, 0).
				BorderWidth(0, 0, 1, 0).
				BorderColor(pal.BorderSubtle).
				Gap(8).
				Children(func() {
					// Row 1: Identity + inline version/update state on the left; contextual action + toggle on the right.
					ui.Row(c).
						FillWidth().
						AlignItems(ui.Center).
						Justify(ui.SpaceBetween).
						Gap(16).
						Children(func() {
							ui.Row(c).Gap(12).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
								ui.Box(c).
									Size(32, 32).
									Radius(9).
									Background(pal.Surface).
									Border(1, pal.BorderSubtle).
									Center().
									Shrink(0).
									Children(func() {
										renderProviderIcon(c, prov, 17, pal)
									})
								ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
									ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
										ui.Text(c, m.Name).FontSize(13).FontWeight(500).TextColor(pal.Text).SingleLine()
										ui.Box(c).Padding(1, 6).Radius(components.RadiusPill).Background(pal.SurfaceMuted).Border(1, pal.BorderSubtle).Shrink(0).Children(func() {
											ui.Text(c, m.CLI).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.TextMuted).SingleLine()
										})
										if installed {
											a.renderAgentInlineVersionMeta(c, pal, updEntry)
										}
									})
									ui.Text(c, desc).FontSize(12).TextColor(pal.TextMuted).SingleLine()
								})
							})
							ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
								if installed {
									a.renderAgentInlineUpdateControls(c, pal, m, known, updEntry)
								} else if known {
									components.Badge(c, pal.WarningBg, pal.Warning, a.t(c, "cli.missing"))
								}
								ui.Box(c.Key("agent-toggle")).Shrink(0).Disabled(!installed).Children(func() {
									if !components.Switch(c, pal, "sw-agent-"+string(prov), &enabled, "Toggle "+m.Name) {
										return
									}
									if !enabled && a.enabledAgentCount() <= 1 {
										c.Toast(a.t(c, "settings.agents.keepOne"))
										return
									}
									a.EnabledAgents[prov] = enabled
									a.savePreferences()
								})
							})
						})

					// Row 2: Default model selector (omitted for uninstalled CLIs to keep the list compact).
					if installed {
						ui.Row(c).
							FillWidth().
							Padding(0, 0, 0, 44).
							AlignItems(ui.Center).
							Justify(ui.SpaceBetween).
							Gap(16).
							Children(func() {
								ui.Text(c, defaultModelLabel).FontSize(12).TextColor(pal.TextSecondary).SingleLine()

								ui.Box(c.Key("agent-model-wrap-" + string(prov))).Shrink(0).Children(func() {
									modelTrig := ui.ButtonBase(c.Key("set-agent-model-"+string(prov))).
										MinWidth(204).
										MaxWidth(268).
										Padding(5, 10).
										Radius(components.RadiusControl).
										Background(pal.Surface).
										Border(1, pal.Border).
										Justify(ui.SpaceBetween).
										AlignItems(ui.Center).
										Gap(8).
										Cursor(ui.CursorPointer).
										Label(m.Name + " " + defaultModelLabel)
									if pickerOpen {
										modelTrig.BorderColor(pal.BorderStrong)
									} else if modelTrig.Hovered() {
										modelTrig.Background(pal.SurfaceHover)
									}
									modelTrig.Transition(components.HoverTransition)
									components.ApplyPressScale(modelTrig, 0.985)
									modelTrig.Children(func() {
										ui.Row(c).Gap(7).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
											renderBrandIcon(c, modelIcon, 13, modelIconColor)
											ui.Text(c, modelText).FontSize(12).FontWeight(500).TextColor(pal.Text).SingleLine().Grow(1).MinWidth(0)
										})
										ui.Icon(c, icons.chevronD).FontSize(12).TextColor(pal.TextMuted)
									})
									if modelTrig.Clicked() {
										a.openSettingsModelPicker(prov, modelTrig.Bounds())
									}
								})
							})

						a.renderSettingsAgentUpdateLogs(c, pal, prov, updEntry)
					}
				})
		}
	})
	return true
}

// renderAgentInlineVersionMeta draws compact version/method/status metadata
// right beside the CLI pill on row 1, avoiding a dedicated third row.
func (a *App) renderAgentInlineVersionMeta(c *ui.Context, pal components.Palette, entry *AgentUpdateEntry) {
	if entry == nil {
		return
	}
	methodLbl := agentInstallMethodLabel(entry.InstallMethod)

	switch entry.Phase {
	case AgentUpdateChecking:
		ui.Spinner(c).FontSize(10).TextColor(pal.TextMuted)
		ui.Text(c, a.t(c, "settings.agents.checking")).FontSize(11).TextColor(pal.TextMuted).SingleLine()

	case AgentUpdateAvailable:
		curV := formatAgentVersion(entry.CurrentVersion)
		latV := formatAgentVersion(entry.LatestVersion)
		trans := a.tf(c, "update.versionTransition", map[string]any{"current": curV, "latest": latV})
		ui.Box(c).Padding(1, 6).Radius(components.RadiusPill).Background(pal.SuccessBg).Shrink(0).Children(func() {
			ui.Text(c, trans).Font(pal.EffectiveMonoFont()).FontSize(11).FontWeight(500).TextColor(pal.Success).SingleLine()
		})
		if methodLbl != "" {
			ui.Text(c, methodLbl).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.TextMuted).SingleLine()
		}

	case AgentUpdateUpdating:
		ui.Spinner(c).FontSize(10).TextColor(pal.TextSecondary)
		ui.Text(c, a.t(c, "settings.agents.updating")).FontSize(11).TextColor(pal.TextSecondary).SingleLine()

	case AgentUpdateUpdated:
		ui.Icon(c, icons.check).FontSize(11).TextColor(pal.Success)
		ver := formatAgentVersion(entry.CurrentVersion)
		ui.Text(c, a.tf(c, "settings.agents.updatedTo", map[string]any{"version": ver})).
			FontSize(11).FontWeight(500).TextColor(pal.Success).SingleLine()

	case AgentUpdateUpToDate:
		meta := formatAgentVersion(entry.CurrentVersion)
		if methodLbl != "" && meta != "" {
			meta += " · " + methodLbl
		} else if methodLbl != "" {
			meta = methodLbl
		}
		if meta != "" {
			ui.Text(c, meta).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.TextMuted).SingleLine()
		}

	case AgentUpdateError:
		ui.Icon(c, icons.alertCircle).FontSize(11).TextColor(pal.Danger)
		ui.Text(c, a.t(c, "settings.agents.updateFailed")).FontSize(11).TextColor(pal.Danger).SingleLine()

	default:
		if entry.CurrentVersion != "" {
			meta := formatAgentVersion(entry.CurrentVersion)
			if methodLbl != "" {
				meta += " · " + methodLbl
			}
			ui.Text(c, meta).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.TextMuted).SingleLine()
		}
	}
}

// renderAgentInlineUpdateControls draws compact update actions (Update / Cancel
// / Retry / Check / Logs / Release Notes) right beside the enable toggle.
func (a *App) renderAgentInlineUpdateControls(c *ui.Context, pal components.Palette, m modelOption, known bool, entry *AgentUpdateEntry) {
	prov := m.Provider
	phase := AgentUpdateIdle
	if entry != nil {
		phase = entry.Phase
	}

	if entry != nil && len(entry.Logs) > 0 {
		logLbl := a.t(c, "settings.agents.showLogs")
		if entry.LogsOpen {
			logLbl = a.t(c, "settings.agents.hideLogs")
		}
		logBtn := ui.ButtonBase(c.Key("agent-upd-logs-toggle-"+string(prov))).
			Padding(3, 7).
			Radius(7).
			Cursor(ui.CursorPointer).
			Label(m.Name + " " + logLbl)
		if logBtn.Hovered() {
			logBtn.Background(pal.SurfaceHover)
		}
		logBtn.Transition(components.HoverTransition)
		logBtn.Children(func() {
			ui.Text(c, logLbl).FontSize(11).TextColor(pal.TextMuted).SingleLine()
		})
		if logBtn.Clicked() {
			entry.LogsOpen = !entry.LogsOpen
		}
	}

	if entry != nil && entry.ReleaseURL != "" && (phase == AgentUpdateAvailable || phase == AgentUpdateUpdated) {
		notesBtn := ui.ButtonBase(c.Key("agent-upd-notes-"+string(prov))).
			Size(24, 24).
			Radius(7).
			Center().
			Cursor(ui.CursorPointer).
			Label(a.tf(c, "settings.agents.releaseNotesLabel", map[string]any{"agent": m.Name}))
		if notesBtn.Hovered() {
			notesBtn.Background(pal.SurfaceHover)
		}
		notesBtn.Transition(components.HoverTransition)
		notesBtn.Children(func() {
			ui.Icon(c, icons.external).FontSize(12).TextColor(pal.TextMuted)
		})
		if notesBtn.Clicked() {
			a.openExternalURL(entry.ReleaseURL)
		}
	}

	switch phase {
	case AgentUpdateAvailable:
		updBtn := ui.ButtonBase(c.Key("agent-upd-run-"+string(prov))).
			Padding(4, 10).
			Radius(8).
			Background(pal.PrimaryBg).
			TextColor(pal.PrimaryText).
			Gap(5).
			AlignItems(ui.Center).
			Cursor(ui.CursorPointer).
			Shadow(0, 1, 2, 0, pal.ShadowSoft).
			Label(a.tf(c, "settings.agents.updateAgentLabel", map[string]any{"agent": m.Name}))
		if updBtn.Hovered() {
			updBtn.Background(pal.PrimaryBg.Alpha(0.88))
		}
		updBtn.Transition(components.HoverTransition)
		components.ApplyPressScale(updBtn, 0.97)
		updBtn.Children(func() {
			ui.Icon(c, icons.arrowDown).FontSize(11).TextColor(pal.PrimaryText)
			ui.Text(c, a.t(c, "settings.agents.updateNow")).FontSize(12).FontWeight(400).TextColor(pal.PrimaryText).SingleLine()
		})
		if updBtn.Clicked() {
			a.UpdateAgent(prov)
		}

	case AgentUpdateUpdating:
		cancelBtn := ui.ButtonBase(c.Key("agent-upd-cancel-"+string(prov))).
			Padding(4, 9).
			Radius(8).
			Background(pal.Surface).
			Border(1, pal.Border).
			AlignItems(ui.Center).
			Cursor(ui.CursorPointer).
			Label(a.tf(c, "settings.agents.cancelUpdateLabel", map[string]any{"agent": m.Name}))
		if cancelBtn.Hovered() {
			cancelBtn.Background(pal.SurfaceMuted).BorderColor(pal.BorderStrong)
		}
		cancelBtn.Transition(components.HoverTransition)
		cancelBtn.Children(func() {
			ui.Text(c, a.t(c, "rename.cancel")).FontSize(11).TextColor(pal.Text).SingleLine()
		})
		if cancelBtn.Clicked() {
			a.CancelAgentUpdate(prov)
		}

	case AgentUpdateError:
		retryBtn := ui.ButtonBase(c.Key("agent-upd-retry-"+string(prov))).
			Padding(4, 9).
			Radius(8).
			Background(pal.Surface).
			Border(1, pal.Border).
			Gap(4).
			AlignItems(ui.Center).
			Cursor(ui.CursorPointer).
			Label(a.tf(c, "settings.agents.retryAgentLabel", map[string]any{"agent": m.Name}))
		if retryBtn.Hovered() {
			retryBtn.Background(pal.SurfaceMuted).BorderColor(pal.BorderStrong)
		}
		retryBtn.Transition(components.HoverTransition)
		retryBtn.Children(func() {
			ui.Icon(c, icons.refresh).FontSize(11).TextColor(pal.TextMuted)
			ui.Text(c, a.t(c, "update.retry")).FontSize(11).TextColor(pal.Text).SingleLine()
		})
		if retryBtn.Clicked() {
			if entry != nil && entry.LatestVersion != "" && agent.IsNewerVersion(entry.CurrentVersion, entry.LatestVersion) {
				a.UpdateAgent(prov)
			} else {
				a.CheckAgentUpdate(prov, true)
			}
		}

	case AgentUpdateChecking:
		// Inline spinner already shown beside the CLI pill.

	case AgentUpdateUpToDate:
		components.Badge(c, pal.SuccessBg, pal.Success, a.t(c, "settings.agents.upToDate"))
		a.renderAgentCheckIconButton(c, pal, m)

	case AgentUpdateUpdated:
		a.renderAgentCheckIconButton(c, pal, m)

	default:
		if known {
			components.Badge(c, pal.SuccessBg, pal.Success, a.t(c, "cli.installed"))
		}
		a.renderAgentCheckIconButton(c, pal, m)
	}
}

func (a *App) renderAgentCheckIconButton(c *ui.Context, pal components.Palette, m modelOption) {
	prov := m.Provider
	chkBtn := ui.ButtonBase(c.Key("agent-upd-check-"+string(prov))).
		Size(24, 24).
		Radius(7).
		Center().
		Cursor(ui.CursorPointer).
		Label(a.tf(c, "settings.agents.checkAgentLabel", map[string]any{"agent": m.Name}))
	if chkBtn.Hovered() {
		chkBtn.Background(pal.SurfaceHover)
	}
	chkBtn.Transition(components.HoverTransition)
	chkBtn.Children(func() {
		ui.Icon(c, icons.refresh).FontSize(12).TextColor(pal.TextMuted)
	})
	if chkBtn.Clicked() {
		a.CheckAgentUpdate(prov, true)
	}
}

func (a *App) renderSettingsAgentUpdateLogs(c *ui.Context, pal components.Palette, prov Provider, entry *AgentUpdateEntry) {
	if entry == nil {
		return
	}
	showError := entry.Phase == AgentUpdateError && entry.ErrorMsg != ""
	showLogs := entry.LogsOpen && len(entry.Logs) > 0
	if !showError && !showLogs {
		return
	}
	ui.Box(c.Key("agent-upd-inset-wrap-"+string(prov))).FillWidth().Padding(0, 0, 0, 44).Children(func() {
		components.Inset(c.Key("agent-upd-inset-"+string(prov)), pal).FillWidth().Padding(7, 10).Children(func() {
			ui.Scroll(c.Key("agent-upd-log-scroll-" + string(prov))).MaxHeight(96).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Gap(2).Children(func() {
					if showError {
						ui.Text(c, entry.ErrorMsg).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.Danger)
					}
					if showLogs {
						for i, line := range entry.Logs {
							ui.Text(c.Key(fmt.Sprintf("log-%s-%d", prov, i)), line).
								Font(pal.EffectiveMonoFont()).
								FontSize(11).
								TextColor(pal.TextSecondary)
						}
					}
				})
			})
		})
	})
}

func (a *App) renderSettingsWorktrees(c *ui.Context, pal components.Palette, q string) bool {
	rootT, rootD := a.t(c, "settings.worktrees.root"), a.t(c, "settings.worktrees.rootDesc")
	baseT, baseD := a.t(c, "settings.worktrees.baseBranch"), a.t(c, "settings.worktrees.baseBranchDesc")
	setupT, setupD := a.t(c, "settings.worktrees.setupScript"), a.t(c, "settings.worktrees.setupScriptDesc")

	sRoot := matchesQuery(q, rootT, rootD, "worktree", "git")
	sBase := matchesQuery(q, baseT, baseD, "branch", "main")
	sSetup := matchesQuery(q, setupT, setupD, "setup.sh")
	if !sRoot && !sBase && !sSetup {
		return false
	}

	ui.Column(c.Key("sec-worktrees")).FillWidth().Children(func() {
		renderSettingsSectionHeader(c, pal, a.t(c, "settings.nav.worktrees"), a.t(c, "settings.worktrees.subtitle"))

		if sRoot {
			components.SettingRow(c, pal, rootT, rootD, func() {
				ui.Box(c).Width(250).Children(func() {
					if components.TextField(c, pal, "set-wt-root", &a.WorktreeRoot, "~/.worktrees").Submitted() {
						a.savePreferences()
					}
				})
			})
		}
		if sBase {
			components.SettingRow(c, pal, baseT, baseD, func() {
				ui.Box(c).Width(250).Children(func() {
					if components.TextField(c, pal, "set-base-branch", &a.DefaultBaseBranch, "main").Submitted() {
						a.savePreferences()
					}
				})
			})
		}
		if sSetup {
			components.SettingRow(c, pal, setupT, setupD, func() {
				if components.Switch(c, pal, "sw-setup", &a.RunSetupScript, setupT) {
					a.savePreferences()
				}
			})
		}
	})
	return true
}

func (a *App) claudeHookSnippet() string {
	baseURL := "http://127.0.0.1:" + a.HookPort
	if a.HookServer != nil {
		baseURL = a.HookServer.BaseURL()
	}
	return `{
  "hooks": {
    "PreToolUse": [{
      "hooks": [{
        "type": "command",
        "command": "curl -sS -X POST \"${COVE_HOOK_URL:-` + baseURL + `/hook/default}?wait=1\" -H 'Content-Type: application/json' -d @-"
      }]
    }],
    "Stop": [{
      "hooks": [{
        "type": "command",
        "command": "curl -sS -X POST \"${COVE_HOOK_URL:-` + baseURL + `/hook/default}\" -H 'Content-Type: application/json' -d '{\"event\":\"Stop\"}'"
      }]
    }]
  }
}`
}

func (a *App) renderSettingsNotifications(c *ui.Context, pal components.Palette, q string) bool {
	apT, apD := a.t(c, "settings.notifications.approval"), a.t(c, "settings.notifications.approvalDesc")
	cpT, cpD := a.t(c, "settings.notifications.complete"), a.t(c, "settings.notifications.completeDesc")
	ptT, ptD := a.t(c, "settings.notifications.hookPort"), a.t(c, "settings.notifications.hookPortDesc")
	hkT, hkD := a.t(c, "settings.notifications.hookSetup"), a.t(c, "settings.notifications.hookSetupDesc")

	sAp := matchesQuery(q, apT, apD, "approval", "hook")
	sCp := matchesQuery(q, cpT, cpD, "complete")
	sPt := matchesQuery(q, ptT, ptD, "port", "hook")
	sHk := matchesQuery(q, hkT, hkD, "hook", "claude", "json")
	if !sAp && !sCp && !sPt && !sHk {
		return false
	}

	ui.Column(c.Key("sec-notifications")).FillWidth().Children(func() {
		renderSettingsSectionHeader(c, pal, a.t(c, "settings.nav.notifications"), a.t(c, "settings.notifications.subtitle"))

		if sAp {
			components.SettingRow(c, pal, apT, apD, func() {
				if components.Switch(c, pal, "sw-notify-ap", &a.NotifyApproval, apT) {
					a.savePreferences()
				}
			})
		}
		if sCp {
			components.SettingRow(c, pal, cpT, cpD, func() {
				if components.Switch(c, pal, "sw-notify-cp", &a.NotifyComplete, cpT) {
					a.savePreferences()
				}
			})
		}
		if sPt {
			components.SettingRow(c, pal, ptT, ptD, func() {
				ui.Box(c).Width(140).Children(func() {
					if components.TextField(c, pal, "set-hook-port", &a.HookPort, "54912").Submitted() {
						a.savePreferences()
					}
				})
			})
		}
		if sHk {
			endpoint := "http://127.0.0.1:" + a.HookPort + "/hook/<thread-id>"
			if a.HookServer != nil {
				endpoint = a.HookServer.BaseURL() + "/hook/<thread-id>"
			}
			components.SettingRow(c, pal, hkT, hkD+"\n"+endpoint, func() {
				hookCopied := a.isCopied(c, "copy-hook-json")
				copyBtn := ui.ButtonBase(c.Key("copy-hook-json")).
					Padding(6, 11).
					Radius(components.RadiusControl).
					Background(pal.Surface).
					Border(1, pal.Border).
					Gap(6).
					AlignItems(ui.Center).
					Cursor(ui.CursorPointer).
					Shadow(0, 1, 2, 0, pal.ShadowSoft).
					Label(a.t(c, "settings.notifications.copyHookConfig")).
					Transition(components.StatusMorphTransition)
				if hookCopied {
					copyBtn.Background(pal.SuccessBg).BorderColor(pal.Success.Alpha(0.35))
				} else if copyBtn.Hovered() {
					copyBtn.Background(pal.SurfaceMuted).BorderColor(pal.BorderStrong)
				}
				components.ApplyPressScale(copyBtn, 0.97)
				copyBtn.Children(func() {
					ic := icons.copyIcon
					fg := pal.Text
					icCol := pal.TextMuted
					lbl := a.t(c, "settings.notifications.copyHookConfig")
					if hookCopied {
						ic = icons.check
						fg = pal.Success
						icCol = pal.Success
						lbl = a.t(c, "common.copied")
					}
					ui.Icon(c, ic).FontSize(13).TextColor(icCol).ContentTransition(ui.ContentTransition{})
					ui.Text(c, lbl).FontSize(12).FontWeight(400).TextColor(fg).SingleLine()
				})
				if copyBtn.Clicked() {
					c.WriteClipboard(a.claudeHookSnippet())
					a.markCopied(c, "copy-hook-json")
				}
			})
		}
	})
	return true
}
