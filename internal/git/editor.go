package git

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"cove/internal/process"
)

// EditorOptions customizes how OpenInEditorWithOptions launches an external editor.
type EditorOptions struct {
	// NativeWindowTab opens a VS Code worktree in a new native macOS window tab
	// when a VS Code window is already open, keeping existing workspaces open.
	// Ignored for non-VS Code editors and non-macOS platforms.
	NativeWindowTab bool
}

// EditorOpenNotice identifies a non-fatal fallback notice returned alongside a
// successful editor launch.
type EditorOpenNotice string

const (
	EditorNoticeNone                 EditorOpenNotice = ""
	EditorNoticeNativeTabsDisabled   EditorOpenNotice = "native-tabs-disabled"
	EditorNoticeNativeTabsPermission EditorOpenNotice = "native-tabs-permission"
)

var (
	vsCodeNativeTabMu sync.Mutex

	editorGOOS         = func() string { return runtime.GOOS }
	editorLookPath     = exec.LookPath
	editorStatFile     = os.Stat
	editorHomeDir      = os.UserHomeDir
	editorStartCommand = func(bin string, args ...string) error {
		cmd := exec.Command(bin, args...)
		process.HideConsoleWindow(cmd)
		return startDetached(cmd)
	}
	editorRunCommand = func(ctx context.Context, bin string, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, bin, args...)
		process.HideConsoleWindow(cmd)
		return cmd.CombinedOutput()
	}
)

// OpenInEditor opens path in VS Code (0), Cursor (1), or Zed (2).
func OpenInEditor(editorIdx int, path string) error {
	return OpenFileInEditor(editorIdx, path, 0, 0)
}

// OpenInEditorWithOptions opens a worktree/folder path in VS Code (0), Cursor (1),
// or Zed (2), honoring platform-specific editor options such as macOS native
// VS Code window tabs.
func OpenInEditorWithOptions(editorIdx int, path string, opts EditorOptions) (EditorOpenNotice, error) {
	if opts.NativeWindowTab && editorIdx == 0 && editorGOOS() == "darwin" {
		return openVSCodeNativeTab(expandHome(path))
	}
	return EditorNoticeNone, OpenFileInEditor(editorIdx, path, 0, 0)
}

// OpenFileInEditor opens path in VS Code (0), Cursor (1), or Zed (2), jumping
// directly to line/col when line > 0.
func OpenFileInEditor(editorIdx int, path string, line, col int) error {
	target := expandHome(path)
	var cli, appName string
	switch editorIdx {
	case 1:
		cli, appName = "cursor", "Cursor"
	case 2:
		cli, appName = "zed", "Zed"
	default:
		cli, appName = "code", "Visual Studio Code"
	}
	var args []string
	if line > 0 {
		loc := fmt.Sprintf("%s:%d", target, line)
		if col > 0 {
			loc = fmt.Sprintf("%s:%d:%d", target, line, col)
		}
		if editorIdx == 2 {
			args = []string{loc}
		} else {
			args = []string{"--goto", loc}
		}
	} else {
		args = []string{target}
	}
	if bin, err := editorLookPath(cli); err == nil {
		return editorStartCommand(bin, args...)
	}
	if editorGOOS() == "windows" {
		for _, ext := range []string{".cmd", ".exe"} {
			if bin, err := editorLookPath(cli + ext); err == nil {
				return editorStartCommand(bin, args...)
			}
		}
	}
	if editorGOOS() == "darwin" {
		return editorStartCommand("open", "-a", appName, target)
	}
	return fmt.Errorf("editor CLI %q not found in PATH", cli)
}

