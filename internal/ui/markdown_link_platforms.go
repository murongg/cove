package coveui

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"
)

type platformWebLink struct {
	short string
	icon  *ui.SVG
}

var (
	reFeishuDocToken     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{5,127}$`)
	reLinearIssueKey     = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,9}-[1-9][0-9]*$`)
	reLinearHexSuffix    = regexp.MustCompile(`-[0-9a-fA-F]{12}$`)
	reJiraIssueKey       = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{1,15}-[1-9][0-9]*$`)
	reNotionPageSlug     = regexp.MustCompile(`^(?:(.+)-)?([0-9a-fA-F]{32})$`)
	reFigmaFileKey       = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)
	reFigmaNodeID        = regexp.MustCompile(`^[0-9]+[:-][0-9]+$`)
	reGoogleResourceID   = regexp.MustCompile(`^[A-Za-z0-9_-]{10,128}$`)
	reCloudDocToken      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{5,127}$`)
	reBitbucketLineFrag  = regexp.MustCompile(`^lines-[1-9][0-9]*(?::[1-9][0-9]*)?$`)
	reGiteeIssueID       = regexp.MustCompile(`^[A-Za-z0-9]{4,16}$`)
	reShortShareToken    = regexp.MustCompile(`^[A-Za-z0-9_-]{4,64}$`)
	reSlugWordSeparators = regexp.MustCompile(`[-_+]+`)
)

var feishuDocBaseHosts = []string{
	"feishu.cn",
	"larksuite.com",
	"larkoffice.com",
	"feishu.net",
}

// feishuReservedSubdomains excludes non-workspace Feishu/Lark platform hosts
// (such as open.feishu.cn developer console/docs) so only real cloud-document
// links are matched and abbreviated.
var feishuReservedSubdomains = map[string]struct{}{
	"accounts":     {},
	"api":          {},
	"applink":      {},
	"internal-api": {},
	"login":        {},
	"open":         {},
	"passport":     {},
	"sso":          {},
	"status":       {},
}

var feishuReservedTokenWords = map[string]struct{}{
	"create":    {},
	"dashboard": {},
	"download":  {},
	"export":    {},
	"folder":    {},
	"history":   {},
	"import":    {},
	"preview":   {},
	"recent":    {},
	"search":    {},
	"settings":  {},
	"shared":    {},
	"space":     {},
	"templates": {},
	"upload":    {},
}

var linearReservedTopRoutes = map[string]struct{}{
	"about":        {},
	"blog":         {},
	"build":        {},
	"careers":      {},
	"changelog":    {},
	"contact":      {},
	"customers":    {},
	"developers":   {},
	"docs":         {},
	"download":     {},
	"features":     {},
	"integrations": {},
	"login":        {},
	"method":       {},
	"mobile":       {},
	"now":          {},
	"plan":         {},
	"pricing":      {},
	"privacy":      {},
	"security":     {},
	"signup":       {},
	"switch":       {},
	"terms":        {},
}

var atlassianReservedSubdomains = map[string]struct{}{
	"admin":     {},
	"auth":      {},
	"community": {},
	"developer": {},
	"id":        {},
	"start":     {},
	"status":    {},
	"support":   {},
}

var notionReservedTopRoutes = map[string]struct{}{
	"about":        {},
	"ai":           {},
	"blog":         {},
	"calendar":     {},
	"careers":      {},
	"customers":    {},
	"desktop":      {},
	"developers":   {},
	"enterprise":   {},
	"forms":        {},
	"help":         {},
	"integrations": {},
	"login":        {},
	"mail":         {},
	"mobile":       {},
	"pricing":      {},
	"privacy":      {},
	"product":      {},
	"releases":     {},
	"security":     {},
	"signup":       {},
	"sites":        {},
	"templates":    {},
	"terms":        {},
}

var sentryReservedSubdomains = map[string]struct{}{
	"about":   {},
	"blog":    {},
	"develop": {},
	"docs":    {},
	"forum":   {},
	"help":    {},
	"status":  {},
	"try":     {},
}

var yuqueReservedSubdomains = map[string]struct{}{
	"app":       {},
	"cdn":       {},
	"developer": {},
	"help":      {},
	"open":      {},
	"status":    {},
}

