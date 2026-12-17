package agent

import "testing"

func TestIsAutoApproveMode(t *testing.T) {
	cases := []struct {
		name string
		prov Provider
		mode PermissionMode
		want bool
	}{
		{name: "empty mode never auto-approves claude", prov: ProviderClaude, mode: "", want: false},
		{name: "empty mode never auto-approves codex", prov: ProviderCodex, mode: "", want: false},
		{name: "claude auto", prov: ProviderClaude, mode: ModeClaudeAuto, want: true},
		{name: "claude bypass", prov: ProviderClaude, mode: ModeClaudeBypass, want: true},
		{name: "claude manual", prov: ProviderClaude, mode: ModeClaudeManual, want: false},
		{name: "claude accept edits", prov: ProviderClaude, mode: ModeClaudeAcceptEdits, want: false},
		{name: "claude plan", prov: ProviderClaude, mode: ModeClaudePlan, want: false},
		{name: "codex approve-for-me", prov: ProviderCodex, mode: ModeCodexApproveForMe, want: true},
		{name: "codex bypass", prov: ProviderCodex, mode: ModeCodexBypass, want: true},
		{name: "codex workspace-write", prov: ProviderCodex, mode: ModeCodexWorkspaceWrite, want: false},
		{name: "codex danger-full-access still prompts user", prov: ProviderCodex, mode: ModeCodexFullAccess, want: false},
		{name: "codex read-only", prov: ProviderCodex, mode: ModeCodexReadOnly, want: false},
		{name: "agy auto", prov: ProviderAntigravity, mode: ModeAgyAuto, want: true},
		{name: "agy bypass", prov: ProviderAntigravity, mode: ModeAgyBypass, want: true},
		{name: "agy accept-edits", prov: ProviderAntigravity, mode: ModeAgyAcceptEdits, want: false},
		{name: "opencode allow-all", prov: ProviderOpenCode, mode: ModeOpenCodeAllowAll, want: true},
		{name: "opencode-auto custom agent", prov: ProviderOpenCode, mode: "opencode-auto:custom", want: true},
		{name: "opencode custom agent named yolo must not auto-approve", prov: ProviderOpenCode, mode: "opencode:yolo", want: false},
		{name: "opencode custom agent named allow-all must not auto-approve", prov: ProviderOpenCode, mode: "opencode:allow-all", want: false},
		{name: "opencode build", prov: ProviderOpenCode, mode: ModeOpenCodeBuild, want: false},
		{name: "opencode plan", prov: ProviderOpenCode, mode: ModeOpenCodePlan, want: false},
		{name: "mimocode custom agent named yolo must not auto-approve", prov: ProviderMiMoCode, mode: "mimocode:yolo", want: false},
		{name: "hermes yolo", prov: ProviderHermes, mode: ModeHermesYolo, want: true},
		{name: "hermes default", prov: ProviderHermes, mode: ModeHermesDefault, want: false},
		{name: "hermes accept_edits", prov: ProviderHermes, mode: ModeHermesAcceptEdits, want: false},
		{name: "zcode yolo", prov: ProviderZCode, mode: ModeZCodeYolo, want: true},
		{name: "zcode build", prov: ProviderZCode, mode: ModeZCodeBuild, want: true},
		{name: "zcode guarded", prov: ProviderZCode, mode: ModeZCodeGuarded, want: false},
		{name: "zcode edit", prov: ProviderZCode, mode: ModeZCodeEdit, want: false},
		{name: "kimi never-ask", prov: ProviderKimi, mode: ModeKimiNeverAsk, want: true},
		{name: "kimi yolo", prov: ProviderKimi, mode: ModeKimiYolo, want: true},
		{name: "kimi default", prov: ProviderKimi, mode: ModeKimiDefault, want: false},
		{name: "droid auto-high", prov: ProviderDroid, mode: ModeDroidAutoHigh, want: true},
		{name: "droid auto-medium", prov: ProviderDroid, mode: ModeDroidAutoMedium, want: true},
		{name: "droid auto-low", prov: ProviderDroid, mode: ModeDroidAutoLow, want: false},
		{name: "droid normal", prov: ProviderDroid, mode: ModeDroidNormal, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsAutoApproveMode(tc.prov, tc.mode); got != tc.want {
				t.Fatalf("IsAutoApproveMode(%q, %q) = %v, want %v", tc.prov, tc.mode, got, tc.want)
			}
		})
	}
}
