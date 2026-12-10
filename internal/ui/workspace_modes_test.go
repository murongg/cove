package coveui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cove/internal/agent"
	"cove/internal/config"
	"cove/internal/git"
	"cove/internal/i18n"
)

type captureRunner struct {
	mu       sync.Mutex
	requests []agent.RunRequest
	onStart  func(req agent.RunRequest)
	finished chan<- struct{}
}

func (r *captureRunner) Start(_ context.Context, req agent.RunRequest, onEvent func(agent.Event)) (*agent.RunHandle, error) {
	r.mu.Lock()
	r.requests = append(r.requests, req)
	hook := r.onStart
	r.mu.Unlock()

	if hook != nil {
		hook(req)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		onEvent(agent.Event{Kind: agent.EventSession, SessionID: "sess-synth-1"})
		onEvent(agent.Event{Kind: agent.EventText, Text: "Synthetic reply for " + req.Prompt})
		onEvent(agent.Event{Kind: agent.EventDone})
		if r.finished != nil {
			r.finished <- struct{}{}
		}
	}()
	return agent.NewRunHandle(func() {}, done), nil
}

func (r *captureRunner) lastRequest() (agent.RunRequest, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.requests) == 0 {
		return agent.RunRequest{}, false
	}
	return r.requests[len(r.requests)-1], true
}

func TestBlankCanvasFourModesSwitchAndLaunch(t *testing.T) {
	app, tester := newHeadlessApp(false, "zh-Hans")

	// Open a fresh New Chat tab and capture the 4-mode switcher canvas.
	if err := tester.Click("新建"); err != nil {
		t.Fatalf("click 新建: %v", err)
	}
	if app.activeTab().NewSessionMode != NewSessionWorktree {
		t.Fatalf("expected default NewSessionWorktree, got %v", app.activeTab().NewSessionMode)
	}
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, "cove-blank-4modes-light-zh.png"), tester.Image())
	}

	// 1. Switch to Existing Worktree mode, open the worktree picker, choose jwt-refresh-lock, and launch.
	if err := tester.Click("已有 Worktree"); err != nil {
		t.Fatalf("click 已有 Worktree: %v", err)
	}
	tab := app.activeTab()
	if tab.NewSessionMode != NewSessionExistingWorktree || tab.TargetBranch != "feat/api-rate-limit" {
		t.Fatalf("expected auto-selected feat/api-rate-limit, got mode=%v branch=%q", tab.NewSessionMode, tab.TargetBranch)
	}
	if err := tester.Click("api-rate-limit ▾"); err != nil {
		t.Fatalf("open existing worktree picker: %v", err)
	}
	if err := tester.Click("jwt-refresh-lock"); err != nil {
		t.Fatalf("pick jwt-refresh-lock worktree: %v", err)
	}
	if tab.TargetBranch != "fix/jwt-refresh-lock" {
		t.Fatalf("expected TargetBranch fix/jwt-refresh-lock, got %q", tab.TargetBranch)
	}
	tab.NewPrompt = "核对并发刷新锁"
	wantStartLbl := i18n.Tf("zh-Hans", "blank.startSessionInWorktree", map[string]any{"branch": truncateRunes("jwt-refresh-lock", 14)})
	if err := tester.Click(wantStartLbl); err != nil {
		t.Fatalf("start session in existing worktree (%q): %v", wantStartLbl, err)
	}
	thExisting := app.activeThread()
	if thExisting == nil || !thExisting.isWorktree() || thExisting.Branch != "fix/jwt-refresh-lock" {
		t.Fatalf("expected active thread in existing worktree fix/jwt-refresh-lock, got %+v", thExisting)
	}

	// 2. Switch to Main Directory mode and launch directly in the main repo checkout.
	if err := tester.Click("新建"); err != nil {
		t.Fatalf("click 新建 for main dir: %v", err)
	}
	if err := tester.Click("主目录"); err != nil {
		t.Fatalf("click 主目录: %v", err)
	}
	tab = app.activeTab()
	if tab.NewSessionMode != NewSessionMainRepo {
		t.Fatalf("expected NewSessionMainRepo, got %v", tab.NewSessionMode)
	}
	if !tester.HasText("主目录 · main") {
		t.Fatalf("expected main directory pill 主目录 · main")
	}
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, "cove-blank-maindir-light-zh.png"), tester.Image())
	}
	tab.NewPrompt = "直接在主目录检查配置"
	if err := tester.Click("在主目录启动"); err != nil {
		t.Fatalf("click 在主目录启动: %v", err)
	}
	thMain := app.activeThread()
	if thMain == nil || !thMain.isMainRepo() || thMain.WorktreePath != app.Repos[0].Path {
		t.Fatalf("expected main-repo thread bound to %q, got %+v", app.Repos[0].Path, thMain)
	}
	// Diff panel should show Delete Session (移除会话), never Delete Worktree (删除 Worktree).
	if err := tester.Click("Diff 0"); err != nil {
		t.Fatalf("open diff panel on main-repo thread: %v", err)
	}
	if !tester.HasText("移除会话") {
		t.Fatalf("expected 移除会话 in diff footer for main-repo session")
	}
	if _, found := tester.Find("删除 Worktree"); found {
		t.Fatalf("main-repo session diff footer must not render 删除 Worktree button")
	}
	if err := tester.Click("Diff 0"); err != nil {
		t.Fatalf("close diff panel: %v", err)
	}

	// 3. Switch to Quick Chat mode and launch a lightweight session with no repo/worktree.
	if err := tester.Click("新建"); err != nil {
		t.Fatalf("click 新建 for quick chat: %v", err)
	}
	if err := tester.Click("轻量对话"); err != nil {
		t.Fatalf("click 轻量对话: %v", err)
	}
	tab = app.activeTab()
	if tab.NewSessionMode != NewSessionQuick {
		t.Fatalf("expected NewSessionQuick, got %v", tab.NewSessionMode)
	}
	tab.NewPrompt = "解释 Go 的 singleflight 原理"
	if err := tester.Click("开始对话"); err != nil {
		t.Fatalf("click 开始对话: %v", err)
	}
	thQuick := app.activeThread()
	if thQuick == nil || !thQuick.isQuickChat() || thQuick.RepoID != "" || thQuick.WorktreePath != "" {
		t.Fatalf("expected quick chat thread with empty repo/path, got %+v", thQuick)
	}
	// Quick chat hides Diff and IDE controls while showing the Quick Chats sidebar section.
	if tester.HasText("Diff 0") {
		t.Fatalf("quick chat must hide Diff button")
	}
	if tester.HasText("编辑器") {
		t.Fatalf("quick chat must hide IDE button")
	}
	if !tester.HasText("轻量对话") {
		t.Fatalf("expected 轻量对话 section/pill visible for quick chat")
	}
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, "cove-quickchat-and-maindir-light-zh.png"), tester.Image())
		app.ThemeMode = 2
		tester.Advance(400 * time.Millisecond)
		savePNG(t, filepath.Join(dir, "cove-quickchat-and-maindir-dark-zh.png"), tester.Image())
	}
}

