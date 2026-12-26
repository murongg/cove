package coveui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cove/internal/agent"
	"cove/internal/config"
	"cove/internal/git"

	"github.com/egoist/mygo/ui"
)

func TestMoveThreadBetweenProjectsAndWorkspaces(t *testing.T) {
	app := NewApp()
	defer app.Close()
	app.DisableLiveTerminal()
	app.ShowOnboarding = false

	th := app.threadByID("th-1")
	if th == nil {
		t.Fatal("seed thread th-1 not found")
	}
	th.Status = StatusReady
	th.SessionID = "sess-old-1"
	th.ReviewNotes = []config.SavedReviewNote{{ID: "rn-1", Text: "old note"}}
	origTitle := th.Title
	origMsgCount := len(th.Messages)

	// Move from repo-1 worktree to repo-2 main directory.
	if !app.moveThread(th, MoveSessionTarget{Kind: MoveTargetMainRepo, RepoID: "repo-2"}) {
		t.Fatal("expected moveThread to repo-2 main dir to succeed")
	}
	if th.RepoID != "repo-2" || th.Workspace != WorkspaceMainRepo || th.WorktreePath != "~/code/web-console" {
		t.Fatalf("unexpected moved thread state: repo=%q ws=%q path=%q", th.RepoID, th.Workspace, th.WorktreePath)
	}
	if th.Branch != "main" || th.BaseBranch != "main" {
		t.Fatalf("unexpected branch metadata after move to main: branch=%q base=%q", th.Branch, th.BaseBranch)
	}
	if th.Title != origTitle || len(th.Messages) != origMsgCount {
		t.Fatalf("move must preserve title and messages: title=%q msgs=%d", th.Title, len(th.Messages))
	}
	if th.SessionID != "" {
		t.Fatalf("expected SessionID to reset when directory changes, got %q", th.SessionID)
	}
	if !th.ContextCarryover {
		t.Fatal("expected ContextCarryover=true when moving a non-empty thread to a new directory")
	}
	if len(th.Files) != 0 || len(th.ReviewNotes) != 0 {
		t.Fatalf("expected stale diffs and review notes cleared, got files=%d notes=%d", len(th.Files), len(th.ReviewNotes))
	}

	// Moving to the same destination is a no-op.
	if app.moveThread(th, MoveSessionTarget{Kind: MoveTargetMainRepo, RepoID: "repo-2"}) {
		t.Fatal("expected moving to current destination to be a no-op")
	}

	// Move into an existing worktree in repo-2.
	wt := app.existingWorktreesForRepo("repo-2")
	if len(wt) == 0 {
		t.Fatal("expected at least one existing worktree in repo-2")
	}
	if !app.moveThread(th, MoveSessionTarget{
		Kind:         MoveTargetExistingWorktree,
		RepoID:       wt[0].RepoID,
		Branch:       wt[0].Branch,
		BaseBranch:   wt[0].BaseBranch,
		WorktreePath: wt[0].WorktreePath,
	}) {
		t.Fatal("expected moveThread to existing worktree to succeed")
	}
	if th.Workspace != WorkspaceWorktree || th.Branch != wt[0].Branch || th.WorktreePath != wt[0].WorktreePath {
		t.Fatalf("unexpected state after move to worktree: ws=%q branch=%q path=%q", th.Workspace, th.Branch, th.WorktreePath)
	}

	// Move to Quick Chat (Chats).
	if !app.moveThread(th, MoveSessionTarget{Kind: MoveTargetQuickChat}) {
		t.Fatal("expected moveThread to quick chat to succeed")
	}
	if !th.isQuickChat() || th.RepoID != "" || th.WorktreePath != "" || th.Branch != "" || th.BaseBranch != "" {
		t.Fatalf("unexpected quick chat state: ws=%q repo=%q path=%q branch=%q", th.Workspace, th.RepoID, th.WorktreePath, th.Branch)
	}
	if app.ChatsSectionCollapsed {
		t.Fatal("expected Chats section to expand after moving session into Chats")
	}
}

