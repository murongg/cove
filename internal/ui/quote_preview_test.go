package coveui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cove/internal/chatquote"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func requireDraftQuote(t *testing.T, tab *ChatTab, count int) *chatquote.Quote {
	t.Helper()
	quotes := tab.quote.signal().Peek()
	if len(quotes) != count {
		t.Fatalf("got %d draft quotes, want %d", len(quotes), count)
	}
	return quotes[count-1]
}

func TestLocateMarkdownSelection(t *testing.T) {
	rawMD := strings.Join([]string{
		"# Architecture Plan",
		"",
		"Use **atomic swaps** for `config.json` writes.",
		"Keep [design rules](design.md) synchronized.",
		"",
		"```go",
		"func save(path string) error {",
		"    return nil",
		"}",
		"```",
		"",
		"Repeated line.",
		"",
		"Repeated line.",
	}, "\n")

	t.Run("formatted-paragraph", func(t *testing.T) {
		para := "Use atomic swaps for config.json writes. Keep design rules synchronized."
		start := len([]rune("Use "))
		end := start + len([]rune("atomic swaps for config.json"))
		parts := []ui.SelectedText{{Text: para, Start: start, End: end}}
		sLine, eLine, sOff, eOff, ok := locateMarkdownSelection(rawMD, parts)
		if !ok || sLine != 3 || eLine != 3 {
			t.Fatalf("got lines (%d..%d, ok=%v), want (3..3, true)", sLine, eLine, ok)
		}
		if got := rawMD[sOff:eOff]; !strings.Contains(got, "atomic swaps") || !strings.Contains(got, "config.json") {
			t.Fatalf("unexpected source slice: %q", got)
		}
		if md := copyMarkdownSelection(rawMD, parts); !strings.Contains(md, "atomic swaps") {
			t.Fatalf("copyMarkdownSelection = %q", md)
		}
	})

	t.Run("multi-line-paragraph-with-link-icon-placeholders", func(t *testing.T) {
		para := "Use atomic swaps for config.json writes. Keep \uFFFC\u2060design rules synchronized."
		start := len([]rune("Use atomic swaps for config.json writes. "))
		end := len([]rune(para))
		parts := []ui.SelectedText{{Text: para, Start: start, End: end}}
		if got := extractSelectedText(parts); got != "Keep design rules synchronized." {
			t.Fatalf("extractSelectedText = %q", got)
		}
		sLine, eLine, _, _, ok := locateMarkdownSelection(rawMD, parts)
		if !ok || sLine != 4 || eLine != 4 {
			t.Fatalf("got lines (%d..%d, ok=%v), want (4..4, true)", sLine, eLine, ok)
		}
	})

	t.Run("code-block-lines", func(t *testing.T) {
		chunk := "func save(path string) error {\n    return nil\n}"
		parts := []ui.SelectedText{{Text: chunk, Start: 0, End: len([]rune("func save(path string) error {\n    return nil"))}}
		sLine, eLine, _, _, ok := locateMarkdownSelection(rawMD, parts)
		if !ok || sLine != 7 || eLine != 8 {
			t.Fatalf("got lines (%d..%d, ok=%v), want (7..8, true)", sLine, eLine, ok)
		}
	})

	t.Run("heading-and-paragraph-span", func(t *testing.T) {
		parts := []ui.SelectedText{
			{Text: "Architecture Plan", Start: 0, End: len([]rune("Architecture Plan"))},
			{Text: "Use atomic swaps for config.json writes. Keep design rules synchronized.", Start: 0, End: len([]rune("Use atomic swaps"))},
		}
		sLine, eLine, _, _, ok := locateMarkdownSelection(rawMD, parts)
		if !ok || sLine != 1 || eLine != 3 {
			t.Fatalf("got lines (%d..%d, ok=%v), want (1..3, true)", sLine, eLine, ok)
		}
	})

	t.Run("ambiguous-repeated-block-omits-line", func(t *testing.T) {
		parts := []ui.SelectedText{{Text: "Repeated line.", Start: 0, End: len([]rune("Repeated"))}}
		if sLine, eLine, _, _, ok := locateMarkdownSelection(rawMD, parts); ok {
			t.Fatalf("expected ambiguous match to return ok=false, got (%d..%d)", sLine, eLine)
		}
	})

	t.Run("copy-as-markdown-empty-selection-returns-whole-doc", func(t *testing.T) {
		if got := copyMarkdownSelection(rawMD, nil); got != rawMD {
			t.Fatalf("expected whole document for empty selection, got %q", got)
		}
	})
}

