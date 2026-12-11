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
)

func TestAgentQuotaSettings(t *testing.T) {
	for _, theme := range []struct {
		name, locale, shortcut string
		dark                   bool
		labels                 []string
	}{
		{"light", "en", "Agent usage", false, []string{"Check Updates", "Default model", "Account usage", "Refresh usage", "Track usage", "5 hours", "64% used"}},
		{"dark", "en", "Agent usage", true, []string{"Check Updates", "Default model", "Account usage", "Refresh usage", "Track usage", "5 hours", "64% used"}},
		{"compact-zh", "zh-Hans", "Agent 额度", false, []string{"检查更新", "默认模型", "账户额度", "刷新额度", "额度跟踪", "5 小时", "已用 64%"}},
	} {
		t.Run(theme.name, func(t *testing.T) {
			app, tester := newHeadlessApp(theme.dark, theme.locale)
			app.CLIStatus = agentQuotaTestCLIs()
			app.quota.tracked = map[Provider]bool{ProviderCodex: true, ProviderClaude: true}
			reset := time.Date(2026, 12, 10, 14, 30, 0, 0, time.UTC)
			app.quota.entries = map[Provider]*quotaEntry{
				ProviderCodex: {checkedAt: reset.Add(-3 * time.Hour), reading: agent.Quota{Plan: "Example Plus", Windows: []agent.QuotaWindow{
					{Minutes: 300, UsedPercent: 64, ResetsAt: reset},
					{Minutes: 10080, UsedPercent: 28, ResetsAt: reset.Add(72 * time.Hour)},
				}}},
				ProviderClaude: {checkedAt: reset.Add(-3 * time.Hour), reading: agent.Quota{Plan: "Example Pro", Windows: []agent.QuotaWindow{
					{Minutes: 300, UsedPercent: 19, ResetsAt: reset.Add(30 * time.Minute)},
					{Minutes: 10080, UsedPercent: 83, ResetsAt: reset.Add(48 * time.Hour)},
				}}},
			}
			app.Sync()
			tester.Frame()
			if err := tester.Click(theme.shortcut); err != nil {
				t.Fatal(err)
			}
			if !app.ShowSettings || app.SettingsSection != settingsSecAgents {
				t.Fatal("usage shortcut did not open the Agents settings page")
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

func TestAgentQuotaSwitchesDefaultOffAndPersist(t *testing.T) {
	app, tester := newHeadlessApp(false, "en")
	app.CLIStatus = agentQuotaTestCLIs()
	path := filepath.Join(t.TempDir(), "preferences.json")
	app.ApplyPreferences(path, config.DefaultPreferences())
	t.Cleanup(app.Close)
	app.ShowOnboarding = false
	app.Sync()
	tester.Frame()
	if err := tester.Click("Agent usage"); err != nil {
		t.Fatal(err)
	}
	if len(app.quota.tracked) != 0 {
		t.Fatalf("tracking enabled by default: %v", app.quota.tracked)
	}
	if err := tester.Click("Track usage for Codex"); err != nil {
		t.Fatal(err)
	}
	if !app.quota.tracked[ProviderCodex] || app.quota.tracked[ProviderClaude] {
		t.Fatalf("the switch changed the wrong agent: %v", app.quota.tracked)
	}
	saved, err := config.Load(path)
	if err != nil || len(saved.QuotaAgents) != 1 || saved.QuotaAgents[0] != "codex" {
		t.Fatalf("stored quota tracking = %v, %v", saved.QuotaAgents, err)
	}
	reopened := NewApp()
	reopened.DisableLiveTerminal()
	reopened.ApplyPreferences("", saved)
	if !reopened.quota.tracked[ProviderCodex] || reopened.quota.tracked[ProviderClaude] {
		t.Fatalf("reopened tracking = %v", reopened.quota.tracked)
	}
	tester.Frame()
	if err := tester.Click("Track usage for Codex"); err != nil {
		t.Fatal(err)
	}
	if app.quota.tracked[ProviderCodex] {
		t.Fatal("Codex quota tracking was not turned off")
	}
	saved, err = config.Load(path)
	if err != nil || len(saved.QuotaAgents) != 0 {
		t.Fatalf("disabled tracking persisted as %v, %v", saved.QuotaAgents, err)
	}
}

func TestAgentQuotaHidesUnsupportedProviders(t *testing.T) {
	for _, theme := range []struct {
		name string
		dark bool
	}{{"light", false}, {"dark", true}} {
		t.Run(theme.name, func(t *testing.T) {
			app, tester := newHeadlessApp(theme.dark, "en")
			defer app.Close()
			prefs := config.DefaultPreferences()
			prefs.Onboarded = true
			prefs.QuotaAgents = []string{string(ProviderKimi), string(ProviderMiMoCode), string(ProviderOhMyPi), string(ProviderCodeBuddy)}
			app.ApplyPreferences("", prefs)
			app.CLIStatus = map[agent.Provider]agent.CLIStatus{
				agent.ProviderKimi:      {Installed: true},
				agent.ProviderMiMoCode:  {Installed: true},
				agent.ProviderOhMyPi:    {Installed: true},
				agent.ProviderCodeBuddy: {Installed: true},
			}
			app.ShowSettings = true
			app.SettingsSection = settingsSecAgents
			app.Sync()
			tester.Frame()
			if _, ok := tester.Find("Track usage for Kimi"); !ok || !app.quota.tracked[ProviderKimi] {
				t.Error("a supported Agent lost its quota setting")
			}
			for _, provider := range []struct {
				id   Provider
				name string
			}{{ProviderMiMoCode, "MiMo Code"}, {ProviderOhMyPi, "Oh My Pi"}, {ProviderCodeBuddy, "CodeBuddy"}} {
				if _, ok := tester.Find("Track usage for " + provider.name); ok {
					t.Errorf("found a quota switch for %s", provider.name)
				}
				if app.quota.tracked[provider.id] {
					t.Errorf("restored an unsupported quota setting for %s", provider.name)
				}
				app.setAgentQuotaTracking(provider.id, true)
				if app.quota.tracked[provider.id] {
					t.Errorf("%s was tracked without an implemented reader", provider.name)
				}
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				if header, ok := tester.Find("Account usage"); ok {
					tester.Scroll(header.Center(), 0, 1600)
					tester.Frame()
				}
				savePNG(t, filepath.Join(dir, "cove-agent-quota-support-"+theme.name+".png"), tester.Image())
			}
		})
	}
}

func TestAgentQuotaPollsOnlyTrackedAgentsOnTheirOwnSchedule(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := NewApp()
		app.DisableLiveTerminal()
		defer app.Close()
		app.CLIStatus = agentQuotaTestCLIs()
		calls := make(chan agent.Provider, 8)
		app.quota.read = func(_ context.Context, status agent.CLIStatus) (agent.Quota, error) {
			calls <- status.Provider
			return agent.Quota{Windows: []agent.QuotaWindow{{Minutes: 300, UsedPercent: 12}}}, nil
		}
		expect := func(want ...agent.Provider) {
			t.Helper()
			synctest.Wait()
			if len(calls) != len(want) {
				t.Fatalf("got %d probes, want %v", len(calls), want)
			}
			for _, p := range want {
				if got := <-calls; got != p {
					t.Fatalf("got %s probe, want %s", got, p)
				}
			}
		}
		app.StartQuotaPolling()
		app.refreshAgentQuotas(true)
		expect()
		app.setAgentQuotaTracking(ProviderCodex, true)
		expect(agent.ProviderCodex)
		<-time.After(5 * time.Minute)
		app.setAgentQuotaTracking(ProviderClaude, true)
		expect(agent.ProviderClaude)
		<-time.After(quotaPollInterval - 5*time.Minute)
		expect(agent.ProviderCodex)
		<-time.After(5 * time.Minute)
		expect(agent.ProviderClaude)
		app.setAgentQuotaTracking(ProviderCodex, false)
		<-time.After(quotaPollInterval)
		expect(agent.ProviderClaude)
		app.setAgentQuotaTracking(ProviderClaude, false)
		if app.quota.timer != nil {
			t.Fatal("quota timer is still armed with tracking off")
		}
	})
}

func TestAgentQuotaStopsPendingProbeAndHonorsRetryAfter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := NewApp()
		app.DisableLiveTerminal()
		defer app.Close()
		app.CLIStatus = agentQuotaTestCLIs()
		calls := make(chan agent.Provider, 8)
		app.quota.read = func(ctx context.Context, status agent.CLIStatus) (agent.Quota, error) {
			calls <- status.Provider
			switch status.Provider {
			case agent.ProviderClaude:
				return agent.Quota{}, &agent.QuotaRateLimit{RetryAt: time.Now().Add(2 * quotaPollInterval)}
			default:
				<-ctx.Done()
				return agent.Quota{Windows: []agent.QuotaWindow{{Minutes: 300, UsedPercent: 99}}}, nil
			}
		}
		app.setAgentQuotaTracking(ProviderClaude, true)
		synctest.Wait()
		app.setAgentQuotaTracking(ProviderCodex, true)
		synctest.Wait()
		app.refreshAgentQuotas(true)
		app.setAgentQuotaTracking(ProviderCodex, false)
		synctest.Wait()
		if entry := app.quota.entries[ProviderCodex]; entry != nil {
			t.Fatalf("stopped probe published a result: %+v", entry)
		}
		<-time.After(quotaPollInterval)
		synctest.Wait()
		if len(calls) != 2 {
			t.Fatalf("unexpected probes during backoff: %d", len(calls))
		}
		<-time.After(quotaPollInterval)
		synctest.Wait()
		if len(calls) != 3 {
			t.Fatalf("should retry after provider cooldown, got %d calls", len(calls))
		}
	})
}

func agentQuotaTestCLIs() map[agent.Provider]agent.CLIStatus {
	return map[agent.Provider]agent.CLIStatus{
		agent.ProviderCodex:       {Installed: true},
		agent.ProviderClaude:      {Installed: true},
		agent.ProviderAntigravity: {Installed: true},
		agent.ProviderOpenCode:    {Installed: true},
		agent.ProviderHermes:      {Installed: true},
		agent.ProviderZCode:       {Installed: true},
		agent.ProviderPi:          {Installed: true},
		agent.ProviderGrok:        {Installed: false},
	}
}
