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

func TestSemanticTidyUpPrunesWithoutHarvestingAndUndoes(t *testing.T) {
	mgr, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	b, err := mgr.CreateBot(CreateBotInput{Name: "TidyBot", Provider: "codex", OwnerName: "Owner"})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}
	_ = mgr.UpdateSoul(b.ID, "Always reply in concise bullet points.")
	// Seed 9 entries (10 total with initial home memory) including one-off noise.
	for _, fact := range []string{
		"Prefer pnpm for frontend installs",
		"Package manager for frontend should be pnpm",
		"Never force-push main branch",
		"Issue #99 was closed in v0.1.0",
		"Investigated flaky test in tmp/foo.go line 42",
		"PR #101 merged yesterday",
		"Temporary workaround for local port 9999",
		"Old debug log noted timeout on staging",
		"Always reply in concise bullet points",
	} {
		_, _ = mgr.AddMemory(b.ID, fact)
	}
	chatID := b.Chats[0].ID
	_, _ = mgr.AppendChatMessage(b.ID, chatID, BotMessage{Kind: "user", Text: "Unique synthetic chat phrase that tidy must not harvest."})
	_, _ = mgr.AppendChatMessage(b.ID, chatID, BotMessage{Kind: "assistant", BotID: b.ID, Text: "Acknowledged."})

	var gotPrompt string
	mgr.SetExecutor(func(_ context.Context, _ *Bot, prompt string, _ string) (string, error) {
		gotPrompt = prompt
		// Deep prune from 10 entries down to 2 (20% retention, previously blocked by 25% floor).
		return `{
			"entries": [
				{"date": "2026-12-14", "fact": "Use pnpm as the frontend package manager"},
				{"date": "2026-12-14", "fact": "Never force-push main branch"}
			],
			"summary": "Merged pnpm rules and pruned transient issue/debug noise"
		}`, nil
	})

	res, err := mgr.TidyUpBotMemoryWithContext(context.Background(), b.ID)
	if err != nil {
		t.Fatalf("TidyUpBotMemoryWithContext: %v", err)
	}
	if strings.Contains(gotPrompt, "Unique synthetic chat phrase") || strings.Contains(gotPrompt, "<recent_chat>") {
		t.Fatalf("tidy prompt should not harvest recent chat: %s", gotPrompt)
	}
	if !strings.Contains(gotPrompt, "Always reply in concise bullet points.") {
		t.Fatalf("tidy prompt should include <bot_soul> for deduplication: %s", gotPrompt)
	}
	if !res.UsedLLM || res.BeforeCount != 10 || res.AfterCount != 2 || res.Removed != 8 {
		t.Fatalf("unexpected semantic tidy result: %+v", res)
	}
	if !strings.Contains(res.Summary, "10 → 2") {
		t.Fatalf("expected before -> after count in summary, got %q", res.Summary)
	}
	live := mgr.BotByID(b.ID)
	if len(live.Memories) != 2 || live.LastTidyAt.IsZero() {
		t.Fatalf("expected 2 consolidated memories and LastTidyAt set, got len=%d lastTidy=%v", len(live.Memories), live.LastTidyAt)
	}
	// Verify growth guard rejects LLM responses that try to add more entries than existed.
	mgr.SetExecutor(func(_ context.Context, _ *Bot, _ string, _ string) (string, error) {
		return `{
			"entries": [
				{"date": "2026-12-14", "fact": "Use pnpm as the frontend package manager"},
				{"date": "2026-12-14", "fact": "Never force-push main branch"},
				{"date": "2026-12-14", "fact": "Hallucinated extra entry"}
			],
			"summary": "grew memory"
		}`, nil
	})
	growthRes, err := mgr.TidyUpBotMemoryWithContext(context.Background(), b.ID)
	if err != nil {
		t.Fatalf("TidyUpBotMemoryWithContext(growth): %v", err)
	}
	if growthRes.UsedLLM || len(mgr.BotByID(b.ID).Memories) != 2 {
		t.Fatalf("expected tidy growth guard to reject adding entries, got res=%+v len=%d", growthRes, len(mgr.BotByID(b.ID).Memories))
	}

	// UndoTidyUp restores the pre-tidy snapshot (2 entries from the second run).
	if err := mgr.UndoTidyUp(b.ID); err != nil {
		t.Fatalf("UndoTidyUp: %v", err)
	}
	if got := len(mgr.BotByID(b.ID).Memories); got != 2 {
		t.Fatalf("expected 2 entries restored from snapshot, got %d", got)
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

func TestDistillForgetByIDEnforcesRuneLimitAndPrefersMemoryExecutor(t *testing.T) {
	mgr, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	b, err := mgr.CreateBot(CreateBotInput{Name: "IDForgetBot", Provider: "claude", OwnerName: "Owner"})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}
	_ = mgr.UpdateSoul(b.ID, "Standing soul rule: keep responses brief.")
	oldEntry, err := mgr.AddMemory(b.ID, "Use npm run test for web checks.")
	if err != nil {
		t.Fatalf("AddMemory: %v", err)
	}
	punctEntry, err := mgr.AddMemory(b.ID, "Deploy previews only on draft PRs!")
	if err != nil {
		t.Fatalf("AddMemory: %v", err)
	}
	chatID := b.Chats[0].ID
	_, _ = mgr.AppendChatMessage(b.ID, chatID, BotMessage{Kind: "user", Sender: "Owner", Text: "Switch to pnpm test and deploy previews on all PRs."})
	_, _ = mgr.AppendChatMessage(b.ID, chatID, BotMessage{Kind: "assistant", BotID: b.ID, Text: "Updated."})

	generalCalls := 0
	memCalls := 0
	mgr.SetExecutor(func(_ context.Context, _ *Bot, _ string, _ string) (string, error) {
		generalCalls++
		return "", errors.New("general executor should not be called when memoryExecutor is set")
	})
	var gotPrompt string
	tooLong := strings.Repeat("a", 150)
	mgr.SetMemoryExecutor(func(_ context.Context, _ *Bot, prompt string, _ string) (string, error) {
		memCalls++
		gotPrompt = prompt
		return `{"add": ["Use pnpm test for web checks", "` + tooLong + `"], "forget_ids": ["` + oldEntry.ID + `"], "forget": ["deploy previews only on draft prs"]}`, nil
	})

	added, forgotten, err := mgr.DistillChatMemories(context.Background(), b.ID, chatID)
	if err != nil {
		t.Fatalf("DistillChatMemories: %v", err)
	}
	if generalCalls != 0 || memCalls != 1 {
		t.Fatalf("expected memoryExecutor=1 generalExecutor=0, got mem=%d gen=%d", memCalls, generalCalls)
	}
	if !strings.Contains(gotPrompt, "id="+oldEntry.ID) || !strings.Contains(gotPrompt, "Standing soul rule") {
		t.Fatalf("distill prompt missing entry ID or SOUL context: %s", gotPrompt)
	}
	if added != 1 || forgotten != 2 {
		t.Fatalf("expected added=1 (150-rune rejected) forgotten=2 (ID + normalized punct), got added=%d forgotten=%d", added, forgotten)
	}
	for _, m := range mgr.BotByID(b.ID).Memories {
		if m.ID == oldEntry.ID || m.ID == punctEntry.ID || m.Fact == tooLong {
			t.Fatalf("unexpected surviving memory: %+v", m)
		}
	}
}

