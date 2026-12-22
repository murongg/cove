package git

import (
	"context"
	"io/fs"
	"path/filepath"
	"strings"
)

// WorkspacePaths returns tracked and non-ignored files, or visible paths in a plain folder.
func WorkspacePaths(ctx context.Context, root string) ([]string, error) {
	out, err := runGit(ctx, root, "ls-files", "--cached", "--others", "--exclude-standard", "-z")
	if err == nil {
		return strings.FieldsFunc(out, func(r rune) bool { return r == 0 }), nil
	}
	if !isNotGitRepoError(err.Error()) {
		return nil, err
	}
	var paths []string
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return err
		}
		if path == root {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			rel += "/"
		}
		paths = append(paths, filepath.ToSlash(rel))
		return nil
	})
	return paths, err
}
