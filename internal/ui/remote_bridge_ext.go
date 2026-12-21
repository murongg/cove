package coveui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"cove/internal/agent"
	"cove/internal/config"
	"cove/internal/core"
	"cove/internal/git"
)

func (d *desktopRemoteAdapter) RemoveRepo(ctx context.Context, repoID string) error {
	var found bool
	if err := d.app.runOnUISync(ctx, true, func() {
		for i, r := range d.app.Repos {
			if !r.IsDemo && (r.ID == repoID || r.Name == repoID) {
				found = true
				d.app.Repos = append(d.app.Repos[:i], d.app.Repos[i+1:]...)
				d.app.markSidebar()
				d.app.savePreferences()
				return
			}
		}
	}); err != nil {
		return err
	}
	if !found {
		return core.ErrRepoNotFound
	}
	d.app.publishRemoteEvent("repo.removed", map[string]string{"repo_id": repoID})
	return nil
}

func (d *desktopRemoteAdapter) ListWorktrees(ctx context.Context, repoID string) ([]core.WorktreeEntry, error) {
	var repo Repo
	var found bool
	if err := d.app.runOnUISync(ctx, false, func() {
		for _, r := range d.app.Repos {
			if !r.IsDemo && (r.ID == repoID || r.Name == repoID) {
				repo = r
				found = true
				return
			}
		}
	}); err != nil {
		return nil, err
	}
	if !found {
		return nil, core.ErrRepoNotFound
	}
	if !repo.supportsWorktrees() {
		return nil, nil
	}
	var (
		wts []git.WorktreeInfo
		err error
	)
	if repo.isMultiRepo() {
		wts, err = git.ListMultiRepoWorktrees(ctx, repo.Path, repo.SubRepos)
	} else {
		wts, err = git.ListWorktrees(ctx, repo.Path)
	}
	if err != nil {
		return nil, err
	}
	out := make([]core.WorktreeEntry, 0, len(wts))
	for _, wt := range wts {
		out = append(out, core.WorktreeEntry{Path: wt.Path, Branch: wt.Branch})
	}
	return out, nil
}

func (d *desktopRemoteAdapter) InspectWorktreeRemoval(ctx context.Context, threadID string) (core.WorktreeRemovalInfo, error) {
	var (
		found        bool
		wtPath       string
		branch       string
		base         string
		repoRoot     string
		isMulti      bool
		subRepos     []string
		busySiblings int
	)
	if err := d.app.runOnUISync(ctx, false, func() {
		th := d.app.threadByID(threadID)
		if th == nil || th.IsDemo {
			return
		}
		found = true
		wtPath, branch, base = th.WorktreePath, th.Branch, th.BaseBranch
		if r := d.app.repoByID(th.RepoID); r != nil {
			repoRoot = r.Path
			isMulti = r.isMultiRepo()
			subRepos = slices.Clone(r.SubRepos)
		}
		for _, other := range d.app.Threads {
			if other.ID != th.ID && other.WorktreePath == wtPath && (other.Status == StatusRunning || other.Status == StatusWaiting) {
				busySiblings++
			}
		}
	}); err != nil {
		return core.WorktreeRemovalInfo{}, err
	}
	if !found {
		return core.WorktreeRemovalInfo{}, core.ErrThreadNotFound
	}
	info := core.WorktreeRemovalInfo{
		WorktreePath: wtPath,
		Branch:       branch,
		BusySiblings: busySiblings,
	}
	if repoRoot == "" || wtPath == "" || repoRoot == wtPath {
		return info, nil
	}
	var (
		rem git.WorktreeRemoval
		err error
	)
	if isMulti {
		rem, err = git.InspectMultiRepoWorktreeRemoval(ctx, repoRoot, subRepos, wtPath)
	} else {
		rem, err = git.InspectWorktreeRemoval(ctx, repoRoot, wtPath, base)
	}
	if err != nil {
		return info, err
	}
	if rem.Branch != "" {
		info.Branch = rem.Branch
	}
	info.Dirty = rem.Uncommitted > 0 || rem.Ignored > 0
	info.DirtyCount = rem.Uncommitted + rem.Ignored
	info.Detached = rem.DetachedAtRisk
	info.Unmerged = rem.Unmerged > 0
	info.BranchKept = rem.PreserveBranch
	return info, nil
}

