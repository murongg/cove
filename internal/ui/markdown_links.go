package coveui

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"cove/internal/agent"
	"cove/internal/components"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

const longWebURLThreshold = 52
const followupPrefix = "#cove-followup="
const fileLinkPunctuation = "，。；：、！？"
const fileLinkToken = `file://[^\s<>"` + fileLinkPunctuation + `]+`

var (
	reDigitsOnly       = regexp.MustCompile(`^[1-9][0-9]*$`)
	reGitHubHexSHA     = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)
	reGitHubLineFrag   = regexp.MustCompile(`^L[1-9][0-9]*(?:-L?[1-9][0-9]*)?$`)
	reUserInlineURL    = regexp.MustCompile(`(?i)\b(?:https?://[^\s<>"]+|` + fileLinkToken + `)|\[[^\[\]\r\n]+\]\(`)
	reLinkScheme       = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)
	reBareFileURLInTxt = regexp.MustCompile(`(?i)` + fileLinkToken)
)

// githubReservedTopRoutes lists top-level GitHub paths that are platform pages
// rather than repository owners, so URLs like github.com/settings/tokens are
// never misrepresented as owner/repo shorthand.
var githubReservedTopRoutes = map[string]struct{}{
	"about":            {},
	"advisories":       {},
	"apps":             {},
	"codespaces":       {},
	"collections":      {},
	"contact":          {},
	"copilot":          {},
	"customer-stories": {},
	"enterprise":       {},
	"events":           {},
	"explore":          {},
	"features":         {},
	"issues":           {},
	"join":             {},
	"login":            {},
	"marketplace":      {},
	"new":              {},
	"notifications":    {},
	"orgs":             {},
	"pricing":          {},
	"pulls":            {},
	"readme":           {},
	"search":           {},
	"security":         {},
	"sessions":         {},
	"settings":         {},
	"site":             {},
	"sponsors":         {},
	"team":             {},
	"topics":           {},
	"users":            {},
}

var gitlabReservedTopRoutes = map[string]struct{}{
	"-":         {},
	"admin":     {},
	"api":       {},
	"dashboard": {},
	"explore":   {},
	"groups":    {},
	"help":      {},
	"oauth":     {},
	"profile":   {},
	"projects":  {},
	"search":    {},
	"snippets":  {},
	"users":     {},
}

func parseWebHostURL(rawURL string, hosts ...string) (*url.URL, bool) {
	s := cleanMarkdownDest(rawURL)
	if s == "" {
		return nil, false
	}
	u, err := url.Parse(s)
	if err != nil {
		return nil, false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, false
	}
	host := strings.ToLower(u.Hostname())
	host = strings.TrimPrefix(host, "www.")
	if len(hosts) == 0 {
		return u, host != ""
	}
	for _, want := range hosts {
		if host == want {
			return u, true
		}
	}
	return nil, false
}

func isGitHubURL(rawURL string) bool {
	_, ok := parseWebHostURL(rawURL, "github.com")
	return ok
}

func isGitLabURL(rawURL string) bool {
	_, ok := parseWebHostURL(rawURL, "gitlab.com")
	return ok
}

// abbreviateGitHubURL formats common GitHub resource URLs (PRs, issues,
// discussions, commits, releases, compares, actions runs, blobs/trees, and
// repository roots) into compact shorthand while leaving unknown or platform
// pages unshortened.
func abbreviateGitHubURL(rawURL string) (string, bool) {
	u, ok := parseWebHostURL(rawURL, "github.com")
	if !ok {
		return "", false
	}
	trimmed := strings.Trim(u.Path, "/")
	if trimmed == "" {
		return "", false
	}
	segs := strings.Split(trimmed, "/")
	if len(segs) < 2 || segs[0] == "" || segs[1] == "" {
		return "", false
	}
	owner, repo := segs[0], segs[1]
	if _, reserved := githubReservedTopRoutes[strings.ToLower(owner)]; reserved {
		return "", false
	}
	repoRef := owner + "/" + repo

	if len(segs) == 2 {
		return repoRef, true
	}

	switch segs[2] {
	case "pull", "issues", "discussions":
		if len(segs) >= 4 && reDigitsOnly.MatchString(segs[3]) {
			return repoRef + "#" + segs[3], true
		}
	case "commit":
		if len(segs) >= 4 && reGitHubHexSHA.MatchString(segs[3]) {
			return repoRef + "@" + strings.ToLower(segs[3][:7]), true
		}
	case "releases":
		if len(segs) >= 5 && segs[3] == "tag" {
			tag := strings.Join(segs[4:], "/")
			if tag != "" {
				return repoRef + "@" + truncateLinkRunes(tag, 32), true
			}
		}
	case "compare":
		if len(segs) >= 4 {
			spec := strings.Join(segs[3:], "/")
			if spec != "" {
				return repoRef + "@" + truncateLinkRunes(spec, 32), true
			}
		}
	case "actions":
		if len(segs) >= 5 && segs[3] == "runs" && reDigitsOnly.MatchString(segs[4]) {
			return repoRef + "#run-" + segs[4], true
		}
	case "blob", "tree":
		if len(segs) >= 5 {
			shortPath := elidePathSegments(segs[4:], 2)
			frag := ""
			if reGitHubLineFrag.MatchString(u.Fragment) {
				frag = "#" + u.Fragment
			}
			return repoRef + "/" + shortPath + frag, true
		}
	}
	return "", false
}

