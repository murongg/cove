package coveui

import (
	"fmt"
	"math"
	"path"
	"slices"
	"strings"

	"cove/internal/agent"
	"cove/internal/components"
	"cove/internal/i18n"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

func (a *App) renderChatPane(c *ui.Context, pal components.Palette, pane *ChatPane, paneIdx int) {
	isFocused := paneIdx == a.FocusedPane
	isLastPane := paneIdx == len(a.Panes)-1
	tab := pane.currentTab()

	ui.Column(c.Key(pane.ID)).Fill().Background(pal.Background).Children(func() {
		a.renderTabBar(c, pal, pane, paneIdx, isFocused, isLastPane)

		bodyWrap := ui.Box(c.Key("pane-body-" + pane.ID)).Grow(1).FillWidth().MinHeight(0)
		bodyBounds := bodyWrap.Bounds()
		overPayload, isOver := ui.DragOver[tabDragPayload](bodyWrap)
		dropPayload, isDrop := ui.Drop[tabDragPayload](bodyWrap)
		activeZone := dropZoneNone
		if (isOver || isDrop) && bodyBounds.W > 0 && bodyBounds.H > 0 {
			// Only query PointerPosition while a tab is dragged over this pane body
			// so flagTrackPointer is never set at rest.
			px, py, _ := bodyWrap.PointerPosition()
			nx, ny := px/bodyBounds.W, py/bodyBounds.H
			if isDrop {
				zone := paneDropZoneFor(nx, ny, dropPayload.PaneID != pane.ID)
				if !a.isPaneDropNoOp(dropPayload.PaneID, dropPayload.TabID, pane, zone) {
					a.pendingTabDrop = &tabDropAction{
						SrcPaneID: dropPayload.PaneID,
						SrcTabID:  dropPayload.TabID,
						DstPaneID: pane.ID,
						InsertIdx: -1,
						Zone:      zone,
					}
				}
			}
			if isOver {
				zone := paneDropZoneFor(nx, ny, overPayload.PaneID != pane.ID)
				if !a.isPaneDropNoOp(overPayload.PaneID, overPayload.TabID, pane, zone) {
					activeZone = zone
				}
			}
		}

		bodyWrap.Children(func() {
			ui.Column(c).Fill().Children(func() {
				if tab == nil || tab.ThreadID == "" {
					a.renderNewThreadCanvas(c, pal, pane, tab)
					return
				}

				t := a.threadByID(tab.ThreadID)
				if t == nil {
					a.renderNewThreadCanvas(c, pal, pane, tab)
					return
				}

				a.renderThreadSubheader(c, pal, pane, tab, t)

				if tab.ViewMode == 1 {
					a.renderAgentTUIView(c, pal, pane, tab, t)
					return
				}

				// Auto-follow the bottom on initial open and whenever new messages, tokens,
				// or tool calls arrive (unless the user manually scrolled up to read history).
				sig := threadContentSignature(t)
				nearBottom := tab.ChatScroll.MaxY <= 0 || tab.ChatScroll.Y >= tab.ChatScroll.MaxY-24
				if tab.ForceScrollBottom || (tab.LastContentSig == 0 && len(t.Messages) > 0) || (sig != tab.LastContentSig && nearBottom) {
					tab.ChatScroll.Y = math.MaxFloat32
					tab.ForceScrollBottom = false
				}
				tab.LastContentSig = sig

				scrollWrap := ui.Box(c).Grow(1).FillWidth()
				wrapBounds := scrollWrap.Bounds()
				scrollWrap.Children(func() {
					if len(t.Messages) == 0 {
						a.renderEmptyThreadCanvas(c, pal, pane, tab, t)
					} else {
						ui.Scroll(c.Key("scroll-"+tab.ID)).TrackScroll(&tab.ChatScroll).Fill().Padding(18, 22).Children(func() {
							ui.Column(c).FillWidth().AlignItems(ui.Center).Children(func() {
								ui.Column(c).FillWidth().MaxWidth(740).Gap(20).Padding(0, 0, 14, 0).Children(func() {
									for i, msg := range t.Messages {
										isLast := i == len(t.Messages)-1
										a.renderMessage(c, pal, pane, tab, t, msg, isLast)
									}
								})
							})
						})
					}

					if tab.ChatScroll.MaxY > 40 && tab.ChatScroll.Y < tab.ChatScroll.MaxY-48 {
						jump := ui.ButtonBase(c.Key("jump-bottom-"+tab.ID)).
							Absolute().
							Bottom(14).
							ZIndex(10).
							Padding(5, 12).
							Radius(components.RadiusPill).
							Background(pal.Surface).
							Border(1, pal.Border).
							Shadow(0, 4, 14, 0, pal.ShadowSoft).
							Gap(5).
							AlignItems(ui.Center).
							Cursor(ui.CursorPointer).
							Label(a.t(c, "chat.scrollToBottom"))
						if wrapBounds.W > 140 {
							jump.Left((wrapBounds.W - 108) / 2)
						} else {
							jump.Right(16)
						}
						if jump.Hovered() {
							jump.Background(pal.SurfaceHover).BorderColor(pal.BorderStrong)
						}
						jump.Transition(components.FloatingPillTransition)
						components.ApplyPressScale(jump, 0.96)
						jump.Children(func() {
							ui.Icon(c, icons.arrowDown).FontSize(12).TextColor(pal.TextSecondary)
							ui.Text(c, a.t(c, "chat.scrollToBottom")).FontSize(11).FontWeight(500).TextColor(pal.Text).SingleLine()
						})
						if jump.Clicked() {
							tab.ChatScroll.Y = math.MaxFloat32
							tab.ForceScrollBottom = true
						}
					}
				})

				if tab.ShowTray {
					a.renderTerminalTray(c, pal, tab, t)
				}

				a.renderComposer(c, pal, pane, tab, t)
			})

			if activeZone != dropZoneNone {
				a.renderPaneDropPreview(c, pal, pane.ID, activeZone, bodyBounds)
			}
		})
	})
}

func (a *App) renderPaneDropPreview(c *ui.Context, pal components.Palette, paneID string, zone paneDropZone, bounds ui.Rect) {
	const inset float32 = 10
	const gap float32 = 6
	var icon *ui.SVG
	var label string

	preview := ui.Box(c.Key("drop-preview-"+paneID)).
		Absolute().
		ZIndex(40).
		Radius(components.RadiusPanel).
		Border(1.5, pal.BorderStrong).
		Center()
	if pal.Dark {
		preview.Background(pal.PrimaryBg.Alpha(0.11))
	} else {
		preview.Background(pal.PrimaryBg.Alpha(0.06))
	}

	switch zone {
	case dropZoneSplitRight:
		preview.Left(bounds.W/2 + gap).Right(inset).Top(inset).Bottom(inset)
		icon = icons.arrowRight
		label = a.t(c, "tab.dropSplitRight")
	case dropZoneSplitLeft:
		preview.Left(inset).Right(bounds.W/2 + gap).Top(inset).Bottom(inset)
		icon = icons.arrowLeft
		label = a.t(c, "tab.dropSplitLeft")
	case dropZoneSplitDown:
		preview.Left(inset).Right(inset).Top(bounds.H/2 + gap).Bottom(inset)
		icon = icons.arrowDown
		label = a.t(c, "tab.dropSplitDown")
	case dropZoneSplitUp:
		preview.Left(inset).Right(inset).Top(inset).Bottom(bounds.H/2 + gap)
		icon = icons.arrowUp
		label = a.t(c, "tab.dropSplitUp")
	case dropZoneCenter:
		preview.Left(inset).Right(inset).Top(inset).Bottom(inset)
		icon = icons.split
		label = a.t(c, "tab.dropMoveHere")
	default:
		return
	}

	preview.Children(func() {
		ui.Row(c).
			Padding(7, 14).
			Gap(7).
			Radius(components.RadiusPill).
			Background(pal.Surface).
			Border(1, pal.BorderStrong).
			Shadow(0, 6, 18, 0, pal.ShadowSoft).
			AlignItems(ui.Center).
			Children(func() {
				ui.Icon(c, icon).FontSize(13).TextColor(pal.TextSecondary)
				ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(pal.Text).SingleLine()
			})
	})
}

func tabInsertIndexAt(pane *ChatPane, wx float32) int {
	for i := range pane.Tabs {
		if i < len(pane.tabBounds) && pane.tabBounds[i].W > 0 {
			midX := pane.tabBounds[i].X + pane.tabBounds[i].W/2
			if wx < midX {
				return i
			}
		}
	}
	return len(pane.Tabs)
}

func (a *App) renderTabBar(c *ui.Context, pal components.Palette, pane *ChatPane, paneIdx int, isFocused, isLastPane bool) {
	bar := c.TitleBar()
	barH := max(float32(40), bar.Height)
	padL := float32(8)
	if paneIdx == 0 && a.SidebarHidden && bar.Left > 0 {
		padL = bar.Left + 8
	}
	padR := float32(8)
	if isLastPane && bar.Right > 0 && !(a.ShowDiff && a.activeThread() != nil) {
		padR = bar.Right + 8
	}
	tabBar := ui.Row(c.Key("tab-bar-"+pane.ID)).
		Height(barH).
		Padding(4, padR, 0, padL).
		Background(pal.Stage).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.BorderSubtle).
		AlignItems(ui.End).
		Justify(ui.SpaceBetween).
		Gap(6).
		DragWindow().
		Shrink(0)

	// Single drop target on the whole tab bar avoids flicker across the 3px gaps
	// between tabs and lets trailing empty space append cleanly to the strip.
	dropIndicatorIdx := -1
	overPayload, isOver := ui.DragOver[tabDragPayload](tabBar)
	dropPayload, isDrop := ui.Drop[tabDragPayload](tabBar)
	if isOver || isDrop {
		px, _, _ := tabBar.PointerPosition()
		wx := tabBar.Bounds().X + px
		rawIdx := tabInsertIndexAt(pane, wx)
		if isDrop {
			a.pendingTabDrop = &tabDropAction{
				SrcPaneID: dropPayload.PaneID,
				SrcTabID:  dropPayload.TabID,
				DstPaneID: pane.ID,
				InsertIdx: rawIdx,
			}
		}
		if isOver {
			if finalIdx, noOp := a.resolveTabInsertIndex(pane, overPayload.PaneID, overPayload.TabID, rawIdx); !noOp {
				dropIndicatorIdx = finalIdx
			}
		}
	}

	tabBar.Children(func() {
		if len(pane.Tabs) > pane.LastTabCount && pane.LastTabCount > 0 {
			pane.TabScroll.X = math.MaxFloat32
		}
		pane.LastTabCount = len(pane.Tabs)
		if len(pane.tabBounds) != len(pane.Tabs) {
			pane.tabBounds = make([]ui.Rect, len(pane.Tabs))
		}

		ui.Row(c).Grow(1).MinWidth(0).Gap(2).AlignItems(ui.End).Children(func() {
			if paneIdx == 0 && a.SidebarHidden {
				// Keep the 28px toggle vertically centered inside the 40px bar (center y=20)
				// so toggling Cmd+B never shifts the button vertically relative to traffic lights.
				ui.Box(c).Margin(0, 2, 6, 0).Shrink(0).Children(func() {
					if components.IconButton(c, pal, a.t(c, "tab.toggleSidebarLabel"), icons.panelLeft, false) {
						a.SidebarHidden = false
					}
				})
			}
			ui.ScrollHorizontal(c.Key("tab-scroll-" + pane.ID)).TrackScroll(&pane.TabScroll).Scrollbars(false).Grow(1).MinWidth(0).Children(func() {
				ui.Row(c).Gap(3).AlignItems(ui.End).Children(func() {
					// Defer tab closure until after the loop: slices.Delete zeroes the
					// vacated tail slot in the backing array, which would hand a nil
					// *ChatTab to the next range iteration and panic.
					closeIdx := -1
					for i, tab := range pane.Tabs {
						dropLeft := dropIndicatorIdx == i
						dropRight := i == len(pane.Tabs)-1 && dropIndicatorIdx == len(pane.Tabs)
						if a.renderSingleTab(c, pal, pane, tab, i, i == pane.ActiveTab, isFocused, dropLeft, dropRight) {
							closeIdx = i
						}
					}
					if closeIdx >= 0 {
						a.closeTab(pane, closeIdx)
					}
				})
			})

			addBtn := ui.ButtonBase(c.Key("add-tab-"+pane.ID)).
				Size(28, 28).
				Margin(0, 0, 4, 2).
				Radius(8).
				Center().
				Cursor(ui.CursorPointer).
				Shrink(0).
				Label(a.t(c, "tab.newTabLabel"))
			if addBtn.Hovered() {
				addBtn.Background(pal.SurfaceHover)
			}
			addBtn.Transition(components.HoverTransition)
			components.ApplyPressScale(addBtn, 0.92)
			addBtn.Children(func() {
				ui.Icon(c, icons.plus).FontSize(13).TextColor(pal.TextMuted)
			})
			if addBtn.Clicked() {
				a.openBlankTab(pane)
			}
		})

		ui.Row(c).Gap(4).Margin(0, 0, 4, 0).AlignItems(ui.Center).Shrink(0).Children(func() {
			if isLastPane {
				if components.IconButton(c, pal, a.t(c, "tab.splitChatLabel"), icons.split, len(a.Panes) > 1) {
					a.toggleSplitPane()
				}

				// Compact live language switcher popover ("EN", "中文", "日本語", …).
				langBtn := ui.ButtonBase(c.Key("toggle-lang")).
					Height(28).
					Padding(0, 8).
					Radius(8).
					Gap(4).
					AlignItems(ui.Center).
					Justify(ui.Center).
					Cursor(ui.CursorPointer).
					Shrink(0).
					Label(a.t(c, "tab.toggleLangLabel"))
				langFg := pal.TextMuted
				if a.LangPicker.Open {
					langBtn.Background(pal.SurfaceActive)
					langFg = pal.Text
				} else if langBtn.Hovered() {
					langBtn.Background(pal.SurfaceHover)
					langFg = pal.Text
				}
				langBtn.Transition(components.HoverTransition)
				components.ApplyPressScale(langBtn, 0.94)
				langBtn.Children(func() {
					ui.Text(c, i18n.ShortLabel(a.lang(c))).FontSize(11).FontWeight(500).TextColor(langFg).SingleLine()
					ui.Icon(c, icons.chevronD).FontSize(10).TextColor(langFg)
				})
				if langBtn.Clicked() {
					a.TabMenu.Open = false
					a.ModelPicker.Open = false
					a.SimplePicker.Open = false
					a.LangPicker.Anchor = langBtn.Bounds()
					a.LangPicker.Open = !a.LangPicker.Open
				}

				themeIcon := icons.moon
				if pal.Dark {
					themeIcon = icons.sun
				}
				if components.IconButton(c, pal, a.t(c, "tab.toggleThemeLabel"), themeIcon, false) {
					if pal.Dark {
						a.ThemeMode = 1
					} else {
						a.ThemeMode = 2
					}
					a.savePreferences()
				}

				if active := a.activeThread(); active != nil && active.hasGitRepo() {
					diffLbl := a.tf(c, "tab.diffCount", map[string]any{"count": len(active.Files)})
					if components.SecondaryButton(c, pal, diffLbl, nil) {
						a.ShowDiff = !a.ShowDiff
					}
				}
			} else if paneIdx > 0 {
				if components.IconButton(c, pal, a.t(c, "tab.closeSplitLabel"), icons.closeX, false) {
					a.toggleSplitPane()
				}
			}
		})
	})
}

