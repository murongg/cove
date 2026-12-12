package coveui

import (
	"slices"
	"strings"

	"cove/internal/components"
	"cove/internal/core"

	"github.com/egoist/mygo/ui"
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
		if len(m.LiveQuestions) != 0 && g.Prose != "" && g.End <= len(m.Text) {
			end := len(strings.TrimRight(m.Text[:g.End], "\r\n"))
			g.Prose = m.withoutQuestionEcho(g.Prose, end)
		}
		out = append(out, activityGroup{
			prose: g.Prose, end: g.End, items: g.Items, question: g.Question, afterQuestion: g.AfterQuestion,
		})
	}
	return out
}

func (a *App) renderActivityGroup(pal components.Palette, pane *ChatPane, t *Thread, m *Message, group *ui.Store[activityGroup], groups *ui.Memo[[]activityGroup]) {
	id := group.Peek().items[0].ID
	open := ui.NewMemo(func() bool {
		a.trackChat(&m.activityRev)
		first := group.Get().items[0]
		if first.groupOpen != nil {
			return *first.groupOpen
		}
		if !m.ThinkingLive || m.activityComplete {
			return false
		}
		entries := groups.Get()
		return len(entries) > 0 && entries[len(entries)-1].items[0] == first
	})
	toggle := func() {
		expanded := !open.Peek()
		group.Peek().items[0].groupOpen = &expanded
	}
	ui.Show(func() bool {
		a.trackChat(&m.activityRev)
		items := group.Get().items
		return len(items) == 1 && items[0].Kind == "reasoning"
	}, func() {
		a.renderReasoningTextRow(pal, pane, t, m, id, func() string { return group.Get().items[0].Detail }, open.Get, toggle)
	}, func() {
		a.renderToolGroup(pal, pane, t, m, "group-"+id, func() ToolCallGroup {
			return ToolCallGroup{Open: open.Get(), Items: group.Get().items}
		}, toggle, nil, func() bool {
			return m.ThinkingLive && !open.Get() && slices.ContainsFunc(group.Get().items, func(item *ToolCallItem) bool {
				return item.Running
			})
		})
	})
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