func TestMoveImportedQuickChatIntoMatchingRepoPreservesSessionID(t *testing.T) {
	dir := t.TempDir()
	app := NewApp()
	defer app.Close()
	app.DisableLiveTerminal()
	app.ShowOnboarding = false
	app.Repos = []Repo{{ID: "repo-local", Name: "local", Path: dir, NonGit: true}}
	th := &Thread{
		ID:          "th-imp",
		Title:       "Imported chat",
		Workspace:   WorkspaceQuick,
		Provider:    ProviderClaude,
		SessionID:   "claude-sess-42",
		ImportedDir: new(dir),
		Status:      StatusReady,
		Messages:    []*Message{{ID: "m1", IsUser: true, Text: "hello"}},
	}
	app.Threads = []*Thread{th}

	if !app.moveThread(th, MoveSessionTarget{Kind: MoveTargetMainRepo, RepoID: "repo-local"}) {
		t.Fatal("expected moveThread to matching local repo to succeed")
	}
	if th.SessionID != "claude-sess-42" {
		t.Fatalf("expected SessionID preserved when effective directory is unchanged, got %q", th.SessionID)
	}
	if th.ContextCarryover {
		t.Fatal("expected ContextCarryover=false when effective directory is unchanged")
	}
	if th.ImportedDir != nil {
		t.Fatalf("expected ImportedDir cleared after adopting into repo, got %v", th.ImportedDir)
	}
}

func TestMoveThreadBlockedWhileRunningOrQueued(t *testing.T) {
	app := NewApp()
	defer app.Close()
	app.DisableLiveTerminal()
	app.ShowOnboarding = false
	th := app.threadByID("th-1")

	th.Status = StatusRunning
	if app.canMoveThread(th) {
		t.Fatal("running thread must not be movable")
	}
	if app.moveThread(th, MoveSessionTarget{Kind: MoveTargetQuickChat}) {
		t.Fatal("moveThread must refuse running thread")
	}

	th.Status = StatusReady
	th.Queue = []QueuedMessage{{ID: "q1", Text: "pending"}}
	if app.canMoveThread(th) {
		t.Fatal("thread with queued messages must not be movable")
	}
}

