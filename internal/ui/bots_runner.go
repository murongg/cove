package coveui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"cove/internal/agent"
	"cove/internal/bots"
	"cove/internal/core"
	"cove/internal/git"
	"cove/internal/i18n"
)

type botRunEntry struct {
	id        uint64
	cancel    context.CancelFunc
	startedAt time.Time
}

// botRunActivity snapshots what a live bot run is doing right now for sidebar
// rows and work-log headers. Runtime-only state; never persisted.
type botRunActivity struct {
	startedAt time.Time
	label     string
	at        time.Time // last tool event time, for freshness indicators
}

type botActiveRuns struct {
	mu        sync.Mutex
	nextID    uint64
	cancels   map[string]botRunEntry
	activity  map[string]botRunActivity
	approvals map[string]func(bool)
}

func (r *botActiveRuns) setApproval(key string, fn func(bool)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.approvals == nil {
		r.approvals = make(map[string]func(bool))
	}
	r.approvals[key] = fn
}

func (r *botActiveRuns) resolveApproval(key string, allow bool) bool {
	r.mu.Lock()
	fn := r.approvals[key]
	delete(r.approvals, key)
	r.mu.Unlock()
	if fn != nil {
		fn(allow)
		return true
	}
	return false
}

// isSafeBotCommandString reports whether a shell command string is a single,
// unchained `cove automations ...` or `cove bot ...` self-management CLI call.
func isSafeBotCommandString(cmd string) bool {
	cmd = strings.TrimSpace(cmd)
	if !strings.HasPrefix(cmd, "cove automations ") && !strings.HasPrefix(cmd, "cove bot ") {
		return false
	}
	// Strip a harmless trailing stderr-to-stdout redirect that CLIs like Claude
	// commonly append (`cove automations create ... 2>&1`) before rejecting shell chaining.
	cmd = strings.TrimSpace(strings.TrimSuffix(cmd, "2>&1"))
	// Reject shell chaining/subshell injection so untrusted input cannot piggyback extra commands.
	for _, bad := range []string{"&&", "||", ";", "|", "`", "$(", "\n", "\r", ">", "<"} {
		if strings.Contains(cmd, bad) {
			return false
		}
	}
	return true
}

// isSafeBotCLICommand reports whether a bidirectional tool approval request is a
// single, unchained `cove automations ...` or `cove bot ...` self-management CLI call.
func isSafeBotCLICommand(ev agent.Event) bool {
	cmd := strings.TrimSpace(ev.ToolCommand)
	if cmd == "" {
		for _, p := range ev.ApprovalParams {
			k := strings.ToLower(strings.TrimSpace(p.Key))
			if k == "command" || k == "cmd" {
				cmd = strings.TrimSpace(p.Value)
				break
			}
		}
	}
	if cmd == "" {
		cmd = strings.TrimSpace(ev.ApprovalHeadline)
	}
	return isSafeBotCommandString(cmd)
}

func (r *botActiveRuns) set(key string, cancel context.CancelFunc) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancels == nil {
		r.cancels = make(map[string]botRunEntry)
	}
	if prev, ok := r.cancels[key]; ok && prev.cancel != nil {
		prev.cancel()
	}
	r.nextID++
	id := r.nextID
	startedAt := time.Now()
	r.cancels[key] = botRunEntry{id: id, cancel: cancel, startedAt: startedAt}
	if r.activity == nil {
		r.activity = make(map[string]botRunActivity)
	}
	r.activity[key] = botRunActivity{startedAt: startedAt, at: startedAt}
	return id
}

// setActivity records the latest tool activity label for a live run. Events
// arrive on agent goroutines; the snapshot is read on the UI thread.
func (r *botActiveRuns) setActivity(key, label string) {
	if label == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	act, ok := r.activity[key]
	if !ok {
		return // run already finished and was reaped
	}
	act.label = label
	act.at = time.Now()
	r.activity[key] = act
}

func (r *botActiveRuns) snapshotActivity(key string) (botRunActivity, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	act, ok := r.activity[key]
	return act, ok
}

func (r *botActiveRuns) clear(key string, id uint64, ctx context.Context) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	// A cancelled or steered run may already have been replaced under the same key.
	if ctx.Err() != nil {
		return false
	}
	cur, ok := r.cancels[key]
	if !ok || cur.id != id {
		return false
	}
	delete(r.cancels, key)
	delete(r.activity, key)
	return true
}

func (r *botActiveRuns) cancel(key string) bool {
	r.mu.Lock()
	entry, ok := r.cancels[key]
	delete(r.cancels, key)
	delete(r.activity, key)
	r.mu.Unlock()
	if ok && entry.cancel != nil {
		entry.cancel()
		return true
	}
	return false
}

func (r *botActiveRuns) isRunning(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.cancels[key]
	return ok
}

func (r *botActiveRuns) cancelMatching(substr string) {
	if substr == "" {
		return
	}
	r.mu.Lock()
	var toCancel []context.CancelFunc
	for k, entry := range r.cancels {
		if strings.Contains(k, substr) {
			if entry.cancel != nil {
				toCancel = append(toCancel, entry.cancel)
			}
			delete(r.cancels, k)
		}
	}
	r.mu.Unlock()
	for _, fn := range toCancel {
		fn()
	}
}

func (r *botActiveRuns) activeResidentKeys() []string {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.cancels) == 0 {
		return nil
	}
	chatPrefix := fmt.Sprintf("%d:", botViewChat)
	wkPrefix := fmt.Sprintf("%d:", botViewWorker)
	grpPrefix := fmt.Sprintf("%d:", botViewGroup)
	out := make([]string, 0, len(r.cancels))
	for k := range r.cancels {
		switch {
		case strings.HasPrefix(k, chatPrefix):
			if rest := strings.TrimPrefix(k, chatPrefix); rest != "" {
				out = append(out, "chat:"+rest)
			}
		case strings.HasPrefix(k, wkPrefix):
			if rest := strings.TrimPrefix(k, wkPrefix); rest != "" {
				out = append(out, "wk:"+rest)
			}
		case strings.HasPrefix(k, grpPrefix):
			if rest := strings.TrimPrefix(k, grpPrefix); rest != "" {
				out = append(out, "grp:"+rest)
			}
		}
	}
	slices.Sort(out)
	return out
}

func (r *botActiveRuns) cancelResidentKey(resKey string) bool {
	if r == nil || strings.TrimSpace(resKey) == "" {
		return false
	}
	if strings.HasPrefix(resKey, "grp:") && strings.HasSuffix(resKey, ":") {
		prefix := fmt.Sprintf("%d:%s", botViewGroup, strings.TrimPrefix(resKey, "grp:"))
		r.mu.Lock()
		var toCancel []context.CancelFunc
		for k, entry := range r.cancels {
			if strings.HasPrefix(k, prefix) {
				if entry.cancel != nil {
					toCancel = append(toCancel, entry.cancel)
				}
				delete(r.cancels, k)
			}
		}
		r.mu.Unlock()
		for _, fn := range toCancel {
			fn()
		}
		return len(toCancel) > 0
	}
	var dk string
	switch {
	case strings.HasPrefix(resKey, "chat:"):
		dk = fmt.Sprintf("%d:%s", botViewChat, strings.TrimPrefix(resKey, "chat:"))
	case strings.HasPrefix(resKey, "wk:"):
		dk = fmt.Sprintf("%d:%s", botViewWorker, strings.TrimPrefix(resKey, "wk:"))
	case strings.HasPrefix(resKey, "grp:"):
		dk = fmt.Sprintf("%d:%s", botViewGroup, strings.TrimPrefix(resKey, "grp:"))
	default:
		return false
	}
	return r.cancel(dk)
}

func (a *App) botRunKey(kind botViewKind, id string) string {
	return fmt.Sprintf("%d:%s", kind, id)
}

func (a *App) desktopKeyFromResidentBotRun(resKey string) (string, bool) {
	switch {
	case strings.HasPrefix(resKey, "chat:"):
		rest := strings.TrimPrefix(resKey, "chat:")
		if rest != "" {
			return a.botRunKey(botViewChat, rest), true
		}
	case strings.HasPrefix(resKey, "wk:"):
		rest := strings.TrimPrefix(resKey, "wk:")
		if rest != "" {
			return a.botRunKey(botViewWorker, rest), true
		}
	case strings.HasPrefix(resKey, "grp:"):
		rest := strings.TrimPrefix(resKey, "grp:")
		if rest != "" {
			return a.botRunKey(botViewGroup, rest), true
		}
	}
	return "", false
}

