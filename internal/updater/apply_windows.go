//go:build windows

package updater

import "os/exec"

func detachUpdater(*exec.Cmd) {}
