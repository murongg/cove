package git

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"cove/internal/process"
)

// MultiRepoWorktreeManifestFile is stored at the root of a composite multi-repo
// worktree (outside every child Git repository) so discovery, diff base lookup,
// and safe removal never rely on brittle path guesses.
const MultiRepoWorktreeManifestFile = ".cove-worktree.json"

// MultiRepoWorktreeManifest records the child Git worktrees belonging to one
// composite virtual worktree of a multi-repo parent workspace.
type MultiRepoWorktreeManifest struct {
	Version       int                        `json:"version"`
	WorkspaceRoot string                     `json:"workspace_root"`
	Branch        string                     `json:"branch"`
	SubRepos      []MultiRepoSubWorktreeSpec `json:"sub_repos"`
}

// MultiRepoSubWorktreeSpec describes one child repository worktree inside a
// composite multi-repo worktree.
type MultiRepoSubWorktreeSpec struct {
	RelPath    string `json:"rel_path"`
	RepoRoot   string `json:"repo_root"`
	BaseBranch string `json:"base_branch"`
	Branch     string `json:"branch"`
}

// ReadMultiRepoWorktreeManifest reads and validates .cove-worktree.json inside
// worktreePath.
func ReadMultiRepoWorktreeManifest(worktreePath string) (*MultiRepoWorktreeManifest, error) {
	wt := expandHome(worktreePath)
	raw, err := os.ReadFile(filepath.Join(wt, MultiRepoWorktreeManifestFile))
	if err != nil {
		return nil, err
	}
	var m MultiRepoWorktreeManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("parse %s: %w", MultiRepoWorktreeManifestFile, err)
	}
	if strings.TrimSpace(m.WorkspaceRoot) == "" || len(m.SubRepos) == 0 {
		return nil, fmt.Errorf("invalid %s: missing workspace_root or sub_repos", MultiRepoWorktreeManifestFile)
	}
	return &m, nil
}

// IsMultiRepoWorktree reports whether worktreePath has a valid composite
// multi-repo worktree manifest.
func IsMultiRepoWorktree(worktreePath string) bool {
	_, err := ReadMultiRepoWorktreeManifest(worktreePath)
	return err == nil
}

