package coveui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"

	"cove/internal/git"
	"github.com/egoist/mygo/ui"
)

func setupSharedPR(t *testing.T) (*App, *ui.Tester, string) {
	t.Helper()
	a, tester := setupPRApp(t, "en", 1)
	dir := t.TempDir()
	initSynthGitRepo(t, dir, "fix/widgets")
	for _, th := range a.Threads {
		th.WorktreePath, th.Branch = dir, "fix/widgets"
		th.Messages = []*Message{{ID: "reply-" + th.ID, Text: "Widget update"}}
	}
	a.Sync()
	tester.Frame()
	return a, tester, dir
}

func TestPRDiscoverySharedCheckout(t *testing.T) {
	a, tester, dir := setupSharedPR(t)
	var calls atomic.Int32
	a.prs.find = func(_ context.Context, slug, branch string) (string, error) {
		calls.Add(1)
		if slug != "example-owner/mock-project" {
			t.Errorf("wrong slug %q", slug)
		}
		if branch == "fix/widgets" {
			return mockPRURL, nil
		}
		return "", nil
	}
	a.pollPRs()
	a.pollPRs()
	frameUntil(t, tester, "discovered open PR", func() bool { return tester.HasText(a.t("pr.failed")) })
	first, second := a.Threads[0], a.Threads[1]
	if calls.Load() != 1 || a.currentPR(second) == nil || a.currentPR(second).URL != mockPRURL || latestSessionPR(first) != nil {
		t.Fatal("expected a single shared lookup without creating chat history")
	}
	remote := (&desktopRemoteAdapter{app: a}).convertThreadLocked(second, nil, false)
	if remote.PRURL != mockPRURL {
		t.Fatal("remote session missed shared PR")
	}
	a.openPRPanel(second, mockPRURL)
	tester.Frame()
	if !tester.HasText("Unit tests") {
		t.Fatal("sibling session cannot open shared PR")
	}
	first.Messages[0].CreatedPR = &PRBadge{Number: "42", URL: mockPRURL}
	runSyntheticGit(t, dir, "switch", "-c", "fix/replacement")
	a.pollPRs()
	frameUntil(t, tester, "changed branch", func() bool { return first.Branch == "fix/replacement" && calls.Load() == 2 })
	if second.Branch != first.Branch || a.currentPR(first) != nil || a.currentPR(second) != nil || a.prs.panel != nil || latestSessionPR(first) == nil {
		t.Fatal("switch should close stale actions and preserve historical links")
	}
}

func TestPRDiscoveryDetachedHead(t *testing.T) {
	a, tester, dir := setupSharedPR(t)
	a.prs.find = func(context.Context, string, string) (string, error) { return mockPRURL, nil }
	a.pollPRs()
	frameUntil(t, tester, "associated PR", func() bool { return tester.HasText(a.t("pr.failed")) })
	runSyntheticGit(t, dir, "switch", "--detach")
	a.pollPRs()
	frameUntil(t, tester, "detached HEAD", func() bool { return a.currentPR(a.Threads[0]) == nil })
}

