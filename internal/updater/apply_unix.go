//go:build !windows

package updater

import (
	"os/exec"
	"syscall"
)

// detachUpdater isolates the swap helper in its own session so parent exit
// never delivers signals that interrupt the macOS bundle replacement.
func detachUpdater(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
