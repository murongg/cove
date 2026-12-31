package coveui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cove/internal/agent"
	"cove/internal/bots"
	"cove/internal/components"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestFormatFreshness(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{0, "1s"},
		{-time.Second, "1s"},
		{5 * time.Second, "5s"},
		{59 * time.Second, "59s"},
		{60 * time.Second, "1m 00s"},
		{192 * time.Second, "3m 12s"},
	}
	for _, tc := range cases {
		if got := formatFreshness(tc.d); got != tc.want {
			t.Fatalf("formatFreshness(%v) = %q, want %q", tc.d, got, tc.want)
		}
	}
}

func TestFirstDetailLine(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"\n\n lone \n", "lone"},
		{"first\nsecond\nthird", "first"},
		{"  indented  \nnext", "indented"},
	}
	for _, tc := range cases {
		if got := firstDetailLine(tc.in); got != tc.want {
			t.Fatalf("firstDetailLine(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestBotRunActivityLabel(t *testing.T) {
	if got := botRunActivityLabel(agent.Event{Kind: agent.EventText, Text: "hello"}); got != "" {
		t.Fatalf("text events should not update activity, got %q", got)
	}
	got := botRunActivityLabel(agent.Event{Kind: agent.EventToolStart, ToolKind: "command", ToolAction: agent.ToolActionCommand, ToolCommand: "go test ./internal/...", ToolLabel: "Bash"})
	if got != "go test ./internal/..." {
		t.Fatalf("command activity = %q, want the command", got)
	}
	got = botRunActivityLabel(agent.Event{Kind: agent.EventToolStart, ToolKind: "file", ToolAction: agent.ToolActionRead, ToolTarget: "config/routes.json"})
	if got != "config/routes.json" {
		t.Fatalf("target activity = %q", got)
	}
	got = botRunActivityLabel(agent.Event{Kind: agent.EventToolUpdate, ToolKind: "subagent", ToolLabel: "Worker"})
	if got != "Worker" {
		t.Fatalf("label fallback activity = %q", got)
	}
}

func TestBotRunActivityLifecycle(t *testing.T) {
	var runs botActiveRuns
	id := runs.set("chat:b1:c1", func() {})
	if _, ok := runs.snapshotActivity("chat:b1:c1"); !ok {
		t.Fatal("expected seeded activity snapshot for live run")
	}
	runs.setActivity("chat:b1:c1", "go test ./...")
	act, ok := runs.snapshotActivity("chat:b1:c1")
	if !ok || act.label != "go test ./..." {
		t.Fatalf("activity = %+v, ok=%v", act, ok)
	}
	if act.startedAt.IsZero() || act.at.IsZero() {
		t.Fatal("activity timestamps must be anchored at run start")
	}
	runs.setActivity("chat:b1:c1", "")
	if act, _ := runs.snapshotActivity("chat:b1:c1"); act.label != "go test ./..." {
		t.Fatal("empty label must not clear the snapshot")
	}
	if !runs.clear("chat:b1:c1", id, context.Background()) {
		t.Fatal("clear failed")
	}
	if _, ok := runs.snapshotActivity("chat:b1:c1"); ok {
		t.Fatal("activity snapshot must be reaped with the run")
	}
	if runs.isRunning("chat:b1:c1") {
		t.Fatal("run should no longer be active")
	}
}

func TestBotWorkStatusHeaderShowsElapsedAndActivity(t *testing.T) {
	a, _ := newHeadlessApp(false, "zh-Hans")
	defer a.Close()

	m := bots.BotMessage{
		ID:        "m1",
		Kind:      "assistant",
		Streaming: true,
		CreatedAt: time.Now().Add(-75 * time.Second),
		ToolCalls: []bots.BotToolCall{{ID: "c1", Kind: "command", Action: agent.ToolActionCommand, Command: "go test ./internal/...", Label: "Bash"}},
		Worklog:   []bots.BotWorklogItem{{Kind: bots.WorklogKindTool, ToolID: "c1", ToolIndex: 0}},
	}
	tt := ui.NewTester(func() {
		a.renderBotWorkStatusHeader(components.NewPalette(false), m, "")
	}, 520, 60)

	wantPrefix := templatePrefix(a, "chat.workingElapsed", "{elapsed}")
	found := false
	for _, txt := range tt.Texts() {
		if strings.HasPrefix(txt, wantPrefix) && strings.Contains(txt, "go test ./internal/...") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected live header %q with running command, texts=%q", wantPrefix, tt.Texts())
	}

	done := m
	done.Streaming = false
	done.DurationMS = 4200
	tt2 := ui.NewTester(func() {
		a.renderBotWorkStatusHeader(components.NewPalette(false), done, "")
	}, 520, 60)
	wantWorked := a.tf("chat.workedFor", map[string]any{"duration": botWorkDurationLabel(4200)})
	if !tt2.HasText(wantWorked) {
		t.Fatalf("expected finished header %q, texts=%q", wantWorked, tt2.Texts())
	}
}

func TestWorklogHeaderShowsPlanProgressAndFreshness(t *testing.T) {
	a, _ := newHeadlessApp(false, "zh-Hans")
	defer a.Close()

	th := &Thread{
		ID:        "t1",
		Status:    StatusRunning,
		StartedAt: time.Now().Add(-10 * time.Second),
	}
	m := &Message{
		ID:           "m1",
		ThinkingLive: true,
		PlanSteps: []PlanStep{
			{Title: "Push changes", Status: "done"},
			{Title: "Run checks", Status: "in_progress"},
			{Title: "Report back", Status: "pending"},
		},
		Tools: &ToolCallGroup{Items: []*ToolCallItem{{
			ID: "c1", Kind: "command", Action: agent.ToolActionCommand,
			command: "go test ./...", Label: "Bash", Running: true,
		}}},
	}
	tt := ui.NewTester(func() {
		a.renderWorkStatus(components.NewPalette(false), nil, th, m, nil, nil, nil)
	}, 620, 80)

	workingPrefix := templatePrefix(a, "chat.workingElapsed", "{elapsed}")
	deadline := time.Now().Add(5 * time.Second)
	found := false
	for time.Now().Before(deadline) {
		tt.Frame()
		for _, txt := range tt.Texts() {
			if strings.HasPrefix(txt, workingPrefix) && strings.Contains(txt, a.tf("chat.planProgress", map[string]any{"done": 1, "total": 3})) {
				found = true
				break
			}
		}
		if found {
			break
		}
	}
	if !found {
		t.Fatalf("expected live header %q with plan progress, texts=%q", workingPrefix, tt.Texts())
	}
	if !frameHasTemplate(tt, a, "chat.lastActivityAgo", "{duration}") {
		t.Fatalf("expected freshness indicator, texts=%q", tt.Texts())
	}
}

// templatePrefix renders a locale template with its placeholder removed so
// assertions can prefix-match rendered values without pinning exact numbers.
func templatePrefix(a *App, key, placeholder string) string {
	return strings.TrimSpace(strings.ReplaceAll(a.t(key), placeholder, ""))
}

// frameHasTemplate matches a rendered locale template with an unknown value by
// checking the text around its placeholder (placeholder values shift per tick).
func frameHasTemplate(tt *ui.Tester, a *App, key, placeholder string) bool {
	before, after, found := strings.Cut(a.t(key), placeholder)
	if !found {
		return false
	}
	before, after = strings.TrimSpace(before), strings.TrimSpace(after)
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, before) && strings.Contains(txt, after) {
			return true
		}
	}
	return false
}

