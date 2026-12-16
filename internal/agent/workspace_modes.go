package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

const miMoAgentPrefix = "mimocode:"

func UsesWorkspaceModes(p Provider) bool {
	return p == ProviderOpenCode || p == ProviderMiMoCode
}

// WorkspaceMode keeps server-supplied IDs separate from permission aliases.
func WorkspaceMode(p Provider, id string, allowAll bool) PermissionMode {
	if p == ProviderOpenCode {
		return OpenCodeMode(id, allowAll)
	}
	if p == ProviderMiMoCode && id != "build" && id != "plan" {
		return PermissionMode(miMoAgentPrefix + id)
	}
	return PermissionMode(id)
}

func WorkspaceSelection(p Provider, mode PermissionMode) (id string, allowAll bool) {
	if p == ProviderOpenCode {
		return OpenCodeSelection(mode)
	}
	return strings.TrimPrefix(string(NormalizePermissionMode(p, mode)), miMoAgentPrefix), false
}

func (r acpSessionResult) workspaceModes() []PermissionOption {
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

// FetchWorkspaceModes probes the same workspace the agent will run in.
func FetchWorkspaceModes(ctx context.Context, provider Provider, bin, cwd string) ([]PermissionOption, error) {
	req := RunRequest{Provider: provider, WorktreePath: cwd}
	cmd, err := newCLIProcess(req, bin, []string{"acp"}, nil)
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
		return session.workspaceModes(), nil
	})
}

func workspaceModeResolver(label string, onEvent func(Event)) func(acpSessionResult, string) string {
	return func(session acpSessionResult, desired string) string {
		modes := session.workspaceModes()
		if len(modes) == 0 {
			return desired
		}
		for _, mode := range modes {
			if string(mode.ID) == desired {
				return desired
			}
		}
		if desired != "plan" && onEvent != nil {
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
