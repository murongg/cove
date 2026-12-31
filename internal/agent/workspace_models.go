package agent

import (
	"context"
	"fmt"
	"os"
)

// UsesWorkspaceModels reports whether model discovery depends on the session directory.
func UsesWorkspaceModels(p Provider) bool {
	switch p {
	case ProviderClaude, ProviderCodex, ProviderOpenCode, ProviderMiMoCode, ProviderGrok,
		ProviderKimi, ProviderDSH, ProviderDroid:
		return true
	}
	return supportsACPCLISessions(p)
}

// FetchWorkspaceModels uses the same directory and local executable as a session.
// An empty workDir is used for the provider-wide catalog and quick chats.
func FetchWorkspaceModels(ctx context.Context, p Provider, bin, workDir string) ([]ModelChoice, error) {
	return FetchWorkspaceModelsForHome(ctx, p, bin, workDir, "")
}

// FetchWorkspaceModelsForHome is like FetchWorkspaceModels, but scopes Codex
// discovery to codexHome when non-empty.
func FetchWorkspaceModelsForHome(ctx context.Context, p Provider, bin, workDir, codexHome string) ([]ModelChoice, error) {
	if p == ProviderClaude {
		models, err := fetchClaudeModels(workDir)
		if len(models) == 0 {
			models = DefaultModels(p)
		}
		if probeClaudeSpeed(ctx, bin, workDir, models) {
			return models, nil
		}
		return models, err
	}
	if workDir == "" {
		workDir, _ = os.UserHomeDir()
	}
	switch p {
	case ProviderCodex:
		models, err := fetchCodexAppServerModelsWithHome(ctx, bin, workDir, codexHome)
		if err == nil && len(models) > 0 {
			return models, nil
		}
		return FetchCodexModelsForHome(codexHome)
	case ProviderOpenCode:
		return fetchCLIModels(ctx, p, bin, workDir, standardEfforts(false))
	case ProviderMiMoCode:
		return fetchCLIModels(ctx, p, bin, workDir, nil)
	case ProviderKimi:
		return fetchKimiModels(ctx, bin, workDir)
	case ProviderDSH:
		return fetchDSHModels(ctx, bin, workDir)
	case ProviderDroid:
		return fetchDroidModels(ctx, bin, workDir)
	}
	if supportsACPCLISessions(p) || p == ProviderGrok {
		return fetchACPCLIModels(ctx, p, bin, workDir)
	}
	return nil, fmt.Errorf("workspace model discovery is unavailable for %s", p)
}
