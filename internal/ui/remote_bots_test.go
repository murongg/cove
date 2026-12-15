package coveui

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cove/internal/agent"
	"cove/internal/bots"
	"cove/internal/core"
	"cove/internal/remote"
	"github.com/egoist/mygo/ui"
)

type fakeRemoteBotRunner struct{}

func (fakeRemoteBotRunner) Start(ctx context.Context, req agent.RunRequest, onEvent func(agent.Event)) (*agent.RunHandle, error) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		onEvent(agent.Event{Kind: agent.EventSession, SessionID: "remote-bot-sess-1"})
		onEvent(agent.Event{Kind: agent.EventToolStart, ToolLabel: "git status", ToolDetail: "git status -s"})
		onEvent(agent.Event{Kind: agent.EventToolEnd, ToolLabel: "git status"})
		onEvent(agent.Event{Kind: agent.EventText, Text: "Remote host checked: **all tests green**."})
	}()
	return agent.NewRunHandle(func() {}, done), nil
}

func TestRemoteBotsWorkspaceAndScreenshots(t *testing.T) {
	cases := []struct {
		name   string
		dark   bool
		locale string
	}{
		{name: "light-zh", dark: false, locale: "zh-Hans"},
		{name: "dark-en", dark: true, locale: "en"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app, tester := newHeadlessApp(tc.dark, tc.locale)

			tmp := t.TempDir()
			eng, err := core.NewEngine(core.Options{
				PrefsPath: filepath.Join(tmp, "prefs.json"),
				HostName:  "Lab Studio",
				Version:   "v0.99.0",
				HookPort:  "0",
			})
			if err != nil {
				t.Fatal(err)
			}
			defer eng.Close()

			mgr, err := bots.NewManager(filepath.Join(tmp, "remote-bots"), bots.NewMemorySecretStore())
			if err != nil {
				t.Fatal(err)
			}
			repoDir := filepath.Join(tmp, "sample-project")
			if err := os.Mkdir(repoDir, 0700); err != nil {
				t.Fatal(err)
			}
			if _, err := eng.RegisterRepo(context.Background(), repoDir); err != nil {
				t.Fatal(err)
			}
			remoteBot, err := mgr.CreateBot(bots.CreateBotInput{
				Name:        "Remote PR Reviewer",
				Avatar:      "whale",
				Purpose:     "Monitor remote CI and review PRs",
				Provider:    "claude",
				WelcomeText: "Connected to Lab Studio. Ready to review.",
				OwnerName:   "Owner",
			})
			if err != nil {
				t.Fatal(err)
			}
			_, err = mgr.CreateItem(remoteBot.ID, bots.BotItem{
				Kind:        bots.ItemKindDecision,
				Status:      bots.ItemNeedsYou,
				Title:       "Approve hotfix branch push?",
				Detail:      "Unit tests and lint checks passed on Lab Studio.",
				Suggestions: []string{"Approve push", "Hold"},
			})
			if err != nil {
				t.Fatal(err)
			}
			_, err = mgr.AddAutomation(remoteBot.ID, bots.Automation{
				Title:    "Weekday PR Digest",
				Trigger:  "Schedule",
				CronExpr: "0 9 * * 1-5",
				Schedule: "Weekdays 09:00",
				Prompt:   "Summarize open PRs",
				Enabled:  true,
			})
			if err != nil {
				t.Fatal(err)
			}
			_, err = mgr.AddMemory(remoteBot.ID, "Always run CGO_ENABLED=0 go test -count=1 ./...")
			if err != nil {
				t.Fatal(err)
			}
			_, err = mgr.RegisterWorker(remoteBot.ID, bots.BotWorker{
				ChatID:   remoteBot.Chats[0].ID,
				RepoName: "cove",
				Branch:   "bot/pr-check",
				Title:    "Inspect remote diff",
				Status:   "ready",
			})
			if err != nil {
				t.Fatal(err)
			}

			auth, err := remote.NewAuthStore("")
			if err != nil {
				t.Fatal(err)
			}
			code := auth.CreatePairingCode(5 * time.Minute)
			srv := remote.NewServer(eng, auth)
			srv.SetBots(mgr, fakeRemoteBotRunner{})
			ts := httptest.NewServer(srv)
			defer ts.Close()
			defer app.Close()

			host, err := remote.PairHost(context.Background(), ts.URL, code, "Desktop Test")
			if err != nil {
				t.Fatal(err)
			}

			// Switch desktop shell to remote host and open Bots from the left nav rail.
			app.switchHost(host)
			tester.Frame()
			if err := tester.Click(app.t("bots.title")); err != nil {
				t.Fatalf("click nav bots: %v", err)
			}
			if app.sig.activePage.Peek() != "bots" || app.remoteWorkspace() == nil {
				t.Fatalf("expected remote bots page active, page=%q remote=%v", app.sig.activePage.Peek(), app.remoteWorkspace() != nil)
			}

			frameUntil(t, tester, "remote bots snapshot loaded", func() bool {
				r := app.remoteWorkspace()
				return r != nil && r.bots != nil && r.bots.loaded && len(r.bots.snap.Bots) == 1 && r.bots.activeBotID == remoteBot.ID
			})

			// Ensure local bots are strictly isolated from remote snapshot.
			r := app.remoteWorkspace()
			if r.bots.snap.Bots[0].Name != "Remote PR Reviewer" {
				t.Fatalf("unexpected remote bot: %+v", r.bots.snap.Bots[0])
			}

			// Send a message through the remote composer and wait for streamed reply via SSE.
			r.bots.composerDraft.Set("Check remote build status")
			tester.Frame()
			if err := tester.Click(app.t("chat.send")); err != nil {
				t.Fatalf("click remote send: %v", err)
			}
			frameUntil(t, tester, "remote bot streamed reply arrived via SSE", func() bool {
				b := r.bots.botByID(remoteBot.ID)
				if b == nil || len(b.Chats) == 0 {
					return false
				}
				for _, m := range b.Chats[0].Messages {
					if m.Kind == "assistant" && strings.Contains(m.Text, "all tests green") && !m.Streaming {
						return true
					}
				}
				return false
			})

			tester.Advance(300 * time.Millisecond)
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "remote-bots-main-"+tc.name+".png"), tester.Image())
			}

			// Resolve the remote Needs-You decision card.
			if err := tester.Click("Approve push"); err != nil {
				t.Fatalf("click remote needs-you action: %v", err)
			}
			frameUntil(t, tester, "remote needs-you item resolved", func() bool {
				b := mgr.BotByID(remoteBot.ID)
				return b != nil && len(b.Items) == 1 && b.Items[0].Status == bots.ItemClosed
			})

			// Exercise Inspector tabs (Memory, Security + Permission dropdown, and Diff with a worker) to verify unique keys & zero render-time signal writes.
			checkBotInspectorResize(t, app, tester, r.bots.inspectorTab, "remote-"+tc.name)
			if err := tester.Click(app.t("bots.insp.memory")); err != nil {
				t.Fatalf("click memory tab: %v", err)
			}
			tester.Frame()
			if err := tester.Click(app.t("bots.expandEditor")); err != nil {
				t.Fatal(err)
			}
			tester.Advance(250 * time.Millisecond)
			tester.Key(ui.Cmd, ui.KeyA)
			tester.Type("Mock remote instructions")
			if err := tester.Click(app.t("common.save")); err != nil {
				t.Fatal(err)
			}
			frameUntil(t, tester, "remote SOUL saved and snapshot refreshed", func() bool {
				return r.bots.snap.Bots[0].Soul == "Mock remote instructions"
			})
			if _, ok := tester.Find(app.t("bots.unsaved")); ok {
				t.Fatal("saved remote draft still marked unsaved")
			}
			tester.Key(0, ui.KeyEscape)
			tester.Advance(250 * time.Millisecond)
			if err := tester.Click("MEMORY"); err != nil {
				t.Fatal(err)
			}
			tester.Frame()
			fact := r.bots.botByID(remoteBot.ID).Memories[0]
			if err := tester.Click(fact.Fact); err != nil {
				t.Fatal(err)
			}
			tester.Advance(300 * time.Millisecond)
			r.bots.memory.editor.Set("Updated remote sample")
			tester.Frame()
			if err := tester.Click(app.t("common.save")); err != nil {
				t.Fatal(err)
			}
			frameUntil(t, tester, "remote memory edit", func() bool {
				current := r.bots.botByID(remoteBot.ID).Memories[0]
				return current.ID == fact.ID && current.Fact == "Updated remote sample" && !r.bots.memory.editing.Peek()
			})
			tester.Advance(300 * time.Millisecond)
			if err := tester.Click(app.t("bots.insp.security")); err != nil {
				t.Fatalf("click security tab: %v", err)
			}
			tester.Frame()
			// Open remote permission dropdown popover and verify Escape dismisses it cleanly.
			if err := tester.Click(app.botPermissionLabel("Ask for approval")); err != nil {
				t.Fatalf("click remote permission dropdown: %v", err)
			}
			tester.Frame()
			if r.bots.permPickBotID == "" {
				t.Fatalf("expected remote permission popover open")
			}
			tester.Key(0, ui.KeyEscape)
			tester.Frame()
			if r.bots.permPickBotID != "" {
				t.Fatalf("expected Escape to dismiss remote permission popover")
			}
			if err := tester.Click(app.t("bots.insp.diff")); err != nil {
				t.Fatalf("click diff tab: %v", err)
			}
			frameUntil(t, tester, "remote worker diff load settled without render-time signal write", func() bool {
				return r.bots.diffWorkerID != "" && !r.bots.diffLoading
			})

			// Exercise redesigned Remote Create Bot modal open, floating avatar popover, & close.
			if err := tester.Click(app.t("bots.new")); err != nil {
				t.Fatalf("click new bot: %v", err)
			}
			tester.Frame()
			if !r.bots.createOpen.Peek() {
				t.Fatalf("expected remote create bot modal to open")
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" && tc.name == "dark-en" {
				tester.Advance(250 * time.Millisecond)
				savePNG(t, filepath.Join(dir, "remote-bots-create-modal-dark-en.png"), tester.Image())
			}
			if err := tester.Click(app.t("bots.modal.linkProject")); err != nil {
				t.Fatal(err)
			}
			tester.Frame()
			if err := tester.Click("@sample-project"); err != nil {
				t.Fatal(err)
			}
			tester.Key(0, ui.KeyEscape)
			tester.Frame()
			if !r.bots.createLinkedRepos["sample-project"] {
				t.Fatal("expected a linked project before cancellation")
			}
			if err := tester.Click(app.t("common.cancel")); err != nil {
				t.Fatalf("close create bot modal: %v", err)
			}
			tester.Advance(250 * time.Millisecond)
			if err := tester.Click(app.t("bots.new")); err != nil {
				t.Fatal(err)
			}
			tester.Frame()
			if len(r.bots.createLinkedRepos) != 0 {
				t.Fatalf("new bot inherited cancelled project grants: %v", r.bots.createLinkedRepos)
			}
		})
	}
}

