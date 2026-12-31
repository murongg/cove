package coveui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"cove/internal/agent"
	"cove/internal/config"

	mygo "github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func newQuotaResumeTestApp(t *testing.T, th *Thread) (*App, *featureCaptureRunner) {
	t.Helper()
	a := NewApp()
	a.DisableLiveTerminal()
	t.Cleanup(a.Close)
	a.ApplyPreferences(filepath.Join(t.TempDir(), "preferences.json"), config.DefaultPreferences())
	a.ShowOnboarding = false
	a.LocaleOverride = "en"
	a.Threads = []*Thread{th}
	a.ActiveThreadID = th.ID
	a.resetChatPanes()
	a.CLIStatus = agentQuotaTestCLIs()
	runner := &featureCaptureRunner{}
	a.Runner = runner
	return a, runner
}

func TestQuotaLimitedTurnOffersResume(t *testing.T) {
	th := &Thread{ID: "mock", Workspace: WorkspaceQuick, Provider: ProviderZCode, SessionID: "mock-session", Status: StatusReady}
	a, runner := newQuotaResumeTestApp(t, th)
	tester := ui.NewTester(a.View, 1100, 720)
	th.Messages = []*Message{{ID: "mock-user", IsUser: true, Text: "Ship the feature"}}
	reply := &Message{ID: "mock-reply", ThinkingLive: true}
	th.Messages = append(th.Messages, reply)
	a.applyAgentEvent(th, reply, agent.Event{Kind: agent.EventError, Err: "您的 Coding Plan 额度已用尽，请等待额度重置"}, nil, false)
	a.applyAgentEvent(th, reply, agent.Event{Kind: agent.EventDone}, nil, false)
	if !th.quotaLimited || !th.quotaBlocked() {
		t.Fatal("a usage limit failure was not recognized")
	}
	tester.Frame()
	if _, ok := tester.Find("Resume once when quota resets"); !ok || !tester.HasText("Usage limit reached") {
		t.Fatal("the usage limit state did not offer a resume")
	}
	if err := tester.Click("Resume once when quota resets"); err != nil {
		t.Fatal(err)
	}
	if !th.resumeOnQuota || !a.quota.tracked[ProviderZCode] {
		t.Fatal("the request did not arm a resume together with usage tracking")
	}
	tester.Frame()
	if _, ok := tester.Find("Cancel automatic resume"); !ok || !tester.HasText("Waiting for usage to reset") {
		t.Fatal("the armed request is not shown as waiting")
	}
	if len(runner.reqs) > 0 {
		t.Fatal("resumed before a usage reading")
	}
	if err := tester.Click("Cancel automatic resume"); err != nil {
		t.Fatal(err)
	}
	if th.resumeOnQuota {
		t.Fatal("the request was not cancelled")
	}
	saved, err := config.Load(a.PrefsPath)
	if err != nil || len(saved.QuotaAgents) != 1 || saved.QuotaAgents[0] != string(ProviderZCode) {
		t.Fatalf("usage tracking turned on by the request did not persist: %v, %v", saved.QuotaAgents, err)
	}
}

func TestOtherTurnFailuresDoNotOfferResume(t *testing.T) {
	th := &Thread{ID: "mock", Workspace: WorkspaceQuick, Provider: ProviderZCode, SessionID: "mock-session", Status: StatusReady}
	a, _ := newQuotaResumeTestApp(t, th)
	tester := ui.NewTester(a.View, 1100, 720)
	reply := &Message{ID: "mock-reply", ThinkingLive: true}
	th.Messages = []*Message{{ID: "mock-user", IsUser: true, Text: "Ship the feature"}, reply}
	a.applyAgentEvent(th, reply, agent.Event{Kind: agent.EventError, Err: "dial tcp 127.0.0.1:8080: connection refused"}, nil, false)
	a.applyAgentEvent(th, reply, agent.Event{Kind: agent.EventDone}, nil, false)
	if th.quotaLimited || th.quotaBlocked() {
		t.Fatal("an unrelated failure was treated as a usage limit")
	}
	tester.Frame()
	if _, ok := tester.Find("Resume once when quota resets"); ok || tester.HasText("Usage limit reached") {
		t.Fatal("an unrelated failure offered a resume")
	}
}

