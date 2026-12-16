package agent

import (
	"context"
	"encoding/json"
	"fmt"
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

func (r acpSessionResult) openCodeModes() []PermissionOption {
	mode := r.configOptionByCategory("mode")
	current := firstNonEmpty(string(r.reportedMode), mode.value(), string(r.Modes.CurrentModeID))
	options := mode.allOptions()
	if len(options) == 0 {
		options = r.Modes.AvailableModes
	}
	var choices []PermissionOption
	seen := make(map[string]bool)
	for _, opt := range options {
		id := firstNonEmpty(opt.Value, opt.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		choices = append(choices, PermissionOption{
			ID: PermissionMode(id), Current: id == current, Label: firstNonEmpty(opt.Name, opt.Label, id),
			Description: opt.Description, FlagHint: id,
		})
	}
	return choices
}

// OpenCode lists models with a separate CLI command. Only probe ACP when the
// workspace's agent picker needs the session-specific catalog.
func FetchOpenCodeModes(ctx context.Context, bin, cwd string) ([]PermissionOption, error) {
	req := RunRequest{Provider: ProviderOpenCode, WorktreePath: cwd}
	cmd, err := newCLIProcess(req, bin, buildOpenCodeACPArgs(req), nil)
	if err != nil {
		return nil, err
	}
	return withModelProbe(ctx, cmd, func(rpc modelProbeRPC) ([]PermissionOption, error) {
		if _, err := rpc.initialize(map[string]any{}); err != nil {
			return nil, err
		}
		raw, err := rpc.newSession(cwd)
		if err != nil {
			return nil, err
		}
		var session acpSessionResult
		if err := json.Unmarshal(raw, &session); err != nil {
			return nil, err
		}
		return session.openCodeModes(), nil
	})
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
		Label:        "opencode acp",
		ProviderName: "OpenCode",
		Args:         args,
		ExtraEnv:     buildOpenCodeACPEnv(req),
		ModeID:       mode,
		ModePerTurn:  mode == "plan",
		ResolveMode: func(session acpSessionResult, desired string) string {
			modes := session.openCodeModes()
			if len(modes) == 0 {
				return desired
			}
			for _, mode := range modes {
				if string(mode.ID) == desired {
					return desired
				}
			}
			if desired != "plan" && onEvent != nil {
				onEvent(Event{Kind: EventLog, Text: fmt.Sprintf("opencode acp: mode %q unavailable, keeping current session mode", desired)})
			}
			return ""
		},
		FormatToolCall: formatToolCall,
	}, req, onEvent)
}
