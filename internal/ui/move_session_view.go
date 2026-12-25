package coveui

import (
	"strings"

	"cove/internal/components"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) renderMoveSessionModal(pal components.Palette) {
	components.Modal(pal, a.sig.moveSessionOpen, 468, a.t("moveSession.title"), func() {
		submit := func() {
			a.MoveSession.BranchName = a.sig.moveSessionBranch.Peek()
			a.submitMoveSessionModal()
		}

		ui.Shortcut(ui.Cmd, ui.KeyEnter, submit)

		// Source summary + destination project / Chats selector + mode switcher.
		ui.Dynamic(func() {
			a.sig.overlayRev.Get()
			th := a.threadByID(a.MoveSession.ThreadID)
			if th == nil {
				return
			}

			// Source session summary bar.
			curLoc := a.t("chat.quickChatPill")
			if !th.isQuickChat() {
				if r := a.repoByID(th.RepoID); r != nil {
					if th.isMainRepo() {
						curLoc = r.Name
					} else {
						curLoc = r.Name + " · " + a.worktreeDisplayName(*r, th)
					}
				} else if br := th.shortBranch(); br != "" {
					curLoc = br
				}
			}
			ui.Row().Style(s.Width(s.Fill), s.Gap(7), s.Align(s.Center)).Children(func() {
				renderProviderIcon(th.Provider, 14, pal)
				ui.Text(th.displayTitle()).Style(
					s.Grow(1), s.MinWidth(0), s.FontSize(12), s.FontWeight(components.WeightMedium),
					s.TextColor(pal.Text), s.SingleLine(true),
				)
				components.Badge(pal.SurfaceMuted, pal.TextMuted, curLoc)
			})
		})

		// Destination filter search input (shown when >4 repos exist; retained outside
		// Dynamic so typing never drops focus or caret).
		ui.Watch(a.sig.moveSessionDestSearch.Get, func(q, prev string) {
			if q == prev || !a.MoveSession.Open {
				return
			}
			trimmed := strings.ToLower(strings.TrimSpace(q))
			if trimmed == "" {
				return
			}
			th := a.threadByID(a.MoveSession.ThreadID)
			chatsLabel := strings.ToLower(a.t("sidebar.sectionChats"))
			if a.MoveSession.TargetQuick {
				if strings.Contains(chatsLabel, trimmed) || strings.Contains("quick chats", trimmed) {
					return
				}
			} else if cur := a.repoByID(a.MoveSession.RepoID); cur != nil {
				if strings.Contains(strings.ToLower(cur.Name), trimmed) || strings.Contains(strings.ToLower(cur.Path), trimmed) {
					return
				}
			}
			for i := range a.Repos {
				r := a.Repos[i]
				if strings.Contains(strings.ToLower(r.Name), trimmed) || strings.Contains(strings.ToLower(r.Path), trimmed) {
					a.selectMoveModalRepo(&a.MoveSession, r, th)
					a.markOverlays()
					return
				}
			}
			if strings.Contains(chatsLabel, trimmed) || strings.Contains("quick chats", trimmed) {
				a.MoveSession.TargetQuick = true
				a.MoveSession.BranchDropOpen = false
				a.markOverlays()
			}
		})
		ui.Show(func() bool {
			a.sig.overlayRev.Get()
			return len(a.Repos) > 4
		}, func() {
			components.SearchInput(pal, a.sig.moveSessionDestSearch, a.t("moveSession.searchPlaceholder"), icons.search)
		})

		// Destination project / Quick Chat list + mode switcher.
		ui.Dynamic(func() {
			a.sig.overlayRev.Get()
			th := a.threadByID(a.MoveSession.ThreadID)
			if th == nil {
				return
			}
			destQ := strings.ToLower(strings.TrimSpace(a.sig.moveSessionDestSearch.Get()))

			// Destination project / Quick Chat list.
			ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
				ui.Text(a.t("moveSession.destinationLabel")).Style(
					s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextMuted),
				)
				ui.ScrollView().Key("move-dest-list").Style(
					s.Width(s.Fill), s.MaxHeight(168), s.Gap(4),
				).Children(func() {
					shownCount := 0
					for i := range a.Repos {
						repo := a.Repos[i]
						if destQ != "" &&
							!strings.Contains(strings.ToLower(repo.Name), destQ) &&
							!strings.Contains(strings.ToLower(repo.Path), destQ) {
							continue
						}
						shownCount++
						selected := !a.MoveSession.TargetQuick && a.MoveSession.RepoID == repo.ID
						isCurrentRepo := !th.isQuickChat() && th.RepoID == repo.ID
						rowAttrs := []s.Attr{
							s.Width(s.Fill),
							s.Padding(7, 10),
							s.Radius(components.RadiusControl),
							s.BorderWidth(1),
							s.Gap(8),
							s.Align(s.Center),
							s.Justify(s.SpaceBetween),
							s.Cursor(s.CursorPointer),
							components.HoverTransition,
						}
						if selected {
							rowAttrs = append(rowAttrs, s.Background(pal.SurfaceMuted), s.BorderColor(pal.BorderStrong))
						} else {
							rowAttrs = append(rowAttrs, s.Background(pal.Surface), s.BorderColor(pal.Border), s.Hover(s.Background(pal.SurfaceHover)))
						}
						ui.ButtonBase().Key("move-dest-repo-" + repo.ID).Label(repo.Name).Style(rowAttrs...).OnClick(func() {
							a.selectMoveModalRepo(&a.MoveSession, repo, th)
							a.markOverlays()
						}).Children(func() {
							ui.Row().Style(s.Gap(7), s.Align(s.Center), s.Grow(1), s.MinWidth(0)).Children(func() {
								a.renderRepoAvatar(repo, pal.TextSecondary)
								ui.Text(repo.Name).Style(
									s.FontSize(12), s.FontWeight(components.WeightMedium),
									s.TextColor(pal.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
								)
							})
							ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
								if isCurrentRepo {
									components.Badge(pal.Surface, pal.TextMuted, a.t("moveSession.currentBadge"))
								}
								if selected {
									ui.Icon(icons.check).Style(s.FontSize(12), s.TextColor(pal.Text))
								}
							})
						})
					}

					// Quick Chat ("Chats") option.
					chatsLabel := a.t("sidebar.sectionChats")
					if destQ == "" || strings.Contains(strings.ToLower(chatsLabel), destQ) || strings.Contains("quick chats", destQ) {
						shownCount++
						quickSelected := a.MoveSession.TargetQuick
						quickAttrs := []s.Attr{
							s.Width(s.Fill),
							s.Padding(7, 10),
							s.Radius(components.RadiusControl),
							s.BorderWidth(1),
							s.Gap(8),
							s.Align(s.Center),
							s.Justify(s.SpaceBetween),
							s.Cursor(s.CursorPointer),
							components.HoverTransition,
						}
						if quickSelected {
							quickAttrs = append(quickAttrs, s.Background(pal.SurfaceMuted), s.BorderColor(pal.BorderStrong))
						} else {
							quickAttrs = append(quickAttrs, s.Background(pal.Surface), s.BorderColor(pal.Border), s.Hover(s.Background(pal.SurfaceHover)))
						}
						ui.ButtonBase().Key("move-dest-quick").Label(chatsLabel).Style(quickAttrs...).OnClick(func() {
							a.MoveSession.TargetQuick = true
							a.MoveSession.BranchDropOpen = false
							a.markOverlays()
						}).Children(func() {
							ui.Row().Style(s.Gap(7), s.Align(s.Center), s.Grow(1), s.MinWidth(0)).Children(func() {
								ui.Icon(icons.chatIcon).Style(s.FontSize(13), s.TextColor(pal.TextSecondary), s.NoShrink(true))
								ui.Text(chatsLabel).Style(
									s.FontSize(12), s.FontWeight(components.WeightMedium),
									s.TextColor(pal.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
								)
							})
							ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
								if th.isQuickChat() {
									components.Badge(pal.Surface, pal.TextMuted, a.t("moveSession.currentBadge"))
								}
								if quickSelected {
									ui.Icon(icons.check).Style(s.FontSize(12), s.TextColor(pal.Text))
								}
							})
						})
					}
					if shownCount == 0 {
						ui.Text(a.t("sidebar.noMatches")).Style(s.FontSize(11.5), s.TextColor(pal.TextMuted), s.Padding(6, 4))
					}
				})
			})

			// Target mode switcher for Git / multi-repo targets.
			if !a.MoveSession.TargetQuick {
				if repo := a.repoByID(a.MoveSession.RepoID); repo != nil && repo.supportsWorktrees() {
					existing := a.existingWorktreesForRepo(repo.ID)
					hasExisting := len(existing) > 0
					if !hasExisting && a.MoveSession.TargetMode == MoveTargetExistingWorktree {
						a.MoveSession.TargetMode = MoveTargetMainRepo
					}

					var segModes []MoveSessionTargetKind
					var segLabels []string
					segModes = append(segModes, MoveTargetMainRepo)
					segLabels = append(segLabels, a.t("newWorktree.modeMainRepo"))
					if hasExisting {
						segModes = append(segModes, MoveTargetExistingWorktree)
						segLabels = append(segLabels, a.t("moveSession.modeExistingWorktree"))
					}
					segModes = append(segModes, MoveTargetNewWorktree)
					segLabels = append(segLabels, a.t("newWorktree.modeWorktree"))

					curIdx := 0
					for idx, m := range segModes {
						if m == a.MoveSession.TargetMode {
							curIdx = idx
							break
						}
					}
					modeSig := ui.NewSignal(curIdx)
					ui.Watch(modeSig.Get, func(idx, _ int) {
						if idx >= 0 && idx < len(segModes) && segModes[idx] != a.MoveSession.TargetMode {
							a.MoveSession.TargetMode = segModes[idx]
							if a.MoveSession.TargetMode != MoveTargetNewWorktree {
								a.MoveSession.BranchDropOpen = false
							}
							if a.MoveSession.TargetMode == MoveTargetExistingWorktree && a.MoveSession.WorktreeKey == "" && len(existing) > 0 {
								a.MoveSession.WorktreeKey = normalizeWorktreeKey(existing[0].RepoID, existing[0].WorktreePath, existing[0].Branch)
							}
							a.markOverlays()
						}
					})
					ui.Box().Key("ms-target-mode-" + repo.ID).Style(s.Width(s.Fill)).Children(func() {
						components.Segmented(pal, modeSig, true, segLabels...)
					})
				}
			}
		})

		// New worktree branch input (retained while modal is open in New Worktree mode
		// so typing never resets focus or IME composition).
		ui.Show(func() bool {
			a.sig.overlayRev.Get()
			if a.MoveSession.TargetQuick || a.MoveSession.TargetMode != MoveTargetNewWorktree {
				return false
			}
			repo := a.repoByID(a.MoveSession.RepoID)
			return repo != nil && repo.supportsWorktrees()
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
				ui.Text(a.t("newWorktree.branchLabel")).Style(
					s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextMuted),
				)
				components.TextField(pal, "move-session-branch-input", a.sig.moveSessionBranch, a.t("newWorktree.branchPlaceholder")).
					OnSubmit(submit).
					AutoFocus()
			})
		})

		// Mode-specific details, context note, and footer buttons.
		ui.Dynamic(func() {
			a.sig.overlayRev.Get()
			th := a.threadByID(a.MoveSession.ThreadID)
			if th == nil {
				return
			}

			if a.MoveSession.TargetQuick {
				components.Inset(pal).Style(s.Width(s.Fill), s.Padding(10, 12)).Children(func() {
					ui.Text(a.t("moveSession.quickChatHint")).Style(s.FontSize(11.5), s.TextColor(pal.TextSecondary))
				})
			} else if repo := a.repoByID(a.MoveSession.RepoID); repo != nil {
				if !repo.supportsWorktrees() || a.MoveSession.TargetMode == MoveTargetMainRepo {
					components.Inset(pal).Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(5)).Children(func() {
						ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Icon(icons.folder).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
							ui.Text(repo.Path).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(11), s.TextColor(pal.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
						})
						var hintText string
						switch {
						case repo.isMultiRepo():
							hintText = a.tf("newWorktree.multiRepoHint", map[string]any{"count": len(repo.SubRepos)})
						case repo.NonGit:
							hintText = a.t("newWorktree.folderHint")
						default:
							if br := repo.mainDirBranch(); br != "" {
								hintText = a.tf("newWorktree.mainDirHint", map[string]any{"branch": br})
							} else {
								hintText = a.t("newWorktree.mainDirNoBranchHint")
							}
						}
						ui.Text(hintText).Style(s.FontSize(11.5), s.TextColor(pal.TextSecondary))
					})
				} else if a.MoveSession.TargetMode == MoveTargetExistingWorktree {
					opts := a.existingWorktreesForRepo(repo.ID)
					ui.ScrollView().Key("ms-existing-wt-list").Style(s.Width(s.Fill), s.MaxHeight(120), s.Gap(4)).Children(func() {
						for _, opt := range opts {
							o := opt
							key := normalizeWorktreeKey(o.RepoID, o.WorktreePath, o.Branch)
							selected := a.MoveSession.WorktreeKey == key
							isCurrentWT := th.isWorktree() && th.RepoID == o.RepoID &&
								normalizeWorktreeKey(th.RepoID, th.WorktreePath, th.Branch) == key
							rowAttrs := []s.Attr{
								s.Width(s.Fill),
								s.Padding(7, 10),
								s.Radius(components.RadiusControl),
								s.BorderWidth(1),
								s.Gap(8),
								s.Align(s.Center),
								s.Justify(s.SpaceBetween),
								s.Cursor(s.CursorPointer),
								components.HoverTransition,
							}
							if selected {
								rowAttrs = append(rowAttrs, s.Background(pal.SurfaceMuted), s.BorderColor(pal.BorderStrong))
							} else {
								rowAttrs = append(rowAttrs, s.Background(pal.Surface), s.BorderColor(pal.Border), s.Hover(s.Background(pal.SurfaceHover)))
							}
							ui.ButtonBase().Key("ms-wt-" + key).Label(o.ShortBranch).Style(rowAttrs...).OnClick(func() {
								a.MoveSession.WorktreeKey = key
								a.markOverlays()
							}).Children(func() {
								ui.Row().Style(s.Gap(7), s.Align(s.Center), s.Grow(1), s.MinWidth(0)).Children(func() {
									ui.Icon(icons.branch).Style(s.FontSize(12), s.TextColor(pal.TextMuted), s.NoShrink(true))
									ui.Text(o.ShortBranch).Style(
										s.Font(pal.EffectiveMonoFont()), s.FontSize(12), s.FontWeight(components.WeightMedium),
										s.TextColor(pal.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
									)
								})
								ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
									if isCurrentWT {
										components.Badge(pal.Surface, pal.TextMuted, a.t("moveSession.currentBadge"))
									}
									if selected {
										ui.Icon(icons.check).Style(s.FontSize(12), s.TextColor(pal.Text))
									}
								})
							})
						}
					})
				} else if repo.isMultiRepo() {
					components.Inset(pal).Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(5)).Children(func() {
						ui.Text(a.tf("newWorktree.multiRepoWorktreeHint", map[string]any{"count": len(repo.SubRepos)})).
							Style(s.FontSize(11.5), s.TextColor(pal.TextSecondary))
					})
				} else {
					branches := a.repoBranches(*repo)
					if a.MoveSession.BaseBranch == "" && len(branches) > 0 {
						a.MoveSession.BaseBranch = branches[0]
					}
					ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
						ui.Text(a.t("newWorktree.baseBranchLabel")).Style(
							s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextMuted),
						)
						brAttrs := []s.Attr{
							s.Width(s.Fill),
							s.Padding(8, 11),
							s.Radius(components.RadiusControl),
							s.Background(pal.Surface),
							s.BorderWidth(1),
							s.Justify(s.SpaceBetween),
							s.Align(s.Center),
							s.Gap(8),
							s.Cursor(s.CursorPointer),
							components.HoverTransition,
						}
						if a.MoveSession.BranchDropOpen {
							brAttrs = append(brAttrs, s.BorderColor(pal.BorderStrong))
						} else {
							brAttrs = append(brAttrs, s.BorderColor(pal.Border), s.Hover(s.Background(pal.SurfaceHover)))
						}
						var brTrig ui.Element
						brTrig = ui.ButtonBase().Key("ms-branch-trig").
							Label(a.t("newWorktree.baseBranchLabel") + " " + a.MoveSession.BaseBranch).
							Style(brAttrs...).
							OnClick(func() {
								if b := brTrig.Bounds(); b.W > 0 {
									a.MoveSession.BranchAnchor = b
								}
								a.MoveSession.BranchDropOpen = !a.MoveSession.BranchDropOpen
								a.markOverlays()
							})
						brTrig.Children(func() {
							ui.Row().Style(s.Gap(7), s.Align(s.Center), s.Grow(1), s.MinWidth(0)).Children(func() {
								ui.Icon(icons.branch).Style(s.FontSize(12), s.TextColor(pal.TextMuted), s.NoShrink(true))
								ui.Text(a.MoveSession.BaseBranch).Style(
									s.Font(pal.EffectiveMonoFont()), s.FontSize(12), s.FontWeight(components.WeightMedium),
									s.TextColor(pal.Text), s.SingleLine(true), s.MinWidth(0),
								)
							})
							ui.Icon(icons.chevronD).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
						})
					})
				}
			}

			target, valid := a.resolveMoveModalTarget()
			canSubmit := valid && !isSameMoveTarget(th, target) && a.canMoveThread(th)

			if len(th.Messages) > 0 && canSubmit {
				ui.Text(a.t("moveSession.contextNote")).Style(
					s.Width(s.Fill), s.FontSize(11.5), s.TextColor(pal.TextMuted),
				)
			}

			ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.Padding(4, 0, 0, 0)).Children(func() {
				components.SecondaryButton(pal, a.t("rename.cancel"), nil).Key("move-session-cancel").OnClick(func() {
					a.MoveSession.Open = false
					a.MoveSession.BranchDropOpen = false
					a.markOverlays()
				})
				components.PrimaryButton(pal, a.t("moveSession.confirm"), nil).Key("move-session-submit").Disabled(!canSubmit).OnClick(submit)
			})
		})
	})

	// Floating base-branch dropdown above the modal DialogBase focus scope.
	ui.Show(func() bool {
		a.sig.overlayRev.Get()
		return a.sig.moveSessionOpen.Get() && a.MoveSession.BranchDropOpen
	}, func() {
		ui.Dynamic(func() {
			a.sig.overlayRev.Get()
			repo := a.repoByID(a.MoveSession.RepoID)
			if repo == nil {
				return
			}
			winBounds := a.currentWinBounds()
			dismiss := func() {
				a.MoveSession.BranchDropOpen = false
				a.MoveSession.BranchSearch = ""
				a.markOverlays()
			}
			ui.Overlay(func() {
				popLayer := ui.Box().Key("ms-pop-modal").Modal().
					OverlayShortcut(0, ui.KeyEscape, dismiss).
					Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(s.Fill), s.Height(s.Fill), s.ZIndex(110))
				popLayer.Children(func() {
					components.MenuBackdrop("ms-pop-backdrop", 110, dismiss).Label("Dismiss picker")
					branches := a.repoBranches(*repo)
					anchor := a.MoveSession.BranchAnchor
					cardW := max(anchor.W, float32(428))
					const estH float32 = 210
					px, py := components.ClampPosition(anchor.X, anchor.Y+anchor.H+6, cardW, estH, 12, winBounds)
					ui.Column().Key("ms-branch-drop").Style(
						s.Position(s.Absolute),
						s.Left(px),
						s.Top(py),
						s.Width(cardW),
						s.Radius(12),
						s.Background(pal.Surface),
						s.BorderWidth(1),
						s.BorderColor(pal.BorderStrong),
						s.Shadow(s.BoxShadow{X: 0, Y: 18, Blur: 44, Spread: 0, Color: pal.ShadowThumb}),
						s.ZIndex(111),
						s.Overflow(s.Clip),
					).Children(func() {
						ui.Row().Style(
							s.Width(s.Fill),
							s.Padding(8, 10),
							s.Gap(7),
							s.BorderColor(pal.BorderSubtle),
							s.Align(s.Center),
							s.BorderWidth(0, 0, 1, 0),
						).Children(func() {
							ui.Icon(icons.search).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
							searchLbl := a.t("newWorktree.searchBranch")
							ui.TextInputBase(a.sig.moveSessionBranchSearch).
								Placeholder(searchLbl).
								OnSubmit(func() {
									q := strings.ToLower(strings.TrimSpace(a.sig.moveSessionBranchSearch.Peek()))
									for _, br := range branches {
										if q == "" || strings.Contains(strings.ToLower(br), q) {
											a.MoveSession.BaseBranch = br
											dismiss()
											return
										}
									}
								}).
								AutoFocus().
								Key("ms-branch-search").
								Label(searchLbl).
								Style(
									s.Grow(1), s.MinWidth(0),
									s.FontSize(12), s.TextColor(pal.Text),
									s.PlaceholderColor(pal.TextMuted),
								)
						})

						ui.ScrollView().Key("ms-branch-scroll").Style(s.Width(s.Fill), s.MaxHeight(168), s.Padding(4), s.Gap(2)).Children(func() {
							ui.Dynamic(func() {
								q := strings.ToLower(strings.TrimSpace(a.sig.moveSessionBranchSearch.Get()))
								shown := 0
								for _, br := range branches {
									if q != "" && !strings.Contains(strings.ToLower(br), q) {
										continue
									}
									shown++
									branch := br
									active := branch == a.MoveSession.BaseBranch
									rowAttrs := []s.Attr{
										s.Width(s.Fill),
										s.Padding(7, 10),
										s.Radius(8),
										s.Gap(8),
										s.Align(s.Center),
										s.Justify(s.SpaceBetween),
										s.Cursor(s.CursorPointer),
										components.HoverTransition,
									}
									if active {
										rowAttrs = append(rowAttrs, s.Background(pal.SurfaceMuted))
									} else {
										rowAttrs = append(rowAttrs, s.Hover(s.Background(pal.SurfaceHover)))
									}
									ui.ButtonBase().Key("ms-br-" + branch).Label(branch).Style(rowAttrs...).OnClick(func() {
										a.MoveSession.BaseBranch = branch
										dismiss()
									}).Children(func() {
										ui.Text(branch).Style(
											s.Font(pal.EffectiveMonoFont()), s.FontSize(12),
											s.TextColor(pal.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
										)
										if active {
											ui.Icon(icons.check).Style(s.FontSize(12), s.TextColor(pal.Text))
										}
									})
								}
								if shown == 0 {
									ui.Text(a.t("sidebar.noMatches")).Style(s.FontSize(11.5), s.TextColor(pal.TextMuted), s.Padding(8, 10))
								}
							})
						})
					})
				})
			})
		})
	})
}