// abbreviateGitLabURL formats common GitLab resource URLs (including nested
// subgroups like group/sub/project/-/merge_requests/12) into compact shorthand.
func abbreviateGitLabURL(rawURL string) (string, bool) {
	u, ok := parseWebHostURL(rawURL, "gitlab.com")
	if !ok {
		return "", false
	}
	trimmed := strings.Trim(u.Path, "/")
	if trimmed == "" {
		return "", false
	}
	segs := strings.Split(trimmed, "/")
	if len(segs) < 2 || segs[0] == "" || segs[1] == "" {
		return "", false
	}
	if _, reserved := gitlabReservedTopRoutes[strings.ToLower(segs[0])]; reserved {
		return "", false
	}

	// GitLab separates the project path (which may include subgroups) from
	// resource routes with a "/-/" segment.
	dashIdx := slices.Index(segs, "-")
	if dashIdx < 0 {
		if len(segs) == 2 {
			return segs[0] + "/" + segs[1], true
		}
		return "", false
	}
	if dashIdx < 2 || dashIdx+1 >= len(segs) {
		return "", false
	}
	projRef := strings.Join(segs[:dashIdx], "/")
	rest := segs[dashIdx+1:]

	switch rest[0] {
	case "merge_requests":
		if len(rest) >= 2 && reDigitsOnly.MatchString(rest[1]) {
			return projRef + "!" + rest[1], true
		}
	case "issues":
		if len(rest) >= 2 && reDigitsOnly.MatchString(rest[1]) {
			return projRef + "#" + rest[1], true
		}
	case "commit":
		if len(rest) >= 2 && reGitHubHexSHA.MatchString(rest[1]) {
			return projRef + "@" + strings.ToLower(rest[1][:7]), true
		}
	case "releases", "tags":
		if len(rest) >= 2 && rest[1] != "" {
			tag := strings.Join(rest[1:], "/")
			return projRef + "@" + truncateLinkRunes(tag, 32), true
		}
	case "pipelines":
		if len(rest) >= 2 && reDigitsOnly.MatchString(rest[1]) {
			return projRef + "#pipeline-" + rest[1], true
		}
	case "jobs":
		if len(rest) >= 2 && reDigitsOnly.MatchString(rest[1]) {
			return projRef + "#job-" + rest[1], true
		}
	case "blob", "tree":
		if len(rest) >= 3 {
			shortPath := elidePathSegments(rest[2:], 2)
			frag := ""
			if reGitHubLineFrag.MatchString(u.Fragment) {
				frag = "#" + u.Fragment
			}
			return projRef + "/" + shortPath + frag, true
		}
	}
	return "", false
}

// abbreviateWebURL shortens GitHub, GitLab, recognized collaboration/doc
// platform URLs, and overlong generic http(s) URLs. Short generic URLs return
// ("", false) so readable addresses like go.dev/doc stay unchanged.
func abbreviateWebURL(rawURL string) (string, bool) {
	if isGitHubURL(rawURL) {
		return abbreviateGitHubURL(rawURL)
	}
	if isGitLabURL(rawURL) {
		return abbreviateGitLabURL(rawURL)
	}
	if short, ok := abbreviatePlatformWebURL(rawURL); ok {
		return short, true
	}
	u, ok := parseWebHostURL(rawURL)
	if !ok {
		return "", false
	}
	s := cleanMarkdownDest(rawURL)
	if utf8.RuneCountInString(s) <= longWebURLThreshold {
		return "", false
	}
	host := strings.TrimPrefix(strings.ToLower(u.Host), "www.")
	if host == "" {
		return "", false
	}
	trimmedPath := strings.Trim(u.Path, "/")
	var short string
	if trimmedPath == "" {
		short = host
	} else {
		segs := strings.Split(trimmedPath, "/")
		short = host + "/" + elidePathSegments(segs, 2)
	}
	if u.Fragment != "" && utf8.RuneCountInString(u.Fragment) <= 24 {
		short += "#" + u.Fragment
	} else if u.RawQuery != "" && trimmedPath == "" {
		short += "/…"
	}
	short = truncateLinkRunes(short, longWebURLThreshold)
	if short == "" || utf8.RuneCountInString(short) >= utf8.RuneCountInString(s) {
		return "", false
	}
	return short, true
}

// abbreviateLocalFileURL formats a file:// URL into a compact worktree-relative
// path, ~/ home path, or elided tail path while preserving line anchors.
func abbreviateLocalFileURL(rawURL, worktreePath string) (string, bool) {
	s := cleanMarkdownDest(rawURL)
	if !strings.HasPrefix(strings.ToLower(s), "file://") {
		return "", false
	}
	localPath, line, col := parseLocalFileRef(s, worktreePath)
	if localPath == "" {
		return "", false
	}

	// Preserve original #L12-L34 range fragment when present.
	anchor := ""
	if u, err := url.Parse(s); err == nil && reGitHubLineFrag.MatchString(u.Fragment) {
		anchor = "#" + u.Fragment
	} else if line > 0 {
		if col > 0 {
			anchor = fmt.Sprintf(":%d:%d", line, col)
		} else {
			anchor = fmt.Sprintf("#L%d", line)
		}
	}

	display := shortenLocalDisplayPath(localPath, worktreePath)
	if display == "" {
		return "", false
	}
	return display + anchor, true
}

