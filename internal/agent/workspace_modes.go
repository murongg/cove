package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

const miMoAgentPrefix = "mimocode:"

func UsesWorkspaceModes(p Provider) bool {
	switch p {
	case ProviderOpenCode, ProviderMiMoCode, ProviderCopilot, ProviderQwen, ProviderKiro, ProviderCline:
		return true
	default:
		return false
	}
}

// WorkspaceMode keeps server-supplied IDs separate from permission aliases.
func WorkspaceMode(p Provider, id string, allowAll bool) PermissionMode {
	if p == ProviderOpenCode {
		return OpenCodeMode(id, allowAll)
	}
	if p == ProviderMiMoCode {
		if id != "build" && id != "plan" {
			return PermissionMode(miMoAgentPrefix + id)
		}
		return PermissionMode(id)
	}
	if UsesWorkspaceModes(p) {
		if id == "" {
			return ModeAsk
		}
		if id == string(ModePlan) {
			return ModePlan
		}
		// Namespace server-supplied IDs (including e.g. "ask" or "default") so
		// bare ModeAsk remains unambiguously "keep CLI default".
		return PermissionMode(string(p) + ":" + id)
	}
	return PermissionMode(id)
}

func WorkspaceSelection(p Provider, mode PermissionMode) (id string, allowAll bool) {
	if p == ProviderOpenCode {
		return OpenCodeSelection(mode)
	}
	norm := NormalizePermissionMode(p, mode)
	if p == ProviderMiMoCode {
		return strings.TrimPrefix(string(norm), miMoAgentPrefix), false
	}
	if UsesWorkspaceModes(p) {
		if norm == ModeAsk {
			return "", false
		}
		return strings.TrimPrefix(string(norm), string(p)+":"), false
	}
	return string(norm), false
}

func (r acpSessionResult) workspaceModes() []PermissionOption {
	mode := r.configOptionByCategory("mode")
	current := r.activeMode()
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

// FetchWorkspaceModes probes the same workspace the agent will run in.
func FetchWorkspaceModes(ctx context.Context, provider Provider, bin, cwd string) ([]PermissionOption, error) {
	req := RunRequest{Provider: provider, WorktreePath: cwd}
	args := []string{"acp"}
	var extraEnv []string
	var authMethod func(json.RawMessage) (string, error)
	if supportsACPCLISessions(provider) {
		cfg := acpCLIConfig(req)
		if len(cfg.Args) > 0 {
			args = cfg.Args
		}
		extraEnv = cfg.ExtraEnv
		authMethod = cfg.AuthMethod
	}
	cmd, err := newCLIProcess(req, bin, args, extraEnv)
	if err != nil {
		return nil, err
	}
	return withModelProbe(ctx, cmd, func(rpc modelProbeRPC) ([]PermissionOption, error) {
		init, err := rpc.initialize(map[string]any{})
		if err != nil {
			return nil, err
		}
		if authMethod != nil {
			method, err := authMethod(init)
			if err != nil {
				return nil, err
			}
			if method != "" {
				if _, err := rpc.call("authenticate", map[string]any{
					"methodId": method,
					"_meta":    map[string]bool{"headless": true},
				}); err != nil {
					return nil, err
				}
			}
		}
		raw, err := rpc.newSession(cwd)
		if err != nil {
			return nil, err
		}
		var session acpSessionResult
		if err := json.Unmarshal(raw, &session); err != nil {
			return nil, err
		}
		return session.workspaceModes(), nil
	})
}

func workspaceModeResolver(label string, onEvent func(Event)) func(acpSessionResult, string) string {
	return func(session acpSessionResult, desired string) string {
		if desired == "" {
			return ""
		}
		modes := session.workspaceModes()
		if len(modes) == 0 {
			return desired
		}
		for _, mode := range modes {
			if string(mode.ID) == desired {
				return string(mode.ID)
			}
		}
		for _, mode := range modes {
			if strings.EqualFold(string(mode.ID), desired) {
				return string(mode.ID)
			}
		}
		if !strings.EqualFold(desired, string(ModePlan)) && onEvent != nil {
			onEvent(Event{Kind: EventLog, Text: fmt.Sprintf("%s: mode %q unavailable, keeping current session mode", label, desired)})
		}
		return ""
	}
}

// WorkspacePermissions encodes agent IDs before exposing them to clients that
// send the selected permission back verbatim. Only a distinct override may grant access.
func WorkspacePermissions(p Provider, modes []PermissionOption) []PermissionOption {
	if !UsesWorkspaceModes(p) || len(modes) == 0 {
		return nil
	}
	choices := make([]PermissionOption, 0, len(modes)+1)
	for _, mode := range modes {
		mode.ID = WorkspaceMode(p, string(mode.ID), false)
		choices = append(choices, mode)
	}
	if p == ProviderOpenCode {
		choices = append(choices, PermissionOptionFor(p, ModeOpenCodeAllowAll))
	}
	return choices
}
