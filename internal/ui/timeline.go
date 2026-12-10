package coveui

import (
	"slices"

	"cove/internal/components"
	"cove/internal/core"
)

type activityGroup struct {
	prose         string
	end           int
	items         []*ToolCallItem
	question      bool
	afterQuestion bool
}

type replyProse struct {
	before, after string
	questionEnd   int
}

func (m *Message) activityGroups(reply replyProse) []activityGroup {
	if m.Tools == nil {
		return nil
	}
	prose := core.TurnProse{Before: reply.before, After: reply.after, QuestionEnd: reply.questionEnd}
	groups := core.GroupActivities(m.Text, prose, m.Tools.Items, false, func(item *ToolCallItem) int { return item.textOffset })
	if len(groups) == 0 {
		return nil
	}
	out := make([]activityGroup, 0, len(groups))
	for _, g := range groups {
		out = append(out, activityGroup{
			prose: g.Prose, end: g.End, items: g.Items, question: g.Question, afterQuestion: g.AfterQuestion,
		})
	}
	return out
}

func (a *App) renderActivityGroup(pal components.Palette, pane *ChatPane, t *Thread, m *Message, group activityGroup, latest bool) {
	first := group.items[0]
	open := latest
	if first.groupOpen != nil {
		open = *first.groupOpen
	}
	toggle := func() {
		expanded := !open
		first.groupOpen = &expanded
	}
	if len(group.items) == 1 && first.Kind == "reasoning" {
		a.renderReasoningTextRow(pal, first.ID, first.Detail, open, toggle)
		return
	}
	g := &ToolCallGroup{ID: "group-" + first.ID, Items: group.items}
	running := slices.ContainsFunc(group.items, func(item *ToolCallItem) bool { return item.Running })
	a.renderToolGroup(pal, pane, t, m, g, open, toggle, nil, m.ThinkingLive && running && !open)
}

func (a *App) bindRenderThread(t *Thread) func() {
	prevThread, prevPath := a.renderingThread, a.renderingWorktreePath
	a.renderingThread = t
	if t != nil {
		a.renderingWorktreePath = t.WorktreePath
	}
	return func() {
		a.renderingThread, a.renderingWorktreePath = prevThread, prevPath
	}
}
