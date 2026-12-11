package main

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCoveServeBinaryCLI(t *testing.T) {
	binPath := filepath.Join(t.TempDir(), "cove-serve")
	if runtime.GOOS == "windows" {
		binPath += ".exe"
	}
	build := exec.Command("go", "build", "-ldflags", "-X main.version=v1.2.3-test", "-o", binPath, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build cmd/cove-serve: %v\n%s", err, out)
	}

	verOut, err := exec.Command(binPath, "--version").CombinedOutput()
	if err != nil {
		t.Fatalf("--version failed: %v\n%s", err, verOut)
	}
	if strings.TrimSpace(string(verOut)) != "cove-serve v1.2.3-test" {
		t.Fatalf("unexpected --version output: %q", string(verOut))
	}

	for _, args := range [][]string{
		{"--print-launchd", "--addr", "127.0.0.1:9420", "--host-name", "HeadlessBox"},
		{"serve", "--print-launchd", "--addr", "127.0.0.1:9420", "--host-name", "HeadlessBox"},
	} {
		out, err := exec.Command(binPath, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v failed: %v\n%s", args, err, out)
		}
		text := string(out)
		for _, want := range []string{"dev.cove.serve", "127.0.0.1:9420", "HeadlessBox"} {
			if !strings.Contains(text, want) {
				t.Fatalf("%v output missing %q:\n%s", args, want, text)
			}
		}
	}

	relayHelpOut, err := exec.Command(binPath, "relay", "--help").CombinedOutput()
	if err != nil {
		t.Fatalf("relay --help failed: %v\n%s", err, relayHelpOut)
	}
	for _, want := range []string{"-addr", "-public-url", "-secret"} {
		if !strings.Contains(string(relayHelpOut), want) {
			t.Fatalf("relay --help missing %q:\n%s", want, string(relayHelpOut))
		}
	}
}

func TestCoveServeHasNoGUIDependencies(t *testing.T) {
	out, err := exec.Command("go", "list", "-f", `{{join .Deps "\n"}}`, ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list deps: %v\n%s", err, out)
	}
	for _, dep := range strings.Split(string(out), "\n") {
		dep = strings.TrimSpace(dep)
		if dep == "cove/internal/ui" || dep == "cove/internal/components" || dep == "github.com/egoist/mygo" || dep == "github.com/egoist/mygo/ui" {
			t.Fatalf("cmd/cove-serve must not depend on GUI package %q", dep)
		}
	}
}