func isLatestGroupBotAssistant(msgs []bots.BotMessage, idx int) bool {
	if idx < 0 || idx >= len(msgs) {
		return false
	}
	m := msgs[idx]
	if m.Kind != "assistant" || m.Failed || m.BotID == "" {
		return false
	}
	for j := len(msgs) - 1; j > idx; j-- {
		if msgs[j].Kind == "assistant" && msgs[j].BotID == m.BotID {
			return false
		}
	}
	return true
}

func (a *App) isResidentBotRunActive(key string) bool {
	if a.bots == nil || len(a.bots.residentRuns) == 0 {
		return false
	}
	_, ok := a.bots.residentRuns[key]
	return ok
}

func (a *App) applyResidentBotRuns(resKeys []string) bool {
	st := a.bots
	if st == nil {
		if len(resKeys) == 0 {
			return false
		}
		st = a.ensureBotsState()
	}
	next := make(map[string]string, len(resKeys))
	for _, rk := range resKeys {
		if dk, ok := a.desktopKeyFromResidentBotRun(rk); ok {
			next[dk] = rk
		}
	}
	changed := len(next) != len(st.residentRuns)
	var finished []string
	for dk, rk := range st.residentRuns {
		if next[dk] != rk {
			changed = true
		}
		if _, still := next[dk]; !still {
			finished = append(finished, dk)
		}
	}
	if !changed {
		return false
	}
	st.residentRuns = next
	// If desktop queued a follow-up while resident owned the turn, drain it now.
	drainedGroups := map[string]bool{}
	for _, dk := range finished {
		if rest, ok := strings.CutPrefix(dk, fmt.Sprintf("%d:", botViewGroup)); ok {
			if groupID, _, hasBot := strings.Cut(rest, ":"); hasBot && groupID != "" && !drainedGroups[groupID] {
				drainedGroups[groupID] = true
				grpKey := a.botRunKey(botViewGroup, groupID)
				if len(st.queues[grpKey]) > 0 && st.mgr != nil {
					if grp := st.mgr.GroupByID(groupID); grp != nil && !a.isBotGroupActive(grp) {
						a.drainBotGroupQueue(groupID)
					}
				}
			}
			continue
		}
		if len(st.queues[dk]) == 0 || a.isBotRunActive(dk) {
			continue
		}
		if rest, ok := strings.CutPrefix(dk, fmt.Sprintf("%d:", botViewChat)); ok {
			if botID, chatID, ok := strings.Cut(rest, ":"); ok {
				a.drainBotChatQueue(botID, chatID)
			}
		} else if wkID, ok := strings.CutPrefix(dk, fmt.Sprintf("%d:", botViewWorker)); ok {
			if st.mgr != nil {
				for _, b := range st.mgr.Bots() {
					for _, w := range b.Workers {
						if w.ID == wkID {
							a.drainBotWorkerQueue(b.ID, wkID)
							break
						}
					}
				}
			}
		}
	}
	return true
}

func (a *App) isBotRunActive(key string) bool {
	if a.bots == nil {
		return false
	}
	if a.bots.runs.isRunning(key) {
		return true
	}
	return a.isResidentBotRunActive(key)
}

func (a *App) cancelBotRun(key string) {
	if a.bots == nil {
		return
	}
	if a.bots.runs.cancel(key) {
		a.markBots()
		return
	}
	if resKey, ok := a.bots.residentRuns[key]; ok && a.resident != nil && a.resident.client != nil {
		client := a.resident.client
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = client.CancelBotRun(ctx, resKey)
		}()
	}
}

func parseBotProvider(raw string) agent.Provider {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "claude", "claude code":
		return agent.ProviderClaude
	case "codex", "codex cli":
		return agent.ProviderCodex
	case "antigravity", "agy":
		return agent.ProviderAntigravity
	case "mimo", "mimocode", "mimo code":
		return agent.ProviderMiMoCode
	case "opencode":
		return agent.ProviderOpenCode
	case "hermes":
		return agent.ProviderHermes
	case "zcode":
		return agent.ProviderZCode
	case "pi":
		return agent.ProviderPi
	case "grok":
		return agent.ProviderGrok
	case "kimi":
		return agent.ProviderKimi
	case "droid":
		return agent.ProviderDroid
	case "cursor":
		return agent.ProviderCursor
	case "copilot":
		return agent.ProviderCopilot
	case "qwen":
		return agent.ProviderQwen
	case "kiro":
		return agent.ProviderKiro
	case "cline":
		return agent.ProviderCline
	default:
		if strings.TrimSpace(raw) != "" {
			return agent.Provider(strings.ToLower(strings.TrimSpace(raw)))
		}
		return agent.ProviderClaude
	}
}

// buildBotTurnPrompt injects the bot's SOUL.md, MEMORY.md, optional previous-session
// handover summary, and allowed repo context on the first turn of a fresh CLI session
// so every provider embodies the Bot identity.
func buildBotTurnPrompt(b *bots.Bot, locale, userText string, isFirstTurn bool, handover ...string) string {
	if !isFirstTurn || b == nil {
		return userText
	}
	var sb strings.Builder
	sb.WriteString("You are acting as a persistent Cove Bot.\n")
	if strings.TrimSpace(b.Soul) != "" {
		sb.WriteString("\n<bot_soul>\n")
		sb.WriteString(strings.TrimSpace(b.Soul))
		sb.WriteString("\n</bot_soul>\n")
	}
	if len(b.Memories) > 0 {
		sb.WriteString("\n<bot_memory>\n")
		for _, m := range b.Memories {
			sb.WriteString("- [")
			sb.WriteString(m.Date)
			sb.WriteString("] ")
			sb.WriteString(m.Fact)
			sb.WriteByte('\n')
		}
		sb.WriteString("</bot_memory>\n")
	}
	if len(handover) > 0 && strings.TrimSpace(handover[0]) != "" {
		sb.WriteString("\n<previous_session_handover>\n")
		sb.WriteString(strings.TrimSpace(handover[0]))
		sb.WriteString("\n</previous_session_handover>\n")
	}
	if len(b.AllowedRepos) > 0 {
		sb.WriteString("\nAuthorized repositories: ")
		sb.WriteString(strings.Join(b.AllowedRepos, ", "))
		sb.WriteByte('\n')
	}
	if cliPrompt := bots.FormatConnectedCLIsPrompt(b); cliPrompt != "" {
		sb.WriteString(cliPrompt)
	}
	sb.WriteString("\nCurrent local time: ")
	sb.WriteString(time.Now().Format(time.RFC3339))
	sb.WriteString("\n")
	sb.WriteString(`
<cove_bot_cli>
You have the local ` + "`cove`" + ` CLI available in your shell (pre-configured for this bot via COVE_BOT_ID / COVE_BOT_API).
Use these commands whenever the owner asks to create/manage schedules, event triggers, reminders, memory, decision cards, worktree tasks, MCP tools, or collaborating bots—never hand-edit automations.json, connectors.json, or MEMORY.md:
- Recurring schedule: cove automations create --name "<title>" --trigger "daily|weekdays|weekly|hourly|<5-field cron>" [--time HH:MM] [--day 0-6] [--precheck "<shell cmd>"] [--silent] --prompt "<task>"
- One-shot reminder: cove automations create --name "<title>" --once --by "+10m|<RFC3339|YYYY-MM-DD HH:MM>" [--silent] --prompt "<task>"
- Local event trigger: cove automations create --name "<title>" --on "github.review_requested|github.ci_failed|linear.assigned" [--filter "owner/repo"] [--silent] --prompt "<task>"
- Manage schedules: cove automations list | edit --id <id> [--silent|--no-silent] ... | toggle --id <id> | remove --id <id> | run --id <id> (use --silent for monitoring/polling checks that should stay quiet in Home Chat when nothing requires attention)
- Memory: cove bot memory add --fact "<fact>" | list | forget --fact "<words>"
- Needs-you card: cove bot item create --title "<question>" [--detail "<context>"] [--options "Approve,Deny"] | list | reassign --id <id> --to <bot-slug|me>
- Isolated git worktree worker: cove bot worker create [--repo <repo>] --prompt "<coding task>" | list
- Connectors & MCP tools: cove bot connectors | cove bot connectors --offer <github|vercel|linear|notion|slack|...> [--reason "..."] (propose an inline Connect card in chat whenever the owner needs an unconnected service) | cove bot tools list | add --url "https://..." [--name "<name>"] | add --command "<cmd>" [--args "<args>"] [--name "<name>"] | rm --kind <kind> (MCP updates take effect automatically on the next turn without restarting the bot or resetting the session)
- Collaborate with other bots: cove bot list | cove bot ask --to <bot-slug> --prompt "<question>" | cove bot create --offer --name "<name>" --purpose "<purpose>" [--template <id>] [--provider <claude|codex|...>]
</cove_bot_cli>
`)
	if b.AutoMemory {
		sb.WriteString("\nWhen the owner shares a durable preference, repository rule, or team convention worth remembering across sessions, you may optionally include `<remember>concise fact</remember>` in your reply (or call `cove bot memory add`). Only save durable facts, never secrets.\n")
	}
	if strings.TrimSpace(locale) != "" {
		sb.WriteString("\nUser interface locale: ")
		sb.WriteString(locale)
		sb.WriteString(" (respond in the same language as the user's message).\n")
	} else {
		sb.WriteString("\nRespond directly and helpfully in the same language as the user.\n")
	}
	sb.WriteString("\nUser message:\n")
	sb.WriteString(userText)
	return sb.String()
}

