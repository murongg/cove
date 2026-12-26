package coveui

import (
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"time"

	"cove/internal/bots"
	"cove/internal/chatquote"
	"cove/internal/components"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

type quoteComposer struct {
	draft  *ui.Signal[chatquote.List]
	area   *ui.TextAreaElement
	jump   func(*chatquote.Quote) bool
	scroll *ui.ScrollState
	key    string
}

func (qc *quoteComposer) signal() *ui.Signal[chatquote.List] {
	if qc.draft == nil {
		qc.draft = ui.NewSignalFunc(chatquote.List(nil), slices.Equal)
	}
	return qc.draft
}

func (qc *quoteComposer) take(text string) string {
	quotes := qc.signal().Peek()
	qc.draft.Set(nil)
	return quotes.Prompt(text)
}

func (qc *quoteComposer) add(q chatquote.Quote) {
	draft := qc.signal()
	// Bot drafts and pending sends retain snapshots of this slice.
	draft.Set(append(slices.Clone(draft.Peek()), &q))
	if qc.area != nil && qc.area.Valid() {
		qc.area.Focus()
		qc.area.SetTextSelection(math.MaxInt, math.MaxInt)
	}
}

func (a *App) botQuoteSelection(pal components.Palette, doc ui.Element, m bots.BotMessage, sender string) {
	a.quoteSelection(pal, doc, &a.bots.quote, m.ID, func() string { return sender }, m.CreatedAt)
}

// observeSelectionRelease tracks left-button drag releases anywhere inside doc,
// including inside link-bearing RichText children whose pointer handlers bypass
// doc.OnPointer when forwarding directly to the Selectable scope.
func observeSelectionRelease(c *ui.Context, doc ui.Element, at *ui.Signal[ui.Point]) {
	doc.ObserveInput(func(ev ui.InputEvent) {
		switch ev.Kind {
		case ui.InputPointerDown:
			at.Set(ui.Point{})
		case ui.InputCommand:
			if ev.Text == "selectAll" {
				at.Set(ui.Point{})
			}
		case ui.InputKeyDown:
			if ev.Key == ui.KeyA && ev.Mods == ui.Cmd {
				at.Set(ui.Point{})
			}
		case ui.InputPointerUp:
			if ev.Button != 0 || ev.Canceled {
				return
			}
			wx, wy := doc.LocalToWindow(ev.X, ev.Y)
			// ObserveInput runs in capture phase before Selectable clears
			// Selecting(); defer one tick so the final selection settles.
			// Only arm `at` when the release produced a non-empty selection;
			// otherwise a plain focus click would leave `at` armed and cause a
			// later Cmd+A to re-run the floating selection overlay and source
			// lookup across the entire document.
			c.Post(func() {
				if !doc.Valid() || ui.Untrack(doc.Selecting) {
					return
				}
				if strings.TrimSpace(extractSelectedText(ui.Untrack(doc.SelectedTexts))) == "" {
					return
				}
				at.Set(ui.Point{X: wx, Y: wy})
			})
		}
	})
}

func (a *App) quoteSelection(pal components.Palette, doc ui.Element, qc *quoteComposer, id string, sender func() string, created time.Time) {
	c := ui.Current()
	at := ui.NewSignal(ui.Point{})
	observeSelectionRelease(c, doc, at)
	ui.Dynamic(func() {
		p := at.Get()
		if p == (ui.Point{}) || !doc.FocusWithin() || doc.Selecting() {
			return
		}
		text := extractSelectedText(doc.SelectedTexts())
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
					qc.add(chatquote.Quote{ID: id, Source: label, Text: text})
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
		quotes := qc.signal().Get()
		if len(quotes) == 0 {
			return
		}
		ui.ScrollView().Key("reply-list-"+key).Style(s.Width(s.Fill), s.MaxHeight(144), s.Gap(4)).Children(func() {
			for _, q := range quotes {
				a.renderQuote(pal, fmt.Sprintf("%s-%p", key, q), qc, q, func() {
					current := slices.Clone(qc.draft.Peek())
					qc.draft.Set(slices.DeleteFunc(current, func(item *chatquote.Quote) bool { return item == q }))
				})
			}
		})
	})
}

func (a *App) renderQuote(pal components.Palette, key string, qc *quoteComposer, q *chatquote.Quote, remove func()) {
	jumpLabel := a.t("chat.jumpQuote")
	missingMsg := a.t("chat.quoteMissing")
	if q.File {
		jumpLabel = a.t("chat.jumpQuoteFile")
		missingMsg = a.t("chat.quoteFileMissing")
	}
	ui.Row().Key("reply-"+key).Style(s.Align(s.Center), s.Gap(6), s.MinWidth(0), s.BorderWidth(0, 0, 0, 2), s.BorderColor(pal.BorderStrong), s.Padding(2, 0, 2, 9)).Children(func() {
		btn := ui.ButtonBase().Key("source-"+key).Label(jumpLabel).Tooltip(jumpLabel).Style(s.MinWidth(0), s.Grow(1), s.Justify(s.Start), s.Cursor(s.CursorPointer), s.Radius(5), s.Hover(s.Background(pal.SurfaceHover)))
		btn.OnClick(func() {
			if qc.jump == nil || !qc.jump(q) {
				a.showToast(missingMsg)
			}
		})
		btn.Children(func() {
			ui.Column().Style(s.MinWidth(0), s.Gap(3)).Children(func() {
				if q.File {
					ui.Row().Style(s.Align(s.Center), s.Gap(4), s.MinWidth(0)).Children(func() {
						ui.Icon(icons.fileCode).Style(s.FontSize(11), s.TextColor(pal.TextMuted), s.NoShrink(true))
						ui.Text(q.Source).Style(s.SingleLine(true), s.Font(pal.EffectiveMonoFont()), s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextSecondary), s.MinWidth(0))
					})
				} else {
					ui.Text(q.Source).Style(s.SingleLine(true), s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextSecondary))
				}
				text := ui.Text(q.Text).Style(s.FontSize(12), s.TextColor(pal.TextSecondary))
				if remove != nil {
					text.Style(s.MaxLines(2))
				}
			})
		})
		if remove != nil {
			components.IconButton(pal, a.t("chat.removeQuote"), icons.closeX, false).Key("remove-reply-" + key).KeepFocus().OnClick(remove)
		}
	})
}

