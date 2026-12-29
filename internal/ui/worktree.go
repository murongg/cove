package coveui

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"cove/internal/core"
	"cove/internal/git"
)

func cleanWorktreePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	return filepath.Clean(expandHome(p))
}

func worktreePathMapKey(p string) string {
	clean := cleanWorktreePath(p)
	if runtime.GOOS == "windows" {
		return strings.ToLower(clean)
	}
	return clean
}

func sameWorktreePath(a, b string) bool {
	ca, cb := cleanWorktreePath(a), cleanWorktreePath(b)
	if ca == "" || cb == "" {
		return ca == cb
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

func threadWorktreeKey(t *Thread) string {
	return normalizeWorktreeKey(t.RepoID, t.WorktreePath, t.Branch)
}

func (a *App) isRemovingWorktree(t *Thread) bool {
	return t.isWorktree() && a.removingWorktrees[threadWorktreeKey(t)]
}

// recordRepoWorktree registers or updates a linked worktree on repo.Worktrees
// so it stays visible in the sidebar even when it has zero active sessions.
func (a *App) recordRepoWorktree(repoID string, wt RepoWorktree) bool {
	repo := a.repoByID(repoID)
	target := cleanWorktreePath(wt.Path)
	if repo == nil || target == "" {
		return false
	}
	// Normalize non-tilde paths to OS-native separators (e.g. C:/... -> C:\...
	// on Windows) so tracked paths stay consistent with filepath.Join.
	storedPath := strings.TrimSpace(wt.Path)
	if !strings.HasPrefix(storedPath, "~") {
		storedPath = filepath.Clean(storedPath)
	}
	wt.Path = storedPath
	for i := range repo.Worktrees {
		if !sameWorktreePath(repo.Worktrees[i].Path, wt.Path) {
			continue
		}
		changed := false
		if repo.Worktrees[i].Path != wt.Path {
			repo.Worktrees[i].Path = wt.Path
			changed = true
		}
		if wt.Branch != "" && repo.Worktrees[i].Branch != wt.Branch {
			repo.Worktrees[i].Branch = wt.Branch
			changed = true
		}
		if wt.BaseBranch != "" && repo.Worktrees[i].BaseBranch != wt.BaseBranch {
			repo.Worktrees[i].BaseBranch = wt.BaseBranch
			changed = true
		}
		return changed
	}
	if wt.BaseBranch == "" && !repo.NonGit {
		wt.BaseBranch = repo.BaseBranch
	}
	repo.Worktrees = append([]RepoWorktree{wt}, repo.Worktrees...)
	return true
}

func (a *App) removeRepoWorktree(repoID, wtPath string) bool {
	repo := a.repoByID(repoID)
	target := cleanWorktreePath(wtPath)
	if repo == nil || target == "" || len(repo.Worktrees) == 0 {
		return false
	}
	before := len(repo.Worktrees)
	repo.Worktrees = slices.DeleteFunc(repo.Worktrees, func(wt RepoWorktree) bool {
		return sameWorktreePath(wt.Path, wtPath)
	})
	return len(repo.Worktrees) != before
}

func (a *App) isThreadOpenInAnyTab(threadID string) bool {
	if threadID == "" {
		return false
	}
	for _, pane := range a.Panes {
		for _, tab := range pane.Tabs {
			if tab.HostURL == "" && tab.ThreadID == threadID {
				return true
			}
		}
	}
	return false
}

// isLegacyPlaceholderThread identifies synthetic empty placeholder threads
// injected by older Cove versions during repo scans so they can be retired
// cleanly on upgrade once the worktree itself is tracked on Repo.Worktrees.
func (a *App) isLegacyPlaceholderThread(th *Thread) bool {
	if th == nil || !th.isWorktree() || th.IsDemo || th.WorktreeCreating || th.worktreeMissing {
		return false
	}
	if th.Branch == "" || th.Title != th.Branch || th.ModelID != "" {
		return false
	}
	if a.keepWorktreeSession(th) || a.isThreadOpenInAnyTab(th.ID) {
		return false
	}
	return true
}

// syncRepoWorktrees reconciles repo.Worktrees against the authoritative linked
// worktree list returned by Git without creating synthetic placeholder threads.
func (a *App) syncRepoWorktrees(repoID string, paths map[string]string, listed []git.WorktreeInfo) bool {
	repo := a.repoByID(repoID)
	if repo == nil {
		return false
	}
	resolveAliasKey := func(raw string) string {
		expanded := expandHome(raw)
		if resolved, ok := paths[expanded]; ok && resolved != "" {
			return worktreePathMapKey(resolved)
		}
		return worktreePathMapKey(raw)
	}
	existingBase := make(map[string]string, len(repo.Worktrees))
	for _, wt := range repo.Worktrees {
		if k := resolveAliasKey(wt.Path); k != "" && wt.BaseBranch != "" {
			existingBase[k] = wt.BaseBranch
		}
	}
	for _, th := range a.Threads {
		if th.RepoID == repoID && th.isWorktree() && th.BaseBranch != "" {
			if k := resolveAliasKey(th.WorktreePath); k != "" && existingBase[k] == "" {
				existingBase[k] = th.BaseBranch
			}
		}
	}

	listedByKey := make(map[string]git.WorktreeInfo, len(listed))
	listedOrder := make([]string, 0, len(listed))
	for _, wt := range listed {
		clean := cleanWorktreePath(wt.Path)
		if clean == "" {
			continue
		}
		wt.Path = clean
		k := worktreePathMapKey(clean)
		if _, dup := listedByKey[k]; !dup {
			listedOrder = append(listedOrder, k)
		}
		listedByKey[k] = wt
	}

	next := make([]RepoWorktree, 0, len(listedOrder))
	added := make(map[string]bool, len(listedOrder))
	makeEntry := func(wt git.WorktreeInfo, mapKey string) RepoWorktree {
		base := existingBase[mapKey]
		if base == "" && !repo.NonGit {
			base = repo.BaseBranch
		}
		// wt.Path is already cleaned to OS-native separators above so
		// Windows forward-slash porcelain paths never diverge from filepath.Join.
		return RepoWorktree{Path: wt.Path, Branch: wt.Branch, BaseBranch: base}
	}

	// Keep previously tracked worktrees in their existing sidebar order so
	// refreshing or deleting a session never causes rows to jump around.
	for _, old := range repo.Worktrees {
		k := resolveAliasKey(old.Path)
		if k == "" || added[k] {
			continue
		}
		if wt, ok := listedByKey[k]; ok {
			oldKey := normalizeWorktreeKey(repoID, old.Path, old.Branch)
			newKey := normalizeWorktreeKey(repoID, wt.Path, wt.Branch)
			if oldKey != newKey {
				if name := a.WorktreeNames[oldKey]; name != "" && a.WorktreeNames[newKey] == "" {
					if a.WorktreeNames == nil {
						a.WorktreeNames = make(map[string]string)
					}
					a.WorktreeNames[newKey] = name
					delete(a.WorktreeNames, oldKey)
				}
				if a.WorktreeCardCollapsed[oldKey] {
					if a.WorktreeCardCollapsed == nil {
						a.WorktreeCardCollapsed = make(map[string]bool)
					}
					a.WorktreeCardCollapsed[newKey] = true
					delete(a.WorktreeCardCollapsed, oldKey)
				}
			}
			next = append(next, makeEntry(wt, k))
			added[k] = true
		} else if a.removingWorktrees[normalizeWorktreeKey(repoID, old.Path, old.Branch)] {
			next = append(next, old)
			added[k] = true
		}
	}
	for _, k := range listedOrder {
		if added[k] {
			continue
		}
		next = append(next, makeEntry(listedByKey[k], k))
		added[k] = true
	}

	changed := !slices.Equal(repo.Worktrees, next)
	// Clean up sidebar metadata for worktrees removed outside Cove that no longer have sessions.
	threadKeys := make(map[string]bool)
	for _, th := range a.Threads {
		if th.RepoID == repoID && th.isWorktree() {
			threadKeys[threadWorktreeKey(th)] = true
		}
	}
	for _, old := range repo.Worktrees {
		k := resolveAliasKey(old.Path)
		if added[k] {
			continue
		}
		key := normalizeWorktreeKey(repoID, old.Path, old.Branch)
		if !threadKeys[key] {
			delete(a.WorktreeCardCollapsed, key)
			delete(a.WorktreeNames, key)
		}
	}
	repo.Worktrees = next

	// Retire unused legacy synthetic placeholder threads for worktrees now
	// represented directly in repo.Worktrees.
	var removed map[*Thread]bool
	for _, th := range a.Threads {
		if th.RepoID != repoID || !a.isLegacyPlaceholderThread(th) {
			continue
		}
		if !added[worktreePathMapKey(th.WorktreePath)] {
			continue
		}
		if removed == nil {
			removed = make(map[*Thread]bool)
		}
		removed[th] = true
		a.cleanupThreadState(th.ID, th.WorktreePath)
		if a.ActiveThreadID == th.ID {
			a.ActiveThreadID = ""
		}
	}
	if len(removed) > 0 {
		a.Threads = slices.DeleteFunc(a.Threads, func(th *Thread) bool { return removed[th] })
		a.threadsPrune = true
		changed = true
	}
	if changed {
		a.publishRemoteEvent("workspace.updated", nil)
	}
	return changed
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
	}
	// Drop repo.Worktrees entries explicitly reported missing in paths (e.g. nested worktrees).
	if repo := a.repoByID(repoID); repo != nil && len(repo.Worktrees) > 0 {
		before := len(repo.Worktrees)
		repo.Worktrees = slices.DeleteFunc(repo.Worktrees, func(wt RepoWorktree) bool {
			path := expandHome(wt.Path)
			resolved, checked := paths[path]
			if !checked || resolved != "" {
				return false
			}
			key := normalizeWorktreeKey(repoID, wt.Path, wt.Branch)
			if !slices.ContainsFunc(a.Threads, func(th *Thread) bool {
				return th.RepoID == repoID && th.isWorktree() && threadWorktreeKey(th) == key
			}) {
				delete(a.WorktreeCardCollapsed, key)
				delete(a.WorktreeNames, key)
			}
			return true
		})
		if len(repo.Worktrees) != before {
			changed = true
		}
	}
	if len(removed) > 0 || changed {
		if len(removed) > 0 {
			a.publishRemoteEvent("workspace.updated", nil)
		}
		return true
	}
	return false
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
	if t != nil && t.BaseBranch != "" {
		return t.BaseBranch
	}
	return repo.BaseBranch
}

func (a *App) inspectWorktreeRemoval(t *Thread) {
	if t == nil || t.IsDemo {
		return
	}
	a.inspectWorktreeRemovalTarget(t.RepoID, t.WorktreePath, t.BaseBranch, t.IsDemo)
}

func (a *App) inspectConfirmDelete() {
	state := &a.ConfirmDelete
	if state.RepoID != "" {
		a.inspectWorktreeRemovalTarget(state.RepoID, state.WorktreePath, state.BaseBranch, state.IsDemo)
		return
	}
	a.inspectWorktreeRemoval(a.threadByID(state.ThreadID))
}

func (a *App) inspectWorktreeRemovalTarget(repoID, wtPath, baseBranch string, isDemo bool) {
	if isDemo {
		return
	}
	state := &a.ConfirmDelete
	state.Checking, state.Err = true, nil
	state.Inspection = git.WorktreeRemoval{}
	repo := a.repoByID(repoID)
	if repo == nil {
		state.Checking, state.Err = false, core.ErrRepoNotFound
		return
	}
	base := baseBranch
	if base == "" {
		base = repo.BaseBranch
	}
	root := repo.Path
	isMulti, subRepos := repo.isMultiRepo(), slices.Clone(repo.SubRepos)
	request := a.nextID("delete")
	state.request = request
	go func() {
		var (
			inspection git.WorktreeRemoval
			err        error
		)
		if isMulti {
			inspection, err = git.InspectMultiRepoWorktreeRemoval(context.Background(), root, subRepos, wtPath)
		} else {
			inspection, err = git.InspectWorktreeRemoval(context.Background(), root, wtPath, base)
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
	if !t.isWorktree() {
		remove := func() {
			a.forgetWorktree(id)
			done(git.WorktreeRemoval{}, nil)
		}
		if !a.stopBackgroundBefore(remove, t) {
			remove()
		}
		return
	}
	a.deleteWorktreeTarget(ctx, t.RepoID, t.ID, t.WorktreePath, t.Branch, t.BaseBranch, t.IsDemo, discardIgnored, done)
}

// deleteWorktreeTarget removes a linked Git worktree on disk (whether it has
// active sessions or zero sessions) and forgets its UI/sidebar state.
func (a *App) deleteWorktreeTarget(ctx context.Context, repoID, threadID, wtPath, branch, baseBranch string, isDemo, discardIgnored bool, done func(git.WorktreeRemoval, error)) {
	if err := ctx.Err(); err != nil {
		done(git.WorktreeRemoval{}, err)
		return
	}
	if isDemo {
		var siblings []*Thread
		key := normalizeWorktreeKey(repoID, wtPath, branch)
		for _, sibling := range a.Threads {
			if sibling.isWorktree() && threadWorktreeKey(sibling) == key {
				siblings = append(siblings, sibling)
			}
		}
		remove := func() {
			a.forgetWorktreeByKey(repoID, wtPath, branch, true)
			done(git.WorktreeRemoval{}, nil)
		}
		if !a.stopBackgroundBefore(remove, siblings...) {
			remove()
		}
		return
	}
	repo := a.repoByID(repoID)
	if repo == nil {
		done(git.WorktreeRemoval{}, core.ErrRepoNotFound)
		return
	}
	key := normalizeWorktreeKey(repoID, wtPath, branch)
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
	base := baseBranch
	if base == "" {
		base = repo.BaseBranch
	}
	root := repo.Path
	removedCanon := resolveExistingAncestor(wtPath)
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
				result, err = git.RemoveMultiRepoWorktreeIncludingIgnored(removeCtx, root, subRepos, wtPath)
			} else {
				result, err = git.RemoveMultiRepoWorktree(removeCtx, root, subRepos, wtPath)
			}
		} else if discardIgnored {
			result, err = git.RemoveWorktreeIncludingIgnored(removeCtx, root, wtPath, base)
		} else {
			result, err = git.RemoveWorktree(removeCtx, root, wtPath, base)
		}
		a.runOnUI(func() {
			delete(a.removingWorktrees, key)
			if err == nil {
				_ = threadID
				a.forgetWorktreeByKey(repoID, wtPath, branch, false)
				if a.reconcileRemovedNestedWorktrees(repoID, wtPath, removedCanon) {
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
	checkNested := func(rawPath string) {
		wtPath := expandHome(rawPath)
		childClean := filepath.Clean(wtPath)
		childCanon := resolveExistingAncestor(wtPath)
		if isNestedWorktreePath(parentClean, childClean) ||
			(removedCanon != "" && (isNestedWorktreePath(removedCanon, childClean) || isNestedWorktreePath(removedCanon, childCanon))) {
			nested[wtPath] = ""
		}
	}
	for _, th := range a.Threads {
		if th.RepoID != repoID || !th.isWorktree() || th.IsDemo || th.WorktreeCreating {
			continue
		}
		checkNested(th.WorktreePath)
	}
	if repo := a.repoByID(repoID); repo != nil && !repo.IsDemo {
		for _, wt := range repo.Worktrees {
			checkNested(wt.Path)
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
	repoID, wtPath, branch, baseBranch, isDemo := state.RepoID, state.WorktreePath, state.Branch, state.BaseBranch, state.IsDemo
	state.Removing = true
	a.markOverlays()
	finish := func(result git.WorktreeRemoval, err error) {
		if a.ConfirmDelete.request == request && a.ConfirmDelete.ThreadID == id && a.ConfirmDelete.WorktreePath == wtPath {
			a.ConfirmDelete.Removing = false
			a.ConfirmDelete.Err = err
			a.ConfirmDelete.Open = err != nil && a.ConfirmDelete.Open
		}
		if err == nil && result.PreserveBranch {
			a.toast(a.tf("confirm.worktreeBranchKept", map[string]any{"branch": result.Branch}))
		}
		a.Sync()
	}
	if repoID == "" && id != "" {
		a.deleteThreadByID(context.Background(), id, discardIgnored, finish)
		return
	}
	a.deleteWorktreeTarget(context.Background(), repoID, id, wtPath, branch, baseBranch, isDemo, discardIgnored, finish)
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
