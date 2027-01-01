package remote

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"cove/internal/agent"
	"cove/internal/bots"
	"cove/internal/chatquote"
	"cove/internal/core"
)

// BotQueuedMessage is a pending prompt waiting for an active remote Bot chat,
// worker, or group turn to finish.
type BotQueuedMessage struct {
	ID          string                  `json:"id"`
	Text        string                  `json:"text"`
	Sender      string                  `json:"sender,omitempty"`
	CreatedAt   time.Time               `json:"created_at,omitempty"`
	Attachments []core.StagedAttachment `json:"-"`
}

// BotQueueActionInput mutates a remote Bot queue lane.
type BotQueueActionInput struct {
	Action  string `json:"action,omitempty"`
	Key     string `json:"key"`
	ID      string `json:"id,omitempty"`
	FromIdx int    `json:"from_idx,omitempty"`
	ToIdx   int    `json:"to_idx,omitempty"`
}

func (h *botsHub) isRunActive(key string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, ok := h.runs[key]
	return ok
}

func (h *botsHub) isGroupActive(groupID string) bool {
	prefix := "grp:" + groupID + ":"
	h.mu.Lock()
	defer h.mu.Unlock()
	for k := range h.runs {
		if strings.HasPrefix(k, prefix) {
			return true
		}
	}
	return false
}

func (h *botsHub) enqueue(key, text, sender string) (BotQueuedMessage, int) {
	return h.enqueueWithAttachments(key, text, sender, nil)
}

func (h *botsHub) enqueueWithAttachments(key, text, sender string, attachments []core.StagedAttachment) (BotQueuedMessage, int) {
	h.mu.Lock()
	if h.queues == nil {
		h.queues = map[string][]BotQueuedMessage{}
	}
	h.nextQueueID++
	qm := BotQueuedMessage{
		ID:          fmt.Sprintf("rbqm-%d", h.nextQueueID),
		Text:        text,
		Sender:      sender,
		CreatedAt:   time.Now().UTC(),
		Attachments: slices.Clone(attachments),
	}
	h.queues[key] = append(h.queues[key], qm)
	pos := len(h.queues[key])
	h.mu.Unlock()
	h.broadcast()
	return qm, pos
}

func (h *botsHub) popQueued(key string) (BotQueuedMessage, bool) {
	h.mu.Lock()
	q := h.queues[key]
	if len(q) == 0 {
		h.mu.Unlock()
		return BotQueuedMessage{}, false
	}
	next := q[0]
	if len(q) == 1 {
		delete(h.queues, key)
	} else {
		h.queues[key] = q[1:]
	}
	h.mu.Unlock()
	h.broadcast()
	return next, true
}

