package agent

import (
	"context"
	"strings"
)

const openCodeAllowAllPermission = `{"*":"allow"}`

func buildOpenCodeACPArgs(_ RunRequest) []string {
	return []string{"acp"}
}

// Namespace server IDs in saved preferences so names such as "yolo" and
// "allow-all" can never activate Cove's local permission override.
const (
	openCodeAgentPrefix = "opencode:"
	openCodeAutoPrefix  = "opencode-auto:"
)

func OpenCodeMode(id string, allowAll bool) PermissionMode {
	if allowAll {
		if id == "build" {
			return ModeOpenCodeAllowAll
		}
		return PermissionMode(openCodeAutoPrefix + id)
	}
	if id == "build" || id == "plan" {
		return PermissionMode(id)
	}
	return PermissionMode(openCodeAgentPrefix + id)
}

func OpenCodeSelection(mode PermissionMode) (id string, allowAll bool) {
	mode = NormalizePermissionMode(ProviderOpenCode, mode)
	if mode == ModeOpenCodeAllowAll {
		return "build", true
	}
	if id, ok := strings.CutPrefix(string(mode), openCodeAutoPrefix); ok {
		return id, true
	}
	return strings.TrimPrefix(string(mode), openCodeAgentPrefix), false
}

func buildOpenCodeACPEnv(req RunRequest) []string {
	if _, allow := OpenCodeSelection(req.Mode); allow {
		return []string{"OPENCODE_PERMISSION=" + openCodeAllowAllPermission}
	}
	return nil
}

func openCodeACPModeID(req RunRequest) string {
	id, _ := OpenCodeSelection(req.Mode)
	return id
}

func FetchOpenCodeModes(ctx context.Context, bin, cwd string) ([]PermissionOption, error) {
	return FetchWorkspaceModes(ctx, ProviderOpenCode, bin, cwd)
}

// startOpenCodeACP runs OpenCode over its official Agent Client Protocol
// (`opencode acp`) JSON-RPC 2.0 stdio transport so Cove streams responses,
// tool calls, plan steps, and interactive permission approvals natively.
func startOpenCodeACP(ctx context.Context, binPath string, req RunRequest, onEvent func(Event)) (*RunHandle, error) {
	return startOpenCodeACPWithPool(ctx, nil, binPath, req, onEvent)
}

func startOpenCodeACPWithPool(ctx context.Context, pool *acpSessionPool, binPath string, req RunRequest, onEvent func(Event)) (*RunHandle, error) {
	return startOpenCodeACPWithArgsAndPool(ctx, pool, binPath, buildOpenCodeACPArgs(req), req, onEvent)
}

func startOpenCodeACPWithArgs(
	ctx context.Context,
	binPath string,
	args []string,
	req RunRequest,
	onEvent func(Event),
) (*RunHandle, error) {
	return startOpenCodeACPWithArgsAndPool(ctx, nil, binPath, args, req, onEvent)
}

func startOpenCodeACPWithArgsAndPool(
	ctx context.Context,
	pool *acpSessionPool,
	binPath string,
	args []string,
	req RunRequest,
	onEvent func(Event),
) (*RunHandle, error) {
	mode := openCodeACPModeID(req)
	return startACPWithPool(ctx, pool, binPath, acpConfig{
		Label:          "opencode acp",
		ProviderName:   "OpenCode",
		Args:           args,
		ExtraEnv:       buildOpenCodeACPEnv(req),
		ModeID:         mode,
		ModePerTurn:    mode == "plan",
		ResolveMode:    workspaceModeResolver("opencode acp", onEvent),
		FormatToolCall: formatToolCall,
	}, req, onEvent)
}