// CreateMultiRepoWorktree creates a composite virtual worktree at worktreePath
// for a multi-repo parent workspace:
//   - Each child Git repository receives its own isolated `git worktree add`
//     at the identical relative path, forked from its own current/base branch.
//   - Non-repository sibling files and directories in workspaceRoot are
//     symlinked into the composite worktree so workspace-level docs/configs
//     remain visible to agents.
//   - If any child worktree fails to create, every already-created child
//     worktree, its newly created branch, and the composite directory are
//     rolled back cleanly.
func CreateMultiRepoWorktree(ctx context.Context, workspaceRoot string, subRepoRels []string, worktreePath, branch string, runSetup bool) (string, string, []string, error) {
	root := expandHome(workspaceRoot)
	wt := expandHome(worktreePath)
	if !filepath.IsAbs(root) {
		return branch, wt, nil, fmt.Errorf("workspace root must be absolute: %q", workspaceRoot)
	}
	if !filepath.IsAbs(wt) {
		return branch, wt, nil, fmt.Errorf("worktree path must be absolute: %q", worktreePath)
	}
	if samePathOrFile(root, wt) {
		return branch, wt, nil, errors.New("worktree path cannot equal workspace root")
	}

	rels := normalizeSubRepoRels(root, subRepoRels)
	if len(rels) == 0 {
		return branch, wt, nil, errors.New("no child git repositories found in workspace")
	}

	subRoots := make([]string, len(rels))
	for i, rel := range rels {
		subRoots[i] = filepath.Join(root, filepath.FromSlash(rel))
	}

	if err := os.MkdirAll(filepath.Dir(wt), 0o755); err != nil {
		return branch, wt, nil, fmt.Errorf("create worktree parent: %w", err)
	}

	// Pick one shared branch name and directory path that does not collide in
	// any child repository or on disk.
	finalBranch, finalWt := resolveUniqueMultiBranchAndPath(ctx, subRoots, branch, wt)
	if err := os.MkdirAll(finalWt, 0o755); err != nil {
		return finalBranch, finalWt, nil, fmt.Errorf("create composite worktree dir: %w", err)
	}

	type subResult struct {
		spec    MultiRepoSubWorktreeSpec
		subWt   string
		created bool
		logs    []string
		err     error
	}
	results := make([]subResult, len(rels))

	var wg sync.WaitGroup
	for i, rel := range rels {
		subRoot := subRoots[i]
		subWt := filepath.Join(finalWt, filepath.FromSlash(rel))
		wg.Add(1)
		go func(idx int, relPath, repoRoot, targetWt string) {
			defer wg.Done()
			if err := os.MkdirAll(filepath.Dir(targetWt), 0o755); err != nil {
				results[idx] = subResult{err: fmt.Errorf("%s: mkdir parent: %w", relPath, err)}
				return
			}
			curBranch, detached := detectWorkingBranch(ctx, repoRoot)
			base := detectBaseBranch(ctx, repoRoot, curBranch, detached)
			if curBranch != "" && !detached {
				base = curBranch
			}
			startPoint := resolveStartPoint(ctx, repoRoot, base)
			var args []string
			if startPoint != "" {
				args = []string{"worktree", "add", "-b", finalBranch, targetWt, startPoint}
			} else {
				args = []string{"worktree", "add", "--orphan", "-b", finalBranch, targetWt}
			}
			subLogs := []string{fmt.Sprintf("[worktree:%s] git %s", relPath, strings.Join(args, " "))}
			if out, err := runGit(ctx, repoRoot, args...); err != nil {
				results[idx] = subResult{
					logs: subLogs,
					err:  fmt.Errorf("%s: git worktree add: %w (%s)", relPath, err, strings.TrimSpace(out)),
				}
				return
			}
			results[idx] = subResult{
				spec: MultiRepoSubWorktreeSpec{
					RelPath:    relPath,
					RepoRoot:   repoRoot,
					BaseBranch: base,
					Branch:     finalBranch,
				},
				subWt:   targetWt,
				created: true,
				logs:    subLogs,
			}
		}(i, rel, subRoot, subWt)
	}
	wg.Wait()

	var logs []string
	var firstErr error
	for _, r := range results {
		logs = append(logs, r.logs...)
		if r.err != nil && firstErr == nil {
			firstErr = r.err
		}
	}

	rollback := func() {
		// Clean up any child worktrees and branches created before the failure
		// so failed composite creation leaves zero orphaned state behind.
		for _, r := range results {
			if !r.created {
				continue
			}
			_, _ = runGit(context.Background(), r.spec.RepoRoot, "worktree", "remove", "--force", "--", r.subWt)
			_, _ = runGit(context.Background(), r.spec.RepoRoot, "worktree", "prune")
			_, _ = runGit(context.Background(), r.spec.RepoRoot, "branch", "-D", "--", r.spec.Branch)
		}
		_ = os.RemoveAll(finalWt)
	}

	if firstErr != nil {
		rollback()
		return finalBranch, finalWt, logs, firstErr
	}

	// Symlink non-repository sibling files/directories from workspaceRoot into
	// finalWt while keeping ancestor directories of nested sub-repos as real dirs.
	linkLogs, linkErr := symlinkWorkspaceSiblings(root, finalWt, rels)
	logs = append(logs, linkLogs...)
	if linkErr != nil {
		rollback()
		return finalBranch, finalWt, logs, linkErr
	}

	specs := make([]MultiRepoSubWorktreeSpec, 0, len(results))
	for _, r := range results {
		specs = append(specs, r.spec)
	}
	manifest := MultiRepoWorktreeManifest{
		Version:       1,
		WorkspaceRoot: root,
		Branch:        finalBranch,
		SubRepos:      specs,
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		rollback()
		return finalBranch, finalWt, logs, fmt.Errorf("marshal %s: %w", MultiRepoWorktreeManifestFile, err)
	}
	if err := os.WriteFile(filepath.Join(finalWt, MultiRepoWorktreeManifestFile), raw, 0o644); err != nil {
		rollback()
		return finalBranch, finalWt, logs, fmt.Errorf("write %s: %w", MultiRepoWorktreeManifestFile, err)
	}

	if runSetup {
		// Run per-sub-repo env linking & setup sequentially to avoid race
		// conditions between scripts touching shared local services.
		for _, r := range results {
			logs = append(logs, runWorktreeSetup(ctx, r.spec.RepoRoot, r.subWt)...)
		}
		logs = append(logs, runWorkspaceSetupScript(ctx, finalWt)...)
	}

	return finalBranch, finalWt, logs, nil
}

