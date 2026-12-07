package coveui

import (
	"cove/internal/components"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func (a *App) renderDiffPanel(pal components.Palette) {
	c := ui.Current()
	bar := c.TitleBar()

	ui.Column().Key("diff-drawer").Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(pal.Surface),
		components.SidePanelRightTransition,
	).Children(func() {
		// Header: Changes + stats + Unified/Split segmented control + close button.
		ui.Row().DragWindow().Style(
			s.Height(func() s.Length { return s.Px(max(float32(40), bar.Get().Height)) }),
			s.Padding(func() s.Edges { return s.Pad(0, max(float32(14), bar.Get().Right+10), 0, 14) }),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(pal.BorderSubtle),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(8),
			s.NoShrink(true),
		).Children(func() {
			ui.Dynamic(func() {
				a.sig.diffRev.Get()
				t := a.activeThread()
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(a.t("diff.changes")).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(pal.Text), s.SingleLine(true))
					if t != nil {
						add, del := t.diffStats()
						ui.Row().Style(s.Gap(4)).Children(func() {
							ui.Textf("+%d", add).ContentTransition(ui.ContentTransition{Numeric: true}).Style(
								s.Font(components.MonoFont),
								s.FontSize(11),
								s.TextColor(pal.Success),
								s.SingleLine(true),
							)
							if del > 0 {
								ui.Textf("-%d", del).ContentTransition(ui.ContentTransition{Numeric: true}).Style(
									s.Font(components.MonoFont),
									s.FontSize(11),
									s.TextColor(pal.Danger),
									s.SingleLine(true),
								)
							}
						})
					}
				})
			})

			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				ui.Dynamic(func() {
					a.sig.diffRev.Get()
					t := a.activeThread()
					if t != nil && !t.IsDemo {
						components.IconButton(pal, a.t("diff.refresh"), icons.refresh, false).OnClick(func() {
							a.refreshThreadDiffsAsync(t, nil, true)
						})
					}
				})
				components.Segmented(pal, a.sig.diffLayout, false, a.t("diff.unified"), a.t("diff.split"))
				components.IconButton(pal, a.t("diff.closePanel"), icons.closeX, false).OnClick(func() {
					a.ShowDiff = false
					a.markScreen()
				})
			})
		})

		// Body: file list + active diff viewer.
		ui.Dynamic(func() {
			a.sig.diffRev.Get()
			layout := a.sig.diffLayout.Get()
			t := a.activeThread()
			if t == nil || len(t.Files) == 0 {
				ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(6)).Children(func() {
					ui.Text(a.t("diff.emptyTitle")).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(pal.Text))
					ui.Text(a.t("diff.emptySubtitle")).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
				})
				return
			}
			if a.ActiveFileIdx < 0 || a.ActiveFileIdx >= len(t.Files) {
				a.ActiveFileIdx = 0
			}
			cur := t.Files[a.ActiveFileIdx]

			rowPadV := float32(6)
			if a.CompactDensity {
				rowPadV = 4
			}

			// Changed Files List.
			ui.ScrollView().Style(
				s.MaxHeight(136),
				s.Width(s.Fill),
				s.Padding(8, 10),
				s.Background(pal.Stage),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(pal.BorderSubtle),
				s.NoShrink(true),
			).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
					for i, f := range t.Files {
						idx := i
						file := f
						active := idx == a.ActiveFileIdx
						kindColor := pal.Warning
						if file.ChangeKind == "A" {
							kindColor = pal.Success
						} else if file.ChangeKind == "D" {
							kindColor = pal.Danger
						}

						attrs := []s.Attr{
							s.Width(s.Fill),
							s.Padding(rowPadV, 9),
							s.Radius(8),
							s.Justify(s.SpaceBetween),
							s.Align(s.Center),
							s.Gap(8),
							s.Cursor(s.CursorPointer),
							s.BorderWidth(1),
							components.PressScale(0.985),
							components.HoverTransition,
						}
						if active {
							attrs = append(attrs, s.Background(pal.Surface), s.BorderColor(pal.Border))
						} else {
							attrs = append(attrs, s.BorderColor(s.Transparent), s.Hover(s.Background(pal.SurfaceHover)))
						}
						row := ui.ButtonBase().Key("panel-" + file.Path).Label(file.Path).Style(attrs...).OnClick(func() {
							a.ActiveFileIdx = idx
							a.markDiff()
						})
						row.Children(func() {
							ui.Row().Style(s.Gap(7), s.Align(s.Center), s.Grow(1), s.MinWidth(0)).Children(func() {
								ui.Text(file.ChangeKind).Style(s.Font(components.MonoFont), s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(kindColor), s.SingleLine(true))
								ui.Text(file.Path).Style(s.Font(components.MonoFont), s.FontSize(11), s.TextColor(pal.Text), s.SingleLine(true))
							})
							ui.Row().Style(s.Gap(4), s.NoShrink(true)).Children(func() {
								ui.Textf("+%d", file.Added).Style(s.Font(components.MonoFont), s.FontSize(11), s.TextColor(pal.Success), s.SingleLine(true))
								if file.Deleted > 0 {
									ui.Textf("-%d", file.Deleted).Style(s.Font(components.MonoFont), s.FontSize(11), s.TextColor(pal.Danger), s.SingleLine(true))
								}
							})
						})
					}
				})
			})

			// Active File Bar + Quote into Chat button.
			ui.Row().Style(
				s.Padding(7, 12),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(pal.BorderSubtle),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				s.Gap(8),
				s.NoShrink(true),
			).Children(func() {
				ui.Text(cur.Path).Style(s.Font(components.MonoFont), s.FontSize(11), s.TextColor(pal.TextMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				components.GhostButton(pal, a.t("diff.quoteInChat"), nil, pal.Text, false).OnClick(func() {
					a.addQuoteRefToTab(a.activeTab(), cur.Name)
					a.markChat()
				})
			})

			// Native GPU DiffView (supports Unified & Split layouts).
			wantLayout := editor.DiffUnified
			if layout == 1 {
				wantLayout = editor.DiffSplit
			}
			if cur.PanelDiff.Layout != wantLayout {
				cur.PanelDiff.Layout = wantLayout
				cur.PanelDiff.Refresh()
			}
			editor.DiffView(cur.PanelDiff).Style(s.Grow(1), s.Width(s.Fill))
		})

		// Worktree Lifecycle Footer (always visible even when 0 files changed).
		ui.Row().Style(
			s.Padding(10, 12),
			s.BorderWidth(1, 0, 0, 0),
			s.BorderColor(pal.BorderSubtle),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(8),
			s.NoShrink(true),
		).Children(func() {
			components.GhostButton(pal, a.t("diff.deleteWorktree"), nil, pal.Danger, false).OnClick(func() {
				if t := a.activeThread(); t != nil {
					a.requestDeleteWorktree(t)
					a.markOverlays()
				}
			})
			components.SecondaryButton(pal, a.t("diff.commitPush"), nil).OnClick(func() {
				if t := a.activeThread(); t != nil {
					a.openCommitModal(t)
					a.markOverlays()
				}
			})
		})
	})
}