var yuqueReservedTopRoutes = map[string]struct{}{
	"about":       {},
	"api":         {},
	"attachments": {},
	"dashboard":   {},
	"download":    {},
	"explore":     {},
	"go":          {},
	"help":        {},
	"login":       {},
	"org":         {},
	"pricing":     {},
	"privacy":     {},
	"r":           {},
	"register":    {},
	"search":      {},
	"security":    {},
	"settings":    {},
	"space":       {},
	"terms":       {},
}

var bitbucketReservedTopRoutes = map[string]struct{}{
	"account":    {},
	"blog":       {},
	"dashboard":  {},
	"features":   {},
	"product":    {},
	"repo":       {},
	"site":       {},
	"socialauth": {},
}

var giteeReservedTopRoutes = map[string]struct{}{
	"api":           {},
	"dashboard":     {},
	"enterprises":   {},
	"events":        {},
	"explore":       {},
	"gists":         {},
	"help":          {},
	"login":         {},
	"notifications": {},
	"organizations": {},
	"profile":       {},
	"projects":      {},
	"search":        {},
	"signup":        {},
}

var tencentDocReservedWords = map[string]struct{}{
	"create":   {},
	"desktop":  {},
	"home":     {},
	"index":    {},
	"list":     {},
	"template": {},
}

func cleanURLTitle(seg string, maxRunes int) string {
	decoded, err := url.PathUnescape(seg)
	if err != nil {
		decoded = seg
	}
	decoded = strings.TrimSpace(reSlugWordSeparators.ReplaceAllString(decoded, " "))
	if decoded == "" {
		return ""
	}
	return truncateLinkRunes(decoded, maxRunes)
}

func parseSubdomainHost(host, base string, reserved map[string]struct{}) (sub string, exact bool, ok bool) {
	host = strings.TrimPrefix(strings.ToLower(host), "www.")
	if host == base {
		return "", true, true
	}
	suffix := "." + base
	if !strings.HasSuffix(host, suffix) {
		return "", false, false
	}
	sub = strings.TrimSuffix(host, suffix)
	if sub == "" {
		return "", false, false
	}
	for _, label := range strings.Split(sub, ".") {
		if label == "" {
			return "", false, false
		}
		if _, blocked := reserved[label]; blocked {
			return "", false, false
		}
	}
	return sub, false, true
}

func pathSegments(u *url.URL) []string {
	trimmed := strings.Trim(u.Path, "/")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "/")
}

type feishuDocRef struct {
	tenant string
	kind   string
	token  string
}

func parseFeishuDocHost(host string) (tenant string, ok bool) {
	for _, base := range feishuDocBaseHosts {
		sub, exact, matched := parseSubdomainHost(host, base, feishuReservedSubdomains)
		if matched {
			if exact {
				return "", true
			}
			return sub, true
		}
	}
	return "", false
}

func isValidFeishuDocToken(token string) bool {
	if !reFeishuDocToken.MatchString(token) {
		return false
	}
	_, reserved := feishuReservedTokenWords[strings.ToLower(token)]
	return !reserved
}

func parseFeishuDocURL(rawURL string) (feishuDocRef, bool) {
	u, ok := parseWebHostURL(rawURL)
	if !ok {
		return feishuDocRef{}, false
	}
	tenant, ok := parseFeishuDocHost(u.Hostname())
	if !ok {
		return feishuDocRef{}, false
	}
	segs := pathSegments(u)
	if len(segs) < 2 {
		return feishuDocRef{}, false
	}

	var kind, token string
	switch strings.ToLower(segs[0]) {
	case "docx", "docs", "sheets", "mindnotes", "slides", "board", "file", "minutes":
		kind, token = strings.ToLower(segs[0]), segs[1]
	case "base", "bitable":
		kind, token = "base", segs[1]
	case "wiki":
		if strings.EqualFold(segs[1], "space") && len(segs) >= 3 {
			kind, token = "wiki/space", segs[2]
		} else {
			kind, token = "wiki", segs[1]
		}
	case "drive":
		if len(segs) >= 3 {
			switch strings.ToLower(segs[1]) {
			case "folder":
				kind, token = "folder", segs[2]
			case "file":
				kind, token = "file", segs[2]
			}
		}
	case "space":
		if len(segs) >= 3 {
			switch strings.ToLower(segs[1]) {
			case "doc":
				kind, token = "docs", segs[2]
			case "docx":
				kind, token = "docx", segs[2]
			case "sheet":
				kind, token = "sheets", segs[2]
			case "bitable":
				kind, token = "base", segs[2]
			case "mindnote":
				kind, token = "mindnotes", segs[2]
			case "file":
				kind, token = "file", segs[2]
			case "folder":
				kind, token = "folder", segs[2]
			}
		}
	case "share":
		if len(segs) >= 4 && strings.EqualFold(segs[1], "base") {
			switch strings.ToLower(segs[2]) {
			case "form":
				kind, token = "form", segs[3]
			case "view", "dashboard":
				kind, token = "base", segs[3]
			}
		}
	}

	if kind == "" || !isValidFeishuDocToken(token) {
		return feishuDocRef{}, false
	}
	return feishuDocRef{tenant: tenant, kind: kind, token: token}, true
}

