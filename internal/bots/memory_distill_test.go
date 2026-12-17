package bots

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestLooksLikeSecretFact(t *testing.T) {
	secrets := []string{
		"GitHub token is ghp_1234567890abcdef123456",
		"OpenAI key sk-proj-abcdef1234567890abcdef",
		"Use Authorization: Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9",
		"Set api_key=super_secret_value_1234",
		"-----BEGIN RSA PRIVATE KEY-----",
	}
	for _, s := range secrets {
		if !LooksLikeSecretFact(s) {
			t.Fatalf("expected secret detector to reject %q", s)
		}
	}
	safe := []string{
		"Prefer pnpm over npm in frontend repos",
		"Always run CGO_ENABLED=0 go test ./... before creating a release tag",
		"PR reviews should stay read-only and report findings in Cove chat",
	}
	for _, s := range safe {
		if LooksLikeSecretFact(s) {
			t.Fatalf("unexpectedly flagged normal memory as secret: %q", s)
		}
	}
}

func TestDistillChatMemoriesAddsForgetsFiltersSecretsAndAdvancesCursor(t *testing.T) {
	mgr, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	b, err := mgr.CreateBot(CreateBotInput{Name: "DistillBot", Provider: "claude", OwnerName: "Owner"})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}
	_, _ = mgr.AddMemory(b.ID, "Use yarn for web packages")
	chatID := b.Chats[0].ID
	_, _ = mgr.AppendChatMessage(b.ID, chatID, BotMessage{Kind: "user", Sender: "Owner", Text: "We switched to pnpm, and please keep PR reviews read-only."})
	_, _ = mgr.AppendChatMessage(b.ID, chatID, BotMessage{Kind: "assistant", BotID: b.ID, Text: "Understood—pnpm and read-only PR reviews."})

	calls := 0
	mgr.SetExecutor(func(_ context.Context, _ *Bot, prompt string, _ string) (string, error) {
		calls++
		if !strings.Contains(prompt, "Use yarn for web packages") || !strings.Contains(prompt, "switched to pnpm") {
			t.Fatalf("distill prompt missing expected memory/chat context: %s", prompt)
		}
		return "```json\n{\"add\": [\"Use pnpm for web packages\", \"Keep PR reviews read-only\", \"Leak ghp_1234567890abcdef123456\"], \"forget\": [\"Use yarn for web packages\"]}\n```", nil
	})

	added, forgotten, err := mgr.DistillChatMemories(context.Background(), b.ID, chatID)
	if err != nil {
		t.Fatalf("DistillChatMemories: %v", err)
	}
	if added != 2 || forgotten != 1 {
		t.Fatalf("expected added=2 forgotten=1 (secret filtered), got added=%d forgotten=%d", added, forgotten)
	}
	live := mgr.BotByID(b.ID)
	if len(live.Memories) != 3 { // 1 initial bot-home entry + 2 distilled facts (yarn forgotten, ghp_ filtered)
		t.Fatalf("expected 3 surviving memories, got %+v", live.Memories)
	}
	for _, m := range live.Memories {
		if strings.Contains(m.Fact, "ghp_") || strings.Contains(m.Fact, "yarn") {
			t.Fatalf("unexpected memory retained: %+v", m)
		}
	}

	// Second call with no new messages must be a no-op (0 LLM calls).
	added2, forgotten2, err := mgr.DistillChatMemories(context.Background(), b.ID, chatID)
	if err != nil || added2 != 0 || forgotten2 != 0 || calls != 1 {
		t.Fatalf("expected cursor to prevent duplicate distill calls, got added=%d forgotten=%d calls=%d err=%v", added2, forgotten2, calls, err)
	}
}

