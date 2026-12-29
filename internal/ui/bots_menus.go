package coveui

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"cove/internal/agent"
	"cove/internal/bots"
	"cove/internal/components"
	"cove/internal/git"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type botCommandKey struct {
	provider agent.Provider
	workDir  string
}

type botDMMentionState struct {
	selected, rev *ui.Signal[int]
	scroll        *ui.ScrollState
	text          string
	end           int
	dismissed     bool
	options       []mentionOption
	apply         func(mentionOption)
	catalog       *mentionCatalog
}

func newBotDMMentionState() *botDMMentionState {
	return &botDMMentionState{
		selected: ui.NewSignal(0),
		rev:      ui.NewSignal(0),
		scroll:   ui.NewScrollState(),
	}
}

func (m *botDMMentionState) refresh() {
	m.rev.Set(m.rev.Peek() + 1)
}

func defaultFetchBotCommands(ctx context.Context, prov agent.Provider, cli agent.CLIStatus, dir string) ([]agent.SlashCommand, error) {
	switch prov {
	case agent.ProviderPi:
		return agent.FetchPiCommands(ctx, cli, dir)
	case agent.ProviderCodex:
		items, err := agent.FetchCodexMentions(ctx, cli, dir)
		if err != nil {
			return nil, err
		}
		var out []agent.SlashCommand
		for _, item := range items {
			if name, ok := strings.CutPrefix(item.Insert, "/"); ok && name != "" {
				out = append(out, agent.SlashCommand{Name: name, Description: item.Description})
			}
		}
		return out, nil
	default:
		return nil, nil
	}
}

func (a *App) botWorkDirForCommands(b *bots.Bot, workDirOverride string) string {
	if strings.TrimSpace(workDirOverride) != "" {
		return expandHome(workDirOverride)
	}
	if b != nil && a.bots != nil && a.bots.mgr != nil {
		return a.bots.mgr.Store().BotDir(b.Slug)
	}
	return ""
}

func (a *App) botMentionRoot(b *bots.Bot, workDirOverride string) string {
	if strings.TrimSpace(workDirOverride) != "" {
		return expandHome(workDirOverride)
	}
	if b != nil {
		if len(b.AllowedRepos) > 0 {
			for _, repo := range a.localBotProjects(b.AllowedRepos) {
				if !repo.IsDemo && strings.TrimSpace(repo.Path) != "" {
					return expandHome(repo.Path)
				}
			}
		}
		if a.bots != nil && a.bots.mgr != nil {
			return a.bots.mgr.Store().BotDir(b.Slug)
		}
	}
	return ""
}

// ensureBotCommandsLoaded probes CLI slash commands/skills off the UI thread so
// bot composers list provider commands (such as Pi /skill:<name>) before turn 1.
func (a *App) ensureBotCommandsLoaded(prov agent.Provider, workDir string) {
	fetch := a.fetchBotCommands
	if fetch == nil || prov == "" {
		return
	}
	cli := a.CLIStatus[prov]
	if !cli.Installed || strings.TrimSpace(cli.Path) == "" {
		return
	}
	st := a.ensureBotsState()
	key := botCommandKey{provider: prov, workDir: workDir}
	if st.botCommands == nil {
		st.botCommands = map[botCommandKey][]agent.SlashCommand{}
	}
	if st.botCommandsProbed == nil {
		st.botCommandsProbed = map[botCommandKey]bool{}
	}
	if len(st.botCommands[key]) > 0 || st.botCommandsProbed[key] {
		return
	}
	st.botCommandsProbed[key] = true
	go func() {
		ctx, cancel := context.WithTimeout(a.lifecycleContext(), 15*time.Second)
		defer cancel()
		cmds, err := fetch(ctx, prov, cli, workDir)
		if err != nil || len(cmds) == 0 {
			return
		}
		a.postOnUI(func() {
			if st.botCommands == nil {
				st.botCommands = map[botCommandKey][]agent.SlashCommand{}
			}
			// Never overwrite live EventCommands captured during a real bot turn.
			if len(st.botCommands[key]) == 0 {
				st.botCommands[key] = slices.Clone(cmds)
				a.markBots()
			}
		})
	}()
}

