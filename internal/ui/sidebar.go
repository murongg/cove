package coveui

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"cove/internal/components"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type worktreeGroup struct {
	key            string
	repo           Repo
	branch         string
	shortBranch    string
	baseBranch     string
	worktreePath   string
	isMainRepo     bool
	isDemo         bool
	threads        []*Thread
	containsActive bool
}

func normalizeWorktreeKey(repoID, wtPath, branch string) string {
	p := strings.TrimSpace(wtPath)
	if p != "" {
		return repoID + "::" + filepath.Clean(expandHome(p))
	}
	return repoID + "::" + branch
}

func worktreeGroupKey(th *Thread) string {
	if th.isMainRepo() {
		return th.RepoID + "::main::" + filepath.Clean(expandHome(th.WorktreePath))
	}
	return threadWorktreeKey(th)
}

func (a *App) groupThreadsByWorktree(repo Repo, threads []*Thread, activeThreadID string) []*worktreeGroup {
	return a.groupSidebarWorktrees(repo, threads, activeThreadID, 0, "")
}

func (a *App) groupSidebarWorktrees(repo Repo, threads []*Thread, activeThreadID string, statusFilter int, query string) []*worktreeGroup {
	byKey := map[string]*worktreeGroup{}
	var mainOrder []*worktreeGroup
	var wtOrder []*worktreeGroup

	// Seed linked worktrees from repo.Worktrees first under the default All
	// filter so 0-session worktrees stay visible and preserve stable ordering
	// when their last session is deleted or a new session is added.
	if statusFilter == 0 {
		for _, wt := range repo.Worktrees {
			if strings.TrimSpace(wt.Path) == "" {
				continue
			}
			key := normalizeWorktreeKey(repo.ID, wt.Path, wt.Branch)
			if _, ok := byKey[key]; ok {
				continue
			}
			shortBr := a.worktreeDisplayNameFor(repo, key, wt.Path, wt.Branch, false)
			g := &worktreeGroup{
				key:          key,
				repo:         repo,
				branch:       wt.Branch,
				shortBranch:  shortBr,
				baseBranch:   wt.BaseBranch,
				worktreePath: wt.Path,
				isMainRepo:   false,
				isDemo:       repo.IsDemo,
			}
			byKey[key] = g
			wtOrder = append(wtOrder, g)
		}
	}

	for _, th := range threads {
		key := worktreeGroupKey(th)
		g, ok := byKey[key]
		if !ok {
			shortBr := a.worktreeDisplayName(repo, th)
			g = &worktreeGroup{
				key:          key,
				repo:         repo,
				branch:       th.Branch,
				shortBranch:  shortBr,
				baseBranch:   th.BaseBranch,
				worktreePath: th.WorktreePath,
				isMainRepo:   th.isMainRepo(),
				isDemo:       th.IsDemo,
			}
			byKey[key] = g
			if g.isMainRepo {
				mainOrder = append(mainOrder, g)
			} else {
				wtOrder = append(wtOrder, g)
			}
		}
		g.threads = append(g.threads, th)
		if th.ID == activeThreadID {
			g.containsActive = true
		}
	}

	if query != "" && statusFilter == 0 {
		// While searching, keep 0-session worktrees only when their branch or
		// display name matches the query.
		filtered := wtOrder[:0]
		for _, g := range wtOrder {
			if len(g.threads) > 0 ||
				strings.Contains(strings.ToLower(g.branch), query) ||
				strings.Contains(strings.ToLower(g.shortBranch), query) {
				filtered = append(filtered, g)
			}
		}
		wtOrder = filtered
	}

	return append(mainOrder, wtOrder...)
}

func (a *App) setProjectTreeCollapsed(collapsed bool) {
	// Keep the repository names visible after folding their descendants.
	a.ProjectsSectionCollapsed = false
	if a.RepoCollapsed == nil {
		a.RepoCollapsed = make(map[string]bool)
	}
	if a.WorktreeCardCollapsed == nil {
		a.WorktreeCardCollapsed = make(map[string]bool)
	}
	affected := make(map[string]bool, len(a.Repos))
	for _, repo := range a.Repos {
		// Pinned projects live under the Pinned section; keep bulk Projects disclosure scoped to unpinned repos.
		if repo.Pinned {
			continue
		}
		affected[repo.ID] = true
		if collapsed {
			a.RepoCollapsed[repo.ID] = true
		} else {
			delete(a.RepoCollapsed, repo.ID)
		}
	}
	for _, th := range a.Threads {
		if th != nil && affected[th.RepoID] {
			if collapsed {
				a.WorktreeCardCollapsed[worktreeGroupKey(th)] = true
			} else {
				delete(a.WorktreeCardCollapsed, worktreeGroupKey(th))
			}
		}
	}
	a.markSidebar()
}

func (a *App) setRepoSessionsCollapsed(repoID string, collapsed bool) {
	a.RepoCollapsed[repoID] = false
	for _, th := range a.Threads {
		if th != nil && th.RepoID == repoID {
			a.WorktreeCardCollapsed[worktreeGroupKey(th)] = collapsed
		}
	}
	a.markSidebar()
}

func sidebarDisclosureButton(pal components.Palette, key, label string, collapsed bool, onClick func()) {
	icon := icons.chevronsIn
	if collapsed {
		icon = icons.chevronsOut
	}
	components.IconButton(pal, label, icon, false).Key(key).Tooltip(label).
		Style(s.Width(18), s.Height(18), s.Radius(5)).OnClick(onClick)
}

func (a *App) openNewSessionInWorktree(g *worktreeGroup) {
	if g == nil {
		return
	}
	tab := a.openBlankTab(a.focusedPane())
	tab.NewRepoIdx = a.repoIndexByID(g.repo.ID)
	if g.isMainRepo {
		tab.NewSessionMode = NewSessionMainRepo
		tab.clearWorktreeTarget()
	} else {
		tab.NewSessionMode = NewSessionExistingWorktree
		tab.TargetRepoID = g.repo.ID
		tab.TargetBranch = g.branch
		tab.TargetBaseBranch = g.baseBranch
		tab.TargetWorktreePath = g.worktreePath
		tab.TargetIsDemo = g.isDemo
	}
	if a.WorktreeCardCollapsed != nil {
		a.WorktreeCardCollapsed[g.key] = false
	}
	a.Sync()
}

func (a *App) renderSidebar(pal components.Palette) {
	ui.Column().Key("sidebar-drawer").Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(pal.Stage),
		components.SidePanelLeftTransition,
	).Children(func() {
		a.renderSidebarTitleBar(pal, "hide-sidebar", a.ToggleSidebar)
		a.renderSidebarContent(pal)
	})
}

func (a *App) renderSidebarContent(pal components.Palette) {
	ui.Column().Key("sidebar-content").Style(
		s.Width(s.Fill), s.Grow(1), s.MinHeight(0),
		s.Background(pal.Background), s.Radius(14, 0, 0, 0),
		s.BorderWidth(1, 0, 0, 1), s.BorderColor(pal.BorderSubtle),
	).Children(func() {

		if len(a.hosts.saved) > 0 {
			a.renderSidebarHostSwitcher(pal)
		}
		if r := a.remoteWorkspace(); r != nil {
			r.sidebar(pal)
			return
		}
		a.sidebarActions(pal, a.sig.searchQuery, a.sig.statusFilter, func() bool { return false }, func() { a.addLocalRepoDialog(); a.Sync() })

		var snap sidebarSnapshot
		ui.List(func() []sidebarRow {
			rows, nextSnap := a.buildSidebarRows(pal)
			snap = nextSnap
			return rows
		}, func(row sidebarRow) string { return row.key }, func(row sidebarRow, _ ui.ListRow) {
			a.drawSidebarRow(pal, row, &snap)
		}).EstimatedRowHeight(32).Style(s.Grow(1), s.Width(s.Fill), s.Padding(0, 8, 12, 8)).Key("sidebar-list")

		ui.Dynamic(func() {
			a.sig.sidebarRev.Get()
			a.sig.overlayRev.Get()
			a.sig.settingsRev.Get()
			a.renderSidebarUpdatePill(pal)
			a.renderSidebarAgentUpdatePill(pal)
		})

		ui.DynamicOn(a.sig.dragHoverHint.Get, func(hint string) {
			if hint == "" {
				return
			}
			ui.Row().Key("sidebar-drop-hint").Style(
				s.Width(s.Fill),
				s.Padding(6, 10),
				s.Gap(6),
				s.Align(s.Center),
				s.Background(pal.SurfaceMuted),
				s.BorderWidth(1, 0, 0, 0),
				s.BorderColor(pal.Border),
				s.NoShrink(true),
			).Children(func() {
				ui.Icon(icons.folder).Style(s.FontSize(11), s.TextColor(pal.TextSecondary), s.NoShrink(true))
				ui.Text(hint).Style(
					s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text),
					s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				)
			})
		})

		ui.Row().Style(
			s.Padding(6, 12),
			s.BorderColor(pal.BorderSubtle),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.NoShrink(true),
			s.BorderWidth(1, 0, 0, 0),
		).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Dynamic(func() {
					a.sig.sidebarRev.Get()
					ui.Box().Style(s.Width(6), s.Height(6), s.Radius(components.RadiusPill), s.Background(pal.Success), s.NoShrink(true))
					footLbl := a.t("sidebar.footerStatus")
					if port := a.hookPortLabel(); port != "" {
						footLbl = a.tf("sidebar.hookLive", map[string]any{"port": port})
					}
					ui.Text(footLbl).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(11), s.TextColor(pal.TextMuted), s.SingleLine(true), s.MinWidth(0))
				})
			})
			ui.Row().Style(s.Gap(2), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				ui.Dynamic(func() {
					a.sig.sidebarRev.Get()
					if a.Runner == nil {
						components.GhostButton(pal, a.t("sidebar.simulateHook"), nil, pal.TextMuted, false).OnClick(func() {
							a.simulateBackgroundHook()
							a.Sync()
						})
					}
				})
			})
		})
	})
}