func TestSemanticTidyUpConsolidatesHarvestsAndUndoes(t *testing.T) {
	mgr, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	b, err := mgr.CreateBot(CreateBotInput{Name: "TidyBot", Provider: "codex", OwnerName: "Owner"})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}
	_, _ = mgr.AddMemory(b.ID, "Prefer pnpm for frontend installs")
	_, _ = mgr.AddMemory(b.ID, "Package manager for frontend should be pnpm")
	_, _ = mgr.AddMemory(b.ID, "Never force-push main branch")
	chatID := b.Chats[0].ID
	_, _ = mgr.AppendChatMessage(b.ID, chatID, BotMessage{Kind: "user", Text: "Report weekly release status every Friday."})
	_, _ = mgr.AppendChatMessage(b.ID, chatID, BotMessage{Kind: "assistant", BotID: b.ID, Text: "Got it."})

	mgr.SetExecutor(func(_ context.Context, _ *Bot, _ string, _ string) (string, error) {
		return `{
			"entries": [
				{"date": "2026-12-14", "fact": "Use pnpm as the frontend package manager"},
				{"date": "2026-12-14", "fact": "Never force-push main branch"},
				{"date": "2026-12-14", "fact": "Report weekly release status every Friday"}
			],
			"summary": "Merged 2 redundant pnpm rules and harvested weekly status cadence"
		}`, nil
	})

	res, err := mgr.TidyUpBotMemoryWithContext(context.Background(), b.ID)
	if err != nil {
		t.Fatalf("TidyUpBotMemoryWithContext: %v", err)
	}
	if !res.UsedLLM || res.BeforeCount != 4 || res.AfterCount != 3 || res.Removed != 1 {
		t.Fatalf("unexpected semantic tidy result: %+v", res)
	}
	if len(mgr.BotByID(b.ID).Memories) != 3 {
		t.Fatalf("expected 3 consolidated memories, got %+v", mgr.BotByID(b.ID).Memories)
	}

	// UndoTidyUp must restore the original 4 pre-consolidation entries verbatim.
	if err := mgr.UndoTidyUp(b.ID); err != nil {
		t.Fatalf("UndoTidyUp: %v", err)
	}
	restored := mgr.BotByID(b.ID).Memories
	if len(restored) != 4 {
		t.Fatalf("expected 4 original pre-tidy memories restored, got %+v", restored)
	}
	joined := ""
	for _, e := range restored {
		joined += e.Fact + "\n"
	}
	if !strings.Contains(joined, "Prefer pnpm") {
		t.Fatalf("expected Prefer pnpm restored, got %+v", restored)
	}
}

func TestSemanticTidyUpWipeGuardProtectsMemories(t *testing.T) {
	mgr, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	b, err := mgr.CreateBot(CreateBotInput{Name: "GuardBot", Provider: "claude", OwnerName: "Owner"})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}
	for _, fact := range []string{"Rule A", "Rule B", "Rule C", "Rule D", "Rule E"} {
		_, _ = mgr.AddMemory(b.ID, fact)
	}
	// Simulate an LLM hallucinating a destructive memory wipe.
	mgr.SetExecutor(func(_ context.Context, _ *Bot, _ string, _ string) (string, error) {
		return `{"entries": [], "summary": "cleared all"}`, nil
	})

	res, err := mgr.TidyUpBotMemoryWithContext(context.Background(), b.ID)
	if err != nil {
		t.Fatalf("TidyUpBotMemoryWithContext: %v", err)
	}
	if res.UsedLLM || len(mgr.BotByID(b.ID).Memories) != 6 {
		t.Fatalf("expected wipe guard to fall back to exact dedup preserving all 6 rules, got res=%+v len=%d", res, len(mgr.BotByID(b.ID).Memories))
	}
}

func TestTidyPreservesConcurrentMemory(t *testing.T) {
	m, id := goalFixture(t)
	if _, err := m.AddMemory(id, "Synthetic first fact"); err != nil {
		t.Fatal(err)
	}
	peer, err := newManager(m.Store().Root(), m.Secrets(), true)
	if err != nil {
		t.Fatal(err)
	}
	m.SetExecutor(func(context.Context, *Bot, string, string) (string, error) {
		if _, err := peer.AddMemory(id, "Synthetic concurrent fact"); err != nil {
			t.Fatal(err)
		}
		return `{"entries":[{"fact":"Synthetic merged fact"}]}`, nil
	})
	if _, err := m.TidyUpBotMemoryWithContext(t.Context(), id); err == nil {
		t.Error("stale tidy result accepted")
	}
	disk, err := m.Store().LoadBot(m.BotByID(id).Slug)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(FormatMemoryMarkdown(disk.Memories), "Synthetic concurrent fact") {
		t.Fatal("concurrent memory lost")
	}
}

