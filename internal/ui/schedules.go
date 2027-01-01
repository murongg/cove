package coveui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"cove/internal/agent"
	"cove/internal/components"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func scheduleTool(provider Provider, label, detail string) bool {
	label = strings.ToLower(label)
	switch provider {
	case ProviderHermes:
		return strings.Contains(label, "cronjob") || strings.Contains(detail, "job_id")
	case ProviderDSH, ProviderCopilot:
		return strings.Contains(label, "schedule")
	case ProviderZCode:
		return strings.Contains(label, "cron") || strings.Contains(detail, "automationId")
	default:
		return strings.Contains(label, "automation") || strings.Contains(detail, "nextDueAt")
	}
}

func (a *App) renderSessionTimers(p components.Palette, pane *ChatPane, tab *ChatTab, t *Thread) {
	type scope struct {
		provider Provider
		session  string
		timers   agent.TimerSource
		isolated bool
	}
	current := ui.NewMemo(func() scope {
		a.trackChat(&t.sessionRev)
		if t.IsDemo || t.ForkPending || t.SessionID == "" {
			return scope{}
		}
		return scope{t.Provider, t.SessionID, t.sessionTimers, t.CodexPrivate}
	})
	key := "timer-" + pane.ID + "-" + tab.ID
	ui.DynamicOn(current.Get, func(src scope) {
		var jobs []agent.Schedule
		updated := ui.NewSignal(0)
		switch src.provider {
		case ProviderCodex, ProviderOpenCode, ProviderDSH, ProviderHermes, ProviderCopilot, ProviderZCode:
			reload := ui.NewSignal(0)
			ui.Dynamic(func() {
				reload.Get()
				trackRev(&t.scheduleRev)
				running := t.watchStatus() == StatusRunning
				var stop func()
				ui.OnCleanup(func() {
					if stop != nil {
						stop()
					}
				})
				req := agent.SessionHistoryRequest{
					Provider: agent.Provider(src.provider), SessionID: src.session,
					CodexPrivate: src.isolated, CLI: a.CLIStatus[agent.Provider(src.provider)],
				}
				a.loadSessionTimers(req, func(rows []agent.Schedule) {
					jobs = rows
					bumpSig(updated)
					if !running && len(rows) == 0 {
						return
					}
					delay := 30 * time.Second
					if len(rows) > 0 && rows[0].Next.After(time.Now()) {
						delay = min(delay, time.Until(rows[0].Next)+time.Second)
					}
					stop = a.uiCtx.After(delay, func() { bumpSig(reload) })
				})
			})
		case ProviderQwen, ProviderAntigravity:
			if src.timers == nil {
				return
			}
			ctx, cancel := context.WithCancel(a.lifecycleContext())
			ui.OnCleanup(cancel)
			apply := func(rows []agent.Schedule) bool {
				a.postOnUI(func() {
					if ctx.Err() == nil {
						jobs = rows
						bumpSig(updated)
					}
				})
				return ctx.Err() == nil
			}
			go func() {
				src.timers.Watch(ctx, apply)
				if ctx.Err() == nil {
					apply(nil)
				}
			}()
		case ProviderClaude, ProviderGrok:
		default:
			return
		}
		wall, anchor := time.Now(), a.uiCtx.Now()
		var action func(string)
		if src.provider == ProviderOpenCode && a.deleteOpenCodeSchedule != nil {
			busy := ui.NewSignal(false)
			action = func(id string) {
				a.renderTimerDelete(p, key, t, src.session, id, busy)
			}
		}
		ui.Dynamic(func() {
			updated.Get()
			if src.provider == ProviderClaude || src.provider == ProviderGrok {
				a.trackChat(&t.turnRev)
				jobs = t.liveTimers
			}
			now := wall.Add(a.uiCtx.Now().Sub(anchor))
			if next := a.renderTimers(p, key, jobs, now, action); !next.IsZero() {
				ui.OnCleanup(a.uiCtx.After(next.Sub(now), func() { bumpSig(updated) }))
			}
		})
	})
}

func (a *App) loadSessionTimers(req agent.SessionHistoryRequest, apply func([]agent.Schedule)) {
	list := a.listSchedules
	if list == nil {
		return
	}
	ctx, cancel := context.WithCancel(a.lifecycleContext())
	ui.OnCleanup(cancel)
	go func() {
		rows, err := list(ctx, req)
		if ctx.Err() != nil {
			return
		}
		a.postOnUI(func() {
			// A delayed reply must not cross a tab switch or fork.
			if ctx.Err() == nil {
				if err != nil {
					rows = nil
				}
				apply(rows)
			}
		})
	}()
}

