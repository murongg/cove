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
			a.listSchedules = func(ctx context.Context, req agent.SessionHistoryRequest) ([]agent.Schedule, error) {
				if req.Provider != agent.ProviderOpenCode || req.SessionID != "mock-session" {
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
	a.listSchedules = func(context.Context, agent.SessionHistoryRequest) ([]agent.Schedule, error) {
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
	a.listSchedules = func(ctx context.Context, req agent.SessionHistoryRequest) ([]agent.Schedule, error) {
		if req.SessionID == "first" {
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
	a.listSchedules = func(context.Context, agent.SessionHistoryRequest) ([]agent.Schedule, error) { return nil, nil }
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

func TestReplyCompletesWithBackgroundTasks(t *testing.T) {
	for _, tc := range []struct {
		name   string
		dark   bool
		locale string
	}{
		{"light-en", false, "en"},
		{"dark-zh", true, "zh-Hans"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, tester := newHeadlessApp(tc.dark, tc.locale)
			defer a.Close()
			th := a.activeThread()
			th.IsDemo, th.Provider, th.Status = false, ProviderClaude, StatusRunning
			th.StartedAt = time.Now().Add(-5 * time.Second)
			userMsg := &Message{ID: "mock-user", IsUser: true, Text: "Start the mock worker in the background."}
			m := &Message{ID: "mock-reply", ThinkingLive: true}
			th.Messages, th.runningMessage = []*Message{userMsg, m}, m
			stopped := make(chan string, 1)
			th.RunHandle = agent.NewRunHandle(func() {}, make(chan struct{})).WithTaskStop(func(id string) bool {
				stopped <- id
				return true
			})
			a.Sync()
			tester.Frame()

			finalParagraph := "The mock worker is now running in the background and will report back when finished."
			for _, ev := range []agent.Event{
				{Kind: agent.EventToolStart, ToolKind: "command", ToolID: "mock-bg-tool", ToolCommand: "mock-worker --watch", ToolSummary: "Start mock worker"},
				{Kind: agent.EventToolEnd, ToolID: "mock-bg-tool", ToolDetail: "started pid 4242"},
				{Kind: agent.EventBackgroundTasks, Tasks: []agent.BackgroundTask{{ID: "bg-1", ToolID: "mock-bg-tool", Label: "mock-worker --watch"}}},
				{Kind: agent.EventText, Text: "I launched the background command.\n\n" + finalParagraph},
				{Kind: agent.EventUsage, Usage: &agent.UsageStats{TotalTokens: 1234}},
				{Kind: agent.EventTurnCompleted},
			} {
				a.applyAgentEvent(th, m, ev, nil, false)
			}

			if m.ThinkingLive {
				t.Fatal("expected ThinkingLive=false after EventTurnCompleted while background tasks run")
			}
			if !m.activityComplete {
				t.Fatal("expected activityComplete=true after EventTurnCompleted")
			}
			if m.WorkDuration == "" {
				t.Fatal("expected WorkDuration to be settled on EventTurnCompleted")
			}
			if !m.ensureDoneSig().Peek() {
				t.Fatal("expected doneSig=true after EventTurnCompleted")
			}
			if th.Status != StatusRunning || !th.monitoringTasks() || len(th.tasks) != 1 {
				t.Fatalf("expected thread to keep monitoring background task: status=%v monitoring=%v tasks=%d", th.Status, th.monitoringTasks(), len(th.tasks))
			}

			// Allow markdown reveal to finish after doneSig flips true.
			tester.Advance(time.Second)

			if tester.HasText(a.t("chat.monitoringTasks")) {
				t.Fatal("work status bar should not keep showing monitoringTasks after EventTurnCompleted")
			}
			wantWorked := a.tf("chat.workedFor", map[string]any{"duration": m.WorkDuration})
			if !tester.HasText(wantWorked) {
				t.Fatalf("expected settled work duration %q to be visible", wantWorked)
			}
			for _, label := range []string{
				a.t("chat.copyResponse"),
				a.t("relay.open"),
				a.t("chat.retryResponse"),
			} {
				if _, found := tester.Find(label); !found {
					t.Errorf("expected action button %q to be visible while background tasks run", label)
				}
			}
			tasksBtn := a.tf("chat.backgroundTasks", map[string]any{"count": 1})
			if !tester.HasText(tasksBtn) {
				t.Fatalf("expected background task panel %q to remain visible", tasksBtn)
			}

			// Clicking Copy works immediately while background tasks are still running.
			if err := tester.Click(a.t("chat.copyResponse")); err != nil {
				t.Fatalf("click copy: %v", err)
			}
			tester.Frame()
			if !tester.HasText(a.t("common.copied")) {
				t.Fatal("expected Copy button to confirm copied state")
			}

			// Background tasks panel remains interactive.
			if err := tester.Click(tasksBtn); err != nil {
				t.Fatalf("open tasks panel: %v", err)
			}
			tester.Frame()
			if !tester.HasText("Start mock worker") || !tester.HasText(a.t("chat.stopTask")) {
				t.Fatal("expected expanded background task row and stop button")
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "reply-complete-bg-tasks-"+tc.name+".png"), tester.Image())
			}

			// Switching away to another thread and coming back must NOT replay reveal animation.
			other := &Thread{ID: "th-other-429", RepoID: th.RepoID, Title: "Other thread", Provider: ProviderClaude, Status: StatusReady, Messages: []*Message{{ID: "other-msg", Text: "Other conversation."}}}
			a.Threads = append(a.Threads, other)
			a.selectThread(other.ID)
			a.Sync()
			tester.Frame()
			if !tester.HasText("Other conversation.") {
				t.Fatal("expected switched thread to render")
			}
			a.selectThread(th.ID)
			a.Sync()
			// Single frame without advancing clock: completed message must render immediately.
			tester.Frame()
			if !tester.HasText(finalParagraph) {
				t.Fatal("returning to completed reply with active background tasks replayed streaming reveal")
			}
			if _, found := tester.Find(a.t("relay.open")); !found {
				t.Fatal("expected action bar to stay immediately visible after returning to thread")
			}

			// Eventual EventDone settles the thread cleanly without overwriting frozen duration.
			frozenDuration := m.WorkDuration
			a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventBackgroundTasks}, nil, false)
			a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventDone}, nil, false)
			tester.Frame()
			if th.Status != StatusReady || th.RunHandle != nil || th.runningMessage != nil || len(th.tasks) != 0 {
				t.Fatalf("expected clean EventDone teardown: status=%v handle=%v tasks=%d", th.Status, th.RunHandle != nil, len(th.tasks))
			}
			if m.WorkDuration != frozenDuration {
				t.Fatalf("WorkDuration changed on EventDone: got %q want %q", m.WorkDuration, frozenDuration)
			}
		})
	}
}

