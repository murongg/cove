package coveui

import (
	"context"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"

	"cove/internal/agent"
	"cove/internal/bots"
	"cove/internal/components"
	"cove/internal/git"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type mentionOption struct {
	group, name, hint, insert string
	icon                      *ui.SVG
	top                       float32
}

// Each mounted editor owns its selection and asynchronous results, including in split panes.
type mentionMenu struct {
	area               *ui.TextAreaElement
	draft              *ui.Signal[string]
	body               *ui.Signal[string]
	view               *ui.Memo[*mentionText]
	selected, revision *ui.Signal[int]
	scroll             *ui.ScrollState
	text               string
	end                int
	dismissed          bool
	options            []mentionOption
	apply              func(mentionOption)
	catalog            *mentionCatalog
}

type mentionCatalog struct {
	root                         string
	cli                          agent.CLIStatus
	tools                        []agent.CodexMention
	paths                        []string
	query                        string
	matches                      []string
	loading, indexing, searching bool
}

func newMentionMenu(draft *ui.Signal[string]) *mentionMenu {
	return &mentionMenu{draft: draft, selected: ui.NewSignal(0), revision: ui.NewSignal(0), scroll: ui.NewScrollState()}
}

func (m *mentionMenu) refresh() { m.revision.Set(m.revision.Peek() + 1) }

func (m *mentionMenu) load(a *App, root string, cli agent.CLIStatus, query string) *mentionCatalog {
	c := m.catalog
	if c == nil || c.root != root || c.cli != cli {
		c = &mentionCatalog{root: root, cli: cli}
		m.catalog = c
		if cli.Installed && cli.Path != "" {
			c.loading = true
			go func() {
				ctx, cancel := context.WithTimeout(a.lifecycleContext(), 10*time.Second)
				defer cancel()
				items, _ := agent.FetchCodexMentions(ctx, cli, root)
				a.postOnUI(func() {
					if m.catalog == c && m.area.Valid() {
						c.tools = items
						c.loading = false
						m.refresh()
					}
				})
			}()
		}
	}
	if query == "" || root == "" {
		return c
	}
	if !c.indexing && c.paths == nil {
		c.indexing = true
		go func() {
			ctx, cancel := context.WithTimeout(a.lifecycleContext(), 5*time.Second)
			defer cancel()
			paths, _ := git.WorkspacePaths(ctx, root)
			entries := mentionPaths(paths)
			a.postOnUI(func() {
				if m.catalog == c && m.area.Valid() {
					c.paths = entries
					c.indexing = false
					m.refresh()
				}
			})
		}()
	} else if c.paths != nil && query != c.query {
		// A large repository can require scanning every path on a single keystroke.
		c.query, c.matches, c.searching = query, nil, true
		paths := c.paths
		go func() {
			matches := matchingPaths(paths, strings.TrimPrefix(query, "./"))
			a.postOnUI(func() {
				if m.catalog == c && c.query == query && m.area.Valid() {
					c.matches, c.searching = matches, false
					m.refresh()
				}
			})
		}()
	}
	return c
}

func mentionPaths(paths []string) []string {
	out := make([]string, 0, len(paths))
	seen := map[string]bool{}
	for _, p := range paths {
		if strings.ContainsAny(p, "\n\r\t") {
			continue
		}
		for dir := path.Dir(p); dir != "." && dir != "/" && !seen[dir+"/"]; dir = path.Dir(dir) {
			seen[dir+"/"] = true
			out = append(out, dir+"/")
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

func matchingPaths(paths []string, query string) []string {
	const limit = 50
	var direct, fuzzy []string
	for _, p := range paths {
		name := strings.ToLower(p)
		if strings.Contains(name, query) {
			direct = append(direct, p)
			if len(direct) == limit {
				return direct
			}
		} else if len(fuzzy) < limit && mentionMatches(name, query) {
			fuzzy = append(fuzzy, p)
		}
	}
	return append(direct, fuzzy[:min(len(fuzzy), limit-len(direct))]...)
}

func mentionMatches(name, query string) bool {
	for _, r := range query {
		_, rest, ok := strings.Cut(name, string(r))
		if !ok {
			return false
		}
		name = rest
	}
	return true
}

func (a *App) mentionOptions(t *Thread, provider Provider, c *mentionCatalog, query string, commands bool) []mentionOption {
	var out []mentionOption
	seen := map[string]bool{}
	add := func(group, name, hint, insert string, icon *ui.SVG) {
		if seen[insert] || !strings.Contains(strings.ToLower(name+" "+hint+" "+insert), query) {
			return
		}
		seen[insert] = true
		out = append(out, mentionOption{group: group, name: name, hint: hint, insert: insert, icon: icon})
	}
	if c.root != "" && query == "" {
		add("bots.add", a.t("mention.files"), "", "@./", icons.folder)
	}
	add("bots.add", a.t("chat.attachFiles"), "", "", icons.paperclip)
	if t != nil && a.threadHasGitDiffs(t) {
		add("bots.add", "@git-diff", a.t("diff.changes"), "@git-diff", icons.branch)
	}
	if commands {
		if (t == nil && provider == ProviderCodex) || (t != nil && t.supportsGoal()) {
			add("bots.add", a.t("goal.mode"), a.t("goal.description"), goalPrefix(provider, t), icons.goal)
		}
		add("bots.add", a.t("handoff.review"), a.t("chat.slashReviewDesc"), "/review", icons.fileDiff)
	}
	for _, item := range c.tools {
		if !strings.HasPrefix(item.Insert, "/") {
			add("mention.plugins", item.Name, item.Description, item.Insert, icons.puzzle)
		}
	}
	if commands {
		if t != nil {
			for _, cmd := range t.AvailableCommands {
				if cmd.Name == "plan" {
					add("mention.skills", a.t("perm.cli.plan"), cmd.Description, "/plan", icons.listChecks)
				} else if name, ok := strings.CutPrefix(cmd.Name, "skill:"); ok {
					add("mention.skills", name, cmd.Description, "/"+cmd.Name, icons.sparkles)
				}
			}
		}
		for _, item := range c.tools {
			if strings.HasPrefix(item.Insert, "/") {
				add("mention.skills", item.Name, item.Description, item.Insert, icons.sparkles)
			}
		}
	}
	if t != nil && commands {
		for _, cmd := range t.AvailableCommands {
			if cmd.Name == "plan" || strings.HasPrefix(cmd.Name, "skill:") || agent.IsGoalCommand(agent.Provider(provider), "/"+cmd.Name) {
				continue
			}
			add("chat.slashCommands", "/"+cmd.Name, cmd.Description, "/"+cmd.Name, icons.terminal)
		}
	}
	if query != "" {
		for _, p := range c.matches {
			icon := icons.file
			if strings.HasSuffix(p, "/") {
				icon = icons.folder
			} else if isEditableCodeExt(p) {
				icon = icons.fileCode
			}
			ref := p
			if strings.ContainsAny(ref, " \"\\") {
				ref = strconv.Quote(ref)
			}
			dir, _ := path.Split(strings.TrimSuffix(p, "/"))
			out = append(out, mentionOption{group: "mention.files", name: path.Base(p), hint: dir, insert: "@" + ref, icon: icon})
		}
	}
	return out
}

func (m *mentionMenu) handle(k ui.TextKey) bool {
	if k.Mods == 0 && (k.Key == ui.KeyBackspace || k.Key == ui.KeyDelete) && !m.area.Composing() {
		start, end := m.area.TextSelection()
		for _, s := range m.view.Peek().spans {
			if start == end && (k.Key == ui.KeyBackspace && end == s.end || k.Key == ui.KeyDelete && start == s.start) {
				m.area.ReplaceText(s.start, s.end, "")
				return true
			}
		}
	}
	if m.apply == nil || k.Mods != 0 || m.area.Composing() {
		return false
	}
	start, end := m.area.TextSelection()
	if start != end || end != m.end || k.Key == ui.KeyEscape || k.Key == ui.KeyLeft || k.Key == ui.KeyRight {
		m.dismissed = true
		m.refresh()
		return k.Key == ui.KeyEscape
	}
	n := len(m.options)
	if n == 0 {
		return k.Key == ui.KeyEnter && m.catalog.busy()
	}
	i := m.selected.Peek()
	switch k.Key {
	case ui.KeyUp:
		i = (i + n - 1) % n
	case ui.KeyDown:
		i = (i + 1) % n
	case ui.KeyEnter, ui.KeyTab:
		m.apply(m.options[i])
		return true
	default:
		return false
	}
	m.selected.Set(i)
	y := m.options[i].top
	if y < m.scroll.Y() {
		m.scroll.ScrollTo(0, max(0, y-26))
	} else if y+32 > m.scroll.Y()+mentionHeight {
		m.scroll.ScrollTo(0, y+32-mentionHeight)
	}
	return true
}

const mentionHeight = 250

func (c *mentionCatalog) busy() bool { return c.loading || c.indexing || c.searching }

func (m *mentionMenu) render(a *App, pal components.Palette, pane *ChatPane, tab *ChatTab, t *Thread, provider Provider, root string) {
	text := m.draft.Get()
	m.revision.Get()
	m.apply = nil
	if text == "" {
		m.catalog = nil
	}
	if m.text != text {
		m.text = text
		m.dismissed = false
		m.selected.Set(0)
		m.scroll.ScrollTo(0, 0)
	}
	if m.area == nil || m.dismissed || !strings.Contains(text, "@") || !m.area.Focused() || agent.IsGoalCommand(agent.Provider(provider), text) {
		return
	}
	start, end := m.area.TextSelection()
	view := m.view.Get()
	runes := []rune(view.text)
	if start != end || end > len(runes) {
		return
	}
	for start > 0 && !unicode.IsSpace(runes[start-1]) {
		start--
		if runes[start] == '@' {
			break
		}
	}
	if start == end || runes[start] != '@' {
		return
	}
	for _, s := range view.spans {
		if start == s.start {
			return
		}
	}
	// Chinese and Japanese prose often has no space before a reference.
	if start > 0 {
		prev := runes[start-1]
		if !unicode.IsSpace(prev) && !unicode.In(prev, unicode.Han, unicode.Hiragana, unicode.Katakana) && !strings.ContainsRune("，。！？：（、(", prev) {
			return
		}
	}
	query := strings.ToLower(string(runes[start+1 : end]))
	m.end = end
	a.sig.locale.Get()
	a.sig.chatRev.Get()
	if t != nil {
		trackRev(&t.sessionRev)
	}
	var cli agent.CLIStatus
	if provider == ProviderCodex && tab.pendingSwitch == nil {
		cli = a.CLIStatus[agent.ProviderCodex]
	}
	c := m.load(a, root, cli, query)
	commands := tab.pendingSwitch == nil && tab.edit == nil && !strings.HasPrefix(strings.TrimSpace(text), "/")
	m.options = a.mentionOptions(t, provider, c, query, commands)
	if m.selected.Peek() >= len(m.options) {
		m.selected.Set(0)
	}
	m.apply = func(opt mentionOption) {
		if text != m.draft.Peek() {
			return
		}
		a.focusPane(pane)
		m.area.Focus()
		switch {
		case opt.insert == "":
			m.area.ReplaceText(start, end, "")
			a.openAttachmentPickerForTab(tab)
		case opt.insert == "@./":
			m.area.ReplaceText(start, end, opt.insert)
		case opt.insert == "@git-diff" && opt.group == "bots.add":
			m.area.ReplaceText(start, end, "")
			a.addQuoteRefToTab(tab, "git-diff")
			a.markChat()
		case opt.group == "mention.plugins" || strings.HasPrefix(opt.insert, "/"):
			// Keep IDs in the draft, but use visible offsets for the native caret.
			prefix, suffix := view.slice(runes, 0, start), view.slice(runes, end, len(runes))
			if strings.HasPrefix(opt.insert, "/") {
				m.area.ReplaceText(0, end, opt.insert+" "+string(runes[:start]))
				m.body.Set(opt.insert + " " + prefix + suffix)
			} else {
				m.area.ReplaceText(start, end, compactMentions(opt.insert).text+" ")
				m.body.Set(prefix + opt.insert + " " + suffix)
			}
		default:
			m.area.ReplaceText(start, end, opt.insert+" ")
		}
	}
	key := "mention-" + pane.ID + "-" + tab.ID
	ui.Column().Key(key).Style(components.MenuSurface(pal), style.Padding(6), style.Width(style.Fill), style.MaxWidth(740)).Children(func() {
		ui.ScrollView().Key(key+"-scroll").TrackScroll(m.scroll).Style(style.Width(style.Fill), style.MaxHeight(mentionHeight)).Children(func() {
			ui.Column().Style(style.Width(style.Fill)).Children(func() {
				group := ""
				var y float32
				for i, opt := range m.options {
					if group != opt.group {
						group = opt.group
						y += 26
						ui.Text(a.t(group)).Key(key+"-group-"+group).Style(style.FontSize(12), style.TextColor(pal.TextMuted), style.Height(26), style.Padding(5, 10))
					}
					m.options[i].top = y
					y += 32
					ui.ButtonBase().Key(key+"-row-"+group+"-"+opt.insert).Label(opt.name).KeepFocus().Style(
						style.Width(style.Fill), style.Height(32), style.Padding(0, 10), style.Align(style.Center), style.Justify(style.Start),
						style.Gap(8), style.Radius(9), style.Cursor(style.CursorPointer), style.Background(func() style.Color {
							if m.selected.Get() == i {
								return pal.SurfaceHover
							}
							return style.Transparent
						})).OnHover(func(in bool) {
						if in {
							m.selected.Set(i)
						}
					}).OnClick(func() {
						if m.apply != nil {
							m.apply(opt)
						}
					}).Children(func() {
						renderMentionIcon(pal, opt)
						ui.Text(opt.name).Style(style.FontSize(13), style.TextColor(pal.Text), style.SingleLine(true), style.MinWidth(0))
						if opt.hint != "" {
							ui.Text(opt.hint).Style(style.FontSize(12), style.TextColor(pal.TextMuted), style.SingleLine(true), style.MinWidth(0), style.Grow(1))
						}
					})
				}
				if len(m.options) == 0 || c.busy() {
					label := "mention.empty"
					if c.busy() {
						label = "mention.loading"
					}
					ui.Text(a.t(label)).Style(style.Padding(6, 10), style.FontSize(12), style.TextColor(pal.TextMuted))
				}
			})
		})
	})
}

var mentionBrands = map[string]*ui.SVG{
	"google drive":    loadSVG("brands/google-drive"),
	"google calendar": loadSVG("brands/google-calendar"),
	"figma":           icons.figma, "jira": icons.jira, "confluence": icons.confluence, "bitbucket": icons.bitbucket,
}

func renderMentionIcon(pal components.Palette, opt mentionOption) {
	if opt.icon == icons.puzzle {
		name := strings.ToLower(opt.name)
		if mark := mentionBrands[name]; mark != nil {
			renderBrandIcon(mark, 16, pal.Text)
			return
		}
		if strings.HasPrefix(name, "google ") {
			name = "google"
		}
		kind := bots.ConnectorKind(name)
		if _, ok := botAppIcons[kind]; ok {
			renderBotAppIcon(pal, kind, 16)
			return
		}
	}
	ui.Icon(opt.icon).Style(style.FontSize(16), style.TextColor(pal.TextSecondary), style.NoShrink(true))
}
