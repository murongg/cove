package coveui

import (
	"strconv"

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
	toggle := func() {
		label := a.t("tab.toggleSidebarLabel")
		components.IconButton(p, label, icons.panelLeft, false).Key("agents-toggle").Tooltip(label).OnClick(func() { collapsed.Set(!collapsed.Peek()) })
	}
	contentHeader := panelContentHeader(p, collapsed)
	renderSidebar := func() {
		ui.Column().Key("agents-sidebar").Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Stage),
			components.SidePanelLeftTransition,
		).Children(func() {
			a.renderSidebarTitleBar(p, "agents-toggle", func() { collapsed.Set(!collapsed.Peek()) })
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
						a.renderAgentsSidebarList(p, selected)
					})
				})
			})
		})
	}
	renderContent := func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Row().DragWindow().Style(contentHeader).Children(func() {
				ui.Show(collapsed.Get, func() {
					toggle()
					a.renderNavHistoryButtons(p)
					ui.Icon(icons.brain).Style(s.FontSize(15), s.TextColor(p.TextSecondary), s.NoShrink(true))
					ui.Text(a.t("agents.title")).Style(s.FontSize(13), s.FontWeight(components.WeightMedium), s.TextColor(p.Text), s.SingleLine(true), s.MinWidth(0))
				})
				ui.Box().Style(s.Grow(1))
				ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Wrap(true), s.Justify(s.End)).Children(func() {
					ui.Dynamic(func() {
						a.sig.settingsRev.Get()
						if avail := a.availableAgentUpdates(); len(avail) >= 2 {
							components.PrimaryButton(p, a.tf("settings.agents.updateAll", map[string]any{"count": len(avail)}), icons.arrowDown).
								Key("agents-update-all").
								OnClick(func() { a.UpdateAllAgents() })
						}
						checkingAny := a.isAnyAgentChecking()
						if checkingAny {
							ui.Row().Key("agents-checking").Style(s.Padding(4, 8), s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
								ui.Spinner().Style(s.FontSize(12), s.TextColor(p.TextMuted))
								ui.Text(a.t("settings.agents.checking")).Style(s.FontSize(12), s.TextColor(p.TextSecondary), s.SingleLine(true))
							})
						} else {
							components.GhostButton(p, a.t("settings.agents.checkUpdates"), icons.refresh, p.TextSecondary, false).Key("agents-check-updates").OnClick(func() {
								a.CheckAgentUpdates(true)
							})
						}
					})
					components.GhostButton(p, a.t("settings.agents.redetect"), nil, p.TextSecondary, false).Key("agents-redetect").OnClick(func() {
						a.RefreshCLIStatus()
						a.markSettings()
					})
				})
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
	}
	a.renderResizableSidebarLayout(collapsed, renderSidebar, renderContent)
}

