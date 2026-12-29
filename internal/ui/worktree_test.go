package coveui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"cove/internal/config"
	"cove/internal/git"
)

func TestRefreshMissingWorktrees(t *testing.T) {
	for _, tc := range []struct {
		locale, badge string
		dark          bool
	}{{"en", "Missing", false}, {"zh-Hans", "已失效", true}} {
		t.Run(tc.locale, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "project")
			initSynthGitRepo(t, root, "main")
			dir := t.TempDir()
			runSyntheticGit(t, root, "worktree", "add", "-b", "live", filepath.Join(dir, "live"))
			app, tester := newHeadlessApp(tc.dark, tc.locale)
			app.Repos = []Repo{{ID: "repo", Name: "Example", Path: root}}
			app.Threads = nil
			for _, name := range []string{"empty", "history", "busy", "draft"} {
				app.Threads = append(app.Threads, &Thread{ID: name, RepoID: "repo", Title: name, Branch: name,
					WorktreePath: filepath.Join(dir, name), Status: StatusReady})
			}
			app.threadByID("history").Messages = []*Message{{ID: "msg", IsUser: true, Text: "Keep this session"}}
			app.threadByID("busy").Status = StatusRunning
			app.resetChatPanes()
			app.selectThread("draft")
			app.activeTab().ComposerInput = "unfinished"
			app.Sync()
			tester.Frame()
			if err := tester.Click(app.tf("sidebar.syncRepo", map[string]any{"name": "Example"})); err != nil {
				t.Fatal(err)
			}
			frameUntil(t, tester, "repository refresh", func() bool { return app.threadByID("empty") == nil })
			if app.Repos[0].Name != "Example" {
				t.Fatalf("scan overwrote saved name: %q", app.Repos[0].Name)
			}
			app.diffRefreshWG.Wait()
			tester.Frame()
			if app.threadByID("empty") != nil || app.focusedPane().threadTabIndex("empty") >= 0 {
				t.Fatal("empty missing worktree or its tab survived refresh")
			}
			if len(app.Threads) != 3 || app.threadByID("history") == nil || app.threadByID("busy") == nil ||
				app.activeTab().ThreadID != "draft" || app.activeTab().ComposerInput != "unfinished" {
				t.Fatal("refresh lost a protected session or injected a placeholder thread")
			}
			if len(app.Repos[0].Worktrees) != 1 || app.Repos[0].Worktrees[0].Branch != "live" {
				t.Fatalf("refresh failed to track live worktree on repo: %+v", app.Repos[0].Worktrees)
			}
			if !tester.HasExactText(tc.badge) || len(app.existingWorktreesForRepo("repo")) != 1 {
				t.Fatal("missing worktrees should be labeled and excluded from new sessions")
			}
			if tester.HasExactText(app.tf("chat.emptyTitle", map[string]any{"branch": "draft"})) {
				t.Error("missing checkout still advertises a ready workspace")
			}
			if out := os.Getenv("COVE_SCREENSHOT_DIR"); out != "" {
				savePNG(t, filepath.Join(out, "missing-"+tc.locale+".png"), tester.Image())
			}
			app.sendMessageInTab(app.focusedPane(), app.activeTab())
			if app.activeTab().ComposerInput != "unfinished" {
				t.Fatal("sending to a missing directory discarded the draft")
			}
			runSyntheticGit(t, root, "worktree", "add", "-b", "history", filepath.Join(dir, "history"))
			app.refreshRepoWorktrees(app.Repos[0])
			frameUntil(t, tester, "recovered worktree", func() bool { return !app.threadByID("history").worktreeMissing })
			app.diffRefreshWG.Wait()
			if len(app.Threads) != 3 || len(app.threadByID("history").Messages) != 1 {
				t.Fatalf("restoring the checkout duplicated or lost its history: %+v", app.existingWorktreesForRepo("repo"))
			}
			tester.Frame()
			if !tester.HasExactText("live") {
				t.Fatal("discovered worktree never appeared in the sidebar")
			}
			runSyntheticGit(t, root, "worktree", "remove", filepath.Join(dir, "live"))
			if err := tester.Click(app.tf("sidebar.syncRepo", map[string]any{"name": "Example"})); err != nil {
				t.Fatal(err)
			}
			frameUntil(t, tester, "removed worktree to disappear from sidebar", func() bool {
				return len(app.Threads) == 3 && len(app.Repos[0].Worktrees) == 1 && !tester.HasExactText("live")
			})
			app.diffRefreshWG.Wait()
			runSyntheticGit(t, root, "show-ref", "--verify", "refs/heads/live")
		})
	}
}

