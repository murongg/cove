package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"cove/internal/agent"
	"cove/internal/config"
	"cove/internal/git"
)

const (
	maxRemoteFileReadBytes  = 512 * 1024
	maxRemoteFileWriteBytes = 2 * 1024 * 1024
)

// UpdateQueue promotes, steers (cancels current run and starts queued prompt), or
// removes a queued follow-up message on a headless engine thread.
func (e *Engine) UpdateQueue(ctx context.Context, threadID, messageID, action string) (bool, error) {
	e.mu.Lock()
	th := e.findThreadLocked(threadID)
	if th == nil {
		e.mu.Unlock()
		return false, ErrThreadNotFound
	}
	idx := -1
	for i, q := range th.queue {
		if q.message.ID == messageID {
			idx = i
			break
		}
	}
	if idx < 0 {
		e.mu.Unlock()
		return false, nil
	}
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "promote":
		if idx > 0 {
			item := th.queue[idx]
			th.queue = append([]queuedMessage{item}, append(th.queue[:idx], th.queue[idx+1:]...)...)
		}
		e.persistLocked()
		e.mu.Unlock()
		e.bus.Publish("thread.updated", map[string]string{"thread_id": threadID})
		return true, nil
	case "remove":
		th.queue = append(th.queue[:idx], th.queue[idx+1:]...)
		e.persistLocked()
		e.mu.Unlock()
		e.bus.Publish("thread.updated", map[string]string{"thread_id": threadID})
		return true, nil
	case "send":
		if idx > 0 {
			item := th.queue[idx]
			th.queue = append([]queuedMessage{item}, append(th.queue[:idx], th.queue[idx+1:]...)...)
		}
		active := e.activeRuns[threadID]
		e.persistLocked()
		e.mu.Unlock()
		if active != nil {
			// Cancel active turn so finishTurn immediately dispatches the promoted head.
			_ = e.CancelThread(threadID)
		} else {
			// Idle thread: pop and start now.
			e.mu.Lock()
			th = e.findThreadLocked(threadID)
			if th != nil && len(th.queue) > 0 && e.activeRuns[threadID] == nil {
				next := th.queue[0]
				th.queue = th.queue[1:]
				_ = e.startTurnLocked(ctx, th, next.message, next.input, next.attachments)
			}
			e.mu.Unlock()
		}
		e.bus.Publish("thread.updated", map[string]string{"thread_id": threadID})
		return true, nil
	default:
		e.mu.Unlock()
		return false, fmt.Errorf("unsupported queue action %q", action)
	}
}

// RemoveRepo unregisters a repository from the workspace without deleting files on disk.
func (e *Engine) RemoveRepo(_ context.Context, repoID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	idx := -1
	for i, r := range e.repos {
		if r.ID == repoID || r.Name == repoID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return ErrRepoNotFound
	}
	e.repos = append(e.repos[:idx], e.repos[idx+1:]...)
	e.persistLocked()
	e.bus.Publish("repo.removed", map[string]string{"repo_id": repoID})
	return nil
}

// ListWorktrees lists existing linked Git worktrees for a registered repository.
func (e *Engine) ListWorktrees(ctx context.Context, repoID string) ([]WorktreeEntry, error) {
	e.mu.RLock()
	var repo *Repo
	for i := range e.repos {
		if e.repos[i].ID == repoID || e.repos[i].Name == repoID {
			r := e.repos[i]
			repo = &r
			break
		}
	}
	e.mu.RUnlock()
	if repo == nil {
		return nil, ErrRepoNotFound
	}
	if !repo.SupportsWorktrees() {
		return nil, nil
	}
	var (
		wts []git.WorktreeInfo
		err error
	)
	if repo.IsMultiRepo() {
		wts, err = git.ListMultiRepoWorktrees(ctx, repo.Path, repo.SubRepos)
	} else {
		wts, err = git.ListWorktrees(ctx, repo.Path)
	}
	if err != nil {
		return nil, err
	}
	out := make([]WorktreeEntry, 0, len(wts))
	for _, wt := range wts {
		out = append(out, WorktreeEntry{Path: wt.Path, Branch: wt.Branch})
	}
	return out, nil
}

