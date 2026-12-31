package coveui

import (
	"context"
	"strings"
	"time"

	"cove/internal/agent"
	"github.com/egoist/mygo/ui"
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
		len(tab.QuotedRefs) > 0 || len(tab.quote.signal().Peek()) > 0 || th.Status != StatusReady ||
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

func (a *App) watchPredictions(tab *ChatTab, th *Thread) {
	ui.OnCleanup(th.stopPrediction)
	ui.Effect(func() {
		if !a.sig.inputPredictions.Get() {
			return
		}
		a.trackChat(&th.turnRev)
		a.sig.tabsRev.Get()
		a.sig.panesRev.Get()
		if th.Provider != ProviderCodex || a.Runner == nil || a.ShowSettings || a.activePage != "" || a.activeTab() != tab {
			return
		}
		msg := a.predictionSource(tab, th)
		if msg != nil && msg.predictionTurnID != "" && th.SessionID != "" && msg.predictionSession == th.SessionID {
			// Consume before starting to avoid billing twice on remount or cancellation.
			turnID := msg.predictionTurnID
			msg.predictionTurnID = ""
			a.predictCodex(th, msg, turnID)
		}
	})
}

func (a *App) predictCodex(th *Thread, msg *Message, turnID string) {
	th.stopPrediction()
	ctx, cancel := context.WithTimeout(a.lifecycleContext(), 30*time.Second)
	th.cancelPrediction = cancel
	runner := a.Runner
	req := agent.RunRequest{Provider: agent.ProviderCodex, SessionID: th.SessionID, SampleTurnID: turnID, WorktreePath: a.effectiveWorkDir(th)}
	a.applyCodexAccount(&req, a.effectiveCodexAccountID(th))
	go func() {
		// Publish the sample immediately; CLI shutdown can outlast the request deadline.
		h, err := runner.Start(ctx, req, func(e agent.Event) {
			if e.Kind != agent.EventSuggestions || len(e.Suggestions) == 0 || ctx.Err() != nil {
				return
			}
			text := e.Suggestions[0]
			a.postOnUI(func() {
				if ctx.Err() != nil {
					return
				}
				if text != "" && th.SessionID == req.SessionID && a.predictionSource(a.activeTab(), th) == msg {
					msg.prediction = text
					bumpSig(th.turnRev)
				}
			})
		})
		if err == nil && h != nil {
			<-h.Done()
		}
		if ctx.Err() == nil {
			// Queue cleanup after any pending suggestion callback on the UI thread.
			a.postOnUI(func() {
				if ctx.Err() == nil {
					th.stopPrediction()
				}
			})
		}
	}()
}
