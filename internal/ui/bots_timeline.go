package coveui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"cove/internal/agent"
	"cove/internal/bots"
	"cove/internal/components"
	"cove/internal/core"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type botTimelineEntry struct {
	id         string
	kind       bots.BotWorklogKind
	text       string
	tool       bots.BotToolCall
	textOffset int
}

type botActivityGroup struct {
	id      string
	index   int
	prose   string
	end     int
	entries []botTimelineEntry
}

type botTimeline struct {
	groups []botActivityGroup
	tail   string
}

func botWorklogGroupKey(msgID, groupID string) string {
	return msgID + "::" + groupID
}

func isBotWorklogGroupExpanded(expanded map[string]bool, msgID, groupKey string, isFirst bool) bool {
	if expanded == nil {
		return false
	}
	if v, ok := expanded[groupKey]; ok {
		return v
	}
	return isFirst && expanded[msgID]
}

func toggleBotWorklogGroupExpanded(expanded map[string]bool, msgID, groupKey string, isFirst bool) bool {
	next := !isBotWorklogGroupExpanded(expanded, msgID, groupKey, isFirst)
	expanded[groupKey] = next
	if isFirst {
		// Mirror the primary group's state on msgID so single-group callers and
		// programmatic pre-expansion via expandedWorklog[msgID] stay in sync.
		if next {
			expanded[msgID] = true
		} else {
			delete(expanded, msgID)
		}
	}
	return next
}

func botMessageHasActivity(m bots.BotMessage) bool {
	if len(m.ToolCalls) > 0 || len(m.Tools) > 0 || strings.TrimSpace(m.Thinking) != "" {
		return true
	}
	for _, item := range m.Worklog {
		if item.Kind == bots.WorklogKindTool || (item.Kind == bots.WorklogKindThinking && strings.TrimSpace(item.Text) != "") {
			return true
		}
	}
	return false
}

func buildBotTimeline(m bots.BotMessage, rawText, bodyText string) botTimeline {
	rawEntries := m.ResolvedWorklog()
	if len(rawEntries) == 0 {
		return botTimeline{tail: bodyText}
	}

	// Exclude noisy hook telemetry (e.g. SessionStart · ponytail) when the turn
	// has substantive thinking or tool entries, matching normal chat's clean rail.
	hasSubstantive := false
	for _, e := range rawEntries {
		if e.Kind == bots.WorklogKindThinking || !isHookTelemetryTool(e.Tool.Label) {
			hasSubstantive = true
			break
		}
	}

	prefixDelta := max(0, len(rawText)-len(bodyText))
	entries := make([]botTimelineEntry, 0, len(rawEntries))
	for i, e := range rawEntries {
		if hasSubstantive && e.Kind == bots.WorklogKindTool && isHookTelemetryTool(e.Tool.Label) {
			continue
		}
		var id string
		switch {
		case e.Kind == bots.WorklogKindTool && e.Tool.ID != "":
			id = "tool-" + e.Tool.ID
		case e.Kind == bots.WorklogKindThinking && e.BlockID != "":
			id = "think-" + e.BlockID
		default:
			id = fmt.Sprintf("e-%s-%d", e.Kind, i)
		}
		entries = append(entries, botTimelineEntry{
			id:         id,
			kind:       e.Kind,
			text:       e.Text,
			tool:       e.Tool,
			textOffset: max(0, e.TextOffset-prefixDelta),
		})
	}
	if len(entries) == 0 {
		return botTimeline{tail: bodyText}
	}

	grouped := core.GroupActivities(bodyText, core.TurnProse{Before: bodyText}, entries, true, func(e botTimelineEntry) int {
		return e.textOffset
	})
	if len(grouped) == 0 {
		return botTimeline{tail: bodyText}
	}

	groups := make([]botActivityGroup, 0, len(grouped))
	for i, g := range grouped {
		groups = append(groups, botActivityGroup{
			id:      g.Items[0].id,
			index:   i,
			prose:   g.Prose,
			end:     g.End,
			entries: g.Items,
		})
	}
	lastEnd := min(len(bodyText), groups[len(groups)-1].end)
	tail := strings.Trim(bodyText[lastEnd:], "\r\n")
	return botTimeline{
		groups: groups,
		tail:   tail,
	}
}