func TestQuotaResumeContinuesPlainTurnOnce(t *testing.T) {
	th := &Thread{ID: "mock", Workspace: WorkspaceQuick, Provider: ProviderZCode, SessionID: "mock-session", Status: StatusReady, quotaLimited: true}
	a, runner := newQuotaResumeTestApp(t, th)
	a.quota.tracked = map[Provider]bool{ProviderZCode: true, ProviderClaude: true}
	th.Messages = []*Message{{ID: "mock-user", IsUser: true, Text: "Ship the feature"}}
	th.resumeOnQuota = true
	available := agent.Quota{Windows: []agent.QuotaWindow{{Minutes: 300, UsedPercent: 15}}}
	exhausted := agent.Quota{Windows: []agent.QuotaWindow{{Minutes: 300, UsedPercent: 100}}}
	// Only a reading for the thread's own agent with capacity in every window resumes.
	a.resumeQuotaLimited(ProviderClaude, available)
	a.resumeQuotaLimited(ProviderZCode, exhausted)
	a.resumeQuotaLimited(ProviderZCode, agent.Quota{})
	if len(runner.reqs) > 0 || !th.resumeOnQuota {
		t.Fatal("resumed without recovered usage for the thread's agent")
	}
	var got []mygo.NotificationOptions
	a.notifyFunc = func(opts mygo.NotificationOptions) { got = append(got, opts) }
	a.NotifyComplete = true
	a.resumeQuotaLimited(ProviderZCode, available)
	if th.RunHandle == nil {
		t.Fatalf("did not resume: status %v, tracked %v", th.Status, a.quota.tracked)
	}
	// The capture runner records its request from the turn goroutine, and its
	// completion later replaces the notification with the finished one.
	notified := append([]mygo.NotificationOptions(nil), got...)
	<-th.RunHandle.Done()
	if len(runner.reqs) != 1 {
		t.Fatalf("got %d resumes, want one", len(runner.reqs))
	}
	if req := runner.reqs[0]; req.Prompt != "Continue where you left off." || req.SessionID != "mock-session" {
		t.Fatalf("resume = %q in session %q, want the continue prompt in the same session", req.Prompt, req.SessionID)
	}
	if th.resumeOnQuota {
		t.Fatal("the request was not consumed")
	}
	if len(th.Messages) != 3 || th.Messages[1].Text != "Continue where you left off." || !th.Messages[1].IsUser {
		t.Fatalf("transcript = %d messages, want the user prompt, the failure and the marked resume", len(th.Messages))
	}
	if items := th.Messages[2].Tools.Items; len(items) == 0 || items[0].Label != "Resumed automatically after the usage limit" {
		t.Fatalf("resume note = %+v, want a leading automatic-resume status row", items)
	}
	if len(notified) != 1 || notified[0].Title != "Usage recovered" || notified[0].Body != "Resumed automatically after the usage limit" || notified[0].Group != "thread:mock" {
		t.Fatalf("notification = %+v, want one grouped usage-recovered notification", notified)
	}
	a.resumeQuotaLimited(ProviderZCode, available)
	if len(runner.reqs) != 1 {
		t.Fatal("a later reading resumed the thread a second time")
	}
}

func TestQuotaResumeSkipsBusyAndUntrackedThreads(t *testing.T) {
	th := &Thread{ID: "mock", Workspace: WorkspaceQuick, Provider: ProviderZCode, SessionID: "mock-session", Status: StatusReady, quotaLimited: true}
	a, runner := newQuotaResumeTestApp(t, th)
	th.Messages = []*Message{{ID: "mock-user", IsUser: true, Text: "Ship the feature"}}
	th.resumeOnQuota = true
	available := agent.Quota{Windows: []agent.QuotaWindow{{Minutes: 300, UsedPercent: 15}}}
	a.resumeQuotaLimited(ProviderZCode, available)
	if len(runner.reqs) > 0 || !th.resumeOnQuota {
		t.Fatal("resumed without usage tracking")
	}
	a.quota.tracked = map[Provider]bool{ProviderZCode: true}
	th.RunHandle = agent.NewRunHandle(func() {}, make(chan struct{}))
	a.resumeQuotaLimited(ProviderZCode, available)
	if len(runner.reqs) > 0 || th.resumeOnQuota {
		t.Fatal("resumed a busy thread or kept a request the busy state consumed")
	}
	th.RunHandle = nil
	th.resumeOnQuota = true
	a.clearAgentQuota(ProviderZCode)
	if th.resumeOnQuota {
		t.Fatal("clearing the agent's usage kept the request")
	}
}

func TestGoalQuotaResumeUsesEachAgentCommand(t *testing.T) {
	th := &Thread{ID: "mock", Workspace: WorkspaceQuick, Provider: ProviderZCode, SessionID: "mock-session", Status: StatusReady,
		goal: &agent.Goal{Objective: "mock task", Status: "usageLimited"}, AvailableCommands: []agent.SlashCommand{{Name: "goal"}}}
	a, runner := newQuotaResumeTestApp(t, th)
	tester := ui.NewTester(a.View, 1100, 720)
	a.quota.tracked = map[Provider]bool{ProviderZCode: true}
	if err := tester.Click("Resume once when quota resets"); err != nil {
		t.Fatal(err)
	}
	a.resumeQuotaLimited(ProviderZCode, agent.Quota{Windows: []agent.QuotaWindow{{Minutes: 300, UsedPercent: 20}}})
	if len(runner.reqs) != 1 || runner.reqs[0].Prompt != "/goal resume" {
		t.Fatalf("resume = %+v, want the agent's own goal resume command", runner.reqs)
	}
	if th.RunHandle != nil {
		<-th.RunHandle.Done()
	}
	// Without an advertised goal command the saved goal cannot be resumed by name.
	th.AvailableCommands = nil
	if got := a.quotaResumePrompt(th); got != "Continue where you left off." {
		t.Fatalf("resume prompt = %q without a goal command", got)
	}
}