func TestMoveThreadCarryoverInjectedOnNextTurnAndPersisted(t *testing.T) {
	tmp := t.TempDir()
	prefsPath := filepath.Join(tmp, "preferences.json")
	repo1 := filepath.Join(tmp, "repo-a")
	repo2 := filepath.Join(tmp, "repo-b")
	if err := os.MkdirAll(repo1, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repo2, 0o755); err != nil {
		t.Fatal(err)
	}

	started := make(chan agent.RunRequest, 1)
	runner := &recordingMoveRunner{onRun: func(req agent.RunRequest) { started <- req }}

	app := NewApp()
	defer app.Close()
	app.DisableLiveTerminal()
	app.ShowOnboarding = false
	app.PrefsPath = prefsPath
	app.Runner = runner
	app.Repos = []Repo{
		{ID: "r1", Name: "repo-a", Path: repo1, NonGit: true},
		{ID: "r2", Name: "repo-b", Path: repo2, NonGit: true},
	}
	th := &Thread{
		ID:           "th-real",
		RepoID:       "r1",
		Title:        "Migrate auth",
		Workspace:    WorkspaceMainRepo,
		WorktreePath: repo1,
		Provider:     ProviderClaude,
		SessionID:    "old-claude-session",
		Status:       StatusReady,
		Messages: []*Message{
			{ID: "u1", IsUser: true, Text: "We need JWT key rotation"},
			{ID: "a1", IsUser: false, Text: "Drafted rotation plan using JWKS."},
		},
	}
	app.Threads = []*Thread{th}

	if !app.moveThread(th, MoveSessionTarget{Kind: MoveTargetMainRepo, RepoID: "r2"}) {
		t.Fatal("expected moveThread to r2 to succeed")
	}
	if !th.ContextCarryover {
		t.Fatal("expected ContextCarryover=true after cross-dir move")
	}

	// Wait for the async preference write to flush, then reload from disk to
	// verify moved location & carryover survive restart.
	saved := make(chan error, 1)
	app.savePreferencesAfter(func(err error) { saved <- err })
	if err := <-saved; err != nil {
		t.Fatalf("savePreferences: %v", err)
	}
	loaded, err := config.Load(prefsPath)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	reloaded := NewApp()
	defer reloaded.Close()
	reloaded.DisableLiveTerminal()
	reloaded.Runner = runner
	reloaded.ApplyPreferences(prefsPath, loaded)
	rth := reloaded.threadByID("th-real")
	if rth == nil {
		t.Fatal("reloaded thread not found")
	}
	if rth.RepoID != "r2" || rth.WorktreePath != repo2 || !rth.ContextCarryover {
		t.Fatalf("reloaded thread mismatch: repo=%q path=%q carryover=%v", rth.RepoID, rth.WorktreePath, rth.ContextCarryover)
	}

	// Dispatch next user message and verify prior conversation context is carried over once.
	reloaded.dispatchPromptToThread(nil, rth, "Now wire it into middleware", nil, nil)
	runHandle := rth.RunHandle
	captured := <-started
	// Wait for the turn completion goroutine (EventDone -> savePreferences) and
	// reloaded's async save queue to finish before TempDir cleanup on Windows.
	if runHandle != nil {
		<-runHandle.Done()
	}
	saved2 := make(chan error, 1)
	reloaded.savePreferencesAfter(func(err error) { saved2 <- err })
	<-saved2
	if rth.ContextCarryover {
		t.Fatal("expected ContextCarryover cleared after first turn in new dir")
	}
	if captured.WorktreePath != repo2 {
		t.Fatalf("expected agent to run in %q, got %q", repo2, captured.WorktreePath)
	}
	if captured.SessionID != "" {
		t.Fatalf("expected fresh CLI session ID, got %q", captured.SessionID)
	}
	if !strings.Contains(captured.Prompt, "We need JWT key rotation") || !strings.Contains(captured.Prompt, "Now wire it into middleware") {
		t.Fatalf("expected prompt to carry over prior history and include new message, got:\n%s", captured.Prompt)
	}
}

