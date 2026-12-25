package git

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

const (
	gitConsoleProbe       = "COVE_TEST_GIT_CONSOLE_PROBE"
	gitConsoleProbeParent = "COVE_TEST_GIT_CONSOLE_PARENT"
)

func TestMain(m *testing.M) {
	// The copied test executable acts as git.exe so it can inspect its own
	// console and verify that a spawned child console process stays windowless.
	if os.Getenv(gitConsoleProbe) == "1" {
		if len(os.Args) == 2 && os.Args[1] == "console-probe-child" {
			fmt.Print(gitWindowsConsoleState())
			os.Exit(0)
		}
		if len(os.Args) == 2 && os.Args[1] == "console-probe" {
			selfState := gitWindowsConsoleState()
			exe, err := os.Executable()
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			childOut, err := exec.Command(exe, "console-probe-child").CombinedOutput()
			if err != nil {
				fmt.Fprintf(os.Stderr, "launch child probe: %v (%s)\n", err, childOut)
				os.Exit(1)
			}
			childState := strings.TrimSpace(string(childOut))
			if selfState != "windowless" || childState != "windowless" {
				fmt.Fprintf(os.Stderr, "expected windowless git and child, got self=%q child=%q\n", selfState, childState)
				os.Exit(1)
			}
			fmt.Fprintln(os.Stdout, "console probe ok")
			os.Exit(0)
		}
	}
	os.Exit(m.Run())
}

func gitWindowsConsoleState() string {
	kernel := syscall.NewLazyDLL("kernel32.dll")
	window, _, _ := kernel.NewProc("GetConsoleWindow").Call()
	if window != 0 {
		return "has a console window"
	}
	var pids [64]uint32
	count, _, _ := kernel.NewProc("GetConsoleProcessList").Call(
		uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)),
	)
	parent, _ := strconv.ParseUint(os.Getenv(gitConsoleProbeParent), 10, 32)
	if count > uintptr(len(pids)) || slices.Contains(pids[:count], uint32(parent)) {
		return "inherited the parent console"
	}
	return "windowless"
}

func TestRunGitWithoutConsole(t *testing.T) {
	dir := t.TempDir()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	probe, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "git.exe"), probe, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv(gitConsoleProbe, "1")
	t.Setenv(gitConsoleProbeParent, strconv.Itoa(os.Getpid()))

	out, err := runGit(context.Background(), dir, "console-probe")
	if err != nil {
		t.Fatal(err)
	}
	if out != "console probe ok\n" {
		t.Fatalf("unexpected git subprocess output: %q", out)
	}
}