func TestQuotaResumeProbeFollowsWindowReset(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		th := &Thread{ID: "mock", Workspace: WorkspaceQuick, Provider: ProviderZCode, SessionID: "mock-session", Status: StatusReady, quotaLimited: true, resumeOnQuota: true}
		app, runner := newQuotaResumeTestApp(t, th)
		reset := time.Now().Add(5 * time.Minute)
		probes := 0
		app.quota.read = func(context.Context, agent.CLIStatus) (agent.Quota, error) {
			probes++
			if time.Now().Before(reset) {
				return agent.Quota{Windows: []agent.QuotaWindow{{Minutes: 300, UsedPercent: 100, ResetsAt: reset}}}, nil
			}
			return agent.Quota{Windows: []agent.QuotaWindow{{Minutes: 300, UsedPercent: 10, ResetsAt: reset.Add(5 * time.Hour)}}}, nil
		}
		app.setAgentQuotaTracking(ProviderZCode, true)
		synctest.Wait()
		if probes != 1 {
			t.Fatalf("got %d probes after tracking turned on, want 1", probes)
		}
		<-time.After(5 * time.Minute)
		synctest.Wait()
		if probes != 1 || len(runner.reqs) > 0 {
			t.Fatalf("probed %d times before the window reset", probes)
		}
		<-time.After(quotaResetGrace + 10*time.Second)
		synctest.Wait()
		if probes != 2 {
			t.Fatalf("got %d probes, want another one shortly after the window reset", probes)
		}
		if len(runner.reqs) != 1 || runner.reqs[0].Prompt != "Continue where you left off." || th.resumeOnQuota {
			t.Fatal("the waiting thread did not resume once its window reset")
		}
	})
}

func TestQuotaWaitStripRenders(t *testing.T) {
	for _, theme := range []struct {
		name, locale, limited, waiting, resume string
		dark                                   bool
	}{
		{"light", "en", "Usage limit reached", "Waiting for usage to reset", "Resume once when quota resets", false},
		{"dark", "en", "Usage limit reached", "Waiting for usage to reset", "Resume once when quota resets", true},
		{"compact-zh", "zh-Hans", "已达用量上限", "等待额度恢复", "额度恢复后自动继续一次", false},
	} {
		t.Run(theme.name, func(t *testing.T) {
			th := &Thread{ID: "mock", Workspace: WorkspaceQuick, Provider: ProviderZCode, SessionID: "mock-session", Status: StatusReady}
			a, _ := newQuotaResumeTestApp(t, th)
			a.LocaleOverride = theme.locale
			if theme.dark {
				a.ThemeMode = 2
			} else {
				a.ThemeMode = 1
			}
			// The tester renders a first frame on creation; settle the thread before it.
			th.Messages = []*Message{
				{ID: "mock-user", IsUser: true, Text: "Ship the feature"},
				{ID: "mock-reply", ThinkingLive: true},
			}
			a.applyAgentEvent(th, th.Messages[1], agent.Event{Kind: agent.EventError, Err: "您的 Coding Plan 额度已用尽，请等待额度重置"}, nil, false)
			a.applyAgentEvent(th, th.Messages[1], agent.Event{Kind: agent.EventDone}, nil, false)
			a.quota.tracked = map[Provider]bool{ProviderZCode: true}
			reset := time.Date(2026, 12, 27, 14, 30, 0, 0, time.Local)
			a.quota.entries = map[Provider]*quotaEntry{ProviderZCode: {
				checkedAt: reset.Add(-3 * time.Hour),
				reading:   agent.Quota{Plan: "Example Coding Plan", Windows: []agent.QuotaWindow{{Minutes: 300, UsedPercent: 100, ResetsAt: reset}}},
			}}
			tester := ui.NewTester(a.View, 1320, 840)
			if theme.locale != "" {
				tester.SetLocale(theme.locale)
			}
			shot := func(state string) {
				t.Helper()
				if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
					tester.Advance(260 * time.Millisecond)
					savePNG(t, filepath.Join(dir, "cove-quota-wait-"+theme.name+"-"+state+".png"), tester.Image())
				}
			}
			tester.Frame()
			if !tester.HasText(theme.limited) {
				t.Fatalf("strip is missing %q", theme.limited)
			}
			if _, ok := tester.Find(theme.resume); !ok {
				t.Fatalf("strip is missing the %q request", theme.resume)
			}
			shot("limited")
			if err := tester.Click(theme.resume); err != nil {
				t.Fatal(err)
			}
			tester.Frame()
			if !tester.HasText(theme.waiting) {
				t.Fatalf("armed strip is missing %q", theme.waiting)
			}
			shot("waiting")
		})
	}
}
