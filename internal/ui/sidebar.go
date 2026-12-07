package coveui

import (
	"fmt"
	"path/filepath"
	"strings"

	"cove/internal/components"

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
	added          int
	deleted        int
	containsActive bool
}

func normalizeWorktreeKey(repoID, wtPath, branch string) string {
	p := strings.TrimSpace(wtPath)
	if p != "" {
		return repoID + "::" + filepath.Clean(expandHome(p))
	}
	return repoID + "::" + branch
}

func (a *App) groupThreadsByWorktree(repo Repo, threads []*Thread, activeThreadID string) []*worktreeGroup {
	byKey := map[string]*worktreeGroup{}
	var mainOrder []*worktreeGroup
	var wtOrder []*worktreeGroup
	for _, th := range threads {
		key := normalizeWorktreeKey(repo.ID, th.WorktreePath, th.Branch)
		if th.isMainRepo() {
			key = repo.ID + "::main::" + filepath.Clean(expandHome(th.WorktreePath))
		}
		g, ok := byKey[key]
		if !ok {
			add, del := th.diffStats()
			g = &worktreeGroup{
				key:          key,
				repo:         repo,
				branch:       th.Branch,
				shortBranch:  th.shortBranch(),
				baseBranch:   th.BaseBranch,
				worktreePath: th.WorktreePath,
				isMainRepo:   th.isMainRepo(),
				isDemo:       th.IsDemo,
				added:        add,
				deleted:      del,
			}
			byKey[key] = g
			if g.isMainRepo {
				mainOrder = append(mainOrder, g)
			} else {
				wtOrder = append(wtOrder, g)
			}
		}
		g.threads = append(g.threads, th)
		if g.added == 0 && g.deleted == 0 {
			g.added, g.deleted = th.diffStats()
		}
		if th.ID == activeThreadID {
			g.containsActive = true
		}
	}
	return append(mainOrder, wtOrder...)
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
}