func (a *App) renderSingleTab(c *ui.Context, pal components.Palette, pane *ChatPane, tab *ChatTab, tabIdx int, active, paneFocused, dropLeft, dropRight bool) (wantClose bool) {
	if tab == nil {
		return false
	}
	title := a.tabTitle(a.lang(c), tab)
	var leadBrand Provider
	var hasLeadBrand bool
	var statusDot ui.Color
	var spinning bool

	if tab.ThreadID != "" {
		if th := a.threadByID(tab.ThreadID); th != nil {
			leadBrand = th.Provider
			hasLeadBrand = true
			if th.Status == StatusWaiting {
				statusDot = pal.Warning
			} else if th.Status == StatusRunning {
				spinning = true
			}
		}
	}

	accentColor := tabColorAt(tab.ColorIdx)

	tabBox := ui.Row(c.Key(tab.ID)).
		Height(34).
		MaxWidth(186).
		MinWidth(100).
		Padding(0, 6, 0, 10).
		Gap(6).
		Radius(10, 10, 0, 0).
		AlignItems(ui.Center).
		Shrink(1).
		Drag(tabDragPayload{PaneID: pane.ID, TabID: tab.ID})
	if tabIdx < len(pane.tabBounds) {
		pane.tabBounds[tabIdx] = tabBox.Bounds()
	}
	tabHovered := tabBox.Hovered()
	tabDragging := tabBox.Dragging()
	if tabDragging {
		// Dim the resting slot while MyGo's paintDrag renders the floating ghost
		// copy at crisp 75% opacity following the pointer.
		tabBox.Opacity(0.35)
		if a.TabMenu.Open {
			a.closeTabContextMenu()
		}
	}

	if active {
		tabBox.Background(pal.Background).
			BorderWidth(1, 1, 0, 1).
			BorderColor(pal.Border)
		if accentColor != ui.Transparent {
			tabBox.BorderWidth(2.5, 1, 0, 1).BorderColor(accentColor)
		} else if paneFocused && len(a.Panes) > 1 {
			tabBox.BorderWidth(2, 1, 0, 1).BorderColor(pal.BorderStrong)
		}
	} else {
		tabBox.Background(ui.Transparent).BorderWidth(1, 1, 0, 1).BorderColor(ui.Transparent)
		if tabHovered {
			tabBox.Background(pal.SurfaceHover.Alpha(0.55))
		}
		if accentColor != ui.Transparent {
			tabBox.BorderWidth(2, 0, 0, 0).BorderColor(accentColor.Alpha(0.75))
		}
	}
	if tabDragging {
		// Give both active and inactive dragged tabs a crisp framed card immediately
		// (skipping HoverTransition) so the floating drag ghost is legible on frame 0.
		tabBox.Background(pal.Surface).
			BorderWidth(1, 1, 1, 1).
			BorderColor(pal.BorderStrong).
			Radius(10).
			Shadow(0, 6, 18, 0, pal.ShadowSoft)
	} else {
		tabBox.Transition(components.HoverTransition)
	}

	tabBox.Children(func() {
		sel := ui.ButtonBase(c.Key("sel-" + tab.ID)).
			Grow(1).
			MinWidth(0).
			FillHeight().
			Gap(6).
			AlignItems(ui.Center).
			Justify(ui.Start).
			Cursor(ui.CursorPointer).
			Label("Tab " + title)
		sel.Children(func() {
			if accentColor != ui.Transparent {
				ui.Box(c).Size(7, 7).Radius(components.RadiusPill).Background(accentColor).Shrink(0)
			}
			if spinning {
				ui.Spinner(c).FontSize(11).TextColor(pal.TextMuted)
			} else if hasLeadBrand {
				renderProviderIcon(c, leadBrand, 13, pal)
			} else {
				ui.Icon(c, icons.chatIcon).FontSize(12).TextColor(pal.TextMuted)
			}
			fg := pal.TextMuted
			if active {
				fg = pal.Text
			}
			ui.Text(c, title).FontSize(12).FontWeight(500).TextColor(fg).SingleLine().Grow(1).MinWidth(0)
			if statusDot != ui.Transparent {
				ui.Box(c).Size(6, 6).Radius(components.RadiusPill).Background(statusDot).Shrink(0)
			}
		})
		if sel.Clicked() {
			pane.ActiveTab = tabIdx
			a.focusPane(pane)
		}
		if sel.DoubleClicked() {
			pane.ActiveTab = tabIdx
			a.focusPane(pane)
			a.startRenameTab(a.lang(c), pane, tab)
		}
		if sel.RightClicked() {
			pane.ActiveTab = tabIdx
			a.focusPane(pane)
			a.openTabContextMenu(pane, tab, tabBox.Bounds())
		}

		if tab.Pinned {
			ui.Icon(c, icons.pin).FontSize(11).TextColor(pal.TextMuted)
		} else {
			closeBtn := ui.ButtonBase(c.Key("close-"+tab.ID)).
				Size(20, 20).
				Radius(6).
				Center().
				Cursor(ui.CursorPointer).
				Shrink(0).
				Label("Close " + title).
				Transition(components.HoverTransition)
			if closeBtn.Hovered() {
				closeBtn.Background(pal.SurfaceHover)
			}
			closeOp := float32(0)
			if active || tabHovered || closeBtn.Hovered() {
				closeOp = 1
			}
			components.ApplyHoverFade(closeBtn, closeOp)
			components.ApplyPressScale(closeBtn, 0.9)
			closeBtn.Children(func() {
				ui.Icon(c, icons.closeX).FontSize(11).TextColor(pal.TextMuted)
			})
			if closeBtn.Clicked() {
				wantClose = true
			}
		}

		if dropLeft {
			ui.Box(c).
				Absolute().
				Left(0).
				Top(5).
				Bottom(5).
				Width(2.5).
				Radius(2).
				Background(pal.PrimaryBg).
				ZIndex(5)
		}
		if dropRight {
			ui.Box(c).
				Absolute().
				Right(0).
				Top(5).
				Bottom(5).
				Width(2.5).
				Radius(2).
				Background(pal.PrimaryBg).
				ZIndex(5)
		}
	})
	return wantClose
}

func (a *App) renderThreadSubheader(c *ui.Context, pal components.Palette, pane *ChatPane, tab *ChatTab, t *Thread) {
	compact := len(a.Panes) > 1 || a.ShowDiff
	ui.Row(c).
		Height(44).
		Padding(0, 18).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.BorderSubtle).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Gap(10).
		Shrink(0).
		Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
				if t.isQuickChat() {
					ui.Row(c.Key("quick-pill-"+t.ID)).
						Padding(3, 8).
						Gap(5).
						Radius(components.RadiusPill).
						Background(pal.SurfaceMuted).
						AlignItems(ui.Center).
						Shrink(1).
						MinWidth(0).
						Children(func() {
							ui.Icon(c, icons.chatIcon).FontSize(11).TextColor(pal.TextMuted)
							ui.Text(c, a.t(c, "chat.quickChatPill")).FontSize(11).TextColor(pal.TextSecondary).SingleLine()
						})
				} else {
					branchKey := "branch-" + t.ID
					branchCopied := a.isCopied(c, branchKey)
					branchPill := ui.ButtonBase(c.Key("copy-branch-"+t.ID)).
						Padding(3, 8).
						Gap(5).
						Radius(components.RadiusPill).
						Background(pal.SurfaceMuted).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Shrink(1).
						MinWidth(0).
						Label("Copy branch " + t.Branch).
						Transition(components.StatusMorphTransition)
					if branchCopied {
						branchPill.Background(pal.SuccessBg)
					} else if branchPill.Hovered() {
						branchPill.Background(pal.SurfaceHover)
					}
					components.ApplyPressScale(branchPill, 0.97)
					branchPill.Children(func() {
						ic := icons.branch
						if t.isMainRepo() {
							ic = icons.folder
						}
						fg := pal.TextMuted
						lbl := t.Branch
						if t.isMainRepo() {
							lbl = a.tf(c, "blank.mainDirPill", map[string]any{"branch": t.Branch})
						}
						if branchCopied {
							ic = icons.check
							fg = pal.Success
							lbl = a.t(c, "common.copied")
						}
						ui.Icon(c, ic).FontSize(11).TextColor(fg).ContentTransition(ui.ContentTransition{})
						ui.Text(c, lbl).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(fg).SingleLine()
					})
					if branchPill.Clicked() {
						c.WriteClipboard(t.Branch)
						a.markCopied(c, branchKey)
					}
				}

				switch t.Status {
				case StatusWaiting:
					components.StatusPill(c, pal.WarningBg, pal.Warning, icons.hand, false, a.t(c, "status.waiting"))
				case StatusRunning:
					lbl := a.t(c, "status.running")
					if !compact {
						lbl = a.tf(c, "status.runningElapsed", map[string]any{"elapsed": t.Elapsed})
					}
					components.StatusPill(c, pal.SurfaceMuted, pal.TextMuted, nil, true, lbl)
				default:
					components.StatusPill(c, pal.SuccessBg, pal.Success, icons.check, false, a.t(c, "status.ready"))
				}
			})

			ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
				prevMode := tab.ViewMode
				components.Segmented(c, pal, &tab.ViewMode, false, a.t(c, "chat.modeChat"), a.t(c, "chat.modeTUI"))
				if tab.ViewMode != prevMode {
					a.focusPane(pane)
					if tab.ViewMode == 1 {
						a.ensureAgentTUI(c, t, false)
					} else {
						a.refreshThreadDiffsAsync(t, nil, false)
					}
				}

				if t.hasGitRepo() {
					if !compact {
						if components.GhostButton(c, pal, a.t(c, "header.ide"), icons.external, pal.TextMuted, false) {
							a.focusPane(pane)
							a.openThreadInIDE(c, t)
						}
					} else {
						if components.IconButton(c, pal, a.t(c, "header.ide"), icons.external, false) {
							a.focusPane(pane)
							a.openThreadInIDE(c, t)
						}
					}
				}
			})
		})
}

func (a *App) renderAgentTUIView(c *ui.Context, pal components.Palette, pane *ChatPane, tab *ChatTab, t *Thread) {
	if t.AgentTermCmd == "" {
		a.ensureAgentTUI(c, t, false)
	}

	ui.Column(c.Key("tui-" + tab.ID)).Grow(1).FillWidth().Background(pal.Background).Children(func() {
		// Slim TUI toolbar: CLI command preview + PTY status badge + Restart + Diff refresh.
		ui.Row(c).
			Height(38).
			Padding(0, 14).
			Background(pal.Stage).
			BorderWidth(0, 0, 1, 0).
			BorderColor(pal.BorderSubtle).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Gap(10).
			Shrink(0).
			Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
					renderProviderIcon(c, t.Provider, 14, pal)
					ui.Text(c, "$ "+t.AgentTermCmd).
						Font(pal.EffectiveMonoFont()).
						FontSize(11).
						FontWeight(500).
						TextColor(pal.Text).
						SingleLine().
						Grow(1).
						MinWidth(0)
					if t.AgentTerm != nil {
						components.Badge(c, pal.SuccessBg, pal.Success, a.t(c, "chat.tuiLive"))
					} else {
						components.Badge(c, pal.SurfaceMuted, pal.TextMuted, a.t(c, "chat.tuiPreview"))
					}
				})

				ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
					if components.GhostButton(c, pal, a.t(c, "chat.tuiRestart"), icons.refresh, pal.TextMuted, false) {
						a.focusPane(pane)
						a.ensureAgentTUI(c, t, true)
					}
				})
			})

		// Live GPU-rendered libghostty-vt interactive CLI.
		if t.AgentTerm != nil {
			terminal.View(c, t.AgentTerm).Grow(1).FillWidth()
			return
		}

		// Clean fallback preview (headless tests or missing CLI binary).
		ui.Scroll(c.Key("tui-fallback-"+tab.ID)).Grow(1).FillWidth().Padding(20, 24).Children(func() {
			ui.Column(c).FillWidth().MaxWidth(740).Gap(14).Children(func() {
				components.Card(c, pal).Padding(16).Gap(10).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Icon(c, icons.terminal).FontSize(14).TextColor(pal.Text)
							sessionLbl := a.t(c, "chat.tuiFreshSession")
							if t.SessionID != "" {
								sessionLbl = a.tf(c, "chat.tuiResumeSession", map[string]any{"id": t.SessionID})
							}
							ui.Text(c, sessionLbl).FontSize(13).FontWeight(600).TextColor(pal.Text).SingleLine()
						})
						trayPath := t.WorktreePath
						if trayPath == "" {
							trayPath = "~"
						}
						ui.Text(c, trayPath).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.TextMuted).SingleLine()
					})

					components.Inset(c, pal).Padding(10, 12).Gap(4).Children(func() {
						ui.Text(c, "$ "+t.AgentTermCmd).Font(pal.EffectiveMonoFont()).FontSize(12).TextColor(pal.Text).Selectable()
						if t.AgentTermErr != "" {
							ui.Text(c, "✕ "+t.AgentTermErr).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.Danger)
						}
					})

					ui.Text(c, a.t(c, "chat.tuiFallbackHint")).FontSize(12).TextColor(pal.TextMuted)
				})

				if len(t.TerminalLogs) > 0 {
					components.Inset(c, pal).Padding(12, 14).Gap(4).Children(func() {
						for _, line := range t.TerminalLogs {
							col := pal.TextMuted
							if strings.HasPrefix(line, "✓") {
								col = pal.Success
							} else if strings.HasPrefix(line, "$") {
								col = pal.Text
							} else if strings.HasPrefix(line, "✕") {
								col = pal.Danger
							}
							ui.Text(c, line).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(col).Selectable()
						}
					})
				}
			})
		})
	})
}

