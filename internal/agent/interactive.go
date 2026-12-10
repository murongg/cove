package agent

import (
	"encoding/json"
	"fmt"
	"strings"
)

// InteractiveSpec holds the resolved binary command and display preview used
// to launch a full-screen interactive CLI TUI inside libghostty-vt.
type InteractiveSpec struct {
	Command []string // Full argv starting with executable path or binary name
	Display string   // Human-readable shell command preview (uses short binary name)
	Env     []string // Optional provider-specific environment overrides
}

// BuildInteractiveCommand constructs the interactive TUI argv for a provider,
// resuming SessionID when available and applying the thread's PermissionMode.
// If resolvePath is true, Command[0] is resolved via exec.LookPath and returns
// an error when the CLI binary is not installed.
func BuildInteractiveCommand(req RunRequest, resolvePath bool) (InteractiveSpec, error) {
	bin := BinaryName(req.Provider)
	execBin := bin
	if resolvePath {
		p, err := ResolveCLI(bin)
		if err != nil {
			return InteractiveSpec{}, err
		}
		execBin = p
	}

	var args []string
	var env []string
	model := strings.TrimSpace(req.Model)
	effort := strings.TrimSpace(req.Effort)
	switch req.Provider {
	case ProviderCodex:
		if req.SessionID != "" {
			args = append(args, "resume")
		}
		if req.WorktreePath != "" {
			args = append(args, "-C", req.WorktreePath)
		}
		if model != "" {
			args = append(args, "-m", model)
		}
		if effort != "" {
			args = append(args, "-c", fmt.Sprintf("model_reasoning_effort=%q", effort))
		}
		switch NormalizePermissionMode(ProviderCodex, req.Mode) {
		case ModeCodexReadOnly:
			args = append(args, "-s", "read-only")
		case ModeCodexBypass:
			args = append(args, "--dangerously-bypass-approvals-and-sandbox")
		case ModeCodexWorkspaceWrite:
			args = append(args, "-s", "workspace-write")
		default: // ModeCodexApproveForMe
			// Codex rejects combining --approve-for-me with --sandbox/-s.
			args = append(args, "--approve-for-me")
		}
		if req.SessionID != "" {
			args = append(args, req.SessionID)
		}

	case ProviderAntigravity:
		if req.SessionID != "" {
			args = append(args, "--conversation", req.SessionID)
		}
		if model != "" {
			args = append(args, "--model", model)
		}
		if effort != "" && !strings.HasSuffix(model, "-"+effort) {
			args = append(args, "--effort", effort)
		}
		switch NormalizePermissionMode(ProviderAntigravity, req.Mode) {
		case ModeAgyBypass:
			args = append(args, "--dangerously-skip-permissions")
		case ModeAgyPlan:
			args = append(args, "--mode", "plan")
		case ModeAgyAcceptEdits:
			args = append(args, "--mode", "accept-edits")
		default: // ModeAgyAuto
			args = append(args, "--mode", "auto")
		}

	case ProviderOpenCode:
		if req.SessionID != "" {
			args = append(args, "--session", req.SessionID)
		}
		if model != "" {
			args = append(args, "--model", model)
		}
		switch NormalizePermissionMode(ProviderOpenCode, req.Mode) {
		case ModeOpenCodePlan:
			args = append(args, "--agent", "plan")
		case ModeOpenCodeAllowAll:
			args = append(args, "--agent", "build")
			env = append(env, "OPENCODE_PERMISSION="+openCodeAllowAllPermission)
		default: // ModeOpenCodeBuild
			args = append(args, "--agent", "build")
		}

	case ProviderHermes:
		args = append(args, "chat")
		if req.SessionID != "" {
			args = append(args, "--resume", req.SessionID)
		}
		if model != "" {
			args = append(args, "--model", model)
		}
		if NormalizePermissionMode(ProviderHermes, req.Mode) == ModeHermesYolo {
			args = append(args, "--yolo")
			env = append(env, hermesYoloEnv)
		}

	default: // ProviderClaude
		if req.SessionID != "" {
			args = append(args, "--resume", req.SessionID)
		}
		if model != "" {
			args = append(args, "--model", model)
		}
		if effort != "" {
			args = append(args, "--effort", effort)
		}
		mode := NormalizePermissionMode(ProviderClaude, req.Mode)
		args = append(args, "--permission-mode", string(mode))
	}

	cmd := append([]string{execBin}, args...)
	display := bin
	if len(args) > 0 {
		display += " " + strings.Join(args, " ")
	}
	if req.Provider == ProviderClaude && req.HookURL != "" {
		// Stop runs after the turn, when the transcript can be resumed on disk.
		settings, err := json.Marshal(map[string]any{"hooks": map[string]any{
			"Stop": []any{map[string]any{
				"hooks": []any{map[string]any{"type": "http", "url": req.HookURL, "timeout": 3}},
			}},
		}})
		if err != nil {
			return InteractiveSpec{}, err
		}
		cmd = append(cmd, "--settings", string(settings))
	}
	return InteractiveSpec{
		Command: cmd,
		Display: display,
		Env:     env,
	}, nil
}
