package coveui

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"cove/internal/components"
	"cove/internal/core"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

const maxDeliverableCards = 8

// isDeliverableFileExt identifies document, archive, media, and binary file
// types that warrant an explicit download/preview card below a chat message,
// avoiding card clutter for ordinary source-code links.
func isDeliverableFileExt(nameOrPath string) bool {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(nameOrPath))) {
	case ".pdf",
		".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx",
		".csv", ".tsv", ".rtf", ".epub",
		".odt", ".ods", ".odp", ".pages", ".numbers", ".key",
		".zip", ".tar", ".gz", ".tgz", ".7z", ".rar",
		".mp3", ".wav", ".m4a", ".flac", ".ogg",
		".mp4", ".mov", ".webm", ".mkv",
		".html", ".htm",
		".apk", ".dmg", ".pkg", ".msi", ".exe",
		".ics", ".vcf":
		return true
	default:
		return false
	}
}

func remoteCardFiles(m core.Message) []core.MessageFile {
	if len(m.Files) == 0 {
		return nil
	}
	var out []core.MessageFile
	for _, f := range m.Files {
		if f.Attached || isDeliverableFileExt(f.Name) {
			out = append(out, f)
			if len(out) >= maxDeliverableCards {
				break
			}
		}
	}
	return out
}

func matchRemoteMessageFile(m core.Message, rawURL string) (core.MessageFile, bool) {
	if len(m.Files) == 0 {
		return core.MessageFile{}, false
	}
	dest := cleanMarkdownDest(rawURL)
	if dest == "" || strings.HasPrefix(dest, "#") {
		return core.MessageFile{}, false
	}
	lower := strings.ToLower(dest)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "mailto:") || strings.HasPrefix(lower, "cove://") {
		return core.MessageFile{}, false
	}
	for _, f := range m.Files {
		for _, link := range f.Links {
			if link == rawURL || link == dest {
				return f, true
			}
		}
	}
	normDest := normalizeFileMatchKey(dest)
	if normDest == "" {
		return core.MessageFile{}, false
	}
	for _, f := range m.Files {
		for _, link := range f.Links {
			if normalizeFileMatchKey(link) == normDest {
				return f, true
			}
		}
		if normalizeFileMatchKey(f.Path) == normDest || normalizeFileMatchKey(f.Name) == normDest {
			return f, true
		}
		if f.Path != "" && strings.HasSuffix(normDest, "/"+normalizeFileMatchKey(f.Path)) {
			return f, true
		}
	}
	return core.MessageFile{}, false
}

