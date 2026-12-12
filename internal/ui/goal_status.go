package coveui

import (
	"time"

	"cove/internal/agent"
)

func (t *Thread) goalSeconds(now time.Time) int64 {
	sec := t.goal.TimeUsedSeconds
	since := t.goalAt
	if t.StartedAt.After(since) {
		since = t.StartedAt
	}
	if t.goal.Status == "active" && t.RunHandle != nil && !since.IsZero() {
		sec += max(0, int64(now.Sub(since)/time.Second))
	}
	return sec
}

func (t *Thread) freezeGoalClock() {
	if t.goal == nil || t.goal.Status != "active" || t.RunHandle == nil {
		return
	}
	snapshot := *t.goal
	snapshot.TimeUsedSeconds = t.goalSeconds(time.Now())
	t.goal = &snapshot
}

func goalStatusKey(provider Provider, status string) string {
	if provider == ProviderClaude && status == "complete" {
		return "goal.inferred"
	}
	return "goal." + status
}

func (a *App) applyGoalReport(t *Thread, msg *Message, next *agent.Goal, failed bool) {
	prev := t.goal
	if next == nil && prev == nil || next != nil && prev != nil && *prev == *next {
		return
	}
	now := time.Now()
	same := prev != nil && next != nil && prev.ID == next.ID && prev.Objective == next.Objective
	// Claude and OpenCode don't report elapsed time. Count only active turns.
	if same && next.TimeUsedSeconds == 0 && (t.Provider == ProviderClaude || t.Provider == ProviderOpenCode) {
		snapshot := *next
		snapshot.TimeUsedSeconds = t.goalSeconds(now)
		next = &snapshot
	}
	if !same || next.Status != "usageLimited" {
		t.resumeOnQuota = false
	}
	t.goal, t.goalAt = next, now
	transition := !same || prev.Status != next.Status
	check := same && next.LastCheck != "" && next.Checks > prev.Checks
	// A session restore is a snapshot, not work performed in the current reply.
	if msg != nil && !failed {
		if prev != nil && transition {
			if next == nil {
				a.addStatusItem(msg, a.t("goal.none"), prev.Objective)
			} else {
				a.addStatusItem(msg, a.t(goalStatusKey(t.Provider, next.Status)), next.Objective)
			}
		}
		if check {
			a.addStatusItem(msg, a.tf("goal.checkNumber", map[string]any{"count": next.Checks}), next.LastCheck)
		}
	}
	if !t.IsDemo && (transition || check) {
		a.savePreferences()
	}
}

// Only an explicit, in-memory request can start a turn. Never carry it
// through a restart, a session switch, another turn or a change of provider.
func (a *App) resumeLimitedGoals(reading agent.Quota) {
	if !a.quota.tracked[ProviderCodex] || len(reading.Windows) == 0 || !a.CLIStatus[agent.ProviderCodex].Installed || a.Runner == nil {
		return
	}
	for _, window := range reading.Windows {
		if window.UsedPercent >= 100 {
			return
		}
	}
	for _, t := range a.Threads {
		if !t.resumeOnQuota || t.Provider != ProviderCodex || t.goal == nil || t.goal.Status != "usageLimited" {
			continue
		}
		t.resumeOnQuota = false
		if busy, _ := threadActiveRun(t); busy || t.IsDemo || t.Status != StatusReady || t.SessionID == "" || t.ForkPending || len(t.Queue) > 0 || a.isRemovingWorktree(t) {
			continue
		}
		a.dispatchPromptToThread(nil, t, "/goal resume", nil, nil)
		a.markChat()
	}
}
