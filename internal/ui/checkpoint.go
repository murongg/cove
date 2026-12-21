package coveui

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"cove/internal/components"
	"cove/internal/git"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) captureCheckpoint(ctx context.Context, th *Thread, m *Message, dir string) {
	tree, err := git.Checkpoint(ctx, dir)
	if err != nil {
		return // A missing checkpoint must never prevent the agent from starting.
	}
	a.postOnUI(func() {
		if a.threadByID(th.ID) == th && slices.Contains(th.Messages, m) {
			m.checkpointTree = tree
			a.markChat()
			a.savePreferences()
		}
	})
}

type restorePreview struct {
	thread     *Thread
	msg        *Message
	title, dir string
	plan       *git.RestorePlan
}

func (a *App) isRestoring(t *Thread) bool {
	return a.restoringDir != "" && a.effectiveWorkDir(t) == a.restoringDir
}

func (a *App) canRestore(r *restorePreview) bool {
	if a.restoringDir != "" || a.threadByID(r.thread.ID) != r.thread || !slices.Contains(r.thread.Messages, r.msg) ||
		!a.threadCanCommit(r.thread) || a.effectiveWorkDir(r.thread) != r.dir {
		return false
	}
	for _, t := range a.Threads {
		if a.effectiveWorkDir(t) == r.dir && (t.Status != StatusReady || t.RunHandle != nil || t.WorktreeCreating ||
			t.AgentTerm != nil || t.cancelTUIStart != nil || len(t.tasks) > 0 || a.isRemovingWorktree(t)) {
			return false
		}
	}
	return true
}

func (a *App) previewRestore(th *Thread, m *Message, tree, title string) {
	r := &restorePreview{thread: th, msg: m, title: title, dir: a.effectiveWorkDir(th)}
	if !a.canRestore(r) {
		a.toast(a.t("confirm.worktreeBusy"))
		return
	}
	a.restore = r
	a.restoreOpen.Set(true)
	a.diffRefreshWG.Go(func() {
		plan, err := git.PreviewRestore(a.lifecycleContext(), r.dir, tree)
		a.postOnUI(func() {
			if a.restore != r || !a.restoreOpen.Peek() {
				return
			}
			if err != nil || plan.Diff == "" {
				a.restoreOpen.Set(false)
				key := "chat.restoreEmpty"
				if errors.Is(err, git.ErrCheckpointLarge) {
					key = "chat.restoreLarge"
				} else if err != nil {
					key = "chat.restoreFailed"
				}
				a.toast(a.t(key))
				return
			}
			r.plan = plan
			a.markOverlays()
		})
	})
}

func (a *App) applyRestore(r *restorePreview) {
	if a.restore != r || !a.restoreOpen.Peek() || !a.canRestore(r) {
		a.toast(a.t("confirm.worktreeBusy"))
		return
	}
	a.restoreOpen.Set(false)
	a.restoringDir = r.dir
	// Persist the recovery tree before Git can remove any untracked files.
	previous := r.msg.undoTree
	r.msg.undoTree = r.plan.Before
	saved := make(chan error, 1)
	a.savePreferencesAfter(func(err error) { saved <- err })
	a.diffRefreshWG.Go(func() {
		err := <-saved
		if err == nil {
			err = r.plan.Apply(a.lifecycleContext())
		}
		a.postOnUI(func() {
			a.restoringDir = ""
			if errors.Is(err, git.ErrCheckpointChanged) {
				r.msg.undoTree = previous
				a.savePreferences()
				a.toast(a.t("chat.restoreChanged"))
				return
			}
			a.markChat()
			if err != nil {
				a.toast(a.t("chat.restoreFailed"))
				return
			}
			a.toast(a.t("chat.restoreDone"))
			for _, t := range a.Threads {
				if a.effectiveWorkDir(t) == r.dir {
					a.refreshThreadDiffsAsync(t, nil, false)
				}
			}
		})
	})
}

func (a *App) renderRestore(p components.Palette) {
	if a.restoreOpen == nil {
		a.restoreOpen = ui.NewSignal(false)
	}
	components.Modal(p, a.restoreOpen, 740, "", func() {
		ui.Dynamic(func() {
			a.sig.overlayRev.Get()
			r := a.restore
			ui.Text(a.t(r.title)).Style(s.FontSize(15), s.FontWeight(components.WeightMedium), s.TextColor(p.Text))
			ui.Text(shortenHomeDisplay(r.dir)).Style(s.Font(p.EffectiveMonoFont()), s.SingleLine(true), s.FontSize(12), s.TextColor(p.TextSecondary))
			if r.plan == nil {
				ui.Text(a.t("hosts.loading")).Style(s.FontSize(13), s.TextColor(p.TextSecondary))
				return
			}
			ui.Text(a.t("chat.restoreWarning")).Style(s.FontSize(13), s.TextColor(p.TextSecondary))
			lines := strings.Split(strings.TrimSuffix(r.plan.Diff, "\n"), "\n")
			indices := make([]int, len(lines))
			for i := range indices {
				indices[i] = i
			}
			size := ui.Current().Size()
			ui.List(indices, strconv.Itoa, func(i int, _ ui.ListRow) {
				line := lines[i]
				color := p.Text
				switch {
				case strings.HasPrefix(line, "+"):
					color = p.Success
				case strings.HasPrefix(line, "-"):
					color = p.Danger
				case strings.HasPrefix(line, "@@"), strings.HasPrefix(line, "index "):
					color = p.TextMuted
				}
				ui.Text(line).Style(s.Width(s.Fill), s.Font(p.EffectiveMonoFont()), s.FontSize(12), s.TextColor(color))
			}).RowStyle(s.Width(s.Fill)).EstimatedRowHeight(17).Key("restore-patch").Style(
				s.Width(s.Fill), s.Height(func() float32 { return min(400, size.Get().Height*0.45) }), s.Padding(12), s.Radius(components.RadiusControl), s.Background(p.SurfaceMuted))
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
				components.SecondaryButton(p, a.t("common.cancel"), nil).OnClick(func() { a.restoreOpen.Set(false) })
				components.PrimaryButton(p, a.t("chat.restoreConfirm"), nil).OnClick(func() { a.applyRestore(r) })
			})
		})
	})
}
