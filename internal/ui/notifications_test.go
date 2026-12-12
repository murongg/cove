package coveui

import (
	"strings"
	"testing"

	"cove/internal/agent"

	"github.com/egoist/mygo"
)

func newNotificationTestApp(locale string) (*App, *[]mygo.NotificationOptions) {
	a := NewApp()
	a.DisableLiveTerminal()
	a.LocaleOverride = locale
	a.NotifyComplete = true
	a.NotifyApproval = true
	var got []mygo.NotificationOptions
	a.notifyFunc = func(opts mygo.NotificationOptions) {
		got = append(got, opts)
	}
	return a, &got
}

func TestDesktopNotificationCompletedTurnPrecision(t *testing.T) {
	a, got := newNotificationTestApp("en")
	a.Repos = []Repo{{ID: "repo-1", Name: "example/service", Path: "/tmp/example-service"}}
	th := &Thread{
		ID:         "th-1",
		RepoID:     "repo-1",
		Title:      "HI",
		Branch:     "feat/amber-wave",
		Provider:   ProviderOpenCode,
		ModelLabel: "custom/model-a",
		IsDemo:     true,
		Status:     StatusRunning,
	}
	a.Threads = []*Thread{th}
	msg := &Message{
		ID:           "m-1",
		ThinkingLive: true,
		WorkDuration: "2s",
		Text:         "## Summary\n\nUpdated `handler.go` and verified **all tests** pass. See [docs](https://example.com).",
	}
	th.Messages = []*Message{msg}

	a.applyAgentEvent(th, msg, agent.Event{Kind: agent.EventDone}, nil, false)

	if len(*got) != 1 {
		t.Fatalf("expected 1 notification, got %d", len(*got))
	}
	n := (*got)[0]
	if n.Title != "Task finished · example/service (amber-wave)" {
		t.Fatalf("unexpected Title: %q", n.Title)
	}
	if n.Subtitle != "HI · custom/model-a · 2s" {
		t.Fatalf("unexpected Subtitle: %q", n.Subtitle)
	}
	if strings.Contains(n.Title, "custom/model-a") || strings.Contains(n.Body, "custom/model-a") {
		t.Fatalf("model label should not be duplicated across title/body: %+v", n)
	}
	wantBody := "Summary Updated handler.go and verified all tests pass. See docs."
	if n.Body != wantBody {
		t.Fatalf("unexpected Body:\n got: %q\nwant: %q", n.Body, wantBody)
	}
	if n.Group != "thread:th-1" {
		t.Fatalf("unexpected Group: %q", n.Group)
	}
	if parseNotificationThreadID(n.ID) != "th-1" {
		t.Fatalf("notification ID %q did not round-trip thread ID", n.ID)
	}
}

func TestDesktopNotificationUntitledAndRenamedTab(t *testing.T) {
	a, got := newNotificationTestApp("zh-Hans")
	a.Repos = []Repo{{ID: "repo-1", Name: "example/web", Path: "/tmp/example-web"}}
	th := &Thread{
		ID:         "th-2",
		RepoID:     "repo-1",
		Title:      "amber-wave",
		Branch:     "feat/amber-wave",
		Provider:   ProviderClaude,
		ModelLabel: "Claude Sonnet",
		IsDemo:     true,
		Status:     StatusRunning,
	}
	a.Threads = []*Thread{th}

	// Untitled thread whose Title duplicates shortBranch should omit duplicate title from Subtitle.
	msg1 := &Message{ID: "m-1", Text: "已修复列表分页问题。", WorkDuration: "14s"}
	a.applyAgentEvent(th, msg1, agent.Event{Kind: agent.EventDone}, nil, false)
	if len(*got) != 1 {
		t.Fatalf("expected 1 notification, got %d", len(*got))
	}
	if (*got)[0].Title != "任务已完成 · example/web (amber-wave)" {
		t.Fatalf("unexpected zh Title: %q", (*got)[0].Title)
	}
	if (*got)[0].Subtitle != "Claude Sonnet · 14s" {
		t.Fatalf("expected branch-duplicate title omitted from Subtitle, got %q", (*got)[0].Subtitle)
	}

	// An explicitly chosen name still wins when it matches the branch.
	a.Panes = []*ChatPane{{ID: "pane-1", Tabs: []*ChatTab{{ID: "tab-1", ThreadID: th.ID}}}}
	a.startRenameTab("zh-Hans", a.Panes[0], a.Panes[0].Tabs[0])
	a.RenameTab.Draft = "amber-wave"
	a.commitRenameTab()
	if got := a.threadNotificationTaskTitle(th, th.ModelLabel); got != "amber-wave" {
		t.Fatalf("explicit task title = %q", got)
	}
	a.startRenameTab("zh-Hans", a.Panes[0], a.Panes[0].Tabs[0])
	a.RenameTab.Draft = "分页修复"
	a.commitRenameTab()
	msg2 := &Message{ID: "m-2", Text: "补充了单元测试。", WorkDuration: "6s"}
	a.applyAgentEvent(th, msg2, agent.Event{Kind: agent.EventDone}, nil, false)
	if len(*got) != 2 {
		t.Fatalf("expected 2 notifications, got %d", len(*got))
	}
	if (*got)[1].Subtitle != "分页修复 · Claude Sonnet · 6s" {
		t.Fatalf("expected custom tab title in Subtitle, got %q", (*got)[1].Subtitle)
	}
}

