package coveui

import (
	"context"
	"errors"
	"math"
	"strconv"
	"time"

	"cove/internal/agent"
	"cove/internal/components"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type quotaEntry struct {
	reading agent.Quota
	err     error
	loading bool
}

func (a *App) refreshAgentQuotas() {
	if a.agentQuotaPending > 0 {
		return
	}
	read := a.agentQuotaRead
	if read == nil {
		if a.Win == nil {
			return
		}
		read = agent.ReadQuota
	}

	now := time.Now()
	var targets []agent.CLIStatus
	for _, model := range availableModels {
		status := a.CLIStatus[agent.Provider(model.Provider)]
		if !status.Installed {
			continue
		}
		var limited *agent.QuotaRateLimit
		if errors.As(a.agentQuotas[model.Provider].err, &limited) && now.Before(limited.RetryAt) {
			continue
		}
		status.Provider = agent.Provider(model.Provider)
		targets = append(targets, status)
	}
	if len(targets) == 0 {
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	a.agentQuotaCancel = cancel
	a.agentQuotaPending = len(targets)
	if a.agentQuotas == nil {
		a.agentQuotas = make(map[Provider]quotaEntry, len(targets))
	}
	for _, status := range targets {
		provider := Provider(status.Provider)
		// Drop the old reading while refreshing so a different login never inherits it.
		a.agentQuotas[provider] = quotaEntry{loading: true}
		go func() {
			probeCtx, cancelProbe := context.WithTimeout(ctx, 32*time.Second)
			q, err := read(probeCtx, status)
			cancelProbe()
			if ctx.Err() != nil {
				return
			}
			a.runOnUI(func() {
				if ctx.Err() != nil {
					return
				}
				a.agentQuotas[provider] = quotaEntry{reading: q, err: err}
				a.agentQuotaPending--
				if a.agentQuotaPending == 0 {
					cancel()
					a.agentQuotaCancel = nil
				}
				a.markSettings()
			})
		}()
	}
	a.markSettings()
}

func (a *App) renderQuotaControls(pal components.Palette) {
	ui.Row().Key("quota-controls").Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
		ui.Text(a.t("quota.title")).Style(s.FontSize(13), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text))
		if a.agentQuotaPending > 0 {
			ui.Text(a.t("quota.loading")).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
			return
		}
		components.GhostButton(pal, a.t("quota.refresh"), icons.refresh, pal.TextSecondary, false).
			Key("quota-refresh").OnClick(a.refreshAgentQuotas)
	})
}

func (a *App) renderAgentQuota(pal components.Palette, provider Provider) {
	entry, ok := a.agentQuotas[provider]
	if !ok {
		return
	}
	ui.Column().Key("agent-quota").Style(s.Width(s.Fill), s.Padding(0, 0, 0, 44), s.Gap(5)).Children(func() {
		var limited *agent.QuotaRateLimit
		switch {
		case entry.loading:
			a.renderQuotaNote(pal, a.t("quota.loading"))
		case errors.Is(entry.err, agent.ErrQuotaUnavailable):
			a.renderQuotaNote(pal, a.t("quota.unavailable"))
		case errors.As(entry.err, &limited):
			a.renderQuotaNote(pal, a.tf("quota.retry", map[string]any{"time": quotaLocalTime(limited.RetryAt)}))
		case entry.err != nil:
			a.renderQuotaNote(pal, a.t("quota.failed"))
		default:
			if entry.reading.Plan != "" {
				a.renderQuotaNote(pal, a.tf("quota.plan", map[string]any{"plan": entry.reading.Plan}))
			}
			for i, w := range entry.reading.Windows {
				a.renderQuotaWindow(pal, strconv.Itoa(i), w)
			}
			for i, detail := range entry.reading.Details {
				ui.Text(detail).Key("quota-detail-"+strconv.Itoa(i)).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
			}
		}
	})
}

func (a *App) renderQuotaNote(pal components.Palette, note string) {
	ui.Text(note).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
}

func (a *App) renderQuotaWindow(pal components.Palette, key string, window agent.QuotaWindow) {
	label := a.quotaWindowLabel(window)
	used := window.UsedPercent
	fill := pal.TextSecondary
	if used >= 100 {
		fill = pal.Danger
	} else if used >= 80 {
		fill = pal.Warning
	}
	ui.Column().Key("quota-window-"+key).Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(label).Style(s.FontSize(11), s.TextColor(pal.TextSecondary), s.SingleLine(true), s.MinWidth(0), s.Grow(1))
			if !window.ResetsAt.IsZero() {
				ui.Text(a.tf("quota.reset", map[string]any{"time": quotaLocalTime(window.ResetsAt)})).
					Style(s.FontSize(11), s.TextColor(pal.TextMuted), s.SingleLine(true), s.MinWidth(0))
			}
			ui.Text(a.tf("quota.used", map[string]any{"percent": int(math.Round(used))})).
				Style(s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(fill), s.FontFeatures(components.TabularNums), s.NoShrink(true))
		})
		ui.Box().Style(s.Width(s.Fill), s.Height(3), s.Radius(components.RadiusPill), s.Background(pal.SurfaceMuted)).Children(func() {
			if used > 0 {
				ui.Box().Style(s.Height(3), s.Width(s.Percent(float32(used))), s.Radius(components.RadiusPill), s.Background(fill))
			}
		})
	})
}

func (a *App) quotaWindowLabel(window agent.QuotaWindow) string {
	var period string
	switch window.Minutes {
	case 0:
		return window.Name
	case 300:
		period = a.t("quota.fiveHours")
	case 1440:
		period = a.t("quota.daily")
	case 10080:
		period = a.t("quota.weekly")
	case 43200:
		period = a.t("quota.monthly")
	default:
		period = a.tf("quota.minutes", map[string]any{"minutes": window.Minutes})
	}
	if window.Name == "" {
		return period
	}
	return a.tf("quota.namedWindow", map[string]any{"name": window.Name, "window": period})
}

func quotaLocalTime(value time.Time) string {
	return value.Local().Format("2006-01-02 15:04")
}