func TestRemoteBotsUnsupportedHostFallback(t *testing.T) {
	app, tester := newHeadlessApp(true, "zh-Hans")

	tmp := t.TempDir()
	eng, err := core.NewEngine(core.Options{
		PrefsPath: filepath.Join(tmp, "prefs.json"),
		HostName:  "Legacy Host",
		Version:   "v0.20.0",
		HookPort:  "0",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	auth, err := remote.NewAuthStore("")
	if err != nil {
		t.Fatal(err)
	}
	code := auth.CreatePairingCode(5 * time.Minute)
	// Intentionally omit srv.SetBots to simulate an older cove-serve host.
	srv := remote.NewServer(eng, auth)
	ts := httptest.NewServer(srv)
	defer ts.Close()
	defer app.Close()

	host, err := remote.PairHost(context.Background(), ts.URL, code, "Desktop Test")
	if err != nil {
		t.Fatal(err)
	}

	app.switchHost(host)
	tester.Frame()
	if err := tester.Click(app.t("bots.title")); err != nil {
		t.Fatalf("click nav bots: %v", err)
	}
	frameUntil(t, tester, "legacy host detected as unsupported", func() bool {
		r := app.remoteWorkspace()
		return r != nil && r.bots != nil && r.bots.unsupported
	})
	tester.Advance(250 * time.Millisecond)
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, "remote-bots-unsupported-dark-zh.png"), tester.Image())
	}
}