func (d *desktopRemoteAdapter) threadRootDir(ctx context.Context, threadID string) (string, error) {
	var root string
	var found bool
	if err := d.app.runOnUISync(ctx, false, func() {
		th := d.app.threadByID(threadID)
		if th == nil || th.IsDemo {
			return
		}
		found = true
		if th.WorktreePath != "" {
			root = expandHome(th.WorktreePath)
			return
		}
		if r := d.app.repoByID(th.RepoID); r != nil {
			root = expandHome(r.Path)
		}
	}); err != nil {
		return "", err
	}
	if !found {
		return "", core.ErrThreadNotFound
	}
	if root == "" {
		return "", errors.New("thread has no workspace directory")
	}
	return root, nil
}

func (d *desktopRemoteAdapter) ListThreadFiles(ctx context.Context, threadID, relDir string) ([]core.FileEntry, error) {
	root, err := d.threadRootDir(ctx, threadID)
	if err != nil {
		return nil, err
	}
	return core.ListWorkspaceFiles(root, relDir)
}

func (d *desktopRemoteAdapter) ReadThreadFile(ctx context.Context, threadID, relPath string) (core.FileContent, error) {
	root, err := d.threadRootDir(ctx, threadID)
	if err != nil {
		return core.FileContent{}, err
	}
	return core.ReadWorkspaceFile(root, relPath)
}

func (d *desktopRemoteAdapter) WriteThreadFile(ctx context.Context, threadID, relPath, content string) error {
	root, err := d.threadRootDir(ctx, threadID)
	if err != nil {
		return err
	}
	if err := core.WriteWorkspaceFile(root, relPath, content); err != nil {
		return err
	}
	d.app.publishRemoteEvent("diff.updated", map[string]string{"thread_id": threadID})
	return nil
}

func (d *desktopRemoteAdapter) UpsertReviewNote(ctx context.Context, threadID string, note config.SavedReviewNote) ([]config.SavedReviewNote, error) {
	var out []config.SavedReviewNote
	var found bool
	if err := d.app.runOnUISync(ctx, true, func() {
		th := d.app.threadByID(threadID)
		if th == nil || th.IsDemo {
			return
		}
		found = true
		if strings.TrimSpace(note.ID) == "" {
			note.ID = fmt.Sprintf("rn-%d", time.Now().UnixNano())
		}
		replaced := false
		for i := range th.ReviewNotes {
			if th.ReviewNotes[i].ID == note.ID {
				th.ReviewNotes[i] = note
				replaced = true
				break
			}
		}
		if !replaced {
			th.ReviewNotes = append(th.ReviewNotes, note)
		}
		out = slices.Clone(th.ReviewNotes)
		d.app.markDiff()
		d.app.savePreferences()
	}); err != nil {
		return nil, err
	}
	if !found {
		return nil, core.ErrThreadNotFound
	}
	d.app.publishRemoteEvent("thread.updated", map[string]string{"thread_id": threadID})
	return out, nil
}

func (d *desktopRemoteAdapter) DeleteReviewNote(ctx context.Context, threadID, noteID string) ([]config.SavedReviewNote, error) {
	var out []config.SavedReviewNote
	var found bool
	if err := d.app.runOnUISync(ctx, true, func() {
		th := d.app.threadByID(threadID)
		if th == nil || th.IsDemo {
			return
		}
		found = true
		th.ReviewNotes = slices.DeleteFunc(th.ReviewNotes, func(n config.SavedReviewNote) bool {
			return n.ID == noteID
		})
		out = slices.Clone(th.ReviewNotes)
		d.app.markDiff()
		d.app.savePreferences()
	}); err != nil {
		return nil, err
	}
	if !found {
		return nil, core.ErrThreadNotFound
	}
	d.app.publishRemoteEvent("thread.updated", map[string]string{"thread_id": threadID})
	return out, nil
}

