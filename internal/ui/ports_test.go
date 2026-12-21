package coveui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestTerminalPorts(t *testing.T) {
	for _, locale := range []string{"en", "zh-Hans"} {
		t.Run(locale, func(t *testing.T) {
			a, tester := newHeadlessApp(locale == "zh-Hans", locale)
			th := a.activeThread()
			th.WorktreePath = "/work/one"
			th.TerminalLogs = []string{"Error: listen EADDRINUSE: address already in use :::3000", "Local: http://localhost:5173/"}
			other := a.Threads[1]
			other.WorktreePath = "/work/two"
			first := true
			a.portListeners = func(context.Context) (map[int]string, error) {
				if !first {
					return nil, nil
				}
				first = false
				return map[int]string{5173: "/work/one/client", 3000: "/work/two", 4000: "/work/one-other"}, nil
			}
			var opened string
			a.openURLFunc = func(url string) { opened = url }
			if err := tester.Click(a.t("chat.terminal")); err != nil {
				t.Fatal(err)
			}
			frameUntil(t, tester, "worktree listener", func() bool { return tester.HasExactText(":5173") })
			if tester.HasText(":4000") || !tester.HasText(a.tf("ports.conflict", map[string]any{"port": "3000"})+" · two") {
				t.Fatal("unrelated listener shown or conflict missing")
			}
			if shots := os.Getenv("COVE_SCREENSHOT_DIR"); shots != "" {
				tester.Advance(300 * time.Millisecond)
				savePNG(t, filepath.Join(shots, "ports-"+locale+".png"), tester.Image())
			}
			if err := tester.Click(":5173"); err != nil || opened != "http://localhost:5173" {
				t.Fatalf("opened %q, %v", opened, err)
			}
			tester.Advance(5 * time.Second)
			frameUntil(t, tester, "listener stopped", func() bool { return !tester.HasExactText(":5173") })
		})
	}
}

func TestWorktreePortOwnership(t *testing.T) {
	ports := worktreePorts("/project", []string{"/project", "/project/nested"}, map[int]string{
		3000: "/project/nested", 3001: "/project/src", 3002: "/project/nested", 3003: "", 3004: "",
	}, "12:34:56 Port 3000 is in use, trying another one\nLocal: https://127.0.0.1:3003/\nRemote: http://example.invalid:3004")
	want := []worktreePort{{number: 3000, conflict: true, owner: "/project/nested"}, {number: 3001, owner: "/project"}, {number: 3003, https: true}}
	if !slices.Equal(ports, want) {
		t.Fatalf("ports %+v, want %+v", ports, want)
	}
}

func TestWorktreePortSymlink(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "checkout")
	if err := os.Symlink(dir, alias); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	ports := worktreePorts(alias, []string{alias}, map[int]string{5173: dir}, "")
	if len(ports) != 1 || ports[0].number != 5173 {
		t.Fatal("missed listener in a linked checkout")
	}
}

func TestRemovedWorktreePorts(t *testing.T) {
	if ports := worktreePorts("/gone", nil, map[int]string{9876: "/unknown"}, ""); len(ports) > 0 {
		t.Fatalf("removed worktree inherited unrelated listeners %v", ports)
	}
}