func (h *botsHub) removeQueued(key, id string) (BotQueuedMessage, bool) {
	h.mu.Lock()
	q := h.queues[key]
	idx := -1
	for i := range q {
		if q[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		h.mu.Unlock()
		return BotQueuedMessage{}, false
	}
	removed := q[idx]
	q = slices.Delete(q, idx, idx+1)
	if len(q) == 0 {
		delete(h.queues, key)
	} else {
		h.queues[key] = q
	}
	h.mu.Unlock()
	h.broadcast()
	return removed, true
}

func (h *botsHub) moveQueued(key string, from, to int) bool {
	h.mu.Lock()
	q := h.queues[key]
	if from < 0 || from >= len(q) || to < 0 || to >= len(q) || from == to {
		h.mu.Unlock()
		return false
	}
	qm := q[from]
	if from < to {
		copy(q[from:to], q[from+1:to+1])
	} else {
		copy(q[to+1:from+1], q[to:from])
	}
	q[to] = qm
	h.queues[key] = q
	h.mu.Unlock()
	h.broadcast()
	return true
}

func (h *botsHub) clearQueue(key string) {
	h.mu.Lock()
	_, ok := h.queues[key]
	if ok {
		delete(h.queues, key)
	}
	h.mu.Unlock()
	if ok {
		h.broadcast()
	}
}

func (h *botsHub) clearQueuesPrefix(prefix string) {
	if prefix == "" {
		return
	}
	h.mu.Lock()
	changed := false
	for k := range h.queues {
		if strings.HasPrefix(k, prefix) {
			delete(h.queues, k)
			changed = true
		}
	}
	h.mu.Unlock()
	if changed {
		h.broadcast()
	}
}

func (h *botsHub) snapshotQueues() map[string][]BotQueuedMessage {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.queues) == 0 {
		return nil
	}
	out := make(map[string][]BotQueuedMessage, len(h.queues))
	for k, items := range h.queues {
		if len(items) == 0 {
			continue
		}
		cp := make([]BotQueuedMessage, len(items))
		copy(cp, items)
		out[k] = cp
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (h *botsHub) startChatTurn(b *bots.Bot, chatID, sender, text string) (bots.BotMessage, error) {
	return h.startChatTurnWithAttachments(b, chatID, sender, text, nil)
}

func (h *botsHub) startChatTurnWithAttachments(b *bots.Bot, chatID, sender, text string, attachments []core.StagedAttachment) (bots.BotMessage, error) {
	var attNames []string
	for _, att := range attachments {
		if att.Name != "" {
			attNames = append(attNames, att.Name)
		}
	}
	if _, err := h.mgr.AppendChatMessage(b.ID, chatID, bots.BotMessage{
		Kind:        "user",
		Sender:      sender,
		Text:        text,
		Attachments: attNames,
	}); err != nil {
		return bots.BotMessage{}, err
	}
	if h.runner == nil {
		return h.mgr.AppendChatMessage(b.ID, chatID, bots.BotMessage{
			Kind:  "assistant",
			BotID: b.ID,
			Text:  fmt.Sprintf("%s received your message on remote host.", b.Name),
		})
	}
	// Sync peer/sidecar updates (connectors, MEMORY.md, SOUL.md) before reading
	// chat session metadata and building the Turn-1 prompt.
	mcpServers := h.mgr.ResolveMCPServers(b.ID)
	if fresh := h.mgr.BotByID(b.ID); fresh != nil {
		b = fresh
	}
	sessionID := ""
	generation := ""
	var isolated bool
	handover := ""
	for _, ch := range b.Chats {
		if ch.ID == chatID {
			sessionID = ch.SessionID
			isolated = ch.CodexPrivate
			generation = ch.SessionCacheGeneration
			handover = ch.HandoverSummary
			break
		}
	}
	assistantMsg, err := h.mgr.AppendChatMessage(b.ID, chatID, bots.BotMessage{
		Kind:      "assistant",
		BotID:     b.ID,
		Streaming: true,
	})
	if err != nil {
		return bots.BotMessage{}, err
	}
	workDir := h.mgr.Store().BotDir(b.Slug)
	_ = os.MkdirAll(workDir, 0o700)
	prov := parseResidentBotProvider(b.Provider)
	prompt, images, files := core.AttachmentPrompt(text, attachments)
	if sessionID == "" {
		prompt = buildRemoteBotFirstTurnPrompt(b, prompt, handover)
	}
	req := agent.RunRequest{
		Provider:               prov,
		WorktreePath:           workDir,
		Prompt:                 prompt,
		Images:                 images,
		Files:                  files,
		SessionID:              sessionID,
		CodexPrivate:           h.isolateCodex(prov, sessionID, isolated),
		SessionCacheGeneration: generation,
		Model:                  h.resolveModel(b, prov),
		Effort:                 strings.TrimSpace(b.Effort),
		ServiceTier:            strings.TrimSpace(b.ServiceTier),
		Mode:                   bots.ParsePermissionMode(prov, b.PermissionMode),
		ThreadID:               "bot::" + b.ID + "::" + chatID,
		MCPServers:             mcpServers,
		Environment:            h.mgr.ControlEnv(b.ID, chatID, nil),
	}
	botID := b.ID
	runKey := "chat:" + botID + ":" + chatID
	h.streamRemoteBotTurnWithDrain(
		runKey,
		req,
		botID,
		chatID,
		"",
		func(sid string) { _ = h.mgr.SetChatSession(botID, chatID, sid, req.CodexPrivate) },
		func(mutate func(*bots.BotMessage), persist bool) {
			_ = h.mgr.UpdateChatMessage(botID, chatID, assistantMsg.ID, mutate, persist)
		},
		nil,
		func() { h.drainChatQueue(botID, chatID) },
	)
	return assistantMsg, nil
}

func (h *botsHub) drainChatQueue(botID, chatID string) {
	runKey := "chat:" + botID + ":" + chatID
	if h.isRunActive(runKey) {
		return
	}
	b := h.mgr.BotByID(botID)
	if b == nil || b.Paused {
		return
	}
	exists := false
	for _, ch := range b.Chats {
		if ch.ID == chatID {
			exists = true
			break
		}
	}
	if !exists {
		h.clearQueue(runKey)
		return
	}
	next, ok := h.popQueued(runKey)
	if !ok {
		return
	}
	sender := next.Sender
	if sender == "" {
		sender = "Owner · Remote"
	}
	_, _ = h.startChatTurnWithAttachments(b, chatID, sender, next.Text, next.Attachments)
}

func (h *botsHub) startWorkerTurn(b *bots.Bot, workerID, text string) (bots.BotMessage, error) {
	if _, err := h.mgr.AppendWorkerMessage(b.ID, workerID, bots.BotMessage{
		Kind:   "user",
		Sender: "Owner · Step in",
		Text:   text,
	}); err != nil {
		return bots.BotMessage{}, err
	}
	if h.runner == nil {
		return bots.BotMessage{}, nil
	}
	mcpServers := h.mgr.ResolveMCPServers(b.ID)
	if fresh := h.mgr.BotByID(b.ID); fresh != nil {
		b = fresh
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
		return bots.BotMessage{}, fmt.Errorf("worker not found")
	}
	// Reset worker status from ready/error back to running when a follow-up turn starts.
	_ = h.mgr.UpdateWorkerStatus(b.ID, workerID, "running", wk.Added, wk.Removed, wk.FilesCount)
	assistantMsg, err := h.mgr.AppendWorkerMessage(b.ID, workerID, bots.BotMessage{
		Kind:      "assistant",
		BotID:     b.ID,
		Streaming: true,
	})
	if err != nil {
		return bots.BotMessage{}, err
	}
	workDir := wk.WorktreePath
	if workDir == "" {
		workDir = h.mgr.Store().BotDir(b.Slug)
	}
	_ = os.MkdirAll(workDir, 0o700)
	prov := parseResidentBotProvider(b.Provider)
	req := agent.RunRequest{
		Provider:     prov,
		WorktreePath: workDir,
		Prompt:       text,
		SessionID:    wk.SessionID,
		CodexPrivate: h.isolateCodex(prov, wk.SessionID, wk.CodexPrivate),
		Model:        h.resolveModel(b, prov),
		Effort:       strings.TrimSpace(b.Effort),
		ServiceTier:  strings.TrimSpace(b.ServiceTier),
		Mode:         bots.ParsePermissionMode(prov, b.PermissionMode),
		ThreadID:     "bot-wk::" + b.ID + "::" + workerID,
		MCPServers:   mcpServers,
		Environment:  h.mgr.ControlEnv(b.ID, wk.ChatID, nil),
	}
	botID := b.ID
	wtPath := wk.WorktreePath
	h.streamRemoteBotTurnWithDrain(
		"wk:"+workerID,
		req,
		botID,
		"",
		workerID,
		func(sid string) { _ = h.mgr.SetWorkerSession(botID, workerID, sid, req.CodexPrivate) },
		func(mutate func(*bots.BotMessage), persist bool) {
			_ = h.mgr.UpdateWorkerMessage(botID, workerID, assistantMsg.ID, mutate, persist)
		},
		func(failed bool) {
			h.finalizeWorkerStatus(botID, workerID, wtPath, failed)
		},
		func() { h.drainWorkerQueue(botID, workerID) },
	)
	return assistantMsg, nil
}

func (h *botsHub) drainWorkerQueue(botID, workerID string) {
	runKey := "wk:" + workerID
	if h.isRunActive(runKey) {
		return
	}
	b := h.mgr.BotByID(botID)
	if b == nil || b.Paused {
		return
	}
	exists := false
	for _, w := range b.Workers {
		if w.ID == workerID {
			exists = true
			break
		}
	}
	if !exists {
		h.clearQueue(runKey)
		return
	}
	next, ok := h.popQueued(runKey)
	if !ok {
		return
	}
	_, _ = h.startWorkerTurn(b, workerID, next.Text)
}

func stripLeadingBotQuote(text string) string {
	// The Bot manager handles Cove quotes. This fallback is for legacy Markdown.
	if quotes, _ := chatquote.Split(text); len(quotes) > 0 {
		return text
	}
	lines := strings.Split(text, "\n")
	i := 0
	for i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), ">") {
		i++
	}
	if i == 0 {
		return text
	}
	return strings.TrimSpace(strings.Join(lines[i:], "\n"))
}