func (a *App) renderTimerDelete(p components.Palette, key string, t *Thread, session, id string, busy *ui.Signal[bool]) {
	a.sig.chatRev.Get()
	key += "-delete-" + session + "-" + id
	label := a.t("chat.deleteTimer")
	armed := a.isConfirmArmed(key)
	var button ui.Element
	if armed {
		button = components.GhostButton(p, a.t("chat.confirmDeleteTimer"), nil, p.Danger, false)
	} else {
		button = components.IconButton(p, label, icons.trash, false).Tooltip(label)
	}
	button.Key(key).Disabled(busy.Get()).OnClick(func() {
		if busy.Peek() || t.SessionID != session || t.Provider != ProviderOpenCode || t.ForkPending {
			return
		}
		if !armed || !a.isConfirmArmed(key) {
			a.armConfirm(key)
			return
		}
		a.clearConfirm(key)
		busy.Set(true)
		remove, ctx := a.deleteOpenCodeSchedule, a.lifecycleContext()
		go func() {
			err := remove(ctx, session, id)
			a.postOnUI(func() {
				if ctx.Err() != nil || t.SessionID != session || t.Provider != ProviderOpenCode {
					return
				}
				busy.Set(false)
				if err != nil {
					a.toast(a.t("chat.deleteTimerFailed"))
					return
				}
				bumpSig(t.scheduleRev)
			})
		}()
	})
}

func (a *App) renderTimers(p components.Palette, key string, jobs []agent.Schedule, now time.Time, action func(string)) time.Time {
	_ = a.sig.locale.Get()
	type row struct{ id, label string }
	var lines []row
	var next time.Time
	for _, job := range jobs {
		if job.Once && !job.Next.IsZero() && !job.Next.After(now) {
			continue
		}
		rule := job.Rule
		if interval := job.Interval; interval != "" {
			value, unit, _ := strings.Cut(interval, " ")
			if n, err := strconv.Atoi(value); err == nil && (unit == "min" || unit == "minutes" || unit == "minute") {
				interval = a.tf("quota.minutes", map[string]any{"minutes": n})
			}
			rule = a.tf("chat.timerEvery", map[string]any{"interval": interval})
		}
		parts := []string{}
		if rule != "" {
			parts = append(parts, rule)
		}
		if job.Next.After(now) {
			remaining := job.Next.Sub(now)
			refresh := job.Next.Add(-time.Hour)
			if remaining <= time.Hour {
				// Round up so 00:00 never appears before the timer is due.
				seconds := (remaining + time.Second - 1) / time.Second
				clock := fmt.Sprintf("%02d:%02d", seconds/60, seconds%60)
				parts = append(parts, a.tf("chat.timerIn", map[string]any{"time": clock}))
				refresh = job.Next.Add(-(seconds - 1) * time.Second)
			}
			if next.IsZero() || refresh.Before(next) {
				next = refresh
			}
			parts = append(parts, a.tf("chat.timerNext", map[string]any{"time": quotaLocalTime(job.Next)}))
		}
		if job.Name != "" {
			parts = append(parts, strings.Join(strings.Fields(job.Name), " "))
		}
		if len(parts) > 0 {
			lines = append(lines, row{job.ID, strings.Join(parts, " · ")})
		}
	}
	if len(lines) == 0 {
		return next
	}
	ui.ScrollView().Key(key).Style(s.Width(s.Fill), s.MaxHeight(76), s.Gap(4)).Children(func() {
		for _, line := range lines {
			ui.Row().Key(key+"-"+line.id).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Padding(2, 6)).Children(func() {
				ui.Icon(icons.schedule).Style(s.FontSize(14), s.TextColor(p.TextSecondary), s.NoShrink(true))
				ui.Text(line.label).Tooltip(line.label).Style(s.FontSize(12), s.FontFeatures(components.TabularNums), s.TextColor(p.TextSecondary), s.MinWidth(0), s.Grow(1), s.SingleLine(true))
				if action != nil {
					action(line.id)
				}
			})
		}
	})
	return next
}