func shortenLocalDisplayPath(localPath, worktreePath string) string {
	cleanPath := filepath.Clean(localPath)
	if wt := strings.TrimSpace(worktreePath); wt != "" {
		cleanWT := filepath.Clean(expandHome(wt))
		if rel, err := filepath.Rel(cleanWT, cleanPath); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
	}

	if home := userHomeDir(); home != "" {
		cleanHome := filepath.Clean(home)
		if rel, err := filepath.Rel(cleanHome, cleanPath); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			slashRel := filepath.ToSlash(rel)
			segs := strings.Split(slashRel, "/")
			if len(segs) > 3 {
				return "~/" + elidePathSegments(segs, 2)
			}
			return "~/" + slashRel
		}
	}

	slash := filepath.ToSlash(cleanPath)
	trimmed := strings.TrimPrefix(slash, "/")
	if trimmed == "" {
		return slash
	}
	segs := strings.Split(trimmed, "/")
	if len(segs) > 3 {
		return elidePathSegments(segs, 2)
	}
	return slash
}

func elidePathSegments(segs []string, keepTail int) string {
	if len(segs) <= keepTail {
		return strings.Join(segs, "/")
	}
	return "…/" + strings.Join(segs[len(segs)-keepTail:], "/")
}

func abbreviateDisplayURL(rawURL, worktreePath string) (string, bool) {
	if short, ok := abbreviateLocalFileURL(rawURL, worktreePath); ok {
		return short, true
	}
	return abbreviateWebURL(rawURL)
}

func truncateLinkRunes(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	var b strings.Builder
	count := 0
	for _, r := range s {
		if count >= maxRunes-1 {
			break
		}
		b.WriteRune(r)
		count++
	}
	b.WriteRune('…')
	return b.String()
}

func normalizeURLForCompare(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, "/")
	return s
}

func escapeMarkdownLinkLabel(label string) string {
	r := strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`)
	return r.Replace(label)
}

func formatMarkdownLink(label, dest string) string {
	escaped := escapeMarkdownLinkLabel(label)
	if strings.ContainsAny(dest, "() \t<>") {
		return "[" + escaped + "](<" + dest + ">)"
	}
	return "[" + escaped + "](" + dest + ")"
}

type mdReplacement struct {
	start int
	end   int
	text  string
}

// hasLinkCandidate checks for http://, https://, or file:// with zero heap
// allocations (avoiding per-frame strings.ToLower on streaming transcripts).
func hasLinkCandidate(src string) bool {
	for i := 0; i < len(src); i++ {
		if src[i] != ':' || i+2 >= len(src) || src[i+1] != '/' || src[i+2] != '/' {
			continue
		}
		if i >= 4 && strings.EqualFold(src[i-4:i], "http") {
			return true
		}
		if i >= 5 && strings.EqualFold(src[i-5:i], "https") {
			return true
		}
		if i >= 4 && strings.EqualFold(src[i-4:i], "file") {
			return true
		}
	}
	return false
}

// trimURLTrailingPunct strips sentence-ending ASCII/CJK punctuation and
// unbalanced closing parentheses from a raw URL matched inside plain text.
func trimURLTrailingPunct(raw string) string {
	openParens, closeParens := 0, 0
	for i := 0; i < len(raw); i++ {
		switch raw[i] {
		case '(':
			openParens++
		case ')':
			closeParens++
		}
	}
	end := len(raw)
	for end > 0 {
		r, size := utf8.DecodeLastRuneInString(raw[:end])
		switch {
		case r == ')' && closeParens > openParens:
			closeParens--
			end -= size
		case r == '.' || r == ',' || r == ';' || r == ':' || r == '!' || r == '?' || r == '\'' || r == '"' || r == ']' || r == '}':
			end -= size
		case r >= utf8.RuneSelf && unicode.IsPunct(r) && !unicode.In(r, unicode.Pd, unicode.Pc):
			end -= size
		default:
			return raw[:end]
		}
	}
	return raw[:end]
}

func formatAssistantMarkdown(src, worktreePath string, streaming bool) string {
	src = agent.AssistantMarkdown(src, func(label, prompt string) string {
		return formatMarkdownLink(label, followupPrefix+url.QueryEscape(prompt))
	})
	return formatMarkdownLinks(src, worktreePath, streaming)
}

// A space in an unbracketed destination makes Markdown treat the entire
// link as text. Find its closing delimiter without splitting names like (2).
func localLinkDestination(s string) string {
	if strings.HasPrefix(s, "<") {
		end := strings.IndexAny(s[1:], "<>\r\n") + 1
		if end > 0 && strings.HasPrefix(s[end:], ">)") && isLocalDestination(s[1:end]) {
			return s[:end+1]
		}
		return ""
	}
	depth := 0
	for i, r := range s {
		switch r {
		case '\n', '\r', '<', '>', '`':
			return ""
		case ']':
			if strings.HasPrefix(s[i:], "](") {
				return ""
			}
		case '(':
			depth++
		case ')':
			if depth == 0 {
				dest := s[:i]
				if isLocalDestination(dest) {
					return dest
				}
				return ""
			}
			depth--
		}
	}
	return ""
}