func (a *App) sidebarActions(pal components.Palette, query *ui.Signal[string], filter *ui.Signal[int], disabled func() bool, onAdd func()) {
	// Compact workspace actions (+ Repo / + New) + Search + Status Filter.
	// Kept retained so typing in SearchInput never resets focus or caret.
	ui.Column().Style(s.Padding(10, 12, 12, 12), s.Gap(8), s.NoShrink(true)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6)).Children(func() {
			components.GhostButton(pal, a.t("sidebar.addRepo"), nil, pal.TextMuted, false).Disabled(disabled).OnClick(onAdd)
			components.SecondaryButton(pal, a.t("sidebar.new"), icons.plus).OnClick(a.NewTab)
		})
		components.SearchInput(pal, query, a.t("sidebar.searchPlaceholder"), icons.search)
		components.Segmented(pal, filter, true,
			a.t("sidebar.filterAll"),
			a.t("sidebar.filterWaiting"),
			a.t("sidebar.filterRunning"),
		)
	})
}

type sidebarRowKind uint8

const (
	sidebarRowSection sidebarRowKind = iota
	sidebarRowSession
	sidebarRowRepo
	sidebarRowWorktree
	sidebarRowNestedSession
)

// sidebarRow is a strictly comparable value struct (no func or slice fields) so
// MyGo's ui.List compares oldRow == newRow and reuses unchanged visible rows
// instead of destroying and remounting them on every sidebarRev bump.
type sidebarRow struct {
	key            string
	kind           sidebarRowKind
	id             string
	prefix         string
	groupKey       string
	repoID         string
	wtPath         string
	branch         string
	title          string
	repoName       string
	avatarPath     string
	emptyKey       string
	addLabel       string
	provider       Provider
	modelLabel     string
	status         ThreadStatus
	thread         *Thread
	count          int
	groupCount     int
	threadCount    int
	added          int
	deleted        int
	subRepoCount   int
	statusFilter   int // Equal counts can represent different threads after a filter switch.
	topPad         float32
	collapsed      bool
	projectsFolded bool
	active         bool
	repoActive     bool
	groupActive    bool
	first          bool
	last           bool
	groupLast      bool
	searching      bool
	hasSessions    bool
	hasExpandedWT  bool
	hasPR          bool
	showQuickRm    bool
	pinned         bool
	unread         bool
	creating       bool
	removing       bool
	movable        bool
	missing        bool
	nonGit         bool
	isMainRepo     bool
	rmArmed        bool
	locale         string
}

type sidebarProject struct {
	matched                          []*Thread
	hasMatch                         bool // Collapsed sections track their threads at section level only.
	hasSessions, hasExpandedWorktree bool
}

type sidebarSnapshot struct {
	activeID       string
	sectionThreads map[string][]*Thread
	projectsByRepo map[string]*sidebarProject
	reposByID      map[string]Repo
	groupsByKey    map[string]*worktreeGroup
}

func (a *App) togglePinRepo(id string) {
	if repo := a.repoByID(id); repo != nil {
		repo.Pinned = !repo.Pinned
		if repo.Pinned {
			// Reveal the newly pinned project immediately instead of hiding it inside a collapsed Pinned section.
			a.PinnedSectionCollapsed = false
		}
		a.savePreferences()
		a.markSidebar()
	}
}

