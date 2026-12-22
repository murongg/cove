package coveui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"cove/internal/components"
	"cove/internal/core"
	"cove/internal/remote"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (r *remoteWorkspace) loadHostAdmin() {
	if !r.online || r.ctx == nil {
		return
	}
	h, ctx := r.host, r.ctx
	go func() {
		if st, err := h.HostSettings(ctx); err == nil {
			r.post(ctx, func() {
				r.hostSettings = &st
				bumpSig(r.adminRev)
			})
		}
		if ags, err := h.HostAgents(ctx); err == nil {
			r.post(ctx, func() {
				r.hostAgents = ags
				bumpSig(r.adminRev)
			})
		}
		if devs, err := h.ListDevices(ctx); err == nil {
			r.post(ctx, func() {
				r.hostDevices = devs
				bumpSig(r.adminRev)
			})
		}
	}()
}

func (r *remoteWorkspace) loadHostQuota() {
	if !r.online || r.ctx == nil {
		return
	}
	h, ctx := r.host, r.ctx
	go func() {
		if qs, err := h.HostQuota(ctx); err == nil {
			r.post(ctx, func() {
				r.hostQuota = qs
				bumpSig(r.adminRev)
			})
		}
	}()
}

func (r *remoteWorkspace) saveHostSettings(in core.HostSettingsUpdate) {
	if !r.writable() {
		return
	}
	h := r.host
	r.write(func(ctx context.Context) error {
		st, err := h.UpdateHostSettings(ctx, in)
		if err != nil {
			return err
		}
		r.post(ctx, func() {
			r.hostSettings = &st
			bumpSig(r.adminRev)
		})
		return nil
	}, func() {
		r.app.toast(r.app.t("remote.hostSettingsSaved"))
		r.loadHostAdmin()
	})
}

func (r *remoteWorkspace) runHostAgentAction(providerID, action string) {
	if !r.writable() || r.hostAgentBusy {
		return
	}
	r.hostAgentBusy = true
	r.hostAgentLog = ""
	bumpSig(r.adminRev)
	h, ctx := r.host, r.ctx
	go func() {
		logs, err := h.HostAgentAction(ctx, providerID, action)
		r.post(ctx, func() {
			r.hostAgentBusy = false
			if err != nil {
				r.hostAgentLog = err.Error() + "\n" + logs
				r.fail(err)
				bumpSig(r.status)
			} else {
				r.hostAgentLog = logs
				r.app.toast(r.app.t("remote.agentActionDone"))
			}
			bumpSig(r.adminRev)
			r.loadHostAdmin()
			r.refresh(true)
		})
	}()
}

