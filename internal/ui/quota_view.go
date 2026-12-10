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

func (a *App) renderQuotaSettings(pal components.Palette, query string) bool {
	title := a.t("quota.title")
	subtitle := a.tf("quota.subtitle", map[string]any{"minutes": int(quotaPollInterval / time.Minute)})
	var tracking, available []modelOption
	for _, model := range availableModels {
		if !matchesQuery(query, title, subtitle, model.Name, model.CLI, "quota", "usage") {
			continue
		}
		if a.quota.tracked[model.Provider] {
			tracking = append(tracking, model)
		} else {
			available = append(available, model)
		}
	}
	if len(tracking)+len(available) == 0 {
		return false
	}

	ui.Column().Key("sec-quota").Style(s.Width(s.Fill), s.Gap(22)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(16), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
				ui.Text(title).Style(s.FontSize(18), s.FontWeight(components.WeightMedium), s.LetterSpacing(components.TrackingHeading), s.TextColor(pal.Text))
				ui.Text(subtitle).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
			})
			components.SecondaryButton(pal, a.t("quota.refresh"), icons.refresh).Key("quota-refresh").
				Disabled(!a.canRefreshQuota()).
				Style(s.NoShrink(true), s.Disabled(s.Opacity(0.55), s.Cursor(s.CursorDefault))).
				OnClick(func() { a.refreshAgentQuotas(true) })
		})
		if len(tracking) > 0 {
			ui.Column().Key("quota-tracking").Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				renderQuotaGroupTitle(pal, a.t("quota.tracking"))
				for _, model := range tracking {
					a.renderTrackedQuota(pal, model)
				}
			})
		}
		if len(available) > 0 {
			ui.Column().Key("quota-available").Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				renderQuotaGroupTitle(pal, a.t("quota.available"))
				components.Card(pal).Children(func() {
					for i, model := range available {
						if i > 0 {
							components.Divider(pal).Key("quota-divider-" + string(model.Provider))
						}
						ui.Box().Key("quota-off-"+string(model.Provider)).Style(s.Width(s.Fill), s.Padding(8, 16)).Children(func() {
							a.renderQuotaAgentHeader(pal, model, false, "")
						})
					}
				})
			})
		}
	})
	return true
}

func renderQuotaGroupTitle(pal components.Palette, title string) {
	ui.Text(title).Style(s.FontSize(12), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextSecondary))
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

func (a *App) renderQuotaAgentHeader(pal components.Palette, model modelOption, tracked bool, status string) {
	p := model.Provider
	if !a.CLIStatus[agent.Provider(p)].Installed {
		status = a.t("cli.missing")
	}
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(10), s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Box().Style(s.Width(28), s.Height(28), s.Radius(components.RadiusControl), s.Background(pal.SurfaceMuted),
				s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
				renderProviderIcon(p, 16, pal)
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(model.Name).Style(s.FontSize(13), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text), s.SingleLine(true), s.MinWidth(0))
				if status != "" {
					ui.Text(status).Style(s.FontSize(11), s.TextColor(pal.TextMuted), s.SingleLine(true), s.MinWidth(0))
				}
			})
		})
		label := a.tf("quota.toggle", map[string]any{"agent": model.Name})
		components.Switch(pal, "quota-switch-"+string(p), ui.NewSignal(tracked), label, func(enabled bool) {
			a.setAgentQuotaTracking(p, enabled)
		}).Disabled(!tracked && !a.CLIStatus[agent.Provider(p)].Installed).
			Style(s.Disabled(s.Opacity(0.5)))
	})
}

func (a *App) renderTrackedQuota(pal components.Palette, model modelOption) {
	p := model.Provider
	entry := a.quota.entries[p]
	status := a.quotaStatus(p, entry)
	components.Card(pal).Key("quota-on-"+string(p)).Style(s.Padding(12, 16), s.Gap(10)).Children(func() {
		a.renderQuotaAgentHeader(pal, model, true, status)
		if entry == nil {
			return
		}
		if len(entry.reading.Windows) > 0 {
			ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Wrap(true)).Children(func() {
				for i, w := range entry.reading.Windows {
					a.renderQuotaWindow(pal, strconv.Itoa(i), w)
				}
			})
		}
		for i, detail := range entry.reading.Details {
			ui.Text(detail).Key("quota-detail-"+strconv.Itoa(i)).Style(s.FontSize(12), s.TextColor(pal.TextSecondary))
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
	used := window.UsedPercent
	fill := pal.TextSecondary
	if used >= 100 {
		fill = pal.Danger
	} else if used >= 80 {
		fill = pal.Warning
	}
	ui.Column().Key("quota-window-"+key).
		Style(s.Basis(196), s.Grow(1), s.MinWidth(0), s.Gap(5), s.Padding(9, 0, 0, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.BorderSubtle)).
		Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(a.quotaWindowLabel(window)).
					Style(s.FontSize(12), s.TextColor(pal.TextSecondary), s.SingleLine(true), s.MinWidth(0), s.Grow(1))
				ui.Text(a.tf("quota.used", map[string]any{"percent": int(math.Round(used))})).
					Style(s.FontSize(13), s.FontWeight(components.WeightMedium), s.TextColor(fill), s.FontFeatures(components.TabularNums), s.NoShrink(true))
			})
			ui.Box().Style(s.Width(s.Fill), s.Height(5), s.Radius(components.RadiusPill), s.Background(pal.SurfaceMuted)).Children(func() {
				if used > 0 {
					ui.Box().Style(s.Height(5), s.Width(s.Percent(float32(used))), s.Radius(components.RadiusPill), s.Background(fill))
				}
			})
			if !window.ResetsAt.IsZero() {
				ui.Text(a.tf("quota.reset", map[string]any{"time": quotaLocalTime(window.ResetsAt)})).
					Style(s.FontSize(11), s.TextColor(pal.TextMuted), s.SingleLine(true), s.MinWidth(0))
			}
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
