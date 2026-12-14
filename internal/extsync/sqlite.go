package extsync

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	sqlite3 "github.com/ncruces/go-sqlite3"
)

// openReadOnlySQLite opens an external SQLite database without writing to the
// source directory or contending with a live writer's locks.
//
// Why the two-path strategy matters:
//   - When no non-empty -wal file exists (e.g. a cleanly closed WAL DB such as
//     T3 Code's statev2.sqlite), opening with SQLITE_OPEN_READONLY alone fails
//     with SQLITE_CANTOPEN because SQLite refuses to create a -shm file. Using
//     immutable=1 avoids touching the source directory and skips copying.
//   - When a non-empty -wal file exists (e.g. a running Orca or T3 Code),
//     immutable=1 would ignore committed WAL frames. Copying the main DB and
//     its -wal file into a disposable temp directory lets SQLite recover the
//     latest WAL state without ever writing to or locking the source files.
func openReadOnlySQLite(ctx context.Context, dbPath string) (*sqlite3.Conn, func(), error) {
	st, err := os.Stat(dbPath)
	if err != nil {
		return nil, nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("not a regular file: %s", dbPath)
	}

	walPath := dbPath + "-wal"
	walInfo, walErr := os.Stat(walPath)
	hasActiveWAL := walErr == nil && walInfo.Mode().IsRegular() && walInfo.Size() > 0

	if !hasActiveWAL {
		conn, err := openImmutableConn(ctx, dbPath)
		if err == nil {
			cleanup := func() { _ = conn.Close() }
			return conn, cleanup, nil
		}
		// Fall through to snapshot copy if immutable URI open fails for any reason.
	}

	tmpDir, err := os.MkdirTemp("", "cove-extsync-*")
	if err != nil {
		return nil, nil, err
	}
	dstDB := filepath.Join(tmpDir, filepath.Base(dbPath))
	if err := copyFile(dbPath, dstDB); err != nil {
		_ = os.RemoveAll(tmpDir)
		return nil, nil, err
	}
	if hasActiveWAL {
		// Copy -wal but intentionally omit -shm so SQLite rebuilds the WAL index
		// cleanly on our private copy without inheriting live shared-memory locks.
		_ = copyFile(walPath, dstDB+"-wal")
	}

	conn, err := sqlite3.Open(dstDB)
	if err != nil {
		_ = os.RemoveAll(tmpDir)
		return nil, nil, err
	}
	conn.SetInterrupt(ctx)
	if err := conn.Exec("PRAGMA trusted_schema=OFF; PRAGMA query_only=ON;"); err != nil {
		_ = conn.Close()
		_ = os.RemoveAll(tmpDir)
		return nil, nil, err
	}
	cleanup := func() {
		_ = conn.Close()
		_ = os.RemoveAll(tmpDir)
	}
	return conn, cleanup, nil
}

func openImmutableConn(ctx context.Context, dbPath string) (*sqlite3.Conn, error) {
	abs, err := filepath.Abs(dbPath)
	if err != nil {
		return nil, err
	}
	// Encode filepath as a proper SQLite file URI (handling spaces on macOS like
	// "Application Support" and Windows drive letters).
	u := url.URL{
		Scheme:   "file",
		Path:     filepath.ToSlash(abs),
		RawQuery: "immutable=1",
	}
	if len(abs) >= 2 && abs[1] == ':' {
		u.Path = "/" + filepath.ToSlash(abs)
	}
	conn, err := sqlite3.OpenFlags(u.String(), sqlite3.OPEN_READONLY|sqlite3.OPEN_URI)
	if err != nil {
		return nil, err
	}
	conn.SetInterrupt(ctx)
	if err := conn.Exec("PRAGMA trusted_schema=OFF"); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func sqliteHasTable(conn *sqlite3.Conn, table string) bool {
	stmt, _, err := conn.Prepare(`SELECT 1 FROM sqlite_master WHERE type='table' AND name=?1 LIMIT 1`)
	if err != nil {
		return false
	}
	defer stmt.Close()
	stmt.BindText(1, table)
	return stmt.Step()
}

func sqliteTableColumns(conn *sqlite3.Conn, table string) map[string]bool {
	cols := make(map[string]bool)
	// Caller always passes a hardcoded table name from this package.
	stmt, _, err := conn.Prepare("PRAGMA table_info(" + table + ")")
	if err != nil {
		return cols
	}
	defer stmt.Close()
	for stmt.Step() {
		name := stmt.ColumnText(1)
		if name != "" {
			cols[name] = true
		}
	}
	return cols
}

func parseTimestamp(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

func parseEpochMillis(ms int64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	// Distinguish seconds vs milliseconds cleanly.
	if ms < 1e11 {
		return time.Unix(ms, 0).UTC()
	}
	return time.UnixMilli(ms).UTC()
}

func cleanLocalPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if strings.HasPrefix(p, "~/") || p == "~" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if p == "~" {
				p = home
			} else {
				p = filepath.Join(home, p[2:])
			}
		}
	}
	return filepath.Clean(p)
}

// readGitBranch inspects a repository or linked worktree's .git/HEAD file directly
// without spawning a git subprocess. Returns "" for non-git dirs or detached HEAD.
func readGitBranch(dir string) string {
	dir = cleanLocalPath(dir)
	if dir == "" {
		return ""
	}
	dotGit := filepath.Join(dir, ".git")
	info, err := os.Stat(dotGit)
	if err != nil {
		return ""
	}
	var headPath string
	if info.IsDir() {
		headPath = filepath.Join(dotGit, "HEAD")
	} else {
		raw, err := os.ReadFile(dotGit)
		if err != nil {
			return ""
		}
		line := strings.TrimSpace(string(raw))
		gitDir, ok := strings.CutPrefix(line, "gitdir:")
		if !ok {
			return ""
		}
		gitDir = strings.TrimSpace(gitDir)
		if !filepath.IsAbs(gitDir) {
			gitDir = filepath.Join(dir, gitDir)
		}
		headPath = filepath.Join(gitDir, "HEAD")
	}
	raw, err := os.ReadFile(headPath)
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(string(raw))
	if ref, ok := strings.CutPrefix(line, "ref: refs/heads/"); ok {
		return strings.TrimSpace(ref)
	}
	return ""
}
