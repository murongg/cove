package coveui

import (
	"fmt"
	"image/color"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"cove/internal/bots"
	"cove/internal/remote"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// sampleRowBackgroundPixel samples an unobstructed padding pixel near the left
// edge of a sidebar row button (away from avatar/text glyphs and rounded corners)
// so hover background transitions are detected cleanly.
func sampleRowBackgroundPixel(tt *ui.Tester, rect ui.Rect) color.RGBA {
	x := int(rect.X + 4)
	y := int(rect.Y + rect.H/2)
	return tt.Image().RGBAAt(x, y)
}

func TestBotsSidebarHoverStableDuringStreaming(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{"light", false},
		{"dark", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, tt := newHeadlessApp(tc.dark, "zh-Hans")
			defer a.Close()

			mgr, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(mgr.WaitBackgroundRuns)
			a.InitBotsManager(mgr)

			botA, err := mgr.CreateBot(bots.CreateBotInput{Name: "WorkerAlpha", Provider: "claude", OwnerName: "Owner"})
			if err != nil {
				t.Fatal(err)
			}
			botB, err := mgr.CreateBot(bots.CreateBotInput{Name: "IdleBeta", Provider: "codex", OwnerName: "Owner"})
			if err != nil {
				t.Fatal(err)
			}
			subChat, err := mgr.CreateChat(botB.ID, "Beta Topic")
			if err != nil {
				t.Fatal(err)
			}

			chatA := botA.Chats[0].ID
			msg, err := mgr.AppendChatMessage(botA.ID, chatA, bots.BotMessage{
				Kind:      "assistant",
				Streaming: true,
				Thinking:  "Analyzing repository...",
			})
			if err != nil {
				t.Fatal(err)
			}

			a.openBotChat(botA.ID, chatA)
			tt.Frame()
			tt.Frame()

			// 1. Hover another bot row (IdleBeta) and settle the 130ms HoverTransition.
			betaRect, ok := tt.Find("IdleBeta")
			if !ok {
				t.Fatalf("expected sidebar bot row for IdleBeta, texts=%q", tt.Texts())
			}
			unhoveredBot := sampleRowBackgroundPixel(tt, betaRect)
			hoverPt := ui.Point{X: betaRect.X + betaRect.W/2, Y: betaRect.Y + betaRect.H/2}
			tt.MoveTo(hoverPt)
			tt.Advance(220 * time.Millisecond)
			hoveredBot := sampleRowBackgroundPixel(tt, betaRect)
			if hoveredBot == unhoveredBot {
				t.Fatalf("expected hover highlight on IdleBeta row to differ from resting color %v", unhoveredBot)
			}
			if tt.Cursor() != style.CursorPointer {
				t.Fatalf("expected pointer cursor on sidebar bot row, got %v", tt.Cursor())
			}

			untrackedBefore := len(tt.Untracked())
			sidebarKeyBefore := a.botsSidebarTreeKey(mgr, a.sig.locale.Peek(), "", 0)

			// Stream rapid thinking/tool/text deltas on WorkerAlpha while pointer stays on IdleBeta.
			for step := 1; step <= 6; step++ {
				s := step
				if err := mgr.UpdateChatMessage(botA.ID, chatA, msg.ID, func(m *bots.BotMessage) {
					m.Thinking += fmt.Sprintf("\nStep %d: inspecting files...", s)
					if s == 2 {
						m.ToolCalls = append(m.ToolCalls, bots.BotToolCall{
							ID:      "tc-sb-1",
							Label:   "Read",
							Command: "internal/ui/bots.go",
						})
					}
					if s >= 3 {
						m.Text += fmt.Sprintf("Streaming reply delta %d. ", s)
					}
				}, false); err != nil {
					t.Fatal(err)
				}
				// Drain postOnUI SetOnChange flush + render frame.
				tt.Frame()
				tt.Frame()

				if gotKey := a.botsSidebarTreeKey(mgr, a.sig.locale.Peek(), "", 0); gotKey != sidebarKeyBefore {
					t.Fatalf("step %d: streaming delta unexpectedly invalidated sidebar tree key", s)
				}
				curRect, ok := tt.Find("IdleBeta")
				if !ok {
					t.Fatalf("step %d: IdleBeta row disappeared", s)
				}
				if got := sampleRowBackgroundPixel(tt, curRect); got != hoveredBot {
					t.Fatalf("step %d: IdleBeta row hover flickered during streaming: got %v, want steady hovered %v (unhovered %v)",
						s, got, hoveredBot, unhoveredBot)
				}
			}

			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "bots-sidebar-hover-streaming-"+tc.name+".png"), tt.Image())
			}

			// 2. Hover a sub-chat row under IdleBeta and verify hover stays rock-solid across streaming deltas.
			subRect, ok := tt.Find(subChat.Title)
			if !ok {
				t.Fatalf("expected sub-chat row for %s", subChat.Title)
			}
			unhoveredSub := sampleRowBackgroundPixel(tt, subRect)
			tt.MoveTo(ui.Point{X: subRect.X + subRect.W/2, Y: subRect.Y + subRect.H/2})
			tt.Advance(220 * time.Millisecond)
			hoveredSub := sampleRowBackgroundPixel(tt, subRect)
			if hoveredSub == unhoveredSub {
				t.Fatalf("expected hover highlight on sub-chat row to differ from resting color %v", unhoveredSub)
			}

			for step := 1; step <= 4; step++ {
				s := step
				if err := mgr.UpdateChatMessage(botA.ID, chatA, msg.ID, func(m *bots.BotMessage) {
					m.Text += fmt.Sprintf("Sub-chat hover check %d. ", s)
				}, false); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				tt.Frame()

				curRect, ok := tt.Find(subChat.Title)
				if !ok {
					t.Fatalf("step %d: sub-chat row disappeared", s)
				}
				if got := sampleRowBackgroundPixel(tt, curRect); got != hoveredSub {
					t.Fatalf("step %d: sub-chat row hover flickered during streaming: got %v, want %v (unhovered %v)",
						s, got, hoveredSub, unhoveredSub)
				}
			}

			if got := len(tt.Untracked()); got != untrackedBefore {
				t.Fatalf("streaming deltas produced untracked signal reads: %v", tt.Untracked()[untrackedBefore:])
			}
		})
	}
}

