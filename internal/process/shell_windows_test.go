package process

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestShellCommandUsesWindowsShell(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "worktree with spaces")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := ShellCommand(t.Context(), "Write-Output \"sample Unicode \u4e2d\u6587\"; Write-Output (Get-Location).Path")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("execute shell command: %v (%s)", err, out)
	}
	got := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(out), "\r\n", "\n")), "\n")
	if len(got) != 2 || got[0] != "sample Unicode \u4e2d\u6587" || !strings.EqualFold(got[1], dir) {
		t.Fatalf("shell output = %q, want UTF-8 output and the Worktree directory", out)
	}
}

func TestPOSIXShellFromGitInstallation(t *testing.T) {
	git := filepath.Join(t.TempDir(), "Git for Windows")
	gitCmd := filepath.Join(git, "cmd", "git.exe")
	sh := filepath.Join(git, "bin", "sh.exe")
	for _, path := range []string{gitCmd, sh} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("NoDefaultCurrentDirectoryInExePath", "1")
	t.Setenv("PATH", filepath.Dir(gitCmd))
	got, err := posixShell()
	if err != nil || got != sh {
		t.Fatalf("posixShell() = %q, %v, want %q", got, err, sh)
	}
}