// ListMultiRepoWorktrees discovers existing composite virtual worktrees
// belonging to workspaceRoot by inspecting `git worktree list` on its child
// repositories and matching parent directories containing a valid manifest.
func ListMultiRepoWorktrees(ctx context.Context, workspaceRoot string, subRepoRels []string) ([]WorktreeInfo, error) {
	root := expandHome(workspaceRoot)
	rels := normalizeSubRepoRels(root, subRepoRels)
	if len(rels) == 0 {
		return nil, nil
	}

	seen := map[string]bool{}
	var res []WorktreeInfo
	for _, rel := range rels {
		subRoot := filepath.Join(root, filepath.FromSlash(rel))
		wts, err := ListWorktrees(ctx, subRoot)
		if err != nil {
			continue
		}
		for _, wt := range wts {
			candidate, ok := stripTrailingRelPath(wt.Path, rel)
			if !ok {
				continue
			}
			canon := canonicalPath(candidate)
			if seen[canon] {
				continue
			}
			manifest, err := ReadMultiRepoWorktreeManifest(candidate)
			if err != nil || !samePathOrFile(manifest.WorkspaceRoot, root) {
				continue
			}
			seen[canon] = true
			branch := strings.TrimSpace(manifest.Branch)
			if branch == "" {
				branch = wt.Branch
			}
			res = append(res, WorktreeInfo{Path: candidate, Branch: branch})
		}
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Path < res[j].Path })
	return res, nil
}

