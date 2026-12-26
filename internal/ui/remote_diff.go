package coveui

import (
	"context"
	"fmt"
	"strings"

	"cove/internal/components"
	"cove/internal/config"
	"cove/internal/core"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func (r *remoteWorkspace) inspector(p components.Palette) {
	r.renderUnifiedInspector(p, r.app.activeTab())
}

func (r *remoteWorkspace) renderUnifiedInspector(p components.Palette, tab *ChatTab) {
	a := r.app
	threadID := r.activeThreadID()
	if tab != nil && tab.HostURL == r.host.URL && tab.ThreadID != "" {
		threadID = tab.ThreadID
	}
	selected, layout := ui.NewSignal(0), ui.NewSignal(0)
	initialTab := 0
	if tab != nil {
		initialTab = tab.RemoteInspectorTab
	}
	section := ui.NewSignal(initialTab)
	commit, prModal, addReview, delWT := ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal(false)
	delInfo := ui.NewSignal[*core.WorktreeRemovalInfo](nil)
	delLoading := ui.NewSignal(false)
	reviewText := ui.NewSignal("")
	reviewPath := ui.NewSignal("")
	reviewLine := ui.NewSignal(1)

	ui.Column().Key("remote-changes-"+r.host.URL+"-"+threadID).Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(10), s.Padding(0, 12, 12, 12), s.BorderWidth(0, 0, 0, 1), s.BorderColor(p.BorderSubtle)).Children(func() {
		inspectorTitleBar().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.BorderSubtle)).Children(func() {
			ui.Text(a.t("diff.changes")).Style(s.Grow(1), s.SingleLine(true), s.MinWidth(0), s.FontSize(14), s.FontWeight(components.WeightMedium), s.TextColor(p.Text))
			components.IconButton(p, a.t("review.add"), icons.edit, false).Key("remote-review-add").Disabled(func() bool { return r.disabled() || threadID == "" }).OnClick(func() {
				if len(r.files) > 0 {
					reviewPath.Set(r.files[min(selected.Peek(), len(r.files)-1)].Path)
				}
				reviewLine.Set(1)
				reviewText.Set("")
				addReview.Set(true)
			})
			components.IconButton(p, a.t("diff.deleteWorktree"), icons.trash, false).Key("remote-delete-wt").Disabled(func() bool { return r.disabled() || threadID == "" }).OnClick(func() {
				delInfo.Set(nil)
				delLoading.Set(true)
				delWT.Set(true)
				h, ctx := r.host, r.ctx
				go func() {
					info, err := h.InspectWorktreeRemoval(ctx, threadID)
					r.post(ctx, func() {
						delLoading.Set(false)
						if err == nil {
							delInfo.Set(&info)
						}
					})
				}()
			})
			components.IconButton(p, a.t("diff.refresh"), icons.refresh, false).Disabled(func() bool { r.changes.Get(); return r.disabled() || r.loadingDiff }).OnClick(r.loadDiff)
			components.IconButton(p, a.t("diff.closePanel"), icons.closeX, false).OnClick(r.toggleDiff)
		})

		components.Segmented(p, section, true, a.t("diff.changes"), a.t("remote.tabFiles"), a.t("remote.tabPR"))

		ui.Dynamic(func() {
			cur := section.Get()
			if tab != nil {
				tab.RemoteInspectorTab = cur
			}
			switch cur {
			case 1:
				r.renderFilesTab(p, threadID)
				return
			case 2:
				r.renderPRTab(p, threadID)
				return
			}

			// Tab 0: Changes + Diff + Inline Review Notes.
			components.Segmented(p, layout, true, a.t("diff.unified"), a.t("diff.split"))
			// Keep review notes reactive on r.reviewRev alone so streaming chat deltas
			// (r.content) never rebuild the GPU editor.DiffView below.
			ui.Dynamic(func() {
				r.reviewRev.Get()
				if th := r.details[threadID]; th != nil && len(th.ReviewNotes) > 0 {
					r.renderRemoteReviewNotes(p, threadID, th.ReviewNotes)
				}
			})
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
						idx, f := i, file
						ui.ButtonBase().Label(f.Path).Key("file-"+f.Path).OnClick(func() { selected.Set(idx) }).Style(s.Width(s.Fill), s.Padding(6), s.Radius(8), s.Gap(6), s.Background(func() s.Color {
							if min(selected.Get(), len(files)-1) == idx {
								return p.SurfaceActive
							}
							return s.Transparent
						}), s.Hover(s.Background(p.SurfaceHover))).Children(func() {
							ui.Text(f.Path).Style(s.FontSize(12), s.TextColor(p.Text), s.Grow(1), s.SingleLine(true), s.MinWidth(0))
							ui.Text(fmt.Sprintf("+%d", f.Added)).Style(s.FontSize(11), s.TextColor(p.Success))
							ui.Text(fmt.Sprintf("−%d", f.Deleted)).Style(s.FontSize(11), s.TextColor(p.Danger))
						})
					}
				})
				ui.Dynamic(func() {
					file := files[min(selected.Get(), len(files)-1)]
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
						ui.Text(file.Path).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Font(p.EffectiveMonoFont()), s.FontSize(11), s.TextColor(p.TextSecondary))
						components.GhostButton(p, a.t("diff.quoteInChat"), nil, p.TextSecondary, false).Key("remote-quote-file").OnClick(func() {
							r.addQuotedRef(threadID, file.Path)
						})
					})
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
					if plus < file.Added || minus < file.Deleted {
						ui.Text(a.t("hosts.partial")).Style(s.FontSize(12), s.TextColor(p.Warning))
					}
					state := newDiffFile(file.Name, file.Path, file.ChangeKind, old.String(), newText.String()).PanelDiff
					if layout.Get() == 1 {
						state.Layout = editor.DiffSplit
					}
					state.Font.Family = p.EffectiveMonoFont()
					state.OnGutterButton = func(line editor.DiffLineRange) {
						reviewPath.Set(file.Path)
						reviewLine.Set(line.Start)
						reviewText.Set("")
						addReview.Set(true)
					}
					a.bindDiffSplit(state)
					diffEl := editor.DiffView(state).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
					bindDiffEditCommandRefresh(diffEl, state)
				})
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true), s.Align(s.Center)).Children(func() {
				components.SecondaryButton(p, a.t("hosts.pr"), icons.pullRequest).Disabled(func() bool { r.content.Get(); return r.disabled() || !r.hasGit(threadID) }).OnClick(func() { prModal.Set(true) })
				components.PrimaryButton(p, a.t("diff.commitPush"), nil).Disabled(func() bool {
					r.changes.Get()
					r.content.Get()
					return r.disabled() || !r.hasGit(threadID) || len(r.files) == 0 || r.loadingDiff
				}).OnClick(func() { commit.Set(true) })
			})
		})
	})

	r.gitDialog(p, threadID, commit, false)
	r.gitDialog(p, threadID, prModal, true)
	r.reviewNoteDialog(p, threadID, addReview, reviewPath, reviewLine, reviewText)
	r.deleteWorktreeDialog(p, threadID, delWT, delLoading, delInfo)
}

