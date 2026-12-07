package coveui

import (
	"cove/internal/components"
	"cove/internal/i18n"

	"github.com/egoist/mygo/ui"
)

func (a *App) enabledModels() []modelOption {
	var out []modelOption
	for _, m := range availableModels {
		if a.EnabledAgents[m.Provider] {
			out = append(out, m)
		}
	}
	if len(out) == 0 {
		return availableModels
	}
	return out
}

func (a *App) enabledAgentCount() int {
	n := 0
	for _, m := range availableModels {
		if a.canSelectAgent(m.Provider) {
			n++
		}
	}
	return n
}

func (a *App) completeOnboarding(c *ui.Context) {
	if a.enabledAgentCount() == 0 {
		// Finishing setup must still be possible when every Agent card is disabled.
		for _, m := range availableModels {
			if _, installed := a.isCLIInstalled(m.Provider); installed {
				c.Toast(a.t(c, "onboarding.selectAtLeastOne"))
				return
			}
		}
	}
	a.ShowOnboarding = false
	a.OnboardingStep = 0
	a.savePreferences()
}

func (a *App) renderOnboarding(c *ui.Context, pal components.Palette) {
	ui.Box(c).Fill().Background(pal.Stage).Font(pal.EffectiveUIFont()).FontWeight(300).Center().Padding(24).DragWindow().Children(func() {
		ui.Column(c).
			Width(520).
			Padding(28).
			Gap(22).
			Radius(components.RadiusSurface).
			Background(pal.Surface).
			Border(1, pal.Border).
			Shadow(0, 14, 36, 0, pal.ShadowSoft).
			Children(func() {
				// Top header: Cove mark + step pills + theme toggle.
				ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					ui.Row(c).Gap(9).AlignItems(ui.Center).Children(func() {
						ui.Image(c, icons.logo).Size(28, 28).Shrink(0)
						ui.Text(c, "Cove").FontSize(15).FontWeight(600).TextColor(pal.Text).SingleLine()
					})

					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						a.renderOnboardingSteps(c, pal)
						themeIcon := icons.moon
						if pal.Dark {
							themeIcon = icons.sun
						}
						if components.IconButton(c, pal, a.t(c, "tab.toggleThemeLabel"), themeIcon, false) {
							if pal.Dark {
								a.ThemeMode = 1
							} else {
								a.ThemeMode = 2
							}
						}
					})
				})

				if a.OnboardingStep == 0 {
					a.renderOnboardingLanguageStep(c, pal)
				} else {
					a.renderOnboardingAgentsStep(c, pal)
				}
			})
	})
}

func (a *App) renderOnboardingSteps(c *ui.Context, pal components.Palette) {
	steps := []string{
		"1 · " + a.t(c, "onboarding.stepLang"),
		"2 · " + a.t(c, "onboarding.stepAgents"),
	}
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		for i, lbl := range steps {
			active := a.OnboardingStep == i
			bg := pal.SurfaceMuted
			fg := pal.TextMuted
			if active {
				bg = pal.PrimaryBg
				fg = pal.PrimaryText
			}
			ui.Box(c.Key("ob-step-"+lbl)).
				Padding(3, 9).
				Radius(components.RadiusPill).
				Background(bg).
				Transition(components.HoverTransition).
				Children(func() {
					ui.Text(c, lbl).FontSize(11).FontWeight(500).TextColor(fg).SingleLine()
				})
		}
	})
}

