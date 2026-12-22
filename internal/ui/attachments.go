package coveui

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"cove/internal/components"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

const maxThumbDecodeBytes = 16 << 20 // 16 MiB guard for thumbnail decoding

// Attachment represents a local file, folder, or pasted image queued in a
// chat composer or sent inside a user message.
type Attachment struct {
	ID      string
	Name    string
	Path    string
	IsImage bool
	IsDir   bool
	Size    int64
	Thumb   ui.ImageSource
}

func isImagePath(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".tif", ".tiff", ".heic":
		return true
	default:
		return false
	}
}

func (a *App) attachmentsCacheDir() string {
	if strings.TrimSpace(a.attachmentDir) != "" {
		return a.attachmentDir
	}
	root, err := os.UserCacheDir()
	if err != nil || root == "" {
		root = os.TempDir()
	}
	return filepath.Join(root, "cove", "attachments")
}

// prepareAttachmentsFromPaths runs stat, file reads, and thumbnail image
// decoding off the UI thread so attaching large files never stalls a frame.
func prepareAttachmentsFromPaths(paths []string) []Attachment {
	if len(paths) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(paths))
	out := make([]Attachment, 0, len(paths))
	for _, raw := range paths {
		p := normalizeLocalFilePath(raw)
		if p == "" {
			continue
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		att := Attachment{
			Name:  filepath.Base(p),
			Path:  p,
			IsDir: info.IsDir(),
		}
		if !att.IsDir {
			att.IsImage = isImagePath(p)
			att.Size = info.Size()
		}
		if att.IsImage && att.Size > 0 && att.Size <= maxThumbDecodeBytes {
			if data, err := os.ReadFile(p); err == nil {
				if img, err := ui.DecodeImage(data); err == nil {
					att.Thumb = img
				}
			}
		}
		out = append(out, att)
	}
	return out
}

func (a *App) commitPreparedAttachments(tab *ChatTab, prepared []Attachment) int {
	if tab == nil || len(prepared) == 0 {
		return 0
	}
	added := 0
	for _, att := range prepared {
		if slices.ContainsFunc(tab.Attachments, func(existing Attachment) bool { return existing.Path == att.Path }) {
			continue
		}
		if att.ID == "" {
			att.ID = a.nextID("att")
		}
		tab.Attachments = append(tab.Attachments, att)
		added++
	}
	return added
}

func (a *App) addAttachmentPathsToTab(tab *ChatTab, paths []string) int {
	if tab == nil || len(paths) == 0 {
		return 0
	}
	return a.commitPreparedAttachments(tab, prepareAttachmentsFromPaths(paths))
}

func (a *App) addAttachmentPathsToTabAsync(tab *ChatTab, paths []string) {
	if tab == nil || len(paths) == 0 {
		return
	}
	if a.Win != nil {
		copied := slices.Clone(paths)
		go func() {
			prepared := prepareAttachmentsFromPaths(copied)
			if len(prepared) == 0 {
				return
			}
			a.postOnUI(func() {
				if a.commitPreparedAttachments(tab, prepared) > 0 {
					a.markChat()
				}
			})
		}()
		return
	}
	if a.addAttachmentPathsToTab(tab, paths) > 0 {
		a.markChat()
	}
}

func (a *App) renderComposerDropBanner(pal components.Palette, dragOverSig *ui.Signal[bool]) {
	ui.Show(dragOverSig, func() {
		ui.Row().Style(style.Width(style.Fill), style.Padding(4, 6), style.Radius(8), style.Background(pal.SurfaceMuted), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Icon(icons.paperclip).Style(style.FontSize(12), style.TextColor(pal.TextSecondary))
			ui.Text(func() string {
				_ = a.sig.locale.Get()
				return a.t("chat.dropToAttach")
			}).Style(style.FontSize(12), style.FontWeight(components.WeightMedium), style.TextColor(pal.Text), style.SingleLine(true))
		})
	})
}

