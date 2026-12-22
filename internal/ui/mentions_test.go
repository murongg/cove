package coveui

import (
	"os"
	"path/filepath"
	"testing"

	"cove/internal/agent"
	"cove/internal/components"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestComposerMentions(t *testing.T) {
	for _, locale := range []string{"en", "zh-Hans"} {
		t.Run(locale, func(t *testing.T) {
			a, tt := newHeadlessApp(locale == "zh-Hans", locale)
			defer a.Close()
			tab, th := a.activeTab(), a.activeThread()
			th.Provider = ProviderCodex
			th.WorktreePath = t.TempDir()
			th.AvailableCommands = []agent.SlashCommand{{Name: "skill:sample", Description: "Inspect synthetic data"}}
			a.Sync()
			tt.Frame()
			if err := tt.Focus(a.t("chat.composerPlaceholder")); err != nil {
				t.Fatal(err)
			}
			tt.Type("@")
			if !tt.HasExactText("sample") {
				t.Fatal("missing skill in @ menu")
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "mentions-"+locale+".png"), tt.Image())
			}
			tt.Key(0, ui.KeyEscape)
			if tt.HasExactText("sample") {
				t.Fatal("menu still visible")
			}
			tt.Type("sam")
			tt.Key(0, ui.KeyEnter)
			if tab.ComposerInput != "/skill:sample " {
				t.Fatalf("skill completion: %q", tab.ComposerInput)
			}
			tt.Type("arg")
			if tab.ComposerInput != "/skill:sample arg" {
				t.Fatalf("skill arguments: %q", tab.ComposerInput)
			}
			tt.Key(ui.Cmd, ui.KeyA)
			tt.Type("请检查 @")
			if err := tt.Click(a.t("handoff.review")); err != nil {
				t.Fatal(err)
			}
			if tab.ComposerInput != "/review 请检查 " {
				t.Fatalf("review completion: %q", tab.ComposerInput)
			}
			tt.Key(ui.Cmd, ui.KeyA)
			tt.Type("mock@example.test")
			if tt.HasExactText("sample") {
				t.Fatal("email triggered menu")
			}
			tt.Key(ui.Cmd, ui.KeyA)
			tt.Type("检查@git-diff")
			tt.Key(0, ui.KeyTab)
			if tab.ComposerInput != "检查" || len(tab.QuotedRefs) != 1 || tab.QuotedRefs[0] != "git-diff" {
				t.Fatalf("git reference: %q %v", tab.ComposerInput, tab.QuotedRefs)
			}
		})
	}
}

func TestComposerMentionFiles(t *testing.T) {
	a, tt := newHeadlessApp(false, "en")
	defer a.Close()
	root := t.TempDir()
	a.activeThread().WorktreePath = root
	if err := os.Mkdir(filepath.Join(root, "src"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "test file.go"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := tt.Focus(a.t("chat.composerPlaceholder")); err != nil {
		t.Fatal(err)
	}
	tt.Type("检查 后面")
	tt.Key(0, ui.KeyLeft)
	tt.Key(0, ui.KeyLeft)
	tt.Type("@tfg")
	frameUntil(t, tt, "file matches", func() bool { return tt.HasExactText("test file.go") })
	tt.Key(0, ui.KeyTab)
	if got := a.activeTab().ComposerInput; got != `检查 @"src/test file.go" 后面` {
		t.Fatalf("file insertion: %q", got)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(0, ui.KeyBackspace)
	if err := os.WriteFile(filepath.Join(root, "tfg.go"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	tt.Type("@tfg")
	frameUntil(t, tt, "new file", func() bool { return tt.HasExactText("tfg.go") })
	tt.Key(0, ui.KeyEnter)
	if got := a.activeTab().ComposerInput; got != "@tfg.go " {
		t.Fatalf("literal match should precede fuzzy match: %q", got)
	}
}

func TestNewChatMentions(t *testing.T) {
	a := NewApp()
	a.DisableLiveTerminal()
	a.LocaleOverride = "en"
	defer a.Close()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "sample"), 0755); err != nil {
		t.Fatal(err)
	}
	a.NewTab()
	tab := a.activeTab()
	a.Repos[tab.NewRepoIdx].Path = root
	tab.NewProvider = ProviderClaude
	tab.NewSessionMode = NewSessionMainRepo
	tt := ui.NewTester(a.View, 1100, 760)
	a.Sync()
	tt.Frame()
	if err := tt.Focus(a.t("blank.placeholder")); err != nil {
		t.Fatal(err)
	}
	tt.Type("@")
	if err := tt.Click("Files and folders"); err != nil {
		t.Fatal(err)
	}
	frameUntil(t, tt, "folder matches", func() bool { return tt.HasExactText("sample") })
	tt.Key(0, ui.KeyEnter)
	if tab.NewPrompt != "@sample/ " {
		t.Fatalf("folder insertion: %q", tab.NewPrompt)
	}
}

func TestPluginMentions(t *testing.T) {
	a := NewApp()
	a.DisableLiveTerminal()
	defer a.Close()
	a.ensureSignals()
	tab, pane := a.activeTab(), a.focusedPane()
	pal := components.NewPalette(false)
	draft := ui.NewSignal("")
	m := newMentionMenu(draft)
	catalog := &mentionCatalog{tools: []agent.CodexMention{
		{Name: "Sample", Description: "Mock plugin", Insert: "[@sample](plugin://sample@mock)"},
		{Name: "Google Drive", Description: "Mock files", Insert: "[$google-drive](app://mock-drive)"},
		{Name: "Google Calendar", Description: "Mock events", Insert: "[$google-calendar](app://mock-events)"},
		{Name: "GitHub", Description: "Mock changes", Insert: "[$github](app://mock-git)"},
	}}
	tt := ui.NewTester(func() {
		ui.Current().SetTheme(components.UITheme(pal))
		ui.Column().Style(style.Width(style.Fill), style.Background(pal.Background)).Children(func() {
			ui.Dynamic(func() { m.render(a, pal, pane, tab, nil, ProviderCodex, "") })
			m.area = ui.TextAreaBase(draft).OnTextKey(m.handle)
			m.area.Label("mock-input")
		})
	}, 620, 380)
	if err := tt.Focus("mock-input"); err != nil {
		t.Fatal(err)
	}
	m.catalog = catalog
	tt.Type("@")
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, "mention-plugins.png"), tt.Image())
	}
	tt.Type("google")
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	if draft.Peek() != "[$google-calendar](app://mock-events) " {
		t.Fatalf("app: %q", draft.Peek())
	}
	tt.Type("@sam")
	tt.Key(0, ui.KeyTab)
	if draft.Peek() != "[$google-calendar](app://mock-events) [@sample](plugin://sample@mock) " {
		t.Fatalf("plugin: %q", draft.Peek())
	}
	for _, name := range []string{"google-drive", "google-calendar"} {
		if unsupported := loadSVG("brands/" + name).Unsupported(); len(unsupported) > 0 {
			t.Fatal(unsupported)
		}
	}
}
