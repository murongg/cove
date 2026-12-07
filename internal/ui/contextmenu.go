package coveui

import (
	"strings"

	"cove/internal/agent"
	"cove/internal/components"
	"cove/internal/i18n"

	"github.com/egoist/mygo/ui"
)

// LangPickerState tracks the floating multi-language selector popover shared by
// the top-bar language trigger and Settings -> General -> Language.
type LangPickerState struct {
	Open   bool
	Anchor ui.Rect
}

const (
	tabMenuWidth    float32 = 268
	tabSubmenuWidth float32 = 148
	tabMenuEstH     float32 = 308
)

// renderTabContextMenu draws the floating tab right-click menu, its optional
// 4-direction split submenu, and the inline rename modal above the workspace.
func (a *App) renderTabContextMenu(c *ui.Context, pal components.Palette, winBounds ui.Rect) {
	if a.TabMenu.Open {
		a.renderTabMenuOverlay(c, pal, winBounds)
	}
	if a.RenameTab.Open {
		a.renderRenameModal(c, pal)
	}
	if a.ConfirmDelete.Open {
		a.renderConfirmDeleteModal(c, pal)
	}
	if a.CommitModal.Open {
		a.renderCommitModal(c, pal)
	}
	if a.NewWorktree.Open {
		a.renderNewWorktreeModal(c, pal, winBounds)
	}
}

func (a *App) renderTabMenuOverlay(c *ui.Context, pal components.Palette, winBounds ui.Rect) {
	pane, tabIdx, tab := a.findPaneAndTab(a.TabMenu.PaneID, a.TabMenu.TabID)
	if pane == nil || tab == nil {
		a.closeTabContextMenu()
		return
	}
	if c.Shortcut(0, ui.KeyEscape) {
		a.closeTabContextMenu()
		return
	}

	locale := a.lang(c)
	menuX, menuY := components.ClampPosition(a.TabMenu.X, a.TabMenu.Y, tabMenuWidth, tabMenuEstH, 12, winBounds)

	if components.MenuBackdrop(c, "tab-menu-backdrop", 90) {
		a.closeTabContextMenu()
		return
	}

	hideSub := func() { a.TabMenu.ShowSplitSubmenu = false }

	components.MenuCard(c, pal, "tab-menu-card", menuX, menuY, tabMenuWidth, 100).Children(func() {
		components.MenuSubmenuTrigger(c, pal, "menu-split", icons.split, icons.chevronR, a.t(c, "menu.moveToSplit"), &a.TabMenu.ShowSplitSubmenu)

		components.MenuDivider(c, pal)

		pinLabel := a.t(c, "menu.pin")
		if tab.Pinned {
			pinLabel = a.t(c, "menu.unpin")
		}
		if components.MenuItem(c, pal, "menu-pin", icons.pin, pinLabel, "", hideSub) {
			a.togglePinTab(pane, tabIdx)
			a.closeTabContextMenu()
		}

		if components.MenuItem(c, pal, "menu-copy-id", icons.copyIcon, a.t(c, "menu.copyID"), "", hideSub) {
			copyVal := tab.ID
			if tab.ThreadID != "" {
				copyVal = tab.ThreadID
			}
			c.WriteClipboard(copyVal)
			a.closeTabContextMenu()
			c.Toast(a.tf(c, "toast.copiedID", map[string]any{"id": copyVal}))
		}

		components.MenuDivider(c, pal)

		if components.MenuItem(c, pal, "menu-close", icons.closeX, a.t(c, "menu.close"), "⌘W", hideSub) {
			a.closeTab(pane, tabIdx)
			a.closeTabContextMenu()
		}

		if components.MenuItem(c, pal, "menu-close-others", icons.closeOthers, a.t(c, "menu.closeOthers"), "", hideSub) {
			a.closeOtherTabs(pane, tabIdx)
			a.closeTabContextMenu()
		}

		components.MenuDivider(c, pal)

		if components.MenuItem(c, pal, "menu-rename", icons.edit, a.t(c, "menu.rename"), "⌘R", hideSub) {
			a.startRenameTab(locale, pane, tab)
		}

		if picked := components.ColorSwatches(c, pal, a.t(c, "menu.tabColor"), localizedTabColors(locale), tab.ColorIdx, icons.noColor); picked >= 0 {
			tab.ColorIdx = picked
			a.closeTabContextMenu()
		}
	})

	if a.TabMenu.ShowSplitSubmenu {
		subX := menuX + tabMenuWidth + 4
		if winBounds.W > 0 && subX+tabSubmenuWidth+8 > winBounds.W {
			subX = max(8, menuX-tabSubmenuWidth-4)
		}
		components.MenuCard(c, pal, "tab-menu-submenu", subX, menuY, tabSubmenuWidth, 105).Children(func() {
			type dirItem struct {
				key   string
				label string
				icon  *ui.SVG
				dir   SplitDirection
			}
			dirs := []dirItem{
				{"split-right", a.t(c, "menu.splitRight"), icons.arrowRight, SplitRight},
				{"split-left", a.t(c, "menu.splitLeft"), icons.arrowLeft, SplitLeft},
				{"split-down", a.t(c, "menu.splitDown"), icons.arrowDown, SplitDown},
				{"split-up", a.t(c, "menu.splitUp"), icons.arrowUp, SplitUp},
			}
			for _, d := range dirs {
				aria := a.tf(c, "menu.splitAriaPrefix", map[string]any{"dir": d.label})
				row := ui.ButtonBase(c.Key(d.key)).
					FillWidth().
					Padding(7, 10).
					Radius(9).
					Gap(10).
					AlignItems(ui.Center).
					Justify(ui.Start).
					Cursor(ui.CursorPointer).
					Label(aria)
				if row.Hovered() {
					row.Background(pal.SurfaceHover)
				}
				row.Children(func() {
					ui.Icon(c, d.icon).FontSize(13).TextColor(pal.TextSecondary)
					ui.Text(c, d.label).FontSize(13).TextColor(pal.Text).SingleLine()
				})
				if row.Clicked() {
					a.moveTabToSplit(pane, tabIdx, d.dir)
					a.closeTabContextMenu()
				}
			}
		})
	}
}