func TestDesktopNotificationToolAndPRFallbacksAndStopHook(t *testing.T) {
	a, got := newNotificationTestApp("en")
	a.Repos = []Repo{{ID: "repo-1", Name: "example/api", Path: "/tmp/example-api"}}
	th := &Thread{
		ID:         "th-3",
		RepoID:     "repo-1",
		Title:      "Ship release",
		Branch:     "feat/ship",
		Provider:   ProviderCodex,
		ModelLabel: "Codex",
		IsDemo:     true,
		Status:     StatusRunning,
	}
	a.Threads = []*Thread{th}

	// PR created takes priority when present.
	msgPR := &Message{
		ID:        "m-pr",
		CreatedPR: &PRBadge{Repo: "example/api", Number: "42", Title: "Add retry policy"},
		Text:      "Opened pull request and verified checks.",
	}
	a.applyAgentEvent(th, msgPR, agent.Event{Kind: agent.EventDone}, nil, false)
	if len(*got) != 1 || !strings.HasPrefix((*got)[0].Body, "PR #42 · Add retry policy") {
		t.Fatalf("expected PR summary in body, got %+v", *got)
	}

	// Empty text with tools summarizes non-reasoning actions.
	msgTools := &Message{
		ID: "m-tools",
		Tools: &ToolCallGroup{Items: []*ToolCallItem{
			{ID: "r1", Kind: "reasoning", Label: "Reasoning"},
			{ID: "t1", Kind: "edit", Label: "Edit server.go"},
			{ID: "t2", Kind: "command", Label: "Run go test ./..."},
		}},
	}
	a.applyAgentEvent(th, msgTools, agent.Event{Kind: agent.EventDone}, nil, false)
	if len(*got) != 2 || (*got)[1].Body != "Completed 2 actions · Run go test ./..." {
		t.Fatalf("expected tool summary in body, got %+v", (*got)[1])
	}

	// Stop hook (no active RunHandle) reuses latest assistant reply preview.
	th.Messages = []*Message{{ID: "m-last", Text: "Refactored cache invalidation logic."}}
	a.handleHookEvent(agent.HookEvent{ThreadID: th.ID, EventName: "Stop"})
	if len(*got) != 3 {
		t.Fatalf("expected 3 notifications, got %d", len(*got))
	}
	if (*got)[2].Title != "Task finished · example/api (ship)" || (*got)[2].Body != "Refactored cache invalidation logic." {
		t.Fatalf("unexpected stop-hook notification: %+v", (*got)[2])
	}
}

func TestDesktopNotificationFailureInterruptedAndCancelled(t *testing.T) {
	a, got := newNotificationTestApp("en")
	a.Repos = []Repo{{ID: "repo-1", Name: "example/api", Path: "/tmp/example-api"}}
	th := &Thread{
		ID:         "th-4",
		RepoID:     "repo-1",
		Title:      "Refactor parser",
		Branch:     "fix/parser",
		Provider:   ProviderClaude,
		ModelLabel: "Claude",
		IsDemo:     true,
		Status:     StatusRunning,
	}
	a.Threads = []*Thread{th}

	// Failure notifies with the exact error instead of earlier partial text.
	msgFail := &Message{ID: "m-fail", Text: "Started analyzing files..."}
	a.applyAgentEvent(th, msgFail, agent.Event{Kind: agent.EventError, Err: "429 Too Many Requests: quota exceeded"}, nil, false)
	a.applyAgentEvent(th, msgFail, agent.Event{Kind: agent.EventDone, Outcome: agent.TurnFailed}, nil, false)
	if len(*got) != 1 {
		t.Fatalf("expected 1 failure notification, got %d", len(*got))
	}
	if (*got)[0].Title != "Run failed · example/api (parser)" {
		t.Fatalf("unexpected failure Title: %q", (*got)[0].Title)
	}
	if (*got)[0].Body != "429 Too Many Requests: quota exceeded" {
		t.Fatalf("expected exact error in failure Body, got %q", (*got)[0].Body)
	}

	// Interruption (max_tokens) notifies with exact reason.
	msgInt := &Message{ID: "m-int"}
	a.applyAgentEvent(th, msgInt, agent.Event{Kind: agent.EventDone, Outcome: agent.TurnInterrupted, Text: "max_tokens"}, nil, false)
	if len(*got) != 2 {
		t.Fatalf("expected 2 notifications, got %d", len(*got))
	}
	if (*got)[1].Title != "Run interrupted · example/api (parser)" {
		t.Fatalf("unexpected interrupted Title: %q", (*got)[1].Title)
	}
	if !strings.Contains((*got)[1].Body, "token limit") {
		t.Fatalf("expected token limit reason in Body, got %q", (*got)[1].Body)
	}

	// User-cancelled turn must NOT send a desktop notification.
	msgCancel := &Message{ID: "m-cancel"}
	a.applyAgentEvent(th, msgCancel, agent.Event{Kind: agent.EventDone, Outcome: agent.TurnCancelled}, nil, false)
	if len(*got) != 2 {
		t.Fatalf("cancelled turn should not send notification, got %d", len(*got))
	}
}

