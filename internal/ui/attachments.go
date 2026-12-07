package coveui

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"cove/internal/components"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

const maxThumbDecodeBytes = 16 << 20 // 16 MiB guard for thumbnail decoding

// Attachment represents a pasted image, dropped file, or picked local file
// queued in a chat composer or sent inside a user message.
type Attachment struct {
	ID      string
	Name    string
	Path    string
	IsImage bool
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

func (a *App) addAttachmentPathsToTab(tab *ChatTab, paths []string) int {
	if tab == nil || len(paths) == 0 {
		return 0
	}
	added := 0
	for _, raw := range paths {
		p := normalizeLocalFilePath(raw)
		if p == "" {
			continue
		}
		info, err := os.Stat(p)
		if err != nil || info.IsDir() {
			continue
		}
		if slices.ContainsFunc(tab.Attachments, func(att Attachment) bool { return att.Path == p }) {
			continue
		}
		att := Attachment{
			ID:      a.nextID("att"),
			Name:    filepath.Base(p),
			Path:    p,
			IsImage: isImagePath(p),
			Size:    info.Size(),
		}
		if att.IsImage && info.Size() > 0 && info.Size() <= maxThumbDecodeBytes {
			if data, err := os.ReadFile(p); err == nil {
				if img, err := ui.DecodeImage(data); err == nil {
					att.Thumb = img
				}
			}
		}
		tab.Attachments = append(tab.Attachments, att)
		added++
	}
	return added
}

func (a *App) addPastedPNGToTab(tab *ChatTab, pngBytes []byte) bool {
	if tab == nil || len(pngBytes) == 0 {
		return false
	}
	dir := a.attachmentsCacheDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false
	}
	id := a.nextID("img")
	name := fmt.Sprintf("pasted-%s-%s.png", time.Now().Format("150405"), id)
	fullPath := filepath.Join(dir, name)
	if err := os.WriteFile(fullPath, pngBytes, 0o600); err != nil {
		return false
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
func (a *App) handleComposerPaste(svc ui.Services, tab *ChatTab, text string) bool {
	if tab == nil {
		return false
	}
	data := svc.ReadClipboardData(transfer.FileList, transfer.URIList, transfer.PNG)
	if files, err := data.Files(); err == nil && len(files) > 0 {
		if a.addAttachmentPathsToTab(tab, files) > 0 {
			return true
		}
	}
	if pngBytes, err := data.Read(transfer.PNG); err == nil && len(pngBytes) > 0 {
		// Only intercept image paste when clipboard has no regular text (or just an image URL),
		// so copying styled text from documents/spreadsheets still pastes text as expected.
		trimmed := strings.TrimSpace(text)
		if trimmed == "" || isLikelyImageURL(trimmed) {
			return a.addPastedPNGToTab(tab, pngBytes)
		}
	}
	return false
}

func (a *App) openAttachmentPickerForTab(c *ui.Context, tab *ChatTab) {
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
	title := a.t(c, "chat.attachFiles")
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:   a.Win,
			Title:    title,
			Multiple: true,
		})
		if err != nil || len(paths) == 0 {
			return
		}
		a.runOnUI(func() {
			a.addAttachmentPathsToTab(tab, paths)
		})
	}()
}