func (a *App) quoteFileSelection(t *Thread, path, text string, startLine, endLine int, old bool) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	if strings.TrimSpace(text) == "" {
		return
	}
	target := encodeFileQuoteTarget(path, startLine, endLine, old)
	source := formatFileQuoteSource(path, startLine, endLine, old)
	if target == "" || source == "" {
		return
	}
	q := chatquote.Quote{ID: target, Source: source, Text: text, File: true}
	tab := a.activeTab()
	if tab != nil && t != nil && tab.ThreadID != t.ID {
		if match := a.findTabForThread(t.ID); match != nil {
			tab = match
		}
	}
	if tab == nil || tab.ViewMode != 0 {
		a.writeClipboardText(strings.TrimRight(chatquote.List{&q}.Prompt(""), "\n"))
		a.showToast(a.t("chat.quoteCopied"))
		return
	}
	tab.quote.add(q)
}

func (a *App) findTabForThread(threadID string) *ChatTab {
	if threadID == "" {
		return nil
	}
	for _, pane := range a.Panes {
		for _, tab := range pane.Tabs {
			if tab.ThreadID == threadID {
				return tab
			}
		}
	}
	return nil
}

func (a *App) jumpToFileQuote(t *Thread, target string) bool {
	if t == nil {
		return false
	}
	path, startLine, endLine, old := decodeFileQuoteTarget(target)
	if path == "" {
		return false
	}
	clean := cleanRelPath(path)
	setJump := func(cur *DiffFile) {
		if startLine <= 0 || cur == nil {
			return
		}
		if !old && a.isShowingMarkdownPreview(t, cur) {
			return
		}
		side := editor.DiffNew
		if old {
			side = editor.DiffOld
		}
		a.review.jump = &reviewJump{
			threadID: t.ID,
			path:     cleanRelPath(cur.Path),
			lines:    editor.DiffLineRange{Side: side, Start: startLine - 1, End: max(startLine-1, endLine-1)},
		}
		a.review.revision++
	}
	if cur := a.activePreviewFile(); cur != nil && cleanRelPath(cur.Path) == clean {
		a.ShowDiff = true
		setJump(cur)
		a.markDiff()
		return true
	}
	if idx := findDiffFileIndex(t.Files, path); idx >= 0 {
		a.clearPreviewFile()
		a.ActiveFileIdx = idx
		a.ShowDiff = true
		setJump(t.Files[idx])
		a.markDiff()
		return true
	}
	if t.WorktreePath == "" || !a.canPreviewFileLink(t) {
		return false
	}
	ref := path
	if startLine > 0 {
		ref = fmt.Sprintf("%s#L%d", path, startLine)
	}
	localPath, _, _ := parseLocalFileRef(ref, t.WorktreePath)
	if localPath == "" {
		return false
	}
	if a.Win == nil {
		if st, err := os.Stat(localPath); err != nil || !st.Mode().IsRegular() {
			return false
		}
	}
	a.openMarkdownLinkFrom(nil, t, ref)
	return true
}

