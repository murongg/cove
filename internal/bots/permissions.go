package bots

import (
	"strings"

	"cove/internal/agent"
)

// ParsePermissionMode also accepts legacy labels persisted by the global Bot defaults.
func ParsePermissionMode(prov agent.Provider, raw string) agent.PermissionMode {
	raw = strings.TrimSpace(raw)
	if agent.UsesWorkspaceModes(prov) && (raw == "plan" || raw == "build" || strings.HasPrefix(raw, string(prov)+":")) {
		return agent.NormalizePermissionMode(prov, agent.PermissionMode(raw))
	}
	switch strings.ToLower(raw) {
	case "accept edits":
		return agent.NormalizePermissionMode(prov, agent.ModeClaudeAcceptEdits)
	case "approve for me":
		return agent.NormalizePermissionMode(prov, agent.ModeAuto)
	case "full access":
		return agent.NormalizePermissionMode(prov, agent.ModeClaudeBypass)
	default:
		return agent.NormalizePermissionMode(prov, agent.ModeAsk)
	}
}