// botRunActivityLabel distills a streaming agent event into a short sidebar
// activity label; empty for events that should not update the snapshot.
func botRunActivityLabel(ev agent.Event) string {
	switch ev.Kind {
	case agent.EventToolStart, agent.EventToolUpdate:
		label := strings.TrimSpace(ev.ToolSummary)
		if label == "" {
			label = strings.TrimSpace(ev.ToolTarget)
		}
		if label == "" && ev.ToolCommand != "" {
			label = strings.TrimSpace(agent.UnwrapShellCommand(ev.ToolCommand))
		}
		if label == "" {
			label = strings.TrimSpace(ev.ToolLabel)
		}
		return label
	default:
		return ""
	}
}

func (a *App) runBotStream(
	runKey, msgID, permMode string,
	req agent.RunRequest,
	prepare func(ctx context.Context, req *agent.RunRequest),
	onSession func(string),
	followUp func(sessionID, answer string),
	onUpdate func(mutate func(*bots.BotMessage), persist bool),
	onDrain func(),
) {
	ctx, cancel := context.WithCancel(context.Background())
	st := a.ensureBotsState()
	runID := st.runs.set(runKey, cancel)
	questions := &botQuestions{}
	// Locale reads register MyGo dependencies, so capture it before leaving the UI thread.
	locale := a.lang()
	a.markBots()

	go func() {
		var textMu sync.Mutex
		var streamTracker bots.BotStreamTracker
		var thinkBuf agent.TextBuffer
		var textLen int
		var lastStatus string
		var finished, failed bool
		var finishOnce sync.Once
		sessionID := req.SessionID
		defer func() {
			textMu.Lock()
			ok, sid := finished && !failed, sessionID
			textMu.Unlock()
			a.postOnUI(func() {
				defer cancel()
				defer a.markBots()
				// Release this slot and dispatch its queued answer or next queued prompt in one UI callback.
				if !st.runs.clear(runKey, runID, ctx) || !ok {
					delete(st.questions, msgID)
					return
				}
				questions.cards = slices.DeleteFunc(questions.cards, func(card *QuestionCardState) bool { return !card.ReplyAsMessage })
				if len(questions.cards) == 0 {
					delete(st.questions, msgID)
				}
				questions.send = func(text string) bool {
					if st.runs.isRunning(runKey) {
						a.showToast(a.t("status.running"))
						return false
					}
					followUp(sid, text)
					return true
				}
				if len(questions.queued) > 0 {
					questions.send(strings.Join(questions.queued, "\n\n"))
					questions.queued = nil
				}
				// Only auto-drain user-queued follow-ups when no follow-up turn was already started above.
				if onDrain != nil && !st.runs.isRunning(runKey) {
					onDrain()
				}
			})
		}()
		var handleRef *agent.RunHandle
		startedAt := time.Now()
		var lastPersist time.Time
		const streamPersistInterval = 350 * time.Millisecond
		// Periodically flush Desktop-owned streaming progress to disk so Resident
		// pushes live text, thinking, and tool calls to mobile clients over SSE.
		shouldPersistStream := func() bool {
			if lastPersist.IsZero() || time.Since(lastPersist) >= streamPersistInterval {
				lastPersist = time.Now()
				return true
			}
			return false
		}
		// Resolve Keychain secrets, OAuth refreshes, ControlEnv, and workdir off the
		// UI thread so slow MCP auth never stalls typing or submitting messages.
		if prepare != nil {
			prepare(ctx, &req)
			if ctx.Err() != nil {
				stoppedTxt := i18n.T(locale, "bots.runStopped")
				elapsedMS := time.Since(startedAt).Milliseconds()
				onUpdate(func(m *bots.BotMessage) {
					m.Streaming = false
					m.DurationMS = elapsedMS
					if strings.TrimSpace(m.Text) == "" {
						m.Text = stoppedTxt
					}
				}, true)
				return
			}
		}
		handleReady := make(chan struct{})
		a.applyAntigravityAuth(&req)
		a.applyCodexAccount(&req, a.DefaultCodexAccount)

		handle, startErr := a.Runner.Start(ctx, req, func(ev agent.Event) {
			textMu.Lock()
			defer textMu.Unlock()
			// Track what the run is doing right now for sidebar rows and headers.
			st.runs.setActivity(runKey, botRunActivityLabel(ev))
			switch ev.Kind {
			case agent.EventQuestions:
				if ev.QuestionRequest != nil && len(ev.Questions) == 0 {
					ev.QuestionRequest.Reply(nil)
					return
				}
				end := textLen
				a.postOnUI(func() {
					// A withdrawal carries no new items but still invalidates the transcript row.
					defer a.markBots()
					if len(ev.Questions) == 0 {
						return
					}
					card := newQuestionCardState(ev.Questions, true)
					card.ID = a.nextID("bot-question")
					switch {
					case ev.AsyncQuestionID != "":
						card.ReplyAsMessage = true
						card.SourceText, card.SourceEnd = ev.Text, end
					case ev.QuestionRequest != nil && ev.QuestionRequest.Pending():
						card.Responder = ev.QuestionRequest
					default:
						return
					}
					questions.cards = append(questions.cards, card)
					st.questions[msgID] = questions
				})
			case agent.EventApproval:
				apID := strings.TrimSpace(ev.ApprovalID)
				if apID == "" {
					return
				}
				autoAllow := isSafeBotCLICommand(ev) || bots.AutoAllowsApprovals(permMode, req.Provider, req.Mode)
				if autoAllow {
					go func(id string) {
						<-handleReady
						if handleRef != nil {
							handleRef.ResolveApproval(id, agent.ApprovalAllowOnce)
						}
					}(apID)
					return
				}
				// Interactive approval: surface a structured Needs-You card in the Bot chat/inbox.
				a.handleBotStreamApproval(req.ThreadID, locale, ev, func(allow bool) {
					go func(id string, ok bool) {
						<-handleReady
						if handleRef != nil {
							dec := agent.ApprovalDeny
							if ok {
								dec = agent.ApprovalAllowOnce
							}
							handleRef.ResolveApproval(id, dec)
						}
					}(apID, allow)
				})
			case agent.EventCommands:
				cmds := slices.Clone(ev.Commands)
				key := botCommandKey{provider: req.Provider, workDir: req.WorktreePath}
				a.postOnUI(func() {
					st := a.ensureBotsState()
					if st.botCommands == nil {
						st.botCommands = map[botCommandKey][]agent.SlashCommand{}
					}
					st.botCommands[key] = cmds
					a.markBots()
				})
			case agent.EventSessionConfig:
				if ev.SessionConfig != nil && len(ev.SessionConfig.Modes) > 0 && agent.UsesWorkspaceModes(req.Provider) {
					a.postOnUI(func() {
						key := modelCatalogKey{provider: Provider(req.Provider), workDir: req.WorktreePath}
						a.workspaceCatalog(key, a.CLIStatus[req.Provider]).modes = ev.SessionConfig.Modes
						a.markBots()
					})
				}
			case agent.EventSession:
				sid := strings.TrimSpace(ev.SessionID)
				if sid == "" {
					sid = strings.TrimSpace(ev.Text)
				}
				if sid != "" {
					sessionID = sid
					if onSession != nil {
						onSession(sid)
					}
				}
			case agent.EventThinking:
				if thinkBuf.Apply(ev) {
					onUpdate(func(m *bots.BotMessage) { streamTracker.ApplyThinking(m, ev) }, shouldPersistStream())
				}
			case agent.EventText:
				if ev.Text == "" && !ev.ReplaceBlock {
					break
				}
				onUpdate(func(m *bots.BotMessage) {
					if textLen == 0 && lastStatus != "" && m.Text == lastStatus {
						m.Text = ""
					}
					if streamTracker.ApplyText(m, ev) {
						textLen = len(m.Text)
					}
				}, shouldPersistStream())
			case agent.EventToolStart:
				lastPersist = time.Now()
				onUpdate(func(m *bots.BotMessage) {
					streamTracker.ApplyToolStart(m, ev, true, formatBotToolDisplay)
				}, true)
			case agent.EventToolUpdate:
				// ACP providers like OpenCode emit initial tool_call with empty
				// rawInput ("Command") and supply the actual command later on
				// tool_call_update; skip pure stdout progress chunks that carry
				// neither label/command nor semantic metadata so streaming stays cheap.
				if strings.TrimSpace(ev.ToolLabel) != "" || strings.TrimSpace(ev.ToolCommand) != "" ||
					ev.ToolAction != "" || strings.TrimSpace(ev.ToolTarget) != "" || strings.TrimSpace(ev.ToolSummary) != "" {
					onUpdate(func(m *bots.BotMessage) {
						m.ApplyToolUpdate(ev, true, formatBotToolDisplay)
					}, shouldPersistStream())
				}
			case agent.EventToolEnd:
				lastPersist = time.Now()
				onUpdate(func(m *bots.BotMessage) {
					m.ApplyToolEnd(ev, true, formatBotToolDisplay)
				}, true)
			case agent.EventToolDiscard:
				onUpdate(func(m *bots.BotMessage) {
					m.DiscardTool(ev.ToolID)
				}, shouldPersistStream())
			case agent.EventStatus:
				label := strings.TrimSpace(ev.Text)
				if ev.StatusKey != "" {
					label = strings.TrimSpace(i18n.Tf(locale, ev.StatusKey, ev.StatusArgs))
				}
				if label != "" {
					lastStatus = label
					// Surface status notices when no assistant text has arrived yet
					// (e.g. Pi /compact emitting only chat.statusContextCompacted).
					if textLen == 0 && !failed {
						onUpdate(func(m *bots.BotMessage) { m.Text = label }, shouldPersistStream())
					}
				}
			case agent.EventGoalFallback:
				failed = true
				fallback := i18n.T(locale, "goal.tuiOnly")
				onUpdate(func(m *bots.BotMessage) {
					m.Failed = true
					m.Text = fallback
				}, false)
			case agent.EventError:
				failed = true
				errMsg := strings.TrimSpace(ev.Err)
				if errMsg == "" {
					errMsg = strings.TrimSpace(ev.Text)
				}
				if errMsg != "" {
					onUpdate(func(m *bots.BotMessage) {
						m.Failed = true
						if m.Text == "" {
							m.Text = errMsg
						} else {
							m.Text += "\n\n" + errMsg
						}
					}, false)
				}
			case agent.EventDone, agent.EventTurnCompleted:
				finished = true
				failed = failed || ev.Outcome != ""
				// Providers like Claude stream-json emit both EventTurnCompleted
				// and EventDone; run persistence, <remember> extraction, and
				// auto-distill scheduling once per turn so the second event
				// never triggers a redundant distillation pass.
				finishOnce.Do(func() {
					emptyTxt := i18n.T(locale, "bots.runEmptyOutput")
					elapsedMS := time.Since(startedAt).Milliseconds()
					var finalBotID, finalText string
					onUpdate(func(m *bots.BotMessage) {
						m.Streaming = false
						m.DurationMS = elapsedMS
						for i := range m.ToolCalls {
							m.ToolCalls[i].Done = true
						}
						if strings.TrimSpace(m.Text) == "" && !m.Failed {
							if lastStatus != "" {
								m.Text = lastStatus
							} else {
								m.Text = emptyTxt
							}
						}
						finalBotID = m.BotID
						finalText = m.Text
					}, true)
					if mgr := a.ensureBotsManager(); mgr != nil {
						if finalBotID != "" && finalText != "" {
							var cleaned string
							cleaned, _ = mgr.ExtractAndSaveAutoMemories(finalBotID, finalText)
							if cleaned != finalText && cleaned != "" {
								onUpdate(func(m *bots.BotMessage) { m.Text = cleaned }, true)
							}
						}
						mgr.SyncAllSidecars()
						// Automatic memory distillation intentionally runs on context reset
						// and idle timeout (via Scheduler) rather than after every turn, so
						// one-off mid-task chatter does not flood MEMORY.md.
					}
				})
			}
		})
		if startErr != nil {
			close(handleReady)
			failTxt := i18n.Tf(locale, "bots.runStartFailed", map[string]any{"provider": string(req.Provider), "err": startErr.Error()})
			onUpdate(func(m *bots.BotMessage) {
				m.Streaming = false
				m.Failed = true
				m.Text = failTxt
			}, true)
			return
		}
		handleRef = handle
		close(handleReady)
		defer handle.Cancel()

		select {
		case <-handle.Done():
		case <-ctx.Done():
			handle.Cancel()
			<-handle.Done()
		}

		textMu.Lock()
		done := finished
		textMu.Unlock()
		if !done {
			stoppedTxt := i18n.T(locale, "bots.runStopped")
			elapsedMS := time.Since(startedAt).Milliseconds()
			onUpdate(func(m *bots.BotMessage) {
				m.Streaming = false
				m.DurationMS = elapsedMS
				for i := range m.ToolCalls {
					m.ToolCalls[i].Done = true
				}
				if strings.TrimSpace(m.Text) == "" && ctx.Err() != nil {
					m.Text = stoppedTxt
				}
			}, true)
		}
	}()
}

