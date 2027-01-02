package coveui

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"cove/internal/bots"
	"cove/internal/components"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

const (
	defaultBotPanelWidth  float32 = 420
	botInspectorRailWidth float32 = 44
)

var botRailTooltipPlacement = ui.Placement{Side: ui.SideLeft, Align: s.Center, Offset: 8}

var botRailPrimaryModules = []int{
	botInspHome,
	botInspGoals,
	botInspMemory,
	botInspAutomations,
	botInspConnectors,
	botInspDiff,
	botInspActivity,
}

func (a *App) botInspModuleMeta(mod int) (*ui.SVG, string) {
	switch mod {
	case botInspGoals:
		return icons.goal, a.t("bots.goals.title")
	case botInspMemory:
		return icons.brain, a.t("bots.insp.memory")
	case botInspAutomations:
		return icons.schedule, a.t("bots.insp.automationsTab")
	case botInspConnectors:
		return icons.puzzle, a.t("bots.insp.connectors")
	case botInspDiff:
		return icons.fileDiff, a.t("bots.insp.diff")
	case botInspActivity:
		return icons.listChecks, a.t("bots.insp.activityTab")
	case botInspSecurity:
		return icons.shield, a.t("bots.insp.security")
	default:
		return icons.alertCircle, a.t("bots.insp.needsTab")
	}
}

func (a *App) renderBotSplit(
	content func(),
	currentBot func() *bots.Bot,
	inspectorOpen func() bool,
	inspector func(*bots.Bot),
	rail func(botID string),
) {
	center := func() {
		ui.Column().Key("bots-center-stage").Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(content)
	}
	// Keep the outer row and narrow icon rail stably mounted so streaming ticks
	// never remount the split, ScrollView, or file editors.
	ui.Row().Key("bots-split-row").Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
		// Only drawer visibility changes should rebuild the split, never streaming updates.
		ui.Show(func() bool { return currentBot() != nil && inspectorOpen() }, func() {
			ui.Split(a.sig.botPanelWidth, center, func() {
				// Key the inspector by bot ID so streaming chunks and resident refreshes
				// update sections in place without remounting the ScrollView or file editors.
				ui.DynamicOn(func() string {
					if b := currentBot(); b != nil {
						return b.ID
					}
					return ""
				}, func(botID string) {
					if botID == "" {
						return
					}
					if b := ui.Untrack(currentBot); b != nil {
						inspector(b)
					}
				})
			}).Second().Gap(0).Reset(defaultBotPanelWidth).
				Limits(ui.SplitLimits{FirstMin: 200, SecondMin: 300}).
				Key("bots-inspector-split").Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill))
		}, center)

		if rail != nil {
			ui.DynamicOn(func() string {
				if b := currentBot(); b != nil {
					return b.ID
				}
				return ""
			}, func(botID string) {
				if botID == "" {
					return
				}
				rail(botID)
			})
		}
	})
}

func (a *App) renderBotInspectorRail(
	pal components.Palette,
	keyPrefix string,
	tabSig *ui.Signal[int],
	isOpen func() bool,
	needsCount func() int,
	hasDiff func() bool,
	onSelect func(mod int),
) {
	railTips := &components.TooltipGroup{}
	ui.Column().Key(keyPrefix+"insp-rail").Style(
		s.Width(botInspectorRailWidth), s.Height(s.Fill), s.NoShrink(true),
		s.Background(pal.Stage), s.BorderWidth(0, 0, 0, 1), s.BorderColor(pal.BorderSubtle),
		s.Align(s.Center), s.Padding(10, 0), s.Gap(5),
	).Children(func() {
		ui.DynamicOn(a.sig.locale.Get, func(_ string) {
			renderBtn := func(mod int) {
				icon, label := a.botInspModuleMeta(mod)
				ui.Box().Key(fmt.Sprintf("%srail-slot-%d", keyPrefix, mod)).Style(s.Width(32), s.Height(32)).Children(func() {
					btn := components.IconButton(pal, label, icon, false).
						Key(fmt.Sprintf("%srail-btn-%d", keyPrefix, mod)).
						Style(
							s.Width(32), s.Height(32), s.FontSize(15), s.Radius(9),
							s.Dynamic(func() s.Attr {
								if isOpen() && tabSig.Get() == mod {
									return s.Of(
										s.Background(pal.Surface),
										s.BorderWidth(1), s.BorderColor(pal.Border),
										s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: pal.ShadowSoft}),
										s.TextColor(pal.Text),
										s.Hover(s.Background(pal.Surface), s.TextColor(pal.Text)),
									)
								}
								return s.Of(
									s.Background(s.Transparent),
									s.BorderWidth(0),
									s.TextColor(pal.TextMuted),
									s.Hover(s.Background(pal.SurfaceHover), s.TextColor(pal.Text)),
								)
							}),
						).OnClick(func() {
						onSelect(mod)
					})
					railTips.Attach(btn, label, botRailTooltipPlacement)

					if mod == botInspHome && needsCount != nil {
						ui.Show(func() bool { return needsCount() > 0 }, func() {
							ui.Box().PassThrough(true).Style(
								s.Position(s.Absolute), s.Top(4), s.Right(4), s.Width(7), s.Height(7),
								s.Radius(components.RadiusPill), s.Background(pal.Warning),
								components.StatusMorphTransition,
							)
						})
					}
					if mod == botInspDiff && hasDiff != nil {
						ui.Show(hasDiff, func() {
							ui.Box().PassThrough(true).Style(
								s.Position(s.Absolute), s.Top(4), s.Right(4), s.Width(7), s.Height(7),
								s.Radius(components.RadiusPill), s.Background(pal.Success),
								components.StatusMorphTransition,
							)
						})
					}
				})
			}

			for _, mod := range botRailPrimaryModules {
				renderBtn(mod)
			}
			ui.Box().Key(keyPrefix+"rail-sep").Style(
				s.Width(20), s.Height(1), s.Margin(4, 0), s.Background(pal.Border), s.NoShrink(true),
			)
			renderBtn(botInspSecurity)
		})
	})
}

func (a *App) renderBotInspectorHeader(
	pal components.Palette,
	keyPrefix string,
	tabSig *ui.Signal[int],
	needsCount func() int,
	onClose func(),
) {
	ui.Row().Key(keyPrefix+"insp-header").Style(
		s.Width(s.Fill), s.Height(44), s.Padding(0, 10, 0, 14),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.BorderSubtle),
		s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.NoShrink(true),
	).Children(func() {
		ui.DynamicOn(func() string {
			mod := tabSig.Get()
			needs := 0
			if mod == botInspHome && needsCount != nil {
				needs = needsCount()
			}
			return fmt.Sprintf("%s:%d:%d", a.sig.locale.Get(), mod, needs)
		}, func(_ string) {
			mod := tabSig.Peek()
			icon, label := a.botInspModuleMeta(mod)
			ui.Row().Style(s.Align(s.Center), s.Gap(7), s.MinWidth(0), s.Grow(1)).Children(func() {
				ui.Icon(icon).Style(s.FontSize(14), s.TextColor(pal.TextSecondary), s.NoShrink(true))
				ui.Text(label).Style(
					s.FontSize(13), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text),
					s.SingleLine(true), s.MinWidth(0),
				)
				if mod == botInspHome && needsCount != nil {
					if n := needsCount(); n > 0 {
						components.Badge(pal.WarningBg, pal.Warning, strconv.Itoa(n))
					}
				}
			})
		})
		ui.DynamicOn(a.sig.locale.Get, func(_ string) {
			components.IconButton(pal, a.t("common.close"), icons.closeX, false).
				Key(keyPrefix + "insp-close").
				Tooltip(a.t("common.close")).
				OnClick(onClose)
		})
	})
}

