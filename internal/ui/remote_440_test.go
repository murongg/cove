package coveui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"cove/internal/agent"
	"cove/internal/bots"
	"cove/internal/core"
	"cove/internal/remote"

	"github.com/egoist/mygo/ui"
)

func TestDesktopRemoteAdapterSnapshotIncludesClaudeCustomModels(t *testing.T) {
	claudeDir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claudeDir)
	settingsJSON := `{
		"model": "claude-desktop-custom-1",
		"availableModels": ["claude-desktop-custom-1", "claude-desktop-custom-2"]
	}`
	if err := os.WriteFile(filepath.Join(claudeDir, "settings.json"), []byte(settingsJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	repoDir := filepath.Join(t.TempDir(), "desktop-repo")
	if err := os.MkdirAll(filepath.Join(repoDir, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, ".claude", "settings.json"), []byte(`{"model":"claude-repo-local-9"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	app, _ := newHeadlessApp(false, "en")
	defer app.Close()
	app.Repos = []Repo{{ID: "r-real", Name: "desktop-repo", Path: repoDir, BaseBranch: "main"}}
	adapter := &desktopRemoteAdapter{app: app}

	snap := adapter.Snapshot()
	var claudeAgent *core.AgentInfo
	for i := range snap.Agents {
		if snap.Agents[i].ID == string(agent.ProviderClaude) {
			claudeAgent = &snap.Agents[i]
			break
		}
	}
	if claudeAgent == nil {
		t.Fatal("claude agent missing from desktopRemoteAdapter snapshot")
	}
	var ids []string
	for _, m := range claudeAgent.Models {
		ids = append(ids, m.ID)
	}
	for _, want := range []string{"claude-desktop-custom-1", "claude-desktop-custom-2", "claude-repo-local-9"} {
		if !slices.Contains(ids, want) {
			t.Errorf("expected custom Claude model %q in desktopRemoteAdapter snapshot, got %v", want, ids)
		}
	}
}

func TestRemoteNewChatAndSessionCustomModelUI(t *testing.T) {
	for _, tc := range []struct {
		name   string
		dark   bool
		locale string
	}{
		{"light-en", false, "en"},
		{"dark-zh", true, "zh-Hans"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, tester := newHeadlessApp(tc.dark, tc.locale)

			var mu sync.Mutex
			var lastCreate core.CreateThreadInput
			var lastPatch core.UpdateThreadInput
			created := false
			patched := false

			// Resolve reactive locale bindings on the UI thread before serving requests.
			claudePermissions := core.ConvertPermissionChoices(agent.ProviderClaude, app.t)
			codexPermissions := core.ConvertPermissionChoices(agent.ProviderCodex, app.t)
			mux := http.NewServeMux()
			mux.HandleFunc("GET /api/v1/snapshot", func(w http.ResponseWriter, r *http.Request) {
				json.NewEncoder(w).Encode(core.Snapshot{
					Host: core.HostInfo{Name: "Remote Studio", Online: true},
					Repos: []core.Repo{
						{ID: "repo-1", Name: "api-server", Path: "/srv/api-server", BaseBranch: "main", Branches: []string{"main", "develop"}},
					},
					Agents: []core.AgentInfo{
						{
							ID: "claude", Name: "Claude", Label: "Claude Code", Enabled: true, Installed: true,
							Models: []core.ModelOption{
								{ID: "", Label: "Default (CLI)"},
								{ID: "claude-remote-custom-4-6", Label: "claude-remote-custom-4-6", Efforts: []string{"low", "high"}},
								{ID: "sonnet", Label: "Claude Sonnet", DefaultEffort: "medium", Efforts: []string{"low", "medium", "high"}},
							},
							Permissions: claudePermissions,
						},
						{
							ID: "codex", Name: "Codex", Label: "Codex CLI", Enabled: true, Installed: true,
							Models:      []core.ModelOption{{ID: "", Label: "Default (CLI)"}, {ID: "gpt-5.4", Label: "GPT-5.4"}},
							Permissions: codexPermissions,
						},
					},
					Threads: []core.Thread{
						{
							ID: "th-1", RepoID: "repo-1", RepoName: "api-server", Title: "Existing Remote Session",
							Branch: "feat/demo", Provider: "claude", Model: "Claude Sonnet", ModelID: "sonnet",
							PermissionMode: agent.DefaultPermissionMode(agent.ProviderClaude), Status: "ready",
						},
					},
					EventSeq: 1,
				})
			})
			mux.HandleFunc("GET /api/v1/events", func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, ": connected\n\n")
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			})
			mux.HandleFunc("GET /api/v1/threads/th-1", func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				mdlID := "sonnet"
				mdlLbl := "Claude Sonnet"
				if patched && lastPatch.ModelID != "" {
					mdlID = lastPatch.ModelID
					mdlLbl = lastPatch.ModelLabel
				}
				mu.Unlock()
				json.NewEncoder(w).Encode(core.Thread{
					ID: "th-1", RepoID: "repo-1", RepoName: "api-server", Title: "Existing Remote Session",
					Branch: "feat/demo", Provider: "claude", Model: mdlLbl, ModelID: mdlID,
					PermissionMode: agent.DefaultPermissionMode(agent.ProviderClaude), Status: "ready",
					Messages: []core.Message{{ID: "m1", Role: "user", Text: "Hello remote"}},
				})
			})
			mux.HandleFunc("PATCH /api/v1/threads/th-1", func(w http.ResponseWriter, r *http.Request) {
				var in core.UpdateThreadInput
				_ = json.NewDecoder(r.Body).Decode(&in)
				mu.Lock()
				lastPatch = in
				patched = true
				mu.Unlock()
				json.NewEncoder(w).Encode(core.Thread{
					ID: "th-1", RepoID: "repo-1", RepoName: "api-server", Title: "Existing Remote Session",
					Branch: "feat/demo", Provider: "claude", Model: in.ModelLabel, ModelID: in.ModelID,
					Effort: in.Effort, PermissionMode: agent.DefaultPermissionMode(agent.ProviderClaude), Status: "ready",
				})
			})
			mux.HandleFunc("POST /api/v1/threads", func(w http.ResponseWriter, r *http.Request) {
				var in core.CreateThreadInput
				_ = json.NewDecoder(r.Body).Decode(&in)
				mu.Lock()
				lastCreate = in
				created = true
				mu.Unlock()
				json.NewEncoder(w).Encode(core.Thread{
					ID: "th-new", RepoID: "repo-1", RepoName: "api-server", Title: "Created",
					Branch: "main", Provider: in.Provider, Model: in.ModelLabel, Status: "ready",
				})
			})
			mux.HandleFunc("GET /api/v1/threads/th-new", func(w http.ResponseWriter, r *http.Request) {
				json.NewEncoder(w).Encode(core.Thread{ID: "th-new", Title: "Created", Provider: "claude", Status: "ready"})
			})
			mux.HandleFunc("GET /api/v1/repos/repo-1/worktrees", func(w http.ResponseWriter, r *http.Request) {
				json.NewEncoder(w).Encode(map[string]any{"worktrees": []core.WorktreeEntry{}})
			})

			srv := httptest.NewServer(mux)
			defer srv.Close()
			defer app.Close()

			host := remote.Host{URL: srv.URL, Name: "Remote Studio", Token: "tok"}
			app.saveHosts([]remote.Host{host})
			app.switchHost(host)

			r := app.remoteWorkspace()
			frameUntil(t, tester, "remote session loaded", func() bool {
				return r != nil && r.online && r.details["th-1"] != nil
			})

			// 1. Existing remote session: open model picker, verify remote custom Claude model
			// is listed, and apply a manually entered custom model ID.
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "remote-440-session-"+tc.name+".png"), tester.Image())
			}
			mdlBtnLabel := r.remoteModelDisplayLabel("claude", "sonnet", "", false) + " ▾"
			if err := tester.Click(mdlBtnLabel); err != nil {
				t.Fatalf("open remote session model picker (%q): %v (texts=%q)", mdlBtnLabel, err, tester.Texts())
			}
			tester.Advance(250 * time.Millisecond)
			if !tester.HasText("claude-remote-custom-4-6") {
				t.Fatalf("expected remote custom Claude model in session model picker, texts=%q", tester.Texts())
			}
			if err := tester.Focus(app.t("model.customPlaceholder")); err != nil {
				t.Fatalf("focus custom model input in session picker: %v", err)
			}
			tester.Type("my-proxy/claude-opus-custom")
			if err := tester.Click(app.t("model.customApply")); err != nil {
				t.Fatalf("click apply custom model in session picker: %v", err)
			}
			frameUntil(t, tester, "remote session patched with custom model", func() bool {
				mu.Lock()
				defer mu.Unlock()
				return patched && lastPatch.ModelID == "my-proxy/claude-opus-custom"
			})

			// 2. Open Remote New Chat tab: verify 4 suggestion cards, repo/branch/permission pills,
			// Main Dir mode, and custom model ID entry.
			tester.Key(ui.Cmd, ui.KeyT)
			tester.Advance(250 * time.Millisecond)

			if !tester.HasText(app.t("blank.suggestion1")) || !tester.HasText(app.t("blank.suggestion4")) {
				t.Fatalf("expected 4 suggestion cards on remote new chat, texts=%q", tester.Texts())
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "remote-440-newchat-"+tc.name+".png"), tester.Image())
			}

			// Clicking a suggestion card fills the remote new-chat composer draft.
			if err := tester.Click(app.t("blank.suggestion1")); err != nil {
				t.Fatalf("click suggestion card: %v", err)
			}
			tester.Frame()
			if r.draft("").Peek() != app.t("blank.suggestion1") {
				t.Fatalf("expected draft populated from suggestion, got %q", r.draft("").Peek())
			}

			// Switch to Main Dir mode and verify launch CTA updates to Start in main dir.
			if err := tester.Click(app.t("blank.modeMainRepo")); err != nil {
				t.Fatalf("click Main Dir mode: %v", err)
			}
			tester.Advance(200 * time.Millisecond)
			if _, ok := tester.Find(app.t("blank.startMainRepo")); !ok {
				t.Fatalf("expected Start in main dir CTA, texts=%q", tester.Texts())
			}

			// Open Agent & Model picker on Remote New Chat: verify remote custom Claude model
			// appears AND custom model ID input applies cleanly.
			if err := tester.Click("Claude ▾"); err != nil {
				t.Fatalf("open remote new chat agent/model picker: %v (texts=%q)", err, tester.Texts())
			}
			tester.Advance(250 * time.Millisecond)
			if !tester.HasText("claude-remote-custom-4-6") {
				t.Fatalf("expected remote custom Claude model in new-chat picker, texts=%q", tester.Texts())
			}
			if err := tester.Focus(app.t("model.customPlaceholder")); err != nil {
				t.Fatalf("focus custom model input in new-chat picker: %v", err)
			}
			tester.Type("claude-custom-newchat-1")
			if err := tester.Click(app.t("model.customApply")); err != nil {
				t.Fatalf("apply custom model in new-chat picker: %v", err)
			}
			tester.Advance(200 * time.Millisecond)

			// Pick permission mode on Remote New Chat.
			defaultPermLbl, _ := app.composerMode(ProviderClaude, agent.DefaultPermissionMode(agent.ProviderClaude), "", "")
			if err := tester.Click(defaultPermLbl + " ▾"); err != nil {
				t.Fatalf("open new-chat permission picker: %v (texts=%q)", err, tester.Texts())
			}
			tester.Advance(200 * time.Millisecond)
			autoPermLbl, _ := app.composerMode(ProviderClaude, agent.ModeClaudeAcceptEdits, "", "")
			if err := tester.Click(autoPermLbl); err != nil {
				t.Fatalf("pick permission mode %q: %v (texts=%q)", autoPermLbl, err, tester.Texts())
			}
			tester.Advance(200 * time.Millisecond)

			// Submit Remote New Chat in Main Dir mode.
			if err := tester.Click(app.t("blank.startMainRepo")); err != nil {
				t.Fatalf("click Start in main dir: %v", err)
			}
			frameUntil(t, tester, "remote thread created with custom model & permission", func() bool {
				mu.Lock()
				defer mu.Unlock()
				return created
			})
			mu.Lock()
			gotCreate := lastCreate
			mu.Unlock()
			if gotCreate.WorkspaceMode != "main" {
				t.Errorf("WorkspaceMode = %q, want main", gotCreate.WorkspaceMode)
			}
			if gotCreate.ModelID == nil || *gotCreate.ModelID != "claude-custom-newchat-1" {
				t.Errorf("ModelID = %v, want claude-custom-newchat-1", gotCreate.ModelID)
			}
			if gotCreate.PermissionMode != string(agent.ModeClaudeAcceptEdits) {
				t.Errorf("PermissionMode = %q, want %q", gotCreate.PermissionMode, agent.ModeClaudeAcceptEdits)
			}
		})
	}
}

func TestRemoteBotComposerControlsAndCustomModelPicker(t *testing.T) {
	mockCLIPath(t, ProviderClaude)
	claudeDir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claudeDir)
	if err := os.WriteFile(filepath.Join(claudeDir, "settings.json"), []byte(`{"model":"claude-host-bot-custom-1"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name   string
		dark   bool
		locale string
	}{
		{"light-en", false, "en"},
		{"dark-zh", true, "zh-Hans"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, tester := newHeadlessApp(tc.dark, tc.locale)

			tmp := t.TempDir()
			eng, err := core.NewEngine(core.Options{
				PrefsPath: filepath.Join(tmp, "prefs.json"),
				HostName:  "Remote Bot Studio",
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
			remoteBot, err := mgr.CreateBot(bots.CreateBotInput{
				Name:      "Release Bot",
				Avatar:    "penguin",
				Provider:  "claude",
				OwnerName: "Owner",
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := mgr.SetAutoResetMode(remoteBot.ID, bots.AutoResetIdle12h); err != nil {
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

			app.switchHost(host)
			tester.Frame()
			if err := tester.Click(app.t("bots.title")); err != nil {
				t.Fatalf("click bots nav: %v", err)
			}
			r := app.remoteWorkspace()
			frameUntil(t, tester, "remote bot loaded", func() bool {
				return r != nil && r.bots != nil && r.bots.loaded && len(r.bots.snap.Bots) == 1 && len(r.bots.snap.Agents) > 0
			})
			tester.Advance(250 * time.Millisecond)

			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "remote-440-bot-composer-"+tc.name+".png"), tester.Image())
			}

			// Verify remote Bot composer parity controls exist:
			// attach files, quick worker, quick schedule, idle auto-reset badge, model button, permission button.
			for _, label := range []string{
				app.t("chat.attachFiles"),
				app.t("bots.quickWorker"),
				app.t("bots.quickSchedule"),
				app.t("bots.autoResetTitle") + " · " + app.t("bots.autoResetIdle12h"),
			} {
				if _, ok := tester.Find(label); !ok {
					t.Errorf("missing remote bot composer control %q (texts=%q)", label, tester.Texts())
				}
			}

			// Clicking Quick Schedule inserts the schedule prompt into the composer draft.
			if err := tester.Click(app.t("bots.quickSchedule")); err != nil {
				t.Fatalf("click quick schedule: %v", err)
			}
			tester.Frame()
			if r.bots.composerDraft.Peek() != app.t("bots.quickSchedulePrompt") {
				t.Fatalf("quick schedule draft = %q, want %q", r.bots.composerDraft.Peek(), app.t("bots.quickSchedulePrompt"))
			}

			// Open Remote Bot model picker from composer: verify host's custom Claude model
			// from CLAUDE_CONFIG_DIR/settings.json is shown AND custom model ID input works!
			if err := tester.Click("Claude ▾"); err != nil {
				t.Fatalf("click remote bot composer model button: %v (texts=%q)", err, tester.Texts())
			}
			tester.Advance(250 * time.Millisecond)
			if !tester.HasText("claude-host-bot-custom-1") {
				t.Fatalf("expected remote host custom Claude model in bot model picker, texts=%q", tester.Texts())
			}
			if err := tester.Focus(app.t("model.customPlaceholder")); err != nil {
				t.Fatalf("focus custom model input in remote bot picker: %v", err)
			}
			tester.Type("claude-bot-manual-4-6")
			if err := tester.Click(app.t("model.customApply")); err != nil {
				t.Fatalf("apply custom model in remote bot picker: %v", err)
			}
			frameUntil(t, tester, "remote bot patched with custom model ID", func() bool {
				b := mgr.BotByID(remoteBot.ID)
				return b != nil && b.Model == "claude-bot-manual-4-6"
			})

			// Open Remote Create Bot modal and verify remote host custom Claude model & custom model ID picker.
			if err := tester.Click(app.t("bots.new")); err != nil {
				t.Fatalf("open remote create bot modal: %v", err)
			}
			tester.Advance(250 * time.Millisecond)
			if err := tester.Click(app.t("model.default")); err != nil {
				t.Fatalf("open remote create bot model picker: %v (texts=%q)", err, tester.Texts())
			}
			tester.Advance(250 * time.Millisecond)
			if !tester.HasText("claude-host-bot-custom-1") {
				t.Fatalf("expected remote custom Claude model in remote create bot modal, texts=%q", tester.Texts())
			}
			if err := tester.Click("claude-host-bot-custom-1"); err != nil {
				t.Fatalf("select remote custom Claude model in create modal: %v", err)
			}
			tester.Advance(200 * time.Millisecond)
			if r.bots.createModel != "claude-host-bot-custom-1" {
				t.Fatalf("createModel = %q, want claude-host-bot-custom-1", r.bots.createModel)
			}
		})
	}
}