func frameHasPrefix(tt *ui.Tester, prefix string) bool {
	for _, txt := range tt.Texts() {
		if strings.HasPrefix(txt, prefix) {
			return true
		}
	}
	return false
}

func TestToolRailSubagentRowShowsWorkerAndElapsed(t *testing.T) {
	a, _ := newHeadlessApp(false, "zh-Hans")
	defer a.Close()

	m := &Message{ID: "m1", ThinkingLive: true}
	item := &ToolCallItem{
		ID:         "sa1",
		Kind:       "subagent",
		Label:      "Sub agent",
		Running:    true,
		StartedAt:  time.Now().Add(-192 * time.Second),
		workerText: "正在编辑 dept_b06.sql",
	}
	tt := ui.NewTester(func() {
		a.renderToolRailItem(components.NewPalette(false), nil, nil, m, item, false)
	}, 520, 120)

	frameUntil(t, tt, "sub-agent worker line visible", func() bool {
		return tt.HasText("正在编辑 dept_b06.sql")
	})
	if !frameHasPrefix(tt, "3m 12s") {
		t.Fatalf("expected live sub-agent elapsed 3m 12s, texts=%q", tt.Texts())
	}
}

func TestSidebarBotRowShowsRunningStatus(t *testing.T) {
	a, tt := newHeadlessApp(false, "zh-Hans")
	defer a.Close()

	mgr, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	a.InitBotsManager(mgr)
	bot, err := mgr.CreateBot(bots.CreateBotInput{Name: "OpsBot", Provider: "claude", OwnerName: "Owner"})
	if err != nil {
		t.Fatal(err)
	}
	chatID := bot.Chats[0].ID

	stepFinish := make(chan struct{})
	var turnStarted atomic.Bool
	a.Runner = &stubBotRunner{
		onStart: func(_ context.Context, _ agent.RunRequest, emit func(agent.Event)) (*agent.RunHandle, error) {
			done := make(chan struct{})
			if !turnStarted.CompareAndSwap(false, true) {
				go func() {
					defer close(done)
					emit(agent.Event{Kind: agent.EventDone})
				}()
				return agent.NewRunHandle(func() {}, done), nil
			}
			go func() {
				defer close(done)
				emit(agent.Event{Kind: agent.EventToolStart, ToolID: "c1", ToolKind: "command", ToolAction: agent.ToolActionCommand, ToolCommand: "go test ./internal/bots", ToolLabel: "Bash"})
				<-stepFinish
				emit(agent.Event{Kind: agent.EventToolEnd, ToolID: "c1"})
				emit(agent.Event{Kind: agent.EventDone})
			}()
			return agent.NewRunHandle(func() {}, done), nil
		},
	}

	a.openBotChat(bot.ID, chatID)
	a.startBotChatTurn(bot, chatID, "Run the checks")

	runningPrefix := templatePrefix(a, "bots.runningElapsed", "{elapsed}")
	deadline := time.Now().Add(5 * time.Second)
	foundRunning := false
	for time.Now().Before(deadline) {
		tt.Frame()
		for _, txt := range tt.Texts() {
			if strings.HasPrefix(txt, runningPrefix) && strings.Contains(txt, "go test ./internal/bots") {
				foundRunning = true
				break
			}
		}
		if foundRunning {
			break
		}
	}
	if !foundRunning {
		t.Fatalf("expected sidebar running status %q, texts=%q", runningPrefix, tt.Texts())
	}

	freshPrefix := templatePrefix(a, "chat.lastActivityAgo", "{duration}")
	if !frameHasTemplate(tt, a, "chat.lastActivityAgo", "{duration}") {
		t.Fatalf("expected bot chat freshness indicator %q, texts=%q", freshPrefix, tt.Texts())
	}

	close(stepFinish)
	frameUntil(t, tt, "sidebar status back to idle connectors", func() bool {
		return tt.HasText(a.tf("bots.connectorsOnline", map[string]any{"count": 0}))
	})
}