func (a *App) renderNewThreadCanvas(c *ui.Context, pal components.Palette, pane *ChatPane, tab *ChatTab) {
	if tab == nil {
		return
	}
	hasRepos := len(a.Repos) > 0
	effectiveMode := tab.NewSessionMode
	if !hasRepos {
		effectiveMode = NewSessionQuick
	} else if tab.TargetWorktreePath != "" && effectiveMode == NewSessionWorktree {
		// Honor legacy callers that only populated TargetWorktreePath.
		effectiveMode = NewSessionExistingWorktree
		tab.NewSessionMode = NewSessionExistingWorktree
	}

	var repo Repo
	var base string
	if hasRepos {
		repo = a.Repos[tab.NewRepoIdx%len(a.Repos)]
		bases := a.repoBranches(repo)
		base = bases[tab.NewBranchIdx%len(bases)]
		if effectiveMode == NewSessionExistingWorktree {
			a.syncExistingWorktreeTarget(tab, repo)
		}
	}
	model := a.syncBlankAgent(tab)

	ui.Column(c.Key("blank-" + tab.ID)).Grow(1).FillWidth().Children(func() {
		ui.Scroll(c).Grow(1).FillWidth().Padding(32, 24).Children(func() {
			ui.Column(c).FillWidth().AlignItems(ui.Center).Children(func() {
				if !hasRepos {
					ui.Column(c.Key("blank-empty-"+tab.ID)).MaxWidth(460).Gap(16).Padding(44, 0, 12, 0).AlignItems(ui.Center).Children(func() {
						ui.Box(c).
							Size(48, 48).
							Radius(14).
							Background(pal.SurfaceMuted).
							Border(1, pal.BorderSubtle).
							Center().
							Children(func() {
								ui.Icon(c, icons.folder).FontSize(20).TextColor(pal.TextMuted)
							})
						ui.Column(c).AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Text(c, a.t(c, "blank.noRepoTitle")).FontSize(16).FontWeight(600).TextColor(pal.Text)
							ui.Text(c, a.t(c, "blank.noRepoSubtitle")).FontSize(12).TextColor(pal.TextMuted).TextAlign(ui.Center)
						})
						if components.SecondaryButton(c, pal, a.t(c, "blank.addRepoCTA"), icons.plus) {
							a.addLocalRepoDialog(c)
						}
					})
					return
				}

				heroIcon := icons.chatIcon
				titleKey := "blank.title"
				subtitleKey := "blank.subtitle"
				switch effectiveMode {
				case NewSessionExistingWorktree:
					heroIcon = icons.branch
					titleKey = "blank.titleExistingWorktree"
					subtitleKey = "blank.subtitleExistingWorktree"
				case NewSessionMainRepo:
					heroIcon = icons.folder
					titleKey = "blank.titleMainRepo"
					subtitleKey = "blank.subtitleMainRepo"
				case NewSessionQuick:
					heroIcon = icons.chatIcon
					titleKey = "blank.titleQuickChat"
					subtitleKey = "blank.subtitleQuickChat"
				}

				ui.Column(c).FillWidth().MaxWidth(580).Gap(18).Padding(28, 0, 12, 0).AlignItems(ui.Center).Children(func() {
					ui.Box(c).
						Size(42, 42).
						Radius(12).
						Background(pal.SurfaceMuted).
						Border(1, pal.BorderSubtle).
						Center().
						Children(func() {
							ui.Icon(c, heroIcon).FontSize(18).TextColor(pal.TextMuted)
						})

					ui.Column(c).AlignItems(ui.Center).Gap(5).Children(func() {
						ui.Text(c, a.t(c, titleKey)).FontSize(16).FontWeight(600).TextColor(pal.Text)
						ui.Text(c, a.t(c, subtitleKey)).FontSize(12).TextColor(pal.TextMuted).TextAlign(ui.Center)
					})

					modeIdx := int(effectiveMode)
					prevMode := modeIdx
					components.Segmented(c.Key("blank-mode-"+tab.ID), pal, &modeIdx, false,
						a.t(c, "blank.modeNewWorktree"),
						a.t(c, "blank.modeExistingWorktree"),
						a.t(c, "blank.modeMainRepo"),
						a.t(c, "blank.modeQuickChat"),
					)
					if modeIdx != prevMode {
						a.focusPane(pane)
						a.SimplePicker.Open = false
						tab.NewSessionMode = NewSessionMode(modeIdx)
						effectiveMode = tab.NewSessionMode
						if effectiveMode == NewSessionExistingWorktree {
							a.syncExistingWorktreeTarget(tab, repo)
						} else {
							tab.clearWorktreeTarget()
						}
					}

					suggestions := []string{
						a.t(c, "blank.suggestion1"),
						a.t(c, "blank.suggestion2"),
						a.t(c, "blank.suggestion3"),
						a.t(c, "blank.suggestion4"),
					}
					ui.Column(c).FillWidth().Gap(8).Padding(4, 0, 0, 0).Children(func() {
						for i := 0; i < len(suggestions); i += 2 {
							ui.Row(c).FillWidth().Gap(8).Children(func() {
								for j := i; j < i+2 && j < len(suggestions); j++ {
									s := suggestions[j]
									btn := ui.ButtonBase(c.Key(fmt.Sprintf("%s-sug-%d", tab.ID, j))).
										Grow(1).
										Padding(9, 13).
										Radius(12).
										Background(pal.Surface).
										Border(1, pal.Border).
										Justify(ui.Start).
										Cursor(ui.CursorPointer).
										Label(s)
									if btn.Hovered() {
										btn.Background(pal.SurfaceMuted).BorderColor(pal.BorderStrong)
									}
									btn.Transition(components.HoverTransition)
									components.ApplyPressScale(btn, 0.985)
									btn.Children(func() {
										ui.Text(c, s).FontSize(12).TextColor(pal.TextSecondary).SingleLine()
									})
									if btn.Clicked() {
										a.focusPane(pane)
										tab.NewPrompt = s
									}
								}
							})
						}
					})
				})
			})
		})

		placeholder := a.t(c, "blank.placeholder")
		switch effectiveMode {
		case NewSessionExistingWorktree:
			if tab.TargetBranch != "" {
				placeholder = a.tf(c, "blank.placeholderExisting", map[string]any{"branch": shortBranchName(tab.TargetBranch)})
			}
		case NewSessionMainRepo:
			placeholder = a.tf(c, "blank.placeholderMainRepo", map[string]any{"repo": repo.Name})
		case NewSessionQuick:
			placeholder = a.t(c, "blank.placeholderQuick")
		}

		ui.Column(c).FillWidth().Padding(8, 22, 16, 22).AlignItems(ui.Center).Shrink(0).Children(func() {
			svc := c.Services()
			surface := components.ComposerSurface(c, pal).MaxWidth(740)
			if dropped := surface.DroppedFiles(); len(dropped) > 0 {
				a.addAttachmentPathsToTab(tab, dropped)
			}
			dragOver := surface.FileDragOver()
			if dragOver {
				surface.Border(1.5, pal.PrimaryBg)
			}
			surface.Children(func() {
				if dragOver {
					ui.Row(c).FillWidth().Padding(4, 6).Radius(8).Background(pal.SurfaceMuted).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, icons.paperclip).FontSize(12).TextColor(pal.TextSecondary)
						ui.Text(c, a.t(c, "chat.dropToAttach")).FontSize(12).FontWeight(500).TextColor(pal.Text).SingleLine()
					})
				}
				if rmID := a.renderAttachmentStrip(c, pal, "new-att-"+tab.ID, tab.Attachments, true); rmID != "" {
					a.removeAttachmentFromTab(tab, rmID)
				}
				area := ui.TextAreaBase(c.Key("new-ta-"+tab.ID), &tab.NewPrompt).
					Label(a.t(c, "blank.placeholder")).
					Placeholder(placeholder).
					PlaceholderColor(pal.TextMuted).
					FontSize(13).
					TextColor(pal.Text).
					Lines(2, 5).
					FillWidth().
					OnPaste(func(text string) bool {
						return a.handleComposerPaste(svc, tab, text)
					}).
					OnTextKey(func(k ui.TextKey) bool {
						if k.Key != ui.KeyEnter {
							return false
						}
						if k.Mods == ui.Cmd {
							next, nextCaret := insertNewlineAtCaret(k.Text(), tab.NewSelStart, tab.NewSelEnd, tab.NewLastLen)
							k.SetText(next)
							tab.NewPromptCaret = nextCaret
							return true
						}
						if k.Mods != 0 {
							return false
						}
						tab.NewPrompt = k.Text()
						a.createThreadInTab(nil, pane, tab)
						if tab.NewPrompt == "" {
							k.SetText("")
						}
						return true
					})
				if tab.NewPromptCaret > 0 {
					area.SetTextSelection(tab.NewPromptCaret, tab.NewPromptCaret)
					tab.NewPromptCaret = 0
				}
				tab.NewSelStart, tab.NewSelEnd = area.TextSelection()
				tab.NewLastLen = len([]rune(tab.NewPrompt))

				if model.Provider == "" {
					a.renderAgentUnavailable(c, pal, "")
				}
				compact := len(a.Panes) > 1 || (a.ShowDiff && a.activeThread() != nil && a.activeThread().hasGitRepo())
				repoLabel := repo.Name
				selectedModelID := tab.NewModelID
				if selectedModelID == "" {
					selectedModelID = a.defaultModelIDFor(model.Provider)
				}
				selectedEffort := tab.NewEffort
				if selectedEffort == "" {
					selectedEffort = a.defaultEffortFor(model.Provider)
				}
				modelLabel := a.composerModelLabel(c, model.Provider, selectedModelID, selectedEffort, len(a.Panes) > 1)
				startLabel := a.t(c, "blank.startWorktree")
				switch effectiveMode {
				case NewSessionExistingWorktree:
					if tab.TargetBranch != "" {
						shortTarget := shortBranchName(tab.TargetBranch)
						startLabel = a.tf(c, "blank.startSessionInWorktree", map[string]any{"branch": truncateRunes(shortTarget, 14)})
					} else {
						startLabel = a.t(c, "blank.startShort")
					}
				case NewSessionMainRepo:
					startLabel = a.t(c, "blank.startMainRepo")
				case NewSessionQuick:
					startLabel = a.t(c, "blank.startQuickChat")
				}
				if compact {
					if parts := strings.Split(repo.Name, "/"); len(parts) > 1 {
						repoLabel = parts[len(parts)-1]
					}
					if len(a.Panes) > 1 {
						startLabel = a.t(c, "blank.startShort")
					}
				}
				ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
					ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
						if components.IconButton(c, pal, a.t(c, "chat.attachFiles"), icons.paperclip, len(tab.Attachments) > 0) {
							a.focusPane(pane)
							a.openAttachmentPickerForTab(c, tab)
						}
						switch effectiveMode {
						case NewSessionQuick:
							ui.Row(c).
								Padding(4, 9).
								Gap(5).
								Radius(components.RadiusControl).
								Background(pal.SurfaceMuted).
								AlignItems(ui.Center).
								Children(func() {
									ui.Icon(c, icons.chatIcon).FontSize(11).TextColor(pal.TextMuted)
									ui.Text(c, a.t(c, "blank.quickChatPill")).FontSize(11).TextColor(pal.TextSecondary).SingleLine()
								})
						case NewSessionMainRepo:
							repoWrap := ui.Box(c.Key("blank-repo-" + tab.ID))
							repoWrap.Children(func() {
								active := a.SimplePicker.Open && a.SimplePicker.Kind == "repo" && a.SimplePicker.TabID == tab.ID
								if components.GhostButton(c, pal, repoLabel+" ▾", icons.folder, pal.TextMuted, active) {
									a.focusPane(pane)
									a.openSimplePicker("repo", pane, tab, repoWrap.Bounds())
								}
							})
							ui.Row(c).
								Padding(4, 9).
								Gap(5).
								Radius(components.RadiusControl).
								Background(pal.SurfaceMuted).
								AlignItems(ui.Center).
								Children(func() {
									ui.Icon(c, icons.folder).FontSize(11).TextColor(pal.TextMuted)
									ui.Text(c, a.tf(c, "blank.mainDirPill", map[string]any{"branch": repo.BaseBranch})).
										Font(pal.EffectiveMonoFont()).
										FontSize(11).
										TextColor(pal.Text).
										SingleLine()
								})
						case NewSessionExistingWorktree:
							repoWrap := ui.Box(c.Key("blank-repo-" + tab.ID))
							repoWrap.Children(func() {
								active := a.SimplePicker.Open && a.SimplePicker.Kind == "repo" && a.SimplePicker.TabID == tab.ID
								if components.GhostButton(c, pal, repoLabel+" ▾", icons.folder, pal.TextMuted, active) {
									a.focusPane(pane)
									a.openSimplePicker("repo", pane, tab, repoWrap.Bounds())
								}
							})
							wtLabel := a.t(c, "blank.noExistingWorktrees")
							if tab.TargetBranch != "" {
								wtLabel = truncateRunes(shortBranchName(tab.TargetBranch), 18)
							}
							wtWrap := ui.Box(c.Key("blank-wt-" + tab.ID))
							wtWrap.Children(func() {
								active := a.SimplePicker.Open && a.SimplePicker.Kind == "worktree" && a.SimplePicker.TabID == tab.ID
								if components.GhostButton(c, pal, wtLabel+" ▾", icons.branch, pal.TextMuted, active) {
									a.focusPane(pane)
									a.openSimplePicker("worktree", pane, tab, wtWrap.Bounds())
								}
							})
						default: // NewSessionWorktree
							repoWrap := ui.Box(c.Key("blank-repo-" + tab.ID))
							repoWrap.Children(func() {
								active := a.SimplePicker.Open && a.SimplePicker.Kind == "repo" && a.SimplePicker.TabID == tab.ID
								if components.GhostButton(c, pal, repoLabel+" ▾", icons.folder, pal.TextMuted, active) {
									a.focusPane(pane)
									a.openSimplePicker("repo", pane, tab, repoWrap.Bounds())
								}
							})
							brWrap := ui.Box(c.Key("blank-br-" + tab.ID))
							brWrap.Children(func() {
								active := a.SimplePicker.Open && a.SimplePicker.Kind == "branch" && a.SimplePicker.TabID == tab.ID
								if components.GhostButton(c, pal, base+" ▾", icons.branch, pal.TextMuted, active) {
									a.focusPane(pane)
									a.openSimplePicker("branch", pane, tab, brWrap.Bounds())
								}
							})
						}
						if model.Provider == "" {
							return
						}
						modelWrap := ui.Box(c.Key("blank-mdl-" + tab.ID))
						modelWrap.Children(func() {
							active := a.ModelPicker.Open && a.ModelPicker.TabID == tab.ID
							if brandGhostButton(c, pal, modelLabel+" ▾", model.Provider, active) {
								a.focusPane(pane)
								a.openModelPicker(pane, tab, true, model.Provider, selectedModelID, selectedEffort, modelWrap.Bounds())
							}
						})
						if !compact {
							modeOpt := a.permissionModeOption(model.Provider, tab.NewMode)
							modeLbl := a.t(c, modeOpt.LabelKey)
							modeCol := pal.TextMuted
							if modeOpt.Danger {
								modeCol = pal.Danger
							}
							modeWrap := ui.Box(c.Key("blank-mode-" + tab.ID))
							modeWrap.Children(func() {
								active := a.SimplePicker.Open && a.SimplePicker.Kind == "mode" && a.SimplePicker.TabID == tab.ID
								if components.GhostButton(c, pal, modeLbl+" ▾", icons.shield, modeCol, active) {
									a.focusPane(pane)
									a.openSimplePicker("mode", pane, tab, modeWrap.Bounds())
								}
							})
						}
					})

					ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
						if model.Provider == "" {
							return
						}
						if !compact {
							components.Keycap(c, pal, "↵", false)
						}
						if components.PrimaryButton(c, pal, startLabel, icons.send) {
							a.createThreadInTab(c, pane, tab)
						}
					})
				})
			})
		})
	})
}