func TestEmptyWorkspaceSupportsQuickChatAndPersistsAcrossRestart(t *testing.T) {
	prefsPath := filepath.Join(t.TempDir(), "cove", "preferences.json")
	finished := make(chan struct{}, 1)
	runner := &captureRunner{finished: finished}

	app, tester := newHeadlessApp(true, "en")
	app.PrefsPath = prefsPath
	app.Runner = runner
	app.clearDemoData()
	tester.Frame()

	// Centered no-repo subtitle AND quick chat composer are both available.
	if !tester.HasText(i18n.T("en", "blank.noRepoSubtitle")) {
		t.Fatalf("expected empty-repo subtitle still visible")
	}
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, "cove-empty-with-quickchat-dark-en.png"), tester.Image())
	}

	app.activeTab().NewPrompt = "Draft a release checklist"
	if err := tester.Click("Start chat"); err != nil {
		t.Fatalf("click Start chat with 0 repos: %v", err)
	}
	th := app.activeThread()
	if th == nil || !th.isQuickChat() || th.IsDemo {
		t.Fatalf("expected live non-demo quick chat thread, got %+v", th)
	}

	// The headless EventDone callback persists the final reply before returning.
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for quick chat persistence")
	}
	req, ok := runner.lastRequest()
	if !ok {
		t.Fatalf("expected captureRunner to receive request")
	}
	if req.WorktreePath == "" {
		t.Fatalf("expected quick chat to resolve a non-empty working directory (home dir)")
	}

	// Reload preferences into a fresh App (still with 0 repos) and confirm quick chat restores.
	loaded, err := config.Load(prefsPath)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	reloaded, _ := newHeadlessApp(true, "en")
	reloaded.ApplyPreferences(prefsPath, loaded)
	if len(reloaded.Repos) != 0 {
		t.Fatalf("expected 0 repos after reload, got %d", len(reloaded.Repos))
	}
	if len(reloaded.Threads) != 1 || !reloaded.Threads[0].isQuickChat() {
		t.Fatalf("expected 1 restored quick chat thread, got %+v", reloaded.Threads)
	}
	if len(reloaded.Threads[0].Messages) < 2 || !strings.Contains(reloaded.Threads[0].Messages[1].Text, "Synthetic reply") {
		t.Fatalf("expected restored quick chat messages, got %+v", reloaded.Threads[0].Messages)
	}
}

