package coveui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"cove/internal/agent"
	"cove/internal/components"
	"cove/internal/config"

	"github.com/egoist/mygo/ui"
)

func TestAgentQuotaPopover(t *testing.T) {
	for _, theme := range []struct {
		name, locale, shortcut, title, usage string
		dark                                 bool
	}{
		{"light", "en", "Agent usage", "Account usage", "64% used", false},
		{"dark", "en", "Agent usage", "Account usage", "64% used", true},
		{"compact-zh", "zh-Hans", "Agent 额度", "账户额度", "已用 64%", false},
	} {
		t.Run(theme.name, func(t *testing.T) {
			app, tester := newHeadlessApp(theme.dark, theme.locale)
			t.Cleanup(app.Close)
			app.CLIStatus = agentQuotaTestCLIs()
			app.CLIStatus[agent.ProviderKimi] = agent.CLIStatus{Installed: true}
			app.quota.tracked = map[Provider]bool{ProviderCodex: true, ProviderClaude: true}
			reset := time.Date(2026, 12, 10, 14, 30, 0, 0, time.UTC)
			app.quota.entries = map[Provider]*quotaEntry{
				ProviderCodex: {checkedAt: reset.Add(-3 * time.Hour), reading: agent.Quota{Plan: "Example Plus", Windows: []agent.QuotaWindow{
					{Minutes: 300, UsedPercent: 64, ResetsAt: reset},
					{Minutes: 10080, UsedPercent: 28, ResetsAt: reset.Add(72 * time.Hour)},
				}}},
				ProviderClaude: {checkedAt: reset.Add(-3 * time.Hour), reading: agent.Quota{
					Windows: []agent.QuotaWindow{{Minutes: 300, UsedPercent: 83, ResetsAt: reset}},
					Details: []string{"Example credits remaining"},
				}},
				ProviderKimi: {reading: agent.Quota{Details: []string{"Disabled example quota"}}},
			}
			if theme.name == "compact-zh" {
				tester.Resize(880, 580)
			}
			app.Sync()
			tester.Frame()
			trigger, ok := tester.Find(theme.shortcut)
			if !ok {
				t.Fatal("quota button is missing")
			}
			open := func() {
				t.Helper()
				if err := tester.Click(theme.shortcut); err != nil {
					t.Fatal(err)
				}
				if app.ShowSettings || !tester.HasExactText(theme.title) {
					t.Fatal("quota button did not open a popover in the workspace")
				}
			}
			open()
			heading, ok := tester.Find(theme.title)
			if !ok || heading.Y >= trigger.Y || heading.X < 0 || heading.Y < 0 {
				t.Fatalf("popover heading %+v is not above the quota button %+v", heading, trigger)
			}
			for _, label := range []string{theme.usage, "Example Plus", "Example credits remaining"} {
				if !tester.HasText(label) {
					t.Errorf("popover is missing %q", label)
				}
			}
			if tester.HasExactText("Kimi") || tester.HasText("Disabled example quota") {
				t.Error("popover shows an agent with quota tracking off")
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				tester.Advance(260 * time.Millisecond)
				savePNG(t, filepath.Join(dir, "cove-quota-popover-"+theme.name+".png"), tester.Image())
			}
			app.quota.entries[ProviderClaude].reading.Details[0] = "Updated example credits"
			app.markSettings()
			app.markSidebar()
			tester.Frame()
			if !tester.HasText("Updated example credits") || tester.HasText("Example credits remaining") {
				t.Error("open popover did not update when the quota changed")
			}
			app.setAgentQuotaTracking(ProviderClaude, false)
			tester.Frame()
			if tester.HasText("Updated example credits") || !tester.HasExactText(theme.usage) {
				t.Error("open popover did not remove the disabled quota")
			}
			tester.Key(0, ui.KeyEscape)
			if tester.HasExactText(theme.title) {
				t.Error("Escape did not dismiss the quota popover")
			}
			open()
			tester.ClickAt(ui.Point{X: 780, Y: 100})
			if tester.HasExactText(theme.title) {
				t.Error("clicking outside did not dismiss the quota popover")
			}
			open()
			tester.ClickAt(trigger.Center())
			if tester.HasExactText(theme.title) {
				t.Error("clicking the button again did not dismiss the quota popover")
			}
		})
	}
}

