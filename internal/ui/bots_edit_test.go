package coveui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cove/internal/bots"
	"cove/internal/chatquote"

	"github.com/egoist/mygo/ui"
)

func TestBotEditLastMessage(t *testing.T) {
	for _, locale := range []string{"en", "zh-Hans"} {
		t.Run(locale, func(t *testing.T) {
			a, tester, mgr, b, _ := setupBotQueueTestApp(t, locale != "en", locale)
			runner := &featureCaptureRunner{}
			a.Runner = runner
			id := b.Chats[0].ID
			key := a.botRunKey(botViewChat, b.ID+":"+id)
			for _, m := range []bots.BotMessage{
				{Kind: "user", Sender: "Owner · Cove", Text: "Before reset"},
				{Kind: bots.MessageKindContextReset},
				{ID: "in-synthetic", Kind: "user", Sender: "Example · Webhook", Text: "External request"},
				{Kind: "user", Sender: "Owner · Cove", Text: "Earlier request"},
				{Kind: "assistant", Text: "Earlier result"},
				{Kind: "user", Sender: "Owner · Cove", Text: "Old request", Attachments: []string{"/mock/file.txt"}},
				{Kind: "assistant", Text: "Old reply"},
			} {
				if _, err := mgr.AppendChatMessage(b.ID, id, m); err != nil {
					t.Fatal(err)
				}
			}
			if err := mgr.SetChatSessionID(b.ID, id, "old-session"); err != nil {
				t.Fatal(err)
			}
			count := len(b.Chats[0].Messages)
			st := a.bots
			st.composerDraft.Set("unsent")
			a.markBots()
			tester.Frame()
			if err := tester.Hover("Old request"); err != nil {
				t.Fatal(err)
			}
			shot := func(name string) {
				tester.Advance(250 * time.Millisecond)
				if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
					savePNG(t, filepath.Join(dir, "bot-edit-"+name+"-"+locale+".png"), tester.Image())
				}
			}
			shot("hover")
			if err := tester.Click(a.t("chat.editLast")); err != nil {
				t.Fatal(err)
			}
			shot("composer")
			tester.Type(" again")
			if st.composerDraft.Peek() != "Old request again" || len(st.composerAttachments) != 1 || !tester.HasText(a.t("chat.editing")) {
				t.Fatal("edit did not load and focus original message")
			}
			tester.Key(0, ui.KeyEscape)
			tester.Key(0, ui.KeyUp)
			if st.composerDraft.Peek() != "unsent" || len(st.composerAttachments) != 0 || b.Chats[0].SessionID != "old-session" {
				t.Fatal("lost draft or session on cancel")
			}
			tester.Key(ui.Cmd, ui.KeyA)
			tester.Key(0, ui.KeyBackspace)
			tester.Key(0, ui.KeyUp)
			if st.composerDraft.Peek() != "Old request" {
				t.Fatal("up did not recall message")
			}
			tester.Key(ui.Cmd, ui.KeyA)
			tester.Type("Revised request")
			tester.Key(0, ui.KeyEnter)
			frameUntil(t, tester, "edited bot reply", func() bool { return !a.isBotRunActive(key) })
			chat := mgr.BotByID(b.ID).Chats[0]
			if len(runner.reqs) != 1 || len(chat.Messages) != count || chat.Messages[count-2].Text != "Revised request" || chat.Messages[count-1].Text != "Done." || chat.SessionID != "sess-captured-1" {
				t.Fatal("edit did not replace the last turn and start a fresh session")
			}
			req := runner.reqs[0]
			if req.SessionID != "" || req.SessionCacheGeneration == "" || len(req.Files) != 1 ||
				strings.Contains(req.Prompt, "Before reset") || strings.Contains(req.Prompt, "External request") ||
				strings.Contains(req.Prompt, "Old request") || strings.Contains(req.Prompt, "Old reply") ||
				!strings.Contains(req.Prompt, "Earlier result") || !strings.Contains(req.Prompt, "Revised request") {
				t.Fatalf("unexpected edit request %+v", req)
			}
			st.composerDraft.Set("Next question")
			a.sendBotChatPrompt(b.ID, id)
			frameUntil(t, tester, "bot follow-up", func() bool { return !a.isBotRunActive(key) })
			if len(runner.reqs) != 2 || runner.reqs[1].SessionID != chat.SessionID || runner.reqs[1].SessionCacheGeneration != req.SessionCacheGeneration || runner.reqs[1].Prompt != "Next question" {
				t.Fatal("follow-up did not resume the replacement session")
			}
		})
	}
}

