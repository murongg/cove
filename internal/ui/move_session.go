package coveui

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"cove/internal/git"
	"cove/internal/i18n"

	"github.com/egoist/mygo/ui"
)

// MoveSessionTargetKind identifies where an existing conversation is being moved.
type MoveSessionTargetKind int

const (
	MoveTargetMainRepo MoveSessionTargetKind = iota
	MoveTargetExistingWorktree
	MoveTargetNewWorktree
	MoveTargetQuickChat
)

// MoveSessionTarget describes the destination project, worktree, or quick-chat
// bucket for moving an existing Thread.
type MoveSessionTarget struct {
	Kind         MoveSessionTargetKind
	RepoID       string
	Branch       string // Existing worktree branch, or optional branch name for MoveTargetNewWorktree
	BaseBranch   string // Base branch for MoveTargetExistingWorktree / MoveTargetNewWorktree
	WorktreePath string // Target checkout path for MoveTargetExistingWorktree
}

// MoveSessionModalState tracks the interactive "Move session" modal state.
type MoveSessionModalState struct {
	Open           bool
	ThreadID       string
	DestSearch     string
	TargetQuick    bool
	RepoID         string
	TargetMode     MoveSessionTargetKind // MoveTargetMainRepo, MoveTargetExistingWorktree, or MoveTargetNewWorktree
	WorktreeKey    string                // normalizeWorktreeKey of selected existing worktree
	BranchName     string
	BaseBranch     string
	BranchDropOpen bool
	BranchSearch   string
	BranchAnchor   ui.Rect
}

const dragAutoExpandDelay = 450 * time.Millisecond

func (a *App) setDragHoverHint(hint string) {
	if a.sig.dragHoverHint != nil && a.sig.dragHoverHint.Peek() != hint {
		a.sig.dragHoverHint.Set(hint)
	}
}

func (a *App) clearDragHoverHint(expected string) {
	if a.sig.dragHoverHint == nil {
		return
	}
	if expected == "" || a.sig.dragHoverHint.Peek() == expected {
		a.sig.dragHoverHint.Set("")
	}
}

func (a *App) scheduleDragAutoExpand(c *ui.Context, key string, expand func()) {
	if c == nil || key == "" || expand == nil {
		return
	}
	if a.dragExpandKey == key && a.dragExpandCancel != nil {
		return
	}
	a.cancelDragAutoExpand("")
	a.dragExpandKey = key
	a.dragExpandCancel = c.After(dragAutoExpandDelay, func() {
		if a.dragExpandKey != key {
			return
		}
		a.dragExpandKey = ""
		a.dragExpandCancel = nil
		expand()
	})
}

func (a *App) cancelDragAutoExpand(key string) {
	if key != "" && a.dragExpandKey != key {
		return
	}
	if a.dragExpandCancel != nil {
		a.dragExpandCancel()
		a.dragExpandCancel = nil
	}
	a.dragExpandKey = ""
}

type sessionDragPayload struct {
	ThreadID string
}

type movedSession struct {
	id            string
	isolatedCodex bool
}

type threadLocationSnapshot struct {
	repoID           string
	workspace        WorkspaceMode
	worktreePath     string
	branch           string
	baseBranch       string
	importedDir      *string
	isDemo           bool
	sessionID        string
	isolatedCodex    bool
	contextCarryover bool
	worktreeMissing  bool
}

func snapshotThreadLocation(th *Thread) threadLocationSnapshot {
	var imp *string
	if th.ImportedDir != nil {
		v := *th.ImportedDir
		imp = &v
	}
	return threadLocationSnapshot{
		repoID:           th.RepoID,
		workspace:        th.workspaceMode(),
		worktreePath:     th.WorktreePath,
		branch:           th.Branch,
		baseBranch:       th.BaseBranch,
		importedDir:      imp,
		isDemo:           th.IsDemo,
		sessionID:        th.SessionID,
		isolatedCodex:    th.CodexPrivate,
		contextCarryover: th.ContextCarryover,
		worktreeMissing:  th.worktreeMissing,
	}
}

func restoreThreadLocation(th *Thread, snap threadLocationSnapshot) {
	th.RepoID = snap.repoID
	th.Workspace = snap.workspace
	th.WorktreePath = snap.worktreePath
	th.Branch = snap.branch
	th.BaseBranch = snap.baseBranch
	th.ImportedDir = snap.importedDir
	th.IsDemo = snap.isDemo
	th.SessionID = snap.sessionID
	th.CodexPrivate = snap.isolatedCodex
	th.ContextCarryover = snap.contextCarryover
	th.worktreeMissing = snap.worktreeMissing
}