// renderAgentsPage displays the connected remote host's CLI agents, versions,
// enable toggles, and install/update actions (admin-scoped).
func (r *remoteWorkspace) renderAgentsPage(pal components.Palette) {
	a := r.app
	if r.hostAgents == nil && r.online {
		r.loadHostAdmin()
	}
	ui.Column().Key("remote-agents-page-"+r.host.URL).Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Background(pal.Background), s.Padding(24, 32), s.Gap(16),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Column().Style(s.Gap(2)).Children(func() {
				ui.Text(a.t("agents.title")+" · "+r.host.Name).Style(s.FontSize(16), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text))
				ui.Text(r.host.URL).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(11), s.TextColor(pal.TextMuted))
			})
			components.SecondaryButton(pal, a.t("remote.refresh"), icons.refresh).Key("ragents-refresh").Disabled(r.disabled).OnClick(func() {
				r.loadHostAdmin()
			})
		})

		ui.Dynamic(func() {
			r.adminRev.Get()
			r.status.Get()
			canAdmin := r.hasScope(remote.ScopeAdmin)
			if !canAdmin {
				components.Inset(pal).Style(s.Width(s.Fill), s.Padding(10, 12)).Children(func() {
					ui.Text(a.t("remote.adminScopeRequired")).Style(s.FontSize(12), s.TextColor(pal.Warning))
				})
			}
			agents := r.hostAgents
			if len(agents) == 0 {
				for _, ag := range r.snapshot.Agents {
					agents = append(agents, core.HostAgentStatus{
						ID:           ag.ID,
						Name:         ag.Name,
						Label:        ag.Label,
						Enabled:      ag.Enabled,
						Installed:    ag.Installed,
						DefaultModel: ag.DefaultModel,
						Models:       ag.Models,
					})
				}
			}
			ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.MaxWidth(780), s.Gap(8)).Children(func() {
					for _, ag := range agents {
						item := ag
						components.Card(pal).Key("ragent-"+item.ID).Style(s.Width(s.Fill), s.Padding(12, 16), s.Gap(8)).Children(func() {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
								renderProviderIcon(Provider(item.ID), 16, pal)
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
									ui.Text(firstNonEmpty(item.Label, item.Name, item.ID)).Style(s.FontSize(13), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text))
									meta := a.t("agents.notInstalled")
									if item.Installed {
										meta = a.t("agents.installed")
										if item.Version != "" {
											meta += " · " + item.Version
										}
									}
									ui.Text(meta).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(11), s.TextColor(pal.TextMuted))
								})
								if item.Installed {
									components.SecondaryButton(pal, a.t("remote.agentUpdate"), icons.refresh).Key("ragent-upd-" + item.ID).Disabled(func() bool { return !canAdmin || r.disabled() || r.hostAgentBusy }).OnClick(func() {
										r.runHostAgentAction(item.ID, "update")
									})
								} else {
									components.SecondaryButton(pal, a.t("remote.agentInstall"), icons.download).Key("ragent-inst-" + item.ID).Disabled(func() bool { return !canAdmin || r.disabled() || r.hostAgentBusy }).OnClick(func() {
										r.runHostAgentAction(item.ID, "install")
									})
								}
								enSig := ui.NewSignal(item.Enabled)
								components.Switch(pal, "ragent-en-"+item.ID, enSig, item.Label, func(on bool) {
									if !canAdmin {
										enSig.Set(item.Enabled)
										return
									}
									var next []string
									for _, cur := range agents {
										keep := cur.Enabled
										if cur.ID == item.ID {
											keep = on
										}
										if keep {
											next = append(next, cur.ID)
										}
									}
									r.saveHostSettings(core.HostSettingsUpdate{EnabledAgents: next})
								}).Disabled(!canAdmin)
							})
						})
					}
					if strings.TrimSpace(r.hostAgentLog) != "" {
						components.Inset(pal).Key("ragent-log").Style(s.Width(s.Fill), s.Padding(10, 12)).Children(func() {
							ui.Text(r.hostAgentLog).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(11), s.TextColor(pal.TextSecondary))
						})
					}
				})
			})
		})
	})
}

// renderRemoteQuotaButton renders the nav-rail Quota button + modal popover for a remote host.
func (r *remoteWorkspace) renderRemoteQuotaButton(pal components.Palette, railTips *components.TooltipGroup) {
	a := r.app
	open := ui.NewSignal(false)
	usage := components.IconButton(pal, a.t("quota.shortcut"), icons.gauge, false).Key("agent-usage-remote").Style(navRailButtonStyle).OnClick(func() {
		r.loadHostQuota()
		open.Set(true)
	})
	railTips.Attach(usage, a.t("quota.shortcut"), navRailTooltipPlacement)
	components.Modal(pal, open, 420, a.t("quota.shortcut")+" · "+r.host.Name, func() {
		ui.Dynamic(func() {
			r.adminRev.Get()
			if len(r.hostQuota) == 0 {
				ui.Text(a.t("remote.quotaEmpty")).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
			}
			for _, q := range r.hostQuota {
				components.Inset(pal).Key("rq-"+q.Provider).Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(4)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
						ui.Text(firstNonEmpty(q.Label, q.Provider)).Style(s.FontSize(13), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text))
						if q.Status == "ok" {
							ui.Text(q.Summary).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(12), s.TextColor(pal.TextSecondary))
						} else {
							ui.Text(firstNonEmpty(q.Error, q.Status)).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
						}
					})
					if q.ResetText != "" {
						ui.Text(fmt.Sprintf("Resets %s", q.ResetText)).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
					}
				})
			}
		})
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			components.SecondaryButton(pal, a.t("remote.refresh"), icons.refresh).OnClick(func() { r.loadHostQuota() })
			components.PrimaryButton(pal, a.t("menu.close"), nil).OnClick(func() { open.Set(false) })
		})
	})
}