func (a *App) startBotChatTurn(b *bots.Bot, chatID, userText string) {
	a.startBotChatTurnWithAttachments(b, chatID, userText, nil)
}

func (a *App) startBotChatTurnWithAttachments(b *bots.Bot, chatID, userText string, atts []Attachment) {
	mgr := a.ensureBotsManager()
	if mgr == nil || b == nil {
		return
	}
	if chatID == "" && len(b.Chats) > 0 {
		chatID = b.Chats[0].ID
	}

	user, err := mgr.AppendChatMessage(b.ID, chatID, bots.BotMessage{
		Kind:        "user",
		Sender:      "Owner · Cove",
		Text:        userText,
		Attachments: botAttachmentPaths(atts),
	})
	if err == nil {
		a.markOutgoingBubble(user.ID)
		a.runBotChatReply(b, chatID, userText, atts, "")
	}
}

func botAttachmentPaths(atts []Attachment) []string {
	attPaths := make([]string, 0, len(atts))
	for _, att := range atts {
		if strings.TrimSpace(att.Path) != "" {
			attPaths = append(attPaths, att.Path)
		}
	}
	return attPaths
}

func (a *App) runBotChatReply(b *bots.Bot, chatID, userText string, atts []Attachment, history string) {
	mgr := a.ensureBotsManager()

	// Headless tests run with Runner == nil; keep deterministic synthetic replies there.
	if a.Runner == nil {
		lower := strings.ToLower(userText)
		switch {
		case strings.Contains(lower, "worktree") || strings.Contains(userText, "修复") || strings.Contains(lower, "fix"):
			a.dispatchBotWorker(b, chatID, userText)
		case strings.Contains(lower, "cron") || strings.Contains(lower, "every day") || strings.Contains(userText, "每天") || strings.Contains(userText, "定时"):
			_, _ = mgr.AddAutomation(b.ID, bots.Automation{
				Trigger:  "Schedule",
				CronExpr: "0 9 * * 1-5",
				Title:    truncateRunes(userText, 32),
				Prompt:   userText,
				Schedule: "Weekdays 09:00",
				Enabled:  true,
			})
			_, _ = mgr.AppendChatMessage(b.ID, chatID, bots.BotMessage{
				Kind:  "assistant",
				BotID: b.ID,
				Text:  a.t("bots.replyScheduled"),
			})
		default:
			_, _ = mgr.AppendChatMessage(b.ID, chatID, bots.BotMessage{
				Kind:  "assistant",
				BotID: b.ID,
				Text:  a.tf("bots.replyDefault", map[string]any{"name": b.Name, "mode": a.botPermissionLabel(b.PermissionMode)}),
			})
		}
		a.markBots()
		return
	}

	sessionID, generation := "", ""
	handover := ""
	for _, ch := range b.Chats {
		if ch.ID == chatID {
			sessionID = ch.SessionID
			generation = ch.SessionCacheGeneration
			handover = ch.HandoverSummary
			if history != "" {
				handover = strings.TrimSpace(handover + "\n" + history)
			}
			break
		}
	}
	assistantMsg, err := mgr.AppendChatMessage(b.ID, chatID, bots.BotMessage{
		Kind:      "assistant",
		BotID:     b.ID,
		Streaming: true,
	})
	if err != nil {
		return
	}

	workDir := mgr.Store().BotDir(b.Slug)
	prov := parseBotProvider(b.Provider)
	model := strings.TrimSpace(b.Model)
	if model == "" && a.DefaultModels != nil {
		model = a.DefaultModels[Provider(prov)]
	}
	promptWithFiles, imgPaths, filePaths := buildAgentPromptWithFiles(userText, atts)
	locale := a.lang()
	req := agent.RunRequest{
		Provider:               prov,
		WorktreePath:           workDir,
		Prompt:                 buildBotTurnPrompt(b, locale, promptWithFiles, sessionID == "", handover),
		SessionID:              sessionID,
		SessionCacheGeneration: generation,
		Images:                 imgPaths,
		Files:                  filePaths,
		Model:                  model,
		Effort:                 strings.TrimSpace(b.Effort),
		ServiceTier:            strings.TrimSpace(b.ServiceTier),
		Mode:                   bots.ParsePermissionMode(prov, b.PermissionMode),
		ThreadID:               "bot::" + b.ID + "::" + chatID,
	}
	if a.HookServer != nil {
		req.HookURL = a.HookServer.ThreadURL(req.ThreadID)
	}

	runKey := a.botRunKey(botViewChat, b.ID+":"+chatID)
	botID := b.ID
	msgID := assistantMsg.ID
	a.runBotStream(
		runKey, msgID, b.PermissionMode,
		req,
		func(ctx context.Context, r *agent.RunRequest) {
			_ = os.MkdirAll(r.WorktreePath, 0o700)
			r.MCPServers = mgr.ResolveMCPServersContext(ctx, botID)
			r.Environment = mgr.ControlEnv(botID, chatID, nil)
			if r.SessionID == "" {
				// Rebuild Turn-1 prompt after ResolveMCPServersContext synced disk
				// sidecars so fresh SOUL.md, MEMORY.md, and CLI connectors take effect.
				if fresh := mgr.BotByID(botID); fresh != nil {
					r.Prompt = buildBotTurnPrompt(fresh, locale, promptWithFiles, true, handover)
				}
			}
		},
		func(sid string) { _ = mgr.SetChatSessionID(botID, chatID, sid) },
		func(sid, answer string) {
			current := mgr.BotByID(botID)
			if current == nil || current.Paused || parseBotProvider(current.Provider) != prov {
				return
			}
			for _, ch := range current.Chats {
				if ch.ID == chatID && ch.SessionID == sid {
					a.startBotChatTurn(current, chatID, answer)
					return
				}
			}
		},
		func(mutate func(*bots.BotMessage), persist bool) {
			_ = mgr.UpdateChatMessage(botID, chatID, msgID, mutate, persist)
		},
		func() { a.drainBotChatQueue(botID, chatID) },
	)
}