func (a *App) renderBotInspector(pal components.Palette, b *bots.Bot) {
	st := a.ensureBotsState()
	botID := b.ID
	inspScroll := a.botScrollState("insp:" + botID)
	ui.Watch(st.inspectorTab.Get, func(tab, prev int) {
		if tab != prev {
			inspScroll.ScrollTo(0, 0)
		}
	})

	ui.Column().Key("bot-inspector-"+botID).Style(
		s.Width(s.Fill), s.Height(s.Fill),
		s.Background(pal.Background), s.BorderWidth(0, 0, 0, 1), s.BorderColor(pal.BorderSubtle),
	).Children(func() {
		a.renderBotInspectorHeader(pal, "bot-", st.inspectorTab, func() int {
			a.sig.botsRev.Get()
			if cur := st.mgr.BotByID(botID); cur != nil {
				return botNeedsCount(cur)
			}
			return 0
		}, func() {
			st.inspectorOpen = false
			a.markBots()
		})

		// Module Body — keep the outer ScrollView stably mounted and TrackScroll-backed
		// so botsRev refreshes preserve the user's reading position.
		ui.ScrollView().Key("bot-insp-scroll-"+botID).TrackScroll(inspScroll).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(12, 14)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
				ui.DynamicOn(func() string {
					return fmt.Sprintf("%s:%d", a.sig.locale.Get(), st.inspectorTab.Get())
				}, func(_ string) {
					if st.inspectorTab.Peek() == botInspMemory {
						a.renderBotInspMemory(pal, botID)
						return
					}
					ui.Dynamic(func() {
						a.sig.botsRev.Get()
						// A resident refresh replaces the bot snapshot while the inspector stays mounted.
						cur := st.mgr.BotByID(botID)
						if cur == nil {
							return
						}
						switch st.inspectorTab.Peek() {
						case botInspGoals:
							a.renderBotInspGoals(pal, cur)
						case botInspAutomations:
							a.renderBotInspAutomations(pal, cur)
						case botInspConnectors:
							a.renderBotInspConnectors(pal, cur)
						case botInspDiff:
							a.renderBotInspDiff(pal, cur)
						case botInspActivity:
							a.renderBotInspActivity(pal, cur)
						case botInspSecurity:
							a.renderBotInspSecurity(pal, cur)
						default:
							a.renderBotInspHome(pal, cur)
						}
					})
				})
			})
		})

		// Quiet Footer: active bot directory path (Simulate lives in the top bar and sidebar footer).
		ui.Row().Style(
			s.Width(s.Fill), s.Padding(7, 14), s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.BorderSubtle),
			s.Align(s.Center), s.Gap(8), s.NoShrink(true),
		).Children(func() {
			dir := st.mgr.Store().BotDir(b.Slug)
			ui.Text(shortenLocalDisplayPath(dir, "")).Tooltip(dir).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(11), s.TextColor(pal.TextMuted), s.SingleLine(true), s.MinWidth(0))
		})
	})
}

func (a *App) renderBotInspHome(pal components.Palette, b *bots.Bot) {
	st := a.ensureBotsState()
	mgr := a.ensureBotsManager()

	var needs, waiting, inProg, closed []bots.BotItem
	for _, it := range b.Items {
		switch {
		case it.Status == bots.ItemNeedsYou && it.Resolved == "":
			needs = append(needs, it)
		case it.Status == bots.ItemWaiting:
			waiting = append(waiting, it)
		case it.Status == bots.ItemInProgress:
			inProg = append(inProg, it)
		default:
			closed = append(closed, it)
		}
	}

	// NEEDS YOU
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
		ui.Text(a.tf("bots.insp.needsYou", map[string]any{"count": len(needs)})).Style(s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextMuted))
		components.GhostButton(pal, a.t("inbox.title")+" →", nil, pal.TextSecondary, false).Key("insp-to-inbox").OnClick(func() {
			a.setActivePage("inbox")
		})
	})
	if len(needs) == 0 {
		components.Inset(pal).Style(s.Padding(12)).Children(func() {
			ui.Text(a.t("bots.insp.noNeedsYou")).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
		})
	} else {
		for _, item := range needs {
			it := item
			components.Card(pal).Style(s.Padding(10, 12)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(7)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6)).Children(func() {
						components.Badge(pal.WarningBg, pal.Warning, fmt.Sprintf("#%d · %s", it.Num, a.botItemKindLabel(it.Kind)))
						// Reassign actions: transfer to another Bot (wake handoff) or Me.
						ui.Row().Style(s.Gap(4)).Children(func() {
							for _, other := range mgr.Bots() {
								if other.ID == b.ID {
									continue
								}
								targetID := other.ID
								targetName := other.Name
								components.GhostButton(pal, "→ "+targetName, nil, pal.TextMuted, false).Key("reassign-" + it.ID + "-" + targetID).OnClick(func() {
									woke, err := mgr.ReassignItem(b.ID, it.ID, targetID)
									if err == nil && woke {
										a.showToast(a.tf("bots.toastReassignedBot", map[string]any{"num": it.Num, "bot": targetName}))
									}
								})
								break
							}
							components.GhostButton(pal, "→ "+a.t("bots.meLabel"), nil, pal.TextMuted, false).Key("reassign-me-" + it.ID).OnClick(func() {
								_, _ = mgr.ReassignItem(b.ID, it.ID, "Me")
								a.showToast(a.tf("bots.toastReassignedMe", map[string]any{"num": it.Num}))
							})
						})
					})
					ui.Text(it.Title).Style(s.FontSize(12), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text))
					if it.Origin != "" {
						ui.Text(it.Origin).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
					}
					ui.Row().Style(s.Gap(5), s.Wrap(true)).Children(func() {
						for idx, sug := range it.Suggestions {
							choice := sug
							key := fmt.Sprintf("insp-resolve-%s-%d", it.ID, idx)
							if idx == 0 {
								components.PrimaryButton(pal, choice, nil).Key(key).OnClick(func() {
									a.resolveBotItem(b, it, choice)
								})
							} else {
								components.SecondaryButton(pal, choice, nil).Key(key).OnClick(func() {
									a.resolveBotItem(b, it, choice)
								})
							}
						}
					})
				})
			})
		}
	}

	// WAITING / IN PROGRESS / CLOSED
	if len(waiting) > 0 {
		ui.Text(a.tf("bots.insp.waiting", map[string]any{"count": len(waiting)})).Style(s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextMuted))
		for _, it := range waiting {
			components.Inset(pal).Style(s.Padding(8, 10)).Children(func() {
				ui.Column().Style(s.Gap(2)).Children(func() {
					ui.Text(fmt.Sprintf("#%d %s", it.Num, it.Title)).Style(s.FontSize(12), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text))
					ui.Text(it.WaitReason).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
				})
			})
		}
	}

	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
		ui.Text(a.tf("bots.insp.inProgress", map[string]any{"count": len(inProg)})).Style(s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextMuted))
		if len(closed) > 0 {
			lbl := a.tf("bots.insp.showClosed", map[string]any{"count": len(closed)})
			if st.showClosed {
				lbl = a.t("bots.insp.hideClosed")
			}
			components.GhostButton(pal, lbl, nil, pal.TextMuted, false).Key("insp-toggle-closed").OnClick(func() {
				st.showClosed = !st.showClosed
				a.markBots()
			})
		}
	})
	if st.showClosed {
		for _, it := range closed {
			components.Inset(pal).Style(s.Padding(6, 10)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6)).Children(func() {
					ui.Text(fmt.Sprintf("#%d %s", it.Num, it.Title)).Style(s.FontSize(11), s.TextColor(pal.TextMuted), s.SingleLine(true), s.MinWidth(0))
					components.Badge(pal.SuccessBg, pal.Success, a.t("bots.doneLabel"))
				})
			})
		}
	}
}