func (a *App) renderEmptyThreadCanvas(c *ui.Context, pal components.Palette, pane *ChatPane, tab *ChatTab, t *Thread) {
	agentName := strings.TrimSpace(t.ModelLabel)
	if agentName == "" {
		switch t.Provider {
		case ProviderAntigravity:
			agentName = "Antigravity"
		case ProviderCodex:
			agentName = "Codex"
		case ProviderOpenCode:
			agentName = "OpenCode"
		case ProviderHermes:
			agentName = "Hermes"
		default:
			agentName = "Claude"
		}
	}
	repoName := ""
	if r := a.repoByID(t.RepoID); r != nil {
		repoName = r.Name
	}

	ui.Scroll(c.Key("empty-thread-"+tab.ID)).Fill().Padding(24, 22).Children(func() {
		ui.Column(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Column(c).
				FillWidth().
				MaxWidth(580).
				Gap(18).
				Padding(52, 0, 16, 0).
				AlignItems(ui.Center).
				Transition(components.DisclosureTransition).
				Children(func() {
					// Focal rounded provider emblem.
					ui.Box(c).
						Size(48, 48).
						Radius(14).
						Background(pal.SurfaceMuted).
						Border(1, pal.BorderSubtle).
						Shadow(0, 1, 2, 0, pal.ShadowSoft).
						Center().
						Children(func() {
							renderProviderIcon(c, t.Provider, 22, pal)
						})

					// Title, workspace context badge, and subtitle.
					ui.Column(c).AlignItems(ui.Center).Gap(6).Children(func() {
						emptyTitle := a.tf(c, "chat.emptyTitle", map[string]any{"branch": t.shortBranch()})
						emptySubtitle := a.tf(c, "chat.emptySubtitle", map[string]any{"agent": agentName})
						switch {
						case t.isQuickChat():
							emptyTitle = a.t(c, "chat.emptyTitleQuick")
							emptySubtitle = a.tf(c, "chat.emptySubtitleQuick", map[string]any{"agent": agentName})
						case t.isMainRepo():
							emptyTitle = a.tf(c, "chat.emptyTitleMainRepo", map[string]any{"repo": repoName, "branch": t.shortBranch()})
							emptySubtitle = a.tf(c, "chat.emptySubtitleMainRepo", map[string]any{"agent": agentName})
						}
						ui.Text(c, emptyTitle).
							FontSize(17).
							FontWeight(500).
							TextColor(pal.Text)

						if repoName != "" {
							ui.Row(c).
								Padding(3, 10).
								Gap(6).
								Radius(components.RadiusPill).
								Background(pal.SurfaceMuted).
								Border(1, pal.BorderSubtle).
								AlignItems(ui.Center).
								Children(func() {
									ui.Icon(c, icons.folder).FontSize(11).TextColor(pal.TextMuted)
									ui.Text(c, repoName).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.TextSecondary).SingleLine()
									ui.Text(c, "·").FontSize(11).TextColor(pal.TextMuted).SingleLine()
									ui.Text(c, agentName).FontSize(11).TextColor(pal.TextSecondary).SingleLine()
								})
						}

						if t.WorktreeCreating {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Padding(2, 0, 0, 0).Children(func() {
								ui.Spinner(c).FontSize(11).TextColor(pal.TextMuted)
								ui.Text(c, a.tf(c, "chat.emptyCreating", map[string]any{"branch": t.Branch})).
									FontSize(12).
									TextColor(pal.TextMuted).
									Opacity(components.LivePulseOpacity(c))
							})
						} else {
							ui.Text(c, emptySubtitle).
								FontSize(12).
								TextColor(pal.TextMuted)
						}
					})

					// 2x2 quick-start prompt cards tailored to a freshly opened worktree.
					type quickPrompt struct {
						icon *ui.SVG
						text string
					}
					prompts := []quickPrompt{
						{icons.search, a.t(c, "chat.emptyPrompt1")},
						{icons.branch, a.t(c, "chat.emptyPrompt2")},
						{icons.terminal, a.t(c, "chat.emptyPrompt3")},
						{icons.edit, a.t(c, "chat.emptyPrompt4")},
					}
					ui.Column(c).FillWidth().Gap(8).Padding(6, 0, 0, 0).Children(func() {
						for i := 0; i < len(prompts); i += 2 {
							ui.Row(c).FillWidth().Gap(8).Children(func() {
								for j := i; j < i+2 && j < len(prompts); j++ {
									p := prompts[j]
									btn := ui.ButtonBase(c.Key(fmt.Sprintf("%s-empty-sug-%d", tab.ID, j))).
										Grow(1).
										MinWidth(0).
										Padding(10, 12).
										Radius(12).
										Background(pal.Surface).
										Border(1, pal.Border).
										Shadow(0, 1, 2, 0, pal.ShadowSoft).
										Gap(8).
										AlignItems(ui.Center).
										Justify(ui.Start).
										Cursor(ui.CursorPointer).
										Label(p.text).
										Transition(components.HoverTransition)
									if btn.Hovered() {
										btn.Background(pal.SurfaceMuted).BorderColor(pal.BorderStrong)
									}
									components.ApplyPressScale(btn, 0.985)
									btn.Children(func() {
										ui.Icon(c, p.icon).FontSize(12).TextColor(pal.TextMuted).Shrink(0)
										ui.Text(c, p.text).
											FontSize(12).
											TextColor(pal.TextSecondary).
											SingleLine().
											Grow(1).
											MinWidth(0)
									})
									if btn.Clicked() {
										a.focusPane(pane)
										tab.ComposerInput = p.text
									}
								}
							})
						}
					})

					// Subtle keyboard-shortcut footer matching Arc UI keycap language.
					ui.Row(c).Gap(14).Padding(4, 0, 0, 0).AlignItems(ui.Center).Children(func() {
						hints := []struct {
							key string
							lbl string
						}{
							{"⌘K", a.t(c, "chat.emptyHintCmdK")},
							{"⌃`", a.t(c, "chat.emptyHintTerm")},
							{"⌘D", a.t(c, "chat.emptyHintDiff")},
							{"⌘↵", a.t(c, "chat.emptyHintNewline")},
						}
						for _, h := range hints {
							ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
								components.Keycap(c, pal, h.key, false)
								ui.Text(c, h.lbl).FontSize(11).TextColor(pal.TextMuted).SingleLine()
							})
						}
					})
				})
		})
	})
}

func (a *App) renderMessage(c *ui.Context, pal components.Palette, pane *ChatPane, tab *ChatTab, t *Thread, m *Message, isLast bool) {
	prevThread := a.renderingThread
	prevWorktree := a.renderingWorktreePath
	a.renderingThread = t
	if t != nil {
		a.renderingWorktreePath = t.WorktreePath
	}
	defer func() {
		a.renderingThread = prevThread
		a.renderingWorktreePath = prevWorktree
	}()

	if m.IsUser {
		ui.Row(c.Key(m.ID)).FillWidth().Children(func() {
			ui.Spacer(c)
			ui.Column(c).
				MaxWidth(540).
				Padding(10, 15).
				Gap(8).
				Radius(18).
				Background(pal.SurfaceMuted).
				Border(1, pal.BorderSubtle).
				Children(func() {
					if len(m.Attachments) > 0 {
						a.renderAttachmentStrip(c, pal, "msg-att-"+m.ID, m.Attachments, false)
					}
					if strings.TrimSpace(m.Text) != "" {
						ui.Text(c, m.Text).Selectable().FontSize(13).TextColor(pal.Text)
					}
				})
		})
		return
	}

	msgCol := ui.Column(c.Key(m.ID)).FillWidth().Gap(10)
	msgHovered := msgCol.Hovered()
	msgCol.Children(func() {
		// Unified Orca-style 2-level work-log ("Worked for Xs" + hairline ->
		// categorized tool summary -> single vertical rail holding both Reasoning
		// and tool calls) sits cleanly above the final Markdown answer.
		if m.ThinkingLive || m.Reasoning != nil || m.Tools != nil {
			a.renderWorkLog(c, pal, m)
		}

		if len(m.PlanSteps) > 0 {
			a.renderPlanCard(c, pal, m)
		}

		displayText := displayMessageText(t, m)
		if displayText != "" {
			markdown.View(c, displayText, &a.MarkdownOpts).FontWeight(300)
			a.renderMessageImageGallery(c, pal, t, m, displayText)
		}

		pending := m.pendingApproval()
		for _, ap := range m.Approvals {
			if ap.State == ApprovalPending && ap != pending {
				continue
			}
			tool := approvalTool(m, ap)
			if tool != nil && (ap.State == ApprovalApproved && tool.Approval == "approved" ||
				ap.State == ApprovalDenied && tool.Approval == "denied") {
				continue
			}
			a.renderApprovalCard(c, pal, pane, t, m, ap)
		}

		hasText := strings.TrimSpace(displayText) != ""
		if !m.ThinkingLive && hasText {
			canRetry := isLast && t.Status != StatusRunning && lastUserPrompt(t) != ""
			actions := ui.Row(c.Key("msg-act-" + m.ID)).Gap(4).AlignItems(ui.Center)
			actOp := float32(0.48)
			if msgHovered || actions.Hovered() {
				actOp = 1
			}
			components.ApplyHoverFade(actions, actOp)
			actions.Children(func() {
				copyKey := "msg-copy-" + m.ID
				msgCopied := a.isCopied(c, copyKey)
				copyBtn := ui.ButtonBase(c.Key("copy-msg-"+m.ID)).
					Padding(3, 7).
					Radius(7).
					Gap(5).
					AlignItems(ui.Center).
					Cursor(ui.CursorPointer).
					Label(a.t(c, "chat.copyResponse")).
					Transition(components.HoverTransition)
				if msgCopied {
					copyBtn.Background(pal.SuccessBg)
				} else if copyBtn.Hovered() {
					copyBtn.Background(pal.SurfaceHover)
				}
				components.ApplyPressScale(copyBtn, 0.96)
				copyBtn.Children(func() {
					ic := icons.copyIcon
					fg := pal.TextMuted
					lbl := a.t(c, "chat.copyResponse")
					if msgCopied {
						ic = icons.check
						fg = pal.Success
						lbl = a.t(c, "common.copied")
					}
					ui.Icon(c, ic).FontSize(11).TextColor(fg).ContentTransition(ui.ContentTransition{})
					ui.Text(c, lbl).FontSize(11).TextColor(fg).SingleLine()
				})
				if copyBtn.Clicked() {
					c.WriteClipboard(displayText)
					a.markCopied(c, copyKey)
				}

				if canRetry {
					retryBtn := ui.ButtonBase(c.Key("retry-msg-"+m.ID)).
						Padding(3, 7).
						Radius(7).
						Gap(5).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Label(a.t(c, "chat.retryResponse")).
						Transition(components.HoverTransition)
					if retryBtn.Hovered() {
						retryBtn.Background(pal.SurfaceHover)
					}
					components.ApplyPressScale(retryBtn, 0.96)
					retryBtn.Children(func() {
						ui.Icon(c, icons.refresh).FontSize(11).TextColor(pal.TextMuted)
						ui.Text(c, a.t(c, "chat.retryResponse")).FontSize(11).TextColor(pal.TextMuted).SingleLine()
					})
					if retryBtn.Clicked() {
						a.retryLastPrompt(c, pane, tab, t)
					}
				}

				a.renderUsage(c, pal, m.Usage)
			})
		}
		if !m.ThinkingLive && !hasText {
			a.renderUsage(c, pal, m.Usage)
		}

		if m.InlineDiff != nil {
			if files := inlineDiffFiles(t, m.InlineDiff); len(files) > 0 {
				a.renderChangedFilesCard(c, pal, pane, t, m, m.InlineDiff, files)
			}
		}

		if m.CreatedPR != nil {
			a.renderCreatedPRRow(c, pal, m.CreatedPR)
		}
	})
}

