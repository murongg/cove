package coveui

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"cove/internal/core"
	"cove/internal/git"
)

func threadWorktreeKey(t *Thread) string {
	return normalizeWorktreeKey(t.RepoID, t.WorktreePath, t.Branch)
}

func (a *App) isRemovingWorktree(t *Thread) bool {
	return t.isWorktree() && a.removingWorktrees[threadWorktreeKey(t)]
}

func (a *App) reconcileWorktrees(repoID string, paths map[string]string, listed []git.WorktreeInfo) bool {
	byBranch := make(map[string]string, len(listed))
	for _, wt := range listed {
		byBranch[wt.Branch] = wt.Path
	}
	changed := false
	missing := make(map[string][]*Thread)
	for _, th := range a.Threads {
		if th.RepoID != repoID || !th.isWorktree() || th.IsDemo || th.WorktreeCreating || a.isRemovingWorktree(th) {
			continue
		}
		path := expandHome(th.WorktreePath)
		resolved, checked := paths[path]
		if !checked {
			continue
		}
		// Repair moved checkouts before deciding whether a session has lost its directory.
		if resolved == "" || !filepath.IsAbs(path) {
			if next := byBranch[th.Branch]; next != "" {
				resolved = next
			}
		}
		gone := resolved == ""
		if !gone && resolved != path {
			th.WorktreePath = resolved
			changed = true
		}
		recovered := th.worktreeMissing && !gone
		th.worktreeMissing = gone
		if recovered {
			a.refreshThreadDiffsAsync(th, nil, false)
		}
		if gone && filepath.IsAbs(path) {
			key := threadWorktreeKey(th)
			missing[key] = append(missing[key], th)
		}
	}
	// Drop only empty placeholders from the index. Never prune conversation files on refresh.
	removed := make(map[*Thread]bool)
	for key, group := range missing {
		if slices.ContainsFunc(group, a.keepWorktreeSession) {
			continue
		}
		delete(a.WorktreeCardCollapsed, key)
		delete(a.WorktreeNames, key)
		for _, th := range group {
			removed[th] = true
			a.cleanupThreadState(th.ID, th.WorktreePath)
			a.removeThreadFromTabs(th.ID)
			if a.ActiveThreadID == th.ID {
				a.ActiveThreadID = ""
			}
		}
	}
	if len(removed) > 0 {
		a.Threads = slices.DeleteFunc(a.Threads, func(th *Thread) bool { return removed[th] })
		a.publishRemoteEvent("workspace.updated", nil)
	}
	return changed || len(removed) > 0
}

func (a *App) keepWorktreeSession(th *Thread) bool {
	if th.Status != StatusReady || th.RunHandle != nil || th.background != nil || th.Term != nil || th.termOpening ||
		th.AgentTerm != nil || th.cancelTUIStart != nil || th.tuiUsed || len(th.tasks) > 0 {
		return true
	}
	if th.SessionID != "" || th.Pinned || th.CustomTitle != "" || th.ExternalID != "" || th.goal != nil ||
		len(th.Messages) > 0 || len(th.Queue) > 0 || len(th.ReviewNotes) > 0 {
		return true
	}
	for _, pane := range a.Panes {
		for _, tab := range pane.Tabs {
			if tab.ThreadID == th.ID && (tab.Pinned || tab.ComposerInput != "" || tab.TrayInput != "" ||
				len(tab.Attachments) > 0 || len(tab.QuotedRefs) > 0) {
				return true
			}
		}
	}
	return false
}

func worktreeBase(t *Thread, repo *Repo) string {
	if t.BaseBranch != "" {
		return t.BaseBranch
	}
	return repo.BaseBranch
}

func (a *App) inspectWorktreeRemoval(t *Thread) {
	if t == nil || t.IsDemo {
		return
	}
	state := &a.ConfirmDelete
	state.Checking, state.Err = true, nil
	state.Inspection = git.WorktreeRemoval{}
	repo := a.repoByID(t.RepoID)
	if repo == nil {
		state.Checking, state.Err = false, core.ErrRepoNotFound
		return
	}
	root, path, base := repo.Path, t.WorktreePath, worktreeBase(t, repo)
	isMulti, subRepos := repo.isMultiRepo(), slices.Clone(repo.SubRepos)
	request := a.nextID("delete")
	state.request = request
	go func() {
		var (
			inspection git.WorktreeRemoval
			err        error
		)
		if isMulti {
			inspection, err = git.InspectMultiRepoWorktreeRemoval(context.Background(), root, subRepos, path)
		} else {
			inspection, err = git.InspectWorktreeRemoval(context.Background(), root, path, base)
		}
		a.runOnUI(func() {
			if a.ConfirmDelete.request != request {
				return
			}
			a.ConfirmDelete.Checking = false
			a.ConfirmDelete.Err = err
			a.ConfirmDelete.Inspection = inspection
			a.markOverlays()
		})
	}()
}

