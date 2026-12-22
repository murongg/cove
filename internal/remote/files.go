package remote

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"cove/internal/config"
	"cove/internal/core"

	"github.com/egoist/mygo/ui/markdown/parser"
)

const maxMessageFileBytes = 50 << 20 // 50 MiB cap for streamed message file downloads.

type messageFile struct {
	core.MessageFile
	root    string
	relPath string
}

// wellKnownFileMIME supplements OS MIME tables which often omit common
// document/code extensions on minimal Linux/macOS/Windows environments.
var wellKnownFileMIME = map[string]string{
	".pdf":      "application/pdf",
	".md":       "text/markdown; charset=utf-8",
	".markdown": "text/markdown; charset=utf-8",
	".txt":      "text/plain; charset=utf-8",
	".csv":      "text/csv; charset=utf-8",
	".tsv":      "text/tab-separated-values; charset=utf-8",
	".json":     "application/json",
	".yaml":     "text/yaml; charset=utf-8",
	".yml":      "text/yaml; charset=utf-8",
	".xml":      "application/xml",
	".html":     "text/html; charset=utf-8",
	".htm":      "text/html; charset=utf-8",
	".svg":      "image/svg+xml",
	".doc":      "application/msword",
	".docx":     "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xls":      "application/vnd.ms-excel",
	".xlsx":     "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".ppt":      "application/vnd.ms-powerpoint",
	".pptx":     "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".rtf":      "application/rtf",
	".epub":     "application/epub+zip",
	".zip":      "application/zip",
	".gz":       "application/gzip",
	".tar":      "application/x-tar",
	".7z":       "application/x-7z-compressed",
	".png":      "image/png",
	".jpg":      "image/jpeg",
	".jpeg":     "image/jpeg",
	".gif":      "image/gif",
	".webp":     "image/webp",
	".mp3":      "audio/mpeg",
	".wav":      "audio/wav",
	".mp4":      "video/mp4",
	".mov":      "video/quicktime",
	".webm":     "video/webm",
}

func messageFiles(thread core.Thread, message core.Message) []messageFile {
	var files []messageFile
	positions := make(map[string]int)

	roots := messageFileRoots(thread)

	appendLocal := func(rawPath, linkDest string, attached bool) {
		absPath := resolveScopedLocalPath(rawPath, thread.WorktreePath)
		if absPath == "" {
			return
		}
		if idx, ok := positions[absPath]; ok {
			if attached {
				files[idx].Attached = true
			}
			if linkDest != "" && !slices.Contains(files[idx].Links, linkDest) {
				files[idx].Links = append(files[idx].Links, linkDest)
			}
			return
		}

		var root, rel string
		if attached {
			root = filepath.Dir(absPath)
			rel = filepath.Base(absPath)
		} else {
			// An Agent can emit arbitrary Markdown links. Confinement via os.OpenRoot
			// ensures neither relative traversal nor symlinks can escape allowed roots.
			for _, candidate := range roots {
				if !filepath.IsAbs(candidate) {
					continue
				}
				r, err := filepath.Rel(candidate, absPath)
				if err == nil && filepath.IsLocal(r) && r != "." {
					root = candidate
					rel = r
					break
				}
			}
		}
		if root == "" || rel == "" {
			return
		}

		size, version, mimeType, ok := statMessageFile(root, rel, filepath.Base(absPath))
		if !ok {
			return
		}

		displayPath := relativeDisplayPath(thread.WorktreePath, absPath)

		hash := sha256.Sum256([]byte(absPath))
		var links []string
		if linkDest != "" {
			links = []string{linkDest}
		}
		positions[absPath] = len(files)
		files = append(files, messageFile{
			MessageFile: core.MessageFile{
				ID:       hex.EncodeToString(hash[:16]),
				Name:     filepath.Base(absPath),
				Path:     displayPath,
				Size:     size,
				Version:  version,
				MIMEType: mimeType,
				Links:    links,
				Attached: attached,
			},
			root:    root,
			relPath: rel,
		})
	}

	for _, path := range message.AttachmentFiles {
		appendLocal(path, "", message.Role == "user")
	}

	if message.Text == "" {
		return files
	}

	doc := parser.Parse(message.DisplayMarkdown())
	for i := 0; i < doc.Len(); i++ {
		inlines := doc.Inlines(i)
		for _, node := range inlines {
			if node.Pending {
				continue
			}
			switch node.Kind {
			case parser.Link:
				rawDest := strings.TrimSpace(node.Dest)
				if rawDest == "" {
					continue
				}
				if localPath := parseLocalFileDest(rawDest); localPath != "" {
					appendLocal(localPath, rawDest, false)
				}
			case parser.Text:
				span := node.Text
				if !strings.Contains(span, "file://") {
					continue
				}
				for _, rawURL := range extractBareFileURLs(span) {
					if localPath := parseLocalFileDest(rawURL); localPath != "" {
						appendLocal(localPath, rawURL, false)
					}
				}
			case parser.Code:
				rawCode := strings.TrimSpace(node.Text)
				if !looksLikeLocalFileSpan(rawCode) {
					continue
				}
				if localPath := parseLocalFileDest(rawCode); localPath != "" {
					appendLocal(localPath, rawCode, false)
				}
			}
		}
	}

	return files
}

