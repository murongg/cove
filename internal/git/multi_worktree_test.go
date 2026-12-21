package git

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCreateListDiffAndRemoveMultiRepoWorktree(t *testing.T) {
	ctx := context.Background()
	parent := filepath.Join(t.TempDir(), "acme-workspace")
	initSyntheticRepoAt(t, filepath.Join(parent, "api"), "main", "server.go", "package api\n")
	initSyntheticRepoAt(t, filepath.Join(parent, "web"), "develop", "index.ts", "export const v = 1;\n")
	initSyntheticRepoAt(t, filepath.Join(parent, "services", "auth"), "main", "auth.go", "package auth\n")

	// Add shared non-repo files at top level and beside the depth-2 sub-repo.
	if err := os.WriteFile(filepath.Join(parent, "AGENTS.md"), []byte("# Workspace rules\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(parent, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "scripts", "dev.sh"), []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "services", "README.md"), []byte("# Services\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	subRels := []string{"api", "services/auth", "web"}
	wtRoot := filepath.Join(t.TempDir(), "worktrees", "acme-workspace")
	desiredWT := filepath.Join(wtRoot, "cross-sync")

	branch, wtPath, logs, err := CreateMultiRepoWorktree(ctx, parent, subRels, desiredWT, "feat/cross-sync", false)
	if err != nil {
		t.Fatalf("CreateMultiRepoWorktree failed: %v (logs: %v)", err, logs)
	}
	if branch != "feat/cross-sync" || wtPath != desiredWT {
		t.Fatalf("unexpected branch/path: got (%q, %q), want (%q, %q)", branch, wtPath, "feat/cross-sync", desiredWT)
	}

	// Verify manifest exists and records all sub-repos and their base branches.
	manifest, err := ReadMultiRepoWorktreeManifest(wtPath)
	if err != nil {
		t.Fatalf("ReadMultiRepoWorktreeManifest: %v", err)
	}
	if manifest.Branch != "feat/cross-sync" || len(manifest.SubRepos) != 3 {
		t.Fatalf("unexpected manifest: %+v", manifest)
	}
	baseByRel := map[string]string{}
	for _, sub := range manifest.SubRepos {
		baseByRel[sub.RelPath] = sub.BaseBranch
	}
	if baseByRel["api"] != "main" || baseByRel["web"] != "develop" || baseByRel["services/auth"] != "main" {
		t.Fatalf("unexpected recorded base branches: %+v", baseByRel)
	}

	// Verify non-repo siblings are symlinked while ancestor dir "services" is a real directory.
	for _, rel := range []string{"AGENTS.md", "scripts", filepath.Join("services", "README.md")} {
		st, err := os.Lstat(filepath.Join(wtPath, rel))
		if err != nil {
			t.Fatalf("expected symlink %s: %v", rel, err)
		}
		if st.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("expected %s to be a symlink, got mode %v", rel, st.Mode())
		}
	}
	if st, err := os.Lstat(filepath.Join(wtPath, "services")); err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("expected services ancestor dir to be a real directory, got st=%v err=%v", st, err)
	}

	// Creating a second worktree with colliding branch & path picks unique "-2" suffix.
	branch2, wtPath2, _, err := CreateMultiRepoWorktree(ctx, parent, subRels, desiredWT, "feat/cross-sync", false)
	if err != nil {
		t.Fatalf("second CreateMultiRepoWorktree collision fallback failed: %v", err)
	}
	if branch2 != "feat/cross-sync-2" || wtPath2 != desiredWT+"-2" {
		t.Fatalf("unexpected collision fallback: got (%q, %q)", branch2, wtPath2)
	}

	// ListMultiRepoWorktrees discovers both composite worktrees.
	listed, err := ListMultiRepoWorktrees(ctx, parent, subRels)
	if err != nil {
		t.Fatalf("ListMultiRepoWorktrees: %v", err)
	}
	if len(listed) != 2 {
		t.Fatalf("expected 2 listed composite worktrees, got %+v", listed)
	}

	// Edits inside composite worktree are isolated from main workspace and show up in MultiRepoStatusAndDiffs.
	if err := os.WriteFile(filepath.Join(wtPath, "api", "server.go"), []byte("package api\n// isolated change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wtChanges, err := MultiRepoStatusAndDiffs(ctx, wtPath, subRels)
	if err != nil {
		t.Fatalf("MultiRepoStatusAndDiffs(wt): %v", err)
	}
	if len(wtChanges) != 1 || wtChanges[0].Path != "api/server.go" {
		t.Fatalf("expected 1 isolated change api/server.go in composite worktree, got %+v", wtChanges)
	}
	mainChanges, err := MultiRepoStatusAndDiffs(ctx, parent, subRels)
	if err != nil {
		t.Fatalf("MultiRepoStatusAndDiffs(parent): %v", err)
	}
	if len(mainChanges) != 0 {
		t.Fatalf("main workspace must remain clean, got %+v", mainChanges)
	}

	// Inspect & Remove must block while uncommitted edits exist.
	insp, err := InspectMultiRepoWorktreeRemoval(ctx, parent, subRels, wtPath)
	if err != nil {
		t.Fatalf("InspectMultiRepoWorktreeRemoval dirty: %v", err)
	}
	if insp.Uncommitted != 1 {
		t.Fatalf("expected 1 uncommitted change, got %+v", insp)
	}
	if _, err := RemoveMultiRepoWorktree(ctx, parent, subRels, wtPath); !errors.Is(err, ErrWorktreeDirty) {
		t.Fatalf("expected ErrWorktreeDirty on dirty composite worktree, got %v", err)
	}

	// Commit only inside api; leave web and services/auth with 0 commits ahead of base.
	runGitTest := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
		}
	}
	runGitTest(filepath.Join(wtPath, "api"), "add", "server.go")
	runGitTest(filepath.Join(wtPath, "api"), "-c", "user.name=Test Bot", "-c", "user.email=test@example.com", "commit", "-m", "api update")

	// Committed diff lookup works against recorded base branch.
	committedCh, err := MultiRepoFileDiffAgainstBase(ctx, wtPath, subRels, "api/server.go")
	if err != nil || committedCh == nil || !strings.Contains(committedCh.NewContent, "isolated change") {
		t.Fatalf("expected committed branch diff for api/server.go, got ch=%+v err=%v", committedCh, err)
	}

	// Extra non-symlink file in the virtual root counts as Ignored and requires explicit discard.
	if err := os.WriteFile(filepath.Join(wtPath, "scratch.txt"), []byte("temp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	insp, err = InspectMultiRepoWorktreeRemoval(ctx, parent, subRels, wtPath)
	if err != nil {
		t.Fatalf("InspectMultiRepoWorktreeRemoval with extra root file: %v", err)
	}
	if insp.Uncommitted != 0 || insp.Ignored != 1 || insp.Unmerged != 1 || !insp.PreserveBranch {
		t.Fatalf("unexpected inspection state: %+v", insp)
	}
	var ignoredErr *WorktreeIgnoredError
	if _, err := RemoveMultiRepoWorktree(ctx, parent, subRels, wtPath); !errors.As(err, &ignoredErr) {
		t.Fatalf("expected WorktreeIgnoredError for extra root file, got %v", err)
	}

	// Remove with discardIgnored=true removes all sub-worktrees + virtual root.
	res, err := RemoveMultiRepoWorktreeIncludingIgnored(ctx, parent, subRels, wtPath)
	if err != nil {
		t.Fatalf("RemoveMultiRepoWorktreeIncludingIgnored: %v", err)
	}
	if !res.PreserveBranch || res.Branch != "feat/cross-sync" {
		t.Fatalf("expected PreserveBranch=true for feat/cross-sync, got %+v", res)
	}
	if _, err := os.Stat(wtPath); !os.IsNotExist(err) {
		t.Fatalf("expected composite worktree directory removed, stat err=%v", err)
	}

	// api kept its committed branch, while web and services/auth had their empty branches deleted.
	if !branchExists(ctx, filepath.Join(parent, "api"), "feat/cross-sync") {
		t.Fatalf("expected api branch feat/cross-sync to be preserved because it has commits")
	}
	if branchExists(ctx, filepath.Join(parent, "web"), "feat/cross-sync") {
		t.Fatalf("expected empty branch feat/cross-sync in web to be automatically deleted")
	}
	if branchExists(ctx, filepath.Join(parent, "services", "auth"), "feat/cross-sync") {
		t.Fatalf("expected empty branch feat/cross-sync in services/auth to be automatically deleted")
	}

	// Removing the second (completely clean, 0-commit) worktree deletes ALL its empty branches.
	res2, err := RemoveMultiRepoWorktree(ctx, parent, subRels, wtPath2)
	if err != nil {
		t.Fatalf("RemoveMultiRepoWorktree(wtPath2): %v", err)
	}
	if res2.PreserveBranch {
		t.Fatalf("expected PreserveBranch=false when no sub-repo has commits, got %+v", res2)
	}
	for _, rel := range subRels {
		if branchExists(ctx, filepath.Join(parent, filepath.FromSlash(rel)), "feat/cross-sync-2") {
			t.Fatalf("expected empty branch feat/cross-sync-2 in %s to be deleted", rel)
		}
	}
	listedAfter, err := ListMultiRepoWorktrees(ctx, parent, subRels)
	if err != nil {
		t.Fatalf("ListMultiRepoWorktrees after removal: %v", err)
	}
	if len(listedAfter) != 0 {
		t.Fatalf("expected 0 composite worktrees after removal, got %+v", listedAfter)
	}
}

func TestCreateMultiRepoWorktreeRollbackOnFailure(t *testing.T) {
	ctx := context.Background()
	parent := filepath.Join(t.TempDir(), "rollback-workspace")
	initSyntheticRepoAt(t, filepath.Join(parent, "api"), "main", "server.go", "package api\n")
	// "broken" is not a git repo, so passing it in subRepoRels forces failure after "api" succeeds.
	if err := os.MkdirAll(filepath.Join(parent, "broken"), 0o755); err != nil {
		t.Fatal(err)
	}

	desiredWT := filepath.Join(t.TempDir(), "worktrees", "rollback-workspace", "fail-case")
	_, _, _, err := CreateMultiRepoWorktree(ctx, parent, []string{"api", "broken"}, desiredWT, "feat/fail-case", false)
	if err == nil {
		t.Fatalf("expected CreateMultiRepoWorktree to fail when a sub-repo is invalid")
	}
	if _, statErr := os.Stat(desiredWT); !os.IsNotExist(statErr) {
		t.Fatalf("expected failed composite worktree directory to be rolled back, stat err=%v", statErr)
	}
	if branchExists(ctx, filepath.Join(parent, "api"), "feat/fail-case") {
		t.Fatalf("expected rolled-back branch feat/fail-case in api to be deleted")
	}
	wts, err := ListWorktrees(ctx, filepath.Join(parent, "api"))
	if err != nil {
		t.Fatalf("ListWorktrees(api): %v", err)
	}
	if len(wts) != 0 {
		t.Fatalf("expected 0 remaining worktrees in api after rollback, got %+v", wts)
	}
}

func TestInspectAndRemoveMultiRepoWorktreeSafetyGuards(t *testing.T) {
	ctx := context.Background()
	parent := filepath.Join(t.TempDir(), "safe-workspace")
	initSyntheticRepoAt(t, filepath.Join(parent, "api"), "main", "server.go", "package api\n")
	otherDir := filepath.Join(t.TempDir(), "unrelated")
	if err := os.MkdirAll(otherDir, 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := InspectMultiRepoWorktreeRemoval(ctx, parent, []string{"api"}, parent); err == nil {
		t.Fatalf("must reject inspecting the main workspace root itself")
	}
	if _, err := InspectMultiRepoWorktreeRemoval(ctx, parent, []string{"api"}, otherDir); err == nil {
		t.Fatalf("must reject inspecting an unrelated directory without a matching manifest")
	}
	if _, err := RemoveMultiRepoWorktree(ctx, parent, []string{"api"}, otherDir); err == nil {
		t.Fatalf("must reject removing an unrelated directory without a matching manifest")
	}
	if _, err := os.Stat(otherDir); err != nil {
		t.Fatalf("unrelated directory must remain untouched: %v", err)
	}
}
