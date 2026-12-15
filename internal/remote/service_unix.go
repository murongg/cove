//go:build !windows

package remote

import (
	"os/exec"
	"syscall"
)

const serviceConnectionRefused = syscall.ECONNREFUSED

func detachService(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
