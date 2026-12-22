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

func (a *App) trackTurnStart(th *Thread) {
	c := a.analytics.client
	if c == nil || th.IsDemo {
		return
	}
	turn := analytics.Turn{Provider: "other"}
	if isSupportedProvider(th.Provider) {
		turn.Provider = string(th.Provider)
	}
	started := th.StartedAt
	c.Track("agent_turn_started", a.currentLocaleTag(), turn)
	// Exclude replayed journals and turns spanning a change in the sharing setting.
	th.finishAnalytics = func(outcome agent.TurnOutcome) {
		if a.analytics.client != c {
			return
		}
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