// preparePastedPNG persists and decodes a pasted PNG off the UI thread.
func preparePastedPNG(dir, id string, pngBytes []byte) (Attachment, bool) {
	if len(pngBytes) == 0 {
		return Attachment{}, false
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Attachment{}, false
	}
	name := fmt.Sprintf("pasted-%s-%s.png", time.Now().Format("150405"), id)
	fullPath := filepath.Join(dir, name)
	if err := os.WriteFile(fullPath, pngBytes, 0o600); err != nil {
		return Attachment{}, false
	}
	att := Attachment{
		ID:      id,
		Name:    name,
		Path:    fullPath,
		IsImage: true,
		Size:    int64(len(pngBytes)),
	}
	if len(pngBytes) <= maxThumbDecodeBytes {
		if img, err := ui.DecodeImage(pngBytes); err == nil {
			att.Thumb = img
		}
	}
	return att, true
}

func (a *App) addPastedPNGToTab(tab *ChatTab, pngBytes []byte) bool {
	if tab == nil || len(pngBytes) == 0 {
		return false
	}
	att, ok := preparePastedPNG(a.attachmentsCacheDir(), a.nextID("img"), pngBytes)
	if !ok {
		return false
	}
	tab.Attachments = append(tab.Attachments, att)
	return true
}

func (a *App) removeAttachmentFromTab(tab *ChatTab, id string) {
	if tab == nil || id == "" {
		return
	}
	tab.Attachments = slices.DeleteFunc(tab.Attachments, func(att Attachment) bool { return att.ID == id })
}

// handleComposerPaste intercepts Cmd+V / Ctrl+V / Edit->Paste on chat textareas.
// Copied local files (Finder Cmd+C) and clipboard images (screenshots / Copy Image)
// are attached as composer chips and saved to disk; plain text falls through untouched.
func (a *App) handleComposerPaste(c *ui.Context, tab *ChatTab, text string) bool {
	if tab == nil || c == nil {
		return false
	}
	data := c.Clipboard().Data(transfer.FileList, transfer.URIList, transfer.PNG)
	if files, err := data.Files(); err == nil && len(files) > 0 {
		if a.Win != nil {
			a.addAttachmentPathsToTabAsync(tab, files)
			return true
		}
		if a.addAttachmentPathsToTab(tab, files) > 0 {
			a.markChat()
			return true
		}
	}
	if pngBytes, err := data.Read(transfer.PNG); err == nil && len(pngBytes) > 0 {
		// Only intercept image paste when clipboard has no regular text (or just an image URL),
		// so copying styled text from documents/spreadsheets still pastes text as expected.
		trimmed := strings.TrimSpace(text)
		if trimmed == "" || isLikelyImageURL(trimmed) {
			if a.Win != nil {
				dir := a.attachmentsCacheDir()
				id := a.nextID("img")
				payload := slices.Clone(pngBytes)
				go func() {
					att, ok := preparePastedPNG(dir, id, payload)
					if !ok {
						return
					}
					a.postOnUI(func() {
						tab.Attachments = append(tab.Attachments, att)
						a.markChat()
					})
				}()
				return true
			}
			if a.addPastedPNGToTab(tab, pngBytes) {
				a.markChat()
				return true
			}
			return false
		}
	}
	return false
}

func (a *App) openAttachmentPickerForTab(tab *ChatTab) {
	if tab == nil {
		return
	}
	if a.pickFilesFunc != nil {
		paths, err := a.pickFilesFunc()
		if err == nil && len(paths) > 0 {
			a.addAttachmentPathsToTab(tab, paths)
		}
		return
	}
	title := a.t("chat.attachFiles")
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:   a.Win,
			Title:    title,
			Multiple: true,
		})
		if err != nil || len(paths) == 0 {
			return
		}
		prepared := prepareAttachmentsFromPaths(paths)
		if len(prepared) == 0 {
			return
		}
		a.postOnUI(func() {
			if a.commitPreparedAttachments(tab, prepared) > 0 {
				a.markChat()
			}
		})
	}()
}

