package coveui

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

var (
	reDigitsOnly     = regexp.MustCompile(`^[1-9][0-9]*$`)
	reGitHubHexSHA   = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)
	reGitHubLineFrag = regexp.MustCompile(`^L[1-9][0-9]*(?:-L[1-9][0-9]*)?$`)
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

func parseGitHubURL(rawURL string) (*url.URL, bool) {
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
	if host != "github.com" && host != "www.github.com" {
		return nil, false
	}
	return u, true
}

func isGitHubURL(rawURL string) bool {
	_, ok := parseGitHubURL(rawURL)
	return ok
}

// abbreviateGitHubURL formats common GitHub resource URLs (PRs, issues,
// discussions, commits, releases, compares, actions runs, blobs/trees, and
// repository roots) into compact shorthand while leaving unknown or platform
// pages unshortened.
func abbreviateGitHubURL(rawURL string) (string, bool) {
	u, ok := parseGitHubURL(rawURL)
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
			pathSegs := segs[4:]
			var shortPath string
			if len(pathSegs) > 2 {
				shortPath = "…/" + pathSegs[len(pathSegs)-2] + "/" + pathSegs[len(pathSegs)-1]
			} else {
				shortPath = strings.Join(pathSegs, "/")
			}
			frag := ""
			if reGitHubLineFrag.MatchString(u.Fragment) {
				frag = "#" + u.Fragment
			}
			return repoRef + "/" + shortPath + frag, true
		}
	}
	return "", false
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

// formatMarkdownGitHubLinks rewrites bare GitHub URLs (and redundant links
// whose label repeats the raw URL) into compact Markdown links like
// [owner/repo#25](https://github.com/owner/repo/pull/25) for display.
// Parsing with mygo's Markdown parser guarantees code blocks, inline code,
// custom link labels, and surrounding CJK punctuation stay untouched.
func formatMarkdownGitHubLinks(src string) string {
	return formatMarkdownGitHubLinksOpts(src, false)
}

func formatMarkdownGitHubLinksOpts(src string, streaming bool) string {
	if !strings.Contains(strings.ToLower(src), "github.com/") {
		return src
	}

	doc := parser.New(parser.Default)
	doc.Set(src)

	var reps []mdReplacement
	for bi := 1; bi < doc.Len(); bi++ {
		in := doc.Inlines(bi)
		if len(in) == 0 {
			continue
		}
		for k := 0; k < len(in); k++ {
			if in[k].Kind != parser.Link {
				continue
			}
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
			short, ok := abbreviateGitHubURL(n.Dest)
			if !ok {
				continue
			}
			reps = append(reps, mdReplacement{
				start: n.Start,
				end:   n.End,
				text:  formatMarkdownLink(short, n.Dest),
			})
		}
	}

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

// markdownLinkIcon implements markdown.Options.LinkIcon so GitHub links show
// a crisp inline Octocat icon aligned to the text baseline. Because the icon
// lives inside the link via mygo's InlineObject, clicking it opens the URL,
// line wrapping keeps it attached to the link label, and copying omits it.
func (a *App) markdownLinkIcon(dest string, size float32) (markdown.InlineObject, bool) {
	if !isGitHubURL(dest) || icons.github == nil {
		return markdown.InlineObject{}, false
	}
	iconSize := size * 0.96
	gap := max(float32(3.5), size*0.28)
	return markdown.InlineObject{
		Width:  iconSize + gap,
		Height: iconSize * 0.80,
		Depth:  iconSize * 0.20,
		Draw: func(p *ui.Painter, r ui.Rect) {
			// Resolve color dynamically from the active Painter theme so
			// Light/Dark switches repaint immediately without stale captures.
			fg := p.Theme().Accent
			if fg.A == 0 {
				fg = p.Theme().Text
			}
			p.Icon(icons.github, ui.Rect{X: r.X, Y: r.Y, W: iconSize, H: iconSize}, fg)
		},
	}, true
}