func TestStartupPreservesMissingWorktreeHistory(t *testing.T) {
	root := filepath.Join(t.TempDir(), "project")
	initSynthGitRepo(t, root, "main")
	p := config.DefaultPreferences()
	p.Onboarded = true
	p.Repos = []config.SavedRepo{{ID: "repo", Name: "Example", Path: root}}
	p.Threads = []config.SavedThread{
		{ID: "history", RepoID: "repo", Branch: "old", WorktreePath: filepath.Join(root, "old"), Messages: []config.SavedMessage{{ID: "msg", Text: "saved"}}},
		{ID: "empty", RepoID: "repo", Branch: "empty", WorktreePath: filepath.Join(root, "empty")},
	}
	app, tester := newHeadlessApp(false, "en")
	path := filepath.Join(t.TempDir(), "preferences.json")
	app.ApplyPreferences(path, p)
	app.syncRealRepoAsync(app.Repos[0])
	frameUntil(t, tester, "startup scan", func() bool { return app.threadByID("empty") == nil })
	if app.Repos[0].Name != "Example" {
		t.Fatalf("scan overwrote saved name: %q", app.Repos[0].Name)
	}
	if len(app.Threads) != 1 || app.Threads[0].ID != "history" || len(app.Threads[0].Messages) != 1 {
		t.Fatal("expected startup to preserve only the missing worktree with history")
	}
	saved, err := config.Load(path)
	if err != nil || len(saved.Repos) != 1 || saved.Repos[0].Name != "Example" || len(saved.Threads) != 1 || len(saved.Threads[0].Messages) != 1 || saved.Threads[0].Messages[0].Text != "saved" {
		t.Fatalf("startup did not persist the retained history: %v", err)
	}
}

func TestWorktreeScanFailurePreservesSessions(t *testing.T) {
	app := NewApp()
	app.DisableLiveTerminal()
	root := filepath.Join(t.TempDir(), "unavailable")
	app.Repos = []Repo{{ID: "repo", Path: root}}
	th := &Thread{ID: "empty", RepoID: "repo", WorktreePath: filepath.Join(root, "task"), Status: StatusReady}
	app.Threads = []*Thread{th}
	synctest.Test(t, func(t *testing.T) {
		app.syncRealRepoAsync(app.Repos[0])
		synctest.Wait()
	})
	if app.threadByID(th.ID) != th || th.worktreeMissing {
		t.Fatal("failed scan should not remove or mark sessions")
	}
}

func TestWorktreeAliasSurvivesBranchChange(t *testing.T) {
	app := NewApp()
	app.DisableLiveTerminal()
	dir := t.TempDir()
	saved, listed := filepath.Join(dir, "alias"), filepath.Join(dir, "checkout")
	th := &Thread{ID: "history", RepoID: "repo", WorktreePath: saved, Branch: "before", Status: StatusReady}
	app.Threads = []*Thread{th}
	app.reconcileWorktrees("repo", map[string]string{saved: listed}, []git.WorktreeInfo{{Path: listed, Branch: "after"}})
	if !app.hasWorktreePath(listed) {
		t.Fatal("a branch change must not reimport the same checkout through a path alias")
	}
}

func TestMissingWorktreeWithSiblingHistoryPreservesGroup(t *testing.T) {
	app := NewApp()
	app.DisableLiveTerminal()
	path := filepath.Join(t.TempDir(), "missing")
	app.Threads = []*Thread{
		{ID: "empty", RepoID: "repo", WorktreePath: path, Status: StatusReady},
		{ID: "saved", RepoID: "repo", WorktreePath: path, SessionID: "mock-session", Status: StatusReady},
	}
	app.reconcileWorktrees("repo", map[string]string{path: ""}, nil)
	if len(app.Threads) != 2 || !app.Threads[0].worktreeMissing || !app.Threads[1].worktreeMissing {
		t.Fatal("a missing worktree with a saved session should retain its entire group")
	}
}

