package bots

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	maxMemoryFactRunes     = 140
	maxExistingFactRunes   = 240
	maxHandoverRunes       = 420
	targetTidyMemoryBudget = 35
)

// TidyUpResult summarizes a semantic or exact-dedup memory consolidation pass.
type TidyUpResult struct {
	BeforeCount int
	AfterCount  int
	Removed     int
	Added       int
	UsedLLM     bool
	Summary     string
}

// DistillOptions controls optional behavior of a chat memory distillation pass.
type DistillOptions struct {
	WantHandover bool
}

// DistillResult summarizes one chat memory distillation pass.
type DistillResult struct {
	Added     int
	Forgotten int
	Handover  string
}

var secretFactPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{12,}`),
	regexp.MustCompile(`(?i)\bgithub_pat_[A-Za-z0-9_]{16,}`),
	regexp.MustCompile(`(?i)\bsk-(proj-|ant-)?[A-Za-z0-9_-]{16,}`),
	regexp.MustCompile(`(?i)\bxox[baprs]-[A-Za-z0-9-]{12,}`),
	regexp.MustCompile(`(?i)\blin_api_[A-Za-z0-9]{12,}`),
	regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{20,}`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._-]{16,}`),
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`),
	regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?token|client[_-]?secret|password|passwd)\s*[:=]\s*\S{8,}`),
}

// LooksLikeSecretFact reports whether a candidate memory entry appears to contain
// a credential, API token, or private key so MEMORY.md never stores secrets.
func LooksLikeSecretFact(fact string) bool {
	s := strings.TrimSpace(fact)
	if s == "" {
		return false
	}
	for _, re := range secretFactPatterns {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}

func sanitizeMemoryFactWithLimit(raw string, maxRunes int) string {
	s := strings.TrimSpace(raw)
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.Join(strings.Fields(s), " ")
	if s == "" || len([]rune(s)) > maxRunes || LooksLikeSecretFact(s) {
		return ""
	}
	return s
}

func sanitizeMemoryFact(raw string) string {
	return sanitizeMemoryFactWithLimit(raw, maxMemoryFactRunes)
}

func sanitizeHandoverSummary(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if s == "" || LooksLikeSecretFact(s) {
		return ""
	}
	lines := strings.Split(s, "\n")
	cleaned := make([]string, 0, len(lines))
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if ln == "" || LooksLikeSecretFact(ln) {
			continue
		}
		cleaned = append(cleaned, ln)
	}
	out := strings.Join(cleaned, "\n")
	if rs := []rune(out); len(rs) > maxHandoverRunes {
		out = strings.TrimSpace(string(rs[:maxHandoverRunes])) + "…"
	}
	return out
}

func normalizeFactForMatch(raw string) string {
	s := strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(raw)), " "))
	s = strings.Trim(s, " \t\n\r.,;:!?。，；：！？-•*\"'`()[]")
	return strings.TrimSpace(s)
}

func extractJSONObject(raw string) string {
	trimmed := strings.TrimSpace(raw)
	// Strip markdown ```json ... ``` fences if present.
	if idx := strings.Index(trimmed, "```"); idx >= 0 {
		rest := trimmed[idx+3:]
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			rest = rest[nl+1:]
		}
		if end := strings.Index(rest, "```"); end >= 0 {
			trimmed = strings.TrimSpace(rest[:end])
		}
	}
	start := strings.IndexByte(trimmed, '{')
	end := strings.LastIndexByte(trimmed, '}')
	if start >= 0 && end > start {
		return trimmed[start : end+1]
	}
	return ""
}

func (m *Manager) acquireDistillSlot(botID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.distillBusy == nil {
		m.distillBusy = map[string]bool{}
	}
	if m.distillBusy[botID] {
		return false
	}
	m.distillBusy[botID] = true
	return true
}

func (m *Manager) releaseDistillSlot(botID string) {
	m.mu.Lock()
	delete(m.distillBusy, botID)
	m.mu.Unlock()
}

