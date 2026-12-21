package coveui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"cove/internal/config"

	"github.com/egoist/mygo/ui"
)

func TestSearchRestoredMessages(t *testing.T) {
	for _, tc := range []struct {
		locale string
		theme  int
	}{{"en", 1}, {"zh-Hans", 2}} {
		t.Run(tc.locale, func(t *testing.T) {
			a := NewApp()
			a.DisableLiveTerminal()
			defer a.Close()
			history := config.SavedThread{ID: "history", Title: "Synthetic build"}
			for i := range 60 {
				history.Messages = append(history.Messages, config.SavedMessage{ID: itoa(i), IsUser: true, Text: "Filler " + itoa(i)})
			}
			const prompt = "请检查 MockRun(x[1])"
			const failure = "E_MOCK: missing argument"
			history.Messages[26].Text = prompt
			history.Messages[27] = config.SavedMessage{ID: "27", Text: "```go\nMockRun(x[1])\n```"}
			history.Messages[5] = config.SavedMessage{ID: "5", Text: "Build failed.", Tools: []config.SavedToolItem{
				{ID: "tool", Kind: "command", Label: "mock build", Detail: failure, Failed: true},
			}}
			a.ApplyPreferences("", config.Preferences{Onboarded: true, ThemeMode: tc.theme, Threads: []config.SavedThread{
				{ID: "other", Title: "Other"}, history,
			}})
			tester := ui.NewTester(a.View, 1320, 840)
			tester.SetLocale(tc.locale)
			search := func(query, label string) {
				tester.Key(ui.Cmd, ui.KeyK)
				tester.Type(query)
				frameUntil(t, tester, label, func() bool { _, ok := tester.Find(label); return ok })
				tester.Advance(time.Second)
			}
			search("mockrun(x[1])", prompt)
			if _, ok := tester.Find("```go MockRun(x[1]) ```"); !ok {
				t.Fatal("missing code snippet")
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "search-"+tc.locale+".png"), tester.Image())
			}
			if err := tester.Click(prompt); err != nil {
				t.Fatal(err)
			}
			tester.Advance(time.Second)
			if box, ok := tester.Find(prompt); !ok || a.CommandPalette.Open || a.ActiveThreadID != history.ID || !a.chatAreaBounds.Contains(box.Center()) {
				t.Fatalf("expected visible prompt in restored thread, got %v in %s", box, a.ActiveThreadID)
			}
			search("e_mock", failure)
			tester.Key(0, ui.KeyEnter)
			tester.Advance(time.Second)
			if box, ok := tester.Find("Build failed."); !ok || a.CommandPalette.Open || !a.chatAreaBounds.Contains(box.Center()) {
				t.Fatalf("expected error's message in view, got %v", box)
			}
			if !a.activeThread().Messages[5].Tools.Items[0].Open {
				t.Fatal("matched error stayed collapsed")
			}
		})
	}
}

func TestSearchToolOutput(t *testing.T) {
	a := NewApp()
	a.DisableLiveTerminal()
	defer a.Close()
	a.HideHookOutput = true
	command := &ToolCallItem{ID: "command", Kind: "command", Detail: "Preview", fullOutput: strings.Repeat("输出", 100) + "Mock[E7]"}
	first := &Message{ID: "one", Tools: &ToolCallGroup{Items: []*ToolCallItem{command}}}
	second := &Message{ID: "two", Text: "Mock[E7]", Tools: &ToolCallGroup{Items: []*ToolCallItem{
		{ID: "duplicate", Label: "Mock[E7]"},
	}}}
	hidden := &Message{ID: "three", Tools: &ToolCallGroup{Items: []*ToolCallItem{
		{ID: "hook", Kind: "status", HookName: "MockHook", Detail: "Mock[E7]"},
	}}}
	a.Threads = []*Thread{{ID: "synthetic", Messages: []*Message{first, nil, second, hidden}}}
	hits := searchMessages(t.Context(), a.searchFields(), "mock[e7]")
	if len(hits) != 2 || hits[0].message != second || hits[0].tool != nil || hits[1].tool != command {
		t.Fatalf("expected one hit per visible message, newest first, got %+v", hits)
	}
	if preview := hits[1].text; !utf8.ValidString(preview) || !strings.HasSuffix(preview, "Mock[E7]") || len(preview) >= len(command.fullOutput) {
		t.Fatalf("missing match in snippet %q", preview)
	}
}