func isFeishuDocURL(rawURL string) bool {
	_, ok := parseFeishuDocURL(rawURL)
	return ok
}

// abbreviateFeishuDocURL formats Feishu and Lark cloud document URLs (docx,
// docs, wiki, sheets, base/bitable, mindnotes, slides, board, drive files/
// folders, minutes, and base share forms/views) into compact shorthand.
func abbreviateFeishuDocURL(rawURL string) (string, bool) {
	ref, ok := parseFeishuDocURL(rawURL)
	if !ok {
		return "", false
	}
	// Keep 12 token characters (+ ellipsis) so legacy 5-char type prefixes like
	// "doxcn"/"wikcn" still leave enough unique suffix to distinguish documents.
	shortToken := truncateLinkRunes(ref.token, 13)
	if ref.tenant != "" {
		return truncateLinkRunes(ref.tenant, 24) + "/" + ref.kind + "/" + shortToken, true
	}
	return ref.kind + "/" + shortToken, true
}

func matchLinearURL(u *url.URL) (platformWebLink, bool) {
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	if host != "linear.app" {
		return platformWebLink{}, false
	}
	segs := pathSegments(u)
	if len(segs) < 3 {
		return platformWebLink{}, false
	}
	ws := segs[0]
	if ws == "" {
		return platformWebLink{}, false
	}
	if _, reserved := linearReservedTopRoutes[strings.ToLower(ws)]; reserved {
		return platformWebLink{}, false
	}
	wsLabel := truncateLinkRunes(ws, 24)

	switch strings.ToLower(segs[1]) {
	case "issue":
		if reLinearIssueKey.MatchString(segs[2]) {
			return platformWebLink{short: wsLabel + "/" + strings.ToUpper(segs[2]), icon: icons.linear}, true
		}
	case "project":
		slug := reLinearHexSuffix.ReplaceAllString(segs[2], "")
		if slug == "" {
			slug = segs[2]
		}
		return platformWebLink{short: wsLabel + "/project/" + truncateLinkRunes(slug, 28), icon: icons.linear}, true
	case "document":
		slug := reLinearHexSuffix.ReplaceAllString(segs[2], "")
		if slug == "" {
			slug = segs[2]
		}
		return platformWebLink{short: wsLabel + "/doc/" + truncateLinkRunes(slug, 28), icon: icons.linear}, true
	case "team":
		if segs[2] != "" {
			return platformWebLink{short: wsLabel + "/team/" + strings.ToUpper(truncateLinkRunes(segs[2], 16)), icon: icons.linear}, true
		}
	}
	return platformWebLink{}, false
}