func TestDesktopWorktreeDeleteAnyway(t *testing.T) {
	for _, tc := range []struct {
		name, locale, openLabel, deleteLabel string
		dark                                 bool
	}{
		{"light-en", "en", "Delete Worktree", "Delete Anyway", false},
		{"dark-zh", "zh-Hans", "删除 Worktree", "直接删除", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			runSyntheticGit(t, root, "init", "-b", "main")
			runSyntheticGit(t, root, "commit", "--allow-empty", "-m", "initial")
			if err := os.WriteFile(filepath.Join(root, ".git", "info", "exclude"), []byte("draft.txt\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			branch, path, _, err := git.CreateWorktree(context.Background(), root, filepath.Join(t.TempDir(), "task"), "task/synthetic", "main", false)
			if err != nil {
				t.Fatal(err)
			}
			runSyntheticGit(t, path, "commit", "--allow-empty", "-m", "retain me")
			if err := os.WriteFile(filepath.Join(path, "draft.txt"), []byte("draft\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			app, tester := newHeadlessApp(tc.dark, tc.locale)
			thread := app.activeThread()
			thread.IsDemo, thread.Status = false, StatusReady
			thread.Branch, thread.WorktreePath, thread.BaseBranch = branch, path, "main"
			thread.Messages, thread.Files = nil, nil
			app.repoByID(thread.RepoID).Path = root
			app.ShowDiff = true
			sibling := &Thread{ID: "th-sibling", RepoID: thread.RepoID, Branch: branch, WorktreePath: path, Status: StatusReady}
			app.Threads = append(app.Threads, sibling)
			app.Sync()
			tester.Frame()
			synctest.Test(t, func(t *testing.T) {
				if err := tester.Click(tc.openLabel); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
			})
			tester.Advance(260 * time.Millisecond)
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				// The CPU renderer shares its worker pool across tests.
				savePNG(t, filepath.Join(dir, "cove-worktree-delete-anyway-"+tc.name+".png"), tester.Image())
			}
			synctest.Test(t, func(t *testing.T) {
				if err := tester.Click(tc.deleteLabel); err != nil {
					t.Fatalf("expected a direct delete action for protected files: %v", err)
				}
				synctest.Wait()
			})
			tester.Frame()
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("worktree directory still exists: %v", err)
			}
			if app.ConfirmDelete.Open || app.threadByID(thread.ID) != nil || app.threadByID(sibling.ID) != nil {
				t.Fatal("confirmed removal did not close the modal and remove the worktree sessions")
			}
			runSyntheticGit(t, root, "show-ref", "--verify", "refs/heads/"+branch)
		})
	}
}

func TestDesktopWorktreeRemovalRetainsSessionsOnRefusal(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	runSyntheticGit(t, root, "init", "-b", "main")
	runSyntheticGit(t, root, "commit", "--allow-empty", "-m", "initial")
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
		if !tester.HasText("Files with uncommitted changes (1).") || tester.HasExactText("Delete") || tester.HasExactText("Delete Anyway") {
			t.Fatal("uncommitted changes must leave only the refresh and cancel actions")
		}
		if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
			mode := "light"
			if dark {
				mode = "dark"
			}
			savePNG(t, filepath.Join(dir, "cove-worktree-protected-"+mode+".png"), tester.Image())
		}
		adapter := &desktopRemoteAdapter{app: app}
		deleteThread := func(discardIgnored bool) error {
			result := make(chan error, 1)
			go func() { result <- adapter.DeleteThread(t.Context(), thread.ID, true, discardIgnored) }()
			frameUntil(t, tester, "remote worktree removal", func() bool { return len(result) > 0 })
			return <-result
		}
		if err := deleteThread(false); !errors.Is(err, git.ErrWorktreeDirty) {
			t.Fatalf("wanted a dirty worktree error, got %v", err)
		}
		if app.threadByID(thread.ID) == nil || app.threadByID(sibling.ID) == nil {
			t.Fatal("sessions disappeared after Git refused removal")
		}
		if _, err := os.Stat(draft); err != nil {
			t.Fatalf("draft disappeared after refusal: %v", err)
		}
		if dark {
			if err := os.WriteFile(filepath.Join(root, ".git", "info", "exclude"), []byte("draft.txt\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			var ignored *git.WorktreeIgnoredError
			if err := deleteThread(false); !errors.As(err, &ignored) || ignored.Count != 1 {
				t.Fatalf("expected confirmation for one ignored path, got %v", err)
			}
			if err := deleteThread(true); err != nil {
				t.Fatal(err)
			}
			if app.threadByID(thread.ID) != nil || app.threadByID(sibling.ID) != nil {
				t.Fatal("removed worktree still has sessions")
			}
		}
	}
}

func TestAddLocalRepoErrorToastClassification(t *testing.T) {
	unavail := addLocalRepoErrorToast("zh-Hans", fmt.Errorf("%w: xcrun failed", git.ErrGitUnavailable))
	if !strings.Contains(unavail, "本机 Git 环境异常") || strings.Contains(unavail, "无法打开目录") {
		t.Fatalf("unexpected git unavailable toast: %q", unavail)
	}

	notRepo := addLocalRepoErrorToast("zh-Hans", fmt.Errorf("%w: fatal", git.ErrNotGitRepo))
	if !strings.Contains(notRepo, "无法打开目录") {
		t.Fatalf("unexpected not-a-repo toast: %q", notRepo)
	}

	other := addLocalRepoErrorToast("en", errors.New("detected dubious ownership"))
	if !strings.Contains(other, "dubious ownership") || strings.Contains(other, "Could not open folder") {
		t.Fatalf("unexpected generic git error toast: %q", other)
	}
}

func TestExistingWorktreePickerShowsDetachedWorktreeLabel(t *testing.T) {
	for _, tc := range []struct {
		name   string
		locale string
		dark   bool
	}{
		{"light-en", "en", false},
		{"dark-zh", "zh-Hans", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, tester := newHeadlessApp(tc.dark, tc.locale)
			defer app.Close()
			app.Repos = []Repo{{ID: "repo", Path: "/mock/project", Name: "Example", BaseBranch: "main"}}
			app.Threads = []*Thread{{
				ID:           "wt-detached",
				RepoID:       "repo",
				Title:        "Detached session",
				Branch:       "",
				BaseBranch:   "main",
				WorktreePath: "/mock/jj-checkout",
				Workspace:    WorkspaceWorktree,
				Status:       StatusReady,
			}}
			app.resetChatPanes()
			tab := app.openBlankTab(app.focusedPane())
			tab.NewRepoIdx = 0
			tab.NewSessionMode = NewSessionExistingWorktree
			app.syncExistingWorktreeTarget(tab, app.Repos[0])
			app.Sync()
			tester.Frame()

			opts := app.existingWorktreesForRepo("repo")
			if len(opts) != 1 || opts[0].ShortBranch != "jj-checkout" {
				t.Fatalf("existingWorktreesForRepo = %+v, want single option labeled jj-checkout", opts)
			}
			if tester.HasText(app.t("blank.noExistingWorktrees")) {
				t.Fatalf("detached worktree pill fell back to empty state %q", app.t("blank.noExistingWorktrees"))
			}
			if !tester.HasExactText("jj-checkout ▾") {
				t.Fatalf("expected detached worktree pill %q to be visible", "jj-checkout ▾")
			}

			// Open existing-worktree picker and verify the option row has a visible label.
			if err := tester.Click("jj-checkout ▾"); err != nil {
				t.Fatalf("click detached worktree pill: %v", err)
			}
			tester.Frame()
			if !app.SimplePicker.Open || app.SimplePicker.Kind != "worktree" {
				t.Fatalf("expected worktree picker to open, got %+v", app.SimplePicker)
			}
			if !tester.HasExactText("jj-checkout") {
				t.Fatalf("expected picker row labeled %q", "jj-checkout")
			}

			// Custom sidebar worktree rename must also appear in both picker and pill.
			key := worktreeGroupKey(app.Threads[0])
			app.WorktreeNames = map[string]string{key: "Custom JJ"}
			app.Sync()
			tester.Frame()
			if !tester.HasExactText("Custom JJ ▾") {
				t.Fatalf("expected renamed detached worktree pill %q", "Custom JJ ▾")
			}
			if !tester.HasExactText("Custom JJ") {
				t.Fatalf("expected renamed detached worktree picker row %q", "Custom JJ")
			}

			// Starting a session in this detached worktree must not invent a random branch name.
			app.SimplePicker.Open = false
			tab.NewPrompt = "inspect detached workspace"
			app.createThreadInTab(app.focusedPane(), tab)
			app.Sync()
			tester.Frame()
			created := app.activeThread()
			if created == nil || created.WorktreePath != "/mock/jj-checkout" {
				t.Fatalf("unexpected created thread: %+v", created)
			}
			if created.Branch != "" {
				t.Fatalf("expected detached worktree session to keep empty Branch, got %q", created.Branch)
			}
		})
	}
}

