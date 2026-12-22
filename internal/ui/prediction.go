package coveui

import (
	"context"
	"strings"
	"time"

	"cove/internal/agent"
)

func (th *Thread) stopPrediction() {
	if th.cancelPrediction != nil {
		th.cancelPrediction()
		th.cancelPrediction = nil
	}
}

func (a *App) predictionSource(tab *ChatTab, th *Thread) *Message {
	if !a.InputPredictions || tab == nil || tab.ThreadID != th.ID || tab.HostURL != "" ||
		tab.edit != nil || tab.pendingSwitch != nil || tab.ComposerInput != "" || len(tab.Attachments) > 0 ||
		len(tab.QuotedRefs) > 0 || tab.quote.signal().Peek().id != "" || th.Status != StatusReady ||
		th.RunHandle != nil || len(th.Queue) > 0 || len(th.Messages) == 0 {
		return nil
	}
	m := th.Messages[len(th.Messages)-1]
	if m.IsUser || m.ThinkingLive || m.outcome != "" {
		return nil
	}
	return m
}

func (a *App) composerPrediction(tab *ChatTab, th *Thread) string {
	m := a.predictionSource(tab, th)
	if m == nil {
		return ""
	}
	if th.Provider == ProviderClaude && len(m.Suggestions) > 0 {
		return strings.TrimSpace(m.Suggestions[0])
	}
	if th.Provider == ProviderCodex {
		return m.prediction
	}
	return ""
}

func (a *App) predictCodex(th *Thread, msg *Message, turnID string) {
	if !a.InputPredictions || th.Provider != ProviderCodex || turnID == "" || th.SessionID == "" ||
		a.Runner == nil || a.ShowSettings || a.activePage != "" || a.predictionSource(a.activeTab(), th) != msg {
		return
	}
	th.stopPrediction()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	th.cancelPrediction = cancel
	runner := a.Runner
	req := agent.RunRequest{Provider: agent.ProviderCodex, SessionID: th.SessionID, SampleTurnID: turnID, WorktreePath: a.effectiveWorkDir(th)}
	go func() {
		var text string
		h, err := runner.Start(ctx, req, func(e agent.Event) {
			if e.Kind == agent.EventSuggestions && len(e.Suggestions) > 0 {
				text = e.Suggestions[0]
			}
		})
		if err == nil && h != nil {
			<-h.Done()
		}
		if ctx.Err() != nil {
			return
		}
		a.postOnUI(func() {
			defer cancel()
			// The user may have typed, switched tabs, or started another turn while sampling.
			if ctx.Err() != nil {
				return
			}
			th.cancelPrediction = nil
			if text != "" && th.SessionID == req.SessionID && a.predictionSource(a.activeTab(), th) == msg {
				msg.prediction = text
				bumpSig(th.turnRev)
			}
		})
	}()
}
