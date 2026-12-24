package git

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	jjWorkspaceLabelTemplate  = `local_bookmarks.map(|b| b.name()).join("\n") ++ "\x1f" ++ description.first_line()`
	jjWorkingBookmarkTemplate = `local_bookmarks.map(|b| b.name()).join("\n")`
	// Keep an ambiguous bookmark distinct from an absent one so it cannot fall back to the parent.
	jjBookmarkTemplate = `if(local_bookmarks.len() > 1 || local_bookmarks.any(|b| b.conflict()), "\n\n", ` + jjWorkingBookmarkTemplate + `)`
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
	var stdout, stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		if stderr.Len() > 0 {
			return "", fmt.Errorf("jj: %s: %w", strings.TrimSpace(stderr.String()), err)
		}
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
	if strings.HasPrefix(out, "\x1f") {
		// After jj commit, the bookmark stays on the parent of the new working copy.
		if name, err := jjWorkspaceName(ctx, dir); err == nil && branchExists(ctx, dir, name) && jjWorkingBookmark(ctx, dir) == name {
			return name
		}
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

func jjCheckoutHead(ctx context.Context, dir, gitHead string) (branch, oid string, err error) {
	// After a commit, @ is a new working copy and its parent carries the pushed bookmark.
	out, err := runJJ(ctx, dir, "--no-pager", "--color=never", "--ignore-working-copy", "log", "--no-graph",
		"-r", "coalesce(@ & bookmarks(), @-)", "-T",
		`commit_id ++ "\x1f" ++ `+jjBookmarkTemplate+` ++ "\n"`)
	if err != nil {
		return "", "", err
	}
	oid, branch, ok := strings.Cut(strings.TrimSuffix(out, "\n"), "\x1f")
	if !ok || branch == "" || strings.ContainsRune(branch, '\n') {
		return "", gitHead, nil
	}
	return branch, oid, nil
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

func jjWorkspaceName(ctx context.Context, dir string) (string, error) {
	name, err := runJJ(ctx, dir, "--ignore-working-copy", "workspace", "list", "-T", "if(current_workspace, name)")
	if err == nil && name == "" {
		return "", fmt.Errorf("missing jj workspace name")
	}
	return name, err
}

func writeJJ(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	return runJJ(ctx, dir, append([]string{"--no-pager", "--color=never"}, args...)...)
}

func addJJWorkspace(ctx context.Context, root, dir, branch, base string) error {
	if _, err := runGit(ctx, root, "check-ref-format", "--branch", branch); err != nil {
		return err
	}
	// jj can create a bookmark even when Git cannot export it as a branch.
	refs, err := runGit(ctx, root, "for-each-ref", "--format=%(refname)", "refs/heads", "refs/remotes/origin")
	if err != nil {
		return err
	}
	for ref := range strings.SplitSeq(refs, "\n") {
		name, local := strings.CutPrefix(ref, "refs/heads/")
		if !local {
			name = strings.TrimPrefix(ref, "refs/remotes/origin/")
		}
		if strings.HasPrefix(branch, name+"/") || strings.HasPrefix(name, branch+"/") {
			return fmt.Errorf("jj bookmark %q conflicts with Git ref %q", branch, ref)
		}
	}
	rev := "root()"
	if base != "" {
		sha, err := runGit(ctx, root, "rev-parse", "--verify", "--end-of-options", base+"^{commit}")
		if err != nil {
			return err
		}
		rev = strings.TrimSpace(sha)
	}
	if _, err := writeJJ(ctx, root, "workspace", "add", "--colocate", "--name", branch, "-r", rev, "--", dir); err != nil {
		return err
	}
	// Reserve the bookmark immediately so a second checkout cannot claim its name.
	if _, err := writeJJ(ctx, dir, "bookmark", "create", "-r", "@", "--", branch); err != nil {
		return fmt.Errorf("created jj workspace at %s but could not create bookmark: %w", dir, err)
	}
	return nil
}

func commitJJ(ctx context.Context, dir, branch, message string, push bool) (string, bool, error) {
	// Labels can be change descriptions. Never create or push a bookmark from a display fallback.
	current, err := writeJJ(ctx, dir, "log", "--no-graph", "-r", "@", "-T", `empty ++ "\x1f" ++ conflict ++ "\x1f" ++ `+jjBookmarkTemplate)
	if err != nil {
		return "", false, err
	}
	// A colocated jj snapshot marks new files intent-to-add in Git. Files it
	// skips (e.g. over snapshot.max-new-file-size) stay untracked even on success.
	untracked, err := runGit(ctx, dir, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return "", false, err
	}
	if untracked != "" {
		file, _, _ := strings.Cut(untracked, "\x00")
		return "", false, fmt.Errorf("jj did not snapshot %q. Check jj status and track or ignore the file before committing", file)
	}
	fields := strings.Split(current, "\x1f")
	if len(fields) != 3 || fields[1] != "false" || (fields[0] != "true" && fields[0] != "false") {
		return "", false, fmt.Errorf("unresolved or unreadable jj change")
	}
	bookmarks := fields[2]
	if bookmarks == "" {
		bookmarks, err = runJJ(ctx, dir, "--ignore-working-copy", "log", "--no-graph", "-r", "@-", "-T", jjBookmarkTemplate+` ++ "\n"`)
		if err != nil {
			return "", false, err
		}
	}
	bookmark := strings.TrimSuffix(bookmarks, "\n")
	if bookmark == "" || strings.ContainsRune(bookmark, '\n') {
		return "", false, fmt.Errorf("expected a single jj bookmark on @ or its parent")
	}
	if branch == "" {
		branch = bookmark
	}
	if bookmark != branch {
		return "", false, fmt.Errorf("expected a single jj bookmark %q on @ or its parent", branch)
	}
	if _, err := runGit(ctx, dir, "check-ref-format", "--branch", branch); err != nil {
		return "", false, err
	}
	result := "Working tree clean"
	if fields[0] == "false" {
		if _, err := writeJJ(ctx, dir, "commit", "-m", message); err != nil {
			return "", false, err
		}
		if _, err := writeJJ(ctx, dir, "bookmark", "set", "-r", "@-", "--", branch); err != nil {
			return "", false, fmt.Errorf("jj committed the change but could not move bookmark %q: %w", branch, err)
		}
		result = "Committed to " + branch
	}
	if !push {
		return result, false, nil
	}
	if _, err := runGit(ctx, dir, "remote", "get-url", "origin"); err != nil {
		return result + " (no origin remote configured)", false, nil
	}
	ref := "refs/remotes/origin/" + branch
	before, _ := runGit(ctx, dir, "rev-parse", "--verify", ref)
	if _, err := writeJJ(ctx, dir, "git", "push", "--remote", "origin", "--bookmark", "exact:"+branch); err != nil {
		return "", false, err
	}
	after, err := runGit(ctx, dir, "rev-parse", "--verify", ref)
	if err != nil {
		return "", false, err
	}
	return "Pushed to origin/" + branch, before != after, nil
}