func (a *App) renderBotInspGoals(pal components.Palette, b *bots.Bot) {
	st := a.ensureBotsState()
	mgr := a.ensureBotsManager()
	var draft *ui.Signal[string]
	if st.viewKind == botViewChat {
		draft = st.composerDraft
	}
	a.renderBotGoals(pal, b, mgr.GoalBoards()[b.ID], mgr.Bots(), &st.goals, draft, a.markBots, func(change bots.GoalChange, ok func()) {
		go func() {
			err := mgr.ChangeGoal(b.ID, change)
			a.postOnUI(func() {
				if err != nil {
					a.showToast(err.Error())
					return
				}
				if ok != nil {
					ok()
				}
				a.markBots()
			})
		}()
	})
}

func (a *App) renderBotInspAutomations(pal components.Palette, b *bots.Bot) {
	mgr := a.ensureBotsManager()
	// AUTOMATIONS (New + Edit + Switch + Run Now)
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
		ui.Text(a.tf("bots.insp.automations", map[string]any{"count": len(b.Automations)})).Style(s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextMuted))
		components.GhostButton(pal, a.t("bots.auto.newBtn"), nil, pal.TextSecondary, false).Key("au-new-btn").OnClick(func() {
			a.openAutomationModal(nil)
		})
	})
	if len(b.Automations) == 0 {
		components.Inset(pal).Style(s.Padding(10)).Children(func() {
			ui.Text(a.t("bots.insp.noAutomations")).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
		})
	} else {
		components.Card(pal).Style(s.Padding(4, 12)).Children(func() {
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				for _, auto := range b.Automations {
					au := auto
					onSig := ui.NewSignal(au.Enabled)
					ui.Row().Key("au-row-"+au.ID).Style(
						s.Width(s.Fill), s.Padding(8, 0), s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.BorderSubtle),
						s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8),
					).Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							ui.Row().Style(s.Align(s.Center), s.Gap(5)).Children(func() {
								components.Badge(pal.SurfaceMuted, pal.TextSecondary, au.Trigger)
								ui.Text(au.Title).Style(s.FontSize(12), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text), s.SingleLine(true), s.MinWidth(0))
							})
							meta := au.Schedule
							if au.SilentWhenOK {
								meta += " · " + a.t("bots.auto.silentBadge")
							}
							if au.LastRun != "" {
								meta += " · " + au.LastRun
							}
							ui.Text(meta).Style(s.FontSize(11), s.TextColor(pal.TextMuted), s.SingleLine(true))
						})
						ui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
							components.IconButton(pal, a.t("bots.auto.editTip"), icons.edit, false).Key("au-edit-" + au.ID).OnClick(func() {
								cp := au
								a.openAutomationModal(&cp)
							})
							components.GhostButton(pal, a.t("bots.insp.runNow"), nil, pal.TextSecondary, false).Key("au-run-" + au.ID).OnClick(func() {
								_, _ = mgr.RunAutomation(b.ID, au.ID, true)
								a.showToast(a.tf("bots.toastRunNow", map[string]any{"title": au.Title}))
							})
							components.Switch(pal, "au-sw-"+au.ID, onSig, au.Title, func(bool) {
								_, _ = mgr.ToggleAutomation(b.ID, au.ID)
							})
						})
					})
				}
			})
		})
	}
}

func (a *App) renderBotInspActivity(pal components.Palette, b *bots.Bot) {
	// ACTIVITY LOG
	ui.Text(a.tf("bots.insp.activity", map[string]any{"count": len(b.Activity)})).Style(s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextMuted))
	components.Card(pal).Style(s.Padding(6, 12)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			if len(b.Activity) == 0 {
				ui.Text(a.t("bots.insp.noActivity")).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
				return
			}
			maxRows := min(len(b.Activity), 20)
			for i := 0; i < maxRows; i++ {
				act := b.Activity[i]
				dot := pal.Success
				if act.Status == "warn" {
					dot = pal.Warning
				} else if act.Status == "error" {
					dot = pal.Danger
				}
				ui.Column().Key(fmt.Sprintf("act-%d-%s", i, act.ID)).Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
						ui.Box().Style(s.Width(6), s.Height(6), s.Radius(components.RadiusPill), s.Background(dot), s.NoShrink(true))
						ui.Text(act.Trigger).Style(s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text), s.SingleLine(true), s.MinWidth(0))
						ui.Text(act.Time.Local().Format("15:04")).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(10), s.TextColor(pal.TextMuted), s.NoShrink(true))
					})
					ui.Text(act.Summary).Style(s.FontSize(11), s.TextColor(pal.TextSecondary))
				})
			}
		})
	})
}

