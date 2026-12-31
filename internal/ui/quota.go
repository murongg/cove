package coveui

import (
	"context"
	"errors"
	"slices"
	"time"

	"cove/internal/agent"
)

const (
	quotaPollInterval = 15 * time.Minute
	// A thread waiting on an agent's usage is probed again shortly after the
	// earliest exhausted window resets, but never more often than the floor.
	quotaResetGrace       = 30 * time.Second
	quotaResumeProbeFloor = time.Minute
)

type quotaEntry struct {
	cliPath   string
	reading   agent.Quota
	checkedAt time.Time
	err       error
	cancel    context.CancelFunc
}

type quotaState struct {
	tracked       map[Provider]bool
	entries       map[Provider]*quotaEntry
	retryAt       map[Provider]time.Time
	read          func(context.Context, agent.CLIStatus) (agent.Quota, error)
	timer         *time.Timer
	timerRevision uint64
	closed        bool
}

// StartQuotaPolling loads readings for opted-in agents after the main window is able to receive updates.
func (a *App) StartQuotaPolling() {
	a.refreshAgentQuotas(false)
}

// quotaListable reports whether the account-usage popover should list the
// provider: the agent must be enabled in the workspace and opted in to quota
// tracking. Disabled agents keep their tracking preference but are neither
// listed nor polled in the background.
func (a *App) quotaListable(p Provider) bool {
	return a.EnabledAgents[p] && a.quota.tracked[p]
}

func (a *App) setAgentQuotaTracking(provider Provider, enabled bool) {
	if enabled == a.quota.tracked[provider] || a.quota.closed || (enabled && !agent.SupportsQuota(agent.Provider(provider))) {
		return
	}
	if enabled {
		if a.quota.tracked == nil {
			a.quota.tracked = make(map[Provider]bool)
		}
		a.quota.tracked[provider] = true
	} else {
		delete(a.quota.tracked, provider)
		a.clearAgentQuota(provider)
	}
	a.savePreferences()
	a.refreshAgentQuotas(false)
	a.markSettings()
	a.markChat()
}

func (a *App) clearAgentQuota(provider Provider) {
	entry := a.quota.entries[provider]
	if entry != nil && entry.cancel != nil {
		entry.cancel()
	}
	delete(a.quota.entries, provider)
	for _, th := range a.Threads {
		if th.Provider == provider {
			th.resumeOnQuota = false
		}
	}
}

func (a *App) refreshAgentQuotas(force bool) {
	read := a.quota.read
	if a.quota.closed {
		return
	}
	if read == nil {
		if a.Win == nil {
			return
		}
		read = func(ctx context.Context, cli agent.CLIStatus) (agent.Quota, error) {
			if cli.Provider == agent.ProviderCodex {
				if dir := a.effectiveCodexHome(a.DefaultCodexAccount); dir != "" {
					return agent.ReadQuotaWithEnv(ctx, cli, []string{"CODEX_HOME=" + dir})
				}
			}
			return agent.ReadQuota(ctx, cli)
		}
	}
	now := time.Now()
	var soonest time.Time
	started := false
	for _, model := range availableModels {
		p := model.Provider
		status := a.CLIStatus[agent.Provider(p)]
		entry := a.quota.entries[p]
		eligible := a.quotaListable(p) && status.Installed
		if entry != nil && (!eligible || entry.cliPath != status.Path) {
			a.clearAgentQuota(p)
			entry = nil
		}
		if !eligible || (entry != nil && entry.cancel != nil) {
			continue
		}

		due := a.quota.retryAt[p]
		if !force && entry != nil {
			regular := entry.checkedAt.Add(quotaPollInterval)
			if next := a.quotaResumeProbeAt(p, entry); !next.IsZero() && next.Before(regular) {
				regular = next
			}
			if regular.After(due) {
				due = regular
			}
		}
		if due.After(now) {
			if soonest.IsZero() || due.Before(soonest) {
				soonest = due
			}
			continue
		}

		delete(a.quota.retryAt, p)
		status.Provider = agent.Provider(p)
		a.probeAgentQuota(status, entry, read)
		started = true
	}
	a.scheduleQuotaPoll(soonest)
	if started {
		a.markSettings()
	}
}

