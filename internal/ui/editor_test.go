package coveui

import (
	"os"
	"path/filepath"
	"testing"

	"cove/internal/config"
	"cove/internal/git"

	"github.com/egoist/mygo/ui"
)

func TestVSCodeNativeTabSetting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	prefs := config.DefaultPreferences()
	prefs.Onboarded = true

	supported := true
	for i, locale := range []string{"en", "zh-Hans"} {
		app := NewApp()
		app.DisableLiveTerminal()
		defer app.Close()
		app.vsCodeNativeTabsSupported = &supported
		prefs.ThemeMode = i + 1
		app.ApplyPreferences(path, prefs)
		app.SetLocale(locale)
		app.OpenSettings()

		tester := ui.NewTester(app.View, 1320, 840)
		tester.SetLocale(locale)

		toggleLabel := app.t("settings.general.editorNativeTab")
		if _, ok := tester.AccessNamed(toggleLabel); !ok {
			t.Fatalf("%s: expected native tab toggle %q when VS Code is selected on macOS", locale, toggleLabel)
		}

		// Toggle the switch and verify persistence.
		if err := tester.Click(toggleLabel); err != nil {
			t.Fatalf("%s: click native tab toggle: %v", locale, err)
		}
		var err error
		prefs, err = config.Load(path)
		if err != nil {
			t.Fatalf("%s: load saved prefs: %v", locale, err)
		}
		wantOn := i == 0
		if prefs.VSCodeNativeTab != wantOn || app.VSCodeNativeTab != wantOn {
			t.Fatalf("%s: VSCodeNativeTab saved=%v app=%v, want %v", locale, prefs.VSCodeNativeTab, app.VSCodeNativeTab, wantOn)
		}
		tester.Frame()
		if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
			savePNG(t, filepath.Join(dir, "cove-vscode-native-tab-"+locale+".png"), tester.Image())
		}

		// Switching editor to Cursor hides the VS Code-only toggle and persists the choice.
		if err := tester.Click("Cursor"); err != nil {
			t.Fatalf("%s: click Cursor: %v", locale, err)
		}
		tester.Frame()
		if _, ok := tester.AccessNamed(toggleLabel); ok {
			t.Fatalf("%s: native tab toggle should hide when Cursor is selected", locale)
		}
		if saved, err := config.Load(path); err != nil || saved.ExternalEditor != 1 {
			t.Fatalf("%s: ExternalEditor saved=%+v err=%v, want 1", locale, saved.ExternalEditor, err)
		}
		if err := tester.Click("VS Code"); err != nil {
			t.Fatalf("%s: click VS Code: %v", locale, err)
		}
		tester.Frame()
		if _, ok := tester.AccessNamed(toggleLabel); !ok {
			t.Fatalf("%s: native tab toggle should reappear when switching back to VS Code", locale)
		}
		if saved, err := config.Load(path); err != nil || saved.ExternalEditor != 0 {
			t.Fatalf("%s: ExternalEditor saved=%+v err=%v, want 0", locale, saved.ExternalEditor, err)
		}

		// Settings search finds the native tab row.
		app.SettingsSearch = []string{"native window tab", "原生窗口标签页"}[i]
		app.Sync()
		tester.Frame()
		if _, ok := tester.AccessNamed(toggleLabel); !ok {
			t.Fatalf("%s: settings search should reveal native tab toggle", locale)
		}
	}
}

func TestVSCodeNativeTabHiddenWhenUnsupported(t *testing.T) {
	unsupported := false
	app := NewApp()
	app.DisableLiveTerminal()
	defer app.Close()
	app.vsCodeNativeTabsSupported = &unsupported
	app.ShowOnboarding = false
	app.ExternalEditor = 0
	app.OpenSettings()

	tester := ui.NewTester(app.View, 1320, 840)
	if _, ok := tester.AccessNamed(app.t("settings.general.editorNativeTab")); ok {
		t.Fatalf("native tab toggle should be hidden on non-macOS platforms")
	}
}

func TestOpenThreadInIDEVSCodeNativeTabOptionsAndNotices(t *testing.T) {
	wtDir := t.TempDir()
	th := &Thread{
		ID:           "th-ide",
		WorktreePath: wtDir,
	}

	type openCall struct {
		editor int
		path   string
		opts   git.EditorOptions
	}

	t.Run("passes NativeWindowTab only for VS Code on macOS when enabled", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			supported bool
			editor    int
			enabled   bool
			wantTab   bool
		}{
			{name: "macOS VS Code enabled", supported: true, editor: 0, enabled: true, wantTab: true},
			{name: "macOS VS Code disabled", supported: true, editor: 0, enabled: false, wantTab: false},
			{name: "macOS Cursor enabled", supported: true, editor: 1, enabled: true, wantTab: false},
			{name: "non-macOS VS Code enabled", supported: false, editor: 0, enabled: true, wantTab: false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				app := NewApp()
				app.DisableLiveTerminal()
				defer app.Close()
				sup := tc.supported
				app.vsCodeNativeTabsSupported = &sup
				app.ExternalEditor = tc.editor
				app.VSCodeNativeTab = tc.enabled

				var got openCall
				app.openEditorFunc = func(editorIdx int, path string, opts git.EditorOptions) (git.EditorOpenNotice, error) {
					got = openCall{editor: editorIdx, path: path, opts: opts}
					return git.EditorNoticeNone, nil
				}

				app.openThreadInIDE(th)
				if got.editor != tc.editor || got.path != wtDir || got.opts.NativeWindowTab != tc.wantTab {
					t.Fatalf("got %+v, want editor=%d path=%q NativeWindowTab=%v", got, tc.editor, wtDir, tc.wantTab)
				}
			})
		}
	})

	t.Run("shows fallback notices as toasts", func(t *testing.T) {
		for _, tc := range []struct {
			notice  git.EditorOpenNotice
			wantKey string
		}{
			{notice: git.EditorNoticeNativeTabsDisabled, wantKey: "toast.editorNativeTabsDisabled"},
			{notice: git.EditorNoticeNativeTabsPermission, wantKey: "toast.editorNativeTabsPermission"},
		} {
			app := NewApp()
			app.DisableLiveTerminal()
			defer app.Close()
			sup := true
			app.vsCodeNativeTabsSupported = &sup
			app.ExternalEditor = 0
			app.VSCodeNativeTab = true
			app.openEditorFunc = func(int, string, git.EditorOptions) (git.EditorOpenNotice, error) {
				return tc.notice, nil
			}

			app.openThreadInIDE(th)
			want := app.t(tc.wantKey)
			if app.pendingToast != want {
				t.Fatalf("notice %q: pendingToast = %q, want %q", tc.notice, app.pendingToast, want)
			}
		}
	})
}