func TestResetChatSessionInsertsDividerAndAvoidsDuplicates(t *testing.T) {
	mgr, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	b, err := mgr.CreateBot(CreateBotInput{Name: "ResetBot", Provider: "claude", OwnerName: "Owner"})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}

	// Empty secondary chat: reset clears SessionID but does not append a divider.
	emptyChat, err := mgr.CreateChat(b.ID, "Blank")
	if err != nil {
		t.Fatalf("CreateChat: %v", err)
	}
	_ = mgr.SetChatSessionID(b.ID, emptyChat.ID, "sess-empty")
	if err := mgr.ResetChatSession(b.ID, emptyChat.ID, false); err != nil {
		t.Fatalf("ResetChatSession(empty): %v", err)
	}
	disk, err := mgr.Store().LoadBot(b.Slug)
	if err != nil {
		t.Fatalf("LoadBot: %v", err)
	}
	for _, ch := range disk.Chats {
		if ch.ID == emptyChat.ID {
			if ch.SessionID != "" || len(ch.Messages) != 0 {
				t.Fatalf("empty chat should have cleared session and 0 messages, got sid=%q msgs=%+v", ch.SessionID, ch.Messages)
			}
		}
	}

	// Home chat with messages: reset inserts one persistent divider.
	homeID := b.Chats[0].ID
	_, _ = mgr.AppendChatMessage(b.ID, homeID, BotMessage{Kind: "user", Sender: "Owner", Text: "Old context question"})
	_, _ = mgr.AppendChatMessage(b.ID, homeID, BotMessage{Kind: "assistant", BotID: b.ID, Text: "Old context answer"})
	_ = mgr.SetChatSessionID(b.ID, homeID, "sess-home-1")

	if err := mgr.ResetChatSession(b.ID, homeID, false); err != nil {
		t.Fatalf("ResetChatSession(first): %v", err)
	}
	msgs := mgr.BotByID(b.ID).Chats[0].Messages
	if len(msgs) != 4 { // welcome + user + assistant + divider
		t.Fatalf("expected 4 messages after first reset, got %d: %+v", len(msgs), msgs)
	}
	last := msgs[len(msgs)-1]
	if last.Kind != MessageKindContextReset || last.ID == "" || last.CreatedAt.IsZero() {
		t.Fatalf("expected context_reset divider at end, got %+v", last)
	}
	if mgr.BotByID(b.ID).Chats[0].SessionID != "" {
		t.Fatalf("expected cleared SessionID after reset")
	}

	// Resetting again immediately without intervening messages must NOT append a duplicate divider.
	if err := mgr.ResetChatSession(b.ID, homeID, false); err != nil {
		t.Fatalf("ResetChatSession(duplicate): %v", err)
	}
	if got := len(mgr.BotByID(b.ID).Chats[0].Messages); got != 4 {
		t.Fatalf("expected duplicate consecutive reset to keep 4 messages, got %d", got)
	}

	// Verify persistence on disk.
	disk, err = mgr.Store().LoadBot(b.Slug)
	if err != nil {
		t.Fatalf("LoadBot after reset: %v", err)
	}
	if len(disk.Chats[0].Messages) != 4 || disk.Chats[0].Messages[3].Kind != MessageKindContextReset {
		t.Fatalf("divider not persisted to disk: %+v", disk.Chats[0].Messages)
	}

	// Adding new messages and resetting again appends a second divider.
	_, _ = mgr.AppendChatMessage(b.ID, homeID, BotMessage{Kind: "user", Sender: "Owner", Text: "New context question"})
	if err := mgr.ResetChatSession(b.ID, homeID, false); err != nil {
		t.Fatalf("ResetChatSession(second): %v", err)
	}
	msgs = mgr.BotByID(b.ID).Chats[0].Messages
	if len(msgs) != 6 || msgs[5].Kind != MessageKindContextReset {
		t.Fatalf("expected second divider at index 5, got %+v", msgs)
	}

	// Resetting with clearMessages=true clears all messages without inserting a divider.
	if err := mgr.ResetChatSession(b.ID, homeID, true); err != nil {
		t.Fatalf("ResetChatSession(clear): %v", err)
	}
	if got := len(mgr.BotByID(b.ID).Chats[0].Messages); got != 0 {
		t.Fatalf("expected 0 messages after clearMessages reset, got %d", got)
	}
}