func TestPRDiscoveryJJBookmark(t *testing.T) {
	if _, err := exec.LookPath("jj"); err != nil {
		t.Skip("requires jj 0.48+")
	}
	a, tester, root := setupSharedPR(t)
	t.Setenv("JJ_USER", "Sample")
	t.Setenv("JJ_EMAIL", "sample@example.test")
	t.Setenv("JJ_CONFIG", filepath.Join(t.TempDir(), "config.toml"))
	cmd := exec.CommandContext(t.Context(), "jj", "git", "init", "--colocate")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("jj init: %s: %v", out, err)
	}
	ctx := t.Context()
	branch, dir, _, err := git.CreateWorktree(ctx, root, filepath.Join(t.TempDir(), "checkout"), "feat/widgets", "fix/widgets", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, th := range a.Threads {
		th.WorktreePath, th.Branch = dir, ""
	}
	a.prs.read = func(context.Context, string) (git.PullRequest, error) {
		pr := mockPullRequest()
		pr.HeadRefName = branch
		return pr, nil
	}
	a.prs.find = func(_ context.Context, _ string, name string) (string, error) {
		if name != branch {
			t.Errorf("looked up %q, want %q", name, branch)
			return "", nil
		}
		return mockPRURL, nil
	}
	a.pollPRs()
	th := a.Threads[0]
	key := threadWorktreeKey(th)
	frameUntil(t, tester, "finished PR lookup", func() bool {
		link := a.prs.worktrees[key]
		return link != nil && link.cancel == nil
	})
	if th.Branch != branch || a.Threads[1].Branch != branch || a.currentPR(th) == nil {
		t.Fatalf("expected bookmark %q and its PR, got %q and %v", branch, th.Branch, a.currentPR(th))
	}
	if err := os.WriteFile(filepath.Join(dir, "sample"), []byte("sample\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := git.CommitWithPushStatus(ctx, dir, th.Branch, "sample change", false); err != nil {
		t.Fatal(err)
	}
	want := git.HeadSHA(ctx, dir)
	reply := th.latestReply()
	a.watchCI(th, reply, nil, branch, want)
	frameUntil(t, tester, "CI tracking for bookmark", func() bool { return len(reply.CI) == 1 })
	if watch := reply.CI[0]; watch.Branch != branch || watch.Head != want {
		t.Fatalf("watch = %+v, want bookmark %q at %q", watch, branch, want)
	}
}

func TestPRDiscoveryRejectsStaleDetails(t *testing.T) {
	a, tester, _ := setupSharedPR(t)
	a.prs.find = func(context.Context, string, string) (string, error) { return mockPRURL, nil }
	a.prs.read = func(context.Context, string) (git.PullRequest, error) {
		pr := mockPullRequest()
		pr.HeadRepo = "another-fork/mock-project"
		return pr, nil
	}
	a.pollPRs()
	frameUntil(t, tester, "fork details", func() bool { return a.prs.entries[mockPRURL] != nil && a.prs.entries[mockPRURL].pr.HeadRepo != "" })
	if a.currentPR(a.Threads[0]) != nil {
		t.Fatal("wrong fork shown on shared checkout")
	}
	a.pollPRs()
	if a.currentPR(a.Threads[0]) != nil {
		t.Fatal("wrong fork appeared after cache eviction")
	}
}

func TestSharedPRVisibleOnceWhenCollapsed(t *testing.T) {
	a, tester, _ := setupSharedPR(t)
	a.prs.find = func(context.Context, string, string) (string, error) { return mockPRURL, nil }
	a.pollPRs()
	frameUntil(t, tester, "shared status", func() bool { return tester.HasText(a.t("pr.failed")) })
	second := a.Threads[1]
	a.selectThread(second.ID)
	tester.Frame()
	count := 0
	for _, s := range tester.Texts() {
		if s == "#42" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("got %d copies of shared PR", count)
	}
	a.WorktreeCardCollapsed[threadWorktreeKey(second)] = true
	a.Sync()
	tester.Frame()
	if !tester.HasText("#42") || tester.Click(a.t("pr.failed")) != nil || a.prs.panel == nil || a.prs.panel.threadID != second.ID {
		t.Fatal("collapsed worktree lost shared PR or changed session")
	}
}

func TestRepoRefreshFindsExternallyCreatedPR(t *testing.T) {
	a, tester, dir := setupSharedPR(t)
	a.Repos[0].Path = dir
	a.Repos[0].IsDemo = false
	runSyntheticGit(t, dir, "remote", "add", "origin", "https://github.com/example-owner/mock-project.git")
	var lookups atomic.Int32
	a.prs.find = func(context.Context, string, string) (string, error) {
		if lookups.Add(1) == 1 {
			return "", nil
		}
		return mockPRURL, nil
	}
	a.pollPRs()
	key := threadWorktreeKey(a.Threads[0])
	frameUntil(t, tester, "initial negative lookup", func() bool { return lookups.Load() == 1 && a.prs.worktrees[key].cancel == nil })
	a.refreshRepoWorktrees(a.Repos[0])
	frameUntil(t, tester, "new PR after repository refresh", func() bool { return tester.HasText(a.t("pr.failed")) })
}
