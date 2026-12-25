package coveui

import (
	"testing"

	"cove/internal/agent"

	"github.com/egoist/mygo/ui"
)

func TestActiveSlashToken(t *testing.T) {
	tests := []struct {
		name      string
		text      string
		caret     int
		wantOK    bool
		wantStart int
		wantEnd   int
		wantQuery string
	}{
		{name: "bare slash at start", text: "/", caret: 1, wantOK: true, wantStart: 0, wantEnd: 1, wantQuery: ""},
		{name: "command prefix at start", text: "/rev", caret: 4, wantOK: true, wantStart: 0, wantEnd: 4, wantQuery: "rev"},
		{name: "indented slash on line 1", text: "  /rev", caret: 6, wantOK: true, wantStart: 2, wantEnd: 6, wantQuery: "rev"},
		{name: "slash on line 1 before newline body", text: "/\n需求正文", caret: 1, wantOK: true, wantStart: 0, wantEnd: 1, wantQuery: ""},
		{name: "prefix on line 1 before newline body", text: "/rev\n需求正文", caret: 4, wantOK: true, wantStart: 0, wantEnd: 4, wantQuery: "rev"},
		{name: "slash at start of line 2", text: "已有正文\n/", caret: 6, wantOK: true, wantStart: 5, wantEnd: 6, wantQuery: ""},
		{name: "prefix at start of line 2", text: "已有正文\n/dep", caret: 9, wantOK: true, wantStart: 5, wantEnd: 9, wantQuery: "dep"},
		{name: "inline slash after space", text: "已有正文 /rev", caret: 9, wantOK: true, wantStart: 5, wantEnd: 9, wantQuery: "rev"},
		{name: "inline slash after CJK", text: "请帮忙/rev", caret: 7, wantOK: true, wantStart: 3, wantEnd: 7, wantQuery: "rev"},
		{name: "caret after space ends token", text: "/review ", caret: 8, wantOK: false},
		{name: "caret on pasted body after slash line", text: "/\n需求正文", caret: 6, wantOK: false},
		{name: "url does not trigger", text: "https://example.test/rev", caret: 24, wantOK: false},
		{name: "relative path does not trigger", text: "src/review", caret: 10, wantOK: false},
		{name: "caret at zero does not trigger", text: "/review", caret: 0, wantOK: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			start, end, query, ok := activeSlashToken(tc.text, tc.caret)
			if ok != tc.wantOK {
				t.Fatalf("activeSlashToken(%q, %d) ok=%v, want %v", tc.text, tc.caret, ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if start != tc.wantStart || end != tc.wantEnd || query != tc.wantQuery {
				t.Fatalf("activeSlashToken(%q, %d) = (%d, %d, %q), want (%d, %d, %q)",
					tc.text, tc.caret, start, end, query, tc.wantStart, tc.wantEnd, tc.wantQuery)
			}
		})
	}
}

func TestComposerSlashMenuTriggersAtCursorAndPreservesSurroundingText(t *testing.T) {
	a, tt := newHeadlessApp(false, "en")
	defer a.Close()

	tab, th := a.activeTab(), a.activeThread()
	th.Provider = ProviderClaude
	th.AvailableCommands = []agent.SlashCommand{
		{Name: "deploy", Description: "Deploy synthetic preview"},
		{Name: "skill:check", Description: "Run synthetic checks"},
	}
	a.Sync()
	tt.Frame()

	if err := tt.Focus(a.t("chat.composerPlaceholder")); err != nil {
		t.Fatal(err)
	}

	// 1. Line 2 after existing text.
	tt.Type("First line")
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Type("/dep")
	tt.Frame()
	if !tt.HasExactText("/deploy") {
		t.Fatalf("expected slash menu on second line, draft=%q", tab.ComposerInput)
	}
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if tab.ComposerInput != "First line\n/deploy " {
		t.Fatalf("line 2 completion erased or mangled text: %q", tab.ComposerInput)
	}

	// 2. Inline after space in existing text.
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("Please run /sk")
	tt.Frame()
	if !tt.HasExactText("/skill:check") {
		t.Fatalf("expected inline slash menu, draft=%q", tab.ComposerInput)
	}
	if err := tt.Click("/skill:check"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tab.ComposerInput != "Please run /skill:check " {
		t.Fatalf("inline click completion: %q", tab.ComposerInput)
	}

	// 3. Slash on line 1 followed by newline + pasted body: moving caret back to
	// line 1 reopens menu and completion preserves the body below.
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("/dep")
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Type("pasted body")
	tt.Frame()
	if tt.HasExactText("/deploy") {
		t.Fatalf("slash menu should hide once caret is on body line")
	}
	tab.quote.area.SetTextSelection(4, 4)
	tt.Key(0, ui.KeyLeft) // move caret to 3 ("/de|p\npasted body")
	tt.Frame()
	if !tt.HasExactText("/deploy") {
		t.Fatalf("expected slash menu when caret moves back onto line 1 /token")
	}
	tab.quote.area.SetTextSelection(4, 4)
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if tab.ComposerInput != "/deploy\npasted body" {
		t.Fatalf("line 1 completion should preserve newline body: %q", tab.ComposerInput)
	}

	// 4. URLs and paths must not open the slash menu.
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("Check https://example.test/deploy and src/deploy")
	tt.Frame()
	if tt.HasExactText("/deploy") {
		t.Fatalf("URL or file path should not trigger slash menu")
	}
}