func (a *App) renderBotInspConnectors(pal components.Palette, b *bots.Bot) {
	mgr := a.ensureBotsManager()
	metaByKind := map[bots.ConnectorKind]bots.ConnectorMeta{}
	for _, m := range bots.ConnectorCatalog() {
		metaByKind[m.Kind] = m
	}

	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
		ui.Text(a.tf("bots.insp.enabledConnectors", map[string]any{"count": len(b.Connectors)})).Style(s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextMuted))
		components.PrimaryButton(pal, a.t("bots.addConnector"), icons.plus).Key("insp-add-conn").OnClick(func() {
			a.openAddConnectorModal()
		})
	})

	if len(b.Connectors) == 0 {
		components.Inset(pal).Style(s.Padding(12)).Children(func() {
			ui.Text(a.t("bots.insp.noConnectors")).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
		})
		return
	}

	for _, conn := range b.Connectors {
		c := conn
		cKey := c.Key()
		meta := metaByKind[c.Kind]
		name := c.DisplayName(a.botConnectorName(c.Kind))
		transport := a.botConnectorTransport(c.Kind, meta.Transport)
		if bots.IsCLIConnector(c) {
			transport = a.tf("bots.apps.cliModeTarget", map[string]any{"bin": strings.Join(bots.CLIBinariesFromConfig(c), ", ")})
		} else if c.Kind == bots.ConnectorMCP && (strings.EqualFold(strings.TrimSpace(c.Settings["transport"]), "stdio") || strings.TrimSpace(c.Settings["command"]) != "") {
			transport = a.t("bots.apps.mcpStdio")
		} else if urls := bots.MCPURLsFromConfig(c); len(urls) > 1 {
			transport = a.tf("bots.apps.multiMCPTarget", map[string]any{"count": len(urls)})
		}
		how := a.botConnectorHowToAsk(c.Kind, meta.HowToAsk)
		if how == "" {
			how = a.botConnectorDesc(c.Kind, meta.Desc)
		}
		how = strings.ReplaceAll(strings.ReplaceAll(how, "{slug}", b.Slug), "{name}", b.Name)
		how = strings.ReplaceAll(how, "{hook_id}", c.HookID)
		swSig := ui.NewSignal(c.Enabled)
		components.Card(pal).Key("connector-" + b.ID + "-" + cKey).Style(s.Padding(10, 12)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(9), s.Grow(1), s.MinWidth(0)).Children(func() {
						renderBotAppIcon(pal, c.Kind, 28)
						ui.Column().Style(s.Gap(1), s.MinWidth(0), s.Grow(1)).Children(func() {
							ui.Text(name).Style(s.FontSize(12), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text), s.SingleLine(true))
							ui.Text(transport).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(10), s.TextColor(pal.TextMuted), s.SingleLine(true))
						})
					})
					ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
						components.Switch(pal, "conn-sw-"+cKey, swSig, name, func(on bool) {
							prev := c.Enabled
							c.Enabled = on
							if _, err := mgr.ConfigureConnector(b.ID, c, ""); err != nil {
								c.Enabled = prev
								swSig.Set(prev)
								a.showToast(err.Error())
								a.markBots()
							}
						})
						components.IconButton(pal, a.t("bots.apps.edit")+" "+name, icons.edit, false).Key("conn-edit-" + cKey).Tooltip(a.t("bots.apps.edit")).OnClick(func() {
							a.openEditConnectorModal(b, c)
						})
						components.IconButton(pal, a.t("bots.apps.disconnect")+" "+name, icons.trash, false).Key("conn-rm-" + cKey).Tooltip(a.t("bots.apps.disconnect")).OnClick(func() {
							if err := mgr.RemoveConnectorByID(b.ID, c.Kind, c.ID); err != nil {
								a.showToast(err.Error())
								a.markBots()
							}
						})
					})
				})
				if state := mgr.Connectors().State(b, c); state != "" {
					color := pal.TextMuted
					switch state {
					case "connected":
						color = pal.Success
					case "missingSecret", "missingAppID", "failed", "retrying":
						color = pal.Warning
					}
					ui.Text(a.t("bots.connection."+state)).Style(s.FontSize(12), s.TextColor(color))
				}
				components.Inset(pal).Style(s.Padding(6, 9)).Children(func() {
					ui.Column().Style(s.Gap(2)).Children(func() {
						ui.Text(a.tf("bots.conn.howLabel", map[string]any{"how": how})).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(11), s.TextColor(pal.TextSecondary))
						if c.Target != "" {
							ui.Text(a.tf("bots.conn.targetLabel", map[string]any{"target": c.Target})).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
						}
					})
				})
				if c.Kind == bots.ConnectorWebhook {
					ui.Row().Style(s.Gap(6)).Children(func() {
						components.SecondaryButton(pal, a.t("bots.copyWebhookURL"), icons.copyIcon).Key("wh-copy-" + c.HookID).OnClick(func() {
							a.copyText(c.Target)
							a.showToast(a.t("bots.toastWebhookCopied"))
						})
						components.GhostButton(pal, a.t("bots.rotateKey"), icons.refresh, pal.TextSecondary, false).Key("wh-rot-" + c.HookID).OnClick(func() {
							if _, err := mgr.RotateWebhookSecret(b.ID); err != nil {
								a.showToast(err.Error())
							} else {
								a.showToast(a.t("bots.toastKeyRotated"))
							}
						})
					})
				}
			})
		})
	}
}