func (a *App) renderSidebar(c *ui.Context, pal components.Palette) {
	curTab := a.activeTab()
	activeThreadID := ""
	if curTab != nil {
		activeThreadID = curTab.ThreadID
	}

	ui.Column(c.Key("sidebar-drawer")).Fill().Background(pal.Stage).Transition(components.SidePanelLeftTransition).Children(func() {
		// Unified Orca-style 40px top titlebar strip: sits flush beside the tab
		// bar hairline with macOS traffic lights on the left, Cove mark, sidebar
		// toggle, and Back/Forward thread navigation arrows on the right.
		bar := c.TitleBar()
		topH := max(float32(40), bar.Height)
		padL := float32(12)
		if bar.Left > 0 {
			padL = bar.Left + 8
		}
		ui.Row(c).
			Height(topH).
			Padding(0, 8, 0, padL).
			BorderWidth(0, 0, 1, 0).
			BorderColor(pal.BorderSubtle).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Gap(6).
			DragWindow().
			Shrink(0).
			Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					if bar.Left == 0 {
						ui.Image(c, icons.logo).Size(20, 20).Shrink(0)
					}
					ui.Text(c, "Cove").FontSize(13).FontWeight(600).TextColor(pal.Text).SingleLine()
					if components.IconButton(c, pal, a.t(c, "tab.toggleSidebarLabel"), icons.panelLeft, false) {
						a.SidebarHidden = true
					}
				})
				ui.Row(c).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
					canBack := a.canNavBack()
					backBtn := ui.ButtonBase(c.Key("nav-back")).
						Size(24, 24).
						Radius(6).
						Center().
						Cursor(ui.CursorPointer).
						Label(a.t(c, "sidebar.navBack"))
					if canBack && backBtn.Hovered() {
						backBtn.Background(pal.SurfaceHover)
					}
					backBtn.Transition(components.HoverTransition)
					if canBack {
						components.ApplyPressScale(backBtn, 0.92)
					}
					backOp := float32(0.32)
					if canBack {
						backOp = 1
					}
					components.ApplyHoverFade(backBtn, backOp)
					backBtn.Children(func() {
						ui.Icon(c, icons.arrowLeft).FontSize(12).TextColor(pal.TextMuted)
					})
					if canBack && backBtn.Clicked() {
						a.navBack()
					}

					canFwd := a.canNavForward()
					fwdBtn := ui.ButtonBase(c.Key("nav-forward")).
						Size(24, 24).
						Radius(6).
						Center().
						Cursor(ui.CursorPointer).
						Label(a.t(c, "sidebar.navForward"))
					if canFwd && fwdBtn.Hovered() {
						fwdBtn.Background(pal.SurfaceHover)
					}
					fwdBtn.Transition(components.HoverTransition)
					if canFwd {
						components.ApplyPressScale(fwdBtn, 0.92)
					}
					fwdOp := float32(0.32)
					if canFwd {
						fwdOp = 1
					}
					components.ApplyHoverFade(fwdBtn, fwdOp)
					fwdBtn.Children(func() {
						ui.Icon(c, icons.arrowRight).FontSize(12).TextColor(pal.TextMuted)
					})
					if canFwd && fwdBtn.Clicked() {
						a.navForward()
					}
				})
			})

		// Compact workspace actions (+ Repo / + New) + Search + Status Filter.
		ui.Column(c).Padding(10, 12, 12, 12).Gap(8).Shrink(0).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Children(func() {
				if components.GhostButton(c, pal, a.t(c, "sidebar.addRepo"), nil, pal.TextMuted, false) {
					a.addLocalRepoDialog(c)
				}
				if components.SecondaryButton(c, pal, a.t(c, "sidebar.new"), icons.plus) {
					a.openBlankTab(a.focusedPane())
				}
			})
			components.SearchInput(c, pal, &a.SearchQuery, a.t(c, "sidebar.searchPlaceholder"), icons.search)
			components.Segmented(c, pal, &a.StatusFilter, true,
				a.t(c, "sidebar.filterAll"),
				a.t(c, "sidebar.filterWaiting"),
				a.t(c, "sidebar.filterRunning"),
			)
		})

		// Quick Chats + Repo -> Worktree/Main -> Agent Sessions tree hierarchy.
		ui.Scroll(c).Grow(1).FillWidth().Padding(0, 10, 12, 10).Children(func() {
			ui.Column(c).FillWidth().Gap(12).Children(func() {
				q := strings.ToLower(strings.TrimSpace(a.SearchQuery))

				var quickThreads []*Thread
				for _, th := range a.Threads {
					if !th.isQuickChat() {
						continue
					}
					if a.StatusFilter == 1 && th.Status != StatusWaiting {
						continue
					}
					if a.StatusFilter == 2 && th.Status != StatusRunning {
						continue
					}
					if q != "" && !strings.Contains(strings.ToLower(th.Title), q) && !strings.Contains(strings.ToLower(th.ModelLabel), q) {
						continue
					}
					quickThreads = append(quickThreads, th)
				}
				if len(quickThreads) > 0 {
					a.renderQuickChatsSection(c, pal, quickThreads, activeThreadID, q)
				}

				if len(a.Repos) == 0 {
					if len(quickThreads) > 0 {
						return
					}
					// Keep the sidebar empty state lightweight; the main canvas displays the Add Repository CTA and Quick Chat composer.
					ui.Column(c).FillWidth().Padding(24, 12).Gap(4).AlignItems(ui.Center).Children(func() {
						ui.Text(c, a.t(c, "sidebar.emptyReposTitle")).FontSize(12).FontWeight(500).TextColor(pal.TextSecondary)
						ui.Text(c, a.t(c, "sidebar.emptyReposSubtitle")).FontSize(11).TextColor(pal.TextMuted)
					})
					return
				}
				var removeRepoID string
				var refreshRepo *Repo
				var newWorktreeRepo *Repo
				for _, repo := range a.Repos {
					repoCopy := repo
					var matched []*Thread
					for _, th := range a.Threads {
						if th.RepoID != repo.ID {
							continue
						}
						if a.StatusFilter == 1 && th.Status != StatusWaiting {
							continue
						}
						if a.StatusFilter == 2 && th.Status != StatusRunning {
							continue
						}
						if q != "" && !strings.Contains(strings.ToLower(th.Title), q) && !strings.Contains(strings.ToLower(th.Branch), q) {
							continue
						}
						matched = append(matched, th)
					}

					groups := a.groupThreadsByWorktree(repo, matched, activeThreadID)
					if a.RepoCollapsed == nil {
						a.RepoCollapsed = map[string]bool{}
					}
					repoCollapsed := q == "" && a.RepoCollapsed[repo.ID]

					ui.Column(c.Key(repo.ID)).FillWidth().Gap(3).Children(func() {
						repoHdr := ui.Row(c.Key("repo-hdr-"+repo.ID)).Padding(2, 4, 2, 2).Radius(7).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(4).Transition(components.HoverTransition)
						repoHovered := repoHdr.Hovered()
						if repoHovered {
							repoHdr.Background(pal.SurfaceHover)
						}
						repoHdr.Children(func() {
							toggleBtn := ui.ButtonBase(c.Key("toggle-repo-"+repo.ID)).
								Grow(1).
								MinWidth(0).
								Padding(3, 4).
								Radius(6).
								Gap(5).
								AlignItems(ui.Center).
								Justify(ui.Start).
								Cursor(ui.CursorPointer).
								Label(repo.Name)
							toggleBtn.Children(func() {
								components.AnimatedChevron(c, icons.chevronR, !repoCollapsed, 10, pal.TextMuted)
								ui.Icon(c, icons.folder).FontSize(12).TextColor(pal.TextMuted)
								ui.Text(c, repo.Name).FontSize(12).FontWeight(500).TextColor(pal.TextSecondary).SingleLine().Grow(1).MinWidth(0)
							})
							if toggleBtn.Clicked() {
								a.RepoCollapsed[repo.ID] = !a.RepoCollapsed[repo.ID]
							}
							ui.Row(c).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
								refBtn := ui.ButtonBase(c.Key("sync-repo-"+repo.ID)).
									Size(18, 18).
									Radius(5).
									Center().
									Cursor(ui.CursorPointer).
									Label(a.tf(c, "sidebar.syncRepo", map[string]any{"name": repo.Name})).
									Transition(components.HoverTransition)
								if refBtn.Hovered() {
									refBtn.Background(pal.SurfaceActive)
								}
								refOp := float32(0)
								if repoHovered || refBtn.Hovered() {
									refOp = 1
								}
								components.ApplyHoverFade(refBtn, refOp)
								components.ApplyPressScale(refBtn, 0.9)
								refBtn.Children(func() {
									ui.Icon(c, icons.refresh).FontSize(10).TextColor(pal.TextMuted)
								})
								if refBtn.Clicked() {
									refreshRepo = &repoCopy
								}

								rmKey := "rm-repo-" + repo.ID
								rmArmed := a.isConfirmArmed(c, rmKey)
								rmBtn := ui.ButtonBase(c.Key(rmKey)).
									Radius(5).
									Center().
									Cursor(ui.CursorPointer).
									Label(a.tf(c, "sidebar.removeRepo", map[string]any{"name": repo.Name})).
									Transition(components.StatusMorphTransition)
								if rmArmed {
									rmBtn.Padding(2, 6).Background(pal.Danger)
								} else {
									rmBtn.Size(18, 18)
									if rmBtn.Hovered() {
										rmBtn.Background(pal.SurfaceActive)
									}
								}
								rmOp := float32(0)
								if rmArmed || repoHovered || rmBtn.Hovered() {
									rmOp = 1
								}
								components.ApplyHoverFade(rmBtn, rmOp)
								components.ApplyPressScale(rmBtn, 0.92)
								rmBtn.Children(func() {
									if rmArmed {
										ui.Text(c, a.t(c, "common.confirmRemove")).FontSize(10).FontWeight(500).TextColor(ui.Hex("#FFFFFF")).SingleLine()
									} else {
										ui.Icon(c, icons.closeX).FontSize(10).TextColor(pal.TextMuted)
									}
								})
								if rmBtn.Clicked() {
									if rmArmed {
										a.clearConfirm(rmKey)
										removeRepoID = repo.ID
									} else {
										a.armConfirm(c, rmKey)
									}
								}

								addWtBtn := ui.ButtonBase(c.Key("add-wt-"+repo.ID)).
									Size(18, 18).
									Radius(5).
									Center().
									Cursor(ui.CursorPointer).
									Label(a.tf(c, "sidebar.newWorktreeInRepo", map[string]any{"name": repo.Name})).
									Transition(components.HoverTransition)
								if addWtBtn.Hovered() {
									addWtBtn.Background(pal.SurfaceActive)
								}
								components.ApplyPressScale(addWtBtn, 0.9)
								addWtBtn.Children(func() {
									ui.Icon(c, icons.plus).FontSize(11).TextColor(pal.TextMuted)
								})
								if addWtBtn.Clicked() {
									newWorktreeRepo = &repoCopy
								}

								ui.Text(c, fmt.Sprintf("%d", len(groups))).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.TextMuted).SingleLine().Padding(0, 2)
							})
						})

						if repoCollapsed {
							return
						}

						if len(groups) == 0 {
							emptyKey := "sidebar.noMatches"
							if q == "" && a.StatusFilter == 0 {
								emptyKey = "sidebar.emptyWorktrees"
							}
							ui.Text(c, a.t(c, emptyKey)).FontSize(12).TextColor(pal.TextMuted).Padding(6, 10)
							return
						}

						// Indent worktrees cleanly under their parent repository so Level 1 -> Level 2 is unmistakable.
						ui.Column(c.Key("repo-wts-"+repo.ID)).FillWidth().Padding(0, 0, 0, 10).Gap(4).Transition(components.DisclosureTransition).Children(func() {
							for _, grp := range groups {
								a.renderWorktreeGroup(c, pal, grp, activeThreadID)
							}
						})
					})
				}
				if newWorktreeRepo != nil {
					a.openNewWorktreeModal(*newWorktreeRepo)
				}
				if refreshRepo != nil {
					a.refreshRepoWorktrees(c, *refreshRepo)
				}
				if removeRepoID != "" {
					a.removeRepo(c, removeRepoID)
				}
			})
		})

		a.renderSidebarUpdatePill(c, pal)
		a.renderSidebarAgentUpdatePill(c, pal)

		// Footer: Live Hook port / runtime indicator + Settings gear.
		ui.Row(c).
			Padding(10, 12).
			BorderWidth(1, 0, 0, 0).
			BorderColor(pal.BorderSubtle).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Shrink(0).
			Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Size(6, 6).Radius(components.RadiusPill).Background(pal.Success)
					footLbl := "mygo · native"
					if port := a.hookPortLabel(); port != "" {
						footLbl = a.tf(c, "sidebar.hookLive", map[string]any{"port": port})
					}
					ui.Text(c, footLbl).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.TextMuted).SingleLine()
				})
				ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
					if a.Runner == nil {
						if components.GhostButton(c, pal, a.t(c, "sidebar.simulateHook"), nil, pal.TextMuted, false) {
							a.simulateBackgroundHook(c)
						}
					}
					if components.IconButton(c, pal, a.t(c, "settings.title"), icons.settings, a.ShowSettings) {
						a.OpenSettings()
					}
				})
			})
	})
}

