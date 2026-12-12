package coveui

import (
	"strings"
	"unicode"

	"cove/internal/agent"
	"cove/internal/components"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) goalHint(p Provider, available bool) string {
	if p == ProviderDroid {
		return a.t("goal.missions")
	}
	if !available && (p == ProviderPi || p == ProviderCline) {
		return a.t("goal.plugin")
	}
	if !available {
		return a.t("goal.check")
	}
	return a.t("goal.mode")
}

// Only Codex exposes a structured snapshot. Let other agents answer status
// queries themselves instead of inferring a goal's lifecycle from prose.
func (a *App) renderGoalCommands(pal components.Palette, pane *ChatPane, tab *ChatTab, t *Thread, draft string) {
	if tab.pendingSwitch != nil || tab.edit != nil || t.Provider == ProviderCodex {
		return
	}
	a.trackChat(&t.turnRev)
	trackRev(&t.sessionRev)
	provider := agent.Provider(t.Provider)
	editing := agent.IsGoalCommand(provider, draft)
	if !editing && t.goalFallback == "" {
		return
	}
	key := "goal-commands-" + pane.ID + "-" + tab.ID
	ui.Row().Key(key).Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(4), style.Wrap(true)).Children(func() {
		available := t.supportsGoal()
		hint := a.goalHint(t.Provider, available)
		if !editing {
			hint = a.t("goal.tuiOnly")
		}
		ui.Text(hint).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.FontSize(12), style.TextColor(pal.TextSecondary)).Tooltip(hint)
		if available && editing {
			for _, control := range agent.GoalControls(provider) {
				prompt := strings.Replace(control.Prompt, "/goal", goalPrefix(t.Provider, t), 1)
				components.GhostButton(pal, a.t(control.LabelKey), nil, pal.TextSecondary, false).Key(key + control.LabelKey).Tooltip(prompt).OnClick(func() {
					a.focusPane(pane)
					if a.checkAgentCLI(t.Provider) && !a.isRemovingWorktree(t) {
						a.sendOrQueuePrompt(tab, t, prompt, nil, nil)
						a.Sync()
					}
				})
			}
		}
		components.GhostButton(pal, a.t("goal.openTUI"), icons.terminal, pal.TextSecondary, false).Key(key + "-open").OnClick(func() {
			a.focusPane(pane)
			tab.ensureViewModeSig().Set(1)
		})
		if t.goalFallback != "" {
			components.IconButton(pal, a.t("rename.cancel"), icons.closeX, false).Key(key + "-dismiss").OnClick(func() { t.goalFallback = ""; a.markChat() })
		}
	})
}

// Insert only on an explicit click, once the terminal is ready. A multiline
// paste may submit commands in a CLI without bracketed paste support.
func (a *App) renderTerminalGoals(pal components.Palette, pane *ChatPane, tab *ChatTab, t *Thread) {
	key := "goal-terminal-" + pane.ID + "-" + tab.ID
	provider := agent.Provider(t.Provider)
	prompt := t.goalFallback
	if agent.IsGoalCommand(provider, tab.ComposerInput) {
		prompt = tab.ComposerInput
	}
	if prompt == "" {
		prompt = goalPrefix(t.Provider, nil) + " "
	}
	var objective string
	if t.Provider == ProviderDroid {
		_, objective = agent.SplitSlashCommand(prompt)
		prompt = "/missions"
	}
	ui.Row().Key(key).Style(style.Width(style.Fill), style.Padding(4, 12), style.Align(style.Center), style.Gap(4), style.Wrap(true), style.Background(pal.SurfaceMuted)).Children(func() {
		hint := a.goalHint(t.Provider, t.supportsGoal())
		if t.Provider != ProviderDroid && t.Provider != ProviderPi && t.Provider != ProviderCline {
			hint = prompt
		}
		ui.Text(hint).Tooltip(prompt).Style(style.FontSize(12), style.TextColor(pal.TextSecondary), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
		insert := func(label, text string) {
			components.GhostButton(pal, a.t(label), nil, pal.TextSecondary, false).Key(key + label).Tooltip(text).OnClick(func() {
				a.focusPane(pane)
				if term := t.AgentTerm; term != nil {
					term.Paste(text)
				}
			})
		}
		pasteOrCopy := func(label, text string) {
			if t.AgentTerm != nil && strings.IndexFunc(text, unicode.IsControl) < 0 {
				insert(label, text)
				return
			}
			if label == "goal.insert" {
				label = "goal.copy"
			}
			components.GhostButton(pal, a.t(label), icons.copyIcon, pal.TextSecondary, false).Key(key + label).Tooltip(text).OnClick(func() { a.writeClipboardText(text) })
		}
		pasteOrCopy("goal.insert", prompt)
		if objective != "" {
			pasteOrCopy("goal.objective", objective)
		}
		if t.AgentTerm != nil {
			for _, c := range agent.GoalControls(provider) {
				insert(c.LabelKey, c.Prompt)
			}
		}
	})
}
