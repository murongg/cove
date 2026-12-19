package coveui

import (
	"context"
	"path"
	"strings"

	"cove/internal/components"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (r *remoteWorkspace) loadThreadFiles(threadID, relDir string) {
	if !r.online || threadID == "" {
		return
	}
	h, ctx := r.host, r.ctx
	r.fileLoading = true
	r.fileDir[threadID] = relDir
	bumpSig(r.fileRev)
	go func() {
		entries, err := h.ListThreadFiles(ctx, threadID, relDir)
		r.post(ctx, func() {
			r.fileLoading = false
			if err != nil {
				r.fail(err)
				bumpSig(r.status)
			} else {
				r.fileEntries[threadID] = entries
			}
			bumpSig(r.fileRev)
		})
	}()
}

func (r *remoteWorkspace) openRemoteFile(threadID, relPath string) {
	if !r.online || threadID == "" || relPath == "" {
		return
	}
	h, ctx := r.host, r.ctx
	r.fileLoading = true
	bumpSig(r.fileRev)
	go func() {
		fc, err := h.ReadThreadFile(ctx, threadID, relPath)
		r.post(ctx, func() {
			r.fileLoading = false
			if err != nil {
				r.fail(err)
				bumpSig(r.status)
			} else {
				r.openFile[threadID] = &fc
				if r.fileDraft[threadID] == nil {
					r.fileDraft[threadID] = ui.NewSignal(fc.Content)
				} else {
					r.fileDraft[threadID].Set(fc.Content)
				}
				r.fileDirty[threadID] = false
			}
			bumpSig(r.fileRev)
		})
	}()
}

func (r *remoteWorkspace) saveRemoteFile(threadID string, force bool) {
	fc := r.openFile[threadID]
	draft := r.fileDraft[threadID]
	if fc == nil || draft == nil || fc.ReadOnly || !r.writable() {
		return
	}
	content := draft.Peek()
	h := r.host
	r.writeWithConflictRetry(func(ctx context.Context) error {
		return h.WriteThreadFile(ctx, threadID, fc.Path, content, force)
	}, func() {
		fc.Content = content
		r.fileDirty[threadID] = false
		r.app.toast(r.app.t("remote.fileSaved"))
		bumpSig(r.fileRev)
		r.loadDiff()
	}, func() {
		r.saveRemoteFile(threadID, true)
	})
}

func (r *remoteWorkspace) renderFilesTab(pal components.Palette, threadID string) {
	a := r.app
	if threadID == "" {
		ui.Text(a.t("diff.emptyTitle")).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
		return
	}
	if _, loaded := r.fileEntries[threadID]; !loaded && !r.fileLoading {
		r.loadThreadFiles(threadID, "")
	}
	ui.Dynamic(func() {
		r.fileRev.Get()
		curDir := r.fileDir[threadID]
		entries := r.fileEntries[threadID]
		fc := r.openFile[threadID]

		// Breadcrumb / navigation row.
		ui.Row().Key("rfile-nav-"+threadID).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			if curDir != "" {
				components.IconButton(pal, a.t("remote.parentDir"), icons.arrowLeft, false).Key("rfile-up").OnClick(func() {
					parent := path.Dir(curDir)
					if parent == "." {
						parent = ""
					}
					r.loadThreadFiles(threadID, parent)
				})
			}
			lbl := "/" + curDir
			ui.Text(lbl).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Font(pal.EffectiveMonoFont()), s.FontSize(11), s.TextColor(pal.TextSecondary))
			components.IconButton(pal, a.t("diff.refresh"), icons.refresh, false).Key("rfile-refresh").Disabled(r.disabled).OnClick(func() {
				r.loadThreadFiles(threadID, curDir)
			})
		})

		// Directory entries list.
		ui.ScrollView().Key("rfile-list-"+threadID).Style(s.Width(s.Fill), s.MaxHeight(160)).Children(func() {
			if r.fileLoading && len(entries) == 0 {
				ui.Text(a.t("hosts.loading")).Style(s.FontSize(12), s.TextColor(pal.TextMuted), s.Padding(6, 4))
				return
			}
			for _, ent := range entries {
				entry := ent
				icon := icons.fileCode
				if entry.IsDir {
					icon = icons.folder
				}
				selected := fc != nil && fc.Path == entry.Path
				bg := s.Transparent
				if selected {
					bg = pal.SurfaceActive
				}
				ui.ButtonBase().Key("rfent-"+entry.Path).Label(entry.Name).Style(
					s.Width(s.Fill), s.Padding(5, 8), s.Radius(8), s.Gap(6), s.Align(s.Center),
					s.Background(bg), s.Hover(s.Background(pal.SurfaceHover)),
				).OnClick(func() {
					if entry.IsDir {
						r.loadThreadFiles(threadID, entry.Path)
					} else {
						r.openRemoteFile(threadID, entry.Path)
					}
				}).Children(func() {
					ui.Icon(icon).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
					ui.Text(entry.Name).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.FontSize(12), s.TextColor(pal.Text))
					if entry.IsDir {
						ui.Icon(icons.chevronR).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
					}
				})
			}
		})

		components.Divider(pal)

		// Active file viewer / editor.
		if fc == nil {
			ui.Text(a.t("remote.selectFileHint")).Style(s.FontSize(12), s.TextColor(pal.TextMuted), s.Padding(8, 2))
			return
		}
		ui.Column().Key("rfile-editor-"+fc.Path).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Gap(6)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Text(fc.Path).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Font(pal.EffectiveMonoFont()), s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text))
				components.GhostButton(pal, a.t("diff.quoteInChat"), nil, pal.TextSecondary, false).Key("rfile-quote").OnClick(func() {
					r.addQuotedRef(threadID, fc.Path)
				})
				if !fc.ReadOnly {
					components.PrimaryButton(pal, a.t("remote.saveFile"), nil).Key("rfile-save").Disabled(func() bool {
						return r.disabled() || r.fileDraft[threadID] == nil || r.fileDraft[threadID].Get() == fc.Content
					}).OnClick(func() {
						r.saveRemoteFile(threadID, false)
					})
				}
			})
			if fc.Binary {
				ui.Text(a.t("remote.binaryFile")).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
				return
			}
			if fc.Truncated {
				ui.Text(a.t("hosts.partial")).Style(s.FontSize(11), s.TextColor(pal.Warning))
			}
			draft := r.fileDraft[threadID]
			if draft == nil {
				draft = ui.NewSignal(fc.Content)
				r.fileDraft[threadID] = draft
			}
			ui.TextAreaBase(draft).Key("rfile-textarea-"+fc.Path).ReadOnly(fc.ReadOnly).Style(
				s.Width(s.Fill), s.Grow(1), s.MinHeight(120),
				s.Padding(10), s.Radius(10),
				s.Background(pal.Surface), s.BorderWidth(1), s.BorderColor(pal.Border),
				s.Font(pal.EffectiveMonoFont()), s.FontSize(11), s.TextColor(pal.Text),
			)
		})
	})
}

func (r *remoteWorkspace) openFileInInspector(tab *ChatTab, relPath string) {
	if tab == nil || tab.ThreadID == "" {
		return
	}
	clean := strings.TrimPrefix(strings.TrimSpace(relPath), "/")
	if clean == "" {
		return
	}
	tab.RemoteInspectorTab = 1
	r.app.ShowDiff = true
	r.app.sig.showDiff.Set(true)
	r.openRemoteFile(tab.ThreadID, clean)
	r.app.markDiff()
}
