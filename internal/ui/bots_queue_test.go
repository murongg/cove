package coveui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cove/internal/bots"

	"github.com/egoist/mygo/ui"
)

func setupBotQueueTestApp(t *testing.T, dark bool, locale string) (*App, *ui.Tester, *bots.Manager, *bots.Bot, *mockQueueRunner) {
	t.Helper()
	mgr, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.WaitBackgroundRuns)

	b, err := mgr.CreateBot(bots.CreateBotInput{
		Name:     "Queue Bot",
		Provider: "claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Disable background auto-distill so mockQueueRunner only observes interactive chat turns.
	if b.AutoMemory {
		_ = mgr.ToggleUpkeep(b.ID, "auto_memory")
	}

	app, tester := newHeadlessApp(dark, locale)
	t.Cleanup(app.Close)
	app.InitBotsManager(mgr)
	runner := &mockQueueRunner{started: make(chan *controllableTurn, 16)}
	app.Runner = runner

	app.openBotChat(b.ID, b.Chats[0].ID)
	app.Sync()
	tester.Frame()
	return app, tester, mgr, b, runner
}

func TestBotChatQueueAutoDrainReorderEditRemoveAndScreenshots(t *testing.T) {
	app, tester, mgr, b, runner := setupBotQueueTestApp(t, true, "zh-Hans")
	st := app.ensureBotsState()
	chatID := b.Chats[0].ID
	queueKey := app.botRunKey(botViewChat, b.ID+":"+chatID)

	// 1. Start Turn 1.
	st.composerDraft.Set("first bot task")
	tester.Frame()
	if err := tester.Click("发送"); err != nil {
		t.Fatalf("send first bot task: %v", err)
	}
	turn1 := waitTurnStart(t, tester, runner.started)
	if !strings.Contains(turn1.prompt, "first bot task") {
		t.Fatalf("expected turn1 prompt to contain 'first bot task', got %q", turn1.prompt)
	}

	// 2. While Turn 1 is running, queue two follow-up prompts without cancelling Turn 1.
	st.composerDraft.Set("second bot task")
	tester.Frame()
	if err := tester.Click("排队"); err != nil {
		t.Fatalf("queue second bot task: %v", err)
	}
	st.composerDraft.Set("third bot task")
	tester.Frame()
	if err := tester.Click("排队"); err != nil {
		t.Fatalf("queue third bot task: %v", err)
	}
	tester.Frame()

	select {
	case <-turn1.cancelled:
		t.Fatal("queuing follow-up messages must not cancel active turn1")
	default:
	}

	q := app.botQueue(queueKey)
	if len(q) != 2 {
		t.Fatalf("expected 2 queued bot messages, got %d", len(q))
	}
	if !tester.HasText("待发送队列 (2)") || !tester.HasText("second bot task") || !tester.HasText("third bot task") {
		t.Fatalf("expected bot queue strip with both prompts visible, texts=%v", tester.Texts())
	}

	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		st.composerDraft.Set("顺便检查一下回归测试")
		tester.Frame()
		tester.Advance(260 * time.Millisecond)
		savePNG(t, filepath.Join(dir, "cove-bot-queue-dark-zh.png"), tester.Image())
		app.ThemeMode = 1
		app.Sync()
		tester.Frame()
		tester.Advance(260 * time.Millisecond)
		savePNG(t, filepath.Join(dir, "cove-bot-queue-light-zh.png"), tester.Image())
		app.ThemeMode = 2
		app.Sync()
		st.composerDraft.Set("")
		tester.Frame()
		tester.Advance(260 * time.Millisecond)
	}

	// 3. Drag-and-drop "third bot task" onto "second bot task" to reorder the queue.
	src, ok := tester.Find("third bot task")
	if !ok {
		t.Fatal("expected to locate 'third bot task' row for drag reorder")
	}
	dst, ok := tester.Find("second bot task")
	if !ok {
		t.Fatal("expected to locate 'second bot task' row for drag reorder")
	}
	sx, sy := src.X+src.W/2, src.Y+src.H/2
	dx, dy := dst.X+dst.W/2, dst.Y+dst.H/2
	tester.Press(ui.Point{X: sx, Y: sy}, 0)
	tester.MoveTo(ui.Point{X: sx, Y: sy - 8})
	tester.MoveTo(ui.Point{X: dx, Y: dy})
	tester.Release(ui.Point{X: dx, Y: dy})
	tester.Frame()

	q = app.botQueue(queueKey)
	if len(q) != 2 || q[0].Text != "third bot task" || q[1].Text != "second bot task" {
		t.Fatalf("expected drag-reordered queue [third bot task, second bot task], got %+v", q)
	}

	// 4. Edit index 1 ("second bot task") back into composer, then re-queue it.
	app.editBotQueuedMessage(queueKey, 1, true)
	if st.composerDraft.Peek() != "second bot task" || len(app.botQueue(queueKey)) != 1 {
		t.Fatalf("expected editBotQueuedMessage to restore draft, draft=%q queue=%d", st.composerDraft.Peek(), len(app.botQueue(queueKey)))
	}
	tester.Frame()
	if err := tester.Click("排队"); err != nil {
		t.Fatalf("re-queue second bot task: %v", err)
	}
	if len(app.botQueue(queueKey)) != 2 {
		t.Fatalf("expected 2 queued items after re-queue, got %d", len(app.botQueue(queueKey)))
	}

	// 5. Complete Turn 1 -> auto-drains "third bot task" -> complete -> auto-drains "second bot task".
	close(turn1.release)
	turn2 := waitTurnStart(t, tester, runner.started)
	if !strings.Contains(turn2.prompt, "third bot task") {
		t.Fatalf("expected auto-drained turn2 'third bot task', got %q", turn2.prompt)
	}
	close(turn2.release)
	turn3 := waitTurnStart(t, tester, runner.started)
	if !strings.Contains(turn3.prompt, "second bot task") {
		t.Fatalf("expected auto-drained turn3 'second bot task', got %q", turn3.prompt)
	}
	close(turn3.release)

	frameUntil(t, tester, "bot queue to drain", func() bool {
		return !app.isBotRunActive(queueKey) && len(app.botQueue(queueKey)) == 0
	})
	if cur := mgr.BotByID(b.ID); cur == nil || len(cur.Chats[0].Messages) < 6 {
		t.Fatalf("expected all 3 user/assistant turn pairs persisted, got %+v", cur)
	}
}