func (a *App) buildSidebarRows(pal components.Palette) ([]sidebarRow, sidebarSnapshot) {
	a.sig.sidebarRev.Get()
	q := strings.ToLower(strings.TrimSpace(a.sig.searchQuery.Get()))
	statusFilter := a.sig.statusFilter.Get()
	locale := a.currentLocaleTag()
	activeID := ""
	if tab := a.activeTab(); tab != nil {
		activeID = tab.ThreadID
	}

	var pinned, pinnedSectionThreads, quick, projectThreads []*Thread
	pinnedCollapsed := q == "" && a.PinnedSectionCollapsed
	projectsCollapsed := q == "" && a.ProjectsSectionCollapsed
	byRepo := make(map[string]*sidebarProject, len(a.Repos))
	reposByID := make(map[string]Repo, len(a.Repos))
	for _, repo := range a.Repos {
		byRepo[repo.ID] = &sidebarProject{}
		reposByID[repo.ID] = repo
	}
	for _, th := range a.Threads {
		if th == nil {
			continue
		}
		project := byRepo[th.RepoID]
		repo, hasRepo := reposByID[th.RepoID]
		repoSectionCollapsed := projectsCollapsed
		if hasRepo && repo.Pinned {
			repoSectionCollapsed = pinnedCollapsed
		}
		// Bulk disclosure includes worktrees hidden by the status filter.
		if project != nil && !repoSectionCollapsed && q == "" {
			project.hasSessions = true
			if !project.hasExpandedWorktree {
				project.hasExpandedWorktree = !a.WorktreeCardCollapsed[worktreeGroupKey(th)]
			}
		}
		if !threadMatchesSidebarFilter(th, statusFilter, q) {
			continue
		}
		if th.Pinned {
			pinned = append(pinned, th)
			pinnedSectionThreads = append(pinnedSectionThreads, th)
		} else if th.isQuickChat() {
			quick = append(quick, th)
		}
		if project != nil {
			project.hasMatch = true
			if repoSectionCollapsed {
				if repo.Pinned {
					if !th.Pinned {
						pinnedSectionThreads = append(pinnedSectionThreads, th)
					}
				} else {
					projectThreads = append(projectThreads, th)
				}
			} else {
				project.matched = append(project.matched, th)
			}
		}
	}

	// New chat tabs store indexes into a.Repos, so partition without reordering a.Repos.
	var pinnedRepos, unpinnedRepos []Repo
	for _, repo := range a.Repos {
		if statusFilter != 0 && !byRepo[repo.ID].hasMatch {
			continue
		}
		if repo.Pinned {
			pinnedRepos = append(pinnedRepos, repo)
		} else {
			unpinnedRepos = append(unpinnedRepos, repo)
		}
	}

	snap := sidebarSnapshot{
		activeID: activeID,
		sectionThreads: map[string][]*Thread{
			"Pinned":   pinnedSectionThreads,
			"Projects": projectThreads,
			"Chats":    quick,
		},
		projectsByRepo: byRepo,
		reposByID:      reposByID,
		groupsByKey:    make(map[string]*worktreeGroup),
	}

	var rows []sidebarRow
	addSection := func(id string, count int, collapsed bool, emptyKey, addLabel string) bool {
		if statusFilter != 0 && count == 0 {
			return false
		}
		folded := q == "" && collapsed
		projFolded := false
		if id == "Projects" && q == "" && count != 0 {
			projFolded = folded || !slices.ContainsFunc(unpinnedRepos, func(repo Repo) bool {
				return !a.RepoCollapsed[repo.ID]
			})
		}
		secThreads := snap.sectionThreads[id]
		secUnread := folded && slices.ContainsFunc(secThreads, func(th *Thread) bool { return th != nil && th.Unread })
		rows = append(rows, sidebarRow{
			key:            "sec-" + id,
			kind:           sidebarRowSection,
			first:          len(rows) == 0,
			id:             id,
			count:          count,
			threadCount:    len(secThreads),
			unread:         secUnread,
			collapsed:      folded,
			projectsFolded: projFolded,
			searching:      q != "",
			statusFilter:   statusFilter,
			emptyKey:       emptyKey,
			addLabel:       addLabel,
			locale:         locale,
		})
		return !folded && count > 0
	}
	addSessions := func(prefix string, threads []*Thread) {
		for i, th := range threads {
			top := float32(2)
			if i == 0 {
				top = 5
			}
			branch := ""
			if prefix == "pin-" {
				var repo Repo
				if r := a.repoByID(th.RepoID); r != nil {
					repo = *r
				}
				branch = a.worktreeDisplayName(repo, th)
			}
			showQuickRm := th.isQuickChat()
			rows = append(rows, sidebarRow{
				key:         prefix + th.ID,
				kind:        sidebarRowSession,
				prefix:      prefix,
				branch:      branch,
				title:       th.displayTitle(),
				provider:    th.Provider,
				modelLabel:  th.ModelLabel,
				status:      th.Status,
				thread:      th,
				topPad:      top,
				active:      th.ID == activeID,
				showQuickRm: showQuickRm,
				pinned:      th.Pinned,
				unread:      th.Unread,
				creating:    th.WorktreeCreating,
				removing:    a.isRemovingWorktree(th),
				movable:     a.canMoveThread(th),
				rmArmed:     showQuickRm && a.isConfirmArmed(prefix+"rm-"+th.ID),
				locale:      locale,
			})
		}
	}
	addRepos := func(repos []Repo) {
		if a.RepoCollapsed == nil {
			a.RepoCollapsed = map[string]bool{}
		}
		if a.WorktreeCardCollapsed == nil {
			a.WorktreeCardCollapsed = map[string]bool{}
		}
		for _, repo := range repos {
			project := byRepo[repo.ID]
			groups := a.groupSidebarWorktrees(repo, project.matched, activeID, statusFilter, q)
			active := slices.ContainsFunc(groups, func(g *worktreeGroup) bool { return g.containsActive })
			collapsed := q == "" && a.RepoCollapsed[repo.ID]
			repoUnread := collapsed && slices.ContainsFunc(project.matched, func(th *Thread) bool { return th != nil && th.Unread })
			rows = append(rows, sidebarRow{
				key:           "repo-" + repo.ID,
				kind:          sidebarRowRepo,
				repoID:        repo.ID,
				repoName:      repo.Name,
				avatarPath:    repo.AvatarPath,
				pinned:        repo.Pinned,
				nonGit:        repo.NonGit,
				subRepoCount:  len(repo.SubRepos),
				groupCount:    len(groups),
				threadCount:   len(project.matched),
				unread:        repoUnread,
				active:        active,
				collapsed:     collapsed,
				searching:     q != "",
				statusFilter:  statusFilter,
				hasSessions:   project.hasSessions,
				hasExpandedWT: project.hasExpandedWorktree,
				rmArmed:       a.isConfirmArmed("rm-repo-" + repo.ID),
				locale:        locale,
			})
			if collapsed {
				continue
			}
			for i, g := range groups {
				snap.groupsByKey[g.key] = g
				folded := q == "" && len(g.threads) > 0 && a.WorktreeCardCollapsed[g.key]
				last := i == len(groups)-1
				var firstThread *Thread
				var wtAdded, wtDeleted int
				wtMissing := false
				if len(g.threads) > 0 {
					firstThread = g.threads[0]
					wtMissing = firstThread.worktreeMissing
					for _, f := range firstThread.Files {
						wtAdded += f.Added
						wtDeleted += f.Deleted
					}
				}
				rows = append(rows, sidebarRow{
					key:          "wt-" + g.key,
					kind:         sidebarRowWorktree,
					groupKey:     g.key,
					repoID:       repo.ID,
					branch:       g.shortBranch,
					added:        wtAdded,
					deleted:      wtDeleted,
					count:        len(g.threads),
					thread:       firstThread,
					missing:      wtMissing,
					isMainRepo:   g.isMainRepo,
					nonGit:       repo.NonGit,
					subRepoCount: len(repo.SubRepos),
					first:        i == 0,
					last:         last && (folded || len(g.threads) == 0),
					repoActive:   active,
					groupActive:  g.containsActive,
					active:       g.containsActive,
					collapsed:    folded,
					searching:    q != "",
					locale:       locale,
				})
				if folded || len(g.threads) == 0 {
					continue
				}
				for j, th := range g.threads {
					end := j == len(g.threads)-1
					// Worktrees are tracked independently of sessions, so users can
					// always delete even the last session without losing the worktree.
					showQuickRm := true
					rows = append(rows, sidebarRow{
						key:         "sess-" + th.ID,
						kind:        sidebarRowNestedSession,
						prefix:      "sess-",
						groupKey:    g.key,
						branch:      g.shortBranch,
						title:       th.displayTitle(),
						provider:    th.Provider,
						modelLabel:  th.ModelLabel,
						status:      th.Status,
						thread:      th,
						first:       j == 0,
						last:        end,
						groupLast:   last && end,
						repoActive:  active,
						groupActive: g.containsActive,
						active:      th.ID == activeID,
						showQuickRm: showQuickRm,
						pinned:      th.Pinned,
						unread:      th.Unread,
						creating:    th.WorktreeCreating,
						removing:    a.isRemovingWorktree(th),
						movable:     a.canMoveThread(th),
						hasPR:       a.prs.worktrees[threadWorktreeKey(th)] != nil,
						rmArmed:     showQuickRm && a.isConfirmArmed("sess-rm-"+th.ID),
						locale:      locale,
					})
				}
			}
		}
	}

	if addSection("Pinned", len(pinned)+len(pinnedRepos), a.PinnedSectionCollapsed, "sidebar.emptyPinned", "") {
		addSessions("pin-", pinned)
		addRepos(pinnedRepos)
	}
	projectsEmptyKey := "sidebar.emptyReposTitle"
	if len(a.Repos) > 0 && len(unpinnedRepos) == 0 {
		projectsEmptyKey = "sidebar.allProjectsPinned"
	}
	if addSection("Projects", len(unpinnedRepos), a.ProjectsSectionCollapsed, projectsEmptyKey, a.t("sidebar.addRepoTitle")) {
		addRepos(unpinnedRepos)
	}
	if addSection("Chats", len(quick), a.ChatsSectionCollapsed, "sidebar.emptyChats", a.t("sidebar.newQuickChat")) {
		addSessions("chat-", quick)
	}
	return rows, snap
}