func (a *App) commitPreparedBotAttachments(draft *botDraft, prepared []Attachment) int {
	if len(prepared) == 0 {
		return 0
	}
	added := 0
	for _, att := range prepared {
		if slices.ContainsFunc(draft.composerAttachments, func(existing Attachment) bool { return existing.Path == att.Path }) {
			continue
		}
		if att.ID == "" {
			att.ID = a.nextID("batt")
		}
		draft.composerAttachments = append(draft.composerAttachments, att)
		added++
	}
	if added > 0 && a.bots.botDraft == draft {
		a.markBots()
	}
	return added
}

func (a *App) addBotAttachmentPaths(paths []string) {
	if len(paths) == 0 {
		return
	}
	draft := a.ensureBotsState().botDraft
	if a.Win != nil {
		copied := slices.Clone(paths)
		go func() {
			prepared := prepareAttachmentsFromPaths(copied)
			if len(prepared) == 0 {
				return
			}
			a.postOnUI(func() {
				a.commitPreparedBotAttachments(draft, prepared)
			})
		}()
		return
	}
	a.commitPreparedBotAttachments(draft, prepareAttachmentsFromPaths(paths))
}

func (a *App) handleBotComposerPaste(c *ui.Context, text string) bool {
	if c == nil {
		return false
	}
	draft := a.ensureBotsState().botDraft
	data := c.Clipboard().Data(transfer.FileList, transfer.URIList, transfer.PNG)
	if files, err := data.Files(); err == nil && len(files) > 0 {
		if a.Win != nil {
			a.addBotAttachmentPaths(files)
			return true
		}
		if a.commitPreparedBotAttachments(draft, prepareAttachmentsFromPaths(files)) > 0 {
			return true
		}
	}
	if pngBytes, err := data.Read(transfer.PNG); err == nil && len(pngBytes) > 0 {
		trimmed := strings.TrimSpace(text)
		if trimmed == "" || isLikelyImageURL(trimmed) {
			if a.Win != nil {
				dir := a.attachmentsCacheDir()
				id := a.nextID("bimg")
				payload := slices.Clone(pngBytes)
				go func() {
					att, ok := preparePastedPNG(dir, id, payload)
					if !ok {
						return
					}
					a.postOnUI(func() {
						a.commitPreparedBotAttachments(draft, []Attachment{att})
					})
				}()
				return true
			}
			if att, ok := preparePastedPNG(a.attachmentsCacheDir(), a.nextID("bimg"), pngBytes); ok {
				a.commitPreparedBotAttachments(draft, []Attachment{att})
				return true
			}
		}
	}
	return false
}

func (a *App) openBotAttachmentPicker() {
	draft := a.ensureBotsState().botDraft
	if a.pickFilesFunc != nil {
		paths, err := a.pickFilesFunc()
		if err == nil && len(paths) > 0 {
			a.commitPreparedBotAttachments(draft, prepareAttachmentsFromPaths(paths))
		}
		return
	}
	title := a.t("chat.attachFiles")
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:   a.Win,
			Title:    title,
			Multiple: true,
		})
		if err != nil || len(paths) == 0 {
			return
		}
		prepared := prepareAttachmentsFromPaths(paths)
		if len(prepared) == 0 {
			return
		}
		a.postOnUI(func() {
			a.commitPreparedBotAttachments(draft, prepared)
		})
	}()
}

// botAttachmentsFromPaths converts persisted message attachment paths into renderable Attachment chips
// without performing blocking thumbnail reads (renderAttachmentStrip loads image previews asynchronously).
func botAttachmentsFromPaths(paths []string) []Attachment {
	if len(paths) == 0 {
		return nil
	}
	out := make([]Attachment, 0, len(paths))
	for i, raw := range paths {
		p := normalizeLocalFilePath(raw)
		if p == "" {
			continue
		}
		out = append(out, Attachment{
			ID:      fmt.Sprintf("path-%d", i),
			Name:    filepath.Base(p),
			Path:    p,
			IsImage: isImagePath(p),
		})
	}
	return out
}

