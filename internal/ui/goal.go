package coveui

import (
	"strings"

	"cove/internal/agent"
	"cove/internal/components"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Cove uses the Codex goal API directly. Other sessions opt in through their
// command list, which can vary by version, worktree, or installed plugins.
func (t *Thread) supportsGoal() bool {
	if t.Provider == ProviderCodex {
		return !t.goalUnsupported
	}
	return agent.GoalCommand(agent.Provider(t.Provider), t.AvailableCommands) != ""
}

func goalPrefix(p Provider, t *Thread) string {
	if t != nil {
		if cmd := agent.GoalCommand(agent.Provider(p), t.AvailableCommands); cmd != "" {
			return "/" + cmd
		}
	}
	if p == ProviderDroid {
		return "/missions"
	}
	return "/goal"
}

func (a *App) renderGoalToggle(pal components.Palette, pane *ChatPane, tab *ChatTab, t *Thread, provider Provider, draft *ui.Signal[string], area *ui.TextAreaElement, surface ui.Element, surfaceSize ui.Reader[ui.Size]) {
	ui.Dynamic(func() {
		active := agent.IsGoalCommand(agent.Provider(provider), draft.Get())
		label := a.t("goal.mode")
		if provider == ProviderDroid {
			label = a.t("goal.missions")
		} else if t != nil && !t.supportsGoal() {
			label = a.t("goal.check")
		}
		key := "goal-" + pane.ID + "-" + tab.ID
		toggle := func() {
			a.focusPane(pane)
			text := draft.Peek()
			if active {
				name, _ := agent.SplitSlashCommand(text)
				text = strings.TrimPrefix(strings.TrimLeft(text, " \t\r\n"), "/"+name)
				text = strings.TrimPrefix(text, " ")
			} else {
				text = goalPrefix(provider, t) + " " + text
			}
			draft.Set(text)
			area.Focus()
			end := len([]rune(text))
			area.SetTextSelection(end, end)
		}
		if !active || t == nil || provider == ProviderCodex {
			components.IconButton(pal, label, icons.goal, active).Key(key).Tooltip(label).OnClick(toggle)
			return
		}
		// Keep the target a one-click toggle even when the action menu is available.
		group := ui.Row().Key(key+"-group").Style(style.Align(style.Center), style.Background(pal.SurfaceActive), style.Radius(8), style.NoShrink(true))
		group.Children(func() {
			// Subscribe here so resizing the goal label cannot rebuild sibling buttons mid-click.
			if len(a.Panes) > 1 || surfaceSize.Get().Width < 560 || !t.supportsGoal() || provider == ProviderDroid {
				components.IconButton(pal, label, icons.goal, false).Key(key).Style(style.TextColor(pal.Text)).Tooltip(label).OnClick(toggle)
			} else {
				components.GhostButton(pal, label, icons.goal, pal.Text, false).Key(key).Style(style.Height(28), style.Padding(0, 8), style.Radius(8)).OnClick(toggle)
			}
			ui.Box().Style(style.Width(1), style.Height(14), style.Background(pal.BorderStrong))
			actions := a.t("goal.actions")
			components.IconButton(pal, actions, icons.chevronD, false).Key(key+"-actions").Style(style.Width(24), style.TextColor(pal.TextSecondary)).Tooltip(actions).OnClick(func() {
				a.focusPane(pane)
				anchor := group.Bounds()
				if top := surface.Bounds().Y; top >= 220 {
					anchor.Y = top
				}
				a.openSimplePicker("goal", pane, tab, anchor)
			})
		})
	})
}

func (a *App) renderGoal(pal components.Palette, pane *ChatPane, tab *ChatTab, t *Thread) {
	g := t.goal
	if g == nil || t.Provider != ProviderCodex || tab.pendingSwitch != nil {
		return
	}
	// A stopped or failed process cannot keep working. The stored goal can
	// still be resumed explicitly, even if Codex last reported it as active.
	status := g.Status
	if status == "active" && t.RunHandle == nil {
		status = "idle"
	}
	key := "goal-" + pane.ID + "-" + tab.ID + "-"
	action := func(cmd string) {
		components.GhostButton(pal, a.t("goal."+cmd), nil, pal.TextSecondary, false).Key(key + cmd).OnClick(func() {
			a.focusPane(pane)
			if t.goal == g && !a.isRemovingWorktree(t) && a.checkAgentCLI(t.Provider) {
				a.sendGoalCommand(tab, t, "/goal "+cmd)
				a.markChat()
			}
		})
	}
	ui.Row().Key(key+"status").Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(4)).Children(func() {
		ui.Icon(icons.goal).Style(style.FontSize(13), style.TextColor(pal.TextSecondary))
		ui.Text(a.t("goal."+status)).Style(style.FontSize(12), style.FontWeight(components.WeightMedium), style.TextColor(pal.Text), style.NoShrink(true))
		ui.Text(g.Objective).Tooltip(g.Objective).Style(style.Grow(1), style.MinWidth(0), style.FontSize(12), style.TextColor(pal.TextSecondary), style.SingleLine(true))
		switch status {
		case "active":
			action("pause")
		case "idle", "paused", "blocked", "usageLimited", "budgetLimited":
			action("resume")
		}
		action("clear")
	})
}

func (a *App) sendGoalCommand(tab *ChatTab, t *Thread, text string) {
	if t.RunHandle == nil {
		a.sendOrQueuePrompt(tab, t, text, nil, nil)
		return
	}
	// Goal controls must reach the live server even while a turn is running.
	// Never cancel the turn or resubmit the command if a live request fails.
	if t.background != nil {
		a.steerBackgroundRun(t, QueuedMessage{Text: text})
		return
	}
	h := t.RunHandle
	go func() {
		if !h.Steer(text, nil) {
			a.postOnUI(func() {
				if a.threadByID(t.ID) == t {
					a.toast(a.t("goal.failed"))
				}
			})
		}
	}()
}

func codexGoalCommand(t *Thread, text string) bool {
	name, _ := agent.SplitSlashCommand(text)
	return t.Provider == ProviderCodex && name == "goal"
}