func TestDeleteWorktreeReconcilesNestedWorktrees(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "project")
	initSynthGitRepo(t, root, "main")
	if err := os.WriteFile(filepath.Join(root, ".git", "info", "exclude"), []byte(".worktree/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	parentDir := filepath.Join(t.TempDir(), "parent")
	emptyNested := filepath.Join(parentDir, ".worktree", "empty-sub")
	historyNested := filepath.Join(parentDir, ".worktree", "history-sub")
	runSyntheticGit(t, root, "worktree", "add", "-b", "parent", parentDir, "main")
	runSyntheticGit(t, root, "worktree", "add", "-b", "empty-sub", emptyNested, "main")
	runSyntheticGit(t, root, "worktree", "add", "-b", "history-sub", historyNested, "main")

	// Simulate canonical vs symlinked path mismatch (e.g. /var vs /private/var on macOS).
	emptyNestedCanon, err := filepath.EvalSymlinks(emptyNested)
	if err != nil {
		emptyNestedCanon = emptyNested
	}

	app, tester := newHeadlessApp(false, "en")
	defer app.Close()
	app.Repos = []Repo{{ID: "repo", Name: "Example", Path: root, BaseBranch: "main"}}
	parentTh := &Thread{ID: "parent", RepoID: "repo", Title: "parent", Branch: "parent", BaseBranch: "main", WorktreePath: parentDir, Status: StatusReady}
	emptyTh := &Thread{ID: "empty-sub", RepoID: "repo", Title: "empty-sub", Branch: "empty-sub", BaseBranch: "main", WorktreePath: emptyNestedCanon, Status: StatusReady}
	historyTh := &Thread{
		ID: "history-sub", RepoID: "repo", Title: "history-sub", Branch: "history-sub", BaseBranch: "main", WorktreePath: historyNested, Status: StatusReady,
		Messages: []*Message{{ID: "msg-1", IsUser: true, Text: "Keep me"}},
	}
	app.Threads = []*Thread{parentTh, emptyTh, historyTh}
	app.WorktreeCardCollapsed = map[string]bool{threadWorktreeKey(emptyTh): true}
	app.resetChatPanes()
	app.Sync()
	tester.Frame()

	done := make(chan error, 1)
	app.deleteThreadByID(ctx, parentTh.ID, true, func(_ git.WorktreeRemoval, err error) {
		done <- err
	})
	frameUntil(t, tester, "parent worktree removal", func() bool { return len(done) > 0 })
	if err := <-done; err != nil {
		t.Fatalf("deleteThreadByID: %v", err)
	}
	tester.Frame()

	if app.threadByID("parent") != nil {
		t.Fatal("deleted parent worktree thread still present")
	}
	if app.threadByID("empty-sub") != nil {
		t.Fatal("empty nested worktree survived parent worktree deletion")
	}
	if _, ok := app.WorktreeCardCollapsed[threadWorktreeKey(emptyTh)]; ok {
		t.Fatal("collapsed state for removed empty nested worktree was not cleaned up")
	}
	kept := app.threadByID("history-sub")
	if kept == nil || !kept.worktreeMissing || len(kept.Messages) != 1 {
		t.Fatalf("nested worktree with history should be preserved and marked missing, got %+v", kept)
	}
}

func TestDeleteLastSessionKeepsWorktreeWithoutPlaceholder(t *testing.T) {
	for _, tc := range []struct {
		name   string
		locale string
		dark   bool
	}{
		{"light-en", "en", false},
		{"dark-zh", "zh-Hans", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "project")
			initSynthGitRepo(t, root, "main")
			wtDir := filepath.Join(t.TempDir(), "alpha")
			runSyntheticGit(t, root, "worktree", "add", "-b", "feat/alpha", wtDir, "main")

			prefsPath := filepath.Join(t.TempDir(), "preferences.json")
			app, tester := newHeadlessApp(tc.dark, tc.locale)
			defer app.Close()
			app.PrefsPath = prefsPath
			app.Repos = []Repo{{ID: "repo-1", Name: "example/project", Path: root, BaseBranch: "main"}}
			app.Threads = []*Thread{{
				ID:           "th-alpha",
				RepoID:       "repo-1",
				Title:        "Investigate auth bug",
				Branch:       "feat/alpha",
				BaseBranch:   "main",
				WorktreePath: wtDir,
				Workspace:    WorkspaceWorktree,
				Provider:     ProviderClaude,
				ModelLabel:   "Claude Code",
				Status:       StatusReady,
				Messages:     []*Message{{ID: "m1", IsUser: true, Text: "Check login handler"}},
			}}
			app.resetChatPanes()
			app.Sync()
			tester.Frame()

			// Delete the only session in feat/alpha via the 2-step sidebar quick-remove button.
			rmLabel := app.tf("sidebar.removeSession", map[string]any{"title": "Investigate auth bug"})
			if err := tester.Click(rmLabel); err != nil {
				t.Fatalf("arm remove last session: %v", err)
			}
			if err := tester.Click(rmLabel); err != nil {
				t.Fatalf("confirm remove last session: %v", err)
			}
			tester.Frame()

			if len(app.Threads) != 0 {
				t.Fatalf("expected 0 threads after deleting last session, got %d", len(app.Threads))
			}
			if !tester.HasExactText("alpha") {
				t.Fatalf("worktree 'alpha' disappeared from sidebar after deleting its last session")
			}
			if tester.HasExactText("Claude Code") {
				t.Fatalf("unexpected synthetic 'Claude Code' placeholder appeared after deleting last session")
			}

			// Refreshing the repository from disk must keep 'alpha' visible and MUST NOT
			// inject a synthetic placeholder session.
			if err := tester.Click(app.tf("sidebar.syncRepo", map[string]any{"name": "example/project"})); err != nil {
				t.Fatalf("click syncRepo: %v", err)
			}
			frameUntil(t, tester, "repo sync completes", func() bool {
				return len(app.Repos[0].Branches) > 0
			})
			tester.Frame()

			if len(app.Threads) != 0 {
				t.Fatalf("repo sync injected synthetic placeholder thread(s): %+v", app.Threads)
			}
			if !tester.HasExactText("alpha") {
				t.Fatalf("worktree 'alpha' missing from sidebar after repo sync")
			}
			if tester.HasExactText("Claude Code") {
				t.Fatalf("repo sync surfaced a fake 'Claude Code' placeholder session")
			}

			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "cove-empty-worktree-"+tc.name+".png"), tester.Image())
			}

			// Status filters (Waiting / Running) must hide 0-session worktrees and empty projects,
			// while switching back to All shows 'alpha' again.
			for _, filterKey := range []string{"sidebar.filterWaiting", "sidebar.filterRunning"} {
				if err := tester.Click(app.t(filterKey)); err != nil {
					t.Fatalf("click %s: %v", filterKey, err)
				}
				if tester.HasExactText("alpha") || tester.HasExactText("example/project") {
					t.Fatalf("0-session worktree/project should be hidden under %s", filterKey)
				}
			}
			if err := tester.Click(app.t("sidebar.filterAll")); err != nil {
				t.Fatalf("click filterAll: %v", err)
			}
			if !tester.HasExactText("alpha") {
				t.Fatalf("worktree 'alpha' did not reappear under All filter")
			}

			// Restart persistence: saving and reloading keeps the 0-session worktree without placeholders.
			loaded, err := config.Load(prefsPath)
			if err != nil {
				t.Fatalf("config.Load: %v", err)
			}
			reloaded, reloadedTester := newHeadlessApp(tc.dark, tc.locale)
			defer reloaded.Close()
			reloaded.ApplyPreferences(prefsPath, loaded)
			reloadedTester.Frame()
			if len(reloaded.Threads) != 0 {
				t.Fatalf("reloaded app unexpectedly has %d threads", len(reloaded.Threads))
			}
			if !reloadedTester.HasExactText("alpha") {
				t.Fatalf("reloaded app lost 0-session worktree 'alpha'")
			}

			// Starting a new chat from the 0-session worktree works cleanly via its '+' button.
			wantWtDir := cleanWorktreePath(wtDir)
			if canon, err := filepath.EvalSymlinks(wantWtDir); err == nil {
				wantWtDir = filepath.Clean(canon)
			}
			addLabel := app.tf("sidebar.newSessionInWorktree", map[string]any{"branch": "alpha"})
			if err := tester.Click(addLabel); err != nil {
				t.Fatalf("click new session in empty worktree: %v", err)
			}
			tab := app.activeTab()
			if tab == nil || tab.NewSessionMode != NewSessionExistingWorktree || !sameWorktreePath(tab.TargetWorktreePath, wantWtDir) || tab.TargetWorktreePath != filepath.Clean(tab.TargetWorktreePath) {
				t.Fatalf("expected blank tab targeted at empty worktree %q, got %+v", wantWtDir, tab)
			}
			tab.NewPrompt = "Add unit tests"
			app.createThreadInTab(app.focusedPane(), tab)
			app.Sync()
			tester.Frame()
			if len(app.Threads) != 1 || !sameWorktreePath(app.Threads[0].WorktreePath, wantWtDir) {
				t.Fatalf("expected 1 new session attached to %q, got %+v", wantWtDir, app.Threads)
			}
			if !tester.HasText("Add unit tests") {
				t.Fatalf("new session not rendered under worktree 'alpha'")
			}

			// Clicking the 0-session worktree header directly also opens a new session tab for it.
			app.deleteSessionOnly(app.Threads[0].ID)
			app.Sync()
			tester.Frame()
			if len(app.Threads) != 0 || !tester.HasExactText("alpha") {
				t.Fatalf("expected 0 sessions with worktree 'alpha' still visible")
			}
			if err := tester.Click("alpha"); err != nil {
				t.Fatalf("click empty worktree header: %v", err)
			}
			tab = app.activeTab()
			if tab == nil || tab.NewSessionMode != NewSessionExistingWorktree || !sameWorktreePath(tab.TargetWorktreePath, wantWtDir) {
				t.Fatalf("clicking empty worktree header should target %q, got %+v", wantWtDir, tab)
			}

			// Delete the 0-session worktree itself via its trash action.
			delAction := app.tf("sidebar.deleteWorktreeAction", map[string]any{"branch": "alpha"})
			if err := tester.Click(delAction); err != nil {
				t.Fatalf("click delete empty worktree: %v", err)
			}
			frameUntil(t, tester, "empty worktree removal inspection", func() bool {
				return app.ConfirmDelete.Open && !app.ConfirmDelete.Checking
			})
			if err := tester.Click(app.t("confirm.deleteAction")); err != nil {
				t.Fatalf("confirm delete empty worktree: %v", err)
			}
			frameUntil(t, tester, "empty worktree removed", func() bool {
				return !app.ConfirmDelete.Open && !app.ConfirmDelete.Removing && !tester.HasExactText("alpha")
			})
			if _, err := os.Stat(wtDir); !os.IsNotExist(err) {
				t.Fatalf("expected worktree dir %q removed from disk, err=%v", wtDir, err)
			}
		})
	}
}