// InspectWorktreeRemoval inspects uncommitted/ignored/unmerged state before deleting a thread worktree.
func (e *Engine) InspectWorktreeRemoval(ctx context.Context, threadID string) (WorktreeRemovalInfo, error) {
	e.mu.RLock()
	th := e.findThreadLocked(threadID)
	if th == nil {
		e.mu.RUnlock()
		return WorktreeRemovalInfo{}, ErrThreadNotFound
	}
	wtPath, branch, base := th.WorktreePath, th.Branch, th.BaseBranch
	repoRoot := ""
	isMulti := false
	var subRepos []string
	for _, r := range e.repos {
		if r.ID == th.RepoID || r.Name == th.RepoName {
			repoRoot = r.Path
			isMulti = r.IsMultiRepo()
			subRepos = slices.Clone(r.SubRepos)
			break
		}
	}
	busySiblings := 0
	for _, other := range e.threads {
		if other.ID != th.ID && other.WorktreePath == wtPath && (other.Status == "running" || other.Status == "waiting") {
			busySiblings++
		}
	}
	e.mu.RUnlock()

	info := WorktreeRemovalInfo{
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
	info.Branch = firstNonEmptyStr(rem.Branch, branch)
	info.Dirty = rem.Uncommitted > 0 || rem.Ignored > 0
	info.DirtyCount = rem.Uncommitted + rem.Ignored
	info.Detached = rem.DetachedAtRisk
	info.Unmerged = rem.Unmerged > 0
	info.BranchKept = rem.PreserveBranch
	return info, nil
}

func (e *Engine) threadWorkspaceRoot(threadID string) (string, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	th := e.findThreadLocked(threadID)
	if th == nil {
		return "", ErrThreadNotFound
	}
	if th.WorktreePath != "" {
		return expandHomeDir(th.WorktreePath), nil
	}
	for _, r := range e.repos {
		if r.ID == th.RepoID && r.Path != "" {
			return expandHomeDir(r.Path), nil
		}
	}
	return "", errors.New("thread has no workspace directory")
}

// ListThreadFiles lists entries inside relDir under the thread's workspace root.
func (e *Engine) ListThreadFiles(_ context.Context, threadID, relDir string) ([]FileEntry, error) {
	rootPath, err := e.threadWorkspaceRoot(threadID)
	if err != nil {
		return nil, err
	}
	return ListWorkspaceFiles(rootPath, relDir)
}

// ReadThreadFile reads a file safely confined to the thread's workspace root.
func (e *Engine) ReadThreadFile(_ context.Context, threadID, relPath string) (FileContent, error) {
	rootPath, err := e.threadWorkspaceRoot(threadID)
	if err != nil {
		return FileContent{}, err
	}
	return ReadWorkspaceFile(rootPath, relPath)
}

// WriteThreadFile writes a text file safely confined to the thread's workspace root.
func (e *Engine) WriteThreadFile(_ context.Context, threadID, relPath, content string) error {
	rootPath, err := e.threadWorkspaceRoot(threadID)
	if err != nil {
		return err
	}
	if err := WriteWorkspaceFile(rootPath, relPath, content); err != nil {
		return err
	}
	e.bus.Publish("diff.updated", map[string]string{"thread_id": threadID})
	return nil
}

// ListWorkspaceFiles lists files/directories under relDir within rootPath using os.OpenRoot confinement.
func ListWorkspaceFiles(rootPath, relDir string) ([]FileEntry, error) {
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	cleanRel := cleanRelativePath(relDir)
	target := "."
	if cleanRel != "" {
		target = cleanRel
	}
	f, err := root.Open(target)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	dirEntries, err := f.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	out := make([]FileEntry, 0, len(dirEntries))
	for _, ent := range dirEntries {
		name := ent.Name()
		if name == ".git" {
			continue
		}
		var sz int64
		if info, e := ent.Info(); e == nil && !ent.IsDir() {
			sz = info.Size()
		}
		rel := name
		if cleanRel != "" {
			rel = cleanRel + "/" + name
		}
		out = append(out, FileEntry{
			Name:  name,
			Path:  rel,
			IsDir: ent.IsDir(),
			Size:  sz,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

// ReadWorkspaceFile reads relPath inside rootPath using os.OpenRoot so symlinks cannot escape.
func ReadWorkspaceFile(rootPath, relPath string) (FileContent, error) {
	clean := cleanRelativePath(relPath)
	if clean == "" {
		return FileContent{}, errors.New("file path is required")
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return FileContent{}, err
	}
	defer root.Close()
	f, err := root.Open(clean)
	if err != nil {
		return FileContent{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return FileContent{}, err
	}
	if info.IsDir() {
		return FileContent{}, errors.New("path is a directory")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxRemoteFileReadBytes+1))
	if err != nil {
		return FileContent{}, err
	}
	truncated := false
	if len(data) > maxRemoteFileReadBytes {
		data = data[:maxRemoteFileReadBytes]
		truncated = true
	}
	isBin := bytes.IndexByte(data, 0) >= 0
	fc := FileContent{
		Path:      clean,
		Size:      info.Size(),
		Binary:    isBin,
		Truncated: truncated,
		ReadOnly:  isBin || truncated,
	}
	if !isBin {
		fc.Content = string(data)
	}
	return fc, nil
}

// WriteWorkspaceFile writes relPath inside rootPath using os.OpenRoot confinement.
func WriteWorkspaceFile(rootPath, relPath, content string) error {
	clean := cleanRelativePath(relPath)
	if clean == "" {
		return errors.New("file path is required")
	}
	if len(content) > maxRemoteFileWriteBytes {
		return errors.New("file content exceeds size limit")
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return err
	}
	defer root.Close()
	if dir := filepath.Dir(filepath.FromSlash(clean)); dir != "." && dir != "" {
		if err := mkdirAllRoot(root, filepath.ToSlash(dir)); err != nil {
			return err
		}
	}
	f, err := root.OpenFile(clean, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, werr := f.WriteString(content)
	cerr := f.Close()
	if werr != nil {
		return werr
	}
	return cerr
}

func mkdirAllRoot(root *os.Root, slashDir string) error {
	parts := strings.Split(slashDir, "/")
	cur := ""
	for _, p := range parts {
		if p == "" || p == "." {
			continue
		}
		if cur == "" {
			cur = p
		} else {
			cur = cur + "/" + p
		}
		if err := root.Mkdir(cur, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	return nil
}

func cleanRelativePath(raw string) string {
	if strings.ContainsRune(raw, 0) {
		return ""
	}
	s := strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	s = strings.TrimPrefix(s, "/")
	if s == "" || s == "." {
		return ""
	}
	cleaned := filepath.ToSlash(filepath.Clean(s))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return ""
	}
	// Block reading or modifying Git internal metadata/hooks to prevent RCE via
	// .git/config or .git/hooks injection when host runs git commands.
	for _, seg := range strings.Split(cleaned, "/") {
		if seg == ".git" {
			return ""
		}
	}
	return cleaned
}

// UpsertReviewNote creates or updates an inline diff review note on threadID.
func (e *Engine) UpsertReviewNote(_ context.Context, threadID string, note config.SavedReviewNote) ([]config.SavedReviewNote, error) {
	e.mu.Lock()
	th := e.findThreadLocked(threadID)
	if th == nil {
		e.mu.Unlock()
		return nil, ErrThreadNotFound
	}
	if strings.TrimSpace(note.ID) == "" {
		note.ID = "rn-" + randomHex(4)
	}
	replaced := false
	for i := range th.reviewNotes {
		if th.reviewNotes[i].ID == note.ID {
			th.reviewNotes[i] = note
			replaced = true
			break
		}
	}
	if !replaced {
		th.reviewNotes = append(th.reviewNotes, note)
	}
	out := slices.Clone(th.reviewNotes)
	e.persistLocked()
	e.mu.Unlock()
	e.bus.Publish("thread.updated", map[string]string{"thread_id": threadID})
	return out, nil
}

// DeleteReviewNote removes an inline diff review note from threadID.
func (e *Engine) DeleteReviewNote(_ context.Context, threadID, noteID string) ([]config.SavedReviewNote, error) {
	e.mu.Lock()
	th := e.findThreadLocked(threadID)
	if th == nil {
		e.mu.Unlock()
		return nil, ErrThreadNotFound
	}
	th.reviewNotes = slices.DeleteFunc(th.reviewNotes, func(n config.SavedReviewNote) bool {
		return n.ID == noteID
	})
	out := slices.Clone(th.reviewNotes)
	e.persistLocked()
	e.mu.Unlock()
	e.bus.Publish("thread.updated", map[string]string{"thread_id": threadID})
	return out, nil
}

// ThreadPR fetches Pull Request details, CI checks, and review comments for threadID via gh.
func (e *Engine) ThreadPR(ctx context.Context, threadID string, _ bool) (PRDetails, error) {
	e.mu.RLock()
	th := e.findThreadLocked(threadID)
	if th == nil {
		e.mu.RUnlock()
		return PRDetails{}, ErrThreadNotFound
	}
	prURL, prNum, wtPath, branch := th.PRURL, th.PRNumber, th.WorktreePath, th.Branch
	repoSlug := ""
	for _, r := range e.repos {
		if r.ID == th.RepoID && r.saved != nil && r.saved.RemoteSlug != "" {
			repoSlug = r.saved.RemoteSlug
			break
		}
	}
	e.mu.RUnlock()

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
			if found, err := git.FindBranchPR(ctx, repoSlug, branch); err == nil && found != "" {
				prURL = found
				if _, num, ok := git.ParseGitHubPR(prURL); ok {
					prNum = "#" + num
				}
				e.mu.Lock()
				if cur := e.findThreadLocked(threadID); cur != nil {
					cur.PRURL = prURL
					cur.PRNumber = prNum
					e.persistLocked()
				}
				e.mu.Unlock()
				e.bus.Publish("pr.updated", map[string]string{"thread_id": threadID, "pr_url": prURL})
			}
		}
	}
	if prURL == "" {
		return PRDetails{Found: false}, nil
	}
	pr, err := git.ReadPullRequest(ctx, prURL)
	if err != nil {
		return PRDetails{Found: true, Number: prNum, URL: prURL}, err
	}
	if prNum == "" {
		if _, num, ok := git.ParseGitHubPR(prURL); ok {
			prNum = "#" + num
		}
	}
	return PRDetails{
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

// PRFailedRun reads failed CI workflow logs or requests a rerun via gh.
func (e *Engine) PRFailedRun(ctx context.Context, threadID, runID string, rerun bool) (string, error) {
	e.mu.RLock()
	th := e.findThreadLocked(threadID)
	if th == nil {
		e.mu.RUnlock()
		return "", ErrThreadNotFound
	}
	prURL := th.PRURL
	e.mu.RUnlock()
	if prURL == "" {
		return "", errors.New("thread has no pull request")
	}
	return git.FailedRun(ctx, prURL, runID, rerun)
}

// HostSettings returns host-level workspace and agent preferences.
func (e *Engine) HostSettings(_ context.Context) (HostSettings, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	defaults := make(map[string]string, len(e.prefs.DefaultModels))
	for k, v := range e.prefs.DefaultModels {
		defaults[k] = v
	}
	return HostSettings{
		WorktreeRoot:   e.prefs.WorktreeRoot,
		RunSetupScript: e.prefs.RunSetupScript,
		EnabledAgents:  slices.Clone(e.prefs.EnabledAgents),
		DefaultModels:  defaults,
	}, nil
}

// UpdateHostSettings applies partial updates to host workspace/agent settings.
func (e *Engine) UpdateHostSettings(_ context.Context, in HostSettingsUpdate) (HostSettings, error) {
	e.mu.Lock()
	if in.WorktreeRoot != nil {
		e.prefs.WorktreeRoot = strings.TrimSpace(*in.WorktreeRoot)
	}
	if in.RunSetupScript != nil {
		e.prefs.RunSetupScript = *in.RunSetupScript
	}
	if in.EnabledAgents != nil {
		e.prefs.EnabledAgents = slices.Clone(in.EnabledAgents)
	}
	if in.DefaultModels != nil {
		if e.prefs.DefaultModels == nil {
			e.prefs.DefaultModels = make(map[string]string)
		}
		for k, v := range in.DefaultModels {
			e.prefs.DefaultModels[k] = strings.TrimSpace(v)
		}
	}
	e.persistLocked()
	defaults := make(map[string]string, len(e.prefs.DefaultModels))
	for k, v := range e.prefs.DefaultModels {
		defaults[k] = v
	}
	out := HostSettings{
		WorktreeRoot:   e.prefs.WorktreeRoot,
		RunSetupScript: e.prefs.RunSetupScript,
		EnabledAgents:  slices.Clone(e.prefs.EnabledAgents),
		DefaultModels:  defaults,
	}
	e.mu.Unlock()
	e.bus.Publish("settings.updated", map[string]any{"host": e.host.Name})
	return out, nil
}

// HostAgents returns detailed agent CLI installation and configuration status on the host.
func (e *Engine) HostAgents(ctx context.Context) ([]HostAgentStatus, error) {
	cliMap := agent.DetectCLIs()
	discoveredModels := e.discoverProviderModels(e.repoDirsSnapshot())
	e.mu.RLock()
	catalog := e.agentCatalogLocked(cliMap, discoveredModels)
	e.mu.RUnlock()

	updater := agent.NewCLIUpdater()
	out := make([]HostAgentStatus, 0, len(catalog))
	for _, info := range catalog {
		prov := NormalizeProvider(info.ID)
		st := HostAgentStatus{
			ID:           info.ID,
			Name:         info.Name,
			Label:        info.Label,
			Enabled:      info.Enabled,
			Installed:    info.Installed,
			DefaultModel: info.DefaultModel,
			Models:       info.Models,
			Permissions:  info.Permissions,
		}
		if cli, ok := cliMap[prov]; ok && cli.Installed {
			probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			if ver, err := updater.ProbeInstalledVersion(probeCtx, prov, cli.Path); err == nil {
				st.Version = ver
			}
			cancel()
		}
		out = append(out, st)
	}
	return out, nil
}

// HostAgentAction installs or updates a CLI agent on the host and returns its log output.
func (e *Engine) HostAgentAction(ctx context.Context, providerID, action string) (string, error) {
	prov := NormalizeProvider(providerID)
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
	e.bus.Publish("settings.updated", map[string]any{"provider": string(prov)})
	return logBuf.String(), err
}

const hostQuotaProbeTimeout = 32 * time.Second

// HostQuotaTarget identifies one installed quota-capable agent to probe on the host.
type HostQuotaTarget struct {
	Provider string
	Label    string
	CLI      agent.CLIStatus
}

// CollectHostQuotas probes each target concurrently while preserving input order.
// CLI-based quota probes (such as Grok, Antigravity, and Hermes) can take >8s, so
// each probe gets the same 32s budget as desktop quota polling instead of running
// sequentially under a short timeout.
func CollectHostQuotas(ctx context.Context, targets []HostQuotaTarget, read func(context.Context, agent.CLIStatus) (agent.Quota, error)) []HostQuotaEntry {
	if read == nil {
		read = agent.ReadQuota
	}
	out := make([]HostQuotaEntry, len(targets))
	var wg sync.WaitGroup
	for i, target := range targets {
		wg.Add(1)
		go func(idx int, t HostQuotaTarget) {
			defer wg.Done()
			entry := HostQuotaEntry{
				Provider: t.Provider,
				Label:    t.Label,
			}
			qCtx, cancel := context.WithTimeout(ctx, hostQuotaProbeTimeout)
			q, err := read(qCtx, t.CLI)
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
			out[idx] = entry
		}(i, target)
	}
	wg.Wait()
	return out
}

// HostQuota queries account usage/quota for installed quota-capable agents on the host.
func (e *Engine) HostQuota(ctx context.Context) ([]HostQuotaEntry, error) {
	cliMap := agent.DetectCLIs()
	e.mu.RLock()
	catalog := e.agentCatalogLocked(cliMap, nil)
	e.mu.RUnlock()
	targets := make([]HostQuotaTarget, 0, 4)
	for _, info := range catalog {
		prov := NormalizeProvider(info.ID)
		if !agent.SupportsQuota(prov) {
			continue
		}
		cli := cliMap[prov]
		if !cli.Installed {
			continue
		}
		cli.Provider = prov
		targets = append(targets, HostQuotaTarget{
			Provider: info.ID,
			Label:    info.Label,
			CLI:      cli,
		})
	}
	return CollectHostQuotas(ctx, targets, agent.ReadQuota), nil
}
