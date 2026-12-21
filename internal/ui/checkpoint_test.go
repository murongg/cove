package coveui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cove/internal/config"
	"github.com/egoist/mygo/ui"
)

func TestTurnCheckpoint(t *testing.T) {
	for _, locale := range []string{"en", "zh-Hans"} {
		t.Run(locale, func(t *testing.T) {
			a, tester := newHeadlessApp(locale != "en", locale)
			defer a.Close()
			dir := t.TempDir()
			initSynthGitRepo(t, dir, "main")
			path := filepath.Join(dir, "README.md")
			th := a.activeThread()
			th.IsDemo, th.WorktreePath, th.Messages, th.Status = false, dir, nil, StatusReady
			repo := a.repoByID(th.RepoID)
			repo.IsDemo, repo.Path = false, dir
			a.PrefsPath = filepath.Join(t.TempDir(), "prefs.json")
			a.Runner = &actionTurnRunner{run: func() {
				if err := os.WriteFile(path, []byte("broken\n"), 0644); err != nil {
					t.Error(err)
				}
			}}
			a.dispatchPromptToThread(a.activeTab(), th, "Update sample", nil, nil)
			a.Sync()
			frameUntil(t, tester, "checkpointed reply", func() bool { return th.Status == StatusReady && th.Messages[1].InlineDiff != nil })
			check := func(want string) {
				t.Helper()
				if b, err := os.ReadFile(path); err != nil || strings.ReplaceAll(string(b), "\r\n", "\n") != want {
					t.Fatalf("worktree = %q, %v", b, err)
				}
			}
			preview := func(action string) {
				t.Helper()
				if err := tester.Hover("Update sample"); err != nil {
					t.Fatal(err)
				}
				tester.Advance(250 * time.Millisecond)
				if err := tester.Click(a.t(action)); err != nil {
					t.Fatal(err)
				}
				frameUntil(t, tester, "restore preview", func() bool { return tester.HasText(a.t("chat.restoreConfirm")) })
				tester.Advance(250 * time.Millisecond)
			}
			preview("chat.restorePreview")
			if shots := os.Getenv("COVE_SCREENSHOT_DIR"); shots != "" {
				savePNG(t, filepath.Join(shots, "restore-"+locale+".png"), tester.Image())
			}
			tester.Key(0, ui.KeyEscape)
			tester.Advance(250 * time.Millisecond)
			check("broken\n")
			preview("chat.restorePreview")
			if err := tester.Click(a.t("chat.restoreConfirm")); err != nil {
				t.Fatal(err)
			}
			frameUntil(t, tester, "restore", func() bool { return a.restoringDir == "" && th.Messages[0].undoTree != "" })
			check("# Sample\n")
			a.SavePreferences()
			msgs, err := config.LoadThreadMessages(a.PrefsPath, th.ID)
			if err != nil || len(msgs) != 2 || msgs[0].CheckpointTree == "" || msgs[0].UndoTree == "" {
				t.Fatalf("missing persisted checkpoints: %+v %v", msgs, err)
			}
			tester.Advance(250 * time.Millisecond)
			preview("chat.restoreUndo")
			if err := tester.Click(a.t("chat.restoreConfirm")); err != nil {
				t.Fatal(err)
			}
			frameUntil(t, tester, "undo", func() bool { return a.restoringDir == "" })
			check("broken\n")
		})
	}
}