func equalBotToolCall(x, y bots.BotToolCall) bool {
	return x.ID == y.ID &&
		x.Label == y.Label &&
		x.Command == y.Command &&
		x.Kind == y.Kind &&
		x.Action == y.Action &&
		x.Target == y.Target &&
		x.Summary == y.Summary &&
		x.Output == y.Output &&
		x.Done == y.Done &&
		x.Failed == y.Failed &&
		slices.Equal(x.Images, y.Images)
}

func equalBotTimelineEntries(a, b []botTimelineEntry) bool {
	return slices.EqualFunc(a, b, func(x, y botTimelineEntry) bool {
		return x.id == y.id && x.kind == y.kind && x.text == y.text && x.textOffset == y.textOffset && equalBotToolCall(x.tool, y.tool)
	})
}

func (a *App) isBotToolExpanded(key string) bool {
	return a != nil && a.expandedBotTools != nil && a.expandedBotTools[key]
}

func (a *App) setBotToolExpanded(key string, open bool) {
	if a == nil || key == "" {
		return
	}
	if a.expandedBotTools == nil {
		a.expandedBotTools = make(map[string]bool)
	}
	if open {
		a.expandedBotTools[key] = true
	} else {
		delete(a.expandedBotTools, key)
	}
}

func equalBotActivityGroups(a, b []botActivityGroup) bool {
	return slices.EqualFunc(a, b, func(x, y botActivityGroup) bool {
		return x.id == y.id && x.index == y.index && x.prose == y.prose && x.end == y.end && equalBotTimelineEntries(x.entries, y.entries)
	})
}

func botGroupIsReasoningOnly(entries []botTimelineEntry) bool {
	if len(entries) == 0 {
		return false
	}
	for _, e := range entries {
		if e.kind != bots.WorklogKindThinking {
			return false
		}
	}
	return true
}

func botToolCallToItem(tc bots.BotToolCall, streaming bool, fallbackID string) *ToolCallItem {
	id := tc.ID
	if id == "" {
		id = fallbackID
	}
	item := &ToolCallItem{
		ID:      id,
		Kind:    tc.Kind,
		Action:  tc.Action,
		Target:  tc.Target,
		Summary: tc.Summary,
		Label:   tc.Label,
		Detail:  tc.Output,
		Images:  tc.Images,
		Running: !tc.Done && streaming,
		Failed:  tc.Failed,
	}
	if tc.Action != "" {
		item.Kind = agent.KindForAction(tc.Action, tc.Kind)
		if tc.Action == agent.ToolActionCommand {
			item.command = tc.Command
			if strings.TrimSpace(item.Target) == "" && strings.TrimSpace(tc.Command) != "" {
				item.Target = strings.TrimSpace(agent.UnwrapShellCommand(tc.Command))
			}
		}
		return item
	}

	// Legacy persisted BotToolCall and synthetic fixtures often store file paths
	// or search queries in Command while placing the tool verb ("Read", "Grep",
	// "Bash") in Label. Parse the combined phrase before falling back to
	// command-precedence parsing so read/search/edit calls classify accurately.
	lbl := strings.TrimSpace(tc.Label)
	cmd := strings.TrimSpace(tc.Command)
	var sem agent.SemanticTool
	if lbl != "" && cmd != "" && !botToolLabelRedundantWithCommand(lbl, cmd) {
		sem = agent.ParseSemanticTool(tc.Kind, lbl+" "+cmd, "")
		if sem.Action == agent.ToolActionTool {
			sem = agent.ParseSemanticTool(tc.Kind, lbl, cmd)
		}
	} else {
		sem = agent.ParseSemanticTool(tc.Kind, lbl, cmd)
	}
	item.Action = sem.Action
	item.Kind = sem.Kind
	item.Target = sem.Target
	item.Summary = sem.Summary
	if sem.Action == agent.ToolActionCommand {
		item.command = cmd
	}
	return item
}