func canonicalDir(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	clean := filepath.Clean(expandHome(trimmed))
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return filepath.Clean(resolved)
	}
	return clean
}

// canMoveThread reports whether th is idle and safe to relocate to another
// project, worktree, or Quick Chat without interrupting a live turn or edit.
func (a *App) canMoveThread(th *Thread) bool {
	if th == nil || a.threadByID(th.ID) != th {
		return false
	}
	if th.Status != StatusReady || th.WorktreeCreating || a.isRemovingWorktree(th) ||
		len(th.Queue) > 0 || th.cancelTUIStart != nil {
		return false
	}
	if busy, _ := threadActiveRun(th); busy {
		return false
	}
	if th.AgentTerm != nil {
		select {
		case <-th.AgentTerm.Done():
		default:
			return false
		}
	}
	for _, pane := range a.Panes {
		for _, tab := range pane.Tabs {
			if tab.ThreadID == th.ID && tab.edit != nil {
				return false
			}
		}
	}
	return true
}

func isSameMoveTarget(th *Thread, target MoveSessionTarget) bool {
	if th == nil {
		return true
	}
	switch target.Kind {
	case MoveTargetQuickChat:
		return th.isQuickChat()
	case MoveTargetMainRepo:
		return th.isMainRepo() && th.RepoID == target.RepoID
	case MoveTargetExistingWorktree:
		if !th.isWorktree() || th.RepoID != target.RepoID {
			return false
		}
		return normalizeWorktreeKey(th.RepoID, th.WorktreePath, th.Branch) ==
			normalizeWorktreeKey(target.RepoID, target.WorktreePath, target.Branch)
	default:
		return false
	}
}

func (a *App) canDropSessionOnTarget(payload sessionDragPayload, target MoveSessionTarget) bool {
	th := a.threadByID(payload.ThreadID)
	return th != nil && a.canMoveThread(th) && !isSameMoveTarget(th, target)
}

func (a *App) moveContextHandoff(t *Thread) *handoffInput {
	if t == nil || len(t.Messages) == 0 {
		return nil
	}
	start := 0
	for i, m := range slices.Backward(t.Messages) {
		if m != nil && m.HandoffFrom != "" {
			start = i
			break
		}
	}
	history := handoffExcerpt(&Thread{Messages: t.Messages[start:]}, handoffBudget)
	if strings.TrimSpace(history) == "" {
		return nil
	}
	return &handoffInput{context: "[Cove] " + a.t("handoff.reference") + "\n" + history + "\n[/Cove]\n\n"}
}

