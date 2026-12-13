package coveui

import (
	"cove/internal/agent"
	"cove/internal/components"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) selectedAgentProvider() modelOption {
	if a.selectedAgent != nil {
		prov := a.selectedAgent.Get()
		for _, opt := range availableModels {
			if opt.Provider == prov {
				return opt
			}
		}
	}
	return availableModels[0]
}

func (a *App) ensureSelectedAgent() *ui.Signal[Provider] {
	if a.selectedAgent == nil {
		a.selectedAgent = ui.NewSignal(a.preferredAgent(a.selectableAgents()).Provider)
	}
	return a.selectedAgent
}

func (a *App) renderAgents(p components.Palette) {
	selected := a.ensureSelectedAgent()
	collapsed := a.ensureAgentsCollapsed()
	bar := ui.Current().TitleBar()
	toggle := func() {
		label := a.t("tab.toggleSidebarLabel")
		components.IconButton(p, label, icons.panelLeft, false).Key("agents-toggle").Tooltip(label).OnClick(func() { collapsed.Set(!collapsed.Peek()) })
	}
	contentHeader := panelContentHeader(p, collapsed)
	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Show(func() bool { return !collapsed.Get() }, func() {
			ui.Column().Key("agents-sidebar").Style(
				s.Width(226), s.NoShrink(true), s.Height(s.Fill), s.Background(p.Stage),
				components.SidePanelLeftTransition,
			).Children(func() {
				// Match the workspace sidebar's 40px top strip so macOS traffic lights
				// stay vertically centered with breathing room and no cramped title text.
				ui.Row().DragWindow().Style(
					s.Height(func() s.Length { return s.Px(max(panelHeaderHeight, bar.Get().Height)) }),
					s.Padding(func() s.Edges { return s.Pad(0, 8, 0, workspaceTitleInset(bar.Get())) }),
					s.Align(s.Center), s.Gap(6), s.NoShrink(true),
				).Children(func() {
					ui.Show(func() bool { return bar.Get().Left == 0 }, func() {
						ui.Image(icons.logo).Style(s.Width(20), s.Height(20), s.NoShrink(true))
						ui.Text("Cove").Style(s.FontSize(14), s.FontWeight(components.WeightMedium), s.LetterSpacing(components.TrackingHeading), s.TextColor(p.Text), s.SingleLine(true))
					})
					ui.Box().Style(s.Grow(1))
					toggle()
				})
				ui.Column().Key("agents-sidebar-content").Style(
					s.Width(s.Fill), s.Grow(1), s.MinHeight(0),
					s.Background(p.Background), s.Radius(14, 0, 0, 0),
					s.BorderWidth(1, 1, 0, 1), s.BorderColor(p.BorderSubtle),
				).Children(func() {
					ui.Text(a.t("agents.title")).Style(
						s.FontSize(15), s.FontWeight(components.WeightMedium), s.LetterSpacing(components.TrackingHeading),
						s.TextColor(p.Text), s.SingleLine(true), s.Padding(14, 14, 2, 22), s.NoShrink(true),
					)
					ui.ScrollView().Key("agents-nav").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(8, 10, 16, 10), s.Gap(3)).Children(func() {
						ui.Dynamic(func() {
							a.sig.settingsRev.Get()
							current := a.selectedAgentProvider()
							for _, item := range availableModels {
								opt := item
								active := current.Provider == opt.Provider
								known, installed := a.isCLIInstalled(opt.Provider)
								upd := a.AgentUpdates[opt.Provider]
								hasUpdate := upd != nil && upd.Phase == AgentUpdateAvailable
								btn := ui.ButtonBase().Key("agent-"+string(opt.Provider)).Label(opt.Label).Tooltip(opt.Label).Style(
									s.Width(s.Fill), s.Height(36), s.Padding(0, 12), s.Align(s.Center), s.Gap(10), s.Radius(9),
									s.Cursor(s.CursorPointer), s.Focused(s.Background(p.SurfaceActive)),
									components.PressScale(0.99), components.HoverTransition,
								).OnClick(func() {
									a.closeModelPicker()
									selected.Set(opt.Provider)
								})
								if active {
									btn.Style(s.Background(p.SurfaceActive), s.Hover(s.Background(p.SurfaceActive)))
								} else {
									btn.Style(s.Hover(s.Background(p.SurfaceHover)))
								}
								btn.Children(func() {
									renderProviderIcon(opt.Provider, 16, p)
									w := components.WeightRegular
									fg := p.Text
									if active {
										w = components.WeightMedium
									} else if known && !installed {
										fg = p.TextSecondary
									}
									ui.Text(opt.Label).Style(s.TextColor(fg), s.FontSize(13), s.FontWeight(w), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
									if hasUpdate {
										ui.Box().Style(s.Width(6), s.Height(6), s.Radius(components.RadiusPill), s.Background(p.Success), s.NoShrink(true))
									}
								})
							}
						})
					})
				})
			})
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
			ui.Row().DragWindow().Style(contentHeader).Children(func() {
				ui.Show(collapsed.Get, toggle)
				ui.Dynamic(func() {
					if collapsed.Get() {
						ui.Icon(icons.brain).Style(s.FontSize(15), s.TextColor(p.TextSecondary), s.NoShrink(true))
						ui.Text(a.t("agents.title")).Style(s.FontSize(13), s.FontWeight(components.WeightMedium), s.TextColor(p.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
					} else {
						opt := a.selectedAgentProvider()
						renderProviderIcon(opt.Provider, 15, p)
						ui.Text(opt.Label).Style(s.FontSize(13), s.FontWeight(components.WeightMedium), s.TextColor(p.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
					}
				})
				ui.Dynamic(func() {
					a.sig.settingsRev.Get()
					if avail := a.availableAgentUpdates(); len(avail) >= 2 {
						components.PrimaryButton(p, a.tf("settings.agents.updateAll", map[string]any{"count": len(avail)}), icons.arrowDown).
							Key("agents-update-all").
							OnClick(func() { a.UpdateAllAgents() })
					}
				})
				components.GhostButton(p, a.t("settings.agents.redetect"), icons.refresh, p.TextSecondary, false).Key("agents-redetect").OnClick(func() {
					a.RefreshCLIStatus()
					a.markSettings()
				})
				components.GhostButton(p, a.t("inbox.workspace"), icons.arrowLeft, p.TextSecondary, false).Key("agents-workspace").OnClick(func() { a.setActivePage("") })
			})
			ui.ScrollView().Key("agents-profile-scroll").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(32, 24), s.Align(s.Center)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.MaxWidth(720), s.Gap(16)).Children(func() {
					ui.Dynamic(func() {
						a.sig.settingsRev.Get()
						a.sig.overlayRev.Get()
						a.renderAgentProfile(p, a.selectedAgentProvider())
					})
				})
			})
		})
	})
}

