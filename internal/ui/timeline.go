package coveui

import (
	"cmp"
	"slices"
	"strings"

	"cove/internal/components"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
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
	if m.Tools == nil || len(m.Tools.Items) == 0 {
		return nil
	}
	items := m.Tools.Items
	byOffset := func(a, b *ToolCallItem) int { return cmp.Compare(a.textOffset, b.textOffset) }
	if !slices.IsSortedFunc(items, byOffset) {
		// A provider snapshot can supply an earlier activity after newer events.
		items = slices.Clone(items)
		slices.SortStableFunc(items, byOffset)
	}
	last := min(len(m.Text), max(0, items[len(items)-1].textOffset))
	if strings.TrimSpace(m.Text[:last]) == "" {
		// Older turns have no recorded positions. The work log can still show
		// all their activity together, as it does for work before the first reply.
		return nil
	}
	var groups []activityGroup
	prose, rawBase, afterQuestion := reply.before, 0, false
	questionEnd := reply.questionEnd
	afterStart := len(m.Text)
	if questionEnd > 0 && questionEnd <= len(m.Text) {
		afterStart -= len(strings.TrimLeft(m.Text[questionEnd:], " \t\r\n"))
	}
	samePrefix := strings.HasPrefix(m.Text, prose)
	var doc *parser.Document
	if strings.Contains(m.Text, "```") || strings.Contains(m.Text, "~~~") || strings.Contains(m.Text, "|") {
		doc = parser.New(parser.Default)
		doc.Set(m.Text)
	}
	start, rawEnd, proseEnd := 0, 0, 0
	appendGroup := func(items []*ToolCallItem) {
		if !afterQuestion && questionEnd > 0 && rawEnd >= questionEnd {
			groups = append(groups, activityGroup{prose: strings.Trim(prose[proseEnd:], "\r\n"), question: true})
			prose, rawBase, proseEnd, afterQuestion = reply.after, afterStart, 0, true
			samePrefix = strings.HasPrefix(m.Text[rawBase:], prose)
		}
		offset := max(0, rawEnd-rawBase)
		next := min(len(prose), offset)
		if !samePrefix {
			next = max(proseEnd, proseOffset(m.Text[rawBase:], prose, offset))
		}
		groups = append(groups, activityGroup{
			prose: strings.Trim(prose[proseEnd:next], "\r\n"), end: next,
			items: slices.Clone(items), afterQuestion: afterQuestion,
		})
		proseEnd = next
	}
	for i, item := range items {
		offset := min(len(m.Text), max(rawEnd, item.textOffset))
		if doc != nil {
			offset = max(rawEnd, activityMarkdownOffset(doc, offset))
		}
		if i > 0 && strings.TrimSpace(m.Text[rawEnd:offset]) != "" {
			appendGroup(items[start:i])
			start = i
		}
		rawEnd = offset
	}
	appendGroup(items[start:])
	return groups
}

func activityMarkdownOffset(doc *parser.Document, offset int) int {
	// Activity inside a fence or table belongs before its enclosing block.
	// Splitting there would leave neither Markdown view with a complete block.
	for i := range doc.Children(0) {
		block := doc.Block(i)
		if block.Start >= offset {
			break
		}
		if offset <= block.End {
			for j := i; j < block.Next; j++ {
				part := doc.Block(j)
				if (part.Fenced || part.Kind == parser.Table) && part.Start < offset &&
					(offset < part.End || (offset == part.End && part.Open)) {
					return block.Start
				}
			}
		}
	}
	return offset
}

func proseOffset(raw, prose string, offset int) int {
	// Question cards can take the trailing questionnaire out of the Markdown
	// and normalize line endings. Activity offsets still refer to the raw text.
	prefix := raw[:offset]
	if strings.HasPrefix(prose, prefix) {
		return offset
	}
	if normalized := strings.ReplaceAll(prefix, "\r\n", "\n"); strings.HasPrefix(prose, normalized) {
		return len(normalized)
	}
	return len(prose)
}

func (a *App) renderActivityGroup(pal components.Palette, pane *ChatPane, t *Thread, m *Message, group *ui.Store[activityGroup], groups *ui.Memo[[]activityGroup]) {
	id := group.Peek().items[0].ID
	open := ui.NewMemo(func() bool {
		_ = a.sig.chatRev.Get()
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
		_ = a.sig.chatRev.Get()
		items := group.Get().items
		return len(items) == 1 && items[0].Kind == "reasoning"
	}, func() {
		a.renderReasoningTextRow(pal, t, id, func() string { return group.Get().items[0].Detail }, open.Get, toggle)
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