func TestMainRepoSessionLiveGitDiffAndSafeDeletion(t *testing.T) {
	repoDir := filepath.Join(t.TempDir(), "sample-repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGitCmd := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repoDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runGitCmd("init", "-b", "main")
	runGitCmd("config", "user.name", "Test Bot")
	runGitCmd("config", "user.email", "bot@example.com")
	seedFile := filepath.Join(repoDir, "README.md")
	if err := os.WriteFile(seedFile, []byte("# Sample\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd("add", ".")
	runGitCmd("commit", "-m", "init")

	runner := &captureRunner{
		onStart: func(req agent.RunRequest) {
			_ = os.WriteFile(filepath.Join(req.WorktreePath, "README.md"), []byte("# Sample\nEdited in main dir\n"), 0o644)
		},
	}

	app, tester := newHeadlessApp(false, "en")
	app.PrefsPath = filepath.Join(t.TempDir(), "prefs.json")
	app.Runner = runner
	app.clearDemoData()
	repo, err := app.AddLocalRepo(repoDir)
	if err != nil {
		t.Fatalf("AddLocalRepo: %v", err)
	}

	// Launch directly in Main Directory via New Chat canvas.
	tab := app.openBlankTab(app.focusedPane())
	tab.NewSessionMode = NewSessionMainRepo
	tab.NewPrompt = "Update README in main dir"
	app.Sync()
	tester.Frame()
	if err := tester.Click("Start in main dir"); err != nil {
		t.Fatalf("click Start in main dir: %v", err)
	}
	th := app.activeThread()
	if th == nil || !th.isMainRepo() {
		t.Fatalf("expected main-repo thread, got %+v", th)
	}

	// Wait for runner turn + diff refresh to finish.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		app.testMu.Lock()
		ready := th.Status == StatusReady && th.RunHandle == nil && len(th.Files) > 0
		app.testMu.Unlock()
		if ready {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	app.testMu.Lock()
	fileCount := len(th.Files)
	app.testMu.Unlock()
	if fileCount == 0 {
		t.Fatalf("expected live git diff on main-repo session to detect README.md edit")
	}

	// Confirm zero linked worktrees were created on disk.
	wts, err := git.ListWorktrees(context.Background(), repoDir)
	if err != nil {
		t.Fatalf("ListWorktrees: %v", err)
	}
	if len(wts) != 0 {
		t.Fatalf("expected 0 linked worktrees created for main-repo session, got %+v", wts)
	}

	// Handoff from a Main Repo session must preserve WorkspaceMainRepo.
	app.handoffWorktreeToAgent(app.focusedPane(), th, ProviderCodex)
	handed := app.activeThread()
	if handed == nil || !handed.isMainRepo() || handed.ID == th.ID {
		t.Fatalf("expected handoff thread to stay WorkspaceMainRepo, got %+v", handed)
	}

	// Safety guard: requestDeleteWorktree must be a no-op on main-repo threads.
	app.requestDeleteWorktree(th)
	if app.ConfirmDelete.Open {
		t.Fatalf("requestDeleteWorktree must never open ConfirmDelete modal for main-repo thread")
	}

	// Safety guard: deleteThreadByID on main-repo thread deletes ONLY that single session
	// (leaving the sibling handoff session AND the repo directory intact on disk).
	app.deleteThreadByID(context.Background(), th.ID, false, func(_ git.WorktreeRemoval, err error) {
		if err != nil {
			t.Fatal(err)
		}
	})
	if app.threadByID(th.ID) != nil {
		t.Fatalf("expected deleted main-repo session removed")
	}
	if app.threadByID(handed.ID) == nil {
		t.Fatalf("deleting one main-repo session must not delete sibling main-repo sessions")
	}
	if _, err := os.Stat(seedFile); err != nil {
		t.Fatalf("main repository files must remain untouched on disk: %v", err)
	}

	// Also verify NewWorktreeModal Main Directory mode creates a main-repo thread without WorktreeCreating.
	app.openNewWorktreeModal(*repo)
	app.Sync()
	tester.Frame()
	if err := tester.Click("Main Directory"); err != nil {
		t.Fatalf("click Main Directory in NewWorktreeModal: %v", err)
	}
	if err := tester.Click("Open in Chat"); err != nil {
		t.Fatalf("click Open in Chat: %v", err)
	}
	modalThread := app.activeThread()
	if modalThread == nil || !modalThread.isMainRepo() || modalThread.WorktreeCreating || modalThread.WorktreePath != repo.Path {
		t.Fatalf("expected modal main-dir thread ready immediately in %q, got %+v", repo.Path, modalThread)
	}
}

func TestSidebarThreeGroupsPinnedProjectsAndChats(t *testing.T) {
	for _, tc := range []struct {
		name           string
		dark           bool
		locale         string
		secPinned      string
		secProjects    string
		secChats       string
		togglePinned   string
		toggleProjects string
		toggleChats    string
		newQuickChat   string
		startChat      string
		pinProj        string
		unpinProj      string
	}{
		{
			name:           "light-zh",
			dark:           false,
			locale:         "zh-Hans",
			secPinned:      "置顶",
			secProjects:    "项目",
			secChats:       "对话",
			togglePinned:   "展开或折叠置顶分组",
			toggleProjects: "展开或折叠项目分组",
			toggleChats:    "展开或折叠对话分组",
			newQuickChat:   "新建轻量对话",
			startChat:      "开始对话",
			pinProj:        "置顶 Add rate limiting to the public API",
			unpinProj:      "取消置顶 Add rate limiting to the public API",
		},
		{
			name:           "dark-en",
			dark:           true,
			locale:         "en",
			secPinned:      "Pinned",
			secProjects:    "Projects",
			secChats:       "Chats",
			togglePinned:   "Toggle Pinned section",
			toggleProjects: "Toggle Projects section",
			toggleChats:    "Toggle Chats section",
			newQuickChat:   "New quick chat",
			startChat:      "Start chat",
			pinProj:        "Pin Add rate limiting to the public API",
			unpinProj:      "Unpin Add rate limiting to the public API",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, tester := newHeadlessApp(tc.dark, tc.locale)
			tester.Frame()

			for _, title := range []string{tc.secPinned, tc.secProjects, tc.secChats} {
				if !tester.HasText(title) {
					t.Fatalf("expected sidebar section heading %q", title)
				}
			}

			// Clicking "+" on the Chats section opens a blank tab in Quick Chat mode.
			if err := tester.Click(tc.newQuickChat); err != nil {
				t.Fatalf("click %q: %v", tc.newQuickChat, err)
			}
			if app.activeTab().NewSessionMode != NewSessionQuick {
				t.Fatalf("expected NewSessionQuick from Chats +, got %v", app.activeTab().NewSessionMode)
			}
			app.activeTab().NewPrompt = "Compare Raft and Paxos"
			if err := tester.Click(tc.startChat); err != nil {
				t.Fatalf("click %q: %v", tc.startChat, err)
			}
			firstChat := app.activeThread()
			if firstChat == nil || !firstChat.isQuickChat() {
				t.Fatalf("expected quick chat created, got %+v", firstChat)
			}

			// Create a second quick chat so both Pinned and Chats show live entries.
			if err := tester.Click(tc.newQuickChat); err != nil {
				t.Fatalf("click second %q: %v", tc.newQuickChat, err)
			}
			app.activeTab().NewPrompt = "Draft SQLite WAL tuning checklist"
			if err := tester.Click(tc.startChat); err != nil {
				t.Fatalf("click second %q: %v", tc.startChat, err)
			}

			// Pin both a project worktree session and the first quick chat.
			if err := tester.Click(tc.pinProj); err != nil {
				t.Fatalf("pin project session %q: %v", tc.pinProj, err)
			}
			app.togglePinThread(firstChat.ID)
			tester.Frame()
			if !app.threadByID("th-1").Pinned || !firstChat.Pinned {
				t.Fatalf("expected both th-1 and first quick chat pinned")
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "cove-sidebar-3groups-"+tc.name+".png"), tester.Image())
			}

			// Unpin project session from the Pinned section.
			if err := tester.Click(tc.unpinProj); err != nil {
				t.Fatalf("unpin project session %q: %v", tc.unpinProj, err)
			}
			if app.threadByID("th-1").Pinned {
				t.Fatalf("expected th-1 unpinned")
			}

			// Collapse and re-expand all three sidebar sections.
			if err := tester.Click(tc.togglePinned); err != nil {
				t.Fatalf("toggle pinned section: %v", err)
			}
			if err := tester.Click(tc.toggleProjects); err != nil {
				t.Fatalf("toggle projects section: %v", err)
			}
			if err := tester.Click(tc.toggleChats); err != nil {
				t.Fatalf("toggle chats section: %v", err)
			}
			if !app.PinnedSectionCollapsed || !app.ProjectsSectionCollapsed || !app.ChatsSectionCollapsed {
				t.Fatalf("expected all 3 sections collapsed, got pinned=%v projects=%v chats=%v",
					app.PinnedSectionCollapsed, app.ProjectsSectionCollapsed, app.ChatsSectionCollapsed)
			}
		})
	}
}

func TestSidebarPinnedSessionPersistsAcrossRestart(t *testing.T) {
	prefsPath := filepath.Join(t.TempDir(), "cove", "preferences.json")
	runner := &captureRunner{}

	app, tester := newHeadlessApp(false, "en")
	app.PrefsPath = prefsPath
	app.Runner = runner
	app.clearDemoData()
	tester.Frame()

	app.activeTab().NewPrompt = "Pin me across restart"
	if err := tester.Click("Start chat"); err != nil {
		t.Fatalf("click Start chat: %v", err)
	}
	th := app.activeThread()
	if th == nil || !th.isQuickChat() {
		t.Fatalf("expected quick chat created, got %+v", th)
	}
	if th.RunHandle != nil {
		<-th.RunHandle.Done()
	}

	app.togglePinThread(th.ID)
	app.Close()

	loaded, err := config.Load(prefsPath)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	reloaded, _ := newHeadlessApp(false, "en")
	reloaded.ApplyPreferences(prefsPath, loaded)
	if len(reloaded.Threads) != 1 || !reloaded.Threads[0].Pinned || !reloaded.Threads[0].isQuickChat() {
		t.Fatalf("expected pinned quick chat restored, got %+v", reloaded.Threads)
	}
}

func TestSidebarVisualHierarchyPopulatedAndEmptyRepos(t *testing.T) {
	for _, tc := range []struct {
		name           string
		dark           bool
		locale         string
		toggleProjects string
		emptyWorktrees string
		emptyChats     string
	}{
		{
			name:           "dark-zh",
			dark:           true,
			locale:         "zh-Hans",
			toggleProjects: "展开或折叠项目分组",
			emptyWorktrees: "暂无 Worktree，点右上角「新建」开始",
			emptyChats:     "暂无对话，点右侧 + 开始",
		},
		{
			name:           "light-en",
			dark:           false,
			locale:         "en",
			toggleProjects: "Toggle Projects section",
			emptyWorktrees: "No worktrees yet. Click New to start.",
			emptyChats:     "No chats yet. Click + to start.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, tester := newHeadlessApp(tc.dark, tc.locale)
			app.Repos = append(app.Repos, Repo{
				ID:         "repo-empty",
				Name:       "acme/empty-service",
				Path:       "~/code/empty-service",
				BaseBranch: "main",
				IsDemo:     true,
			})
			app.markSidebar()
			tester.Frame()

			if !tester.HasText("acme/empty-service") {
				t.Fatalf("expected empty repo acme/empty-service rendered")
			}
			if !tester.HasText(tc.emptyWorktrees) {
				t.Fatalf("expected empty repo hint %q rendered", tc.emptyWorktrees)
			}
			if !tester.HasText(tc.emptyChats) {
				t.Fatalf("expected empty chats hint %q rendered", tc.emptyChats)
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "cove-sidebar-hierarchy-"+tc.name+".png"), tester.Image())
			}

			// Collapsing the empty repo hides its nested empty-worktree hint.
			if err := tester.Click("acme/empty-service"); err != nil {
				t.Fatalf("click empty repo to collapse: %v", err)
			}
			if !app.RepoCollapsed["repo-empty"] {
				t.Fatalf("expected repo-empty collapsed")
			}
			if tester.HasText(tc.emptyWorktrees) {
				t.Fatalf("expected empty worktree hint hidden when repo collapsed")
			}

			// Collapsing the Projects section hides all nested repositories.
			if err := tester.Click(tc.toggleProjects); err != nil {
				t.Fatalf("click %q to collapse projects: %v", tc.toggleProjects, err)
			}
			if !app.ProjectsSectionCollapsed {
				t.Fatalf("expected Projects section collapsed")
			}
			if tester.HasText("acme/empty-service") {
				t.Fatalf("expected repos hidden when Projects section collapsed")
			}
		})
	}
}