func matchAtlassianURL(u *url.URL) (platformWebLink, bool) {
	tenant, exact, ok := parseSubdomainHost(u.Hostname(), "atlassian.net", atlassianReservedSubdomains)
	if !ok || exact || tenant == "" {
		return platformWebLink{}, false
	}
	segs := pathSegments(u)
	if len(segs) < 2 {
		return platformWebLink{}, false
	}
	tenantLabel := truncateLinkRunes(tenant, 24)

	switch strings.ToLower(segs[0]) {
	case "browse", "issues":
		if reJiraIssueKey.MatchString(segs[1]) {
			return platformWebLink{short: tenantLabel + "/" + strings.ToUpper(segs[1]), icon: icons.jira}, true
		}
	case "jira":
		if sel := u.Query().Get("selectedIssue"); reJiraIssueKey.MatchString(sel) {
			return platformWebLink{short: tenantLabel + "/" + strings.ToUpper(sel), icon: icons.jira}, true
		}
		// Match /jira/software/[c/]projects/<PROJ>/boards/<ID>
		for i := 1; i+3 < len(segs); i++ {
			if strings.EqualFold(segs[i], "projects") && strings.EqualFold(segs[i+2], "boards") && segs[i+1] != "" && reDigitsOnly.MatchString(segs[i+3]) {
				return platformWebLink{short: tenantLabel + "/" + strings.ToUpper(segs[i+1]) + "/board-" + segs[i+3], icon: icons.jira}, true
			}
		}
	case "wiki":
		if strings.EqualFold(segs[1], "x") && len(segs) >= 3 && reShortShareToken.MatchString(segs[2]) {
			return platformWebLink{short: tenantLabel + "/wiki/" + truncateLinkRunes(segs[2], 16), icon: icons.confluence}, true
		}
		if strings.EqualFold(segs[1], "spaces") && len(segs) >= 3 && segs[2] != "" {
			space := truncateLinkRunes(segs[2], 20)
			if len(segs) >= 5 && strings.EqualFold(segs[3], "pages") && reDigitsOnly.MatchString(segs[4]) {
				if len(segs) >= 6 {
					if title := cleanURLTitle(segs[5], 28); title != "" {
						return platformWebLink{short: tenantLabel + "/" + space + "/" + title, icon: icons.confluence}, true
					}
				}
				return platformWebLink{short: tenantLabel + "/" + space + "/page-" + segs[4], icon: icons.confluence}, true
			}
			if len(segs) >= 8 && strings.EqualFold(segs[3], "blog") && reDigitsOnly.MatchString(segs[7]) {
				if len(segs) >= 9 {
					if title := cleanURLTitle(segs[8], 28); title != "" {
						return platformWebLink{short: tenantLabel + "/" + space + "/" + title, icon: icons.confluence}, true
					}
				}
				return platformWebLink{short: tenantLabel + "/" + space + "/blog-" + segs[7], icon: icons.confluence}, true
			}
			if len(segs) == 3 || (len(segs) == 4 && strings.EqualFold(segs[3], "overview")) {
				return platformWebLink{short: tenantLabel + "/" + space, icon: icons.confluence}, true
			}
		}
	}
	return platformWebLink{}, false
}

func matchNotionURL(u *url.URL) (platformWebLink, bool) {
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	var tenant string
	switch {
	case host == "notion.so":
	default:
		sub, exact, ok := parseSubdomainHost(host, "notion.site", map[string]struct{}{
			"api": {}, "developers": {}, "status": {},
		})
		if !ok || exact || sub == "" {
			return platformWebLink{}, false
		}
		tenant = sub
	}

	segs := pathSegments(u)
	if len(segs) == 0 {
		return platformWebLink{}, false
	}
	if tenant == "" {
		if _, reserved := notionReservedTopRoutes[strings.ToLower(segs[0])]; reserved {
			return platformWebLink{}, false
		}
	}

	last := segs[len(segs)-1]
	m := reNotionPageSlug.FindStringSubmatch(last)
	if len(m) != 3 {
		return platformWebLink{}, false
	}
	titlePart, hexID := m[1], m[2]

	label := truncateLinkRunes(hexID, 13)
	if titlePart != "" {
		if cleaned := cleanURLTitle(titlePart, 32); cleaned != "" {
			label = cleaned
		}
	}

	prefix := "notion"
	if tenant != "" {
		prefix = truncateLinkRunes(tenant, 24)
	} else if len(segs) >= 2 && segs[0] != "" {
		prefix = truncateLinkRunes(segs[0], 24)
	}
	return platformWebLink{short: prefix + "/" + label, icon: icons.notion}, true
}

func matchFigmaURL(u *url.URL) (platformWebLink, bool) {
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	if host != "figma.com" {
		return platformWebLink{}, false
	}
	segs := pathSegments(u)
	if len(segs) < 2 {
		return platformWebLink{}, false
	}
	kind := strings.ToLower(segs[0])
	switch kind {
	case "design", "file", "board", "proto", "slides", "deck", "make":
	default:
		return platformWebLink{}, false
	}
	key := segs[1]
	if !reFigmaFileKey.MatchString(key) {
		return platformWebLink{}, false
	}

	label := truncateLinkRunes(key, 13)
	if len(segs) >= 3 {
		if title := cleanURLTitle(segs[2], 28); title != "" {
			label = title
		}
	}
	short := kind + "/" + label
	if nodeID := strings.TrimSpace(u.Query().Get("node-id")); reFigmaNodeID.MatchString(nodeID) {
		short += "#" + strings.ReplaceAll(nodeID, "-", ":")
	}
	return platformWebLink{short: short, icon: icons.figma}, true
}