func (a *App) startBotWorkerTurn(b *bots.Bot, workerID, userText string) {
	a.startBotWorkerTurnWithAttachments(b, workerID, userText, nil)
}

func (a *App) startBotWorkerTurnWithAttachments(b *bots.Bot, workerID, userText string, atts []Attachment) {
	mgr := a.ensureBotsManager()
	if mgr == nil || b == nil {
		return
	}
	user, _ := mgr.AppendWorkerMessage(b.ID, workerID, bots.BotMessage{
		Kind:        "user",
		Sender:      "Owner · Step in",
		Text:        userText,
		Attachments: botAttachmentPaths(atts),
	})
	a.markOutgoingBubble(user.ID)
	if a.Runner == nil {
		_, _ = mgr.AppendWorkerMessage(b.ID, workerID, bots.BotMessage{
			Kind:  "assistant",
			BotID: b.ID,
			Text:  a.t("bots.workerStepInReply"),
		})
		a.markBots()
		return
	}

	var wk *bots.BotWorker
	for i := range b.Workers {
		if b.Workers[i].ID == workerID {
			cp := b.Workers[i]
			wk = &cp
			break
		}
	}
	if wk == nil {
		return
	}
	assistantMsg, err := mgr.AppendWorkerMessage(b.ID, workerID, bots.BotMessage{
		Kind:      "assistant",
		BotID:     b.ID,
		Streaming: true,
	})
	if err != nil {
		return
	}
	workDir := wk.WorktreePath
	if workDir == "" {
		workDir = mgr.Store().BotDir(b.Slug)
	}
	prov := parseBotProvider(b.Provider)
	model := strings.TrimSpace(b.Model)
	if model == "" && a.DefaultModels != nil {
		model = a.DefaultModels[Provider(prov)]
	}
	promptWithFiles, imgPaths, filePaths := buildAgentPromptWithFiles(userText, atts)
	req := agent.RunRequest{
		Provider:     prov,
		WorktreePath: workDir,
		Prompt:       promptWithFiles,
		SessionID:    wk.SessionID,
		Images:       imgPaths,
		Files:        filePaths,
		Model:        model,
		Effort:       strings.TrimSpace(b.Effort),
		ServiceTier:  strings.TrimSpace(b.ServiceTier),
		Mode:         bots.ParsePermissionMode(prov, b.PermissionMode),
		ThreadID:     "bot-wk::" + b.ID + "::" + workerID,
	}
	if a.HookServer != nil {
		req.HookURL = a.HookServer.ThreadURL(req.ThreadID)
	}

	runKey := a.botRunKey(botViewWorker, workerID)
	botID := b.ID
	wkChatID := wk.ChatID
	msgID := assistantMsg.ID
	a.runBotStream(
		runKey, msgID, b.PermissionMode,
		req,
		func(ctx context.Context, r *agent.RunRequest) {
			_ = os.MkdirAll(r.WorktreePath, 0o700)
			r.MCPServers = mgr.ResolveMCPServersContext(ctx, botID)
			r.Environment = mgr.ControlEnv(botID, wkChatID, nil)
		},
		func(sid string) { _ = mgr.SetWorkerSessionID(botID, workerID, sid) },
		func(sid, answer string) {
			current := mgr.BotByID(botID)
			if current == nil || current.Paused || parseBotProvider(current.Provider) != prov {
				return
			}
			for _, wk := range current.Workers {
				if wk.ID == workerID && wk.SessionID == sid {
					a.startBotWorkerTurn(current, workerID, answer)
					return
				}
			}
		},
		func(mutate func(*bots.BotMessage), persist bool) {
			_ = mgr.UpdateWorkerMessage(botID, workerID, msgID, mutate, persist)
		},
		func() { a.drainBotWorkerQueue(botID, workerID) },
	)
}

func (a *App) startBotGroupTurn(groupID, userText string) {
	a.startBotGroupTurnWithAttachments(groupID, userText, nil)
}

func (a *App) startBotGroupTurnWithAttachments(groupID, userText string, atts []Attachment) {
	mgr := a.ensureBotsManager()
	if mgr == nil {
		return
	}
	attPaths := botAttachmentPaths(atts)
	if a.Runner == nil {
		_, _ = mgr.RouteGroupMessageWithAttachments(groupID, "Owner", userText, attPaths)
		a.markBots()
		return
	}

	user, _ := mgr.AppendGroupMessage(groupID, bots.BotMessage{
		Kind:        "user",
		Sender:      "Owner",
		Text:        userText,
		Attachments: attPaths,
	})
	a.markOutgoingBubble(user.ID)
	responders := mgr.ResolveGroupResponders(groupID, userText)
	for _, b := range responders {
		a.startBotGroupReplyWithAttachments(mgr, groupID, b, userText, "", atts)
	}
	a.markBots()
}

