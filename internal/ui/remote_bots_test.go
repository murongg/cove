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
	"github.com/egoist/mygo/ui/markdown"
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

func attachSyntheticRemoteBots(app *App, snap remote.BotsSnapshot) *remoteWorkspace {
	host := remote.Host{URL: "http://127.0.0.1:0", Name: "Synthetic Remote"}
	app.switchHost(host)
	r := app.remoteWorkspace()
	rb := r.ensureBots()
	rb.loaded = true
	rb.unsupported = false
	rb.applySnapshot(snap)
	app.setActivePage("bots")
	return r
}

func TestRemoteBotsMarkdownIsolatesLocalFilesystemAndWorkspace(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{"light", false},
		{"dark", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, tester := newHeadlessApp(tc.dark, "en")
			defer app.Close()

			wt := t.TempDir()
			localFile := filepath.Join(wt, "secret-local.go")
			if err := os.WriteFile(localFile, []byte("package secret\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			th := app.activeThread()
			th.WorktreePath = wt
			if repo := app.repoByID(th.RepoID); repo != nil {
				repo.RemoteHost = "github.com"
				repo.RemoteSlug = "acme/local-repo"
			}

			var openedURLs []string
			var openedEditor []string
			app.openURLFunc = func(u string) { openedURLs = append(openedURLs, u) }
			app.openEditorFileFunc = func(_ int, path string, _, _ int) { openedEditor = append(openedEditor, path) }

			fileURI := "file://" + filepath.ToSlash(localFile)
			msgText := strings.Join([]string{
				"[Local Relative](secret-local.go)",
				"[Local URI](" + fileURI + ")",
				"`secret-local.go:1`",
				"#42",
				"[Remote Docs](https://example.com/docs)",
			}, "\n\n")

			attachSyntheticRemoteBots(app, remote.BotsSnapshot{
				Bots: []*bots.Bot{{
					ID:       "rbot-1",
					Name:     "Remote Reviewer",
					Avatar:   "whale",
					Provider: "claude",
					Chats: []bots.BotChat{{
						ID:    "rchat-1",
						Title: "General",
						Messages: []bots.BotMessage{{
							ID:   "rmsg-1",
							Kind: "assistant",
							Text: msgText,
						}},
					}},
				}},
			})
			tester.Frame()

			// Verify clicking local file links, inline code file refs, and bare #42
			// in remote bot Markdown NEVER touches the local filesystem or hidden local workspace.
			for _, label := range []string{"Local Relative", "Local URI", "secret-local.go:1", "#42"} {
				rect, ok := tester.Find(label)
				if !ok {
					t.Fatalf("expected paragraph %q to render, got %q", label, tester.Texts())
				}
				pt := ui.Point{X: rect.X + 8, Y: rect.Center().Y}
				tester.ClickAt(pt)
				tester.Frame()
				tester.RightClickAt(pt)
				tester.Frame()
				if tester.HasText(app.t("link.openFile")) || tester.HasText(app.t("link.previewInPanel")) || tester.HasText(app.t("link.revealInFinder")) {
					t.Fatalf("remote bot markdown link %q exposed local file context menu", label)
				}
				tester.Key(0, ui.KeyEscape)
				tester.Frame()
			}
			if app.PreviewFile != nil || app.ShowDiff || app.LightboxImagePath != "" {
				t.Fatalf("remote bot markdown opened local preview/diff/lightbox: preview=%v diff=%v lightbox=%q", app.PreviewFile != nil, app.ShowDiff, app.LightboxImagePath)
			}
			if len(openedURLs) != 0 || len(openedEditor) != 0 {
				t.Fatalf("remote bot markdown opened local/workspace targets: urls=%v editor=%v", openedURLs, openedEditor)
			}

			// External https:// links in remote bot Markdown still open cleanly.
			docsRect, ok := tester.Find("Remote Docs")
			if !ok {
				t.Fatalf("expected Remote Docs link to render, got %q", tester.Texts())
			}
			tester.ClickAt(ui.Point{X: docsRect.X + 8, Y: docsRect.Center().Y})
			tester.Frame()
			if len(openedURLs) != 1 || openedURLs[0] != "https://example.com/docs" {
				t.Fatalf("expected external docs link to open, got %v", openedURLs)
			}

			// Directly verify remoteMarkdownOptions strips every local handler.
			opts := app.remoteMarkdownOptions()
			if opts == nil {
				t.Fatal("expected non-nil remote markdown options")
			}
			if opts.LoadImage != nil || opts.Block != nil || opts.HTML != nil || opts.CodeLink != nil || opts.Resolve != nil || opts.Preview != nil || opts.LinkIcon != nil {
				t.Fatalf("remoteMarkdownOptions must omit local handlers: %+v", opts)
			}
			openedURLs = nil
			if opts.OnLink != nil {
				opts.OnLink(fileURI)
				opts.OnLink("secret-local.go")
				if len(openedURLs) != 0 {
					t.Fatalf("remote OnLink must ignore local paths/URIs, got %v", openedURLs)
				}
				opts.OnLink("https://example.com/guide")
				if len(openedURLs) != 1 || openedURLs[0] != "https://example.com/guide" {
					t.Fatalf("remote OnLink should open https URL, got %v", openedURLs)
				}
			}
			var _ *markdown.Options = opts
		})
	}
}