func isLocalDestination(s string) bool {
	if s == "" || s[0] <= ' ' || s[0] == '#' {
		return false
	}
	if reLinkScheme.MatchString(s) {
		return isFileURL(s) || filepath.IsAbs(s)
	}
	return strings.ContainsAny(s, `/\`) || filepath.Ext(s) != ""
}

func isFileURL(s string) bool {
	return len(s) >= len("file://") && strings.EqualFold(s[:len("file://")], "file://")
}

// Bare URLs have no closing delimiter. Spaces and CJK punctuation may also
// be part of a filename, so only extend to an existing file.
func bareFileURL(s string, tokenEnd int, worktree string) string {
	raw := trimURLTrailingPunct(s[:tokenEnd])
	if worktree == "" || tokenEnd == len(s) || len(raw) != tokenEnd {
		return raw
	}
	for end, parts := tokenEnd, 0; end < len(s) && parts < 8; parts++ {
		sep, size := utf8.DecodeRuneInString(s[end:])
		if sep != ' ' && !strings.ContainsRune(fileLinkPunctuation, sep) {
			break
		}
		if parts == 0 && cachedLocalStat(resolveLocalFilePath(raw, worktree)).exists {
			return raw
		}
		start := end + size
		end = strings.IndexAny(s[start:], " \t\r\n<>\"`"+fileLinkPunctuation)
		if end < 0 {
			end = len(s)
		} else {
			end += start
		}
		if strings.Contains(s[start:end], ".") {
			candidate := trimURLTrailingPunct(s[:end])
			path := resolveLocalFilePath(candidate, worktree)
			if st := cachedLocalStat(path); st.exists && !st.isDir {
				return candidate
			}
		}
	}
	return raw
}

// Use the same link boundaries for the transcript, gallery and file cards.
func localMarkdownDoc(src, worktree string) *parser.Document {
	doc := parser.New(parser.Default)
	doc.Set(src)
	if reBareFileURLInTxt.MatchString(src) || (strings.Contains(src, " ") && strings.Contains(src, "](")) {
		if formatted := formatParsedLinks(doc, worktree, false); formatted != src {
			doc.Set(formatted)
		}
	}
	return doc
}

// formatMarkdownLinks rewrites bare GitHub, GitLab, Feishu/Lark doc, file://,
// and long web URLs (plus redundant links whose label repeats the raw URL) into
// compact Markdown links for display. Parsing with mygo's Markdown parser
// guarantees code blocks, inline code, custom link labels, and surrounding CJK
// punctuation stay untouched.
func formatMarkdownLinks(src, worktreePath string, streaming bool) string {
	if !hasLinkCandidate(src) && !strings.Contains(src, "](") {
		return src
	}

	doc := parser.New(parser.Default)
	doc.Set(src)
	formatted := formatParsedLinks(doc, worktreePath, streaming)
	if !strings.Contains(formatted, "$") || !strings.Contains(formatted, "](") {
		return formatted
	}
	// Bare URLs and paths with spaces only become links after formatting.
	doc.Set(formatted)
	return escapeFileLinkDollars(doc)
}

var escapeLinkDollars = strings.NewReplacer(`\\`, `\\`, `\$`, `\$`, `$`, `\$`)

// The view enables dollar math, which can pair a route parameter in a
// label with its twin in the destination across "](". Only escape label text.
func escapeFileLinkDollars(doc *parser.Document) string {
	src := doc.Source()
	var reps []mdReplacement
	for bi := 1; bi < doc.Len(); bi++ {
		in := doc.Inlines(bi)
		for i, link := range in {
			if link.Kind != parser.Link || link.Auto || (!strings.Contains(link.Dest, "$") && !strings.Contains(link.Dest, "%24")) {
				continue
			}
			if !isLocalDestination(link.Dest) {
				continue
			}
			for _, child := range in[i+1 : link.Next] {
				if child.Kind != parser.Text || !strings.Contains(child.Text, "$") {
					continue
				}
				raw := src[child.Start:child.End]
				if escaped := escapeLinkDollars.Replace(raw); escaped != raw {
					reps = append(reps, mdReplacement{child.Start, child.End, escaped})
				}
			}
		}
	}
	return applyMarkdownReplacements(src, reps)
}

func formatParsedLinks(doc *parser.Document, worktreePath string, streaming bool) string {
	src := doc.Source()
	var reps []mdReplacement
	for bi := 1; bi < doc.Len(); bi++ {
		in := doc.Inlines(bi)
		if len(in) == 0 {
			continue
		}
		for k := 0; k < len(in); k++ {
			switch in[k].Kind {
			case parser.Image:
				// Never touch link-like text inside image alt/dest.
				if in[k].Next > k {
					k = in[k].Next - 1
				}
			case parser.Link:
				linkIdx := k
				n := &in[linkIdx]
				next := n.Next
				if next > k {
					k = next - 1
				}
				if n.Pending || n.Start < 0 || n.End > len(src) || n.Start >= n.End {
					continue
				}
				// While streaming tokens, leave an autolink that still touches the
				// end of the buffer untouched so partial URLs (e.g. /pull/2 -> /pull/25)
				// do not churn markdown.Stream's prefix before the URL finishes.
				if streaming && n.Auto && n.End == len(src) {
					continue
				}
				// Never rewrite multi-line spans that could cross blockquote prefixes.
				if strings.ContainsAny(src[n.Start:n.End], "\r\n") {
					continue
				}
				shouldShorten := n.Auto
				if !shouldShorten && next > linkIdx+1 {
					label := parser.PlainText(in[linkIdx+1 : next])
					if normalizeURLForCompare(label) == normalizeURLForCompare(n.Dest) {
						shouldShorten = true
					}
				}
				if !shouldShorten {
					continue
				}
				short, ok := abbreviateDisplayURL(n.Dest, worktreePath)
				if !ok {
					continue
				}
				reps = append(reps, mdReplacement{
					start: n.Start,
					end:   n.End,
					text:  formatMarkdownLink(short, n.Dest),
				})
			case parser.Text:
				// GFM leaves bare file:// URLs as plain text.
				n := &in[k]
				if n.Start < 0 || n.End > len(src) || n.Start >= n.End {
					continue
				}
				seg := src[n.Start:n.End]
				for offset := 0; offset < len(seg); {
					i := strings.Index(seg[offset:], "](")
					if i < 0 {
						break
					}
					offset += i + 2
					start := n.Start + offset
					// A #number in a filename can split the destination across inlines.
					dest := localLinkDestination(src[start:])
					if strings.Contains(dest, " ") && !strings.HasPrefix(dest, "<") {
						path := cleanMarkdownDest(dest)
						reps = append(reps, mdReplacement{start, start + len(path), "<" + path + ">"})
						offset += len(dest)
					}
				}
				if !strings.Contains(strings.ToLower(seg), "file://") {
					continue
				}
				for _, loc := range reBareFileURLInTxt.FindAllStringIndex(seg, -1) {
					start := n.Start + loc[0]
					if strings.HasSuffix(src[:start], "](") {
						// Never turn a partial destination into a nested bare link.
						continue
					}
					raw := bareFileURL(seg[loc[0]:], loc[1]-loc[0], worktreePath)
					if raw == "" {
						continue
					}
					end := start + len(raw)
					if streaming && end == len(src) {
						continue
					}
					if short, ok := abbreviateLocalFileURL(raw, worktreePath); ok {
						reps = append(reps, mdReplacement{
							start: start,
							end:   end,
							text:  formatMarkdownLink(short, raw),
						})
					}
				}
			}
		}
	}

	return applyMarkdownReplacements(src, reps)
}

