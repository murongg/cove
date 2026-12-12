package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"cove/scripts/internal/releasenotes"
)

const defaultChangelogHeader = `# Changelog

All notable changes to Cove are documented in this file.

Each release across all tracks (` + "`v*.*.*`" + `, ` + "`ios-v*.*.*`" + `, ` + "`android-v*.*.*`" + `, and ` + "`mobile-v*.*.*`" + `) prepends its entry here in a dedicated ` + "`chore(release): <tag>`" + ` commit before tagging.
`

type options struct {
	tag        string
	date       string
	dryRun     bool
	skipChecks bool
	noTag      bool
}

type runner struct {
	dir       string
	stdout    io.Writer
	stderr    io.Writer
	runChecks func(dir string) error
}

func main() {
	opts, err := parseArgs(os.Args[1:], time.Now)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	r := &runner{
		dir:       ".",
		stdout:    os.Stdout,
		stderr:    os.Stderr,
		runChecks: func(dir string) error { return defaultChecks(dir, os.Stdout, os.Stderr) },
	}
	if err := r.execute(opts); err != nil {
		fmt.Fprintln(os.Stderr, "release error:", err)
		os.Exit(1)
	}
}

func parseArgs(args []string, now func() time.Time) (options, error) {
	// Reorder flags before positional args so callers can write flags either
	// before or after <tag> (Go's stdlib flag stops at the first non-flag arg).
	var flagArgs, posArgs []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			posArgs = append(posArgs, args[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "-") && arg != "-" {
			flagArgs = append(flagArgs, arg)
			if (arg == "-date" || arg == "--date") && i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
			continue
		}
		posArgs = append(posArgs, arg)
	}

	fs := flag.NewFlagSet("release", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var opts options
	fs.BoolVar(&opts.dryRun, "dry-run", false, "preview changelog entry and release actions without changing files or git state")
	fs.BoolVar(&opts.skipChecks, "skip-checks", false, "skip gofmt, go vet, and go test checks")
	fs.BoolVar(&opts.noTag, "no-tag", false, "create the release commit without creating a git tag")
	fs.StringVar(&opts.date, "date", now().Format("2006-01-02"), "release date in YYYY-MM-DD format")
	if err := fs.Parse(flagArgs); err != nil {
		return options{}, fmt.Errorf("%w\nusage: release [--dry-run] [--skip-checks] [--no-tag] [--date YYYY-MM-DD] <tag>", err)
	}

	posArgs = append(posArgs, fs.Args()...)
	if len(posArgs) != 1 {
		return options{}, errors.New("usage: release [--dry-run] [--skip-checks] [--no-tag] [--date YYYY-MM-DD] <tag>")
	}
	opts.tag = posArgs[0]
	if !releasenotes.ValidTag(opts.tag) {
		return options{}, fmt.Errorf("invalid release tag %q (expected vX.Y.Z, ios-vX.Y.Z, android-vX.Y.Z, or mobile-vX.Y.Z, with optional -alpha.N/-beta.N/-rc.N)", opts.tag)
	}
	if _, err := time.Parse("2006-01-02", opts.date); err != nil {
		return options{}, fmt.Errorf("invalid --date %q (expected YYYY-MM-DD)", opts.date)
	}
	return opts, nil
}

func (r *runner) execute(opts options) error {
	if !releasenotes.ValidTag(opts.tag) {
		return fmt.Errorf("invalid release tag %q", opts.tag)
	}

	// Verify the tag does not already exist locally.
	if exists, err := tagExists(r.dir, opts.tag); err != nil {
		return err
	} else if exists {
		return fmt.Errorf("tag %q already exists", opts.tag)
	}

	// Refuse dirty working trees so the release commit only ever contains CHANGELOG.md.
	dirty, err := isWorkingTreeDirty(r.dir)
	if err != nil {
		return err
	}
	if dirty {
		if !opts.dryRun {
			return errors.New("working tree has uncommitted changes; commit or stash them before cutting a release")
		}
		fmt.Fprintln(r.stderr, "warning: working tree is not clean; clean it before running without --dry-run")
	}

	changelogPath := filepath.Join(r.dir, "CHANGELOG.md")
	existingBytes, err := os.ReadFile(changelogPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read CHANGELOG.md: %w", err)
	}

	section, err := renderSection(r.dir, opts.tag, opts.date)
	if err != nil {
		return err
	}
	updatedChangelog, err := prependChangelog(string(existingBytes), opts.tag, section)
	if err != nil {
		return err
	}

	commitMsg := commitSubject(opts.tag)
	tagMsg := tagAnnotation(opts.tag)

	if opts.dryRun {
		fmt.Fprintf(r.stdout, "Dry run for %s\n", opts.tag)
		fmt.Fprintf(r.stdout, "Commit: %s\n", commitMsg)
		if opts.noTag {
			fmt.Fprintln(r.stdout, "Tag:    (skipped via --no-tag)")
		} else {
			fmt.Fprintf(r.stdout, "Tag:    %s (%s)\n", opts.tag, tagMsg)
		}
		fmt.Fprintln(r.stdout, "\n--- CHANGELOG.md entry ---")
		fmt.Fprintln(r.stdout, section)
		return nil
	}

	// Run all verification checks before writing CHANGELOG.md so a failure
	// leaves the working tree untouched.
	if !opts.skipChecks && r.runChecks != nil {
		if err := r.runChecks(r.dir); err != nil {
			return err
		}
	}

	if err := os.WriteFile(changelogPath, []byte(updatedChangelog), 0o644); err != nil {
		return fmt.Errorf("write CHANGELOG.md: %w", err)
	}
	if err := gitRun(r.dir, "add", "--", "CHANGELOG.md"); err != nil {
		return err
	}
	if err := gitRun(r.dir, "commit", "-m", commitMsg); err != nil {
		return err
	}
	sha, err := gitOutput(r.dir, "rev-parse", "--short", "HEAD")
	if err != nil {
		return err
	}

	if opts.noTag {
		fmt.Fprintf(r.stdout, "Created release commit %s (%q) without tagging.\n", sha, commitMsg)
		fmt.Fprintf(r.stdout, "Next steps:\n  git show HEAD\n  # After merging into main, tag the merged commit:\n  git tag -a %s -m %q\n  git push origin %s\n", opts.tag, tagMsg, opts.tag)
		return nil
	}

	if err := gitRun(r.dir, "tag", "-a", opts.tag, "-m", tagMsg); err != nil {
		return err
	}
	fmt.Fprintf(r.stdout, "Created release commit %s (%q) and annotated tag %s.\n", sha, commitMsg, opts.tag)
	fmt.Fprintf(r.stdout, "Review the release commit, then push both the branch and tag:\n  git show HEAD\n  git push origin HEAD %s\n", opts.tag)
	return nil
}

func commitSubject(tag string) string {
	return "chore(release): " + tag
}

func tagAnnotation(tag string) string {
	version := releasenotes.TagVersion(tag)
	switch {
	case strings.HasPrefix(tag, "ios-"):
		return "iOS " + version
	case strings.HasPrefix(tag, "android-"):
		return "Android " + version
	case strings.HasPrefix(tag, "mobile-"):
		return "Mobile " + version
	default:
		return "Release " + tag
	}
}

func renderSection(dir, tag, date string) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "## %s (%s)\n\n", tag, date)

	if strings.HasPrefix(tag, "mobile-") {
		iosTarget, iosPrev, err := releasenotes.ReleaseRange(dir, tag, "ios")
		if err != nil {
			return "", err
		}
		iosNotes, err := releasenotes.RenderNotes(dir, iosTarget, iosPrev, "ios")
		if err != nil {
			return "", err
		}
		androidTarget, androidPrev, err := releasenotes.ReleaseRange(dir, tag, "android")
		if err != nil {
			return "", err
		}
		androidNotes, err := releasenotes.RenderNotes(dir, androidTarget, androidPrev, "android")
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "### iOS\n\n%s\n\n### Android\n\n%s", strings.TrimSpace(iosNotes), strings.TrimSpace(androidNotes))
		return strings.TrimSpace(b.String()), nil
	}

	track := "desktop"
	switch {
	case strings.HasPrefix(tag, "ios-"):
		track = "ios"
	case strings.HasPrefix(tag, "android-"):
		track = "android"
	}
	target, prev, err := releasenotes.ReleaseRange(dir, tag, track)
	if err != nil {
		return "", err
	}
	notes, err := releasenotes.RenderNotes(dir, target, prev, track)
	if err != nil {
		return "", err
	}
	b.WriteString(strings.TrimSpace(notes))
	return strings.TrimSpace(b.String()), nil
}

