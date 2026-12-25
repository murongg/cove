package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type fakeFileInfo struct {
	os.FileInfo
	dir  bool
	mode os.FileMode
}

func (f fakeFileInfo) IsDir() bool       { return f.dir }
func (f fakeFileInfo) Mode() os.FileMode { return f.mode }
func (f fakeFileInfo) Name() string      { return "code" }
func (f fakeFileInfo) Size() int64       { return 1 }

func stubEditorDeps(t *testing.T) {
	t.Helper()
	origGOOS := editorGOOS
	origLookPath := editorLookPath
	origStart := editorStartCommand
	origRun := editorRunCommand
	origStat := editorStatFile
	origHome := editorHomeDir
	t.Cleanup(func() {
		editorGOOS = origGOOS
		editorLookPath = origLookPath
		editorStartCommand = origStart
		editorRunCommand = origRun
		editorStatFile = origStat
		editorHomeDir = origHome
	})
}

func TestVSCodeTitlesMatchFolder(t *testing.T) {
	cases := []struct {
		name   string
		titles []string
		target string
		want   bool
	}{
		{
			name:   "exact single-segment title",
			titles: []string{"alpha-wt"},
			target: "/tmp/worktrees/alpha-wt",
			want:   true,
		},
		{
			name:   "file and folder title with em dash",
			titles: []string{"main.go — alpha-wt", "other-wt"},
			target: "/tmp/worktrees/alpha-wt/",
			want:   true,
		},
		{
			name:   "file folder and profile title",
			titles: []string{"README.md — alpha-wt — Work"},
			target: "/tmp/worktrees/alpha-wt",
			want:   true,
		},
		{
			name:   "file name matches target but workspace is different",
			titles: []string{"alpha-wt — beta-wt"},
			target: "/tmp/worktrees/alpha-wt",
			want:   false,
		},
		{
			name:   "partial substring does not match",
			titles: []string{"alpha-wt-2"},
			target: "/tmp/worktrees/alpha-wt",
			want:   false,
		},
		{
			name:   "empty titles",
			titles: nil,
			target: "/tmp/worktrees/alpha-wt",
			want:   false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := vsCodeTitlesMatchFolder(tc.titles, tc.target); got != tc.want {
				t.Fatalf("vsCodeTitlesMatchFolder(%v, %q) = %v, want %v", tc.titles, tc.target, got, tc.want)
			}
		})
	}
}

