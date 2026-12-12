package coveui

import (
	"fmt"
	"testing"
	"time"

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