func (a *App) botSlashOptions(botsList []*bots.Bot, workDirOverride string) []slashCommandOption {
	st := a.ensureBotsState()
	seen := map[string]bool{}
	var out []slashCommandOption
	add := func(opt slashCommandOption) {
		opt.Name = strings.TrimPrefix(strings.TrimSpace(opt.Name), "/")
		key := strings.ToLower(opt.Name)
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, opt)
	}
	hasCompact := false
	for _, b := range botsList {
		if b == nil {
			continue
		}
		prov := parseBotProvider(b.Provider)
		workDir := a.botWorkDirForCommands(b, workDirOverride)
		a.ensureBotCommandsLoaded(prov, workDir)
		key := botCommandKey{provider: prov, workDir: workDir}
		for _, cmd := range st.botCommands[key] {
			add(slashCommandOption{
				Name:        cmd.Name,
				Description: cmd.Description,
				InputHint:   cmd.InputHint,
			})
		}
		switch Provider(prov) {
		case ProviderClaude, ProviderCodex, ProviderPi:
			hasCompact = true
		}
	}
	if hasCompact {
		add(slashCommandOption{Name: "compact", Description: a.t("chat.slashCompactDesc")})
	}
	return out
}

func botSlashTokenAt(text string, caret int) (start, end int, query string, ok bool) {
	runes := []rune(text)
	if caret <= 0 || caret > len(runes) {
		return 0, 0, "", false
	}
	start = caret
	for start > 0 && !unicode.IsSpace(runes[start-1]) {
		start--
		if runes[start] == '/' {
			break
		}
	}
	if start == caret || runes[start] != '/' {
		return 0, 0, "", false
	}
	if start > 0 {
		prev := runes[start-1]
		if !unicode.IsSpace(prev) && !unicode.In(prev, unicode.Han, unicode.Hiragana, unicode.Katakana) && !strings.ContainsRune("，。！？：（、(", prev) {
			return 0, 0, "", false
		}
	}
	return start, caret, string(runes[start+1 : caret]), true
}

func botSlashReplacement(text string, end int, name string) string {
	runes := []rune(text)
	if end < len(runes) && unicode.IsSpace(runes[end]) {
		return "/" + name
	}
	return "/" + name + " "
}

func botEditorCaret(area *ui.TextAreaElement, text string) (int, bool) {
	if area != nil && area.Valid() && area.Focused() {
		if area.Composing() {
			return 0, false
		}
		selStart, selEnd := area.TextSelection()
		if selStart != selEnd {
			return 0, false
		}
		return min(selEnd, utf8.RuneCountInString(text)), true
	}
	return utf8.RuneCountInString(text), true
}

func botFilterSlashOptions(all []slashCommandOption, query string) []slashCommandOption {
	needle := strings.ToLower(query)
	var out []slashCommandOption
	for _, opt := range all {
		if needle == "" || strings.Contains(strings.ToLower(opt.Name), needle) || strings.Contains(strings.ToLower(opt.Description), needle) {
			out = append(out, opt)
		}
	}
	return out
}

func (a *App) applyBotSlashOption(st *botsUIState, area *ui.TextAreaElement, text string, start, end int, opt slashCommandOption) {
	replacement := botSlashReplacement(text, end, opt.Name)
	st.slashDismissed = false
	if area != nil && area.Valid() {
		area.Focus()
		area.ReplaceText(start, end, replacement)
		a.markBots()
		return
	}
	runes := []rune(text)
	if start >= 0 && end <= len(runes) && start <= end {
		st.composerDraft.Set(string(runes[:start]) + replacement + string(runes[end:]))
	} else {
		st.composerDraft.Set("/" + opt.Name + " ")
	}
	a.markBots()
}