func (d *desktopRemoteAdapter) ThreadPR(ctx context.Context, threadID string, _ bool) (core.PRDetails, error) {
	var (
		found    bool
		prURL    string
		prNum    string
		wtPath   string
		branch   string
		repoSlug string
	)
	if err := d.app.runOnUISync(ctx, false, func() {
		th := d.app.threadByID(threadID)
		if th == nil || th.IsDemo {
			return
		}
		found = true
		wtPath, branch = th.WorktreePath, th.Branch
		if pr := d.app.currentPR(th); pr != nil {
			prURL, prNum = pr.URL, pr.Number
		}
		if r := d.app.repoByID(th.RepoID); r != nil {
			repoSlug = r.RemoteSlug
		}
	}); err != nil {
		return core.PRDetails{}, err
	}
	if !found {
		return core.PRDetails{}, core.ErrThreadNotFound
	}
	if prURL == "" && wtPath != "" {
		if b, _, err := git.CheckoutHead(ctx, wtPath); err == nil && b != "" {
			branch = b
		}
		if repoSlug == "" {
			if info, err := git.InspectRepo(ctx, wtPath); err == nil && info.RemoteSlug != "" {
				repoSlug = info.RemoteSlug
			}
		}
		if repoSlug != "" && branch != "" {
			if foundURL, err := git.FindBranchPR(ctx, repoSlug, branch); err == nil && foundURL != "" {
				prURL = foundURL
				if _, num, ok := git.ParseGitHubPR(prURL); ok {
					prNum = "#" + num
				}
			}
		}
	}
	if prURL == "" {
		return core.PRDetails{Found: false}, nil
	}
	pr, err := git.ReadPullRequest(ctx, prURL)
	if err != nil {
		return core.PRDetails{Found: true, Number: prNum, URL: prURL}, err
	}
	if prNum == "" {
		if _, num, ok := git.ParseGitHubPR(prURL); ok {
			prNum = "#" + num
		}
	}
	return core.PRDetails{
		Found:          true,
		Number:         prNum,
		URL:            prURL,
		Title:          pr.Title,
		State:          pr.State,
		ReviewDecision: pr.ReviewDecision,
		HeadRefName:    pr.HeadRefName,
		HeadRefOID:     pr.HeadRefOID,
		IsDraft:        pr.IsDraft,
		CI:             string(pr.CI),
		Checks:         pr.Checks,
		Comments:       pr.Comments,
		Partial:        pr.Partial,
	}, nil
}

func (d *desktopRemoteAdapter) PRFailedRun(ctx context.Context, threadID, runID string, rerun bool) (string, error) {
	var prURL string
	var found bool
	if err := d.app.runOnUISync(ctx, false, func() {
		th := d.app.threadByID(threadID)
		if th == nil || th.IsDemo {
			return
		}
		found = true
		if pr := d.app.currentPR(th); pr != nil {
			prURL = pr.URL
		}
	}); err != nil {
		return "", err
	}
	if !found {
		return "", core.ErrThreadNotFound
	}
	if prURL == "" {
		return "", errors.New("thread has no pull request")
	}
	return git.FailedRun(ctx, prURL, runID, rerun)
}

func (d *desktopRemoteAdapter) HostSettings(ctx context.Context) (core.HostSettings, error) {
	var out core.HostSettings
	if err := d.app.runOnUISync(ctx, false, func() {
		enabled := make([]string, 0, len(d.app.EnabledAgents))
		for prov, on := range d.app.EnabledAgents {
			if on {
				enabled = append(enabled, string(prov))
			}
		}
		slices.Sort(enabled)
		defaults := make(map[string]string, len(d.app.DefaultModels))
		for prov, m := range d.app.DefaultModels {
			defaults[string(prov)] = m
		}
		out = core.HostSettings{
			WorktreeRoot:   d.app.WorktreeRoot,
			RunSetupScript: d.app.RunSetupScript,
			EnabledAgents:  enabled,
			DefaultModels:  defaults,
		}
	}); err != nil {
		return core.HostSettings{}, err
	}
	return out, nil
}

func (d *desktopRemoteAdapter) UpdateHostSettings(ctx context.Context, in core.HostSettingsUpdate) (core.HostSettings, error) {
	if err := d.app.runOnUISync(ctx, true, func() {
		if in.WorktreeRoot != nil {
			d.app.WorktreeRoot = strings.TrimSpace(*in.WorktreeRoot)
		}
		if in.RunSetupScript != nil {
			d.app.RunSetupScript = *in.RunSetupScript
		}
		if in.EnabledAgents != nil {
			next := make(map[Provider]bool, len(in.EnabledAgents))
			for _, id := range in.EnabledAgents {
				next[Provider(core.NormalizeProvider(id))] = true
			}
			d.app.EnabledAgents = next
		}
		if in.DefaultModels != nil {
			if d.app.DefaultModels == nil {
				d.app.DefaultModels = make(map[Provider]string)
			}
			for id, m := range in.DefaultModels {
				d.app.DefaultModels[Provider(core.NormalizeProvider(id))] = strings.TrimSpace(m)
			}
		}
		d.app.markSettings()
		d.app.savePreferences()
	}); err != nil {
		return core.HostSettings{}, err
	}
	d.app.publishRemoteEvent("settings.updated", map[string]any{})
	return d.HostSettings(ctx)
}