func TestFileQuoteRoundTrip(t *testing.T) {
	cases := []struct {
		path      string
		startLine int
		endLine   int
		old       bool
		wantSrc   string
	}{
		{"docs/plan.md", 0, 0, false, "docs/plan.md"},
		{"docs/plan.md", 12, 12, false, "docs/plan.md:12"},
		{"docs/plan.md", 12, 15, false, "docs/plan.md:12–15"},
		{"pkg/sample.go", 4, 6, true, "pkg/sample.go:4–6 (old)"},
	}
	for _, tc := range cases {
		target := encodeFileQuoteTarget(tc.path, tc.startLine, tc.endLine, tc.old)
		gotPath, gotStart, gotEnd, gotOld := decodeFileQuoteTarget(target)
		if gotPath != tc.path || gotStart != tc.startLine || gotEnd != tc.endLine || gotOld != tc.old {
			t.Fatalf("decode(%q) = (%q, %d, %d, %v), want (%q, %d, %d, %v)", target, gotPath, gotStart, gotEnd, gotOld, tc.path, tc.startLine, tc.endLine, tc.old)
		}
		src := formatFileQuoteSource(tc.path, tc.startLine, tc.endLine, tc.old)
		if src != tc.wantSrc {
			t.Fatalf("source = %q, want %q", src, tc.wantSrc)
		}
		q := chatquote.Quote{ID: target, Source: src, Text: "First line\n\nSecond line", File: true}
		prompt := chatquote.List{&q}.Prompt("Please revise this")
		if !strings.Contains(prompt, "#cove-file-") {
			t.Fatalf("expected file quote link in prompt %q", prompt)
		}
		msg := QueuedMessage{Text: prompt, QuotedRefs: []string{"mock.go"}}
		restored := restoreQueue(saveQueue([]QueuedMessage{msg}))[0]
		got, reply := chatquote.Split(formatPromptDisplay(restored.Text, restored.QuotedRefs))
		if len(got) != 1 || *got[0] != q || reply != "@mock.go Please revise this" {
			t.Fatalf("round-trip got %+v, %q; want %+v", got, reply, q)
		}
	}
}