// moveThread relocates th to another project's main directory, an existing
// worktree, a newly created worktree, or Quick Chat. Moving never deletes the
// previous Git worktree on disk; when the effective working directory changes,
// stale CLI sessions/PTYs are reset and prior conversation context is carried
// over automatically on the next turn.
func (a *App) moveThread(th *Thread, target MoveSessionTarget) bool {
	if th == nil || a.threadByID(th.ID) != th {
		return false
	}
	if !a.canMoveThread(th) {
		a.toast(a.t("moveSession.busy"))
		return false
	}

	var repo *Repo
	if target.Kind != MoveTargetQuickChat {
		repo = a.repoByID(target.RepoID)
		if repo == nil {
			return false
		}
		if target.Kind == MoveTargetNewWorktree && !repo.supportsWorktrees() {
			target.Kind = MoveTargetMainRepo
		}
	}
	if isSameMoveTarget(th, target) {
		return false
	}

	oldDir := canonicalDir(a.effectiveWorkDir(th))
	snap := snapshotThreadLocation(th)
	needsCreateWorktree := false
	var targetLabel string

	switch target.Kind {
	case MoveTargetQuickChat:
		th.RepoID = ""
		th.Workspace = WorkspaceQuick
		th.WorktreePath = ""
		th.Branch = ""
		th.BaseBranch = ""
		th.ImportedDir = nil
		th.worktreeMissing = false
		targetLabel = a.t("sidebar.sectionChats")

	case MoveTargetMainRepo:
		th.RepoID = repo.ID
		th.Workspace = WorkspaceMainRepo
		th.WorktreePath = repo.Path
		th.Branch = ""
		th.BaseBranch = ""
		if !repo.NonGit {
			th.Branch = repo.mainDirBranch()
			th.BaseBranch = repo.BaseBranch
		}
		th.ImportedDir = nil
		th.worktreeMissing = false
		th.IsDemo = repo.IsDemo
		targetLabel = repo.Name

	case MoveTargetExistingWorktree:
		th.RepoID = repo.ID
		th.Workspace = WorkspaceWorktree
		th.WorktreePath = target.WorktreePath
		th.Branch = target.Branch
		th.BaseBranch = target.BaseBranch
		if th.BaseBranch == "" && !repo.NonGit {
			th.BaseBranch = repo.BaseBranch
		}
		th.ImportedDir = nil
		th.worktreeMissing = false
		th.IsDemo = repo.IsDemo
		targetLabel = repo.Name + " · " + a.worktreeDisplayName(*repo, th)

	case MoveTargetNewWorktree:
		rawBranch := strings.TrimSpace(target.Branch)
		baseBranch := strings.TrimSpace(target.BaseBranch)
		if baseBranch == "" && !repo.NonGit {
			branches := a.repoBranches(*repo)
			if len(branches) > 0 {
				baseBranch = branches[0]
			}
		}
		var slug, branch string
		if rawBranch == "" {
			slug = a.nextCodenameSlug()
			branch = "feat/" + slug
		} else if strings.Contains(rawBranch, "/") {
			branch = rawBranch
			slug = slugifyBranch(rawBranch)
		} else {
			slug = slugifyBranch(rawBranch)
			branch = "feat/" + slug
		}
		if !repo.NonGit && baseBranch != "" {
			a.rememberRepoBranch(*repo, baseBranch)
		}
		wt := repo.Path + "/.worktrees/" + slug
		if !repo.IsDemo {
			wt = a.computeWorktreePath(*repo, slug)
		}
		th.RepoID = repo.ID
		th.Workspace = WorkspaceWorktree
		th.WorktreePath = wt
		th.Branch = branch
		th.BaseBranch = baseBranch
		th.ImportedDir = nil
		th.worktreeMissing = false
		th.IsDemo = repo.IsDemo
		needsCreateWorktree = !repo.IsDemo
		targetLabel = repo.Name + " · " + shortBranchName(branch)
	}

	newDir := canonicalDir(a.effectiveWorkDir(th))
	dirChanged := oldDir != newDir

	if dirChanged {
		// Preserve the outgoing linked worktree in repo.Worktrees so moving its
		// last session away never hides a worktree that still exists on disk.
		if snap.workspace == WorkspaceWorktree && !snap.worktreeMissing && strings.TrimSpace(snap.worktreePath) != "" {
			a.recordRepoWorktree(snap.repoID, RepoWorktree{
				Path:       snap.worktreePath,
				Branch:     snap.branch,
				BaseBranch: snap.baseBranch,
			})
		}
		// Remember the outgoing directory's SessionID in memory so an accidental
		// drop followed by dragging right back restores the native CLI session.
		if th.SessionID != "" && oldDir != "" {
			if th.movedSessions == nil || th.movedSessionMsgCount != len(th.Messages) {
				th.movedSessions = make(map[string]movedSession)
				th.movedSessionMsgCount = len(th.Messages)
			}
			th.movedSessions[oldDir] = movedSession{th.SessionID, th.CodexPrivate}
		}
		a.closeBackgroundThread(th)
		if closer, ok := a.Runner.(interface{ CloseThread(string) }); ok {
			go closer.CloseThread(th.ID)
		}
		if th.Term != nil {
			a.closeTerminal(th.Term)
			th.Term = nil
			th.TermErr = ""
			a.bumpTerminalRev(th)
		}
		th.closeAgentTUI()
		// CLI session IDs (such as Claude --resume and pooled ACP workers) are
		// scoped to the original working directory; reset and carry over context
		// on the next turn so continuing in the new project never fails.
		th.resetAgentSession()
		if th.movedSessions != nil && th.movedSessionMsgCount == len(th.Messages) {
			if restored := th.movedSessions[newDir]; restored.id != "" {
				th.SessionID, th.CodexPrivate = restored.id, restored.isolatedCodex
				th.ContextCarryover = false
			} else if len(th.Messages) > 0 {
				th.ContextCarryover = true
			}
		} else if len(th.Messages) > 0 {
			th.ContextCarryover = true
		}
		th.Files = nil
		th.diffScroll = nil
		th.ReviewNotes = nil
		if a.PreviewThreadID == th.ID {
			a.clearPreviewFile()
		}
		if a.ActiveThreadID == th.ID {
			a.ActiveFileIdx = 0
		}
		for _, pane := range a.Panes {
			for _, tab := range pane.Tabs {
				if tab.ThreadID == th.ID {
					tab.pendingSwitch = nil
					tab.QuotedRefs = nil
				}
			}
		}
	}

	// Reveal the destination section/repo/worktree so the moved session is immediately visible.
	if target.Kind == MoveTargetQuickChat {
		a.ChatsSectionCollapsed = false
	} else if repo != nil {
		if repo.Pinned {
			a.PinnedSectionCollapsed = false
		} else {
			a.ProjectsSectionCollapsed = false
		}
		if a.RepoCollapsed == nil {
			a.RepoCollapsed = make(map[string]bool)
		}
		a.RepoCollapsed[repo.ID] = false
		if a.WorktreeCardCollapsed == nil {
			a.WorktreeCardCollapsed = make(map[string]bool)
		}
		a.WorktreeCardCollapsed[worktreeGroupKey(th)] = false
	}

	if needsCreateWorktree && repo != nil {
		th.WorktreeCreating = true
		a.createWorktreeForMovedThreadAsync(*repo, th, snap)
	} else {
		if !th.IsDemo {
			a.savePreferences()
			a.publishRemoteEvent("workspace.updated", map[string]string{"thread_id": th.ID})
			if a.threadHasGitDiffs(th) {
				a.refreshThreadDiffsAsync(th, nil, false)
			}
		}
		if dirChanged {
			a.discoverPRs("")
		}
	}

	bumpSig(th.sessionRev)
	bumpSig(th.filesRev)
	a.toast(a.tf("moveSession.movedToast", map[string]any{"target": targetLabel}))
	a.Sync()
	return true
}