func (a *App) renderQuickChatsSection(c *ui.Context, pal components.Palette, threads []*Thread, activeThreadID, query string) {
	if a.RepoCollapsed == nil {
		a.RepoCollapsed = map[string]bool{}
	}
	const quickKey = "__quick__"
	collapsed := query == "" && a.RepoCollapsed[quickKey]
	var removeSessionID string

	ui.Column(c.Key("sidebar-quick-chats")).FillWidth().Gap(3).Children(func() {
		hdr := ui.Row(c.Key("quick-hdr")).Padding(2, 4, 2, 2).Radius(7).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(4).Transition(components.HoverTransition)
		if hdr.Hovered() {
			hdr.Background(pal.SurfaceHover)
		}
		hdr.Children(func() {
			toggleBtn := ui.ButtonBase(c.Key("toggle-quick-chats")).
				Grow(1).
				MinWidth(0).
				Padding(3, 4).
				Radius(6).
				Gap(5).
				AlignItems(ui.Center).
				Justify(ui.Start).
				Cursor(ui.CursorPointer).
				Label(a.t(c, "sidebar.quickChats"))
			toggleBtn.Children(func() {
				components.AnimatedChevron(c, icons.chevronR, !collapsed, 10, pal.TextMuted)
				ui.Icon(c, icons.chatIcon).FontSize(12).TextColor(pal.TextMuted)
				ui.Text(c, a.t(c, "sidebar.quickChats")).FontSize(12).FontWeight(500).TextColor(pal.TextSecondary).SingleLine().Grow(1).MinWidth(0)
			})
			if toggleBtn.Clicked() {
				a.RepoCollapsed[quickKey] = !a.RepoCollapsed[quickKey]
			}

			ui.Row(c).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
				addBtn := ui.ButtonBase(c.Key("add-quick-chat")).
					Size(18, 18).
					Radius(5).
					Center().
					Cursor(ui.CursorPointer).
					Label(a.t(c, "sidebar.newQuickChat")).
					Transition(components.HoverTransition)
				if addBtn.Hovered() {
					addBtn.Background(pal.SurfaceActive)
				}
				components.ApplyPressScale(addBtn, 0.9)
				addBtn.Children(func() {
					ui.Icon(c, icons.plus).FontSize(11).TextColor(pal.TextMuted)
				})
				if addBtn.Clicked() {
					a.openBlankTabInMode(a.focusedPane(), NewSessionQuick)
				}
				ui.Text(c, fmt.Sprintf("%d", len(threads))).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.TextMuted).SingleLine().Padding(0, 2)
			})
		})

		if collapsed {
			return
		}
		ui.Column(c.Key("quick-chat-list")).FillWidth().Padding(0, 0, 0, 10).Gap(2).Transition(components.DisclosureTransition).Children(func() {
			for _, th := range threads {
				if a.renderSessionRow(c, pal, th, "", th.ID == activeThreadID, true) {
					removeSessionID = th.ID
				}
			}
		})
	})
	if removeSessionID != "" {
		a.deleteSessionOnly(c, removeSessionID)
	}
}

