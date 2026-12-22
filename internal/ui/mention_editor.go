package coveui

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"cove/internal/components"

	"github.com/egoist/mygo/ui"
)

// Match only the link forms emitted by Codex mention discovery. Plain @text
// (including a file with the same name) never acquires a plugin ID.
var toolLink = regexp.MustCompile(`\[(@[a-z0-9_-]+)\]\(plugin://[A-Za-z0-9_@.~-]+\)|\[(\$[a-z0-9_-]+)\]\(app://[A-Za-z0-9_@.~-]+\)`)

type mentionSpan struct {
	start, end int // rune offsets in the editor
	link       string
}

type mentionText struct {
	text  string
	spans []mentionSpan
}

func compactMentions(raw string) mentionText {
	if !strings.Contains(raw, "](plugin://") && !strings.Contains(raw, "](app://") {
		return mentionText{text: raw}
	}
	var v mentionText
	var out strings.Builder
	last, pos := 0, 0
	for _, match := range toolLink.FindAllStringIndex(raw, -1) {
		before, link := raw[last:match[0]], raw[match[0]:match[1]]
		label, _, _ := strings.Cut(link[1:], "]")
		out.WriteString(before)
		out.WriteString(label)
		pos += utf8.RuneCountInString(before)
		v.spans = append(v.spans, mentionSpan{pos, pos + len(label), link})
		pos += len(label)
		last = match[1]
	}
	out.WriteString(raw[last:])
	v.text = out.String()
	return v
}

// Preserve the exact links on either side of an edit, even for duplicate labels.
// Editing inside a label turns it back into plain text.
func (v mentionText) edited(text string, caret int) string {
	if len(v.spans) == 0 {
		return text
	}
	old, next := []rune(v.text), []rune(text)
	i, j := len(old), len(next)
	for i > 0 && j > caret && old[i-1] == next[j-1] {
		i--
		j--
	}
	left := 0
	for left < min(i, j) && old[left] == next[left] {
		left++
	}
	return v.slice(old, 0, left) + string(next[left:j]) + v.slice(old, i, len(old))
}

func (v mentionText) slice(runes []rune, start, end int) string {
	var out strings.Builder
	pos := start
	for _, s := range v.spans {
		if s.start < start || s.end > end {
			continue
		}
		out.WriteString(string(runes[pos:s.start]))
		out.WriteString(s.link)
		pos = s.end
	}
	out.WriteString(string(runes[pos:end]))
	return out.String()
}

func (m *mentionMenu) input(a *App, pal components.Palette, tab *ChatTab, t *Thread) *ui.TextAreaElement {
	m.body = a.goalEditorText(tab, t, m.draft)
	editor := ui.NewSignal("")
	m.view = ui.NewMemo(func() *mentionText {
		raw := m.body.Get()
		if !strings.Contains(raw, "](") {
			return &mentionText{text: raw}
		}
		a.sig.chatRev.Get()
		provider := tab.NewProvider
		if t != nil {
			provider = t.Provider
		}
		if provider != ProviderCodex {
			return &mentionText{text: raw}
		}
		view := compactMentions(raw)
		return &view
	})
	var removed []*mentionText
	ui.Watch(m.view.Get, func(v, prev *mentionText) {
		if editor.Peek() != v.text {
			// Replacing the editor value (e.g. sending a draft) resets native undo.
			removed = nil
		} else if prev != nil && len(prev.spans) > len(v.spans) {
			const maxUndo = 200 // MyGo's text editor history limit.
			if len(removed) == maxUndo {
				removed[0] = nil
				removed = removed[1:]
			}
			removed = append(removed, prev)
		}
		editor.Set(v.text)
	})
	// Native undo/redo updates the value signal without firing OnChange.
	// Only restore IDs for history, never when typing an identical label.
	var typed bool
	ui.Watch(editor.Get, func(text, _ string) {
		userEdit := typed
		typed = false
		view := m.view.Peek()
		if text == view.text {
			return
		}
		if !userEdit {
			for i := len(removed) - 1; i >= 0; i-- {
				if removed[i].text == text {
					runes := []rune(text)
					m.body.Set(removed[i].slice(runes, 0, len(runes)))
					removed = append(removed[:i], removed[i+1:]...)
					return
				}
			}
		}
		_, caret := m.area.TextSelection()
		m.body.Set(view.edited(text, caret))
	})
	m.area = ui.TextAreaBase(editor).OnChange(func() { typed = true }).TextRanges(func() []ui.TextRange {
		var ranges []ui.TextRange
		for _, s := range m.view.Get().spans {
			ranges = append(ranges, ui.TextRange{Start: s.start, End: s.end, Color: pal.Link, Weight: components.WeightMedium, Background: pal.SurfaceMuted, Radius: 5, PaddingX: 5})
		}
		return ranges
	})
	return m.area
}
