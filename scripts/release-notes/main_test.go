package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunCLI(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=Test User", "-c", "user.email=test@example.test", "-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	commit := func(path, subject string) {
		t.Helper()
		file := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(subject), 0o644); err != nil {
			t.Fatal(err)
		}
		git("add", path)
		git("commit", "-qm", subject)
	}

	git("init", "-qb", "main", "--template=")
	commit("app.txt", "Initial desktop work")
	git("tag", "v1.0.0")
	commit("app.txt", "feat: add sample feature")

	var prevOut bytes.Buffer
	if err := run(dir, []string{"v1.1.0", "desktop"}, &prevOut); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(prevOut.String()); got != "v1.0.0" {
		t.Fatalf("previous tag = %q, want %q", got, "v1.0.0")
	}

	var notesOut bytes.Buffer
	if err := run(dir, []string{"-notes", "v1.1.0", "desktop"}, &notesOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(notesOut.String(), "feat: add sample feature") {
		t.Fatalf("notes output missing commit:\n%s", notesOut.String())
	}
}
