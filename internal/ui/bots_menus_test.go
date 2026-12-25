package coveui

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"cove/internal/agent"
	"cove/internal/bots"

	"github.com/egoist/mygo/ui"
)

type fakeBotCommandsRunner struct {
	commands []agent.SlashCommand
}

func (f *fakeBotCommandsRunner) Start(_ context.Context, _ agent.RunRequest, onEvent func(agent.Event)) (*agent.RunHandle, error) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		onEvent(agent.Event{Kind: agent.EventCommands, Commands: f.commands})
		onEvent(agent.Event{Kind: agent.EventText, Text: "ok"})
		onEvent(agent.Event{Kind: agent.EventDone})
	}()
	return agent.NewRunHandle(func() {}, done), nil
}

func TestBotDMComposerSlashAndMentionMenus(t *testing.T) {
	for _, dark := range []bool{false, true} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			a, tt := newHeadlessApp(dark, "en")
			defer a.Close()

			mgr, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
			if err != nil {
				t.Fatalf("NewManager: %v", err)
			}
			a.InitBotsManager(mgr)
			a.CLIStatus = map[agent.Provider]agent.CLIStatus{
				agent.ProviderPi: {Installed: true, Path: "/mock/pi"},
			}
			a.fetchBotCommands = func(_ context.Context, prov agent.Provider, _ agent.CLIStatus, _ string) ([]agent.SlashCommand, error) {
				if prov != agent.ProviderPi {
					return nil, nil
				}
				return []agent.SlashCommand{
					{Name: "skill:inspect", Description: "Inspect synthetic workspace"},
					{Name: "deploy", Description: "Deploy preview"},
				}, nil
			}

			bot, err := mgr.CreateBot(bots.CreateBotInput{
				Name:      "Pi Helper",
				Provider:  "pi",
				OwnerName: "Owner",
			})
			if err != nil {
				t.Fatalf("CreateBot: %v", err)
			}
			botDir := mgr.Store().BotDir(bot.Slug)
			if err := os.MkdirAll(botDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(botDir, "notes.md"), []byte("hello"), 0o600); err != nil {
				t.Fatal(err)
			}

			a.openBotChat(bot.ID, bot.Chats[0].ID)
			a.Sync()
			tt.Frame()

			frameUntil(t, tt, "pi commands loaded", func() bool {
				return len(a.ensureBotsState().botCommands[botCommandKey{provider: agent.ProviderPi, workDir: botDir}]) == 2
			})

			placeholder := a.tf("bots.composerPlaceholder", map[string]any{"name": bot.Name})
			if err := tt.Focus(placeholder); err != nil {
				t.Fatal(err)
			}

			// 1. Slash menu in 1:1 DM lists Pi skills and completes on Tab.
			tt.Type("/sk")
			tt.Frame()
			if !tt.HasExactText("/skill:inspect") {
				t.Fatalf("expected /skill:inspect in 1:1 bot DM slash menu")
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "bot-dm-slash-"+name+".png"), tt.Image())
			}
			tt.Key(0, ui.KeyTab)
			tt.Frame()
			if got := a.bots.composerDraft.Peek(); got != "/skill:inspect " {
				t.Fatalf("expected Tab completion '/skill:inspect ', got %q", got)
			}
			tt.Type("arg1")
			if got := a.bots.composerDraft.Peek(); got != "/skill:inspect arg1" {
				t.Fatalf("expected args preserved, got %q", got)
			}

			// 2. '@' mention menu in 1:1 DM lists skills and workspace files, ignores emails.
			tt.Key(ui.Cmd, ui.KeyA)
			tt.Type("@")
			tt.Frame()
			if !tt.HasExactText("inspect") {
				t.Fatalf("expected skill 'inspect' in 1:1 bot DM @ menu")
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "bot-dm-mention-"+name+".png"), tt.Image())
			}
			tt.Type("ins")
			tt.Frame()
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			if got := a.bots.composerDraft.Peek(); got != "/skill:inspect " {
				t.Fatalf("expected @ skill completion '/skill:inspect ', got %q", got)
			}

			tt.Key(ui.Cmd, ui.KeyA)
			tt.Type("check @not")
			frameUntil(t, tt, "bot dir file match", func() bool {
				return tt.HasExactText("notes.md")
			})
			tt.Key(0, ui.KeyTab)
			tt.Frame()
			if got := a.bots.composerDraft.Peek(); got != "check @notes.md " {
				t.Fatalf("expected file mention completion 'check @notes.md ', got %q", got)
			}

			tt.Key(ui.Cmd, ui.KeyA)
			tt.Type("user@example.test")
			tt.Frame()
			if tt.HasExactText("inspect") {
				t.Fatalf("email address should not open @ mention menu")
			}
		})
	}
}

func TestBotGroupSlashMenuAndLiveEventCommandsCapture(t *testing.T) {
	a, tt := newHeadlessApp(false, "en")
	defer a.Close()

	mgr, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	a.InitBotsManager(mgr)
	a.Runner = &fakeBotCommandsRunner{
		commands: []agent.SlashCommand{
			{Name: "skill:triage", Description: "Triage synthetic issues"},
		},
	}

	b1, err := mgr.CreateBot(bots.CreateBotInput{Name: "Alpha", Provider: "pi", OwnerName: "Owner"})
	if err != nil {
		t.Fatal(err)
	}
	b2, err := mgr.CreateBot(bots.CreateBotInput{Name: "Beta", Provider: "claude", OwnerName: "Owner"})
	if err != nil {
		t.Fatal(err)
	}

	// Run one DM turn on b1 to verify live EventCommands capture into botCommands.
	a.openBotChat(b1.ID, b1.Chats[0].ID)
	a.bots.composerDraft.Set("hello")
	a.sendBotChatPrompt(b1.ID, b1.Chats[0].ID)
	frameUntil(t, tt, "dm run complete", func() bool {
		return !a.isBotRunActive(a.botRunKey(botViewChat, b1.ID+":"+b1.Chats[0].ID))
	})

	grp, err := mgr.CreateGroup("Squad", []string{b1.ID, b2.ID}, "")
	if err != nil {
		t.Fatal(err)
	}
	a.openBotGroup(grp.ID)
	a.Sync()
	tt.Frame()

	placeholder := a.tf("bots.groupPlaceholder", map[string]any{"name": grp.Name})
	if err := tt.Focus(placeholder); err != nil {
		t.Fatal(err)
	}

	// Group @ still completes member bots, and inline / completes slash commands without erasing @mention.
	tt.Type("@Alp")
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if got := a.bots.composerDraft.Peek(); got != "@Alpha " {
		t.Fatalf("expected group @ mention '@Alpha ', got %q", got)
	}

	tt.Type("/tri")
	tt.Frame()
	if !tt.HasExactText("/skill:triage") {
		t.Fatalf("expected /skill:triage in bot group slash menu, draft=%q", a.bots.composerDraft.Peek())
	}
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if got := a.bots.composerDraft.Peek(); got != "@Alpha /skill:triage " {
		t.Fatalf("expected group slash completion preserving @Alpha, got %q", got)
	}
}