func messageFileRoots(thread core.Thread) []string {
	var raw []string
	if strings.TrimSpace(thread.WorktreePath) != "" {
		raw = append(raw, filepath.Clean(thread.WorktreePath))
	}
	if prefs, err := config.DefaultPath(); err == nil {
		cfgDir := filepath.Dir(prefs)
		raw = append(raw, filepath.Join(cfgDir, "media"), filepath.Join(cfgDir, "attachments"))
	}
	if attDir := core.AttachmentCacheDir(); attDir != "" {
		raw = append(raw, filepath.Clean(attDir))
	}
	if home, err := os.UserHomeDir(); err == nil {
		raw = append(raw, filepath.Join(home, ".codex", "generated_images"))
	}
	var roots []string
	appendUnique := func(dir string) {
		dir = filepath.Clean(dir)
		if !filepath.IsAbs(dir) || slices.Contains(roots, dir) {
			return
		}
		roots = append(roots, dir)
	}
	for _, dir := range raw {
		appendUnique(dir)
		// Agents often resolve symlinks (e.g. /var -> /private/var on macOS).
		// Adding the real root path lets those links match while os.OpenRoot
		// still strictly blocks any symlink escaping outside the root.
		if resolved, err := filepath.EvalSymlinks(dir); err == nil && resolved != "" {
			appendUnique(resolved)
		}
	}
	return roots
}

func relativeDisplayPath(worktreePath, absPath string) string {
	if filepath.IsAbs(worktreePath) {
		if r, err := filepath.Rel(worktreePath, absPath); err == nil && filepath.IsLocal(r) && r != "." {
			return filepath.ToSlash(r)
		}
		if resolved, err := filepath.EvalSymlinks(worktreePath); err == nil && filepath.IsAbs(resolved) {
			if r, err := filepath.Rel(resolved, absPath); err == nil && filepath.IsLocal(r) && r != "." {
				return filepath.ToSlash(r)
			}
		}
	}
	return filepath.Base(absPath)
}

func resolveScopedLocalPath(rawPath, worktreePath string) string {
	p := strings.TrimSpace(rawPath)
	if p == "" {
		return ""
	}
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			p = filepath.Join(home, p[2:])
		}
	}
	if !filepath.IsAbs(p) {
		if !filepath.IsAbs(worktreePath) {
			return ""
		}
		p = filepath.Join(worktreePath, p)
	}
	return filepath.Clean(p)
}