func (a *App) handleBotSlashKey(st *botsUIState, area *ui.TextAreaElement, botsList []*bots.Bot, workDirOverride string, k ui.TextKey) bool {
	if st == nil || k.Mods != 0 {
		return false
	}
	cur := st.composerDraft.Peek()
	caret, ok := botEditorCaret(area, cur)
	if !ok {
		return false
	}
	if cur != st.slashLastInput || caret != st.slashLastCaret {
		st.slashLastInput = cur
		st.slashLastCaret = caret
		st.slashDismissed = false
		if st.slashSel != nil {
			st.slashSel.Set(0)
		}
	}
	if st.slashDismissed {
		return false
	}
	start, end, query, found := botSlashTokenAt(cur, caret)
	if !found {
		return false
	}
	matches := botFilterSlashOptions(a.botSlashOptions(botsList, workDirOverride), query)
	if len(matches) == 0 {
		return false
	}
	if st.slashSel == nil {
		st.slashSel = ui.NewSignal(0)
	}
	switch k.Key {
	case ui.KeyDown:
		st.slashSel.Set((st.slashSel.Peek() + 1) % len(matches))
		return true
	case ui.KeyUp:
		st.slashSel.Set((st.slashSel.Peek() - 1 + len(matches)) % len(matches))
		return true
	case ui.KeyEscape:
		st.slashDismissed = true
		if st.slashRev != nil {
			st.slashRev.Set(st.slashRev.Peek() + 1)
		}
		a.markBots()
		return true
	case ui.KeyTab:
		idx := max(0, min(st.slashSel.Peek(), len(matches)-1))
		a.applyBotSlashOption(st, area, cur, start, end, matches[idx])
		return true
	case ui.KeyEnter:
		idx := max(0, min(st.slashSel.Peek(), len(matches)-1))
		opt := matches[idx]
		if !strings.EqualFold("/"+query, "/"+opt.Name) {
			a.applyBotSlashOption(st, area, cur, start, end, opt)
			return true
		}
	}
	return false
}