func (a *App) startBotGroupReply(mgr *bots.Manager, groupID string, b *bots.Bot, userText, sessionID string) {
	a.startBotGroupReplyWithAttachments(mgr, groupID, b, userText, sessionID, nil)
}

func (a *App) startBotGroupReplyWithAttachments(mgr *bots.Manager, groupID string, b *bots.Bot, userText, sessionID string, atts []Attachment) {
	msg, err := mgr.AppendGroupMessage(groupID, bots.BotMessage{
		Kind:      "assistant",
		BotID:     b.ID,
		Streaming: true,
	})
	if err != nil {
		return
	}
	workDir := mgr.Store().BotDir(b.Slug)
	prov := parseBotProvider(b.Provider)
	model := strings.TrimSpace(b.Model)
	if model == "" && a.DefaultModels != nil {
		model = a.DefaultModels[Provider(prov)]
	}
	promptWithFiles, imgPaths, filePaths := buildAgentPromptWithFiles(userText, atts)
	req := agent.RunRequest{
		Provider:     prov,
		WorktreePath: workDir,
		Prompt:       buildBotTurnPrompt(b, a.lang(), promptWithFiles, sessionID == ""),
		SessionID:    sessionID,
		Images:       imgPaths,
		Files:        filePaths,
		Model:        model,
		Effort:       strings.TrimSpace(b.Effort),
		ServiceTier:  strings.TrimSpace(b.ServiceTier),
		Mode:         bots.ParsePermissionMode(prov, b.PermissionMode),
		ThreadID:     "bot-grp::" + groupID + "::" + b.ID,
	}
	if a.HookServer != nil {
		req.HookURL = a.HookServer.ThreadURL(req.ThreadID)
	}
	botID := b.ID
	runKey := a.botRunKey(botViewGroup, groupID+":"+botID)
	msgID := msg.ID
	a.runBotStream(
		runKey, msgID, b.PermissionMode,
		req,
		func(ctx context.Context, r *agent.RunRequest) {
			_ = os.MkdirAll(r.WorktreePath, 0o700)
			r.MCPServers = mgr.ResolveMCPServersContext(ctx, botID)
			r.Environment = mgr.ControlEnv(botID, "", nil)
		},
		nil,
		func(sid, answer string) {
			current, group := mgr.BotByID(botID), mgr.GroupByID(groupID)
			if current == nil || current.Paused || parseBotProvider(current.Provider) != prov || group == nil || !slices.Contains(group.MemberBotIDs, botID) {
				return
			}
			// A question in a group belongs to the speaking bot, even when its answer mentions another member.
			if user, err := mgr.AppendGroupMessage(groupID, bots.BotMessage{Kind: "user", Sender: "Owner", Text: answer}); err == nil {
				a.markOutgoingBubble(user.ID)
				a.startBotGroupReply(mgr, groupID, current, answer, sid)
			}
		},
		func(mutate func(*bots.BotMessage), persist bool) {
			_ = mgr.UpdateGroupMessage(groupID, msgID, mutate, persist)
		},
		func() { a.drainBotGroupQueue(groupID) },
	)
}

// newDesktopBotExecutor returns a live AgentExecutor for Automations, Look-around
// heartbeats, and Inbound connector events when running in the desktop app.
func (a *App) newDesktopBotExecutor() bots.AgentExecutor {
	return func(ctx context.Context, b *bots.Bot, prompt, workDir string) (string, error) {
		if a.Runner == nil || b == nil {
			return "", fmt.Errorf("agent runner unavailable")
		}
		prov := parseBotProvider(b.Provider)
		model := strings.TrimSpace(b.Model)
		if model == "" && a.DefaultModels != nil {
			model = a.DefaultModels[Provider(prov)]
		}
		mgr := a.ensureBotsManager()
		homeChatID := ""
		if len(b.Chats) > 0 {
			homeChatID = b.Chats[0].ID
		}
		req := agent.RunRequest{
			Provider:     prov,
			WorktreePath: workDir,
			Prompt:       buildBotTurnPrompt(b, a.lang(), prompt, true),
			Model:        model,
			Effort:       strings.TrimSpace(b.Effort),
			ServiceTier:  strings.TrimSpace(b.ServiceTier),
			Mode:         bots.ParsePermissionMode(prov, b.PermissionMode),
			ThreadID:     "bot::" + b.ID + "::auto",
			MCPServers:   mgr.ResolveMCPServersContext(ctx, b.ID),
			Environment:  mgr.ControlEnv(b.ID, homeChatID, nil),
		}
		if a.HookServer != nil {
			req.HookURL = a.HookServer.ThreadURL(req.ThreadID)
		}
		var outMu sync.Mutex
		var outBuf agent.FinalTextCollector
		var lastErr string
		var outcome agent.TurnOutcome
		var handleRef *agent.RunHandle
		handleReady := make(chan struct{})
		a.applyAntigravityAuth(&req)
		a.applyCodexAccount(&req, a.DefaultCodexAccount)
		handle, err := a.Runner.Start(ctx, req, func(ev agent.Event) {
			outMu.Lock()
			defer outMu.Unlock()
			switch ev.Kind {
			case agent.EventQuestions:
				if ev.QuestionRequest != nil {
					ev.QuestionRequest.Reply(nil)
				}
			case agent.EventApproval:
				apID := strings.TrimSpace(ev.ApprovalID)
				if apID == "" {
					return
				}
				allow := isSafeBotCLICommand(ev) || bots.AutoAllowsApprovals(b.PermissionMode, req.Provider, req.Mode)
				go func(id string, ok bool) {
					<-handleReady
					if handleRef != nil {
						dec := agent.ApprovalDeny
						if ok {
							dec = agent.ApprovalAllowOnce
						}
						handleRef.ResolveApproval(id, dec)
					}
				}(apID, allow)
			case agent.EventText, agent.EventToolStart, agent.EventToolEnd:
				outBuf.Apply(ev)
			case agent.EventGoalFallback:
				lastErr = a.t("goal.tuiOnly")
				outcome = agent.TurnFailed
			case agent.EventError:
				msg := strings.TrimSpace(ev.Err)
				if msg == "" {
					msg = strings.TrimSpace(ev.Text)
				}
				if msg != "" {
					lastErr = msg
				} else if lastErr == "" {
					lastErr = "agent error"
				}
				if ev.Outcome != "" {
					outcome = ev.Outcome
				}
			case agent.EventDone, agent.EventTurnCompleted:
				if ev.Outcome != "" {
					outcome = ev.Outcome
				}
			}
		})
		if err != nil {
			close(handleReady)
			return "", err
		}
		handleRef = handle
		close(handleReady)
		defer handle.Cancel()
		select {
		case <-handle.Done():
		case <-ctx.Done():
			handle.Cancel()
			<-handle.Done()
			return "", ctx.Err()
		}
		outMu.Lock()
		text := strings.TrimSpace(outBuf.String())
		errStr := lastErr
		doneOutcome := outcome
		outMu.Unlock()
		// Fail even if partial text arrived before the error or terminal outcome
		// so unattended callers never treat truncated output as success.
		if errStr != "" {
			return "", fmt.Errorf("%s", errStr)
		}
		if doneOutcome != "" {
			return "", fmt.Errorf("bot turn %s", doneOutcome)
		}
		return text, nil
	}
}