func (a *App) renderBotInspMemory(pal components.Palette, botID string) {
	st := a.ensureBotsState()
	mgr := a.ensureBotsManager()

	components.CompactSegmented(pal, st.memoryFileTab, "SOUL", "MEMORY", "HEARTBEAT", "AGENTS", "JSON")

	// Mount file editors outside botsRev so chat streaming and resident refreshes
	// never remount SOUL.md / HEARTBEAT.md / AGENTS.md / bot.json or reset their scroll.
	ui.DynamicOn(st.memoryFileTab.Get, func(tab int) {
		switch tab {
		case botMemSoul, botMemHeartbeat:
			key, name, draft, update := "soul-editor-", "SOUL.md", &st.soulDraft, mgr.UpdateSoul
			storedFn := func() string {
				a.sig.botsRev.Get()
				return mgr.Soul(botID)
			}
			if tab == botMemHeartbeat {
				key, name, draft, update = "hb-editor-", "HEARTBEAT.md", &st.heartbeatDraft, mgr.UpdateHeartbeat
				storedFn = func() string {
					a.sig.botsRev.Get()
					return mgr.Heartbeat(botID)
				}
			}
			a.renderBotReactiveFile(pal, key+botID, name, draft, storedFn, func(value string, done func()) {
				if err := update(botID, value); err != nil {
					a.showToast(err.Error())
					return
				}
				done()
			})
		case botMemMemory:
			entriesMemo := ui.NewMemoFunc(func() []bots.MemoryEntry {
				a.sig.botsRev.Get()
				return mgr.MemoryEntries(botID)
			}, slices.Equal)
			ui.Dynamic(func() {
				a.renderBotMemories(pal, &st.memory, botID, entriesMemo.Get(), func(change memoryChange, done func(error)) {
					go func() {
						var err error
						switch {
						case change.forget:
							err = mgr.ForgetMemory(botID, change.ID)
						case change.ID != "":
							err = mgr.UpdateMemory(botID, change.ID, change.Fact)
						default:
							_, err = mgr.AddMemory(botID, change.Fact)
						}
						a.postOnUI(func() { done(err) })
					}()
				})
			})
		case botMemAgents:
			a.renderBotReactiveFile(pal, "agents-view-"+botID, "AGENTS.md", nil, func() string {
				a.sig.botsRev.Get()
				if cur := mgr.BotByID(botID); cur != nil {
					return bots.RenderManagedAgentsMD(cur, mgr.Store().BotDir(cur.Slug))
				}
				return ""
			}, nil)
		default:
			a.renderBotReactiveFile(pal, "json-view-"+botID, "bot.json", nil, func() string {
				a.sig.botsRev.Get()
				if cur := mgr.BotByID(botID); cur != nil {
					raw, _ := json.MarshalIndent(cur, "", "  ")
					return string(raw)
				}
				return ""
			}, nil)
		}
	})

	// Abilities (SKILL.md)
	ui.DynamicOn(func() string {
		a.sig.botsRev.Get()
		locale := a.sig.locale.Get()
		b := mgr.BotByID(botID)
		if b == nil {
			return ""
		}
		return locale + "\x00" + b.ID + "\x00" + strings.Join(b.Abilities, "\x1f")
	}, func(key string) {
		if key == "" {
			return
		}
		b := mgr.BotByID(botID)
		if b == nil {
			return
		}
		ui.Text(a.tf("bots.insp.abilities", map[string]any{"count": len(b.Abilities)})).Style(s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextMuted))
		if len(b.Abilities) > 0 {
			ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
				for _, abItem := range b.Abilities {
					ab := abItem
					components.RemovableChip(pal, "rm-ab-"+b.ID+"-"+ab, ab, icons.closeX).OnClick(func() {
						_ = mgr.RemoveAbility(b.ID, ab)
						a.showToast(a.tf("bots.toastAbilityRemoved", map[string]any{"name": ab}))
					})
				}
			})
		}
	})
	ui.Row().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		components.TextField(pal, "add-ab-input", st.newAbilityDraft, a.t("bots.addAbilityPlaceholder")).Style(s.Grow(1))
		components.SecondaryButton(pal, a.t("bots.add"), nil).Key("add-ab-btn").OnClick(func() {
			name := strings.TrimSpace(st.newAbilityDraft.Peek())
			if name == "" {
				return
			}
			st.newAbilityDraft.Set("")
			if err := mgr.AddAbility(botID, name, ""); err == nil {
				a.showToast(a.tf("bots.toastAbilityAdded", map[string]any{"name": name}))
			}
		})
	})

	// Upkeep switches + Tidy buttons
	ui.DynamicOn(func() botInspUpkeepKey {
		a.sig.botsRev.Get()
		locale := a.sig.locale.Get()
		b := mgr.BotByID(botID)
		if b == nil {
			return botInspUpkeepKey{locale: locale}
		}
		return botInspUpkeepKey{
			locale:       locale,
			present:      true,
			botID:        b.ID,
			tidyUp:       b.TidyUp,
			lookAround:   b.LookAround,
			autoMemory:   b.AutoMemory,
			autoReset:    b.AutoResetMode,
			distillProv:  b.DistillProvider,
			distillModel: b.DistillModel,
			distill:      makeBotDistillStripKey(mgr.DistillStatus(b.ID), time.Time{}),
			tidyBusy:     st.tidyBusy,
		}
	}, func(k botInspUpkeepKey) {
		if !k.present {
			return
		}
		b := mgr.BotByID(botID)
		if b == nil {
			return
		}
		tidySig := ui.NewSignal(b.TidyUp)
		lookSig := ui.NewSignal(b.LookAround)
		autoMemSig := ui.NewSignal(b.AutoMemory)
		components.Card(pal).Style(s.Padding(4, 12)).Children(func() {
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				components.SettingRow(pal, a.t("bots.autoMemoryTitle"), a.t("bots.autoMemoryDesc"), func() {
					components.Switch(pal, "sw-automem-"+b.ID, autoMemSig, a.t("bots.autoMemoryTitle"), func(bool) { _ = mgr.ToggleUpkeep(b.ID, "auto_memory") })
				})
				a.renderBotDistillSettingsAndStatus(pal, "bots-", b, mgr.DistillStatus(b.ID), func(prov, model string) {
					_ = mgr.SetDistillModel(b.ID, prov, model)
				})
				components.SettingRow(pal, a.t("bots.tidyUpTitle"), a.t("bots.tidyUpDesc"), func() {
					components.Switch(pal, "sw-tidy-"+b.ID, tidySig, a.t("bots.tidyUpTitle"), func(bool) { _ = mgr.ToggleUpkeep(b.ID, "tidy_up") })
				})
				a.renderBotAutoResetSetting(pal, "bots-", b, func(mode string) {
					_ = mgr.SetAutoResetMode(b.ID, mode)
				})
				components.SettingRow(pal, a.t("bots.lookAroundTitle"), a.t("bots.lookAroundDesc"), func() {
					components.Switch(pal, "sw-look-"+b.ID, lookSig, a.t("bots.lookAroundTitle"), func(bool) { _ = mgr.ToggleUpkeep(b.ID, "look_around") })
				})
			})
		})
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			if st.tidyBusy {
				ui.Row().Key("btn-run-tidy-busy").Style(s.Padding(6, 12), s.Radius(components.RadiusControl), s.Background(pal.SurfaceMuted), s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.Spinner().Style(s.FontSize(12), s.TextColor(pal.TextSecondary))
					ui.Text(a.t("bots.tidyingUp")).Style(s.FontSize(12), s.TextColor(pal.TextSecondary))
				})
			} else {
				components.SecondaryButton(pal, a.t("bots.runTidyUp"), nil).Key("btn-run-tidy").OnClick(func() {
					if a.Runner == nil {
						removed, _ := mgr.TidyUpBotMemory(b.ID)
						a.showToast(a.tf("bots.toastTidyDone", map[string]any{"count": removed}))
						return
					}
					st.tidyBusy = true
					a.markBots()
					go func() {
						ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
						defer cancel()
						res, err := mgr.TidyUpBotMemoryWithContext(ctx, botID)
						a.postOnUI(func() {
							st.tidyBusy = false
							if err != nil {
								a.showToast(err.Error())
							} else if res.UsedLLM {
								a.showToast(a.tf("bots.toastTidySemantic", map[string]any{"before": res.BeforeCount, "after": res.AfterCount}))
							} else {
								a.showToast(a.tf("bots.toastTidyDone", map[string]any{"count": res.Removed}))
							}
							a.markBots()
						})
					}()
				})
			}
			components.GhostButton(pal, a.t("bots.undoTidyUp"), nil, pal.TextSecondary, false).Key("btn-undo-tidy").OnClick(func() {
				if err := mgr.UndoTidyUp(b.ID); err != nil {
					a.showToast(a.t("bots.toastNoUndo"))
				} else {
					a.showToast(a.t("bots.toastUndoDone"))
				}
			})
		})
	})
}

func (a *App) botDistillTargetDisplay(provStr, modelID string) string {
	prov := Provider(parseBotProvider(provStr))
	return a.botAgentModelDisplay(prov, strings.TrimSpace(modelID), "")
}

func (a *App) botDistillStatusLabel(st bots.DistillStatus) string {
	modelLbl := a.botDistillTargetDisplay(st.Provider, st.Model)
	switch st.State {
	case bots.DistillStateRunning:
		return a.tf("bots.distill.statusRunning", map[string]any{"model": modelLbl})
	case bots.DistillStateDone:
		switch {
		case st.Added > 0 && st.Forgotten > 0:
			return a.tf("bots.distill.statusDoneChanged", map[string]any{"added": st.Added, "forgotten": st.Forgotten, "model": modelLbl})
		case st.Added > 0:
			return a.tf("bots.distill.statusDoneAdded", map[string]any{"added": st.Added, "model": modelLbl})
		case st.Forgotten > 0:
			return a.tf("bots.distill.statusDoneForgotten", map[string]any{"forgotten": st.Forgotten, "model": modelLbl})
		default:
			return a.tf("bots.distill.statusDoneNoChange", map[string]any{"model": modelLbl})
		}
	case bots.DistillStateError:
		return a.tf("bots.distill.statusError", map[string]any{"model": modelLbl, "err": truncateRunes(strings.TrimSpace(st.Error), 96)})
	default:
		return ""
	}
}