func (a *App) renderAgentsSidebarList(p components.Palette, selected *ui.Signal[Provider]) {
	current := a.selectedAgentProvider()

	renderSectionHeader := func(key, label string, count int) {
		ui.Row().Key(key).Style(s.Width(s.Fill), s.Padding(6, 12, 4, 12), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Text(label).Style(s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(p.TextMuted), s.SingleLine(true))
			ui.Text(strconv.Itoa(count)).Style(s.FontSize(11), s.TextColor(p.TextMuted), s.FontFeatures(components.TabularNums), s.NoShrink(true))
		})
	}

	renderItem := func(opt modelOption, known, installed bool) {
		active := current.Provider == opt.Provider
		upd := a.AgentUpdates[opt.Provider]
		hasUpdate := upd != nil && upd.Phase == AgentUpdateAvailable
		missing := known && !installed
		disabled := installed && !a.EnabledAgents[opt.Provider]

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
			iconOpacity := float32(1)
			if missing {
				iconOpacity = 0.42
			} else if disabled {
				iconOpacity = 0.65
			}
			ui.Box().Style(s.Opacity(iconOpacity), s.NoShrink(true)).Children(func() {
				renderProviderIcon(opt.Provider, 16, p)
			})
			w := components.WeightRegular
			fg := p.Text
			if active {
				w = components.WeightMedium
				if missing {
					fg = p.TextSecondary
				}
			} else if missing {
				fg = p.TextMuted
			} else if disabled {
				fg = p.TextSecondary
			}
			ui.Text(opt.Label).Style(s.TextColor(fg), s.FontSize(13), s.FontWeight(w), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			if hasUpdate {
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(components.RadiusPill), s.Background(p.Success), s.NoShrink(true))
			}
		})
	}

	// Keep the flat list until initial CLI detection completes to avoid reordering flash.
	if a.CLIStatus == nil {
		for _, opt := range availableModels {
			renderItem(opt, false, false)
		}
		return
	}

	var installedList, missingList []modelOption
	for _, opt := range availableModels {
		if _, ok := a.isCLIInstalled(opt.Provider); ok {
			installedList = append(installedList, opt)
		} else {
			missingList = append(missingList, opt)
		}
	}

	if len(installedList) > 0 {
		renderSectionHeader("agents-sec-installed", a.t("cli.installed"), len(installedList))
		for _, opt := range installedList {
			renderItem(opt, true, true)
		}
	}
	if len(installedList) > 0 && len(missingList) > 0 {
		ui.Box().Key("agents-sec-divider").Style(s.Padding(8, 10), s.Width(s.Fill)).Children(func() { components.Divider(p) })
	}
	if len(missingList) > 0 {
		renderSectionHeader("agents-sec-missing", a.t("cli.missing"), len(missingList))
		for _, opt := range missingList {
			renderItem(opt, true, false)
		}
	}
}