func TestBotEditGuards(t *testing.T) {
	a, tester, mgr, b, _ := setupBotQueueTestApp(t, false, "en")
	id := b.Chats[0].ID
	key := a.botRunKey(botViewChat, b.ID+":"+id)
	if _, err := mgr.AppendChatMessage(b.ID, id, bots.BotMessage{Kind: "user", Sender: "Owner · Cove", Attachments: []string{"/mock/a.txt"}}); err != nil {
		t.Fatal(err)
	}
	a.enqueueBotMessage(key, QueuedMessage{Text: "pending"})
	tester.Frame()
	if _, ok := tester.Find(a.t("chat.editLast")); ok {
		t.Fatal("can edit while queued")
	}
	a.clearBotQueue(key)
	tester.Frame()
	if err := tester.Click(a.t("chat.editLast")); err != nil {
		t.Fatal(err)
	}
	tester.Type("Revision")
	peer, err := bots.NewManager(mgr.Store().Root(), bots.NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(peer.WaitBackgroundRuns)
	if err := peer.ResetChatSession(b.ID, id, false); err != nil {
		t.Fatal(err)
	}
	tester.Key(0, ui.KeyEnter)
	msgs := mgr.BotByID(b.ID).Chats[0].Messages
	if msgs[len(msgs)-1].Kind != bots.MessageKindContextReset || a.bots.composerDraft.Peek() != "Revision" {
		t.Fatal("stale edit overwrote new activity or lost revision")
	}
	if err := tester.Click(a.t("rename.cancel")); err != nil {
		t.Fatal(err)
	}
	if _, ok := tester.Find(a.t("chat.editLast")); ok {
		t.Fatal("can edit across reset")
	}
}

func TestBotDraftSwitchDuringEdit(t *testing.T) {
	a, tt, mgr, b, _ := setupBotQueueTestApp(t, false, "en")
	id := b.Chats[0].ID
	other, err := mgr.CreateChat(b.ID, "Side chat")
	if err != nil {
		t.Fatal(err)
	}
	quotes := chatquote.List{
		{ID: "source", Source: "Mock", Text: "Previous question"},
		{ID: "another", Source: "Mock", Text: "Another question"},
	}
	if _, err := mgr.AppendChatMessage(b.ID, id, bots.BotMessage{Kind: "user", Sender: "Owner · Cove", Text: quotes.Prompt("Question")}); err != nil {
		t.Fatal(err)
	}
	st := a.bots
	original := chatquote.List{
		{ID: "draft", Source: "Mock", Text: "Draft quote"},
		{ID: "draft", Source: "Mock", Text: "Another draft quote"},
	}
	st.quote.signal().Set(original)
	st.composerDraft.Set("Unsent")
	a.markBots()
	tt.Frame()
	switchBack := func() {
		t.Helper()
		a.openBotChat(b.ID, other.ID)
		tt.Frame()
		if len(st.quote.signal().Peek()) > 0 || st.edit != nil || st.composerDraft.Peek() != "" {
			t.Fatal("draft leaked into other chat")
		}
		a.openBotChat(b.ID, id)
		tt.Frame()
	}
	switchBack()
	if st.quote.signal().Peek().Prompt("") != original.Prompt("") || !tt.HasText(original[1].Text) {
		t.Error("lost draft quote")
	}
	if err := tt.Click(a.t("chat.editLast")); err != nil {
		t.Fatal(err)
	}
	tt.Type(" revised")
	switchBack()
	a.setActivePage("")
	tt.Frame()
	a.setActivePage("bots")
	tt.Frame()
	if st.edit == nil || !tt.HasText(a.t("chat.editing")) || st.composerDraft.Peek() != "Question revised" || st.quote.signal().Peek().Prompt("") != quotes.Prompt("") {
		t.Fatal("lost edit on switch")
	}
	tt.Key(0, ui.KeyEscape)
	if st.composerDraft.Peek() != "Unsent" || st.quote.signal().Peek().Prompt("") != original.Prompt("") {
		t.Fatal("cancel lost previous draft")
	}
}

func TestBotDraftAfterPeerDeletesChat(t *testing.T) {
	a, tt, mgr, b, _ := setupBotQueueTestApp(t, false, "en")
	other, err := mgr.CreateChat(b.ID, "Temporary chat")
	if err != nil {
		t.Fatal(err)
	}
	a.openBotChat(b.ID, other.ID)
	tt.Frame()
	a.bots.composerDraft.Set("Temporary draft")
	a.bots.composerAttachments = []Attachment{{ID: "mock", Name: "mock.txt", Path: "/mock/mock.txt"}}
	if err := mgr.DeleteChat(b.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	a.markBots()
	tt.Frame()
	if a.bots.activeChat != b.Chats[0].ID || a.bots.composerDraft.Peek() != "" || len(a.bots.composerAttachments) != 0 {
		t.Fatal("removed chat draft leaked into home chat")
	}
}

func TestBotDelayedAttachment(t *testing.T) {
	a, tt, mgr, b, _ := setupBotQueueTestApp(t, false, "en")
	id := b.Chats[0].ID
	other, err := mgr.CreateChat(b.ID, "Side chat")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "mock.txt")
	if err := os.WriteFile(path, []byte("mock"), 0600); err != nil {
		t.Fatal(err)
	}
	a.pickFilesFunc = func() ([]string, error) {
		a.openBotChat(b.ID, other.ID)
		tt.Frame()
		return []string{path}, nil
	}
	a.openBotAttachmentPicker()
	tt.Frame()
	if len(a.bots.composerAttachments) != 0 {
		t.Error("attachment appeared in other chat")
	}
	a.openBotChat(b.ID, id)
	tt.Frame()
	if len(a.bots.composerAttachments) != 1 || a.bots.composerAttachments[0].Path != path {
		t.Fatal("original draft lost attachment")
	}
}

func TestBotQueueEditPreservesDraft(t *testing.T) {
	a, tt, _, b, runner := setupBotQueueTestApp(t, true, "zh-Hans")
	id := b.Chats[0].ID
	key := a.botRunKey(botViewChat, b.ID+":"+id)
	st := a.bots
	st.composerDraft.Set("Unsent")
	st.composerAttachments = []Attachment{{ID: "mock", Path: "/mock/test.txt", Name: "test.txt"}}
	quotes := chatquote.List{{ID: "source", Source: "Mock", Text: "Unsent quote"}}
	st.quote.signal().Set(quotes)
	a.enqueueBotMessage(key, QueuedMessage{Text: "Pending"})
	tt.Frame()
	check := func() {
		t.Helper()
		if st.composerDraft.Peek() != "Unsent" || len(st.composerAttachments) != 1 || st.quote.signal().Peek().Prompt("") != quotes.Prompt("") {
			t.Fatal("previous draft was overwritten")
		}
	}
	if err := tt.Click(a.t("chat.queueEdit")); err != nil {
		t.Fatal(err)
	}
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, "queue-edit.png"), tt.Image())
	}
	tt.Key(0, ui.KeyEscape)
	check()
	if len(a.botQueue(key)) != 1 || a.botQueue(key)[0].Text != "Pending" {
		t.Fatal("cancel lost queued prompt")
	}
	if err := tt.Click(a.t("chat.queueEdit")); err != nil {
		t.Fatal(err)
	}
	st.composerDraft.Set("Updated")
	tt.Frame()
	if err := tt.Click(a.t("chat.send")); err != nil {
		t.Fatal(err)
	}
	turn := waitTurnStart(t, tt, runner.started)
	defer func() { close(turn.release); <-turn.done; tt.Frame() }()
	if !strings.Contains(turn.prompt, "Updated") || strings.Contains(turn.prompt, "Unsent") {
		t.Fatal("wrong prompt sent")
	}
	check()
}