func matchSentryURL(u *url.URL) (platformWebLink, bool) {
	org, exact, ok := parseSubdomainHost(u.Hostname(), "sentry.io", sentryReservedSubdomains)
	if !ok {
		return platformWebLink{}, false
	}
	segs := pathSegments(u)
	if exact {
		if len(segs) < 4 || !strings.EqualFold(segs[0], "organizations") || segs[1] == "" {
			return platformWebLink{}, false
		}
		org = segs[1]
		segs = segs[2:]
	}
	if org == "" || len(segs) < 2 {
		return platformWebLink{}, false
	}
	orgLabel := truncateLinkRunes(org, 24)

	switch strings.ToLower(segs[0]) {
	case "issues":
		if reDigitsOnly.MatchString(segs[1]) {
			return platformWebLink{short: orgLabel + "/issues/" + segs[1], icon: icons.sentry}, true
		}
	case "projects":
		if segs[1] != "" {
			return platformWebLink{short: orgLabel + "/" + truncateLinkRunes(segs[1], 24), icon: icons.sentry}, true
		}
	case "alerts":
		if len(segs) >= 4 && strings.EqualFold(segs[1], "rules") && reDigitsOnly.MatchString(segs[3]) {
			return platformWebLink{short: orgLabel + "/alerts/" + segs[3], icon: icons.sentry}, true
		}
	}
	return platformWebLink{}, false
}

// stripGoogleAccountPrefix skips optional Google multi-account ("/u/1") or
// Workspace domain ("/a/example.com") path segments.
func stripGoogleAccountPrefix(segs []string) []string {
	if len(segs) >= 2 && (segs[0] == "u" && reDigitsOnly.MatchString(segs[1]) || segs[0] == "u" && segs[1] == "0" || segs[0] == "a" && segs[1] != "") {
		return segs[2:]
	}
	return segs
}

func matchGoogleWorkspaceURL(u *url.URL) (platformWebLink, bool) {
	host := strings.ToLower(u.Hostname())
	segs := pathSegments(u)
	if len(segs) == 0 {
		return platformWebLink{}, false
	}

	switch host {
	case "docs.google.com":
		var kind string
		switch strings.ToLower(segs[0]) {
		case "document":
			kind = "docs"
		case "spreadsheets":
			kind = "sheets"
		case "presentation":
			kind = "slides"
		case "forms":
			kind = "forms"
		case "drawings":
			kind = "drawings"
		default:
			return platformWebLink{}, false
		}
		rest := stripGoogleAccountPrefix(segs[1:])
		var id string
		if len(rest) >= 3 && rest[0] == "d" && rest[1] == "e" && kind == "forms" {
			id = rest[2]
		} else if len(rest) >= 2 && rest[0] == "d" {
			id = rest[1]
		}
		if !reGoogleResourceID.MatchString(id) {
			return platformWebLink{}, false
		}
		return platformWebLink{short: kind + "/" + truncateLinkRunes(id, 13), icon: icons.google}, true

	case "drive.google.com":
		if strings.EqualFold(segs[0], "open") {
			if id := u.Query().Get("id"); reGoogleResourceID.MatchString(id) {
				return platformWebLink{short: "drive/" + truncateLinkRunes(id, 13), icon: icons.google}, true
			}
			return platformWebLink{}, false
		}
		if strings.EqualFold(segs[0], "file") {
			rest := stripGoogleAccountPrefix(segs[1:])
			if len(rest) >= 2 && rest[0] == "d" && reGoogleResourceID.MatchString(rest[1]) {
				return platformWebLink{short: "drive/" + truncateLinkRunes(rest[1], 13), icon: icons.google}, true
			}
		}
		if strings.EqualFold(segs[0], "drive") {
			rest := stripGoogleAccountPrefix(segs[1:])
			if len(rest) >= 2 && strings.EqualFold(rest[0], "folders") && reGoogleResourceID.MatchString(rest[1]) {
				return platformWebLink{short: "drive/folder/" + truncateLinkRunes(rest[1], 13), icon: icons.google}, true
			}
		}
	}
	return platformWebLink{}, false
}