// renderRemoteHostSettingsSection renders remote host preferences & paired device
// scope administration inside Settings when connected to a remote host.
func (r *remoteWorkspace) renderRemoteHostSettingsSection(pal components.Palette) {
	a := r.app
	if r.hostSettings == nil && r.online {
		r.loadHostAdmin()
	}
	// Keep wtRoot outside ui.Dynamic so unrelated SSE/status refreshes never
	// overwrite text the user is currently typing.
	wtRoot := ui.NewSignal("")
	lastSyncedRoot := ""
	if r.hostSettings != nil {
		wtRoot.Set(r.hostSettings.WorktreeRoot)
		lastSyncedRoot = r.hostSettings.WorktreeRoot
	}
	ui.Column().Key("remote-host-settings-"+r.host.URL).Style(s.Width(s.Fill), s.Gap(12), s.Margin(12, 0, 0, 0)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Text(a.tf("remote.hostSettingsTitle", map[string]any{"name": r.host.Name})).Style(s.FontSize(14), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text))
			components.SecondaryButton(pal, a.t("remote.refresh"), icons.refresh).Key("rhs-refresh").OnClick(func() { r.loadHostAdmin() })
		})
		ui.Dynamic(func() {
			r.adminRev.Get()
			r.status.Get()
			canAdmin := r.hasScope(remote.ScopeAdmin)
			if !canAdmin {
				components.Inset(pal).Style(s.Width(s.Fill), s.Padding(10, 12)).Children(func() {
					ui.Text(a.t("remote.adminScopeRequired")).Style(s.FontSize(12), s.TextColor(pal.Warning))
				})
			}
			if r.hostSettings != nil {
				if r.hostSettings.WorktreeRoot != lastSyncedRoot {
					lastSyncedRoot = r.hostSettings.WorktreeRoot
					wtRoot.Set(r.hostSettings.WorktreeRoot)
				}
				setupSig := ui.NewSignal(r.hostSettings.RunSetupScript)
				components.SettingRow(pal, a.t("settings.worktrees.root"), r.hostSettings.WorktreeRoot, func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
						components.TextField(pal, "rhs-wt-root", wtRoot, a.t("settings.worktrees.root")).Style(s.Width(200))
						components.SecondaryButton(pal, a.t("remote.saveFile"), nil).Key("rhs-wt-save").Disabled(!canAdmin).OnClick(func() {
							v := strings.TrimSpace(wtRoot.Peek())
							r.saveHostSettings(core.HostSettingsUpdate{WorktreeRoot: &v})
						})
					})
				})
				components.SettingRow(pal, a.t("settings.worktrees.setupScript"), a.t("settings.worktrees.setupScriptDesc"), func() {
					components.Switch(pal, "rhs-run-setup", setupSig, a.t("settings.worktrees.setupScript"), func(on bool) {
						if !canAdmin {
							setupSig.Set(r.hostSettings.RunSetupScript)
							return
						}
						r.saveHostSettings(core.HostSettingsUpdate{RunSetupScript: &on})
					}).Disabled(!canAdmin)
				})
			}
			if len(r.hostDevices) > 0 {
				ui.Text(a.t("remote.hostPairedDevices")).Style(s.FontSize(12), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextSecondary))
				components.Inset(pal).Style(s.Width(s.Fill), s.Padding(6, 12), s.Gap(6)).Children(func() {
					for i, dev := range r.hostDevices {
						d := dev
						if i > 0 {
							components.Divider(pal)
						}
						hasTerm := slices.Contains(d.Scopes, remote.ScopeTerminal)
						hasAdm := slices.Contains(d.Scopes, remote.ScopeAdmin)
						ui.Row().Key("rdev-"+d.ID).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Padding(6, 0)).Children(func() {
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
								ui.Text(d.Name).Style(s.FontSize(13), s.TextColor(pal.Text), s.SingleLine(true))
								ui.Text(strings.Join(d.Scopes, " · ")).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(10), s.TextColor(pal.TextMuted))
							})
							termSig := ui.NewSignal(hasTerm)
							ui.Text(a.t("remote.scopeTerminal")).Style(s.FontSize(11), s.TextColor(pal.TextSecondary))
							components.Switch(pal, "rdev-term-"+d.ID, termSig, d.Name+" terminal", func(on bool) {
								if !canAdmin {
									termSig.Set(hasTerm)
									return
								}
								r.updateRemoteDeviceScopes(d.ID, toggleScope(d.Scopes, remote.ScopeTerminal, on))
							}).Disabled(!canAdmin)
							admSig := ui.NewSignal(hasAdm)
							ui.Text(a.t("remote.scopeAdmin")).Style(s.FontSize(11), s.TextColor(pal.TextSecondary))
							components.Switch(pal, "rdev-adm-"+d.ID, admSig, d.Name+" admin", func(on bool) {
								if !canAdmin {
									admSig.Set(hasAdm)
									return
								}
								r.updateRemoteDeviceScopes(d.ID, toggleScope(d.Scopes, remote.ScopeAdmin, on))
							}).Disabled(!canAdmin)
						})
					}
				})
			}
		})
	})
}