func (a *App) drawSidebarRow(pal components.Palette, row sidebarRow, snap *sidebarSnapshot) {
	switch row.kind {
	case sidebarRowSection:
		id := row.id
		folded := row.collapsed
		threads := snap.sectionThreads[id]
		var collapsedPtr *bool
		var onAdd func()
		switch id {
		case "Pinned":
			collapsedPtr = &a.PinnedSectionCollapsed
		case "Projects":
			collapsedPtr = &a.ProjectsSectionCollapsed
			onAdd = func() {
				a.addLocalRepoDialog()
				a.Sync()
			}
		case "Chats":
			collapsedPtr = &a.ChatsSectionCollapsed
			onAdd = func() {
				a.openBlankTabInMode(a.focusedPane(), NewSessionQuick)
				a.Sync()
			}
		}
		hasUnread := ui.NewMemo(func() bool {
			return folded && slices.ContainsFunc(threads, (*Thread).watchUnread)
		})
		var beforeAdd func()
		if id == "Projects" && !row.searching && row.count != 0 {
			beforeAdd = func() {
				collapsed := row.projectsFolded
				labelKey := "sidebar.collapseProjects"
				if collapsed {
					labelKey = "sidebar.expandProjects"
				}
				sidebarDisclosureButton(pal, "projects-disclosure", a.t(labelKey), collapsed, func() {
					a.setProjectTreeCollapsed(!collapsed)
				})
			}
		}
		gap := float32(5)
		if id == "Projects" {
			gap = 6
		}
		header := func() {
			var chatsDropOver *ui.Signal[bool]
			if id == "Chats" {
				chatsDropOver = ui.NewSignal(false)
			}
			drawHeaderBody := func() {
				a.renderSidebarSectionHeader(pal, strings.ToLower(id), a.t("sidebar.section"+id), a.t("sidebar.toggle"+id+"Section"), row.count, folded, hasUnread, row.addLabel, onAdd, func() {
					if collapsedPtr != nil {
						*collapsedPtr = !*collapsedPtr
					}
					a.markSidebar()
				}, beforeAdd)
				if !folded && row.count == 0 {
					emptyKey := row.emptyKey
					if id != "Projects" && row.searching {
						emptyKey = "sidebar.noMatches"
					}
					ui.Text(a.t(emptyKey)).Style(s.FontSize(11), s.TextColor(pal.TextMuted), s.Opacity(0.85), s.Padding(2, 6, 2, 10))
				}
			}
			if chatsDropOver != nil {
				c := ui.Current()
				target := MoveSessionTarget{Kind: MoveTargetQuickChat}
				hintText := a.t("moveSession.dropQuickChat")
				ui.Column().Key("drop-chats-sec").Style(
					s.Width(s.Fill),
					s.Gap(gap),
					s.Radius(8),
					s.BorderWidth(1),
					s.BorderColor(s.Transparent),
					s.Dynamic(func() s.Attr {
						if chatsDropOver.Get() {
							return s.Of(s.Background(pal.SurfaceActive), s.BorderColor(pal.BorderStrong))
						}
						return s.Attr{}
					}),
				).OnDragOver(func(payload sessionDragPayload, over bool) {
					accept := over && a.canDropSessionOnTarget(payload, target)
					chatsDropOver.Set(accept)
					if accept {
						a.setDragHoverHint(hintText)
					} else {
						a.clearDragHoverHint(hintText)
					}
					if over && folded && a.canMoveThread(a.threadByID(payload.ThreadID)) {
						a.scheduleDragAutoExpand(c, "sec-chats", func() {
							a.ChatsSectionCollapsed = false
							a.markSidebar()
						})
					} else if !over {
						a.cancelDragAutoExpand("sec-chats")
					}
				}).OnDrop(func(payload sessionDragPayload, _ ui.Point) {
					chatsDropOver.Set(false)
					a.cancelDragAutoExpand("")
					a.clearDragHoverHint("")
					if th := a.threadByID(payload.ThreadID); th != nil {
						a.moveThread(th, target)
					}
				}).Children(drawHeaderBody)
			} else {
				drawHeaderBody()
			}
		}
		if row.first {
			ui.Column().Style(s.Width(s.Fill), s.Gap(gap)).Children(header)
		} else {
			ui.Box().Style(s.Width(s.Fill), s.Padding(14, 0, 0, 0)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(12, 0, 0, 0), s.BorderColor(pal.Border), s.BorderWidth(1, 0, 0, 0), s.Gap(gap)).Children(header)
			})
		}

	case sidebarRowSession:
		if row.thread == nil {
			return
		}
		var dropTarget *MoveSessionTarget
		var dropHint string
		if row.prefix == "chat-" {
			dropTarget = &MoveSessionTarget{Kind: MoveTargetQuickChat}
			dropHint = a.t("moveSession.dropQuickChat")
		}
		ui.Box().Style(s.Width(s.Fill), s.Padding(row.topPad, 0, 0, 4)).Children(func() {
			a.renderSessionRow(pal, row.prefix, row.thread, nil, row.branch, row.active, row.showQuickRm, row.movable, dropTarget, dropHint)
		})

	case sidebarRowRepo:
		repo, ok := snap.reposByID[row.repoID]
		project := snap.projectsByRepo[row.repoID]
		if !ok || project == nil {
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.Padding(6, 0, 0, 4), s.Gap(2)).Children(func() {
			a.renderRepoHeader(pal, repo, project, row.groupCount, row.active, row.collapsed, row.searching)
			if !row.collapsed && row.groupCount == 0 {
				emptyKey := "sidebar.noMatches"
				if !row.searching {
					if !repo.supportsWorktrees() {
						emptyKey = "sidebar.emptyFolderSessions"
					} else {
						emptyKey = "sidebar.emptyWorktrees"
					}
				}
				emptyDropOver := ui.NewSignal(false)
				repoTarget := MoveSessionTarget{Kind: MoveTargetMainRepo, RepoID: repo.ID}
				repoHint := a.tf("moveSession.dropMainRepo", map[string]any{"repo": repo.Name})
				ui.Box().Key("repo-empty-wrap-"+repo.ID).Style(
					s.Width(s.Fill),
					s.Padding(1, 0, 2, 11),
					components.DisclosureTransition,
				).Children(func() {
					ui.Box().Key("repo-empty-"+repo.ID).Style(
						s.Width(s.Fill),
						s.Padding(3, 6, 3, 10),
						s.Radius(6),
						s.BorderColor(pal.BorderSubtle),
						s.BorderWidth(0, 0, 0, 1),
						s.Dynamic(func() s.Attr {
							if emptyDropOver.Get() {
								return s.Of(s.Background(pal.SurfaceActive), s.BorderWidth(1), s.BorderColor(pal.BorderStrong))
							}
							return s.Attr{}
						}),
					).OnDragOver(func(payload sessionDragPayload, over bool) {
						accept := over && a.canDropSessionOnTarget(payload, repoTarget)
						emptyDropOver.Set(accept)
						if accept {
							a.setDragHoverHint(repoHint)
						} else {
							a.clearDragHoverHint(repoHint)
						}
					}).OnDrop(func(payload sessionDragPayload, _ ui.Point) {
						emptyDropOver.Set(false)
						a.cancelDragAutoExpand("")
						a.clearDragHoverHint("")
						if th := a.threadByID(payload.ThreadID); th != nil {
							a.moveThread(th, repoTarget)
						}
					}).Children(func() {
						ui.Text(a.t(emptyKey)).Style(s.FontSize(11), s.TextColor(pal.TextMuted), s.Opacity(0.85))
					})
				})
			}
		})

	case sidebarRowWorktree:
		g := snap.groupsByKey[row.groupKey]
		if g == nil {
			return
		}
		sidebarRail(pal, 15, 3, row.first, row.last, row.repoActive, func() {
			a.renderWorktreeHeader(pal, g, snap.activeID, row.searching, row.collapsed)
		})

	case sidebarRowNestedSession:
		if row.thread == nil {
			return
		}
		th := row.thread
		var dropTarget *MoveSessionTarget
		var dropHint string
		if th.isMainRepo() {
			dropTarget = &MoveSessionTarget{Kind: MoveTargetMainRepo, RepoID: th.RepoID}
			if repo, ok := snap.reposByID[th.RepoID]; ok {
				dropHint = a.tf("moveSession.dropMainRepo", map[string]any{"repo": repo.Name})
			}
		} else if !th.worktreeMissing {
			dropTarget = &MoveSessionTarget{
				Kind:         MoveTargetExistingWorktree,
				RepoID:       th.RepoID,
				Branch:       th.Branch,
				BaseBranch:   th.BaseBranch,
				WorktreePath: th.WorktreePath,
			}
			dropHint = a.tf("moveSession.dropWorktree", map[string]any{"branch": row.branch})
		}
		sidebarRail(pal, 15, 0, false, row.groupLast, row.repoActive, func() {
			sidebarRail(pal, 10, 2, row.first, row.last, row.groupActive, func() {
				a.renderSessionRow(pal, "sess-", th, func() bool { return a.prs.worktrees[threadWorktreeKey(th)] != nil }, row.branch, row.active, row.showQuickRm, row.movable, dropTarget, dropHint)
			})
		})
	}
}

// Draw each guide rail through the inter-row gap. Only the endpoints
// carry the outer padding, so the rail stays continuous while scrolling.
func sidebarRail(pal components.Palette, left, gap float32, first, last, active bool, draw func()) {
	var top, bottom, innerBottom float32
	if first {
		top, gap = 3, 1
	}
	if last {
		bottom, innerBottom = 2, 1
	}
	color := pal.BorderSubtle
	if active {
		color = pal.Border
	}
	ui.Box().Style(s.Width(s.Fill), s.Padding(top, 0, bottom, left)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(gap, 0, innerBottom, 5), s.BorderColor(color), s.BorderWidth(0, 0, 0, 1)).Children(draw)
	})
}