// newDesktopMemoryExecutor returns a lightweight, ephemeral, tool-free AgentExecutor
// for background memory distillation and semantic tidy-up. Unlike newDesktopBotExecutor,
// it passes the JSON prompt verbatim without re-wrapping SOUL/CLI boilerplate or MCP servers.
func (a *App) newDesktopMemoryExecutor() bots.AgentExecutor {
	return func(ctx context.Context, b *bots.Bot, prompt, workDir string) (string, error) {
		if a.Runner == nil || b == nil {
			return "", fmt.Errorf("agent runner unavailable")
		}
		prov := parseBotProvider(b.Provider)
		model := strings.TrimSpace(b.Model)
		if model == "" && a.DefaultModels != nil {
			model = a.DefaultModels[Provider(prov)]
		}
		req := agent.RunRequest{
			Provider:     prov,
			WorktreePath: workDir,
			Prompt:       prompt,
			Model:        model,
			Effort:       strings.TrimSpace(b.Effort),
			ServiceTier:  strings.TrimSpace(b.ServiceTier),
			Mode:         agent.NormalizePermissionMode(prov, agent.ModePlan),
			ThreadID:     "bot::" + b.ID + "::auto",
			Ephemeral:    true,
			NoTools:      true,
		}
		var outMu sync.Mutex
		var outBuf agent.FinalTextCollector
		var lastErr string
		var outcome agent.TurnOutcome
		var handleRef *agent.RunHandle
		handleReady := make(chan struct{})
		a.applyAntigravityAuth(&req)
		a.applyCodexAccount(&req, a.DefaultCodexAccount)
		handle, err := a.Runner.Start(ctx, req, func(ev agent.Event) {
			outMu.Lock()
			defer outMu.Unlock()
			switch ev.Kind {
			case agent.EventQuestions:
				if ev.QuestionRequest != nil {
					ev.QuestionRequest.Reply(nil)
				}
			case agent.EventApproval:
				if apID := strings.TrimSpace(ev.ApprovalID); apID != "" {
					go func(id string) {
						<-handleReady
						if handleRef != nil {
							handleRef.ResolveApproval(id, agent.ApprovalDeny)
						}
					}(apID)
				}
			case agent.EventText, agent.EventToolStart, agent.EventToolEnd:
				outBuf.Apply(ev)
			case agent.EventError:
				msg := strings.TrimSpace(ev.Err)
				if msg == "" {
					msg = strings.TrimSpace(ev.Text)
				}
				if msg != "" {
					lastErr = msg
				} else if lastErr == "" {
					lastErr = "agent error"
				}
				if ev.Outcome != "" {
					outcome = ev.Outcome
				}
			case agent.EventDone, agent.EventTurnCompleted:
				if ev.Outcome != "" {
					outcome = ev.Outcome
				}
			}
		})
		if err != nil {
			close(handleReady)
			return "", err
		}
		handleRef = handle
		close(handleReady)
		defer handle.Cancel()
		select {
		case <-handle.Done():
		case <-ctx.Done():
			handle.Cancel()
			<-handle.Done()
			return "", ctx.Err()
		}
		outMu.Lock()
		text := strings.TrimSpace(outBuf.String())
		errStr := lastErr
		doneOutcome := outcome
		outMu.Unlock()
		if errStr != "" {
			return "", fmt.Errorf("%s", errStr)
		}
		if doneOutcome != "" {
			return "", fmt.Errorf("memory upkeep %s", doneOutcome)
		}
		return text, nil
	}
}

type botApprovalTarget struct {
	kindPrefix string
	botID      string
	chatID     string
	workerID   string
	groupID    string
	unattended bool
}

// parseBotApprovalTarget unpacks Cove's bot thread ID formats:
//   - "bot::<botID>::<chatID>" (or chatID == "auto" for unattended desktop jobs)
//   - "bot-wk::<botID>::<workerID>"
//   - "bot-grp::<groupID>::<botID>" (note groupID precedes botID, matching remote/bots_api.go)
func parseBotApprovalTarget(threadID string) (botApprovalTarget, bool) {
	parts := strings.SplitN(threadID, "::", 3)
	if len(parts) < 3 {
		return botApprovalTarget{}, false
	}
	prefix, p1, p2 := parts[0], strings.TrimSpace(parts[1]), strings.TrimSpace(parts[2])
	if p1 == "" || p2 == "" {
		return botApprovalTarget{}, false
	}
	switch prefix {
	case "bot":
		if p2 == "auto" {
			return botApprovalTarget{kindPrefix: prefix, botID: p1, unattended: true}, true
		}
		return botApprovalTarget{kindPrefix: prefix, botID: p1, chatID: p2}, true
	case "bot-wk":
		return botApprovalTarget{kindPrefix: prefix, botID: p1, workerID: p2}, true
	case "bot-grp":
		return botApprovalTarget{kindPrefix: prefix, groupID: p1, botID: p2}, true
	default:
		return botApprovalTarget{}, false
	}
}

func resolveBotApprovalContext(mgr *bots.Manager, b *bots.Bot, target botApprovalTarget, originSuffix string) (chatID, workerID, groupID, origin string) {
	chatID = target.chatID
	workerID = target.workerID
	groupID = target.groupID
	origin = b.Name + " · " + originSuffix
	switch target.kindPrefix {
	case "bot-wk":
		for _, w := range b.Workers {
			if w.ID == workerID {
				chatID = w.ChatID
				break
			}
		}
	case "bot-grp":
		if g := mgr.GroupByID(groupID); g != nil && strings.TrimSpace(g.Name) != "" {
			origin = b.Name + " · #" + g.Name + " · " + originSuffix
		}
	}
	if chatID == "" && len(b.Chats) > 0 {
		chatID = b.Chats[0].ID
	}
	return chatID, workerID, groupID, origin
}

func appendBotApprovalMessage(mgr *bots.Manager, b *bots.Bot, groupID, chatID, text, itemID string) {
	msg := bots.BotMessage{
		Kind:    "assistant",
		BotID:   b.ID,
		Text:    text,
		ItemRef: itemID,
	}
	if groupID != "" && mgr.GroupByID(groupID) != nil {
		_, _ = mgr.AppendGroupMessage(groupID, msg)
		return
	}
	if chatID != "" {
		_, _ = mgr.AppendChatMessage(b.ID, chatID, msg)
	}
}

// handleBotStreamApproval bridges a bidirectional CLI EventApproval (Claude
// stream-json / Codex app-server) into a Needs-You BotItem approval card.
func (a *App) handleBotStreamApproval(threadID, locale string, ev agent.Event, resolve func(bool)) {
	mgr := a.ensureBotsManager()
	if mgr == nil {
		resolve(false)
		return
	}
	target, ok := parseBotApprovalTarget(threadID)
	if !ok {
		resolve(false)
		return
	}
	b := mgr.BotByID(target.botID)
	if b == nil {
		resolve(false)
		return
	}
	headline := strings.TrimSpace(ev.ApprovalHeadline)
	if headline == "" {
		headline = strings.TrimSpace(ev.ToolLabel)
	}
	if headline == "" {
		headline = strings.TrimSpace(ev.ToolCommand)
	}
	if headline == "" {
		headline = "Tool approval"
	}
	detail := strings.TrimSpace(ev.ToolCommand)
	if detail == "" {
		for _, p := range ev.ApprovalParams {
			if p.Value != "" {
				detail = p.Key + ": " + p.Value
				break
			}
		}
	}
	if detail == "" {
		detail = strings.TrimSpace(ev.ApprovalNote)
	}
	chatID, workerID, groupID, origin := resolveBotApprovalContext(mgr, b, target, "Tool approval")
	streamKey := "stream:" + ev.ApprovalID
	a.ensureBotsState().runs.setApproval(streamKey, resolve)
	promptTitle := i18n.Tf(locale, "bots.hook.promptTitle", map[string]any{"headline": headline})
	it, err := mgr.CreateItem(b.ID, bots.BotItem{
		Kind:           bots.ItemKindApproval,
		Title:          promptTitle,
		Detail:         detail,
		Origin:         origin,
		HookApprovalID: streamKey,
		ChatID:         chatID,
		WorkerID:       workerID,
		Suggestions:    []string{i18n.T(locale, "bots.hook.allow"), i18n.T(locale, "bots.hook.deny")},
	})
	if err != nil {
		a.ensureBotsState().runs.resolveApproval(streamKey, false)
		return
	}
	appendBotApprovalMessage(mgr, b, groupID, chatID, promptTitle, it.ID)
	a.postOnUI(func() {
		a.markSidebar()
		a.markBots()
	})
}