func displayMessageText(t *Thread, m *Message) string {
	if m == nil || m.IsUser || m.Text == "" {
		return ""
	}
	if t != nil && t.Provider == ProviderCodex && strings.Contains(m.Text, "::") {
		clean, _ := agent.ExtractCodexDirectives(m.Text)
		return clean
	}
	return m.Text
}

func lastUserPrompt(t *Thread) string {
	if t == nil {
		return ""
	}
	for i := len(t.Messages) - 1; i >= 0; i-- {
		if t.Messages[i].IsUser && strings.TrimSpace(t.Messages[i].Text) != "" {
			return strings.TrimSpace(t.Messages[i].Text)
		}
	}
	return ""
}

func (a *App) retryLastPrompt(c *ui.Context, pane *ChatPane, tab *ChatTab, t *Thread) {
	prompt := lastUserPrompt(t)
	if prompt == "" || t == nil {
		return
	}
	a.focusPane(pane)
	tab.ComposerInput = prompt
	a.sendMessageInTab(c, pane, tab)
}

func isCommandTool(item *ToolCallItem) bool {
	if item == nil {
		return false
	}
	if item.Kind == "command" || item.ExitCode != nil || strings.TrimSpace(item.command) != "" {
		return true
	}
	low := strings.ToLower(strings.TrimSpace(item.Label))
	return low == "shell" || low == "bash" ||
		strings.HasPrefix(low, "shell ") || strings.HasPrefix(low, "bash ") ||
		strings.HasPrefix(low, "run ") || strings.HasPrefix(low, "run_command") || strings.HasPrefix(low, "running ")
}

func countRealTools(g *ToolCallGroup) int {
	if g == nil {
		return 0
	}
	n := 0
	for _, it := range g.Items {
		if it.Kind != "reasoning" {
			n++
		}
	}
	return n
}

func (a *App) localizedToolGroupLabel(c *ui.Context, g *ToolCallGroup) string {
	n := countRealTools(g)
	if n == 0 {
		return g.Label
	}
	running := false
	var otherCount, editCount, cmdCount int
	for _, it := range g.Items {
		if it.Kind == "reasoning" {
			continue
		}
		if it.Running {
			running = true
		}
		switch {
		case isCommandTool(it):
			cmdCount++
		case it.Kind == "edit":
			editCount++
		default:
			otherCount++
		}
	}
	if running {
		if n == 1 {
			return a.t(c, "chat.usingToolOne")
		}
		return a.tf(c, "chat.usingTools", map[string]any{"count": n})
	}
	var parts []string
	if otherCount == 1 {
		parts = append(parts, a.t(c, "chat.summaryUsedToolOne"))
	} else if otherCount > 1 {
		parts = append(parts, a.tf(c, "chat.summaryUsedTools", map[string]any{"count": otherCount}))
	}
	if editCount == 1 {
		parts = append(parts, a.t(c, "chat.summaryEditedFileOne"))
	} else if editCount > 1 {
		parts = append(parts, a.tf(c, "chat.summaryEditedFiles", map[string]any{"count": editCount}))
	}
	if cmdCount == 1 {
		parts = append(parts, a.t(c, "chat.summaryRanCmdOne"))
	} else if cmdCount > 1 {
		parts = append(parts, a.tf(c, "chat.summaryRanCmds", map[string]any{"count": cmdCount}))
	}
	if len(parts) > 0 {
		return strings.Join(parts, a.t(c, "chat.summarySep"))
	}
	if n == 1 {
		return a.t(c, "chat.usedToolOne")
	}
	return a.tf(c, "chat.usedTools", map[string]any{"count": n})
}

func (a *App) localizedToolMeta(c *ui.Context, meta string) string {
	switch meta {
	case "running":
		return a.t(c, "chat.toolRunning")
	case "done":
		return a.t(c, "chat.toolDone")
	case "stopped":
		return a.t(c, "chat.toolStopped")
	case "denied":
		return a.t(c, "chat.denyStatus")
	default:
		return meta
	}
}

func activeWorkPreview(g *ToolCallGroup) string {
	if g == nil || len(g.Items) == 0 {
		return ""
	}
	// Prefer the most recently started still-running tool/command; otherwise fall
	// back to the latest completed tool/command while the turn is still working.
	var latest string
	for i := len(g.Items) - 1; i >= 0; i-- {
		it := g.Items[i]
		if it.Kind == "reasoning" {
			continue
		}
		lbl := strings.TrimSpace(it.Label)
		if lbl == "" {
			continue
		}
		if it.Running {
			return lbl
		}
		if latest == "" {
			latest = lbl
		}
	}
	return latest
}

func (a *App) workDurationFor(m *Message) string {
	if strings.TrimSpace(m.WorkDuration) != "" {
		return strings.TrimSpace(m.WorkDuration)
	}
	if m.Reasoning != nil && strings.TrimSpace(m.Reasoning.Duration) != "" {
		return strings.TrimSpace(m.Reasoning.Duration)
	}
	return "1s"
}

// renderWorkLog renders the Orca-style collapsible turn work-log:
// Level 0: "Worked for Xs ⌄" + full-width subtle hairline.
// Level 1: "🔧 Used X tools, edited Y files, ran Z commands ⌄"
// Level 2: Single vertical left guide rail containing interleaved "🧠 Reasoning"
// prose (inline Markdown) and tool/command items (scrollable monospace cards).
func (a *App) renderWorkLog(c *ui.Context, pal components.Palette, m *Message) {
	hasTools := countRealTools(m.Tools) > 0
	hasInterleavedReasoning := false
	if m.Tools != nil {
		for _, it := range m.Tools.Items {
			if it.Kind == "reasoning" {
				hasInterleavedReasoning = true
				break
			}
		}
	}
	hasReasoning := hasInterleavedReasoning || (m.Reasoning != nil && len(m.Reasoning.Steps) > 0)
	// Start live turns expanded by default, but never lock them open once the user collapses them.
	expanded := (m.ThinkingLive && !m.WorkLiveCollapsed) || (!m.ThinkingLive && m.WorkOpen)

	ui.Column(c.Key("work-" + m.ID)).FillWidth().Gap(6).Children(func() {
		// Level 0: Full-width subtle hairline under the flush-left duration header.
		ui.Row(c).
			FillWidth().
			Padding(0, 0, 6, 0).
			BorderWidth(0, 0, 1, 0).
			BorderColor(pal.BorderSubtle).
			AlignItems(ui.Center).
			Children(func() {
				if m.ThinkingLive {
					lbl := a.t(c, "chat.working")
					trig := ui.ButtonBase(c.Key("work-hdr-"+m.ID)).
						FillWidth().
						Justify(ui.Start).
						Padding(3, 6, 3, 2).
						Radius(6).
						Gap(6).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Label(lbl).
						Transition(components.HoverTransition)
					if trig.Hovered() {
						trig.Background(pal.SurfaceHover)
					}
					trig.Children(func() {
						components.TextShimmer(c, pal, lbl, false, 12, 400)
						if hasTools || hasReasoning {
							components.AnimatedChevron(c, icons.chevronR, expanded, 11, pal.TextMuted)
						}
					})
					if trig.Clicked() && (hasTools || hasReasoning) {
						m.WorkLiveCollapsed = !m.WorkLiveCollapsed
					}
					return
				}
				lbl := a.tf(c, "chat.workedFor", map[string]any{"duration": a.workDurationFor(m)})
				trig := ui.ButtonBase(c.Key("work-hdr-"+m.ID)).
					FillWidth().
					Justify(ui.Start).
					Padding(3, 6, 3, 2).
					Radius(6).
					Gap(5).
					AlignItems(ui.Center).
					Cursor(ui.CursorPointer).
					Label(lbl).
					Transition(components.HoverTransition)
				if trig.Hovered() {
					trig.Background(pal.SurfaceHover)
				}
				trig.Children(func() {
					ui.Text(c, lbl).FontSize(12).TextColor(pal.TextMuted).SingleLine()
					components.AnimatedChevron(c, icons.chevronR, expanded, 11, pal.TextMuted)
				})
				if trig.Clicked() {
					m.WorkOpen = !m.WorkOpen
					if m.WorkOpen {
						if hasTools && m.Tools != nil {
							m.Tools.Open = true
						} else if hasReasoning {
							if hasInterleavedReasoning && m.Tools != nil {
								for _, it := range m.Tools.Items {
									if it.Kind == "reasoning" {
										it.Open = true
									}
								}
							} else if m.Reasoning != nil {
								m.Reasoning.Open = true
							}
						}
					}
				}
			})

		if !expanded {
			return
		}

		// When a turn has only Reasoning (no tools), expand Reasoning directly under the hairline.
		if !hasTools {
			if hasReasoning {
				ui.Column(c).
					FillWidth().
					Margin(0, 0, 2, 6).
					Padding(1, 0, 1, 12).
					BorderWidth(0, 0, 0, 1).
					BorderColor(pal.BorderSubtle).
					Gap(4).
					Children(func() {
						if hasInterleavedReasoning {
							for _, item := range m.Tools.Items {
								if item.Kind == "reasoning" {
									a.renderReasoningTextRow(c, pal, item.ID, item.Detail, &item.Open)
								}
							}
						} else if m.Reasoning != nil {
							a.renderReasoningTextRow(c, pal, m.Reasoning.ID, strings.Join(m.Reasoning.Steps, "\n\n"), &m.Reasoning.Open)
						}
					})
			}
			return
		}

		// Level 1: Categorized monochrome wrench summary row + live active tool/command shimmer preview.
		g := m.Tools
		groupLabel := a.localizedToolGroupLabel(c, g)
		railOpen := g.Open
		livePreview := ""
		if m.ThinkingLive {
			livePreview = activeWorkPreview(g)
		}
		ui.Column(c.Key(g.ID)).FillWidth().Gap(3).Transition(components.DisclosureTransition).Children(func() {
			hdr := ui.ButtonBase(c).
				FillWidth().
				Justify(ui.Start).
				Padding(3, 8, 3, 2).
				Radius(7).
				Gap(8).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				Label(groupLabel).
				Transition(components.HoverTransition)
			if hdr.Hovered() {
				hdr.Background(pal.SurfaceHover)
			}
			hdr.Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
					ui.Icon(c, icons.wrench).FontSize(13).TextColor(pal.TextMuted)
					ui.Text(c, groupLabel).FontSize(12).TextColor(pal.TextMuted).SingleLine()
					components.AnimatedChevron(c, icons.chevronR, railOpen, 11, pal.TextMuted)
				})
				if livePreview != "" {
					components.TextShimmer(c, pal, livePreview, true, 11.5, 400).Grow(1).MinWidth(0)
				}
			})
			if hdr.Clicked() {
				g.Open = !g.Open
			}

			if !railOpen {
				return
			}

			// Level 2: Single vertical timeline rail holding interleaved Reasoning + tool rows.
			ui.Column(c.Key("rail-"+g.ID)).
				FillWidth().
				Margin(2, 0, 2, 6).
				Padding(1, 0, 1, 12).
				BorderWidth(0, 0, 0, 1).
				BorderColor(pal.BorderSubtle).
				Gap(2).
				Transition(components.DisclosureTransition).
				Children(func() {
					if !hasInterleavedReasoning && m.Reasoning != nil && len(m.Reasoning.Steps) > 0 {
						a.renderReasoningTextRow(c, pal, m.Reasoning.ID, strings.Join(m.Reasoning.Steps, "\n\n"), &m.Reasoning.Open)
					}
					for _, item := range g.Items {
						if item.Kind == "reasoning" {
							a.renderReasoningTextRow(c, pal, item.ID, item.Detail, &item.Open)
							continue
						}
						a.renderToolRailItem(c, pal, item)
					}
				})
		})
	})
}

// renderReasoningTextRow renders a compact "🧠 Reasoning ⌄" row inside the work
// timeline rail, expanding into borderless muted Markdown prose with inline code
// pills directly beneath the header (matching Orca).
func (a *App) renderReasoningTextRow(c *ui.Context, pal components.Palette, key, text string, open *bool) {
	lbl := a.t(c, "chat.reasoning")
	body := strings.TrimSpace(text)
	hasBody := body != ""
	isOpen := hasBody && open != nil && *open

	ui.Column(c.Key(key)).FillWidth().Gap(2).Children(func() {
		row := ui.ButtonBase(c).
			FillWidth().
			Justify(ui.Start).
			Padding(4, 8).
			Radius(7).
			Gap(6).
			AlignItems(ui.Center).
			Cursor(ui.CursorPointer).
			Label(lbl).
			Transition(components.HoverTransition)
		if hasBody && row.Hovered() {
			row.Background(pal.SurfaceHover)
		}
		row.Children(func() {
			ui.Icon(c, icons.brain).FontSize(12).TextColor(pal.TextMuted).Shrink(0)
			ui.Text(c, lbl).FontSize(12).TextColor(pal.TextMuted).SingleLine()
			if hasBody {
				components.AnimatedChevron(c, icons.chevronR, isOpen, 11, pal.TextMuted)
			}
		})
		if row.Clicked() && hasBody && open != nil {
			*open = !*open
		}

		if isOpen {
			ui.Box(c.Key("rs-body-"+key)).Padding(2, 8, 8, 22).FillWidth().Transition(components.DisclosureTransition).Children(func() {
				markdown.View(c, body, &a.ReasoningMDOpts)
			})
		}
	})
}

