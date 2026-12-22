package coveui

import (
	"time"

	"cove/internal/agent"
	"cove/internal/analytics"
	"cove/internal/updater"
)

type analyticsState struct {
	endpoint, publicID string
	disabled           bool
	client             *analytics.Client
	lastPair           time.Time
}

func (s *analyticsState) stop() {
	if s.client != nil {
		s.client.Stop()
		s.client = nil
	}
}

// StartAnalytics is wired only by the desktop entry point, after preferences load.
func (a *App) StartAnalytics(endpoint, publicID string) {
	if updater.IsDevVersion(a.currentAppVersion()) {
		return
	}
	a.analytics.endpoint, a.analytics.publicID = endpoint, publicID
	a.syncAnalytics()
}

func (a *App) syncAnalytics() {
	s := &a.analytics
	if s.disabled {
		s.stop()
		return
	}
	// Give first-time users a chance to opt out before the first request.
	if a.ShowOnboarding || s.endpoint == "" || s.client != nil {
		return
	}
	s.lastPair = time.Now()
	s.client = analytics.New(s.endpoint, s.publicID, a.currentAppVersion())
	a.track("app_opened")
}

func (a *App) track(name string) {
	if c := a.analytics.client; c != nil {
		c.Track(name, a.currentLocaleTag(), analytics.Turn{})
	}
}

func (th *Thread) recordTurnStart() analytics.Turn {
	turn := analytics.Turn{Provider: "other", ChatActivity: "returning"}
	if isSupportedProvider(th.Provider) {
		turn.Provider = string(th.Provider)
	}
	day := th.StartedAt.Local().Format(time.DateOnly)
	// The new prompt and reply placeholder are already in Messages. Older chats
	// can lack a day marker after an upgrade, import or opt-out.
	switch {
	case th.analyticsDay == day:
		turn.ChatActivity = "follow_up"
	case th.analyticsDay == "" && len(th.Messages) == 2 && th.SessionID == "" && th.ImportedDir == nil && th.ExternalSource == "":
		turn.ChatActivity = "new"
		turn.ChatMode = string(th.workspaceMode())
	}
	th.analyticsDay = day
	return turn
}

func (a *App) trackTurnStart(th *Thread) {
	c := a.analytics.client
	if c == nil || th.IsDemo {
		return
	}
	started := th.StartedAt
	start := th.recordTurnStart()
	c.Track("agent_turn_started", a.currentLocaleTag(), start)
	// Exclude replayed journals and turns spanning a change in the sharing setting.
	th.finishAnalytics = func(outcome agent.TurnOutcome) {
		if a.analytics.client != c {
			return
		}
		turn := analytics.Turn{Provider: start.Provider}
		switch outcome {
		case agent.TurnFailed, agent.TurnCancelled, agent.TurnInterrupted:
			turn.Outcome = string(outcome)
		case "":
			turn.Outcome = "success"
		default:
			turn.Outcome = "unknown"
		}
		turn.DurationMS = max(1, time.Since(started).Milliseconds())
		c.Track("agent_turn_finished", a.currentLocaleTag(), turn)
	}
}

func (th *Thread) trackTurnEnd(outcome agent.TurnOutcome) {
	if th.finishAnalytics != nil {
		th.finishAnalytics(outcome)
		th.finishAnalytics = nil
	}
}
