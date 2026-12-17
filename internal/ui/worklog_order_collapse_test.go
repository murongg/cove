package coveui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"cove/internal/agent"
	"cove/internal/bots"
	"cove/internal/remote"
)

func TestBotWorklogInterleavedOrderAndBottomCollapse(t *testing.T) {
	cases := []struct {
		name   string
		dark   bool
		locale string
	}{
		{"light-en", false, "en"},
		{"dark-en", true, "en"},
		{"light-zh", false, "zh-Hans"},
		{"dark-zh", true, "zh-Hans"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, tt := newHeadlessApp(tc.dark, tc.locale)
			defer a.Close()

			mgr, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
			if err != nil {
				t.Fatal(err)
			}
			a.InitBotsManager(mgr)
			bot, err := mgr.CreateBot(bots.CreateBotInput{Name: "OrderBot", Provider: "claude", OwnerName: "Owner"})
			if err != nil {
				t.Fatal(err)
			}
			chatID := bot.Chats[0].ID

			a.Runner = &stubBotRunner{
				onStart: func(_ context.Context, _ agent.RunRequest, emit func(agent.Event)) (*agent.RunHandle, error) {
					done := make(chan struct{})
					go func() {
						defer close(done)
						emit(agent.Event{Kind: agent.EventThinking, Text: "Step 1 thought: "})
						emit(agent.Event{Kind: agent.EventThinking, Text: "inspecting repository config."})
						emit(agent.Event{Kind: agent.EventToolStart, ToolID: "tc-1", ToolLabel: "Read", ToolCommand: "internal/bots/types.go"})
						emit(agent.Event{Kind: agent.EventToolEnd, ToolID: "tc-1"})
						emit(agent.Event{Kind: agent.EventThinking, Text: "Step 2 thought: checking renderer order."})
						emit(agent.Event{Kind: agent.EventToolStart, ToolID: "tc-2", ToolLabel: "Bash", ToolCommand: "go test ./internal/bots"})
						emit(agent.Event{Kind: agent.EventToolEnd, ToolID: "tc-2"})
						emit(agent.Event{Kind: agent.EventText, Text: "Worklog verification complete."})
						emit(agent.Event{Kind: agent.EventDone})
					}()
					return agent.NewRunHandle(func() {}, done), nil
				},
			}

			runKey := a.botRunKey(botViewChat, bot.ID+":"+chatID)
			a.openBotChat(bot.ID, chatID)
			a.startBotChatTurn(bot, chatID, "Verify interleaved worklog")
			frameUntil(t, tt, "interleaved bot turn finish", func() bool { return !a.isBotRunActive(runKey) })
			tt.Frame()
			tt.Frame()

			botSnap := mgr.BotByID(bot.ID)
			msgs := botSnap.Chats[0].Messages
			last := msgs[len(msgs)-1]

			// Expand worklog via top toggle.
			_, summary := a.botWorklogSummary(last)
			if summary == "" {
				t.Fatalf("expected non-empty worklog summary for %+v", last)
			}
			if err := tt.Click(summary); err != nil {
				t.Fatalf("click top worklog toggle %q: %v", summary, err)
			}
			tt.Frame()
			tt.Frame()

			if !a.bots.expandedWorklog[last.ID] {
				t.Fatal("expected worklog to expand after top toggle click")
			}

			// Verify exact chronological vertical order: thinking1 < tool1 < thinking2 < tool2 < bottom collapse.
			rThink1, ok1 := tt.Find("Step 1 thought: inspecting repository config.")
			rTool1, ok2 := tt.Find("Read  internal/bots/types.go")
			rThink2, ok3 := tt.Find("Step 2 thought: checking renderer order.")
			rTool2, ok4 := tt.Find("Bash  go test ./internal/bots")
			collapseLabel := a.t("bots.worklog.collapse")
			rCollapse, ok5 := tt.Find(collapseLabel)
			if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 {
				t.Fatalf("expected all interleaved entries + bottom collapse %q visible: ok=(%v,%v,%v,%v,%v) texts=%q",
					collapseLabel, ok1, ok2, ok3, ok4, ok5, tt.Texts())
			}
			if !(rThink1.Y < rTool1.Y && rTool1.Y < rThink2.Y && rThink2.Y < rTool2.Y && rTool2.Y < rCollapse.Y) {
				t.Fatalf("chronological vertical order violated: think1=%.1f tool1=%.1f think2=%.1f tool2=%.1f collapse=%.1f",
					rThink1.Y, rTool1.Y, rThink2.Y, rTool2.Y, rCollapse.Y)
			}

			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" && tc.locale == "zh-Hans" {
				mode := "light"
				if tc.dark {
					mode = "dark"
				}
				savePNG(t, filepath.Join(dir, "issue285-bot-worklog-"+mode+".png"), tt.Image())
			}

			// Clicking the bottom collapse control must collapse the worklog without needing the top toggle.
			if err := tt.Click(collapseLabel); err != nil {
				t.Fatalf("click bottom collapse %q: %v", collapseLabel, err)
			}
			tt.Frame()
			if a.bots.expandedWorklog[last.ID] {
				t.Fatal("expected bottom collapse button to collapse worklog")
			}
			if _, stillCollapse := tt.Find(collapseLabel); tt.HasText("Step 1 thought: inspecting repository config.") || stillCollapse {
				t.Fatalf("expected worklog body to be hidden after bottom collapse, texts=%q", tt.Texts())
			}
			if !tt.HasText(summary) {
				t.Fatalf("expected top worklog summary %q to remain visible after collapse", summary)
			}
		})
	}
}