func normalizeLocalFilePath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if len(s) >= len("file://") && strings.EqualFold(s[:len("file://")], "file://") {
		if u, err := url.Parse(s); err == nil && u.Path != "" {
			urlPath := u.Path
			if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
				prefix := "/"
				if runtime.GOOS == "windows" && !(len(u.Host) == 2 && u.Host[1] == ':') {
					prefix = "//"
				}
				urlPath = prefix + u.Host + urlPath
			}
			// On Windows file:///C:/foo parses with a leading slash before drive letter.
			if runtime.GOOS == "windows" && len(urlPath) >= 3 && urlPath[0] == '/' && urlPath[2] == ':' {
				urlPath = urlPath[1:]
			}
			s = filepath.FromSlash(urlPath)
		}
	}
	return filepath.Clean(s)
}

func isLikelyImageURL(s string) bool {
	lower := strings.ToLower(strings.TrimSpace(s))
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") && !strings.HasPrefix(lower, "file://") {
		return false
	}
	if idx := strings.IndexAny(lower, "?#"); idx >= 0 {
		lower = lower[:idx]
	}
	return isImagePath(lower)
}

// buildAgentPromptWithAttachments appends canonical local attachment paths to
// the prompt so Claude, Codex, and Antigravity CLIs can inspect every attachment,
// and returns image paths separately for CLIs that accept native image blocks/flags.
func buildAgentPromptWithAttachments(prompt string, atts []Attachment) (string, []string) {
	p, imgs, _ := buildAgentPromptWithFiles(prompt, atts)
	return p, imgs
}

// buildAgentPromptWithFiles returns the formatted prompt text alongside separate
// image paths and non-image local file paths (used for ACP resource_link blocks).
func buildAgentPromptWithFiles(prompt string, atts []Attachment) (string, []string, []string) {
	if len(atts) == 0 {
		return prompt, nil, nil
	}
	var lines []string
	var images []string
	var files []string
	for _, att := range atts {
		if att.Path == "" {
			continue
		}
		switch {
		case att.IsDir:
			// ACP resource links accept files, so directories travel in the prompt.
			lines = append(lines, fmt.Sprintf("[Attached folder: %s]", att.Path))
		case att.IsImage:
			images = append(images, att.Path)
			lines = append(lines, fmt.Sprintf("[Attached image: %s]", att.Path))
		default:
			files = append(files, att.Path)
			lines = append(lines, fmt.Sprintf("[Attached file: %s]", att.Path))
		}
	}
	if len(lines) == 0 {
		return prompt, nil, nil
	}
	block := strings.Join(lines, "\n")
	if strings.TrimSpace(prompt) == "" {
		return block, images, files
	}
	return prompt + "\n\n" + block, images, files
}

func cloneAttachments(atts []Attachment) []Attachment {
	if len(atts) == 0 {
		return nil
	}
	out := make([]Attachment, len(atts))
	copy(out, atts)
	return out
}

func attachmentImagePaths(atts []Attachment) []string {
	var imgs []string
	for _, item := range atts {
		if item.IsImage && strings.TrimSpace(item.Path) != "" {
			imgs = append(imgs, item.Path)
		}
	}
	return imgs
}

// renderAttachmentStrip renders compact image thumbnail pills and file chips
// inside a composer (removable) or message bubble (read-only). Without an
// explicit lightbox provider, image clicks stay scoped to this strip's own
// images so Bot chats and composers never leak activeThread images.
func (a *App) renderAttachmentStrip(pal components.Palette, keyPrefix string, atts []Attachment, removable bool, onRemove func(string)) {
	a.renderAttachmentStripWithLightbox(pal, keyPrefix, atts, removable, onRemove, nil)
}

