package agent

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// AuthModeGeminiAPIKey selects Antigravity's native Gemini Developer API key
// ACP authentication method (`authenticate` with `methodId: "gemini-api-key"`).
const AuthModeGeminiAPIKey = "gemini-api-key"

// AuthModeOAuthPersonal selects Antigravity's Google account OAuth
// authentication method (`authenticate` with `methodId: "oauth-personal"`).
const AuthModeOAuthPersonal = "oauth-personal"

func acpAdvertisesAuthMethod(raw json.RawMessage, methodID string) (advertised bool, hasList bool) {
	type authMethod struct {
		ID string `json:"id"`
	}
	var init struct {
		AuthMethods []authMethod `json:"authMethods"`
	}
	_ = json.Unmarshal(raw, &init)
	if len(init.AuthMethods) == 0 {
		return false, false
	}
	return slices.Contains(init.AuthMethods, authMethod{ID: methodID}), true
}

func antigravityAuthMethod(raw json.RawMessage, authMode, apiKey string) (string, error) {
	mode := strings.TrimSpace(authMode)
	switch {
	case strings.EqualFold(mode, AuthModeGeminiAPIKey):
		if strings.TrimSpace(apiKey) == "" {
			return "", errors.New("Gemini API key mode is enabled for Antigravity, but no API key is configured")
		}
		if advertised, hasList := acpAdvertisesAuthMethod(raw, AuthModeGeminiAPIKey); hasList && !advertised {
			return "", errors.New("Antigravity CLI does not advertise gemini-api-key authentication")
		}
		return AuthModeGeminiAPIKey, nil
	case strings.EqualFold(mode, AuthModeOAuthPersonal):
		if advertised, hasList := acpAdvertisesAuthMethod(raw, AuthModeOAuthPersonal); hasList && !advertised {
			return "", nil
		}
		return AuthModeOAuthPersonal, nil
	default:
		return "", nil
	}
}

func antigravityFallbackAuthMethod(raw json.RawMessage, authMode string) string {
	if strings.TrimSpace(authMode) != "" {
		return ""
	}
	if advertised, hasList := acpAdvertisesAuthMethod(raw, AuthModeOAuthPersonal); hasList && advertised {
		return AuthModeOAuthPersonal
	}
	return ""
}

func isACPAuthRequiredError(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToLower(err.Error()), "authentication required")
}

func buildAntigravityACPArgs(req RunRequest) []string {
	args := []string{"acp"}
	if NormalizePermissionMode(ProviderAntigravity, req.Mode) == ModeAgyBypass {
		args = append(args, "--dangerously-skip-permissions")
	}
	for _, dir := range req.AddDirs {
		if d := strings.TrimSpace(dir); d != "" {
			args = append(args, "--add-dir", d)
		}
	}
	return args
}

func antigravityACPModeID(req RunRequest) string {
	normMode := NormalizePermissionMode(ProviderAntigravity, req.Mode)
	if normMode == ModeAgyBypass {
		return ""
	}
	switch normMode {
	case ModeAgyPlan:
		return "plan"
	case ModeAgyAcceptEdits:
		return "accept-edits"
	default:
		return "auto"
	}
}

// startAntigravityACP runs Antigravity over its official Agent Client Protocol
// (`agy acp`) JSON-RPC 2.0 stdio transport instead of one-way headless `-p`.
// Using ACP gives Cove a live bidirectional channel for `session/request_permission`
// so commands like `gh pr create` or `git push` surface Cove's native ApprovalCard
// rather than stalling until the backend times out.
func startAntigravityACP(ctx context.Context, binPath string, req RunRequest, onEvent func(Event)) (*RunHandle, error) {
	return startAntigravityACPWithPool(ctx, nil, binPath, req, onEvent)
}

func startAntigravityACPWithPool(ctx context.Context, pool *acpSessionPool, binPath string, req RunRequest, onEvent func(Event)) (*RunHandle, error) {
	return startAntigravityACPWithArgsAndPool(ctx, pool, binPath, buildAntigravityACPArgs(req), req, onEvent)
}

func startAntigravityACPWithArgs(
	ctx context.Context,
	binPath string,
	args []string,
	req RunRequest,
	onEvent func(Event),
) (*RunHandle, error) {
	return startAntigravityACPWithArgsAndPool(ctx, nil, binPath, args, req, onEvent)
}

func startAntigravityACPWithArgsAndPool(
	ctx context.Context,
	pool *acpSessionPool,
	binPath string,
	args []string,
	req RunRequest,
	onEvent func(Event),
) (*RunHandle, error) {
	mode := antigravityACPModeID(req)
	return startACPWithPool(ctx, pool, binPath, acpConfig{
		Label:        "agy acp",
		ProviderName: "Antigravity",
		Args:         args,
		ModeID:       mode,
		ModePerTurn:  mode == "plan",
		AuthMethod: func(raw json.RawMessage) (string, error) {
			return antigravityAuthMethod(raw, req.AuthMode, req.getenv("GEMINI_API_KEY"))
		},
		FallbackAuthMethod: func(raw json.RawMessage) string {
			return antigravityFallbackAuthMethod(raw, req.AuthMode)
		},
		ResolveMode:    resolveACPMode("agy acp", req, onEvent),
		FormatToolCall: formatAgyToolCall,
		PreTurnHook: func(sessionID string) any {
			return maxAgyTranscriptStep(sessionID)
		},
		FallbackThinking: func(sessionID string, preState any) []string {
			if preStep, ok := preState.(int); ok {
				return readAgyThinkingSince(sessionID, preStep)
			}
			return nil
		},
	}, req, onEvent)
}