func TestAgentQuotaPopoverEmpty(t *testing.T) {
	app, tester := newHeadlessApp(false, "en")
	t.Cleanup(app.Close)
	app.CLIStatus = agentQuotaTestCLIs()
	app.Sync()
	tester.Frame()
	if err := tester.Click("Agent usage"); err != nil {
		t.Fatal(err)
	}
	if app.ShowSettings || !tester.HasExactText("Usage tracking is off for all agents.") {
		t.Fatal("popover did not show the empty tracking state")
	}
}

func TestAgentQuotaPopoverHidesDisabledAgents(t *testing.T) {
	app, tester := newHeadlessApp(false, "en")
	t.Cleanup(app.Close)
	app.CLIStatus = agentQuotaTestCLIs()
	app.quota.tracked = map[Provider]bool{ProviderCodex: true, ProviderClaude: true}
	app.quota.entries = map[Provider]*quotaEntry{
		ProviderCodex:  {checkedAt: time.Now(), reading: agent.Quota{Plan: "Sample plan"}},
		ProviderClaude: {checkedAt: time.Now(), reading: agent.Quota{Details: []string{"Claude example reading"}}},
	}
	app.EnabledAgents[ProviderClaude] = false
	app.Sync()
	tester.Frame()
	if err := tester.Click("Agent usage"); err != nil {
		t.Fatal(err)
	}
	if !tester.HasText("Sample plan") {
		t.Error("popover dropped an enabled tracked agent")
	}
	if tester.HasText("Claude example reading") {
		t.Error("popover lists a disabled agent")
	}
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		tester.Advance(260 * time.Millisecond)
		savePNG(t, filepath.Join(dir, "cove-quota-popover-disabled.png"), tester.Image())
	}
	// Re-enabling the agent restores its card while tracking stayed on throughout.
	app.EnabledAgents[ProviderClaude] = true
	app.markSettings()
	tester.Frame()
	if !tester.HasText("Claude example reading") {
		t.Error("popover did not restore the re-enabled agent")
	}
	// Tracking alone is not enough: tracked but disabled agents leave the empty state.
	app.EnabledAgents[ProviderCodex] = false
	app.EnabledAgents[ProviderClaude] = false
	app.markSettings()
	tester.Frame()
	if !tester.HasExactText("Usage tracking is off for all agents.") {
		t.Error("tracked but disabled agents did not fall back to the empty state")
	}
}

