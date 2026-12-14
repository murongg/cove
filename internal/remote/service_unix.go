//go:build !windows

package remote

import (
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

const serviceConnectionRefused = syscall.ECONNREFUSED

func detachService(cmd *exec.Cmd)  { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
func lockService(f *os.File) error { return unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) }
