package coveui

import (
	"fmt"
	"time"

	"cove/internal/components"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) renderGoal(pal components.Palette, pane *ChatPane, tab *ChatTab, t *Thread) {
	trackRev(&t.sessionRev)
	g := t.goal
	if g == nil || tab.pendingSwitch != nil || tab.edit != nil || t.SessionID == "" {
		return
	}
	status := g.Status
	if status == "active" && t.RunHandle == nil {
		status = "idle"
	}
	key := "goal-" + pane.ID + "-" + tab.ID + "-"
	button := func(name string, icon *ui.SVG, active bool, click func()) {
		label := a.t("goal." + name)
		components.IconButton(pal, label, icon, active).Key(key+name).Tooltip(label).Style(style.Width(24), style.Height(24)).OnClick(func() {
			if t.goal == g && t.ID == tab.ThreadID {
				a.focusPane(pane)
				click()
				a.markChat()
			}
		})
	}
	action := func(cmd string) {
		button(cmd, goalControlIcon("goal."+cmd), false, func() {
			if !a.isRemovingWorktree(t) && a.checkAgentCLI(t.Provider) {
				a.sendGoalCommand(tab, t, "/goal "+cmd)
			}
		})
	}
	ui.Column().Key(key+"banner").Style(style.Width(style.Fill), style.Gap(4), style.Padding(0, 6)).Children(func() {
		ui.Row().Key(key+"status").Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(4)).Children(func() {
			ui.Icon(icons.goal).Style(style.FontSize(14), style.TextColor(pal.TextSecondary))
			label := a.t(goalStatusKey(t.Provider, status))
			ui.Text(label).Style(style.FontSize(12), style.FontWeight(components.WeightMedium), style.TextColor(pal.Text), style.NoShrink(true))
			preview := g.Objective
			if tab.goalExpanded {
				preview = ""
			}
			ui.Text(preview).Tooltip(g.Objective).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.FontSize(12), style.TextColor(pal.TextSecondary))
			if status == "active" || g.TimeUsedSeconds > 0 {
				elapsed := ui.NewSignal("")
				var cancel func()
				var tick func()
				tick = func() {
					if t.goal != g {
						return
					}
					elapsed.Set((time.Duration(t.goalSeconds(time.Now())) * time.Second).String())
					if status == "active" {
						cancel = a.uiCtx.After(time.Second, tick)
					}
				}
				tick()
				ui.OnCleanup(func() {
					if cancel != nil {
						cancel()
					}
				})
				ui.Text(elapsed).Style(style.FontSize(11), style.TextColor(pal.TextMuted), style.NoShrink(true))
			}
			// On restore, allow the CLI to rediscover its commands. An explicitly
			// empty list means this session no longer accepts goal commands.
			if t.supportsGoal() || t.AvailableCommands == nil && t.Provider != ProviderCodex {
				if status == "usageLimited" && t.Provider == ProviderCodex && a.quota.tracked[ProviderCodex] && t.RunHandle == nil {
					name := "autoResume"
					if t.resumeOnQuota {
						name = "cancelAutoResume"
					}
					button(name, icons.refresh, t.resumeOnQuota, func() { t.resumeOnQuota = !t.resumeOnQuota })
				}
				if t.Provider != ProviderClaude {
					switch status {
					case "active":
						action("pause")
					case "paused", "idle", "blocked", "usageLimited":
						action("resume")
					}
				}
				action("clear")
			}
			if tab.goalExpanded {
				button("collapse", icons.chevronsIn, false, func() { tab.goalExpanded = false })
			} else {
				button("expand", icons.chevronD, false, func() { tab.goalExpanded = true })
			}
		})
		if tab.goalExpanded {
			ui.ScrollView().Key(key+"details").Style(style.Width(style.Fill), style.MaxHeight(144)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Padding(4, 10, 8, 18), style.Gap(6)).Children(func() {
					ui.Text(g.Objective).Style(style.Width(style.Fill), style.FontSize(13), style.TextColor(pal.Text)).Selectable()
					if g.TokensUsed > 0 || g.TokenBudget > 0 {
						count := fmt.Sprint(g.TokensUsed)
						if g.TokenBudget > 0 {
							count += fmt.Sprintf(" / %d", g.TokenBudget)
						}
						ui.Text(a.tf("chat.tokensUsed", map[string]any{"count": count})).Style(style.FontSize(12), style.TextColor(pal.TextSecondary))
					}
					if g.LastCheck != "" {
						ui.Text(a.tf("goal.checkNumber", map[string]any{"count": g.Checks})).Style(style.FontSize(12), style.TextColor(pal.TextMuted))
						ui.Text(g.LastCheck).Style(style.Width(style.Fill), style.FontSize(12), style.TextColor(pal.TextSecondary)).Selectable()
					}
				})
			})
		}
	})
}