func (a *App) renderRenameModal(c *ui.Context, pal components.Palette) {
	components.Modal(c, pal, &a.RenameTab.Open, 360, a.t(c, "rename.title"), func() {
		in := components.TextField(c, pal, "rename-tab-input", &a.RenameTab.Draft, a.t(c, "rename.placeholder")).AutoFocus()
		if in.Submitted() {
			a.RenameTab.Draft = strings.TrimSpace(a.RenameTab.Draft)
			a.commitRenameTab()
		}

		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
			if components.SecondaryButton(c, pal, a.t(c, "rename.cancel"), nil) {
				a.RenameTab.Open = false
			}
			if components.PrimaryButton(c, pal, a.t(c, "rename.save"), nil) {
				a.RenameTab.Draft = strings.TrimSpace(a.RenameTab.Draft)
				a.commitRenameTab()
			}
		})
	})
}

func (a *App) renderConfirmDeleteModal(c *ui.Context, pal components.Palette) {
	components.Modal(c, pal, &a.ConfirmDelete.Open, 400, a.t(c, "confirm.deleteWorktreeTitle"), func() {
		ui.Text(c, a.tf(c, "confirm.deleteWorktreeBody", map[string]any{"branch": a.ConfirmDelete.Branch})).
			FontSize(12).
			TextColor(pal.TextSecondary)

		if a.ConfirmDelete.WorktreePath != "" {
			components.Inset(c, pal).Padding(8, 10).Children(func() {
				ui.Text(c, a.ConfirmDelete.WorktreePath).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.TextMuted)
			})
		}

		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
			if components.SecondaryButton(c, pal, a.t(c, "rename.cancel"), nil) {
				a.ConfirmDelete.Open = false
			}
			delBtn := ui.ButtonBase(c.Key("confirm-del-wt")).
				Padding(7, 14).
				Radius(components.RadiusControl).
				Background(pal.Danger).
				Cursor(ui.CursorPointer).
				Label(a.t(c, "confirm.deleteAction"))
			delBtn.Children(func() {
				ui.Text(c, a.t(c, "confirm.deleteAction")).FontSize(12).FontWeight(500).TextColor(ui.Hex("#FFFFFF")).SingleLine()
			})
			if delBtn.Clicked() {
				tid := a.ConfirmDelete.ThreadID
				a.ConfirmDelete.Open = false
				a.deleteThreadByID(c, tid)
			}
		})
	})
}