func TestBotWorkerRowLabelAndStatusColor(t *testing.T) {
	a, _ := newHeadlessApp(false, "zh-Hans")
	defer a.Close()

	if got := a.botWorkerRowLabel(bots.BotWorker{Branch: "bot/x-123"}); got != "bot/x-123" {
		t.Fatalf("branch label = %q", got)
	}
	// The human task title wins over the auto branch: titles stay unique even
	// when same-second dispatches collide on one branch name.
	if got := a.botWorkerRowLabel(bots.BotWorker{Branch: "bot/x-123", Title: "修复计划页"}); got != "修复计划页" {
		t.Fatalf("title should take precedence over branch, got %q", got)
	}
	if got := a.botWorkerRowLabel(bots.BotWorker{RepoName: "lims"}); got != "lims" {
		t.Fatalf("repo fallback = %q", got)
	}
	fallback := a.t("bots.workerUntitled")
	if got := a.botWorkerRowLabel(bots.BotWorker{}); got != fallback {
		t.Fatalf("empty fallback = %q, want %q", got, fallback)
	}

	pal := components.NewPalette(false)
	cases := []struct {
		status string
		want   s.Color
	}{
		{"running", pal.Link},
		{"waiting", pal.Warning},
		{"error", pal.Danger},
		{"ready", pal.Success},
		{"queued", pal.TextMuted},
		{"", pal.TextMuted},
	}
	for _, tc := range cases {
		if got := botWorkerStatusColor(pal, tc.status); got != tc.want {
			t.Fatalf("status %q color mismatch", tc.status)
		}
	}
}

