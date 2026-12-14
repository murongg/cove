package coveui

import (
	"strings"

	"cove/internal/components"
	"cove/internal/core"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Only the host knows how to interpret its worktree paths. Group by the
// opaque path, without resolving it relative to this computer's home.
func (r *remoteWorkspace) sidebarRows() []sidebarRow {
	// Message deltas update chat details, but only snapshots change the list.
	r.sidebarRev.Get()
	query := strings.ToLower(strings.TrimSpace(r.query.Get()))
	filter := r.filter.Get()
	byRepo := make(map[string][]core.Thread)
	known := make(map[string]bool)
	for _, repo := range r.snapshot.Repos {
		known[repo.ID] = true
	}
	var chats []core.Thread
	for _, th := range r.snapshot.Threads {
		if filter == 1 && th.Status != "waiting" || filter == 2 && th.Status != "running" {
			continue
		}
		if !strings.Contains(strings.ToLower(th.Title+" "+th.RepoName+" "+th.Branch), query) {
			continue
		}
		if !known[th.RepoID] || th.Workspace == "quick" {
			chats = append(chats, th)
		} else {
			byRepo[th.RepoID] = append(byRepo[th.RepoID], th)
		}
	}
	var rows []sidebarRow
	header := func(key, title string, kind sidebarRowKind, count int, repoID string) bool {
		folded := query == "" && r.folded[key]
		rows = append(rows, sidebarRow{key: key, title: title, kind: kind, count: count, collapsed: folded, repoID: repoID})
		return !folded
	}
	session := func(th core.Thread, kind sidebarRowKind) {
		status := StatusReady
		switch th.Status {
		case "running":
			status = StatusRunning
		case "waiting":
			status = StatusWaiting
		}
		rows = append(rows, sidebarRow{key: "thread-" + th.ID, kind: kind, id: th.ID, title: th.Title, provider: Provider(th.Provider), unread: th.Unread, status: status})
	}
	header("Pinned", "Pinned", sidebarRowSection, 0, "")
	if header("Projects", "Projects", sidebarRowSection, len(r.snapshot.Repos), "") {
		for _, repo := range r.snapshot.Repos {
			matches := byRepo[repo.ID]
			if len(matches) == 0 && (query != "" || filter != 0) {
				continue
			}
			if !header("repo-"+repo.ID, repo.Name, sidebarRowRepo, len(matches), repo.ID) {
				continue
			}
			groups := map[string][]core.Thread{}
			var order []string
			for _, th := range matches {
				key := th.WorktreePath
				if key == "" {
					key = th.Branch
				}
				if len(groups[key]) == 0 {
					order = append(order, key)
				}
				groups[key] = append(groups[key], th)
			}
			for _, key := range order {
				group := groups[key]
				title := group[0].Branch
				if title == "" {
					title = repo.Name
				}
				if header("worktree-"+repo.ID+"-"+key, title, sidebarRowWorktree, len(group), repo.ID) {
					for _, th := range group {
						session(th, sidebarRowNestedSession)
					}
				}
			}
		}
	}
	if header("Chats", "Chats", sidebarRowSection, len(chats), "") {
		for _, th := range chats {
			session(th, sidebarRowSession)
		}
	}
	return rows
}

func (r *remoteWorkspace) sidebar(p components.Palette) {
	a := r.app
	open := ui.NewSignal(false)
	r.repoDialog(p, open)
	add := func() {
		if r.writable() {
			open.Set(true)
		}
	}
	a.sidebarActions(p, r.query, r.filter, r.disabled, add)
	ui.List(r.sidebarRows, func(row sidebarRow) string { return row.key }, func(row sidebarRow, _ ui.ListRow) {
		toggle := func() { r.folded[row.key] = !r.folded[row.key]; bumpSig(r.sidebarRev) }
		switch row.kind {
		case sidebarRowSection:
			var label string
			var action func()
			switch row.title {
			case "Projects":
				label, action = a.t("sidebar.addRepoTitle"), add
			case "Chats":
				label, action = a.t("sidebar.newQuickChat"), func() { r.mode.Set(int(NewSessionQuick)); r.selectTab("") }
			}
			ui.Column().Key(row.key).Disabled(row.key == "Pinned").Style(s.Width(s.Fill), s.Padding(6, 0, 4, 0), s.Disabled(s.Opacity(0.48))).Children(func() {
				a.renderSidebarSectionHeader(p, row.key, a.t("sidebar.section"+row.title), a.t("sidebar.toggle"+row.title+"Section"), row.count, row.collapsed, nil, label, action, toggle, nil)
			})
		case sidebarRowRepo, sidebarRowWorktree:
			indent := float32(2)
			icon := icons.folder
			if row.kind == sidebarRowWorktree {
				indent = 14
				icon = icons.branch
			}
			ui.Row().Key(row.key).Style(s.Width(s.Fill), s.Padding(2, 0, 2, indent), s.Align(s.Center), s.Gap(2)).Children(func() {
				ui.ButtonBase().Label(row.title).OnClick(toggle).Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Padding(5, 4), s.Radius(7), s.Gap(6), s.Hover(s.Background(p.SurfaceHover))).Children(func() {
					components.AnimatedChevron(icons.chevronR, !row.collapsed, 9, p.TextMuted)
					ui.Icon(icon).Style(s.FontSize(12), s.TextColor(p.TextMuted))
					ui.Text(row.title).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.FontWeight(components.WeightMedium), s.SingleLine(true), s.TextColor(p.Text))
					ui.Textf("%d", row.count).Style(s.FontSize(10), s.TextColor(p.TextMuted))
				})
				if row.kind == sidebarRowRepo {
					components.IconButton(p, a.tf("sidebar.removeRepo", map[string]any{"name": row.title}), icons.closeX, false).Style(s.Width(18), s.Height(18)).Disabled(true).Tooltip(a.t("hosts.unsupported"))
					components.IconButton(p, a.tf("sidebar.newWorktreeInRepo", map[string]any{"name": row.title}), icons.plus, false).Style(s.Width(18), s.Height(18)).OnClick(func() {
						for _, repo := range r.snapshot.Repos {
							if repo.ID == row.repoID {
								r.startInRepo(repo)
								return
							}
						}
					})
				} else {
					components.IconButton(p, a.tf("sidebar.deleteWorktreeAction", map[string]any{"branch": row.title}), icons.trash, false).Style(s.Width(18), s.Height(18)).Disabled(true).Tooltip(a.t("hosts.unsupported"))
					components.IconButton(p, a.tf("sidebar.newSessionInWorktree", map[string]any{"branch": row.title}), icons.plus, false).Style(s.Width(18), s.Height(18)).Disabled(true).Tooltip(a.t("hosts.unsupported"))
				}
			})
		case sidebarRowSession, sidebarRowNestedSession:
			indent := float32(6)
			if row.kind == sidebarRowNestedSession {
				indent = 28
			}
			ui.Row().Key(row.key).Style(s.Width(s.Fill), s.Padding(1, 0, 1, indent)).Children(func() {
				ui.ButtonBase().Label(row.title).OnClick(func() { r.selectTab(row.id) }).Style(s.Width(s.Fill), s.Padding(6, 8), s.Radius(8), s.Align(s.Center), s.Gap(6), s.Hover(s.Background(p.SurfaceHover)), s.Dynamic(func() s.Attr {
					r.layout.Get()
					if r.active == row.id {
						return s.Background(p.SurfaceActive)
					}
					return s.Background(s.Transparent)
				})).Children(func() {
					renderProviderIcon(row.provider, 12, p)
					ui.Text(row.title).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.TextColor(p.Text), s.SingleLine(true))
					if row.status == StatusWaiting {
						components.Badge(p.WarningBg, p.Warning, a.t("sidebar.badgeWaiting"))
					} else if row.status == StatusRunning || row.unread {
						color := p.Success
						if row.unread && row.status != StatusRunning {
							color = p.Unread
						}
						ui.Box().Style(s.Width(6), s.Height(6), s.Radius(4), s.Background(color))
					}
				})
			})
		}
	}).EstimatedRowHeight(32).Style(s.Grow(1), s.Width(s.Fill), s.Padding(0, 8, 12, 8)).Key("sidebar-list")
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(7, 12), s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.BorderSubtle), s.Gap(6)).Children(func() {
		ui.Dynamic(func() {
			r.status.Get()
			color := p.Warning
			if r.online {
				color = p.Success
			}
			ui.Box().Style(s.Width(6), s.Height(6), s.Radius(4), s.Background(color))
		})
		ui.Icon(icons.globe).Style(s.FontSize(12), s.TextColor(p.TextMuted))
		ui.Text(r.host.Name).Tooltip(r.host.URL).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.FontSize(11), s.TextColor(p.TextSecondary))
	})
}
