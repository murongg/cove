package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixedClock() time.Time {
	return time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
}

func TestParseArgs(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		want    options
		wantErr bool
	}{
		{
			name: "flags before tag",
			args: []string{"--dry-run", "--skip-checks", "--no-tag", "--date", "2026-05-01", "v1.2.3"},
			want: options{
				tag:        "v1.2.3",
				date:       "2026-05-01",
				dryRun:     true,
				skipChecks: true,
				noTag:      true,
			},
		},
		{
			name: "flags after tag",
			args: []string{"ios-v0.6.0-beta.2", "--dry-run", "--date=2026-05-02"},
			want: options{
				tag:    "ios-v0.6.0-beta.2",
				date:   "2026-05-02",
				dryRun: true,
			},
		},
		{
			name: "default date",
			args: []string{"android-v0.6.0"},
			want: options{
				tag:  "android-v0.6.0",
				date: "2026-12-12",
			},
		},
		{
			name:    "missing tag",
			args:    []string{"--dry-run"},
			wantErr: true,
		},
		{
			name:    "invalid tag",
			args:    []string{"0.25.0"},
			wantErr: true,
		},
		{
			name:    "unknown prefix",
			args:    []string{"desktop-v0.25.0"},
			wantErr: true,
		},
		{
			name:    "invalid date",
			args:    []string{"--date", "12/12/2026", "v1.0.0"},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseArgs(tt.args, fixedClock)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseArgs(%v) error = %v, wantErr %v", tt.args, err, tt.wantErr)
			}
			if !tt.wantErr && got != tt.want {
				t.Fatalf("parseArgs(%v) = %+v, want %+v", tt.args, got, tt.want)
			}
		})
	}
}

func TestPrependChangelog(t *testing.T) {
	section := "## v1.2.0 (2026-12-12)\n\nChanges since `v1.1.0`.\n\n- feat: sample change"

	t.Run("creates changelog when empty", func(t *testing.T) {
		got, err := prependChangelog("", "v1.2.0", section)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(got, "# Changelog\n") {
			t.Fatalf("expected # Changelog header, got:\n%s", got)
		}
		if !strings.Contains(got, section) {
			t.Fatalf("missing section in output:\n%s", got)
		}
		if !strings.HasSuffix(got, "\n") || strings.HasSuffix(got, "\n\n") {
			t.Fatalf("expected single trailing newline, got:\n%q", got)
		}
	})

	t.Run("appends after header-only changelog", func(t *testing.T) {
		existing := "# Changelog\n\nIntro line.\n"
		got, err := prependChangelog(existing, "v1.2.0", section)
		if err != nil {
			t.Fatal(err)
		}
		want := "# Changelog\n\nIntro line.\n\n" + section + "\n"
		if got != want {
			t.Fatalf("got:\n%q\nwant:\n%q", got, want)
		}
	})

	t.Run("prepends before first existing release section", func(t *testing.T) {
		existing := "# Changelog\n\nIntro line.\n\n## v1.1.0 (2026-12-01)\n\n- fix: earlier\n"
		got, err := prependChangelog(existing, "v1.2.0", section)
		if err != nil {
			t.Fatal(err)
		}
		newIdx := strings.Index(got, "## v1.2.0 (2026-12-12)")
		oldIdx := strings.Index(got, "## v1.1.0 (2026-12-01)")
		if newIdx < 0 || oldIdx < 0 || newIdx >= oldIdx {
			t.Fatalf("new section should precede existing section:\n%s", got)
		}
	})

	t.Run("does not collide final tag with prerelease heading", func(t *testing.T) {
		existing := "# Changelog\n\n## v1.2.0-beta.1 (2026-12-10)\n\n- feat: beta\n"
		if _, err := prependChangelog(existing, "v1.2.0", section); err != nil {
			t.Fatalf("v1.2.0 should not collide with v1.2.0-beta.1: %v", err)
		}
	})

	t.Run("rejects duplicate entry", func(t *testing.T) {
		existing := "# Changelog\n\n## v1.2.0 (2026-12-12)\n\n- feat: already there\n"
		if _, err := prependChangelog(existing, "v1.2.0", section); err == nil {
			t.Fatal("expected duplicate entry error, got nil")
		}
	})
}