func (h *botsHub) startGroupTurn(groupID, sender, text string) (int, error) {
	if h.runner == nil {
		_, err := h.mgr.RouteGroupMessage(groupID, sender, text)
		return 0, err
	}
	if _, err := h.mgr.AppendGroupMessage(groupID, bots.BotMessage{
		Kind:   "user",
		Sender: sender,
		Text:   text,
	}); err != nil {
		return 0, err
	}
	routingText := stripLeadingBotQuote(text)
	if routingText == "" {
		routingText = text
	}
	responders := h.mgr.ResolveGroupResponders(groupID, routingText)
	for _, responder := range responders {
		b := responder
		mcpServers := h.mgr.ResolveMCPServers(b.ID)
		if fresh := h.mgr.BotByID(b.ID); fresh != nil {
			b = fresh
		}
		msg, err := h.mgr.AppendGroupMessage(groupID, bots.BotMessage{
			Kind:      "assistant",
			BotID:     b.ID,
			Streaming: true,
		})
		if err != nil {
			continue
		}
		workDir := h.mgr.Store().BotDir(b.Slug)
		_ = os.MkdirAll(workDir, 0o700)
		prov := parseResidentBotProvider(b.Provider)
		req := agent.RunRequest{
			Provider:     prov,
			WorktreePath: workDir,
			Prompt:       buildRemoteBotFirstTurnPrompt(b, text),
			CodexPrivate: h.isolateCodex(prov, "", false),
			Model:        h.resolveModel(b, prov),
			Effort:       strings.TrimSpace(b.Effort),
			ServiceTier:  strings.TrimSpace(b.ServiceTier),
			Mode:         bots.ParsePermissionMode(prov, b.PermissionMode),
			ThreadID:     "bot-grp::" + groupID + "::" + b.ID,
			MCPServers:   mcpServers,
			Environment:  h.mgr.ControlEnv(b.ID, "", nil),
		}
		h.streamRemoteBotTurnWithDrain(
			"grp:"+groupID+":"+b.ID,
			req,
			b.ID,
			"",
			"",
			nil,
			func(mutate func(*bots.BotMessage), persist bool) {
				_ = h.mgr.UpdateGroupMessage(groupID, msg.ID, mutate, persist)
			},
			nil,
			func() { h.drainGroupQueue(groupID) },
		)
	}
	return len(responders), nil
}