func TestAgentQuotaSettings(t *testing.T) {
	for _, theme := range []struct {
		name, locale string
		dark         bool
		labels       []string
	}{
		{"light", "en", false, []string{"Check Updates", "Default model", "Account usage", "Refresh usage", "Track usage", "5 hours", "64% used"}},
		{"dark", "en", true, []string{"Check Updates", "Default model", "Account usage", "Refresh usage", "Track usage", "5 hours", "64% used"}},
		{"compact-zh", "zh-Hans", false, []string{"检查更新", "默认模型", "账户额度", "刷新额度", "额度跟踪", "5 小时", "已用 64%"}},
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
			app.SettingsSection = settingsSecAgents
			app.OpenSettings()
			tester.Frame()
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
	app.SettingsSection = settingsSecAgents
	app.OpenSettings()
	tester.Frame()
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

func TestSidebarClickDuringQuotaUpdate(t *testing.T) {
	app, tester := newHeadlessApp(false, "en")
	t.Cleanup(app.Close)
	app.CLIStatus = agentQuotaTestCLIs()
	app.quota.tracked = map[Provider]bool{ProviderCodex: true}
	app.quota.read = func(context.Context, agent.CLIStatus) (agent.Quota, error) {
		return agent.Quota{Plan: "Sample plan"}, nil
	}
	clickDuringOutput(t, tester, app.t("sidebar.toggleProjectsSection"), func() {
		app.StartQuotaPolling()
		frameUntil(t, tester, "quota reading", func() bool {
			entry := app.quota.entries[ProviderCodex]
			return entry != nil && entry.reading.Plan == "Sample plan"
		})
	})
	if !app.ProjectsSectionCollapsed {
		t.Fatal("quota update interrupted sidebar collapse")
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

func TestAgentQuotaSkipsDisabledAgents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := NewApp()
		app.DisableLiveTerminal()
		defer app.Close()
		app.CLIStatus = agentQuotaTestCLIs()
		calls := make(chan agent.Provider, 8)
		app.quota.read = func(_ context.Context, status agent.CLIStatus) (agent.Quota, error) {
			calls <- status.Provider
			return agent.Quota{}, nil
		}
		app.setAgentQuotaTracking(ProviderCodex, true)
		synctest.Wait()
		if got := <-calls; got != agent.ProviderCodex {
			t.Fatalf("got %s probe, want codex", got)
		}
		// A disabled agent keeps its tracking opt-in but is neither polled nor listed.
		app.EnabledAgents[ProviderCodex] = false
		app.refreshAgentQuotas(false)
		synctest.Wait()
		if entry := app.quota.entries[ProviderCodex]; entry != nil {
			t.Fatalf("disabled agent kept a quota entry: %+v", entry)
		}
		<-time.After(2 * quotaPollInterval)
		synctest.Wait()
		select {
		case p := <-calls:
			t.Fatalf("probed a disabled agent: %s", p)
		default:
		}
		if app.quota.timer != nil {
			t.Fatal("quota timer stayed armed without an enabled tracked agent")
		}
		// Re-enabling resumes polling on the saved tracking preference.
		app.EnabledAgents[ProviderCodex] = true
		app.refreshAgentQuotas(false)
		synctest.Wait()
		select {
		case p := <-calls:
			if p != agent.ProviderCodex {
				t.Fatalf("got %s probe, want codex", p)
			}
		default:
			t.Fatal("re-enabled agent was not probed again")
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

func TestQuotaSummaryKeepsLongLabelsOnOneLine(t *testing.T) {
	a := NewApp()
	a.DisableLiveTerminal()
	defer a.Close()
	a.CLIStatus = agentQuotaTestCLIs()
	entry := &quotaEntry{}
	a.quota.entries = map[Provider]*quotaEntry{ProviderCodex: entry}
	height := func(label string) (float32, float32) {
		entry.reading.Plan = label
		status := a.quotaStatus(ProviderCodex, entry)
		tt := ui.NewTester(func() {
			a.renderQuotaSummary(components.NewPalette(false), modelOption{Provider: ProviderCodex, Name: label})
		}, 294, 300)
		name, ok := tt.Find(label)
		line, found := tt.Find(status)
		if !ok || !found {
			t.Fatal("missing quota labels")
		}
		return name.H, line.H
	}
	name, status := height("Sample")
	longName, longStatus := height("Example plan with a very long name that exceeds the width of the quota popover")
	if longName > name+1 || longStatus > status+1 {
		t.Errorf("summary heights grew from %v/%v to %v/%v", name, status, longName, longStatus)
	}
}

func TestQuotaStatusDistinguishesKeychainAndNoPlan(t *testing.T) {
	for _, tc := range []struct {
		locale string
		dark   bool
	}{
		{"en", false},
		{"en", true},
		{"zh-Hans", false},
		{"zh-Hans", true},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			app, tester := newHeadlessApp(tc.dark, tc.locale)
			t.Cleanup(app.Close)
			app.CLIStatus = agentQuotaTestCLIs()
			app.quota.tracked = map[Provider]bool{ProviderZCode: true}

			keychainStatus := app.quotaStatus(ProviderZCode, &quotaEntry{err: agent.ErrQuotaOSKeychain})
			noPlanStatus := app.quotaStatus(ProviderZCode, &quotaEntry{err: agent.ErrQuotaNoPlan})
			unavailStatus := app.quotaStatus(ProviderZCode, &quotaEntry{err: agent.ErrQuotaUnavailable})
			failedStatus := app.quotaStatus(ProviderZCode, &quotaEntry{err: errors.New("read failed")})

			if keychainStatus != app.t("quota.keychainLocked") || keychainStatus == unavailStatus || keychainStatus == failedStatus {
				t.Fatalf("keychainStatus = %q, want distinct localized quota.keychainLocked", keychainStatus)
			}
			if noPlanStatus != app.t("quota.noPlan") || noPlanStatus == unavailStatus || noPlanStatus == failedStatus || noPlanStatus == keychainStatus {
				t.Fatalf("noPlanStatus = %q, want distinct localized quota.noPlan", noPlanStatus)
			}

			// Render both states in Settings and in the 294px popover summary card.
			baseline := func() float32 {
				app.quota.entries = map[Provider]*quotaEntry{ProviderZCode: {err: agent.ErrQuotaUnavailable}}
				tt := ui.NewTester(func() {
					app.renderQuotaSummary(components.NewPalette(tc.dark), modelOption{Provider: ProviderZCode, Name: "ZCode"})
				}, 294, 300)
				rect, ok := tt.Find(unavailStatus)
				if !ok {
					t.Fatalf("popover missing baseline status %q", unavailStatus)
				}
				return rect.H
			}()
			for _, errCase := range []struct {
				err  error
				want string
			}{
				{agent.ErrQuotaOSKeychain, keychainStatus},
				{agent.ErrQuotaNoPlan, noPlanStatus},
			} {
				app.quota.entries = map[Provider]*quotaEntry{ProviderZCode: {err: errCase.err}}
				tt := ui.NewTester(func() {
					app.renderQuotaSummary(components.NewPalette(tc.dark), modelOption{Provider: ProviderZCode, Name: "ZCode"})
				}, 294, 300)
				rect, ok := tt.Find(errCase.want)
				if !ok {
					t.Errorf("popover missing status %q", errCase.want)
				} else if rect.H > baseline+1 {
					t.Errorf("popover status %q wrapped to height %v > baseline %v", errCase.want, rect.H, baseline)
				}
				app.SettingsSection = settingsSecAgents
				app.OpenSettings()
				app.Sync()
				tester.Frame()
				if !tester.HasExactText(errCase.want) {
					t.Errorf("settings view missing status %q", errCase.want)
				}
			}
		})
	}
}

func TestZCodeQuotaRefreshAfterAuthorization(t *testing.T) {
	a, _ := newHeadlessApp(false, "zh-Hans")
	defer a.Close()
	a.CLIStatus = map[agent.Provider]agent.CLIStatus{agent.ProviderZCode: {Installed: true, Path: "/mock/zcode"}}
	called := make(chan agent.Provider, 2)
	a.quota.read = func(ctx context.Context, status agent.CLIStatus) (agent.Quota, error) {
		called <- status.Provider
		return agent.Quota{}, agent.ErrQuotaUnavailable
	}
	a.quota.tracked = map[Provider]bool{}
	a.refreshZCodeQuotaAfterLogin()
	select {
	case <-called:
		t.Fatal("must not enable quota without consent")
	default:
	}
	a.quota.tracked[ProviderZCode] = true
	old := &quotaEntry{cliPath: "/mock/zcode", checkedAt: time.Now(), err: agent.ErrQuotaUnavailable}
	a.quota.entries = map[Provider]*quotaEntry{ProviderZCode: old}
	a.refreshZCodeQuotaAfterLogin()
	select {
	case p := <-called:
		if p != agent.ProviderZCode {
			t.Fatal(p)
		}
	case <-time.After(time.Second):
		t.Fatal("authorization must refresh tracked quota immediately")
	}
	if a.quota.entries[ProviderZCode] == old {
		t.Fatal("old quota result must be invalidated")
	}
}
