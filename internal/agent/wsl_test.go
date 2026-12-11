package agent

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const mockWSL = `C:\Windows\System32\wsl.exe`

const mockWSLProbe = "shell startup output\ncove-wsl\x00Mock Linux\x00/usr/bin:/home/mock/nvm/bin\x00/home/mock/nvm/bin/codex\x00/home/mock/.local/bin/claude\x00"

func TestDetectCLIsFallsBackToWSL(t *testing.T) {
	for _, nativeCodex := range []bool{false, true} {
		status := detectCLIs(func(bin string) (string, error) {
			if bin == "codex" && nativeCodex {
				return `C:\mock\codex.exe`, nil
			}
			return "", errors.New("not installed")
		}, func() map[Provider]CLIStatus {
			return parseWSLCLIs(mockWSL, mockWSLProbe)
		})
		claude := status[ProviderClaude]
		if !claude.Installed || !claude.InWSL() || claude.Path != "/home/mock/.local/bin/claude" {
			t.Fatalf("Claude = %+v", claude)
		}
		codex := status[ProviderCodex]
		if !codex.Installed || codex.InWSL() == nativeCodex {
			t.Fatalf("Codex = %+v, native installed = %t", codex, nativeCodex)
		}
		if status[ProviderAntigravity].Installed {
			t.Fatal("WSL discovery enabled an unrelated provider")
		}
	}
}

func TestParseWSLCLIsIgnoresShellAliasesAndIncompleteOutput(t *testing.T) {
	for _, output := range []string{
		"WSL has no default distribution",
		"cove-wsl\x00Mock Linux\x00/usr/bin\x00/usr/bin/codex",
		"cove-wsl\x00Mock Linux\x00/usr/bin\x00codex is an alias\x00claude\x00",
	} {
		if got := parseWSLCLIs(mockWSL, output); len(got) != 0 {
			t.Fatalf("accepted invalid discovery output %q: %v", output, got)
		}
	}
}

func TestWSLInteractiveCommand(t *testing.T) {
	status := parseWSLCLIs(mockWSL, mockWSLProbe)
	for _, p := range []Provider{ProviderCodex, ProviderClaude} {
		t.Run(string(p), func(t *testing.T) {
			req := RunRequest{Provider: p, WorktreePath: `\\wsl.localhost\Mock Linux\home\mock\my project`, SessionID: "mock-session"}
			spec, err := status[p].BuildInteractiveCommand(req)
			if err != nil {
				t.Fatal(err)
			}
			prefix := []string{mockWSL, "--distribution", "Mock Linux", "--cd", "/home/mock/my project", "--exec", "/usr/bin/env", "PATH=/usr/bin:/home/mock/nvm/bin", status[p].Path}
			if len(spec.Command) <= len(prefix) || !reflect.DeepEqual(spec.Command[:len(prefix)], prefix) {
				t.Fatalf("command = %q, want prefix %q", spec.Command, prefix)
			}
			args := spec.Command[len(prefix):]
			if !slices.Contains(args, "mock-session") || slices.Contains(args, req.WorktreePath) || !strings.Contains(spec.Display, string(p)) {
				t.Fatalf("command = %q, display = %q", spec.Command, spec.Display)
			}
		})
	}
}

func TestWSLRunRequestUsesLinuxPaths(t *testing.T) {
	status := parseWSLCLIs(mockWSL, mockWSLProbe)[ProviderCodex]
	const worktree = `\\wsl$\Mock Linux\home\mock\sample repo`
	const attachment = worktree + `\sample image.png`
	req := RunRequest{
		Provider: ProviderCodex, WorktreePath: worktree,
		Images: []string{attachment}, AddDirs: []string{worktree + `\other`},
		Prompt: "Inspect the example.\n\n[Attached image: " + attachment + "]",
	}
	linux, err := status.wsl.linuxRequest(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	const linuxRepo = "/home/mock/sample repo"
	if linux.WorktreePath != linuxRepo || linux.Images[0] != linuxRepo+"/sample image.png" || linux.AddDirs[0] != linuxRepo+"/other" || !strings.Contains(linux.Prompt, "[Attached image: "+linux.Images[0]+"]") {
		t.Fatalf("Linux request = %+v", linux)
	}
	if req.Images[0] != attachment {
		t.Fatalf("request mutated: %+v", req)
	}
	if _, err := status.wsl.workDir(`\\wsl.localhost\Other Linux\home\sample`); err == nil {
		t.Fatal("accepted a worktree in a different distribution")
	}
}

func TestWSLProbeLoadsUserShellPATH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the synthetic WSL launcher is a POSIX script")
	}
	root := t.TempDir()
	launcher := writeWSLTestScript(t, filepath.Join(root, "wsl"), `shift 3; exec "$@"`)
	shell := writeWSLTestScript(t, filepath.Join(root, "shell"), `export PATH="$MOCK_WSL_BIN:/usr/bin:/bin"; exec /bin/sh -c "$2"`)
	bin := writeWSLTestScript(t, filepath.Join(root, "codex"), `exit 0`)
	t.Setenv("MOCK_WSL_BIN", root)
	t.Setenv("WSL_DISTRO_NAME", "Mock Linux")
	t.Setenv("SHELL", shell)
	t.Setenv("HOME", root)
	status := probeWSLCLIs(t.Context(), launcher)[ProviderCodex]
	if status.Path != bin || status.wsl == nil || !strings.HasPrefix(status.wsl.pathEnv, root+":") {
		t.Fatalf("Codex = %+v", status)
	}
}

