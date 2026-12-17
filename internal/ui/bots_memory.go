package coveui

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"cove/internal/bots"
	"cove/internal/components"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const memoryPreviewLimit = 3

type memoryChange struct {
	bots.MemoryEntry
	forget bool
}

type botMemoryState struct {
	botID                string
	draft, query, editor *ui.Signal[string]
	all, editing, busy   *ui.Signal[bool]
	selected             memoryChange
}

func (st *botMemoryState) selectMemory(m bots.MemoryEntry, forget bool) {
	if st.busy.Peek() {
		return
	}
	st.selected = memoryChange{m, forget}
	st.editor.Set(m.Fact)
	st.editing.Set(true)
}

func (a *App) renderBotMemories(p components.Palette, st *botMemoryState, botID string, entries []bots.MemoryEntry, save func(memoryChange, func(error))) {
	if st.botID != botID {
		*st = botMemoryState{
			botID: botID,
			draft: ui.NewSignal(""), query: ui.NewSignal(""), editor: ui.NewSignal(""),
			all: ui.NewSignal(false), editing: ui.NewSignal(false), busy: ui.NewSignal(false),
		}
	}
	// Same-day facts keep their file order, newest first. Never reorder the host snapshot.
	compare := func(l, r bots.MemoryEntry) int { return cmp.Compare(r.Date, l.Date) }
	if !slices.IsSortedFunc(entries, compare) {
		entries = slices.Clone(entries)
		slices.SortStableFunc(entries, compare)
	}
	submit := func(change memoryChange, input *ui.Signal[string]) {
		raw := input.Peek()
		change.Fact = strings.TrimSpace(raw)
		if st.busy.Peek() || (!change.forget && change.Fact == "") {
			return
		}
		busy := st.busy
		busy.Set(true)
		save(change, func(err error) {
			if st.busy != busy {
				return
			}
			busy.Set(false)
			if err != nil {
				a.showToast(err.Error())
				return
			}
			if input == st.editor {
				st.editing.Set(false)
			} else if input.Peek() == raw {
				input.Set("")
			}
			switch {
			case change.forget:
				a.showToast(a.t("bots.toastForgotten"))
			case change.ID == "":
				a.showToast(a.t("bots.toastMemoryAdded"))
			default:
				a.showToast(a.tf("bots.toastSavedFile", map[string]any{"file": "MEMORY.md"}))
			}
		})
	}
	header := func(matches *ui.Memo[[]bots.MemoryEntry]) {
		modal := matches != nil
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			size := 13
			if modal {
				size = 15
			}
			ui.Text(a.t("bots.memory.title")).Style(s.FontSize(size), s.FontWeight(components.WeightMedium), s.TextColor(p.Text), s.MinWidth(0), s.SingleLine(true))
			ui.Dynamic(func() {
				count := strconv.Itoa(len(entries))
				if modal && strings.TrimSpace(st.query.Get()) != "" {
					count = strconv.Itoa(len(matches.Get())) + " / " + count
				}
				components.Badge(p.SurfaceMuted, p.TextSecondary, count)
			})
			ui.Box().Style(s.Grow(1))
			if modal {
				components.IconButton(p, a.t("common.close"), icons.closeX, false).Key("memory-close").OnClick(func() { st.all.Set(false) })
			} else if len(entries) > memoryPreviewLimit {
				components.GhostButton(p, a.t("bots.memory.viewAll"), nil, p.TextSecondary, false).Key("memory-all").OnClick(func() {
					st.query.Set("")
					st.all.Set(true)
				})
			}
		})
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		header(nil)
		if len(entries) == 0 {
			ui.Text(a.t("bots.memory.empty")).Style(s.FontSize(12), s.TextColor(p.TextMuted))
		} else {
			components.Card(p).Style(s.Padding(2, 10)).Children(func() {
				for i, m := range entries[:min(len(entries), memoryPreviewLimit)] {
					if i > 0 {
						components.Divider(p)
					}
					a.renderMemoryRow(p, st, m, true)
				}
			})
		}
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			add := func() { submit(memoryChange{}, st.draft) }
			components.TextArea(p, "add-mem-input-"+botID, st.draft, a.t("bots.addMemoryPlaceholder")).Lines(2, 6).Style(s.Grow(1), s.MinWidth(0))
			components.SecondaryButton(p, a.t("bots.add"), nil).Key("add-mem-btn").Disabled(func() bool { return st.busy.Get() || strings.TrimSpace(st.draft.Get()) == "" }).OnClick(add)
		})
	})
	components.Modal(p, st.all, 620, "", func() {
		matches := ui.NewMemoFunc(func() []bots.MemoryEntry {
			q := strings.ToLower(strings.TrimSpace(st.query.Get()))
			if q == "" {
				return entries
			}
			var filtered []bots.MemoryEntry
			for _, m := range entries {
				if strings.Contains(strings.ToLower(m.Fact), q) {
					filtered = append(filtered, m)
				}
			}
			return filtered
		}, slices.Equal[[]bots.MemoryEntry])
		header(matches)
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				components.SearchInput(p, st.query, a.t("bots.memory.search"), icons.search).Key("memory-search-" + botID).Label(a.t("bots.memory.search")).AutoFocus()
			})
			components.SecondaryButton(p, a.t("bots.add"), icons.plus).Key("memory-new").OnClick(func() { st.selectMemory(bots.MemoryEntry{}, false) })
		})
		a.renderMemoryList(p, st, matches)
	})
	components.Modal(p, st.editing, 480, "", func() {
		change := st.selected
		title, action := a.t("bots.memory.edit"), a.t("common.save")
		if change.forget {
			title, action = a.t("bots.memory.confirm"), a.t("bots.forget")
		} else if change.ID == "" {
			title, action = a.t("bots.memory.title"), a.t("bots.add")
		}
		ui.Text(title).Style(s.FontSize(15), s.FontWeight(components.WeightMedium), s.TextColor(p.Text))
		if change.forget {
			ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(220)).Children(func() { ui.Text(change.Fact).Style(s.FontSize(13), s.TextColor(p.TextSecondary)) })
		} else {
			components.TextArea(p, "memory-editor-"+botID+"-"+change.ID, st.editor, a.t("bots.addMemoryPlaceholder")).ReadOnly(st.busy.Get).Label(title).AutoFocus()
		}
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Align(s.Center), s.Gap(8)).Children(func() {
			components.GhostButton(p, a.t("common.cancel"), nil, p.TextSecondary, false).Key("memory-cancel").OnClick(func() { st.editing.Set(false) })
			button := components.PrimaryButton(p, action, nil).Key("memory-confirm")
			if change.forget {
				button.Style(s.Background(p.Danger))
			}
			button.Disabled(func() bool { return st.busy.Get() || (!change.forget && strings.TrimSpace(st.editor.Get()) == "") }).OnClick(func() { submit(change, st.editor) })
		})
	})
}

