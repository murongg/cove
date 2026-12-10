//go:build unix

package agent

import (
	"os/exec"
	"syscall"
)

// configureProcGroup puts the CLI agent in its own process group so cancelling
// a turn kills child shells, tests, and MCP helpers along with the CLI itself.
func configureProcGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func terminateProc(cmd *exec.Cmd) bool {
	return cmd.Process.Signal(syscall.SIGTERM) == nil
}

func killProcGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}