func botEntriesToToolCallGroup(entries []botTimelineEntry, streaming bool) ToolCallGroup {
	items := make([]*ToolCallItem, 0, len(entries))
	for _, e := range entries {
		if e.kind == bots.WorklogKindThinking {
			items = append(items, &ToolCallItem{
				ID:     e.id,
				Kind:   "reasoning",
				Detail: e.text,
			})
			continue
		}
		items = append(items, botToolCallToItem(e.tool, streaming, e.id))
	}
	return ToolCallGroup{Items: items}
}

func (a *App) botActivityGroupLabel(entries []botTimelineEntry, streaming bool) string {
	if botGroupIsReasoningOnly(entries) {
		return a.t("chat.reasoning")
	}
	g := botEntriesToToolCallGroup(entries, streaming)
	return a.localizedToolGroupLabel(&g)
}

func (a *App) botActivityGroupPreview(entries []botTimelineEntry, streaming bool, workdir string) string {
	if !streaming || botGroupIsReasoningOnly(entries) {
		return ""
	}
	hasRunning := false
	for _, e := range entries {
		if e.kind == bots.WorklogKindTool && !e.tool.Done {
			hasRunning = true
			break
		}
	}
	if !hasRunning {
		return ""
	}
	prevWorkdir := a.renderingWorktreePath
	a.renderingWorktreePath = workdir
	defer func() { a.renderingWorktreePath = prevWorkdir }()
	g := botEntriesToToolCallGroup(entries, streaming)
	return a.activeWorkPreview(&g)
}

func botWorkDurationLabel(durationMS int64) string {
	if d := formatWorklogDuration(durationMS); d != "" {
		return d
	}
	return "1s"
}

// botPreviewEntries converts a bot message's resolved worklog into timeline
// entries for header label/preview computation, filtering hook telemetry noise
// exactly like the full timeline without needing text offsets.
func botPreviewEntries(m bots.BotMessage) []botTimelineEntry {
	rawEntries := m.ResolvedWorklog()
	if len(rawEntries) == 0 {
		return nil
	}
	hasSubstantive := false
	for _, e := range rawEntries {
		if e.Kind == bots.WorklogKindThinking || !isHookTelemetryTool(e.Tool.Label) {
			hasSubstantive = true
			break
		}
	}
	entries := make([]botTimelineEntry, 0, len(rawEntries))
	for i, e := range rawEntries {
		if hasSubstantive && e.Kind == bots.WorklogKindTool && isHookTelemetryTool(e.Tool.Label) {
			continue
		}
		var id string
		switch {
		case e.Kind == bots.WorklogKindTool && e.Tool.ID != "":
			id = "tool-" + e.Tool.ID
		case e.Kind == bots.WorklogKindThinking && e.BlockID != "":
			id = "think-" + e.BlockID
		default:
			id = fmt.Sprintf("e-%s-%d", e.Kind, i)
		}
		entries = append(entries, botTimelineEntry{id: id, kind: e.Kind, text: e.Text, tool: e.Tool})
	}
	return entries
}

// botWorkActivityPreview resolves the most recent still-running (or latest
// completed while the turn keeps working) tool label from a bot message's
// resolved worklog. Workdir swaps in path relativization exactly like the
// group-level preview, and remote transcripts pass workdir == "".
func (a *App) botWorkActivityPreview(m bots.BotMessage, workdir string) string {
	prev := a.renderingWorktreePath
	a.renderingWorktreePath = workdir
	defer func() { a.renderingWorktreePath = prev }()
	g := botEntriesToToolCallGroup(botPreviewEntries(m), true)
	return a.activeWorkPreview(&g)
}

// botWorkStatusLabel composes the work-log header label: live turns answer
// "working · elapsed · current activity", finished turns keep "worked for Xs".
func (a *App) botWorkStatusLabel(m bots.BotMessage, workdir string, liveElapsed time.Duration) string {
	if !m.Streaming {
		return a.tf("chat.workedFor", map[string]any{"duration": botWorkDurationLabel(m.DurationMS)})
	}
	if liveElapsed <= 0 {
		return a.t("chat.working")
	}
	elapsed := formatRunningElapsed(liveElapsed)
	if act := a.botWorkActivityPreview(m, workdir); act != "" {
		return a.tf("chat.workingElapsedActivity", map[string]any{"elapsed": elapsed, "activity": act})
	}
	return a.tf("chat.workingElapsed", map[string]any{"elapsed": elapsed})
}

