package coveui

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"cove/internal/components"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	usageProject = iota
	usageModel
	usageDate
)

func (a *App) usageGroups(by int) map[string]MessageUsage {
	groups := map[string]MessageUsage{}
	names := map[string]int{}
	for _, repo := range a.Repos {
		names[repo.Name]++
	}
	for _, th := range a.Threads {
		if th.IsDemo {
			continue
		}
		project := a.t("sidebar.quickChats")
		if repo := a.repoByID(th.RepoID); repo != nil {
			project = repo.Name
			if names[repo.Name] > 1 {
				project = firstNonEmpty(shortenHomeDisplay(repo.Path), repo.ID)
			}
		}
		previous := 0
		for _, m := range th.Messages {
			if m == nil || m.IsUser || m.Usage == nil {
				continue
			}
			u := m.Usage
			tokens := u.TotalTokens
			if tokens == 0 {
				tokens = u.InputTokens + u.OutputTokens
			}
			// Codex app-server reports thread totals; exec reports just the turn and no context usage.
			if m.usageCounter != "" || m.usageDay == "" && th.Provider == ProviderCodex && (u.ContextWindow > 0 || u.ContextUsed > 0) {
				total := tokens
				if m.usageDay != "" {
					previous = m.usageBase
				}
				if total >= previous {
					tokens -= previous
				}
				previous = total
			}
			if m.usageInherited || tokens <= 0 && u.CostUSD <= 0 {
				continue
			}
			key := project
			switch by {
			case usageModel:
				key = firstNonEmpty(m.usageModel, "—")
			case usageDate:
				key = firstNonEmpty(m.usageDay, "—")
			}
			row := groups[key]
			row.TotalTokens += tokens
			row.CostUSD += u.CostUSD
			groups[key] = row
		}
	}
	return groups
}

func (a *App) renderUsageHistory(p components.Palette) {
	by := ui.NewSignal(usageProject)
	components.CompactSegmented(p, by, a.t("usage.project"), a.t("usage.model"), a.t("usage.date"))
	ui.Dynamic(func() {
		a.sig.sidebarRev.Get()
		groups := a.usageGroups(by.Get())
		keys := slices.Sorted(maps.Keys(groups))
		if by.Get() == usageDate {
			slices.Reverse(keys)
		} else {
			slices.SortStableFunc(keys, func(x, y string) int { return cmp.Compare(groups[y].TotalTokens, groups[x].TotalTokens) })
		}
		if len(keys) == 0 {
			ui.Text(a.t("usage.empty")).Style(s.FontSize(12), s.TextColor(p.TextSecondary))
			return
		}
		ui.ScrollView().Key("usage-breakdown").Style(s.Width(s.Fill), s.MaxHeight(244), s.Gap(8)).Children(func() {
			for _, key := range keys {
				row := groups[key]
				ui.Row().Key("usage-"+key).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Text(key).Tooltip(tooltipText(key)).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.SingleLine(true), s.TextColor(p.Text))
					ui.Text(a.formatUsageSummary(&row)).Style(s.FontSize(12), s.TextColor(p.TextSecondary), s.FontFeatures(components.TabularNums), s.NoShrink(true))
				})
			}
		})
	})
	ui.Text(a.t("usage.note")).Style(s.Width(s.Fill), s.FontSize(11), s.TextColor(p.TextSecondary))
}

func (m *Message) recordUsageSource(th *Thread, hasContext bool) {
	if m.usageDay != "" {
		return
	}
	// Persist the baseline with each turn because older messages can be trimmed on restart.
	if th.Provider == ProviderCodex && hasContext {
		m.usageCounter = "codex/" + th.SessionID
		for _, prior := range slices.Backward(th.Messages) {
			if prior == nil || prior == m {
				continue
			}
			if prior.HandoffFrom != "" || prior.HandoffTo != "" {
				break
			}
			if prior.Usage != nil {
				// A resumed session may predate per-turn attribution.
				legacy := prior.usageDay == "" && (prior.Usage.ContextWindow > 0 || prior.Usage.ContextUsed > 0)
				if prior.usageCounter == m.usageCounter || legacy {
					m.usageBase = prior.Usage.TotalTokens
				}
				break
			}
		}
	}
	started := th.StartedAt
	if started.IsZero() {
		started = time.Now()
	}
	m.usageDay = started.Local().Format(time.DateOnly)
	m.usageModel = firstNonEmpty(th.ModelID, th.ModelLabel, providerDisplayName(th.Provider))
}