func TestMarkdownPreviewSelectionQuoteAndAnnotate(t *testing.T) {
	for _, locale := range []string{"en", "zh-Hans"} {
		t.Run(locale, func(t *testing.T) {
			a, tt := newHeadlessApp(locale != "en", locale)
			defer a.Close()

			wt := t.TempDir()
			th, tab := a.activeThread(), a.activeTab()
			th.WorktreePath = wt
			th.Status = StatusReady
			th.Messages = nil
			th.Files = nil

			docsDir := filepath.Join(wt, "docs")
			if err := os.MkdirAll(docsDir, 0o755); err != nil {
				t.Fatal(err)
			}
			planContent := "# Rollout Plan\n\nUse **atomic swaps** for reliable config updates.\n\nConfirm rollback safety before shipping.\n"
			if err := os.WriteFile(filepath.Join(docsDir, "plan.md"), []byte(planContent), 0o600); err != nil {
				t.Fatal(err)
			}
			pf := newPreviewFile("plan.md", "docs/plan.md", planContent)
			a.setPreviewFile(th.ID, pf)
			a.ShowDiff = true
			a.Sync()
			tt.Frame()
			tab.ensureComposerSig().Set("draft")
			tt.Frame()

			if !a.isShowingMarkdownPreview(th, pf) {
				t.Fatal("expected Markdown preview mode for docs/plan.md")
			}

			shot := func(name string) {
				if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
					tt.Advance(250 * time.Millisecond)
					savePNG(t, filepath.Join(dir, "md-quote-"+name+"-"+locale+".png"), tt.Image())
				}
			}

			// 1. Drag-select text in Markdown preview -> floating bar appears with Quote, Add comment, Copy.
			renderedLine := "Use atomic swaps for reliable config updates."
			selectQuoteText(t, tt, renderedLine)
			shot("selection")
			if !tt.HasText(a.t("chat.quote")) || !tt.HasText(a.t("review.add")) {
				t.Fatalf("expected floating bar with Quote and Add comment, got %v", tt.Texts())
			}

			// 2. Click Quote -> inserts file quote with source path + line 3 into composer without losing draft.
			if err := tt.Click(a.t("chat.quote")); err != nil {
				t.Fatal(err)
			}
			tt.Type(" note")
			if tab.ComposerInput != "draft note" {
				t.Fatalf("composer not focused or draft lost: %q", tab.ComposerInput)
			}
			q := requireDraftQuote(t, tab, 1)
			if !q.File || q.Source != "docs/plan.md:3" || !strings.Contains(q.Text, "Use") {
				t.Fatalf("unexpected file quote draft: %+v", q)
			}
			shot("draft")

			// 3. Submit reply -> sent message contains file quote block and jump opens docs/plan.md.
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			if len(th.Messages) == 0 || !strings.Contains(th.Messages[0].Text, "[docs/plan.md:3](#cove-file-") || !strings.Contains(th.Messages[0].Text, "draft note") {
				t.Fatalf("unexpected sent message: %+v", th.Messages)
			}
			shot("sent")

			// Close right panel, then click the file quote in chat to reopen docs/plan.md.
			a.ShowDiff = false
			a.clearPreviewFile()
			a.markScreen()
			tt.Frame()
			if err := tt.Click(a.t("chat.jumpQuoteFile")); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !a.ShowDiff || a.activePreviewFile() == nil || a.activePreviewFile().Path != "docs/plan.md" {
				t.Fatalf("expected jump to reopen docs/plan.md, showDiff=%v preview=%+v", a.ShowDiff, a.activePreviewFile())
			}

			// Switch back to Markdown preview (jump with line opened source view).
			a.setMarkdownPreview(th, a.activePreviewFile(), true)
			tt.Frame()

			// 4. Right-click selected text in Markdown preview -> context menu has Quote, Add comment, Copy, Select All, Copy as Markdown.
			selectQuoteText(t, tt, "Confirm rollback safety before shipping.")
			r, ok := tt.Find("Confirm rollback safety before shipping.")
			if !ok {
				t.Fatal("missing target paragraph")
			}
			tt.RightClickAt(ui.Point{X: r.X + 12, Y: r.Center().Y})
			menu := tt.Menu()
			for _, want := range []string{a.t("chat.quote"), a.t("review.add"), a.t("diff.copyAsMarkdown")} {
				if !slices.Contains(menu, want) {
					t.Fatalf("expected %q in Markdown preview context menu, got %q", want, menu)
				}
			}

			// 5. Choose Copy as Markdown from context menu.
			if err := tt.ChooseMenuItem(a.t("diff.copyAsMarkdown")); err != nil {
				t.Fatal(err)
			}
			if got := a.uiCtx.Clipboard().Text(); !strings.Contains(got, "Confir") {
				t.Fatalf("Copy as Markdown clipboard = %q", got)
			}

			// 6. Choose Add comment from context menu -> opens review modal anchored to line 5 and saves note.
			tt.RightClickAt(ui.Point{X: r.X + 12, Y: r.Center().Y})
			if err := tt.ChooseMenuItem(a.t("review.add")); err != nil {
				t.Fatal(err)
			}
			tt.Advance(260 * time.Millisecond)
			if err := tt.Click(a.t("review.placeholder")); err != nil {
				t.Fatal(err)
			}
			tt.Type("Double-check migration rollback")
			if err := tt.Click(a.t("review.save")); err != nil {
				t.Fatal(err)
			}
			tt.Advance(260 * time.Millisecond)
			if len(th.ReviewNotes) != 1 || th.ReviewNotes[0].Anchor.Path != "docs/plan.md" || th.ReviewNotes[0].Anchor.Start != 4 {
				t.Fatalf("expected review note anchored at docs/plan.md line 5 (0-indexed 4), got %+v", th.ReviewNotes)
			}

			// 7. Choose Quote from context menu -> populates composer quote draft with docs/plan.md:5.
			selectQuoteText(t, tt, "Confirm rollback safety before shipping.")
			r2, ok := tt.Find("Confirm rollback safety before shipping.")
			if !ok {
				t.Fatal("missing target paragraph after saving review note")
			}
			tt.RightClickAt(ui.Point{X: r2.X + 12, Y: r2.Center().Y})
			if err := tt.ChooseMenuItem(a.t("chat.quote")); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			q2 := requireDraftQuote(t, tab, 1)
			if !q2.File || q2.Source != "docs/plan.md:5" || !strings.Contains(q2.Text, "Confir") {
				t.Fatalf("context-menu quote = %+v", q2)
			}

			// 8. Escape dismisses the floating selection bar.
			selectQuoteText(t, tt, renderedLine)
			if _, ok := tt.Find(a.t("chat.quote")); !ok {
				t.Fatal("expected floating selection bar Quote button before Escape")
			}
			tt.Key(0, ui.KeyEscape)
			tt.Frame()
			if _, ok := tt.Find(a.t("chat.quote")); ok {
				t.Fatal("expected Escape to dismiss floating selection bar")
			}

			// 9. Scrolling a long Markdown preview dismisses the floating selection bar.
			var longMD strings.Builder
			longMD.WriteString("# Long Document\n\nTarget paragraph for scroll check.\n\n")
			for range 40 {
				longMD.WriteString("Filler line to ensure the Markdown preview scrolls.\n\n")
			}
			longPF := newPreviewFile("long.md", "docs/long.md", longMD.String())
			a.setPreviewFile(th.ID, longPF)
			a.markDiff()
			tt.Frame()
			selectQuoteText(t, tt, "Target paragraph for scroll check.")
			if _, ok := tt.Find(a.t("chat.quote")); !ok {
				t.Fatal("expected floating selection bar before scroll")
			}
			rLong, _ := tt.Find("Target paragraph for scroll check.")
			tt.Scroll(rLong.Center(), 0, 120)
			tt.Frame()
			tt.Frame()
			if _, ok := tt.Find(a.t("chat.quote")); ok {
				t.Fatal("expected scroll to dismiss floating selection bar")
			}
		})
	}
}