func (a *App) renderBotWorkStatusHeader(pal components.Palette, m bots.BotMessage, workdir string) {
	label := a.botWorkStatusLabel(m, workdir, time.Since(m.CreatedAt))
	streaming := m.Streaming
	ui.Row().Style(
		s.Width(s.Fill), s.Padding(0, 0, 6, 0),
		s.BorderColor(pal.BorderSubtle), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0),
	).Children(func() {
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Padding(3, 6, 3, 2)).Children(func() {
			if streaming {
				components.TextShimmer(pal, label, false, 12, 400)
			} else {
				ui.Text(label).Style(s.FontSize(12), s.TextColor(pal.TextMuted), s.SingleLine(true), s.MinWidth(0))
			}
		})
	})
}

func (a *App) renderBotWorkStatusReactive(
	pal components.Palette,
	msgID string,
	trackRev func(),
	lookup func() (bots.BotMessage, string, bool),
	runActivity func() (botRunActivity, bool),
) {
	show := ui.NewMemo(func() bool {
		trackRev()
		m, _, ok := lookup()
		if !ok {
			return false
		}
		return m.Streaming || botMessageHasActivity(m)
	})
	live := ui.NewMemo(func() bool {
		trackRev()
		m, _, ok := lookup()
		return ok && m.Streaming
	})
	elapsedSig := bindLiveElapsed(trackRev, func() time.Time {
		m, _, ok := lookup()
		if !ok {
			return time.Time{}
		}
		return m.CreatedAt
	}, func() bool {
		m, _, ok := lookup()
		return ok && m.Streaming
	})
	activity := ui.NewMemo(func() string {
		trackRev()
		_ = a.sig.locale.Get()
		m, workdir, ok := lookup()
		if !ok || !m.Streaming {
			return ""
		}
		return a.botWorkActivityPreview(m, workdir)
	})
	label := ui.NewMemo(func() string {
		trackRev()
		_ = a.sig.locale.Get()
		m, _, ok := lookup()
		if !ok {
			return ""
		}
		if !m.Streaming {
			return a.tf("chat.workedFor", map[string]any{"duration": botWorkDurationLabel(m.DurationMS)})
		}
		elapsed := elapsedSig.Get()
		if elapsed == "" {
			return a.t("chat.working")
		}
		if act := activity.Get(); act != "" {
			return a.tf("chat.workingElapsedActivity", map[string]any{"elapsed": elapsed, "activity": act})
		}
		return a.tf("chat.workingElapsed", map[string]any{"elapsed": elapsed})
	})

	ui.Show(show, func() {
		ui.Row().Key("bot-work-status-"+msgID).Style(
			s.Width(s.Fill), s.Padding(0, 0, 6, 0),
			s.BorderColor(pal.BorderSubtle), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0),
		).Children(func() {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Padding(3, 6, 3, 2)).Children(func() {
				ui.Show(live, func() {
					components.TextShimmer(pal, label, false, 12, 400)
				}, func() {
					ui.Text(label).Style(s.FontSize(12), s.TextColor(pal.TextMuted), s.SingleLine(true), s.MinWidth(0))
				})
			})
			// Freshness slot for desktop-owned runs; resident/remote runs pass no
			// activity getter and render nothing here.
			ui.Show(func() bool { return live.Get() && runActivity != nil }, func() {
				freshSig := bindFreshnessSecs(trackRev, func() time.Time {
					if act, ok := runActivity(); ok && !act.at.IsZero() {
						return act.at
					}
					return time.Time{}
				}, func() bool { return live.Get() })
				a.renderWorkFreshness(pal, freshSig)
			})
		})
	})
}

