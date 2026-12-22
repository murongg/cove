package coveui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cove/internal/agent"
)

func TestSessionSchedules(t *testing.T) {
	for _, locale := range []string{"zh-Hans", "en"} {
		t.Run(locale, func(t *testing.T) {
			a, tt := newHeadlessApp(locale == "en", locale)
			defer a.Close()
			if locale == "en" {
				tt.Resize(880, 580)
			}
			th := a.activeThread()
			th.IsDemo, th.Provider, th.SessionID = false, ProviderOpenCode, "mock-session"
			a.listSchedules = func(ctx context.Context, p agent.Provider, session string) ([]agent.Schedule, error) {
				if p != agent.ProviderOpenCode || session != "mock-session" {
					return nil, nil
				}
				return []agent.Schedule{{ID: "a", Name: "Check build", Next: time.Date(2090, 1, 1, 10, 30, 0, 0, time.Local), Once: true},
					{ID: "b", Name: "Check review", Interval: "5 min"}}, nil
			}
			a.Sync()
			interval := a.tf("quota.minutes", map[string]any{"minutes": 5})
			frameUntil(t, tt, "visible thread timers", func() bool { return tt.HasText("Check build") && tt.HasText("10:30") && tt.HasText(interval) })
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "schedules-"+locale+".png"), tt.Image())
			}
			th.SessionID = "other"
			a.Sync()
			tt.Frame()
			if tt.HasText("Check build") || tt.HasText("Check review") {
				t.Fatal("timer leaked across sessions")
			}
		})
	}
}

func TestSessionTimerRefresh(t *testing.T) {
	a, tt := newHeadlessApp(false, "en")
	defer a.Close()
	th := a.activeThread()
	th.IsDemo, th.Provider, th.SessionID = false, ProviderOpenCode, "first"
	started, cancelled := make(chan struct{}, 1), make(chan struct{}, 1)
	a.listSchedules = func(ctx context.Context, p agent.Provider, session string) ([]agent.Schedule, error) {
		if session == "first" {
			started <- struct{}{}
			<-ctx.Done()
			cancelled <- struct{}{}
			return []agent.Schedule{{ID: "old", Name: "Old timer"}}, nil
		}
		return []agent.Schedule{{ID: "new", Name: "New timer"}}, nil
	}
	a.Sync()
	tt.Frame()
	frameUntil(t, tt, "first lookup", func() bool { return len(started) > 0 })
	th.SessionID = "second"
	a.Sync()
	tt.Frame()
	frameUntil(t, tt, "lookup cancellation", func() bool { return len(cancelled) > 0 })
	frameUntil(t, tt, "new session", func() bool { return tt.HasText("New timer") })
	if tt.HasText("Old timer") {
		t.Fatal("cancelled lookup populated a different session")
	}
	a.listSchedules = func(context.Context, agent.Provider, string) ([]agent.Schedule, error) { return nil, nil }
	a.applyAgentEvent(th, &Message{ID: "turn"}, agent.Event{Kind: agent.EventToolEnd, ToolID: "tool", ToolLabel: "automation.delete"}, nil, false)
	frameUntil(t, tt, "cancelled timer", func() bool { return !tt.HasText("New timer") })
}

func TestLiveClaudeSchedules(t *testing.T) {
	a, tt := newHeadlessApp(false, "en")
	defer a.Close()
	th := a.activeThread()
	th.IsDemo, th.Provider, th.SessionID = false, ProviderClaude, "mock-session"
	m := &Message{ID: "mock-turn"}
	th.Messages = []*Message{m}
	a.Sync()
	tt.Frame()
	e := agent.Event{Kind: agent.EventSchedules, SessionID: th.SessionID, Schedules: []agent.Schedule{{ID: "a", Name: "Inspect preview", Rule: "*/5 * * * *"}}}
	a.applyAgentEvent(th, m, e, nil, false)
	tt.Frame()
	if !tt.HasText("Inspect preview") {
		t.Fatal("session timer missing above composer")
	}
	a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventSchedules, SessionID: th.SessionID}, nil, false)
	tt.Frame()
	if tt.HasText("Inspect preview") {
		t.Fatal("cancelled session timer still visible")
	}
	e.Schedules = []agent.Schedule{{ID: "b", Name: "One-time check", Once: true, Next: time.Now().Add(time.Minute)}, e.Schedules[0]}
	a.applyAgentEvent(th, m, e, nil, false)
	tt.Frame()
	if !tt.HasText("One-time check") {
		t.Fatal("one-shot timer missing")
	}
	tt.Advance(2 * time.Minute)
	if tt.HasText("One-time check") || !tt.HasText("Inspect preview") {
		t.Fatal("only the one-shot timer should expire")
	}
}

