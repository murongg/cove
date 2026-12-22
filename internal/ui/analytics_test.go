package coveui

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cove/internal/agent"
	"cove/internal/config"
	"cove/internal/git"
	"cove/internal/remote"

	"github.com/egoist/mygo/ui"
)

func TestAnalyticsDefaultAndOptOut(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	prefs := config.DefaultPreferences()
	prefs.Onboarded = true
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	for i, locale := range []string{"en", "zh-Hans"} {
		app := NewApp()
		app.DisableLiveTerminal()
		app.AppVersion = "v1.2.3"
		prefs.ThemeMode = i + 1
		app.ApplyPreferences(path, prefs)
		app.StartAnalytics(server.URL+"/track", "td_pub_mock")
		if (app.analytics.client != nil) != (i == 0) {
			t.Fatal("release should start analytics unless previously disabled")
		}
		app.SetLocale(locale)
		app.OpenSettings()
		tester := ui.NewTester(app.View, 1320, 840)
		tester.SetLocale(locale)
		if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
			savePNG(t, filepath.Join(dir, "analytics-"+locale+".png"), tester.Image())
		}
		if err := tester.Click(app.t("settings.general.analytics")); err != nil {
			t.Fatal(err)
		}
		var err error
		prefs, err = config.Load(path)
		if err != nil || (app.analytics.client != nil) != (i == 1) {
			t.Fatalf("unexpected analytics state after toggle: %v", err)
		}
		app.Close()
	}
	app := NewApp()
	app.DisableLiveTerminal()
	defer app.Close()
	app.ApplyPreferences("", prefs)
	app.StartAnalytics(server.URL+"/track", "td_pub_mock")
	if app.analytics.client != nil {
		t.Fatal("dev build started analytics")
	}
}

func TestAnalyticsOptOutDuringSetup(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("sent statistics despite setup opt-out")
	}))
	defer server.Close()
	app := NewApp()
	app.DisableLiveTerminal()
	defer app.Close()
	app.AppVersion = "v1.2.3"
	path := filepath.Join(t.TempDir(), "preferences.json")
	app.ApplyPreferences(path, config.DefaultPreferences())
	app.StartAnalytics(server.URL+"/track", "td_pub_mock")
	app.OnboardingStep = 1
	app.ThemeMode = 2
	tester := ui.NewTester(app.View, 880, 580)
	tester.SetLocale("zh-Hans")
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, "analytics-setup-zh.png"), tester.Image())
	}
	if err := tester.Click(app.t("settings.general.analytics")); err != nil {
		t.Fatal(err)
	}
	finish := app.tf("onboarding.finish", map[string]any{"count": app.enabledAgentCount()})
	if err := tester.Click(finish); err != nil || app.ShowOnboarding {
		t.Fatalf("finish setup: %v", err)
	}
	if app.analytics.client != nil || app.sig.analyticsOn.Peek() {
		t.Fatal("enabled analytics despite setup opt-out")
	}
	th := &Thread{StartedAt: time.Now()}
	app.trackTurnStart(th)
	if th.analyticsDay != "" || th.finishAnalytics != nil {
		t.Fatal("tracked a chat while opted out")
	}
}

func TestAnalyticsStalledRequestDoesNotBlockChat(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-release
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	defer close(release)
	app, tester := newHeadlessApp(false, "en")
	defer app.Close()
	app.AppVersion = "v1.2.3"
	app.StartAnalytics(server.URL+"/track", "td_pub_mock")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("analytics request never reached the mock service")
	}
	for range 200 {
		app.track("diff_opened")
	}
	runner := &mockQueueRunner{started: make(chan *controllableTurn, 1)}
	app.Runner = runner
	th := app.activeThread()
	th.IsDemo = false
	th.WorktreePath = t.TempDir()
	th.Messages = nil
	app.activeTab().ComposerInput = "mock task"
	app.Sync()
	tester.Frame()
	if err := tester.Click("Send"); err != nil {
		t.Fatal(err)
	}
	turn := waitTurnStart(t, tester, runner.started)
	close(turn.release)
	frameUntil(t, tester, "chat completion", func() bool { return th.RunHandle == nil })
	if !tester.HasText("Finished: mock task") || app.pendingToast != "" {
		t.Fatal("expected the chat response without an analytics error")
	}
}

func TestAnalyticsChatActivity(t *testing.T) {
	check := func(th *Thread, activity, mode string) {
		t.Helper()
		if got := th.recordTurnStart(); got.ChatActivity != activity || got.ChatMode != mode {
			t.Fatalf("got %+v, want activity %q, mode %q", got, activity, mode)
		}
	}
	day := time.Date(2026, 1, 2, 23, 59, 0, 0, time.Local)
	pair := []*Message{{ID: "u", IsUser: true, Text: "mock task"}, {ID: "a"}}
	check(&Thread{StartedAt: day, Workspace: WorkspaceWorktree, Messages: pair}, "new", "worktree")
	check(&Thread{StartedAt: day, Workspace: WorkspaceMainRepo, Messages: pair}, "new", "main")
	check(&Thread{StartedAt: day, SessionID: "mock-session", Messages: pair}, "returning", "")
	check(&Thread{StartedAt: day, ExternalSource: "mock", Messages: pair}, "returning", "")
	check(&Thread{StartedAt: day, ImportedDir: new(string), Messages: pair}, "returning", "")
	check(&Thread{StartedAt: day, Messages: append(pair, pair...)}, "returning", "")

	path := filepath.Join(t.TempDir(), "preferences.json")
	app := NewApp()
	app.DisableLiveTerminal()
	app.ApplyPreferences(path, config.Preferences{Onboarded: true})
	th := &Thread{ID: "mock", Provider: ProviderCodex, Workspace: WorkspaceQuick, StartedAt: day, Messages: pair}
	app.Threads = []*Thread{th}
	check(th, "new", "quick")
	th.Provider = ProviderClaude
	check(th, "follow_up", "")
	app.Close()
	p, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	app = NewApp()
	app.DisableLiveTerminal()
	defer app.Close()
	app.ApplyPreferences(path, p)
	th = app.threadByID("mock")
	if th == nil {
		t.Fatal("missing restored chat")
	}
	th.StartedAt = day
	check(th, "follow_up", "")
	th.StartedAt = day.Add(time.Minute)
	check(th, "returning", "")
	check(th, "follow_up", "")
}