func (a *App) renderToolRailItem(c *ui.Context, pal components.Palette, item *ToolCallItem) {
	ic := icons.wrench
	icColor := pal.TextMuted
	isCmd := isCommandTool(item)
	switch {
	case item.Kind == "status":
		ic = icons.info
	case item.Kind == "subagent":
		ic = icons.sparkles
	case isCmd:
		ic = icons.terminal
	case item.Kind == "edit":
		ic = icons.edit
	case item.Kind == "search":
		ic = icons.search
	case item.Kind == "file":
		ic = icons.file
	}
	if item.Failed {
		icColor = pal.Danger
	}
	detail := strings.TrimSpace(item.Detail)
	hasDetail := detail != ""
	padLeft := float32(8)
	if item.ParentID != "" {
		padLeft = 24
	}

	ui.Column(c.Key(item.ID)).FillWidth().Gap(3).Children(func() {
		row := ui.ButtonBase(c).
			FillWidth().
			Padding(4, 8, 4, padLeft).
			Radius(7).
			Justify(ui.SpaceBetween).
			AlignItems(ui.Center).
			Gap(10).
			Cursor(ui.CursorPointer).
			Label(item.Label).
			Transition(components.HoverTransition)
		if row.Hovered() {
			row.Background(pal.SurfaceHover)
		}
		row.Children(func() {
			ui.Row(c).Gap(7).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
				ui.Icon(c, ic).FontSize(12).TextColor(icColor).Shrink(0)
				if item.Running {
					fs := float32(12)
					if isCmd {
						fs = 11.5
					}
					components.TextShimmer(c, pal, item.Label, isCmd, fs, 400).Grow(1).MinWidth(0)
				} else {
					lblCol := pal.Text
					if item.Kind == "status" {
						lblCol = pal.TextMuted
					} else if !isCmd {
						lblCol = pal.TextSecondary
					}
					lblText := ui.Text(c, item.Label).FontSize(12).TextColor(lblCol).SingleLine().Grow(1).MinWidth(0)
					if isCmd {
						lblText.Font(pal.EffectiveMonoFont()).FontSize(11.5)
					}
				}
			})
			ui.Row(c).Gap(7).AlignItems(ui.Center).Shrink(0).Children(func() {
				if item.Approval == "approved" {
					ui.Text(c, a.t(c, "chat.approvedBadge")).
						FontSize(11).
						TextColor(pal.Success).
						SingleLine()
				} else if item.Approval == "denied" {
					ui.Text(c, a.t(c, "chat.deniedBadge")).
						FontSize(11).
						TextColor(pal.Danger).
						SingleLine()
				}
				if item.Running {
					if meta := a.localizedToolMeta(c, item.Meta); meta != "" {
						ui.Text(c, meta).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.TextMuted).SingleLine()
					}
					ui.Spinner(c).FontSize(11).TextColor(pal.TextMuted)
				} else if item.ExitCode != nil {
					code := *item.ExitCode
					codeCol := pal.TextMuted
					if code != 0 {
						codeCol = pal.Danger
					}
					ui.Text(c, a.tf(c, "chat.exitCode", map[string]any{"code": code})).
						FontSize(11).
						TextColor(codeCol).
						SingleLine()
				} else if item.Failed {
					ui.Text(c, a.t(c, "chat.toolFailed")).
						FontSize(11).
						FontWeight(500).
						TextColor(pal.Danger).
						SingleLine()
				} else if meta := a.localizedToolMeta(c, item.Meta); meta != "" && meta != a.t(c, "chat.toolDone") {
					ui.Text(c, meta).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.TextMuted).SingleLine()
				}
				if hasDetail {
					components.AnimatedChevron(c, icons.chevronR, item.Open, 11, pal.TextMuted)
				}
			})
		})
		if row.Clicked() && hasDetail {
			item.Open = !item.Open
		}

		if item.Open && hasDetail {
			// Orca-style bordered scrollable monospace output card aligned beneath the row text.
			ui.Box(c.Key("tool-card-"+item.ID)).Padding(4, 0, 8, 22).FillWidth().Transition(components.DisclosureTransition).Children(func() {
				ui.Box(c).
					FillWidth().
					Radius(10).
					Background(pal.Stage).
					Border(1, pal.BorderSubtle).
					Clip().
					Children(func() {
						ui.Scroll(c.Key("tool-out-"+item.ID)).
							MaxHeight(220).
							FillWidth().
							Padding(10, 12).
							Children(func() {
								ui.Text(c, detail).
									Font(pal.EffectiveMonoFont()).
									FontSize(11).
									LineHeight(1.45).
									TextColor(pal.TextSecondary).
									Selectable()
							})
					})
			})
		}
	})
}

func (a *App) renderUsage(c *ui.Context, pal components.Palette, usage *MessageUsage) {
	if summary := a.formatUsageSummary(c, usage); summary != "" {
		ui.Text(c, summary).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.TextMuted).SingleLine()
	}
}

func (a *App) formatUsageSummary(c *ui.Context, u *MessageUsage) string {
	if u == nil || (u.TotalTokens <= 0 && u.CostUSD <= 0) {
		return ""
	}
	var countStr string
	switch {
	case u.TotalTokens >= 1_000_000:
		countStr = fmt.Sprintf("%.1fM", float64(u.TotalTokens)/1_000_000)
	case u.TotalTokens >= 1_000:
		countStr = fmt.Sprintf("%.1fk", float64(u.TotalTokens)/1_000)
	default:
		countStr = fmt.Sprintf("%d", u.TotalTokens)
	}
	var parts []string
	if u.TotalTokens > 0 {
		parts = append(parts, a.tf(c, "chat.tokensUsed", map[string]any{"count": countStr}))
	}
	if u.ThinkingTokens > 0 {
		parts = append(parts, a.tf(c, "chat.thinkingTokensUsed", map[string]any{"count": u.ThinkingTokens}))
	}
	if u.CostUSD >= 0.005 {
		parts = append(parts, fmt.Sprintf("$%.2f", u.CostUSD))
	} else if u.CostUSD > 0 {
		parts = append(parts, fmt.Sprintf("$%.4f", u.CostUSD))
	}
	return strings.Join(parts, " · ")
}

func (a *App) renderPlanCard(c *ui.Context, pal components.Palette, m *Message) {
	if len(m.PlanSteps) == 0 {
		return
	}
	doneCount := 0
	for _, st := range m.PlanSteps {
		if st.Status == "done" {
			doneCount++
		}
	}
	title := a.t(c, "chat.planTitle")
	progress := fmt.Sprintf("%d/%d", doneCount, len(m.PlanSteps))

	components.Card(c.Key("plan-"+m.ID), pal).Padding(8, 12).Gap(6).Children(func() {
		hdr := ui.ButtonBase(c.Key("plan-hdr-"+m.ID)).
			FillWidth().
			Padding(2, 4).
			Radius(6).
			Justify(ui.SpaceBetween).
			AlignItems(ui.Center).
			Gap(8).
			Cursor(ui.CursorPointer).
			Label(title + " " + progress).
			Transition(components.HoverTransition)
		if hdr.Hovered() {
			hdr.Background(pal.SurfaceHover)
		}
		hdr.Children(func() {
			ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icons.listChecks).FontSize(13).TextColor(pal.TextMuted).Shrink(0)
				ui.Text(c, title).FontSize(12).FontWeight(500).TextColor(pal.TextSecondary).SingleLine()
				ui.Text(c, progress).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.TextMuted).SingleLine()
			})
			components.AnimatedChevron(c, icons.chevronR, m.PlanOpen, 11, pal.TextMuted)
		})
		if hdr.Clicked() {
			m.PlanOpen = !m.PlanOpen
		}

		if !m.PlanOpen {
			return
		}

		ui.Column(c).FillWidth().Padding(2, 4, 2, 4).Gap(5).Children(func() {
			for i, st := range m.PlanSteps {
				ui.Row(c.Key(fmt.Sprintf("ps-%s-%d", m.ID, i))).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					switch st.Status {
					case "done":
						ui.Icon(c, icons.check).FontSize(12).TextColor(pal.Success).Shrink(0)
						ui.Text(c, st.Title).FontSize(12).TextColor(pal.TextMuted).SingleLine().Grow(1).MinWidth(0)
					case "in_progress":
						ui.Box(c).Size(7, 7).Margin(0, 2, 0, 3).Radius(4).Background(pal.PrimaryBg).Shrink(0)
						if m.ThinkingLive {
							components.TextShimmer(c, pal, st.Title, false, 12, 500).Grow(1).MinWidth(0)
						} else {
							ui.Text(c, st.Title).FontSize(12).FontWeight(500).TextColor(pal.Text).SingleLine().Grow(1).MinWidth(0)
						}
					case "failed":
						ui.Icon(c, icons.alertCircle).FontSize(12).TextColor(pal.Danger).Shrink(0)
						ui.Text(c, st.Title).FontSize(12).TextColor(pal.Danger).SingleLine().Grow(1).MinWidth(0)
					default: // pending / skipped
						ui.Box(c).Size(7, 7).Margin(0, 2, 0, 3).Radius(4).Border(1.2, pal.BorderStrong).Shrink(0)
						ui.Text(c, st.Title).FontSize(12).TextColor(pal.TextSecondary).SingleLine().Grow(1).MinWidth(0)
					}
				})
			}
		})
	})
}

func (a *App) renderCreatedPRRow(c *ui.Context, pal components.Palette, pr *PRBadge) {
	if pr == nil || pr.URL == "" {
		return
	}
	prRef := pr.Repo + "#" + pr.Number
	summary := a.tf(c, "chat.createdPR", map[string]any{"pr": prRef})
	if pr.Title != "" {
		summary += " · " + pr.Title
	}

	row := ui.ButtonBase(c.Key("pr-"+prRef)).
		FillWidth().
		Padding(6, 10).
		Radius(8).
		Justify(ui.SpaceBetween).
		AlignItems(ui.Center).
		Gap(8).
		Cursor(ui.CursorPointer).
		Label(summary).
		Transition(components.HoverTransition)
	if row.Hovered() {
		row.Background(pal.SurfaceHover)
	}
	components.ApplyPressScale(row, 0.995)
	row.Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
			ui.Icon(c, icons.pullRequest).FontSize(13).TextColor(pal.Success).Shrink(0)
			ui.Text(c, summary).FontSize(12.5).FontWeight(400).TextColor(pal.TextSecondary).SingleLine().Grow(1).MinWidth(0)
		})
		ui.Icon(c, icons.external).FontSize(11).TextColor(pal.TextMuted).Shrink(0)
	})
	if row.Clicked() {
		a.openExternalURL(pr.URL)
	}
}

func inlineDiffFiles(t *Thread, block *InlineDiffBlock) []*DiffFile {
	if block == nil {
		return nil
	}
	if len(block.Files) > 0 {
		var liveByPath map[string]*DiffFile
		if t != nil && len(t.Files) > 0 {
			liveByPath = make(map[string]*DiffFile, len(t.Files))
			for _, f := range t.Files {
				liveByPath[f.Path] = f
			}
		}
		out := make([]*DiffFile, 0, len(block.Files))
		for _, sf := range block.Files {
			if live, ok := liveByPath[sf.Path]; ok {
				out = append(out, live)
			} else {
				out = append(out, sf)
			}
		}
		return out
	}
	if t == nil || len(t.Files) == 0 {
		return nil
	}
	if len(block.Paths) == 0 {
		return t.Files
	}
	allowed := make(map[string]struct{}, len(block.Paths))
	for _, p := range block.Paths {
		allowed[p] = struct{}{}
	}
	scoped := make([]*DiffFile, 0, len(block.Paths))
	for _, f := range t.Files {
		if _, ok := allowed[f.Path]; ok {
			scoped = append(scoped, f)
		}
	}
	return scoped
}

func changedFileDirAndExt(relPath string) (dir string, ext string, isCode bool) {
	cleaned := strings.TrimPrefix(strings.ReplaceAll(relPath, "\\", "/"), "./")
	d := path.Dir(cleaned)
	if d != "." && d != "/" && d != "" {
		dir = d + "/"
	}
	rawExt := strings.TrimPrefix(strings.ToLower(path.Ext(cleaned)), ".")
	if rawExt != "" {
		ext = strings.ToUpper(rawExt)
	}
	switch rawExt {
	case "go", "ts", "tsx", "js", "jsx", "mjs", "cjs", "py", "rs", "java", "kt", "swift", "c", "cc", "cpp", "h", "hpp", "rb", "php", "sh", "bash", "zsh", "sql", "css", "scss", "html", "vue", "svelte", "json", "yaml", "yml", "toml", "xml", "proto":
		isCode = true
	}
	return dir, ext, isCode
}

// changedFilesListMaxHeight bounds the inline changed-files list inside chat turns
// so large multi-file turns scroll inside the card instead of monopolizing the viewport.
const changedFilesListMaxHeight float32 = 220