func (a *App) renderRepoHeader(pal components.Palette, repo Repo, project *sidebarProject, groupCount int, repoContainsActive, repoCollapsed, searching bool) {
	repoUnread := ui.NewMemo(func() bool {
		return repoCollapsed && slices.ContainsFunc(project.matched, (*Thread).watchUnread)
	})
	repoLabel := func() string {
		if repoUnread.Get() {
			return a.tf("sidebar.unreadSession", map[string]any{"title": repo.Name})
		}
		return repo.Name
	}

	// Keep click/pointer handlers on the outer ui.Row (without RoleButton) so the
	// entire hovered row is clickable while nested action buttons stay independent
	// in hit-testing and remain visible in the accessibility tree.
	c := ui.Current()
	repoDropOver := ui.NewSignal(false)
	repoTarget := MoveSessionTarget{Kind: MoveTargetMainRepo, RepoID: repo.ID}
	repoHint := a.tf("moveSession.dropMainRepo", map[string]any{"repo": repo.Name})
	repoExpandKey := "repo-" + repo.ID
	repoHdr := ui.Row().Key("repo-hdr-"+repo.ID).Group().Label(repoLabel).Focusable().Style(
		s.Width(s.Fill),
		s.Padding(2, 4, 2, 2),
		s.Radius(7),
		s.BorderWidth(1),
		s.BorderColor(s.Transparent),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(4),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(pal.SurfaceHover)),
		components.HoverTransition,
		s.Dynamic(func() s.Attr {
			if repoDropOver.Get() {
				return s.Of(s.Background(pal.SurfaceActive), s.BorderColor(pal.BorderStrong))
			}
			return s.Attr{}
		}),
	).OnClick(func() {
		a.RepoCollapsed[repo.ID] = !a.RepoCollapsed[repo.ID]
		a.markSidebar()
	}).OnDragOver(func(payload sessionDragPayload, over bool) {
		accept := over && a.canDropSessionOnTarget(payload, repoTarget)
		repoDropOver.Set(accept)
		if accept {
			a.setDragHoverHint(repoHint)
		} else {
			a.clearDragHoverHint(repoHint)
		}
		if over && repoCollapsed && a.canMoveThread(a.threadByID(payload.ThreadID)) {
			a.scheduleDragAutoExpand(c, repoExpandKey, func() {
				a.RepoCollapsed[repo.ID] = false
				a.markSidebar()
			})
		} else if !over {
			a.cancelDragAutoExpand(repoExpandKey)
		}
	}).OnDrop(func(payload sessionDragPayload, _ ui.Point) {
		repoDropOver.Set(false)
		a.cancelDragAutoExpand("")
		a.clearDragHoverHint("")
		if th := a.threadByID(payload.ThreadID); th != nil {
			a.moveThread(th, repoTarget)
		}
	})
	repoHdr.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 1 {
			a.openRepoMenu(repo.ID, repoHdr.Bounds())
		}
	})
	repoHdr.Children(func() {
		ui.Row().Key("toggle-repo-"+repo.ID).Style(
			s.Grow(1),
			s.MinWidth(0),
			s.Padding(3, 4),
			s.Gap(5),
			s.Align(s.Center),
			s.Justify(s.Start),
		).Children(func() {
			components.AnimatedChevron(icons.chevronR, !repoCollapsed, 10, pal.TextMuted)
			folderCol := pal.TextSecondary
			if repoContainsActive {
				folderCol = pal.Text
			}
			a.renderRepoAvatar(repo, folderCol)
			if repoCollapsed {
				ui.Dynamic(func() { a.renderAggregateStatusIcon(pal, project.matched, repo.Name, false) })
			}
			ui.Show(repoUnread, func() {
				ui.Box().Style(s.Width(8), s.Height(8), s.Radius(components.RadiusPill), s.Background(pal.Unread), s.NoShrink(true))
			})
			ui.Text(repo.Name).Style(s.FontSize(12), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text), s.SingleLine(true), s.MinWidth(0))
			if repo.Pinned {
				ui.Icon(icons.pin).Style(s.FontSize(11), s.TextColor(pal.TextSecondary), s.NoShrink(true))
			}
		})
		ui.Row().Style(s.Gap(2), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			a.renderRepoMenuButton(pal, repo, repoHdr)
			refBtn := ui.ButtonBase().Key("sync-repo-"+repo.ID).
				Label(a.tf("sidebar.syncRepo", map[string]any{"name": repo.Name})).
				Style(
					s.Width(18),
					s.Height(18),
					s.Radius(5),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
					s.Opacity(0),
					s.GroupHover(s.Opacity(1)),
					s.Hover(s.Opacity(1), s.Background(pal.SurfaceActive)),
					components.PressScale(0.9),
					ui.Animate(&ui.Transition{Animation: components.AnimFast, Colors: true, Opacity: true, Pose: true}),
				).
				OnClick(func() {
					a.refreshRepoWorktrees(repo)
					a.markSidebar()
				})
			refBtn.Children(func() {
				ui.Icon(icons.refresh).Style(s.FontSize(10), s.TextColor(pal.TextMuted))
			})

			rmKey := "rm-repo-" + repo.ID
			rmArmed := a.isConfirmArmed(rmKey)
			rmAttrs := []s.Attr{
				s.Radius(5),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				components.PressScale(0.92),
				ui.Animate(&ui.Transition{Animation: components.AnimSpring, Colors: true, Opacity: true, Pose: true}),
			}
			if rmArmed {
				rmAttrs = append(rmAttrs, s.Padding(2, 6), s.Background(pal.Danger), s.Opacity(1))
			} else {
				rmAttrs = append(rmAttrs, s.Width(18), s.Height(18), s.Opacity(0), s.GroupHover(s.Opacity(1)), s.Hover(s.Opacity(1), s.Background(pal.SurfaceActive)))
			}
			rmBtn := ui.ButtonBase().Key(rmKey).
				Label(a.tf("sidebar.removeRepo", map[string]any{"name": repo.Name})).
				Style(rmAttrs...).
				OnClick(func() {
					if rmArmed {
						a.clearConfirm(rmKey)
						a.removeRepo(repo.ID)
						a.Sync()
					} else {
						a.armConfirm(rmKey)
					}
				})
			rmBtn.Children(func() {
				if rmArmed {
					ui.Text(a.t("common.confirmRemove")).Style(s.FontSize(10), s.FontWeight(components.WeightMedium), s.TextColor(pal.DangerText), s.SingleLine(true))
				} else {
					ui.Icon(icons.closeX).Style(s.FontSize(10), s.TextColor(pal.TextMuted))
				}
			})

			if !searching && project.hasSessions {
				collapsed := repoCollapsed || !project.hasExpandedWorktree
				labelKey := "sidebar.collapseRepoSessions"
				if collapsed {
					labelKey = "sidebar.expandRepoSessions"
				}
				label := a.tf(labelKey, map[string]any{"name": repo.Name})
				sidebarDisclosureButton(pal, "repo-disclosure-"+repo.ID, label, collapsed, func() {
					a.setRepoSessionsCollapsed(repo.ID, !collapsed)
				})
			}

			addWtLbl := a.tf("sidebar.newWorktreeInRepo", map[string]any{"name": repo.Name})
			if !repo.supportsWorktrees() {
				addWtLbl = a.tf("sidebar.newSessionInFolder", map[string]any{"name": repo.Name})
			}
			addWtBtn := ui.ButtonBase().Key("add-wt-"+repo.ID).
				Label(addWtLbl).
				Style(
					s.Width(18),
					s.Height(18),
					s.Radius(5),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(pal.SurfaceActive)),
					components.PressScale(0.9),
					components.HoverTransition,
				).
				OnClick(func() {
					a.openNewWorktreeModal(repo)
					a.markOverlays()
				})
			addWtBtn.Children(func() {
				ui.Icon(icons.plus).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
			})

			ui.Textf("%d", groupCount).Style(s.FontSize(11), s.FontFeatures(components.TabularNums), s.TextColor(pal.TextMuted), s.SingleLine(true), s.Padding(0, 2))
		})
	})

}

func threadMatchesSidebarFilter(th *Thread, statusFilter int, q string) bool {
	if th == nil {
		return false
	}
	if statusFilter == 1 && th.watchStatus() != StatusWaiting {
		return false
	}
	if statusFilter == 2 && th.watchStatus() != StatusRunning {
		return false
	}
	if q != "" {
		trackRev(&th.sessionRev)
		return strings.Contains(strings.ToLower(th.displayTitle()), q) ||
			strings.Contains(strings.ToLower(th.Branch), q) ||
			strings.Contains(strings.ToLower(th.ModelLabel), q) ||
			strings.Contains(strings.ToLower(string(th.Provider)), q)
	}
	return true
}

// renderSidebarSectionHeader renders a top-level section label (Pinned, Projects,
// Chats) using a label-first anatomy (title + muted count pill + trailing chevron)
// without a leading tree chevron or folder icon, so sections read unmistakably as
// group headers rather than peer repository rows.
func (a *App) renderSidebarSectionHeader(
	pal components.Palette,
	id string,
	title, toggleLabel string,
	count int,
	collapsed bool,
	hasUnread *ui.Memo[bool],
	addLabel string,
	onAdd func(),
	onToggle func(),
	beforeAdd func(),
) {
	row := ui.Row().Key("sec-hdr-"+id).Style(
		s.Width(s.Fill),
		s.Padding(1, 2, 1, 0),
		s.Radius(6),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(4),
	)
	row.Children(func() {
		// Use a descriptive accessibility label on the section toggle so localized
		// section headings (such as "对话") do not collide with view-mode buttons.
		toggleBtn := ui.ButtonBase().Key("toggle-sec-"+id).Label(toggleLabel).Style(
			s.Grow(1),
			s.MinWidth(0),
			s.Padding(3, 4),
			s.Radius(6),
			s.Gap(5),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(pal.SurfaceHover)),
			components.HoverTransition,
		).OnClick(func() {
			if onToggle != nil {
				onToggle()
			}
		})
		toggleBtn.Children(func() {
			ui.Text(title).Style(
				s.FontSize(11),
				s.FontWeight(components.WeightMedium),
				s.TextColor(pal.TextMuted),
				s.SingleLine(true),
			)
			if hasUnread != nil {
				ui.Show(hasUnread, func() {
					ui.Box().Style(s.Width(8), s.Height(8), s.Radius(components.RadiusPill), s.Background(pal.Unread), s.NoShrink(true))
				})
			}
			ui.Box().Style(
				s.Padding(0, 5),
				s.Radius(components.RadiusPill),
				s.Background(pal.SurfaceMuted),
				s.BorderWidth(1),
				s.BorderColor(pal.Border),
				s.NoShrink(true),
			).Children(func() {
				ui.Textf("%d", count).Style(
					s.FontSize(10),
					s.FontFeatures(components.TabularNums),
					s.TextColor(pal.TextMuted),
					s.SingleLine(true),
				)
			})
			ui.Box().Style(s.Opacity(0.65), s.NoShrink(true)).Children(func() {
				components.AnimatedChevron(icons.chevronR, !collapsed, 8.5, pal.TextMuted)
			})
		})

		if beforeAdd != nil {
			beforeAdd()
		}
		if onAdd != nil && addLabel != "" {
			addBtn := ui.ButtonBase().Key("sec-add-"+id).Label(addLabel).Style(
				s.Width(18),
				s.Height(18),
				s.Radius(5),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				s.NoShrink(true),
				s.Hover(s.Background(pal.SurfaceActive)),
				components.PressScale(0.9),
				components.HoverTransition,
			).OnClick(func() {
				onAdd()
			})
			addBtn.Children(func() {
				ui.Icon(icons.plus).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
			})
		}
	})
}