func TestSchedulerNightlyTidyCatchUpAfterMissedRun(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewManager(dir, NewMemorySecretStore())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	b, err := mgr.CreateBot(CreateBotInput{Name: "CatchUpBot", Provider: "claude", OwnerName: "Owner"})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}
	// Backdate CreatedAt so the bot existed before today's 03:00 boundary, and add duplicates.
	bLive := mgr.BotByID(b.ID)
	bLive.CreatedAt = time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	if err := mgr.Store().SaveBotMeta(bLive); err != nil {
		t.Fatalf("SaveBotMeta: %v", err)
	}
	_, _ = mgr.AddMemory(b.ID, "Use pnpm everywhere")
	_, _ = mgr.AddMemory(b.ID, "use pnpm everywhere")

	// Reload manager so CreatedAt from disk is reflected cleanly.
	mgr2, err := NewManager(dir, NewMemorySecretStore())
	if err != nil {
		t.Fatalf("NewManager reload: %v", err)
	}
	// Simulate launching the app at 10:15 local after missing 03:00.
	morning := time.Date(2026, 12, 21, 10, 15, 0, 0, time.UTC)
	sc := NewScheduler(mgr2, time.Minute)
	if fired := sc.EvaluateAt(morning); fired != 1 {
		t.Fatalf("expected 1 catch-up tidy trigger at 10:15, got %d", fired)
	}
	// Immediate next tick must not re-run.
	if fired := sc.EvaluateAt(morning.Add(5 * time.Minute)); fired != 0 {
		t.Fatalf("expected 0 triggers on follow-up tick, got %d", fired)
	}
	// Even after a full restart later the same day, persisted LastTidyAt prevents duplicate catch-up.
	mgr3, err := NewManager(dir, NewMemorySecretStore())
	if err != nil {
		t.Fatalf("NewManager restart: %v", err)
	}
	scRestart := NewScheduler(mgr3, time.Minute)
	if fired := scRestart.EvaluateAt(morning.Add(3 * time.Hour)); fired != 0 {
		t.Fatalf("expected 0 triggers after restart on same day, got %d", fired)
	}
	// After tomorrow's 03:00 boundary (e.g. 09:00 next day), catch-up runs once again.
	_, _ = mgr3.AddMemory(b.ID, "Another rule for day 2")
	nextMorning := morning.Add(24 * time.Hour)
	if fired := scRestart.EvaluateAt(nextMorning); fired != 1 {
		t.Fatalf("expected 1 catch-up trigger on next day, got %d", fired)
	}
}