func TestBotWorklogLegacyFallbackAndBottomCollapse(t *testing.T) {
	a, tt := newHeadlessApp(false, "en")
	defer a.Close()

	mgr, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	a.InitBotsManager(mgr)
	bot, err := mgr.CreateBot(bots.CreateBotInput{Name: "LegacyBot", Provider: "claude", OwnerName: "Owner"})
	if err != nil {
		t.Fatal(err)
	}
	chatID := bot.Chats[0].ID

	msg, err := mgr.AppendChatMessage(bot.ID, chatID, bots.BotMessage{
		Kind:       "assistant",
		Text:       "Legacy reply.",
		Thinking:   "Legacy single thinking trace.",
		ToolCalls:  []bots.BotToolCall{{ID: "legacy-tc-1", Label: "Read", Command: "README.md", Done: true}},
		DurationMS: 4000,
	})
	if err != nil {
		t.Fatal(err)
	}

	a.openBotChat(bot.ID, chatID)
	tt.Frame()
	tt.Frame()

	_, summary := a.botWorklogSummary(msg)
	if err := tt.Click(summary); err != nil {
		t.Fatalf("expand legacy worklog: %v", err)
	}
	tt.Frame()

	rThink, okT := tt.Find("Legacy single thinking trace.")
	rTool, okC := tt.Find("Read  README.md")
	collapseLabel := a.t("bots.worklog.collapse")
	rCollapse, okB := tt.Find(collapseLabel)
	if !okT || !okC || !okB {
		t.Fatalf("legacy worklog entries missing: think=%v tool=%v collapse=%v", okT, okC, okB)
	}
	if !(rThink.Y < rTool.Y && rTool.Y < rCollapse.Y) {
		t.Fatalf("legacy vertical order violated: think=%.1f tool=%.1f collapse=%.1f", rThink.Y, rTool.Y, rCollapse.Y)
	}

	if err := tt.Click(collapseLabel); err != nil {
		t.Fatalf("collapse legacy worklog from bottom: %v", err)
	}
	tt.Frame()
	if a.bots.expandedWorklog[msg.ID] {
		t.Fatal("expected legacy worklog collapsed after clicking bottom collapse")
	}
}