func (a *App) renderWorktreeHeader(pal components.Palette, g *worktreeGroup, activeThreadID string, searching, cardCollapsed bool) {
	toggleSessions := func() {
		a.WorktreeCardCollapsed[g.key] = !a.WorktreeCardCollapsed[g.key]
		a.markSidebar()
	}
	var target *Thread
	if len(g.threads) > 0 {
		target = g.threads[0]
		if g.containsActive {
			if active := a.threadByID(activeThreadID); active != nil {
				target = active
			}
		}
	}
	wtMissing := target != nil && target.worktreeMissing
	shared := ui.NewMemo(func() bool {
		if target == nil {
			return false
		}
		a.sig.prRev.Get()
		return a.prs.worktrees[threadWorktreeKey(target)] != nil
	})

	box := ui.Column().Key("wt-"+g.key).Group().Style(s.Width(s.Fill), s.Gap(2))
	box.Children(func() {
		// Level 2 — Worktree row: single left chevron + branch icon + short branch name.
		// Attach OnClick to the full row (without RoleButton) so clicking padding or
		// trailing diff stats selects the worktree while fold/delete/add buttons still
		// capture their own clicks cleanly.
		unread := ui.NewMemo(func() bool {
			return cardCollapsed && slices.ContainsFunc(g.threads, (*Thread).watchUnread)
		})
		label := func() string {
			if unread.Get() {
				return a.tf("sidebar.unreadSession", map[string]any{"title": g.shortBranch})
			}
			return g.shortBranch
		}
		c := ui.Current()
		wtDropOver := ui.NewSignal(false)
		var wtTarget *MoveSessionTarget
		var wtHint string
		if g.isMainRepo {
			wtTarget = &MoveSessionTarget{Kind: MoveTargetMainRepo, RepoID: g.repo.ID}
			wtHint = a.tf("moveSession.dropMainRepo", map[string]any{"repo": g.repo.Name})
		} else if !wtMissing {
			wtTarget = &MoveSessionTarget{
				Kind:         MoveTargetExistingWorktree,
				RepoID:       g.repo.ID,
				Branch:       g.branch,
				BaseBranch:   g.baseBranch,
				WorktreePath: g.worktreePath,
			}
			wtHint = a.tf("moveSession.dropWorktree", map[string]any{"branch": g.shortBranch})
		}
		wtExpandKey := "wt-" + g.key
		hdrRow := ui.Row().Key("wt-row-"+g.key).Label(label).Focusable().Style(
			s.Width(s.Fill),
			s.Padding(2, 4, 2, 2),
			s.Radius(7),
			s.BorderWidth(1),
			s.BorderColor(s.Transparent),
			s.Gap(4),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(pal.SurfaceHover)),
			components.HoverTransition,
			s.Dynamic(func() s.Attr {
				if wtDropOver.Get() {
					return s.Of(s.Background(pal.SurfaceActive), s.BorderColor(pal.BorderStrong))
				}
				return s.Attr{}
			}),
		).OnClick(func() {
			if len(g.threads) > 0 {
				target := g.threads[0]
				for _, th := range g.threads {
					if th.Unread {
						target = th
						break
					}
				}
				a.selectThread(target.ID)
				a.Sync()
				return
			}
			// Clicking a 0-session worktree opens a blank chat pre-targeted at it.
			a.openNewSessionInWorktree(g)
		})
		if wtTarget != nil {
			dt := *wtTarget
			hdrRow.OnDragOver(func(payload sessionDragPayload, over bool) {
				accept := over && a.canDropSessionOnTarget(payload, dt)
				wtDropOver.Set(accept)
				if accept {
					a.setDragHoverHint(wtHint)
				} else {
					a.clearDragHoverHint(wtHint)
				}
				if over && cardCollapsed && a.canMoveThread(a.threadByID(payload.ThreadID)) {
					a.scheduleDragAutoExpand(c, wtExpandKey, func() {
						a.WorktreeCardCollapsed[g.key] = false
						a.markSidebar()
					})
				} else if !over {
					a.cancelDragAutoExpand(wtExpandKey)
				}
			}).OnDrop(func(payload sessionDragPayload, _ ui.Point) {
				wtDropOver.Set(false)
				a.cancelDragAutoExpand("")
				a.clearDragHoverHint("")
				if th := a.threadByID(payload.ThreadID); th != nil {
					a.moveThread(th, dt)
				}
			})
		}
		hdrRow.Children(func() {
			if len(g.threads) > 0 {
				foldLabel := a.tf("sidebar.toggleWorktree", map[string]any{"branch": g.shortBranch})
				if g.isMainRepo {
					foldLabel = a.tf("sidebar.toggleMainRepo", map[string]any{"name": g.repo.Name})
				}
				foldBtn := ui.ButtonBase().Key("wt-fold-"+g.key).
					Label(foldLabel).
					Style(
						s.Width(16),
						s.Height(16),
						s.Radius(5),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.NoShrink(true),
						s.Hover(s.Background(pal.SurfaceActive)),
						components.PressScale(0.9),
						components.HoverTransition,
					).
					OnClick(toggleSessions)
				foldBtn.Children(func() {
					components.AnimatedChevron(icons.chevronR, !cardCollapsed, 9.5, pal.TextMuted)
				})
			} else {
				// Preserve horizontal alignment with sibling worktree rows that have a fold chevron.
				ui.Box().Key("wt-fold-spacer-"+g.key).Style(s.Width(16), s.Height(16), s.NoShrink(true))
			}

			ui.Row().Key("wt-hdr-"+g.key).Style(
				s.Grow(1),
				s.MinWidth(0),
				s.Padding(2, 2),
				s.Gap(5),
				s.Align(s.Center),
				s.Justify(s.Start),
			).Children(func() {
				branchCol := pal.TextMuted
				if g.containsActive {
					branchCol = pal.Text
				}
				rowIcon := icons.branch
				if g.isMainRepo {
					rowIcon = icons.folder
				}
				if target != nil {
					ui.DynamicOn(a.watchOverlap(target, "").Get, func(warning string) {
						if warning != "" {
							ui.Icon(icons.alertCircle).Tooltip(warning).Style(s.FontSize(12), s.TextColor(pal.Warning))
						} else {
							ui.Icon(rowIcon).Style(s.FontSize(12), s.TextColor(branchCol))
						}
					})
				} else {
					ui.Icon(rowIcon).Style(s.FontSize(12), s.TextColor(branchCol))
				}
				ui.Show(unread, func() {
					ui.Box().Style(s.Width(8), s.Height(8), s.Radius(components.RadiusPill), s.Background(pal.Unread), s.NoShrink(true))
				})
				ui.Text(g.shortBranch).Style(
					s.FontSize(12),
					s.Dynamic(func() s.Attr {
						if g.containsActive || unread.Get() {
							return s.Of(s.FontWeight(components.WeightMedium), s.TextColor(pal.Text))
						}
						return s.Of(s.FontWeight(components.WeightRegular), s.TextColor(pal.TextSecondary))
					}),
					s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				)
				if wtMissing {
					components.Badge(pal.WarningBg, pal.Warning, a.t("sidebar.missingWorktree"))
				} else if g.isMainRepo {
					badgeLbl := a.t("sidebar.mainRepoBadge")
					if g.repo.isMultiRepo() {
						badgeLbl = a.tf("sidebar.multiRepoBadge", map[string]any{"count": len(g.repo.SubRepos)})
					} else if g.repo.NonGit {
						badgeLbl = a.t("sidebar.folderBadge")
					}
					components.Badge(pal.SurfaceMuted, pal.TextMuted, badgeLbl)
				}
			})

			ui.Row().Style(s.Gap(3), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				if target != nil {
					ui.DynamicOn(func() *PRBadge {
						a.sig.prRev.Get()
						if shared.Get() {
							return a.currentPR(target)
						}
						return nil
					}, func(pr *PRBadge) {
						a.renderSidebarPR(pal, "wt-", target, pr)
					})
				}
				if cardCollapsed && len(g.threads) == 1 {
					ui.Dynamic(func() { a.renderAggregateStatusIcon(pal, g.threads, g.shortBranch, false) })
				} else if cardCollapsed {
					ui.Row().Style(s.Gap(3), s.Align(s.Center), s.Padding(1, 5), s.Radius(components.RadiusPill), s.Background(pal.SurfaceMuted)).Children(func() {
						ui.Dynamic(func() { a.renderAggregateStatusIcon(pal, g.threads, g.shortBranch, true) })
						ui.Textf("%d", len(g.threads)).Style(s.FontSize(10), s.FontFeatures(components.TabularNums), s.TextColor(pal.TextMuted), s.SingleLine(true))
					})
				}
				ui.Dynamic(func() {
					// Sessions in one worktree share the same changes.
					for _, th := range g.threads {
						trackRev(&th.filesRev)
						added, deleted := th.diffStats()
						if added == 0 && deleted == 0 {
							continue
						}
						ui.Textf("+%d", added).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(10), s.FontFeatures(components.TabularNums), s.TextColor(pal.Success), s.SingleLine(true))
						if deleted > 0 {
							ui.Textf("-%d", deleted).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(10), s.FontFeatures(components.TabularNums), s.TextColor(pal.Danger), s.SingleLine(true))
						}
						break
					}
				})
				// Main repository checkouts must never show a destructive Delete Worktree button.
				if !g.isMainRepo && !wtMissing {
					action := func(key, label string, icon *ui.SVG, click func()) {
						btn := ui.ButtonBase().Key(key+g.key).Label(label).Style(
							s.Width(18),
							s.Height(18),
							s.Radius(5),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Cursor(s.CursorPointer),
							s.Opacity(0),
							s.GroupHover(s.Opacity(1)),
							s.Hover(s.Opacity(1), s.Background(pal.SurfaceActive)),
							components.PressScale(0.9),
							ui.Animate(&ui.Transition{Animation: components.AnimFast, Colors: true, Opacity: true, Pose: true}),
						).OnClick(click)
						btn.Children(func() { ui.Icon(icon).Style(s.FontSize(10), s.TextColor(pal.TextMuted)) })
					}
					action("wt-rename-", a.tf("sidebar.renameWorktree", map[string]any{"branch": g.shortBranch}), icons.edit, func() {
						key := g.key
						a.RenameTab = RenameTabState{Open: true, Draft: g.shortBranch, Apply: func(name string) {
							if name == "" {
								delete(a.WorktreeNames, key)
								return
							}
							if a.WorktreeNames == nil {
								a.WorktreeNames = make(map[string]string)
							}
							a.WorktreeNames[key] = name
						}}
						a.markOverlays()
					})
					action("wt-del-", a.tf("sidebar.deleteWorktreeAction", map[string]any{"branch": g.shortBranch}), icons.trash, func() {
						a.requestDeleteWorktreeGroup(g)
						a.markOverlays()
					})
				}
				if !searching && len(g.threads) > 0 {
					labelKey := "sidebar.collapseWorktreeSessions"
					if cardCollapsed {
						labelKey = "sidebar.expandWorktreeSessions"
					}
					name := g.shortBranch
					if g.isMainRepo {
						name = g.repo.Name
					}
					label := a.tf(labelKey, map[string]any{"name": name})
					sidebarDisclosureButton(pal, "wt-disclosure-"+g.key, label, cardCollapsed, toggleSessions)
				}

				if wtMissing {
					return
				}
				addLabel := a.tf("sidebar.newSessionInWorktree", map[string]any{"branch": g.shortBranch})
				if g.isMainRepo {
					addLabel = a.tf("sidebar.newSessionInMainRepo", map[string]any{"name": g.repo.Name})
				}
				addBtn := ui.ButtonBase().Key("wt-add-"+g.key).
					Label(addLabel).
					Style(
						s.Width(18),
						s.Height(18),
						s.Radius(5),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.Opacity(0.45),
						s.GroupHover(s.Opacity(1)),
						s.Hover(s.Opacity(1), s.Background(pal.SurfaceActive)),
						components.PressScale(0.9),
						ui.Animate(&ui.Transition{Animation: components.AnimFast, Colors: true, Opacity: true, Pose: true}),
					).
					OnClick(func() {
						a.openNewSessionInWorktree(g)
					})
				addBtn.Children(func() {
					ui.Icon(icons.plus).Style(s.FontSize(10), s.TextColor(pal.TextMuted))
				})
			})
		})
	})
}

