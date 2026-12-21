package git

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Checkpoint writes a tree with the same ignore rules as git add -A. A private
// index keeps partially staged changes intact. Trees have no refs, so ordinary
// Git garbage collection can expire checkpoints without polluting history.
func Checkpoint(ctx context.Context, dir string) (string, error) {
	return checkpoint(ctx, dir, "")
}

func checkpoint(ctx context.Context, dir, target string) (string, error) {
	root, err := runGit(ctx, dir, "rev-parse", "--show-prefix", "--git-path", "index")
	if err != nil {
		return "", err
	}
	// Never capture a parent repository when an imported cwd is a subdirectory.
	index, ok := strings.CutPrefix(root, "\n")
	if !ok {
		return "", errors.New("not a worktree root")
	}
	// Skip large local artifacts and nested repositories before git add
	// writes any objects. Staged blobs are already in Git's object store.
	names, err := runGit(ctx, dir, "ls-files", "-z", "--others", "--modified", "--exclude-standard")
	if err != nil {
		return "", err
	}
	ignoreChanged := false
	remaining := int64(64 << 20)
	for name := range strings.SplitSeq(names, "\x00") {
		if name == "" {
			continue
		}
		if filepath.Base(name) == ".gitignore" {
			ignoreChanged = true
		}
		info, err := os.Lstat(filepath.Join(dir, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		if info.IsDir() {
			return "", errors.New("nested repository or directory replacement")
		}
		remaining -= info.Size()
		if remaining < 0 {
			return "", errors.New("checkpoint input too large")
		}
	}
	index = strings.TrimSuffix(index, "\n")
	if !filepath.IsAbs(index) {
		index = filepath.Join(dir, index)
	}
	tmp, err := os.MkdirTemp("", "cove-checkpoint-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	private := filepath.Join(tmp, "index")
	if info, err := os.Stat(index); err == nil {
		data, err := os.ReadFile(index)
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(private, data, 0600); err != nil {
			return "", err
		}
		// Git uses the index mtime to recheck same-size edits in the same clock tick.
		if err := os.Chtimes(private, info.ModTime(), info.ModTime()); err != nil {
			return "", err
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	run := func(args ...string) (string, error) {
		return withGitBinary(func(bin string) (string, string, error) {
			cmd := backgroundCommand(ctx, bin, append([]string{"-c", "core.hooksPath=" + tmp}, args...)...)
			cmd.Dir = dir
			cmd.Env = append(gitCommandEnv(), "GIT_INDEX_FILE="+private)
			out, err := cmd.Output()
			return strings.TrimSpace(string(out)), "", err
		})
	}
	// Old trees cannot distinguish a newly created file from one that was
	// ignored. Compare the rules before storing any newly exposed contents.
	if target != "" {
		const rules = ":(glob)**/.gitignore"
		if ignoreChanged {
			if _, err := run("add", "-A", "--", rules); err != nil {
				return "", err
			}
		}
		if _, err := run("diff", "--cached", "--quiet", target, "--", rules); err != nil {
			return "", ErrCheckpointChanged
		}
	}
	if _, err := run("add", "-A"); err != nil {
		return "", err
	}
	return run("write-tree")
}

var (
	ErrCheckpointChanged = errors.New("worktree changed since preview")
	ErrCheckpointLarge   = errors.New("restore patch too large")
)

type RestorePlan struct {
	Before string
	Diff   string
	dir    string
	patch  string
}

func PreviewRestore(ctx context.Context, dir, target string) (*RestorePlan, error) {
	if _, err := hex.DecodeString(target); err != nil || (len(target) != 40 && len(target) != 64) {
		return nil, errors.New("invalid checkpoint")
	}
	before, err := checkpoint(ctx, dir, target)
	if err != nil {
		return nil, err
	}
	p := &RestorePlan{Before: before, dir: dir}
	if before == target {
		return p, nil
	}
	// Apply the exact previewed patch. Git validates all paths and hunks
	// together, including collisions with ignored files absent from the tree.
	p.patch, err = withGitBinary(func(bin string) (string, string, error) {
		cmd := backgroundCommand(ctx, bin, "-c", "core.quotepath=false", "diff", "--binary", "--no-color",
			"--no-ext-diff", "--no-textconv", "--no-renames", "--src-prefix=a/", "--dst-prefix=b/",
			"--ignore-submodules=none", "--submodule=short", before, target, "--")
		cmd.Dir, cmd.Env = dir, gitCommandEnv()
		out, err := cmd.StdoutPipe()
		if err != nil {
			return "", "", err
		}
		if err := cmd.Start(); err != nil {
			return "", "", err
		}
		const limit = 512 << 10
		b, err := io.ReadAll(io.LimitReader(out, limit+1))
		out.Close()
		waitErr := cmd.Wait()
		if len(b) > limit {
			return "", "", ErrCheckpointLarge
		}
		if err != nil {
			return "", "", err
		}
		return string(b), "", waitErr
	})
	if err != nil {
		return nil, err
	}
	for line := range strings.SplitSeq(p.patch, "\n") {
		if line == "new file mode 160000" || line == "deleted file mode 160000" ||
			line == "old mode 160000" || line == "new mode 160000" ||
			(strings.HasPrefix(line, "index ") && strings.HasSuffix(line, " 160000")) {
			return nil, errors.New("cannot restore submodules")
		}
	}
	if err := p.apply(ctx, "--check"); err != nil {
		return nil, err
	}
	p.Diff = p.patch
	return p, nil
}

func (p *RestorePlan) Apply(ctx context.Context) error {
	current, err := checkpoint(ctx, p.dir, p.Before)
	if err != nil {
		return err
	}
	if current != p.Before {
		return ErrCheckpointChanged
	}
	// Cancel during preflight only. Interrupting git while writing can
	// leave part of the patch applied.
	if err := ctx.Err(); err != nil {
		return err
	}
	return p.apply(context.WithoutCancel(ctx))
}

func (p *RestorePlan) apply(ctx context.Context, flags ...string) error {
	_, err := withGitBinary(func(bin string) (string, string, error) {
		cmd := backgroundCommand(ctx, bin, append([]string{"-c", "apply.ignoreWhitespace=no", "apply", "--whitespace=nowarn"}, flags...)...)
		cmd.Dir, cmd.Env = p.dir, gitCommandEnv()
		cmd.Stdin = strings.NewReader(p.patch)
		out, err := cmd.CombinedOutput()
		return "", strings.TrimSpace(string(out)), err
	})
	return err
}
