package agent

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"testing"
)

func TestCodexIsolation(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CODEX_HOME", root)
	home := filepath.Join(root, "cove")
	for _, name := range []string{"auth.json", "config.toml", "state_5.sqlite"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("mock"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	req := RunRequest{Provider: ProviderCodex, CodexPrivate: true}
	if _, err := BuildInteractiveCommand(req, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatal("preview touched disk")
	}
	if runtime.GOOS == "windows" {
		if err := os.Symlink(filepath.Join(root, "auth.json"), filepath.Join(root, "probe")); err != nil {
			t.Skip("requires symlink privileges")
		}
	}
	for _, isolated := range []bool{true, true, false} {
		req.CodexPrivate = isolated
		cmd, err := newCLIProcess(req, "mock-codex", buildCodexAppServerArgs(req), nil)
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(cmd.Args, "sqlite_home="+strconv.Quote(home)) != isolated {
			t.Fatalf("missing database override for isolation %v: %q", isolated, cmd.Args)
		}
		for _, key := range []string{"CODEX_HOME", "CODEX_SQLITE_HOME"} {
			if slices.Contains(cmd.Env, key+"="+home) != isolated {
				t.Fatalf("unexpected %s for isolation %v", key, isolated)
			}
		}
	}
	for _, name := range []string{"config.toml", "auth.json"} {
		link, err := os.Readlink(filepath.Join(home, name))
		if err != nil || link != filepath.Join(root, name) {
			t.Fatalf("link %q: %v", link, err)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "state_5.sqlite")); !os.IsNotExist(err) {
		t.Fatal("shared state")
	}
	if err := os.MkdirAll(filepath.Join(home, "sessions"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "sessions", "rollout-mock.jsonl")
	if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, isolated := range []bool{true, false} {
		got, _ := findCodexSessionFile(t.Context(), SessionHistoryRequest{SessionID: "mock", CodexPrivate: isolated})
		if (got == path) != isolated {
			t.Fatalf("transcript %q isolation %v", got, isolated)
		}
	}
}

func TestCodexIsolationRejectsRedirectedHome(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CODEX_HOME", root)
	if err := os.Symlink(root, filepath.Join(root, "cove")); err != nil {
		t.Skip(err)
	}
	if _, err := newCLIProcess(RunRequest{Provider: ProviderCodex, CodexPrivate: true}, "mock", nil, nil); err == nil {
		t.Fatal("redirected isolated home to shared home")
	}
}

func TestCodexIsolationWSL(t *testing.T) {
	status := parseWSLCLIs(mockWSL, mockWSLProbe)[ProviderCodex]
	spec, err := status.BuildInteractiveCommand(RunRequest{Provider: ProviderCodex, CodexPrivate: true, SessionID: "mock"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(spec.Command, "mock") || !slices.Contains(spec.Command, "/bin/sh") {
		t.Fatal(spec.Command)
	}
}
