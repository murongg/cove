package coveui

import (
	"fmt"
	"image"
	"strings"
	"testing"

	"cove/internal/bots"

	"github.com/egoist/mygo/ui"
)

func regionBytes(img *image.RGBA, box ui.Rect) []byte {
	b := img.Bounds()
	x0 := max(b.Min.X, int(box.X)+4)
	y0 := max(b.Min.Y, int(box.Y)+4)
	x1 := min(b.Max.X, int(box.X+box.W)-4)
	y1 := min(b.Max.Y, int(box.Y+box.H)-4)
	if x1 <= x0 || y1 <= y0 {
		return nil
	}
	out := make([]byte, 0, (y1-y0)*(x1-x0)*4)
	for y := y0; y < y1; y++ {
		off := img.PixOffset(x0, y)
		out = append(out, img.Pix[off:off+(x1-x0)*4]...)
	}
	return out
}

func TestBotChatScrollUpNotSnappedBackDuringThinking(t *testing.T) {
	for _, dark := range []bool{false, true} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			a, tt := newHeadlessApp(dark, "zh-Hans")
			defer a.Close()

			mgr, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
			if err != nil {
				t.Fatal(err)
			}
			a.InitBotsManager(mgr)
			bot, err := mgr.CreateBot(bots.CreateBotInput{Name: "ScrollBot", Provider: "claude", OwnerName: "Owner"})
			if err != nil {
				t.Fatal(err)
			}
			chatID := bot.Chats[0].ID

			for i := 0; i < 6; i++ {
				_, _ = mgr.AppendChatMessage(bot.ID, chatID, bots.BotMessage{
					Kind:   "user",
					Sender: "Owner",
					Text:   fmt.Sprintf("History prompt %d", i),
				})
				_, _ = mgr.AppendChatMessage(bot.ID, chatID, bots.BotMessage{
					Kind: "assistant",
					Text: fmt.Sprintf("History reply %d\n\n%s", i, strings.Repeat("Detailed history paragraph line.\n\n", 10)),
				})
			}
			// Tall message right before the streaming "thinking" turn so the bottom view anchors deep inside it (v.off >> EstimatedRowHeight).
			_, _ = mgr.AppendChatMessage(bot.ID, chatID, bots.BotMessage{
				Kind: "assistant",
				Text: strings.Repeat("Tall preceding assistant paragraph line for anchor offset testing.\n\n", 20),
			})
			thinkMsg, err := mgr.AppendChatMessage(bot.ID, chatID, bots.BotMessage{
				Kind:      "assistant",
				Streaming: true,
				Thinking:  "Thinking initial step...",
			})
			if err != nil {
				t.Fatal(err)
			}

			a.openBotChat(bot.ID, chatID)
			tt.Frame()
			tt.Frame()

			scrollKey := "chat:" + bot.ID + ":" + chatID
			scrollSt := a.botScrollState(scrollKey)
			if scrollSt.MaxY() <= 200 || scrollSt.MaxY()-scrollSt.Y() > 4 {
				t.Fatalf("expected to start at bottom: Y=%.1f MaxY=%.1f", scrollSt.Y(), scrollSt.MaxY())
			}

			// Simulate streaming thinking update immediately followed by a small upward wheel scroll
			// (matching macOS trackpad scrolling while thinking events arrive).
			mid := ui.Point{X: 520, Y: 360}
			startY := scrollSt.Y()
			for step := 1; step <= 6; step++ {
				s := step
				_ = mgr.UpdateChatMessage(bot.ID, chatID, thinkMsg.ID, func(m *bots.BotMessage) {
					m.Thinking += fmt.Sprintf("\nThinking step %d...", s)
				}, false)
				a.markBots()
				// Scroll up while botsRev has just invalidated the transcript!
				tt.Wheel(mid, 0, -25, true, 0)
				tt.Frame()
			}

			if scrollSt.MaxY()-scrollSt.Y() < 100 || scrollSt.Y() >= startY-80 {
				t.Fatalf("scroll up during thinking was snapped back toward bottom: startY=%.1f now Y=%.1f MaxY=%.1f",
					startY, scrollSt.Y(), scrollSt.MaxY())
			}

			// Subsequent thinking updates must keep the user's scrolled-up reading position.
			scrolledY := scrollSt.Y()
			for step := 7; step <= 10; step++ {
				s := step
				_ = mgr.UpdateChatMessage(bot.ID, chatID, thinkMsg.ID, func(m *bots.BotMessage) {
					m.Thinking += fmt.Sprintf("\nThinking step %d...", s)
				}, false)
				a.markBots()
				tt.Frame()
			}
			if scrollSt.Y() > scrolledY+10 {
				t.Fatalf("subsequent thinking ticks pulled viewport toward bottom: scrolledY=%.1f now Y=%.1f MaxY=%.1f",
					scrolledY, scrollSt.Y(), scrollSt.MaxY())
			}
		})
	}
}