// InspectMultiRepoWorktreeRemoval validates that worktreePath is a composite
// worktree owned by workspaceRoot and aggregates removal checks across all
// child Git worktrees plus any unexpected non-symlink entries in the root.
func InspectMultiRepoWorktreeRemoval(ctx context.Context, workspaceRoot string, subRepoRels []string, worktreePath string) (WorktreeRemoval, error) {
	root, path := expandHome(workspaceRoot), expandHome(worktreePath)
	if !filepath.IsAbs(root) || !filepath.IsAbs(path) {
		return WorktreeRemoval{}, errors.New("worktree and workspace paths must be absolute")
	}
	rootInfo, err := os.Stat(root)
	if err != nil {
		return WorktreeRemoval{}, err
	}
	pathInfo, err := os.Stat(path)
	if err != nil {
		return WorktreeRemoval{}, err
	}
	if os.SameFile(rootInfo, pathInfo) {
		return WorktreeRemoval{}, errors.New("cannot remove the workspace root directory")
	}
	manifest, err := ReadMultiRepoWorktreeManifest(path)
	if err != nil {
		return WorktreeRemoval{}, errors.New("directory is not a registered composite worktree of this workspace")
	}
	if !samePathOrFile(manifest.WorkspaceRoot, root) {
		return WorktreeRemoval{}, errors.New("directory does not belong to this workspace")
	}

	state := WorktreeRemoval{
		Branch: manifest.Branch,
		path:   path,
	}
	var (
		unmergedSum  int
		anyUnmerged  bool
		anyUnknown   bool
		manifestRels = make([]string, 0, len(manifest.SubRepos))
	)
	for _, sub := range manifest.SubRepos {
		manifestRels = append(manifestRels, sub.RelPath)
		subWT := filepath.Join(path, filepath.FromSlash(sub.RelPath))
		if _, statErr := os.Stat(subWT); os.IsNotExist(statErr) {
			continue
		}
		subState, err := InspectWorktreeRemoval(ctx, sub.RepoRoot, subWT, sub.BaseBranch)
		if err != nil {
			return WorktreeRemoval{}, fmt.Errorf("%s: %w", sub.RelPath, err)
		}
		state.Uncommitted += subState.Uncommitted
		state.Ignored += subState.Ignored
		if subState.Unmerged > 0 {
			unmergedSum += subState.Unmerged
			anyUnmerged = true
		} else if subState.Unmerged < 0 {
			anyUnknown = true
		}
		if subState.PreserveBranch {
			state.PreserveBranch = true
		}
		if subState.DetachedAtRisk {
			state.DetachedAtRisk = true
		}
	}
	switch {
	case anyUnmerged:
		state.Unmerged = unmergedSum
	case anyUnknown:
		state.Unmerged = -1
	default:
		state.Unmerged = 0
	}

	// Count unexpected non-symlink files/dirs placed directly inside the virtual
	// root (outside sub-repos and Cove's own symlinks/manifest) so deletion warns
	// before removing them.
	state.Ignored += countUnexpectedVirtualRootEntries(root, path, manifestRels)
	return state, nil
}

// RemoveMultiRepoWorktree removes a clean composite multi-repo worktree without
// force. Child branches with zero unmerged commits are automatically deleted,
// while child branches with commits are preserved.
func RemoveMultiRepoWorktree(ctx context.Context, workspaceRoot string, subRepoRels []string, worktreePath string) (WorktreeRemoval, error) {
	return removeMultiRepoWorktree(ctx, workspaceRoot, subRepoRels, worktreePath, false)
}

// RemoveMultiRepoWorktreeIncludingIgnored removes a clean composite worktree
// including ignored files and any extra files directly inside the virtual root.
func RemoveMultiRepoWorktreeIncludingIgnored(ctx context.Context, workspaceRoot string, subRepoRels []string, worktreePath string) (WorktreeRemoval, error) {
	return removeMultiRepoWorktree(ctx, workspaceRoot, subRepoRels, worktreePath, true)
}

func removeMultiRepoWorktree(ctx context.Context, workspaceRoot string, subRepoRels []string, worktreePath string, discardIgnored bool) (WorktreeRemoval, error) {
	state, err := InspectMultiRepoWorktreeRemoval(ctx, workspaceRoot, subRepoRels, worktreePath)
	if err != nil {
		return state, err
	}
	if state.Uncommitted > 0 {
		return state, ErrWorktreeDirty
	}
	if state.DetachedAtRisk {
		return state, ErrDetachedWorktree
	}
	if state.Ignored > 0 && !discardIgnored {
		return state, &WorktreeIgnoredError{Count: state.Ignored}
	}

	path := expandHome(worktreePath)
	manifest, err := ReadMultiRepoWorktreeManifest(path)
	if err != nil {
		return state, err
	}

	anyPreserved := false
	for _, sub := range manifest.SubRepos {
		subWT := filepath.Join(path, filepath.FromSlash(sub.RelPath))
		if _, statErr := os.Stat(subWT); os.IsNotExist(statErr) {
			_, _ = runGit(ctx, sub.RepoRoot, "worktree", "prune")
			continue
		}
		subRes, err := removeWorktree(ctx, sub.RepoRoot, subWT, sub.BaseBranch, discardIgnored)
		if err != nil {
			return state, fmt.Errorf("%s: %w", sub.RelPath, err)
		}
		if subRes.PreserveBranch {
			anyPreserved = true
		}
	}
	state.PreserveBranch = anyPreserved

	// Every child git worktree has been unregistered via `git worktree remove`.
	// Now remove symlinks, the manifest, and the empty virtual wrapper directory.
	if err := os.RemoveAll(path); err != nil {
		return state, fmt.Errorf("remove composite worktree dir: %w", err)
	}
	return state, nil
}