func (a *App) renderAttachmentStripWithLightbox(pal components.Palette, keyPrefix string, atts []Attachment, removable bool, onRemove func(string), lightboxImages func() []string) {
	if len(atts) == 0 {
		return
	}
	ui.Row().Key(keyPrefix).Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
		for _, item := range atts {
			att := item
			chip := ui.Row().Key(keyPrefix+"-"+att.ID).
				Style(
					style.Padding(4, 8, 4, 5),
					style.Radius(9),
					style.Gap(7),
					style.Align(style.Center),
					style.Background(pal.SurfaceMuted),
					style.BorderWidth(1),
					style.BorderColor(pal.BorderSubtle),
				)
			chip.Children(func() {
				renderThumb := func(src ui.ImageSource) {
					if att.IsImage && src != nil {
						imgSrc := src
						ui.Box().Style(
							style.Width(26),
							style.Height(26),
							style.Radius(6),
							style.Overflow(style.Clip),
							style.BorderWidth(1),
							style.BorderColor(pal.BorderSubtle),
							style.NoShrink(true),
						).Children(func() {
							ui.Image(func() ui.ImageSource { return imgSrc }).Style(style.Width(26), style.Height(26))
						})
						return
					}
					_, _, isCode := changedFileDirAndExt(att.Name)
					ic := icons.file
					if att.IsDir {
						ic = icons.folder
					} else if isCode {
						ic = icons.fileCode
					}
					ui.Box().Style(
						style.Width(24),
						style.Height(24),
						style.Radius(6),
						style.Background(pal.Surface),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.NoShrink(true),
					).Children(func() {
						ui.Icon(ic).Style(style.FontSize(12), style.TextColor(pal.TextMuted))
					})
				}

				renderContent := func() {
					if att.IsImage && att.Thumb == nil && att.Path != "" {
						// Persisted attachments decode asynchronously after mount;
						// subscribe to chatRev/botsRev so the thumbnail swaps in from
						// its placeholder icon without rebuilding the whole message row.
						ui.Dynamic(func() {
							if a.sig.chatRev != nil {
								_ = a.sig.chatRev.Get()
							}
							if a.sig.botsRev != nil {
								_ = a.sig.botsRev.Get()
							}
							entry := a.loadCachedImage(att.Path)
							entry.mu.Lock()
							src := entry.src
							entry.mu.Unlock()
							renderThumb(src)
						})
					} else {
						renderThumb(att.Thumb)
					}

					ui.Column().Style(style.Gap(1)).Children(func() {
						ui.Text(truncateRunes(att.Name, 24)).Style(style.FontSize(11.5), style.FontWeight(components.WeightMedium), style.TextColor(pal.Text), style.SingleLine(true))
						if att.Size > 0 {
							ui.Text(formatByteSize(att.Size)).Style(style.Font(pal.EffectiveMonoFont()), style.FontSize(10), style.TextColor(pal.TextMuted), style.SingleLine(true))
						}
					})
				}

				if att.Path != "" {
					attPath := att.Path
					attIsImage := att.IsImage
					previewBtn := ui.ButtonBase().Key("open-att-"+keyPrefix+"-"+att.ID).
						Label(att.Name).
						Style(style.Gap(7), style.Align(style.Center), style.Cursor(style.CursorPointer)).
						OnClick(func() {
							if attIsImage {
								var imgs []string
								if !removable && lightboxImages != nil {
									imgs = lightboxImages()
								} else {
									imgs = attachmentImagePaths(atts)
								}
								a.openImageLightboxWithList(imgs, attPath)
								a.markOverlays()
								return
							}
							a.openMarkdownLink(attPath)
						})
					previewBtn.Children(renderContent)
				} else {
					renderContent()
				}

				if removable {
					attID := att.ID
					rm := ui.ButtonBase().Key("rm-att-"+attID).
						Label(a.tf("chat.removeAttachment", map[string]any{"name": att.Name})).
						Style(
							style.Width(18),
							style.Height(18),
							style.Radius(components.RadiusPill),
							style.Align(style.Center),
							style.Justify(style.Center),
							style.Cursor(style.CursorPointer),
							style.Hover(style.Background(pal.SurfaceHover)),
							components.HoverTransition,
						).
						OnClick(func() {
							if onRemove != nil {
								onRemove(attID)
							}
						})
					rm.Children(func() {
						ui.Icon(icons.closeX).Style(style.FontSize(10), style.TextColor(pal.TextMuted))
					})
				}
			})
		}
	})
}