func prependChangelog(existing, tag, section string) (string, error) {
	normalized := strings.ReplaceAll(existing, "\r\n", "\n")
	section = strings.TrimSpace(section)

	if hasChangelogEntry(normalized, tag) {
		return "", fmt.Errorf("CHANGELOG.md already contains an entry for %s", tag)
	}

	if strings.TrimSpace(normalized) == "" {
		return strings.TrimRight(defaultChangelogHeader, "\n") + "\n\n" + section + "\n", nil
	}

	lines := strings.Split(normalized, "\n")
	insertAt := -1
	for i, line := range lines {
		if strings.HasPrefix(line, "## ") {
			insertAt = i
			break
		}
	}
	if insertAt == -1 {
		return strings.TrimRight(normalized, "\n") + "\n\n" + section + "\n", nil
	}

	head := strings.TrimRight(strings.Join(lines[:insertAt], "\n"), "\n")
	tail := strings.TrimLeft(strings.Join(lines[insertAt:], "\n"), "\n")
	tail = strings.TrimRight(tail, "\n")
	if head == "" {
		return section + "\n\n" + tail + "\n", nil
	}
	return head + "\n\n" + section + "\n\n" + tail + "\n", nil
}

func hasChangelogEntry(content, tag string) bool {
	for _, line := range strings.Split(content, "\n") {
		if !strings.HasPrefix(line, "## ") {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(line, "## "))
		// Match exact tag token ("## v1.2.0 ..." or "## [v1.2.0] ...") so final
		// releases do not collide with earlier prerelease sections like v1.2.0-beta.1.
		token := rest
		if idx := strings.IndexAny(rest, " \t("); idx >= 0 {
			token = rest[:idx]
		}
		token = strings.Trim(token, "[]")
		if token == tag {
			return true
		}
	}
	return false
}