func (a *App) renderAgentProfile(p components.Palette, opt modelOption) {
	prov := opt.Provider
	known, installed := a.isCLIInstalled(prov)
	inWSL := a.CLIStatus[agent.Provider(prov)].InWSL()
	updEntry := a.AgentUpdates[prov]

	// Hero heading + primary quick-start action.
	ui.Row().Style(s.Width(s.Fill), s.Gap(14), s.Align(s.Center)).Children(func() {
		ui.Box().Style(
			s.Width(48), s.Height(48), s.NoShrink(true),
			s.Align(s.Center), s.Justify(s.Center),
			s.Background(p.Surface), s.Radius(14),
			s.BorderWidth(1), s.BorderColor(p.Border),
		).Children(func() {
			renderProviderIcon(prov, 24, p)
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			ui.Text(opt.Label).Tooltip(opt.Label).Style(s.Width(s.Fill), s.FontSize(18), s.FontWeight(components.WeightMedium), s.TextColor(p.Text), s.SingleLine(true))
			ui.Text(a.t(opt.DescKey)).Style(s.FontSize(12), s.TextColor(p.TextSecondary), s.SingleLine(true), s.MinWidth(0))
		})
		components.PrimaryButton(p, a.t("chat.tuiNewSession"), icons.plus).Key("agent-new-session").Disabled(!a.canSelectAgent(prov)).OnClick(func() {
			tab := a.openBlankTabInMode(a.focusedPane(), NewSessionQuick)
			tab.NewProvider = prov
			tab.NewModelID = a.defaultModelIDFor(prov)
			tab.NewEffort = a.defaultEffortFor(prov)
			tab.NewMode = a.defaultModeFor(prov)
			a.activePage = ""
			a.Sync()
		})
	})

	components.Divider(p)

	// CLI status, version/auth metadata, install/update actions, and enable toggle.
	ui.Column().Key("agent-cli-section-"+string(prov)).Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12)).Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Box().Style(s.Padding(2, 8), s.Radius(components.RadiusPill), s.Background(p.SurfaceMuted), s.BorderWidth(1), s.BorderColor(p.BorderSubtle), s.NoShrink(true)).Children(func() {
					ui.Text(opt.CLI).Style(s.Font(p.EffectiveMonoFont()), s.FontSize(12), s.TextColor(p.Text), s.SingleLine(true))
				})
				if installed && !inWSL {
					a.renderAgentInlineVersionMeta(p, updEntry)
					if auth, ok := a.CLIAuth[agent.Provider(prov)]; ok {
						switch auth.State {
						case agent.AuthStateAuthenticated:
							components.Badge(p.SuccessBg, p.Success, a.t("settings.agents.authReady"))
						case agent.AuthStateUnauthenticated:
							components.Badge(p.WarningBg, p.Warning, a.t("settings.agents.authMissing"))
						}
					}
				} else if !installed && !inWSL && known {
					a.renderAgentInlineInstallMeta(p, updEntry)
				}
			})
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				if inWSL {
					components.Badge(p.SuccessBg, p.Success, a.t("cli.installed"))
				} else if installed {
					a.renderAgentInlineUpdateControls(p, opt, known, updEntry)
				} else if known {
					a.renderAgentInlineInstallControls(p, opt, updEntry)
				}
				a.renderAgentToggle(p, opt)
			})
		})
		if !inWSL {
			a.renderSettingsAgentUpdateLogs(p, prov, updEntry)
		}
	})

	// Default model selector (live interactive popover matching Settings -> Agents).
	if installed {
		components.Divider(p)
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(16)).Children(func() {
			ui.Text(a.t("settings.agents.defaultModel")).Style(s.FontSize(13), s.FontWeight(components.WeightMedium), s.TextColor(p.Text), s.NoShrink(true))
			a.renderAgentModelPickerButton(p, opt)
		})
	}

	// Per-agent quota tracking toggle, status, refresh, and live reading.
	if agent.SupportsQuota(agent.Provider(prov)) && (installed || a.quota.tracked[prov]) {
		components.Divider(p)
		a.renderAgentQuotaSection(p, opt, installed, 0, true)
	}
}
