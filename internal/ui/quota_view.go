package coveui

import (
	"errors"
	"math"
	"strconv"
	"time"

	"cove/internal/agent"
	"cove/internal/components"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) renderQuotaControls(pal components.Palette) {
	ui.Row().Key("quota-controls").Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(a.t("quota.title")).Style(s.FontSize(13), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text))
			ui.Text(a.tf("quota.subtitle", map[string]any{"minutes": int(quotaPollInterval / time.Minute)})).
				Style(s.FontSize(11), s.TextColor(pal.TextMuted))
		})
		components.GhostButton(pal, a.t("quota.refresh"), icons.refresh, pal.TextSecondary, false).
			Key("quota-refresh").Disabled(!a.canRefreshQuota()).
			Style(s.NoShrink(true), s.Disabled(s.Opacity(0.55), s.Cursor(s.CursorDefault))).
			OnClick(func() { a.refreshAgentQuotas(true) })
	})
}

func (a *App) canRefreshQuota() bool {
	now := time.Now()
	for p := range a.quota.tracked {
		if !a.CLIStatus[agent.Provider(p)].Installed || a.quota.retryAt[p].After(now) {
			continue
		}
		if entry := a.quota.entries[p]; entry == nil || entry.cancel == nil {
			return true
		}
	}
	return false
}

func (a *App) renderAgentQuota(pal components.Palette, model modelOption, installed bool) {
	provider := model.Provider
	tracked := a.quota.tracked[provider]
	if !agent.SupportsQuota(agent.Provider(provider)) || (!installed && !tracked) {
		return
	}
	entry := a.quota.entries[provider]
	ui.Column().Key("agent-quota").Style(s.Width(s.Fill), s.Padding(0, 0, 0, 44), s.Gap(5)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(a.t("quota.tracking")).Style(s.FontSize(12), s.TextColor(pal.TextSecondary), s.NoShrink(true))
			label := a.tf("quota.toggle", map[string]any{"agent": model.Name})
			components.Switch(pal, "quota-switch-"+string(provider), ui.NewSignal(tracked), label, func(enabled bool) {
				a.setAgentQuotaTracking(provider, enabled)
			})
			if tracked && installed {
				ui.Text(a.quotaStatus(provider, entry)).
					Style(s.FontSize(11), s.TextColor(pal.TextMuted), s.SingleLine(true), s.MinWidth(0), s.Grow(1))
			}
		})
		if !tracked || !installed || entry == nil {
			return
		}
		for i, window := range entry.reading.Windows {
			a.renderQuotaWindow(pal, strconv.Itoa(i), window)
		}
		for i, detail := range entry.reading.Details {
			ui.Text(detail).Key("quota-detail-"+strconv.Itoa(i)).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
		}
	})
}

func (a *App) quotaStatus(p Provider, entry *quotaEntry) string {
	switch {
	case a.quota.retryAt[p].After(time.Now()):
		return a.tf("quota.retry", map[string]any{"time": quotaLocalTime(a.quota.retryAt[p])})
	case entry == nil || entry.cancel != nil:
		return a.t("quota.loading")
	case errors.Is(entry.err, agent.ErrQuotaUnavailable):
		return a.t("quota.unavailable")
	case entry.err != nil:
		return a.t("quota.failed")
	default:
		checked := a.tf("quota.checked", map[string]any{"time": quotaLocalTime(entry.checkedAt)})
		if entry.reading.Plan == "" {
			return checked
		}
		return a.tf("quota.plan", map[string]any{"plan": entry.reading.Plan}) + " · " + checked
	}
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
	local := value.Local()
	y, m, d := time.Now().Date()
	yy, mm, dd := local.Date()
	if y == yy && m == mm && d == dd {
		return local.Format("15:04")
	}
	return local.Format("01-02 15:04")
}