func (a *App) renderWorktreeGroup(c *ui.Context, pal components.Palette, g *worktreeGroup, activeThreadID string) {
	if a.WorktreeCardCollapsed == nil {
		a.WorktreeCardCollapsed = map[string]bool{}
	}
	cardCollapsed := strings.TrimSpace(a.SearchQuery) == "" && a.WorktreeCardCollapsed[g.key]

	box := ui.Column(c.Key("wt-" + g.key)).
		FillWidth().
		Gap(2)
	wtHovered := box.Hovered()

	var removeSessionID string
	box.Children(func() {
		// Level 2 — Worktree row: single left chevron + branch icon + short branch name,
		// with compact diff stats and hover-only actions (+ / trash) on the right.
		hdrRow := ui.Row(c.Key("wt-row-"+g.key)).
			FillWidth().
			Padding(3, 4, 3, 2).
			Radius(7).
			Gap(4).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Transition(components.HoverTransition)
		rowHovered := hdrRow.Hovered()
		if rowHovered {
			hdrRow.Background(pal.SurfaceHover)
		}
		hdrRow.Children(func() {
			foldLabel := a.tf(c, "sidebar.toggleWorktree", map[string]any{"branch": g.shortBranch})
			if g.isMainRepo {
				foldLabel = a.tf(c, "sidebar.toggleMainRepo", map[string]any{"name": g.repo.Name})
			}
			foldBtn := ui.ButtonBase(c.Key("wt-fold-"+g.key)).
				Size(18, 18).
				Radius(5).
				Center().
				Cursor(ui.CursorPointer).
				Shrink(0).
				Label(foldLabel).
				Transition(components.HoverTransition)
			if foldBtn.Hovered() {
				foldBtn.Background(pal.SurfaceActive)
			}
			components.ApplyPressScale(foldBtn, 0.9)
			foldBtn.Children(func() {
				components.AnimatedChevron(c, icons.chevronR, !cardCollapsed, 10, pal.TextMuted)
			})
			if foldBtn.Clicked() {
				a.WorktreeCardCollapsed[g.key] = !a.WorktreeCardCollapsed[g.key]
			}

			hdrBtn := ui.ButtonBase(c.Key("wt-hdr-"+g.key)).
				Grow(1).
				MinWidth(0).
				Padding(2, 2).
				Radius(6).
				Gap(5).
				AlignItems(ui.Center).
				Justify(ui.Start).
				Cursor(ui.CursorPointer).
				Label(g.shortBranch)
			hdrBtn.Children(func() {
				branchCol := pal.TextMuted
				nameCol := pal.TextSecondary
				nameWeight := 400
				if g.containsActive {
					branchCol = pal.Text
					nameCol = pal.Text
					nameWeight = 500
				}
				rowIcon := icons.branch
				if g.isMainRepo {
					rowIcon = icons.folder
				}
				ui.Icon(c, rowIcon).FontSize(12).TextColor(branchCol)
				ui.Text(c, g.shortBranch).
					FontSize(12).
					FontWeight(nameWeight).
					TextColor(nameCol).
					SingleLine().
					Grow(1).
					MinWidth(0)
				if g.isMainRepo {
					components.Badge(c, pal.SurfaceMuted, pal.TextMuted, a.t(c, "sidebar.mainRepoBadge"))
				}
			})
			if hdrBtn.Clicked() {
				if len(g.threads) > 0 {
					a.selectThread(g.threads[0].ID)
				}
			}

			ui.Row(c).Gap(3).AlignItems(ui.Center).Shrink(0).Children(func() {
				if cardCollapsed && len(g.threads) > 1 {
					ui.Row(c).Gap(3).AlignItems(ui.Center).Padding(1, 5).Radius(components.RadiusPill).Background(pal.SurfaceMuted).Children(func() {
						a.renderAggregateStatusIcon(c, pal, g.threads)
						ui.Text(c, fmt.Sprintf("%d", len(g.threads))).Font(pal.EffectiveMonoFont()).FontSize(10).TextColor(pal.TextMuted).SingleLine()
					})
				}
				if g.added > 0 || g.deleted > 0 {
					ui.Text(c, fmt.Sprintf("+%d", g.added)).Font(pal.EffectiveMonoFont()).FontSize(10).TextColor(pal.Success).SingleLine()
					if g.deleted > 0 {
						ui.Text(c, fmt.Sprintf("-%d", g.deleted)).Font(pal.EffectiveMonoFont()).FontSize(10).TextColor(pal.Danger).SingleLine()
					}
				}
				// Main repository checkouts must never show a destructive Delete Worktree button.
				if !g.isMainRepo {
					delBtn := ui.ButtonBase(c.Key("wt-del-"+g.key)).
						Size(18, 18).
						Radius(5).
						Center().
						Cursor(ui.CursorPointer).
						Label(a.tf(c, "sidebar.deleteWorktreeAction", map[string]any{"branch": g.shortBranch})).
						Transition(components.HoverTransition)
					if delBtn.Hovered() {
						delBtn.Background(pal.SurfaceActive)
					}
					delOp := float32(0)
					if wtHovered || rowHovered || delBtn.Hovered() {
						delOp = 1
					}
					components.ApplyHoverFade(delBtn, delOp)
					components.ApplyPressScale(delBtn, 0.9)
					delBtn.Children(func() {
						ui.Icon(c, icons.trash).FontSize(10).TextColor(pal.TextMuted)
					})
					if delBtn.Clicked() && len(g.threads) > 0 {
						a.requestDeleteWorktree(g.threads[0])
					}
				}

				addLabel := a.tf(c, "sidebar.newSessionInWorktree", map[string]any{"branch": g.shortBranch})
				if g.isMainRepo {
					addLabel = a.tf(c, "sidebar.newSessionInMainRepo", map[string]any{"name": g.repo.Name})
				}
				addBtn := ui.ButtonBase(c.Key("wt-add-"+g.key)).
					Size(18, 18).
					Radius(5).
					Center().
					Cursor(ui.CursorPointer).
					Label(addLabel).
					Transition(components.HoverTransition)
				if addBtn.Hovered() {
					addBtn.Background(pal.SurfaceActive)
				}
				addOp := float32(0.45)
				if wtHovered || rowHovered || addBtn.Hovered() {
					addOp = 1
				}
				components.ApplyHoverFade(addBtn, addOp)
				components.ApplyPressScale(addBtn, 0.9)
				addBtn.Children(func() {
					ui.Icon(c, icons.plus).FontSize(10).TextColor(pal.TextMuted)
				})
				if addBtn.Clicked() {
					a.openNewSessionInWorktree(g)
				}
			})
		})

		if cardCollapsed {
			return
		}

		// Level 3 — Agent sessions nested directly under the worktree chevron via a
		// 1px vertical guide rail (no secondary "N agents" collapse header).
		// Use an outer padded wrapper instead of FillWidth()+left Margin so active
		// session pills stay flush inside the sidebar's right boundary.
		railColor := pal.BorderSubtle
		if g.containsActive {
			railColor = pal.Border
		}
		ui.Box(c.Key("wt-children-wrap-"+g.key)).FillWidth().Padding(1, 0, 2, 10).Transition(components.DisclosureTransition).Children(func() {
			ui.Column(c.Key("wt-children-"+g.key)).
				FillWidth().
				Padding(1, 0, 1, 8).
				BorderWidth(0, 0, 0, 1).
				BorderColor(railColor).
				Gap(2).
				Children(func() {
					showQuickRemove := g.isMainRepo || len(g.threads) > 1
					for _, th := range g.threads {
						if a.renderSessionRow(c, pal, th, g.shortBranch, th.ID == activeThreadID, showQuickRemove) {
							removeSessionID = th.ID
						}
					}
				})
		})
	})
	if removeSessionID != "" {
		a.deleteSessionOnly(c, removeSessionID)
	}
}

