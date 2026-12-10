package coveui

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"cove/internal/git"
)

func TestDesktopWorktreeRemovalRetainsSessionsOnRefusal(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"-c", "user.name=Synthetic", "-c", "user.email=test@example.test", "commit", "--allow-empty", "-m", "initial"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	branch, path, _, err := git.CreateWorktree(ctx, root, filepath.Join(t.TempDir(), "task"), "task/synthetic", "main", false)
	if err != nil {
		t.Fatal(err)
	}
	draft := filepath.Join(path, "draft.txt")
	if err := os.WriteFile(draft, []byte("draft\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, dark := range []bool{false, true} {
		app, tester := newHeadlessApp(dark, "en")
		thread := app.activeThread()
		thread.IsDemo, thread.Status = false, StatusReady
		thread.Branch, thread.WorktreePath, thread.BaseBranch = branch, path, "main"
		thread.Messages, thread.Files = nil, nil
		app.repoByID(thread.RepoID).Path = root
		app.ShowDiff = true
		sibling := &Thread{ID: "th-sibling", RepoID: thread.RepoID, Branch: branch, WorktreePath: path, Status: StatusReady}
		app.Threads = append(app.Threads, sibling)
		preview, err := git.InspectWorktreeRemoval(ctx, root, path, "main")
		if err != nil || preview.Uncommitted != 1 {
			t.Fatalf("preview = %+v, %v", preview, err)
		}
		app.ConfirmDelete = ConfirmDeleteState{Open: true, ThreadID: thread.ID, Branch: branch, WorktreePath: path, Inspection: preview}
		app.Sync()
		tester.Advance(260 * time.Millisecond)
		if !tester.HasText("Files with uncommitted changes (1). Commit or move your changes, then refresh.") || tester.HasExactText("Delete") {
			t.Fatal("dirty worktree dialog did not display the conflict and hide deletion")
		}
		if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
			mode := "light"
			if dark {
				mode = "dark"
			}
			savePNG(t, filepath.Join(dir, "cove-worktree-protected-"+mode+".png"), tester.Image())
		}
		if err := (&desktopRemoteAdapter{app: app}).DeleteThread(ctx, thread.ID, true); !errors.Is(err, git.ErrWorktreeDirty) {
			t.Fatalf("wanted a dirty worktree error, got %v", err)
		}
		if app.threadByID(thread.ID) == nil || app.threadByID(sibling.ID) == nil {
			t.Fatal("sessions disappeared after Git refused removal")
		}
		if _, err := os.Stat(draft); err != nil {
			t.Fatalf("draft disappeared after refusal: %v", err)
		}
		if dark {
			if err := os.Remove(draft); err != nil {
				t.Fatal(err)
			}
			if err := (&desktopRemoteAdapter{app: app}).DeleteThread(ctx, thread.ID, true); err != nil {
				t.Fatal(err)
			}
			if app.threadByID(thread.ID) != nil || app.threadByID(sibling.ID) != nil {
				t.Fatal("removed worktree still has sessions")
			}
		}
	}
}