func (a *App) renderBotTimelineRailContent(pal components.Palette, msgID string, entries []botTimelineEntry, streaming bool, workdir string) {
	prevWorkdir := a.renderingWorktreePath
	a.renderingWorktreePath = workdir
	defer func() { a.renderingWorktreePath = prevWorkdir }()

	ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		for i, entry := range entries {
			switch entry.kind {
			case bots.WorklogKindThinking:
				ui.Row().Key(fmt.Sprintf("wl-think-%s-%s-%d", msgID, entry.id, i)).Style(
					s.Width(s.Fill), s.Align(s.Start), s.Gap(7), s.Padding(3, 6),
				).Children(func() {
					ui.Icon(icons.brain).Style(s.FontSize(12), s.TextColor(pal.TextMuted), s.AlignSelf(s.Start), s.Margin(2, 0, 0, 0), s.NoShrink(true))
					ui.Text(entry.text).Selectable().Style(
						s.FontSize(11.5), s.TextColor(pal.TextSecondary), s.Grow(1), s.MinWidth(0),
					)
				})
			case bots.WorklogKindTool:
				item := botToolCallToItem(entry.tool, streaming, entry.id)
				disp := a.resolveToolDisplay(item)
				ic := toolIconFor(disp.Kind, disp.Action)
				icColor := pal.TextMuted
				if item.Failed {
					icColor = pal.Danger
				}
				// Remote bot worklogs pass workdir == "" and must never resolve local image paths.
				showImages := workdir != "" && len(item.Images) > 0
				hasDetail := disp.ExpandedDetail != "" || showImages
				rowKey := fmt.Sprintf("wl-step-%s-%s-%d", msgID, entry.id, i)

				renderHeaderBody := func(openSig *ui.Signal[bool]) {
					ui.Row().Style(s.Gap(7), s.Align(s.Center), s.Grow(1), s.MinWidth(0)).Children(func() {
						ui.Icon(ic).Style(s.FontSize(12), s.TextColor(icColor), s.NoShrink(true))
						if item.Running {
							fs := float32(12)
							if disp.TargetMono && disp.Verb == "" {
								fs = 11.5
							}
							if worker := firstDetailLine(item.Detail); item.Kind == "subagent" && worker != "" {
								// A running sub-agent gets a two-line header so delegated
								// work surfaces its live inner activity in the bot rail too.
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
									components.TextShimmer(pal, disp.AccessibleLabel, false, 12, 400).Style(s.MinWidth(0))
									components.TextShimmer(pal, worker, false, 11.5, 400).Style(s.MinWidth(0))
								})
							} else {
								components.TextShimmer(pal, disp.AccessibleLabel, disp.TargetMono && disp.Verb == "", fs, 400).Style(s.Grow(1), s.MinWidth(0))
							}
						} else if disp.FileRef != nil {
							ref := disp.FileRef
							if disp.Verb != "" {
								ui.Text(disp.Verb).Style(s.FontSize(12), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextMuted), s.SingleLine(true), s.NoShrink(true))
							}
							ui.Row().Style(s.Gap(5), s.Align(s.Center), s.Grow(1), s.MinWidth(0)).Children(func() {
								renderFileTypeBadge(pal, ref.Name)
								nameAttrs := []s.Attr{s.FontSize(12), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text), s.SingleLine(true), s.MinWidth(0)}
								if ref.Dir != "" && len(ref.Name) <= 40 {
									nameAttrs = append(nameAttrs, s.NoShrink(true))
								}
								ui.Text(ref.Name).Style(nameAttrs...)
								if ref.LineAnchor != "" {
									ui.Text(ref.LineAnchor).Style(s.FontSize(11.5), s.TextColor(pal.TextMuted), s.SingleLine(true), s.NoShrink(true))
								}
								if ref.Dir != "" {
									ui.Text(ref.Dir).Style(s.FontSize(11), s.TextColor(pal.TextMuted.Alpha(0.75)), s.SingleLine(true), s.MinWidth(0))
								}
							})
						} else if disp.Verb != "" && disp.Target != "" {
							ui.Text(disp.Verb).Style(s.FontSize(12), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextMuted), s.SingleLine(true), s.NoShrink(true))
							targetCol := pal.TextSecondary
							if disp.TargetPrimary {
								targetCol = pal.Text
							}
							targetAttrs := []s.Attr{s.FontSize(12), s.TextColor(targetCol), s.SingleLine(true), s.Grow(1), s.MinWidth(0)}
							if disp.TargetMono {
								targetAttrs = append(targetAttrs, s.Font(pal.EffectiveMonoFont()), s.FontSize(11.5))
							}
							ui.Text(disp.Target).Style(targetAttrs...)
						} else {
							lbl := disp.Verb
							if lbl == "" {
								lbl = disp.Target
							}
							lblCol := pal.TextSecondary
							if disp.TargetPrimary {
								lblCol = pal.Text
							}
							lblAttrs := []s.Attr{s.FontSize(12), s.TextColor(lblCol), s.SingleLine(true), s.Grow(1), s.MinWidth(0)}
							if disp.TargetMono && disp.Verb == "" {
								lblAttrs = append(lblAttrs, s.Font(pal.EffectiveMonoFont()), s.FontSize(11.5))
							}
							ui.Text(lbl).Style(lblAttrs...)
						}
					})
					ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
						if item.Running {
							ui.Spinner().Style(s.FontSize(11), s.TextColor(pal.TextMuted), s.NoShrink(true))
						} else if item.Failed {
							ui.Text(a.t("chat.toolFailed")).Style(
								s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.Danger), s.SingleLine(true), s.NoShrink(true),
							)
						}
						if openSig != nil {
							components.AnimatedChevron(icons.chevronR, openSig, 11, pal.TextMuted)
						}
					})
				}

				if !hasDetail {
					ui.Row().Key(rowKey).Style(
						s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.Padding(3, 6),
					).Children(func() {
						renderHeaderBody(nil)
					})
					continue
				}

				toolKey := msgID + "::" + entry.id
				openSig := ui.NewSignal(a.isBotToolExpanded(toolKey))
				detailText := disp.ExpandedDetail
				images := item.Images
				ui.Column().Key(rowKey).Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
					ui.ButtonBase().Key(rowKey+"-btn").Label(disp.AccessibleLabel).Style(
						s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.Padding(3, 6),
						s.Radius(7), s.Cursor(s.CursorPointer), s.Hover(s.Background(pal.SurfaceHover)),
						components.HoverTransition,
					).OnClick(func() {
						next := !openSig.Peek()
						a.setBotToolExpanded(toolKey, next)
						openSig.Set(next)
					}).Children(func() {
						renderHeaderBody(openSig)
					})
					ui.Show(openSig, func() {
						ui.Box().Key(rowKey+"-card").Style(s.Padding(4, 0, 8, 22), s.Width(s.Fill), components.DisclosureTransition).Children(func() {
							ui.Box().Style(
								s.Width(s.Fill), s.Radius(10), s.Background(pal.Stage),
								s.BorderWidth(1), s.BorderColor(pal.BorderSubtle), s.Overflow(s.Clip),
							).Children(func() {
								ui.ScrollView().Key(rowKey+"-out").Style(s.MaxHeight(220), s.Width(s.Fill), s.Padding(10, 12)).Children(func() {
									if detailText != "" {
										ui.Text(detailText).
											Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(11), s.LineHeight(1.45), s.TextColor(pal.TextSecondary)).
											Selectable()
									}
									if showImages {
										a.renderToolImages(pal, images)
									}
								})
							})
						})
					})
				})
			}
		}
	})
}

