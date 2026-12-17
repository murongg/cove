package git

import (
	"context"
	"os"
	"path/filepath"
	"slices"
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
