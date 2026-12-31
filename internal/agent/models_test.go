package agent

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestParseClaudeSettingsModelPicker(t *testing.T) {
	t.Run("options-only-with-labels-descriptions-and-behavesAs", func(t *testing.T) {
		raw := []byte(`{
			"modelPicker": {
				"replaceBuiltInOptions": true,
				"options": [
					{"model": "   ", "label": "Ignored"},
					{"model": "proxy/alpha-v1", "label": "Alpha v1", "description": "Fast everyday model", "behavesAs": "sonnet"},
					{"model": "proxy/mini-v1", "label": "Mini v1", "description": "Lightweight helper", "behavesAs": "haiku"},
					{"model": "proxy/raw-only", "label": "  ", "description": "Fallback label"},
					{"model": "proxy/alpha-v1", "label": "Duplicate Alpha", "description": "Should be ignored"}
				]
			}
		}`)

		got := ParseClaudeSettingsModels(raw)
		if len(got) != 3 {
			t.Fatalf("len = %d, want 3: %+v", len(got), got)
		}
		if got[0].ID != "proxy/alpha-v1" || got[0].Label != "Alpha v1" || got[0].Description != "Fast everyday model" {
			t.Fatalf("got[0] = %+v", got[0])
		}
		if !hasEffortLevel(got[0].Efforts, "max") {
			t.Fatalf("sonnet-behaving option should include max effort, got %+v", got[0].Efforts)
		}
		if got[1].ID != "proxy/mini-v1" || got[1].Label != "Mini v1" || got[1].Description != "Lightweight helper" {
			t.Fatalf("got[1] = %+v", got[1])
		}
		if hasEffortLevel(got[1].Efforts, "max") || hasEffortLevel(got[1].Efforts, "xhigh") || len(got[1].Efforts) != 3 {
			t.Fatalf("haiku-behaving option should use standard low/medium/high efforts, got %+v", got[1].Efforts)
		}
		if got[2].ID != "proxy/raw-only" || got[2].Label != "proxy/raw-only" || got[2].Description != "Fallback label" {
			t.Fatalf("got[2] = %+v", got[2])
		}
	})

	t.Run("deduplicates-against-model-env-and-availableModels-preserving-metadata-and-order", func(t *testing.T) {
		raw := []byte(`{
			"model": "proxy/beta-v2",
			"env": {
				"ANTHROPIC_MODEL": "proxy/alpha-v1",
				"ANTHROPIC_DEFAULT_OPUS_MODEL": "proxy/beta-v2",
				"ANTHROPIC_DEFAULT_SONNET_MODEL": "proxy/alpha-v1",
				"ANTHROPIC_DEFAULT_HAIKU_MODEL": "proxy/env-only"
			},
			"availableModels": ["proxy/beta-v2", "proxy/avail-only"],
			"modelPicker": {
				"options": [
					{"model": "proxy/alpha-v1", "label": "Alpha v1", "description": "First in picker"},
					{"model": "proxy/beta-v2", "label": "Beta v2", "description": "Second in picker"}
				]
			}
		}`)

		got := ParseClaudeSettingsModels(raw)
		wantIDs := []string{"proxy/alpha-v1", "proxy/beta-v2", "proxy/env-only", "proxy/avail-only"}
		if ids := modelChoiceIDs(got); !slices.Equal(ids, wantIDs) {
			t.Fatalf("ids = %v, want %v (full: %+v)", ids, wantIDs, got)
		}
		if got[0].Label != "Alpha v1" || got[0].Description != "First in picker" {
			t.Fatalf("alpha lost metadata: %+v", got[0])
		}
		if got[1].Label != "Beta v2" || got[1].Description != "Second in picker" {
			t.Fatalf("beta lost metadata: %+v", got[1])
		}
		if got[2].Label != "proxy/env-only" || got[3].Label != "proxy/avail-only" {
			t.Fatalf("extra raw models = %+v", got[2:])
		}
	})

	t.Run("preserves-builtin-alias-when-configured-in-modelPicker", func(t *testing.T) {
		raw := []byte(`{
			"modelPicker": {
				"options": [
					{"model": "sonnet", "label": "Workspace Sonnet", "description": "Curated default"}
				]
			}
		}`)

		got := ParseClaudeSettingsModels(raw)
		if len(got) != 1 || got[0].ID != "sonnet" || got[0].Label != "Workspace Sonnet" || got[0].Description != "Curated default" {
			t.Fatalf("got = %+v", got)
		}
	})
}

