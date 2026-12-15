package bots

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"cove/internal/agent"
)

func SupportsGoals(provider string) bool {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "claude", "claude code", "codex", "codex cli":
		return true
	}
	return false
}

// Goal runs never inherit a bot's normal tool grants, control API, MCP servers
// or checkout. The owner reviews proposals outside the model turn.
func NewGoalExecutor(runner agent.Runner) AgentExecutor {
	return func(ctx context.Context, b *Bot, prompt, _ string) (string, error) {
		if runner == nil || !SupportsGoals(b.Provider) {
			return "", errors.New("unsupported goal provider")
		}
		dir, err := os.MkdirTemp("", "cove-goal-")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(dir)
		req := agent.RunRequest{
			Provider: agent.ProviderClaude, Mode: agent.ModeClaudePlan, WorktreePath: dir,
			Prompt: prompt, Model: b.Model, Effort: b.Effort, ServiceTier: b.ServiceTier,
			ThreadID: "bot-goal-" + newID(), WebSearch: true, GoalResearch: true,
		}
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(b.Provider)), "codex") {
			req.Provider, req.Mode = agent.ProviderCodex, agent.ModeCodexReadOnly
		}
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		var mu sync.Mutex
		var text strings.Builder
		var failure error
		handle, err := runner.Start(ctx, req, func(ev agent.Event) {
			mu.Lock()
			defer mu.Unlock()
			switch ev.Kind {
			case agent.EventText:
				if ev.ReplaceBlock {
					text.Reset()
				}
				text.WriteString(ev.Text)
			case agent.EventError:
				failure = errors.New(ev.Err)
			case agent.EventDone:
				if failure == nil && ev.Outcome != "" {
					failure = fmt.Errorf("goal turn %s", ev.Outcome)
				}
			case agent.EventApproval, agent.EventQuestions:
				failure = errors.New("goal requires interactive approval")
				cancel()
			}
		})
		if err != nil {
			return "", err
		}
		defer handle.Cancel()
		select {
		case <-ctx.Done():
			handle.Cancel()
			<-handle.Done()
		case <-handle.Done():
		}
		mu.Lock()
		defer mu.Unlock()
		if failure != nil {
			return "", failure
		}
		return strings.TrimSpace(text.String()), ctx.Err()
	}
}
