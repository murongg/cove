package bots

import (
	"testing"

	"cove/internal/agent"
)

func TestAutoAllowsApprovals(t *testing.T) {
	nonClaude := []agent.Provider{
		agent.ProviderCodex,
		agent.ProviderOpenCode,
		agent.ProviderHermes,
		agent.ProviderZCode,
		agent.ProviderDroid,
		agent.ProviderKimi,
		agent.ProviderAntigravity,
		agent.ProviderMiMoCode,
		agent.ProviderPi,
	}

	for _, prov := range nonClaude {
		for _, raw := range []string{"Full access", "Approve for me"} {
			mode := ParsePermissionMode(prov, raw)
			if !AutoAllowsApprovals(raw, prov, mode) {
				t.Errorf("AutoAllowsApprovals(%q, %q, %q) = false, want true", raw, prov, mode)
			}
		}
		for _, raw := range []string{"Ask for approval", "Accept edits", ""} {
			mode := ParsePermissionMode(prov, raw)
			if AutoAllowsApprovals(raw, prov, mode) {
				t.Errorf("AutoAllowsApprovals(%q, %q, %q) = true, want false", raw, prov, mode)
			}
		}
	}

	// Custom workspace agent names must never escalate into auto-approval.
	for _, raw := range []string{"opencode:yolo", "opencode:allow-all", "yolo", "plan", "build"} {
		mode := ParsePermissionMode(agent.ProviderOpenCode, raw)
		if AutoAllowsApprovals(raw, agent.ProviderOpenCode, mode) {
			t.Errorf("OpenCode %q (parsed %q) must not auto-allow approvals", raw, mode)
		}
	}
	if AutoAllowsApprovals("mimocode:yolo", agent.ProviderMiMoCode, ParsePermissionMode(agent.ProviderMiMoCode, "mimocode:yolo")) {
		t.Error("MiMoCode custom agent must not auto-allow approvals")
	}

	// Explicit provider-native auto-approve modes still auto-allow when raw is omitted.
	if !AutoAllowsApprovals("", agent.ProviderOpenCode, agent.ModeOpenCodeAllowAll) {
		t.Error("ModeOpenCodeAllowAll should auto-allow")
	}
	if !AutoAllowsApprovals("", agent.ProviderOpenCode, "opencode-auto:custom") {
		t.Error("opencode-auto:* should auto-allow")
	}
	if !AutoAllowsApprovals("", agent.ProviderCodex, agent.ModeCodexBypass) {
		t.Error("ModeCodexBypass should auto-allow")
	}
}
