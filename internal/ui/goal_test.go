package coveui

import (
	"os"
	"path/filepath"
	"testing"

	"cove/internal/agent"

	"github.com/egoist/mygo/ui"
)

func TestGoalComposer(t *testing.T) {
	a := NewApp()
	a.DisableLiveTerminal()
	defer a.Close()
	a.ShowOnboarding = false
	a.LocaleOverride = "en"
	a.ThemeMode = 1
	th := &Thread{ID: "mock", Workspace: WorkspaceQuick, Title: "Mock task", Provider: ProviderCodex, SessionID: "mock-session", Status: StatusReady}
	a.Threads = []*Thread{th}
	a.ActiveThreadID = th.ID
	a.resetChatPanes()
	a.CLIStatus = map[agent.Provider]agent.CLIStatus{agent.ProviderCodex: {Installed: true}, agent.ProviderClaude: {Installed: true}}
	tester := ui.NewTester(a.View, 1200, 780)
	tab := a.activeTab()
	tab.ComposerInput = "Check mock data"
	tab.ensureComposerSig().Set(tab.ComposerInput)
	a.Sync()
	tester.Frame()
	if err := tester.Click("Goal mode"); err != nil {
		t.Fatal(err)
	}
	if got := tab.ensureComposerSig().Peek(); got != "/goal Check mock data" {
		t.Fatal(got)
	}
	if err := tester.Click("Goal mode"); err != nil {
		t.Fatal(err)
	}
	if got := tab.ensureComposerSig().Peek(); got != "Check mock data" {
		t.Fatal(got)
	}
	tab.ensureComposerSig().Set("/")
	tester.Frame()
	if !tester.HasText("/goal") {
		t.Fatal("missing goal command")
	}
	tab.ensureComposerSig().Set("Keep draft")
	msg := &Message{ID: "msg"}
	update := func(sid, status string) {
		a.applyAgentEvent(th, msg, agent.Event{Kind: agent.EventGoal, SessionID: sid, Goal: &agent.Goal{Status: status, Objective: "Check mock data"}}, nil, false)
		tester.Frame()
	}
	live := make(chan string, 1)
	th.RunHandle = agent.NewRunHandle(func() {}, make(chan struct{})).WithSteer(func(text string, _ []string) bool { live <- text; return true })
	th.Status = StatusRunning
	update(th.SessionID, "active")
	update("another-session", "paused")
	if !tester.HasText("Check mock data") || !tester.HasText("Pause") {
		t.Fatal("missing active goal")
	}
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, "goal-light.png"), tester.Image())
	}
	tab.ensureComposerSig().Set("/goal pause")
	tester.Frame()
	if !tester.HasText("Send") || tester.HasText("Queue") {
		t.Error("live goal control offered as a queued prompt")
	}
	tab.ensureComposerSig().Set("Keep draft")
	tester.Frame()
	if err := tester.Click("Pause"); err != nil {
		t.Fatal(err)
	}
	if got := <-live; got != "/goal pause" || len(th.Queue) != 0 {
		t.Fatalf("live command %q queue %v", got, th.Queue)
	}
	th.cancelTurn()
	a.Sync()
	tester.Frame()
	if tester.HasText("Goal active") || !tester.HasText("Resume") {
		t.Error("stopped CLI still appears to be working")
	}
	a.ThemeMode = 2
	a.LocaleOverride = "zh-Hans"
	a.Sync()
	update(th.SessionID, "paused")
	if !tester.HasText("继续") {
		t.Fatal("missing resume")
	}
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, "goal-dark.png"), tester.Image())
	}
	runner := &featureCaptureRunner{}
	a.Runner = runner
	if err := tester.Click("继续"); err != nil {
		t.Fatal(err)
	}
	if th.RunHandle != nil {
		<-th.RunHandle.Done()
	}
	tester.Frame()
	if len(runner.reqs) != 1 || runner.reqs[0].Prompt != "/goal resume" || tab.ensureComposerSig().Peek() != "Keep draft" {
		t.Fatalf("resume overwrote draft or misrouted: %v", runner.reqs)
	}
}