func TestAnalyticsDesktopEvents(t *testing.T) {
	requests := make(chan string, 16)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/track" || r.Header.Get("trackdock-client-id") != "td_pub_mock" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("unexpected Trackdock request")
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		requests <- string(body)
	}))
	defer server.Close()
	app := NewApp()
	app.DisableLiveTerminal()
	defer app.Close()
	app.AppVersion = "v1.2.3"
	app.ApplyPreferences("", config.DefaultPreferences())
	app.StartAnalytics(server.URL+"/track", "td_pub_mock")
	app.OnboardingStep = 1
	tester := ui.NewTester(app.View, 880, 580)
	tester.SetLocale("en")
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, "analytics-setup.png"), tester.Image())
	}
	if !app.sig.analyticsOn.Peek() || app.analytics.client != nil {
		t.Fatal("default to on but wait for setup to finish before sending")
	}
	finish := app.tf("onboarding.finish", map[string]any{"count": app.enabledAgentCount()})
	if err := tester.Click(finish); err != nil || app.ShowOnboarding {
		t.Fatalf("finish setup: %v", err)
	}
	info := git.RepoInfo{Root: "/private-fixture", Name: "private-fixture", IsGit: true}
	app.registerRealRepo(info)
	app.registerRealRepo(info)
	app.toggleTerminalTrayForTab(&ChatTab{ThreadID: "mock"})
	app.applyResidentStatus(remote.SyncStatus{Devices: 1, PairedDevices: []remote.PublicDevice{{ID: "private-fixture", PairedAt: time.Now().Add(-time.Hour)}}})
	status := remote.SyncStatus{Devices: 1, PairedDevices: []remote.PublicDevice{{ID: "private-fixture", PairedAt: app.analytics.lastPair.Add(time.Second)}}}
	app.applyResidentStatus(status)
	app.applyResidentStatus(status)
	app.trackTurnStart(&Thread{IsDemo: true})
	th := &Thread{
		ID: "private-fixture", Title: "private-fixture", ModelID: "private-fixture",
		Provider: ProviderCodex, StartedAt: time.Now(), WorktreePath: "/private-fixture",
		Messages: []*Message{{IsUser: true, Text: "private-fixture"}, {}},
	}
	app.trackTurnStart(th)
	msg := &Message{Text: "private-fixture", outcome: agent.TurnFailed}
	app.applyAgentEvent(th, msg, agent.Event{Kind: agent.EventDone}, nil, false)
	th.Provider = "private-fixture"
	th.SessionID = "private-fixture"
	app.trackTurnStart(th)
	th.RunHandle = agent.NewInteractiveRunHandle(func() {}, make(chan struct{}), nil)
	th.cancelTurn()
	want := []string{"app_opened", "onboarding_completed", "repo_added", "terminal_opened", "device_paired", "agent_turn_started", "agent_turn_finished", "agent_turn_started", "agent_turn_finished"}
	var names, outcomes []string
	deadline := time.After(5 * time.Second)
	for len(names) < len(want) {
		select {
		case raw := <-requests:
			if strings.Contains(raw, "private-fixture") || strings.Contains(raw, `"deviceId"`) || strings.Contains(raw, `"profileId"`) {
				t.Fatal("private data in payload")
			}
			var batch []struct {
				Type    string
				Payload struct {
					Name, Source string
					Timestamp    int64
					Properties   map[string]any
				}
			}
			if err := json.Unmarshal([]byte(raw), &batch); err != nil {
				t.Fatal(err)
			}
			for _, event := range batch {
				p := event.Payload
				if event.Type != "track" || p.Source != "desktop" || p.Timestamp == 0 || p.Properties["version"] != app.AppVersion {
					t.Fatalf("invalid event: %+v", event)
				}
				names = append(names, p.Name)
				if p.Name == "agent_turn_started" {
					activity, mode := "follow_up", any(nil)
					if len(outcomes) == 0 {
						activity, mode = "new", "worktree"
					}
					if p.Properties["chat_activity"] != activity || p.Properties["chat_mode"] != mode {
						t.Fatalf("invalid chat classification: %v", p.Properties)
					}
					delete(p.Properties, "chat_mode")
					if keys := slices.Sorted(maps.Keys(p.Properties)); !slices.Equal(keys, []string{"arch", "chat_activity", "locale", "os", "provider", "version"}) {
						t.Fatalf("unexpected turn properties: %v", keys)
					}
				} else if p.Properties["chat_activity"] != nil || p.Properties["chat_mode"] != nil {
					t.Fatal("chat classification sent outside turn start")
				}
				if p.Name == "agent_turn_finished" {
					if p.Properties["duration_ms"] == nil || p.Properties["provider"] != []string{"codex", "other"}[len(outcomes)] {
						t.Fatalf("invalid turn properties: %v", p.Properties)
					}
					outcomes = append(outcomes, p.Properties["outcome"].(string))
				}
			}
		case <-deadline:
			t.Fatalf("events received: %v", names)
		}
	}
	if !slices.Equal(names, want) || !slices.Equal(outcomes, []string{"failed", "cancelled"}) {
		t.Fatalf("events %v, outcomes %v", names, outcomes)
	}
}
