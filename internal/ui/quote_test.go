package coveui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cove/internal/bots"
	"cove/internal/chatquote"

	"github.com/egoist/mygo/ui"
)

func selectQuoteText(t *testing.T, tt *ui.Tester, text string) {
	t.Helper()
	tt.Advance(500 * time.Millisecond)
	r, ok := tt.Find(text)
	if !ok {
		t.Fatalf("missing %q in %v", text, tt.Texts())
	}
	p := r.Center()
	p.X = r.X + 1
	end := p
	end.X += 45
	tt.Drag(p, end)
	tt.Frame()
}

func TestMessageQuote(t *testing.T) {
	for _, locale := range []string{"en", "zh-Hans"} {
		t.Run(locale, func(t *testing.T) {
			a, tt := newHeadlessApp(locale != "en", locale)
			defer a.Close()
			th, tab := a.activeThread(), a.activeTab()
			src := &Message{ID: "mock-user", IsUser: true, Text: "Sample content for selection"}
			th.Messages = []*Message{
				src,
				{ID: "mock-response", Text: "Another synthetic response"},
				{ID: "mock-handoff", IsUser: true, Text: "Continue", HandoffFrom: ProviderCodex, HandoffTo: ProviderClaude},
			}
			th.Status = StatusReady
			tab.ComposerInput = "draft"
			a.Sync()
			tt.Frame()
			shot := func(name string) {
				if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
					tt.Advance(250 * time.Millisecond)
					savePNG(t, filepath.Join(dir, "quote-"+name+"-"+locale+".png"), tt.Image())
				}
			}
			selectQuoteText(t, tt, src.Text)
			shot("selection")
			if err := tt.Click(a.t("chat.quote")); err != nil {
				t.Fatal(err)
			}
			tt.Type(" reply")
			if tab.ComposerInput != "draft reply" {
				t.Fatalf("composer not focused or draft lost: %q", tab.ComposerInput)
			}
			shot("draft")
			label, _ := tt.Find(a.t("chat.you"))
			editor, _ := tt.Find(a.t("chat.composerPlaceholder"))
			if label.X > editor.X+36 {
				t.Errorf("quote source too far from left edge: %v, %v", label, editor)
			}
			if err := tt.Click(a.t("chat.removeQuote")); err != nil {
				t.Fatal(err)
			}
			for _, text := range []string{src.Text, th.Messages[1].Text} {
				selectQuoteText(t, tt, text)
				if err := tt.Click(a.t("chat.quote")); err != nil {
					t.Fatal(err)
				}
			}
			shot("multiple-drafts")
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			saved := buildSavedMessages(th)
			if len(saved) < 4 || !strings.Contains(saved[3].Text, "> Anoth") || strings.Contains(saved[3].Text, "synthetic") || !strings.Contains(saved[3].Text, "draft reply") {
				t.Fatalf("unexpected saved reply: %+v", saved)
			}
			if first, second := strings.Index(saved[3].Text, "#cove-message-mock-user"), strings.Index(saved[3].Text, "#cove-message-mock-response"); first < 0 || second <= first {
				t.Fatalf("expected both quote sources in selection order, got %q", saved[3].Text)
			}
			if quotes, _ := chatquote.Split(saved[3].Text); len(quotes) != 2 || quotes[1].Source != providerDisplayName(ProviderCodex) {
				t.Errorf("unexpected sources before handoff: %+v", quotes)
			}
			if _, ok := tt.Find(a.t("chat.removeQuote")); ok {
				t.Fatal("quote left on composer")
			}
			shot("sent")
			if n := strings.Count(strings.Join(tt.Texts(), "\n"), a.t("chat.jumpQuote")); n < 2 {
				t.Fatalf("expected both jump controls, got %d", n)
			}
			if err := tt.Click(a.t("chat.jumpQuote")); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestBotMessageQuote(t *testing.T) {
	a, tt, mgr, b, runner := setupBotQueueTestApp(t, true, "en")
	chatID := b.Chats[0].ID
	src, err := mgr.AppendChatMessage(b.ID, chatID, bots.BotMessage{Kind: "assistant", Text: "Sample bot response", BotID: b.ID})
	if err != nil {
		t.Fatal(err)
	}
	other, err := mgr.AppendChatMessage(b.ID, chatID, bots.BotMessage{Kind: "assistant", Text: "Another bot response", BotID: b.ID})
	if err != nil {
		t.Fatal(err)
	}
	a.markBots()
	tt.Frame()
	selectQuoteText(t, tt, src.Text)
	if err := tt.Click(a.t("chat.quote")); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{other.Text, src.Text} {
		selectQuoteText(t, tt, text)
		if err := tt.Click(a.t("chat.quote")); err != nil {
			t.Fatal(err)
		}
	}
	if err := tt.Click(a.t("chat.removeQuote")); err != nil {
		t.Fatal(err)
	}
	tt.Type("explain")
	tt.Key(0, ui.KeyEnter)
	turn := waitTurnStart(t, tt, runner.started)
	defer func() { close(turn.release); <-turn.done; tt.Frame() }()
	if !strings.Contains(turn.prompt, "> Sampl") || !strings.Contains(turn.prompt, "explain") || !tt.HasText("explain") {
		t.Fatalf("unexpected bot prompt %q", turn.prompt)
	}
	if strings.Count(turn.prompt, "#cove-message-") != 2 || strings.Index(turn.prompt, "#cove-message-"+other.ID) >= strings.Index(turn.prompt, "#cove-message-"+src.ID) {
		t.Fatalf("expected two remaining quotes, got %q", turn.prompt)
	}
	if err := tt.Click(a.t("chat.jumpQuote")); err != nil {
		t.Fatal(err)
	}
}

func TestMessageQuoteCopyAndJump(t *testing.T) {
	a, tt := newHeadlessApp(false, "en")
	defer a.Close()
	th, tab := a.activeThread(), a.activeTab()
	src := &Message{ID: "first", IsUser: true, Text: "Sample text for copying", CreatedAt: time.Date(2025, 1, 1, 10, 32, 0, 0, time.Local)}
	th.Messages = []*Message{src}
	for range 30 {
		th.Messages = append(th.Messages, &Message{ID: a.nextID("mock"), IsUser: true, Text: "Filler"})
	}
	th.Messages[len(th.Messages)-1].Text = "Last sample"
	tab.ForceScrollBottom = true
	a.Sync()
	tt.Frame()
	selectQuoteText(t, tt, "Last sample")
	if !tt.HasText(a.t("chat.quote")) {
		t.Fatal("selection not shown")
	}
	tab.chatScroll().ScrollTo(0, tab.chatScroll().Y()-40)
	tt.Frame()
	tt.Frame()
	if tt.HasText(a.t("chat.quote")) {
		t.Fatal("selection menu still open after a short scroll")
	}
	tab.chatScroll().ScrollTo(0, 0)
	tt.Frame()
	tt.Frame()
	if tt.HasText(a.t("chat.quote")) {
		t.Fatal("selection menu still open after scrolling")
	}
	selectQuoteText(t, tt, src.Text)
	if err := tt.Click(a.t("chat.copyResponse")); err != nil {
		t.Fatal(err)
	}
	copied := a.uiCtx.Clipboard().Text()
	if copied == "" || copied == src.Text || !strings.HasPrefix(src.Text, copied) {
		t.Fatalf("copied %q", copied)
	}
	selectQuoteText(t, tt, src.Text)
	if err := tt.Click(a.t("chat.quote")); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("You · 10:32") {
		t.Fatalf("missing attribution %v", tt.Texts())
	}
	if err := tt.Click(a.t("chat.scrollToBottom")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tab.chatScroll().Y() < 100 {
		t.Fatal("expected long conversation")
	}
	if err := tt.Click(a.t("chat.jumpQuote")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tab.chatScroll().Y() > 1 || !tt.HasText(src.Text) {
		t.Fatalf("wrong scroll position %v", tab.chatScroll().Y())
	}
}

func TestMessageQuoteRoundTrip(t *testing.T) {
	quotes := chatquote.List{
		{ID: "mock/source (1)", Source: "Mock Bot · 10:21", Text: "一段中文🙂\n\n> another line\n@all"},
		{ID: "mock/source (1)", Source: "Mock Bot · 10:21", Text: "Second selection from the same message"},
		{ID: "mock.go:2", Source: "mock.go:2", Text: "Sample line", File: true},
	}
	msg := QueuedMessage{Text: quotes.Prompt("reply"), QuotedRefs: []string{"mock.go"}}
	queued := restoreQueue(saveQueue([]QueuedMessage{msg}))[0]
	got, reply := chatquote.Split(formatPromptDisplay(queued.Text, queued.QuotedRefs))
	if reply != "@mock.go reply" || !slices.EqualFunc(got, quotes, func(a, b *chatquote.Quote) bool { return *a == *b }) {
		t.Fatalf("got %+v, %q", got, reply)
	}
	for _, text := range []string{"> normal\n\nreply", "> [x](#cove-message-x)\n> snippet\nunquoted\n\nreply"} {
		if got, body := chatquote.Split(text); len(got) != 0 || body != text {
			t.Fatalf("changed ordinary text %q", text)
		}
	}

	a, _ := newHeadlessApp(false, "en")
	defer a.Close()
	th, tab := a.activeThread(), a.activeTab()
	th.Queue = []QueuedMessage{queued}
	a.editQueuedMessage(tab, th, 0)
	if tab.ComposerInput != "reply" || tab.quote.take(tab.ComposerInput) != msg.Text {
		t.Fatal("queue edit did not restore all quote drafts")
	}
}