func TestFetchClaudeModelsModelPicker(t *testing.T) {
	writeJSON := func(t *testing.T, path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("replaceBuiltInOptions-true-omits-builtins-and-keeps-default", func(t *testing.T) {
		cfgDir := t.TempDir()
		t.Setenv("CLAUDE_CONFIG_DIR", cfgDir)
		writeJSON(t, filepath.Join(cfgDir, "settings.json"), `{
			"model": "proxy/beta",
			"modelPicker": {
				"replaceBuiltInOptions": true,
				"options": [
					{"model": "proxy/alpha", "label": "Alpha", "description": "Fast tier"},
					{"model": "proxy/beta", "label": "Beta", "description": "Reasoning tier"}
				]
			}
		}`)

		got, err := fetchClaudeModels("")
		if err != nil {
			t.Fatalf("fetchClaudeModels: %v", err)
		}
		wantIDs := []string{"", "proxy/alpha", "proxy/beta"}
		if ids := modelChoiceIDs(got); !slices.Equal(ids, wantIDs) {
			t.Fatalf("ids = %v, want %v", ids, wantIDs)
		}
		if got[1].Label != "Alpha" || got[1].Description != "Fast tier" || got[2].Label != "Beta" || got[2].Description != "Reasoning tier" {
			t.Fatalf("unexpected choices: %+v", got)
		}
	})

	t.Run("replaceBuiltInOptions-true-empty-options-returns-only-default", func(t *testing.T) {
		cfgDir := t.TempDir()
		t.Setenv("CLAUDE_CONFIG_DIR", cfgDir)
		writeJSON(t, filepath.Join(cfgDir, "settings.json"), `{
			"modelPicker": {
				"replaceBuiltInOptions": true,
				"options": []
			}
		}`)

		got, err := fetchClaudeModels("")
		if err != nil {
			t.Fatalf("fetchClaudeModels: %v", err)
		}
		if ids := modelChoiceIDs(got); !slices.Equal(ids, []string{""}) {
			t.Fatalf("ids = %v, want only default", ids)
		}
	})

	t.Run("replaceBuiltInOptions-false-appends-builtins-and-dedupes-overridden-alias", func(t *testing.T) {
		cfgDir := t.TempDir()
		t.Setenv("CLAUDE_CONFIG_DIR", cfgDir)
		writeJSON(t, filepath.Join(cfgDir, "settings.json"), `{
			"modelPicker": {
				"replaceBuiltInOptions": false,
				"options": [
					{"model": "proxy/alpha", "label": "Alpha", "description": "Custom endpoint"},
					{"model": "Sonnet", "label": "Team Sonnet", "description": "Pinned team alias"}
				]
			}
		}`)

		got, err := fetchClaudeModels("")
		if err != nil {
			t.Fatalf("fetchClaudeModels: %v", err)
		}
		wantIDs := []string{"", "proxy/alpha", "Sonnet", "opus", "fable", "haiku"}
		if ids := modelChoiceIDs(got); !slices.Equal(ids, wantIDs) {
			t.Fatalf("ids = %v, want %v", ids, wantIDs)
		}
		if got[2].Label != "Team Sonnet" || got[2].Description != "Pinned team alias" {
			t.Fatalf("overridden alias = %+v", got[2])
		}
	})

	t.Run("replaceBuiltInOptions-true-keeps-explicit-builtin-alias", func(t *testing.T) {
		cfgDir := t.TempDir()
		t.Setenv("CLAUDE_CONFIG_DIR", cfgDir)
		writeJSON(t, filepath.Join(cfgDir, "settings.json"), `{
			"modelPicker": {
				"replaceBuiltInOptions": true,
				"options": [
					{"model": "sonnet", "label": "Approved Sonnet", "description": "Only built-in allowed"}
				]
			}
		}`)

		got, err := fetchClaudeModels("")
		if err != nil {
			t.Fatalf("fetchClaudeModels: %v", err)
		}
		wantIDs := []string{"", "sonnet"}
		if ids := modelChoiceIDs(got); !slices.Equal(ids, wantIDs) {
			t.Fatalf("ids = %v, want %v", ids, wantIDs)
		}
		if got[1].Label != "Approved Sonnet" || got[1].Description != "Only built-in allowed" {
			t.Fatalf("choice = %+v", got[1])
		}
	})

	t.Run("multi-scope-precedence-and-metadata-preservation", func(t *testing.T) {
		cfgDir := t.TempDir()
		workDir := t.TempDir()
		t.Setenv("CLAUDE_CONFIG_DIR", cfgDir)

		writeJSON(t, filepath.Join(cfgDir, "settings.json"), `{
			"modelPicker": {
				"replaceBuiltInOptions": true,
				"options": [
					{"model": "proxy/shared", "label": "User Shared", "description": "User desc"},
					{"model": "proxy/user-labeled", "label": "User Labeled", "description": "From user picker"}
				]
			}
		}`)
		writeJSON(t, filepath.Join(workDir, ".claude", "settings.json"), `{
			"model": "proxy/user-labeled",
			"modelPicker": {
				"options": [
					{"model": "proxy/shared", "label": "Project Shared", "description": "Project desc"},
					{"model": "proxy/project-only", "label": "Project Only", "description": "Shared repo model"}
				]
			}
		}`)
		writeJSON(t, filepath.Join(workDir, ".claude", "settings.local.json"), `{
			"model": "proxy/local-raw",
			"modelPicker": {
				"options": [
					{"model": "proxy/shared", "label": "Local Shared", "description": "Local override"}
				]
			}
		}`)

		got, err := fetchClaudeModels(workDir)
		if err != nil {
			t.Fatalf("fetchClaudeModels: %v", err)
		}
		wantIDs := []string{"", "proxy/shared", "proxy/project-only", "proxy/user-labeled", "proxy/local-raw"}
		if ids := modelChoiceIDs(got); !slices.Equal(ids, wantIDs) {
			t.Fatalf("ids = %v, want %v", ids, wantIDs)
		}
		if got[1].Label != "Local Shared" || got[1].Description != "Local override" {
			t.Fatalf("shared = %+v, want Local Shared", got[1])
		}
		if got[3].Label != "User Labeled" || got[3].Description != "From user picker" {
			t.Fatalf("user-labeled was overwritten by project model field: %+v", got[3])
		}
	})

	t.Run("higher-scope-replaceBuiltInOptions-false-overrides-user-true", func(t *testing.T) {
		cfgDir := t.TempDir()
		workDir := t.TempDir()
		t.Setenv("CLAUDE_CONFIG_DIR", cfgDir)

		writeJSON(t, filepath.Join(cfgDir, "settings.json"), `{
			"modelPicker": {
				"replaceBuiltInOptions": true,
				"options": [
					{"model": "proxy/user", "label": "User Model"}
				]
			}
		}`)
		writeJSON(t, filepath.Join(workDir, ".claude", "settings.local.json"), `{
			"modelPicker": {
				"replaceBuiltInOptions": false
			}
		}`)

		got, err := fetchClaudeModels(workDir)
		if err != nil {
			t.Fatalf("fetchClaudeModels: %v", err)
		}
		wantIDs := []string{"", "proxy/user", "opus", "sonnet", "fable", "haiku"}
		if ids := modelChoiceIDs(got); !slices.Equal(ids, wantIDs) {
			t.Fatalf("ids = %v, want %v", ids, wantIDs)
		}
	})

	t.Run("availableModels-filters-modelPicker-while-keeping-labels", func(t *testing.T) {
		cfgDir := t.TempDir()
		t.Setenv("CLAUDE_CONFIG_DIR", cfgDir)
		writeJSON(t, filepath.Join(cfgDir, "settings.json"), `{
			"availableModels": ["proxy/allowed", "claude-sonnet-4-6"],
			"modelPicker": {
				"replaceBuiltInOptions": false,
				"options": [
					{"model": "proxy/allowed", "label": "Allowed Custom", "description": "Permitted"},
					{"model": "proxy/blocked", "label": "Blocked Custom", "description": "Excluded"},
					{"model": "sonnet", "label": "Approved Sonnet", "description": "Matches family"}
				]
			}
		}`)

		got, err := fetchClaudeModels("")
		if err != nil {
			t.Fatalf("fetchClaudeModels: %v", err)
		}
		wantIDs := []string{"", "proxy/allowed", "sonnet", "claude-sonnet-4-6"}
		if ids := modelChoiceIDs(got); !slices.Equal(ids, wantIDs) {
			t.Fatalf("ids = %v, want %v", ids, wantIDs)
		}
		if got[1].Label != "Allowed Custom" || got[1].Description != "Permitted" {
			t.Fatalf("allowed custom = %+v", got[1])
		}
		if got[2].Label != "Approved Sonnet" || got[2].Description != "Matches family" {
			t.Fatalf("approved sonnet = %+v", got[2])
		}
	})
}

func modelChoiceIDs(choices []ModelChoice) []string {
	ids := make([]string, len(choices))
	for i, c := range choices {
		ids[i] = c.ID
	}
	return ids
}

func hasEffortLevel(efforts []EffortOption, level string) bool {
	for _, e := range efforts {
		if e.Level == level {
			return true
		}
	}
	return false
}