func (a *App) renderAggregateStatusIcon(pal components.Palette, threads []*Thread, name string, countBadge bool) {
	hasWaiting := false
	hasRunning := false
	for _, th := range threads {
		switch th.watchStatus() {
		case StatusWaiting:
			hasWaiting = true
		case StatusRunning:
			hasRunning = true
		}
	}
	if countBadge && hasWaiting {
		ui.Box().Style(s.Width(7), s.Height(7), s.Radius(components.RadiusPill), s.Background(pal.Warning))
	}
	if hasRunning {
		status := a.t("status.running")
		ui.Spinner().Label(name+" · "+status).Tooltip(status).Style(s.Width(11), s.Height(11), s.TextColor(pal.TextSecondary))
	} else if countBadge && !hasWaiting {
		ui.Icon(icons.check).Style(s.FontSize(11), s.TextColor(pal.Success))
	}
}

func shortModelTag(th *Thread) string {
	id := strings.ToLower(strings.TrimSpace(th.ModelID))
	if idx := strings.LastIndex(id, "::"); idx >= 0 && idx+2 < len(id) {
		id = id[idx+2:]
	}
	if idx := strings.LastIndex(id, "/"); idx >= 0 && idx+1 < len(id) {
		id = id[idx+1:]
	}
	switch {
	case id == "":
		if th.Provider == ProviderAntigravity {
			return "agy"
		}
		return string(th.Provider)
	case strings.Contains(id, "neon"):
		return "neon"
	case strings.Contains(id, "carbon"):
		return "carbon"
	case strings.Contains(id, "hydrogen"):
		return "hydro"
	case strings.Contains(id, "opus"):
		return "opus"
	case strings.Contains(id, "sonnet"):
		return "sonnet"
	case strings.Contains(id, "haiku"):
		return "haiku"
	case strings.HasPrefix(id, "gpt-"):
		parts := strings.Split(id, "-")
		if len(parts) >= 2 {
			return parts[0] + "-" + parts[1]
		}
		return truncateRunes(id, 8)
	default:
		return truncateRunes(id, 8)
	}
}

// sessionDisplayLabel avoids repeating the parent worktree branch name verbatim
// on untitled sessions, falling back to the agent/model label and suppressing
// redundant right-side model tags.
func sessionDisplayLabel(th *Thread, worktreeShortBranch string) (title, tag string) {
	if th == nil {
		return "", ""
	}
	rawTitle := strings.TrimSpace(th.displayTitle())
	shortB := strings.TrimSpace(worktreeShortBranch)
	fullB := strings.TrimSpace(th.Branch)
	tag = shortModelTag(th)

	isBranchDup := rawTitle == "" ||
		strings.EqualFold(rawTitle, shortB) ||
		strings.EqualFold(rawTitle, fullB)
	if th.CustomTitle != "" || !isBranchDup {
		return rawTitle, tag
	}

	title = strings.TrimSpace(th.ModelLabel)
	if title == "" {
		if th.Provider == "" {
			title = providerDisplayName(ProviderClaude)
		} else {
			title = providerDisplayName(th.Provider)
		}
	}
	if tag != "" && strings.Contains(strings.ToLower(title), strings.ToLower(tag)) {
		tag = ""
	}
	return title, tag
}

func latestSessionPR(th *Thread) *PRBadge {
	for _, msg := range slices.Backward(th.Messages) {
		if msg != nil && msg.CreatedPR != nil && msg.CreatedPR.Number != "" && msg.CreatedPR.URL != "" {
			return msg.CreatedPR
		}
	}
	return nil
}

func (a *App) renderSidebarPR(pal components.Palette, keyPrefix string, th *Thread, pr *PRBadge) {
	if pr == nil {
		return
	}
	ref := "#" + pr.Number
	ui.ButtonBase().Key(keyPrefix+"pr-"+th.ID).
		Label(a.tf("sidebar.openPullRequest", map[string]any{"pr": ref})).
		Style(
			s.Height(18),
			s.Padding(0, 4),
			s.Radius(5),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.NoShrink(true),
			s.Hover(s.Background(pal.SurfaceHover)),
			components.HoverTransition,
		).
		OnClick(func() { a.openExternalURL(pr.URL) }).
		Children(func() {
			ui.Text(ref).Style(s.FontSize(10), s.FontFeatures(components.TabularNums), s.TextColor(pal.Link), s.SingleLine(true))
		})
	ui.DynamicOn(func() string {
		a.sig.prRev.Get()
		return prStatusKey(a.prs.entries[pr.URL])
	}, func(key string) {
		a.renderPRStatus(pal, keyPrefix, th, pr, key)
	})
}