// deleteThreadByID starts Git work from the UI thread and delivers its result there.
func (a *App) deleteThreadByID(ctx context.Context, id string, discardIgnored bool, done func(git.WorktreeRemoval, error)) {
	t := a.threadByID(id)
	if err := ctx.Err(); err != nil {
		done(git.WorktreeRemoval{}, err)
		return
	}
	if t == nil {
		done(git.WorktreeRemoval{}, core.ErrThreadNotFound)
		return
	}
	if t.IsDemo || !t.isWorktree() {
		remove := func() {
			a.forgetWorktree(id)
			done(git.WorktreeRemoval{}, nil)
		}
		if !a.stopBackgroundBefore(remove, t) {
			remove()
		}
		return
	}
	repo := a.repoByID(t.RepoID)
	if repo == nil {
		done(git.WorktreeRemoval{}, core.ErrRepoNotFound)
		return
	}
	key := threadWorktreeKey(t)
	if a.removingWorktrees[key] {
		done(git.WorktreeRemoval{}, core.ErrWorktreeBusy)
		return
	}
	for _, sibling := range a.Threads {
		if !sibling.isWorktree() || threadWorktreeKey(sibling) != key {
			continue
		}
		if busy, _ := threadActiveRun(sibling); busy || sibling.WorktreeCreating {
			done(git.WorktreeRemoval{}, core.ErrWorktreeBusy)
			return
		}
	}
	if a.removingWorktrees == nil {
		a.removingWorktrees = make(map[string]bool)
	}
	a.removingWorktrees[key] = true
	repoID := t.RepoID
	root, path, base := repo.Path, t.WorktreePath, worktreeBase(t, repo)
	removedCanon := resolveExistingAncestor(path)
	isMulti, subRepos := repo.isMultiRepo(), slices.Clone(repo.SubRepos)
	go func() {
		// Finish reconciling desktop state even if a remote caller disconnects.
		removeCtx := context.WithoutCancel(ctx)
		var (
			result git.WorktreeRemoval
			err    error
		)
		if isMulti {
			if discardIgnored {
				result, err = git.RemoveMultiRepoWorktreeIncludingIgnored(removeCtx, root, subRepos, path)
			} else {
				result, err = git.RemoveMultiRepoWorktree(removeCtx, root, subRepos, path)
			}
		} else if discardIgnored {
			result, err = git.RemoveWorktreeIncludingIgnored(removeCtx, root, path, base)
		} else {
			result, err = git.RemoveWorktree(removeCtx, root, path, base)
		}
		a.runOnUI(func() {
			delete(a.removingWorktrees, key)
			// Keep sibling sessions and their history until Git removes the checkout.
			if err == nil && a.threadByID(id) == nil {
				for _, sibling := range a.Threads {
					if sibling.isWorktree() && threadWorktreeKey(sibling) == key {
						id = sibling.ID
						break
					}
				}
			}
			if err == nil {
				a.forgetWorktree(id)
				if a.reconcileRemovedNestedWorktrees(repoID, path, removedCanon) {
					a.savePreferences()
				}
				if a.Win != nil {
					if r := a.repoByID(repoID); r != nil && !r.IsDemo {
						a.syncRealRepoAsync(*r)
					}
				}
			}
			done(result, err)
		})
	}()
}

// reconcileRemovedNestedWorktrees immediately reconciles any tracked worktrees
// that lived inside a just-deleted parent worktree directory (e.g. .worktree/*)
// so empty placeholders disappear in the same frame and sessions with history
// are marked missing without waiting for a manual repo refresh.
func (a *App) reconcileRemovedNestedWorktrees(repoID, removedPath, removedCanon string) bool {
	parentClean := filepath.Clean(expandHome(removedPath))
	if parentClean == "" || !filepath.IsAbs(parentClean) {
		return false
	}
	nested := make(map[string]string)
	for _, th := range a.Threads {
		if th.RepoID != repoID || !th.isWorktree() || th.IsDemo || th.WorktreeCreating {
			continue
		}
		wtPath := expandHome(th.WorktreePath)
		childClean := filepath.Clean(wtPath)
		childCanon := resolveExistingAncestor(wtPath)
		if isNestedWorktreePath(parentClean, childClean) ||
			(removedCanon != "" && (isNestedWorktreePath(removedCanon, childClean) || isNestedWorktreePath(removedCanon, childCanon))) {
			nested[wtPath] = ""
		}
	}
	if len(nested) == 0 {
		return false
	}
	return a.reconcileWorktrees(repoID, nested, nil)
}

func isNestedWorktreePath(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil || rel == "." || rel == "" {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// resolveExistingAncestor canonicalizes symlinks on the longest existing
// ancestor of p so nested-path comparisons still match after a parent directory
// has been deleted on disk (e.g. /var vs /private/var on macOS).
func resolveExistingAncestor(p string) string {
	clean := filepath.Clean(expandHome(p))
	if clean == "" {
		return ""
	}
	cur := clean
	var tail []string
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return filepath.Clean(resolved)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return clean
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

func (a *App) confirmWorktreeRemoval(discardIgnored bool) {
	state := &a.ConfirmDelete
	if !state.Open || state.Removing {
		return
	}
	id, request := state.ThreadID, state.request
	state.Removing = true
	a.markOverlays()
	a.deleteThreadByID(context.Background(), id, discardIgnored, func(result git.WorktreeRemoval, err error) {
		if a.ConfirmDelete.ThreadID == id && a.ConfirmDelete.request == request {
			a.ConfirmDelete.Removing = false
			a.ConfirmDelete.Err = err
			a.ConfirmDelete.Open = err != nil && a.ConfirmDelete.Open
		}
		if err == nil && result.PreserveBranch {
			a.toast(a.tf("confirm.worktreeBranchKept", map[string]any{"branch": result.Branch}))
		}
		a.Sync()
	})
}

func (a *App) worktreeRemovalError(err error) string {
	switch {
	case errors.Is(err, core.ErrWorktreeBusy):
		return a.t("confirm.worktreeBusy")
	case errors.Is(err, git.ErrWorktreeDirty):
		return a.t("confirm.worktreeChanged")
	case errors.Is(err, git.ErrDetachedWorktree):
		return a.t("confirm.worktreeDetached")
	default:
		return a.tf("confirm.worktreeError", map[string]any{"error": err.Error()})
	}
}