func (a *App) renderChangedFilesCard(c *ui.Context, pal components.Palette, pane *ChatPane, t *Thread, m *Message, block *InlineDiffBlock, files []*DiffFile) {
	if len(files) == 0 {
		return
	}
	if block.Active >= len(files) {
		block.Active = 0
	}

	var totalAdd, totalDel int
	for _, f := range files {
		totalAdd += f.Added
		totalDel += f.Deleted
	}

	hdrText := a.tf(c, "chat.changedFilesCount", map[string]any{"count": len(files)})
	if len(files) == 1 {
		hdrText = a.t(c, "chat.changedFilesOne")
	}

	components.Card(c, pal).Padding(12, 14).Gap(6).Children(func() {
		// Header: "3 个已更改的文件  +7 -18          [👁‍🗨 / ⌄]"
		hdr := ui.ButtonBase(c.Key("cf-hdr-"+hdrText)).
			FillWidth().
			Padding(2, 6, 4, 6).
			Radius(6).
			Justify(ui.SpaceBetween).
			AlignItems(ui.Center).
			Gap(8).
			Cursor(ui.CursorPointer).
			Label(hdrText).
			Transition(components.HoverTransition)
		if hdr.Hovered() {
			hdr.Background(pal.SurfaceHover)
		}
		hdr.Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, hdrText).FontSize(12).FontWeight(500).TextColor(pal.TextMuted).SingleLine()
				if totalAdd > 0 || totalDel > 0 {
					ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
						if totalAdd > 0 {
							ui.Text(c, fmt.Sprintf("+%d", totalAdd)).Font(pal.EffectiveMonoFont()).FontSize(11.5).TextColor(pal.Success).SingleLine()
						}
						if totalDel > 0 {
							ui.Text(c, fmt.Sprintf("-%d", totalDel)).Font(pal.EffectiveMonoFont()).FontSize(11.5).TextColor(pal.Danger).SingleLine()
						}
					})
				}
			})
			if block.Collapsed {
				ui.Icon(c, icons.chevronD).FontSize(12).TextColor(pal.TextMuted).Shrink(0)
			} else {
				ui.Icon(c, icons.eyeOff).FontSize(13).TextColor(pal.TextMuted).Shrink(0)
			}
		})
		if hdr.Clicked() {
			block.Collapsed = !block.Collapsed
		}

		if block.Collapsed {
			return
		}

		// Compact clickable file list; bounded height keeps large turns scrollable
		// without pushing the header or surrounding chat turns off-screen.
		// TrackScroll preserves the user's scroll position when clicking a row
		// opens the right Diff drawer (which reparents the chat tree into ui.SplitPercent).
		scrollSt := block.scrollState(pane.ID)
		listPadR := float32(0)
		if scrollSt.MaxY > 0.5 || len(files) > 6 {
			listPadR = 12
		}
		ui.Scroll(c.Key("cf-list-" + pane.ID + "-" + m.ID)).
			TrackScroll(scrollSt).
			MaxHeight(changedFilesListMaxHeight).
			FillWidth().
			Children(func() {
				ui.Column(c).FillWidth().Padding(0, listPadR, 0, 0).Gap(2).Children(func() {
					for i, f := range files {
						idx := i
						file := f
						dir, ext, isCode := changedFileDirAndExt(file.Path)
						fileIcon := icons.file
						if isCode {
							fileIcon = icons.fileCode
						}

						threadIdx := -1
						for ti, tf := range t.Files {
							if tf.Path == file.Path {
								threadIdx = ti
								break
							}
						}
						isFocusedInDiff := a.ShowDiff && a.ActiveThreadID == t.ID && threadIdx >= 0 && a.ActiveFileIdx == threadIdx

						row := ui.ButtonBase(c.Key("cf-"+file.Path)).
							FillWidth().
							Padding(7, 8).
							Radius(8).
							Justify(ui.SpaceBetween).
							AlignItems(ui.Center).
							Gap(12).
							Cursor(ui.CursorPointer).
							Label(file.Name).
							Transition(components.HoverTransition)
						if isFocusedInDiff {
							row.Background(pal.SurfaceMuted)
						} else if row.Hovered() {
							row.Background(pal.SurfaceHover)
						}
						components.ApplyPressScale(row, 0.992)
						row.Children(func() {
							ui.Row(c).Gap(9).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
								ui.Icon(c, fileIcon).FontSize(14).TextColor(pal.TextMuted).Shrink(0)
								ui.Text(c, file.Name).FontSize(13).FontWeight(500).TextColor(pal.Text).SingleLine().Grow(1).MinWidth(0)
							})
							ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
								if dir != "" {
									ui.Text(c, dir).Font(pal.EffectiveMonoFont()).FontSize(12).TextColor(pal.TextMuted).SingleLine()
								}
								if file.Added > 0 || file.Deleted > 0 {
									ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
										if file.Added > 0 {
											ui.Text(c, fmt.Sprintf("+%d", file.Added)).Font(pal.EffectiveMonoFont()).FontSize(11.5).TextColor(pal.Success).SingleLine()
										}
										if file.Deleted > 0 {
											ui.Text(c, fmt.Sprintf("-%d", file.Deleted)).Font(pal.EffectiveMonoFont()).FontSize(11.5).TextColor(pal.Danger).SingleLine()
										}
									})
								}
								if ext != "" {
									ui.Text(c, "· "+ext).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.TextMuted).SingleLine()
								}
								ui.Icon(c, icons.chevronR).FontSize(11).TextColor(pal.TextMuted)
							})
						})
						if row.Clicked() {
							a.focusPane(pane)
							block.Active = idx
							a.ActiveThreadID = t.ID
							a.ShowDiff = true
							if threadIdx >= 0 {
								a.ActiveFileIdx = threadIdx
							} else if file.PanelDiff != nil {
								t.Files = append(t.Files, file)
								a.ActiveFileIdx = len(t.Files) - 1
							}
						}
					}
				})
			})
	})
}

func (a *App) renderApprovalCard(c *ui.Context, pal components.Palette, pane *ChatPane, t *Thread, m *Message, ap *ApprovalCard) {
	if ap.State != ApprovalPending {
		statusText := a.t(c, "chat.approvedBadge")
		statusColor := pal.Success
		switch ap.State {
		case ApprovalDenied:
			statusText = a.t(c, "chat.deniedBadge")
			statusColor = pal.Danger
		case ApprovalCancelled:
			statusText = a.t(c, "chat.toolStopped")
			statusColor = pal.TextMuted
		}
		components.Inset(c.Key(ap.ID), pal).Padding(9, 13).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(12).Children(func() {
				ui.Text(c, ap.Headline).Font(pal.EffectiveMonoFont()).FontSize(12).TextColor(pal.TextMuted).SingleLine().Grow(1).MinWidth(0)
				ui.Text(c, statusText).FontSize(12).FontWeight(500).TextColor(statusColor).SingleLine()
			})
		})
		return
	}

	riskLabel := a.t(c, "chat.riskHigh")
	riskColor := pal.Danger
	if ap.Risk == "medium" {
		riskLabel = a.t(c, "chat.riskMedium")
		riskColor = pal.Warning
	} else if ap.Risk == "low" {
		riskLabel = a.t(c, "chat.riskLow")
		riskColor = pal.Success
	}

	// Wire the visible "↵" keycap on pending ApprovalCards to real keyboard approval
	// when no text input holds focus (preserving Cmd+Enter newline inside the composer).
	canAllowOnce := ap.Options == nil || slices.Contains(ap.Options, agent.ApprovalAllowOnce)
	canAllowAlways := ap.Options == nil || slices.Contains(ap.Options, agent.ApprovalAllowAlways)
	if canAllowOnce && a.focusedPane() == pane && t.pendingApproval() == ap && !a.CommandPalette.Open && !c.FocusTakesText() &&
		(c.Shortcut(0, ui.KeyEnter) || c.Shortcut(ui.Cmd, ui.KeyEnter)) && !c.ShortcutRepeated() {
		a.focusPane(pane)
		a.approveToolCall(c, t, m, ap, false)
		return
	}

	components.Card(c.Key(ap.ID), pal).Padding(16).Gap(12).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icons.hand).FontSize(13).TextColor(pal.Warning)
				ui.Text(c, a.t(c, "chat.permissionRequired")).FontSize(12).FontWeight(500).TextColor(pal.Text).SingleLine()
			})
			ui.Text(c, riskLabel).FontSize(12).FontWeight(500).TextColor(riskColor).SingleLine()
		})

		ui.Column(c).FillWidth().Gap(4).Children(func() {
			ui.Text(c, ap.Headline).Font(pal.EffectiveMonoFont()).FontSize(13).FontWeight(500).TextColor(pal.Text)
			if strings.TrimSpace(ap.Note) != "" {
				ui.Text(c, ap.Note).FontSize(12).TextColor(pal.TextMuted)
			}
		})

		if len(ap.Params) > 0 {
			components.Inset(c, pal).Padding(11, 14).Gap(6).Children(func() {
				for _, kv := range ap.Params {
					ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
						ui.Text(c, kv.Key).Width(78).FontSize(12).TextColor(pal.TextMuted).SingleLine()
						ui.Text(c, kv.Value).Font(pal.EffectiveMonoFont()).FontSize(12).TextColor(pal.Text).Grow(1).MinWidth(0)
					})
				}
			})
		}

		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
			if components.GhostButton(c, pal, a.t(c, "chat.deny"), nil, pal.Text, false) {
				a.focusPane(pane)
				a.denyToolCall(t, m, ap)
			}

			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				if canAllowAlways && components.GhostButton(c, pal, a.t(c, "chat.alwaysAllow"), nil, pal.Text, false) {
					a.focusPane(pane)
					a.approveToolCall(c, t, m, ap, true)
				}
				if canAllowOnce && components.PrimaryKeycapButton(c, pal, a.t(c, "chat.approve"), "↵", a.t(c, "chat.approveToolLabel")) {
					a.focusPane(pane)
					a.approveToolCall(c, t, m, ap, false)
				}
			})
		})
	})
}

func (m *Message) pendingApproval() *ApprovalCard {
	for _, ap := range m.Approvals {
		if ap.State == ApprovalPending {
			return ap
		}
	}
	return nil
}

func (t *Thread) pendingApproval() *ApprovalCard {
	for _, m := range t.Messages {
		if ap := m.pendingApproval(); ap != nil {
			return ap
		}
	}
	return nil
}

func approvalTool(m *Message, ap *ApprovalCard) *ToolCallItem {
	if m.Tools != nil && ap.ToolID != "" {
		for _, it := range m.Tools.Items {
			if it.ID == ap.ToolID {
				return it
			}
		}
	}
	return nil
}

func (a *App) resolveApproval(t *Thread, m *Message, ap *ApprovalCard, decision agent.ApprovalDecision) bool {
	if ap.State != ApprovalPending {
		return false
	}
	approved := decision != agent.ApprovalDeny
	if ap.HookApprovalID != "" && !t.RunHandle.ResolveApproval(ap.HookApprovalID, decision) {
		if a.HookServer == nil || !a.HookServer.ResolveApproval(ap.HookApprovalID, approved) {
			return false
		}
	}
	outcome := "denied"
	ap.State = ApprovalDenied
	if approved {
		outcome = "approved"
		ap.State = ApprovalApproved
	}
	if tool := approvalTool(m, ap); tool != nil {
		tool.Approval = outcome
	}

	switch {
	case t.pendingApproval() != nil:
		t.Status = StatusWaiting
	case t.RunHandle != nil:
		t.Status = StatusRunning
	default:
		t.Status = StatusReady
	}
	return true
}

func (a *App) denyToolCall(t *Thread, m *Message, ap *ApprovalCard) {
	a.resolveApproval(t, m, ap, agent.ApprovalDeny)
}

func (a *App) approveToolCall(c *ui.Context, t *Thread, m *Message, ap *ApprovalCard, always bool) {
	decision := agent.ApprovalAllowOnce
	if always {
		decision = agent.ApprovalAllowAlways
	}
	if !a.resolveApproval(t, m, ap, decision) {
		return
	}
	cmd := strings.TrimPrefix(ap.Headline, "Run ")
	t.TerminalLogs = append(t.TerminalLogs, "$ "+cmd)
	if t.IsDemo {
		t.TerminalLogs = append(t.TerminalLogs, "✓ ok  "+t.Branch+" (0 data races, all tests passed)")
		t.Messages = append(t.Messages, &Message{
			ID:   a.nextID("msg-ok"),
			Text: a.t(c, "reply.approvedDone"),
		})
	}
}

func (a *App) renderTerminalTray(c *ui.Context, pal components.Palette, tab *ChatTab, t *Thread) {
	ui.Column(c.Key("tray-"+tab.ID)).
		Height(200).
		FillWidth().
		BorderWidth(1, 0, 0, 0).
		BorderColor(pal.BorderSubtle).
		Background(pal.Surface).
		Shrink(0).
		Transition(components.TrayTransition).
		Children(func() {
			ui.Row(c).
				Height(34).
				Padding(0, 14).
				BorderWidth(0, 0, 1, 0).
				BorderColor(pal.BorderSubtle).
				Background(pal.SurfaceMuted).
				AlignItems(ui.Center).
				Justify(ui.SpaceBetween).
				Shrink(0).
				Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, icons.terminal).FontSize(12).TextColor(pal.Text)
						ui.Text(c, string(t.Provider)+" · libghostty-vt").Font(pal.EffectiveMonoFont()).FontSize(11).FontWeight(500).TextColor(pal.Text).SingleLine()
						trayPath := t.WorktreePath
						if trayPath == "" {
							trayPath = "~"
						}
						ui.Text(c, trayPath).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.TextMuted).SingleLine()
					})
					if components.GhostButton(c, pal, a.t(c, "chat.hideTray"), nil, pal.TextMuted, false) {
						tab.ShowTray = false
					}
				})

			if t.Term != nil {
				terminal.View(c, t.Term).Grow(1).FillWidth()
				return
			}

			nearTrayBottom := tab.TrayScroll.MaxY <= 0 || tab.TrayScroll.Y >= tab.TrayScroll.MaxY-24
			if len(t.TerminalLogs) != tab.LastTrayLines && nearTrayBottom {
				tab.TrayScroll.Y = math.MaxFloat32
			}
			tab.LastTrayLines = len(t.TerminalLogs)

			ui.Scroll(c.Key("tray-scroll-"+tab.ID)).TrackScroll(&tab.TrayScroll).Grow(1).FillWidth().Padding(8, 14).Background(pal.Background).Children(func() {
				ui.Column(c).FillWidth().Gap(3).Children(func() {
					for _, line := range t.TerminalLogs {
						col := pal.TextMuted
						if strings.HasPrefix(line, "✓") {
							col = pal.Success
						} else if strings.HasPrefix(line, "$") {
							col = pal.Text
						}
						ui.Text(c, line).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(col).Selectable()
					}
				})
			})

			ui.Row(c).
				Padding(6, 14).
				BorderWidth(1, 0, 0, 0).
				BorderColor(pal.BorderSubtle).
				AlignItems(ui.Center).
				Gap(8).
				Shrink(0).
				Children(func() {
					ui.Text(c, "$").Font(pal.EffectiveMonoFont()).FontSize(12).TextColor(pal.TextMuted)
					in := ui.TextInputBase(c.Key("tray-in-"+tab.ID), &tab.TrayInput).
						Placeholder(a.t(c, "chat.trayPlaceholder")).
						PlaceholderColor(pal.TextMuted).
						Font(pal.EffectiveMonoFont()).
						FontSize(12).
						TextColor(pal.Text).
						Grow(1)
					if in.Submitted() && strings.TrimSpace(tab.TrayInput) != "" {
						cmd := strings.TrimSpace(tab.TrayInput)
						a.runFallbackShellCommand(t, cmd)
						tab.TrayInput = ""
					}
				})
		})
}

type queueDragPayload struct {
	ThreadID string
	FromIdx  int
}