func TestDistillUsesConfiguredModelExcludesDividerAndTracksStatus(t *testing.T) {
	mgr, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	b, err := mgr.CreateBot(CreateBotInput{
		Name:      "ModelBot",
		Provider:  "claude",
		Model:     "claude-sonnet-4-6",
		Effort:    "high",
		OwnerName: "Owner",
	})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}
	chatID := b.Chats[0].ID
	_, _ = mgr.AppendChatMessage(b.ID, chatID, BotMessage{Kind: "user", Sender: "Owner", Text: "Prefer concise bullet summaries."})
	_, _ = mgr.AppendChatMessage(b.ID, chatID, BotMessage{Kind: "assistant", BotID: b.ID, Text: "Will keep summaries concise."})
	// Insert a context reset divider directly (no executor set yet so auto-distill won't fire).
	if err := mgr.ResetChatSession(b.ID, chatID, false); err != nil {
		t.Fatalf("ResetChatSession: %v", err)
	}

	// 1. Default (empty DistillProvider/DistillModel) follows bot's own provider/model/effort,
	// excludes context_reset divider, and exposes running -> done status transitions.
	var changes atomic.Int32
	mgr.SetOnChange(func() { changes.Add(1) })

	started := make(chan struct{})
	release := make(chan struct{})
	var gotProv, gotModel, gotEffort, gotPrompt string
	mgr.SetExecutor(func(_ context.Context, execBot *Bot, prompt, _ string) (string, error) {
		gotProv = execBot.Provider
		gotModel = execBot.Model
		gotEffort = execBot.Effort
		gotPrompt = prompt
		close(started)
		<-release
		return `{"add": ["Prefer concise bullet summaries"], "forget": []}`, nil
	})

	doneCh := make(chan error, 1)
	go func() {
		_, _, dErr := mgr.DistillChatMemories(context.Background(), b.ID, chatID)
		doneCh <- dErr
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for distill executor to start")
	}

	running := mgr.DistillStatus(b.ID)
	if running.State != DistillStateRunning || running.Provider != "claude" || running.Model != "claude-sonnet-4-6" || running.ChatID != chatID || running.StartedAt.IsZero() {
		t.Fatalf("unexpected running DistillStatus: %+v", running)
	}
	close(release)
	if dErr := <-doneCh; dErr != nil {
		t.Fatalf("DistillChatMemories(follow): %v", dErr)
	}
	if gotProv != "claude" || gotModel != "claude-sonnet-4-6" || gotEffort != "high" {
		t.Fatalf("expected follow-bot target (claude, claude-sonnet-4-6, high), got (%q, %q, %q)", gotProv, gotModel, gotEffort)
	}
	if strings.Contains(gotPrompt, MessageKindContextReset) {
		t.Fatalf("distill prompt should not include divider kind: %s", gotPrompt)
	}
	doneSt := mgr.DistillStatus(b.ID)
	if doneSt.State != DistillStateDone || doneSt.Added != 1 || doneSt.Forgotten != 0 || doneSt.FinishedAt.IsZero() {
		t.Fatalf("unexpected done DistillStatus: %+v", doneSt)
	}
	if changes.Load() < 2 {
		t.Fatalf("expected onChange notifications for running and done transitions, got %d", changes.Load())
	}

	// 2. Configure dedicated distillation model and verify persistence + executor override + error status.
	if err := mgr.SetDistillModel(b.ID, "codex", "gpt-5.4-mini"); err != nil {
		t.Fatalf("SetDistillModel: %v", err)
	}
	disk, err := mgr.Store().LoadBot(b.Slug)
	if err != nil {
		t.Fatalf("LoadBot: %v", err)
	}
	if disk.DistillProvider != "codex" || disk.DistillModel != "gpt-5.4-mini" {
		t.Fatalf("distill model not persisted in bot.json: %+v", disk)
	}
	if disk.Provider != "claude" || disk.Model != "claude-sonnet-4-6" {
		t.Fatalf("bot primary model unexpectedly modified: %+v", disk)
	}

	_, _ = mgr.AppendChatMessage(b.ID, chatID, BotMessage{Kind: "user", Sender: "Owner", Text: "Always run tests before tagging."})
	_, _ = mgr.AppendChatMessage(b.ID, chatID, BotMessage{Kind: "assistant", BotID: b.ID, Text: "Understood."})

	mgr.SetExecutor(func(_ context.Context, execBot *Bot, _, _ string) (string, error) {
		gotProv = execBot.Provider
		gotModel = execBot.Model
		gotEffort = execBot.Effort
		return "", errors.New("synthetic quota exceeded")
	})

	if _, _, err := mgr.DistillChatMemories(context.Background(), b.ID, chatID); err == nil {
		t.Fatal("expected error from failing executor")
	}
	if gotProv != "codex" || gotModel != "gpt-5.4-mini" || gotEffort != "" {
		t.Fatalf("expected custom distill target (codex, gpt-5.4-mini, ''), got (%q, %q, %q)", gotProv, gotModel, gotEffort)
	}
	errSt := mgr.DistillStatus(b.ID)
	if errSt.State != DistillStateError || errSt.Provider != "codex" || errSt.Model != "gpt-5.4-mini" || !strings.Contains(errSt.Error, "synthetic quota exceeded") {
		t.Fatalf("unexpected error DistillStatus: %+v", errSt)
	}
	allSt := mgr.DistillStatuses()
	if allSt[b.ID].State != DistillStateError {
		t.Fatalf("DistillStatuses missing error entry: %+v", allSt)
	}

	// 3. Clearing distill model returns to following the bot's primary model.
	if err := mgr.SetDistillModel(b.ID, "", ""); err != nil {
		t.Fatalf("SetDistillModel(clear): %v", err)
	}
	prov, model, effort, _ := mgr.BotByID(b.ID).EffectiveDistillTarget()
	if prov != "claude" || model != "claude-sonnet-4-6" || effort != "high" {
		t.Fatalf("expected follow-bot after clear, got (%q, %q, %q)", prov, model, effort)
	}
}