func (a *App) createWorktreeForMovedThreadAsync(repo Repo, th *Thread, rollback threadLocationSnapshot) {
	expectedWt := th.WorktreePath
	branch := th.Branch
	baseBranch := th.BaseBranch
	runSetup := a.RunSetupScript
	isMulti := repo.isMultiRepo()
	subRepos := slices.Clone(repo.SubRepos)
	go func() {
		var (
			finalBranch, finalWt string
			logs                 []string
			err                  error
		)
		if isMulti {
			finalBranch, finalWt, logs, err = git.CreateMultiRepoWorktree(context.Background(), repo.Path, subRepos, expectedWt, branch, runSetup)
		} else {
			finalBranch, finalWt, logs, err = git.CreateWorktree(context.Background(), repo.Path, expectedWt, branch, baseBranch, runSetup)
		}
		a.runOnUI(func() {
			if a.threadByID(th.ID) != th {
				if a.moveWorktreeDoneHook != nil {
					a.moveWorktreeDoneHook(th, err)
				}
				return
			}
			th.WorktreeCreating = false
			th.TerminalLogs = append(th.TerminalLogs, logs...)
			if err != nil {
				if th.WorktreePath == expectedWt {
					restoreThreadLocation(th, rollback)
				}
				th.TerminalLogs = append(th.TerminalLogs, "✕ "+err.Error())
				a.pendingToast = i18n.Tf(a.currentLocaleTag(), "toast.gitError", map[string]any{"err": err.Error()})
				bumpSig(th.sessionRev)
				a.Sync()
				if a.moveWorktreeDoneHook != nil {
					a.moveWorktreeDoneHook(th, err)
				}
				return
			}
			th.Branch = finalBranch
			th.WorktreePath = finalWt
			a.recordRepoWorktree(repo.ID, RepoWorktree{Path: finalWt, Branch: finalBranch, BaseBranch: th.BaseBranch})
			a.track("worktree_created")
			if a.WorktreeCardCollapsed == nil {
				a.WorktreeCardCollapsed = make(map[string]bool)
			}
			a.WorktreeCardCollapsed[worktreeGroupKey(th)] = false
			a.savePreferences()
			a.refreshThreadDiffsAsync(th, nil, false)
			a.discoverPRs("")
			a.publishRemoteEvent("workspace.updated", map[string]string{"thread_id": th.ID})
			bumpSig(th.sessionRev)
			a.Sync()
			if a.moveWorktreeDoneHook != nil {
				a.moveWorktreeDoneHook(th, nil)
			}
		})
	}()
}

