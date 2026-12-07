package coveui

import (
	"fmt"

	"cove/internal/components"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func (a *App) renderDiffPanel(c *ui.Context, pal components.Palette) {
	t := a.activeThread()

	ui.Column(c.Key("diff-drawer")).Fill().Background(pal.Surface).Transition(components.SidePanelRightTransition).Children(func() {
		// Header: Changes + stats + Unified/Split segmented control + close button.
		bar := c.TitleBar()
		padR := max(float32(14), bar.Right+10)
		ui.Row(c).
			Height(max(float32(40), bar.Height)).
			Padding(0, padR, 0, 14).
			BorderWidth(0, 0, 1, 0).
			BorderColor(pal.BorderSubtle).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Gap(8).
			DragWindow().
			Shrink(0).
			Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, a.t(c, "diff.changes")).FontSize(13).FontWeight(600).TextColor(pal.Text).SingleLine()
					if t != nil {
						add, del := t.diffStats()
						ui.Row(c).Gap(4).Children(func() {
							ui.Text(c, fmt.Sprintf("+%d", add)).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.Success).SingleLine().ContentTransition(ui.ContentTransition{Numeric: true})
							if del > 0 {
								ui.Text(c, fmt.Sprintf("-%d", del)).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.Danger).SingleLine().ContentTransition(ui.ContentTransition{Numeric: true})
							}
						})
					}
				})

				ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
					if t != nil && !t.IsDemo {
						if components.IconButton(c, pal, a.t(c, "diff.refresh"), icons.refresh, false) {
							a.refreshThreadDiffsAsync(t, nil, true)
						}
					}
					components.Segmented(c, pal, &a.DiffLayout, false, a.t(c, "diff.unified"), a.t(c, "diff.split"))
					if components.IconButton(c, pal, a.t(c, "diff.closePanel"), icons.closeX, false) {
						a.ShowDiff = false
					}
				})
			})

		if t == nil {
			ui.Column(c).Grow(1).FillWidth().Center().Gap(6).Children(func() {
				ui.Text(c, a.t(c, "diff.emptyTitle")).FontSize(13).FontWeight(500).TextColor(pal.Text)
				ui.Text(c, a.t(c, "diff.emptySubtitle")).FontSize(12).TextColor(pal.TextMuted)
			})
			return
		}

		if len(t.Files) == 0 {
			ui.Column(c).Grow(1).FillWidth().Center().Gap(6).Children(func() {
				ui.Text(c, a.t(c, "diff.emptyTitle")).FontSize(13).FontWeight(500).TextColor(pal.Text)
				ui.Text(c, a.t(c, "diff.emptySubtitle")).FontSize(12).TextColor(pal.TextMuted)
			})
		} else {
			if a.ActiveFileIdx >= len(t.Files) {
				a.ActiveFileIdx = 0
			}
			cur := t.Files[a.ActiveFileIdx]

			rowPadV := float32(6)
			if a.CompactDensity {
				rowPadV = 4
			}

			// Changed Files List.
			ui.Scroll(c).
				MaxHeight(136).
				FillWidth().
				Padding(8, 10).
				Background(pal.Stage).
				BorderWidth(0, 0, 1, 0).
				BorderColor(pal.BorderSubtle).
				Shrink(0).
				Children(func() {
					ui.Column(c).FillWidth().Gap(3).Children(func() {
						for i, f := range t.Files {
							active := i == a.ActiveFileIdx
							kindColor := pal.Warning
							if f.ChangeKind == "A" {
								kindColor = pal.Success
							} else if f.ChangeKind == "D" {
								kindColor = pal.Danger
							}

							row := ui.ButtonBase(c.Key("panel-"+f.Path)).
								FillWidth().
								Padding(rowPadV, 9).
								Radius(8).
								Justify(ui.SpaceBetween).
								AlignItems(ui.Center).
								Gap(8).
								Cursor(ui.CursorPointer).
								Label(f.Path)
							if active {
								row.Background(pal.Surface).Border(1, pal.Border)
							} else {
								row.Border(1, ui.Transparent)
								if row.Hovered() {
									row.Background(pal.SurfaceHover)
								}
							}
							row.Transition(components.HoverTransition)
							components.ApplyPressScale(row, 0.985)
							row.Children(func() {
								ui.Row(c).Gap(7).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
									ui.Text(c, f.ChangeKind).Font(pal.EffectiveMonoFont()).FontSize(11).FontWeight(600).TextColor(kindColor).SingleLine()
									ui.Text(c, f.Path).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.Text).SingleLine()
								})
								ui.Row(c).Gap(4).Shrink(0).Children(func() {
									ui.Text(c, fmt.Sprintf("+%d", f.Added)).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.Success).SingleLine()
									if f.Deleted > 0 {
										ui.Text(c, fmt.Sprintf("-%d", f.Deleted)).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.Danger).SingleLine()
									}
								})
							})
							if row.Clicked() {
								a.ActiveFileIdx = i
							}
						}
					})
				})

			// Active File Bar + Quote into Chat button.
			ui.Row(c).
				Padding(7, 12).
				BorderWidth(0, 0, 1, 0).
				BorderColor(pal.BorderSubtle).
				AlignItems(ui.Center).
				Justify(ui.SpaceBetween).
				Gap(8).
				Shrink(0).
				Children(func() {
					ui.Text(c, cur.Path).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.TextMuted).SingleLine().Grow(1).MinWidth(0)
					if components.GhostButton(c, pal, a.t(c, "diff.quoteInChat"), nil, pal.Text, false) {
						a.addQuoteRefToTab(a.activeTab(), cur.Name)
					}
				})

			// Native GPU DiffView (supports Unified & Split layouts).
			if a.DiffLayout == 1 {
				cur.PanelDiff.Layout = editor.DiffSplit
			} else {
				cur.PanelDiff.Layout = editor.DiffUnified
			}
			cur.PanelDiff.Font.Family = pal.EffectiveMonoFont()
			editor.DiffView(c, cur.PanelDiff).Grow(1).FillWidth()
		}

		// Worktree / Main-Repo Lifecycle Footer (always visible even when 0 files changed).
		ui.Row(c).
			Padding(10, 12).
			BorderWidth(1, 0, 0, 0).
			BorderColor(pal.BorderSubtle).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Gap(8).
			Shrink(0).
			Children(func() {
				if t.isWorktree() {
					if components.GhostButton(c, pal, a.t(c, "diff.deleteWorktree"), nil, pal.Danger, false) {
						a.requestDeleteWorktree(t)
					}
				} else {
					if components.GhostButton(c, pal, a.t(c, "diff.deleteSession"), nil, pal.Danger, false) {
						a.deleteSessionOnly(c, t.ID)
					}
				}
				if components.SecondaryButton(c, pal, a.t(c, "diff.commitPush"), nil) {
					a.openCommitModal(t)
				}
			})
	})
}