func TestGoalDiscovery(t *testing.T) {
	a := NewApp()
	a.DisableLiveTerminal()
	defer a.Close()
	th := &Thread{Provider: ProviderClaude}
	options := func() []slashCommandOption {
		return filterSlashCommands(a.slashCommandsForThread(nil, nil, th), "/goal")
	}
	if len(options()) != 0 {
		t.Fatal("unadvertised")
	}
	th.AvailableCommands = []agent.SlashCommand{{Name: "goal"}}
	if got := options(); len(got) != 1 || got[0].Description == "" {
		t.Fatalf("missing description: %v", got)
	}
	th.Provider = ProviderCodex
	if len(options()) != 1 {
		t.Fatal("duplicate")
	}
}

func TestGoalSessionReplacement(t *testing.T) {
	a := NewApp()
	a.DisableLiveTerminal()
	defer a.Close()
	th := &Thread{ID: "mock-thread", Provider: ProviderClaude, SessionID: "old", AvailableCommands: []agent.SlashCommand{{Name: "goal"}}}
	a.setThreadSession(th, "replacement")
	if th.supportsGoal() {
		t.Error("inherited goal capability from a different session")
	}
}

func TestGoalUnsupportedServer(t *testing.T) {
	a := NewApp()
	a.DisableLiveTerminal()
	defer a.Close()
	th := &Thread{ID: "mock-thread", Provider: ProviderCodex, SessionID: "example"}
	a.applyAgentEvent(th, &Message{}, agent.Event{Kind: agent.EventGoal, SessionID: "example", Err: "method not found"}, nil, false)
	if th.supportsGoal() {
		t.Error("unsupported server still offers goal controls")
	}
}

func TestAdvertisedGoalCommand(t *testing.T) {
	a := NewApp()
	a.DisableLiveTerminal()
	defer a.Close()
	a.ShowOnboarding = false
	a.LocaleOverride = "en"
	th := &Thread{ID: "mock", Workspace: WorkspaceQuick, Provider: ProviderClaude, SessionID: "mock-session", Status: StatusReady}
	a.Threads = []*Thread{th}
	a.ActiveThreadID = th.ID
	a.resetChatPanes()
	a.CLIStatus = map[agent.Provider]agent.CLIStatus{agent.ProviderClaude: {Installed: true}}
	runner := &featureCaptureRunner{}
	a.Runner = runner
	tester := ui.NewTester(a.View, 1100, 740)
	a.Sync()
	tester.Frame()
	if _, ok := tester.Find("Goal mode"); ok {
		t.Fatal("control shown before discovery")
	}
	a.applyAgentEvent(th, &Message{}, agent.Event{Kind: agent.EventCommands, Commands: []agent.SlashCommand{{Name: "goal", InputHint: "condition"}}}, nil, false)
	tester.Frame()
	tab := a.activeTab()
	tab.ensureComposerSig().Set("Check mock data\nthen verify")
	tester.Frame()
	if err := tester.Click("Goal mode"); err != nil {
		t.Fatal(err)
	}
	a.sendMessageInTab(a.Panes[0], tab)
	if th.RunHandle != nil {
		<-th.RunHandle.Done()
	}
	tester.Frame()
	if len(runner.reqs) != 1 || runner.reqs[0].Prompt != "/goal Check mock data\nthen verify" {
		t.Fatalf("wrong request %v", runner.reqs)
	}
	if _, ok := tester.Find("Goal mode"); ok {
		t.Fatal("control shown after capability removed")
	}
}

func TestGoalSnapshotDoesNotAddWorkToOrdinaryReply(t *testing.T) {
	a := NewApp()
	a.DisableLiveTerminal()
	defer a.Close()
	th := &Thread{ID: "mock", Provider: ProviderCodex, SessionID: "mock-session"}
	for _, g := range []*agent.Goal{nil, {Status: "paused", Objective: "Check mock data"}} {
		msg := &Message{ID: "mock-message"}
		a.applyAgentEvent(th, msg, agent.Event{Kind: agent.EventGoal, SessionID: th.SessionID, Goal: g}, nil, false)
		if msg.Tools != nil || th.goal != g {
			t.Error("a session snapshot became work in this reply or was lost")
		}
	}
}
