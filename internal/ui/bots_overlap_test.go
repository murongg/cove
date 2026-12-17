package coveui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"cove/internal/agent"
	"cove/internal/bots"
)

func TestBotTranscriptRowsNeverOverlapWithWideContentAndWorklog(t *testing.T) {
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
			a.InitBotsManager(mgr)
			bot, err := mgr.CreateBot(bots.CreateBotInput{Name: "No1", Provider: "claude", OwnerName: "Owner"})
			if err != nil {
				t.Fatal(err)
			}
			chatID := bot.Chats[0].ID

			// Unbroken command/token wider than the narrow center pane (~484px when inspector is open).
			unbroken := strings.Repeat("x", 180)
			for i := 0; i < 3; i++ {
				_, _ = mgr.AppendChatMessage(bot.ID, chatID, bots.BotMessage{
					Kind:   "user",
					Sender: "Owner",
					Text:   fmt.Sprintf("UserPrompt-%d", i),
				})
				_, _ = mgr.AppendChatMessage(bot.ID, chatID, bots.BotMessage{
					Kind: "assistant",
					Text: fmt.Sprintf("ReplyHead-%d\n\n%s\n\n```sh\n%s\n```\n\n%s\n\nReplyTail-%d",
						i, unbroken, unbroken,
						strings.Repeat("paragraph text wrapping across narrow pane ", 12), i),
					ToolCalls: []bots.BotToolCall{
						{ID: fmt.Sprintf("tc-%d", i), Label: "Bash", Command: "cmd=" + unbroken, Done: true},
					},
					Thinking:   strings.Repeat("thinking line wrapping cleanly ", 24),
					DurationMS: 3000,
				})
			}

			// Add a live streaming message, expand its worklog, and append a following user message.
			streamMsg, _ := mgr.AppendChatMessage(bot.ID, chatID, bots.BotMessage{
				Kind:      "assistant",
				Streaming: true,
				Thinking:  strings.Repeat("live thinking wrapping cleanly ", 20),
				ToolCalls: []bots.BotToolCall{
					{ID: "tc-live-1", Label: "Bash", Command: "run=" + unbroken, Done: false},
				},
				Text: fmt.Sprintf("LiveHead\n\n%s\n\n%s\n\nLiveTail",
					unbroken, strings.Repeat("live body prose wrapping across lines ", 14)),
			})
			_, _ = mgr.AppendChatMessage(bot.ID, chatID, bots.BotMessage{
				Kind:   "user",
				Sender: "Owner",
				Text:   "TrailingUserAfterLive",
			})

			st := a.ensureBotsState()
			st.inspectorOpen = true
			st.expandedWorklog = map[string]bool{streamMsg.ID: true}
			a.openBotChat(bot.ID, chatID)
			tt.Frame()
			tt.Frame()

			// Verify LiveTail (at the bottom of the live assistant message) sits strictly above TrailingUserAfterLive!
			tailRect, okTail := tt.Find("LiveTail")
			nextRect, okNext := tt.Find("TrailingUserAfterLive")
			if !okTail || !okNext {
				t.Fatalf("expected both LiveTail (%v) and TrailingUserAfterLive (%v) visible", okTail, okNext)
			}
			if tailRect.Y+tailRect.H > nextRect.Y {
				t.Fatalf("message overlap detected: LiveTail bottom=%.1f > TrailingUserAfterLive top=%.1f",
					tailRect.Y+tailRect.H, nextRect.Y)
			}

			// Also verify streaming updates + sending a new message mid-turn preserve non-overlapping layout.
			turnEmit := make(chan func(agent.Event), 1)
			a.Runner = &stubBotRunner{
				onStart: func(ctx context.Context, req agent.RunRequest, emit func(agent.Event)) (*agent.RunHandle, error) {
					done := make(chan struct{})
					turnEmit <- emit
					go func() {
						<-ctx.Done()
						close(done)
					}()
					return agent.NewRunHandle(func() {}, done), nil
				},
			}
			st.composerDraft.Set("MidTurnFollowUpPrompt")
			a.sendBotChatPrompt(bot.ID, chatID)
			tt.Frame()
			emit := <-turnEmit
			emit(agent.Event{Kind: agent.EventThinking, Text: strings.Repeat("new thought ", 15)})
			emit(agent.Event{Kind: agent.EventToolStart, ToolID: "t-mid", ToolLabel: "Bash", ToolTarget: unbroken})
			tt.Advance(50 * time.Millisecond)
			tt.Frame()

			prevUser, okPrev := tt.Find("TrailingUserAfterLive")
			midUser, okMid := tt.Find("MidTurnFollowUpPrompt")
			if !okPrev || !okMid {
				t.Fatalf("expected TrailingUserAfterLive (%v) and MidTurnFollowUpPrompt (%v) visible", okPrev, okMid)
			}
			if prevUser.Y+prevUser.H > midUser.Y {
				t.Fatalf("user message overlap: prev bottom=%.1f > next top=%.1f", prevUser.Y+prevUser.H, midUser.Y)
			}
		})
	}
}

type stubBotRunner struct {
	onStart func(ctx context.Context, req agent.RunRequest, emit func(agent.Event)) (*agent.RunHandle, error)
}

func (r *stubBotRunner) Start(ctx context.Context, req agent.RunRequest, emit func(agent.Event)) (*agent.RunHandle, error) {
	return r.onStart(ctx, req, emit)
}
