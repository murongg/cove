package coveui

import (
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	"cove/internal/git"

	"github.com/egoist/mygo/ui"
)

func TestLargeDiffListsOnlyMountVisibleRows(t *testing.T) {
	for _, inline := range []bool{false, true} {
		for _, dark := range []bool{false, true} {
			a, tester := newHeadlessApp(dark, "en")
			th := a.activeThread()
			th.Files = nil
			for i := range 300 {
				name := fmt.Sprintf("example-%03d.go", i)
				th.Files = append(th.Files, newDiffFile(name, name, "M", "one", "two"))
			}
			th.Messages = nil
			if inline {
				th.Messages = []*Message{{ID: "changes", InlineDiff: &InlineDiffBlock{Files: th.Files}}}
			}
			a.ShowDiff = !inline
			a.Sync()
			tester.Advance(400 * time.Millisecond)
			first, ok := tester.Find("example-000.go")
			if !ok {
				t.Fatalf("missing first row, inline=%v", inline)
			}
			if _, mounted := tester.Find("example-150.go"); mounted {
				t.Errorf("off-screen row mounted, inline=%v", inline)
			}
			tester.Scroll(ui.Point{X: first.X + 5, Y: first.Y + 5}, 0, 30000)
			tester.Frame()
			if err := tester.Click("example-299.go"); err != nil {
				t.Fatalf("cannot select last row, inline=%v: %v", inline, err)
			}
			if !a.ShowDiff || a.ActiveFileIdx != 299 {
				t.Fatalf("wrong selection: %d", a.ActiveFileIdx)
			}
			tester.Advance(400 * time.Millisecond)
			if err := tester.Click("example-298.go"); err != nil {
				t.Fatalf("lost position on selection, inline=%v: %v", inline, err)
			}
			if a.ActiveFileIdx != 298 {
				t.Fatalf("wrong second selection: %d", a.ActiveFileIdx)
			}
		}
	}
}

func TestDiffCountsMatchViewer(t *testing.T) {
	for _, tc := range [][2]string{{"", "alpha\n"}, {"beta\r\n", ""}, {"one\ntwo", "one\ntwo\n"}, {"one\r\ntwo\r\n", "one\nthree\n"}, {"a\nb\nc\n", "c\nb\na\n"}} {
		file := newDiffFile("sample.txt", "sample.txt", "M", tc[0], tc[1])
		if added, deleted := file.PanelDiff.Stats(); added != file.Added || deleted != file.Deleted {
			t.Fatalf("summary +%d -%d differs from viewer +%d -%d for %q", file.Added, file.Deleted, added, deleted, tc)
		}
	}
}

func TestTurnSnapshotRestoresCompressedFilesOnDemand(t *testing.T) {
	a, tester := newHeadlessApp(false, "en")
	th := a.activeThread()
	th.Files = nil
	old := strings.Repeat("original line\n", 2000)
	changes := []git.FileChange{
		{Name: "first.go", Path: "first.go", ChangeKind: "M", OldContent: old, NewContent: old + "first"},
		{Name: "second.go", Path: "second.go", ChangeKind: "M", OldContent: old, NewContent: "second\n" + old},
	}
	block := snapshotChanges(changes, buildDiffFiles(changes))
	msg := &Message{ID: "turn", InlineDiff: block}
	th.Messages = []*Message{msg}
	a.Sync()
	tester.Frame()
	for i, ch := range changes {
		saved := block.Files[i]
		if saved.PanelDiff != nil || len(saved.snapshot.data) >= len(old) {
			t.Fatal("snapshot retained full text or editor")
		}
		if !a.openToolFileDiff(a.focusedPane(), th, msg, &toolFileRef{RelPath: ch.Path}) {
			t.Fatal("failed to open snapshot")
		}
		a.diffRefreshWG.Wait()
		tester.Frame()
		f := a.activePreviewFile()
		if f == nil || f.PanelDiff.Old.String() != ch.OldContent || f.PanelDiff.New.String() != ch.NewContent || len(th.Files) != 0 {
			t.Fatal("snapshot lost content or modified the working tree list")
		}
	}
}

func TestTurnSummaryKeepsCountsAcrossLaterEdits(t *testing.T) {
	a, _ := newHeadlessApp(false, "en")
	th := a.activeThread()
	turn := git.FileChange{Name: "sample.txt", Path: "sample.txt", ChangeKind: "M", OldContent: "base\n", NewContent: "base\nfirst\nsecond\n"}
	th.Files = []*DiffFile{newDiffFile(turn.Name, turn.Path, "M", "base\nfirst\n", turn.NewContent)}
	block := snapshotChanges([]git.FileChange{turn}, th.Files)
	th.Messages = []*Message{{ID: "turn", InlineDiff: block}}
	if block.Files[0].Added != 2 {
		t.Errorf("turn includes both committed and pending additions, got +%d", block.Files[0].Added)
	}
	before := threadMessagesFingerprint(th)
	th.Files = []*DiffFile{newDiffFile(turn.Name, turn.Path, "D", turn.NewContent, "")}
	if before != threadMessagesFingerprint(th) {
		t.Error("later edits changed the saved turn fingerprint")
	}
	if f := buildSavedMessages(th)[0].ChangedFiles[0]; f.ChangeKind != "M" || f.Added != 2 || f.Deleted != 0 {
		t.Fatalf("saved turn contains later edits: %+v", f)
	}
}