func TestAgentTaskPanel(t *testing.T) {
	a, tester := newHeadlessApp(false, "en")
	th := a.activeThread()
	th.IsDemo, th.Provider, th.Status = false, ProviderCodex, StatusRunning
	m := &Message{ID: "mock-turn", ThinkingLive: true}
	th.Messages, th.runningMessage = []*Message{{ID: "mock-prompt", IsUser: true, Text: "Start the mock preview and keep it running."}, m}, m
	stopped := make(chan string, 1)
	th.RunHandle = agent.NewRunHandle(func() {}, make(chan struct{})).WithTaskStop(func(id string) bool { stopped <- id; return true })
	for _, e := range []agent.Event{
		{Kind: agent.EventToolStart, ToolKind: "command", ToolID: "mock-item", ToolTarget: "mock-server", ToolCommand: "mock-server"},
		{Kind: agent.EventToolUpdate, ToolID: "mock-item", ToolDetail: "mock log"},
		{Kind: agent.EventText, Text: "The mock preview is running. You can inspect its output or stop it from the task list."},
		{Kind: agent.EventTurnCompleted},
		{Kind: agent.EventBackgroundTasks, Tasks: []agent.BackgroundTask{{ID: "mock-pid", ToolID: "mock-item", Label: "mock-server"}}},
	} {
		a.applyAgentEvent(th, m, e, nil, false)
	}
	a.Sync()
	tester.Advance(time.Second)
	if err := tester.Click("Background tasks · 1"); err != nil {
		t.Fatal(err)
	}
	tester.Advance(time.Second)
	if !tester.HasText("mock log") {
		t.Fatal("task output missing")
	}
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, "tasks.png"), tester.Image())
	}
	if err := tester.Click("Stop task"); err != nil {
		t.Fatal(err)
	}
	frameUntil(t, tester, "task stop", func() bool { return len(stopped) > 0 })
	if id := <-stopped; id != "mock-pid" {
		t.Fatalf("wrong stop target %s", id)
	}
	a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventBackgroundTasks}, nil, false)
	tester.Advance(time.Second)
	if tester.HasText("Stop task") {
		t.Fatal("obsolete stop action remained visible")
	}
	m.finishOutput()
	if item := m.Tools.Items[0]; item.Running || item.Meta == "stopped" {
		t.Fatalf("task disappearance alone should not imply interruption: %+v", item)
	}
}

func TestAgentTaskFollowUp(t *testing.T) {
	a, _ := newHeadlessApp(false, "en")
	th := a.activeThread()
	th.IsDemo, th.Provider, th.Status = false, ProviderCodex, StatusRunning
	m := &Message{ID: "mock-turn", ThinkingLive: true}
	th.Messages, th.runningMessage = []*Message{m}, m
	sent := ""
	th.RunHandle = agent.NewRunHandle(func() { t.Fatal("cancelled terminal") }, make(chan struct{})).WithSteer(func(s string, _ []string) bool { sent = s; return true })
	task := agent.BackgroundTask{ID: "mock-process", ToolID: "mock-item"}
	a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventToolStart, ToolKind: "command", ToolID: task.ToolID, ToolDetail: "mock first"}, nil, false)
	a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventTurnCompleted}, nil, false)
	a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventBackgroundTasks, Tasks: []agent.BackgroundTask{task}}, nil, false)
	a.sendOrQueuePrompt(nil, th, "mock follow-up", nil, nil)
	if sent != "mock follow-up" || len(th.Queue) != 0 || len(th.Messages) != 3 {
		t.Fatalf("delivery %q, queue %v", sent, th.Queue)
	}
	a.applyAgentEvent(th, th.runningMessage, agent.Event{Kind: agent.EventToolUpdate, ToolID: task.ToolID, ToolDetail: "mock latest"}, nil, false)
	if got := th.taskOutput(task); got != "mock latest" {
		t.Errorf("stale output after follow-up: %q", got)
	}
	a.applyAgentEvent(th, th.runningMessage, agent.Event{Kind: agent.EventToolEnd, ToolID: task.ToolID, ToolDetail: "mock exit", ToolError: true}, nil, false)
	if item := m.Tools.Items[0]; !item.Failed || item.Detail != "mock exit" || th.runningMessage.Tools != nil {
		t.Fatal("task completion should update the original tool without adding it to the follow-up")
	}
}

func TestAgentTaskQueue(t *testing.T) {
	a, _ := newHeadlessApp(false, "en")
	th := a.activeThread()
	th.IsDemo, th.Provider, th.Status = false, ProviderCodex, StatusRunning
	m := &Message{ID: "mock-turn", ThinkingLive: true}
	th.Messages, th.runningMessage = []*Message{m}, m
	sent := ""
	th.RunHandle = agent.NewRunHandle(func() { t.Fatal("cancelled terminal") }, make(chan struct{})).WithSteer(func(s string, _ []string) bool { sent = s; return true })
	th.Queue = []QueuedMessage{{ID: "mock-queue", Text: "mock follow-up"}}
	a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventTurnCompleted}, nil, false)
	a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventBackgroundTasks, Tasks: []agent.BackgroundTask{{ID: "mock-process"}}}, nil, false)
	if sent != "mock follow-up" || len(th.Queue) != 0 || len(th.Messages) != 3 {
		t.Fatalf("delivery %q, queue %v", sent, th.Queue)
	}
}

type timerFixture struct{ name string }

func (f *timerFixture) Watch(ctx context.Context, yield func([]agent.Schedule) bool) {
	yield([]agent.Schedule{{ID: "mock-timer", Name: f.name}})
	<-ctx.Done()
}

func TestResumedSessionTimers(t *testing.T) {
	a, tt := newHeadlessApp(false, "en")
	defer a.Close()
	th := a.activeThread()
	th.IsDemo, th.Provider, th.SessionID = false, ProviderQwen, "chat"
	a.Sync()
	tt.Frame()
	for _, name := range []string{"First timer", "Replacement timer"} {
		source := &timerFixture{name}
		a.applyAgentEvent(th, &Message{ID: "turn"}, agent.Event{Kind: agent.EventSession, SessionID: "chat", SessionTimers: source}, nil, false)
		frameUntil(t, tt, name, func() bool { return tt.HasText(name) })
	}
	if tt.HasText("First timer") {
		t.Fatal("resumed chat retained an old worker's timers")
	}
}
