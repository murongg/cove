package core

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"cove/internal/agent"
)

func TestEngineSnapshotIncludesClaudeCustomModels(t *testing.T) {
	claudeDir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claudeDir)

	settingsJSON := `{
		"model": "claude-custom-global-1",
		"env": {
			"ANTHROPIC_MODEL": "claude-proxy-sonnet-4-6"
		},
		"availableModels": [
			"claude-custom-global-1",
			"claude-proxy-sonnet-4-6",
			"claude-custom-allow-2",
			"opus",
			"sonnet"
		]
	}`
	if err := os.WriteFile(filepath.Join(claudeDir, "settings.json"), []byte(settingsJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	repoDir := filepath.Join(t.TempDir(), "sample-repo")
	if err := os.MkdirAll(filepath.Join(repoDir, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	repoSettings := `{"model": "claude-repo-project-model"}`
	if err := os.WriteFile(filepath.Join(repoDir, ".claude", "settings.json"), []byte(repoSettings), 0o600); err != nil {
		t.Fatal(err)
	}

	eng, err := NewEngine(Options{
		PrefsPath: filepath.Join(t.TempDir(), "prefs.json"),
		HookPort:  "0",
		Runner:    &fakeRunner{},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	if _, err := eng.RegisterRepo(context.Background(), repoDir); err != nil {
		t.Fatal(err)
	}

	snap := eng.Snapshot()
	var claudeAgent *AgentInfo
	for i := range snap.Agents {
		if snap.Agents[i].ID == string(agent.ProviderClaude) {
			claudeAgent = &snap.Agents[i]
			break
		}
	}
	if claudeAgent == nil {
		t.Fatal("claude agent missing from snapshot")
	}

	ids := make([]string, 0, len(claudeAgent.Models))
	for _, m := range claudeAgent.Models {
		ids = append(ids, m.ID)
	}
	for _, want := range []string{"", "claude-custom-global-1", "claude-proxy-sonnet-4-6", "claude-custom-allow-2", "claude-repo-project-model", "opus", "sonnet"} {
		if !slices.Contains(ids, want) {
			t.Errorf("expected Claude model %q in snapshot models, got %v", want, ids)
		}
	}
	if ids[0] != "" {
		t.Errorf("expected empty default model first, got %q", ids[0])
	}
}

func TestEngineSnapshotIncludesCodexModelsCache(t *testing.T) {
	codexDir := t.TempDir()
	t.Setenv("CODEX_HOME", codexDir)
	cacheJSON := `{
		"models": [
			{
				"slug": "gpt-5.4-custom-synth",
				"display_name": "GPT-5.4 Synth",
				"visibility": "list",
				"priority": 1,
				"default_reasoning_level": "high",
				"supported_reasoning_levels": [{"effort": "low"}, {"effort": "high"}]
			}
		]
	}`
	if err := os.WriteFile(filepath.Join(codexDir, "models_cache.json"), []byte(cacheJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	eng, err := NewEngine(Options{
		PrefsPath: filepath.Join(t.TempDir(), "prefs.json"),
		HookPort:  "0",
		Runner:    &fakeRunner{},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	snap := eng.Snapshot()
	var codexAgent *AgentInfo
	for i := range snap.Agents {
		if snap.Agents[i].ID == string(agent.ProviderCodex) {
			codexAgent = &snap.Agents[i]
			break
		}
	}
	if codexAgent == nil {
		t.Fatal("codex agent missing from snapshot")
	}
	found := false
	for _, m := range codexAgent.Models {
		if m.ID == "gpt-5.4-custom-synth" && m.Label == "GPT-5.4 Synth" && m.DefaultEffort == "high" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected synthetic Codex cache model in snapshot, got %+v", codexAgent.Models)
	}
}