func (a *App) bindMarkdownPreviewQuote(pal components.Palette, doc ui.Element, scroll *ui.ScrollState, t *Thread, cur *DiffFile, rawMD, renderedMD string) {
	c := ui.Current()
	at := ui.NewSignal(ui.Point{})
	dismiss := func() { at.Set(ui.Point{}) }
	var rawIndex, renderedIndex *mdBlockIndex
	locate := func(parts []ui.SelectedText) (int, int, int, int, bool) {
		if rawIndex == nil {
			rawIndex = buildMarkdownBlockIndex(rawMD)
		}
		if sLine, eLine, sOff, eOff, ok := locateMarkdownSelectionWithIndex(rawMD, rawIndex, parts); ok {
			return sLine, eLine, sOff, eOff, true
		}
		// formatMarkdownLinks preserves line numbers while abbreviating link
		// labels, so retry line lookup against renderedMD when rawMD didn't match.
		if renderedMD != "" && renderedMD != rawMD {
			if renderedIndex == nil {
				renderedIndex = buildMarkdownBlockIndex(renderedMD)
			}
			if sLine, eLine, _, _, ok := locateMarkdownSelectionWithIndex(renderedMD, renderedIndex, parts); ok {
				return sLine, eLine, 0, 0, true
			}
		}
		return 0, 0, 0, 0, false
	}

	observeSelectionRelease(c, doc, at)

	// Replace markdown.View's default context menu while preserving EditItems
	// (Copy, Select All) and Copy as Markdown alongside Quote and Add comment.
	doc.ContextMenu(func(m *ui.Menu) {
		dismiss()
		parts := doc.SelectedTexts()
		text := extractSelectedText(parts)
		hasSel := strings.TrimSpace(text) != ""
		var startLine, endLine int
		var hasLines bool
		if hasSel {
			startLine, endLine, _, _, hasLines = locate(parts)
		}
		m.Item(a.t("chat.quote")).Disabled(!hasSel).OnClick(func() {
			a.quoteFileSelection(t, cur.Path, text, startLine, endLine, false)
		})
		m.Item(a.t("review.add")).Disabled(!hasSel || !hasLines).OnClick(func() {
			a.openReviewNote(t, cur, editor.DiffLineRange{Side: editor.DiffNew, Start: startLine - 1, End: endLine - 1})
		})
		m.Separator()
		m.EditItems()
		m.Item(a.t("diff.copyAsMarkdown")).OnClick(func() {
			if rawIndex == nil {
				rawIndex = buildMarkdownBlockIndex(rawMD)
			}
			c.WriteClipboard(copyMarkdownSelectionWithIndex(rawMD, rawIndex, parts))
		})
	})

	ui.Dynamic(func() {
		p := at.Get()
		if p == (ui.Point{}) || !doc.FocusWithin() || doc.Selecting() {
			return
		}
		parts := doc.SelectedTexts()
		text := extractSelectedText(parts)
		if strings.TrimSpace(text) == "" {
			return
		}
		if scroll != nil {
			initial := ui.Untrack(scroll.Y)
			ui.Watch(scroll.Y, func(y, _ float32) {
				if y != initial {
					dismiss()
				}
			})
		}
		startLine, endLine, _, _, hasLines := locate(parts)
		key := "md-preview-" + t.ID + "-" + cur.Path
		ui.Overlay(func() {
			size := c.Size().Get()
			menuW := float32(190)
			if hasLines {
				menuW = 300
			}
			wantX := p.X - 48
			if docRect := doc.Bounds(); docRect.W > 0 {
				wantX = max(wantX, docRect.X-8)
			}
			x, y := components.ClampPosition(wantX, p.Y-48, menuW, 40, 8, ui.Rect{W: size.Width, H: size.Height})
			bar := ui.Row().Key("selection-"+key).Style(s.Position(s.Absolute), s.Left(x), s.Top(y), s.Padding(4), s.Align(s.Center), components.MenuSurface(pal))
			bar.OverlayShortcut(0, ui.KeyEscape, dismiss)
			bar.OnPressOutside(dismiss)
			bar.Children(func() {
				components.GhostButton(pal, a.t("chat.quote"), nil, pal.Text, false).Key("quote-" + key).KeepFocus().OnClick(func() {
					dismiss()
					a.quoteFileSelection(t, cur.Path, text, startLine, endLine, false)
				})
				if hasLines {
					components.GhostButton(pal, a.t("review.add"), icons.chatIcon, pal.TextSecondary, false).Key("comment-" + key).KeepFocus().OnClick(func() {
						dismiss()
						a.openReviewNote(t, cur, editor.DiffLineRange{Side: editor.DiffNew, Start: startLine - 1, End: endLine - 1})
					})
				}
				components.GhostButton(pal, a.t("chat.copyResponse"), icons.copyIcon, pal.TextSecondary, false).Key("copy-" + key).KeepFocus().OnClick(func() {
					c.WriteClipboard(text)
					dismiss()
				})
			})
		})
	})
}