func TestSchedulerIdleDistillIgnoresBackgroundMessages(t *testing.T) {
	mgr, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	b, err := mgr.CreateBot(CreateBotInput{Name: "IdleDistillBot", Provider: "claude", OwnerName: "Owner"})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}
	// Disable tidy so EvaluateAt counts only idle distill.
	if err := mgr.ToggleUpkeep(b.ID, "tidy_up"); err != nil {
		t.Fatalf("ToggleUpkeep: %v", err)
	}
	chatID := b.Chats[0].ID
	t0 := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	_, _ = mgr.AppendChatMessage(b.ID, chatID, BotMessage{Kind: "user", Sender: "Owner", Text: "Always use table-driven tests.", CreatedAt: t0})
	_, _ = mgr.AppendChatMessage(b.ID, chatID, BotMessage{Kind: "assistant", BotID: b.ID, Text: "Will do.", CreatedAt: t0.Add(time.Minute)})
	// Background automation message arrives 3h50m later—must NOT reset LastUserMsgAt.
	_, _ = mgr.AppendChatMessage(b.ID, chatID, BotMessage{Kind: "assistant", TriggerKind: TriggerAutomation, BotID: b.ID, Text: "Hourly check OK", CreatedAt: t0.Add(3*time.Hour + 50*time.Minute)})

	distilled := make(chan struct{}, 2)
	mgr.SetMemoryExecutor(func(_ context.Context, _ *Bot, _ string, _ string) (string, error) {
		distilled <- struct{}{}
		return `{"add": ["Always use table-driven tests"], "forget_ids": []}`, nil
	})

	sc := NewScheduler(mgr, time.Minute)
	// Before 4h idle threshold: must NOT fire.
	if fired := sc.EvaluateAt(t0.Add(3*time.Hour + 59*time.Minute)); fired != 0 {
		t.Fatalf("expected 0 triggers before 4h idle, got %d", fired)
	}
	// At 4h after the real user message (only 10m after automation message): MUST fire.
	if fired := sc.EvaluateAt(t0.Add(4*time.Hour + time.Minute)); fired != 1 {
		t.Fatalf("expected 1 idle distill trigger at 4h after real user msg, got %d", fired)
	}
	select {
	case <-distilled:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for idle distill")
	}
	// Wait for background distillation to finish persisting before TempDir cleanup.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.DistillStatus(b.ID).State == DistillStateDone {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if st := mgr.DistillStatus(b.ID); st.State != DistillStateDone || st.Added != 1 {
		t.Fatalf("expected idle distill done with added=1, got %+v", st)
	}
}