func (a *App) renderAgentProfile(p components.Palette, opt modelOption) {
	prov := opt.Provider
	known, installed := a.isCLIInstalled(prov)
	inWSL := a.CLIStatus[agent.Provider(prov)].InWSL()
	updEntry := a.AgentUpdates[prov]
	missing := known && !installed && !inWSL

	// Hero heading + primary quick-start action (for installed agents).
	ui.Row().Style(s.Width(s.Fill), s.Gap(14), s.Align(s.Center)).Children(func() {
		iconOpacity := float32(1)
		if missing {
			iconOpacity = 0.48
		}
		ui.Box().Style(
			s.Width(48), s.Height(48), s.NoShrink(true),
			s.Align(s.Center), s.Justify(s.Center),
			s.Background(p.Surface), s.Radius(14),
			s.BorderWidth(1), s.BorderColor(p.Border),
		).Children(func() {
			ui.Box().Style(s.Opacity(iconOpacity)).Children(func() {
				renderProviderIcon(prov, 24, p)
			})
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(opt.Label).Tooltip(opt.Label).Style(s.FontSize(18), s.FontWeight(components.WeightMedium), s.TextColor(p.Text), s.SingleLine(true), s.MinWidth(0))
				if missing {
					components.Badge(p.WarningBg, p.Warning, a.t("cli.missing"))
				}
			})
			ui.Text(a.t(opt.DescKey)).Style(s.FontSize(12), s.TextColor(p.TextSecondary), s.SingleLine(true), s.MinWidth(0))
		})
		if known && !missing {
			components.PrimaryButton(p, a.t("chat.tuiNewSession"), icons.plus).Key("agent-new-session").Style(s.NoShrink(true)).Disabled(!a.canSelectAgent(prov)).OnClick(func() {
				a.closeTransientMenus()
				tab := a.openBlankTabInMode(a.focusedPane(), NewSessionQuick)
				tab.NewProvider = prov
				tab.NewModelID = a.defaultModelIDFor(prov)
				tab.NewEffort = a.defaultEffortFor(prov)
				tab.NewMode = a.defaultModeFor(prov)
				a.setActivePage("")
				a.Sync()
			})
		}
	})

	components.Divider(p)

	if !known {
		components.Inset(p).Key("agent-detecting-card-"+string(prov)).Style(s.Padding(14, 16), s.Radius(components.RadiusPanel)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
				ui.Spinner().Style(s.FontSize(13), s.TextColor(p.TextMuted))
				ui.Text(a.t("agents.detecting")).Style(s.FontSize(12), s.TextColor(p.TextSecondary), s.Grow(1), s.MinWidth(0))
			})
		})
		return
	}

	// Uninstalled CLI callout card with clear status, install command preview, and one-click install.
	if missing {
		components.Inset(p).Key("agent-missing-card-"+string(prov)).Style(s.Padding(16), s.Gap(12), s.Radius(components.RadiusPanel)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12), s.Wrap(true)).Children(func() {
				ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Grow(1), s.MinWidth(0), s.Wrap(true)).Children(func() {
					ui.Icon(icons.alertCircle).Style(s.FontSize(15), s.TextColor(p.Warning), s.NoShrink(true))
					ui.Text(a.tf("cli.agentNotDetected", map[string]any{"agent": opt.Name})).Style(
						s.FontSize(13), s.FontWeight(components.WeightMedium), s.TextColor(p.Text), s.SingleLine(true), s.MinWidth(0),
					)
					ui.Box().Style(s.Padding(2, 8), s.Radius(components.RadiusPill), s.Background(p.Background), s.BorderWidth(1), s.BorderColor(p.BorderSubtle), s.NoShrink(true)).Children(func() {
						ui.Text(opt.CLI).Style(s.Font(p.EffectiveMonoFont()), s.FontSize(11), s.TextColor(p.TextSecondary), s.SingleLine(true))
					})
					if updEntry != nil && (updEntry.Phase == AgentUpdateInstalling || updEntry.Phase == AgentUpdateError) {
						a.renderAgentInlineInstallMeta(p, updEntry)
					}
				})
				ui.Row().Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
					a.renderAgentInlineInstallControls(p, opt, updEntry)
				})
			})
			if installCmd := a.AgentInstallCommandPreview(prov); installCmd != "" {
				ui.Box().Style(
					s.Width(s.Fill), s.Padding(8, 10), s.Radius(8),
					s.Background(p.Background), s.BorderWidth(1), s.BorderColor(p.BorderSubtle),
				).Children(func() {
					ui.Text(installCmd).Style(s.Width(s.Fill), s.Font(p.EffectiveMonoFont()), s.FontSize(12), s.TextColor(p.TextSecondary)).Selectable()
				})
			}
			a.renderAgentUpdateLogs(p, prov, updEntry, 0, p.Background)
		})
		return
	}

	// CLI status, version/auth metadata, update actions, and enable toggle.
	ui.Column().Key("agent-cli-section-"+string(prov)).Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12), s.Wrap(true)).Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Grow(1), s.MinWidth(0), s.Wrap(true)).Children(func() {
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
				}
			})
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				if inWSL {
					components.Badge(p.SuccessBg, p.Success, a.t("cli.installed"))
				} else if installed {
					a.renderAgentInlineUpdateControls(p, opt, known, updEntry)
				}
				a.renderAgentToggle(p, opt)
			})
		})
		if !inWSL {
			a.renderAgentUpdateLogs(p, prov, updEntry, 0, p.SurfaceMuted)
		}
	})

	// Default model selector (live interactive popover matching Settings -> Agents).
	if installed {
		components.Divider(p)
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(16)).Children(func() {
			ui.Text(a.t("settings.agents.defaultModel")).Style(s.FontSize(13), s.FontWeight(components.WeightMedium), s.TextColor(p.Text), s.NoShrink(true))
			a.renderAgentModelPickerButton(p, opt)
		})

		components.Divider(p)
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(16), s.Wrap(true)).Children(func() {
			ui.Text(a.t("history.local")).Style(s.FontSize(13), s.FontWeight(components.WeightMedium), s.TextColor(p.Text))
			a.renderHistoryImportAction(p, prov)
		})
	}

	// Per-agent quota tracking toggle, status, refresh, and live reading.
	if agent.SupportsQuota(agent.Provider(prov)) && (installed || a.quota.tracked[prov]) {
		components.Divider(p)
		a.renderAgentQuotaSection(p, opt, installed, 0, true)
	}
}
