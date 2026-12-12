package agent

import (
	"context"
	"fmt"
	"os"
)

// UsesWorkspaceModels reports whether model discovery depends on the session directory.
func UsesWorkspaceModels(p Provider) bool {
	switch p {
	case ProviderClaude, ProviderCodex, ProviderOpenCode, ProviderMiMoCode, ProviderCodeBuddy, ProviderOhMyPi, ProviderCursor, ProviderGrok,
		ProviderKimi, ProviderDSH, ProviderDroid:
		return true
	}
	return false
}

// FetchWorkspaceModels uses the same directory and local executable as a session.
// An empty workDir is used for the provider-wide catalog and quick chats.
func FetchWorkspaceModels(ctx context.Context, p Provider, bin, workDir string) ([]ModelChoice, error) {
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
		models, err := fetchCodexAppServerModels(ctx, bin, workDir)
		if err == nil && len(models) > 0 {
			return models, nil
		}
		return FetchCodexModels()
	case ProviderOpenCode:
		return fetchCLIModels(ctx, p, bin, workDir, standardEfforts(false))
	case ProviderMiMoCode:
		return fetchCLIModels(ctx, p, bin, workDir, nil)
	case ProviderCodeBuddy, ProviderOhMyPi, ProviderCursor, ProviderGrok:
		return fetchACPCLIModels(ctx, p, bin, workDir)
	case ProviderKimi:
		return fetchKimiModels(ctx, bin, workDir)
	case ProviderDSH:
		return fetchDSHModels(ctx, bin, workDir)
	case ProviderDroid:
		return fetchDroidModels(ctx, bin, workDir)
	}
	return nil, fmt.Errorf("workspace model discovery is unavailable for %s", p)
}