func normalizeSubRepoRels(workspaceRoot string, subRepoRels []string) []string {
	raw := subRepoRels
	if len(raw) == 0 {
		raw = DiscoverSubRepoRelPaths(workspaceRoot)
	}
	var out []string
	seen := map[string]bool{}
	for _, r := range raw {
		clean := strings.Trim(filepath.ToSlash(strings.TrimSpace(r)), "/")
		if clean == "" || clean == "." {
			continue
		}
		parts := strings.Split(clean, "/")
		if slices.Contains(parts, "..") || slices.Contains(parts, "") {
			continue
		}
		if seen[clean] {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
	}
	sort.Strings(out)
	return out
}

func resolveUniqueMultiBranchAndPath(ctx context.Context, subRoots []string, branch, wt string) (string, string) {
	inUse := func(candBranch, candWt string) bool {
		if _, err := os.Lstat(candWt); err == nil {
			return true
		}
		for _, root := range subRoots {
			if branchExists(ctx, root, candBranch) {
				return true
			}
		}
		return false
	}
	if !inUse(branch, wt) {
		return branch, wt
	}
	for i := 2; i <= 99; i++ {
		suf := fmt.Sprintf("-%d", i)
		if !inUse(branch+suf, wt+suf) {
			return branch + suf, wt + suf
		}
	}
	suf := fmt.Sprintf("-%d", time.Now().Unix()%100000)
	return branch + suf, wt + suf
}

func subRepoAndAncestorSets(subRepoRels []string) (subSet map[string]bool, ancestorSet map[string]bool) {
	subSet = make(map[string]bool, len(subRepoRels))
	ancestorSet = make(map[string]bool)
	for _, rel := range subRepoRels {
		subSet[rel] = true
		parts := strings.Split(rel, "/")
		for i := 1; i < len(parts); i++ {
			ancestorSet[strings.Join(parts[:i], "/")] = true
		}
	}
	return subSet, ancestorSet
}

func symlinkWorkspaceSiblings(workspaceRoot, compositeWt string, subRepoRels []string) ([]string, error) {
	subSet, ancestorSet := subRepoAndAncestorSets(subRepoRels)
	var logs []string

	var walk func(relDir string) error
	walk = func(relDir string) error {
		srcDir := workspaceRoot
		dstDir := compositeWt
		if relDir != "" {
			srcDir = filepath.Join(workspaceRoot, filepath.FromSlash(relDir))
			dstDir = filepath.Join(compositeWt, filepath.FromSlash(relDir))
		}
		entries, err := os.ReadDir(srcDir)
		if err != nil {
			return err
		}
		for _, ent := range entries {
			name := ent.Name()
			if relDir == "" && (name == ".worktrees" || name == ".git" || name == MultiRepoWorktreeManifestFile) {
				continue
			}
			rel := name
			if relDir != "" {
				rel = relDir + "/" + name
			}
			if subSet[rel] {
				continue
			}
			if ancestorSet[rel] {
				if err := os.MkdirAll(filepath.Join(compositeWt, filepath.FromSlash(rel)), 0o755); err != nil {
					return err
				}
				if err := walk(rel); err != nil {
					return err
				}
				continue
			}
			src := filepath.Join(srcDir, name)
			dst := filepath.Join(dstDir, name)
			if _, err := os.Lstat(dst); err == nil {
				continue
			}
			if err := os.Symlink(src, dst); err == nil {
				logs = append(logs, fmt.Sprintf("[setup] linked %s -> %s", rel, src))
			}
		}
		return nil
	}
	if err := walk(""); err != nil {
		return logs, err
	}
	return logs, nil
}

func countUnexpectedVirtualRootEntries(workspaceRoot, compositeWt string, subRepoRels []string) int {
	subSet, ancestorSet := subRepoAndAncestorSets(subRepoRels)
	count := 0

	var walk func(relDir string)
	walk = func(relDir string) {
		dir := compositeWt
		if relDir != "" {
			dir = filepath.Join(compositeWt, filepath.FromSlash(relDir))
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, ent := range entries {
			name := ent.Name()
			if relDir == "" && name == MultiRepoWorktreeManifestFile {
				continue
			}
			rel := name
			if relDir != "" {
				rel = relDir + "/" + name
			}
			if subSet[rel] {
				continue
			}
			if ancestorSet[rel] {
				walk(rel)
				continue
			}
			full := filepath.Join(dir, name)
			if isWorkspaceSiblingLink(workspaceRoot, rel, full) {
				continue
			}
			count++
		}
	}
	walk("")
	return count
}

func isWorkspaceSiblingLink(workspaceRoot, rel, linkPath string) bool {
	target, err := os.Readlink(linkPath)
	if err != nil {
		return false
	}
	expected := filepath.Join(workspaceRoot, filepath.FromSlash(rel))
	return samePathOrFile(target, expected)
}

func stripTrailingRelPath(fullPath, slashRel string) (string, bool) {
	parts := strings.Split(strings.Trim(slashRel, "/"), "/")
	cur := filepath.Clean(fullPath)
	for i := len(parts) - 1; i >= 0; i-- {
		if filepath.Base(cur) != parts[i] {
			return "", false
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", false
		}
		cur = parent
	}
	return cur, true
}

func canonicalPath(p string) string {
	cleaned := filepath.Clean(expandHome(p))
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return filepath.Clean(resolved)
	}
	return cleaned
}

func samePathOrFile(a, b string) bool {
	ca, cb := canonicalPath(a), canonicalPath(b)
	if ca == cb {
		return true
	}
	ia, errA := os.Stat(ca)
	ib, errB := os.Stat(cb)
	if errA == nil && errB == nil {
		return os.SameFile(ia, ib)
	}
	return false
}

func runWorktreeSetup(ctx context.Context, repoRoot, worktreePath string) []string {
	var logs []string
	for _, envName := range []string{".env", ".env.local"} {
		src := filepath.Join(repoRoot, envName)
		dst := filepath.Join(worktreePath, envName)
		if st, err := os.Stat(src); err == nil && !st.IsDir() {
			if _, err := os.Lstat(dst); os.IsNotExist(err) {
				if err := os.Symlink(src, dst); err == nil {
					logs = append(logs, fmt.Sprintf("[setup] linked %s -> %s", envName, dst))
				}
			}
		}
	}
	logs = append(logs, runWorkspaceSetupScript(ctx, worktreePath)...)
	return logs
}

func runWorkspaceSetupScript(ctx context.Context, dir string) []string {
	var logs []string
	for _, scriptRel := range []string{".cove/setup.sh", ".orca/setup.sh", "setup.sh"} {
		script := filepath.Join(dir, scriptRel)
		if st, err := os.Stat(script); err == nil && !st.IsDir() {
			setupCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			cmd, err := process.ShellScript(setupCtx, script)
			var out []byte
			if err == nil {
				cmd.Dir = dir
				out, err = cmd.CombinedOutput()
			}
			cancel()
			if err != nil {
				logs = append(logs, fmt.Sprintf("[setup] %s failed: %v", scriptRel, err))
			} else {
				logs = append(logs, fmt.Sprintf("[setup] ran %s", scriptRel))
				if trimmed := strings.TrimSpace(string(out)); trimmed != "" {
					logs = append(logs, trimmed)
				}
			}
			break
		}
	}
	return logs
}
