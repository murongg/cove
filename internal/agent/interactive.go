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
// If resolvePath is true, it resolves the native CLI and returns an error when
// it is unavailable. Use a detected CLIStatus for WSL-backed launches.
func BuildInteractiveCommand(req RunRequest, resolvePath bool) (InteractiveSpec, error) {
	return buildInteractiveCommand(req, CLIStatus{}, resolvePath)
}

// BuildInteractiveCommand builds a TUI command from a detected CLI without
// probing the WSL distribution again on the UI thread.
func (s CLIStatus) BuildInteractiveCommand(req RunRequest) (InteractiveSpec, error) {
	return buildInteractiveCommand(req, s, true)
}

func buildInteractiveCommand(req RunRequest, cli CLIStatus, resolvePath bool) (InteractiveSpec, error) {
	bin := BinaryName(req.Provider)
	execBin := bin
	if cli.InWSL() {
		execBin = cli.Path
	} else if resolvePath {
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
	case ProviderPi:
		args = buildPiArgs(req, false)
	case ProviderOhMyPi, ProviderCodeBuddy:
		if req.SessionID != "" {
			args = append(args, "--resume", req.SessionID)
		}
		if model != "" {
			if req.Provider == ProviderOhMyPi && effort != "" {
				model += ":" + effort
			}
			args = append(args, "--model", model)
		}
		if req.Provider == ProviderCodeBuddy {
			if effort != "" {
				args = append(args, "--effort", effort)
			}
			if mode := NormalizePermissionMode(req.Provider, req.Mode); mode != ModeAsk {
				args = append(args, "--permission-mode", string(mode))
			}
		}
	case ProviderCodex:
		if req.SessionID != "" {
			args = append(args, "resume")
		}
		// wsl.exe sets the process CWD before launching Codex inside Linux.
		if req.WorktreePath != "" && !cli.InWSL() {
			args = append(args, "-C", req.WorktreePath)
		}
		if model != "" {
			args = append(args, "-m", model)
		}
		if effort != "" {
			args = append(args, "-c", fmt.Sprintf("model_reasoning_effort=%q", effort))
		}
		if req.WebSearch {
			args = append(args, "--search")
		}
		for _, dir := range req.AddDirs {
			if d := strings.TrimSpace(dir); d != "" {
				args = append(args, "--add-dir", d)
			}
		}
		switch NormalizePermissionMode(ProviderCodex, req.Mode) {
		case ModeCodexReadOnly:
			args = append(args, "-s", "read-only")
		case ModeCodexFullAccess:
			args = append(args, "-s", "danger-full-access")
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
		for _, dir := range req.AddDirs {
			if d := strings.TrimSpace(dir); d != "" {
				args = append(args, "--add-dir", d)
			}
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
		// OpenCode v2 removed --model and --agent from the top-level interactive
		// command (keeping them only on `opencode run`). Use v2-compatible flags
		// (`--session`, `--auto`) and `OPENCODE_PERMISSION` so launching the TUI
		// never exits immediately with a usage error.
		if req.SessionID != "" {
			args = append(args, "--session", req.SessionID)
		}
		if NormalizePermissionMode(ProviderOpenCode, req.Mode) == ModeOpenCodeAllowAll {
			args = append(args, "--auto")
			env = append(env, "OPENCODE_PERMISSION="+openCodeAllowAllPermission)
		}

	case ProviderMiMoCode:
		if req.SessionID != "" {
			args = append(args, "--session", req.SessionID)
		}
		if model != "" {
			args = append(args, "--model", model)
		}
		args = append(args, "--agent", string(NormalizePermissionMode(req.Provider, req.Mode)))

	case ProviderHermes:
		args = append(args, "chat", "--tui", "--accept-hooks", "--checkpoints")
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

	case ProviderZCode:
		if req.WorktreePath != "" {
			args = append(args, "--cwd", req.WorktreePath)
		}
		if req.SessionID != "" {
			args = append(args, "--resume", req.SessionID)
		}
		if model != "" {
			if _, bareID, ok := strings.Cut(model, "::"); ok && strings.TrimSpace(bareID) != "" {
				model = strings.TrimSpace(bareID)
			}
			args = append(args, "--model", model)
		}
		args = append(args, "--mode", zcodeModeID(req))
	case ProviderGrok:
		args = grokInteractiveArgs(req)
	case ProviderKimi:
		args = kimiInteractiveArgs(req)
	case ProviderDSH:
		args = dshInteractiveArgs(req)
	case ProviderDroid:
		args = droidInteractiveArgs(req)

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
		for _, dir := range req.AddDirs {
			if d := strings.TrimSpace(dir); d != "" {
				args = append(args, "--add-dir", d)
			}
		}
		mode := NormalizePermissionMode(ProviderClaude, req.Mode)
		args = append(args, "--permission-mode", string(mode))
	}

	cmd := append([]string{execBin}, args...)
	if req.Provider == ProviderZCode {
		if nodeBin, nodeArgs, err := resolveZCodeExec(execBin, args); err == nil {
			cmd = append([]string{nodeBin}, nodeArgs...)
		} else if resolvePath {
			return InteractiveSpec{}, err
		}
	} else if req.Provider == ProviderPi && resolvePath {
		path, launchArgs, err := piCommand(execBin, args)
		if err != nil {
			return InteractiveSpec{}, err
		}
		cmd = append([]string{path}, launchArgs...)
	} else if resolvePath && (req.Provider == ProviderOhMyPi || req.Provider == ProviderCodeBuddy) {
		path, launchArgs, err := acpCLICommand(req.Provider, execBin, args)
		if err != nil {
			return InteractiveSpec{}, err
		}
		cmd = append([]string{path}, launchArgs...)
	}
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
	if cli.InWSL() {
		dir, err := cli.wsl.workDir(req.WorktreePath)
		if err != nil {
			return InteractiveSpec{}, err
		}
		cmd = cli.wsl.command(dir, execBin, cmd[1:]...)
	}
	return InteractiveSpec{
		Command: cmd,
		Display: display,
		Env:     env,
	}, nil
}