func TestAutonomousFollowUpAfterBackgroundTaskTurnCompleted(t *testing.T) {
	a, tester := newHeadlessApp(false, "en")
	defer a.Close()
	th := a.activeThread()
	th.IsDemo, th.Provider, th.Status = false, ProviderClaude, StatusRunning
	th.StartedAt = time.Now().Add(-3 * time.Second)
	m1 := &Message{ID: "mock-turn-1", ThinkingLive: true}
	th.Messages, th.runningMessage = []*Message{{ID: "mock-u-1", IsUser: true, Text: "Run mock build in background"}, m1}, m1
	th.RunHandle = agent.NewRunHandle(func() {}, make(chan struct{}))
	a.Sync()
	tester.Frame()

	for _, ev := range []agent.Event{
		{Kind: agent.EventToolStart, ToolKind: "command", ToolID: "bg-tool", ToolCommand: "mock-build", ToolSummary: "Run mock build"},
		{Kind: agent.EventBackgroundTasks, Tasks: []agent.BackgroundTask{{ID: "bg-1", ToolID: "bg-tool", Label: "mock-build"}}},
		{Kind: agent.EventText, Text: "Started background build."},
		{Kind: agent.EventTurnCompleted},
	} {
		a.applyAgentEvent(th, th.runningMessage, ev, nil, false)
	}
	if m1.ThinkingLive || !m1.activityComplete || len(th.Messages) != 2 {
		t.Fatalf("unexpected Turn 1 completion state: live=%v complete=%v msgs=%d", m1.ThinkingLive, m1.activityComplete, len(th.Messages))
	}

	// Background task tool updates and exit belong to m1, not a new message.
	a.applyAgentEvent(th, th.runningMessage, agent.Event{Kind: agent.EventToolUpdate, ToolID: "bg-tool", ToolDetail: "building..."}, nil, false)
	a.applyAgentEvent(th, th.runningMessage, agent.Event{Kind: agent.EventToolEnd, ToolID: "bg-tool", ToolDetail: "build ok"}, nil, false)
	a.applyAgentEvent(th, th.runningMessage, agent.Event{Kind: agent.EventBackgroundTasks}, nil, false)
	if len(th.Messages) != 2 || m1.Tools.Items[0].Detail != "build ok" {
		t.Fatalf("background tool update corrupted messages: len=%d detail=%q", len(th.Messages), m1.Tools.Items[0].Detail)
	}

	// Autonomous follow-up turn emitted on the same live subprocess starts a fresh message.
	a.applyAgentEvent(th, th.runningMessage, agent.Event{Kind: agent.EventThinking, Text: "Reviewing build result"}, nil, false)
	a.applyAgentEvent(th, th.runningMessage, agent.Event{Kind: agent.EventText, Text: "The background build succeeded."}, nil, false)
	if len(th.Messages) != 3 {
		t.Fatalf("expected autonomous follow-up to append a new assistant message, got %d messages", len(th.Messages))
	}
	m2 := th.Messages[2]
	if th.runningMessage != m2 || !m2.ThinkingLive {
		t.Fatalf("expected m2 to be live runningMessage, got live=%v", m2.ThinkingLive)
	}
	if m1.Text != "Started background build." || m2.Text != "The background build succeeded." {
		t.Fatalf("unexpected message texts: m1=%q m2=%q", m1.Text, m2.Text)
	}

	a.applyAgentEvent(th, th.runningMessage, agent.Event{Kind: agent.EventTurnCompleted}, nil, false)
	a.applyAgentEvent(th, th.runningMessage, agent.Event{Kind: agent.EventDone}, nil, false)
	tester.Advance(time.Second)

	if m2.ThinkingLive || !m2.activityComplete || th.Status != StatusReady || th.RunHandle != nil || th.runningMessage != nil {
		t.Fatalf("expected clean completion after autonomous turn: m2Live=%v status=%v", m2.ThinkingLive, th.Status)
	}
	if !tester.HasText("Started background build.") || !tester.HasText("The background build succeeded.") {
		t.Fatal("expected both Turn 1 and autonomous follow-up replies to remain rendered")
	}
}