func (r *remoteWorkspace) updateRemoteDeviceScopes(deviceID string, scopes []string) {
	if !r.writable() {
		return
	}
	h := r.host
	r.write(func(ctx context.Context) error {
		_, err := h.UpdateDeviceScopes(ctx, deviceID, scopes)
		return err
	}, func() {
		r.loadHostAdmin()
	})
}

func toggleScope(cur []string, scope string, on bool) []string {
	out := make([]string, 0, len(cur)+1)
	for _, s := range cur {
		if !strings.EqualFold(s, scope) {
			out = append(out, s)
		}
	}
	if on {
		out = append(out, scope)
	}
	return remote.NormalizeScopes(out)
}

// renderMobileSyncScopeAndDevices renders the pairing scope preset selector and
// per-device scope switches (Terminal / Admin) + Revoke inside Settings -> Remote & Mobile.
func (a *App) renderMobileSyncScopeAndDevices(pal components.Palette) {
	a.remote.mu.RLock()
	curPreset := a.remote.pairScopePreset
	a.remote.mu.RUnlock()
	scopeSig := ui.NewSignal(curPreset)
	ui.Row().Key("set-mobile-scope-row").Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.Wrap(true)).Children(func() {
		ui.Text(a.t("remote.pairScopeLabel")).Style(s.FontSize(11), s.TextColor(pal.TextSecondary))
		components.Segmented(pal, scopeSig, false,
			a.t("remote.scopePresetWorkspace"),
			a.t("remote.scopePresetTerminal"),
			a.t("remote.scopePresetFull"),
		)
	})
	ui.Watch(scopeSig.Get, func(next, _ int) {
		// Watch starts with prev=0 on every rebuild, including those caused by a new code.
		a.remote.mu.Lock()
		if next == a.remote.pairScopePreset {
			a.remote.mu.Unlock()
			return
		}
		a.remote.pairScopePreset = next
		a.remote.mu.Unlock()
		a.RegenerateRemotePairingCode()
	})

	devs := a.RemotePairedDevices()
	if len(devs) == 0 {
		return
	}
	components.Divider(pal)
	ui.Column().Key("set-mobile-devices").Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		ui.Text(a.t("remote.pairedDevicesTitle")).Style(s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextSecondary))
		for _, dev := range devs {
			d := dev
			hasTerm := slices.Contains(d.Scopes, remote.ScopeTerminal)
			hasAdm := slices.Contains(d.Scopes, remote.ScopeAdmin)
			ui.Row().Key("ldev-"+d.ID).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
					ui.Text(d.Name).Style(s.FontSize(12), s.TextColor(pal.Text), s.SingleLine(true))
					ui.Text(strings.Join(d.Scopes, " · ")).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(10), s.TextColor(pal.TextMuted))
				})
				termSig := ui.NewSignal(hasTerm)
				ui.Text(a.t("remote.scopeTerminal")).Style(s.FontSize(11), s.TextColor(pal.TextSecondary))
				components.Switch(pal, "ldev-term-"+d.ID, termSig, d.Name+" terminal", func(on bool) {
					a.SetRemoteDeviceScopes(d.ID, toggleScope(d.Scopes, remote.ScopeTerminal, on))
				})
				admSig := ui.NewSignal(hasAdm)
				ui.Text(a.t("remote.scopeAdmin")).Style(s.FontSize(11), s.TextColor(pal.TextSecondary))
				components.Switch(pal, "ldev-adm-"+d.ID, admSig, d.Name+" admin", func(on bool) {
					a.SetRemoteDeviceScopes(d.ID, toggleScope(d.Scopes, remote.ScopeAdmin, on))
				})
				components.IconButton(pal, a.t("hosts.forget"), icons.trash, false).Key("ldev-rev-" + d.ID).OnClick(func() {
					a.RevokeRemoteDevice(d.ID)
				})
			})
		}
	})
}