// openMoveSessionModal opens the "Move session" dialog initialized for th.
func (a *App) openMoveSessionModal(th *Thread) {
	if th == nil || a.threadByID(th.ID) != th {
		return
	}
	if !a.canMoveThread(th) {
		a.toast(a.t("moveSession.busy"))
		return
	}
	a.closeTransientMenus()

	state := MoveSessionModalState{
		Open:     true,
		ThreadID: th.ID,
	}
	// Preselect the first alternative repository when available, otherwise the
	// current repo (to switch worktrees) or Quick Chat when no repos exist.
	var picked *Repo
	for i := range a.Repos {
		if a.Repos[i].ID != th.RepoID {
			picked = &a.Repos[i]
			break
		}
	}
	if picked == nil && len(a.Repos) > 0 {
		picked = &a.Repos[0]
	}
	if picked == nil {
		state.TargetQuick = true
	} else {
		a.selectMoveModalRepo(&state, *picked, th)
	}
	a.MoveSession = state
	a.markOverlays()
}

func (a *App) selectMoveModalRepo(state *MoveSessionModalState, repo Repo, th *Thread) {
	state.TargetQuick = false
	state.RepoID = repo.ID
	state.BranchDropOpen = false
	state.BranchSearch = ""
	if !repo.NonGit {
		state.BaseBranch = a.preferredBaseBranch(repo)
	} else {
		state.BaseBranch = ""
	}
	opts := a.existingWorktreesForRepo(repo.ID)
	if !repo.supportsWorktrees() {
		state.TargetMode = MoveTargetMainRepo
		state.WorktreeKey = ""
		return
	}
	// Default to Main directory unless the session is already in this repo's main dir.
	if th != nil && th.isMainRepo() && th.RepoID == repo.ID {
		if len(opts) > 0 {
			state.TargetMode = MoveTargetExistingWorktree
			state.WorktreeKey = normalizeWorktreeKey(opts[0].RepoID, opts[0].WorktreePath, opts[0].Branch)
		} else {
			state.TargetMode = MoveTargetNewWorktree
			state.WorktreeKey = ""
		}
		return
	}
	state.TargetMode = MoveTargetMainRepo
	if len(opts) > 0 {
		state.WorktreeKey = normalizeWorktreeKey(opts[0].RepoID, opts[0].WorktreePath, opts[0].Branch)
	} else {
		state.WorktreeKey = ""
	}
}

func (a *App) resolveMoveModalTarget() (MoveSessionTarget, bool) {
	m := a.MoveSession
	if m.TargetQuick {
		return MoveSessionTarget{Kind: MoveTargetQuickChat}, true
	}
	repo := a.repoByID(m.RepoID)
	if repo == nil {
		return MoveSessionTarget{}, false
	}
	if !repo.supportsWorktrees() || m.TargetMode == MoveTargetMainRepo {
		return MoveSessionTarget{Kind: MoveTargetMainRepo, RepoID: repo.ID}, true
	}
	if m.TargetMode == MoveTargetExistingWorktree {
		opts := a.existingWorktreesForRepo(repo.ID)
		for _, opt := range opts {
			if normalizeWorktreeKey(opt.RepoID, opt.WorktreePath, opt.Branch) == m.WorktreeKey {
				return MoveSessionTarget{
					Kind:         MoveTargetExistingWorktree,
					RepoID:       opt.RepoID,
					Branch:       opt.Branch,
					BaseBranch:   opt.BaseBranch,
					WorktreePath: opt.WorktreePath,
				}, true
			}
		}
		if len(opts) > 0 {
			opt := opts[0]
			return MoveSessionTarget{
				Kind:         MoveTargetExistingWorktree,
				RepoID:       opt.RepoID,
				Branch:       opt.Branch,
				BaseBranch:   opt.BaseBranch,
				WorktreePath: opt.WorktreePath,
			}, true
		}
		return MoveSessionTarget{}, false
	}
	return MoveSessionTarget{
		Kind:       MoveTargetNewWorktree,
		RepoID:     repo.ID,
		Branch:     strings.TrimSpace(m.BranchName),
		BaseBranch: strings.TrimSpace(m.BaseBranch),
	}, true
}

func (a *App) submitMoveSessionModal() bool {
	if !a.MoveSession.Open {
		return false
	}
	th := a.threadByID(a.MoveSession.ThreadID)
	target, ok := a.resolveMoveModalTarget()
	if !ok || th == nil || isSameMoveTarget(th, target) {
		return false
	}
	a.MoveSession.Open = false
	a.MoveSession.BranchDropOpen = false
	a.markOverlays()
	return a.moveThread(th, target)
}