func (a *App) bindDiffLineSelectionBar(pal components.Palette, diffEl ui.Element, t *Thread, cur *DiffFile, diff *editor.DiffState) {
	c := ui.Current()
	at := ui.NewSignal(ui.Point{})
	selLines := ui.NewSignal(editor.DiffLineRange{})
	dismiss := func() { at.Set(ui.Point{}) }

	var initialScroll float64
	selectionChanged := false
	prevOnLine := diff.OnLineSelection
	diff.OnLineSelection = func(r editor.DiffLineRange) {
		if prevOnLine != nil {
			prevOnLine(r)
		}
		selLines.Set(r)
		selectionChanged = true
	}
	prevOnView := diff.OnView
	diff.OnView = func() {
		if prevOnView != nil {
			prevOnView()
		}
		if at.Peek() != (ui.Point{}) && diff.ScrollY() != initialScroll {
			dismiss()
		}
	}

	diffEl.ObserveInput(func(ev ui.InputEvent) {
		// ObserveInput overwrites any prior observer on diffEl, so handle
		// Edit-menu command refreshes in the same capture-phase observer.
		refreshDiffOnEditCommand(ev, diff)
		switch ev.Kind {
		case ui.InputPointerDown:
			selectionChanged = false
			dismiss()
		case ui.InputPointerUp:
			if ev.Button != 0 || ev.Canceled || !selectionChanged {
				return
			}
			selectionChanged = false
			wx, wy := diffEl.LocalToWindow(ev.X, ev.Y)
			winPt := ui.Point{X: wx, Y: wy}
			// ObserveInput runs in capture phase before DiffView finishes clearing
			// its drag state; defer one tick so DraggingLines reflects the release.
			c.Post(func() {
				if !diffEl.Valid() || diff.DraggingLines() {
					return
				}
				r, ok := diff.SelectedLines()
				if !ok {
					return
				}
				selLines.Set(r)
				initialScroll = diff.ScrollY()
				at.Set(winPt)
			})
		}
	})

	ui.Dynamic(func() {
		p := at.Get()
		if p == (ui.Point{}) {
			return
		}
		r := selLines.Get()
		text, startLine, endLine, old, ok := extractDiffLines(cur, r)
		if !ok {
			return
		}
		key := "diff-lines-" + t.ID + "-" + cur.Path
		ui.Overlay(func() {
			size := c.Size().Get()
			wantX := p.X - 48
			if diffRect := diffEl.Bounds(); diffRect.W > 0 {
				wantX = max(wantX, diffRect.X+8)
			}
			x, y := components.ClampPosition(wantX, p.Y-48, 300, 40, 8, ui.Rect{W: size.Width, H: size.Height})
			bar := ui.Row().Key("selection-"+key).Style(s.Position(s.Absolute), s.Left(x), s.Top(y), s.Padding(4), s.Align(s.Center), components.MenuSurface(pal))
			bar.OverlayShortcut(0, ui.KeyEscape, dismiss)
			bar.OnPressOutside(dismiss)
			bar.Children(func() {
				components.GhostButton(pal, a.t("chat.quote"), nil, pal.Text, false).Key("quote-" + key).KeepFocus().OnClick(func() {
					dismiss()
					a.quoteFileSelection(t, cur.Path, text, startLine, endLine, old)
				})
				components.GhostButton(pal, a.t("review.add"), icons.chatIcon, pal.TextSecondary, false).Key("comment-" + key).KeepFocus().OnClick(func() {
					dismiss()
					a.openReviewNote(t, cur, r)
				})
				components.GhostButton(pal, a.t("chat.copyResponse"), icons.copyIcon, pal.TextSecondary, false).Key("copy-" + key).KeepFocus().OnClick(func() {
					c.WriteClipboard(text)
					dismiss()
				})
			})
		})
	})
}