func TestBotsComposerStopClickableAcrossStreamingDeltas(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{"light", false},
		{"dark", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, tt, mgr, b1, runner := setupBotQueueTestApp(t, tc.dark, "zh-Hans")
			st := app.ensureBotsState()

			stopLabel := app.t("chat.stop")
			sendLabel := app.t("chat.send")

			// Part 1: Direct Bot Chat — mouse-down on Stop -> streaming deltas -> mouse-up must cancel!
			chatID := b1.Chats[0].ID
			chatRunKey := app.botRunKey(botViewChat, b1.ID+":"+chatID)
			st.composerDraft.Set("long direct task")
			tt.Frame()
			if err := tt.Click(sendLabel); err != nil {
				t.Fatalf("send direct prompt: %v", err)
			}
			turn := waitTurnStart(t, tt, runner.started)
			tt.Frame()
			tt.Frame()

			stopRect, ok := tt.Find(stopLabel)
			if !ok {
				t.Fatalf("expected direct chat Stop button %q mounted while running, texts=%q", stopLabel, tt.Texts())
			}
			stopPt := ui.Point{X: stopRect.X + stopRect.W/2, Y: stopRect.Y + stopRect.H/2}
			tt.MoveTo(stopPt)
			tt.Advance(220 * time.Millisecond)

			// Locate the live streaming assistant message in b1's chat.
			curBot := mgr.BotByID(b1.ID)
			var streamMsgID string
			for i := len(curBot.Chats[0].Messages) - 1; i >= 0; i-- {
				if curBot.Chats[0].Messages[i].Kind == "assistant" {
					streamMsgID = curBot.Chats[0].Messages[i].ID
					break
				}
			}
			if streamMsgID == "" {
				t.Fatal("expected streaming assistant message in direct chat")
			}

			// Press mouse-down on Stop, emit streaming deltas mid-click, then release mouse-up.
			tt.Press(stopPt, 0)
			tt.Frame()
			for step := 1; step <= 4; step++ {
				s := step
				if err := mgr.UpdateChatMessage(b1.ID, chatID, streamMsgID, func(m *bots.BotMessage) {
					m.Thinking += fmt.Sprintf("\nMid-click delta %d", s)
					m.Text += fmt.Sprintf("chunk-%d ", s)
				}, false); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				tt.Frame()
			}
			tt.Release(stopPt)
			tt.Frame()

			select {
			case <-turn.cancelled:
			case <-time.After(2 * time.Second):
				t.Fatal("direct chat Stop click was dropped when streaming deltas arrived between mouse-down and mouse-up")
			}
			<-turn.done
			frameUntil(t, tt, "direct chat run stopped", func() bool {
				return !app.isBotRunActive(chatRunKey)
			})
			if _, ok := tt.Find(sendLabel); !ok {
				t.Fatalf("expected Send button restored after stopping direct chat, texts=%q", tt.Texts())
			}

			// Part 1b: Direct Bot Chat with non-empty draft (compact Stop icon) — press -> deltas -> release must cancel!
			st.composerDraft.Set("second direct task")
			tt.Frame()
			if err := tt.Click(sendLabel); err != nil {
				t.Fatalf("send second direct prompt: %v", err)
			}
			turnDraft := waitTurnStart(t, tt, runner.started)
			st.composerDraft.Set("follow-up draft while running")
			tt.Frame()
			tt.Frame()

			compactStopRect, ok := tt.Find(stopLabel)
			if !ok {
				t.Fatalf("expected compact Stop icon %q while running with draft, texts=%q", stopLabel, tt.Texts())
			}
			compactStopPt := ui.Point{X: compactStopRect.X + compactStopRect.W/2, Y: compactStopRect.Y + compactStopRect.H/2}
			curBot = mgr.BotByID(b1.ID)
			streamMsgID = curBot.Chats[0].Messages[len(curBot.Chats[0].Messages)-1].ID

			tt.Press(compactStopPt, 0)
			tt.Frame()
			for step := 1; step <= 3; step++ {
				s := step
				if err := mgr.UpdateChatMessage(b1.ID, chatID, streamMsgID, func(m *bots.BotMessage) {
					m.Text += fmt.Sprintf("compact-delta-%d ", s)
				}, false); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				tt.Frame()
			}
			tt.Release(compactStopPt)
			tt.Frame()
			select {
			case <-turnDraft.cancelled:
			case <-time.After(2 * time.Second):
				t.Fatal("compact Stop icon click dropped during streaming deltas")
			}
			<-turnDraft.done
			frameUntil(t, tt, "direct chat run with draft stopped", func() bool {
				return !app.isBotRunActive(chatRunKey)
			})
			st.composerDraft.Set("")
			tt.Frame()

			// Part 2: Bot Group Chat — mouse-down on Stop -> streaming deltas -> mouse-up must cancel!
			b2, err := mgr.CreateBot(bots.CreateBotInput{Name: "GroupPeer", Provider: "codex"})
			if err != nil {
				t.Fatal(err)
			}
			if b2.AutoMemory {
				_ = mgr.ToggleUpkeep(b2.ID, "auto_memory")
			}
			grp, err := mgr.CreateGroup("Stream Room", []string{b1.ID, b2.ID}, "mention")
			if err != nil {
				t.Fatal(err)
			}
			app.openBotGroup(grp.ID)
			tt.Frame()
			tt.Frame()

			st.composerDraft.Set("@all long group task")
			tt.Frame()
			if err := tt.Click(sendLabel); err != nil {
				t.Fatalf("send group prompt: %v", err)
			}
			gTurnA := waitTurnStart(t, tt, runner.started)
			gTurnB := waitTurnStart(t, tt, runner.started)
			tt.Frame()
			tt.Frame()

			grpStopRect, ok := tt.Find(stopLabel)
			if !ok {
				t.Fatalf("expected group chat Stop button mounted while running, texts=%q", tt.Texts())
			}
			grpStopPt := ui.Point{X: grpStopRect.X + grpStopRect.W/2, Y: grpStopRect.Y + grpStopRect.H/2}
			tt.MoveTo(grpStopPt)
			tt.Advance(220 * time.Millisecond)

			curGrp := mgr.GroupByID(grp.ID)
			var grpMsgID string
			for i := len(curGrp.Messages) - 1; i >= 0; i-- {
				if curGrp.Messages[i].Kind == "assistant" {
					grpMsgID = curGrp.Messages[i].ID
					break
				}
			}
			if grpMsgID == "" {
				t.Fatal("expected streaming assistant message in group chat")
			}

			tt.Press(grpStopPt, 0)
			tt.Frame()
			for step := 1; step <= 4; step++ {
				s := step
				if err := mgr.UpdateGroupMessage(grp.ID, grpMsgID, func(m *bots.BotMessage) {
					m.Text += fmt.Sprintf("grp-delta-%d ", s)
				}, false); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				tt.Frame()
			}
			tt.Release(grpStopPt)
			tt.Frame()

			for name, gt := range map[string]*controllableTurn{"A": gTurnA, "B": gTurnB} {
				select {
				case <-gt.cancelled:
				case <-time.After(2 * time.Second):
					t.Fatalf("group chat Stop click dropped for responder %s during streaming deltas", name)
				}
				<-gt.done
			}
			frameUntil(t, tt, "group chat runs stopped", func() bool {
				return !app.isBotGroupActive(mgr.GroupByID(grp.ID))
			})
			if _, ok := tt.Find(sendLabel); !ok {
				t.Fatalf("expected group Send button restored after stop, texts=%q", tt.Texts())
			}

			// Part 3: Bot Worker Stage — mouse-down on Stop -> streaming deltas -> mouse-up must cancel!
			wk, err := mgr.RegisterWorker(b1.ID, bots.BotWorker{
				ChatID:       b1.Chats[0].ID,
				RepoName:     "demo",
				Branch:       "bot/stop-stability",
				WorktreePath: t.TempDir(),
				Title:        "Worker Stop Test",
				Status:       "waiting",
			})
			if err != nil {
				t.Fatal(err)
			}
			app.openBotWorker(b1.ID, wk.ID)
			tt.Frame()
			tt.Frame()

			wkRunKey := app.botRunKey(botViewWorker, wk.ID)
			st.composerDraft.Set("worker long step")
			tt.Frame()
			if err := tt.Click(sendLabel); err != nil {
				t.Fatalf("send worker prompt: %v", err)
			}
			wkTurn := waitTurnStart(t, tt, runner.started)
			tt.Frame()
			tt.Frame()

			wkStopRect, ok := tt.Find(stopLabel)
			if !ok {
				t.Fatalf("expected worker Stop button mounted while running, texts=%q", tt.Texts())
			}
			wkStopPt := ui.Point{X: wkStopRect.X + wkStopRect.W/2, Y: wkStopRect.Y + wkStopRect.H/2}
			curBot = mgr.BotByID(b1.ID)
			var wkMsgID string
			for _, w := range curBot.Workers {
				if w.ID == wk.ID && len(w.Messages) > 0 {
					wkMsgID = w.Messages[len(w.Messages)-1].ID
				}
			}
			if wkMsgID == "" {
				t.Fatal("expected streaming assistant message in worker stage")
			}

			tt.Press(wkStopPt, 0)
			tt.Frame()
			for step := 1; step <= 4; step++ {
				s := step
				if err := mgr.UpdateWorkerMessage(b1.ID, wk.ID, wkMsgID, func(m *bots.BotMessage) {
					m.Text += fmt.Sprintf("wk-delta-%d ", s)
				}, false); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				tt.Frame()
			}
			tt.Release(wkStopPt)
			tt.Frame()

			select {
			case <-wkTurn.cancelled:
			case <-time.After(2 * time.Second):
				t.Fatal("worker Stop click dropped during streaming deltas")
			}
			<-wkTurn.done
			frameUntil(t, tt, "worker run stopped", func() bool {
				return !app.isBotRunActive(wkRunKey)
			})
			if _, ok := tt.Find(sendLabel); !ok {
				t.Fatalf("expected worker Send button restored after stop, texts=%q", tt.Texts())
			}
		})
	}
}