func parseLocalFileDest(rawDest string) string {
	s := strings.TrimSpace(rawDest)
	if s == "" || strings.HasPrefix(s, "#") {
		return ""
	}
	if strings.HasPrefix(s, "<") && strings.HasSuffix(s, ">") && len(s) > 2 {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "mailto:") || strings.HasPrefix(lower, "cove://") {
		return ""
	}
	if strings.HasPrefix(lower, "file://") {
		u, err := url.Parse(s)
		if err != nil {
			return ""
		}
		if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
			return ""
		}
		p := u.Path
		if runtime.GOOS == "windows" && len(p) > 2 && p[0] == '/' && p[2] == ':' {
			p = p[1:]
		}
		return filepath.FromSlash(stripColonLineSuffix(p))
	}

	// Reject any other explicit URL scheme (e.g. ftp://, data:, javascript:).
	if u, err := url.Parse(s); err == nil && u.Scheme != "" {
		// Allow Windows drive letters like C:\foo or C:/foo.
		if !(len(u.Scheme) == 1 && len(s) >= 3 && s[1] == ':' && (s[2] == '/' || s[2] == '\\')) {
			return ""
		}
	}

	// Strip #fragment and optional ?query for local paths.
	if idx := strings.IndexByte(s, '#'); idx >= 0 {
		s = s[:idx]
	}
	if idx := strings.IndexByte(s, '?'); idx >= 0 {
		s = s[:idx]
	}
	if unescaped, err := url.PathUnescape(s); err == nil {
		s = unescaped
	}
	s = stripColonLineSuffix(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	return filepath.FromSlash(s)
}

// stripColonLineSuffix trims trailing :line, :line:col, or :line-end citations
// (e.g. "main.go:42:5" -> "main.go") while preserving Windows drive prefixes.
func stripColonLineSuffix(p string) string {
	if p == "" {
		return ""
	}
	minColon := 1
	if len(p) >= 2 && p[1] == ':' && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) {
		minColon = 2
	}
	for {
		idx := strings.LastIndexByte(p, ':')
		if idx < minColon {
			return p
		}
		suffix := p[idx+1:]
		if suffix == "" || !isLineSpec(suffix) {
			return p
		}
		p = p[:idx]
	}
}

func isLineSpec(s string) bool {
	parts := strings.Split(s, "-")
	if len(parts) > 2 {
		return false
	}
	for _, part := range parts {
		if part == "" {
			return false
		}
		for i := 0; i < len(part); i++ {
			if part[i] < '0' || part[i] > '9' {
				return false
			}
		}
	}
	return true
}

func extractBareFileURLs(text string) []string {
	var out []string
	for offset := 0; offset < len(text); {
		idx := strings.Index(text[offset:], "file://")
		if idx < 0 {
			break
		}
		start := offset + idx
		end := start + len("file://")
		for end < len(text) {
			r := rune(text[end])
			if r < 128 {
				if unicode.IsSpace(r) || strings.ContainsRune(`<>()"'[]{}`, r) {
					break
				}
				end++
			} else {
				// Decode multi-byte rune so fullwidth CJK punctuation ends the URL.
				rr, size := utf8RuneAt(text[end:])
				if unicode.IsSpace(rr) || strings.ContainsRune("，。；：！？（）【】《》「」『』、", rr) {
					break
				}
				end += size
			}
		}
		candidate := strings.TrimRight(text[start:end], ".,;:!?")
		if len(candidate) > len("file://") {
			out = append(out, candidate)
		}
		offset = end
	}
	return out
}

func utf8RuneAt(s string) (rune, int) {
	for _, r := range s {
		return r, len(string(r))
	}
	return 0, 0
}