func TestSidebarQueuedWorkerShowsLabelInsteadOfBareDot(t *testing.T) {
	a, tt := newHeadlessApp(false, "zh-Hans")
	defer a.Close()

	mgr, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	a.InitBotsManager(mgr)
	bot, err := mgr.CreateBot(bots.CreateBotInput{Name: "OpsBot", Provider: "claude", OwnerName: "Owner"})
	if err != nil {
		t.Fatal(err)
	}
	// A worker dispatched before its worktree exists carries no branch yet;
	// the sidebar row must still show a meaningful label, not a bare dot.
	if _, err := mgr.RegisterWorker(bot.ID, bots.BotWorker{Status: "queued", RepoName: "xingyun-lims", Title: "检查部门 BO6 改版"}); err != nil {
		t.Fatal(err)
	}

	a.openBotChat(bot.ID, bot.Chats[0].ID)
	tt.Frame()
	if !tt.HasText("检查部门 BO6 改版") {
		t.Fatalf("expected queued worker title in sidebar, texts=%q", tt.Texts())
	}

	// Fully anonymous legacy workers fall back to the localized label.
	if _, err := mgr.RegisterWorker(bot.ID, bots.BotWorker{Status: "queued"}); err != nil {
		t.Fatal(err)
	}
	frameUntil(t, tt, "untitled worker fallback visible", func() bool {
		return tt.HasText(a.t("bots.workerUntitled"))
	})
}

func TestBotContextMenuReorderAndPin(t *testing.T) {
	a, tt := newHeadlessApp(false, "zh-Hans")
	defer a.Close()

	mgr, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	a.InitBotsManager(mgr)
	for _, name := range []string{"Alpha", "Bravo", "Charlie"} {
		if _, err := mgr.CreateBot(bots.CreateBotInput{Name: name, Provider: "claude", OwnerName: "Owner"}); err != nil {
			t.Fatal(err)
		}
	}
	idByName := func(name string) string {
		for _, b := range mgr.Bots() {
			if b.Name == name {
				return b.ID
			}
		}
		return ""
	}
	names := func() []string {
		out := []string{}
		for _, b := range mgr.Bots() {
			out = append(out, b.Name)
		}
		return out
	}
	bravoID := idByName("Bravo")
	if bravoID == "" {
		t.Fatal("missing Bravo")
	}

	a.setActivePage("bots")
	tt.Frame()

	// Middle bot shows both relative moves; clicking down swaps with Charlie.
	a.openBotContextMenu("bot", bravoID, ui.Rect{})
	tt.Frame()
	if !tt.HasText(a.t("bots.moveUp")) || !tt.HasText(a.t("bots.moveDown")) || !tt.HasText(a.t("bots.pin")) {
		t.Fatalf("expected reorder and pin menu items, texts=%q", tt.Texts())
	}
	if err := tt.Click(a.t("bots.moveDown")); err != nil {
		t.Fatalf("click move down: %v", err)
	}
	tt.Frame()
	got := names()
	if len(got) != 3 || got[0] != "Alpha" || got[1] != "Charlie" || got[2] != "Bravo" {
		t.Fatalf("order after move down %v, want Alpha/Charlie/Bravo", got)
	}

	// Pinning Bravo jumps it above the unpinned bots with a persistent flag.
	a.openBotContextMenu("bot", bravoID, ui.Rect{})
	tt.Frame()
	if err := tt.Click(a.t("bots.pin")); err != nil {
		t.Fatalf("click pin: %v", err)
	}
	tt.Frame()
	got = names()
	if len(got) != 3 || got[0] != "Bravo" || got[1] != "Alpha" || got[2] != "Charlie" {
		t.Fatalf("order after pin %v, want Bravo first", got)
	}
	bravo := mgr.BotByID(bravoID)
	if bravo == nil || !bravo.Pinned {
		t.Fatal("Bravo must be flagged pinned")
	}

	// The pinned bot no longer offers a relative move up past the boundary.
	a.openBotContextMenu("bot", bravoID, ui.Rect{})
	tt.Frame()
	if tt.HasText(a.t("bots.moveUp")) {
		t.Fatalf("first visible bot must not offer move up, texts=%q", tt.Texts())
	}
	if err := tt.Click(a.t("bots.unpin")); err != nil {
		t.Fatalf("click unpin: %v", err)
	}
	tt.Frame()
	if bravo := mgr.BotByID(bravoID); bravo != nil && bravo.Pinned {
		t.Fatal("Bravo must be unpinned")
	}
	if got := names(); len(got) != 3 || got[0] != "Bravo" || got[1] != "Alpha" || got[2] != "Charlie" {
		t.Fatalf("order after unpin %v, want Bravo dropped to the top of the unpinned group", got)
	}
}