func TestRemoteBotsWorklogToggleExpandsAndCollapses(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{"light", false},
		{"dark", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, tester := newHeadlessApp(tc.dark, "en")
			defer app.Close()

			r := attachSyntheticRemoteBots(app, remote.BotsSnapshot{
				Bots: []*bots.Bot{{
					ID:       "rbot-wl",
					Name:     "Remote Ops",
					Avatar:   "penguin",
					Provider: "claude",
					Chats: []bots.BotChat{{
						ID:    "rchat-wl",
						Title: "General",
						Messages: []bots.BotMessage{{
							ID:         "rmsg-wl-1",
							Kind:       "assistant",
							Text:       "All remote checks finished.",
							DurationMS: 12000,
							Thinking:   "Synthetic remote trace output",
							ToolCalls: []bots.BotToolCall{
								{Label: "Run suite", Command: "go test ./internal/...", Done: true},
							},
						}},
					}},
				}},
			})
			tester.Frame()

			summary := app.tf("bots.worklog.workedWithTools", map[string]any{"duration": "12s", "count": 1})
			if !tester.HasText(summary) {
				t.Fatalf("expected worklog summary %q to render, got %q", summary, tester.Texts())
			}
			if tester.HasText("Synthetic remote trace output") {
				t.Fatal("worklog body should start collapsed")
			}

			if err := tester.Click(summary); err != nil {
				t.Fatalf("click remote worklog toggle: %v", err)
			}
			tester.Frame()

			if !tester.HasText("Synthetic remote trace output") || !tester.HasText("go test ./internal/...") {
				t.Fatalf("clicking remote worklog did not expand body, texts=%q", tester.Texts())
			}
			if app.bots != nil && app.bots.expandedWorklog["rmsg-wl-1"] {
				t.Fatal("remote worklog toggle leaked into local bots expandedWorklog state")
			}
			if !r.bots.expandedWorklog["rmsg-wl-1"] {
				t.Fatal("expected remote worklog state recorded on remoteBotsState")
			}

			if err := tester.Click(summary); err != nil {
				t.Fatalf("collapse remote worklog toggle: %v", err)
			}
			tester.Frame()

			if tester.HasText("Synthetic remote trace output") {
				t.Fatal("second click did not collapse remote worklog body")
			}
		})
	}
}