type botTimelineGroupBodySnap struct {
	locale     string
	workdir    string
	streaming  bool
	entriesKey string
}

func snapshotBotTimelineEntries(entries []botTimelineEntry) string {
	parts := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.kind == bots.WorklogKindThinking {
			parts = append(parts, "T|"+entry.id+"|"+entry.text)
		} else {
			tc := entry.tool
			parts = append(parts, fmt.Sprintf("C|%s|%s|%s|%s|%s|%s|%s|%s|%s|%v|%v",
				tc.ID, tc.Label, tc.Command, tc.Kind, tc.Action, tc.Target, tc.Summary, tc.Output, strings.Join(tc.Images, ","), tc.Done, tc.Failed))
		}
	}
	return strings.Join(parts, "\x00")
}

// renderBotTimelineGroupsReactive mounts interleaved prose and collapsible
// activity groups matching the main chat timeline. Each group's toggle button
// stays mounted inside ui.ForStore across streaming deltas so hover highlights
// never flicker.
func (a *App) renderBotTimelineGroupsReactive(
	pal components.Palette,
	msgID string,
	trackRev func(),
	lookup func() (bots.BotMessage, string, string, string, bool), // (msg, rawText, bodyText, workdir, ok)
	isExpanded func(groupKey string, isFirst bool) bool,
	onToggle func(groupKey string, isFirst bool),
	renderProse func(text string, workdir string),
) {
	groups := ui.NewMemoFunc(func() []botActivityGroup {
		trackRev()
		m, rawText, bodyText, _, ok := lookup()
		if !ok {
			return nil
		}
		return buildBotTimeline(m, rawText, bodyText).groups
	}, equalBotActivityGroups)

	collapseLabel := ui.NewMemo(func() string {
		_ = a.sig.locale.Get()
		return a.t("bots.worklog.collapse")
	})

	ui.ForStore(groups, func(g botActivityGroup) string {
		return g.id
	}, func(g *ui.Store[botActivityGroup]) {
		groupID := g.Peek().id
		groupKey := botWorklogGroupKey(msgID, groupID)

		preceding := ui.NewMemo(func() string { return g.Get().prose })
		ui.DynamicOn(func() struct{ text, workdir string } {
			trackRev()
			_, _, _, workdir, ok := lookup()
			if !ok {
				return struct{ text, workdir string }{}
			}
			return struct{ text, workdir string }{text: preceding.Get(), workdir: workdir}
		}, func(p struct{ text, workdir string }) {
			if strings.TrimSpace(p.text) != "" {
				renderProse(p.text, p.workdir)
			}
		})

		reasoningOnly := ui.NewMemo(func() bool {
			return botGroupIsReasoningOnly(g.Get().entries)
		})
		open := ui.NewMemo(func() bool {
			trackRev()
			return isExpanded(groupKey, g.Get().index == 0)
		})
		label := ui.NewMemo(func() string {
			trackRev()
			_ = a.sig.locale.Get()
			m, _, _, _, ok := lookup()
			streaming := ok && m.Streaming
			return a.botActivityGroupLabel(g.Get().entries, streaming)
		})
		preview := ui.NewMemo(func() string {
			trackRev()
			_ = a.sig.locale.Get()
			m, _, _, workdir, ok := lookup()
			if !ok || !m.Streaming || open.Get() {
				return ""
			}
			return a.botActivityGroupPreview(g.Get().entries, true, workdir)
		})

		toggle := func() {
			if onToggle != nil {
				onToggle(groupKey, g.Peek().index == 0)
			}
		}

		ui.Column().Key("worklog-"+groupKey).Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
			hdr := ui.ButtonBase().Key("worklog-toggle-"+groupKey).Label(label).Style(
				s.Width(s.Fill),
				s.Justify(s.Start),
				s.Padding(3, 8, 3, 2),
				s.Radius(7),
				s.Gap(8),
				s.Align(s.Center),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(pal.SurfaceHover)),
				components.HoverTransition,
			).OnClick(toggle)
			hdr.Children(func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
					ui.Show(reasoningOnly, func() {
						ui.Icon(icons.brain).Style(s.FontSize(12), s.TextColor(pal.TextMuted), s.NoShrink(true))
					}, func() {
						ui.Icon(icons.wrench).Style(s.FontSize(13), s.TextColor(pal.TextMuted), s.NoShrink(true))
					})
					ui.Text(label).Style(s.FontSize(12), s.TextColor(pal.TextMuted), s.SingleLine(true), s.MinWidth(0))
					components.AnimatedChevron(icons.chevronR, open, 11, pal.TextMuted)
				})
				ui.Show(func() bool { return preview.Get() != "" }, func() {
					components.TextShimmer(pal, preview, true, 11.5, 400).Style(s.Grow(1), s.MinWidth(0))
				})
			})

			ui.Show(open, func() {
				ui.Column().Key("worklog-rail-"+groupKey).Style(
					s.Width(s.Fill), s.Margin(2, 0, 2, 6), s.Padding(2, 0, 2, 12),
					s.BorderColor(pal.BorderSubtle), s.Gap(6), s.BorderWidth(0, 0, 0, 1),
					components.DisclosureTransition,
				).Children(func() {
					ui.DynamicOn(func() botTimelineGroupBodySnap {
						trackRev()
						m, _, _, workdir, ok := lookup()
						return botTimelineGroupBodySnap{
							locale:     a.sig.locale.Get(),
							workdir:    workdir,
							streaming:  ok && m.Streaming,
							entriesKey: snapshotBotTimelineEntries(g.Get().entries),
						}
					}, func(snap botTimelineGroupBodySnap) {
						a.renderBotTimelineRailContent(pal, msgID, g.Peek().entries, snap.streaming, snap.workdir)
					})
					renderBotWorklogBottomCollapse(pal, groupKey, collapseLabel, toggle)
				})
			})
		})
	})
}

