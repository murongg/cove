package coveui

import (
	"encoding/base64"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"cove/internal/components"
	"cove/internal/git"
	"cove/internal/process"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

const (
	maxLocalImageBytes  = 20 << 20 // 20 MiB
	maxRemoteImageBytes = 15 << 20 // 15 MiB
	maxGalleryImages    = 8
	imageStatInterval   = time.Second
)

var (
	// Matches Markdown images ![alt](dest) and links [text](dest), capturing the
	// optional leading "!" and the raw destination inside parentheses.
	reMarkdownLinkOrImage = regexp.MustCompile(`(!?)\[[^\]]*\]\(([^)\n]+)\)`)
	// Matches inline code spans like `/path/to/file.png` or `file:///path/to/file.png`.
	reBacktickSpan = regexp.MustCompile("`([^`\n]+)`")
	// Matches bare file:// URLs outside Markdown link parens.
	reBareFileURL = regexp.MustCompile(`file://[^\s)>"'` + "`" + `]+`)
	// Matches #L12, #L12-L34, or #L12:5 line/column fragments.
	reHashLineFrag = regexp.MustCompile(`^L?(\d+)(?::(\d+))?(?:-L?\d+(?::\d+)?)?$`)
	// Matches trailing :12 or :12:5 line/column suffixes on file paths.
	reColonLineSuffix = regexp.MustCompile(`^(.*?):(\d+)(?::(\d+))?$`)
)

type cachedImage struct {
	mu          sync.Mutex
	src         ui.ImageSource
	w, h        float32
	err         error
	done        bool
	loading     bool
	modTime     time.Time
	size        int64
	lastChecked time.Time
}

func isSupportedImageExt(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".svg":
		return true
	default:
		return false
	}
}

// cleanMarkdownDest strips optional `<...>` angle brackets and trailing title
// text from a Markdown link/image destination.
func cleanMarkdownDest(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "<") {
		if end := strings.Index(s, ">"); end > 1 {
			return strings.TrimSpace(s[1:end])
		}
	}
	// Strip optional title separated by whitespace ("title" or 'title').
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' || s[i] == '\t' {
			rest := strings.TrimSpace(s[i+1:])
			if strings.HasPrefix(rest, `"`) || strings.HasPrefix(rest, `'`) || strings.HasPrefix(rest, "(") {
				s = s[:i]
				break
			}
		}
	}
	return strings.TrimSpace(s)
}

// resolveLocalFilePath converts a file:// URL, ~/ path, absolute path, or
// worktree-relative path into a clean OS filesystem path. Returns "" for web
// URLs, data URIs, anchors, or empty inputs.
func resolveLocalFilePath(rawURL, worktreePath string) string {
	p, _, _ := parseLocalFileRef(rawURL, worktreePath)
	return p
}

// parseLocalFileRef resolves a local file reference and extracts optional line
// and column numbers from either `#L10-L20` fragments or `:10:5` suffixes.
func parseLocalFileRef(rawURL, worktreePath string) (string, int, int) {
	s := cleanMarkdownDest(rawURL)
	if s == "" || strings.HasPrefix(s, "#") || strings.HasPrefix(s, "data:") {
		return "", 0, 0
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
		return "", 0, 0
	}

	var (
		path      string
		line, col int
	)
	if strings.HasPrefix(lower, "file://") {
		u, err := url.Parse(s)
		if err != nil {
			return "", 0, 0
		}
		unescaped, err := url.PathUnescape(u.Path)
		if err != nil {
			unescaped = u.Path
		}
		if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
			unescaped = "/" + u.Host + unescaped
		}
		// On Windows file:///C:/foo parses with a leading slash before drive letter.
		if runtime.GOOS == "windows" && len(unescaped) >= 3 && unescaped[0] == '/' && unescaped[2] == ':' {
			unescaped = unescaped[1:]
		}
		path = filepath.FromSlash(unescaped)
		if u.Fragment != "" {
			line, col = parseLineFragment(u.Fragment)
		}
	} else {
		raw := s
		if hashIdx := strings.IndexByte(raw, '#'); hashIdx > 0 {
			line, col = parseLineFragment(raw[hashIdx+1:])
			raw = raw[:hashIdx]
		}
		path = expandHome(raw)
	}

	if line == 0 {
		if stripped, l, c := splitColonLineSuffix(path); stripped != "" && l > 0 {
			path, line, col = stripped, l, c
		}
	}
	if path == "" {
		return "", 0, 0
	}
	if !filepath.IsAbs(path) && worktreePath != "" {
		path = filepath.Join(expandHome(worktreePath), filepath.FromSlash(path))
	}
	return filepath.Clean(path), line, col
}

func parseLineFragment(frag string) (int, int) {
	m := reHashLineFrag.FindStringSubmatch(strings.TrimSpace(frag))
	if m == nil {
		return 0, 0
	}
	line, _ := strconv.Atoi(m[1])
	var col int
	if m[2] != "" {
		col, _ = strconv.Atoi(m[2])
	}
	return line, col
}

func splitColonLineSuffix(p string) (string, int, int) {
	m := reColonLineSuffix.FindStringSubmatch(p)
	if m == nil || m[1] == "" {
		return "", 0, 0
	}
	// Avoid misinterpreting a bare Windows drive prefix like "C:" as a line suffix.
	if len(m[1]) == 1 && ((m[1][0] >= 'A' && m[1][0] <= 'Z') || (m[1][0] >= 'a' && m[1][0] <= 'z')) {
		return "", 0, 0
	}
	line, _ := strconv.Atoi(m[2])
	var col int
	if m[3] != "" {
		col, _ = strconv.Atoi(m[3])
	}
	return m[1], line, col
}