func (a *App) renderBotSlashMenu(pal components.Palette, st *botsUIState, getArea func() *ui.TextAreaElement, keyPrefix string, getBots func() []*bots.Bot, getWorkDir func() string) {
	if st == nil {
		return
	}
	var cur string
	var start, end int
	var matches []slashCommandOption
	// Gate the slash menu on its resolved visible options rather than raw botsRev
	// so streaming deltas never rebuild an open popup or flicker hovered items.
	ui.DynamicOn(func() string {
		cur = st.composerDraft.Get()
		if st.slashRev != nil {
			_ = st.slashRev.Get()
		}
		a.sig.botsRev.Get()
		locale := a.sig.locale.Get()

		botsList := getBots()
		if len(botsList) == 0 {
			return ""
		}
		// Preload provider commands as soon as the bot composer mounts so typing "/" is instant.
		all := a.botSlashOptions(botsList, getWorkDir())
		if !strings.Contains(cur, "/") {
			return ""
		}
		area := getArea()
		caret, ok := botEditorCaret(area, cur)
		if !ok {
			return ""
		}
		if cur != st.slashLastInput || caret != st.slashLastCaret {
			st.slashLastInput = cur
			st.slashLastCaret = caret
			st.slashDismissed = false
		}
		if st.slashDismissed {
			return ""
		}
		var query string
		var found bool
		start, end, query, found = botSlashTokenAt(cur, caret)
		if !found {
			return ""
		}
		matches = botFilterSlashOptions(all, query)
		if len(matches) == 0 {
			return ""
		}
		var sb strings.Builder
		sb.Grow(128)
		sb.WriteString(locale)
		sb.WriteByte('\x00')
		sb.WriteString(cur)
		sb.WriteByte('\x00')
		sb.WriteString(strconv.Itoa(start))
		sb.WriteByte(':')
		sb.WriteString(strconv.Itoa(end))
		for _, opt := range matches {
			sb.WriteByte('\x1e')
			sb.WriteString(opt.Name)
			sb.WriteByte('\x1f')
			sb.WriteString(opt.Description)
			sb.WriteByte('\x1f')
			sb.WriteString(opt.InputHint)
		}
		return sb.String()
	}, func(key string) {
		if key == "" || len(matches) == 0 {
			return
		}
		area := getArea()
		curCopy := cur
		startCopy, endCopy := start, end
		matchesCopy := slices.Clone(matches)
		if st.slashSel == nil {
			st.slashSel = ui.NewSignal(0)
		}
		selSig := st.slashSel

		components.Card(pal).Key("bot-slash-menu-"+keyPrefix).Style(s.Width(s.Fill), s.Padding(6), s.Gap(2)).Children(func() {
			ui.Text(a.t("chat.slashCommands")).
				Style(s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextMuted), s.Padding(2, 8))

			ui.ScrollView().Key("bot-slash-scroll-"+keyPrefix).Style(s.Width(s.Fill), s.MaxHeight(220)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					for idx, item := range matchesCopy {
						i := idx
						opt := item
						row := ui.ButtonBase().Key(fmt.Sprintf("bot-slash-opt-%s-%s-%d", keyPrefix, opt.Name, idx)).
							Label("/"+opt.Name).
							KeepFocus().
							Style(
								s.Width(s.Fill),
								s.Padding(6, 8),
								s.Radius(8),
								s.Justify(s.SpaceBetween),
								s.Align(s.Center),
								s.Gap(10),
								s.Cursor(s.CursorPointer),
								s.Background(func() s.Color {
									sel := selSig.Get()
									if sel < 0 || sel >= len(matchesCopy) {
										sel = 0
									}
									if sel == i {
										return pal.SurfaceHover
									}
									return s.Transparent
								}),
								s.Hover(s.Background(pal.SurfaceHover)),
								components.HoverTransition,
							).
							OnHover(func(in bool) {
								if in {
									selSig.Set(i)
								}
							}).
							OnClick(func() {
								a.applyBotSlashOption(st, area, curCopy, startCopy, endCopy, opt)
							})
						row.Children(func() {
							ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Grow(1), s.MinWidth(0)).Children(func() {
								ui.Text("/"+opt.Name).
									Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(12), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text), s.SingleLine(true), s.NoShrink(true))
								if opt.Description != "" {
									ui.Text(opt.Description).
										Style(s.FontSize(11.5), s.TextColor(pal.TextMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
								}
							})
							if opt.InputHint != "" {
								ui.Text(opt.InputHint).
									Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(10.5), s.TextColor(pal.TextMuted), s.SingleLine(true), s.NoShrink(true))
							}
						})
					}
				})
			})
		})
	})
}

func (a *App) botGroupTargetBots(members []*bots.Bot, draft string) []*bots.Bot {
	mentioned, isAll := bots.ExtractMentionedBots(members, draft)
	if !isAll && len(mentioned) > 0 {
		return mentioned
	}
	return members
}

func botDMMentionTokenAt(text string, caret int) (start, end int, query string, ok bool) {
	runes := []rune(text)
	if caret <= 0 || caret > len(runes) {
		return 0, 0, "", false
	}
	start = caret
	for start > 0 && !unicode.IsSpace(runes[start-1]) {
		start--
		if runes[start] == '@' {
			break
		}
	}
	if start == caret || runes[start] != '@' {
		return 0, 0, "", false
	}
	if start > 0 {
		prev := runes[start-1]
		if !unicode.IsSpace(prev) && !unicode.In(prev, unicode.Han, unicode.Hiragana, unicode.Katakana) && !strings.ContainsRune("，。！？：（、(", prev) {
			return 0, 0, "", false
		}
	}
	return start, caret, strings.ToLower(string(runes[start+1 : caret])), true
}

