package coveui

import (
	"strings"
	"unicode"
	"unicode/utf8"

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

func (a *App) renderGoalToggle(pal components.Palette, pane *ChatPane, tab *ChatTab, t *Thread, provider Provider, draft *ui.Signal[string], area *ui.TextAreaElement, surface ui.Element) {
	ui.Dynamic(func() {
		active := agent.IsGoalCommand(agent.Provider(provider), draft.Get())
		label := a.t("goal.mode")
		if provider == ProviderDroid {
			label = a.t("goal.missions")
		} else if !active && t != nil && !t.supportsGoal() {
			label = a.t("goal.check")
		}
		key := "goal-" + pane.ID + "-" + tab.ID
		toggle := func() {
			a.focusPane(pane)
			text := draft.Peek()
			if active {
				name, _ := agent.SplitSlashCommand(text)
				text = strings.TrimPrefix(strings.TrimLeftFunc(text, unicode.IsSpace), "/"+name)
				// Remove just the command separator so indentation and trailing spaces survive.
				if rest, ok := strings.CutPrefix(text, "\r\n"); ok {
					text = rest
				} else {
					_, n := utf8.DecodeRuneInString(text)
					text = text[n:]
				}
			} else {
				text = goalPrefix(provider, t) + " " + text
			}
			draft.Set(text)
			area.Focus()
			end := len([]rune(text))
			area.SetTextSelection(end, end)
		}
		if !active {
			components.IconButton(pal, label, icons.goal, false).Key(key).Tooltip(label).OnClick(toggle)
			return
		}
		chip := ui.Row().Key(key+"-chip").Style(style.Align(style.Center), style.Height(28), style.Radius(components.RadiusPill), style.Background(pal.SurfaceActive), style.NoShrink(true), style.Padding(0, 2, 0, 0))
		chip.Children(func() {
			if t == nil || provider == ProviderCodex {
				ui.Row().Style(style.Padding(0, 4, 0, 9), style.Align(style.Center), style.Gap(5)).Children(func() {
					ui.Icon(icons.goal).Style(style.FontSize(13), style.TextColor(pal.Text))
					ui.Text(label).Style(style.FontSize(12), style.FontWeight(components.WeightMedium), style.SingleLine(true), style.TextColor(pal.Text))
				})
			} else {
				actions := a.t("goal.actions")
				components.GhostButton(pal, label, icons.goal, pal.Text, false).Key(key+"-actions").Label(actions).Tooltip(actions).
					Style(style.Height(28), style.Padding(0, 4, 0, 9), style.Radius(components.RadiusPill)).OnClick(func() {
					a.focusPane(pane)
					anchor := chip.Bounds()
					if top := surface.Bounds().Y; top >= 220 {
						anchor.Y = top
					}
					a.openSimplePicker("goal", pane, tab, anchor)
				})
			}
			remove := a.t("goal.removePrefix")
			components.IconButton(pal, remove, icons.closeX, false).Key(key+"-remove").Tooltip(remove).
				Style(style.Width(24), style.Height(24), style.Radius(components.RadiusPill), style.TextColor(pal.TextSecondary)).OnClick(toggle)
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