func (a *App) renderMemoryList(p components.Palette, st *botMemoryState, matches *ui.Memo[[]bots.MemoryEntry]) {
	ui.Column().Style(s.Width(s.Fill), s.Height(390), s.MinHeight(0)).Children(func() {
		ui.Dynamic(func() {
			visible := matches.Get()
			if len(visible) == 0 {
				key := "bots.memory.empty"
				if strings.TrimSpace(st.query.Get()) != "" {
					key = "bots.memory.noResults"
				}
				ui.Text(a.t(key)).Style(s.Padding(16, 4), s.FontSize(13), s.TextColor(p.TextMuted))
				return
			}
			now := time.Now()
			ui.List(func() []bots.MemoryEntry { return visible }, func(m bots.MemoryEntry) string { return m.ID }, func(m bots.MemoryEntry, row ui.ListRow) {
				ui.Column().Style(s.Width(s.Fill)).Children(func() {
					if i := row.Index(); i == 0 || visible[i-1].Date != m.Date {
						date := m.Date
						switch date {
						case now.Format(time.DateOnly):
							date = a.t("bots.memory.today")
						case now.AddDate(0, 0, -1).Format(time.DateOnly):
							date = a.t("bots.memory.yesterday")
						}
						if date != "" {
							ui.Text(date).Style(s.Padding(12, 4, 4, 4), s.FontSize(12), s.FontWeight(components.WeightMedium), s.TextColor(p.TextSecondary))
						}
					} else {
						components.Divider(p)
					}
					a.renderMemoryRow(p, st, m, false)
				})
			}).RowStyle(s.Width(s.Fill)).EstimatedRowHeight(48).Key("memory-list-"+st.botID).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
		})
	})
}

func (a *App) renderMemoryRow(p components.Palette, st *botMemoryState, m bots.MemoryEntry, preview bool) {
	ui.Row().Key("memory-"+m.ID).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Padding(6, 0)).Children(func() {
		edit := func() { st.selectMemory(m, false) }
		row := ui.ButtonBase().Key("fact").Label(m.Fact).Style(s.Grow(1), s.MinWidth(0), s.Radius(6), s.Padding(4), s.Cursor(s.CursorPointer), s.Hover(s.Background(p.SurfaceHover))).OnClick(edit)
		if m.Date != "" {
			row.Tooltip(m.Date)
		}
		row.Children(func() {
			text := ui.Text(m.Fact).Style(s.Width(s.Fill), s.MinWidth(0), s.FontSize(13), s.TextColor(p.Text))
			if preview {
				text.Style(s.MaxLines(2), s.FontSize(12))
			}
		})
		open := ui.NewSignal(false)
		trigger := components.IconButton(p, a.t("bots.memory.actions"), icons.ellipsis, false).Key("more").OnClick(func() { open.Set(!open.Peek()) })
		ui.PopoverBase(trigger, open, func(panel ui.Element) {
			panel.Style(components.MenuSurface(p), s.Width(168), s.Padding(6)).Children(func() {
				components.MenuItem(p, "edit", icons.edit, a.t("tool.edit"), "", nil).OnClick(func() {
					open.Set(false)
					edit()
				})
				components.MenuItem(p, "forget", icons.trash, a.t("bots.forget"), "", nil).OnClick(func() {
					open.Set(false)
					st.selectMemory(m, true)
				})
			})
		}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 4})
	})
}