func normalizeLocalFilePath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "file://") {
		if u, err := url.Parse(s); err == nil && u.Path != "" {
			s = u.Path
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

// buildAgentPromptWithAttachments appends canonical local file/image paths to
// the prompt so Claude, Codex, and Antigravity CLIs can inspect every attachment,
// and returns image paths separately for CLIs that accept native --image flags.
func buildAgentPromptWithAttachments(prompt string, atts []Attachment) (string, []string) {
	if len(atts) == 0 {
		return prompt, nil
	}
	var lines []string
	var images []string
	for _, att := range atts {
		if att.Path == "" {
			continue
		}
		if att.IsImage {
			images = append(images, att.Path)
			lines = append(lines, fmt.Sprintf("[Attached image: %s]", att.Path))
		} else {
			lines = append(lines, fmt.Sprintf("[Attached file: %s]", att.Path))
		}
	}
	if len(lines) == 0 {
		return prompt, nil
	}
	block := strings.Join(lines, "\n")
	if strings.TrimSpace(prompt) == "" {
		return block, images
	}
	return prompt + "\n\n" + block, images
}

func cloneAttachments(atts []Attachment) []Attachment {
	if len(atts) == 0 {
		return nil
	}
	out := make([]Attachment, len(atts))
	copy(out, atts)
	return out
}

// renderAttachmentStrip renders compact image thumbnail pills and file chips
// inside a composer (removable) or user message bubble (read-only).
func (a *App) renderAttachmentStrip(c *ui.Context, pal components.Palette, keyPrefix string, atts []Attachment, removable bool) (removeID string) {
	if len(atts) == 0 {
		return ""
	}
	ui.Row(c.Key(keyPrefix)).FillWidth().Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
		for _, item := range atts {
			att := item
			chip := ui.Row(c.Key(keyPrefix+"-"+att.ID)).
				Padding(4, 8, 4, 5).
				Radius(9).
				Gap(7).
				AlignItems(ui.Center).
				Background(pal.SurfaceMuted).
				Border(1, pal.BorderSubtle)
			chip.Children(func() {
				thumb := att.Thumb
				if att.IsImage && thumb == nil && att.Path != "" {
					entry := a.loadCachedImage(c, att.Path)
					entry.mu.Lock()
					thumb = entry.src
					entry.mu.Unlock()
				}

				renderContent := func() {
					if att.IsImage && thumb != nil {
						ui.Box(c).Size(26, 26).Radius(6).Clip().Border(1, pal.BorderSubtle).Shrink(0).Children(func() {
							ui.Image(c, thumb).Size(26, 26)
						})
					} else {
						_, _, isCode := changedFileDirAndExt(att.Name)
						ic := icons.file
						if isCode {
							ic = icons.fileCode
						}
						ui.Box(c).Size(24, 24).Radius(6).Background(pal.Surface).Center().Shrink(0).Children(func() {
							ui.Icon(c, ic).FontSize(12).TextColor(pal.TextMuted)
						})
					}

					ui.Column(c).Gap(1).Children(func() {
						ui.Text(c, truncateRunes(att.Name, 24)).FontSize(11.5).FontWeight(500).TextColor(pal.Text).SingleLine()
						if att.Size > 0 {
							ui.Text(c, formatByteSize(att.Size)).Font(pal.EffectiveMonoFont()).FontSize(10).TextColor(pal.TextMuted).SingleLine()
						}
					})
				}

				if att.IsImage && att.Path != "" {
					previewBtn := ui.ButtonBase(c.Key("open-att-" + keyPrefix + "-" + att.ID)).
						Gap(7).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Label(att.Name)
					previewBtn.Children(renderContent)
					if previewBtn.Clicked() {
						if removable {
							var composerImgs []string
							for _, aItem := range atts {
								if aItem.IsImage && strings.TrimSpace(aItem.Path) != "" {
									composerImgs = append(composerImgs, aItem.Path)
								}
							}
							a.openImageLightboxWithList(composerImgs, att.Path)
						} else {
							a.openImageLightbox(att.Path)
						}
					}
				} else {
					renderContent()
				}

				if removable {
					rm := ui.ButtonBase(c.Key("rm-att-"+att.ID)).
						Size(18, 18).
						Radius(components.RadiusPill).
						Center().
						Cursor(ui.CursorPointer).
						Label(a.tf(c, "chat.removeAttachment", map[string]any{"name": att.Name})).
						Transition(components.HoverTransition)
					if rm.Hovered() {
						rm.Background(pal.SurfaceHover)
					}
					rm.Children(func() {
						ui.Icon(c, icons.closeX).FontSize(10).TextColor(pal.TextMuted)
					})
					if rm.Clicked() {
						removeID = att.ID
					}
				}
			})
		}
	})
	return removeID
}