func applyMarkdownReplacements(src string, reps []mdReplacement) string {
	if len(reps) == 0 {
		return src
	}

	slices.SortFunc(reps, func(a, b mdReplacement) int {
		if a.start != b.start {
			return a.start - b.start
		}
		return a.end - b.end
	})

	var b strings.Builder
	b.Grow(len(src))
	pos := 0
	for _, r := range reps {
		if r.start < pos || r.end > len(src) {
			continue
		}
		b.WriteString(src[pos:r.start])
		b.WriteString(r.text)
		pos = r.end
	}
	b.WriteString(src[pos:])
	return b.String()
}

// formatMarkdownGitHubLinks preserves backward compatibility for call sites
// without a worktree context (e.g. GitHub release notes in the updater modal).
func formatMarkdownGitHubLinks(src string) string {
	return formatMarkdownLinks(src, "", false)
}

var mdTextEscaper = strings.NewReplacer(
	`\`, `\\`,
	`*`, `\*`,
	`_`, `\_`,
	"`", "\\`",
	`[`, `\[`,
	`]`, `\]`,
	`<`, `\<`,
	`>`, `\>`,
	`~`, `\~`,
	`#`, `\#`,
	`|`, `\|`,
	`!`, `\!`,
	`$`, `\$`,
	`-`, `\-`,
	`+`, `\+`,
	`=`, `\=`,
)

func escapeUserPlainSegment(seg string) string {
	escaped := mdTextEscaper.Replace(seg)
	// Preserve explicit line breaks inside user messages as CommonMark hard breaks.
	escaped = strings.ReplaceAll(escaped, "\r\n", "\n")
	escaped = strings.ReplaceAll(escaped, "\n", "  \n")
	return escaped
}

// Render explicit local links and bare URLs while keeping surrounding user
// text literal (underscores, hashes, bullets, line breaks).
func formatUserMessageLinksAsMarkdown(raw, worktreePath string) (string, bool) {
	if !hasLinkCandidate(raw) && !strings.Contains(raw, "](") {
		return "", false
	}
	var b strings.Builder
	b.Grow(len(raw) + 32)
	pos := 0
	for offset := 0; offset < len(raw); {
		loc := reUserInlineURL.FindStringIndex(raw[offset:])
		if loc == nil {
			break
		}
		start := offset + loc[0]
		offset += loc[1]
		token := raw[start:offset]
		if token[0] == '[' {
			dest := localLinkDestination(raw[offset:])
			if dest != "" {
				b.WriteString(escapeUserPlainSegment(raw[pos:start]))
				b.WriteString(formatMarkdownLink(token[1:len(token)-2], cleanMarkdownDest(dest)))
				offset += len(dest) + 1
				pos = offset
			}
			continue
		}
		candidate := trimURLTrailingPunct(token)
		if isFileURL(token) {
			candidate = bareFileURL(raw[start:], len(token), worktreePath)
		}
		if candidate == "" {
			continue
		}
		b.WriteString(escapeUserPlainSegment(raw[pos:start]))
		label := candidate
		if short, ok := abbreviateDisplayURL(candidate, worktreePath); ok {
			label = short
		}
		b.WriteString(formatMarkdownLink(label, candidate))
		pos = start + len(candidate)
		offset = max(offset, pos)
	}
	if pos == 0 {
		return "", false
	}
	b.WriteString(escapeUserPlainSegment(raw[pos:]))
	return b.String(), true
}

func (a *App) currentRenderRepo() *Repo {
	th := a.renderingThread
	if th == nil {
		th = a.activeThread()
	}
	if th == nil || th.RepoID == "" {
		return nil
	}
	return a.repoByID(th.RepoID)
}