func TestBotChatSteerInterruptsAndStopPreservesQueue(t *testing.T) {
	app, tester, _, b, runner := setupBotQueueTestApp(t, true, "zh-Hans")
	st := app.ensureBotsState()
	chatID := b.Chats[0].ID
	queueKey := app.botRunKey(botViewChat, b.ID+":"+chatID)

	// 1. Start Turn 1.
	st.composerDraft.Set("slow bot refactor")
	tester.Frame()
	if err := tester.Click("发送"); err != nil {
		t.Fatalf("send slow bot refactor: %v", err)
	}
	turn1 := waitTurnStart(t, tester, runner.started)

	// 2. Steer directly from composer -> cancels Turn 1 and immediately starts Turn 2.
	st.composerDraft.Set("urgent bot hotfix")
	tester.Frame()
	if err := tester.Click("插队"); err != nil {
		t.Fatalf("steer urgent bot hotfix: %v", err)
	}
	select {
	case <-turn1.cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("expected turn1 to be cancelled by steer")
	}
	turn2 := waitTurnStart(t, tester, runner.started)
	if !strings.Contains(turn2.prompt, "urgent bot hotfix") {
		t.Fatalf("expected steered turn2 'urgent bot hotfix', got %q", turn2.prompt)
	}
	<-turn1.done
	tester.Frame()
	if !app.isBotRunActive(queueKey) {
		t.Fatal("stale completion from cancelled turn1 must not clear active steered turn2")
	}

	// 3. Queue another prompt, then click Stop -> Turn 2 stops and queued item stays waiting.
	st.composerDraft.Set("later bot cleanup")
	tester.Frame()
	if err := tester.Click("排队"); err != nil {
		t.Fatalf("queue later bot cleanup: %v", err)
	}
	tester.Frame()
	if err := tester.Click("停止"); err != nil {
		t.Fatalf("click stop while bot queue non-empty: %v", err)
	}
	<-turn2.done
	frameUntil(t, tester, "bot run stopped", func() bool {
		return !app.isBotRunActive(queueKey)
	})
	q := app.botQueue(queueKey)
	if len(q) != 1 || q[0].Text != "later bot cleanup" {
		t.Fatalf("expected Stop to preserve queued bot prompt without auto-starting, queue=%+v", q)
	}

	// 4. Clicking "立即发送" on the remaining queued prompt dispatches it cleanly.
	tester.Frame()
	if err := tester.Click("立即发送"); err != nil {
		t.Fatalf("click send now on queued bot prompt: %v", err)
	}
	turn3 := waitTurnStart(t, tester, runner.started)
	if !strings.Contains(turn3.prompt, "later bot cleanup") {
		t.Fatalf("expected turn3 'later bot cleanup', got %q", turn3.prompt)
	}
	close(turn3.release)
	<-turn3.done
	frameUntil(t, tester, "turn3 done", func() bool {
		return !app.isBotRunActive(queueKey) && len(app.botQueue(queueKey)) == 0
	})
}