func TestSearchMoreMessages(t *testing.T) {
	a, tester := newHeadlessApp(false, "en")
	defer a.Close()
	th := a.Threads[1]
	th.Messages = nil
	for i := range 64 {
		th.Messages = append(th.Messages, &Message{ID: itoa(i), Text: "SyntheticItem " + itoa(i)})
	}
	tester.Key(ui.Cmd, ui.KeyK)
	tester.Type("synthetic")
	tester.Key(0, ui.KeyEscape)
	tester.Key(ui.Cmd, ui.KeyK)
	tester.Type("synthetic")
	tester.Type("item")
	more := a.t("cmdPalette.moreMessages")
	frameUntil(t, tester, more, func() bool { _, ok := tester.Find(more); return ok })
	tester.Advance(time.Second)
	first, ok := tester.Find("SyntheticItem 63")
	if !ok {
		t.Fatal("missing first search result")
	}
	tester.Scroll(first.Center(), 0, 5000)
	if err := tester.Click(more); err != nil {
		t.Fatal(err)
	}
	if _, ok := tester.Find("SyntheticItem 0"); !ok || !a.CommandPalette.Open {
		t.Fatal("older results unavailable after expanding search")
	}
	tester.Type("absent")
	if !strings.Contains(a.CommandPalette.Query, "absent") {
		t.Fatalf("palette lost input focus after showing more, query is %q", a.CommandPalette.Query)
	}
	frameUntil(t, tester, "empty results", func() bool { _, ok := tester.Find(a.t("cmdPalette.empty")); return ok })
	if _, ok := tester.Find("SyntheticItem 0"); ok {
		t.Fatal("stale result survived new query")
	}
}

func TestSearchHistoryAfterRestart(t *testing.T) {
	th := &Thread{ID: "history", Workspace: WorkspaceQuick}
	for i := range 80 {
		th.Messages = append(th.Messages, &Message{ID: itoa(i), IsUser: i%2 == 0, Text: "Build sample " + itoa(i)})
	}
	th.Messages[1].Tools = &ToolCallGroup{Items: []*ToolCallItem{{ID: "tool", Kind: "command", Detail: "build failed"}}}
	th.Messages[79].Tools = &ToolCallGroup{Items: []*ToolCallItem{{ID: "other", Kind: "command", Detail: strings.Repeat("文", 7100) + "ERR_MOCK_END", fullOutput: "do not persist raw output"}}}
	path := filepath.Join(t.TempDir(), "prefs.json")
	if err := config.Save(path, config.Preferences{Onboarded: true, Threads: []config.SavedThread{{ID: th.ID, Title: "Sample", Messages: buildSavedMessages(th)}}}); err != nil {
		t.Fatal(err)
	}
	p, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	a := NewApp()
	a.DisableLiveTerminal()
	defer a.Close()
	a.ApplyPreferences("", p)
	tt := ui.NewTester(a.View, 1320, 840)
	for _, query := range []string{"Build sample 0", "build failed", "err_mock_end"} {
		if len(searchMessages(t.Context(), a.searchFields(), query)) != 1 {
			t.Errorf("lost search hit %q", query)
		}
	}
	for _, key := range []string{"inbox.title", "board.title"} {
		if err := tt.Click(a.t(key)); err != nil {
			t.Fatal(err)
		}
	}
	const label = "Build sample 34"
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Type(label)
	frameUntil(t, tt, "search from board", func() bool { return tt.HasText(label) })
	tt.Advance(time.Second)
	tt.Key(0, ui.KeyEnter)
	tt.Advance(time.Second)
	if box, ok := tt.Find(label); !ok || !a.chatAreaBounds.Contains(box.Center()) || a.activePage != "" {
		t.Errorf("expected match in view after leaving board, got %v", box)
	}
}