func TestOpenInEditorWithOptionsVSCodeNativeTab(t *testing.T) {
	t.Run("opens new native tab and reuses it when VS Code window exists", func(t *testing.T) {
		stubEditorDeps(t)
		editorGOOS = func() string { return "darwin" }
		editorLookPath = func(file string) (string, error) {
			if file == "code" {
				return "/usr/local/bin/code", nil
			}
			return "", errors.New("not found")
		}

		var runCalls int
		editorRunCommand = func(_ context.Context, bin string, args ...string) ([]byte, error) {
			if bin != "osascript" {
				t.Fatalf("unexpected run command %q %v", bin, args)
			}
			runCalls++
			switch runCalls {
			case 1:
				return []byte("TITLES\nmain.go — wt-a\n"), nil
			case 2:
				return []byte("TAB_CREATED\n"), nil
			default:
				t.Fatalf("unexpected extra osascript call %d", runCalls)
				return nil, nil
			}
		}

		var started [][]string
		editorStartCommand = func(bin string, args ...string) error {
			started = append(started, append([]string{bin}, args...))
			return nil
		}

		notice, err := OpenInEditorWithOptions(0, "/tmp/wt-b", EditorOptions{NativeWindowTab: true})
		if err != nil {
			t.Fatalf("OpenInEditorWithOptions error: %v", err)
		}
		if notice != EditorNoticeNone {
			t.Fatalf("notice = %q, want empty", notice)
		}
		if runCalls != 2 {
			t.Fatalf("osascript calls = %d, want 2", runCalls)
		}
		want := [][]string{{"/usr/local/bin/code", "--reuse-window", "/tmp/wt-b"}}
		if !reflect.DeepEqual(started, want) {
			t.Fatalf("started = %v, want %v", started, want)
		}
	})

	t.Run("opens regular window when no VS Code window is open", func(t *testing.T) {
		stubEditorDeps(t)
		editorGOOS = func() string { return "darwin" }
		editorLookPath = func(file string) (string, error) {
			if file == "code" {
				return "/usr/local/bin/code", nil
			}
			return "", errors.New("not found")
		}
		editorRunCommand = func(_ context.Context, bin string, _ ...string) ([]byte, error) {
			if bin != "osascript" {
				t.Fatalf("unexpected run command %q", bin)
			}
			return []byte("NO_WINDOW\n"), nil
		}
		var started [][]string
		editorStartCommand = func(bin string, args ...string) error {
			started = append(started, append([]string{bin}, args...))
			return nil
		}

		notice, err := OpenInEditorWithOptions(0, "/tmp/wt-a", EditorOptions{NativeWindowTab: true})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if notice != EditorNoticeNone {
			t.Fatalf("notice = %q, want empty", notice)
		}
		want := [][]string{{"/usr/local/bin/code", "/tmp/wt-a"}}
		if !reflect.DeepEqual(started, want) {
			t.Fatalf("started = %v, want %v", started, want)
		}
	})

	t.Run("focuses existing tab without creating blank tab when folder already open", func(t *testing.T) {
		stubEditorDeps(t)
		editorGOOS = func() string { return "darwin" }
		editorLookPath = func(file string) (string, error) {
			if file == "code" {
				return "/usr/local/bin/code", nil
			}
			return "", errors.New("not found")
		}
		var runCalls int
		editorRunCommand = func(_ context.Context, _ string, _ ...string) ([]byte, error) {
			runCalls++
			return []byte("TITLES\neditor.go — wt-a\nwt-b\n"), nil
		}
		var started [][]string
		editorStartCommand = func(bin string, args ...string) error {
			started = append(started, append([]string{bin}, args...))
			return nil
		}

		notice, err := OpenInEditorWithOptions(0, "/tmp/wt-a", EditorOptions{NativeWindowTab: true})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if notice != EditorNoticeNone {
			t.Fatalf("notice = %q, want empty", notice)
		}
		if runCalls != 1 {
			t.Fatalf("expected only inspection osascript call, got %d", runCalls)
		}
		want := [][]string{{"/usr/local/bin/code", "/tmp/wt-a"}}
		if !reflect.DeepEqual(started, want) {
			t.Fatalf("started = %v, want %v", started, want)
		}
	})

	t.Run("falls back with notice when VS Code window.nativeTabs is disabled", func(t *testing.T) {
		stubEditorDeps(t)
		editorGOOS = func() string { return "darwin" }
		editorLookPath = func(file string) (string, error) {
			if file == "code" {
				return "/usr/local/bin/code", nil
			}
			return "", errors.New("not found")
		}
		var runCalls int
		editorRunCommand = func(_ context.Context, _ string, _ ...string) ([]byte, error) {
			runCalls++
			if runCalls == 1 {
				return []byte("TITLES\nwt-a\n"), nil
			}
			return []byte("NO_NATIVE_TABS\n"), nil
		}
		var started [][]string
		editorStartCommand = func(bin string, args ...string) error {
			started = append(started, append([]string{bin}, args...))
			return nil
		}

		notice, err := OpenInEditorWithOptions(0, "/tmp/wt-b", EditorOptions{NativeWindowTab: true})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if notice != EditorNoticeNativeTabsDisabled {
			t.Fatalf("notice = %q, want %q", notice, EditorNoticeNativeTabsDisabled)
		}
		want := [][]string{{"/usr/local/bin/code", "/tmp/wt-b"}}
		if !reflect.DeepEqual(started, want) {
			t.Fatalf("started = %v, want %v", started, want)
		}
	})

	t.Run("falls back with permission notice when Accessibility or Automation is denied", func(t *testing.T) {
		stubEditorDeps(t)
		editorGOOS = func() string { return "darwin" }
		editorLookPath = func(file string) (string, error) {
			if file == "code" {
				return "/usr/local/bin/code", nil
			}
			return "", errors.New("not found")
		}
		editorRunCommand = func(_ context.Context, _ string, _ ...string) ([]byte, error) {
			return []byte("execution error: System Events got an error: Cove is not allowed assistive access. (-1719)"), errors.New("exit status 1")
		}
		var started [][]string
		editorStartCommand = func(bin string, args ...string) error {
			started = append(started, append([]string{bin}, args...))
			return nil
		}

		notice, err := OpenInEditorWithOptions(0, "/tmp/wt-b", EditorOptions{NativeWindowTab: true})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if notice != EditorNoticeNativeTabsPermission {
			t.Fatalf("notice = %q, want %q", notice, EditorNoticeNativeTabsPermission)
		}
		want := [][]string{{"/usr/local/bin/code", "/tmp/wt-b"}}
		if !reflect.DeepEqual(started, want) {
			t.Fatalf("started = %v, want %v", started, want)
		}
	})

	t.Run("uses bundled VS Code CLI when code is not in PATH", func(t *testing.T) {
		stubEditorDeps(t)
		editorGOOS = func() string { return "darwin" }
		editorLookPath = func(string) (string, error) { return "", errors.New("not found") }
		bundled := "/Applications/Visual Studio Code.app/Contents/Resources/app/bin/code"
		editorStatFile = func(p string) (os.FileInfo, error) {
			if p == bundled {
				return fakeFileInfo{mode: 0o755}, nil
			}
			return nil, os.ErrNotExist
		}
		editorHomeDir = func() (string, error) { return "/Users/tester", nil }

		var runCalls int
		editorRunCommand = func(_ context.Context, _ string, _ ...string) ([]byte, error) {
			runCalls++
			if runCalls == 1 {
				return []byte("TITLES\nwt-a\n"), nil
			}
			return []byte("TAB_CREATED\n"), nil
		}
		var started [][]string
		editorStartCommand = func(bin string, args ...string) error {
			started = append(started, append([]string{bin}, args...))
			return nil
		}

		notice, err := OpenInEditorWithOptions(0, "/tmp/wt-b", EditorOptions{NativeWindowTab: true})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if notice != EditorNoticeNone {
			t.Fatalf("notice = %q, want empty", notice)
		}
		want := [][]string{{bundled, "--reuse-window", "/tmp/wt-b"}}
		if !reflect.DeepEqual(started, want) {
			t.Fatalf("started = %v, want %v", started, want)
		}
	})

	t.Run("ignores NativeWindowTab for non-VS Code editors and non-darwin", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			goos      string
			editorIdx int
			wantBin   string
		}{
			{name: "cursor on darwin", goos: "darwin", editorIdx: 1, wantBin: "/usr/local/bin/cursor"},
			{name: "vscode on linux", goos: "linux", editorIdx: 0, wantBin: "/usr/local/bin/code"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				stubEditorDeps(t)
				editorGOOS = func() string { return tc.goos }
				editorLookPath = func(file string) (string, error) {
					return "/usr/local/bin/" + file, nil
				}
				editorRunCommand = func(_ context.Context, bin string, _ ...string) ([]byte, error) {
					t.Fatalf("osascript should not run for %s (got %q)", tc.name, bin)
					return nil, nil
				}
				var started [][]string
				editorStartCommand = func(bin string, args ...string) error {
					started = append(started, append([]string{bin}, args...))
					return nil
				}

				notice, err := OpenInEditorWithOptions(tc.editorIdx, "/tmp/wt-b", EditorOptions{NativeWindowTab: true})
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if notice != EditorNoticeNone {
					t.Fatalf("notice = %q, want empty", notice)
				}
				want := [][]string{{tc.wantBin, "/tmp/wt-b"}}
				if !reflect.DeepEqual(started, want) {
					t.Fatalf("started = %v, want %v", started, want)
				}
			})
		}
	})

	t.Run("expands home path before matching and opening", func(t *testing.T) {
		stubEditorDeps(t)
		editorGOOS = func() string { return "darwin" }
		editorLookPath = func(file string) (string, error) {
			return "/usr/local/bin/" + file, nil
		}
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			t.Skip("no home dir")
		}
		var runCalls int
		editorRunCommand = func(_ context.Context, _ string, _ ...string) ([]byte, error) {
			runCalls++
			if runCalls == 1 {
				return []byte("TITLES\nwt-a\n"), nil
			}
			return []byte("TAB_CREATED\n"), nil
		}
		var started [][]string
		editorStartCommand = func(bin string, args ...string) error {
			started = append(started, append([]string{bin}, args...))
			return nil
		}

		if _, err := OpenInEditorWithOptions(0, "~/worktrees/wt-b", EditorOptions{NativeWindowTab: true}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		wantPath := filepath.Join(home, "worktrees", "wt-b")
		if len(started) != 1 || len(started[0]) != 3 || started[0][2] != wantPath {
			t.Fatalf("started = %v, want path %q", started, wantPath)
		}
	})

	t.Run("classifies AppleScript permission errors", func(t *testing.T) {
		for _, sample := range []string{
			"System Events got an error: Cove is not allowed assistive access. (-1719)",
			"“System Events”遇到一个错误：Cove 不允许辅助访问。 (-1719)",
			"Not authorized to send Apple events to System Events. (-1743)",
			"osascript is not allowed to send keystrokes. (-25211)",
		} {
			if !isMacOSAutomationPermissionError(sample, errors.New("exit status 1")) {
				t.Fatalf("expected permission classification for %q", sample)
			}
		}
		for _, sample := range []string{
			"System Events got an error: Can't get window 1. Invalid index. (-1719)",
			"“System Events”遇到一个错误：不能获得“window 1”。无效的索引。 (-1719)",
		} {
			if isMacOSAutomationPermissionError(sample, errors.New("exit status 1")) {
				t.Fatalf("did not expect permission classification for index error %q", sample)
			}
		}
		if isMacOSAutomationPermissionError("NO_WINDOW", nil) {
			t.Fatalf("did not expect permission error for normal output")
		}
		if !strings.Contains(vsCodeInspectWindowsScript, "com.microsoft.VSCode") ||
			!strings.Contains(vsCodeNewWindowTabScript, "com.microsoft.VSCode") {
			t.Fatalf("scripts should target VS Code by bundle identifier")
		}
	})
}