func TestBotChatRowShowsRunningProgress(t *testing.T) {
	a, tt := newHeadlessApp(false, "zh-Hans")
	defer a.Close()

	mgr, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	a.InitBotsManager(mgr)
	bot, err := mgr.CreateBot(bots.CreateBotInput{Name: "StarBot", Provider: "claude", OwnerName: "Owner"})
	if err != nil {
		t.Fatal(err)
	}
	chat2, err := mgr.CreateChat(bot.ID, "Chat 2")
	if err != nil {
		t.Fatal(err)
	}

	st := a.ensureBotsState()
	runKey := a.botRunKey(botViewChat, bot.ID+":"+chat2.ID)
	st.runs.set(runKey, func() {})
	st.runs.setActivity(runKey, "执行 git status")

	a.openBotChat(bot.ID, chat2.ID)
	tt.Frame()
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, "bots-chat-running.png"), tt.Image())
	}

	// Both the bot row and the running chat row ("Chat 2") display live progress.
	count := 0
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "执行 git status") {
			count++
		}
	}
	if count < 2 {
		t.Fatalf("expected running activity in both bot row and Chat 2 row (got %d occurrences), texts=%q", count, tt.Texts())
	}
}

func TestSidebarWorkerRowShowsLiveProgress(t *testing.T) {
	a, tt := newHeadlessApp(false, "zh-Hans")
	defer a.Close()

	mgr, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	a.InitBotsManager(mgr)
	bot, err := mgr.CreateBot(bots.CreateBotInput{Name: "OpsBot", Provider: "claude", OwnerName: "Owner"})
	if err != nil {
		t.Fatal(err)
	}
	wk, err := mgr.RegisterWorker(bot.ID, bots.BotWorker{
		Status: "waiting",
		Branch: "bot/ops-1611",
		Title:  "修复 lab-request 模块",
	})
	if err != nil {
		t.Fatal(err)
	}

	stepFinish := make(chan struct{})
	var turnStarted atomic.Bool
	a.Runner = &stubBotRunner{
		onStart: func(_ context.Context, _ agent.RunRequest, emit func(agent.Event)) (*agent.RunHandle, error) {
			done := make(chan struct{})
			if !turnStarted.CompareAndSwap(false, true) {
				go func() {
					defer close(done)
					emit(agent.Event{Kind: agent.EventDone})
				}()
				return agent.NewRunHandle(func() {}, done), nil
			}
			go func() {
				defer close(done)
				emit(agent.Event{Kind: agent.EventToolStart, ToolID: "w1", ToolKind: "command", ToolAction: agent.ToolActionCommand, ToolCommand: "rg -n OrderDraft executor", ToolLabel: "Bash"})
				<-stepFinish
				emit(agent.Event{Kind: agent.EventToolEnd, ToolID: "w1"})
				emit(agent.Event{Kind: agent.EventDone})
			}()
			return agent.NewRunHandle(func() {}, done), nil
		},
	}

	a.openBotChat(bot.ID, bot.Chats[0].ID)
	a.startBotWorkerTurn(bot, wk.ID, "修复它")

	runningPrefix := templatePrefix(a, "bots.runningElapsed", "{elapsed}")
	deadline := time.Now().Add(5 * time.Second)
	liveRows := 0
	for time.Now().Before(deadline) {
		tt.Frame()
		liveRows = 0
		for _, txt := range tt.Texts() {
			if strings.HasPrefix(txt, runningPrefix) && strings.Contains(txt, "rg -n OrderDraft executor") {
				liveRows++
			}
		}
		if liveRows >= 3 {
			break
		}
	}
	if liveRows < 3 {
		t.Fatalf("expected worker, chat and bot rows to show live progress, got %d rows, texts=%q", liveRows, tt.Texts())
	}

	close(stepFinish)
	settled := false
	settleDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(settleDeadline) {
		tt.Frame()
		live := false
		for _, txt := range tt.Texts() {
			if strings.HasPrefix(txt, runningPrefix) || strings.Contains(txt, "rg -n OrderDraft executor") {
				live = true
				break
			}
		}
		if !live {
			settled = true
			break
		}
	}
	if !settled {
		t.Fatalf("sidebar should settle after the worker turn ends, texts=%q", tt.Texts())
	}
	// Title-first labeling keeps the row identifiable even when auto branches collide.
	if !tt.HasText("修复 lab-request 模块") {
		t.Fatalf("worker row label missing after settle, texts=%q", tt.Texts())
	}
}

