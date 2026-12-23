package coveui

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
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
			a.deleteOpenCodeSchedule = func(context.Context, string, string) error { return nil }
			a.listSchedules = func(ctx context.Context, p agent.Provider, session string) ([]agent.Schedule, error) {
				if p != agent.ProviderOpenCode || session != "mock-session" {
					return nil, nil
				}
				return []agent.Schedule{{ID: "a", Name: "Check build", Next: time.Date(2090, 1, 1, 10, 30, 0, 0, time.Local), Once: true},
					{ID: "b", Name: "Check review", Interval: "5 min", Next: time.Now().Add(3 * time.Minute)}}, nil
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

func TestDeleteSessionTimer(t *testing.T) {
	a, tt := newHeadlessApp(false, "en")
	defer a.Close()
	th := a.activeThread()
	th.IsDemo, th.Provider, th.SessionID = false, ProviderOpenCode, "chat"
	var attempts atomic.Int32
	a.listSchedules = func(context.Context, agent.Provider, string) ([]agent.Schedule, error) {
		if attempts.Load() == 2 {
			return nil, nil
		}
		return []agent.Schedule{{ID: "aut_test", Name: "Check preview"}}, nil
	}
	a.deleteOpenCodeSchedule = func(ctx context.Context, session, id string) error {
		if session != "chat" || id != "aut_test" {
			t.Errorf("wrong target %q %q", session, id)
		}
		if attempts.Add(1) == 1 {
			return os.ErrPermission
		}
		return nil
	}
	a.Sync()
	frameUntil(t, tt, "timer", func() bool { return tt.HasText("Check preview") })
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	click(a.t("chat.deleteTimer"))
	if attempts.Load() != 0 || !tt.HasText(a.t("chat.confirmDeleteTimer")) {
		t.Fatal("missing confirmation")
	}
	tt.Advance(4 * time.Second)
	click(a.t("chat.deleteTimer"))
	click(a.t("chat.confirmDeleteTimer"))
	frameUntil(t, tt, "failure feedback", func() bool { return tt.HasText(a.t("chat.deleteTimerFailed")) })
	if !tt.HasText("Check preview") {
		t.Fatal("failed deletion hid the timer")
	}
	click(a.t("chat.deleteTimer"))
	click(a.t("chat.confirmDeleteTimer"))
	frameUntil(t, tt, "removed timer", func() bool { return !tt.HasText("Check preview") })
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
	e.Schedules = []agent.Schedule{{ID: "b", Name: "One-time check", Once: true, Next: time.Now().Add(59500 * time.Millisecond)}, e.Schedules[0]}
	a.applyAgentEvent(th, m, e, nil, false)
	tt.Frame()
	if !tt.HasText("One-time check") || !tt.HasText("in 01:00") {
		t.Fatal("one-shot countdown missing")
	}
	tt.Advance(5 * time.Second)
	if !tt.HasText("in 00:55") {
		t.Fatal("countdown did not follow the UI clock")
	}
	tt.Advance(2 * time.Minute)
	if tt.HasText("One-time check") || !tt.HasText("Inspect preview") {
		t.Fatal("only the one-shot timer should expire")
	}
}

func TestAgentTaskPanel(t *testing.T) {
	a, tester := newHeadlessApp(false, "en")
	defer a.Close()
	th := a.activeThread()
	th.IsDemo, th.Provider, th.Status = false, ProviderCodex, StatusRunning
	m := &Message{ID: "mock-turn", ThinkingLive: true}
	th.Messages, th.runningMessage = []*Message{{ID: "mock-prompt", IsUser: true, Text: "Start the mock preview and keep it running."}, m}, m
	stopped := make(chan string, 1)
	th.RunHandle = agent.NewRunHandle(func() {}, make(chan struct{})).WithTaskStop(func(id string) bool { stopped <- id; return true })
	for _, e := range []agent.Event{
		{Kind: agent.EventToolStart, ToolKind: "command", ToolID: "mock-item", ToolTarget: "mock-server", ToolCommand: "mock-server", ToolSummary: "Start preview server"},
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
	if tester.HasText("mock log") || !tester.HasExactText("Running") {
		t.Fatal("task summary should show the status with output collapsed")
	}
	if !tester.HasExactText("Start preview server") {
		t.Fatal("task summary should use the tool description when available")
	}
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, "tasks-light.png"), tester.Image())
	}
	if err := tester.Click("Show output"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("mock log") {
		t.Fatal("task output missing")
	}
	a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventToolUpdate, ToolID: "mock-item", ToolDetail: "mock updated log"}, nil, false)
	tester.Frame()
	if !tester.HasText("mock updated log") {
		t.Fatal("expanded task output did not update")
	}
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, "tasks-light-output.png"), tester.Image())
	}
	if err := tester.Click("Hide output"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if tester.HasText("mock updated log") {
		t.Fatal("task output remained visible after collapsing")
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

func TestOpenCodeExitedShellPanel(t *testing.T) {
	a, tester := newHeadlessApp(true, "zh-Hans")
	defer a.Close()
	tester.Resize(880, 580)
	th := a.activeThread()
	th.IsDemo, th.Provider, th.Status = false, ProviderOpenCode, StatusRunning
	m := &Message{ID: "mock-turn", Text: "预览已启动。"}
	th.Messages, th.runningMessage = []*Message{m}, m
	th.RunHandle = agent.NewRunHandle(func() {}, make(chan struct{}))
	task := agent.BackgroundTask{ID: "sh_mock", ToolID: "mock-tool", Label: "mock-serve --host example.test --port 12345", ShellStop: true}
	a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventToolStart, ToolKind: "command", ToolID: task.ToolID, ToolSummary: "启动预览服务"}, nil, false)
	a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventToolUpdate, ToolID: task.ToolID, ToolDetail: "mock shell output"}, nil, false)
	a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventTurnCompleted}, nil, false)
	a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventBackgroundTasks, Tasks: []agent.BackgroundTask{task}}, nil, false)
	a.Sync()
	tester.Frame()
	if err := tester.Click("后台任务 · 1"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasExactText("启动预览服务") || !tester.HasExactText("停止任务") || tester.HasText("mock shell output") {
		t.Fatal("running shell should have a compact summary and stop control")
	}
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, "tasks-dark.png"), tester.Image())
	}
	task.ShellExited = true
	a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventBackgroundTasks, Tasks: []agent.BackgroundTask{task}}, nil, false)
	tester.Frame()
	if tester.HasExactText("停止任务") || !tester.HasExactText("已退出 · 等待结果") || !th.monitoringTasks() {
		t.Fatal("exited shell should hide the stop action and keep waiting for the result")
	}
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, "tasks-dark-exited.png"), tester.Image())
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

