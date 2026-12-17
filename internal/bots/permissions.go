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

// AutoAllowsApprovals reports whether a Bot's configured permission mode and
// normalized provider mode permit automatically approving tool calls.
//
// Canonical Bot guardrails ("Full access", "Approve for me", "Accept edits",
// "Ask for approval") take precedence so providers whose native modes collapse
// multiple guardrails (e.g. Kimi mapping Accept edits to ModeKimiYolo, or
// OpenCode/Hermes/Pi collapsing Approve for me / Full access to default modes)
// still honor the Bot's configured guardrail without escalating custom agent
// names such as "opencode:yolo".
func AutoAllowsApprovals(raw string, prov agent.Provider, mode agent.PermissionMode) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "full access", "approve for me":
		return true
	case "ask for approval", "accept edits":
		return false
	default:
		return agent.IsAutoApproveMode(prov, mode)
	}
}