func (h *botsHub) drainGroupQueue(groupID string) {
	queueKey := "grp:" + groupID
	if h.mgr.GroupByID(groupID) == nil {
		h.clearQueue(queueKey)
		return
	}
	if h.isGroupActive(groupID) {
		return
	}
	next, ok := h.popQueued(queueKey)
	if !ok {
		return
	}
	sender := next.Sender
	if sender == "" {
		sender = "Owner"
	}
	_, _ = h.startGroupTurn(groupID, sender, next.Text)
}

func (h *botsHub) drainIdleQueues() {
	if h == nil || h.runner == nil {
		return
	}
	h.mu.Lock()
	if len(h.queues) == 0 {
		h.mu.Unlock()
		return
	}
	keys := make([]string, 0, len(h.queues))
	for k := range h.queues {
		keys = append(keys, k)
	}
	h.mu.Unlock()

	ctx := context.Background()
	for _, key := range keys {
		switch {
		case strings.HasPrefix(key, "chat:"):
			if h.isRunActiveAny(ctx, nil, key) {
				continue
			}
			parts := strings.SplitN(key, ":", 3)
			if len(parts) == 3 {
				h.drainChatQueue(parts[1], parts[2])
			}
		case strings.HasPrefix(key, "wk:"):
			if h.isRunActiveAny(ctx, nil, key) {
				continue
			}
			wkID := strings.TrimPrefix(key, "wk:")
			for _, b := range h.mgr.Bots() {
				for _, w := range b.Workers {
					if w.ID == wkID {
						h.drainWorkerQueue(b.ID, wkID)
						break
					}
				}
			}
		case strings.HasPrefix(key, "grp:"):
			grpID := strings.TrimPrefix(key, "grp:")
			if h.isGroupActiveAny(ctx, nil, grpID) {
				continue
			}
			h.drainGroupQueue(grpID)
		}
	}
}

