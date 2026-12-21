package coveui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"cove/internal/agent"
)

func TestUsageBreakdown(t *testing.T) {
	for _, locale := range []string{"en", "zh-Hans"} {
		a, tt := newHeadlessApp(locale != "en", locale)
		defer a.Close()
		th := a.activeThread()
		th.IsDemo = false
		th.Provider = ProviderCodex
		th.ModelID = "sample-model"
		th.Messages = nil
		th.Workspace = WorkspaceQuick
		th.WorktreePath = ""
		th.StartedAt = time.Date(2025, 1, 2, 12, 0, 0, 0, time.Local)
		for _, n := range []int{100, 160} {
			m := &Message{ID: a.nextID("sample")}
			th.Messages = append(th.Messages, m)
			a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventUsage, Usage: &agent.UsageStats{TotalTokens: n, ContextWindow: 1000, CostUSD: 0.15}}, nil, false)
		}
		th.ModelID = "new-model"
		saved := buildSavedMessages(th)
		if saved[1].UsageModel != "sample-model" || saved[1].UsageDay != "2025-01-02" {
			t.Fatal("source metadata not persisted")
		}
		a.forkThreadToNewTab(nil, th)
		groups := a.usageGroups(usageDate)
		if len(groups) != 1 || groups["2025-01-02"].TotalTokens != 160 {
			t.Fatal("fork counted twice", groups)
		}
		// Simulate saving only the recent transcript after a long session.
		th.Messages = th.Messages[1:]
		if got := a.usageGroups(usageDate)["2025-01-02"].TotalTokens; got != 60 {
			t.Fatalf("earlier usage assigned to first retained turn: %d", got)
		}
		click := func(name string) {
			t.Helper()
			if err := tt.Click(a.t(name)); err != nil {
				t.Fatal(err)
			}
		}
		click("quota.shortcut")
		click("usage.title")
		if !tt.HasText("60") || !tt.HasText("$0.15") {
			t.Fatal("expected cumulative token delta and reported turn costs")
		}
		click("usage.model")
		if !tt.HasText("sample-model") {
			t.Fatal("model changed retroactively")
		}
		if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
			tt.Advance(300 * time.Millisecond)
			savePNG(t, filepath.Join(dir, "usage-"+locale+".png"), tt.Image())
		}
		click("usage.date")
		if !tt.HasText("2025-01-02") {
			t.Fatal("missing local date")
		}
	}
}

func TestUsageHandoff(t *testing.T) {
	a, _ := newHeadlessApp(false, "en")
	defer a.Close()
	a.Repos = []Repo{{ID: "one", Name: "sample", Path: "/tmp/one/sample"}, {ID: "two", Name: "sample", Path: "/tmp/two/sample"}}
	th := &Thread{ID: "mock", RepoID: "one", Provider: ProviderCodex, SessionID: "first"}
	a.Threads = []*Thread{th, {ID: "other", RepoID: "two", Messages: []*Message{{Usage: &MessageUsage{TotalTokens: 1}}}}}
	record := func(n int) {
		m := &Message{ID: a.nextID("usage")}
		th.Messages = append(th.Messages, m)
		a.applyAgentEvent(th, m, agent.Event{Kind: agent.EventUsage, Usage: &agent.UsageStats{TotalTokens: n, ContextWindow: 1000}}, nil, false)
	}
	record(100)
	record(160)
	th.Provider = ProviderClaude
	if n := a.usageGroups(usageModel)[providerDisplayName(ProviderCodex)].TotalTokens; n != 160 {
		t.Errorf("codex after handoff: %d", n)
	}
	record(200)
	th.Provider = ProviderCodex
	th.SessionID = "second"
	record(300)
	groups := a.usageGroups(usageProject)
	if len(groups) != 2 {
		t.Errorf("same-name projects merged: %v", groups)
	}
	if n := a.usageGroups(usageModel)[providerDisplayName(ProviderCodex)].TotalTokens; n != 460 {
		t.Errorf("new session total %d", n)
	}
}

func TestUsageResumeLegacyCodex(t *testing.T) {
	a, _ := newHeadlessApp(false, "en")
	defer a.Close()
	reply := &Message{ID: "next"}
	th := &Thread{ID: "mock", Provider: ProviderCodex, SessionID: "sample", Messages: []*Message{
		{ID: "old", Usage: &MessageUsage{TotalTokens: 100, ContextWindow: 1000}}, reply,
	}}
	a.Threads = []*Thread{th}
	a.applyAgentEvent(th, reply, agent.Event{Kind: agent.EventUsage, Usage: &agent.UsageStats{TotalTokens: 160, ContextWindow: 1000}}, nil, false)
	if n := a.usageGroups(usageModel)[providerDisplayName(ProviderCodex)].TotalTokens; n != 60 {
		t.Fatalf("resumed usage %d", n)
	}
}