func TestDiffViewLineSelectionQuote(t *testing.T) {
	for _, dark := range []bool{false, true} {
		a, tt := newHeadlessApp(dark, "en")
		defer a.Close()

		th, tab := a.activeThread(), a.activeTab()
		th.Status = StatusReady
		th.Messages = nil
		th.Files = []*DiffFile{
			newDiffFile("sample.go", "pkg/sample.go", "M", "old line one\ncontext\n", "new line one\nnew line two\ncontext\n"),
		}
		a.ShowDiff = true
		a.ActiveFileIdx = 0
		a.Sync()
		tt.Advance(260 * time.Millisecond)

		// 1. Select new-side lines 1–2 and click Quote in the review toolbar.
		cur := a.activeDiffPanelFile()
		cur.PanelDiff.SetSelectedLines(editor.DiffLineRange{Side: editor.DiffNew, Start: 0, End: 1}, true)
		tt.Frame()
		if err := tt.Click(a.t("chat.quote")); err != nil {
			t.Fatalf("dark=%v: click Quote in diff toolbar: %v", dark, err)
		}
		tt.Frame()
		q := requireDraftQuote(t, tab, 1)
		if !q.File || q.Source != "pkg/sample.go:1–2" || q.Text != "new line one\nnew line two" {
			t.Fatalf("dark=%v: unexpected new-side diff quote: %+v", dark, q)
		}

		// 2. Select old-side line 1 and quote -> includes (old) attribution.
		cur.PanelDiff.SetSelectedLines(editor.DiffLineRange{Side: editor.DiffOld, Start: 0, End: 0}, true)
		tt.Frame()
		if err := tt.Click(a.t("chat.quote")); err != nil {
			t.Fatalf("dark=%v: click Quote for old side: %v", dark, err)
		}
		tt.Frame()
		qOld := requireDraftQuote(t, tab, 2)
		if !qOld.File || qOld.Source != "pkg/sample.go:1 (old)" || qOld.Text != "old line one" {
			t.Fatalf("dark=%v: unexpected old-side diff quote: %+v", dark, qOld)
		}

		// 3. In TUI mode (no chat composer), quoting copies the formatted quote block to clipboard.
		tab.ViewMode = 1
		a.markScreen()
		tt.Frame()
		cur = a.activeDiffPanelFile()
		cur.PanelDiff.SetSelectedLines(editor.DiffLineRange{Side: editor.DiffOld, Start: 0, End: 0}, true)
		tt.Frame()
		if err := tt.Click(a.t("chat.quote")); err != nil {
			t.Fatalf("dark=%v: click Quote in TUI mode: %v", dark, err)
		}
		if got := a.uiCtx.Clipboard().Text(); !strings.Contains(got, "pkg/sample.go:1 (old)") || !strings.Contains(got, "> old line one") {
			t.Fatalf("dark=%v: expected TUI fallback clipboard quote, got %q", dark, got)
		}
	}
}

