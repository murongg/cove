package remote

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

const serviceConnectionRefused = windows.WSAECONNREFUSED

func detachService(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW}
}