func TestExternalWorktreeRemovalHidesEmptyWorktreeOnSync(t *testing.T) {
	root := filepath.Join(t.TempDir(), "project")
	initSynthGitRepo(t, root, "main")
	wtDir := filepath.Join(t.TempDir(), "beta")
	runSyntheticGit(t, root, "worktree", "add", "-b", "feat/beta", wtDir, "main")

	app, tester := newHeadlessApp(false, "en")
	defer app.Close()
	app.Repos = []Repo{{ID: "repo-1", Name: "example/project", Path: root, BaseBranch: "main"}}
	app.Threads = nil
	app.resetChatPanes()
	app.syncRealRepoAsync(app.Repos[0])
	frameUntil(t, tester, "discover empty worktree beta", func() bool {
		return tester.HasExactText("beta")
	})
	if len(app.Threads) != 0 {
		t.Fatalf("expected 0 threads after discovering worktree beta, got %d", len(app.Threads))
	}

	// Remove the worktree outside Cove via git and refresh.
	runSyntheticGit(t, root, "worktree", "remove", wtDir)
	app.syncRealRepoAsync(app.Repos[0])
	frameUntil(t, tester, "remove beta on sync", func() bool {
		return !tester.HasExactText("beta")
	})
	if len(app.Threads) != 0 {
		t.Fatalf("expected 0 threads after removing worktree beta, got %d", len(app.Threads))
	}
}

