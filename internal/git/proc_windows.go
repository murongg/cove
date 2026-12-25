package git

import (
	"context"
	"os/exec"

	"cove/internal/process"
)

func backgroundCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	// Use CREATE_NO_WINDOW rather than DETACHED_PROCESS so git/jj/gh receive a
	// hidden console that child helpers (sh, fsmonitor, ssh, credential helpers)
	// inherit instead of allocating visible console windows on Windows.
	process.HideConsoleWindow(cmd)
	return cmd
}