func TestMoveThreadToNewWorktreeCreatesWorktreeWithoutClobberingTitle(t *testing.T) {
	tmp := t.TempDir()
	repoDir := filepath.Join(tmp, "target-repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runSyntheticGit(t, repoDir, "init", "-b", "main")
	runSyntheticGit(t, repoDir, "commit", "--allow-empty", "-m", "initial")

	app := NewApp()
	defer app.Close()
	app.DisableLiveTerminal()
	app.ShowOnboarding = false
	app.WorktreeRoot = filepath.Join(tmp, "worktrees")
	app.Repos = []Repo{{ID: "r-git", Name: "target-repo", Path: repoDir, BaseBranch: "main", CurrentBranch: "main", Branches: []string{"main"}}}
	th := &Thread{
		ID:        "th-move-wt",
		Title:     "Keep My Custom Work Title",
		Workspace: WorkspaceQuick,
		Provider:  ProviderClaude,
		Status:    StatusReady,
		Messages:  []*Message{{ID: "u1", IsUser: true, Text: "Hello"}},
	}
	app.Threads = []*Thread{th}

	done := make(chan struct{})
	app.moveWorktreeDoneHook = func(moved *Thread, err error) {
		if err != nil {
			t.Errorf("create worktree for moved thread failed: %v", err)
		}
		close(done)
	}
	if !app.moveThread(th, MoveSessionTarget{Kind: MoveTargetNewWorktree, RepoID: "r-git", Branch: "feat/moved-session", BaseBranch: "main"}) {
		t.Fatal("expected moveThread to new worktree to succeed")
	}
	<-done

	if th.RepoID != "r-git" || th.Workspace != WorkspaceWorktree || th.WorktreeCreating {
		t.Fatalf("unexpected thread state after new worktree move: repo=%q ws=%q creating=%v", th.RepoID, th.Workspace, th.WorktreeCreating)
	}
	if th.Title != "Keep My Custom Work Title" {
		t.Fatalf("expected original title preserved, got %q", th.Title)
	}
	if _, err := os.Stat(th.WorktreePath); err != nil {
		t.Fatalf("expected created worktree path %q to exist: %v", th.WorktreePath, err)
	}
	if info, err := git.ListWorktrees(context.Background(), repoDir); err != nil || len(info) != 1 || info[0].Branch != "feat/moved-session" {
		t.Fatalf("expected linked git worktree registered, got %+v err=%v", info, err)
	}
}

type recordingMoveRunner struct {
	onRun func(agent.RunRequest)
}

func (r *recordingMoveRunner) Start(_ context.Context, req agent.RunRequest, onEvent func(agent.Event)) (*agent.RunHandle, error) {
	if r.onRun != nil {
		r.onRun(req)
	}
	done := make(chan struct{})
	close(done)
	if onEvent != nil {
		onEvent(agent.Event{Kind: agent.EventDone})
	}
	return agent.NewRunHandle(func() {}, done), nil
}

func TestSidebarDragSessionToRepoWorktreeAndChats(t *testing.T) {
	app, tester := newHeadlessApp(false, "en")
	// Make th-1 ready so it can be dragged and moved.
	th := app.threadByID("th-1")
	if th == nil {
		t.Fatal("seed thread th-1 not found")
	}
	th.Status = StatusReady
	th.Title = "Draggable Session"
	app.Sync()
	tester.Frame()

	// 1. Drag th-1 from repo-1 onto repo-2's header -> moves to repo-2 main directory.
	shotDir := os.Getenv("COVE_SCREENSHOT_DIR")
	srcRect, ok := tester.Find("Draggable Session")
	if !ok {
		t.Fatal("sidebar row for Draggable Session not found")
	}
	repo2Rect, ok := tester.Find("acme/web-console")
	if !ok {
		t.Fatal("repo-2 header not found")
	}
	fromX, fromY := srcRect.X+srcRect.W*0.4, srcRect.Y+srcRect.H/2
	toX, toY := repo2Rect.X+repo2Rect.W*0.4, repo2Rect.Y+repo2Rect.H/2
	tester.Press(ui.Point{X: fromX, Y: fromY}, 0)
	for k := 1; k <= 5; k++ {
		f := float32(k) / 5
		tester.MoveTo(ui.Point{X: fromX + (toX-fromX)*f, Y: fromY + (toY-fromY)*f})
	}
	if shotDir != "" {
		tester.Advance(160 * time.Millisecond)
		savePNG(t, filepath.Join(shotDir, "01-drag-hover-repo.png"), tester.Image())
	}
	tester.Release(ui.Point{X: toX, Y: toY})
	tester.Frame()

	if th.RepoID != "repo-2" || !th.isMainRepo() {
		t.Fatalf("after drag onto repo-2 header: got repo=%q ws=%q, want repo-2 main", th.RepoID, th.Workspace)
	}

	// 2. Drag th-1 onto repo-1's existing worktree header (jwt-refresh-lock) -> moves to that worktree.
	srcRect, ok = tester.Find("Draggable Session")
	if !ok {
		t.Fatal("Draggable Session not found after moving to repo-2")
	}
	wtRect, ok := tester.Find("jwt-refresh-lock")
	if !ok {
		t.Fatal("jwt-refresh-lock worktree header not found")
	}
	dragPointer(tester, srcRect.X+srcRect.W*0.4, srcRect.Y+srcRect.H/2, wtRect.X+wtRect.W*0.4, wtRect.Y+wtRect.H/2)
	tester.Frame()

	if th.RepoID != "repo-1" || !th.isWorktree() || th.shortBranch() != "jwt-refresh-lock" {
		t.Fatalf("after drag onto worktree: got repo=%q ws=%q branch=%q", th.RepoID, th.Workspace, th.Branch)
	}

	// 3. Drag th-1 onto the Chats section toggle -> moves into Quick Chats.
	srcRect, ok = tester.Find("Draggable Session")
	if !ok {
		t.Fatal("Draggable Session not found after moving to worktree")
	}
	chatsRect, ok := tester.Find("Toggle Chats section")
	if !ok {
		t.Fatal("Chats section header not found")
	}
	dragPointer(tester, srcRect.X+srcRect.W*0.4, srcRect.Y+srcRect.H/2, chatsRect.X+chatsRect.W*0.4, chatsRect.Y+chatsRect.H/2)
	tester.Frame()

	if !th.isQuickChat() || th.RepoID != "" {
		t.Fatalf("after drag onto Chats section: got repo=%q ws=%q, want quick", th.RepoID, th.Workspace)
	}
}

func TestMoveSessionModalFlowAndVisualReview(t *testing.T) {
	shotDir := os.Getenv("COVE_SCREENSHOT_DIR")
	cases := []struct {
		name, locale, menuLabel, confirmLabel string
		dark                                  bool
	}{
		{"light-en", "en", "Move to Project…", "Move", false},
		{"dark-zh", "zh-Hans", "移动到项目…", "移动", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app, tester := newHeadlessApp(tc.dark, tc.locale)
			th := app.threadByID("th-1")
			th.Status = StatusReady
			th.Title = "Modal Move Session"
			app.Sync()
			tester.Frame()

			// Right-click the sidebar session row to open the session menu.
			if err := tester.RightClick("Modal Move Session"); err != nil {
				t.Fatalf("failed to right-click Modal Move Session: %v", err)
			}
			tester.Frame()
			if shotDir != "" && tc.name == "dark-zh" {
				tester.Advance(220 * time.Millisecond)
				savePNG(t, filepath.Join(shotDir, "02-session-context-menu-dark-zh.png"), tester.Image())
			}
			if err := tester.Click(tc.menuLabel); err != nil {
				t.Fatalf("failed to click %q in session menu: %v", tc.menuLabel, err)
			}
			tester.Frame()

			if !app.MoveSession.Open {
				t.Fatal("expected MoveSession modal to open")
			}
			tester.Advance(300 * time.Millisecond)
			if shotDir != "" {
				prefix := "03-modal-main-dir-"
				if tc.name == "dark-zh" {
					prefix = "04-modal-main-dir-"
				}
				savePNG(t, filepath.Join(shotDir, prefix+tc.name+".png"), tester.Image())
			}

			// Capture Existing Worktree & New Worktree mode variants when screenshots are requested.
			if shotDir != "" && tc.name == "dark-zh" {
				if err := tester.Click("已有 Worktree"); err != nil {
					t.Fatalf("click existing worktree mode: %v", err)
				}
				tester.Advance(240 * time.Millisecond)
				savePNG(t, filepath.Join(shotDir, "05-modal-existing-worktree-dark-zh.png"), tester.Image())

				if err := tester.Click("新建 Worktree"); err != nil {
					t.Fatalf("click new worktree mode: %v", err)
				}
				tester.Advance(240 * time.Millisecond)
				savePNG(t, filepath.Join(shotDir, "06-modal-new-worktree-dark-zh.png"), tester.Image())

				if err := tester.Click("主目录"); err != nil {
					t.Fatalf("click main dir mode: %v", err)
				}
				tester.Advance(240 * time.Millisecond)
			}

			// Confirm move (default preselection is the first alternative repo, repo-2 main dir).
			if err := tester.Click(tc.confirmLabel); err != nil {
				t.Fatalf("failed to click %q: %v", tc.confirmLabel, err)
			}
			tester.Frame()

			if app.MoveSession.Open {
				t.Fatal("expected MoveSession modal to close after confirm")
			}
			if th.RepoID != "repo-2" || !th.isMainRepo() {
				t.Fatalf("expected th-1 moved to repo-2 main dir, got repo=%q ws=%q", th.RepoID, th.Workspace)
			}

			// Also verify the tab right-click menu can open the Move modal.
			if err := tester.RightClick("Tab Modal Move Session"); err != nil {
				t.Fatalf("failed to right-click tab: %v", err)
			}
			tester.Frame()
			if err := tester.Click(tc.menuLabel); err != nil {
				t.Fatalf("failed to click %q in tab menu: %v", tc.menuLabel, err)
			}
			tester.Frame()
			if !app.MoveSession.Open {
				t.Fatal("expected MoveSession modal to open from tab context menu")
			}
		})
	}
}