func (a *App) renderCommitModal(c *ui.Context, pal components.Palette) {
	components.Modal(c, pal, &a.CommitModal.Open, 430, a.t(c, "commit.title"), func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icons.branch).FontSize(12).TextColor(pal.TextMuted)
				ui.Text(c, a.CommitModal.Branch).Font(pal.EffectiveMonoFont()).FontSize(12).FontWeight(500).TextColor(pal.Text).SingleLine()
			})
			ui.Text(c, a.tf(c, "commit.fileCount", map[string]any{"count": a.CommitModal.FileCount})).
				FontSize(11).
				TextColor(pal.TextMuted).
				SingleLine()
		})

		in := components.TextField(c, pal, "commit-msg-input", &a.CommitModal.Message, a.t(c, "commit.placeholder")).AutoFocus()

		toggleRow := ui.ButtonBase(c.Key("commit-push-row")).
			FillWidth().
			Padding(6, 4).
			Radius(8).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Gap(10).
			Cursor(ui.CursorPointer).
			Label(a.t(c, "commit.pushToggle"))
		if toggleRow.Hovered() {
			toggleRow.Background(pal.SurfaceHover)
		}
		toggleRow.Children(func() {
			ui.Text(c, a.t(c, "commit.pushToggle")).FontSize(12).TextColor(pal.TextSecondary).SingleLine()
			trackBg := pal.BorderStrong
			if a.CommitModal.Push {
				trackBg = pal.PrimaryBg
			}
			track := ui.Row(c).
				Size(34, 20).
				Padding(2).
				Radius(components.RadiusPill).
				Background(trackBg).
				AlignItems(ui.Center).
				Shrink(0)
			if a.CommitModal.Push {
				track.Justify(ui.End)
			} else {
				track.Justify(ui.Start)
			}
			track.Children(func() {
				thumb := ui.Hex("#FFFFFF")
				if a.CommitModal.Push {
					thumb = pal.PrimaryText
				}
				ui.Box(c).Size(16, 16).Radius(components.RadiusPill).Background(thumb)
			})
		})
		if toggleRow.Clicked() {
			a.CommitModal.Push = !a.CommitModal.Push
		}

		submit := in.Submitted()
		ctaLabel := a.t(c, "commit.onlyCommit")
		if a.CommitModal.Push {
			ctaLabel = a.t(c, "commit.commitAndPush")
		}

		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
			if components.SecondaryButton(c, pal, a.t(c, "rename.cancel"), nil) {
				a.CommitModal.Open = false
			}
			if components.PrimaryButton(c, pal, ctaLabel, nil) {
				submit = true
			}
		})

		if submit {
			th := a.threadByID(a.CommitModal.ThreadID)
			msg := a.CommitModal.Message
			push := a.CommitModal.Push
			a.CommitModal.Open = false
			a.commitAndPushThread(c, th, msg, push)
		}
	})
}

