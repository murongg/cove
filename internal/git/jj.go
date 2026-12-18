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

const (
	jjWorkspaceLabelTemplate  = `local_bookmarks.map(|b| b.name()).join("\n") ++ "\x1f" ++ description.first_line()`
	jjWorkingBookmarkTemplate = `local_bookmarks.map(|b| b.name()).join("\n")`
)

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

// jjWorkingBookmark returns the nearest local bookmark ancestor of @ in a
// Jujutsu colocated repository rooted at dir. It prefers the read-only jj CLI
// when available and falls back to inspecting local Git branch refs along
// HEAD's first-parent ancestry when jj is absent or fails to run.
func jjWorkingBookmark(ctx context.Context, dir string) string {
	dir = expandHome(dir)
	if !hasJJMetadata(dir) {
		return ""
	}
	// --ignore-working-copy ensures passive scans never snapshot or lock @.
	out, err := runJJ(ctx, dir,
		"--no-pager",
		"--color=never",
		"--ignore-working-copy",
		"log",
		"--no-graph",
		"-r", "latest(ancestors(@) & bookmarks())",
		"-T", jjWorkingBookmarkTemplate,
	)
	if err == nil {
		return pickJJBookmark(ctx, dir, out)
	}
	return jjWorkingBookmarkGitFallback(ctx, dir)
}

func pickJJBookmark(ctx context.Context, dir, out string) string {
	var first string
	for _, line := range strings.Split(out, "\n") {
		b := strings.TrimSpace(line)
		if b == "" {
			continue
		}
		if first == "" {
			first = b
		}
		if branchExists(ctx, dir, b) {
			return b
		}
	}
	return first
}

func jjWorkingBookmarkGitFallback(ctx context.Context, dir string) string {
	// Walk HEAD and its first-parent ancestry to find the nearest commit carrying
	// a local branch ref, mirroring `latest(ancestors(@) & bookmarks())`.
	// Uses for-each-ref over refs/heads rather than `git branch --points-at` so
	// Git's synthetic "(HEAD detached at ...)" entry can never be returned.
	refsOut, err := runGit(ctx, dir, "for-each-ref", "--format=%(objectname)\t%(refname:short)", "refs/heads")
	if err != nil {
		return ""
	}
	byCommit := map[string]string{}
	for _, line := range strings.Split(refsOut, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		sha, branch, ok := strings.Cut(line, "\t")
		if !ok || sha == "" || branch == "" {
			continue
		}
		if _, exists := byCommit[sha]; !exists {
			byCommit[sha] = branch
		}
	}
	if len(byCommit) == 0 {
		return ""
	}
	revOut, err := runGit(ctx, dir, "rev-list", "--first-parent", "--max-count=64", "HEAD")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(revOut, "\n") {
		sha := strings.TrimSpace(line)
		if b, ok := byCommit[sha]; ok {
			return b
		}
	}
	return ""
}