func TestMoveThreadAccidentalMoveBackRestoresSessionID(t *testing.T) {
	app := NewApp()
	defer app.Close()
	app.DisableLiveTerminal()
	app.ShowOnboarding = false

	th := app.threadByID("th-1")
	th.Status = StatusReady
	th.SessionID = "sess-native-keep"
	origBranch, origBase, origPath := th.Branch, th.BaseBranch, th.WorktreePath

	// Accidental move to repo-2 main dir clears SessionID and sets ContextCarryover.
	if !app.moveThread(th, MoveSessionTarget{Kind: MoveTargetMainRepo, RepoID: "repo-2"}) {
		t.Fatal("move to repo-2 failed")
	}
	if th.SessionID != "" || !th.ContextCarryover {
		t.Fatalf("after move out: session=%q carryover=%v", th.SessionID, th.ContextCarryover)
	}

	// Moving right back before sending any new turn restores the native SessionID losslessly.
	if !app.moveThread(th, MoveSessionTarget{
		Kind:         MoveTargetExistingWorktree,
		RepoID:       "repo-1",
		Branch:       origBranch,
		BaseBranch:   origBase,
		WorktreePath: origPath,
	}) {
		t.Fatal("move back to repo-1 worktree failed")
	}
	if th.SessionID != "sess-native-keep" || th.ContextCarryover {
		t.Fatalf("expected lossless SessionID restore on move back: session=%q carryover=%v", th.SessionID, th.ContextCarryover)
	}
}