func normalizeFileMatchKey(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "<") && strings.HasSuffix(s, ">") && len(s) > 2 {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	if strings.HasPrefix(strings.ToLower(s), "file://") {
		if u, err := url.Parse(s); err == nil {
			s = u.Path
		}
	}
	if idx := strings.IndexByte(s, '#'); idx >= 0 {
		s = s[:idx]
	}
	if idx := strings.IndexByte(s, '?'); idx >= 0 {
		s = s[:idx]
	}
	if unescaped, err := url.PathUnescape(s); err == nil {
		s = unescaped
	}
	if stripped, _, _ := splitColonLineSuffix(s); stripped != "" {
		s = stripped
	}
	s = strings.ReplaceAll(s, `\`, "/")
	s = strings.TrimPrefix(s, "./")
	return strings.TrimSpace(s)
}

func (a *App) promptSaveFile(title, defaultName string) (string, error) {
	clean := sanitizeDownloadFilename(defaultName)
	if a.saveFileDialogFunc != nil {
		return a.saveFileDialogFunc(clean)
	}
	defaultPath := clean
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dlDir := filepath.Join(home, "Downloads")
		if st, err := os.Stat(dlDir); err == nil && st.IsDir() {
			defaultPath = filepath.Join(dlDir, clean)
		}
	}
	return mygo.Dialog.Save(mygo.SaveDialogOptions{
		Parent:            a.Win,
		Title:             title,
		DefaultPath:       defaultPath,
		CreateDirectories: true,
	})
}

func (a *App) saveLocalFileCopy(srcPath string) {
	srcPath = strings.TrimSpace(srcPath)
	if srcPath == "" {
		return
	}
	// Capture localized title on the UI thread before opening the save dialog off-thread.
	title := a.t("file.saveTitle")
	run := func() {
		dst, err := a.promptSaveFile(title, filepath.Base(srcPath))
		if err != nil || strings.TrimSpace(dst) == "" {
			return
		}
		_ = copyFileAtomically(srcPath, dst)
	}
	if a.Win != nil {
		go run()
	} else {
		run()
	}
}

func copyFileAtomically(srcPath, dstPath string) error {
	in, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dstPath), ".cove-save-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, dstPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func sanitizeDownloadFilename(name string) string {
	base := filepath.Base(strings.TrimSpace(name))
	if base == "" || base == "." || base == ".." {
		return "download"
	}
	clean := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|' {
			return '_'
		}
		return r
	}, base)
	if clean == "" || clean == "." || clean == ".." {
		return "download"
	}
	return clean
}

func (r *remoteWorkspace) messageMarkdownOptions(threadID string, m core.Message) *markdown.Options {
	a := r.app
	opts := a.remoteMarkdownOptions()
	opts.OnLink = func(rawURL string) {
		if mf, ok := matchRemoteMessageFile(m, rawURL); ok {
			r.previewMessageFile(threadID, m.ID, mf)
			return
		}
		dest := cleanMarkdownDest(rawURL)
		lower := strings.ToLower(dest)
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
			a.openExternalURL(dest)
		}
	}
	opts.LinkMenu = func(menu *ui.Menu, rawURL string) {
		if mf, ok := matchRemoteMessageFile(m, rawURL); ok {
			menu.Item(a.t("file.preview")).OnClick(func() {
				r.previewMessageFile(threadID, m.ID, mf)
			})
			menu.Item(a.t("file.download")).OnClick(func() {
				r.downloadMessageFile(threadID, m.ID, mf)
			})
			menu.Item(a.t("link.copyPath")).OnClick(func() {
				a.writeClipboardText(cmp.Or(mf.Path, mf.Name))
			})
			menu.Separator()
			menu.EditItems()
			return
		}
		dest := cleanMarkdownDest(rawURL)
		lower := strings.ToLower(dest)
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
			menu.Item(a.t("link.openInBrowser")).OnClick(func() {
				a.openExternalURL(dest)
			})
			menu.Item(a.t("link.copyURL")).OnClick(func() {
				a.writeClipboardText(dest)
			})
			menu.Separator()
			menu.EditItems()
		}
	}
	return opts
}

func (r *remoteWorkspace) isDownloadingFile(fileID string) bool {
	return r.downloadingFiles != nil && r.downloadingFiles[fileID]
}

func (r *remoteWorkspace) setDownloadingFile(fileID string, active bool) {
	if r.downloadingFiles == nil {
		r.downloadingFiles = make(map[string]bool)
	}
	if active {
		r.downloadingFiles[fileID] = true
	} else {
		delete(r.downloadingFiles, fileID)
	}
	bumpSig(r.status)
}

func (r *remoteWorkspace) cacheRemoteMessageFile(ctx context.Context, threadID, messageID string, mf core.MessageFile) (string, error) {
	hostHash := sha256.Sum256([]byte(r.host.URL))
	versionTag := sanitizeDownloadFilename(cmp.Or(mf.Version, messageID))
	slot := hex.EncodeToString(hostHash[:6]) + "-" + sanitizeDownloadFilename(threadID) + "-" + sanitizeDownloadFilename(mf.ID) + "-" + versionTag
	dir := filepath.Join(os.TempDir(), "cove-remote-files", slot)
	target := filepath.Join(dir, sanitizeDownloadFilename(mf.Name))
	if st, err := os.Stat(target); err == nil && st.Mode().IsRegular() && st.Size() > 0 && (mf.Size <= 0 || st.Size() == mf.Size) {
		return target, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".part-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := r.host.DownloadMessageFile(ctx, threadID, messageID, mf.ID, tmp); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmpName, target); err != nil {
		return "", err
	}
	cleanup = false
	return target, nil
}

func (r *remoteWorkspace) previewMessageFile(threadID, messageID string, mf core.MessageFile) {
	a := r.app
	if r.isDownloadingFile(mf.ID) {
		return
	}
	r.setDownloadingFile(mf.ID, true)
	ctx := r.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	run := func() {
		localPath, err := r.cacheRemoteMessageFile(ctx, threadID, messageID, mf)
		finish := func() {
			r.setDownloadingFile(mf.ID, false)
			if err != nil {
				r.problem = a.tf("file.downloadFailed", map[string]any{"name": mf.Name, "error": err.Error()})
				bumpSig(r.status)
				return
			}
			if isSupportedImageExt(localPath) {
				a.openImageLightbox(localPath)
				a.markOverlays()
				return
			}
			a.openExternalURL(localPath)
		}
		if a.Win != nil {
			a.runOnUI(finish)
		} else {
			finish()
		}
	}
	if a.Win != nil {
		go run()
	} else {
		run()
	}
}

func (r *remoteWorkspace) downloadMessageFile(threadID, messageID string, mf core.MessageFile) {
	a := r.app
	if r.isDownloadingFile(mf.ID) {
		return
	}
	ctx := r.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	title := a.t("file.saveTitle")
	run := func() {
		dst, err := a.promptSaveFile(title, mf.Name)
		if err != nil || strings.TrimSpace(dst) == "" {
			return
		}
		markStart := func() { r.setDownloadingFile(mf.ID, true) }
		if a.Win != nil {
			a.runOnUI(markStart)
		} else {
			markStart()
		}
		saveErr := func() error {
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			tmp, err := os.CreateTemp(filepath.Dir(dst), ".cove-dl-*")
			if err != nil {
				return err
			}
			tmpName := tmp.Name()
			cleanup := true
			defer func() {
				if cleanup {
					_ = os.Remove(tmpName)
				}
			}()
			if _, err := r.host.DownloadMessageFile(ctx, threadID, messageID, mf.ID, tmp); err != nil {
				_ = tmp.Close()
				return err
			}
			if err := tmp.Close(); err != nil {
				return err
			}
			if err := os.Rename(tmpName, dst); err != nil {
				return err
			}
			cleanup = false
			return nil
		}()
		finish := func() {
			r.setDownloadingFile(mf.ID, false)
			if saveErr != nil {
				r.problem = a.tf("file.downloadFailed", map[string]any{"name": mf.Name, "error": saveErr.Error()})
				bumpSig(r.status)
			}
		}
		if a.Win != nil {
			a.runOnUI(finish)
		} else {
			finish()
		}
	}
	if a.Win != nil {
		go run()
	} else {
		run()
	}
}

// extractLinkedLocalDeliverableFiles finds unique existing local deliverable
// files (PDFs, spreadsheets, archives, etc.) linked in an assistant Markdown
// turn so local chats show the same preview/save card as remote sessions.
func extractLinkedLocalDeliverableFiles(mdText, worktreePath string) []string {
	if strings.TrimSpace(mdText) == "" || !strings.Contains(mdText, ".") {
		return nil
	}
	doc := parser.New(parser.Default)
	doc.Set(mdText)
	seen := make(map[string]bool)
	var out []string

	consider := func(raw string) {
		if len(out) >= maxDeliverableCards {
			return
		}
		p := resolveLocalFilePath(raw, worktreePath)
		if p == "" || seen[p] || !isDeliverableFileExt(p) {
			return
		}
		st := cachedLocalStat(p)
		if !st.exists || st.isDir || st.size <= 0 {
			return
		}
		seen[p] = true
		out = append(out, p)
	}

	for bi := 1; bi < doc.Len(); bi++ {
		in := doc.Inlines(bi)
		for k := 0; k < len(in); k++ {
			n := &in[k]
			switch n.Kind {
			case parser.Link:
				consider(n.Dest)
			case parser.Code:
				candidate := strings.TrimSpace(n.Text)
				if strings.Contains(candidate, ".") {
					consider(candidate)
				}
			case parser.Text:
				if strings.Contains(n.Text, "file://") {
					for _, raw := range reBareFileURL.FindAllString(n.Text, -1) {
						consider(strings.TrimRight(raw, ".,;:"))
					}
				}
			}
		}
	}
	return out
}

func (a *App) renderLocalDeliverableFileCards(pal components.Palette, pane *ChatPane, th *Thread, m *Message, paths []string) {
	if len(paths) == 0 {
		return
	}
	paneKey := "main"
	if pane != nil && pane.ID != "" {
		paneKey = pane.ID
	}
	ui.Column().Key("local-files-"+paneKey+"-"+m.ID).Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
		for idx, absPath := range paths {
			p := absPath
			name := filepath.Base(p)
			st := cachedLocalStat(p)
			subtitle := ""
			if st.size > 0 {
				subtitle = formatByteSize(st.size)
			}
			if th != nil && th.WorktreePath != "" {
				if rel, err := filepath.Rel(expandHome(th.WorktreePath), p); err == nil && filepath.IsLocal(rel) && filepath.ToSlash(rel) != name {
					if subtitle != "" {
						subtitle += " · " + filepath.ToSlash(rel)
					} else {
						subtitle = filepath.ToSlash(rel)
					}
				}
			}
			a.renderFileDownloadCard(
				pal,
				fmt.Sprintf("local-file-%s-%s-%d", paneKey, m.ID, idx),
				name,
				subtitle,
				false,
				func() { a.openMarkdownLinkFrom(pane, th, p) },
				func() { a.saveLocalFileCopy(p) },
				a.t("file.saveCopy"),
			)
		}
	})
}

func (r *remoteWorkspace) renderRemoteFileCards(pal components.Palette, msgKey, threadID string, m core.Message) {
	cards := remoteCardFiles(m)
	if len(cards) == 0 {
		return
	}
	a := r.app
	ui.Column().Key(msgKey+"-files").Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
		for _, file := range cards {
			mf := file
			ui.Dynamic(func() {
				r.status.Get()
				downloading := r.isDownloadingFile(mf.ID)
				subtitle := ""
				if downloading {
					subtitle = a.t("file.downloading")
				} else {
					var parts []string
					if mf.Size > 0 {
						parts = append(parts, formatByteSize(mf.Size))
					}
					if mf.Path != "" && mf.Path != mf.Name {
						parts = append(parts, mf.Path)
					}
					subtitle = strings.Join(parts, " · ")
				}
				a.renderFileDownloadCard(
					pal,
					msgKey+"-file-"+mf.ID,
					mf.Name,
					subtitle,
					downloading,
					func() { r.previewMessageFile(threadID, m.ID, mf) },
					func() { r.downloadMessageFile(threadID, m.ID, mf) },
					a.t("file.download"),
				)
			})
		}
	})
}

func (a *App) renderFileDownloadCard(
	pal components.Palette,
	key, name, subtitle string,
	downloading bool,
	onPreview, onDownload func(),
	downloadLabel string,
) {
	ui.Row().Key(key).Style(
		style.Width(style.Fill),
		style.Align(style.Center),
		style.Gap(8),
		style.Padding(7, 10),
		style.Radius(components.RadiusControl),
		style.Background(pal.Surface),
		style.BorderWidth(1),
		style.BorderColor(pal.Border),
	).Children(func() {
		ui.ButtonBase().Key(key+"-open").
			Label(name).
			Disabled(downloading).
			Style(
				style.Grow(1),
				style.MinWidth(0),
				style.Align(style.Center),
				style.Gap(8),
				style.Cursor(style.CursorPointer),
				style.Radius(6),
				style.Padding(2, 4),
				style.Hover(style.Background(pal.SurfaceHover)),
				components.HoverTransition,
			).
			OnClick(onPreview).
			Children(func() {
				ui.Box().Style(
					style.Width(28),
					style.Height(28),
					style.Radius(6),
					style.Background(pal.SurfaceMuted),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.NoShrink(true),
				).Children(func() {
					ui.Icon(icons.file).Style(style.FontSize(14), style.TextColor(pal.TextSecondary))
				})
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
					ui.Text(name).Style(
						style.FontSize(12.5),
						style.FontWeight(components.WeightMedium),
						style.TextColor(pal.Text),
						style.SingleLine(true),
						style.MinWidth(0),
					)
					if subtitle != "" {
						ui.Text(subtitle).Style(
							style.Font(pal.EffectiveMonoFont()),
							style.FontSize(10.5),
							style.FontFeatures(components.TabularNums),
							style.TextColor(pal.TextMuted),
							style.SingleLine(true),
							style.MinWidth(0),
						)
					}
				})
			})
		components.GhostButton(pal, a.t("file.preview"), nil, pal.TextSecondary, false).
			Key(key + "-preview-btn").
			Label(a.t("file.preview") + " " + name).
			Disabled(downloading).
			OnClick(onPreview)
		components.IconButton(pal, downloadLabel+" "+name, icons.download, false).
			Key(key + "-download-btn").
			Tooltip(downloadLabel).
			Disabled(downloading).
			OnClick(onDownload)
	})
}
