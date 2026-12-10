//go:build !unix

package agent

import "os/exec"

func configureProcGroup(cmd *exec.Cmd) {}

func terminateProc(_ *exec.Cmd) bool { return false }

func killProcGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}