func TestStopOrErrorWhileMonitoringBackgroundTasks(t *testing.T) {
	t.Run("stop", func(t *testing.T) {
		a, tester := newHeadlessApp(false, "en")
		defer a.Close()
		th := a.activeThread()
		th.IsDemo, th.Provider, th.Status = false, ProviderClaude, StatusRunning
		m := &Message{ID: "mock-reply", ThinkingLive: true}
		th.Messages, th.runningMessage = []*Message{{ID: "mock-u", IsUser: true, Text: "Start worker"}, m}, m
		cancelled := false
		th.RunHandle = agent.NewRunHandle(func() { cancelled = true }, make(chan struct{}))
		a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventBackgroundTasks, Tasks: []agent.BackgroundTask{{ID: "bg-1", Label: "worker"}}}, nil, false)
		a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventText, Text: "Worker started."}, nil, false)
		a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventTurnCompleted}, nil, false)
		a.Sync()
		tester.Frame()

		a.stopThreadRun(th, nil)
		tester.Frame()
		if !cancelled || th.Status != StatusReady || th.RunHandle != nil || len(th.tasks) != 0 {
			t.Fatalf("expected stop to cancel background run cleanly: cancelled=%v status=%v tasks=%d", cancelled, th.Status, len(th.tasks))
		}
		if m.Text != "Worker started." {
			t.Fatalf("stop altered completed reply text: %q", m.Text)
		}
	})

	t.Run("error", func(t *testing.T) {
		a, tester := newHeadlessApp(false, "en")
		defer a.Close()
		th := a.activeThread()
		th.IsDemo, th.Provider, th.Status = false, ProviderClaude, StatusRunning
		m := &Message{ID: "mock-reply", ThinkingLive: true}
		th.Messages, th.runningMessage = []*Message{{ID: "mock-u", IsUser: true, Text: "Start worker"}, m}, m
		th.RunHandle = agent.NewRunHandle(func() {}, make(chan struct{}))
		a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventBackgroundTasks, Tasks: []agent.BackgroundTask{{ID: "bg-1", Label: "worker"}}}, nil, false)
		a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventText, Text: "Worker started."}, nil, false)
		a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventTurnCompleted}, nil, false)
		a.Sync()
		tester.Frame()

		a.applyAgentEvent(th, th.runningMessage, agent.Event{Kind: agent.EventError, Err: "mock background process exited"}, nil, false)
		a.applyAgentEvent(th, th.runningMessage, agent.Event{Kind: agent.EventDone}, nil, false)
		tester.Frame()
		if th.Status != StatusReady || th.RunHandle != nil || len(th.tasks) != 0 {
			t.Fatalf("expected error+done to settle thread: status=%v tasks=%d", th.Status, len(th.tasks))
		}
		if !tester.HasText("mock background process exited") {
			t.Fatal("expected background error to be rendered")
		}
	})
}

func TestRetryWhileMonitoringBackgroundTasks(t *testing.T) {
	a, tester := newHeadlessApp(false, "en")
	defer a.Close()
	th := a.activeThread()
	th.IsDemo, th.Provider, th.Status = false, ProviderClaude, StatusRunning
	m := &Message{ID: "mock-reply", ThinkingLive: true}
	th.Messages, th.runningMessage = []*Message{{ID: "mock-u", IsUser: true, Text: "Check mock status"}, m}, m
	steered := ""
	cancelled := false
	th.RunHandle = agent.NewRunHandle(func() { cancelled = true }, make(chan struct{})).
		WithSteer(func(prompt string, _ []string) bool {
			steered = prompt
			return true
		})
	a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventBackgroundTasks, Tasks: []agent.BackgroundTask{{ID: "bg-1", Label: "worker"}}}, nil, false)
	a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventText, Text: "Mock status reply."}, nil, false)
	a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventTurnCompleted}, nil, false)
	a.Sync()
	tester.Advance(time.Second)

	if err := tester.Click(a.t("chat.retryResponse")); err != nil {
		t.Fatalf("click retry: %v", err)
	}
	tester.Frame()
	if cancelled {
		t.Fatal("retry should steer without cancelling background tasks")
	}
	if steered != "Check mock status" {
		t.Fatalf("expected retry to steer last prompt, got %q", steered)
	}
	if len(th.tasks) != 1 || len(th.Messages) != 4 {
		t.Fatalf("expected background task preserved and follow-up appended: tasks=%d msgs=%d", len(th.tasks), len(th.Messages))
	}
}
