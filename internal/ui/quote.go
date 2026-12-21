package coveui

import (
	"math"
	"net/url"
	"strings"
	"time"

	"cove/internal/bots"
	"cove/internal/components"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type messageQuote struct {
	id, source, text string
}

// Keep the reference readable through the existing plain-text queue, history and agent APIs.
const quoteLink = "](#cove-message-"

func (q messageQuote) prompt(reply string) string {
	if q.id == "" {
		return reply
	}
	return "> [" + q.source + quoteLink + url.QueryEscape(q.id) + ")\n> " + strings.ReplaceAll(q.text, "\n", "\n> ") + "\n\n" + reply
}

func splitQuote(text string) (messageQuote, string) {
	if !strings.HasPrefix(text, "> [") {
		return messageQuote{}, text
	}
	header, rest, ok := strings.Cut(text[3:], ")\n> ")
	link := strings.LastIndex(header, quoteLink)
	if !ok || link <= 0 || strings.Contains(header, "\n") {
		return messageQuote{}, text
	}
	id, err := url.QueryUnescape(header[link+len(quoteLink):])
	block, reply, _ := strings.Cut(rest, "\n\n")
	if err != nil || id == "" || strings.TrimSpace(block) == "" {
		return messageQuote{}, text
	}
	lines := strings.Split(block, "\n")
	for i := 1; i < len(lines); i++ {
		line, quoted := strings.CutPrefix(lines[i], "> ")
		if !quoted {
			return messageQuote{}, text
		}
		lines[i] = line
	}
	return messageQuote{id, header[:link], strings.Join(lines, "\n")}, reply
}

type quoteComposer struct {
	draft  *ui.Signal[messageQuote]
	area   *ui.TextAreaElement
	jump   func(string) bool
	scroll *ui.ScrollState
	key    string
}

func (qc *quoteComposer) signal() *ui.Signal[messageQuote] {
	if qc.draft == nil {
		qc.draft = ui.NewSignal(messageQuote{})
	}
	return qc.draft
}

func (qc *quoteComposer) take(text string) string {
	q := qc.signal().Peek()
	qc.draft.Set(messageQuote{})
	return q.prompt(text)
}

func (a *App) botQuoteSelection(pal components.Palette, doc ui.Element, m bots.BotMessage, sender string) {
	a.quoteSelection(pal, doc, &a.bots.quote, m.ID, func() string { return sender }, m.CreatedAt)
}

func (a *App) quoteSelection(pal components.Palette, doc ui.Element, qc *quoteComposer, id string, sender func() string, created time.Time) {
	c := ui.Current()
	at := ui.NewSignal(ui.Point{})
	doc.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerRelease && ev.Button == 0 {
			at.Set(ev.Window)
		} else if ev.Kind == ui.PointerPress {
			at.Set(ui.Point{})
		}
	})
	ui.Dynamic(func() {
		p := at.Get()
		if p == (ui.Point{}) || !doc.FocusWithin() || doc.Selecting() {
			return
		}
		var spans []string
		for _, part := range doc.SelectedTexts() {
			spans = append(spans, string([]rune(part.Text)[part.Start:part.End]))
		}
		text := strings.Join(spans, "\n")
		if strings.TrimSpace(text) == "" {
			return
		}
		dismiss := func() { at.Set(ui.Point{}) }
		if qc.scroll != nil {
			initial := ui.Untrack(qc.scroll.Y)
			ui.Watch(qc.scroll.Y, func(y, _ float32) {
				if y != initial {
					dismiss()
				}
			})
		}
		key := qc.key + "-" + id
		ui.Overlay(func() {
			size := c.Size().Get()
			x, y := components.ClampPosition(p.X-70, p.Y-48, 176, 40, 8, ui.Rect{W: size.Width, H: size.Height})
			bar := ui.Row().Key("selection-"+key).Style(s.Position(s.Absolute), s.Left(x), s.Top(y), s.Padding(4), s.Align(s.Center), components.MenuSurface(pal))
			bar.OverlayShortcut(0, ui.KeyEscape, dismiss)
			bar.Children(func() {
				components.GhostButton(pal, a.t("chat.quote"), nil, pal.Text, false).Key("quote-" + key).KeepFocus().OnClick(func() {
					dismiss()
					label := strings.Join(strings.Fields(sender()), " ")
					if !created.IsZero() {
						label += " · " + created.Local().Format("15:04")
					}
					qc.signal().Set(messageQuote{id, label, text})
					if qc.area != nil && qc.area.Valid() {
						qc.area.Focus()
						qc.area.SetTextSelection(math.MaxInt, math.MaxInt)
					}
				})
				components.GhostButton(pal, a.t("chat.copyResponse"), icons.copyIcon, pal.TextSecondary, false).Key("copy-selection-" + key).KeepFocus().OnClick(func() {
					c.WriteClipboard(text)
					dismiss()
				})
			})
		})
	})
}

func selectableMessage(text string, color s.Color) ui.Element {
	doc := ui.Column().Selectable()
	doc.Children(func() { ui.Text(text).Style(s.FontSize(13), s.TextColor(color)) })
	return doc
}

func (a *App) renderQuoteDraft(pal components.Palette, key string, qc *quoteComposer) {
	qc.key = key
	ui.Dynamic(func() {
		q := qc.signal().Get()
		if q.id != "" {
			a.renderQuote(pal, key, qc, q, true)
		}
	})
}

func (a *App) renderQuote(pal components.Palette, key string, qc *quoteComposer, q messageQuote, draft bool) {
	ui.Row().Key("reply-"+key).Style(s.Align(s.Center), s.Gap(6), s.MinWidth(0), s.BorderWidth(0, 0, 0, 2), s.BorderColor(pal.BorderStrong), s.Padding(2, 0, 2, 9)).Children(func() {
		btn := ui.ButtonBase().Key("source-"+key).Label(a.t("chat.jumpQuote")).Tooltip(a.t("chat.jumpQuote")).Style(s.MinWidth(0), s.Grow(1), s.Justify(s.Start), s.Cursor(s.CursorPointer), s.Radius(5), s.Hover(s.Background(pal.SurfaceHover)))
		btn.OnClick(func() {
			if qc.jump == nil || !qc.jump(q.id) {
				a.showToast(a.t("chat.quoteMissing"))
			}
		})
		btn.Children(func() {
			ui.Column().Style(s.MinWidth(0), s.Gap(3)).Children(func() {
				ui.Text(q.source).Style(s.SingleLine(true), s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextSecondary))
				text := ui.Text(q.text).Style(s.FontSize(12), s.TextColor(pal.TextSecondary))
				if draft {
					text.Style(s.MaxLines(2))
				}
			})
		})
		if draft {
			components.IconButton(pal, a.t("chat.removeQuote"), icons.closeX, false).Key("remove-reply-" + key).OnClick(func() { qc.draft.Set(messageQuote{}) })
		}
	})
}