func (a *App) renderNewWorktreeModal(c *ui.Context, pal components.Palette, winBounds ui.Rect) {
	repo := a.repoByID(a.NewWorktree.RepoID)
	if repo == nil {
		a.NewWorktree.Open = false
		return
	}
	branches := a.repoBranches(*repo)
	if a.NewWorktree.BaseBranch == "" && len(branches) > 0 {
		a.NewWorktree.BaseBranch = branches[0]
	}
	agents := a.selectableAgents()
	if !a.canSelectAgent(a.NewWorktree.Provider) {
		prov := a.preferredAgent(agents).Provider
		a.NewWorktree.Provider = prov
		a.NewWorktree.ModelID = a.defaultModelIDFor(prov)
		a.NewWorktree.Effort = a.defaultEffortFor(prov)
		a.NewWorktree.ModelSearch = ""
		if prov == "" {
			a.NewWorktree.AgentDropOpen = false
		}
	}
	prov := a.NewWorktree.Provider
	choices := a.modelsForProvider(prov)

	// Determine the currently selected model family & effort tiers for the floating card.
	var activeChoice *agent.ModelChoice
	for i := range choices {
		if matched, _ := choices[i].MatchesModel(a.NewWorktree.ModelID, a.NewWorktree.Effort); matched {
			activeChoice = &choices[i]
			break
		}
	}

	// If a floating dropdown is open, Escape dismisses only the dropdown first.
	if (a.NewWorktree.BranchDropOpen || a.NewWorktree.AgentDropOpen) && c.Shortcut(0, ui.KeyEscape) {
		a.NewWorktree.BranchDropOpen = false
		a.NewWorktree.AgentDropOpen = false
	}

	components.Modal(c, pal, &a.NewWorktree.Open, 468, a.t(c, "newWorktree.title"), func() {
		if prov != "" && c.Shortcut(ui.Cmd, ui.KeyEnter) {
			a.submitNewWorktreeModal(c, *repo, true)
			return
		}
		// Target repo badge + New Worktree / Main Directory mode switcher.
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Row(c).Gap(7).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
				ui.Icon(c, icons.folder).FontSize(13).TextColor(pal.TextMuted)
				ui.Text(c, repo.Name).FontSize(12).FontWeight(600).TextColor(pal.Text).SingleLine().Grow(1).MinWidth(0)
			})
			prevTarget := a.NewWorktree.TargetMode
			components.Segmented(c.Key("nw-target-mode"), pal, &a.NewWorktree.TargetMode, false,
				a.t(c, "newWorktree.modeWorktree"),
				a.t(c, "newWorktree.modeMainRepo"),
			)
			if a.NewWorktree.TargetMode != prevTarget && a.NewWorktree.TargetMode == 1 {
				a.NewWorktree.BranchDropOpen = false
			}
		})

		if a.NewWorktree.TargetMode == 1 {
			components.Inset(c, pal).Padding(10, 12).Gap(5).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, icons.folder).FontSize(12).TextColor(pal.TextMuted)
					ui.Text(c, repo.Path).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.Text).SingleLine().Grow(1).MinWidth(0)
				})
				ui.Text(c, a.tf(c, "newWorktree.mainDirHint", map[string]any{"branch": repo.BaseBranch})).
					FontSize(11.5).
					TextColor(pal.TextSecondary)
			})
		} else {
			// Branch name input (optional).
			ui.Column(c).FillWidth().Gap(5).Children(func() {
				ui.Text(c, a.t(c, "newWorktree.branchLabel")).FontSize(11).FontWeight(500).TextColor(pal.TextMuted)
				in := components.TextField(c, pal, "new-wt-branch-input", &a.NewWorktree.BranchName, a.t(c, "newWorktree.branchPlaceholder")).AutoFocus()
				if in.Submitted() {
					a.submitNewWorktreeModal(c, *repo, false)
					return
				}
			})

			// Base branch trigger (opens floating popover below without resizing modal).
			ui.Column(c).FillWidth().Gap(5).Children(func() {
				ui.Text(c, a.t(c, "newWorktree.baseBranchLabel")).FontSize(11).FontWeight(500).TextColor(pal.TextMuted)
				brTrig := ui.ButtonBase(c.Key("nw-branch-trig")).
					FillWidth().
					Padding(8, 11).
					Radius(components.RadiusControl).
					Background(pal.Surface).
					Border(1, pal.Border).
					Justify(ui.SpaceBetween).
					AlignItems(ui.Center).
					Gap(8).
					Cursor(ui.CursorPointer).
					Label(a.t(c, "newWorktree.baseBranchLabel") + " " + a.NewWorktree.BaseBranch)
				if a.NewWorktree.BranchDropOpen {
					brTrig.BorderColor(pal.BorderStrong)
				} else if brTrig.Hovered() {
					brTrig.Background(pal.SurfaceHover)
				}
				brTrig.Children(func() {
					ui.Row(c).Gap(7).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
						ui.Icon(c, icons.branch).FontSize(12).TextColor(pal.TextMuted)
						ui.Text(c, a.NewWorktree.BaseBranch).Font(pal.EffectiveMonoFont()).FontSize(12).FontWeight(500).TextColor(pal.Text).SingleLine()
					})
					ui.Icon(c, icons.chevronD).FontSize(12).TextColor(pal.TextMuted)
				})
				if b := brTrig.Bounds(); b.W > 0 {
					a.NewWorktree.BranchAnchor = b
				}
				if brTrig.Clicked() {
					a.NewWorktree.BranchDropOpen = !a.NewWorktree.BranchDropOpen
					if a.NewWorktree.BranchDropOpen {
						a.NewWorktree.AgentDropOpen = false
					}
				}
			})
		}

		// Agent & Model trigger (opens Orca-style floating card below without resizing modal).
		ui.Column(c).FillWidth().Gap(5).Children(func() {
			ui.Text(c, a.t(c, "newWorktree.agentLabel")).FontSize(11).FontWeight(500).TextColor(pal.TextMuted)
			if prov == "" {
				a.renderAgentUnavailable(c, pal, "")
				return
			}

			summaryModel := a.composerModelLabel(c, prov, a.NewWorktree.ModelID, a.NewWorktree.Effort, false)
			agentTrig := ui.ButtonBase(c.Key("nw-agent-trig")).
				FillWidth().
				Padding(8, 11).
				Radius(components.RadiusControl).
				Background(pal.Surface).
				Border(1, pal.Border).
				Justify(ui.SpaceBetween).
				AlignItems(ui.Center).
				Gap(8).
				Cursor(ui.CursorPointer).
				Label(a.t(c, "newWorktree.agentLabel") + " " + summaryModel)
			if a.NewWorktree.AgentDropOpen {
				agentTrig.BorderColor(pal.BorderStrong)
			} else if agentTrig.Hovered() {
				agentTrig.Background(pal.SurfaceHover)
			}
			agentTrig.Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
					renderProviderIcon(c, prov, 15, pal)
					ui.Text(c, providerDisplayName(prov)).FontSize(12).FontWeight(600).TextColor(pal.Text).SingleLine()
					if detail := strings.TrimPrefix(summaryModel, providerDisplayName(prov)); strings.TrimSpace(detail) != "" {
						ui.Text(c, strings.TrimSpace(detail)).FontSize(12).TextColor(pal.TextMuted).SingleLine().Grow(1).MinWidth(0)
					}
				})
				ui.Icon(c, icons.chevronD).FontSize(12).TextColor(pal.TextMuted)
			})
			if b := agentTrig.Bounds(); b.W > 0 {
				a.NewWorktree.AgentAnchor = b
			}
			if agentTrig.Clicked() {
				a.NewWorktree.AgentDropOpen = !a.NewWorktree.AgentDropOpen
				if a.NewWorktree.AgentDropOpen {
					a.NewWorktree.BranchDropOpen = false
				}
			}
		})

		// Dual Orca-style action footer: "以终端方式打开" | "以聊天方式打开".
		ui.Row(c).FillWidth().Gap(8).Padding(4, 0, 0, 0).Children(func() {
			tuiBtn := ui.ButtonBase(c.Key("nw-open-tui")).
				Grow(1).
				Padding(8, 12).
				Radius(components.RadiusControl).
				Background(pal.Surface).
				Border(1, pal.Border).
				Justify(ui.SpaceBetween).
				AlignItems(ui.Center).
				Gap(8).
				Cursor(ui.CursorPointer).
				Disabled(prov == "").
				Label(a.t(c, "newWorktree.openTUI"))
			if tuiBtn.Hovered() {
				tuiBtn.Background(pal.SurfaceMuted).BorderColor(pal.BorderStrong)
			}
			tuiBtn.Children(func() {
				ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, icons.terminal).FontSize(13).TextColor(pal.TextSecondary)
					ui.Text(c, a.t(c, "newWorktree.openTUI")).FontSize(12).FontWeight(500).TextColor(pal.Text).SingleLine()
				})
				ui.Text(c, "⌘↵").FontSize(11).TextColor(pal.TextMuted).SingleLine()
			})
			if tuiBtn.Clicked() {
				a.submitNewWorktreeModal(c, *repo, true)
			}

			chatBtn := ui.ButtonBase(c.Key("nw-open-chat")).
				Grow(1).
				Padding(8, 12).
				Radius(components.RadiusControl).
				Background(pal.PrimaryBg).
				Justify(ui.SpaceBetween).
				AlignItems(ui.Center).
				Gap(8).
				Cursor(ui.CursorPointer).
				Label(a.t(c, "newWorktree.openChat"))
			if chatBtn.Hovered() {
				chatBtn.Background(pal.PrimaryBg.Alpha(0.88))
			}
			chatBtn.Children(func() {
				ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, icons.chatIcon).FontSize(13).TextColor(pal.PrimaryText)
					ui.Text(c, a.t(c, "newWorktree.openChat")).FontSize(12).FontWeight(500).TextColor(pal.PrimaryText).SingleLine()
				})
				ui.Text(c, "↵").FontSize(11).TextColor(pal.PrimaryText.Alpha(0.75)).SingleLine()
			})
			if chatBtn.Clicked() {
				a.submitNewWorktreeModal(c, *repo, false)
			}
		})
	})

	// Render active dropdown in a higher floating Overlay layer wrapped in its own
	// .Modal() focus scope so its search TextInputBase can receive keyboard focus
	// above components.Modal's DialogBase focus trap without resizing the modal.
	if a.NewWorktree.Open && (a.NewWorktree.BranchDropOpen || a.NewWorktree.AgentDropOpen) {
		ui.Overlay(c, func() {
			popLayer := ui.Box(c.Key("nw-pop-modal")).
				Absolute().
				Left(0).
				Top(0).
				Fill().
				ZIndex(110).
				Modal()
			if popLayer.OverlayShortcut(0, ui.KeyEscape) {
				a.NewWorktree.BranchDropOpen = false
				a.NewWorktree.AgentDropOpen = false
				return
			}
			popLayer.Children(func() {
				dismiss := ui.ButtonBase(c.Key("nw-pop-backdrop")).
					Absolute().
					Left(0).
					Top(0).
					Fill().
					ZIndex(110).
					Label("Dismiss picker")
				if dismiss.Clicked() || dismiss.RightClicked() {
					a.NewWorktree.BranchDropOpen = false
					a.NewWorktree.AgentDropOpen = false
					return
				}

				if a.NewWorktree.BranchDropOpen {
					anchor := a.NewWorktree.BranchAnchor
					cardW := max(anchor.W, float32(432))
					const estH float32 = 210
					px, py := components.ClampPosition(anchor.X, anchor.Y+anchor.H+6, cardW, estH, 12, winBounds)
					ui.Column(c.Key("nw-branch-drop")).
						Absolute().
						Left(px).
						Top(py).
						Width(cardW).
						Radius(12).
						Background(pal.Surface).
						Border(1, pal.BorderStrong).
						Shadow(0, 18, 44, 0, pal.ShadowThumb).
						ZIndex(111).
						Clip().
						Children(func() {
							var branchSearchIn ui.Element
							ui.Row(c).
								FillWidth().
								Padding(8, 10).
								Gap(7).
								BorderWidth(0, 0, 1, 0).
								BorderColor(pal.BorderSubtle).
								AlignItems(ui.Center).
								Children(func() {
									ui.Icon(c, icons.search).FontSize(12).TextColor(pal.TextMuted)
									searchLbl := a.t(c, "newWorktree.searchBranch")
									branchSearchIn = ui.TextInputBase(c.Key("nw-branch-search"), &a.NewWorktree.BranchSearch).
										Label(searchLbl).
										Placeholder(searchLbl).
										PlaceholderColor(pal.TextMuted).
										FontSize(12).
										TextColor(pal.Text).
										MinHeight(20).
										Grow(1).
										AutoFocus()
								})
							q := strings.ToLower(strings.TrimSpace(a.NewWorktree.BranchSearch))
							var firstMatch string
							ui.Scroll(c.Key("nw-branch-scroll")).MaxHeight(168).FillWidth().Padding(4).Children(func() {
								ui.Column(c).FillWidth().Gap(2).Children(func() {
									for _, br := range branches {
										if q != "" && !strings.Contains(strings.ToLower(br), q) {
											continue
										}
										if firstMatch == "" {
											firstMatch = br
										}
										b := br
										sel := b == a.NewWorktree.BaseBranch
										row := ui.ButtonBase(c.Key("nw-br-"+b)).
											FillWidth().
											Padding(7, 9).
											Radius(8).
											Justify(ui.SpaceBetween).
											AlignItems(ui.Center).
											Gap(8).
											Cursor(ui.CursorPointer).
											Label(b)
										if sel {
											row.Background(pal.SurfaceMuted)
										} else if row.Hovered() {
											row.Background(pal.SurfaceHover)
										}
										row.Children(func() {
											ui.Row(c).Gap(7).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
												ui.Icon(c, icons.branch).FontSize(11).TextColor(pal.TextMuted)
												ui.Text(c, b).Font(pal.EffectiveMonoFont()).FontSize(12).TextColor(pal.Text).SingleLine()
											})
											if sel {
												ui.Icon(c, icons.check).FontSize(12).TextColor(pal.Success)
											}
										})
										if row.Clicked() {
											a.NewWorktree.BaseBranch = b
											a.NewWorktree.BranchDropOpen = false
											a.NewWorktree.BranchSearch = ""
											a.rememberRepoBranch(*repo, b)
										}
									}
								})
							})
							if branchSearchIn.Submitted() && firstMatch != "" {
								a.NewWorktree.BaseBranch = firstMatch
								a.NewWorktree.BranchDropOpen = false
								a.NewWorktree.BranchSearch = ""
								a.rememberRepoBranch(*repo, firstMatch)
							}
						})
					return
				}

				// Floating Orca-style Agent & Model selector card.
				anchor := a.NewWorktree.AgentAnchor
				cardW := max(anchor.W, float32(432))
				const estH float32 = 300
				px, py := components.ClampPosition(anchor.X, anchor.Y+anchor.H+6, cardW, estH, 12, winBounds)
				ui.Column(c.Key("nw-agent-card")).
					Absolute().
					Left(px).
					Top(py).
					Width(cardW).
					Radius(12).
					Background(pal.Surface).
					Border(1, pal.BorderStrong).
					Shadow(0, 20, 48, 0, pal.ShadowThumb).
					ZIndex(111).
					Clip().
					Children(func() {
						// Vendor brand icon tab bar with bottom active indicator.
						ui.Row(c).
							FillWidth().
							Padding(6, 10, 0, 10).
							Gap(4).
							BorderWidth(0, 0, 1, 0).
							BorderColor(pal.BorderSubtle).
							AlignItems(ui.End).
							Children(func() {
								for _, m := range agents {
									opt := m
									active := opt.Provider == prov
									tab := ui.ButtonBase(c.Key("nw-prov-"+string(opt.Provider))).
										Padding(6, 12, 8, 12).
										Radius(8, 8, 0, 0).
										Center().
										Cursor(ui.CursorPointer).
										Label(opt.Name)
									if active {
										tab.BorderWidth(0, 0, 2, 0).BorderColor(pal.Text)
									} else {
										tab.BorderWidth(0, 0, 2, 0).BorderColor(ui.Transparent)
										if tab.Hovered() {
											tab.Background(pal.SurfaceHover)
										}
									}
									tab.Children(func() {
										renderProviderIcon(c, opt.Provider, 17, pal)
									})
									if tab.Clicked() && !active {
										a.NewWorktree.Provider = opt.Provider
										a.NewWorktree.ModelID = a.defaultModelIDFor(opt.Provider)
										a.NewWorktree.Effort = a.defaultEffortFor(opt.Provider)
										a.NewWorktree.ModelSearch = ""
										a.rememberModelSelection(a.NewWorktree.Provider, a.NewWorktree.ModelID, a.NewWorktree.Effort, !repo.IsDemo)
									}
								}
							})

						// Search models + refresh row.
						ui.Row(c).
							FillWidth().
							Padding(7, 10).
							Gap(7).
							BorderWidth(0, 0, 1, 0).
							BorderColor(pal.BorderSubtle).
							AlignItems(ui.Center).
							Children(func() {
								ui.Icon(c, icons.search).FontSize(12).TextColor(pal.TextMuted)
								searchLbl := a.tf(c, "newWorktree.searchModels", map[string]any{"agent": providerDisplayName(prov)})
								ui.TextInputBase(c.Key("nw-model-search"), &a.NewWorktree.ModelSearch).
									Label(searchLbl).
									Placeholder(searchLbl).
									PlaceholderColor(pal.TextMuted).
									FontSize(12).
									TextColor(pal.Text).
									MinHeight(20).
									Grow(1).
									AutoFocus()
								if prov != ProviderCodex && prov != ProviderAntigravity && prov != ProviderOpenCode && prov != ProviderHermes {
									return
								}
								refBtn := ui.ButtonBase(c.Key("nw-refresh-models")).
									Size(22, 22).
									Radius(6).
									Center().
									Cursor(ui.CursorPointer).
									Label(a.t(c, "newWorktree.refreshModels"))
								if refBtn.Hovered() {
									refBtn.Background(pal.SurfaceHover)
								}
								refBtn.Children(func() {
									ui.Icon(c, icons.refresh).FontSize(12).TextColor(pal.TextMuted)
								})
								if refBtn.Clicked() {
									a.refreshModelsForProviderAsync(prov)
								}
							})

						// Scrollable model list (160px = 5 clean rows without slicing the 6th row in half).
						mq := strings.ToLower(strings.TrimSpace(a.NewWorktree.ModelSearch))
						ui.Scroll(c.Key("nw-model-scroll")).MaxHeight(160).FillWidth().Padding(4).Children(func() {
							ui.Column(c).FillWidth().Gap(2).Children(func() {
								for _, ch := range choices {
									choice := ch
									lbl := choice.Label
									if choice.ID == "" {
										lbl = a.t(c, "model.default")
									}
									if mq != "" && !strings.Contains(strings.ToLower(lbl), mq) && !strings.Contains(strings.ToLower(choice.ID), mq) {
										continue
									}
									matched, _ := choice.MatchesModel(a.NewWorktree.ModelID, a.NewWorktree.Effort)
									ic, icColor := modelIconAndColor(choice.IconKind, pal)

									row := ui.ButtonBase(c.Key("nw-mdl-"+string(prov)+"-"+choice.ID)).
										FillWidth().
										Padding(7, 10).
										Radius(8).
										Justify(ui.SpaceBetween).
										AlignItems(ui.Center).
										Gap(8).
										Cursor(ui.CursorPointer).
										Label(lbl)
									if matched {
										row.Background(pal.SurfaceMuted)
									} else if row.Hovered() {
										row.Background(pal.SurfaceHover)
									}
									row.Children(func() {
										ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
											renderBrandIcon(c, ic, 14, icColor)
											ui.Text(c, lbl).FontSize(12).FontWeight(500).TextColor(pal.Text).SingleLine()
										})
										if matched {
											ui.Icon(c, icons.check).FontSize(12).TextColor(pal.Text)
										}
									})
									if row.Clicked() {
										a.NewWorktree.ModelID = choice.ID
										a.NewWorktree.Effort = choice.DefaultEffort
										a.rememberModelSelection(a.NewWorktree.Provider, a.NewWorktree.ModelID, a.NewWorktree.Effort, !repo.IsDemo)
									}
								}
							})
						})

						// Inline Thinking Effort bar (默认 | Low | Med | High | XHigh).
						if activeChoice != nil && len(activeChoice.Efforts) > 0 {
							ui.Row(c).
								FillWidth().
								Padding(7, 10).
								Gap(6).
								BorderWidth(1, 0, 0, 0).
								BorderColor(pal.BorderSubtle).
								AlignItems(ui.Center).
								Children(func() {
									_, curEff := activeChoice.MatchesModel(a.NewWorktree.ModelID, a.NewWorktree.Effort)
									effBtn := func(key, label string, selected bool) bool {
										b := ui.ButtonBase(c.Key("nw-eff-"+key)).
											Padding(3, 8).
											Radius(6).
											Cursor(ui.CursorPointer).
											Label(label)
										fg := pal.TextMuted
										weight := 400
										if selected {
											b.Background(pal.SurfaceMuted)
											fg = pal.Text
											weight = 600
										} else if b.Hovered() {
											b.Background(pal.SurfaceHover)
											fg = pal.Text
										}
										b.Children(func() {
											ui.Text(c, label).FontSize(11).FontWeight(weight).TextColor(fg).SingleLine()
										})
										return b.Clicked()
									}

									isDefault := curEff == "" || strings.EqualFold(curEff, activeChoice.DefaultEffort)
									if effBtn("default", a.t(c, "newWorktree.effortDefault"), isDefault && a.NewWorktree.Effort == "") {
										a.NewWorktree.ModelID = activeChoice.ID
										a.NewWorktree.Effort = ""
										a.rememberModelSelection(a.NewWorktree.Provider, a.NewWorktree.ModelID, a.NewWorktree.Effort, !repo.IsDemo)
									}
									for _, eo := range activeChoice.Efforts {
										opt := eo
										shortLbl := shortEffortPillLabel(opt.Level, opt.Label)
										selected := a.NewWorktree.Effort != "" && strings.EqualFold(curEff, opt.Level)
										if effBtn(opt.Level, shortLbl, selected) {
											if opt.ModelID != "" {
												a.NewWorktree.ModelID = opt.ModelID
											} else {
												a.NewWorktree.ModelID = activeChoice.ID
											}
											a.NewWorktree.Effort = opt.Level
											a.rememberModelSelection(a.NewWorktree.Provider, a.NewWorktree.ModelID, a.NewWorktree.Effort, !repo.IsDemo)
										}
									}
								})
						}
					})
			})
		})
	}
}