func TestDesktopNotificationApprovalLocalizedAndRespectsSettings(t *testing.T) {
	a, got := newNotificationTestApp("zh-Hans")
	a.Repos = []Repo{{ID: "repo-1", Name: "example/core", Path: "/tmp/example-core"}}
	th := &Thread{
		ID:         "th-5",
		RepoID:     "repo-1",
		Title:      "更新部署脚本",
		Branch:     "chore/deploy",
		Provider:   ProviderClaude,
		ModelLabel: "Claude Opus",
		IsDemo:     true,
		Status:     StatusRunning,
	}
	a.Threads = []*Thread{th}
	msg := &Message{ID: "m-1"}

	a.applyAgentEvent(th, msg, agent.Event{
		Kind:             agent.EventApproval,
		ApprovalID:       "ap-1",
		ApprovalHeadline: "Run git push origin chore/deploy",
		ApprovalNote:     "Touches remote branch",
	}, nil, false)
	if len(*got) != 1 {
		t.Fatalf("expected 1 approval notification, got %d", len(*got))
	}
	n := (*got)[0]
	if n.Title != "需要审批 · example/core (deploy)" {
		t.Fatalf("unexpected approval Title: %q", n.Title)
	}
	if n.Subtitle != "更新部署脚本 · Claude Opus" {
		t.Fatalf("unexpected approval Subtitle: %q", n.Subtitle)
	}
	if n.Body != "Run git push origin chore/deploy — Touches remote branch" {
		t.Fatalf("unexpected approval Body: %q", n.Body)
	}

	// Hook PreToolUse uses the same localized structure.
	a.handleHookEvent(agent.HookEvent{
		ThreadID:  th.ID,
		EventName: "PreToolUse",
		ToolName:  "Bash",
		Command:   "rm -rf ./dist",
	})
	if len(*got) != 2 {
		t.Fatalf("expected 2 approval notifications, got %d", len(*got))
	}
	if (*got)[1].Title != "需要审批 · example/core (deploy)" || (*got)[1].Body != "Run rm -rf ./dist" {
		t.Fatalf("unexpected PreToolUse notification: %+v", (*got)[1])
	}

	// Turning off settings suppresses notifications.
	a.NotifyApproval = false
	a.NotifyComplete = false
	a.applyAgentEvent(th, msg, agent.Event{Kind: agent.EventApproval, ApprovalHeadline: "Run ls"}, nil, false)
	a.applyAgentEvent(th, msg, agent.Event{Kind: agent.EventDone}, nil, false)
	if len(*got) != 2 {
		t.Fatalf("disabled notification settings should suppress delivery, got %d", len(*got))
	}
}

func TestHandleNotificationClickSelectsThreadAndClosesOverlays(t *testing.T) {
	a, _ := newNotificationTestApp("en")
	target := a.Threads[len(a.Threads)-1]
	a.ShowSettings = true
	a.ShowOnboarding = true

	id := threadNotificationID(target.ID, "status")
	a.HandleNotificationClick(id)

	if a.ShowSettings || a.ShowOnboarding {
		t.Fatalf("expected settings/onboarding overlays closed on notification click")
	}
	if got := a.activeThread(); got == nil || got.ID != target.ID {
		t.Fatalf("expected active thread %q, got %v", target.ID, got)
	}
}

func TestNotificationTextPreviewStripsMarkdown(t *testing.T) {
	raw := "```go\nfmt.Println(\"ok\")\n```\n- First **bold** item\n> Quoted [link](https://example.com) and `code`"
	got := notificationTextPreview(raw, 140)
	want := "fmt.Println(\"ok\") First bold item Quoted link and code"
	if got != want {
		t.Fatalf("notificationTextPreview:\n got: %q\nwant: %q", got, want)
	}
}
