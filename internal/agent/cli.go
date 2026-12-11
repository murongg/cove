package agent

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// resolveCLICommand handles installs that need a runtime or a platform-specific launcher.
func resolveCLICommand(provider Provider, bin string, args []string, inWSL bool) (string, []string, error) {
	if inWSL {
		if provider == ProviderZCode && zcodeScript(bin) {
			return "node", append([]string{bin}, args...), nil
		}
		return bin, args, nil
	}
	switch provider {
	case ProviderZCode:
		return resolveZCodeExec(bin, args)
	case ProviderPi:
		return piCommand(bin, args)
	case ProviderOhMyPi, ProviderCodeBuddy:
		return acpCLICommand(provider, bin, args)
	default:
		return bin, args, nil
	}
}

func zcodeScript(bin string) bool {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(bin))) {
	case ".cjs", ".js", ".mjs":
		return true
	}
	return false
}

func newCLIProcess(req RunRequest, bin string, args, extraEnv []string) (*agentProcess, error) {
	bin, args, err := resolveCLICommand(req.Provider, bin, args, req.wsl != nil)
	if err != nil {
		return nil, err
	}
	hostDir := req.WorktreePath
	if req.wsl != nil {
		hostDir = req.wsl.hostDir
		argv := req.wsl.cli.command(req.WorktreePath, bin, args...)
		bin, args = argv[0], argv[1:]
	}
	// Fail before launch rather than running a turn in an unintended repository.
	if hostDir != "" {
		if st, err := os.Stat(hostDir); err != nil || !st.IsDir() {
			return nil, fmt.Errorf("worktree directory does not exist: %s", hostDir)
		}
	}
	cmd := newAgentProcess(exec.Command(bin, args...))
	cmd.Dir = hostDir
	var env []string
	if req.HookURL != "" {
		env = append(env, "COVE_HOOK_URL="+req.HookURL)
	}
	if req.ThreadID != "" {
		env = append(env, "COVE_THREAD_ID="+req.ThreadID)
	}
	env = append(env, extraEnv...)
	if req.wsl != nil {
		env = append(env, wslEnv(os.Getenv("WSLENV"), env))
	}
	cmd.Env = append(os.Environ(), env...)
	return cmd, nil
}