func (a *App) renderBotDistillChatStrip(
	pal components.Palette,
	keyPrefix string,
	b *bots.Bot,
	chatID string,
	status bots.DistillStatus,
	dismissedAt time.Time,
	onOpenMemory func(),
	onDismiss func(time.Time),
) {
	if b == nil || status.State == bots.DistillStateIdle {
		return
	}
	if status.ChatID != "" && chatID != "" && status.ChatID != chatID {
		return
	}
	stamp := status.FinishedAt
	if stamp.IsZero() {
		stamp = status.StartedAt
	}
	if status.State != bots.DistillStateRunning && !dismissedAt.IsZero() && !stamp.After(dismissedAt) {
		return
	}

	bg := pal.SurfaceMuted
	textCol := pal.TextSecondary
	if status.State == bots.DistillStateError {
		bg = pal.DangerBg
		textCol = pal.Danger
	}
	label := a.botDistillStatusLabel(status)

	ui.Row().Key(keyPrefix+"distill-strip-"+b.ID).Style(
		s.Width(s.Fill), s.Padding(6, 16), s.Background(bg),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.BorderSubtle),
		s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.NoShrink(true),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(7), s.Grow(1), s.MinWidth(0)).Children(func() {
			switch status.State {
			case bots.DistillStateRunning:
				ui.Spinner().Style(s.FontSize(11), s.TextColor(pal.TextSecondary), s.NoShrink(true))
			case bots.DistillStateDone:
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(components.RadiusPill), s.Background(pal.Success), s.NoShrink(true))
			case bots.DistillStateError:
				ui.Icon(icons.alertCircle).Style(s.FontSize(12), s.TextColor(pal.Danger), s.NoShrink(true))
			}
			ui.Text(label).Style(s.FontSize(11.5), s.TextColor(textCol), s.SingleLine(true), s.MinWidth(0))
			if status.State != bots.DistillStateRunning && !status.FinishedAt.IsZero() {
				ui.Text(status.FinishedAt.Local().Format("15:04")).Style(
					s.Font(pal.EffectiveMonoFont()), s.FontSize(10.5), s.FontFeatures(components.TabularNums),
					s.TextColor(pal.TextMuted), s.NoShrink(true),
				)
			}
		})
		ui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
			if onOpenMemory != nil {
				components.GhostButton(pal, a.t("bots.distill.viewMemory"), nil, pal.TextSecondary, false).
					Key(keyPrefix + "distill-open-mem-" + b.ID).
					OnClick(onOpenMemory)
			}
			if status.State != bots.DistillStateRunning && onDismiss != nil {
				components.IconButton(pal, a.t("common.close"), icons.closeX, false).
					Key(keyPrefix + "distill-dismiss-" + b.ID).
					OnClick(func() {
						ts := stamp
						if ts.IsZero() {
							ts = time.Now().UTC()
						}
						onDismiss(ts)
					})
			}
		})
	})
}

func (a *App) renderBotDistillSettingsAndStatus(
	pal components.Palette,
	keyPrefix string,
	b *bots.Bot,
	status bots.DistillStatus,
	onSelectModel func(prov, model string),
) {
	if b == nil {
		return
	}
	effProvStr, effModel, _, _ := b.EffectiveDistillTarget()
	effProv := Provider(parseBotProvider(effProvStr))
	effLabel := a.botDistillTargetDisplay(effProvStr, effModel)
	isFollow := strings.TrimSpace(b.DistillProvider) == "" && strings.TrimSpace(b.DistillModel) == ""

	desc := a.tf("bots.distill.modelCustomDesc", map[string]any{"model": effLabel})
	btnLabel := effLabel
	if isFollow {
		desc = a.tf("bots.distill.modelFollowDesc", map[string]any{"model": effLabel})
		btnLabel = a.t("bots.distill.followBot")
	}

	components.SettingRow(pal, a.t("bots.distill.modelTitle"), desc, func() {
		var mdlBtn ui.Element
		active := a.ModelPicker.Open && a.ModelPicker.ForBots && a.ModelPicker.BotTarget == "distill" && a.ModelPicker.BotID == b.ID
		bg := pal.Surface
		borderCol := pal.Border
		if active {
			bg = pal.SurfaceActive
			borderCol = pal.BorderStrong
		}
		mdlBtn = ui.ButtonBase().Key(keyPrefix+"distill-model-"+b.ID).Label(btnLabel).Tooltip(effLabel).Style(
			s.MaxWidth(168), s.Padding(5, 9), s.Radius(8),
			s.Background(bg), s.BorderWidth(1), s.BorderColor(borderCol),
			s.Align(s.Center), s.Gap(6), s.Cursor(s.CursorPointer),
			s.Hover(s.Background(pal.SurfaceHover), s.BorderColor(pal.BorderStrong)), components.HoverTransition,
		).OnClick(func() {
			a.openBotDistillModelPicker(b, mdlBtn.Bounds(), onSelectModel)
		})
		mdlBtn.Children(func() {
			renderProviderIcon(effProv, 13, pal)
			ui.Text(btnLabel).Style(s.FontSize(11.5), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text), s.SingleLine(true), s.MinWidth(0))
			ui.Icon(icons.chevronD).Style(s.FontSize(10), s.TextColor(pal.TextMuted), s.NoShrink(true))
		})
	})

	if status.State != bots.DistillStateIdle {
		ui.Box().Key(keyPrefix+"distill-insp-status-"+b.ID).Style(
			s.Width(s.Fill), s.Padding(8, 0), s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.BorderSubtle),
		).Children(func() {
			components.Inset(pal).Style(s.Width(s.Fill), s.Padding(7, 10)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Grow(1), s.MinWidth(0)).Children(func() {
						switch status.State {
						case bots.DistillStateRunning:
							ui.Spinner().Style(s.FontSize(11), s.TextColor(pal.TextSecondary), s.NoShrink(true))
						case bots.DistillStateDone:
							ui.Box().Style(s.Width(6), s.Height(6), s.Radius(components.RadiusPill), s.Background(pal.Success), s.NoShrink(true))
						case bots.DistillStateError:
							ui.Box().Style(s.Width(6), s.Height(6), s.Radius(components.RadiusPill), s.Background(pal.Danger), s.NoShrink(true))
						}
						col := pal.TextSecondary
						if status.State == bots.DistillStateError {
							col = pal.Danger
						}
						ui.Text(a.botDistillStatusLabel(status)).Style(s.FontSize(11), s.TextColor(col), s.MinWidth(0))
					})
					if status.State != bots.DistillStateRunning && !status.FinishedAt.IsZero() {
						ui.Text(status.FinishedAt.Local().Format("15:04")).Style(
							s.Font(pal.EffectiveMonoFont()), s.FontSize(10), s.FontFeatures(components.TabularNums),
							s.TextColor(pal.TextMuted), s.NoShrink(true),
						)
					}
				})
			})
		})
	}
}

func (a *App) renderBotAutoResetSetting(
	pal components.Palette,
	keyPrefix string,
	b *bots.Bot,
	onSelect func(mode string),
) {
	if b == nil {
		return
	}
	cur := bots.NormalizeAutoResetMode(b.AutoResetMode)
	opts := []struct {
		mode  string
		label string
	}{
		{bots.AutoResetOff, a.t("bots.autoResetOff")},
		{bots.AutoResetIdle4h, a.t("bots.autoResetIdle4h")},
		{bots.AutoResetIdle12h, a.t("bots.autoResetIdle12h")},
		{bots.AutoResetDaily, a.t("bots.autoResetDaily")},
	}
	ui.Column().Key(keyPrefix+"autoreset-row-"+b.ID).Style(
		s.Width(s.Fill), s.Padding(10, 0), s.Gap(8),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.BorderSubtle),
	).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
			ui.Text(a.t("bots.autoResetTitle")).Style(
				s.FontSize(13), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text),
			)
			ui.Text(a.t("bots.autoResetDesc")).Style(
				s.FontSize(12), s.TextColor(pal.TextSecondary), s.LineHeight(1.4),
			)
		})
		ui.Row().Style(
			s.Width(s.Fill), s.Padding(3), s.Gap(2), s.Radius(11),
			s.Background(pal.SurfaceMuted), s.BorderWidth(1), s.BorderColor(pal.BorderSubtle),
			s.Align(s.Center), s.Columns(s.Repeat(len(opts), s.Fr(1).MinContent())),
		).Children(func() {
			for _, item := range opts {
				opt := item
				active := cur == opt.mode
				btnAttrs := []s.Attr{
					s.Padding(4, 4), s.Radius(8), s.Justify(s.Center), s.Align(s.Center),
					s.Cursor(s.CursorPointer), s.NoShrink(true),
					components.HoverTransition,
				}
				if active {
					btnAttrs = append(btnAttrs,
						s.Background(pal.Surface),
						s.BorderWidth(1), s.BorderColor(pal.Border),
						s.TextColor(pal.Text),
					)
				} else {
					btnAttrs = append(btnAttrs,
						s.TextColor(pal.TextMuted),
						s.Hover(s.Background(pal.SurfaceHover.Alpha(0.55)), s.TextColor(pal.Text)),
					)
				}
				ui.ButtonBase().Key(keyPrefix + "autoreset-" + b.ID + "-" + opt.mode).Label(opt.label).Style(btnAttrs...).OnClick(func() {
					if !active && onSelect != nil {
						onSelect(opt.mode)
					}
				}).Children(func() {
					ui.Text(opt.label).Style(
						s.FontSize(11), s.FontWeight(components.WeightMedium), s.SingleLine(true),
					)
				})
			}
		})
	})
}