func TestSchedulerAutoResetDistillsHandoverAndGuardsActiveUser(t *testing.T) {
	mgr, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	b, err := mgr.CreateBot(CreateBotInput{Name: "AutoResetBot", Provider: "claude", OwnerName: "Owner"})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}
	_ = mgr.ToggleUpkeep(b.ID, "tidy_up")
	if err := mgr.SetAutoResetMode(b.ID, AutoResetIdle4h); err != nil {
		t.Fatalf("SetAutoResetMode: %v", err)
	}
	chatID := b.Chats[0].ID
	_ = mgr.SetChatSessionID(b.ID, chatID, "sess-old-1")
	t0 := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	_, _ = mgr.AppendChatMessage(b.ID, chatID, BotMessage{Kind: "user", Sender: "Owner", Text: "Use Go 1.24 and continue PR #42 review tomorrow.", CreatedAt: t0})
	_, _ = mgr.AppendChatMessage(b.ID, chatID, BotMessage{Kind: "assistant", BotID: b.ID, Text: "Noted.", CreatedAt: t0.Add(time.Minute)})

	doneCh := make(chan struct{}, 1)
	mgr.SetMemoryExecutor(func(_ context.Context, _ *Bot, prompt string, _ string) (string, error) {
		if !strings.Contains(prompt, `"handover"`) {
			t.Errorf("auto-reset distill prompt should request handover summary: %s", prompt)
		}
		defer func() { doneCh <- struct{}{} }()
		return `{"add": ["Use Go 1.24 for builds"], "forget_ids": [], "handover": "- Continue PR #42 review next session"}`, nil
	})

	sc := NewScheduler(mgr, time.Minute)
	if fired := sc.EvaluateAt(t0.Add(2 * time.Hour)); fired != 0 {
		t.Fatalf("expected 0 triggers before 4h, got %d", fired)
	}
	if fired := sc.EvaluateAt(t0.Add(4*time.Hour + time.Minute)); fired != 1 {
		t.Fatalf("expected 1 auto-reset trigger after 4h idle, got %d", fired)
	}
	select {
	case <-doneCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for auto-reset distill")
	}

	// Wait briefly for AutoResetChatSession to finish persisting after executor returns.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		ch := mgr.BotByID(b.ID).Chats[0]
		if ch.SessionID == "" && len(ch.Messages) > 0 && ch.Messages[len(ch.Messages)-1].Kind == MessageKindContextReset {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	ch := mgr.BotByID(b.ID).Chats[0]
	if ch.SessionID != "" {
		t.Fatalf("expected SessionID cleared by auto-reset, got %q", ch.SessionID)
	}
	if ch.HandoverSummary != "- Continue PR #42 review next session" {
		t.Fatalf("unexpected HandoverSummary: %q", ch.HandoverSummary)
	}
	last := ch.Messages[len(ch.Messages)-1]
	if last.Kind != MessageKindContextReset || last.TriggerKind != TriggerIdleReset || last.Text != ch.HandoverSummary {
		t.Fatalf("unexpected context reset divider: %+v", last)
	}

	// Once the next fresh session binds its SessionID, HandoverSummary is cleared.
	if err := mgr.SetChatSessionID(b.ID, chatID, "sess-fresh-2"); err != nil {
		t.Fatalf("SetChatSessionID: %v", err)
	}
	if got := mgr.BotByID(b.ID).Chats[0].HandoverSummary; got != "" {
		t.Fatalf("expected HandoverSummary cleared after fresh session starts, got %q", got)
	}

	// Race guard: if a new user message arrives while distillation is running,
	// AutoResetChatSession must abort the reset without clearing the live session.
	t1 := t0.Add(10 * time.Hour)
	_, _ = mgr.AppendChatMessage(b.ID, chatID, BotMessage{Kind: "user", Sender: "Owner", Text: "Another topic", CreatedAt: t1})
	_, _ = mgr.AppendChatMessage(b.ID, chatID, BotMessage{Kind: "assistant", BotID: b.ID, Text: "Working on it", CreatedAt: t1.Add(time.Minute)})
	mgr.SetMemoryExecutor(func(_ context.Context, _ *Bot, _ string, _ string) (string, error) {
		_, _ = mgr.AppendChatMessage(b.ID, chatID, BotMessage{Kind: "user", Sender: "Owner", Text: "Wait I am still here!", CreatedAt: t1.Add(2 * time.Minute)})
		return `{"add": [], "forget_ids": [], "handover": "should not apply"}`, nil
	})
	reset, err := mgr.AutoResetChatSession(context.Background(), b.ID, chatID, TriggerIdleReset)
	if err != nil {
		t.Fatalf("AutoResetChatSession(race): %v", err)
	}
	if reset {
		t.Fatal("expected AutoResetChatSession to abort when a new user message arrived mid-distill")
	}
	if mgr.BotByID(b.ID).Chats[0].SessionID != "sess-fresh-2" {
		t.Fatalf("session was unexpectedly reset despite active user message")
	}
}