func TestBotsSidebarAndCTAReactToGenuineChanges(t *testing.T) {
	app, tt, mgr, b1, runner := setupBotQueueTestApp(t, false, "en")
	st := app.ensureBotsState()

	b2, err := mgr.CreateBot(bots.CreateBotInput{Name: "SecondBot", Provider: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if b2.AutoMemory {
		_ = mgr.ToggleUpkeep(b2.ID, "auto_memory")
	}
	tt.Frame()
	tt.Frame()

	// 1. Creating, renaming, and deleting a chat must immediately update the sidebar.
	ch, err := mgr.CreateChat(b2.ID, "Original Topic")
	if err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Original Topic") {
		t.Fatalf("expected newly created chat in sidebar, texts=%q", tt.Texts())
	}

	if err := mgr.RenameChat(b2.ID, ch.ID, "Renamed Topic"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Renamed Topic") || tt.HasText("Original Topic") {
		t.Fatalf("expected renamed chat in sidebar, texts=%q", tt.Texts())
	}

	// 2. Unread badge and needs-you count immediately invalidate the sidebar snapshot key.
	beforeKey := app.botsSidebarTreeKey(mgr, app.sig.locale.Peek(), "", 0)
	if st.unreadChats == nil {
		st.unreadChats = map[string]int{}
	}
	st.unreadChats[b2.ID+":"+ch.ID] = 1
	unreadKey := app.botsSidebarTreeKey(mgr, app.sig.locale.Peek(), "", 0)
	if unreadKey == beforeKey {
		t.Fatal("expected unread count change to invalidate sidebar tree snapshot key")
	}
	app.markBots()
	tt.Frame()

	if _, err := mgr.CreateItem(b2.ID, bots.BotItem{
		Kind:   bots.ItemKindDecision,
		Title:  "Approve deployment?",
		ChatID: ch.ID,
	}); err != nil {
		t.Fatal(err)
	}
	needsKey := app.botsSidebarTreeKey(mgr, app.sig.locale.Peek(), "", 0)
	if needsKey == unreadKey {
		t.Fatal("expected needs-you item creation to invalidate sidebar tree snapshot key")
	}
	tt.Frame()
	tt.Frame()

	// Deleting the chat removes it immediately.
	if err := mgr.DeleteChat(b2.ID, ch.ID); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if tt.HasText("Renamed Topic") {
		t.Fatalf("expected deleted chat removed from sidebar, texts=%q", tt.Texts())
	}

	// 3. Running filter tab reflects bot running state transitions immediately.
	st.filterSeg.Set(2) // Running filter
	tt.Frame()
	if _, ok := tt.Find(b1.Name); ok && tt.HasText(b2.Name) {
		t.Fatal("expected idle bots hidden under Running filter")
	}
	if tt.HasText(b2.Name) {
		t.Fatal("expected idle SecondBot hidden under Running filter")
	}

	// Start a run on b1: CTA switches Send -> Stop AND b1 appears under Running filter.
	chatRunKey := app.botRunKey(botViewChat, b1.ID+":"+b1.Chats[0].ID)
	st.composerDraft.Set("start run")
	tt.Frame()
	if err := tt.Click(app.t("chat.send")); err != nil {
		t.Fatalf("click Send: %v", err)
	}
	turn := waitTurnStart(t, tt, runner.started)
	tt.Frame()
	tt.Frame()

	if _, ok := tt.Find(app.t("chat.stop")); !ok {
		t.Fatal("expected CTA to switch to Stop while running")
	}

	// Typing a draft while running switches CTA to Steer / Queue / Stop-icon.
	st.composerDraft.Set("queued follow-up")
	tt.Frame()
	if _, ok := tt.Find(app.t("chat.queue")); !ok {
		t.Fatal("expected Queue CTA when running with draft")
	}
	if _, ok := tt.Find(app.t("chat.steer")); !ok {
		t.Fatal("expected Steer CTA when running with draft")
	}
	if _, ok := tt.Find(app.t("chat.stop")); !ok {
		t.Fatal("expected compact Stop icon when running with draft")
	}

	// Queueing shows the queue strip immediately, and completing restores Send.
	if err := tt.Click(app.t("chat.queue")); err != nil {
		t.Fatalf("click Queue: %v", err)
	}
	tt.Frame()
	if !tt.HasText("queued follow-up") {
		t.Fatalf("expected queued message strip visible, texts=%q", tt.Texts())
	}
	app.clearBotQueue(chatRunKey)
	close(turn.release)
	<-turn.done
	frameUntil(t, tt, "run finished", func() bool {
		return !app.isBotRunActive(chatRunKey)
	})
	tt.Frame()
	if _, ok := tt.Find(app.t("chat.send")); !ok {
		t.Fatal("expected Send CTA restored when run completes")
	}
}

func TestRemoteBotsSidebarHoverStableDuringStreaming(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{"light", false},
		{"dark", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, tt := newHeadlessApp(tc.dark, "en")
			defer app.Close()

			r := attachSyntheticRemoteBots(app, remote.BotsSnapshot{
				Bots: []*bots.Bot{
					{
						ID:       "rbot-a",
						Name:     "Remote Alpha",
						Avatar:   "penguin",
						Provider: "claude",
						Chats: []bots.BotChat{{
							ID:    "rchat-a",
							Title: "General",
							Messages: []bots.BotMessage{{
								ID:        "rmsg-a",
								Kind:      "assistant",
								Streaming: true,
								Thinking:  "Remote step 0",
							}},
						}},
					},
					{
						ID:       "rbot-b",
						Name:     "Remote Beta",
						Avatar:   "whale",
						Provider: "codex",
						Chats: []bots.BotChat{{
							ID:    "rchat-b",
							Title: "General",
						}},
					},
				},
				ActiveRuns: []string{"chat:rbot-a:rchat-a"},
			})
			tt.Frame()
			tt.Frame()

			betaRect, ok := tt.Find("Remote Beta")
			if !ok {
				t.Fatalf("expected remote sidebar row Remote Beta, texts=%q", tt.Texts())
			}
			unhovered := sampleRowBackgroundPixel(tt, betaRect)
			tt.MoveTo(ui.Point{X: betaRect.X + betaRect.W/2, Y: betaRect.Y + betaRect.H/2})
			tt.Advance(220 * time.Millisecond)
			hovered := sampleRowBackgroundPixel(tt, betaRect)
			if hovered == unhovered {
				t.Fatalf("expected remote bot row hover highlight to differ from resting color %v", unhovered)
			}

			for step := 1; step <= 4; step++ {
				r.bots.snap.Bots[0].Chats[0].Messages[0].Text += fmt.Sprintf("remote delta %d ", step)
				bumpSig(r.bots.rev)
				tt.Frame()

				curRect, ok := tt.Find("Remote Beta")
				if !ok {
					t.Fatalf("step %d: remote bot row disappeared", step)
				}
				if got := sampleRowBackgroundPixel(tt, curRect); got != hovered {
					t.Fatalf("step %d: remote sidebar row hover flickered: got %v, want %v (unhovered %v)",
						step, got, hovered, unhovered)
				}
			}

			// Remote Stop button must stay mounted across streaming deltas so mouse-down -> delta -> mouse-up cancels.
			var cancelCalls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.Method == http.MethodPost && req.URL.Path == "/api/v1/bots/rbot-a/chats/rchat-a/cancel" {
					cancelCalls.Add(1)
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"ok":true}`))
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{}`))
			}))
			defer srv.Close()
			r.host.URL = srv.URL

			stopRect, ok := tt.Find(app.t("chat.stop"))
			if !ok {
				t.Fatalf("expected remote Stop button visible while run active, texts=%q", tt.Texts())
			}
			stopPt := ui.Point{X: stopRect.X + stopRect.W/2, Y: stopRect.Y + stopRect.H/2}
			tt.Press(stopPt, 0)
			tt.Frame()
			for step := 1; step <= 3; step++ {
				r.bots.snap.Bots[0].Chats[0].Messages[0].Text += fmt.Sprintf("remote-stop-delta-%d ", step)
				bumpSig(r.bots.rev)
				tt.Frame()
			}
			tt.Release(stopPt)
			tt.Frame()

			frameUntil(t, tt, "remote cancel request sent", func() bool {
				return cancelCalls.Load() >= 1
			})
		})
	}
}