func TestRemoteBotsShortcutsAndToggleDiffPanelIsolation(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{"light", false},
		{"dark", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, tester := newHeadlessApp(tc.dark, "en")
			defer app.Close()

			r := attachSyntheticRemoteBots(app, remote.BotsSnapshot{
				Bots: []*bots.Bot{{
					ID:       "rbot-sc",
					Name:     "Remote Shortcuts",
					Avatar:   "whale",
					Provider: "claude",
					Chats: []bots.BotChat{{
						ID:    "rchat-sc",
						Title: "General",
					}},
				}},
			})
			r.tabs = []string{"remote-tab-1", "remote-tab-2"}
			r.active = "remote-tab-2"
			r.split = false
			r.diff = false
			tester.Frame()

			// On remote-bots: Cmd+W / CloseActiveTab must not close hidden remote workspace tabs.
			tester.Key(ui.Cmd, ui.KeyW)
			app.CloseActiveTab()
			tester.Frame()
			if len(r.tabs) != 2 || r.active != "remote-tab-2" {
				t.Fatalf("Cmd+W mutated hidden remote workspace tabs on remote-bots: tabs=%v active=%q", r.tabs, r.active)
			}

			// Cmd+T / Cmd+N / NewTab must not mutate hidden remote workspace tabs.
			tester.Key(ui.Cmd, ui.KeyT)
			tester.Key(ui.Cmd, ui.KeyN)
			app.NewTab()
			tester.Frame()
			if len(r.tabs) != 2 || r.active != "remote-tab-2" {
				t.Fatalf("Cmd+T/N mutated hidden remote workspace tabs on remote-bots: tabs=%v active=%q", r.tabs, r.active)
			}

			// Cmd+\ / ToggleSplit must not toggle hidden remote split state.
			tester.Key(ui.Cmd, ui.KeyBackslash)
			app.ToggleSplit()
			tester.Frame()
			if r.split {
				t.Fatal("Cmd+\\ toggled hidden remote split on remote-bots")
			}

			// Cmd+1..9 must not switch hidden remote workspace tabs.
			tester.Key(ui.Cmd, ui.Key1)
			tester.Frame()
			if r.active != "remote-tab-2" {
				t.Fatalf("Cmd+1 switched hidden remote workspace tab to %q on remote-bots", r.active)
			}

			// Cmd+D and direct ToggleDiffPanel() toggle remote bots inspector, not hidden remote diff.
			initialInsp := r.bots.inspectorOpen
			tester.Key(ui.Cmd, ui.KeyD)
			tester.Frame()
			if r.bots.inspectorOpen == initialInsp || r.diff || app.activePage != "bots" {
				t.Fatalf("Cmd+D on remote-bots did not toggle remote inspector cleanly: insp=%v diff=%v page=%q", r.bots.inspectorOpen, r.diff, app.activePage)
			}
			app.ToggleDiffPanel()
			tester.Frame()
			if r.bots.inspectorOpen != initialInsp || r.diff || app.activePage != "bots" {
				t.Fatalf("ToggleDiffPanel() on remote-bots did not toggle remote inspector cleanly: insp=%v diff=%v page=%q", r.bots.inspectorOpen, r.diff, app.activePage)
			}

			// Switch back to local host and verify ToggleDiffPanel / workspace methods respect page guards.
			app.switchHost(remote.Host{})
			app.setActivePage("bots")
			app.ShowDiff = false
			tester.Frame()
			localInsp := app.ensureBotsState().inspectorOpen
			app.ToggleDiffPanel()
			tester.Frame()
			if app.ensureBotsState().inspectorOpen == localInsp || app.ShowDiff || app.activePage != "bots" {
				t.Fatalf("ToggleDiffPanel() on local bots leaked into workspace diff or changed page: insp=%v diff=%v page=%q", app.ensureBotsState().inspectorOpen, app.ShowDiff, app.activePage)
			}

			for _, page := range []string{"inbox", "agents"} {
				app.setActivePage(page)
				app.ShowDiff = false
				tabsBefore := len(app.focusedPane().Tabs)
				panesBefore := len(app.Panes)
				tester.Frame()

				app.ToggleDiffPanel()
				app.NewTab()
				app.CloseActiveTab()
				app.ToggleSplit()
				tester.Frame()

				if app.activePage != page || app.ShowDiff || len(app.focusedPane().Tabs) != tabsBefore || len(app.Panes) != panesBefore {
					t.Fatalf("workspace methods leaked on %q page: page=%q diff=%v tabs=%d->%d panes=%d->%d",
						page, app.activePage, app.ShowDiff, tabsBefore, len(app.focusedPane().Tabs), panesBefore, len(app.Panes))
				}
			}

			// Settings blocks direct workspace shortcuts/menu actions cleanly.
			app.setActivePage("")
			app.ShowDiff = false
			tabsBefore := len(app.focusedPane().Tabs)
			panesBefore := len(app.Panes)
			sidebarBefore := app.SidebarHidden
			app.OpenSettings()
			tester.Frame()

			app.ToggleDiffPanel()
			app.ToggleSidebar()
			app.NewTab()
			app.CloseActiveTab()
			app.ToggleSplit()
			tester.Frame()

			if !app.ShowSettings || app.ShowDiff || app.SidebarHidden != sidebarBefore || len(app.focusedPane().Tabs) != tabsBefore || len(app.Panes) != panesBefore {
				t.Fatalf("workspace methods bypassed Settings guard: settings=%v diff=%v sidebar=%v tabs=%d panes=%d",
					app.ShowSettings, app.ShowDiff, app.SidebarHidden, len(app.focusedPane().Tabs), len(app.Panes))
			}
		})
	}
}

func TestRemoteBotTriggerHeaders(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		name           string
		dark           bool
		locale         string
		wantLookAround string
	}{
		{"light-en", false, "en", "Look around"},
		{"dark-zh", true, "zh-Hans", "定期巡检"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, tester := newHeadlessApp(tc.dark, tc.locale)
			defer app.Close()

			attachSyntheticRemoteBots(app, remote.BotsSnapshot{
				Bots: []*bots.Bot{{
					ID:       "rbot-trig",
					Name:     "Remote Ops",
					Avatar:   "penguin",
					Provider: "claude",
					Chats: []bots.BotChat{{
						ID:    "rchat-trig",
						Title: "General",
						Messages: []bots.BotMessage{
							{
								ID:           "auto-r1",
								Kind:         "assistant",
								TriggerKind:  bots.TriggerAutomation,
								TriggerLabel: "Remote digest",
								Text:         "Synthetic remote digest body.",
								CreatedAt:    now.Add(-5 * time.Minute),
							},
							{
								ID:        "look-r1",
								Kind:      "assistant",
								Text:      "**[Look around]**\n\nSynthetic remote idle check.",
								CreatedAt: now,
							},
						},
					}},
				}},
			})
			tester.Frame()

			if !tester.HasText("Remote digest") || !tester.HasText(tc.wantLookAround) {
				t.Fatalf("expected remote trigger headers, got %q", tester.Texts())
			}
			if tester.HasText("[Look around]") {
				t.Fatal("legacy '[Look around]' bracketed text should not render in remote bot transcript")
			}
			if !tester.HasText("Synthetic remote digest body.") || !tester.HasText("Synthetic remote idle check.") {
				t.Fatalf("expected clean remote bodies, got %q", tester.Texts())
			}
		})
	}
}
