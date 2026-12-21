package coveui

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type messageMatch struct {
	thread  *Thread
	message *Message
	tool    *ToolCallItem
	text    string
}

// Copy string headers on the UI thread. The search worker only compares pointers
// for identity, since a running agent may still be changing the original turn.
func (a *App) searchFields() []messageMatch {
	var fields []messageMatch
	for _, th := range a.Threads {
		for _, msg := range slices.Backward(th.Messages) {
			if msg == nil {
				continue
			}
			fields = append(fields, messageMatch{th, msg, nil, msg.Text})
			if msg.Tools == nil {
				continue
			}
			for _, tool := range a.visibleToolItems(msg.Tools.Items) {
				for _, text := range []string{tool.Label, tool.Target, tool.Summary, tool.command, tool.Detail, tool.fullOutput} {
					if text != "" {
						fields = append(fields, messageMatch{th, msg, tool, text})
					}
				}
			}
		}
	}
	return fields
}

func searchMessages(ctx context.Context, fields []messageMatch, query string) []messageMatch {
	pattern, err := regexp.Compile("(?i)" + regexp.QuoteMeta(query))
	if err != nil || query == "" {
		return []messageMatch{}
	}
	matches := []messageMatch{}
	for _, field := range fields {
		if ctx.Err() != nil {
			return nil
		}
		if len(matches) > 0 && matches[len(matches)-1].message == field.message {
			continue
		}
		if loc := pattern.FindStringIndex(field.text); loc != nil {
			field.text = matchPreview(field.text, loc[0])
			matches = append(matches, field)
		}
	}
	return matches
}

func matchPreview(text string, offset int) string {
	start := offset
	for i := 0; i < 12 && start > 0; i++ {
		_, size := utf8.DecodeLastRuneInString(text[:start])
		start -= size
	}
	end := start
	for i := 0; i < 60 && end < len(text); i++ {
		_, size := utf8.DecodeRuneInString(text[end:])
		end += size
	}
	preview := strings.Join(strings.Fields(text[start:end]), " ")
	if start > 0 {
		preview = "…" + preview
	}
	if end < len(text) {
		preview += "…"
	}
	return preview
}

func (a *App) messageResults() *ui.Store[[]messageMatch] {
	results := ui.NewStore[[]messageMatch](nil)
	ui.Watch(a.sig.cmdPaletteQuery.Get, func(query, _ string) {
		results.Set(nil)
		query = strings.TrimSpace(query)
		if query == "" {
			return
		}
		fields := a.searchFields()
		ctx, cancel := context.WithCancel(a.lifecycleContext())
		ui.OnCleanup(cancel)
		go func() {
			matches := searchMessages(ctx, fields, query)
			a.postOnUI(func() {
				if ctx.Err() == nil {
					results.Set(matches)
				}
			})
		}()
	})
	return results
}

func (a *App) revealMessage(hit messageMatch) {
	th, msg := hit.thread, hit.message
	if a.threadByID(th.ID) != th || !slices.Contains(th.Messages, msg) {
		return
	}
	if a.ShowSettings {
		a.closeSettings()
	}
	a.selectThread(th.ID)
	tab := a.activeTab()
	tab.ViewMode, tab.ForceScrollBottom = 0, false
	if tool := hit.tool; tool != nil && msg.Tools != nil {
		msg.WorkOpen, msg.WorkLiveCollapsed = true, false
		msg.Tools.Open, tool.Open = true, true
		for _, parent := range msg.Tools.Items {
			if slices.Contains(msg.workerTools(parent), tool) {
				parent.Open = true
				tool = parent
				break
			}
		}
		for _, group := range msg.activityGroups(replyProse{before: msg.Text}, a.HideHookOutput) {
			if slices.Contains(group.items, tool) {
				group.items[0].groupOpen = new(true)
			}
		}
		bumpSig(msg.activityRev)
	}
	a.Sync()
	// The destination's virtual list mounts after the tab switch.
	a.uiCtx.Post(func() {
		pane := a.focusedPane()
		if pane.currentTab() == tab && tab.ThreadID == th.ID && pane.chatList != nil {
			if index := slices.Index(th.Messages, msg); index >= 0 {
				pane.chatList.ScrollTo(index, style.Start)
			}
		}
	})
}
