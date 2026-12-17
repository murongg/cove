package bots

import (
	"context"
	"strings"
	"testing"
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