func TestWSLWindowsPathsUseDistroMounts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the synthetic WSL launcher is a POSIX script")
	}
	root := t.TempDir()
	launcher := writeWSLTestScript(t, filepath.Join(root, "wsl"), `shift 5; exec "$@"`)
	writeWSLTestScript(t, filepath.Join(root, "wslpath"), `
[ "$1 $2" = '-a -u' ] || exit 1
case "$3" in
  'C:\mock repo') printf '%s\n' '/vol/c/mock repo' ;;
  'D:\image.png') printf '%s\n' '/vol/d/image.png' ;;
  *) exit 1 ;;
esac`)
	wsl := wslCLI{launcher: launcher, distro: "Mock Linux", pathEnv: root + ":/usr/bin:/bin"}
	got, err := wsl.linuxPaths(t.Context(), []string{`C:\mock repo`, `/home/mock/other`, `D:\image.png`})
	want := []string{"/vol/c/mock repo", "/home/mock/other", "/vol/d/image.png"}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("paths = %q, %v, want %q", got, err, want)
	}
}

func TestWSLStreamsAgentTurn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the synthetic WSL launcher is a POSIX script")
	}
	worktree := t.TempDir()
	t.Setenv("MOCK_WSL_WORKTREE", worktree)
	launcher := writeWSLTestScript(t, filepath.Join(worktree, "wsl"), `
[ "$1" = --distribution ] && [ "$2" = 'Mock Linux' ] && [ "$3" = --cd ] && [ "$4" = "$MOCK_WSL_WORKTREE" ] && [ "$5" = --exec ] || exit 1
shift 5
exec "$@"`)
	for _, fixture := range []struct {
		provider Provider
		script   string
	}{
		{ProviderCodex, `
[ "$1 $2" = 'app-server --stdio' ] || exit 1
IFS= read -r initialize && printf '%s\n' '{"id":1,"result":{}}'
IFS= read -r initialized && IFS= read -r thread
case "$thread" in *'"cwd":"'"$MOCK_WSL_WORKTREE"'"'*) ;; *) exit 1 ;; esac
printf '%s\n' '{"id":2,"result":{"thread":{"id":"mock-session"}}}'
IFS= read -r turn
case "$turn" in *'"text":"Mock prompt"'*) ;; *) exit 1 ;; esac
printf '%s\n' '{"id":3,"result":{"turn":{"id":"mock-turn"}}}' '{"method":"turn/completed","params":{"turn":{"id":"mock-turn","status":"completed"}}}'
IFS= read -r unused || :`},
		{ProviderClaude, `
[ "$1 $2 $3" = '-p --input-format stream-json' ] || exit 1
IFS= read -r user
case "$user" in *'Mock prompt'*) ;; *) exit 1 ;; esac
printf '%s\n' '{"type":"result","subtype":"success","session_id":"mock-session","result":"Mock result"}'`},
	} {
		t.Run(string(fixture.provider), func(t *testing.T) {
			cli := CLIStatus{Provider: fixture.provider, Installed: true,
				Path: writeWSLTestScript(t, filepath.Join(worktree, string(fixture.provider)), fixture.script),
				wsl:  &wslCLI{launcher: launcher, distro: "Mock Linux", pathEnv: "/usr/bin:/bin"},
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var complete, session atomic.Bool
			handle, err := cli.startWSL(ctx, RunRequest{Provider: fixture.provider, WorktreePath: worktree, Prompt: "Mock prompt"}, func(event Event) {
				switch event.Kind {
				case EventError:
					t.Errorf("agent turn failed: %s", event.Err)
				case EventTurnCompleted:
					complete.Store(true)
				case EventSession:
					if event.SessionID == "mock-session" {
						session.Store(true)
					}
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			<-handle.Done()
			if !complete.Load() || !session.Load() {
				t.Fatalf("turn complete = %t, session detected = %t", complete.Load(), session.Load())
			}
		})
	}
}

func TestWSLDoesNotUseWindowsUpdatePlan(t *testing.T) {
	cli := parseWSLCLIs(mockWSL, mockWSLProbe)[ProviderCodex]
	u := &CLIUpdater{
		LookPath: func(string) (string, error) { return `C:\mock\npm.cmd`, nil },
		ProbeVersionFn: func(context.Context, Provider, string) (string, error) {
			t.Fatal("WSL executable passed to native version probe")
			return "", nil
		},
		HTTPClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			t.Fatal("WSL installation checked against native updater")
			return nil, nil
		})},
	}
	if info := u.CheckProvider(t.Context(), cli); info.UpdatePlan.Command != "" || info.UpdateAvailable {
		t.Fatalf("unexpected update for WSL: %+v", info)
	}
}

func writeWSLTestScript(t *testing.T, path, body string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}
