package coveui

import (
	"slices"
	"strconv"

	"cove/internal/components"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	boardRunning = iota
	boardWaiting
	boardReview
	boardDone
)

func (th *Thread) boardLane() int {
	status := th.watchStatus()
	switch th.inboxState() {
	case "authorize", "async", "input":
		return boardWaiting
	}
	if status == StatusRunning || th.WorktreeCreating {
		return boardRunning
	}
	if th.TaskDone {
		return boardDone
	}
	return boardReview
}

func (a *App) renderTaskBoard(p components.Palette) {
	a.sig.sidebarRev.Get()
	labels := [...]string{"status.running", "board.waiting", "board.review", "board.done"}
	var lanes [len(labels)][]*Thread
	for _, th := range a.Threads {
		if th.IsDemo {
			continue
		}
		i := th.boardLane()
		lanes[i] = append(lanes[i], th)
	}
	ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Gap(16), s.Padding(18, 12)).Children(func() {
		ui.Text(a.t("board.title")).Style(s.FontSize(18), s.TextColor(p.Text), s.FontWeight(components.WeightMedium))
		ui.Row().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Gap(8)).Children(func() {
			for lane, items := range lanes {
				slices.SortStableFunc(items, func(x, y *Thread) int { return y.activityTime().Compare(x.activityTime()) })
				ui.Column().Key(labels[lane]).Style(s.Grow(1), s.Width(0), s.MinWidth(0), s.Height(s.Fill), s.Gap(8), s.Padding(6), s.Radius(12), s.Background(p.SurfaceMuted)).Children(func() {
					ui.Text(a.t(labels[lane])+" · "+strconv.Itoa(len(items))).Style(s.FontSize(12), s.TextColor(p.TextSecondary), s.Padding(6, 4), s.FontWeight(components.WeightMedium))
					ui.List(func() []*Thread { return items }, func(th *Thread) string { return th.ID }, func(th *Thread, _ ui.ListRow) {
						a.renderTaskCard(p, th, lane)
					}).EstimatedRowHeight(76).Key("lane-"+labels[lane]).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
				})
			}
		})
	})
}

func (a *App) renderTaskCard(p components.Palette, th *Thread, lane int) {
	ui.Column().Style(s.Width(s.Fill), s.Padding(0, 0, 8, 0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Background(p.Surface), s.Radius(10), s.Padding(8), s.Gap(4)).Children(func() {
			title := firstNonEmpty(th.displayTitle(), th.Branch, providerDisplayName(th.Provider))
			ui.ButtonBase().Label(title).Tooltip(tooltipText(title)).Style(s.Width(s.Fill), s.Radius(6), s.Hover(s.Background(p.SurfaceHover)), s.Cursor(s.CursorPointer)).OnClick(func() { a.selectThread(th.ID) }).Children(func() {
				ui.Text(title).Style(s.FontSize(13), s.TextColor(p.Text), s.Width(s.Fill), s.SingleLine(true))
			})
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4)).Children(func() {
				renderProviderIcon(th.Provider, 14, p)
				location := firstNonEmpty(a.threadNotificationLocation(th), providerDisplayName(th.Provider))
				ui.Text(location).Style(s.FontSize(11), s.TextColor(p.TextSecondary), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				if lane == boardReview || lane == boardDone {
					label, icon := a.t("board.finish"), icons.check
					if lane == boardDone {
						label, icon = a.t("board.reopen"), icons.refresh
					}
					components.IconButton(p, label, icon, false).Key("finish-" + th.ID).Tooltip(label).OnClick(func() {
						if th.boardLane() != lane {
							return
						}
						th.TaskDone = lane == boardReview
						a.markSidebar()
						a.savePreferences()
					})
				}
			})
		})
	})
}