func (a *App) renderOnboardingLanguageStep(c *ui.Context, pal components.Palette) {
	detected := i18n.NativeName(c.Locale())

	ui.Column(c).FillWidth().Gap(6).Children(func() {
		ui.Text(c, a.t(c, "onboarding.langTitle")).FontSize(18).FontWeight(600).TextColor(pal.Text)
		ui.Text(c, a.t(c, "onboarding.langSubtitle")).FontSize(12).TextColor(pal.TextMuted)
	})

	renderRadio := func(selected bool) {
		radio := ui.Box(c).Size(16, 16).Radius(components.RadiusPill).Center().Shrink(0)
		if selected {
			radio.Background(pal.PrimaryBg).Children(func() {
				ui.Box(c).Size(5, 5).Radius(components.RadiusPill).Background(pal.PrimaryText)
			})
		} else {
			radio.Border(1.5, pal.BorderStrong)
		}
	}

	ui.Column(c).FillWidth().Gap(10).Children(func() {
		// Full-width "Follow System" option.
		sysSelected := a.LocaleOverride == ""
		sysTitle := a.t(c, "onboarding.langSystem")
		sysCard := ui.ButtonBase(c.Key("ob-lang-Auto")).
			FillWidth().
			Padding(11, 14).
			Radius(13).
			Justify(ui.SpaceBetween).
			AlignItems(ui.Center).
			Gap(12).
			Cursor(ui.CursorPointer).
			Label(sysTitle)
		if sysSelected {
			sysCard.Background(pal.SurfaceMuted).Border(1.5, pal.Text)
		} else {
			sysCard.Background(pal.Surface).Border(1, pal.Border)
			if sysCard.Hovered() {
				sysCard.Background(pal.SurfaceHover).BorderColor(pal.BorderStrong)
			}
		}
		sysCard.Transition(components.HoverTransition)
		components.ApplyPressScale(sysCard, 0.985)
		sysCard.Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, sysTitle).FontSize(13).FontWeight(600).TextColor(pal.Text).SingleLine()
					ui.Box(c).Padding(1, 6).Radius(components.RadiusPill).Background(pal.Background).Border(1, pal.BorderSubtle).Children(func() {
						ui.Text(c, "Auto").Font(pal.EffectiveMonoFont()).FontSize(10).TextColor(pal.TextMuted).SingleLine()
					})
				})
				ui.Text(c, a.tf(c, "onboarding.langSystemDesc", map[string]any{"detected": detected})).FontSize(12).TextColor(pal.TextMuted)
			})
			renderRadio(sysSelected)
		})
		if sysCard.Clicked() {
			a.SetLocale("")
		}

		// Compact 2-column grid of all bundled display languages.
		locales := i18n.AllLocales()
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			for i := 0; i < len(locales); i += 2 {
				ui.Row(c).FillWidth().Gap(8).Children(func() {
					for j := i; j < i+2 && j < len(locales); j++ {
						loc := locales[j]
						selected := a.LocaleOverride == loc.Tag
						card := ui.ButtonBase(c.Key("ob-lang-"+loc.Tag)).
							Grow(1).
							MinWidth(0).
							Padding(10, 12).
							Radius(12).
							Justify(ui.SpaceBetween).
							AlignItems(ui.Center).
							Gap(8).
							Cursor(ui.CursorPointer).
							Label(loc.NativeName)
						if selected {
							card.Background(pal.SurfaceMuted).Border(1.5, pal.Text)
						} else {
							card.Background(pal.Surface).Border(1, pal.Border)
							if card.Hovered() {
								card.Background(pal.SurfaceHover).BorderColor(pal.BorderStrong)
							}
						}
						card.Transition(components.HoverTransition)
						components.ApplyPressScale(card, 0.985)
						card.Children(func() {
							ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
								ui.Text(c, loc.NativeName).FontSize(13).FontWeight(600).TextColor(pal.Text).SingleLine()
								ui.Text(c, loc.Tag).Font(pal.EffectiveMonoFont()).FontSize(10).TextColor(pal.TextMuted).SingleLine()
							})
							renderRadio(selected)
						})
						if card.Clicked() {
							a.SetLocale(loc.Tag)
						}
					}
				})
			}
		})
	})

	ui.Row(c).FillWidth().Justify(ui.End).Padding(4, 0, 0, 0).Children(func() {
		if components.PrimaryButton(c, pal, a.t(c, "onboarding.continue"), icons.arrowRight) {
			a.OnboardingStep = 1
		}
	})
}