func startDetached(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func findVSCodeCLI() (string, bool) {
	if bin, err := editorLookPath("code"); err == nil && strings.TrimSpace(bin) != "" {
		return bin, true
	}
	if editorGOOS() != "darwin" {
		return "", false
	}
	candidates := []string{
		"/Applications/Visual Studio Code.app/Contents/Resources/app/bin/code",
	}
	if home, err := editorHomeDir(); err == nil && home != "" {
		candidates = append(candidates, filepath.Join(home, "Applications", "Visual Studio Code.app", "Contents", "Resources", "app", "bin", "code"))
	}
	for _, p := range candidates {
		fi, err := editorStatFile(p)
		if err == nil && fi != nil && !fi.IsDir() && fi.Mode().Perm()&0o111 != 0 {
			return p, true
		}
	}
	return "", false
}

// openVSCodeNativeTab opens target in a new native macOS window tab inside an
// existing VS Code window when one is open, preserving existing workspaces.
// When no VS Code window is open, or if macOS automation/native tabs are
// unavailable, it falls back to launching VS Code normally.
func openVSCodeNativeTab(target string) (EditorOpenNotice, error) {
	// Serialize native tab launches so rapid clicks do not race Window -> New Tab
	// with code --reuse-window on the same newly opened blank tab.
	vsCodeNativeTabMu.Lock()
	defer vsCodeNativeTabMu.Unlock()

	codeBin, hasCLI := findVSCodeCLI()
	fallbackOpen := func(notice EditorOpenNotice) (EditorOpenNotice, error) {
		if hasCLI {
			return notice, editorStartCommand(codeBin, target)
		}
		return notice, editorStartCommand("open", "-a", "Visual Studio Code", target)
	}
	if !hasCLI {
		return fallbackOpen(EditorNoticeNone)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()

	// Step 1: inspect open VS Code windows/tabs without disturbing focus if none exist.
	out, err := editorRunCommand(ctx, "osascript", "-e", vsCodeInspectWindowsScript)
	outStr := strings.TrimSpace(string(out))
	if err != nil {
		if isMacOSAutomationPermissionError(outStr, err) {
			return fallbackOpen(EditorNoticeNativeTabsPermission)
		}
		return fallbackOpen(EditorNoticeNone)
	}
	if outStr == "" || outStr == "NO_WINDOW" {
		return fallbackOpen(EditorNoticeNone)
	}
	if strings.HasPrefix(outStr, "TITLES") {
		var titles []string
		for line := range strings.SplitSeq(outStr, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || line == "TITLES" {
				continue
			}
			titles = append(titles, line)
		}
		if vsCodeTitlesMatchFolder(titles, target) {
			// Avoid spawning an orphaned empty tab when VS Code already has this
			// worktree open; normal code <target> focuses the existing tab directly.
			return fallbackOpen(EditorNoticeNone)
		}
	}

	// Step 2: create a new native window tab via VS Code's Window -> New Tab menu
	// (which invokes Electron's addTabbedWindow regardless of macOS global tab prefs).
	out, err = editorRunCommand(ctx, "osascript", "-e", vsCodeNewWindowTabScript)
	outStr = strings.TrimSpace(string(out))
	if err != nil {
		if isMacOSAutomationPermissionError(outStr, err) {
			return fallbackOpen(EditorNoticeNativeTabsPermission)
		}
		return fallbackOpen(EditorNoticeNone)
	}
	switch outStr {
	case "TAB_CREATED", "WINDOW_CREATED":
		return EditorNoticeNone, editorStartCommand(codeBin, "--reuse-window", target)
	case "NO_NATIVE_TABS":
		return fallbackOpen(EditorNoticeNativeTabsDisabled)
	default:
		return fallbackOpen(EditorNoticeNone)
	}
}

// vsCodeTitlesMatchFolder reports whether any live VS Code tab/window title
// already displays the target folder basename. On macOS with native titlebars,
// VS Code formats titles as "${activeEditorShort} — ${rootName}..." (or just
// "${rootName}" when no editor is focused), so multi-segment titles skip the
// leading active-file segment to avoid false matches on filenames.
func vsCodeTitlesMatchFolder(titles []string, target string) bool {
	base := filepath.Base(filepath.Clean(target))
	if base == "" || base == "." || base == string(filepath.Separator) {
		return false
	}
	for _, title := range titles {
		title = strings.TrimSpace(title)
		if title == "" {
			continue
		}
		var parts []string
		switch {
		case strings.Contains(title, " — "):
			parts = strings.Split(title, " — ")
		case strings.Contains(title, " - "):
			parts = strings.Split(title, " - ")
		default:
			parts = []string{title}
		}
		if len(parts) == 1 {
			if strings.TrimSpace(parts[0]) == base {
				return true
			}
			continue
		}
		for _, part := range parts[1:] {
			if strings.TrimSpace(part) == base {
				return true
			}
		}
	}
	return false
}

func isMacOSAutomationPermissionError(output string, err error) bool {
	if err == nil {
		return false
	}
	combined := strings.ToLower(output + " " + err.Error())
	// -1743 (errAEEventNotPermitted) and -25211 (assistive access disabled) are
	// unambiguous macOS Automation / Accessibility denial codes across locales.
	for _, marker := range []string{
		"not allowed assistive access",
		"not authorized to send apple events",
		"assistive",
		"不允许辅助访问",
		"无权将 apple 事件发送",
		"(-1743)",
		"(-25211)",
	} {
		if strings.Contains(combined, marker) {
			return true
		}
	}
	// -1719 is shared between assistive-access denial and generic invalid-index
	// errors when a window closes mid-script; only treat it as permission denial
	// when it is not an index error.
	if strings.Contains(combined, "(-1719)") &&
		!strings.Contains(combined, "invalid index") &&
		!strings.Contains(combined, "无效的索引") {
		return true
	}
	return false
}

// vsCodeInspectWindowsScript checks whether Visual Studio Code has any
// non-minimized open window and collects all live window/tab titles.
const vsCodeInspectWindowsScript = `
tell application "System Events"
	set procs to (every application process whose bundle identifier is "com.microsoft.VSCode")
	if (count of procs) is 0 then
		return "NO_WINDOW"
	end if
	set p to item 1 of procs
	set titles to {}
	set hasOpenWindow to false
	repeat with w in windows of p
		set isMin to false
		try
			set isMin to (value of attribute "AXMinimized" of w) as boolean
		end try
		if not isMin then
			set hasOpenWindow to true
			set addedTabs to false
			try
				if (count of tab groups of w) > 0 then
					repeat with rb in radio buttons of tab group 1 of w
						try
							set end of titles to (name of rb as string)
							set addedTabs to true
						end try
					end repeat
				end if
			end try
			if not addedTabs then
				try
					set end of titles to (name of w as string)
				end try
			end if
		end if
	end repeat
	if not hasOpenWindow then
		return "NO_WINDOW"
	end if
	set out to "TITLES"
	repeat with t in titles
		set out to out & linefeed & t
	end repeat
	return out
end tell
`

// vsCodeNewWindowTabScript activates Visual Studio Code, triggers Window -> New Tab
// so Electron attaches a new native tab via addTabbedWindow, and waits until the
// new tab is attached and ready to receive code --reuse-window.
const vsCodeNewWindowTabScript = `
tell application id "com.microsoft.VSCode" to activate
tell application "System Events"
	set procs to (every application process whose bundle identifier is "com.microsoft.VSCode")
	if (count of procs) is 0 then
		return "NO_WINDOW"
	end if
	set p to item 1 of procs
	repeat 20 times
		if frontmost of p then exit repeat
		delay 0.05
	end repeat
	if (count of windows of p) is 0 then
		return "NO_WINDOW"
	end if

	set beforeTabCount to 1
	try
		if (count of tab groups of window 1 of p) > 0 then
			set beforeTabCount to count of radio buttons of tab group 1 of window 1 of p
		end if
	end try
	set beforeWinCount to count of windows of p

	set mb to menu bar 1 of p
	set wMenu to missing value
	set winMenuNames to {"Window", "窗口", "視窗", "ウィンドウ", "윈도우", "Ventana", "Fenêtre", "Fenster", "Janela", "Finestra", "Okno", "Окно", "Pencere"}
	repeat with mbi in menu bar items of mb
		try
			if winMenuNames contains (name of mbi as string) then
				set wMenu to menu 1 of mbi
				exit repeat
			end if
		end try
	end repeat
	if wMenu is missing value then
		set mbCount to count of menu bar items of mb
		if mbCount >= 2 then
			set wMenu to menu 1 of menu bar item (mbCount - 1) of mb
		end if
	end if
	if wMenu is missing value then
		return "NO_NATIVE_TABS"
	end if

	set newTabItem to missing value
	set newTabNames to {"New Tab", "新建标签页", "新增索引標籤", "新規タブ", "새 탭", "Nueva pestaña", "Nouvel onglet", "Neuer Tab", "Nova Guia", "Nova Aba", "Nuova scheda", "Nowa karta", "Новая вкладка", "Yeni Sekme", "Nová karta"}
	repeat with mi in menu items of wMenu
		try
			if newTabNames contains (name of mi as string) then
				set newTabItem to mi
				exit repeat
			end if
		end try
	end repeat
	if newTabItem is missing value then
		return "NO_NATIVE_TABS"
	end if
	if not (enabled of newTabItem) then
		return "NO_WINDOW"
	end if

	click newTabItem

	repeat 50 times
		delay 0.05
		try
			set curWinCount to count of windows of p
			set curTabCount to 1
			if (count of tab groups of window 1 of p) > 0 then
				set curTabCount to count of radio buttons of tab group 1 of window 1 of p
			end if
			if curTabCount > beforeTabCount then
				-- Give Electron's main process a moment to register focus on the new tab
				-- before code --reuse-window targets getLastActiveWindow().
				delay 0.1
				return "TAB_CREATED"
			end if
			if curWinCount > beforeWinCount then
				delay 0.1
				return "WINDOW_CREATED"
			end if
		end try
	end repeat
	return "TIMEOUT"
end tell
`