func TestTurnPreviewSupersededBeforeFrame(t *testing.T) {
	a, tester := newHeadlessApp(false, "en")
	th := a.activeThread()
	a.ShowDiff = true
	tester.Frame()
	files := snapshotChanges([]git.FileChange{
		{Name: "first.txt", Path: "first.txt", NewContent: "first"},
		{Name: "second.txt", Path: "second.txt", NewContent: "second"},
	}, nil).Files
	a.openTurnDiff(th, files[0])
	a.openTurnDiff(th, files[1])
	if a.activePreviewFile() != nil {
		t.Error("snapshot decoded synchronously on the UI thread")
	}
	a.diffRefreshWG.Wait()
	tester.Frame()
	if got := a.activePreviewFile(); got == nil || got.Path != "second.txt" {
		t.Fatal("most recent preview did not win")
	}
	a.openTurnDiff(th, files[0])
	a.toggleDiffPanel()
	a.diffRefreshWG.Wait()
	tester.Frame()
	if a.activePreviewFile() != nil || a.ShowDiff {
		t.Fatal("preview reappeared after dismissal")
	}
}

func countChangedPixels(a, b *image.RGBA) int {
	if a == nil || b == nil || len(a.Pix) != len(b.Pix) {
		return -1
	}
	n := 0
	for i := 0; i < len(a.Pix); i += 4 {
		if a.Pix[i] != b.Pix[i] || a.Pix[i+1] != b.Pix[i+1] || a.Pix[i+2] != b.Pix[i+2] || a.Pix[i+3] != b.Pix[i+3] {
			n++
		}
	}
	return n
}

func TestDiffViewCommandSelectAllRepaintsImmediately(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, layout := range []int{0, 1} {
			name := fmt.Sprintf("dark=%v/layout=%d", dark, layout)
			t.Run(name, func(t *testing.T) {
				a, tt := newHeadlessApp(dark, "en")
				defer a.Close()

				th := a.activeThread()
				th.Status = StatusReady
				th.Messages = nil
				th.Files = nil

				var oldB, newB strings.Builder
				for i := 1; i <= 80; i++ {
					fmt.Fprintf(&oldB, "func exampleFunc%02d(x int) int { return x + %d }\n", i, i)
					if i%10 == 0 {
						fmt.Fprintf(&newB, "func exampleFunc%02d(x int) int { return x + %d }\n", i, i*2)
					} else {
						fmt.Fprintf(&newB, "func exampleFunc%02d(x int) int { return x + %d }\n", i, i)
					}
				}
				pf := newDiffFile("sample.go", "pkg/sample.go", "M", oldB.String(), newB.String())
				a.setPreviewFile(th.ID, pf)
				a.DiffLayout = layout
				a.ShowDiff = true
				a.Sync()
				tt.Advance(300 * time.Millisecond)

				barRect, ok := tt.Find("pkg/sample.go")
				if !ok {
					t.Fatal("missing active file bar")
				}
				quoteBtn, ok := tt.Find(a.t("diff.quoteInChat"))
				if !ok {
					t.Fatal("missing Quote in chat button")
				}
				// Click code body (new side on the right half in Split mode, left/only side in Unified mode).
				clickX := barRect.X + 120
				wantText := newB.String()
				if layout == 1 {
					clickX = quoteBtn.X + quoteBtn.W - 40
				}
				tt.ClickAt(ui.Point{X: clickX, Y: barRect.Y + barRect.H + 50})
				tt.Frame()
				before := tt.Image()

				// Simulate macOS Edit -> Select All (Cmd+A via SurfaceCommand).
				if !tt.Command("selectAll") {
					t.Fatal("expected DiffView to handle selectAll command")
				}
				afterCmd := tt.Image()
				changed := countChangedPixels(before, afterCmd)
				if changed < 1000 {
					t.Fatalf("expected immediate selection highlight repaint on Command(selectAll), only %d pixels changed", changed)
				}

				tt.SetClipboard("")
				tt.Command("copy")
				if got := tt.Clipboard(); got != wantText {
					t.Fatalf("copied %d bytes, want %d bytes", len(got), len(wantText))
				}

				// In Split layout, also verify the old (left) side repaints immediately on Select All.
				if layout == 1 {
					tt.ClickAt(ui.Point{X: barRect.X + 80, Y: barRect.Y + barRect.H + 50})
					tt.Frame()
					beforeOld := tt.Image()
					if !tt.Command("selectAll") {
						t.Fatal("expected Split DiffView old side to handle selectAll command")
					}
					afterOld := tt.Image()
					if changedOld := countChangedPixels(beforeOld, afterOld); changedOld < 1000 {
						t.Fatalf("expected immediate old-side selection repaint, only %d pixels changed", changedOld)
					}
					tt.SetClipboard("")
					tt.Command("copy")
					if got := tt.Clipboard(); got != oldB.String() {
						t.Fatalf("old side copied %d bytes, want %d bytes", len(got), len(oldB.String()))
					}
				}
			})
		}
	}
}
