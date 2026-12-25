package core

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"cove/internal/agent"
)

func TestCollectHostQuotasRunsConcurrentlyPreservesOrderAndBudget(t *testing.T) {
	reset := time.Date(2030, 1, 2, 15, 4, 0, 0, time.UTC)
	targets := []HostQuotaTarget{
		{Provider: "codex", Label: "Codex CLI", CLI: agent.CLIStatus{Provider: agent.ProviderCodex, Installed: true}},
		{Provider: "grok", Label: "Grok Build", CLI: agent.CLIStatus{Provider: agent.ProviderGrok, Installed: true}},
		{Provider: "dsh", Label: "DeepSeek Harness", CLI: agent.CLIStatus{Provider: agent.ProviderDSH, Installed: true}},
	}

	var active atomic.Int32
	allStarted := make(chan struct{})
	start := time.Now()
	got := CollectHostQuotas(t.Context(), targets, func(ctx context.Context, cli agent.CLIStatus) (agent.Quota, error) {
		// Verify per-agent deadline exceeds the old 8s limit so CLI-based probes
		// (Grok, Antigravity, Hermes) are not cut off prematurely.
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) < 20*time.Second {
			t.Errorf("provider %s probe timeout too short: hasDeadline=%t remaining=%v", cli.Provider, ok, time.Until(deadline))
		}
		if active.Add(1) == int32(len(targets)) {
			close(allStarted)
		}
		select {
		case <-allStarted:
		case <-time.After(2 * time.Second):
			t.Errorf("provider %s did not run concurrently with sibling probes", cli.Provider)
		}
		switch cli.Provider {
		case agent.ProviderCodex:
			return agent.Quota{
				Plan:    "Example Pro",
				Windows: []agent.QuotaWindow{{Minutes: 300, UsedPercent: 25, ResetsAt: reset}},
			}, nil
		case agent.ProviderGrok:
			return agent.Quota{}, agent.ErrQuotaUnavailable
		case agent.ProviderDSH:
			return agent.Quota{Details: []string{"Balance: 10.00 USD"}}, nil
		default:
			return agent.Quota{}, errors.New("unexpected provider")
		}
	})
	if time.Since(start) >= 2*time.Second {
		t.Fatalf("expected concurrent barrier to complete immediately, took %v", time.Since(start))
	}
	if len(got) != 3 {
		t.Fatalf("len(got) = %d, want 3", len(got))
	}
	if got[0].Provider != "codex" || got[0].Status != "ok" || got[0].Summary != "Example Pro · 25%" || got[0].UsedPercent != 25 || got[0].ResetText != reset.Local().Format("15:04") {
		t.Fatalf("got[0] = %+v", got[0])
	}
	if got[1].Provider != "grok" || got[1].Status != "unavailable" || got[1].Error == "" {
		t.Fatalf("got[1] = %+v", got[1])
	}
	if got[2].Provider != "dsh" || got[2].Status != "ok" || got[2].Summary != "Balance: 10.00 USD" {
		t.Fatalf("got[2] = %+v", got[2])
	}
}