func (d *desktopRemoteAdapter) HostAgents(ctx context.Context) ([]core.HostAgentStatus, error) {
	var snap core.Snapshot
	type updateInfo struct {
		cur, latest string
		available   bool
	}
	updates := map[Provider]updateInfo{}
	if err := d.app.runOnUISync(ctx, false, func() {
		snap = d.buildSnapshotLocked(false)
		for k, v := range d.app.AgentUpdates {
			if v == nil {
				continue
			}
			updates[k] = updateInfo{
				cur:       v.CurrentVersion,
				latest:    v.LatestVersion,
				available: v.Phase == AgentUpdateAvailable,
			}
		}
	}); err != nil {
		return nil, err
	}
	out := make([]core.HostAgentStatus, 0, len(snap.Agents))
	for _, info := range snap.Agents {
		prov := Provider(info.ID)
		st := core.HostAgentStatus{
			ID:           info.ID,
			Name:         info.Name,
			Label:        info.Label,
			Enabled:      info.Enabled,
			Installed:    info.Installed,
			DefaultModel: info.DefaultModel,
			Models:       info.Models,
			Permissions:  info.Permissions,
		}
		if up, ok := updates[prov]; ok {
			st.Version = up.cur
			st.LatestVersion = up.latest
			st.UpdateAvailable = up.available
		}
		out = append(out, st)
	}
	return out, nil
}

func (d *desktopRemoteAdapter) HostAgentAction(ctx context.Context, providerID, action string) (string, error) {
	prov := core.NormalizeProvider(providerID)
	updater := agent.NewCLIUpdater()
	var plan agent.UpdatePlan
	var err error
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "install":
		plan, err = agent.ResolveInstallPlan(prov, nil)
	case "update":
		cliMap := agent.DetectCLIs()
		cli := cliMap[prov]
		method := agent.DetectInstallMethod(cli.Path)
		plan, err = agent.ResolveUpdatePlan(prov, cli.Path, method, nil)
	default:
		return "", fmt.Errorf("unsupported agent action %q", action)
	}
	if err != nil {
		return "", err
	}
	var logBuf strings.Builder
	err = updater.RunUpdate(ctx, plan, func(line string) {
		logBuf.WriteString(line)
		logBuf.WriteByte('\n')
	})
	d.app.publishRemoteEvent("settings.updated", map[string]any{"provider": string(prov)})
	return logBuf.String(), err
}

func (d *desktopRemoteAdapter) HostQuota(ctx context.Context) ([]core.HostQuotaEntry, error) {
	cliMap := agent.DetectCLIs()
	out := make([]core.HostQuotaEntry, 0, 4)
	for _, m := range availableModels {
		prov := agent.Provider(m.Provider)
		if !agent.SupportsQuota(prov) {
			continue
		}
		cli := cliMap[prov]
		if !cli.Installed {
			continue
		}
		entry := core.HostQuotaEntry{
			Provider: string(prov),
			Label:    m.Label,
		}
		qCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		q, err := agent.ReadQuota(qCtx, cli)
		cancel()
		if err != nil {
			entry.Status = "unavailable"
			entry.Error = err.Error()
		} else {
			entry.Status = "ok"
			if len(q.Windows) > 0 {
				w := q.Windows[0]
				entry.UsedPercent = w.UsedPercent
				entry.Summary = fmt.Sprintf("%.0f%%", w.UsedPercent)
				if q.Plan != "" {
					entry.Summary = q.Plan + " · " + entry.Summary
				}
				if !w.ResetsAt.IsZero() {
					entry.ResetText = w.ResetsAt.Local().Format("15:04")
				}
			} else if len(q.Details) > 0 {
				entry.Summary = strings.Join(q.Details, " · ")
			}
		}
		out = append(out, entry)
	}
	return out, nil
}
