package agent

import (
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui/markdown/parser"
)

// Quoted attribute values can contain braces, escaped quotes and Markdown.
var assistantMarker = regexp.MustCompile(`:{1,3}(codex-file-citation|codex-followup|code-comment|git-stage|git-commit|git-create-branch|git-push|git-create-pr)` +
	`(?:\[([^\r\n]+?)\])?\{((?:[^{}"'\r\n]|"(?:[^"\\\r\n]|\\.)*"|'(?:[^'\\\r\n]|\\.)*')*)\}` +
	`|(?s:<oai-mem-citation>.*?</oai-mem-citation>)`)

// AssistantMarkdown projects assistant prose without changing saved text or tool offsets.
// Clients without a composer render follow-up labels without the hidden prompt.
func AssistantMarkdown(src string, followup func(label, prompt string) string) string {
	if !strings.Contains(src, ":codex-") && !strings.Contains(src, ":git-") && !strings.Contains(src, ":code-comment{") && !strings.Contains(src, "<oai-mem-citation>") {
		return src
	}
	matches := assistantMarker.FindAllStringSubmatchIndex(src, -1)
	if len(matches) == 0 {
		return src
	}
	// Mask directive internals at the same byte offsets so a path or prompt
	// cannot change the surrounding Markdown (especially links and code).
	masked := []byte(src)
	for _, m := range matches {
		for i := m[0]; i < m[1]; i++ {
			masked[i] = 'x'
		}
	}
	doc := parser.Parse(string(masked))
	var out strings.Builder
	pos := 0
	for i := 1; i < doc.Len() && len(matches) > 0; i++ {
		nodes := doc.Inlines(i)
		for j := 0; j < len(nodes); j++ {
			n := nodes[j]
			if n.Kind == parser.Link || n.Kind == parser.Image {
				j = max(j, n.Next-1)
				continue
			}
			if n.Kind != parser.Text {
				continue
			}
			for len(matches) > 0 && matches[0][0] < n.End {
				m := matches[0]
				matches = matches[1:]
				start, end := m[0], m[1]
				if start < n.Start || end > n.End || start > 0 && (src[start-1] == '\\' || src[start-1] == ':' || src[start-1] == '!') {
					continue
				}
				// Only complete memory citations have no directive name. Omit their
				// metadata from display, but keep unknown or malformed directives literal.
				replacement := ""
				if m[2] >= 0 {
					replacement = renderMarker(src, m, followup)
					if replacement == "" {
						continue
					}
				}
				out.WriteString(src[pos:start])
				out.WriteString(replacement)
				pos = end
			}
		}
	}
	if pos == 0 {
		return src
	}
	out.WriteString(src[pos:])
	return out.String()
}

var escapeLabel = strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`, "`", "\\`", "*", `\*`, "<", `\<`, ">", `\>`, "\r", " ", "\n", " ")

func renderMarker(src string, m []int, followup func(string, string) string) string {
	name := src[m[2]:m[3]]
	if (m[4] >= 0) != (name == "codex-followup") {
		return ""
	}
	a, ok := parseDirectiveAttrs(src[m[6]:m[7]])
	if !ok {
		return ""
	}
	switch name {
	case "codex-file-citation":
		return resourceMarkdown(resourceURL(a["path"], true), "")
	case "codex-followup":
		label := src[m[4]:m[5]]
		if strings.TrimSpace(label) == "" || strings.TrimSpace(a["prompt"]) == "" {
			return ""
		}
		if followup != nil {
			return followup(label, a["prompt"])
		}
		return label
	case "code-comment":
		u := resourceURL(a["file"], true)
		title := strings.TrimSpace(a["title"])
		if u == nil || title == "" || strings.TrimSpace(a["body"]) == "" {
			return ""
		}
		if priority := a["priority"]; len(priority) == 1 && strings.Contains("0123", priority) && !strings.HasPrefix(title, "[P") {
			title = "[P" + priority + "] " + title
		}
		label := path.Base(u.Path)
		if start, err := strconv.Atoi(a["start"]); err == nil && start > 0 {
			line := strconv.Itoa(start)
			label += ":" + line
			u.Fragment = "L" + line
			if end, err := strconv.Atoi(a["end"]); err == nil && end > start {
				label += "-" + strconv.Itoa(end)
				u.Fragment += "-L" + strconv.Itoa(end)
			}
		}
		return "> **" + escapeLabel.Replace(title) + "** " + resourceMarkdown(u, label) + " — " + escapeLabel.Replace(a["body"])
	default:
		// Git receipts are display-only. Never run a command from assistant prose.
		if a["cwd"] == "" || (name != "git-stage" && name != "git-commit" && a["branch"] == "") {
			return ""
		}
		text := "`" + name + "`"
		if branch := a["branch"]; branch != "" {
			text += " " + escapeLabel.Replace(branch)
		}
		if name == "git-create-pr" && a["url"] != "" {
			u := resourceURL(a["url"], false)
			if u == nil || u.Scheme == "file" {
				return ""
			}
			text += " " + resourceMarkdown(u, "")
		}
		return text
	}
}

// Bare paths in citations are literal filenames. ACP resource links must be URIs.
func resourceURL(raw string, allowPath bool) *url.URL {
	if strings.TrimSpace(raw) == "" || strings.ContainsAny(raw, "\x00\r\n") {
		return nil
	}
	first, _, _ := strings.Cut(raw, "/")
	if allowPath && (filepath.IsAbs(raw) || !strings.Contains(first, ":")) {
		p := filepath.ToSlash(raw)
		u := &url.URL{Path: p}
		if filepath.IsAbs(raw) {
			u.Scheme = "file"
			if !strings.HasPrefix(p, "/") {
				u.Path = "/" + p
			}
		}
		return u
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil {
		return nil
	}
	switch u.Scheme {
	case "http", "https":
		if u.Hostname() != "" {
			return u
		}
	case "file":
		if strings.HasPrefix(u.Path, "/") && (u.Host == "" || strings.EqualFold(u.Host, "localhost")) {
			return u
		}
	}
	return nil
}

var escapeDest = strings.NewReplacer("(", "%28", ")", "%29", "<", "%3C", ">", "%3E", " ", "%20", "\\", "%5C")

func resourceMarkdown(u *url.URL, label string) string {
	if u == nil {
		return ""
	}
	if u.Scheme == "http" || u.Scheme == "https" {
		label = u.Host
	} else if label == "" {
		label = path.Base(u.Path)
	}
	return "[" + escapeLabel.Replace(label) + "](" + escapeDest.Replace(u.String()) + ")"
}