func TestUpgradeCleansLegacyPlaceholderThreadOnSync(t *testing.T) {
	root := filepath.Join(t.TempDir(), "project")
	initSynthGitRepo(t, root, "main")
	legacyDir := filepath.Join(t.TempDir(), "legacy")
	realDir := filepath.Join(t.TempDir(), "real")
	runSyntheticGit(t, root, "worktree", "add", "-b", "feat/legacy", legacyDir, "main")
	runSyntheticGit(t, root, "worktree", "add", "-b", "feat/real", realDir, "main")

	app, tester := newHeadlessApp(false, "en")
	defer app.Close()
	app.Repos = []Repo{{ID: "repo-1", Name: "example/project", Path: root, BaseBranch: "main"}}
	app.Threads = []*Thread{
		{
			ID:           "th-real",
			RepoID:       "repo-1",
			Title:        "Real conversation",
			Branch:       "feat/real",
			BaseBranch:   "main",
			WorktreePath: realDir,
			Workspace:    WorkspaceWorktree,
			Provider:     ProviderClaude,
			ModelLabel:   "Claude Code",
			Status:       StatusReady,
			Messages:     []*Message{{ID: "m1", IsUser: true, Text: "Hello"}},
		},
		{
			ID:           "th-placeholder",
			RepoID:       "repo-1",
			Title:        "feat/legacy",
			Branch:       "feat/legacy",
			BaseBranch:   "main",
			WorktreePath: legacyDir,
			Workspace:    WorkspaceWorktree,
			Provider:     ProviderClaude,
			ModelLabel:   "Claude Code",
			Status:       StatusReady,
		},
	}
	app.Panes = []*ChatPane{{ID: "pane-1", Tabs: []*ChatTab{{ID: "tab-1", ThreadID: "th-real"}}}}
	app.ActiveThreadID = "th-real"
	app.Sync()
	tester.Frame()

	app.syncRealRepoAsync(app.Repos[0])
	frameUntil(t, tester, "legacy placeholder cleaned", func() bool {
		return app.threadByID("th-placeholder") == nil
	})
	tester.Frame()

	if app.threadByID("th-real") == nil {
		t.Fatal("real session was unexpectedly removed")
	}
	if !tester.HasExactText("legacy") || !tester.HasExactText("real") {
		t.Fatal("both worktrees should remain visible in sidebar")
	}
	if tester.HasExactText("Claude Code") {
		t.Fatal("legacy placeholder label 'Claude Code' should no longer appear")
	}
}