func (a *App) renderAggregateStatusIcon(c *ui.Context, pal components.Palette, threads []*Thread) {
	hasWaiting := false
	hasRunning := false
	for _, th := range threads {
		if th.Status == StatusWaiting {
			hasWaiting = true
		} else if th.Status == StatusRunning {
			hasRunning = true
		}
	}
	switch {
	case hasWaiting:
		ui.Box(c).Size(7, 7).Radius(components.RadiusPill).Background(pal.Warning)
	case hasRunning:
		ui.Spinner(c).FontSize(11).TextColor(pal.TextMuted)
	default:
		ui.Icon(c, icons.check).FontSize(11).TextColor(pal.Success)
	}
}

func shortModelTag(th *Thread) string {
	id := strings.ToLower(strings.TrimSpace(th.ModelID))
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
	rawTitle := strings.TrimSpace(th.Title)
	shortB := strings.TrimSpace(worktreeShortBranch)
	fullB := strings.TrimSpace(th.Branch)
	tag = shortModelTag(th)

	isBranchDup := rawTitle == "" ||
		strings.EqualFold(rawTitle, shortB) ||
		strings.EqualFold(rawTitle, fullB)
	if !isBranchDup {
		return rawTitle, tag
	}

	title = strings.TrimSpace(th.ModelLabel)
	if title == "" {
		switch th.Provider {
		case ProviderAntigravity:
			title = "Antigravity"
		case ProviderCodex:
			title = "Codex"
		case ProviderOpenCode:
			title = "OpenCode"
		case ProviderHermes:
			title = "Hermes"
		default:
			title = "Claude"
		}
	}
	if tag != "" && strings.Contains(strings.ToLower(title), strings.ToLower(tag)) {
		tag = ""
	}
	return title, tag
}