func TestOpenCodeTaskPanel(t *testing.T) {
	for _, dark := range []bool{false, true} {
		a, tester := newHeadlessApp(dark, "en")
		th := a.activeThread()
		th.IsDemo, th.Provider, th.Status = false, ProviderOpenCode, StatusRunning
		m := &Message{ID: "mock-turn", ThinkingLive: true, Text: "Reminder scheduled."}
		th.Messages, th.runningMessage = []*Message{m}, m
		paused := make(chan string, 1)
		th.RunHandle = agent.NewRunHandle(func() {}, make(chan struct{})).WithTaskStop(func(id string) bool { paused <- id; return true })
		task := agent.BackgroundTask{ID: "aut_mock", Label: "Check mock build", Timer: "scheduled"}
		a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventBackgroundTasks, Tasks: []agent.BackgroundTask{task}}, nil, false)
		a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventTurnCompleted}, nil, false)
		a.Sync()
		tester.Advance(time.Second)
		if err := tester.Click("Background tasks · 1"); err != nil {
			t.Fatal(err)
		}
		tester.Advance(time.Second)
		if !tester.HasText("Check mock build") || tester.HasText("Stop task") || !tester.HasText("Scheduled") {
			t.Fatal("OpenCode should show the pending reminder without an unsupported per-task stop action")
		}
		task.Timer = "fired"
		a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventBackgroundTasks, Tasks: []agent.BackgroundTask{task}}, nil, false)
		tester.Advance(time.Second)
		if !tester.HasText("Triggered · Waiting for a result") || !th.monitoringTasks() {
			t.Fatal("timer delivery must keep the task visible until a result arrives")
		}
		a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventBackgroundTasks, Tasks: []agent.BackgroundTask{task, {ID: "aut_event", Timer: "event", Label: "Watch mock events"}}}, nil, false)
		tester.Advance(time.Second)
		if !tester.HasText("Waiting for an event") || tester.Click("Pause") != nil {
			t.Fatal("missing event watch or pause control")
		}
		frameUntil(t, tester, "pause automation", func() bool { return len(paused) > 0 })
		if <-paused != "aut_event" {
			t.Fatal("wrong automation paused")
		}
		if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
			name := "opencode-light.png"
			if dark {
				name = "opencode-dark.png"
			}
			savePNG(t, filepath.Join(dir, name), tester.Image())
		}
		th.Provider = ProviderClaude
		task.Timer = "cron"
		a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventBackgroundTasks, Tasks: []agent.BackgroundTask{task}}, nil, false)
		a.Sync()
		tester.Advance(time.Second)
		if tester.HasText("Pause") || tester.HasText("Stop task") || !tester.HasText(task.Label) {
			t.Fatal("Claude schedules cannot be paused via stop_task")
		}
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