// renderBotTimelineStatic renders the same chat-style interleaved timeline for
// non-reactive group transcripts (local and remote bot group chats).
func (a *App) renderBotTimelineStatic(
	pal components.Palette,
	m bots.BotMessage,
	rawText, bodyText, workdir string,
	expandedMap map[string]bool,
	onToggle func(),
	renderProse func(text string),
) string {
	tl := buildBotTimeline(m, rawText, bodyText)
	if m.Streaming || len(tl.groups) > 0 || botMessageHasActivity(m) {
		a.renderBotWorkStatusHeader(pal, m, workdir)
	}
	for i, g := range tl.groups {
		if strings.TrimSpace(g.prose) != "" {
			renderProse(g.prose)
		}
		groupKey := botWorklogGroupKey(m.ID, g.id)
		isFirst := i == 0
		expanded := isBotWorklogGroupExpanded(expandedMap, m.ID, groupKey, isFirst)
		label := a.botActivityGroupLabel(g.entries, m.Streaming)
		preview := ""
		if !expanded {
			preview = a.botActivityGroupPreview(g.entries, m.Streaming, workdir)
		}
		toggleFn := func() {
			if expandedMap != nil {
				toggleBotWorklogGroupExpanded(expandedMap, m.ID, groupKey, isFirst)
			}
			if onToggle != nil {
				onToggle()
			}
		}
		ui.Column().Key("worklog-"+groupKey).Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
			hdr := ui.ButtonBase().Key("worklog-toggle-"+groupKey).Label(label).Style(
				s.Width(s.Fill),
				s.Justify(s.Start),
				s.Padding(3, 8, 3, 2),
				s.Radius(7),
				s.Gap(8),
				s.Align(s.Center),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(pal.SurfaceHover)),
				components.HoverTransition,
			).OnClick(toggleFn)
			hdr.Children(func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
					if botGroupIsReasoningOnly(g.entries) {
						ui.Icon(icons.brain).Style(s.FontSize(12), s.TextColor(pal.TextMuted), s.NoShrink(true))
					} else {
						ui.Icon(icons.wrench).Style(s.FontSize(13), s.TextColor(pal.TextMuted), s.NoShrink(true))
					}
					ui.Text(label).Style(s.FontSize(12), s.TextColor(pal.TextMuted), s.SingleLine(true), s.MinWidth(0))
					components.AnimatedChevron(icons.chevronR, expanded, 11, pal.TextMuted)
				})
				if preview != "" {
					components.TextShimmer(pal, preview, true, 11.5, 400).Style(s.Grow(1), s.MinWidth(0))
				}
			})
			if expanded {
				ui.Column().Key("worklog-rail-"+groupKey).Style(
					s.Width(s.Fill), s.Margin(2, 0, 2, 6), s.Padding(2, 0, 2, 12),
					s.BorderColor(pal.BorderSubtle), s.Gap(6), s.BorderWidth(0, 0, 0, 1),
					components.DisclosureTransition,
				).Children(func() {
					a.renderBotTimelineRailContent(pal, m.ID, g.entries, m.Streaming, workdir)
					renderBotWorklogBottomCollapse(pal, groupKey, a.t("bots.worklog.collapse"), toggleFn)
				})
			}
		})
	}
	return tl.tail
}

func botExpandedWorklogKey(expanded map[string]bool, msgID string) string {
	if len(expanded) == 0 {
		return ""
	}
	prefix := msgID + "::"
	var keys []string
	if expanded[msgID] {
		keys = append(keys, msgID)
	}
	for k, v := range expanded {
		if v && strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return ""
	}
	slices.Sort(keys)
	return strings.Join(keys, ",")
}