func (a *App) renderSessionRow(c *ui.Context, pal components.Palette, th *Thread, worktreeShortBranch string, active, showQuickRemove bool) (wantRemove bool) {
	padV := float32(5)
	if a.CompactDensity {
		padV = 3
	}
	displayTitle, modelTag := sessionDisplayLabel(th, worktreeShortBranch)
	wrap := ui.Row(c.Key("sess-"+th.ID)).
		FillWidth().
		Padding(padV, 7).
		Radius(7).
		Gap(5).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween)
	rowHovered := wrap.Hovered()
	if active {
		wrap.Background(pal.Surface).
			Border(1, pal.BorderSubtle).
			Shadow(0, 1, 2, 0, pal.ShadowSoft)
	} else {
		wrap.Border(1, ui.Transparent)
		if rowHovered {
			wrap.Background(pal.SurfaceHover)
		}
	}
	wrap.Transition(components.HoverTransition)

	wrap.Children(func() {
		sel := ui.ButtonBase(c.Key("sess-sel-" + th.ID)).
			Grow(1).
			MinWidth(0).
			Gap(6).
			AlignItems(ui.Center).
			Justify(ui.Start).
			Cursor(ui.CursorPointer).
			Label(displayTitle)
		sel.Children(func() {
			switch th.Status {
			case StatusWaiting:
				ui.Box(c).Size(6, 6).Radius(components.RadiusPill).Background(pal.Warning).Shrink(0)
			case StatusRunning:
				ui.Spinner(c).FontSize(10).TextColor(pal.TextMuted)
			default:
				ui.Icon(c, icons.check).FontSize(10).TextColor(pal.Success)
			}
			renderProviderIcon(c, th.Provider, 13, pal)
			titleColor := pal.TextSecondary
			weight := 400
			if active {
				titleColor = pal.Text
				weight = 500
			}
			ui.Text(c, displayTitle).
				FontSize(12).
				FontWeight(weight).
				TextColor(titleColor).
				SingleLine().
				Grow(1).
				MinWidth(0)
		})
		if sel.Clicked() {
			a.selectThread(th.ID)
		}

		ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
			if th.Status == StatusWaiting {
				components.Badge(c, pal.WarningBg, pal.Warning, a.t(c, "sidebar.badgeWaiting"))
			} else if modelTag != "" {
				ui.Text(c, modelTag).
					Font(pal.EffectiveMonoFont()).
					FontSize(10).
					TextColor(pal.TextMuted).
					SingleLine()
			}
			if showQuickRemove {
				rmKey := "rm-sess-" + th.ID
				rmArmed := a.isConfirmArmed(c, rmKey)
				rmBtn := ui.ButtonBase(c.Key(rmKey)).
					Radius(5).
					Center().
					Cursor(ui.CursorPointer).
					Label(a.tf(c, "sidebar.removeSession", map[string]any{"title": displayTitle})).
					Transition(components.StatusMorphTransition)
				if rmArmed {
					rmBtn.Padding(2, 6).Background(pal.Danger)
				} else {
					rmBtn.Size(18, 18)
					if rmBtn.Hovered() {
						rmBtn.Background(pal.SurfaceHover)
					}
				}
				rmOp := float32(0)
				if rmArmed || rowHovered || rmBtn.Hovered() {
					rmOp = 1
				}
				components.ApplyHoverFade(rmBtn, rmOp)
				components.ApplyPressScale(rmBtn, 0.92)
				rmBtn.Children(func() {
					if rmArmed {
						ui.Text(c, a.t(c, "common.confirmRemove")).FontSize(10).FontWeight(500).TextColor(ui.Hex("#FFFFFF")).SingleLine()
					} else {
						ui.Icon(c, icons.closeX).FontSize(10).TextColor(pal.TextMuted)
					}
				})
				if rmBtn.Clicked() {
					if rmArmed {
						a.clearConfirm(rmKey)
						wantRemove = true
					} else {
						a.armConfirm(c, rmKey)
					}
				}
			}
		})
	})
	return wantRemove
}