func shortEffortPillLabel(level, fallback string) string {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "low":
		return "Low"
	case "medium":
		return "Med"
	case "high":
		return "High"
	case "xhigh", "extra_high", "extra-high":
		return "XHigh"
	case "max":
		return "Max"
	case "ultra":
		return "Ultra"
	default:
		return fallback
	}
}

// renderLangPickerPopover draws the floating multi-language menu anchored below
// either the top-bar language button or Settings -> General -> Language.
func (a *App) renderLangPickerPopover(c *ui.Context, pal components.Palette, winBounds ui.Rect) {
	if !a.LangPicker.Open {
		return
	}
	if c.Shortcut(0, ui.KeyEscape) {
		a.LangPicker.Open = false
		return
	}

	const cardW float32 = 224
	const estH float32 = 348
	anchor := a.LangPicker.Anchor
	// Right-align to the trigger when near the right edge (top bar), otherwise left-align.
	rawX := anchor.X
	if anchor.W > 0 && winBounds.W > 0 && anchor.X+cardW+12 > winBounds.W {
		rawX = anchor.X + anchor.W - cardW
	}
	rawY := anchor.Y + anchor.H + 6
	if rawY < 12 {
		rawY = 46
	}
	px, py := components.ClampPosition(rawX, rawY, cardW, estH, 12, winBounds)

	ui.Overlay(c, func() {
		if components.MenuBackdrop(c, "lang-picker-backdrop", 115) {
			a.LangPicker.Open = false
			return
		}

		components.MenuCard(c, pal, "lang-picker-card", px, py, cardW, 116).Children(func() {
			// Follow System option.
			sysSelected := a.LocaleOverride == ""
			sysLabel := a.t(c, "settings.general.langAuto")
			sysRow := ui.ButtonBase(c.Key("lang-opt-system")).
				FillWidth().
				Padding(7, 10).
				Radius(9).
				Justify(ui.SpaceBetween).
				AlignItems(ui.Center).
				Gap(8).
				Cursor(ui.CursorPointer).
				Label(sysLabel)
			if sysSelected {
				sysRow.Background(pal.SurfaceMuted)
			} else if sysRow.Hovered() {
				sysRow.Background(pal.SurfaceHover)
			}
			sysRow.Transition(components.HoverTransition)
			sysRow.Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
					weight := 400
					if sysSelected {
						weight = 600
					}
					ui.Text(c, sysLabel).FontSize(13).FontWeight(weight).TextColor(pal.Text).SingleLine()
					ui.Text(c, i18n.ShortLabel(c.Locale())).FontSize(11).TextColor(pal.TextMuted).SingleLine()
				})
				if sysSelected {
					ui.Icon(c, icons.check).FontSize(12).TextColor(pal.Text)
				}
			})
			if sysRow.Clicked() {
				a.SetLocale("")
				a.savePreferences()
				a.LangPicker.Open = false
			}

			components.MenuDivider(c, pal)

			for _, loc := range i18n.AllLocales() {
				item := loc
				selected := a.LocaleOverride == item.Tag
				row := ui.ButtonBase(c.Key("lang-opt-"+item.Tag)).
					FillWidth().
					Padding(7, 10).
					Radius(9).
					Justify(ui.SpaceBetween).
					AlignItems(ui.Center).
					Gap(8).
					Cursor(ui.CursorPointer).
					Label(item.NativeName)
				if selected {
					row.Background(pal.SurfaceMuted)
				} else if row.Hovered() {
					row.Background(pal.SurfaceHover)
				}
				row.Transition(components.HoverTransition)
				row.Children(func() {
					weight := 400
					if selected {
						weight = 600
					}
					ui.Text(c, item.NativeName).FontSize(13).FontWeight(weight).TextColor(pal.Text).SingleLine()
					ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
						ui.Text(c, item.Tag).Font(pal.EffectiveMonoFont()).FontSize(10).TextColor(pal.TextMuted).SingleLine()
						if selected {
							ui.Icon(c, icons.check).FontSize(12).TextColor(pal.Text)
						}
					})
				})
				if row.Clicked() {
					a.SetLocale(item.Tag)
					a.savePreferences()
					a.LangPicker.Open = false
				}
			}
		})
	})
}
