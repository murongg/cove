package git

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestParseJJWorkspaceLabel(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"bookmark wins over description", "feat/jj-work\nsecond-bm\x1ffix login race\n", "feat/jj-work"},
		{"description when no bookmark", "\x1ffix login race\n", "fix login race"},
		{"empty when neither present", "\n\x1f  \n", ""},
		{"trims whitespace", "  bm-one  \n\x1fdesc", "bm-one"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseJJWorkspaceLabel(tc.in); got != tc.want {
				t.Fatalf("parseJJWorkspaceLabel(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestListWorktreesDetachedAndJujutsuLabels(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	root := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(dir string, args ...string) {
		t.Helper()
		if _, err := runGit(ctx, dir, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	run(root, "init", "-b", "main")
	run(root, "config", "user.email", "test@example.com")
	run(root, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(root, "add", ".")
	run(root, "commit", "-m", "init")

	wtPlain := filepath.Join(tmp, "wt-plain-detached")
	wtBookmark := filepath.Join(tmp, "wt-jj-bookmark")
	wtDesc := filepath.Join(tmp, "wt-jj-desc")
	wtEmpty := filepath.Join(tmp, "wt-jj-empty")

	for _, wt := range []string{wtPlain, wtBookmark, wtDesc, wtEmpty} {
		run(root, "worktree", "add", "--detach", wt)
	}
	for _, wt := range []string{wtBookmark, wtDesc, wtEmpty} {
		if err := os.MkdirAll(filepath.Join(wt, ".jj"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	origRunJJ := runJJ
	t.Cleanup(func() { runJJ = origRunJJ })

	jjCalls := map[string]bool{}
	runJJ = func(_ context.Context, dir string, args ...string) (string, error) {
		if !slices.Contains(args, "--ignore-working-copy") {
			t.Errorf("expected --ignore-working-copy in jj args, got %v", args)
		}
		base := filepath.Base(dir)
		jjCalls[base] = true
		switch base {
		case "wt-jj-bookmark":
			return "feat/jj-bm\n\x1fsome change description\n", nil
		case "wt-jj-desc":
			return "\x1fRefactor auth middleware\n", nil
		case "wt-jj-empty":
			return "\x1f\n", nil
		default:
			t.Errorf("unexpected jj call for %q", dir)
			return "", nil
		}
	}

	wts, err := ListWorktrees(ctx, root)
	if err != nil {
		t.Fatalf("ListWorktrees: %v", err)
	}
	byBase := map[string]string{}
	for _, wt := range wts {
		byBase[filepath.Base(wt.Path)] = wt.Branch
	}

	if jjCalls["wt-plain-detached"] {
		t.Fatal("should not invoke jj for a worktree without .jj")
	}
	want := map[string]string{
		"wt-plain-detached": "wt-plain-detached",
		"wt-jj-bookmark":    "feat/jj-bm",
		"wt-jj-desc":        "Refactor auth middleware",
		"wt-jj-empty":       "wt-jj-empty",
	}
	for dirBase, wantLabel := range want {
		if got := byBase[dirBase]; got != wantLabel {
			t.Fatalf("worktree %s label = %q, want %q (all=%v)", dirBase, got, wantLabel, byBase)
		}
	}
}

func TestJJLifecycle(t *testing.T) {
	if _, err := exec.LookPath("jj"); err != nil {
		t.Skip("requires jj 0.48+")
	}
	tmp := t.TempDir()
	t.Setenv("JJ_USER", "Sample")
	t.Setenv("JJ_EMAIL", "sample@example.test")
	t.Setenv("JJ_CONFIG", filepath.Join(tmp, "config.toml"))
	ctx := t.Context()
	root := filepath.Join(tmp, "repo")
	remote := filepath.Join(tmp, "remote")
	git := func(dir string, args ...string) string {
		t.Helper()
		s, err := runGit(ctx, dir, args...)
		if err != nil {
			t.Fatal(args, err)
		}
		return strings.TrimSpace(s)
	}
	git(tmp, "init", "-b", "main", root)
	git(tmp, "init", "--bare", remote)
	git(root, "-c", "user.name=Sample", "-c", "user.email=sample@example.test", "commit", "--allow-empty", "-m", "base")
	git(root, "remote", "add", "origin", remote)
	if out, err := runJJ(ctx, root, "git", "init", "--colocate"); err != nil {
		t.Fatal(out, err)
	}
	branch, path, _, err := CreateWorktree(ctx, root, filepath.Join(tmp, "checkout"), "feat/sample", "main", false)
	if err != nil || !hasJJMetadata(path) {
		t.Fatal("missing jj workspace", err)
	}
	git(root, "worktree", "lock", path)
	if _, err := InspectWorktreeRemoval(ctx, root, path, "main"); err == nil {
		t.Error("locked workspace eligible for removal")
	}
	git(root, "worktree", "unlock", path)
	for _, body := range []string{"one", "two"} {
		if err := os.WriteFile(filepath.Join(path, "sample"), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := RemoveWorktree(ctx, root, path, "main"); !errors.Is(err, ErrWorktreeDirty) {
			t.Fatal("dirty removal", err)
		}
		if _, _, err := CommitWithPushStatus(ctx, path, "main", "wrong target", true); err == nil {
			t.Fatal("accepted unrelated bookmark")
		}
		commitBranch := branch
		if body == "two" {
			// Older PR polling could persist an empty branch on an existing session.
			commitBranch = ""
		}
		if _, pushed, err := CommitWithPushStatus(ctx, path, commitBranch, "sample change", true); err != nil || !pushed {
			t.Fatal("push", err)
		}
		if got := git(remote, "show", "refs/heads/"+branch+":sample"); got != body {
			t.Fatal(got)
		}
		if items, err := ListWorktrees(ctx, root); err != nil || len(items) != 1 || items[0].Branch != branch {
			t.Fatal(items, err)
		}
	}
	if _, changed, err := CommitWithPushStatus(ctx, path, branch, "nothing", true); err != nil || changed {
		t.Fatal("repeat push", err)
	}
	if _, err := runJJ(ctx, path, "bookmark", "create", "-r", "@-", "feat/alias"); err != nil {
		t.Fatal(err)
	}
	if got, _, err := CheckoutHead(ctx, path); err != nil || got != "" {
		t.Fatalf("ambiguous checkout: branch=%q err=%v", got, err)
	}
	if _, _, err := CommitWithPushStatus(ctx, path, "", "ambiguous target", false); err == nil {
		t.Fatal("guessed between two bookmarks")
	}
	if _, err := runJJ(ctx, path, "bookmark", "delete", "feat/alias"); err != nil {
		t.Fatal(err)
	}
	large := filepath.Join(path, "oversized")
	if err := os.WriteFile(large, make([]byte, 2<<20), 0600); err != nil {
		t.Fatal(err)
	}
	before := git(path, "rev-parse", "HEAD")
	if _, _, err := CommitWithPushStatus(ctx, path, branch, "large only", false); err == nil || !strings.Contains(err.Error(), "oversized") {
		t.Errorf("expected a skipped file error, got %v", err)
	}
	if err := os.WriteFile(filepath.Join(path, "sample"), []byte("three"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, pushed, err := CommitWithPushStatus(ctx, path, branch, "mixed", true); err == nil || pushed {
		t.Errorf("partial push: %v, %v", pushed, err)
	}
	if git(path, "rev-parse", "HEAD") != before || git(remote, "rev-parse", branch) != before {
		t.Error("committed or pushed a partial snapshot")
	}
	if err := os.WriteFile(filepath.Join(path, ".gitignore"), []byte("oversized\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, pushed, err := CommitWithPushStatus(ctx, path, branch, "ignore large file", true); err != nil || !pushed {
		t.Fatal("push with ignored file", err)
	}
	if err := os.WriteFile(filepath.Join(path, "scratch"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".git/info/exclude"), []byte("scratch\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := RemoveWorktree(ctx, root, path, "main"); !errors.Is(err, ErrWorktreeDirty) {
		t.Fatal("ignored file lost", err)
	}
	if _, err := RemoveWorktreeIncludingIgnored(ctx, root, path, "main"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("workspace retained", err)
	}
	if out, err := runJJ(ctx, root, "workspace", "list", "-T", "name"); err != nil || strings.Contains(out, branch) {
		t.Fatal(out, err)
	}
	if !branchExists(ctx, root, branch) {
		t.Fatal("unmerged bookmark removed")
	}
	git(root, "update-ref", "refs/remotes/origin/published", "main")
	for _, name := range []string{"main/nested", "feat", "published/nested"} {
		t.Run("ref collision "+name, func(t *testing.T) {
			target := filepath.Join(tmp, "collision", name)
			if _, _, _, err := CreateWorktree(ctx, root, target, name, "main", false); err == nil {
				t.Errorf("accepted conflicting bookmark %q", name)
			}
			if _, err := os.Stat(target); !os.IsNotExist(err) {
				t.Error("created a workspace for a conflicting bookmark")
			}
		})
	}
}