func TestMarkdownPreviewAmbiguousSelectionQuotesWithoutLineNumber(t *testing.T) {
	a, tt := newHeadlessApp(false, "en")
	defer a.Close()

	th, tab := a.activeThread(), a.activeTab()
	th.Status = StatusReady
	th.Messages = nil
	th.Files = nil

	content := "Repeated paragraph text.\n\nRepeated paragraph text.\n"
	pf := newPreviewFile("notes.md", "docs/notes.md", content)
	a.setPreviewFile(th.ID, pf)
	a.ShowDiff = true
	a.Sync()
	tt.Frame()

	selectQuoteText(t, tt, "Repeated paragraph text.")
	if !tt.HasText(a.t("chat.quote")) {
		t.Fatalf("expected Quote in floating bar, got %v", tt.Texts())
	}
	if tt.HasText(a.t("review.add")) {
		t.Fatalf("expected Add comment to be hidden when line number is ambiguous")
	}
	if err := tt.Click(a.t("chat.quote")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	q := requireDraftQuote(t, tab, 1)
	if !q.File || q.Source != "docs/notes.md" || !strings.Contains(q.Text, "Repea") {
		t.Fatalf("unexpected ambiguous quote: %+v", q)
	}
}

func TestMarkdownPreviewRichConstructsAndSelectAllMenu(t *testing.T) {
	a, tt := newHeadlessApp(false, "zh-Hans")
	defer a.Close()

	th, tab := a.activeThread(), a.activeTab()
	th.Status = StatusReady
	th.Messages = nil
	th.Files = nil

	content := strings.Join([]string{
		"# 架构评审计划",
		"",
		"请参考 https://github.com/murongg/cove/issues/324 中的 **划词引用** 需求。",
		"",
		"- [x] 支持 Markdown 预览划词引用",
		"> 重要提醒：保持纯 Go 实现。",
		"",
		"| 模块 | 状态 |",
		"| --- | --- |",
		"| 预览面板 | 进行中 |",
	}, "\n") + "\n"
	pf := newPreviewFile("plan.md", "docs/plan.md", content)
	a.setPreviewFile(th.ID, pf)
	a.ShowDiff = true
	a.Sync()
	tt.Frame()

	// 1. Selecting text on a wrapped line with an abbreviated GitHub link still resolves line 3.
	tt.Advance(500 * time.Millisecond)
	linkPara, ok := tt.Find("请参考 \uFFFC\u2060murongg/cove#324 中的 划词引用 需求。")
	if !ok {
		t.Fatal("missing abbreviated-link paragraph")
	}
	pStart := ui.Point{X: linkPara.X + 2, Y: linkPara.Y + 8}
	tt.Drag(pStart, ui.Point{X: pStart.X + 120, Y: pStart.Y})
	tt.Frame()
	if err := tt.Click(a.t("chat.quote")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	q := requireDraftQuote(t, tab, 1)
	if !q.File || q.Source != "docs/plan.md:3" {
		t.Fatalf("expected docs/plan.md:3 for abbreviated-link paragraph, got %+v", q)
	}

	// 2. Selecting inside a blockquote resolves line 6.
	selectQuoteText(t, tt, "重要提醒：保持纯 Go 实现。")
	if err := tt.Click(a.t("chat.quote")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	q = requireDraftQuote(t, tab, 2)
	if !q.File || q.Source != "docs/plan.md:6" {
		t.Fatalf("expected docs/plan.md:6 for blockquote, got %+v", q)
	}

	// 3. Selecting inside a table cell resolves line 10.
	selectQuoteText(t, tt, "预览面板")
	if err := tt.Click(a.t("chat.quote")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	q = requireDraftQuote(t, tab, 3)
	if !q.File || q.Source != "docs/plan.md:10" {
		t.Fatalf("expected docs/plan.md:10 for table cell, got %+v", q)
	}

	// 4. Right-clicking unselected Markdown preview -> Select All -> right-click -> Quote.
	if err := tt.Click(a.t("chat.composerPlaceholder")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	rHeading, ok := tt.Find("架构评审计划")
	if !ok {
		t.Fatal("missing heading")
	}
	tt.RightClickAt(rHeading.Center())
	if err := tt.ChooseMenuItem("全选"); err != nil {
		t.Fatalf("choose Select All from menu %q: %v", tt.Menu(), err)
	}
	tt.Frame()
	tt.RightClickAt(rHeading.Center())
	if err := tt.ChooseMenuItem(a.t("chat.quote")); err != nil {
		t.Fatalf("choose Quote after Select All: %v", err)
	}
	tt.Frame()
	qAll := requireDraftQuote(t, tab, 4)
	if !qAll.File || !strings.HasPrefix(qAll.Source, "docs/plan.md") || !strings.Contains(qAll.Text, "架构评审计划") {
		t.Fatalf("unexpected Select All quote: %+v", qAll)
	}
}

func TestDiffViewGutterClickFloatingBarAndDismiss(t *testing.T) {
	a, tt := newHeadlessApp(false, "en")
	defer a.Close()

	th, tab := a.activeThread(), a.activeTab()
	th.Status = StatusReady
	th.Messages = nil
	th.Files = nil

	var src strings.Builder
	for i := 1; i <= 50; i++ {
		src.WriteString("func line" + string(rune('A'+(i-1)%26)) + "() {}\n")
	}
	pf := newPreviewFile("sample.go", "pkg/sample.go", src.String())
	a.setPreviewFile(th.ID, pf)
	a.ShowDiff = true
	a.Sync()
	tt.Advance(260 * time.Millisecond)

	// Locate the active file bar to compute the gutter position of the first visible line in DiffView.
	barRect, ok := tt.Find("pkg/sample.go")
	if !ok {
		t.Fatal("missing active file path")
	}
	gutterLine1 := ui.Point{X: barRect.X + 12, Y: barRect.Y + barRect.H + 18}
	gutterLine3 := ui.Point{X: barRect.X + 12, Y: barRect.Y + barRect.H + 54}

	// 1. Drag line numbers in DiffView gutter -> floating bar appears with Quote, Add comment, Copy.
	tt.Drag(gutterLine1, gutterLine3)
	tt.Frame()
	tt.Frame()
	rSel, hasSel := pf.PanelDiff.SelectedLines()
	if !hasSel || rSel.End <= rSel.Start {
		t.Fatalf("expected multi-line gutter drag selection, got (%+v, %v)", rSel, hasSel)
	}
	// Copy button only appears in the floating bar (not in review-toolbar).
	copyRect, hasBar := tt.Find(a.t("chat.copyResponse"))
	if !hasBar {
		t.Fatalf("expected DiffView floating selection bar after gutter drag, texts=%v", tt.Texts())
	}

	// 2. Click Copy in floating bar -> copies selected lines and dismisses bar.
	tt.ClickAt(copyRect.Center())
	tt.Frame()
	if got := a.uiCtx.Clipboard().Text(); !strings.Contains(got, "func lineA()") {
		t.Fatalf("floating bar Copy clipboard = %q", got)
	}
	if _, stillOpen := tt.Find(a.t("chat.copyResponse")); stillOpen {
		t.Fatal("expected floating bar to dismiss after Copy")
	}

	// 3. Click line 1 in gutter -> floating bar appears -> click composer outside DiffView -> bar dismisses.
	tt.ClickAt(gutterLine1)
	tt.Frame()
	tt.Frame()
	if _, hasBar := tt.Find(a.t("chat.copyResponse")); !hasBar {
		t.Fatal("expected DiffView floating bar after single gutter click")
	}
	if err := tt.Click(a.t("chat.composerPlaceholder")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, stillOpen := tt.Find(a.t("chat.copyResponse")); stillOpen {
		t.Fatal("expected clicking outside DiffView to dismiss floating bar")
	}

	// 4. Click another line in gutter -> click Quote inside floating bar -> inserts its quote.
	tt.ClickAt(gutterLine3)
	tt.Frame()
	tt.Frame()
	wantRange, ok := pf.PanelDiff.SelectedLines()
	if !ok || wantRange.Start != wantRange.End {
		t.Fatalf("expected single line selected on gutter click, got (%+v, %v)", wantRange, ok)
	}
	wantText, wantStart, _, _, _ := extractDiffLines(pf, wantRange)
	copyRect, hasBar = tt.Find(a.t("chat.copyResponse"))
	if !hasBar {
		t.Fatal("expected DiffView floating bar before Quote click")
	}
	// Quote button is directly left of Add comment / Copy in the floating bar.
	// Click it via its label position inside the floating bar row (same Y as Copy).
	tt.ClickAt(ui.Point{X: copyRect.X - 140, Y: copyRect.Center().Y})
	tt.Frame()
	q := requireDraftQuote(t, tab, 1)
	wantSrc := formatFileQuoteSource("pkg/sample.go", wantStart, wantStart, false)
	if !q.File || q.Source != wantSrc || q.Text != wantText {
		t.Fatalf("expected floating bar Quote to insert %s (%q), got %+v", wantSrc, wantText, q)
	}
	if _, stillOpen := tt.Find(a.t("chat.copyResponse")); stillOpen {
		t.Fatal("expected floating bar to dismiss after Quote")
	}

	// 5. Clicking code text (not gutter) must NOT pop up the floating bar.
	codePt := ui.Point{X: barRect.X + 120, Y: barRect.Y + barRect.H + 20}
	tt.ClickAt(codePt)
	tt.Frame()
	tt.Frame()
	if _, open := tt.Find(a.t("chat.copyResponse")); open {
		t.Fatal("clicking code body should not pop up line-selection floating bar")
	}
}

func TestLocateMarkdownSelectionLinearWithRepeatedBlocks(t *testing.T) {
	var md strings.Builder
	md.WriteString("# Synthetic Report\n\n")
	md.WriteString("| Col A | Col B |\n| --- | --- |\n")
	for range 30 {
		md.WriteString("| Yes | No |\n")
	}
	md.WriteString("\nFinal summary line.\n")
	raw := md.String()
	totalLines := strings.Count(strings.TrimSuffix(raw, "\n"), "\n") + 1

	t.Run("rejects-impossible-order-without-exponential-backtracking", func(t *testing.T) {
		var parts []ui.SelectedText
		parts = append(parts, ui.SelectedText{Text: "Synthetic Report", Start: 0, End: len([]rune("Synthetic Report"))})
		for range 16 {
			parts = append(parts, ui.SelectedText{Text: "Yes", Start: 0, End: 3})
			parts = append(parts, ui.SelectedText{Text: "No", Start: 0, End: 2})
		}
		// Out-of-order final part forces every earlier branch to fail.
		parts = append(parts, ui.SelectedText{Text: "Synthetic Report", Start: 0, End: len([]rune("Synthetic Report"))})

		done := make(chan bool, 1)
		go func() {
			_, _, _, _, ok := locateMarkdownSelection(raw, parts)
			done <- ok
		}()
		select {
		case ok := <-done:
			if ok {
				t.Fatal("expected out-of-order repeated parts to return ok=false")
			}
		case <-time.After(500 * time.Millisecond):
			t.Fatal("locateMarkdownSelection hung on repeated blocks (exponential backtracking)")
		}
	})

	t.Run("select-all-across-repeated-table-rows-resolves-full-document", func(t *testing.T) {
		var parts []ui.SelectedText
		parts = append(parts, ui.SelectedText{Text: "Synthetic Report", Start: 0, End: len([]rune("Synthetic Report"))})
		parts = append(parts, ui.SelectedText{Text: "Col A", Start: 0, End: 5})
		parts = append(parts, ui.SelectedText{Text: "Col B", Start: 0, End: 5})
		for range 30 {
			parts = append(parts, ui.SelectedText{Text: "Yes", Start: 0, End: 3})
			parts = append(parts, ui.SelectedText{Text: "No", Start: 0, End: 2})
		}
		parts = append(parts, ui.SelectedText{Text: "Final summary line.", Start: 0, End: len([]rune("Final summary line."))})

		sLine, eLine, _, _, ok := locateMarkdownSelection(raw, parts)
		if !ok || sLine != 1 || eLine != totalLines {
			t.Fatalf("got (%d..%d, ok=%v), want (1..%d, true)", sLine, eLine, ok, totalLines)
		}
	})

	t.Run("single-repeated-cell-remains-ambiguous", func(t *testing.T) {
		parts := []ui.SelectedText{{Text: "Yes", Start: 0, End: 3}}
		if sLine, eLine, _, _, ok := locateMarkdownSelection(raw, parts); ok {
			t.Fatalf("expected ambiguous single repeated cell to return ok=false, got (%d..%d)", sLine, eLine)
		}
	})

	t.Run("repeated-pair-remains-ambiguous", func(t *testing.T) {
		parts := []ui.SelectedText{
			{Text: "Yes", Start: 0, End: 3},
			{Text: "No", Start: 0, End: 2},
		}
		if sLine, eLine, _, _, ok := locateMarkdownSelection(raw, parts); ok {
			t.Fatalf("expected ambiguous repeated pair to return ok=false, got (%d..%d)", sLine, eLine)
		}
	})
}

func TestMarkdownPreviewFocusClickThenSelectAllDoesNotPopupFloatingBar(t *testing.T) {
	a, tt := newHeadlessApp(false, "zh-Hans")
	defer a.Close()

	th := a.activeThread()
	th.Status = StatusReady
	th.Messages = nil
	th.Files = nil

	var md strings.Builder
	md.WriteString("# Synthetic Spec\n\n")
	md.WriteString("| Key | Value |\n| --- | --- |\n")
	for i := 1; i <= 25; i++ {
		fmt.Fprintf(&md, "| Same | Done |\n")
	}
	md.WriteString("\nClosing paragraph.\n")

	pf := newPreviewFile("spec.md", "docs/spec.md", md.String())
	a.setPreviewFile(th.ID, pf)
	a.ShowDiff = true
	a.Sync()
	tt.Advance(300 * time.Millisecond)

	heading, ok := tt.Find("Synthetic Spec")
	if !ok {
		t.Fatal("missing heading")
	}
	// Plain click to focus Markdown preview, then Select All via Edit command.
	tt.ClickAt(heading.Center())
	tt.Frame()
	if !tt.Command("selectAll") {
		t.Fatal("expected Markdown preview to handle selectAll command")
	}
	tt.Frame()
	if _, open := tt.Find(a.t("chat.quote")); open {
		t.Fatal("plain focus click followed by Cmd+A must not pop up floating selection bar")
	}
	tt.SetClipboard("")
	tt.Command("copy")
	if got := tt.Clipboard(); !strings.Contains(got, "Synthetic Spec") || !strings.Contains(got, "Closing paragraph.") {
		t.Fatalf("expected full Markdown text copied, got %q", got)
	}

	// Drag-selecting opens the floating bar; pressing Select All should dismiss the stale drag bar.
	selectQuoteText(t, tt, "Synthetic Spec")
	if _, open := tt.Find(a.t("chat.quote")); !open {
		t.Fatal("expected floating selection bar after drag selection")
	}
	if !tt.Command("selectAll") {
		t.Fatal("expected selectAll command after drag selection")
	}
	tt.Frame()
	if _, open := tt.Find(a.t("chat.quote")); open {
		t.Fatal("expected Select All to dismiss stale drag floating selection bar")
	}
}