func (a *App) renderBotInspSecurity(pal components.Palette, b *bots.Bot) {
	st := a.ensureBotsState()
	mgr := a.ensureBotsManager()

	// Who can ask + Keep only me
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
		ui.Text(a.t("bots.insp.whoCanAsk")).Style(s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextMuted))
		components.GhostButton(pal, a.t("bots.keepOnlyMe"), nil, pal.Danger, false).Key("btn-keep-only-me").OnClick(func() {
			_, _ = mgr.KeepOnlyOwner(b.ID)
			a.showToast(a.t("bots.toastKeepOnlyMe"))
		})
	})
	components.Card(pal).Style(s.Padding(10, 12)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			for _, u := range b.WhoCanAsk {
				ui.Row().Key("who-"+u.Channel+"-"+u.ID).Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(a.botSenderLabel(u.Name)+" · "+u.Source).Style(s.FontSize(12), s.TextColor(pal.Text))
					if strings.EqualFold(u.Role, "owner") {
						components.Badge(pal.SuccessBg, pal.Success, a.botRoleLabel(u.Role))
					} else {
						components.Badge(pal.SurfaceMuted, pal.TextSecondary, a.botRoleLabel(u.Role))
					}
				})
			}
			ui.Row().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				components.TextField(pal, "who-add-input", st.newUserDraft, a.t("bots.addCallerPlaceholder")).Style(s.Grow(1))
				components.SecondaryButton(pal, a.t("bots.add"), nil).Key("who-add-btn").OnClick(func() {
					name := strings.TrimSpace(st.newUserDraft.Peek())
					if name == "" {
						return
					}
					st.newUserDraft.Set("")
					_ = mgr.AddAllowedUser(b.ID, bots.AllowedUser{Name: name, Role: "Member", Source: "Channels"})
				})
			})
			components.Inset(pal).Style(s.Padding(8, 10)).Children(func() {
				ui.Text(a.t("bots.whoCanAskHint")).Style(s.FontSize(11), s.TextColor(pal.TextSecondary))
			})
		})
	})

	// What it can reach (with live toggleable Authorized Repositories)
	ui.Text(a.t("bots.insp.whatCanReach")).Style(s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextMuted))
	components.Card(pal).Style(s.Padding(10, 12)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(7)).Children(func() {
			repos := strings.Join(b.AllowedRepos, ", ")
			if repos == "" {
				repos = a.t("bots.noneRepos")
			}
			ui.Text(a.tf("bots.reachRepos", map[string]any{"repos": repos})).Style(s.FontSize(12), s.TextColor(pal.TextSecondary))
			setProject := func(ref string, enabled bool) {
				var next []string
				for _, existing := range b.AllowedRepos {
					// An explicit path replaces the legacy grant for the entire basename.
					if existing == ref || (filepath.IsAbs(ref) && strings.EqualFold(existing, filepath.Base(ref))) {
						continue
					}
					next = append(next, existing)
				}
				if enabled {
					next = append(next, ref)
				}
				_ = mgr.SetAllowedRepos(b.ID, next)
			}
			browse := func() {
				a.pickBotRepoFolder(func(ref string) { setProject(ref, true) })
			}
			if len(a.Repos) > 0 {
				ui.Text(a.t("bots.reachReposToggleHint")).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
				allowedSet := map[string]bool{}
				for _, rn := range b.AllowedRepos {
					allowedSet[rn] = true
				}
				ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true)).Children(func() {
					for _, repoItem := range a.localBotProjects(b.AllowedRepos) {
						rName := repoItem.Name
						on := allowedSet[rName]
						btn := ui.ButtonBase().Key("bot-repo-tog-"+b.ID+"-"+rName).Label("@"+rName).Tooltip(rName).Style(
							s.Padding(4, 9), s.Radius(components.RadiusPill), s.BorderWidth(1),
							s.Align(s.Center), s.Gap(5), s.Cursor(s.CursorPointer), components.HoverTransition,
						).OnClick(func() {
							setProject(rName, !on)
						})
						if on {
							btn.Style(s.Background(pal.SurfaceActive), s.BorderColor(pal.BorderStrong))
						} else {
							btn.Style(s.Background(pal.Surface), s.BorderColor(pal.Border), s.Hover(s.Background(pal.SurfaceHover)))
						}
						btn.Children(func() {
							if on {
								ui.Icon(icons.check).Style(s.FontSize(11), s.TextColor(pal.Success))
							}
							ui.Text(botProjectLabel(rName)).Style(s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text), s.SingleLine(true))
						})
					}
					components.GhostButton(pal, a.t("bots.modal.browseFolder"), icons.plus, pal.TextSecondary, false).Key("bot-repo-browse-" + b.ID).OnClick(browse)
				})
			} else {
				components.GhostButton(pal, a.t("bots.modal.browseFolder"), icons.plus, pal.TextSecondary, false).Key("bot-repo-browse-empty-" + b.ID).OnClick(browse)
			}
			ui.Text(a.t("bots.reachSecrets")).Style(s.FontSize(12), s.TextColor(pal.TextSecondary))
			ui.Text(a.t("bots.reachFence")).Style(s.FontSize(12), s.TextColor(pal.TextSecondary))
		})
	})

	// Permission Mode + Pause
	pauseSig := ui.NewSignal(b.Paused)
	components.Card(pal).Style(s.Padding(4, 12)).Children(func() {
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			components.SettingRow(pal, a.t("bots.permissionMode"), a.t("bots.permissionModeDesc"), func() {
				var permTrig ui.Element
				permTrig = ui.ButtonBase().Key("bot-perm-dropdown").Label(a.botPermissionLabel(b.PermissionMode)).Style(
					s.Padding(6, 10), s.Radius(components.RadiusControl), s.Background(pal.Surface),
					s.BorderWidth(1), s.BorderColor(pal.Border), s.Align(s.Center), s.Gap(6), s.Cursor(s.CursorPointer),
					s.Hover(s.Background(pal.SurfaceMuted), s.BorderColor(pal.BorderStrong)), components.HoverTransition,
				).OnClick(func() {
					a.openBotPermPicker(b.ID, false, permTrig.Bounds())
				})
				permTrig.Children(func() {
					fg := pal.Text
					if strings.EqualFold(b.PermissionMode, "Full access") {
						fg = pal.Danger
					}
					ui.Text(a.botPermissionLabel(b.PermissionMode)).Style(s.FontSize(12), s.FontWeight(components.WeightMedium), s.TextColor(fg), s.SingleLine(true))
					ui.Icon(icons.chevronD).Style(s.FontSize(11), s.TextColor(pal.TextMuted), s.NoShrink(true))
				})
			})
			components.SettingRow(pal, a.t("bots.pauseTitle"), a.t("bots.pauseDesc"), func() {
				components.Switch(pal, "bot-pause-sw-"+b.ID, pauseSig, a.t("bots.pauseTitle"), func(bool) {
					_, _ = mgr.TogglePause(b.ID)
				})
			})
		})
	})

	// Danger zone: Delete Bot
	ui.Text(a.t("bots.dangerZoneTitle")).Style(s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.Danger))
	components.Card(pal).Style(s.Padding(4, 12)).Children(func() {
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			components.SettingRow(pal, a.t("bots.deleteBot"), a.t("bots.deleteBotDesc"), func() {
				components.GhostButton(pal, a.t("bots.deleteBot"), icons.trash, pal.Danger, false).Key("bot-insp-delete-btn").OnClick(func() {
					a.openDeleteBotConfirm(b)
				})
			})
		})
	})
}