func resolveGitHubReference(in parser.Inline, defaultRepoSlug string) (string, bool) {
	if in.Kind != parser.Reference {
		return "", false
	}
	repoSlug, num := in.Ref()
	if num <= 0 {
		return "", false
	}
	numStr := strconv.Itoa(num)
	if repoSlug != "" {
		parts := strings.Split(repoSlug, "/")
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return "", false
		}
		if _, reserved := githubReservedTopRoutes[strings.ToLower(parts[0])]; reserved {
			return "", false
		}
		return "https://github.com/" + repoSlug + "/issues/" + numStr, true
	}
	defaultRepoSlug = strings.TrimSpace(defaultRepoSlug)
	if defaultRepoSlug == "" {
		return "", false
	}
	return "https://github.com/" + defaultRepoSlug + "/issues/" + numStr, true
}

// resolveMarkdownReference implements markdown.Options.Resolve so GitHub/GitLab
// issue and PR references (e.g. owner/repo#25 or #42 inside a GitHub/GitLab
// repository) become clickable links. @mentions are intentionally left unlinked
// because coding chats frequently contain @decorators, @file citations, and
// scoped packages like @types/node.
func (a *App) resolveMarkdownReference(in parser.Inline) (string, bool) {
	if in.Kind != parser.Reference {
		return "", false
	}
	repoSlug, num := in.Ref()
	if num <= 0 {
		return "", false
	}
	if repoSlug != "" {
		return resolveGitHubReference(in, "")
	}

	repo := a.currentRenderRepo()
	if repo == nil || repo.RemoteSlug == "" {
		return "", false
	}
	numStr := strconv.Itoa(num)
	switch repo.RemoteHost {
	case "github.com":
		return "https://github.com/" + repo.RemoteSlug + "/issues/" + numStr, true
	case "gitlab.com":
		return "https://gitlab.com/" + repo.RemoteSlug + "/-/issues/" + numStr, true
	default:
		return "", false
	}
}

func (a *App) webLinkIconSVG(dest string) *ui.SVG {
	if isGitHubURL(dest) {
		return icons.github
	}
	if isGitLabURL(dest) {
		return icons.gitlab
	}
	if m, ok := matchPlatformWebURL(dest); ok {
		return m.icon
	}
	return nil
}

func (a *App) linkIconSVG(dest string) *ui.SVG {
	if strings.HasPrefix(dest, followupPrefix) {
		return icons.sparkles
	}
	if svg := a.webLinkIconSVG(dest); svg != nil {
		return svg
	}
	s := cleanMarkdownDest(dest)
	if strings.HasPrefix(strings.ToLower(s), "file://") {
		localPath, _, _ := parseLocalFileRef(s, a.currentRenderWorktreePath())
		if isEditableCodeExt(localPath) {
			return icons.fileCode
		}
		return icons.file
	}
	if localPath, _, _ := parseLocalFileRef(s, a.currentRenderWorktreePath()); localPath != "" {
		if st := cachedLocalStat(localPath); st.exists && !st.isDir {
			if isEditableCodeExt(localPath) {
				return icons.fileCode
			}
			return icons.file
		}
	}
	return nil
}

func (a *App) makeLinkIcon(svg *ui.SVG, size float32) (markdown.InlineObject, bool) {
	if svg == nil {
		return markdown.InlineObject{}, false
	}
	iconSize := size * 0.96
	gap := max(float32(3.5), size*0.28)
	color := components.AdaptivePalette().Link
	return markdown.InlineObject{
		Width:  iconSize + gap,
		Height: iconSize * 0.80,
		Depth:  iconSize * 0.20,
		Draw: func(p *ui.Painter, r ui.Rect) {
			p.Icon(svg, ui.Rect{X: r.X, Y: r.Y, W: iconSize, H: iconSize}, color)
		},
	}, true
}

// markdownLinkIcon implements markdown.Options.LinkIcon so GitHub, GitLab, and
// local file links show crisp inline icons aligned to the text baseline.
// Because each icon lives inside the link via mygo's InlineObject, clicking it
// opens the target, line wrapping keeps it attached to the link label, and
// copying omits it.
func (a *App) markdownLinkIcon(dest string, size float32) (markdown.InlineObject, bool) {
	return a.makeLinkIcon(a.linkIconSVG(dest), size)
}

func (a *App) writeClipboardText(s string) {
	if c := ui.Current(); c != nil {
		c.WriteClipboard(s)
		return
	}
	if a.uiCtx != nil {
		a.uiCtx.WriteClipboard(s)
	}
}

// cloneMarkdownOptions copies all exported markdown.Options fields into a fresh
// struct without value-copying the embedded non-copyable sync.Map image cache.
func cloneMarkdownOptions(base *markdown.Options) *markdown.Options {
	if base == nil {
		return &markdown.Options{}
	}
	return &markdown.Options{
		Theme:          base.Theme,
		Extensions:     base.Extensions,
		OnLink:         base.OnLink,
		LinkMenu:       base.LinkMenu,
		Preview:        base.Preview,
		LinkIcon:       base.LinkIcon,
		LinkColor:      base.LinkColor,
		OnTask:         base.OnTask,
		Resolve:        base.Resolve,
		CodeLink:       base.CodeLink,
		Anchor:         base.Anchor,
		AnchorBlock:    base.AnchorBlock,
		LoadImage:      base.LoadImage,
		Block:          base.Block,
		Code:           base.Code,
		CodeBlock:      base.CodeBlock,
		WrapCode:       base.WrapCode,
		HTML:           base.HTML,
		Math:           base.Math,
		InlineMath:     base.InlineMath,
		Reveal:         base.Reveal,
		ShareSelection: base.ShareSelection,
	}
}