func (m *botDMMentionState) load(a *App, area *ui.TextAreaElement, root string, cli agent.CLIStatus, query string) *mentionCatalog {
	c := m.catalog
	if c == nil || c.root != root || c.cli != cli {
		c = &mentionCatalog{root: root, cli: cli}
		m.catalog = c
		if cli.Installed && cli.Path != "" && a.fetchBotCommands != nil {
			c.loading = true
			go func() {
				ctx, cancel := context.WithTimeout(a.lifecycleContext(), 10*time.Second)
				defer cancel()
				items, _ := agent.FetchCodexMentions(ctx, cli, root)
				a.postOnUI(func() {
					if m.catalog == c && (area == nil || area.Valid()) {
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
				if m.catalog == c && (area == nil || area.Valid()) {
					c.paths = entries
					c.indexing = false
					m.refresh()
				}
			})
		}()
	} else if c.paths != nil && query != c.query {
		c.query, c.matches, c.searching = query, nil, true
		paths := c.paths
		go func() {
			matches := matchingPaths(paths, strings.TrimPrefix(query, "./"))
			a.postOnUI(func() {
				if m.catalog == c && c.query == query && (area == nil || area.Valid()) {
					c.matches, c.searching = matches, false
					m.refresh()
				}
			})
		}()
	}
	return c
}

func (a *App) botDMMentionOptions(commands []agent.SlashCommand, c *mentionCatalog, query string, allowCommands bool) []mentionOption {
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
	for _, item := range c.tools {
		if !strings.HasPrefix(item.Insert, "/") {
			add("mention.plugins", item.Name, item.Description, item.Insert, icons.puzzle)
		}
	}
	if allowCommands {
		for _, cmd := range commands {
			if name, ok := strings.CutPrefix(cmd.Name, "skill:"); ok {
				add("mention.skills", name, cmd.Description, "/"+cmd.Name, icons.sparkles)
			}
		}
		for _, item := range c.tools {
			if strings.HasPrefix(item.Insert, "/") {
				add("mention.skills", item.Name, item.Description, item.Insert, icons.sparkles)
			}
		}
		for _, cmd := range commands {
			if strings.HasPrefix(cmd.Name, "skill:") {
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

func (a *App) handleBotDMMentionKey(st *botsUIState, area *ui.TextAreaElement, k ui.TextKey) bool {
	if st == nil || st.dmMention == nil || k.Mods != 0 {
		return false
	}
	m := st.dmMention
	if m.apply == nil || (area != nil && area.Valid() && area.Composing()) {
		return false
	}
	if area != nil && area.Valid() {
		start, end := area.TextSelection()
		if start != end || end != m.end || k.Key == ui.KeyEscape || k.Key == ui.KeyLeft || k.Key == ui.KeyRight {
			m.dismissed = true
			m.refresh()
			return k.Key == ui.KeyEscape
		}
	} else if k.Key == ui.KeyEscape {
		m.dismissed = true
		m.refresh()
		return true
	}
	n := len(m.options)
	if n == 0 {
		return k.Key == ui.KeyEnter && m.catalog != nil && m.catalog.busy()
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

func (a *App) renderBotDMMentionMenu(pal components.Palette, st *botsUIState, getArea func() *ui.TextAreaElement, keyPrefix string, getBot func() *bots.Bot, getWorkDir func() string) {
	if st == nil {
		return
	}
	if st.dmMention == nil {
		st.dmMention = newBotDMMentionState()
	}
	m := st.dmMention
	var busy bool
	ui.DynamicOn(func() string {
		bot := getBot()
		if bot == nil {
			m.apply = nil
			return ""
		}
		text := st.composerDraft.Get()
		m.rev.Get()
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
		if m.dismissed || !strings.Contains(text, "@") {
			return ""
		}
		area := getArea()
		if area != nil && area.Valid() && !area.Focused() {
			return ""
		}
		caret, ok := botEditorCaret(area, text)
		if !ok {
			return ""
		}
		start, end, query, found := botDMMentionTokenAt(text, caret)
		if !found {
			return ""
		}
		m.end = end
		locale := a.sig.locale.Get()
		a.sig.botsRev.Get()

		workDirOverride := getWorkDir()
		prov := parseBotProvider(bot.Provider)
		cmdDir := a.botWorkDirForCommands(bot, workDirOverride)
		a.ensureBotCommandsLoaded(prov, cmdDir)
		commands := st.botCommands[botCommandKey{provider: prov, workDir: cmdDir}]

		var cli agent.CLIStatus
		if prov == agent.ProviderCodex {
			cli = a.CLIStatus[agent.ProviderCodex]
		}
		root := a.botMentionRoot(bot, workDirOverride)
		c := m.load(a, area, root, cli, query)
		allowCommands := !strings.HasPrefix(strings.TrimSpace(text), "/")
		m.options = a.botDMMentionOptions(commands, c, query, allowCommands)
		if m.selected.Peek() >= len(m.options) {
			m.selected.Set(0)
		}
		m.apply = func(opt mentionOption) {
			if text != st.composerDraft.Peek() {
				return
			}
			runes := []rune(text)
			replace := func(from, to int, val string) {
				if area != nil && area.Valid() {
					area.Focus()
					area.ReplaceText(from, to, val)
				} else if from >= 0 && to <= len(runes) && from <= to {
					st.composerDraft.Set(string(runes[:from]) + val + string(runes[to:]))
				}
			}
			switch {
			case opt.insert == "":
				replace(start, end, "")
				a.openBotAttachmentPicker()
			case opt.insert == "@./":
				replace(start, end, opt.insert)
			case strings.HasPrefix(opt.insert, "/"):
				replace(0, end, opt.insert+" "+string(runes[:start]))
			default:
				replace(start, end, opt.insert+" ")
			}
			a.markBots()
		}
		busy = c.busy()

		var sb strings.Builder
		sb.Grow(128)
		sb.WriteString(locale)
		sb.WriteByte('\x00')
		sb.WriteString(text)
		sb.WriteByte('\x00')
		if busy {
			sb.WriteByte('1')
		} else {
			sb.WriteByte('0')
		}
		for _, opt := range m.options {
			sb.WriteByte('\x1e')
			sb.WriteString(opt.group)
			sb.WriteByte('\x1f')
			sb.WriteString(opt.insert)
			sb.WriteByte('\x1f')
			sb.WriteString(opt.name)
			sb.WriteByte('\x1f')
			sb.WriteString(opt.hint)
		}
		return sb.String()
	}, func(menuKey string) {
		if menuKey == "" {
			return
		}
		key := "bot-dm-mention-" + keyPrefix
		ui.Column().Key(key).Style(components.MenuSurface(pal), s.Padding(6), s.Width(s.Fill)).Children(func() {
			ui.ScrollView().Key(key+"-scroll").TrackScroll(m.scroll).Style(s.Width(s.Fill), s.MaxHeight(mentionHeight)).Children(func() {
				ui.Column().Style(s.Width(s.Fill)).Children(func() {
					group := ""
					var y float32
					for i, opt := range m.options {
						if group != opt.group {
							group = opt.group
							y += 26
							ui.Text(a.t(group)).Key(key+"-group-"+group).Style(s.FontSize(12), s.TextColor(pal.TextMuted), s.Height(26), s.Padding(5, 10))
						}
						m.options[i].top = y
						y += 32
						ui.ButtonBase().Key(fmt.Sprintf("%s-row-%s-%s-%d", key, group, opt.insert, i)).Label(opt.name).KeepFocus().Style(
							s.Width(s.Fill), s.Height(32), s.Padding(0, 10), s.Align(s.Center), s.Justify(s.Start),
							s.Gap(8), s.Radius(9), s.Cursor(s.CursorPointer), s.Background(func() s.Color {
								if m.selected.Get() == i {
									return pal.SurfaceHover
								}
								return s.Transparent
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
							ui.Text(opt.name).Style(s.FontSize(13), s.TextColor(pal.Text), s.SingleLine(true), s.MinWidth(0))
							if opt.hint != "" {
								ui.Text(opt.hint).Style(s.FontSize(12), s.TextColor(pal.TextMuted), s.SingleLine(true), s.MinWidth(0), s.Grow(1))
							}
						})
					}
					if len(m.options) == 0 || busy {
						label := "mention.empty"
						if busy {
							label = "mention.loading"
						}
						ui.Text(a.t(label)).Style(s.Padding(6, 10), s.FontSize(12), s.TextColor(pal.TextMuted))
					}
				})
			})
		})
	})
}

func isBotCaretNavKey(key ui.Key) bool {
	switch key {
	case ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown, ui.KeyHome, ui.KeyEnd:
		return true
	}
	return false
}
