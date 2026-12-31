package coveui

import (
	"cove/internal/agent"
	"cove/internal/components"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// quotaResumeAvailable reports whether Cove can watch the thread's agent for
// recovered usage. A demo thread has no account to read.
func quotaResumeAvailable(t *Thread) bool {
	return !t.IsDemo && agent.SupportsQuota(agent.Provider(t.Provider))
}

// renderQuotaWait explains why a thread without a saved goal stopped on a
// usage limit and offers one automatic resume once the agent's usage recovers.
func (a *App) renderQuotaWait(pal components.Palette, pane *ChatPane, tab *ChatTab, t *Thread) {
	trackRev(&t.turnRev)
	// Quota polling and tracking changes invalidate the reset time below.
	a.sig.settingsRev.Get()
	if t.goal != nil || !t.quotaLimited || !quotaResumeAvailable(t) || t.RunHandle != nil || t.SessionID == "" || tab.pendingSwitch != nil || tab.edit != nil {
		return
	}
	key := "quota-wait-" + pane.ID + "-" + tab.ID + "-"
	armed := t.resumeOnQuota
	icon, color, label := icons.alertCircle, pal.Warning, a.t("goal.usageLimited")
	if armed {
		icon, color, label = icons.refresh, pal.Link, a.t("quota.waiting")
	}
	name := "autoResume"
	if armed {
		name = "cancelAutoResume"
	}
	buttonLabel := a.t("goal." + name)
	reset := a.quotaResetLabel(t.Provider)
	ui.Column().Key(key+"banner").Style(
		style.Width(style.Fill), style.Gap(4), style.Padding(6, 10),
		style.Radius(components.RadiusControl), style.Background(pal.SurfaceMuted),
		style.BorderWidth(1), style.BorderColor(pal.BorderSubtle),
		components.StatusMorphTransition,
	).Children(func() {
		ui.Row().Key(key+"status").Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
			ui.Icon(icon).Style(style.FontSize(14), style.TextColor(color), style.NoShrink(true))
			ui.Text(label).Style(style.FontSize(12), style.FontWeight(components.WeightMedium), style.TextColor(pal.Text), style.SingleLine(true), style.NoShrink(true))
			ui.Text(reset).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.FontSize(12), style.TextColor(pal.TextSecondary))
			components.IconButton(pal, buttonLabel, icons.refresh, armed).Key(key+name).Tooltip(buttonLabel).Style(style.Width(24), style.Height(24)).OnClick(func() {
				if t.ID == tab.ThreadID && quotaResumeAvailable(t) {
					a.focusPane(pane)
					a.toggleQuotaResume(t)
				}
			})
		})
	})
}