func TestSidebarDragHoverAutoExpandsCollapsedRepoAndShowsHint(t *testing.T) {
	shotDir := os.Getenv("COVE_SCREENSHOT_DIR")
	app, tester := newHeadlessApp(false, "zh-Hans")
	th := app.threadByID("th-1")
	th.Status = StatusReady
	th.Title = "拖放自动展开测试"
	app.RepoCollapsed["repo-2"] = true
	app.Sync()
	tester.Frame()

	if _, found := tester.Find("table-hairlines"); found {
		t.Fatal("expected repo-2 worktree hidden while repo-2 is collapsed")
	}

	srcRect, ok := tester.Find("拖放自动展开测试")
	if !ok {
		t.Fatal("source session row not found")
	}
	repo2Rect, ok := tester.Find("acme/web-console")
	if !ok {
		t.Fatal("repo-2 header not found")
	}

	fromX, fromY := srcRect.X+srcRect.W*0.4, srcRect.Y+srcRect.H/2
	toX, toY := repo2Rect.X+repo2Rect.W*0.4, repo2Rect.Y+repo2Rect.H/2
	tester.Press(ui.Point{X: fromX, Y: fromY}, 0)
	for k := 1; k <= 5; k++ {
		f := float32(k) / 5
		tester.MoveTo(ui.Point{X: fromX + (toX-fromX)*f, Y: fromY + (toY-fromY)*f})
	}
	tester.Frame()

	// Live drop-target hint banner should be visible in the sidebar.
	if hint := app.sig.dragHoverHint.Peek(); !strings.Contains(hint, "acme/web-console") {
		t.Fatalf("expected drag hover hint mentioning acme/web-console, got %q", hint)
	}
	if shotDir != "" {
		tester.Advance(160 * time.Millisecond)
		savePNG(t, filepath.Join(shotDir, "01-drag-hover-hint-zh.png"), tester.Image())
	}

	// Hovering past dragAutoExpandDelay automatically expands collapsed repo-2.
	tester.Advance(500 * time.Millisecond)
	tester.Frame()
	if app.RepoCollapsed["repo-2"] {
		t.Fatal("expected repo-2 to auto-expand on drag hover")
	}
	wtRect, ok := tester.Find("table-hairlines")
	if !ok {
		t.Fatal("expected table-hairlines visible after auto-expand")
	}

	// Continue dragging into the newly revealed worktree and drop.
	wtX, wtY := wtRect.X+wtRect.W*0.4, wtRect.Y+wtRect.H/2
	tester.MoveTo(ui.Point{X: wtX, Y: wtY})
	tester.Frame()
	if hint := app.sig.dragHoverHint.Peek(); !strings.Contains(hint, "table-hairlines") {
		t.Fatalf("expected worktree drop hint, got %q", hint)
	}
	tester.Release(ui.Point{X: wtX, Y: wtY})
	tester.Frame()

	if th.RepoID != "repo-2" || !th.isWorktree() || th.shortBranch() != "table-hairlines" {
		t.Fatalf("expected session moved into auto-expanded worktree, got repo=%q ws=%q branch=%q", th.RepoID, th.Workspace, th.Branch)
	}
	if hint := app.sig.dragHoverHint.Peek(); hint != "" {
		t.Fatalf("expected drag hover hint cleared after drop, got %q", hint)
	}
}