func (a *App) renderBotInspDiff(pal components.Palette, b *bots.Bot) {
	st := a.ensureBotsState()
	if len(b.Workers) == 0 {
		components.Inset(pal).Style(s.Padding(14)).Children(func() {
			ui.Text(a.t("bots.insp.noDiff")).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
		})
		return
	}
	w := b.Workers[0]
	for _, wk := range b.Workers {
		if wk.ID == st.activeWkID || wk.ID == st.diffWorkerID {
			w = wk
			break
		}
	}

	// Header + actions
	components.Card(pal).Style(s.Padding(10, 12)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6)).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(6), s.MinWidth(0)).Children(func() {
						ui.Text(w.RepoName+" · "+w.Branch).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(12), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text), s.SingleLine(true), s.MinWidth(0))
						if w.Status == bots.WorkerStatusMissing {
							a.renderBotWorkerStatusPill(pal, w.Status)
						}
					})
					if w.Status != bots.WorkerStatusMissing {
						added, deleted, count := w.Added, w.Removed, w.FilesCount
						if st.diffWorkerID == w.ID && len(st.diffFiles) > 0 {
							added, deleted, count = 0, 0, len(st.diffFiles)
							for _, f := range st.diffFiles {
								added += f.Added
								deleted += f.Deleted
							}
						}
						ui.Text(fmt.Sprintf("+%d -%d (%d)", added, deleted, count)).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(11), s.FontFeatures(components.TabularNums), s.TextColor(pal.Success))
					}
				})
				components.GhostButton(pal, a.t("bots.diff.refresh"), icons.refresh, pal.TextSecondary, false).Key("insp-diff-refresh").OnClick(func() {
					a.refreshBotWorkerDiffsAsync(b, w)
				})
			})
			ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
				if w.Status != bots.WorkerStatusMissing {
					components.PrimaryButton(pal, a.t("bots.diff.pushPR"), icons.pullRequest).Key("insp-diff-push").OnClick(func() {
						a.pushBotWorkerPRAsync(b, w, false)
					})
				}
				components.SecondaryButton(pal, a.t("bots.moveToChat"), nil).Key("insp-diff-move").OnClick(func() {
					a.openMoveWorktreeModal(b.ID, w.ID)
				})
				components.GhostButton(pal, a.t("bots.stepIn"), nil, pal.TextSecondary, false).Key("insp-diff-step").OnClick(func() {
					a.openBotWorker(b.ID, w.ID)
				})
				components.GhostButton(pal, a.t("bots.removeWorker"), icons.trash, pal.Danger, false).Key("insp-diff-remove").OnClick(func() {
					a.removeBotWorker(b.ID, w.ID)
				})
			})
		})
	})

	// Unified | Split switcher
	components.Segmented(pal, st.diffLayout, true, a.t("bots.diff.unified"), a.t("bots.diff.split"))

	if st.diffLoading && st.diffWorkerID == w.ID {
		components.Inset(pal).Style(s.Padding(12)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(7)).Children(func() {
				ui.Spinner().Style(s.FontSize(12), s.TextColor(pal.TextMuted))
				ui.Text(a.t("bots.diff.loading")).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
			})
		})
		return
	}

	files := st.diffFiles
	if st.diffWorkerID != w.ID {
		files = nil
	}
	if len(files) == 0 {
		components.Inset(pal).Style(s.Padding(12)).Children(func() {
			ui.Column().Style(s.Gap(6)).Children(func() {
				if w.Status == bots.WorkerStatusMissing {
					ui.Text(a.t("bots.workerMissingDiff")).Style(s.FontSize(12), s.TextColor(pal.Danger))
				} else {
					if w.Summary != "" {
						ui.Text(w.Summary).Style(s.FontSize(12), s.TextColor(pal.TextSecondary))
					}
					ui.Text(a.t("bots.diff.clean")).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
				}
			})
		})
		return
	}

	// File selector pills
	ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Wrap(true)).Children(func() {
		for idx, f := range files {
			i := idx
			cur := i == st.diffSelected
			btn := ui.ButtonBase().Key(fmt.Sprintf("bot-diff-file-%d-%s", i, f.Path)).Label(f.Name).Style(
				s.Padding(4, 8), s.Radius(8), s.BorderWidth(1), s.Cursor(s.CursorPointer), s.Gap(5), s.Align(s.Center),
			).OnClick(func() {
				st.diffSelected = i
				a.markBots()
			})
			if cur {
				btn.Style(s.Background(pal.SurfaceActive), s.BorderColor(pal.BorderStrong))
			} else {
				btn.Style(s.Background(pal.Surface), s.BorderColor(pal.Border), s.Hover(s.Background(pal.SurfaceHover)))
			}
			btn.Children(func() {
				ui.Text(f.Name).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(11), s.TextColor(pal.Text), s.SingleLine(true))
				ui.Text(fmt.Sprintf("+%d -%d", f.Added, f.Deleted)).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(10), s.TextColor(pal.Success), s.SingleLine(true))
			})
		}
	})

	sel := st.diffSelected
	if sel < 0 || sel >= len(files) {
		sel = 0
	}
	df := files[sel]
	if df != nil && df.PanelDiff != nil {
		wantLayout := editor.DiffUnified
		if st.diffLayout.Get() == 1 {
			wantLayout = editor.DiffSplit
		}
		prev := df.PanelDiff
		next := &editor.DiffState{
			Old:             prev.Old,
			New:             prev.New,
			Layout:          wantLayout,
			Inline:          prev.Inline,
			Indicators:      prev.Indicators,
			LineSelection:   prev.LineSelection,
			Wrap:            prev.Wrap,
			ExpandUnchanged: prev.ExpandUnchanged,
			Font:            prev.Font,
		}
		next.Font.Family = pal.EffectiveMonoFont()
		a.bindDiffSplit(next)
		df.PanelDiff = next
		components.Card(pal).Style(s.Width(s.Fill), s.Height(280), s.Overflow(s.Clip)).Children(func() {
			diffEl := editor.DiffView(next).Style(s.Width(s.Fill), s.Height(s.Fill))
			bindDiffEditCommandRefresh(diffEl, next)
		})
	}
}