func defaultChecks(dir string, stdout, stderr io.Writer) error {
	fmt.Fprintln(stdout, "Running gofmt check...")
	unformatted, err := runOutput(dir, nil, "gofmt", "-l", ".")
	if err != nil {
		return fmt.Errorf("gofmt: %w", err)
	}
	if unformatted != "" {
		return fmt.Errorf("unformatted Go files (run gofmt -w .):\n%s", unformatted)
	}

	env := append(os.Environ(), "CGO_ENABLED=0")

	fmt.Fprintln(stdout, "Running go vet ./...")
	if err := runStreaming(dir, env, stdout, stderr, "go", "vet", "./..."); err != nil {
		return fmt.Errorf("go vet failed: %w", err)
	}

	fmt.Fprintln(stdout, "Running go test -count=1 ./...")
	if err := runStreaming(dir, env, stdout, stderr, "go", "test", "-count=1", "./..."); err != nil {
		return fmt.Errorf("go test failed: %w", err)
	}
	return nil
}

func tagExists(dir, tag string) (bool, error) {
	cmd := exec.Command("git", "rev-parse", "-q", "--verify", "refs/tags/"+tag)
	cmd.Dir = dir
	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
			return false, nil
		}
		return false, fmt.Errorf("check tag %s: %w", tag, err)
	}
	return true, nil
}

func isWorkingTreeDirty(dir string) (bool, error) {
	out, err := gitOutput(dir, "status", "--porcelain")
	if err != nil {
		return false, err
	}
	return out != "", nil
}

func gitOutput(dir string, args ...string) (string, error) {
	return runOutput(dir, nil, "git", args...)
}

func gitRun(dir string, args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return fmt.Errorf("git %s: %s", args[0], msg)
		}
		return fmt.Errorf("git %s: %w", args[0], err)
	}
	return nil
}

func runOutput(dir string, env []string, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}
	out, err := cmd.Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			return "", fmt.Errorf("%s %s: %s", name, strings.Join(args, " "), strings.TrimSpace(string(exit.Stderr)))
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func runStreaming(dir string, env []string, stdout, stderr io.Writer, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return cmd.Run()
}