func matchYuqueURL(u *url.URL) (platformWebLink, bool) {
	org, exact, ok := parseSubdomainHost(u.Hostname(), "yuque.com", yuqueReservedSubdomains)
	if !ok {
		return platformWebLink{}, false
	}
	segs := pathSegments(u)
	if len(segs) < 2 {
		return platformWebLink{}, false
	}
	if strings.EqualFold(segs[0], "go") && len(segs) >= 3 && strings.EqualFold(segs[1], "doc") && reDigitsOnly.MatchString(segs[2]) {
		return platformWebLink{short: "yuque/doc/" + segs[2], icon: icons.yuque}, true
	}
	if exact {
		if _, reserved := yuqueReservedTopRoutes[strings.ToLower(segs[0])]; reserved {
			return platformWebLink{}, false
		}
	}
	ns, book := segs[0], segs[1]
	if ns == "" || book == "" {
		return platformWebLink{}, false
	}
	prefix := ns + "/" + book
	if !exact && org != "" && !strings.EqualFold(org, ns) {
		prefix = truncateLinkRunes(org, 20) + "/" + prefix
	}
	if len(segs) >= 3 && segs[2] != "" {
		return platformWebLink{short: prefix + "/" + truncateLinkRunes(segs[2], 24), icon: icons.yuque}, true
	}
	return platformWebLink{short: prefix, icon: icons.yuque}, true
}

func matchTencentDocsURL(u *url.URL) (platformWebLink, bool) {
	host := strings.ToLower(u.Hostname())
	if host != "docs.qq.com" {
		return platformWebLink{}, false
	}
	segs := pathSegments(u)
	if len(segs) < 2 {
		return platformWebLink{}, false
	}
	var kind, id string
	switch strings.ToLower(segs[0]) {
	case "doc", "sheet", "slide", "mind", "flowchart", "board", "pdf", "aio", "smartsheet":
		kind, id = strings.ToLower(segs[0]), segs[1]
	case "form":
		if len(segs) >= 3 && (strings.EqualFold(segs[1], "page") || strings.EqualFold(segs[1], "edit")) {
			kind, id = "form", segs[2]
		}
	}
	if kind == "" || !reCloudDocToken.MatchString(id) {
		return platformWebLink{}, false
	}
	if _, reserved := tencentDocReservedWords[strings.ToLower(id)]; reserved {
		return platformWebLink{}, false
	}
	return platformWebLink{short: "docs.qq/" + kind + "/" + truncateLinkRunes(id, 13), icon: icons.fileText}, true
}

func matchDingTalkDocsURL(u *url.URL) (platformWebLink, bool) {
	host := strings.ToLower(u.Hostname())
	if host != "alidocs.dingtalk.com" && host != "docs.dingtalk.com" {
		return platformWebLink{}, false
	}
	segs := pathSegments(u)
	if len(segs) < 3 || !strings.EqualFold(segs[0], "i") {
		return platformWebLink{}, false
	}
	var prefix, id string
	switch strings.ToLower(segs[1]) {
	case "nodes", "p":
		prefix, id = "dingtalk", segs[2]
	case "spaces":
		prefix, id = "dingtalk/space", segs[2]
	case "desktop":
		if len(segs) >= 4 && strings.EqualFold(segs[2], "folders") {
			prefix, id = "dingtalk/folder", segs[3]
		}
	}
	if prefix == "" || !reCloudDocToken.MatchString(id) {
		return platformWebLink{}, false
	}
	return platformWebLink{short: prefix + "/" + truncateLinkRunes(id, 13), icon: icons.dingtalk}, true
}