func TestSyncRepoWorktreesNormalizesPaths(t *testing.T) {
	wtDir := filepath.Join(t.TempDir(), "alpha")
	app := NewApp()
	app.DisableLiveTerminal()
	defer app.Close()
	app.Repos = []Repo{{ID: "repo-1", Name: "example/project", Path: t.TempDir(), BaseBranch: "main"}}
	app.Threads = nil

	// Record with OS-native path, attach a custom sidebar name, then sync with
	// a slash-formatted porcelain path (as emitted by git on Windows).
	app.recordRepoWorktree("repo-1", RepoWorktree{Path: wtDir, Branch: "feat/alpha", BaseBranch: "develop"})
	wtKey := normalizeWorktreeKey("repo-1", wtDir, "feat/alpha")
	app.WorktreeNames = map[string]string{wtKey: "Custom Alpha"}

	porcelainPath := filepath.ToSlash(wtDir)
	app.syncRepoWorktrees("repo-1", nil, []git.WorktreeInfo{{Path: porcelainPath, Branch: "feat/alpha"}})

	if len(app.Repos[0].Worktrees) != 1 {
		t.Fatalf("expected 1 worktree after slash-path sync, got %+v", app.Repos[0].Worktrees)
	}
	got := app.Repos[0].Worktrees[0]
	if got.Path != filepath.Clean(wtDir) {
		t.Fatalf("expected OS-cleaned path %q, got %q", filepath.Clean(wtDir), got.Path)
	}
	if got.BaseBranch != "develop" {
		t.Fatalf("expected BaseBranch preserved as 'develop', got %q", got.BaseBranch)
	}
	if app.WorktreeNames[wtKey] != "Custom Alpha" {
		t.Fatalf("expected custom worktree name preserved, got %v", app.WorktreeNames)
	}
	if !app.removeRepoWorktree("repo-1", porcelainPath) || len(app.Repos[0].Worktrees) != 0 {
		t.Fatalf("expected removeRepoWorktree to match slash-formatted path, remaining=%+v", app.Repos[0].Worktrees)
	}
}