func initSyntheticRepo(t *testing.T) (string, func(...string) string, func(string, string)) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=Test User", "-c", "user.email=test@example.test", "-C", dir}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(path, subject string) {
		t.Helper()
		file := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(subject+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		git("add", path)
		git("commit", "-qm", subject)
	}
	git("init", "-qb", "main", "--template=")
	git("config", "user.name", "Test User")
	git("config", "user.email", "test@example.test")
	return dir, git, commit
}

func TestExecuteCreatesReleaseCommitAndTagAcrossTracks(t *testing.T) {
	dir, git, commit := initSyntheticRepo(t)

	commit("app.go", "Initial commit")
	git("tag", "-a", "v1.0.0", "-m", "Release v1.0.0")
	commit("mobile/ios/app.swift", "feat(ios): initial ios")
	git("tag", "-a", "ios-v0.1.0", "-m", "iOS v0.1.0")
	commit("mobile/android/app.kt", "feat(android): initial android")
	git("tag", "-a", "android-v0.1.0", "-m", "Android v0.1.0")

	commit("app.go", "feat(desktop): add panel")
	commit("mobile/ios/app.swift", "fix(ios): reconnect tunnel")
	commit("mobile/android/app.kt", "fix(android): refresh list")

	checksCalled := 0
	var stdout, stderr bytes.Buffer
	r := &runner{
		dir:    dir,
		stdout: &stdout,
		stderr: &stderr,
		runChecks: func(string) error {
			checksCalled++
			return nil
		},
	}

	// 1. Desktop release
	if err := r.execute(options{tag: "v1.1.0", date: "2026-12-12"}); err != nil {
		t.Fatalf("desktop release failed: %v", err)
	}
	if checksCalled != 1 {
		t.Fatalf("checksCalled = %d, want 1", checksCalled)
	}
	if got := git("log", "-1", "--pretty=format:%s"); got != "chore(release): v1.1.0" {
		t.Fatalf("commit subject = %q, want %q", got, "chore(release): v1.1.0")
	}
	if got := git("rev-parse", "v1.1.0^{commit}"); got != git("rev-parse", "HEAD") {
		t.Fatalf("tag v1.1.0 does not point to release commit")
	}
	if got := git("tag", "-n1", "v1.1.0"); !strings.Contains(got, "Release v1.1.0") {
		t.Fatalf("tag annotation = %q, want Release v1.1.0", got)
	}
	changelog, err := os.ReadFile(filepath.Join(dir, "CHANGELOG.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(changelog), "## v1.1.0 (2026-12-12)") ||
		!strings.Contains(string(changelog), "feat(desktop): add panel") {
		t.Fatalf("unexpected desktop CHANGELOG.md:\n%s", changelog)
	}

	// 2. Combined mobile release should prepend above desktop release and exclude prior release commit
	if err := r.execute(options{tag: "mobile-v0.2.0", date: "2026-12-13", skipChecks: true}); err != nil {
		t.Fatalf("mobile release failed: %v", err)
	}
	if checksCalled != 1 {
		t.Fatalf("checks should be skipped when skipChecks=true, got %d", checksCalled)
	}
	if got := git("log", "-1", "--pretty=format:%s"); got != "chore(release): mobile-v0.2.0" {
		t.Fatalf("mobile commit subject = %q", got)
	}
	if got := git("tag", "-n1", "mobile-v0.2.0"); !strings.Contains(got, "Mobile v0.2.0") {
		t.Fatalf("mobile tag annotation = %q", got)
	}
	changelog, err = os.ReadFile(filepath.Join(dir, "CHANGELOG.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(changelog)
	if !strings.Contains(text, "## mobile-v0.2.0 (2026-12-13)") ||
		!strings.Contains(text, "### iOS") ||
		!strings.Contains(text, "fix(ios): reconnect tunnel") ||
		!strings.Contains(text, "### Android") ||
		!strings.Contains(text, "fix(android): refresh list") {
		t.Fatalf("unexpected mobile CHANGELOG.md:\n%s", text)
	}
	if strings.Contains(text, "- chore(release):") {
		t.Fatalf("CHANGELOG.md should not list release commits as entries:\n%s", text)
	}
	if strings.Index(text, "## mobile-v0.2.0") > strings.Index(text, "## v1.1.0") {
		t.Fatalf("newest release should appear first in CHANGELOG.md:\n%s", text)
	}

	// 3. --no-tag creates release commit without tagging
	commit("mobile/ios/app.swift", "feat(ios): beta tweak")
	if err := r.execute(options{tag: "ios-v0.3.0-beta.1", date: "2026-12-14", skipChecks: true, noTag: true}); err != nil {
		t.Fatalf("ios --no-tag release failed: %v", err)
	}
	if got := git("log", "-1", "--pretty=format:%s"); got != "chore(release): ios-v0.3.0-beta.1" {
		t.Fatalf("ios commit subject = %q", got)
	}
	if got := git("tag", "--list", "ios-v0.3.0-beta.1"); got != "" {
		t.Fatalf("expected no tag with --no-tag, got %q", got)
	}
}

func TestExecuteGuards(t *testing.T) {
	t.Run("dry run does not modify repo or run checks", func(t *testing.T) {
		dir, git, commit := initSyntheticRepo(t)
		commit("app.go", "feat: something")
		headBefore := git("rev-parse", "HEAD")

		checksCalled := false
		var stdout, stderr bytes.Buffer
		r := &runner{
			dir:    dir,
			stdout: &stdout,
			stderr: &stderr,
			runChecks: func(string) error {
				checksCalled = true
				return nil
			},
		}
		if err := r.execute(options{tag: "v0.1.0", date: "2026-12-12", dryRun: true}); err != nil {
			t.Fatalf("dry-run failed: %v", err)
		}
		if checksCalled {
			t.Fatal("dry-run should not run checks")
		}
		if git("rev-parse", "HEAD") != headBefore {
			t.Fatal("dry-run modified HEAD")
		}
		if _, err := os.Stat(filepath.Join(dir, "CHANGELOG.md")); !os.IsNotExist(err) {
			t.Fatal("dry-run should not create CHANGELOG.md")
		}
		if !strings.Contains(stdout.String(), "## v0.1.0 (2026-12-12)") {
			t.Fatalf("dry-run output missing preview:\n%s", stdout.String())
		}
	})

	t.Run("rejects dirty working tree", func(t *testing.T) {
		dir, _, commit := initSyntheticRepo(t)
		commit("app.go", "feat: something")
		if err := os.WriteFile(filepath.Join(dir, "dirty.txt"), []byte("dirty"), 0o644); err != nil {
			t.Fatal(err)
		}
		r := &runner{dir: dir, stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}, runChecks: func(string) error { return nil }}
		if err := r.execute(options{tag: "v0.1.0", date: "2026-12-12"}); err == nil {
			t.Fatal("expected dirty working tree error")
		}
	})

	t.Run("rejects existing tag", func(t *testing.T) {
		dir, git, commit := initSyntheticRepo(t)
		commit("app.go", "feat: something")
		git("tag", "v0.1.0")
		r := &runner{dir: dir, stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}, runChecks: func(string) error { return nil }}
		if err := r.execute(options{tag: "v0.1.0", date: "2026-12-12"}); err == nil {
			t.Fatal("expected duplicate tag error")
		}
	})

	t.Run("failed checks leave repository untouched", func(t *testing.T) {
		dir, git, commit := initSyntheticRepo(t)
		commit("app.go", "feat: something")
		headBefore := git("rev-parse", "HEAD")
		r := &runner{
			dir:    dir,
			stdout: &bytes.Buffer{},
			stderr: &bytes.Buffer{},
			runChecks: func(string) error {
				return errors.New("tests failed")
			},
		}
		if err := r.execute(options{tag: "v0.1.0", date: "2026-12-12"}); err == nil {
			t.Fatal("expected check failure error")
		}
		if git("rev-parse", "HEAD") != headBefore {
			t.Fatal("failed checks should not create a commit")
		}
		if _, err := os.Stat(filepath.Join(dir, "CHANGELOG.md")); !os.IsNotExist(err) {
			t.Fatal("failed checks should not write CHANGELOG.md")
		}
	})
}