func matchBitbucketURL(u *url.URL) (platformWebLink, bool) {
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	if host != "bitbucket.org" {
		return platformWebLink{}, false
	}
	segs := pathSegments(u)
	if len(segs) < 2 || segs[0] == "" || segs[1] == "" {
		return platformWebLink{}, false
	}
	if _, reserved := bitbucketReservedTopRoutes[strings.ToLower(segs[0])]; reserved {
		return platformWebLink{}, false
	}
	repoRef := segs[0] + "/" + segs[1]
	if len(segs) == 2 {
		return platformWebLink{short: repoRef, icon: icons.bitbucket}, true
	}
	switch strings.ToLower(segs[2]) {
	case "pull-requests", "issues":
		if len(segs) >= 4 && reDigitsOnly.MatchString(segs[3]) {
			return platformWebLink{short: repoRef + "#" + segs[3], icon: icons.bitbucket}, true
		}
	case "commits":
		if len(segs) >= 4 && reGitHubHexSHA.MatchString(segs[3]) {
			return platformWebLink{short: repoRef + "@" + strings.ToLower(segs[3][:7]), icon: icons.bitbucket}, true
		}
	case "src":
		if len(segs) >= 5 {
			shortPath := elidePathSegments(segs[4:], 2)
			frag := ""
			if reBitbucketLineFrag.MatchString(u.Fragment) {
				frag = "#" + u.Fragment
			}
			return platformWebLink{short: repoRef + "/" + shortPath + frag, icon: icons.bitbucket}, true
		}
	}
	return platformWebLink{}, false
}

func matchGiteeURL(u *url.URL) (platformWebLink, bool) {
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	if host != "gitee.com" {
		return platformWebLink{}, false
	}
	segs := pathSegments(u)
	if len(segs) < 2 || segs[0] == "" || segs[1] == "" {
		return platformWebLink{}, false
	}
	if _, reserved := giteeReservedTopRoutes[strings.ToLower(segs[0])]; reserved {
		return platformWebLink{}, false
	}
	repoRef := segs[0] + "/" + segs[1]
	if len(segs) == 2 {
		return platformWebLink{short: repoRef, icon: icons.gitee}, true
	}
	switch strings.ToLower(segs[2]) {
	case "pulls":
		if len(segs) >= 4 && reDigitsOnly.MatchString(segs[3]) {
			return platformWebLink{short: repoRef + "!" + segs[3], icon: icons.gitee}, true
		}
	case "issues":
		if len(segs) >= 4 && reGiteeIssueID.MatchString(segs[3]) {
			return platformWebLink{short: repoRef + "#" + segs[3], icon: icons.gitee}, true
		}
	case "commit":
		if len(segs) >= 4 && reGitHubHexSHA.MatchString(segs[3]) {
			return platformWebLink{short: repoRef + "@" + strings.ToLower(segs[3][:7]), icon: icons.gitee}, true
		}
	case "releases":
		if len(segs) >= 5 && segs[3] == "tag" {
			if tag := strings.Join(segs[4:], "/"); tag != "" {
				return platformWebLink{short: repoRef + "@" + truncateLinkRunes(tag, 32), icon: icons.gitee}, true
			}
		}
	case "blob", "tree":
		if len(segs) >= 5 {
			shortPath := elidePathSegments(segs[4:], 2)
			frag := ""
			if reGitHubLineFrag.MatchString(u.Fragment) {
				frag = "#" + u.Fragment
			}
			return platformWebLink{short: repoRef + "/" + shortPath + frag, icon: icons.gitee}, true
		}
	}
	return platformWebLink{}, false
}

// matchPlatformWebURL recognizes well-known engineering, issue-tracking,
// design, and cloud-document platforms beyond GitHub and GitLab, returning
// their compact display label and monochrome inline icon.
func matchPlatformWebURL(rawURL string) (platformWebLink, bool) {
	if short, ok := abbreviateFeishuDocURL(rawURL); ok {
		return platformWebLink{short: short, icon: icons.feishu}, true
	}
	u, ok := parseWebHostURL(rawURL)
	if !ok {
		return platformWebLink{}, false
	}
	for _, fn := range []func(*url.URL) (platformWebLink, bool){
		matchLinearURL,
		matchAtlassianURL,
		matchNotionURL,
		matchFigmaURL,
		matchSentryURL,
		matchGoogleWorkspaceURL,
		matchYuqueURL,
		matchTencentDocsURL,
		matchDingTalkDocsURL,
		matchBitbucketURL,
		matchGiteeURL,
	} {
		if m, ok := fn(u); ok {
			return m, true
		}
	}
	return platformWebLink{}, false
}

func abbreviatePlatformWebURL(rawURL string) (string, bool) {
	m, ok := matchPlatformWebURL(rawURL)
	if !ok {
		return "", false
	}
	return m.short, true
}
