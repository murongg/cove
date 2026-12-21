package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ErrJJWorkspace indicates that commits must use the workspace-wide jj flow.
var ErrJJWorkspace = errors.New("Jujutsu workspace")

// CommitFile keeps both sides of a rename together in the selection.
type CommitFile struct {
	Path, From, Status string
}

// CommitFiles returns exact repository-relative names without diff previews.
func CommitFiles(ctx context.Context, worktreePath string) ([]CommitFile, error) {
	wt := expandHome(worktreePath)
	if hasJJMetadata(wt) {
		return nil, ErrJJWorkspace
	}
	out, err := runGit(ctx, wt, "--no-optional-locks", "status", "--porcelain=v1", "-z", "-uall", "--renames")
	if err != nil {
		return nil, err
	}
	var files []CommitFile
	for out != "" {
		entry, rest, ok := strings.Cut(out, "\x00")
		if !ok || len(entry) < 4 {
			return nil, errors.New("invalid git status entry")
		}
		out = rest
		file := CommitFile{Path: entry[3:], Status: entry[:2]}
		if strings.ContainsAny(file.Status, "RC") {
			// With -z the destination comes first. Copies leave the source alone.
			source, rest, ok := strings.Cut(out, "\x00")
			if !ok || source == "" {
				return nil, errors.New("invalid git rename")
			}
			out = rest
			if strings.Contains(file.Status, "R") {
				file.From = source
			}
		}
		files = append(files, file)
	}
	return files, nil
}

// CommitSelected commits whole working files while keeping other index entries intact.
// An empty selection permits only a push from an already clean worktree.
func CommitSelected(ctx context.Context, worktreePath, branch, message string, push bool, selected map[CommitFile]bool) (string, bool, error) {
	wt := expandHome(worktreePath)
	if hasJJMetadata(wt) {
		return "", false, ErrJJWorkspace
	}
	// Porcelain v1 reports root-relative paths even when invoked below the root.
	root, err := runGit(ctx, wt, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", false, err
	}
	wt = strings.TrimSuffix(root, "\n")
	files, err := CommitFiles(ctx, wt)
	if err != nil {
		return "", false, err
	}
	if len(selected) == 0 && len(files) == 0 && push {
		return finishCommit(ctx, wt, branch, true, false)
	}
	var paths, untracked []string
	matched := 0
	for _, file := range files {
		if !selected[file] {
			continue
		}
		matched++
		if file.From != "" {
			// A recreated source is a separate change that was never selected.
			if _, err := os.Lstat(filepath.Join(wt, file.From)); !os.IsNotExist(err) {
				return "", false, fmt.Errorf("rename source no longer absent: %q", file.From)
			}
			paths = append(paths, file.From)
		}
		// Even a literal pathspec recurses if a file became a directory.
		info, err := os.Lstat(filepath.Join(wt, file.Path))
		if err != nil && !os.IsNotExist(err) {
			return "", false, err
		}
		if info != nil && info.IsDir() {
			return "", false, fmt.Errorf("cannot select directory %q", file.Path)
		}
		if info != nil && strings.Contains(file.Status, "D") {
			return "", false, fmt.Errorf("deleted path recreated: %q", file.Path)
		}
		if file.Status == "??" {
			untracked = append(untracked, file.Path)
		}
		paths = append(paths, file.Path)
	}
	if matched == 0 || matched != len(selected) {
		return "", false, errors.New("empty or outdated git file selection")
	}
	message = strings.TrimSpace(message)
	if message == "" {
		message = "chore: update " + branch
	}
	args := []string{"--literal-pathspecs", "commit", "--only", "-m", message, "--"}
	args = append(args, paths...)
	if len(untracked) == 0 {
		_, err = runGit(ctx, wt, args...)
	} else {
		err = commitWithNewFiles(ctx, wt, untracked, args)
	}
	if err != nil {
		return "", false, fmt.Errorf("git commit: %w", err)
	}
	return finishCommit(ctx, wt, branch, push, true)
}

// Keep intent-to-add entries private until commit succeeds. Holding Git's
// index lock prevents a concurrent git add from being lost on publication.
func commitWithNewFiles(ctx context.Context, wt string, paths, args []string) error {
	out, err := runGit(ctx, wt, "rev-parse", "--git-path", "index")
	if err != nil {
		return err
	}
	index := strings.TrimSuffix(out, "\n")
	if !filepath.IsAbs(index) {
		index = filepath.Join(wt, index)
	}
	lock := index + ".lock"
	f, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0666)
	if err != nil {
		return err
	}
	published := false
	defer func() {
		if !published {
			os.Remove(lock)
		}
	}()
	info, statErr := os.Stat(index)
	if statErr == nil {
		var data []byte
		data, err = os.ReadFile(index)
		if err == nil {
			_, err = f.Write(data)
		}
	}
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	run := func(args ...string) error {
		_, err := withGitBinary(func(bin string) (string, string, error) {
			return runGitBinary(ctx, bin, wt, []string{"GIT_INDEX_FILE=" + lock}, args...)
		})
		return err
	}
	if os.IsNotExist(statErr) {
		if err := run("read-tree", "--empty"); err != nil {
			return err
		}
	} else if statErr != nil {
		return statErr
	} else if err := os.Chtimes(lock, info.ModTime(), info.ModTime()); err != nil {
		// Git uses the index timestamp to detect same-size edits within one tick.
		return err
	}
	if err := run(append([]string{"--literal-pathspecs", "add", "-N", "--"}, paths...)...); err != nil {
		return err
	}
	if err := run(args...); err != nil {
		return err
	}
	if err := os.Rename(lock, index); err != nil {
		return fmt.Errorf("commit created but index update failed: %w", err)
	}
	published = true
	return nil
}