func TestBotWorkerAndGroupQueueAutoDrain(t *testing.T) {
	app, tester, mgr, b1, runner := setupBotQueueTestApp(t, true, "zh-Hans")
	st := app.ensureBotsState()

	// Part A: Bot Worker queue auto-drain.
	wk, err := mgr.RegisterWorker(b1.ID, bots.BotWorker{
		ChatID:       b1.Chats[0].ID,
		RepoName:     "demo",
		Branch:       "bot/queue-test",
		WorktreePath: t.TempDir(),
		Title:        "Queue worker",
		Status:       "waiting",
	})
	if err != nil {
		t.Fatal(err)
	}
	st.viewKind = botViewWorker
	st.activeBotID = b1.ID
	st.activeWkID = wk.ID
	app.markBots()
	tester.Frame()

	wkKey := app.botRunKey(botViewWorker, wk.ID)
	st.composerDraft.Set("worker turn 1")
	tester.Frame()
	if err := tester.Click("发送"); err != nil {
		t.Fatalf("send worker turn 1: %v", err)
	}
	wkTurn1 := waitTurnStart(t, tester, runner.started)

	st.composerDraft.Set("worker turn 2")
	tester.Frame()
	if err := tester.Click("排队"); err != nil {
		t.Fatalf("queue worker turn 2: %v", err)
	}
	if len(app.botQueue(wkKey)) != 1 {
		t.Fatalf("expected 1 queued worker message, got %d", len(app.botQueue(wkKey)))
	}
	close(wkTurn1.release)
	wkTurn2 := waitTurnStart(t, tester, runner.started)
	if wkTurn2.prompt != "worker turn 2" {
		t.Fatalf("expected auto-drained worker turn2, got %q", wkTurn2.prompt)
	}
	close(wkTurn2.release)
	frameUntil(t, tester, "worker queue drained", func() bool {
		return !app.isBotRunActive(wkKey) && len(app.botQueue(wkKey)) == 0
	})

	// Part B: Bot Group queue waits for all responders before draining.
	b2, err := mgr.CreateBot(bots.CreateBotInput{Name: "Review Bot", Provider: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	grp, err := mgr.CreateGroup("Ops Room", []string{b1.ID, b2.ID}, "mention")
	if err != nil {
		t.Fatal(err)
	}
	st.viewKind = botViewGroup
	st.activeGrpID = grp.ID
	app.markBots()
	tester.Frame()

	grpKey := app.botRunKey(botViewGroup, grp.ID)
	st.composerDraft.Set("@all status check")
	tester.Frame()
	if err := tester.Click("发送"); err != nil {
		t.Fatalf("send group turn 1: %v", err)
	}
	gTurn1A := waitTurnStart(t, tester, runner.started)
	gTurn1B := waitTurnStart(t, tester, runner.started)

	st.composerDraft.Set("@all follow up check")
	tester.Frame()
	if err := tester.Click("排队"); err != nil {
		t.Fatalf("queue group turn 2: %v", err)
	}
	if len(app.botQueue(grpKey)) != 1 {
		t.Fatalf("expected 1 queued group message, got %d", len(app.botQueue(grpKey)))
	}

	// Finishing only one responder must NOT drain the queued group message yet.
	close(gTurn1A.release)
	<-gTurn1A.done
	tester.Frame()
	if len(app.botQueue(grpKey)) != 1 {
		t.Fatalf("expected group queue to wait until all responders finish, queue=%d", len(app.botQueue(grpKey)))
	}

	// Finishing the second responder drains the queued group message to both bots.
	close(gTurn1B.release)
	gTurn2A := waitTurnStart(t, tester, runner.started)
	gTurn2B := waitTurnStart(t, tester, runner.started)
	if !strings.Contains(gTurn2A.prompt, "follow up check") || !strings.Contains(gTurn2B.prompt, "follow up check") {
		t.Fatalf("expected auto-drained group turn2 prompts, got %q and %q", gTurn2A.prompt, gTurn2B.prompt)
	}
	close(gTurn2A.release)
	close(gTurn2B.release)
	frameUntil(t, tester, "group queue drained", func() bool {
		return !app.isBotGroupActive(mgr.GroupByID(grp.ID)) && len(app.botQueue(grpKey)) == 0
	})
}