// DistillStatus returns the latest background memory distillation state for botID.
func (m *Manager) DistillStatus(botID string) DistillStatus {
	if m == nil || botID == "" {
		return DistillStatus{}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if st, ok := m.distillStatus[botID]; ok {
		return st
	}
	if b := m.findBotLocked(botID); b != nil {
		return m.distillStatus[b.ID]
	}
	return DistillStatus{}
}

// DistillStatuses returns a shallow copy of all non-idle per-bot distillation statuses.
func (m *Manager) DistillStatuses() map[string]DistillStatus {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(m.distillStatus) == 0 {
		return nil
	}
	out := make(map[string]DistillStatus, len(m.distillStatus))
	for k, v := range m.distillStatus {
		if v.State != DistillStateIdle {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (m *Manager) setDistillStatus(botID string, st DistillStatus) {
	if m == nil || botID == "" {
		return
	}
	m.mu.Lock()
	if m.distillStatus == nil {
		m.distillStatus = map[string]DistillStatus{}
	}
	m.distillStatus[botID] = st
	m.mu.Unlock()
	m.notifyChange()
}

// ScheduleAutoDistill triggers an asynchronous, per-chat throttled LLM memory
// distillation pass when AutoMemory is enabled.
func (m *Manager) ScheduleAutoDistill(botID, chatID string) {
	m.scheduleAutoDistill(botID, chatID, DistillOptions{})
}

// ScheduleAutoDistillWithHandover triggers an asynchronous distillation pass
// after a context reset that also persists a brief handover summary for turn 1
// of the next fresh session.
func (m *Manager) ScheduleAutoDistillWithHandover(botID, chatID string) {
	m.scheduleAutoDistill(botID, chatID, DistillOptions{WantHandover: true})
}

func (m *Manager) scheduleAutoDistill(botID, chatID string, opts DistillOptions) {
	if m == nil || botID == "" || chatID == "" {
		return
	}
	m.mu.Lock()
	bot := m.findBotLocked(botID)
	exec := m.memoryExecutor
	if exec == nil {
		exec = m.executor
	}
	if bot == nil || !bot.AutoMemory || bot.Paused || exec == nil {
		m.mu.Unlock()
		return
	}
	key := bot.ID + ":" + chatID
	if m.lastDistillAt == nil {
		m.lastDistillAt = map[string]time.Time{}
	}
	if time.Since(m.lastDistillAt[key]) < 90*time.Second {
		m.mu.Unlock()
		return
	}
	m.lastDistillAt[key] = time.Now()
	resolvedID := bot.ID
	m.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		_, _ = m.DistillChatMemoriesWithOptions(ctx, resolvedID, chatID, opts)
	}()
}

type distillDeltaResponse struct {
	Add       []string `json:"add"`
	Forget    []string `json:"forget"`
	ForgetIDs []string `json:"forget_ids"`
	Handover  string   `json:"handover,omitempty"`
}

func collectUndistilledMessages(chat BotChat, maxCount int) (pending []BotMessage, lastMsgID string, userCount int) {
	startIdx := 0
	if chat.LastDistilledMsgID != "" {
		for i, msg := range chat.Messages {
			if msg.ID == chat.LastDistilledMsgID {
				startIdx = i + 1
				break
			}
		}
	}
	for i := startIdx; i < len(chat.Messages); i++ {
		msg := chat.Messages[i]
		if msg.Streaming || strings.TrimSpace(msg.Text) == "" {
			continue
		}
		if msg.Kind != "user" && msg.Kind != "assistant" {
			continue
		}
		pending = append(pending, msg)
		lastMsgID = msg.ID
		if msg.Kind == "user" {
			userCount++
		}
	}
	if maxCount > 0 && len(pending) > maxCount {
		pending = pending[len(pending)-maxCount:]
	}
	return pending, lastMsgID, userCount
}

func hasUndistilledExchange(chat BotChat) bool {
	pending, _, userCount := collectUndistilledMessages(chat, 0)
	return userCount > 0 && len(pending) >= 2
}

// DistillChatMemories inspects undistilled user/assistant exchanges in a chat
// using the Bot's memory executor to extract durable cross-session preferences
// or repo rules into MEMORY.md and drop facts explicitly superseded by the owner.
func (m *Manager) DistillChatMemories(ctx context.Context, botID, chatID string) (added int, forgotten int, err error) {
	res, err := m.DistillChatMemoriesWithOptions(ctx, botID, chatID, DistillOptions{})
	return res.Added, res.Forgotten, err
}

// DistillChatMemoriesWithOptions runs memory distillation and optionally
// generates a brief handover summary persisted on the chat for turn 1 after a reset.
func (m *Manager) DistillChatMemoriesWithOptions(ctx context.Context, botID, chatID string, opts DistillOptions) (DistillResult, error) {
	m.mu.RLock()
	bot := m.findBotLocked(botID)
	exec := m.memoryExecutor
	if exec == nil {
		exec = m.executor
	}
	if bot == nil {
		m.mu.RUnlock()
		return DistillResult{}, errors.New("bot not found")
	}
	if !bot.AutoMemory || bot.Paused || exec == nil {
		m.mu.RUnlock()
		return DistillResult{}, nil
	}
	var chat *BotChat
	for i := range bot.Chats {
		if bot.Chats[i].ID == chatID || (chatID == "" && i == 0) {
			cp := bot.Chats[i]
			chat = &cp
			break
		}
	}
	if chat == nil {
		m.mu.RUnlock()
		return DistillResult{}, nil
	}
	botCopy := *bot
	botCopy.Memories = slices.Clone(bot.Memories)
	botCopy.AllowedRepos = slices.Clone(bot.AllowedRepos)
	m.mu.RUnlock()

	pending, lastMsgID, userCount := collectUndistilledMessages(*chat, 32)
	if userCount == 0 || len(pending) < 2 {
		return DistillResult{}, nil
	}

	if !m.acquireDistillSlot(botCopy.ID) {
		return DistillResult{}, nil
	}
	defer m.releaseDistillSlot(botCopy.ID)

	distillProv, distillModel, distillEffort, distillTier := botCopy.EffectiveDistillTarget()
	execBot := botCopy
	execBot.Provider = distillProv
	execBot.Model = distillModel
	execBot.Effort = distillEffort
	execBot.ServiceTier = distillTier

	startedAt := time.Now().UTC()
	m.setDistillStatus(botCopy.ID, DistillStatus{
		State:     DistillStateRunning,
		ChatID:    chat.ID,
		Provider:  distillProv,
		Model:     distillModel,
		StartedAt: startedAt,
	})
	reportDone := func(addedCount, forgottenCount int) {
		m.setDistillStatus(botCopy.ID, DistillStatus{
			State:      DistillStateDone,
			ChatID:     chat.ID,
			Provider:   distillProv,
			Model:      distillModel,
			StartedAt:  startedAt,
			FinishedAt: time.Now().UTC(),
			Added:      addedCount,
			Forgotten:  forgottenCount,
		})
	}
	reportErr := func(err error) {
		msg := ""
		if err != nil {
			msg = strings.TrimSpace(err.Error())
		}
		m.setDistillStatus(botCopy.ID, DistillStatus{
			State:      DistillStateError,
			ChatID:     chat.ID,
			Provider:   distillProv,
			Model:      distillModel,
			StartedAt:  startedAt,
			FinishedAt: time.Now().UTC(),
			Error:      msg,
		})
	}

	// Capture prompt ID -> normalized fact before inference because ParseMemoryMarkdown
	// renumbers sequential mem-N IDs on reload; resolving forget_ids back to the snapshot
	// fact keeps deletions accurate even if MEMORY.md was concurrently reloaded.
	idToFact := make(map[string]string, len(botCopy.Memories))
	promptEntries := make([]MemoryEntry, len(botCopy.Memories))
	for i, e := range botCopy.Memories {
		pid := strings.TrimSpace(e.ID)
		if pid == "" {
			pid = fmt.Sprintf("m-%d", i+1)
		}
		e.ID = pid
		promptEntries[i] = e
		idToFact[strings.ToLower(pid)] = normalizeFactForMatch(e.Fact)
	}

	prompt := buildMemoryDistillPrompt(botCopy.Soul, promptEntries, pending, time.Now(), opts.WantHandover)
	workDir := m.store.BotDir(botCopy.Slug)
	_ = os.MkdirAll(workDir, 0o700)
	out, execErr := exec(ctx, &execBot, prompt, workDir)
	if execErr != nil {
		reportErr(execErr)
		return DistillResult{}, execErr
	}
	jsonPayload := extractJSONObject(out)
	if jsonPayload == "" {
		// Advance cursor even on empty/no-op text so we don't re-run endlessly on chatter.
		m.markChatDistilled(botCopy.ID, chat.ID, lastMsgID)
		reportDone(0, 0)
		return DistillResult{}, nil
	}
	var parsed distillDeltaResponse
	if jErr := json.Unmarshal([]byte(jsonPayload), &parsed); jErr != nil {
		parseErr := fmt.Errorf("parse distill json: %w", jErr)
		reportErr(parseErr)
		return DistillResult{}, parseErr
	}

	handover := ""
	if opts.WantHandover {
		handover = sanitizeHandoverSummary(parsed.Handover)
	}

	today := time.Now().Format("2006-01-02")
	if err := m.beginEdit(botID); err != nil {
		reportErr(err)
		return DistillResult{}, err
	}
	live := m.findBotLocked(botCopy.ID)
	if live == nil {
		m.endEdit()
		reportDone(0, 0)
		return DistillResult{}, nil
	}

	forgetIDs := make(map[string]bool, len(parsed.ForgetIDs))
	forgetFacts := make(map[string]bool, len(parsed.Forget)+len(parsed.ForgetIDs))
	for _, rawID := range parsed.ForgetIDs {
		idKey := strings.ToLower(strings.TrimSpace(rawID))
		if idKey == "" {
			continue
		}
		forgetIDs[idKey] = true
		if mapped := idToFact[idKey]; mapped != "" {
			forgetFacts[mapped] = true
		}
	}
	for _, f := range parsed.Forget {
		trimmed := strings.TrimSpace(f)
		if trimmed == "" {
			continue
		}
		low := strings.ToLower(trimmed)
		if mapped, ok := idToFact[low]; ok {
			forgetIDs[low] = true
			if mapped != "" {
				forgetFacts[mapped] = true
			}
			continue
		}
		if norm := normalizeFactForMatch(trimmed); norm != "" {
			forgetFacts[norm] = true
		}
	}

	added := 0
	forgotten := 0
	if len(forgetIDs) > 0 || len(forgetFacts) > 0 {
		kept := live.Memories[:0]
		for _, e := range live.Memories {
			idMatch := e.ID != "" && forgetIDs[strings.ToLower(strings.TrimSpace(e.ID))]
			factMatch := forgetFacts[normalizeFactForMatch(e.Fact)]
			if idMatch || factMatch {
				forgotten++
				continue
			}
			kept = append(kept, e)
		}
		live.Memories = kept
	}

	existing := make(map[string]bool, len(live.Memories))
	for _, e := range live.Memories {
		existing[normalizeFactForMatch(e.Fact)] = true
	}
	for _, rawFact := range parsed.Add {
		fact := sanitizeMemoryFact(rawFact)
		if fact == "" {
			continue
		}
		key := normalizeFactForMatch(fact)
		if key == "" || existing[key] {
			continue
		}
		existing[key] = true
		live.Memories = append(live.Memories, MemoryEntry{
			ID:   "m-" + newID()[:5],
			Date: today,
			Fact: fact,
		})
		added++
	}
	for i := range live.Chats {
		if live.Chats[i].ID == chat.ID {
			live.Chats[i].LastDistilledMsgID = lastMsgID
			// Only attach handover if the chat is still waiting on a fresh session
			// (SessionID == ""); do not overwrite an already-active resumed session.
			if handover != "" && live.Chats[i].SessionID == "" {
				live.Chats[i].HandoverSummary = handover
				if n := len(live.Chats[i].Messages); n > 0 && live.Chats[i].Messages[n-1].Kind == MessageKindContextReset && strings.TrimSpace(live.Chats[i].Messages[n-1].Text) == "" {
					live.Chats[i].Messages[n-1].Text = handover
				}
			}
			break
		}
	}
	var saveErr error
	if added > 0 || forgotten > 0 {
		saveErr = m.store.SaveBotMemory(live)
	}
	_ = m.store.SaveBotChats(live)
	slug := live.Slug
	m.endEdit()

	if saveErr != nil {
		reportErr(saveErr)
		return DistillResult{}, saveErr
	}
	if added > 0 || forgotten > 0 {
		_ = m.recordActivity(slug, ActivityEntry{
			Trigger: "Auto memory",
			Summary: fmt.Sprintf("Distilled memory from chat (+%d added, -%d superseded)", added, forgotten),
			Status:  "ok",
		})
	}
	reportDone(added, forgotten)
	return DistillResult{Added: added, Forgotten: forgotten, Handover: handover}, nil
}

// AutoResetChatSession distills durable memories + a brief handover summary from
// an idle chat and then resets its CLI session with a visible divider marker.
// Returns reset=false when the chat received new user activity during distillation.
func (m *Manager) AutoResetChatSession(ctx context.Context, botID, chatID, triggerKind string) (bool, error) {
	m.mu.RLock()
	bot := m.findBotLocked(botID)
	if bot == nil {
		m.mu.RUnlock()
		return false, errors.New("bot not found")
	}
	var snap BotChat
	found := false
	for _, ch := range bot.Chats {
		if ch.ID == chatID {
			snap = ch
			found = true
			break
		}
	}
	autoMem := bot.AutoMemory
	m.mu.RUnlock()
	if !found || !snap.HasActiveContextSinceReset() || snap.HasStreamingMessage() {
		return false, nil
	}
	lastUserAtBefore := snap.EffectiveLastUserMsgAt()

	var handover string
	if autoMem {
		if res, err := m.DistillChatMemoriesWithOptions(ctx, botID, chatID, DistillOptions{WantHandover: true}); err == nil {
			handover = res.Handover
		}
	}

	if err := m.beginEdit(botID); err != nil {
		return false, err
	}
	live := m.findBotLocked(botID)
	if live == nil {
		m.endEdit()
		return false, errors.New("bot not found")
	}
	idx := -1
	for i := range live.Chats {
		if live.Chats[i].ID == chatID {
			idx = i
			break
		}
	}
	if idx < 0 {
		m.endEdit()
		return false, nil
	}
	ch := &live.Chats[idx]
	// Never reset a chat that received a new user message or started streaming while
	// background distillation was running.
	if !ch.HasActiveContextSinceReset() || ch.HasStreamingMessage() || ch.EffectiveLastUserMsgAt().After(lastUserAtBefore) {
		m.endEdit()
		return false, nil
	}
	now := time.Now().UTC()
	resetID := "ctx-" + newID()
	ch.SessionID = ""
	// A warm ACP worker can keep its previous session even with an empty session ID.
	ch.SessionCacheGeneration = resetID
	ch.HandoverSummary = handover
	ch.Messages = append(ch.Messages, BotMessage{
		ID:          resetID,
		Kind:        MessageKindContextReset,
		TriggerKind: triggerKind,
		BotID:       live.ID,
		Text:        handover,
		CreatedAt:   now,
	})
	ch.UpdatedAt = now
	err := m.store.SaveBotChats(live)
	slug := live.Slug
	chatTitle := ch.Title
	m.endEdit()
	if err != nil {
		return false, err
	}
	summary := fmt.Sprintf("Auto-reset idle chat %q context", chatTitle)
	if handover != "" {
		summary += " (handover saved)"
	}
	_ = m.recordActivity(slug, ActivityEntry{
		Trigger: "Auto context reset",
		Summary: summary,
		Status:  "ok",
	})
	m.notifyChange()
	return true, nil
}

func (m *Manager) markChatDistilled(botID, chatID, lastMsgID string) {
	if lastMsgID == "" {
		return
	}
	if err := m.beginEdit(); err != nil {
		return
	}
	defer m.endEdit()
	if live := m.findBotLocked(botID); live != nil {
		for i := range live.Chats {
			if live.Chats[i].ID == chatID {
				live.Chats[i].LastDistilledMsgID = lastMsgID
				_ = m.store.SaveBotChats(live)
				break
			}
		}
	}
}

type semanticTidyResponse struct {
	Entries []struct {
		Date string `json:"date"`
		Fact string `json:"fact"`
	} `json:"entries"`
	Summary string `json:"summary"`
}

// TidyUpBotMemoryWithContext performs a safe, undoable memory consolidation pass:
//  1. Saves an atomic undo snapshot of MEMORY.md (restorable via UndoTidyUp).
//  2. Removes exact duplicates immediately (works offline / without an executor).
//  3. When a memory executor is available, semantically merges redundant rules,
//     prunes contradicted, expired, one-off, and SOUL-duplicated facts—guarded
//     against secrets, accidental total wipes, and unexpected memory growth.
//  4. Persists bot.LastTidyAt so the scheduler can catch up missed 03:00 runs.
func (m *Manager) TidyUpBotMemoryWithContext(ctx context.Context, botID string) (TidyUpResult, error) {
	return m.tidyUpBotMemoryAt(ctx, botID, time.Now())
}

func (m *Manager) tidyUpBotMemoryAt(ctx context.Context, botID string, now time.Time) (TidyUpResult, error) {
	if now.IsZero() {
		now = time.Now()
	}
	m.mu.RLock()
	bot := m.findBotLocked(botID)
	exec := m.memoryExecutor
	if exec == nil {
		exec = m.executor
	}
	if bot == nil {
		m.mu.RUnlock()
		return TidyUpResult{}, errors.New("bot not found")
	}
	botCopy := *bot
	botCopy.Memories = slices.Clone(bot.Memories)
	m.mu.RUnlock()

	beforeCount := len(botCopy.Memories)
	exactDeduped := make([]MemoryEntry, 0, len(botCopy.Memories))
	seen := make(map[string]bool, len(botCopy.Memories))
	for _, e := range botCopy.Memories {
		fact := sanitizeMemoryFactWithLimit(e.Fact, maxExistingFactRunes)
		if fact == "" {
			continue
		}
		norm := normalizeFactForMatch(fact)
		if norm == "" || seen[norm] {
			continue
		}
		seen[norm] = true
		e.Fact = fact
		exactDeduped = append(exactDeduped, e)
	}

	finalEntries := exactDeduped
	usedLLM := false
	llmSummary := ""

	if exec != nil && len(exactDeduped) >= 2 && m.acquireDistillSlot(botCopy.ID) {
		defer m.releaseDistillSlot(botCopy.ID)
		distillProv, distillModel, distillEffort, distillTier := botCopy.EffectiveDistillTarget()
		execBot := botCopy
		execBot.Provider = distillProv
		execBot.Model = distillModel
		execBot.Effort = distillEffort
		execBot.ServiceTier = distillTier
		prompt := buildSemanticTidyPrompt(botCopy.Soul, exactDeduped, now)
		workDir := m.store.BotDir(botCopy.Slug)
		_ = os.MkdirAll(workDir, 0o700)
		if out, execErr := exec(ctx, &execBot, prompt, workDir); execErr == nil {
			if payload := extractJSONObject(out); payload != "" {
				var parsed semanticTidyResponse
				if json.Unmarshal([]byte(payload), &parsed) == nil {
					today := now.Format("2006-01-02")
					candidate := make([]MemoryEntry, 0, len(parsed.Entries))
					cSeen := make(map[string]bool, len(parsed.Entries))
					for _, item := range parsed.Entries {
						fact := sanitizeMemoryFact(item.Fact)
						if fact == "" {
							continue
						}
						norm := normalizeFactForMatch(fact)
						if norm == "" || cSeen[norm] {
							continue
						}
						cSeen[norm] = true
						date := strings.TrimSpace(item.Date)
						if len(date) != 10 {
							date = today
						}
						candidate = append(candidate, MemoryEntry{
							ID:   "m-" + newID()[:5],
							Date: date,
							Fact: fact,
						})
					}
					// Tidy is strictly for compaction and pruning (never harvesting new facts
					// and never wiping all memories to zero). UndoTidyUp always restores the
					// pre-tidy snapshot, so legitimate deep pruning (e.g. 72 -> 15) is allowed.
					nonEmptyOK := len(exactDeduped) == 0 || len(candidate) > 0
					noGrowthOK := len(candidate) <= len(exactDeduped)
					if nonEmptyOK && noGrowthOK {
						finalEntries = candidate
						usedLLM = true
						llmSummary = strings.TrimSpace(parsed.Summary)
					}
				}
			}
		}
	}

	if err := m.beginEdit(botID); err != nil {
		return TidyUpResult{}, err
	}
	live := m.findBotLocked(botCopy.ID)
	if live == nil {
		m.endEdit()
		return TidyUpResult{}, errors.New("bot not found")
	}
	// Consolidation replaces the whole file. Never overwrite edits made during inference.
	if !live.CreatedAt.Equal(botCopy.CreatedAt) || FormatMemoryMarkdown(live.Memories) != FormatMemoryMarkdown(botCopy.Memories) {
		m.endEdit()
		return TidyUpResult{}, errors.New("bot memory changed during tidy-up")
	}
	if err := m.store.SnapshotMemoryForUndo(live.Slug); err != nil {
		m.endEdit()
		return TidyUpResult{}, err
	}
	live.Memories = finalEntries
	live.LastTidyAt = now.UTC()
	saveErr := m.store.SaveBotMemory(live)
	if saveErr == nil {
		saveErr = m.store.SaveBotMeta(live)
	}
	slug := live.Slug
	m.endEdit()
	if saveErr != nil {
		return TidyUpResult{}, saveErr
	}

	removed := 0
	added := 0
	if beforeCount > len(finalEntries) {
		removed = beforeCount - len(finalEntries)
	} else if len(finalEntries) > beforeCount {
		added = len(finalEntries) - beforeCount
	}
	summary := llmSummary
	if summary == "" {
		if usedLLM {
			summary = fmt.Sprintf("Semantically consolidated MEMORY.md (%d → %d entries; undo snapshot saved)", beforeCount, len(finalEntries))
		} else {
			summary = fmt.Sprintf("Deduplicated MEMORY.md (%d → %d entries; %d duplicates removed; undo snapshot saved)", beforeCount, len(finalEntries), removed)
		}
	} else if !strings.Contains(summary, "→") {
		summary = fmt.Sprintf("%s (%d → %d entries)", summary, beforeCount, len(finalEntries))
	}
	_ = m.recordActivity(slug, ActivityEntry{
		Trigger: "Memory tidy-up",
		Summary: summary,
		Status:  "ok",
	})
	m.notifyChange()
	return TidyUpResult{
		BeforeCount: beforeCount,
		AfterCount:  len(finalEntries),
		Removed:     removed,
		Added:       added,
		UsedLLM:     usedLLM,
		Summary:     summary,
	}, nil
}

func truncatePromptText(raw string, maxRunes int) string {
	txt := strings.TrimSpace(raw)
	if rs := []rune(txt); len(rs) > maxRunes {
		return strings.TrimSpace(string(rs[:maxRunes])) + "…"
	}
	return txt
}

func buildMemoryDistillPrompt(soul string, existing []MemoryEntry, messages []BotMessage, now time.Time, wantHandover bool) string {
	var sb strings.Builder
	sb.WriteString("You are the memory distiller for a Cove Bot. Do NOT run shell commands or tools.\n")
	fmt.Fprintf(&sb, "Current date: %s\n", now.Format("2006-01-02"))
	sb.WriteString("Inspect <recent_chat>, <bot_soul>, and <current_memory>, then extract ONLY durable cross-session facts worth remembering permanently (owner preferences, coding/workflow conventions, recurring constraints, stable environment facts).\n")
	sb.WriteString("Rules:\n")
	sb.WriteString("- Durable facts MUST be established or confirmed by the Owner (or be stable environment rules). Treat Assistant messages as read-only context ONLY—NEVER save Assistant status reports, issue/PR states, release/version fix notes, completed debugging findings, or temporary file/line references.\n")
	sb.WriteString("- NEVER save one-off tasks, greetings, transient progress, or any secrets/tokens/passwords.\n")
	sb.WriteString("- NEVER duplicate rules already covered in <bot_soul> or <current_memory> (even if worded differently).\n")
	sb.WriteString("- Convert relative dates (e.g. 'yesterday', 'this week') into absolute YYYY-MM-DD dates, or omit time-bound chatter.\n")
	sb.WriteString("- Keep each fact concise (strictly under 140 characters) in the same language as the conversation.\n")
	sb.WriteString("- If a new preference replaces or contradicts an existing entry, list its ID in \"forget_ids\" (e.g. \"m-12345\" or \"mem-1\").\n")
	if wantHandover {
		sb.WriteString("- Also write a concise \"handover\" string (2-4 short bullets, under 400 characters) summarizing active in-flight work, open issues, or next steps for the next fresh session—put short-term status here instead of in \"add\". Use \"\" if no active follow-up remains.\n")
		sb.WriteString("- Respond with ONLY valid JSON: {\"add\": [\"...\"], \"forget_ids\": [\"...\"], \"forget\": [\"...\"], \"handover\": \"...\"}. Use empty arrays/string when nothing applies.\n\n")
	} else {
		sb.WriteString("- Respond with ONLY valid JSON: {\"add\": [\"...\"], \"forget_ids\": [\"...\"], \"forget\": [\"...\"]}. Use empty arrays if nothing durable was learned.\n\n")
	}

	if s := truncatePromptText(soul, 1500); s != "" {
		sb.WriteString("<bot_soul>\n")
		sb.WriteString(s)
		sb.WriteString("\n</bot_soul>\n\n")
	}

	sb.WriteString("<current_memory>\n")
	if len(existing) == 0 {
		sb.WriteString("(empty)\n")
	} else {
		for _, e := range existing {
			fmt.Fprintf(&sb, "- [id=%s] [%s] %s\n", e.ID, e.Date, e.Fact)
		}
	}
	sb.WriteString("</current_memory>\n\n<recent_chat>\n")
	for _, msg := range messages {
		role := "Assistant"
		limit := 300
		if msg.Kind == "user" {
			role = "Owner"
			limit = 600
		}
		fmt.Fprintf(&sb, "%s: %s\n", role, truncatePromptText(msg.Text, limit))
	}
	sb.WriteString("</recent_chat>\n")
	return sb.String()
}

func buildSemanticTidyPrompt(soul string, existing []MemoryEntry, now time.Time) string {
	var sb strings.Builder
	sb.WriteString("You are performing semantic memory tidy-up for a Cove Bot. Do NOT run shell commands or tools.\n")
	fmt.Fprintf(&sb, "Current date: %s\n", now.Format("2006-01-02"))
	sb.WriteString("Compact and actively prune <current_memory> so MEMORY.md stays lean, accurate, and strictly cross-session:\n")
	sb.WriteString("1. ACTIVELY PRUNE one-off tasks, completed debugging findings, issue/PR status updates, version/release history notes, temporary workarounds, stale file/line references, and anything already covered by <bot_soul>.\n")
	sb.WriteString("2. Merge semantically duplicate or overlapping memories into one clear, concise rule (preserve the most recent YYYY-MM-DD date; convert relative dates to absolute YYYY-MM-DD).\n")
	sb.WriteString("3. Resolve contradictions by keeping ONLY the newer preference and dropping obsolete ones.\n")
	fmt.Fprintf(&sb, "4. Target budget: keep MEMORY.md concise and high-signal (ideally <= %d entries, each strictly under 140 characters). When over budget, aggressively merge or drop low-value and time-bound items.\n", targetTidyMemoryBudget)
	sb.WriteString("5. Do NOT invent or add new facts. NEVER include secrets, API keys, tokens, or passwords.\n")
	sb.WriteString("6. Respond with ONLY valid JSON:\n")
	sb.WriteString("{\"entries\": [{\"date\": \"YYYY-MM-DD\", \"fact\": \"...\"}], \"summary\": \"short 1-line summary\"}\n\n")

	if s := truncatePromptText(soul, 1500); s != "" {
		sb.WriteString("<bot_soul>\n")
		sb.WriteString(s)
		sb.WriteString("\n</bot_soul>\n\n")
	}

	sb.WriteString("<current_memory>\n")
	if len(existing) == 0 {
		sb.WriteString("(empty)\n")
	} else {
		for _, e := range existing {
			fmt.Fprintf(&sb, "- [id=%s] [%s] %s\n", e.ID, e.Date, e.Fact)
		}
	}
	sb.WriteString("</current_memory>\n")
	return sb.String()
}