func TestBotInspectorAndSoulEditorPreserveScrollAcrossBotsRev(t *testing.T) {
	for _, dark := range []bool{false, true} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			a, tt := newHeadlessApp(dark, "zh-Hans")
			defer a.Close()

			mgr, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
			if err != nil {
				t.Fatal(err)
			}
			a.InitBotsManager(mgr)
			bot, err := mgr.CreateBot(bots.CreateBotInput{Name: "InspBot", Provider: "claude", OwnerName: "Owner"})
			if err != nil {
				t.Fatal(err)
			}
			var soulBuilder strings.Builder
			for i := 1; i <= 80; i++ {
				fmt.Fprintf(&soulBuilder, "SOUL_LINE_%02d: Persistent personality guideline number %d.\n", i, i)
			}
			if err := mgr.UpdateSoul(bot.ID, soulBuilder.String()); err != nil {
				t.Fatal(err)
			}
			// Populate enough abilities so the outer inspector ScrollView overflows.
			for i := 0; i < 12; i++ {
				_ = mgr.AddAbility(bot.ID, fmt.Sprintf("ability-%02d", i), "")
			}

			st := a.ensureBotsState()
			st.inspectorOpen = true
			st.inspectorTab.Set(botInspMemory)
			st.memoryFileTab.Set(botMemSoul)
			a.openBotChat(bot.ID, bot.Chats[0].ID)
			tt.Frame()
			tt.Frame()

			// 1. Scroll the outer inspector ScrollView down and verify botsRev does not reset it to top.
			inspScroll := a.botScrollState("insp:" + bot.ID)
			inspPt := ui.Point{X: 1120, Y: 620}
			tt.Wheel(inspPt, 0, 180, true, 0)
			tt.Frame()
			if inspScroll.Y() < 80 {
				t.Fatalf("expected outer inspector to scroll down, got Y=%.1f MaxY=%.1f", inspScroll.Y(), inspScroll.MaxY())
			}
			scrolledInspY := inspScroll.Y()

			// Trigger botsRev (simulating streaming chat chunks or resident sync).
			a.markBots()
			tt.Frame()
			if inspScroll.Y() < scrolledInspY-2 {
				t.Fatalf("botsRev reset outer inspector scroll from %.1f to %.1f", scrolledInspY, inspScroll.Y())
			}

			// 2. Scroll back to top of outer inspector, scroll INSIDE the SOUL.md TextArea box,
			//    and verify botsRev keeps both TextArea focus and its scrolled viewport pixels.
			inspScroll.ScrollTo(0, 0)
			tt.Frame()
			soulBox, ok := tt.Find("# SOUL.md")
			if !ok {
				t.Fatal("SOUL.md TextArea not found")
			}
			soulAreaPt := ui.Point{X: soulBox.X + soulBox.W/2, Y: soulBox.Y + soulBox.H/2}
			tt.ClickAt(soulAreaPt)
			tt.Frame()
			beforeActive, _ := tt.TextInputActive()
			if !beforeActive {
				t.Fatal("expected SOUL.md TextArea to hold text focus before scroll")
			}
			topPixels := regionBytes(tt.Image(), soulBox)

			for i := 0; i < 10; i++ {
				tt.Wheel(soulAreaPt, 0, 120, true, 0)
				tt.Frame()
			}
			scrolledPixels := regionBytes(tt.Image(), soulBox)
			if string(topPixels) == string(scrolledPixels) {
				t.Fatal("expected wheel scroll inside SOUL.md TextArea to move its viewport")
			}

			// Trigger multiple botsRev ticks (chat streaming + resident refresh).
			_, _ = mgr.AppendChatMessage(bot.ID, bot.Chats[0].ID, bots.BotMessage{
				Kind:      "assistant",
				Streaming: true,
				Thinking:  "Streaming while user reads SOUL.md",
			})
			a.markBots()
			tt.Frame()
			a.markBots()
			tt.Frame()

			afterActive, _ := tt.TextInputActive()
			if !afterActive {
				t.Fatal("botsRev remounted SOUL.md TextArea (dropped focus and reset internal scroll to top)")
			}
			afterPixels := regionBytes(tt.Image(), soulBox)
			if string(afterPixels) == string(topPixels) {
				t.Fatal("botsRev snapped SOUL.md TextArea scroll back to top")
			}

			// 3. Switching inspector tabs should reset the outer inspector scroll back to top.
			tt.Wheel(inspPt, 0, 180, true, 0)
			tt.Frame()
			if inspScroll.Y() < 80 {
				t.Fatalf("expected outer inspector to scroll down before tab switch, got Y=%.1f", inspScroll.Y())
			}
			st.inspectorTab.Set(botInspHome)
			tt.Frame()
			if inspScroll.Y() != 0 {
				t.Fatalf("expected switching inspector tab to reset outer scroll to 0, got Y=%.1f", inspScroll.Y())
			}
		})
	}
}

