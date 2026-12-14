package coveui

import (
	"context"
	"fmt"
	"strings"

	"cove/internal/components"
	"cove/internal/core"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func (r *remoteWorkspace) inspector(p components.Palette) {
	a := r.app
	selected, layout := ui.NewSignal(0), ui.NewSignal(0)
	commit, pr := ui.NewSignal(false), ui.NewSignal(false)
	ui.Column().Key("remote-changes").Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(10), s.Padding(0, 12, 12, 12), s.BorderWidth(0, 0, 0, 1), s.BorderColor(p.BorderSubtle)).Children(func() {
		inspectorTitleBar().Style(s.Width(s.Fill), s.Gap(1), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.BorderSubtle)).Children(func() {
			ui.Text(a.t("diff.changes")).Style(s.Grow(1), s.SingleLine(true), s.MinWidth(0), s.FontSize(14), s.FontWeight(components.WeightMedium), s.TextColor(p.Text))
			r.unsupported(p, "review.add", icons.edit)
			r.unsupported(p, "diff.deleteWorktree", icons.trash)
			components.IconButton(p, a.t("diff.refresh"), icons.refresh, false).Disabled(func() bool { r.changes.Get(); return r.disabled() || r.loadingDiff }).OnClick(r.loadDiff)
			components.IconButton(p, a.t("diff.closePanel"), icons.closeX, false).OnClick(r.toggleDiff)
		})
		components.Segmented(p, layout, true, a.t("diff.unified"), a.t("diff.split"))
		ui.Dynamic(func() {
			r.changes.Get()
			files := r.files
			if len(files) == 0 {
				label := a.t("diff.emptyTitle")
				if r.loadingDiff {
					label = a.t("hosts.loading")
				}
				ui.Text(label).Style(s.Grow(1), s.TextColor(p.TextSecondary), s.FontSize(13))
				return
			}
			ui.ScrollView().Key("remote-files").Style(s.Width(s.Fill), s.MaxHeight(136)).Children(func() {
				for i, file := range files {
					ui.ButtonBase().Label(file.Path).Key("file-"+file.Path).OnClick(func() { selected.Set(i) }).Style(s.Width(s.Fill), s.Padding(6), s.Radius(8), s.Gap(6), s.Background(func() s.Color {
						if min(selected.Get(), len(files)-1) == i {
							return p.SurfaceActive
						}
						return s.Transparent
					}), s.Hover(s.Background(p.SurfaceHover))).Children(func() {
						ui.Text(file.Path).Style(s.FontSize(12), s.TextColor(p.Text), s.Grow(1), s.SingleLine(true), s.MinWidth(0))
						ui.Text(fmt.Sprintf("+%d", file.Added)).Style(s.FontSize(11), s.TextColor(p.Success))
						ui.Text(fmt.Sprintf("−%d", file.Deleted)).Style(s.FontSize(11), s.TextColor(p.Danger))
					})
				}
			})
			ui.Dynamic(func() {
				file := files[min(selected.Get(), len(files)-1)]
				var old, newText strings.Builder
				var plus, minus int
				for _, line := range file.Lines {
					if line.Kind != "addition" {
						old.WriteString(line.Text + "\n")
					} else {
						plus++
					}
					if line.Kind != "deletion" {
						newText.WriteString(line.Text + "\n")
					} else {
						minus++
					}
				}
				// The v1 host caps large diffs. Never present a truncated response as complete.
				if plus < file.Added || minus < file.Deleted {
					ui.Text(a.t("hosts.partial")).Style(s.FontSize(12), s.TextColor(p.Warning))
				}
				state := newDiffFile(file.Name, file.Path, file.ChangeKind, old.String(), newText.String()).PanelDiff
				if layout.Get() == 1 {
					state.Layout = editor.DiffSplit
				}
				state.Font.Family = p.EffectiveMonoFont()
				editor.DiffView(state).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
			})
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true), s.Align(s.Center)).Children(func() {
			components.SecondaryButton(p, a.t("hosts.pr"), icons.pullRequest).Disabled(func() bool { r.content.Get(); return r.disabled() || !r.hasGit() }).OnClick(func() { pr.Set(true) })
			components.PrimaryButton(p, a.t("diff.commitPush"), nil).Disabled(func() bool {
				r.changes.Get()
				r.content.Get()
				return r.disabled() || !r.hasGit() || len(r.files) == 0 || r.loadingDiff
			}).OnClick(func() { commit.Set(true) })
		})
	})
	r.gitDialog(p, commit, false)
	r.gitDialog(p, pr, true)
}

func (r *remoteWorkspace) hasGit() bool {
	th := r.details[r.active]
	if th == nil || th.Workspace == "quick" {
		return false
	}
	for _, repo := range r.snapshot.Repos {
		if repo.ID == th.RepoID {
			return !repo.NonGit
		}
	}
	return false
}

func (r *remoteWorkspace) gitDialog(p components.Palette, open *ui.Signal[bool], pr bool) {
	a, h, id := r.app, r.host, r.active
	heading, placeholder := a.t("diff.commitPush"), a.t("commit.placeholder")
	if pr {
		heading, placeholder = a.t("hosts.pr"), a.t("hosts.prTitle")
	}
	title, body := ui.NewSignal(""), ui.NewSignal("")
	components.Modal(p, open, 460, heading, func() {
		th := r.details[id]
		if th == nil {
			return
		}
		ui.Text(h.Name+" · "+th.RepoName+" · "+th.Branch).Style(s.TextColor(p.TextSecondary), s.FontSize(12), s.SingleLine(true))
		components.TextField(p, "remote-git-title", title, placeholder)
		if pr {
			components.TextArea(p, "remote-git-body", body, a.t("hosts.prBody"))
		}
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			components.SecondaryButton(p, a.t("rename.cancel"), nil).OnClick(func() { open.Set(false) })
			components.PrimaryButton(p, heading, nil).Disabled(func() bool { return r.disabled() || strings.TrimSpace(title.Get()) == "" }).OnClick(func() {
				text, description := strings.TrimSpace(title.Peek()), body.Peek()
				var result core.PRResult
				r.write(func(ctx context.Context) error {
					if !pr {
						return h.CommitAndPush(ctx, id, text)
					}
					var err error
					result, err = h.CreatePR(ctx, id, text, description)
					return err
				}, func() {
					open.Set(false)
					title.Set("")
					body.Set("")
					if pr {
						a.toast(a.tf("chat.createdPR", map[string]any{"pr": result.URL}))
					} else {
						a.toast(a.t("hosts.committed"))
					}
					if r.active == id && r.diff {
						r.loadDiff()
					}
				})
			})
		})
		ui.Dynamic(func() {
			r.status.Get()
			if r.problem != "" {
				ui.Text(r.problem).Style(s.Width(s.Fill), s.FontSize(12), s.TextColor(p.Danger))
			}
		})
	})
}
