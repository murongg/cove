package coveui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"cove/internal/agent"
	"cove/internal/components"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type slashCommandOption struct {
	Name        string
	Description string
	InputHint   string
	LocalAction func()
}

func (a *App) slashCommandsForThread(pane *ChatPane, tab *ChatTab, t *Thread) []slashCommandOption {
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

	if t != nil {
		if t.supportsGoal() && (tab == nil || tab.pendingSwitch == nil) {
			description := a.t("goal.description")
			if t.Provider == ProviderDroid {
				description = a.t("goal.missions")
			}
			add(slashCommandOption{Name: goalPrefix(t.Provider, t), Description: description})
		}
		for _, c := range t.AvailableCommands {
			if tab != nil && tab.pendingSwitch != nil && agent.IsGoalCommand(agent.Provider(t.Provider), "/"+c.Name) {
				continue
			}
			add(slashCommandOption{
				Name:        c.Name,
				Description: c.Description,
				InputHint:   c.InputHint,
			})
		}
		switch t.Provider {
		case ProviderClaude, ProviderCodex, ProviderPi:
			add(slashCommandOption{Name: "compact", Description: a.t("chat.slashCompactDesc")})
		}
	}

	add(slashCommandOption{
		Name:        "review",
		Description: a.t("chat.slashReviewDesc"),
	})
	if t.canFork() {
		add(slashCommandOption{
			Name:        "fork",
			Description: a.t("chat.slashForkDesc"),
			LocalAction: func() {
				if tab != nil {
					tab.ComposerInput = ""
					tab.ensureComposerSig().Set("")
				}
				a.forkThreadToNewTab(pane, t)
			},
		})
	}
	return out
}

func slashCommandPrompt(t *Thread, prompt string) string {
	name, args := agent.SplitSlashCommand(prompt)
	if name != "review" || t.Provider == ProviderCodex {
		return prompt
	}
	for _, command := range t.AvailableCommands {
		if command.Name == name {
			return prompt
		}
	}
	const review = "Review the changes on the current branch. Report actionable findings with file and line references where available. Do not edit files."
	if args != "" {
		return review + "\n\n" + args
	}
	return review
}