func (s *Server) handleCancelBotGroup(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	groupID := r.PathValue("id")
	cancelled := bh.cancelGroupAny(r.Context(), s.engine, groupID)
	writeJSON(w, http.StatusOK, map[string]any{"cancelled": cancelled})
}

func (s *Server) handleBotQueueAction(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	var in BotQueueActionInput
	if err := decodeJSON(w, r, &in); err != nil || strings.TrimSpace(in.Key) == "" {
		writeJSONError(w, http.StatusBadRequest, "key is required")
		return
	}
	action := strings.TrimSpace(in.Action)
	key := strings.TrimSpace(in.Key)
	switch action {
	case "clear":
		bh.clearQueue(key)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "remove":
		if _, ok := bh.removeQueued(key, in.ID); !ok {
			writeJSONError(w, http.StatusNotFound, "queued message not found")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "move":
		if !bh.moveQueued(key, in.FromIdx, in.ToIdx) {
			writeJSONError(w, http.StatusBadRequest, "invalid move indices")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "steer":
		qm, ok := bh.removeQueued(key, in.ID)
		if !ok {
			writeJSONError(w, http.StatusNotFound, "queued message not found")
			return
		}
		if err := bh.steerQueuedByKey(r.Context(), s.engine, key, qm); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
	default:
		writeJSONError(w, http.StatusBadRequest, "unknown queue action")
	}
}

func (h *botsHub) steerQueuedByKey(ctx context.Context, eng WorkspaceBackend, key string, qm BotQueuedMessage) error {
	switch {
	case strings.HasPrefix(key, "chat:"):
		parts := strings.SplitN(key, ":", 3)
		if len(parts) != 3 {
			return fmt.Errorf("invalid chat queue key")
		}
		botID, chatID := parts[1], parts[2]
		b := h.mgr.BotByID(botID)
		if b == nil {
			return fmt.Errorf("bot not found")
		}
		if b.Paused {
			return fmt.Errorf("bot is paused")
		}
		h.cancelRunAny(ctx, eng, key)
		sender := qm.Sender
		if sender == "" {
			sender = "Owner · Remote"
		}
		_, err := h.startChatTurn(b, chatID, sender, qm.Text)
		return err
	case strings.HasPrefix(key, "wk:"):
		workerID := strings.TrimPrefix(key, "wk:")
		var owner *bots.Bot
		for _, b := range h.mgr.Bots() {
			for _, w := range b.Workers {
				if w.ID == workerID {
					owner = b
					break
				}
			}
			if owner != nil {
				break
			}
		}
		if owner == nil {
			return fmt.Errorf("worker not found")
		}
		if owner.Paused {
			return fmt.Errorf("bot is paused")
		}
		h.cancelRunAny(ctx, eng, key)
		_, err := h.startWorkerTurn(owner, workerID, qm.Text)
		return err
	case strings.HasPrefix(key, "grp:"):
		groupID := strings.TrimPrefix(key, "grp:")
		if h.mgr.GroupByID(groupID) == nil {
			return fmt.Errorf("group not found")
		}
		h.cancelGroupAny(ctx, eng, groupID)
		sender := qm.Sender
		if sender == "" {
			sender = "Owner"
		}
		_, err := h.startGroupTurn(groupID, sender, qm.Text)
		return err
	default:
		return fmt.Errorf("unknown queue key")
	}
}