func TestBotRetryReply(t *testing.T) {
	a, tt, mgr, b, _ := setupBotQueueTestApp(t, false, "en")
	id := b.Chats[0].ID
	key := a.botRunKey(botViewChat, b.ID+":"+id)
	runner := &featureCaptureRunner{}
	a.Runner = runner
	for _, m := range []bots.BotMessage{{Kind: "user", Sender: "Owner · Cove", Text: "Mock request", Attachments: []string{"/mock/test.txt"}}, {Kind: "assistant", Text: "Mock failure", Failed: true}} {
		if _, err := mgr.AppendChatMessage(b.ID, id, m); err != nil {
			t.Fatal(err)
		}
	}
	count := len(b.Chats[0].Messages)
	a.bots.composerDraft.Set("Unsent")
	a.markBots()
	tt.Frame()
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, "bot-retry.png"), tt.Image())
	}
	if err := tt.Click(a.t("chat.retryResponse")); err != nil {
		t.Fatal(err)
	}
	frameUntil(t, tt, "retry", func() bool { return !a.isBotRunActive(key) })
	msgs := mgr.BotByID(b.ID).Chats[0].Messages
	if len(msgs) != count || msgs[count-1].Text != "Done." || a.bots.composerDraft.Peek() != "Unsent" {
		t.Fatal("retry did not replace failed reply or lost draft")
	}
	if len(runner.reqs) != 1 || !strings.Contains(runner.reqs[0].Prompt, "Mock request") || len(runner.reqs[0].Files) != 1 || strings.Contains(runner.reqs[0].Prompt, "Mock failure") {
		t.Fatal("retry lost prompt or file")
	}
	a.enqueueBotMessage(key, QueuedMessage{Text: "Pending"})
	tt.Frame()
	if _, ok := tt.Find(a.t("chat.retryResponse")); ok {
		t.Fatal("retry allowed while queued")
	}
}