func looksLikeLocalFileSpan(s string) bool {
	if s == "" || len(s) > 512 || strings.ContainsAny(s, "\r\n\t") {
		return false
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "mailto:") || strings.HasPrefix(lower, "cove://") {
		return false
	}
	if strings.HasPrefix(lower, "file://") {
		return true
	}
	if strings.ContainsAny(s, `/\`) {
		return true
	}
	// Bare filename with an ASCII extension (e.g. `report.pdf`).
	base := stripColonLineSuffix(s)
	if idx := strings.IndexByte(base, '#'); idx >= 0 {
		base = base[:idx]
	}
	ext := filepath.Ext(base)
	if len(ext) < 2 || len(ext) > 11 || base == ext {
		return false
	}
	for i := 1; i < len(ext); i++ {
		c := ext[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

func statMessageFile(rootDir, relPath, name string) (int64, string, string, bool) {
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return 0, "", "", false
	}
	defer root.Close()
	info, err := root.Stat(relPath)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxMessageFileBytes {
		return 0, "", "", false
	}
	f, err := root.Open(relPath)
	if err != nil {
		return 0, "", "", false
	}
	defer f.Close()
	return info.Size(), formatFileVersion(info.Size(), info.ModTime().UnixNano()), detectFileMIME(name, f, info.Size()), true
}

func formatFileVersion(size, modNano int64) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d|%d", size, modNano)))
	return hex.EncodeToString(sum[:8])
}

func detectFileMIME(name string, f *os.File, size int64) string {
	ext := strings.ToLower(filepath.Ext(name))
	if mt, ok := wellKnownFileMIME[ext]; ok {
		return mt
	}
	if ext != "" {
		if mt := mime.TypeByExtension(ext); mt != "" {
			return mt
		}
	}
	if f != nil && size > 0 {
		var head [512]byte
		n, _ := io.ReadFull(f, head[:min(int64(len(head)), size)])
		if n > 0 {
			return http.DetectContentType(head[:n])
		}
	}
	return "application/octet-stream"
}

func isActiveWebMIME(contentType string) bool {
	mt, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		mt = strings.ToLower(strings.TrimSpace(contentType))
	}
	switch strings.ToLower(mt) {
	case "text/html", "application/xhtml+xml", "image/svg+xml":
		return true
	default:
		return false
	}
}

func formatContentDisposition(disposition, filename string) string {
	clean := filepath.Base(strings.TrimSpace(filename))
	if clean == "" || clean == "." || clean == ".." {
		clean = "download"
	}
	clean = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '/' || r == '\\' {
			return '_'
		}
		return r
	}, clean)
	if formatted := mime.FormatMediaType(disposition, map[string]string{"filename": clean}); formatted != "" {
		return formatted
	}
	return disposition
}

func (s *Server) handleMessageFile(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	thread, err := s.engine.ThreadByID(r.PathValue("id"))
	if err == nil {
		for _, message := range thread.Messages {
			if message.ID != r.PathValue("message") {
				continue
			}
			for _, mf := range messageFiles(thread, message) {
				if mf.ID == r.PathValue("file") && mf.root != "" &&
					serveMessageFile(w, r, mf) {
					return
				}
			}
			break
		}
	}
	writeJSONError(w, http.StatusNotFound, "file not found")
}

func serveMessageFile(w http.ResponseWriter, r *http.Request, mf messageFile) bool {
	root, err := os.OpenRoot(mf.root)
	if err != nil {
		return false
	}
	defer root.Close()
	file, err := root.Open(mf.relPath)
	if err != nil {
		return false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxMessageFileBytes {
		return false
	}

	etag := formatFileETag(mf.root, mf.relPath, info.Size(), info.ModTime().UnixNano())
	if r != nil && etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", "private, max-age=3600")
		w.WriteHeader(http.StatusNotModified)
		return true
	}

	// Read first 512 bytes for fallback MIME sniffing without seeking backward.
	var head [512]byte
	n, _ := io.ReadFull(file, head[:min(int64(len(head)), info.Size())])
	ext := strings.ToLower(filepath.Ext(mf.Name))
	contentType := wellKnownFileMIME[ext]
	if contentType == "" && ext != "" {
		contentType = mime.TypeByExtension(ext)
	}
	if contentType == "" {
		if n > 0 {
			contentType = http.DetectContentType(head[:n])
		} else {
			contentType = "application/octet-stream"
		}
	}

	disposition := "inline"
	if (r != nil && r.URL.Query().Get("download") == "1") || isActiveWebMIME(contentType) {
		disposition = "attachment"
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", formatContentDisposition(disposition, mf.Name))
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)

	if n > 0 {
		if _, err := w.Write(head[:n]); err != nil {
			return true
		}
	}
	if remaining := info.Size() - int64(n); remaining > 0 {
		_, _ = io.CopyN(w, file, remaining)
	}
	return true
}

func formatFileETag(root, relPath string, size, modNano int64) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("file|%s|%s|%d|%d", root, relPath, size, modNano)))
	return `"` + hex.EncodeToString(sum[:12]) + `"`
}
