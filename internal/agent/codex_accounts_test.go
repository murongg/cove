package agent

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func makeSyntheticJWT(payloadJSON string) string {
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	pay := base64.RawURLEncoding.EncodeToString([]byte(payloadJSON))
	return hdr + "." + pay + ".sig"
}

func TestExpandCodexHome(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("no user home dir")
	}
	if got := ExpandCodexHome("  "); got != "" {
		t.Fatalf("empty = %q, want empty", got)
	}
	if got := ExpandCodexHome("~"); got != home {
		t.Fatalf("~ = %q, want %q", got, home)
	}
	if got := ExpandCodexHome("~/.codex-work/"); got != filepath.Join(home, ".codex-work") {
		t.Fatalf("~/.codex-work/ = %q, want %q", got, filepath.Join(home, ".codex-work"))
	}
}

func TestProbeCodexAuthWithEnv(t *testing.T) {
	home := t.TempDir()
	workHome := filepath.Join(home, ".codex-work")
	if err := os.MkdirAll(workHome, 0o700); err != nil {
		t.Fatal(err)
	}
	jwt := makeSyntheticJWT(`{"email":"work@example.com","https://api.openai.com/auth":{"chatgpt_plan_type":"pro"}}`)
	authJSON := `{"auth_mode":"chatgpt","tokens":{"id_token":"` + jwt + `","access_token":"tok","refresh_token":"ref","account_id":"acct-1"}}`
	if err := os.WriteFile(filepath.Join(workHome, "auth.json"), []byte(authJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	got := probeCodexAuthWithEnv(workHome, home, func(string) string { return "" })
	if got.State != AuthStateAuthenticated || got.Source != "auth.json" {
		t.Fatalf("state=%s source=%q, want authenticated/auth.json", got.State, got.Source)
	}
	if got.Email != "work@example.com" || got.PlanType != "pro" || got.AccountID != "acct-1" || !got.HasTokens {
		t.Fatalf("unexpected auth info: %+v", got)
	}

	// Custom codexHome without auth.json must stay unauthenticated even if OPENAI_API_KEY is set.
	emptyHome := filepath.Join(home, ".codex-empty")
	gotEmpty := probeCodexAuthWithEnv(emptyHome, home, func(k string) string {
		if k == "OPENAI_API_KEY" {
			return "sk-test"
		}
		return ""
	})
	if gotEmpty.State != AuthStateUnauthenticated {
		t.Fatalf("empty custom home with OPENAI_API_KEY = %s, want unauthenticated", gotEmpty.State)
	}

	// Default codexHome ("") falls back to OPENAI_API_KEY when ~/.codex/auth.json is absent.
	gotEnv := probeCodexAuthWithEnv("", home, func(k string) string {
		if k == "OPENAI_API_KEY" {
			return "sk-test"
		}
		return ""
	})
	if gotEnv.State != AuthStateAuthenticated || gotEnv.Source != "OPENAI_API_KEY" {
		t.Fatalf("default home with OPENAI_API_KEY = %+v, want authenticated/OPENAI_API_KEY", gotEnv)
	}
}

func TestFetchCodexModelsForHome(t *testing.T) {
	dir := t.TempDir()
	cache := `{"models":[{"slug":"gpt-5.4","display_name":"GPT-5.4","visibility":"list","priority":1,"default_reasoning_level":"high","supported_reasoning_levels":[{"effort":"low"},{"effort":"high"}]}]}`
	if err := os.WriteFile(filepath.Join(dir, "models_cache.json"), []byte(cache), 0o600); err != nil {
		t.Fatal(err)
	}
	models, err := FetchCodexModelsForHome(dir)
	if err != nil {
		t.Fatalf("FetchCodexModelsForHome: %v", err)
	}
	if len(models) < 2 || models[1].ID != "gpt-5.4" {
		t.Fatalf("unexpected models: %+v", models)
	}
}

func TestFindCodexSessionFileWithCodexHome(t *testing.T) {
	dir := t.TempDir()
	sessDir := filepath.Join(dir, "sessions", "2026", "12", "30")
	if err := os.MkdirAll(sessDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rollout := filepath.Join(sessDir, "rollout-2026-12-30-sess-abc.jsonl")
	if err := os.WriteFile(rollout, []byte(`{"type":"session_meta","payload":{"id":"sess-abc","cwd":"/tmp"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	found, id := findCodexSessionFile(context.Background(), SessionHistoryRequest{
		Provider:  ProviderCodex,
		SessionID: "sess-abc",
		CodexHome: dir,
	})
	if found != rollout || !strings.Contains(id, "sess-abc") {
		t.Fatalf("found=%q id=%q, want %q", found, id, rollout)
	}
}