func (a *App) renderQueueStrip(c *ui.Context, pal components.Palette, pane *ChatPane, tab *ChatTab, t *Thread, isRunning bool) {
	if t == nil || len(t.Queue) == 0 {
		return
	}
	moveFrom, moveTo := -1, -1
	steerIdx, editIdx, removeIdx := -1, -1, -1
	clearAll := false

	components.Card(c.Key("queue-strip-"+t.ID), pal).Padding(8, 12).Gap(5).Children(func() {
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icons.listChecks).FontSize(12).TextColor(pal.TextMuted).Shrink(0)
				ui.Text(c, a.tf(c, "chat.queueHeader", map[string]any{"count": len(t.Queue)})).
					FontSize(11.5).
					FontWeight(500).
					TextColor(pal.TextMuted).
					SingleLine()
			})
			if len(t.Queue) > 1 {
				if components.GhostButton(c, pal, a.t(c, "chat.queueClear"), nil, pal.TextMuted, false) {
					clearAll = true
				}
			}
		})

		ui.Column(c).FillWidth().Gap(3).Children(func() {
			for i, qm := range t.Queue {
				idx := i
				preview := formatPromptDisplay(qm.Text, qm.QuotedRefs)
				if preview == "" && len(qm.Attachments) > 0 {
					preview = qm.Attachments[0].Name
				}
				preview = strings.ReplaceAll(preview, "\n", " ")

				row := ui.Row(c.Key("qm-row-"+qm.ID)).
					FillWidth().
					Padding(4, 6).
					Radius(7).
					Background(pal.SurfaceMuted).
					Border(1, ui.Transparent).
					AlignItems(ui.Center).
					Justify(ui.SpaceBetween).
					Gap(8)

				if payload, over := ui.DragOver[queueDragPayload](row); over && payload.ThreadID == t.ID && payload.FromIdx != idx {
					row.BorderColor(pal.PrimaryBg).Background(pal.SurfaceHover)
				}
				if payload, dropped := ui.Drop[queueDragPayload](row); dropped && payload.ThreadID == t.ID && payload.FromIdx != idx {
					moveFrom, moveTo = payload.FromIdx, idx
				}

				row.Children(func() {
					dragZone := ui.Row(c.Key("qm-drag-" + qm.ID)).
						Gap(7).
						AlignItems(ui.Center).
						Grow(1).
						MinWidth(0).
						Cursor(ui.CursorGrab).
						Drag(queueDragPayload{ThreadID: t.ID, FromIdx: idx})
					if dragZone.Dragging() {
						dragZone.Cursor(ui.CursorGrabbing).Opacity(0.45)
					}
					dragZone.Children(func() {
						gripCol := pal.TextMuted
						if dragZone.Hovered() || dragZone.Dragging() {
							gripCol = pal.TextSecondary
						}
						ui.Icon(c, icons.gripVertical).FontSize(12).TextColor(gripCol).Shrink(0)
						ui.Text(c, fmt.Sprintf("%d", idx+1)).
							Font(pal.EffectiveMonoFont()).
							FontSize(11).
							TextColor(pal.TextMuted).
							SingleLine().
							Shrink(0)
						ui.Text(c, preview).
							FontSize(12).
							TextColor(pal.Text).
							SingleLine().
							Grow(1).
							MinWidth(0)
						if len(qm.Attachments) > 0 {
							ui.Row(c).Gap(3).AlignItems(ui.Center).Shrink(0).Children(func() {
								ui.Icon(c, icons.paperclip).FontSize(11).TextColor(pal.TextMuted)
								ui.Text(c, fmt.Sprintf("%d", len(qm.Attachments))).Font(pal.EffectiveMonoFont()).FontSize(10.5).TextColor(pal.TextMuted).SingleLine()
							})
						}
					})

					ui.Row(c).Gap(3).AlignItems(ui.Center).Shrink(0).Children(func() {
						steerLbl := a.t(c, "chat.queueSendNow")
						steerCol := pal.TextSecondary
						if isRunning {
							steerLbl = a.t(c, "chat.queueSteerNow")
							steerCol = pal.Warning
						}
						steerBtn := ui.ButtonBase(c.Key("qm-steer-"+qm.ID)).
							Size(24, 24).
							Radius(6).
							Center().
							Cursor(ui.CursorPointer).
							Label(steerLbl).
							Transition(components.HoverTransition)
						if steerBtn.Hovered() {
							steerBtn.Background(pal.SurfaceHover)
						}
						components.ApplyPressScale(steerBtn, 0.92)
						steerBtn.Children(func() {
							ui.Icon(c, icons.arrowUp).FontSize(12).TextColor(steerCol)
						})
						if steerBtn.Clicked() {
							steerIdx = idx
						}
						if components.IconButton(c.Key("qm-edit-"+qm.ID), pal, a.t(c, "chat.queueEdit"), icons.edit, false) {
							editIdx = idx
						}
						if components.IconButton(c.Key("qm-rm-"+qm.ID), pal, a.t(c, "chat.queueRemove"), icons.closeX, false) {
							removeIdx = idx
						}
					})
				})
			}
		})
	})

	switch {
	case clearAll:
		t.Queue = nil
	case moveFrom >= 0 && moveTo >= 0:
		a.moveQueuedMessage(t, moveFrom, moveTo)
	case steerIdx >= 0:
		a.steerQueuedMessage(c, pane, tab, t, steerIdx)
	case editIdx >= 0:
		a.editQueuedMessage(tab, t, editIdx)
	case removeIdx >= 0:
		a.removeQueuedMessage(t, removeIdx)
	}
}

func (a *App) renderComposer(c *ui.Context, pal components.Palette, pane *ChatPane, tab *ChatTab, t *Thread) {
	isRunning, liveMsg := threadActiveRun(t)
	_, cliInstalled := a.isCLIInstalled(t.Provider)

	ui.Column(c).
		FillWidth().
		Padding(8, 22, 16, 22).
		AlignItems(ui.Center).
		Shrink(0).
		Children(func() {
			ui.Column(c).FillWidth().MaxWidth(740).Gap(8).Children(func() {
				if len(t.Queue) > 0 {
					a.renderQueueStrip(c, pal, pane, tab, t, isRunning)
				}
				if len(tab.QuotedRefs) > 0 {
					var removeRef string
					ui.Row(c).Gap(6).Wrap().Children(func() {
						for _, ref := range tab.QuotedRefs {
							r := ref
							if components.RemovableChip(c, pal, "quote-"+tab.ID+"-"+r, "@"+r, icons.closeX) {
								removeRef = r
							}
						}
					})
					if removeRef != "" {
						a.removeQuoteRefFromTab(tab, removeRef)
					}
				}

				svc := c.Services()
				surface := components.ComposerSurface(c, pal)
				if dropped := surface.DroppedFiles(); len(dropped) > 0 {
					a.addAttachmentPathsToTab(tab, dropped)
				}
				dragOver := surface.FileDragOver()
				if dragOver {
					surface.Border(1.5, pal.PrimaryBg)
				}
				placeholder := a.t(c, "chat.composerPlaceholder")
				switch {
				case isRunning:
					placeholder = a.t(c, "chat.composerPlaceholderRunning")
				case t.isQuickChat():
					placeholder = a.t(c, "chat.composerPlaceholderQuick")
				case t.isMainRepo():
					placeholder = a.t(c, "chat.composerPlaceholderMainRepo")
				}
				surface.Children(func() {
					if dragOver {
						ui.Row(c).FillWidth().Padding(4, 6).Radius(8).Background(pal.SurfaceMuted).Gap(6).AlignItems(ui.Center).Children(func() {
							ui.Icon(c, icons.paperclip).FontSize(12).TextColor(pal.TextSecondary)
							ui.Text(c, a.t(c, "chat.dropToAttach")).FontSize(12).FontWeight(500).TextColor(pal.Text).SingleLine()
						})
					}
					if rmID := a.renderAttachmentStrip(c, pal, "comp-att-"+tab.ID, tab.Attachments, true); rmID != "" {
						a.removeAttachmentFromTab(tab, rmID)
					}
					area := ui.TextAreaBase(c.Key("comp-"+tab.ID), &tab.ComposerInput).
						Label(a.t(c, "chat.composerPlaceholder")).
						Placeholder(placeholder).
						PlaceholderColor(pal.TextMuted).
						FontSize(13).
						TextColor(pal.Text).
						Lines(2, 5).
						FillWidth().
						OnPaste(func(text string) bool {
							return a.handleComposerPaste(svc, tab, text)
						}).
						OnTextKey(func(k ui.TextKey) bool {
							if k.Key != ui.KeyEnter {
								return false
							}
							if k.Mods == ui.Cmd {
								next, nextCaret := insertNewlineAtCaret(k.Text(), tab.ComposerSelStart, tab.ComposerSelEnd, tab.ComposerLastLen)
								k.SetText(next)
								tab.ComposerCaret = nextCaret
								return true
							}
							if k.Mods == ui.Cmd|ui.Shift {
								tab.ComposerInput = k.Text()
								if strings.TrimSpace(tab.ComposerInput) != "" || len(tab.Attachments) > 0 {
									a.steerMessageInTab(nil, pane, tab)
									if tab.ComposerInput == "" {
										k.SetText("")
									}
								}
								return true
							}
							if k.Mods != 0 {
								return false
							}
							tab.ComposerInput = k.Text()
							if strings.TrimSpace(tab.ComposerInput) != "" || len(tab.Attachments) > 0 {
								a.sendMessageInTab(nil, pane, tab)
								if tab.ComposerInput == "" {
									k.SetText("")
								}
							}
							return true
						})
					if tab.ComposerCaret > 0 {
						area.SetTextSelection(tab.ComposerCaret, tab.ComposerCaret)
						tab.ComposerCaret = 0
					}
					tab.ComposerSelStart, tab.ComposerSelEnd = area.TextSelection()
					tab.ComposerLastLen = len([]rune(tab.ComposerInput))
					if !cliInstalled {
						a.renderAgentUnavailable(c, pal, t.Provider)
					}

					compact := len(a.Panes) > 1
					ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
						ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
							if components.IconButton(c, pal, a.t(c, "chat.attachFiles"), icons.paperclip, len(tab.Attachments) > 0) {
								a.focusPane(pane)
								a.openAttachmentPickerForTab(c, tab)
							}
							if components.GhostButton(c, pal, a.t(c, "chat.terminal"), icons.terminal, pal.TextMuted, tab.ShowTray) {
								a.focusPane(pane)
								a.toggleTerminalTrayForTab(c, tab)
							}
							modelLbl := a.composerModelLabel(c, t.Provider, t.ModelID, t.Effort, compact)
							modelWrap := ui.Box(c.Key("comp-mdl-" + tab.ID))
							modelWrap.Children(func() {
								active := a.ModelPicker.Open && a.ModelPicker.TabID == tab.ID
								if brandGhostButton(c, pal, modelLbl+" ▾", t.Provider, active) {
									a.focusPane(pane)
									a.openModelPicker(pane, tab, false, t.Provider, t.ModelID, t.Effort, modelWrap.Bounds())
								}
							})
							if !compact {
								modeOpt := a.permissionModeOption(t.Provider, t.Mode)
								modeLbl := a.t(c, modeOpt.LabelKey)
								modeCol := pal.TextMuted
								if modeOpt.Danger {
									modeCol = pal.Danger
								}
								modeWrap := ui.Box(c.Key("comp-mode-" + tab.ID))
								modeWrap.Children(func() {
									active := a.SimplePicker.Open && a.SimplePicker.Kind == "mode" && a.SimplePicker.TabID == tab.ID
									if components.GhostButton(c, pal, modeLbl+" ▾", icons.shield, modeCol, active) {
										a.focusPane(pane)
										a.openSimplePicker("mode", pane, tab, modeWrap.Bounds())
									}
								})
								if t.hasGitRepo() {
									if components.GhostButton(c, pal, "@git-diff", nil, pal.TextMuted, false) {
										a.focusPane(pane)
										a.addQuoteRefToTab(tab, "git-diff")
									}
								}
							}
						})

						ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
							hasDraft := strings.TrimSpace(tab.ComposerInput) != "" || len(tab.Attachments) > 0
							if isRunning && hasDraft && cliInstalled {
								if components.GhostButton(c, pal, a.t(c, "chat.steer"), icons.arrowUp, pal.Warning, false) {
									a.steerMessageInTab(c, pane, tab)
								}
								if components.PrimaryButton(c, pal, a.t(c, "chat.queue"), icons.send) {
									a.sendMessageInTab(c, pane, tab)
								}
								if components.IconButton(c, pal, a.t(c, "chat.stop"), icons.stopSquare, false) {
									a.focusPane(pane)
									a.stopThreadRun(c, t, liveMsg)
								}
								return
							}
							if isRunning {
								if components.PrimaryButton(c, pal, a.t(c, "chat.stop"), icons.stopSquare) {
									a.focusPane(pane)
									a.stopThreadRun(c, t, liveMsg)
								}
								return
							}
							if !cliInstalled {
								return
							}
							if !compact {
								components.Keycap(c, pal, "↵", false)
							}
							if components.PrimaryButton(c, pal, a.t(c, "chat.send"), icons.send) {
								a.sendMessageInTab(c, pane, tab)
							}
						})
					})
				})
			})
		})
}

// threadContentSignature computes a cheap monotonic-style fingerprint of a
// thread's visible conversation content so the scroll container knows whenever
// streamed text, thinking steps, tool calls, diffs, or approvals grew.
func threadContentSignature(t *Thread) int {
	sig := len(t.Messages) * 31
	for _, m := range t.Messages {
		sig += len(m.Text)
		if m.ThinkingLive {
			sig += 7
		}
		if m.Reasoning != nil {
			sig += len(m.Reasoning.Steps) * 13
			for _, s := range m.Reasoning.Steps {
				sig += len(s)
			}
		}
		if m.Tools != nil {
			sig += len(m.Tools.Items) * 19
			for _, it := range m.Tools.Items {
				sig += len(it.Label) + len(it.Detail)
				if !it.Running {
					sig += 3
				}
			}
		}
		if m.InlineDiff != nil {
			sig += 23
		}
		for _, ap := range m.Approvals {
			sig += 29 + int(ap.State)
		}
	}
	return sig
}

// insertNewlineAtCaret splices "\n" at the last known selection when the text
// length matches the previous frame, or appends "\n" at the end otherwise, and
// returns the new text plus the rune offset right after the inserted newline.
func insertNewlineAtCaret(text string, selStart, selEnd, lastLen int) (string, int) {
	runes := []rune(text)
	if len(runes) == lastLen && selStart >= 0 && selEnd >= selStart && selEnd <= len(runes) {
		out := make([]rune, 0, len(runes)-(selEnd-selStart)+1)
		out = append(out, runes[:selStart]...)
		out = append(out, '\n')
		out = append(out, runes[selEnd:]...)
		return string(out), selStart + 1
	}
	return text + "\n", len(runes) + 1
}