func (r *remoteWorkspace) renderRemoteReviewNotes(p components.Palette, threadID string, notes []config.SavedReviewNote) {
	a := r.app
	components.Inset(p).Key("remote-review-notes-"+threadID).Style(s.Width(s.Fill), s.Padding(8, 10), s.Gap(6)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Text(a.tf("review.notes", map[string]any{"count": len(notes)})).Style(s.Grow(1), s.FontSize(12), s.FontWeight(components.WeightMedium), s.TextColor(p.Text))
			components.PrimaryButton(p, a.t("review.send"), icons.send).Key("remote-review-send").Disabled(r.disabled).OnClick(func() {
				var b strings.Builder
				b.WriteString("Please address these review comments:\n")
				for _, n := range notes {
					if n.Resolved {
						continue
					}
					loc := n.Anchor.Path
					if n.Anchor.Start > 0 {
						loc = fmt.Sprintf("%s:%d", loc, n.Anchor.Start)
					}
					b.WriteString(fmt.Sprintf("- [%s] %s\n", loc, strings.TrimSpace(n.Text)))
				}
				r.draft(threadID).Set(b.String())
				r.send(threadID)
			})
		})
		for _, note := range notes {
			n := note
			ui.Row().Key("rnote-"+n.ID).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
				loc := n.Anchor.Path
				if n.Anchor.Start > 0 {
					loc = fmt.Sprintf("%s:%d", loc, n.Anchor.Start)
				}
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					if loc != "" {
						ui.Text(loc).Style(s.Font(p.EffectiveMonoFont()), s.FontSize(10), s.TextColor(p.TextMuted), s.SingleLine(true))
					}
					ui.Text(n.Text).Style(s.FontSize(12), s.TextColor(p.Text))
				})
				components.IconButton(p, a.t("menu.close"), icons.closeX, false).Key("rnote-del-" + n.ID).OnClick(func() {
					r.deleteReviewNote(threadID, n.ID)
				})
			})
		}
	})
}

