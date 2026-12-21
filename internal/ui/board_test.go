package coveui

import (
	"os"
	"path/filepath"
	"testing"

	"cove/internal/agent"
)

func TestTaskBoard(t *testing.T) {
	for _, dark := range []bool{false, true} {
		locale := "en"
		if dark {
			locale = "zh-Hans"
		}
		a, tt := newHeadlessApp(dark, locale)
		defer a.Close()
		if !dark {
			tt.Resize(880, 580)
		}
		th := &Thread{ID: "example", Title: "Verify parser", Status: StatusReady, Workspace: WorkspaceQuick, Messages: []*Message{{ID: "answer", Text: "ok"}}}
		a.Threads = append(a.Threads, th, &Thread{ID: "worker", Title: "Build package", Status: StatusRunning}, &Thread{ID: "waiting", Title: "Review output", Status: StatusWaiting})
		click := func(label string) {
			t.Helper()
			if err := tt.Click(label); err != nil {
				t.Fatal(err)
			}
		}
		click(a.t("inbox.title"))
		click(a.t("board.title"))
		for _, s := range []string{th.Title, "Build package", "Review output"} {
			if !tt.HasText(s) {
				t.Fatal(s)
			}
		}
		if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
			savePNG(t, filepath.Join(dir, "board-"+locale+".png"), tt.Image())
		}
		if th.boardLane() != boardReview || a.Threads[len(a.Threads)-2].boardLane() != boardRunning || a.Threads[len(a.Threads)-1].boardLane() != boardWaiting {
			t.Fatal("unexpected initial lanes")
		}
		click(a.t("board.finish"))
		if !th.TaskDone || th.boardLane() != boardDone {
			t.Fatal("did not accept task")
		}
		click(a.t("board.reopen"))
		click(th.Title)
		if a.activeThread() != th || a.activePage != "" {
			t.Fatal("board didn't open selected chat")
		}
	}
}

func TestBoardReopensOnNewTerminalTurn(t *testing.T) {
	a, _ := newHeadlessApp(false, "en")
	defer a.Close()
	th := &Thread{ID: "mock", TaskDone: true, Status: StatusReady}
	tr := agent.SessionTranscript{Turns: []agent.SessionTurn{{IsUser: true, Text: "sample"}}}
	a.mergeSessionTranscript(th, tr)
	if th.TaskDone {
		t.Fatal("new terminal turn left task marked done")
	}
	th.TaskDone = true
	a.mergeSessionTranscript(th, tr)
	if !th.TaskDone {
		t.Fatal("unchanged sync reopened task")
	}
}