func (a *App) renderOnboardingAgentsStep(c *ui.Context, pal components.Palette) {
	selectedCount := a.enabledAgentCount()

	ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(10).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
			ui.Text(c, a.t(c, "onboarding.agentsTitle")).FontSize(18).FontWeight(600).TextColor(pal.Text)
			ui.Text(c, a.t(c, "onboarding.agentsSubtitle")).FontSize(12).TextColor(pal.TextMuted)
		})
		components.Badge(c, pal.SurfaceMuted, pal.TextSecondary, a.tf(c, "onboarding.selectedCount", map[string]any{"count": selectedCount}))
	})

	ui.Column(c).FillWidth().Gap(10).Children(func() {
		for _, m := range availableModels {
			known, installed := a.isCLIInstalled(m.Provider)
			checked := installed && a.EnabledAgents[m.Provider]
			card := ui.ButtonBase(c.Key("ob-agent-"+string(m.Provider))).
				FillWidth().
				Padding(13, 15).
				Radius(14).
				Justify(ui.SpaceBetween).
				AlignItems(ui.Center).
				Gap(12).
				Disabled(!installed).
				DimDisabled(false).
				Label(m.Name)
			if installed {
				card.Cursor(ui.CursorPointer)
			}
			if checked {
				card.Background(pal.SurfaceMuted).Border(1.5, pal.Text)
			} else {
				card.Background(pal.Surface).Border(1, pal.Border)
				if card.Hovered() {
					card.Background(pal.SurfaceHover).BorderColor(pal.BorderStrong)
				}
			}
			card.Transition(components.HoverTransition)
			components.ApplyPressScale(card, 0.985)
			card.Children(func() {
				ui.Row(c).Gap(12).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
					ui.Box(c).
						Size(34, 34).
						Radius(10).
						Background(pal.Background).
						Border(1, pal.BorderSubtle).
						Center().
						Shrink(0).
						Children(func() {
							renderProviderIcon(c, m.Provider, 18, pal)
						})

					ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
						ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
							ui.Text(c, m.Name).FontSize(13).FontWeight(600).TextColor(pal.Text).SingleLine()
							ui.Box(c).Padding(1, 6).Radius(components.RadiusPill).Background(pal.Background).Border(1, pal.BorderSubtle).Children(func() {
								ui.Text(c, m.CLI).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.TextMuted).SingleLine()
							})
							if known {
								if installed {
									components.Badge(c, pal.SuccessBg, pal.Success, a.t(c, "cli.installed"))
								} else {
									components.Badge(c, pal.WarningBg, pal.Warning, a.t(c, "cli.missing"))
								}
							}
						})
						ui.Text(c, a.t(c, m.DescKey)).FontSize(12).TextColor(pal.TextMuted)
					})
				})

				// Multi-select monochrome checkbox.
				chk := ui.Box(c).Size(20, 20).Radius(6).Center().Shrink(0)
				if !installed {
					chk.Opacity(0.5)
				}
				if checked {
					chk.Background(pal.PrimaryBg).Children(func() {
						ui.Icon(c, icons.check).FontSize(12).TextColor(pal.PrimaryText)
					})
				} else {
					chk.Border(1.5, pal.BorderStrong)
				}
			})
			if card.Clicked() {
				a.EnabledAgents[m.Provider] = !checked
			}
		}
	})

	ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Padding(4, 0, 0, 0).Children(func() {
		if components.SecondaryButton(c, pal, a.t(c, "onboarding.back"), icons.arrowLeft) {
			a.OnboardingStep = 0
		}
		finishLabel := a.tf(c, "onboarding.finish", map[string]any{"count": selectedCount})
		if components.PrimaryButton(c, pal, finishLabel, icons.arrowRight) {
			a.completeOnboarding(c)
		}
	})
}