func TestQuickChatPillOpensMoveModalAndSearchFiltersProjects(t *testing.T) {
	shotDir := os.Getenv("COVE_SCREENSHOT_DIR")
	app, tester := newHeadlessApp(true, "zh-Hans")
	th := app.threadByID("th-1")
	th.Status = StatusReady
	th.Title = "快速讨论方案"
	app.moveThread(th, MoveSessionTarget{Kind: MoveTargetQuickChat})
	app.Repos = append(app.Repos,
		Repo{ID: "repo-3", Name: "acme/mobile-app", Path: "~/code/mobile-app", BaseBranch: "main", Branches: []string{"main"}, IsDemo: true},
		Repo{ID: "repo-4", Name: "acme/billing-svc", Path: "~/code/billing-svc", BaseBranch: "main", Branches: []string{"main"}, IsDemo: true},
		Repo{ID: "repo-5", Name: "acme/design-tokens", Path: "~/code/design-tokens", BaseBranch: "main", Branches: []string{"main"}, IsDemo: true},
	)
	app.selectThread(th.ID)
	app.Sync()
	tester.Frame()

	if shotDir != "" {
		savePNG(t, filepath.Join(shotDir, "07-quick-chat-pill-dark-zh.png"), tester.Image())
	}

	// Click the Quick Chat pill in the chat subheader to promote it into a project.
	if err := tester.Click("轻量对话 · 移动到项目…"); err != nil {
		t.Fatalf("click quick chat pill: %v", err)
	}
	tester.Frame()
	if !app.MoveSession.Open {
		t.Fatal("expected MoveSession modal opened from Quick Chat subheader pill")
	}

	// With >4 repos, search filter appears and auto-selects the first matching destination.
	app.sig.moveSessionDestSearch.Set("billing")
	tester.Advance(260 * time.Millisecond)
	if shotDir != "" {
		savePNG(t, filepath.Join(shotDir, "08-modal-search-dark-zh.png"), tester.Image())
	}
	if app.MoveSession.RepoID != "repo-4" {
		t.Fatalf("expected search filter to auto-select repo-4 (acme/billing-svc), got %q", app.MoveSession.RepoID)
	}

	// Cmd+Enter confirms the move directly without an extra click.
	tester.Key(ui.Cmd, ui.KeyEnter)
	tester.Frame()
	if app.MoveSession.Open {
		t.Fatal("expected Cmd+Enter to submit and close MoveSession modal")
	}
	if th.RepoID != "repo-4" || !th.isMainRepo() {
		t.Fatalf("expected th-1 moved to repo-4 main dir via Cmd+Enter, got repo=%q ws=%q", th.RepoID, th.Workspace)
	}
}