// handleBotHookPreToolUse bridges a blocking PreToolUse hook from a running Bot
// CLI turn into a structured BotItem ("Needs you") card in the Bot chat, Inspector,
// and unified Inbox.
func (a *App) handleBotHookPreToolUse(ev agent.HookEvent) {
	resolveHook := func(allow bool) {
		// Blocking PreToolUse?wait=1 HTTP requests wait until ResolveApproval is
		// invoked; always resolve on early returns so the hook call never deadlocks.
		if ev.Blocking && ev.ApprovalID != "" && a.HookServer != nil {
			a.HookServer.ResolveApproval(ev.ApprovalID, allow)
		}
	}
	if !strings.EqualFold(ev.EventName, "pretooluse") {
		resolveHook(false)
		return
	}
	mgr := a.ensureBotsManager()
	if mgr == nil {
		resolveHook(false)
		return
	}
	target, ok := parseBotApprovalTarget(ev.ThreadID)
	if !ok {
		resolveHook(false)
		return
	}
	b := mgr.BotByID(target.botID)
	if b == nil {
		resolveHook(false)
		return
	}
	if target.unattended {
		// Unattended desktop bot jobs (automations, heartbeats, inbound connectors)
		// have no interactive chat UI to click Allow/Deny; apply the non-interactive
		// policy immediately so blocking PreToolUse hooks never hang.
		prov := parseBotProvider(b.Provider)
		mode := bots.ParsePermissionMode(prov, b.PermissionMode)
		allow := isSafeBotCommandString(ev.Command) || bots.AutoAllowsApprovals(b.PermissionMode, prov, mode)
		resolveHook(allow)
		return
	}
	headline := strings.TrimSpace(ev.Command)
	if headline == "" {
		headline = "Tool · " + strings.TrimSpace(ev.ToolName)
	}
	chatID, workerID, groupID, origin := resolveBotApprovalContext(mgr, b, target, "Hook PreToolUse")
	promptTitle := a.tf("bots.hook.promptTitle", map[string]any{"headline": headline})
	it, err := mgr.CreateItem(b.ID, bots.BotItem{
		Kind:           bots.ItemKindApproval,
		Title:          promptTitle,
		Detail:         strings.TrimSpace(ev.Command),
		Origin:         origin,
		HookApprovalID: ev.ApprovalID,
		ChatID:         chatID,
		WorkerID:       workerID,
		Suggestions:    []string{a.t("bots.hook.allow"), a.t("bots.hook.deny")},
	})
	if err != nil {
		resolveHook(false)
		return
	}
	appendBotApprovalMessage(mgr, b, groupID, chatID, promptTitle, it.ID)
	a.markSidebar()
	a.markBots()
}

func isBotItemDenied(choice string, extraDenyLabels ...string) bool {
	trimmed := strings.TrimSpace(choice)
	for _, label := range extraDenyLabels {
		if label != "" && strings.EqualFold(trimmed, label) {
			return true
		}
	}
	lower := strings.ToLower(trimmed)
	for _, kw := range []string{
		"deny", "decline", "reject", "cancel",
		"拒绝", "拒絕", "取消", "暂缓", "暫緩",
		"拒否", "キャンセル",
		"거부", "취소",
		"ablehnen", "abbrechen",
		"refuser", "annuler",
		"denegar", "rechazar", "cancelar",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func (a *App) resolveLocalBotApproval(hookApprovalID string, allow bool) bool {
	if hookApprovalID == "" {
		return false
	}
	if strings.HasPrefix(hookApprovalID, "stream:") {
		if a.bots == nil {
			return false
		}
		return a.bots.runs.resolveApproval(hookApprovalID, allow)
	}
	if a.HookServer != nil {
		return a.HookServer.ResolveApproval(hookApprovalID, allow)
	}
	return false
}

// resolveBotItem resolves a Needs-You item and executes any bound side effects:
// unblocking a waiting HookServer PreToolUse approval, forwarding Resident-owned
// approvals over core.sock, or running real git push + gh pr create.
func (a *App) resolveBotItem(b *bots.Bot, it bots.BotItem, choice string) {
	mgr := a.ensureBotsManager()
	if mgr == nil || b == nil {
		return
	}
	_, err := mgr.ResolveItem(b.ID, it.ID, choice)
	if err != nil {
		return
	}
	a.showToast(a.tf("bots.toastResolved", map[string]any{"num": it.Num, "answer": choice}))

	// 1. Unblock any waiting CLI PreToolUse hook, bidirectional stream EventApproval,
	// or a Resident-owned approval whose callback lives in the background daemon.
	// Approval cards retain their original [allow, deny] labels across locale changes.
	var cardDeny string
	if it.Kind == bots.ItemKindApproval && it.HookApprovalID != "" && len(it.Suggestions) == 2 {
		cardDeny = it.Suggestions[1]
	}
	allow := !isBotItemDenied(choice, cardDeny, a.t("bots.hook.deny"), a.t("bots.actionDeny"))
	if !a.resolveLocalBotApproval(it.HookApprovalID, allow) && a.resident != nil && a.resident.client != nil {
		client := a.resident.client
		botID, itemID := b.ID, it.ID
		go func() {
			_ = client.ResolveBotApproval(context.Background(), botID, itemID, allow)
		}()
	}

	// 2. Execute real git push & PR creation when approving a Worktree Worker push item.
	if it.WorkerID != "" && (choice == a.t("bots.actionApprovePush") || choice == a.t("bots.actionDraftPR")) {
		for _, w := range b.Workers {
			if w.ID == it.WorkerID {
				a.pushBotWorkerPRAsync(b, w, choice == a.t("bots.actionDraftPR"))
				break
			}
		}
	}
	a.markSidebar()
	a.markBots()
}

func (a *App) pushBotWorkerPRAsync(b *bots.Bot, wk bots.BotWorker, draft bool) {
	if b == nil || strings.TrimSpace(wk.WorktreePath) == "" {
		return
	}
	wtPath := expandHome(wk.WorktreePath)
	if _, err := os.Stat(wtPath); err != nil {
		return
	}
	a.showToast(a.tf("bots.toastPushStarted", map[string]any{"branch": wk.Branch}))
	baseBranch := a.DefaultBaseBranch
	if baseBranch == "" {
		baseBranch = "main"
	}
	botID := b.ID
	chatID := wk.ChatID
	if chatID == "" && len(b.Chats) > 0 {
		chatID = b.Chats[0].ID
	}
	title := wk.Title
	if title == "" {
		title = "Bot change: " + wk.Branch
	}
	if draft && !strings.HasPrefix(strings.ToLower(title), "draft:") {
		title = "Draft: " + title
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		pushSummary, err := git.CommitAndPush(ctx, wtPath, wk.Branch, title)
		if err != nil {
			a.postOnUI(func() {
				a.showToast(a.tf("bots.toastPushFailed", map[string]any{"err": err.Error()}))
			})
			return
		}
		detail := pushSummary
		if prRes, prErr := core.CreatePRViaGH(ctx, wtPath, baseBranch, title, "Created by Cove Bot "+b.Name); prErr == nil && prRes.URL != "" {
			detail = prRes.URL
		}
		if mgr := a.ensureBotsManager(); mgr != nil && chatID != "" {
			_, _ = mgr.AppendChatMessage(botID, chatID, bots.BotMessage{
				Kind:  "assistant",
				BotID: botID,
				Text:  fmt.Sprintf("Pushed `%s` -> %s", wk.Branch, detail),
			})
		}
		a.postOnUI(func() {
			a.showToast(a.tf("bots.toastPushDone", map[string]any{"branch": wk.Branch, "detail": detail}))
			a.markBots()
		})
	}()
}

// refreshBotWorkerDiffsAsync loads real git.StatusAndDiffs for wk.WorktreePath off the UI thread.
func (a *App) refreshBotWorkerDiffsAsync(b *bots.Bot, wk bots.BotWorker) {
	st := a.ensureBotsState()
	st.diffWorkerID = wk.ID
	wtPath := expandHome(wk.WorktreePath)
	if strings.TrimSpace(wtPath) == "" {
		st.diffFiles = nil
		st.diffLoading = false
		a.markBots()
		return
	}
	if _, err := os.Stat(wtPath); err != nil {
		st.diffFiles = nil
		st.diffLoading = false
		a.markBots()
		return
	}
	st.diffLoading = true
	a.markBots()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		changes, err := git.StatusAndDiffs(ctx, wtPath, "")
		var files []*DiffFile
		if err == nil {
			for _, fc := range changes {
				name := fc.Name
				if name == "" {
					name = filepath.Base(fc.Path)
				}
				df := newDiffFile(name, fc.Path, fc.ChangeKind, fc.OldContent, fc.NewContent)
				files = append(files, df)
			}
		}
		a.postOnUI(func() {
			if st.diffWorkerID != wk.ID {
				return
			}
			st.diffFiles = files
			st.diffLoading = false
			if st.diffSelected >= len(files) {
				st.diffSelected = 0
			}
			a.markBots()
		})
	}()
}
