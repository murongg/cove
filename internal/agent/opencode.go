package agent

import "context"

const openCodeAllowAllPermission = `{"*":"allow"}`

func buildOpenCodeACPArgs(_ RunRequest) []string {
	return []string{"acp"}
}

func buildOpenCodeACPEnv(req RunRequest) []string {
	if NormalizePermissionMode(ProviderOpenCode, req.Mode) == ModeOpenCodeAllowAll {
		return []string{"OPENCODE_PERMISSION=" + openCodeAllowAllPermission}
	}
	return nil
}

func openCodeACPModeID(req RunRequest) string {
	if NormalizePermissionMode(ProviderOpenCode, req.Mode) == ModeOpenCodePlan {
		return "plan"
	}
	return "build"
}

// startOpenCodeACP runs OpenCode over its official Agent Client Protocol
// (`opencode acp`) JSON-RPC 2.0 stdio transport so Cove streams responses,
// tool calls, plan steps, and interactive permission approvals natively.
func startOpenCodeACP(ctx context.Context, binPath string, req RunRequest, onEvent func(Event)) (*RunHandle, error) {
	return startOpenCodeACPWithArgs(ctx, binPath, buildOpenCodeACPArgs(req), req, onEvent)
}

func startOpenCodeACPWithArgs(
	ctx context.Context,
	binPath string,
	args []string,
	req RunRequest,
	onEvent func(Event),
) (*RunHandle, error) {
	return startACP(ctx, binPath, acpConfig{
		Label:          "opencode acp",
		ProviderName:   "OpenCode",
		Args:           args,
		ExtraEnv:       buildOpenCodeACPEnv(req),
		ModeID:         openCodeACPModeID(req),
		FormatToolCall: formatToolCall,
	}, req, onEvent)
}