func (a *App) renderSessionRow(pal components.Palette, keyPrefix string, th *Thread, shared func() bool, worktreeShortBranch string, active, showQuickRemove, movable bool, dropTarget *MoveSessionTarget, dropHint string) {
	padV := float32(5)
	if a.CompactDensity {
		padV = 3
	}
	draggingSig := ui.NewSignal(false)
	dropOverSig := ui.NewSignal(false)
	type sessionLabel struct{ title, tag string }
	label := ui.NewMemo(func() sessionLabel {
		trackRev(&th.sessionRev)
		title, tag := sessionDisplayLabel(th, worktreeShortBranch)
		return sessionLabel{title, tag}
	})
	wrapAttrs := []s.Attr{
		s.Width(s.Fill),
		s.Padding(padV, 6),
		s.Radius(7),
		s.Gap(5),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.BorderWidth(1),
		s.Cursor(s.CursorPointer),
		components.HoverTransition,
	}
	if active {
		wrapAttrs = append(wrapAttrs,
			s.Background(pal.Surface),
			s.BorderColor(pal.BorderSubtle),
			s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: pal.ShadowSoft}),
		)
	} else {
		wrapAttrs = append(wrapAttrs,
			s.BorderColor(s.Transparent),
			s.Hover(s.Background(pal.SurfaceHover)),
		)
	}
	wrapAttrs = append(wrapAttrs, s.Dynamic(func() s.Attr {
		if draggingSig.Get() {
			return s.Of(
				s.Opacity(0.45),
				s.Background(pal.Surface),
				s.BorderColor(pal.BorderStrong),
				s.Shadow(s.BoxShadow{Y: 4, Blur: 14, Color: pal.ShadowSoft}),
			)
		}
		if dropOverSig.Get() {
			return s.Of(s.Background(pal.SurfaceActive), s.BorderColor(pal.BorderStrong))
		}
		return s.Attr{}
	}))
	rowLabel := func() string {
		displayTitle := label.Get().title
		if th.watchUnread() {
			return a.tf("sidebar.unreadSession", map[string]any{"title": displayTitle})
		}
		return displayTitle
	}
	// Keep OnClick on the outer ui.Row (without RoleButton) so the full pill card—
	// including vertical/horizontal padding and the trailing model tag—selects the
	// session while PR, pin and remove buttons handle their own clicks without bubbling.
	wrap := ui.Row().Key(keyPrefix + th.ID).Group().Label(rowLabel).Focusable().Style(wrapAttrs...).OnClick(func() {
		a.selectThread(th.ID)
		a.Sync()
		a.revealThreadQuestion(th, "")
	})
	if movable {
		wrap.Drag(sessionDragPayload{ThreadID: th.ID}).OnDragging(func(dragging bool) {
			draggingSig.Set(dragging)
			if dragging {
				a.closeSessionMenu()
			} else {
				a.cancelDragAutoExpand("")
				a.clearDragHoverHint("")
			}
		})
	}
	if dropTarget != nil {
		dt := *dropTarget
		wrap.OnDragOver(func(payload sessionDragPayload, over bool) {
			accept := over && a.canDropSessionOnTarget(payload, dt)
			dropOverSig.Set(accept)
			if accept && dropHint != "" {
				a.setDragHoverHint(dropHint)
			} else if dropHint != "" {
				a.clearDragHoverHint(dropHint)
			}
		}).OnDrop(func(payload sessionDragPayload, _ ui.Point) {
			dropOverSig.Set(false)
			a.cancelDragAutoExpand("")
			a.clearDragHoverHint("")
			if dragged := a.threadByID(payload.ThreadID); dragged != nil {
				a.moveThread(dragged, dt)
			}
		})
	}
	wrap.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 1 {
			a.openSessionMenu(th.ID, wrap.Bounds())
		}
	})
	wrap.Children(func() {
		ui.Row().Key(keyPrefix+"sel-"+th.ID).Style(
			s.Grow(1),
			s.MinWidth(0),
			s.Gap(6),
			s.Align(s.Center),
			s.Justify(s.Start),
		).Children(func() {
			ui.Dynamic(func() {
				status := th.watchStatus()
				unread := th.watchUnread()
				switch status {
				case StatusWaiting:
					ui.Box().Style(s.Width(6), s.Height(6), s.Radius(components.RadiusPill), s.Background(pal.Warning), s.NoShrink(true))
					if unread {
						ui.Box().Style(s.Width(8), s.Height(8), s.Radius(components.RadiusPill), s.Background(pal.Unread), s.NoShrink(true))
					}
				case StatusRunning:
					ui.Spinner().Style(s.Width(11), s.Height(11), s.TextColor(pal.TextMuted))
					if unread {
						ui.Box().Style(s.Width(8), s.Height(8), s.Radius(components.RadiusPill), s.Background(pal.Unread), s.NoShrink(true))
					}
				default:
					if unread {
						ui.Box().Style(s.Width(8), s.Height(8), s.Radius(components.RadiusPill), s.Background(pal.Unread), s.NoShrink(true))
					} else {
						ui.Icon(icons.check).Style(s.FontSize(10), s.TextColor(pal.Success))
					}
				}
			})
			renderProviderIcon(th.Provider, 13, pal)
			ui.Text(func() string { return label.Get().title }).Style(
				s.FontSize(12),
				s.Dynamic(func() s.Attr {
					if active || th.watchUnread() {
						return s.Of(s.FontWeight(components.WeightMedium), s.TextColor(pal.Text))
					}
					return s.Of(s.FontWeight(components.WeightRegular), s.TextColor(pal.TextSecondary))
				}),
				s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			)
		})

		ui.Row().Style(s.Gap(3), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			latestPR := ui.NewMemo(func() *PRBadge {
				a.sig.prRev.Get()
				trackRev(&th.sessionRev)
				if shared != nil && shared() {
					return nil
				}
				return a.currentPR(th)
			})
			ui.DynamicOn(latestPR.Get, func(pr *PRBadge) {
				a.renderSidebarPR(pal, keyPrefix, th, pr)
			})
			ui.Dynamic(func() {
				trackRev(&th.turnRev)
				_ = a.sig.chatRev.Get()
				if n := th.pendingAsyncQuestions(); n > 0 && th.watchStatus() != StatusWaiting {
					hint := a.tf("chat.pendingQuestions", map[string]any{"count": n})
					ui.Row().Label(hint).Tooltip(hint).Style(s.Gap(3), s.Align(s.Center), s.Padding(2, 6), s.Radius(components.RadiusPill), s.Background(pal.WarningBg)).Children(func() {
						ui.Icon(icons.listChecks).Style(s.FontSize(11), s.TextColor(pal.Warning))
						ui.Text(fmt.Sprint(n)).Style(s.FontSize(11), s.TextColor(pal.Warning))
					})
				}
			})
			ui.Show(func() bool { return th.watchStatus() == StatusWaiting }, func() {
				components.Badge(pal.WarningBg, pal.Warning, a.t("sidebar.badgeWaiting"))
			}, func() {
				// Give the title and PR link priority in a narrow sidebar.
				ui.Show(func() bool {
					trackRev(&th.turnRev)
					_ = a.sig.chatRev.Get()
					return th.pendingAsyncQuestions() == 0 && label.Get().tag != "" && (latestPR.Get() == nil || a.sig.sidebarWidth.Get() >= defaultSidebarWidth)
				}, func() {
					ui.Text(func() string { return label.Get().tag }).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(10), s.TextColor(pal.TextMuted), s.SingleLine(true))
				})
			})

			pinLabelKey := "sidebar.pinSession"
			pinCol := pal.TextMuted
			pinAttrs := []s.Attr{
				s.Width(18),
				s.Height(18),
				s.Radius(5),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				components.PressScale(0.9),
				ui.Animate(&ui.Transition{Animation: components.AnimFast, Colors: true, Opacity: true, Pose: true}),
			}
			if th.Pinned {
				pinLabelKey = "sidebar.unpinSession"
				pinCol = pal.TextSecondary
				pinAttrs = append(pinAttrs, s.Opacity(1), s.Hover(s.Background(pal.SurfaceHover)))
			} else {
				pinAttrs = append(pinAttrs, s.Opacity(0), s.GroupHover(s.Opacity(1)), s.Hover(s.Opacity(1), s.Background(pal.SurfaceHover)))
			}
			pinBtn := ui.ButtonBase().Key(keyPrefix + "pin-" + th.ID).
				Label(func() string { return a.tf(pinLabelKey, map[string]any{"title": label.Get().title}) }).
				Style(pinAttrs...).
				OnClick(func() {
					a.togglePinThread(th.ID)
				})
			pinBtn.Children(func() {
				ui.Icon(icons.pin).Style(s.FontSize(10), s.TextColor(pinCol))
			})

			if showQuickRemove {
				rmKey := keyPrefix + "rm-" + th.ID
				rmArmed := a.isConfirmArmed(rmKey)
				rmAttrs := []s.Attr{
					s.Radius(5),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
					components.PressScale(0.92),
					ui.Animate(&ui.Transition{Animation: components.AnimSpring, Colors: true, Opacity: true, Pose: true}),
				}
				if rmArmed {
					rmAttrs = append(rmAttrs, s.Padding(2, 6), s.Background(pal.Danger), s.Opacity(1))
				} else {
					rmAttrs = append(rmAttrs, s.Width(18), s.Height(18), s.Opacity(0), s.GroupHover(s.Opacity(1)), s.Hover(s.Opacity(1), s.Background(pal.SurfaceHover)))
				}
				rmBtn := ui.ButtonBase().Key(rmKey).
					Label(func() string { return a.tf("sidebar.removeSession", map[string]any{"title": label.Get().title}) }).
					Style(rmAttrs...).
					OnClick(func() {
						if rmArmed {
							a.clearConfirm(rmKey)
							a.deleteSessionOnly(th.ID)
							a.Sync()
						} else {
							a.armConfirm(rmKey)
						}
					})
				rmBtn.Children(func() {
					if rmArmed {
						ui.Text(a.t("common.confirmRemove")).Style(s.FontSize(10), s.FontWeight(components.WeightMedium), s.TextColor(pal.DangerText), s.SingleLine(true))
					} else {
						ui.Icon(icons.closeX).Style(s.FontSize(10), s.TextColor(pal.TextMuted))
					}
				})
			}
		})
	})
}