func (r *remoteWorkspace) reviewNoteDialog(p components.Palette, threadID string, open *ui.Signal[bool], filePath *ui.Signal[string], line *ui.Signal[int], body *ui.Signal[string]) {
	a := r.app
	components.Modal(p, open, 440, a.t("review.add"), func() {
		ui.Text(fmt.Sprintf("%s:%d", filePath.Get(), line.Get())).Style(s.Font(p.EffectiveMonoFont()), s.FontSize(11), s.TextColor(p.TextSecondary))
		components.TextArea(p, "remote-review-body", body, a.t("review.placeholder"))
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			components.SecondaryButton(p, a.t("rename.cancel"), nil).OnClick(func() { open.Set(false) })
			components.PrimaryButton(p, a.t("review.save"), nil).Disabled(func() bool {
				return r.disabled() || strings.TrimSpace(body.Get()) == ""
			}).OnClick(func() {
				txt := strings.TrimSpace(body.Peek())
				if txt == "" {
					return
				}
				r.upsertReviewNote(threadID, config.SavedReviewNote{
					Text: txt,
					Anchor: config.SavedReviewAnchor{
						Path:  filePath.Peek(),
						Start: line.Peek(),
						End:   line.Peek(),
					},
				})
				body.Set("")
				open.Set(false)
			})
		})
	})
}

func (r *remoteWorkspace) deleteWorktreeDialog(p components.Palette, threadID string, open *ui.Signal[bool], loading *ui.Signal[bool], infoSig *ui.Signal[*core.WorktreeRemovalInfo]) {
	a := r.app
	components.Modal(p, open, 460, a.t("diff.deleteWorktree"), func() {
		ui.Dynamic(func() {
			if loading.Get() {
				ui.Text(a.t("hosts.loading")).Style(s.FontSize(12), s.TextColor(p.TextSecondary))
				return
			}
			info := infoSig.Get()
			if info != nil {
				if info.Branch != "" {
					ui.Text(info.Branch+" · "+info.WorktreePath).Style(s.Font(p.EffectiveMonoFont()), s.FontSize(11), s.TextColor(p.TextSecondary))
				}
				if info.Dirty {
					ui.Text(a.tf("remote.worktreeDirtyWarning", map[string]any{"count": info.DirtyCount})).Style(s.FontSize(12), s.TextColor(p.Warning))
				}
				if info.Unmerged {
					ui.Text(a.t("remote.worktreeUnmergedWarning")).Style(s.FontSize(12), s.TextColor(p.Warning))
				}
				if info.Detached {
					ui.Text(a.t("remote.worktreeDetachedWarning")).Style(s.FontSize(12), s.TextColor(p.Danger))
				}
			}
		})
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			components.SecondaryButton(p, a.t("rename.cancel"), nil).OnClick(func() { open.Set(false) })
			components.SecondaryButton(p, a.t("remote.deleteSessionOnly"), nil).Disabled(r.disabled).OnClick(func() {
				open.Set(false)
				r.deleteThread(threadID, false, false)
			})
			components.PrimaryButton(p, a.t("diff.deleteWorktree"), icons.trash).Disabled(r.disabled).OnClick(func() {
				info := infoSig.Peek()
				discard := info != nil && info.Dirty
				open.Set(false)
				r.deleteThread(threadID, true, discard)
			})
		})
	})
}

func (r *remoteWorkspace) hasGit(threadID string) bool {
	if threadID == "" {
		threadID = r.activeThreadID()
	}
	th := r.details[threadID]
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

func (r *remoteWorkspace) gitDialog(p components.Palette, id string, open *ui.Signal[bool], pr bool) {
	a, h := r.app, r.host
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
						r.loadPR(id, true)
					} else {
						a.toast(a.t("hosts.committed"))
					}
					if r.activeThreadID() == id {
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