func (a *App) probeAgentQuota(status agent.CLIStatus, previous *quotaEntry, read func(context.Context, agent.CLIStatus) (agent.Quota, error)) {
	p := Provider(status.Provider)
	ctx, cancel := context.WithTimeout(context.Background(), 32*time.Second)
	entry := &quotaEntry{cliPath: status.Path, cancel: cancel}
	if previous != nil {
		entry.reading = previous.reading
		entry.checkedAt = previous.checkedAt
	}
	if a.quota.entries == nil {
		a.quota.entries = make(map[Provider]*quotaEntry)
	}
	a.quota.entries[p] = entry
	go func() {
		reading, err := read(ctx, status)
		cancel()
		a.postOnUI(func() {
			// A disabled agent may be re-enabled before its canceled request returns.
			if a.quota.entries[p] != entry {
				return
			}
			entry.cancel = nil
			entry.reading = reading
			entry.err = err
			entry.checkedAt = time.Now()
			if err == nil {
				a.resumeQuotaLimited(p, reading)
			}
			var limited *agent.QuotaRateLimit
			if errors.As(err, &limited) {
				if a.quota.retryAt == nil {
					a.quota.retryAt = make(map[Provider]time.Time)
				}
				// Keep cooldowns even while tracking is disabled.
				a.quota.retryAt[p] = limited.RetryAt
			}
			a.refreshAgentQuotas(false)
			a.markSettings()
		})
	}()
}

func (a *App) scheduleQuotaPoll(next time.Time) {
	a.quota.timerRevision++
	if a.quota.timer != nil {
		a.quota.timer.Stop()
		a.quota.timer = nil
	}
	if next.IsZero() {
		return
	}
	// A timer that already posted to the UI can outlive Stop.
	revision := a.quota.timerRevision
	a.quota.timer = time.AfterFunc(time.Until(next), func() {
		a.postOnUI(func() {
			if a.quota.timerRevision == revision {
				a.refreshAgentQuotas(false)
			}
		})
	})
}

// quotaWaiting reports whether a thread asked to resume once the agent's usage recovers.
func (a *App) quotaWaiting(p Provider) bool {
	return slices.ContainsFunc(a.Threads, func(t *Thread) bool { return t.resumeOnQuota && t.Provider == p })
}

// quotaResumeProbeAt reports when to probe an agent again so a waiting thread
// resumes shortly after its earliest exhausted window resets. Reading that
// still reports an exhausted window past its reset time is rechecked at the
// floor, since providers publish refreshed usage with a delay.
func (a *App) quotaResumeProbeAt(p Provider, entry *quotaEntry) time.Time {
	if !a.quotaWaiting(p) {
		return time.Time{}
	}
	reset := exhaustedReset(entry.reading)
	if reset.IsZero() {
		return time.Time{}
	}
	next := reset.Add(quotaResetGrace)
	if floor := entry.checkedAt.Add(quotaResumeProbeFloor); next.Before(floor) {
		next = floor
	}
	return next
}

// exhaustedReset returns when the earliest exhausted usage window resets.
func exhaustedReset(reading agent.Quota) time.Time {
	var reset time.Time
	for _, window := range reading.Windows {
		if window.UsedPercent < 100 || window.ResetsAt.IsZero() {
			continue
		}
		if reset.IsZero() || window.ResetsAt.Before(reset) {
			reset = window.ResetsAt
		}
	}
	return reset
}

// quotaResetLabel names when the agent's earliest exhausted usage window resets.
func (a *App) quotaResetLabel(p Provider) string {
	entry := a.quota.entries[p]
	if entry == nil {
		return ""
	}
	at := exhaustedReset(entry.reading)
	if at.IsZero() {
		return ""
	}
	return a.tf("quota.reset", map[string]any{"time": quotaLocalTime(at)})
}

// refreshQuotaReading probes an agent again right away while keeping the last
// reading on screen, so a waiting thread can show when its usage resets.
func (a *App) refreshQuotaReading(p Provider) {
	if a.quota.closed {
		return
	}
	if entry := a.quota.entries[p]; entry != nil {
		entry.checkedAt = time.Time{}
	}
	a.refreshAgentQuotas(false)
}

func (a *App) closeQuotaPolling() {
	a.quota.closed = true
	a.scheduleQuotaPoll(time.Time{})
	for p := range a.quota.entries {
		a.clearAgentQuota(p)
	}
}

// Successful BigModel OAuth may replace a previously failed cached reading.
// Only invalidate ZCode's opt-in entry; the normal quota reader and rate-limit
// cooldown remain authoritative. A quota error never gates model access.
func (a *App) refreshZCodeQuotaAfterLogin() {
	if !a.quota.tracked[ProviderZCode] || a.quota.closed {
		return
	}
	a.clearAgentQuota(ProviderZCode)
	a.refreshAgentQuotas(false)
}