func TestBotGroupSidebarAndTranscriptLiveProgress(t *testing.T) {
	a, tt := newHeadlessApp(false, "zh-Hans")
	defer a.Close()

	mgr, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	a.InitBotsManager(mgr)
	alpha, err := mgr.CreateBot(bots.CreateBotInput{Name: "Alpha", Provider: "claude", OwnerName: "Owner"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.CreateBot(bots.CreateBotInput{Name: "Beta", Provider: "claude", OwnerName: "Owner"}); err != nil {
		t.Fatal(err)
	}
	grp, err := mgr.CreateGroup("星允产品", []string{alpha.ID, mgr.Bots()[1].ID}, "mention")
	if err != nil {
		t.Fatal(err)
	}

	stepFinish := make(chan struct{})
	var turnStarted atomic.Bool
	a.Runner = &stubBotRunner{
		onStart: func(_ context.Context, _ agent.RunRequest, emit func(agent.Event)) (*agent.RunHandle, error) {
			done := make(chan struct{})
			if !turnStarted.CompareAndSwap(false, true) {
				go func() {
					defer close(done)
					emit(agent.Event{Kind: agent.EventDone})
				}()
				return agent.NewRunHandle(func() {}, done), nil
			}
			go func() {
				defer close(done)
				emit(agent.Event{Kind: agent.EventToolStart, ToolID: "g1", ToolKind: "command", ToolAction: agent.ToolActionCommand, ToolCommand: "rg -n 星允清单", ToolLabel: "Bash"})
				<-stepFinish
				emit(agent.Event{Kind: agent.EventToolEnd, ToolID: "g1"})
				emit(agent.Event{Kind: agent.EventDone})
			}()
			return agent.NewRunHandle(func() {}, done), nil
		},
	}

	a.setActivePage("bots")
	a.openBotGroup(grp.ID)
	tt.Frame()
	if !tt.HasText(a.tf("bots.groupMembers", map[string]any{"count": 2})) {
		t.Fatalf("expected idle group member count, texts=%q", tt.Texts())
	}

	a.startBotGroupReply(mgr, grp.ID, alpha, "审计星允清单", "")

	runningPrefix := templatePrefix(a, "bots.runningElapsed", "{elapsed}")
	deadline := time.Now().Add(5 * time.Second)
	groupLive, headerLive := false, false
	for time.Now().Before(deadline) {
		tt.Frame()
		for _, txt := range tt.Texts() {
			if strings.HasPrefix(txt, runningPrefix) && strings.Contains(txt, "rg -n 星允清单") {
				groupLive = true
			}
			if strings.HasPrefix(txt, templatePrefix(a, "chat.workingElapsed", "{elapsed}")) && strings.Contains(txt, "rg -n 星允清单") {
				headerLive = true
			}
		}
		if groupLive && headerLive {
			break
		}
	}
	if !groupLive {
		t.Fatalf("expected sidebar group row live status, texts=%q", tt.Texts())
	}
	if !headerLive {
		t.Fatalf("expected group transcript live work-log header, texts=%q", tt.Texts())
	}

	close(stepFinish)
	settled := false
	settleDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(settleDeadline) {
		tt.Frame()
		live := false
		for _, txt := range tt.Texts() {
			if strings.HasPrefix(txt, runningPrefix) && strings.Contains(txt, "rg -n 星允清单") {
				live = true
				break
			}
		}
		if !live && tt.HasText(a.tf("bots.groupMembers", map[string]any{"count": 2})) {
			settled = true
			break
		}
	}
	if !settled {
		t.Fatalf("group row should settle back to member count, texts=%q", tt.Texts())
	}
}

func TestQueuedWorkersClaimedByDesktop(t *testing.T) {
	a, tt := newHeadlessApp(false, "zh-Hans")
	defer a.Close()

	mgr, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	a.Repos = []Repo{{Name: "xingyun-lims", Path: filepath.Join(t.TempDir(), "repo"), RemoteSlug: "PhyQxx/xingyun-lims"}}
	a.InitBotsManager(mgr)
	bot, err := mgr.CreateBot(bots.CreateBotInput{Name: "OpsBot", Provider: "claude", OwnerName: "Owner"})
	if err != nil {
		t.Fatal(err)
	}
	// The `cove bot worker create` CLI registers workers as queued with the
	// remote slug instead of a local checkout name; the desktop must adopt
	// them and launch the real worktree flow.
	wk, err := mgr.RegisterWorker(bot.ID, bots.BotWorker{
		Status:   "queued",
		ChatID:   bot.Chats[0].ID,
		RepoName: "PhyQxx/xingyun-lims",
		Title:    "负责 AI v2.0 首批 M0",
	})
	if err != nil {
		t.Fatal(err)
	}

	launched, superseded := false, false
	frameUntil(t, tt, "queued worker claimed and relaunched", func() bool {
		for _, w := range mgr.BotByID(bot.ID).Workers {
			switch w.Status {
			case "waiting":
				if w.RepoName == "xingyun-lims" {
					launched = true
				}
			case "superseded":
				if w.ID == wk.ID {
					superseded = true
				}
			}
		}
		return launched && superseded
	})
	_ = tt
	if !launched || !superseded {
		statuses := []string{}
		for _, w := range mgr.BotByID(bot.ID).Workers {
			statuses = append(statuses, w.ID+":"+w.Status+":"+w.RepoName)
		}
		t.Fatalf("expected replacement waiting worker and superseded orphan, launched=%v superseded=%v workers=%v", launched, superseded, statuses)
	}
}

func TestDispatchWorkersGetUniqueBranches(t *testing.T) {
	a, _ := newHeadlessApp(false, "zh-Hans")
	defer a.Close()

	mgr, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	a.Repos = []Repo{{Name: "lims", Path: filepath.Join(t.TempDir(), "lims")}}
	a.InitBotsManager(mgr)
	bot, err := mgr.CreateBot(bots.CreateBotInput{Name: "OpsBot", Provider: "claude", OwnerName: "Owner"})
	if err != nil {
		t.Fatal(err)
	}

	// Two workers dispatched in the same second (e.g. a claim sweep adopting
	// several queued tasks) must not share a branch: the worktree path is
	// derived from it and a collision starves every later worker.
	w1, err1 := a.dispatchBotWorkerForRepo(bot, bot.Chats[0].ID, "", "task one")
	w2, err2 := a.dispatchBotWorkerForRepo(bot, bot.Chats[0].ID, "", "task two")
	if err1 != nil || err2 != nil {
		t.Fatalf("dispatch failed: %v / %v", err1, err2)
	}
	if w1.Branch == "" || w2.Branch == "" || w1.Branch == w2.Branch {
		t.Fatalf("branches must be unique, got %q and %q", w1.Branch, w2.Branch)
	}
}
