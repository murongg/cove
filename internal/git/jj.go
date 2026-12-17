package git

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const jjWorkspaceLabelTemplate = `local_bookmarks.map(|b| b.name()).join("\n") ++ "\x1f" ++ description.first_line()`

// runJJ executes the local Jujutsu CLI and returns stdout. Overridden in tests.
var runJJ = runJJExec

func runJJExec(ctx context.Context, dir string, args ...string) (string, error) {
	bin, err := exec.LookPath("jj")
	if err != nil {
		return "", err
	}
	// Bound read-only jj metadata queries so a slow repository never stalls refresh.
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
	}
	cmd := backgroundCommand(ctx, bin, args...)
	cmd.Dir = dir
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return stdout.String(), nil
}

func hasJJMetadata(dir string) bool {
	if dir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, ".jj"))
	return err == nil
}

// JJWorkspaceLabel returns a display label for a Jujutsu workspace rooted at
// dir: the current local bookmark on @ when available, otherwise the first
// line of @'s change description, or "" when dir is not a jj workspace or has
// neither (letting callers fall back to the directory name).
func JJWorkspaceLabel(ctx context.Context, dir string) string {
	dir = expandHome(dir)
	if !hasJJMetadata(dir) {
		return ""
	}
	// --ignore-working-copy is critical so passive UI scans never snapshot or
	// contend for the user's jj working copy lock.
	out, err := runJJ(ctx, dir,
		"--no-pager",
		"--color=never",
		"--ignore-working-copy",
		"log",
		"-r", "@",
		"--no-graph",
		"-T", jjWorkspaceLabelTemplate,
	)
	if err != nil {
		return ""
	}
	return parseJJWorkspaceLabel(out)
}

func parseJJWorkspaceLabel(out string) string {
	bookmarksPart, descPart, hasSep := strings.Cut(out, "\x1f")
	if !hasSep {
		return strings.TrimSpace(out)
	}
	for _, line := range strings.Split(bookmarksPart, "\n") {
		if b := strings.TrimSpace(line); b != "" {
			return b
		}
	}
	for _, line := range strings.Split(descPart, "\n") {
		if d := strings.TrimSpace(line); d != "" {
			return d
		}
	}
	return ""
}