func TestMainChatScrollUpNotSnappedBackDuringStreaming(t *testing.T) {
	a, tt := newHeadlessApp(false, "en")
	defer a.Close()

	th := a.activeThread()
	if th == nil {
		t.Fatal("expected active thread")
	}
	th.Messages = nil
	for i := 0; i < 6; i++ {
		th.Messages = append(th.Messages,
			&Message{ID: fmt.Sprintf("u-%d", i), IsUser: true, Text: fmt.Sprintf("Prompt %d", i)},
			&Message{ID: fmt.Sprintf("a-%d", i), Text: fmt.Sprintf("Reply %d\n\n%s", i, strings.Repeat("History line for chat scroll testing.\n\n", 10))},
		)
	}
	streamMsg := &Message{
		ID:           "a-stream",
		ThinkingLive: true,
		Reasoning:    &ReasoningBlock{ID: "r-1", Open: true, Steps: []string{"Initial thinking..."}},
	}
	th.Messages = append(th.Messages,
		&Message{ID: "a-tall", Text: strings.Repeat("Tall preceding chat paragraph for anchor offset testing.\n\n", 20)},
		streamMsg,
	)
	th.Status = StatusRunning
	a.markChat()
	tt.Frame()
	tt.Frame()

	scrollSt := a.activeTab().chatScroll()
	if scrollSt.MaxY() <= 200 || scrollSt.MaxY()-scrollSt.Y() > 4 {
		t.Fatalf("expected main chat to start at bottom: Y=%.1f MaxY=%.1f", scrollSt.Y(), scrollSt.MaxY())
	}

	mid := ui.Point{X: 600, Y: 360}
	for step := 1; step <= 6; step++ {
		streamMsg.Reasoning.Steps = append(streamMsg.Reasoning.Steps, fmt.Sprintf("Thinking step %d...", step))
		a.syncThreadTurn(th)
		a.markChat()
		tt.Wheel(mid, 0, -25, true, 0)
		tt.Frame()
	}

	distFromBottom := scrollSt.MaxY() - scrollSt.Y()
	if distFromBottom < 100 {
		t.Fatalf("main chat scroll up during streaming was snapped back toward bottom: Y=%.1f MaxY=%.1f dist=%.1f",
			scrollSt.Y(), scrollSt.MaxY(), distFromBottom)
	}

	// Subsequent streaming ticks must keep the user's scrolled-up reading position
	// (distance from bottom must not shrink back toward 0, and visible history must not jump).
	tt.Frame()
	historyArea := ui.Rect{X: 300, Y: 120, W: 640, H: 260}
	beforeHistory := regionBytes(tt.Image(), historyArea)
	distBefore := scrollSt.MaxY() - scrollSt.Y()
	for step := 7; step <= 10; step++ {
		streamMsg.Reasoning.Steps = append(streamMsg.Reasoning.Steps, fmt.Sprintf("Thinking step %d...", step))
		a.syncThreadTurn(th)
		a.markChat()
		tt.Frame()
	}
	if distAfter := scrollSt.MaxY() - scrollSt.Y(); distAfter < distBefore-2 {
		t.Fatalf("subsequent streaming ticks pulled main chat toward bottom: distBefore=%.1f distAfter=%.1f Y=%.1f MaxY=%.1f",
			distBefore, distAfter, scrollSt.Y(), scrollSt.MaxY())
	}
	if afterHistory := regionBytes(tt.Image(), historyArea); string(afterHistory) != string(beforeHistory) {
		t.Fatal("subsequent streaming ticks shifted visible history pixels in main chat")
	}
}