func (a *App) assistantLinkOptions(pane *ChatPane, tab *ChatTab, th *Thread) *markdown.Options {
	opts := a.markdownLinkOptions(&a.MarkdownOpts, pane, th)
	open := opts.OnLink
	opts.OnLink = func(dest string) {
		encoded, ok := strings.CutPrefix(dest, followupPrefix)
		if !ok {
			open(dest)
			return
		}
		prompt, err := url.QueryUnescape(encoded)
		if err != nil || strings.TrimSpace(prompt) == "" || tab.edit != nil || pane.currentTab() != tab {
			return
		}
		a.focusPane(pane)
		if tab.ComposerInput != "" {
			tab.ComposerInput += "\n\n"
		}
		tab.ComposerInput += prompt
		a.Sync()
	}
	return opts
}

// A link click can occur after another pane has become active. Keep the
// originating thread with the retained Markdown view for relative file links.
func (a *App) markdownLinkOptions(base *markdown.Options, pane *ChatPane, th *Thread) *markdown.Options {
	// Markdown options own a mutable image cache. Copy the chat configuration
	// into a fresh instance so each view can retain its own link callbacks.
	opts := cloneMarkdownOptions(base)
	opts.OnLink = func(dest string) { a.openMarkdownLinkFrom(pane, th, dest) }
	opts.LinkMenu = func(m *ui.Menu, dest string) { a.buildMarkdownLinkMenuFrom(m, pane, th, dest) }
	// Preview, LinkIcon, Resolve, HTML, and Block can all run on later frames
	// (hover tooltips, layout/paint passes, or markdown.Stream updates) after
	// renderMessage/renderBotMarkdown has restored the outer render context.
	if preview := base.Preview; preview != nil {
		opts.Preview = func(dest string) func(tip ui.Element) {
			defer a.bindRenderMarkdownContext(pane, th, base)()
			return preview(dest)
		}
	}
	if linkIcon := base.LinkIcon; linkIcon != nil {
		opts.LinkIcon = func(dest string, size float32) (markdown.InlineObject, bool) {
			defer a.bindRenderMarkdownContext(pane, th, base)()
			return linkIcon(dest, size)
		}
	}
	if resolve := base.Resolve; resolve != nil {
		opts.Resolve = func(in parser.Inline) (string, bool) {
			defer a.bindRenderMarkdownContext(pane, th, base)()
			return resolve(in)
		}
	}
	if html := base.HTML; html != nil {
		opts.HTML = func(raw string) {
			defer a.bindRenderMarkdownContext(pane, th, base)()
			html(raw)
		}
	}
	if block := base.Block; block != nil {
		opts.Block = func(d *parser.Document, i int) bool {
			defer a.bindRenderMarkdownContext(pane, th, base)()
			return block(d, i)
		}
	}
	if base.CodeLink != nil && th != nil {
		opts.CodeLink = func(code string) (string, bool) { return resolveCodeLinkAt(code, th.WorktreePath) }
	}
	if base.LoadImage != nil && th != nil {
		// LoadImage runs on mygo's background goroutine; capture WorktreePath
		// up front so it never reads UI-thread render state off-thread.
		worktree := th.WorktreePath
		opts.LoadImage = func(rawURL string) (ui.ImageSource, error) {
			return a.loadMarkdownImageAt(rawURL, worktree)
		}
	}
	return opts
}

// remoteMarkdownOptions builds Markdown options for remote host prose.
// Remote content must never inspect the local filesystem or fall back to the
// hidden local workspace's active thread/repo for file links, images, previews,
// code links, HTML details blocks, or bare #N references.
func (a *App) remoteMarkdownOptions() *markdown.Options {
	return &markdown.Options{
		Theme:      a.MarkdownOpts.Theme,
		Extensions: a.MarkdownOpts.Extensions,
		Code:       a.MarkdownOpts.Code,
		CodeBlock:  a.MarkdownOpts.CodeBlock,
		Math:       a.MarkdownOpts.Math,
		InlineMath: a.MarkdownOpts.InlineMath,
		OnLink: func(rawURL string) {
			dest := cleanMarkdownDest(rawURL)
			lower := strings.ToLower(dest)
			if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
				a.openExternalURL(dest)
			}
		},
		LinkMenu: func(m *ui.Menu, rawURL string) {
			dest := cleanMarkdownDest(rawURL)
			lower := strings.ToLower(dest)
			if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
				m.Item(a.t("link.openInBrowser")).OnClick(func() {
					a.openExternalURL(dest)
				})
				m.Item(a.t("link.copyURL")).OnClick(func() {
					a.writeClipboardText(dest)
				})
				m.Separator()
				m.EditItems()
			}
		},
	}
}

// buildMarkdownLinkMenu implements markdown.Options.LinkMenu, giving web links
// and local file links tailored right-click actions alongside standard Copy and
// Select All items.
func (a *App) buildMarkdownLinkMenu(m *ui.Menu, rawURL string) {
	a.buildMarkdownLinkMenuFrom(m, nil, a.currentRenderThread(), rawURL)
}