func TestRemoteBotWorklogInterleavedOrderAndBottomCollapse(t *testing.T) {
	for _, tc := range []struct {
		name   string
		dark   bool
		locale string
	}{
		{"light-en", false, "en"},
		{"dark-zh", true, "zh-Hans"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, tt := newHeadlessApp(tc.dark, tc.locale)
			defer app.Close()

			var msg bots.BotMessage
			msg.ID = "rmsg-interleaved-1"
			msg.Kind = "assistant"
			msg.Text = "Remote answer ready."
			msg.DurationMS = 6000
			msg.AppendThinking("Remote thought one.")
			msg.ApplyToolStart(agent.Event{Kind: agent.EventToolStart, ToolID: "rtc-1", ToolLabel: "Read", ToolCommand: "remote_a.go"}, false, nil)
			msg.ApplyToolEnd(agent.Event{Kind: agent.EventToolEnd, ToolID: "rtc-1"}, false, nil)
			msg.AppendThinking("Remote thought two.")
			msg.ApplyToolStart(agent.Event{Kind: agent.EventToolStart, ToolID: "rtc-2", ToolLabel: "Bash", ToolCommand: "go vet ./..."}, false, nil)
			msg.ApplyToolEnd(agent.Event{Kind: agent.EventToolEnd, ToolID: "rtc-2"}, false, nil)

			// Round-trip through remote.BotsSnapshot JSON to verify wire preservation.
			wireSnap := remote.BotsSnapshot{
				Bots: []*bots.Bot{{
					ID:       "rbot-order",
					Name:     "Remote Order",
					Avatar:   "whale",
					Provider: "claude",
					Chats: []bots.BotChat{{
						ID:       "rchat-order",
						Title:    "General",
						Messages: []bots.BotMessage{msg},
					}},
				}},
			}
			raw, err := json.Marshal(wireSnap)
			if err != nil {
				t.Fatalf("marshal snapshot: %v", err)
			}
			var decoded remote.BotsSnapshot
			if err := json.Unmarshal(raw, &decoded); err != nil {
				t.Fatalf("unmarshal snapshot: %v", err)
			}

			r := attachSyntheticRemoteBots(app, decoded)
			tt.Frame()
			tt.Frame()

			summary := app.tf("bots.worklog.workedWithTools", map[string]any{"duration": "6s", "count": 2})
			if err := tt.Click(summary); err != nil {
				t.Fatalf("expand remote worklog %q: %v", summary, err)
			}
			tt.Frame()
			tt.Frame()

			rThink1, ok1 := tt.Find("Remote thought one.")
			rTool1, ok2 := tt.Find("Read  remote_a.go")
			rThink2, ok3 := tt.Find("Remote thought two.")
			rTool2, ok4 := tt.Find("Bash  go vet ./...")
			collapseLabel := app.t("bots.worklog.collapse")
			rCollapse, ok5 := tt.Find(collapseLabel)
			if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 {
				t.Fatalf("remote interleaved entries missing: ok=(%v,%v,%v,%v,%v) texts=%q",
					ok1, ok2, ok3, ok4, ok5, tt.Texts())
			}
			if !(rThink1.Y < rTool1.Y && rTool1.Y < rThink2.Y && rThink2.Y < rTool2.Y && rTool2.Y < rCollapse.Y) {
				t.Fatalf("remote vertical order violated: think1=%.1f tool1=%.1f think2=%.1f tool2=%.1f collapse=%.1f",
					rThink1.Y, rTool1.Y, rThink2.Y, rTool2.Y, rCollapse.Y)
			}

			if err := tt.Click(collapseLabel); err != nil {
				t.Fatalf("collapse remote worklog from bottom %q: %v", collapseLabel, err)
			}
			tt.Frame()
			if r.bots.expandedWorklog[msg.ID] {
				t.Fatal("expected remote worklog collapsed after clicking bottom collapse")
			}
			if _, stillCollapse := tt.Find(collapseLabel); tt.HasText("Remote thought one.") || stillCollapse {
				t.Fatalf("expected remote worklog body hidden after bottom collapse, texts=%q", tt.Texts())
			}
		})
	}
}
