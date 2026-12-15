package coveui

import (
	"cove/internal/agent"
	"cove/internal/components"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) renderHistoryImportAction(pal components.Palette, prov Provider) {
	p := agent.Provider(prov)
	if a.CLIStatus[p].InWSL() || !agent.SupportsLocalSessions(p) {
		ui.Text(a.t("history.unsupported")).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
		return
	}
	ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
		if a.history.busy && a.history.provider == prov {
			ui.Spinner().Style(s.FontSize(12), s.TextColor(pal.TextMuted))
		}
		components.SecondaryButton(pal, a.t("history.import"), nil).
			Key("history-" + string(prov)).Disabled(a.history.busy).
			OnClick(func() { a.startHistoryImport(prov, true) })
	})
}

func (a *App) renderHistoryImport(pal components.Palette) {
	components.Modal(pal, a.sig.historyOpen, 532, a.t("history.import"), func() {
		ui.Dynamic(func() {
			a.sig.overlayRev.Get()
			h := &a.history
			if len(h.sessions) == 0 {
				return
			}
			ui.Text(a.tf("history.offer", map[string]any{"agent": providerDisplayName(h.provider), "count": len(h.sessions)})).Style(s.FontSize(13), s.TextColor(pal.TextSecondary))
			selection := ui.NewSignal(len(h.selected))
			if h.choosing {
				a.renderHistoryList(pal, selection)
			}
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.End), s.Gap(8), s.Wrap(true)).Children(func() {
				if h.choosing {
					ui.Dynamic(func() {
						ui.Text(a.tf("onboarding.selectedCount", map[string]any{"count": selection.Get()})).Style(s.FontSize(12), s.TextColor(pal.TextSecondary), s.Grow(1))
					})
				}
				components.GhostButton(pal, a.t("history.later"), nil, pal.TextSecondary, false).Key("history-later").OnClick(func() { a.sig.historyOpen.Set(false) })
				if h.choosing {
					ui.Dynamic(func() {
						components.PrimaryButton(pal, a.t("history.selected"), nil).Key("history-selected").Disabled(selection.Get() == 0).OnClick(a.importSessions)
					})
				} else {
					components.SecondaryButton(pal, a.t("history.choose"), nil).Key("history-choose").OnClick(func() { h.choosing = true; a.markOverlays() })
					components.PrimaryButton(pal, a.t("history.all"), nil).Key("history-all").OnClick(a.importSessions)
				}
			})
		})
	})
}

// Update the checkbox and count without remounting the scrolled list.
func (a *App) renderHistoryList(pal components.Palette, selection *ui.Signal[int]) {
	h := &a.history
	ui.List(func() []agent.LocalSession { return h.sessions }, func(it agent.LocalSession) string { return it.ID }, func(it agent.LocalSession, _ ui.ListRow) {
		ui.ButtonBase().Key("history-item-"+it.ID).Label(it.Title).Style(
			s.Width(s.Fill), s.Height(48), s.Padding(6, 8), s.Gap(12),
			s.Align(s.Center), s.Radius(8), s.Cursor(s.CursorPointer), s.Hover(s.Background(pal.SurfaceHover)),
		).OnClick(func() {
			if h.selected[it.ID] {
				delete(h.selected, it.ID)
			} else {
				h.selected[it.ID] = true
			}
			selection.Set(len(h.selected))
		}).Children(func() {
			ui.Dynamic(func() { selection.Get(); components.SelectionIndicator(pal, h.selected[it.ID], true, icons.check) })
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
				ui.Text(it.Title).Style(s.FontSize(13), s.TextColor(pal.Text), s.MinWidth(0), s.SingleLine(true))
				detail := it.Updated.Format("2006-01-02")
				if it.Dir != "" {
					detail += "   " + shortenHomeDisplay(it.Dir)
				}
				ui.Text(detail).Style(s.FontSize(11), s.TextColor(pal.TextMuted), s.MinWidth(0), s.SingleLine(true))
			})
		})
	}).RowHeight(48).Key("history-list").Style(s.Height(min(240, float32(len(h.sessions))*48)), s.Width(s.Fill))
}