func isEditableCodeExt(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".go", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".py", ".rs", ".java", ".kt", ".swift",
		".c", ".cc", ".cpp", ".h", ".hpp", ".cs", ".rb", ".php", ".sh", ".bash", ".zsh", ".fish", ".ps1",
		".md", ".mdx", ".txt", ".json", ".jsonc", ".yaml", ".yml", ".toml", ".ini", ".env", ".xml",
		".css", ".scss", ".less", ".html", ".htm", ".sql", ".graphql", ".proto", ".dockerfile", ".vue", ".svelte":
		return true
	}
	base := strings.ToLower(filepath.Base(p))
	switch base {
	case "makefile", "dockerfile", "justfile", "gemfile", "rakefile", "procfile":
		return true
	}
	return false
}

// resolveCodeLink implements markdown.Options.CodeLink so inline code spans
// like `internal/ui/chat.go:120` become clickable links that jump to the
// user's configured IDE (or open the Lightbox for local images).
func (a *App) resolveCodeLink(code string) (string, bool) {
	s := strings.TrimSpace(code)
	if s == "" || len(s) > 260 || strings.ContainsAny(s, " \t\r\n") {
		return "", false
	}
	worktree := a.currentRenderWorktreePath()
	path, line, col := parseLocalFileRef(s, worktree)
	if path == "" {
		return "", false
	}
	hasSep := strings.ContainsAny(s, `/\`)
	if !hasSep && !isEditableCodeExt(path) && !isSupportedImageExt(path) {
		return "", false
	}
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return "", false
	}
	u := (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String()
	if line > 0 {
		if col > 0 {
			u += fmt.Sprintf("#L%d:%d", line, col)
		} else {
			u += fmt.Sprintf("#L%d", line)
		}
	}
	return u, true
}

func existingLocalImagePath(rawURL, worktreePath string) string {
	p := resolveLocalFilePath(rawURL, worktreePath)
	if p == "" || !isSupportedImageExt(p) {
		return ""
	}
	st, err := os.Stat(p)
	if err != nil || st.IsDir() || st.Size() <= 0 || st.Size() > maxLocalImageBytes {
		return ""
	}
	return p
}

// extractLinkedLocalImages finds unique existing local image files referenced
// in an assistant Markdown message (via [name](file:///...), bare file:// URLs,
// or backtick paths) that are NOT already rendered inline as `![alt](...)`.
func extractLinkedLocalImages(mdText, worktreePath string) []string {
	if strings.TrimSpace(mdText) == "" {
		return nil
	}
	inlineRendered := make(map[string]bool)
	seen := make(map[string]bool)
	var out []string

	matches := reMarkdownLinkOrImage.FindAllStringSubmatch(mdText, -1)
	for _, m := range matches {
		if m[1] == "!" {
			if p := existingLocalImagePath(m[2], worktreePath); p != "" {
				inlineRendered[p] = true
			}
		}
	}
	appendIfNew := func(raw string) {
		if len(out) >= maxGalleryImages {
			return
		}
		p := existingLocalImagePath(raw, worktreePath)
		if p == "" || inlineRendered[p] || seen[p] {
			return
		}
		seen[p] = true
		out = append(out, p)
	}

	for _, m := range matches {
		if m[1] == "" {
			appendIfNew(m[2])
		}
	}
	for _, m := range reBacktickSpan.FindAllStringSubmatch(mdText, -1) {
		candidate := strings.TrimSpace(m[1])
		// Only auto-preview backtick spans that look like explicit paths or file URLs
		// (avoid treating bare filenames like `icon.png` in prose as absolute refs unless
		// they contain a path separator or file:// scheme).
		if strings.Contains(candidate, "/") || strings.Contains(candidate, `\`) || strings.HasPrefix(strings.ToLower(candidate), "file://") {
			appendIfNew(candidate)
		}
	}
	for _, raw := range reBareFileURL.FindAllString(mdText, -1) {
		appendIfNew(strings.TrimRight(raw, ".,;:"))
	}
	return out
}

// loadMarkdownImage implements markdown.Options.LoadImage for Cove: unlike
// markdown.FileImages (which rejects file:// URLs), this loader supports
// file:// URLs, ~/ and absolute/worktree-relative paths, data:image URIs, and
// remote http(s) images.
func (a *App) loadMarkdownImage(rawURL string) (ui.ImageSource, error) {
	s := cleanMarkdownDest(rawURL)
	if s == "" {
		return nil, os.ErrNotExist
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "data:image/") {
		comma := strings.IndexByte(s, ',')
		if comma < 0 {
			return nil, fmt.Errorf("invalid data URI")
		}
		meta := strings.ToLower(s[:comma])
		payload := s[comma+1:]
		var data []byte
		var err error
		if strings.Contains(meta, ";base64") {
			data, err = base64.StdEncoding.DecodeString(payload)
		} else {
			unescaped, uerr := url.QueryUnescape(payload)
			if uerr != nil {
				return nil, uerr
			}
			data = []byte(unescaped)
		}
		if err != nil {
			return nil, err
		}
		return ui.DecodeImage(data)
	}
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		client := &http.Client{Timeout: 10 * time.Second}
		resp, err := client.Get(s)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("image HTTP %d", resp.StatusCode)
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxRemoteImageBytes+1))
		if err != nil {
			return nil, err
		}
		if len(data) > maxRemoteImageBytes {
			return nil, fmt.Errorf("remote image exceeds size limit")
		}
		return ui.DecodeImage(data)
	}

	var worktree string
	if th := a.activeThread(); th != nil {
		worktree = th.WorktreePath
	}
	localPath := resolveLocalFilePath(s, worktree)
	if localPath == "" {
		return nil, os.ErrNotExist
	}
	return decodeLocalImageFile(localPath)
}

func (a *App) currentRenderThread() *Thread {
	if a.renderingThread != nil {
		return a.renderingThread
	}
	return a.activeThread()
}

func (a *App) currentRenderWorktreePath() string {
	if a.renderingWorktreePath != "" {
		return a.renderingWorktreePath
	}
	if th := a.activeThread(); th != nil {
		return th.WorktreePath
	}
	return ""
}

func statLocalImageFile(path string) (time.Time, int64, error) {
	st, err := os.Stat(path)
	if err != nil {
		return time.Time{}, 0, err
	}
	if st.IsDir() || st.Size() <= 0 || st.Size() > maxLocalImageBytes {
		return st.ModTime(), st.Size(), fmt.Errorf("invalid image file size: %d", st.Size())
	}
	return st.ModTime(), st.Size(), nil
}

func decodeLocalImageFileWithMeta(path string) (ui.ImageSource, float32, float32, time.Time, int64, error) {
	modTime, size, err := statLocalImageFile(path)
	if err != nil {
		return nil, 0, 0, modTime, size, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, 0, modTime, size, err
	}
	src, err := ui.DecodeImage(data)
	if err != nil {
		return nil, 0, 0, modTime, size, err
	}
	w, h := ui.ImageSize(src)
	return src, w, h, modTime, size, nil
}

func decodeLocalImageFile(path string) (ui.ImageSource, error) {
	src, _, _, _, _, err := decodeLocalImageFileWithMeta(path)
	return src, err
}

// openMarkdownLink handles clicks on Markdown links inside assistant messages.
// Local image links open in Cove's in-app Lightbox; code files (and links with
// line numbers) open in the user's configured IDE at the target line; other
// local files open in the OS default application; web links open in the browser.
func (a *App) openMarkdownLink(rawURL string) {
	s := cleanMarkdownDest(rawURL)
	if s == "" {
		return
	}
	worktree := a.currentRenderWorktreePath()
	localPath, line, col := parseLocalFileRef(s, worktree)
	if localPath != "" {
		if st, err := os.Stat(localPath); err == nil {
			if !st.IsDir() && isSupportedImageExt(localPath) && st.Size() > 0 && st.Size() <= maxLocalImageBytes {
				a.openImageLightbox(localPath)
				return
			}
			if !st.IsDir() && (line > 0 || isEditableCodeExt(localPath)) {
				if a.openEditorFileFunc != nil {
					a.openEditorFileFunc(a.ExternalEditor, localPath, line, col)
					return
				}
				if err := git.OpenFileInEditor(a.ExternalEditor, localPath, line, col); err == nil {
					return
				}
			}
			a.openExternalURL(localPath)
			return
		}
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
		a.openExternalURL(s)
	}
}

func (a *App) revealLocalFile(path string) {
	if strings.TrimSpace(path) == "" {
		return
	}
	go func() {
		var cmd *exec.Cmd
		switch runtime.GOOS {
		case "darwin":
			cmd = exec.Command("open", "-R", path)
		case "windows":
			cmd = exec.Command("explorer", "/select,"+path)
			process.HideConsoleWindow(cmd)
		default:
			cmd = exec.Command("xdg-open", filepath.Dir(path))
		}
		_ = cmd.Start()
	}()
}

// invalidateLocalImageChecks marks all cached local images for immediate
// background stat revalidation on the next render without clearing their
// current bitmaps (avoiding visual flicker when files did not change).
func (a *App) invalidateLocalImageChecks() {
	a.imageCache.Range(func(_, v any) bool {
		if entry, ok := v.(*cachedImage); ok {
			entry.mu.Lock()
			entry.lastChecked = time.Time{}
			entry.mu.Unlock()
		}
		return true
	})
}

// loadCachedImage loads and caches a local image for inline Markdown images,
// linked previews, and the Lightbox. Entries record file ModTime and Size so
// overwritten or newly-written files at the same path reload instead of serving
// stale bitmaps from earlier turns.
//
// In live desktop mode (a.Win != nil), both decoding and periodic stat checks
// run on background goroutines so the UI frame never blocks on disk I/O. In
// headless tests (a.Win == nil), stat + decoding run synchronously so snapshots
// stay deterministic on the first frame.
func (a *App) loadCachedImage(c *ui.Context, path string) *cachedImage {
	v, loaded := a.imageCache.LoadOrStore(path, &cachedImage{})
	entry := v.(*cachedImage)

	if a.Win == nil {
		if !loaded {
			src, w, h, mod, size, err := decodeLocalImageFileWithMeta(path)
			entry.mu.Lock()
			entry.src, entry.w, entry.h = src, w, h
			entry.modTime, entry.size, entry.err, entry.done = mod, size, err, true
			entry.lastChecked = time.Now()
			entry.mu.Unlock()
			return entry
		}
		entry.mu.Lock()
		prevMod, prevSize, prevErr := entry.modTime, entry.size, entry.err
		entry.mu.Unlock()

		mod, size, statErr := statLocalImageFile(path)
		if statErr != nil {
			if prevErr == nil {
				entry.mu.Lock()
				entry.src, entry.w, entry.h = nil, 0, 0
				entry.modTime, entry.size, entry.err, entry.done = mod, size, statErr, true
				entry.lastChecked = time.Now()
				entry.mu.Unlock()
			}
			return entry
		}
		if prevErr != nil || !mod.Equal(prevMod) || size != prevSize {
			src, w, h, decMod, decSize, err := decodeLocalImageFileWithMeta(path)
			entry.mu.Lock()
			entry.src, entry.w, entry.h = src, w, h
			entry.modTime, entry.size, entry.err, entry.done = decMod, decSize, err, true
			entry.lastChecked = time.Now()
			entry.mu.Unlock()
		}
		return entry
	}

	now := time.Now()
	entry.mu.Lock()
	shouldRun := !entry.loading && (!entry.done || entry.lastChecked.IsZero() || now.Sub(entry.lastChecked) >= imageStatInterval)
	isInitial := !entry.done
	var prevMod time.Time
	var prevSize int64
	var prevErr error
	if shouldRun {
		entry.loading = true
		entry.lastChecked = now
		prevMod, prevSize, prevErr = entry.modTime, entry.size, entry.err
	}
	entry.mu.Unlock()

	if shouldRun {
		services := c.Services()
		go func() {
			if !isInitial {
				mod, size, statErr := statLocalImageFile(path)
				if statErr == nil && prevErr == nil && mod.Equal(prevMod) && size == prevSize {
					entry.mu.Lock()
					entry.loading = false
					entry.mu.Unlock()
					return
				}
				if statErr != nil {
					changed := prevErr == nil
					entry.mu.Lock()
					if changed {
						entry.src, entry.w, entry.h = nil, 0, 0
						entry.modTime, entry.size, entry.err = mod, size, statErr
					}
					entry.loading = false
					entry.mu.Unlock()
					if changed {
						services.Invalidate()
					}
					return
				}
			}

			src, w, h, mod, size, err := decodeLocalImageFileWithMeta(path)
			entry.mu.Lock()
			entry.src, entry.w, entry.h = src, w, h
			entry.modTime, entry.size, entry.err, entry.done = mod, size, err, true
			entry.loading = false
			entry.mu.Unlock()
			services.Invalidate()
		}()
	}
	return entry
}

func (a *App) loadCachedRemoteImage(c *ui.Context, rawURL string) *cachedImage {
	v, loaded := a.remoteImageCache.LoadOrStore(rawURL, &cachedImage{})
	entry := v.(*cachedImage)
	if !loaded {
		loadFn := func() {
			src, err := a.loadMarkdownImage(rawURL)
			var w, h float32
			if src != nil {
				w, h = ui.ImageSize(src)
			}
			entry.mu.Lock()
			entry.src, entry.w, entry.h, entry.err, entry.done = src, w, h, err, true
			entry.mu.Unlock()
		}
		if a.Win == nil {
			loadFn()
		} else {
			services := c.Services()
			go func() {
				loadFn()
				services.Invalidate()
			}()
		}
	}
	return entry
}

// markdownImagesOnly mirrors mygo/ui/markdown's imagesOnly predicate: true when
// a paragraph contains only Image inlines (plus whitespace/breaks).
func markdownImagesOnly(in []parser.Inline) bool {
	n := 0
	for k := 0; k < len(in); k = in[k].Next {
		switch in[k].Kind {
		case parser.Image:
			n++
		case parser.SoftBreak, parser.LineBreak:
		case parser.Text:
			if strings.TrimSpace(in[k].Text) != "" {
				return false
			}
		default:
			return false
		}
	}
	return n > 0
}

// renderMarkdownImageBlock implements markdown.Options.Block for image-only
// paragraphs containing local files. mygo/ui/markdown caches LoadImage results
// forever by raw URL string, which serves stale bitmaps when an agent overwrites
// a screenshot at the same path and collides on relative paths across worktrees
// or split panes. Rendering local image blocks directly through Cove's
// mtime/size-validated imageCache resolves relative paths against the message's
// own worktree on the UI thread and lets clicking open Cove's Lightbox.
func (a *App) renderMarkdownImageBlock(c *ui.Context, d *parser.Document, i int) bool {
	if d.Block(i).Kind != parser.Paragraph {
		return false
	}
	in := d.Inlines(i)
	if !markdownImagesOnly(in) {
		return false
	}

	worktree := a.currentRenderWorktreePath()

	phBg := ui.RGBA(0, 0, 0, 0.06)
	phFg := ui.RGBA(128, 128, 128, 1)
	if a.MarkdownOpts.Theme != nil {
		phBg = a.MarkdownOpts.Theme.CodeBackground
		phFg = a.MarkdownOpts.Theme.Muted
	}

	row := ui.Row(c.Key(fmt.Sprintf("md-img-row-%d", i))).Wrap().Gap(6.5).AlignSelf(ui.Stretch)
	row.Children(func() {
		for k := 0; k < len(in); k = in[k].Next {
			n := &in[k]
			if n.Kind != parser.Image {
				continue
			}
			alt := parser.PlainText(in[k+1 : n.Next])
			localPath := resolveLocalFilePath(n.Dest, worktree)
			cleanedDest := cleanMarkdownDest(n.Dest)
			lightboxTarget := localPath
			if lightboxTarget == "" {
				lightboxTarget = cleanedDest
			}

			var (
				src        ui.ImageSource
				natW, natH float32
			)
			if !n.Pending {
				var entry *cachedImage
				if localPath != "" {
					entry = a.loadCachedImage(c, localPath)
				} else if cleanedDest != "" {
					entry = a.loadCachedRemoteImage(c, cleanedDest)
				}
				if entry != nil {
					entry.mu.Lock()
					src, natW, natH = entry.src, entry.w, entry.h
					entry.mu.Unlock()
				}
			}

			if src == nil || n.Pending {
				label := alt
				if label == "" {
					if localPath != "" {
						label = filepath.Base(localPath)
					} else {
						label = "Image"
					}
				}
				ph := ui.Row(c.Key(fmt.Sprintf("md-img-ph-%d-%d", i, k))).
					Padding(6.5, 10).
					Radius(4).
					Background(phBg).
					Role(ui.RoleImage).
					Label(alt)
				ph.Children(func() {
					ui.Text(c, label).TextColor(phFg).FontSize(12)
				})
				continue
			}

			img := ui.Image(c.Key(fmt.Sprintf("md-img-%d-%d", i, k)), src).
				Radius(4).
				MaxWidthPercent(100).
				Label(alt)
			if natW > 0 && natH > 0 {
				img.AspectRatio(natW / natH)
			}
			if n.Title != "" {
				img.Tooltip(n.Title)
			}
			if lightboxTarget != "" {
				img.Cursor(ui.CursorPointer)
				if img.Clicked() {
					a.openImageLightbox(lightboxTarget)
				}
			}
		}
	})
	return true
}

// fitImageSize scales (natW, natH) to fit within (maxW, maxH) preserving aspect
// ratio without enlarging images smaller than the bounding box.
func fitImageSize(natW, natH, maxW, maxH float32) (float32, float32) {
	if natW <= 0 || natH <= 0 {
		return maxW, maxH
	}
	w, h := natW, natH
	if w > maxW {
		scale := maxW / w
		w *= scale
		h *= scale
	}
	if h > maxH {
		scale := maxH / h
		w *= scale
		h *= scale
	}
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	return w, h
}

func (a *App) renderMessageImageGallery(c *ui.Context, pal components.Palette, t *Thread, m *Message, displayText string) {
	if t == nil || m == nil || displayText == "" {
		return
	}
	paths := extractLinkedLocalImages(displayText, t.WorktreePath)
	if len(paths) == 0 {
		return
	}
	ui.Row(c.Key("msg-imgs-" + m.ID)).FillWidth().Wrap().Gap(10).AlignItems(ui.Start).Children(func() {
		for idx, p := range paths {
			imgPath := p
			entry := a.loadCachedImage(c, imgPath)
			entry.mu.Lock()
			src, natW, natH, done := entry.src, entry.w, entry.h, entry.done
			entry.mu.Unlock()

			baseName := filepath.Base(imgPath)
			card := ui.Column(c.Key(fmt.Sprintf("msg-img-%s-%d", m.ID, idx))).
				Radius(12).
				Background(pal.Surface).
				Border(1, pal.BorderSubtle).
				Clip().
				MaxWidth(360)

			card.Children(func() {
				if src != nil {
					dispW, dispH := fitImageSize(natW, natH, 340, 380)
					previewBtn := ui.ButtonBase(c.Key(fmt.Sprintf("msg-img-open-%s-%d", m.ID, idx))).
						Cursor(ui.CursorPointer).
						Label(baseName).
						Background(pal.SurfaceMuted)
					previewBtn.Children(func() {
						ui.Image(c, src).Size(dispW, dispH)
					})
					if previewBtn.Clicked() {
						a.openImageLightbox(imgPath)
					}
				} else if !done {
					ui.Box(c).Size(220, 140).Background(pal.SurfaceMuted).Center().Children(func() {
						ui.Text(c, baseName).FontSize(11.5).TextColor(pal.TextMuted)
					})
				}

				// Compact caption bar with filename, dimensions, and external open button.
				ui.Row(c.Key(fmt.Sprintf("msg-img-bar-%s-%d", m.ID, idx))).
					FillWidth().
					Padding(7, 10).
					Gap(8).
					AlignItems(ui.Center).
					Justify(ui.SpaceBetween).
					BorderWidth(1, 0, 0, 0).
					BorderColor(pal.BorderSubtle).
					Children(func() {
						labelBtn := ui.ButtonBase(c.Key(fmt.Sprintf("msg-img-cap-%s-%d", m.ID, idx))).
							Grow(1).
							MinWidth(0).
							Cursor(ui.CursorPointer).
							Label(baseName)
						labelBtn.Children(func() {
							ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
								ui.Text(c, truncateRunes(baseName, 30)).
									FontSize(11.5).
									FontWeight(500).
									TextColor(pal.Text).
									SingleLine()
								if natW > 0 && natH > 0 {
									ui.Text(c, fmt.Sprintf("%.0f×%.0f", natW, natH)).
										Font(pal.EffectiveMonoFont()).
										FontSize(10.5).
										TextColor(pal.TextMuted).
										SingleLine()
								}
							})
						})
						if labelBtn.Clicked() {
							a.openImageLightbox(imgPath)
						}

						extBtn := ui.ButtonBase(c.Key(fmt.Sprintf("msg-img-ext-%s-%d", m.ID, idx))).
							Size(22, 22).
							Radius(6).
							Center().
							Cursor(ui.CursorPointer).
							Label("Open " + baseName).
							Transition(components.HoverTransition)
						if extBtn.Hovered() {
							extBtn.Background(pal.SurfaceHover)
						}
						extBtn.Children(func() {
							ui.Icon(c, icons.external).FontSize(12).TextColor(pal.TextMuted)
						})
						if extBtn.Clicked() {
							a.openExternalURL(imgPath)
						}
					})
			})
		}
	})
}

const (
	lightboxMinZoom float32 = 0.25
	lightboxMaxZoom float32 = 4.0
)

func normalizeLightboxTarget(target string) string {
	s := strings.TrimSpace(target)
	if s == "" {
		return ""
	}
	if isRemoteOrDataImageURL(s) {
		return s
	}
	return filepath.Clean(expandHome(s))
}

// collectThreadImages gathers all viewable images in chronological order across
// a conversation (user image attachments, inline Markdown images, and linked
// local image previews), deduplicated by canonical target so Left/Right
// navigation steps cleanly through distinct images.
func collectThreadImages(t *Thread) []string {
	if t == nil {
		return nil
	}
	seen := make(map[string]bool)
	var out []string
	appendUnique := func(raw string) {
		target := normalizeLightboxTarget(raw)
		if target == "" || seen[target] {
			return
		}
		seen[target] = true
		out = append(out, target)
	}

	for _, m := range t.Messages {
		if m == nil {
			continue
		}
		if m.IsUser {
			for _, att := range m.Attachments {
				if att.IsImage && strings.TrimSpace(att.Path) != "" {
					appendUnique(att.Path)
				}
			}
			continue
		}
		displayText := displayMessageText(t, m)
		if strings.TrimSpace(displayText) == "" {
			continue
		}
		for _, match := range reMarkdownLinkOrImage.FindAllStringSubmatch(displayText, -1) {
			if match[1] != "!" {
				continue
			}
			cleaned := cleanMarkdownDest(match[2])
			if isRemoteOrDataImageURL(cleaned) {
				appendUnique(cleaned)
				continue
			}
			if p := existingLocalImagePath(match[2], t.WorktreePath); p != "" {
				appendUnique(p)
			}
		}
		for _, linked := range extractLinkedLocalImages(displayText, t.WorktreePath) {
			appendUnique(linked)
		}
	}
	return out
}

func (a *App) openImageLightbox(target string) {
	a.openImageLightboxWithList(collectThreadImages(a.currentRenderThread()), target)
}

func (a *App) openImageLightboxWithList(rawList []string, target string) {
	normTarget := normalizeLightboxTarget(target)
	if normTarget == "" {
		return
	}
	seen := make(map[string]bool, len(rawList)+1)
	imgs := make([]string, 0, len(rawList)+1)
	idx := -1
	for _, item := range rawList {
		norm := normalizeLightboxTarget(item)
		if norm == "" || seen[norm] {
			continue
		}
		seen[norm] = true
		if norm == normTarget {
			idx = len(imgs)
		}
		imgs = append(imgs, norm)
	}
	if idx < 0 {
		idx = len(imgs)
		imgs = append(imgs, normTarget)
	}
	a.LightboxImages = imgs
	a.LightboxIndex = idx
	a.LightboxImagePath = imgs[idx]
	a.LightboxZoom = 0
}

func (a *App) stepLightboxImage(delta int) {
	if len(a.LightboxImages) <= 1 || delta == 0 {
		return
	}
	next := a.LightboxIndex + delta
	if next < 0 {
		next = 0
	}
	if next >= len(a.LightboxImages) {
		next = len(a.LightboxImages) - 1
	}
	if next == a.LightboxIndex {
		return
	}
	a.LightboxIndex = next
	a.LightboxImagePath = a.LightboxImages[next]
	a.LightboxZoom = 0
}

func (a *App) closeImageLightbox() {
	a.LightboxImagePath = ""
	a.LightboxImages = nil
	a.LightboxIndex = 0
	a.LightboxZoom = 0
}

func isRemoteOrDataImageURL(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "data:")
}

func lightboxDisplayTitle(target string) string {
	lower := strings.ToLower(strings.TrimSpace(target))
	if strings.HasPrefix(lower, "data:") {
		return "image"
	}
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		if u, err := url.Parse(target); err == nil {
			if base := filepath.Base(u.Path); base != "" && base != "/" && base != "." {
				return base
			}
			if u.Host != "" {
				return u.Host
			}
		}
		return target
	}
	return filepath.Base(target)
}

func stepLightboxZoom(current float32, dir int) float32 {
	steps := []float32{0.25, 0.5, 0.75, 1.0, 1.25, 1.5, 2.0, 2.5, 3.0, 4.0}
	if dir > 0 {
		for _, s := range steps {
			if s > current+0.01 {
				return s
			}
		}
		return lightboxMaxZoom
	}
	for i := len(steps) - 1; i >= 0; i-- {
		if steps[i] < current-0.01 {
			return steps[i]
		}
	}
	return lightboxMinZoom
}

func wheelZoomFactor(dy, sensitivity float32) float32 {
	f := float32(math.Exp(float64(-dy * sensitivity)))
	if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) || f <= 0 {
		return 1
	}
	if f < 0.5 {
		return 0.5
	}
	if f > 2.0 {
		return 2.0
	}
	return f
}

func (a *App) applyLightboxZoomFactor(fitScale, factor float32) {
	if math.IsNaN(float64(factor)) || math.IsInf(float64(factor), 0) || factor <= 0 || factor == 1 {
		return
	}
	// Read live LightboxZoom instead of a frame-captured scalar so multiple rapid
	// 120Hz trackpad pinch events delivered before the next frame compound cleanly.
	cur := a.LightboxZoom
	if cur <= 0 {
		cur = fitScale
	}
	next := cur * factor
	if next < lightboxMinZoom {
		next = lightboxMinZoom
	}
	if next > lightboxMaxZoom {
		next = lightboxMaxZoom
	}
	a.LightboxZoom = next
}

func (a *App) renderImageLightbox(c *ui.Context, pal components.Palette, winBounds ui.Rect) {
	if a.LightboxImagePath == "" {
		return
	}

	imgTarget := a.LightboxImagePath
	isRemoteOrData := isRemoteOrDataImageURL(imgTarget)
	isDataURI := strings.HasPrefix(strings.ToLower(strings.TrimSpace(imgTarget)), "data:")
	baseName := lightboxDisplayTitle(imgTarget)

	var entry *cachedImage
	if isRemoteOrData {
		entry = a.loadCachedRemoteImage(c, imgTarget)
	} else {
		entry = a.loadCachedImage(c, imgTarget)
	}
	entry.mu.Lock()
	src, natW, natH := entry.src, entry.w, entry.h
	entry.mu.Unlock()

	maxW := float32(840)
	maxH := float32(620)
	if winBounds.W > 240 {
		maxW = winBounds.W * 0.88
	}
	if winBounds.H > 240 {
		maxH = winBounds.H*0.86 - 56
	}
	if maxW < 280 {
		maxW = 280
	}
	if maxH < 220 {
		maxH = 220
	}

	fitW, fitH := fitImageSize(natW, natH, maxW, maxH)
	fitScale := float32(1)
	if natW > 0 {
		fitScale = fitW / natW
	}
	effectiveScale := fitScale
	if a.LightboxZoom > 0 {
		effectiveScale = a.LightboxZoom
	}
	dispW, dispH := fitW, fitH
	if natW > 0 && natH > 0 {
		dispW = max(1, natW*effectiveScale)
		dispH = max(1, natH*effectiveScale)
	}
	toggleZoom := func() {
		if a.LightboxZoom > 0 {
			a.LightboxZoom = 0
		} else if fitScale < 0.99 {
			a.LightboxZoom = 1.0
		} else {
			a.LightboxZoom = 2.0
		}
	}

	open := true
	ui.DialogBase(c, &open, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.72)).Center().Transition(components.ModalBackdropTransition)
		if src != nil {
			// Handle trackpad pinch-to-zoom, mouse scroll wheel zoom, and
			// Cmd/Ctrl + trackpad scroll zoom across the whole Lightbox overlay.
			// Plain two-finger trackpad scroll returns false so ScrollBoth pans
			// smoothly when the image is zoomed larger than the viewport.
			backdrop.HandleInput(func(ev ui.InputEvent) bool {
				switch {
				case ev.Kind == ui.InputZoom:
					a.applyLightboxZoomFactor(fitScale, ev.Scale)
					return true
				case ev.Kind == ui.InputScroll && !ev.Precise:
					if ev.DY != 0 {
						a.applyLightboxZoomFactor(fitScale, wheelZoomFactor(ev.DY, 0.004))
					}
					return true
				case ev.Kind == ui.InputScroll && ev.Precise && ev.Mods&(ui.Cmd|ui.Ctrl) != 0:
					if !ev.Momentum && ev.DY != 0 {
						a.applyLightboxZoomFactor(fitScale, wheelZoomFactor(ev.DY, 0.006))
					}
					return true
				default:
					return false
				}
			})
		}
		// Use OverlayShortcut so Left/Right and zoom keys take priority over any
		// previously focused TextInput behind the modal dialog.
		if len(a.LightboxImages) > 1 {
			if backdrop.OverlayShortcut(0, ui.KeyLeft) {
				a.stepLightboxImage(-1)
			}
			if backdrop.OverlayShortcut(0, ui.KeyRight) {
				a.stepLightboxImage(+1)
			}
		}
		if src != nil {
			if backdrop.OverlayShortcut(0, ui.KeyEqual) || backdrop.OverlayShortcut(ui.Shift, ui.KeyEqual) {
				a.LightboxZoom = stepLightboxZoom(effectiveScale, +1)
			}
			if backdrop.OverlayShortcut(0, ui.KeyMinus) {
				a.LightboxZoom = stepLightboxZoom(effectiveScale, -1)
			}
			if backdrop.OverlayShortcut(0, ui.Key0) {
				a.LightboxZoom = 0
			}
		}
		panel.
			Radius(14).
			Background(pal.Surface).
			Border(1, pal.Border).
			Shadow(0, 18, 48, 0, ui.RGBA(0, 0, 0, 0.45)).
			Clip().
			Transition(components.ModalPanelTransition).
			Children(func() {
				ui.Column(c.Key("img-lightbox-card")).Children(func() {
					// Header toolbar: filename + dimensions + Prev/Next + Zoom + Reveal / Open / Close.
					ui.Row(c.Key("img-lightbox-head")).
						FillWidth().
						Padding(10, 14).
						Gap(10).
						AlignItems(ui.Center).
						Justify(ui.SpaceBetween).
						Background(pal.Surface).
						BorderWidth(0, 0, 1, 0).
						BorderColor(pal.BorderSubtle).
						Children(func() {
							ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
								ui.Text(c, baseName).FontSize(12.5).FontWeight(500).TextColor(pal.Text).SingleLine()
								if natW > 0 && natH > 0 {
									ui.Text(c, fmt.Sprintf("%.0f×%.0f", natW, natH)).
										Font(pal.EffectiveMonoFont()).
										FontSize(11).
										TextColor(pal.TextMuted).
										SingleLine()
								}
							})
							ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
								if len(a.LightboxImages) > 1 {
									hasPrev := a.LightboxIndex > 0
									prevBtn := ui.ButtonBase(c.Key("img-lightbox-prev")).
										Size(24, 24).
										Radius(7).
										Center().
										Label("‹").
										Transition(components.HoverTransition)
									if hasPrev {
										prevBtn.Cursor(ui.CursorPointer)
										if prevBtn.Hovered() {
											prevBtn.Background(pal.SurfaceHover)
										}
									} else {
										prevBtn.Opacity(0.32)
									}
									prevBtn.Children(func() {
										ui.Icon(c, icons.chevronL).FontSize(12).TextColor(pal.TextSecondary)
									})
									if hasPrev && prevBtn.Clicked() {
										a.stepLightboxImage(-1)
									}

									ui.Text(c, fmt.Sprintf("%d / %d", a.LightboxIndex+1, len(a.LightboxImages))).
										Font(pal.EffectiveMonoFont()).
										FontSize(11).
										TextColor(pal.TextMuted).
										Padding(0, 4).
										SingleLine()

									hasNext := a.LightboxIndex < len(a.LightboxImages)-1
									nextBtn := ui.ButtonBase(c.Key("img-lightbox-next")).
										Size(24, 24).
										Radius(7).
										Center().
										Label("›").
										Transition(components.HoverTransition)
									if hasNext {
										nextBtn.Cursor(ui.CursorPointer)
										if nextBtn.Hovered() {
											nextBtn.Background(pal.SurfaceHover)
										}
									} else {
										nextBtn.Opacity(0.32)
									}
									nextBtn.Children(func() {
										ui.Icon(c, icons.chevronR).FontSize(12).TextColor(pal.TextSecondary)
									})
									if hasNext && nextBtn.Clicked() {
										a.stepLightboxImage(+1)
									}

									ui.Box(c).Width(1).Height(14).Margin(0, 4).Background(pal.BorderSubtle)
								}

								if src != nil {
									zoomOutBtn := ui.ButtonBase(c.Key("img-lightbox-zoom-out")).
										Size(24, 24).
										Radius(7).
										Center().
										Cursor(ui.CursorPointer).
										Label("−").
										Transition(components.HoverTransition)
									if zoomOutBtn.Hovered() {
										zoomOutBtn.Background(pal.SurfaceHover)
									}
									zoomOutBtn.Children(func() {
										ui.Text(c, "−").FontSize(13).FontWeight(500).TextColor(pal.TextSecondary).SingleLine()
									})
									if zoomOutBtn.Clicked() {
										a.LightboxZoom = stepLightboxZoom(effectiveScale, -1)
									}

									pctLabel := fmt.Sprintf("%.0f%%", effectiveScale*100)
									zoomResetBtn := ui.ButtonBase(c.Key("img-lightbox-zoom-reset")).
										Padding(3, 7).
										Radius(7).
										Center().
										Cursor(ui.CursorPointer).
										Label(pctLabel).
										Transition(components.HoverTransition)
									if zoomResetBtn.Hovered() {
										zoomResetBtn.Background(pal.SurfaceHover)
									}
									zoomResetBtn.Children(func() {
										ui.Text(c, pctLabel).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.TextSecondary).SingleLine()
									})
									if zoomResetBtn.Clicked() {
										toggleZoom()
									}

									zoomInBtn := ui.ButtonBase(c.Key("img-lightbox-zoom-in")).
										Size(24, 24).
										Radius(7).
										Center().
										Cursor(ui.CursorPointer).
										Label("+").
										Transition(components.HoverTransition)
									if zoomInBtn.Hovered() {
										zoomInBtn.Background(pal.SurfaceHover)
									}
									zoomInBtn.Children(func() {
										ui.Text(c, "+").FontSize(13).FontWeight(500).TextColor(pal.TextSecondary).SingleLine()
									})
									if zoomInBtn.Clicked() {
										a.LightboxZoom = stepLightboxZoom(effectiveScale, +1)
									}

									ui.Box(c).Width(1).Height(14).Margin(0, 4).Background(pal.BorderSubtle)
								}

								if !isRemoteOrData {
									revealBtn := ui.ButtonBase(c.Key("img-lightbox-reveal")).
										Padding(4, 8).
										Radius(7).
										Gap(5).
										AlignItems(ui.Center).
										Cursor(ui.CursorPointer).
										Label("Reveal " + baseName).
										Transition(components.HoverTransition)
									if revealBtn.Hovered() {
										revealBtn.Background(pal.SurfaceHover)
									}
									revealBtn.Children(func() {
										ui.Icon(c, icons.folder).FontSize(12).TextColor(pal.TextSecondary)
									})
									if revealBtn.Clicked() {
										a.revealLocalFile(imgTarget)
									}
								}

								if !isDataURI {
									openBtn := ui.ButtonBase(c.Key("img-lightbox-open")).
										Padding(4, 8).
										Radius(7).
										Gap(5).
										AlignItems(ui.Center).
										Cursor(ui.CursorPointer).
										Label("Open " + baseName).
										Transition(components.HoverTransition)
									if openBtn.Hovered() {
										openBtn.Background(pal.SurfaceHover)
									}
									openBtn.Children(func() {
										ui.Icon(c, icons.external).FontSize(12).TextColor(pal.TextSecondary)
									})
									if openBtn.Clicked() {
										a.openExternalURL(imgTarget)
									}
								}

								closeBtn := ui.ButtonBase(c.Key("img-lightbox-close")).
									Size(26, 26).
									Radius(7).
									Center().
									Cursor(ui.CursorPointer).
									Label(a.t(c, "menu.close")).
									Transition(components.HoverTransition)
								if closeBtn.Hovered() {
									closeBtn.Background(pal.SurfaceHover)
								}
								closeBtn.Children(func() {
									ui.Icon(c, icons.closeX).FontSize(12).TextColor(pal.TextSecondary)
								})
								if closeBtn.Clicked() {
									open = false
								}
							})
						})

					// Image viewport: click image to toggle Fit vs 100% (or 200%), with
					// 2D scrolling when zoomed larger than the available viewport.
					if src != nil {
						renderImg := func() {
							img := ui.Image(c.Key("img-lightbox-img"), src).
								Size(dispW, dispH).
								Radius(8).
								Cursor(ui.CursorPointer).
								Label(baseName)
							if img.Clicked() {
								toggleZoom()
							}
						}
						if dispW > maxW+1 || dispH > maxH+1 {
							ui.ScrollBoth(c.Key("img-lightbox-scroll")).
								Width(maxW).
								Height(maxH).
								Background(pal.SurfaceMuted).
								Padding(14).
								Children(renderImg)
						} else {
							ui.Box(c.Key("img-lightbox-body")).
								Padding(14).
								Background(pal.SurfaceMuted).
								Center().
								Children(renderImg)
						}
					} else {
						ui.Box(c.Key("img-lightbox-loading")).
							Size(320, 200).
							Background(pal.SurfaceMuted).
							Center().
							Children(func() {
								ui.Text(c, baseName).FontSize(12).TextColor(pal.TextMuted)
							})
					}
				})
			})
	})
	if !open {
		a.closeImageLightbox()
	}
}