// activeSlashToken finds the "/query" token ending at the rune caret position.
// It matches at start of input, after whitespace (including newlines), or after
// CJK prose/punctuation while ignoring URLs and file paths like "src/main.go".
func activeSlashToken(text string, caret int) (start, end int, query string, ok bool) {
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

// slashTokenReplacement formats the inserted slash command while avoiding an
// extra trailing space when whitespace (such as a newline) already follows end.
func slashTokenReplacement(text string, end int, name string) string {
	runes := []rune(text)
	if end < len(runes) && unicode.IsSpace(runes[end]) {
		return "/" + name
	}
	return "/" + name + " "
}

func filterSlashCommandsQuery(all []slashCommandOption, query string) []slashCommandOption {
	needle := strings.ToLower(query)
	var matched []slashCommandOption
	for _, opt := range all {
		if needle == "" || strings.Contains(strings.ToLower(opt.Name), needle) || strings.Contains(strings.ToLower(opt.Description), needle) {
			matched = append(matched, opt)
		}
	}
	return matched
}

func filterSlashCommandsAt(all []slashCommandOption, input string, caret int) []slashCommandOption {
	_, _, query, ok := activeSlashToken(input, caret)
	if !ok {
		return nil
	}
	return filterSlashCommandsQuery(all, query)
}

func filterSlashCommands(all []slashCommandOption, input string) []slashCommandOption {
	return filterSlashCommandsAt(all, input, utf8.RuneCountInString(input))
}

func slashEditorContext(tab *ChatTab, cur string, reactive bool) (area *ui.TextAreaElement, text string, caret int, ok bool) {
	if tab != nil && tab.composerMentions != nil {
		m := tab.composerMentions
		if m.area != nil && m.area.Valid() && m.area.Focused() {
			if m.area.Composing() {
				return m.area, "", 0, false
			}
			selStart, selEnd := m.area.TextSelection()
			if selStart != selEnd {
				return m.area, "", 0, false
			}
			visible := cur
			if m.view != nil {
				if reactive {
					visible = m.view.Get().text
				} else {
					visible = m.view.Peek().text
				}
			}
			// Programmatic draft replacements can temporarily leave the editor's
			// prior caret offset beyond the shorter text until the next layout pass.
			caret = min(selEnd, utf8.RuneCountInString(visible))
			return m.area, visible, caret, true
		}
	}
	return nil, cur, utf8.RuneCountInString(cur), true
}

func (a *App) activeSlashCommandsAt(pane *ChatPane, tab *ChatTab, t *Thread, cur, text string, caret int) (matches []slashCommandOption, start, end int, query string) {
	if tab == nil {
		return nil, 0, 0, ""
	}
	if t != nil && tab.pendingSwitch == nil && tab.edit == nil && agent.IsGoalCommand(agent.Provider(t.Provider), cur) {
		return nil, 0, 0, ""
	}
	start, end, query, ok := activeSlashToken(text, caret)
	if !ok {
		return nil, 0, 0, ""
	}
	return filterSlashCommandsQuery(a.slashCommandsForThread(pane, tab, t), query), start, end, query
}

func (a *App) activeSlashCommands(pane *ChatPane, tab *ChatTab, t *Thread, cur string) []slashCommandOption {
	matches, _, _, _ := a.activeSlashCommandsAt(pane, tab, t, cur, cur, utf8.RuneCountInString(cur))
	return matches
}

func (a *App) applySlashCommandOptionAt(pane *ChatPane, tab *ChatTab, composerSig *ui.Signal[string], area *ui.TextAreaElement, text string, start, end int, opt slashCommandOption) {
	a.focusPane(pane)
	if opt.LocalAction != nil {
		opt.LocalAction()
		return
	}
	replacement := slashTokenReplacement(text, end, opt.Name)
	tab.slashDismissed = false
	if area != nil && area.Valid() {
		// Replace only the active /token range so surrounding lines and mentions stay intact.
		area.Focus()
		area.ReplaceText(start, end, replacement)
		a.markChat()
		return
	}
	runes := []rune(text)
	if start < 0 || end > len(runes) || start > end {
		next := "/" + opt.Name + " "
		tab.ComposerInput = next
		composerSig.Set(next)
		a.markChat()
		return
	}
	next := string(runes[:start]) + replacement + string(runes[end:])
	tab.ComposerInput = next
	composerSig.Set(next)
	a.markChat()
}

func (a *App) applySlashCommandOption(pane *ChatPane, tab *ChatTab, composerSig *ui.Signal[string], opt slashCommandOption) {
	cur := ""
	if composerSig != nil {
		cur = composerSig.Peek()
	}
	a.applySlashCommandOptionAt(pane, tab, composerSig, nil, cur, 0, utf8.RuneCountInString(cur), opt)
}

func isSlashCaretNavKey(key ui.Key) bool {
	switch key {
	case ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown, ui.KeyHome, ui.KeyEnd:
		return true
	}
	return false
}

func (a *App) handleSlashMenuKey(pane *ChatPane, tab *ChatTab, t *Thread, composerSig *ui.Signal[string], k ui.TextKey) bool {
	if tab == nil || composerSig == nil || k.Mods != 0 {
		return false
	}
	cur := composerSig.Peek()
	area, text, caret, ok := slashEditorContext(tab, cur, false)
	if !ok {
		return false
	}
	if cur != tab.slashLastInput || caret != tab.slashLastCaret {
		tab.slashLastInput = cur
		tab.slashLastCaret = caret
		tab.slashDismissed = false
		if tab.slashSelSig != nil {
			tab.slashSelSig.Set(0)
		}
	}
	if tab.slashDismissed {
		return false
	}
	matches, start, end, query := a.activeSlashCommandsAt(pane, tab, t, cur, text, caret)
	if len(matches) == 0 {
		return false
	}
	if tab.slashSelSig == nil {
		tab.slashSelSig = ui.NewSignal(0)
	}
	switch k.Key {
	case ui.KeyDown:
		next := (tab.slashSelSig.Peek() + 1) % len(matches)
		tab.slashSelSig.Set(next)
		return true
	case ui.KeyUp:
		next := (tab.slashSelSig.Peek() - 1 + len(matches)) % len(matches)
		tab.slashSelSig.Set(next)
		return true
	case ui.KeyEscape:
		tab.slashDismissed = true
		tab.bumpSlashRev()
		a.markChat()
		return true
	case ui.KeyTab:
		idx := max(0, min(tab.slashSelSig.Peek(), len(matches)-1))
		a.applySlashCommandOptionAt(pane, tab, composerSig, area, text, start, end, matches[idx])
		return true
	case ui.KeyEnter:
		idx := max(0, min(tab.slashSelSig.Peek(), len(matches)-1))
		opt := matches[idx]
		// If the user already typed the exact command name (e.g. "/review"),
		// allow Enter to submit directly; otherwise complete the highlighted
		// partial prefix (e.g. "/f" -> "/fork ").
		if opt.LocalAction != nil || !strings.EqualFold("/"+query, "/"+opt.Name) {
			a.applySlashCommandOptionAt(pane, tab, composerSig, area, text, start, end, opt)
			return true
		}
	}
	return false
}

// ensureClaudeCommandsLoaded probes Claude Code's initialize control handshake
// off the UI thread so a newly created Claude thread has CLI commands and skills
// available in the slash menu before its first turn runs.
func (a *App) ensureClaudeCommandsLoaded(t *Thread) {
	if t == nil || t.IsDemo || t.Provider != ProviderClaude || t.AvailableCommands != nil || t.WorktreeCreating {
		return
	}
	fetch := a.fetchClaudeCommands
	if fetch == nil {
		return
	}
	cli := a.CLIStatus[agent.ProviderClaude]
	if !cli.Installed || strings.TrimSpace(cli.Path) == "" {
		return
	}
	workDir := a.effectiveWorkDir(t)
	probeKey := cli.Path + "\x00" + workDir
	if t.claudeCommandsProbeKey == probeKey {
		return
	}
	t.claudeCommandsProbeKey = probeKey
	go func() {
		ctx, cancel := context.WithTimeout(a.lifecycleContext(), 15*time.Second)
		defer cancel()
		cmds, err := fetch(ctx, cli, workDir)
		if err != nil || len(cmds) == 0 {
			return
		}
		a.postOnUI(func() {
			// Never overwrite live EventCommands delivered by a running session.
			if t.Provider != ProviderClaude || t.AvailableCommands != nil {
				return
			}
			t.AvailableCommands = slices.Clone(cmds)
			bumpSig(t.sessionRev)
			a.markChat()
		})
	}()
}

func (a *App) renderSlashCommandMenu(pal components.Palette, pane *ChatPane, tab *ChatTab, t *Thread, composerSig *ui.Signal[string]) {
	if tab == nil || composerSig == nil {
		return
	}
	a.ensureClaudeCommandsLoaded(t)
	cur := composerSig.Get()
	_ = tab.ensureSlashRev().Get()
	if !strings.Contains(cur, "/") {
		return
	}
	area, text, caret, ok := slashEditorContext(tab, cur, true)
	if !ok {
		return
	}
	if cur != tab.slashLastInput || caret != tab.slashLastCaret {
		tab.slashLastInput = cur
		tab.slashLastCaret = caret
		tab.slashDismissed = false
	}
	if tab.slashDismissed {
		return
	}
	_ = a.sig.chatRev.Get()
	if t != nil {
		trackRev(&t.sessionRev)
	}
	matches, start, end, _ := a.activeSlashCommandsAt(pane, tab, t, cur, text, caret)
	if len(matches) == 0 {
		return
	}
	if tab.slashSelSig == nil {
		tab.slashSelSig = ui.NewSignal(0)
	}
	selSig := tab.slashSelSig

	components.Card(pal).Key("slash-menu-"+tab.ID).Style(style.Width(style.Fill), style.Padding(6), style.Gap(2)).Children(func() {
		ui.Text(a.t("chat.slashCommands")).
			Style(style.FontSize(11), style.FontWeight(components.WeightMedium), style.TextColor(pal.TextMuted), style.Padding(2, 8))

		ui.ScrollView().Key("slash-scroll-"+tab.ID).Style(style.Width(style.Fill), style.MaxHeight(220)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
				for idx, item := range matches {
					i := idx
					opt := item
					row := ui.ButtonBase().Key(fmt.Sprintf("slash-opt-%s-%s-%d", tab.ID, opt.Name, idx)).
						Label("/"+opt.Name).
						KeepFocus().
						Style(
							style.Width(style.Fill),
							style.Padding(6, 8),
							style.Radius(8),
							style.Justify(style.SpaceBetween),
							style.Align(style.Center),
							style.Gap(10),
							style.Cursor(style.CursorPointer),
							style.Background(func() style.Color {
								sel := selSig.Get()
								if sel < 0 || sel >= len(matches) {
									sel = 0
								}
								if sel == i {
									return pal.SurfaceHover
								}
								return style.Transparent
							}),
							style.Hover(style.Background(pal.SurfaceHover)),
							components.HoverTransition,
						).
						OnHover(func(in bool) {
							if in {
								selSig.Set(i)
							}
						}).
						OnClick(func() {
							a.applySlashCommandOptionAt(pane, tab, composerSig, area, text, start, end, opt)
						})
					row.Children(func() {
						ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
							ui.Text("/"+opt.Name).
								Style(style.Font(pal.EffectiveMonoFont()), style.FontSize(12), style.FontWeight(components.WeightMedium), style.TextColor(pal.Text), style.SingleLine(true), style.NoShrink(true))
							if opt.Description != "" {
								ui.Text(opt.Description).
									Style(style.FontSize(11.5), style.TextColor(pal.TextMuted), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
							}
						})
						if opt.InputHint != "" {
							ui.Text(opt.InputHint).
								Style(style.Font(pal.EffectiveMonoFont()), style.FontSize(10.5), style.TextColor(pal.TextMuted), style.SingleLine(true), style.NoShrink(true))
						}
					})
				}
			})
		})
	})
}