func (a *App) buildMarkdownLinkMenuFrom(m *ui.Menu, pane *ChatPane, th *Thread, rawURL string) {
	dest := cleanMarkdownDest(rawURL)
	if dest == "" || strings.HasPrefix(dest, "#") {
		return
	}
	lower := strings.ToLower(dest)
	worktree := ""
	if th != nil {
		worktree = th.WorktreePath
	}
	localPath, line, col := parseLocalFileRef(dest, worktree)
	isLocal := false
	textFile := false
	if localPath != "" {
		isLocal = strings.HasPrefix(lower, "file://")
		if st, err := os.Stat(localPath); err == nil && !st.IsDir() {
			isLocal = true
			textFile = st.Mode().IsRegular() &&
				!isSupportedImageExt(localPath) && !isExternalDocumentExt(localPath)
		}
	}

	if isLocal {
		openLabel := a.t("link.openFile")
		if textFile && a.canPreviewFileLink(th) {
			openLabel = a.t("link.previewInPanel")
		}
		m.Item(openLabel).OnClick(func() {
			a.openMarkdownLinkFrom(pane, th, dest)
		})
		if textFile && (line > 0 || isEditableCodeExt(localPath)) {
			m.Item(a.t("link.openInEditor")).OnClick(func() {
				a.openLocalFileInEditor(localPath, line, col)
			})
		}
		if st, err := os.Stat(localPath); err == nil && st.Mode().IsRegular() {
			savePath := localPath
			m.Item(a.t("file.saveCopy")).OnClick(func() {
				a.saveLocalFileCopy(savePath)
			})
		}
		m.Item(a.t("link.revealInFinder")).OnClick(func() {
			a.revealLocalFile(localPath)
		})
		m.Item(a.t("link.copyPath")).OnClick(func() {
			pathCopy := localPath
			if runtime.GOOS == "windows" {
				pathCopy = filepath.FromSlash(localPath)
			}
			a.writeClipboardText(pathCopy)
		})
		m.Separator()
		m.EditItems()
		return
	}

	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
		m.Item(a.t("link.openInBrowser")).OnClick(func() {
			a.openExternalURL(dest)
		})
		m.Item(a.t("link.copyURL")).OnClick(func() {
			a.writeClipboardText(dest)
		})
		m.Separator()
		m.EditItems()
	}
}

func (a *App) findKnownPRByURL(dest string) *PRBadge {
	norm := normalizeURLForCompare(dest)
	if norm == "" {
		return nil
	}
	th := a.currentRenderThread()
	if th == nil {
		return nil
	}
	for i := len(th.Messages) - 1; i >= 0; i-- {
		pr := th.Messages[i].CreatedPR
		if pr != nil && strings.TrimSpace(pr.Title) != "" && normalizeURLForCompare(pr.URL) == norm {
			return pr
		}
	}
	return nil
}

// buildMarkdownLinkPreview implements markdown.Options.Preview so hovering a
// local file:// link shows a clean decoded path + line anchor (instead of a
// percent-encoded file:// URI) and hovering a known CreatedPR link shows the
// PR title above the full URL. Other URLs return nil to use MyGo's native tip.
func (a *App) buildMarkdownLinkPreview(rawURL string) func(tip ui.Element) {
	dest := cleanMarkdownDest(rawURL)
	if dest == "" || strings.HasPrefix(dest, "#") {
		return nil
	}
	lower := strings.ToLower(dest)
	worktree := a.currentRenderWorktreePath()
	localPath, line, col := parseLocalFileRef(dest, worktree)
	isLocal := false
	if localPath != "" {
		if strings.HasPrefix(lower, "file://") {
			isLocal = true
		} else if st := cachedLocalStat(localPath); st.exists && !st.isDir {
			isLocal = true
		}
	}

	if isLocal {
		displayPath := shortenLocalDisplayPath(localPath, worktree)
		if displayPath == "" {
			displayPath = filepath.ToSlash(localPath)
		}
		anchor := ""
		if u, err := url.Parse(dest); err == nil && reGitHubLineFrag.MatchString(u.Fragment) {
			anchor = "#" + u.Fragment
		} else if line > 0 {
			if col > 0 {
				anchor = fmt.Sprintf(":%d:%d", line, col)
			} else {
				anchor = fmt.Sprintf("#L%d", line)
			}
		}
		ic := icons.file
		if isEditableCodeExt(localPath) {
			ic = icons.fileCode
		}
		label := displayPath + anchor
		return func(tip ui.Element) {
			pal := a.tooltipPalette()
			tip.Style(components.TooltipSurface(pal), style.Padding(6, 10))
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Icon(ic).Style(style.FontSize(12), style.TextColor(pal.TextSecondary), style.NoShrink(true))
				ui.Text(label).Style(style.Font(pal.EffectiveMonoFont()), style.FontSize(11), style.TextColor(pal.Text))
			})
		}
	}

	if pr := a.findKnownPRByURL(dest); pr != nil {
		ic := a.linkIconSVG(dest)
		title := pr.Title
		return func(tip ui.Element) {
			pal := a.tooltipPalette()
			tip.Style(components.TooltipSurface(pal), style.Padding(7, 10), style.MaxWidth(360))
			ui.Column().Style(style.Gap(3)).Children(func() {
				ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
					if ic != nil {
						ui.Icon(ic).Style(style.FontSize(12), style.TextColor(pal.Text), style.NoShrink(true))
					}
					ui.Text(title).Style(style.FontSize(12), style.FontWeight(components.WeightMedium), style.TextColor(pal.Text))
				})
				ui.Text(dest).Style(style.Font(components.MonoFont), style.FontSize(10.5), style.TextColor(pal.TextMuted))
			})
		}
	}
	return nil
}

// tooltipPalette returns the adaptive palette with current user fonts without
// re-applying window themes, zoom, or rebuilding Markdown theme structs.
func (a *App) tooltipPalette() components.Palette {
	pal := components.AdaptivePalette()
	pal.UIFont = a.EffectiveUIFont()
	pal.MonoFont = a.EffectiveMonoFont()
	return pal
}
