package coveui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"cove/internal/agent"
)

func TestAgentQuotaSettings(t *testing.T) {
	for _, theme := range []struct {
		name, locale, shortcut string
		dark                   bool
		labels                 []string
	}{
		{"light", "en", "Agent usage", false, []string{"Refresh usage", "5 hours", "23% used", "Usage unavailable"}},
		{"dark", "en", "Agent usage", true, []string{"Refresh usage", "5 hours", "23% used", "Usage unavailable"}},
		{"compact-zh", "zh-Hans", "Agent 额度", false, []string{"刷新额度", "5 小时", "已用 23%", "暂无可用额度"}},
	} {
		t.Run(theme.name, func(t *testing.T) {
			app, tester := newHeadlessApp(theme.dark, theme.locale)
			app.CLIStatus = map[agent.Provider]agent.CLIStatus{
				agent.ProviderCodex: {Provider: agent.ProviderCodex, Installed: true},
				agent.ProviderPi:    {Provider: agent.ProviderPi, Installed: true},
			}
			app.agentQuotas = map[Provider]quotaEntry{
				ProviderCodex: {reading: agent.Quota{Windows: []agent.QuotaWindow{
					{Minutes: 300, UsedPercent: 23, ResetsAt: time.Date(2100, 1, 1, 12, 0, 0, 0, time.UTC)},
				}}},
				ProviderPi: {err: agent.ErrQuotaUnavailable},
			}
			app.Sync()
			tester.Frame()
			if err := tester.Click(theme.shortcut); err != nil {
				t.Fatal(err)
			}
			if !app.ShowSettings || app.SettingsSection != settingsSecAgents {
				t.Fatal("usage shortcut did not open Agents settings")
			}
			for _, label := range theme.labels {
				if !tester.HasText(label) {
					t.Errorf("missing %q", label)
				}
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				if theme.name == "compact-zh" {
					tester.Resize(880, 580)
					tester.Frame()
				}
				savePNG(t, filepath.Join(dir, "cove-agent-quota-"+theme.name+".png"), tester.Image())
			}
		})
	}
}

func TestAgentQuotaRefreshWhilePending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := NewApp()
		app.DisableLiveTerminal()
		app.CLIStatus = map[agent.Provider]agent.CLIStatus{
			agent.ProviderCodex:  {Installed: true},
			agent.ProviderClaude: {Installed: true},
		}
		app.agentQuotas = map[Provider]quotaEntry{
			ProviderClaude: {err: &agent.QuotaRateLimit{RetryAt: time.Now().Add(time.Hour)}},
		}
		unblock := make(chan struct{})
		calls := make(chan agent.Provider, 8)
		app.agentQuotaRead = func(ctx context.Context, status agent.CLIStatus) (agent.Quota, error) {
			calls <- status.Provider
			select {
			case <-unblock:
				return agent.Quota{Windows: []agent.QuotaWindow{{Minutes: 300, UsedPercent: 12}}}, nil
			case <-ctx.Done():
				return agent.Quota{}, ctx.Err()
			}
		}
		app.refreshAgentQuotas()
		app.refreshAgentQuotas()
		synctest.Wait()
		if len(calls) != 1 || <-calls != agent.ProviderCodex || !app.agentQuotas[ProviderCodex].loading {
			t.Errorf("unexpected quota requests or loading state: %+v", app.agentQuotas)
		}
		close(unblock)
		synctest.Wait()
		got := app.agentQuotas[ProviderCodex]
		if app.agentQuotaPending != 0 || got.loading || got.err != nil || len(got.reading.Windows) != 1 || got.reading.Windows[0].UsedPercent != 12 {
			t.Fatalf("refresh did not publish the reading: %+v", got)
		}
	})
}
