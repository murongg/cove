package remote

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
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

// BotsSnapshot is the authenticated remote Bots state returned by
// GET /api/v1/bots/snapshot. Secrets are never included (OS Keychain only).
type BotsSnapshot struct {
	Modes           map[string][]agent.PermissionOption `json:"modes,omitempty"`
	Goals           map[string]bots.GoalBoard           `json:"goals,omitempty"`
	ConnectorStatus map[string]string                   `json:"connector_status,omitempty"`
	DistillStatus   map[string]bots.DistillStatus       `json:"distill_status,omitempty"`
	Bots            []*bots.Bot                         `json:"bots"`
	Groups          []bots.BotGroup                     `json:"groups"`
	ActiveRuns      []string                            `json:"active_runs,omitempty"`
	Queues          map[string][]BotQueuedMessage       `json:"queues,omitempty"`
	HostName        string                              `json:"host_name,omitempty"`
	Version         string                              `json:"version,omitempty"`
	Repos           []string                            `json:"repos,omitempty"`
	Agents          []core.AgentInfo                    `json:"agents,omitempty"`
}

// BotAllowBlockedInput approves a previously blocked channel sender on a remote Bot.
// When MessageID is provided, the host resolves the original blocked message under
// the workspace lock via Manager.AllowBlockedSender.
type BotAllowBlockedInput struct {
	MessageID string `json:"message_id,omitempty"`
	Channel   string `json:"channel,omitempty"`
	SenderID  string `json:"sender_id,omitempty"`
	Label     string `json:"label,omitempty"`
}

// BotPatchInput updates non-secret metadata and settings on a remote Bot.
type BotPatchInput struct {
	Soul            *string   `json:"soul,omitempty"`
	Heartbeat       *string   `json:"heartbeat,omitempty"`
	Provider        *string   `json:"provider,omitempty"`
	Model           *string   `json:"model,omitempty"`
	Effort          *string   `json:"effort,omitempty"`
	ServiceTier     *string   `json:"service_tier,omitempty"`
	PermissionMode  *string   `json:"permission_mode,omitempty"`
	Avatar          *string   `json:"avatar,omitempty"`
	AllowedRepos    *[]string `json:"allowed_repos,omitempty"`
	ToggleUpkeep    *string   `json:"toggle_upkeep,omitempty"` // "tidy_up"|"look_around"|"auto_memory"
	AutoResetMode   *string   `json:"auto_reset_mode,omitempty"`
	DistillProvider *string   `json:"distill_provider,omitempty"`
	DistillModel    *string   `json:"distill_model,omitempty"`
}

// BotMessageInput posts a user turn to a remote Bot chat, worker, or group.
type BotMessageInput struct {
	Text        string                  `json:"text"`
	Sender      string                  `json:"sender,omitempty"`
	Steer       bool                    `json:"steer,omitempty"`
	Attachments []core.AttachmentUpload `json:"attachments,omitempty"`
}

// BotWorkerInput dispatches a new isolated Git worktree worker on the remote host.
type BotWorkerInput struct {
	ChatID string `json:"chat_id,omitempty"`
	Repo   string `json:"repo,omitempty"`
	Prompt string `json:"prompt"`
}

// BotConnectorInput enables/configures a connector on a remote Bot (secret stored
// exclusively in the remote host's OS Keychain / local secret store).
type BotConnectorInput struct {
	Config bots.ConnectorConfig `json:"config"`
	Secret string               `json:"secret,omitempty"`
}

// BotGroupInput creates a multi-bot collaborative group on the remote host.
type BotGroupInput struct {
	Name         string   `json:"name"`
	MemberBotIDs []string `json:"member_bot_ids"`
	RoutingMode  string   `json:"routing_mode,omitempty"`
}

type runEntry struct {
	id     uint64
	cancel context.CancelFunc
}

// A worker can advertise a different catalog from its parent Bot.
func BotModeKey(botID, workerID string, provider agent.Provider) string {
	return botID + ":" + workerID + ":" + string(provider)
}

// botsHub coordinates remote Bot REST handlers, live CLI streaming runs,
// and SSE invalidation broadcasts for Server.
type botsHub struct {
	prefsPath            string
	modes                map[string][]agent.PermissionOption
	mgr                  *bots.Manager
	runner               agent.Runner
	catalogResolver      func(context.Context) ([]core.Repo, []core.AgentInfo)
	forwardApproval      func(ctx context.Context, botID, itemID, hookApprovalID string, allow bool) bool
	desktopActiveRuns    func(ctx context.Context) []string
	forwardCancel        func(ctx context.Context, key string) bool
	forwardWorkerPR      func(ctx context.Context, botID, workerID string, draft bool) bool
	defaultModelResolver func(agent.Provider) string

	mu          sync.Mutex
	runWG       sync.WaitGroup
	nextRunID   uint64
	nextQueueID uint64
	runs        map[string]runEntry
	queues      map[string][]BotQueuedMessage
	approvals   map[string]func(bool)
	subs        map[chan struct{}]struct{}
}

func newBotsHub(mgr *bots.Manager, runner agent.Runner) *botsHub {
	h := &botsHub{
		modes:     make(map[string][]agent.PermissionOption),
		mgr:       mgr,
		runner:    runner,
		runs:      map[string]runEntry{},
		queues:    map[string][]BotQueuedMessage{},
		approvals: map[string]func(bool){},
		subs:      map[chan struct{}]struct{}{},
	}
	if mgr != nil {
		mgr.SetOnChange(h.broadcast)
	}
	return h
}

func (h *botsHub) waitRuns() {
	if h == nil {
		return
	}
	h.runWG.Wait()
}

func (h *botsHub) broadcast() {
	if h == nil {
		return
	}
	h.mu.Lock()
	for ch := range h.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	h.mu.Unlock()
}

func (h *botsHub) subscribe() (chan struct{}, func()) {
	ch := make(chan struct{}, 8)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs, ch)
		h.mu.Unlock()
	}
}

func (h *botsHub) setRun(key string, cancel context.CancelFunc) uint64 {
	h.mu.Lock()
	if prev, ok := h.runs[key]; ok && prev.cancel != nil {
		prev.cancel()
	}
	h.nextRunID++
	id := h.nextRunID
	h.runs[key] = runEntry{id: id, cancel: cancel}
	h.mu.Unlock()
	h.broadcast()
	return id
}

func (h *botsHub) clearRun(key string, id uint64) bool {
	h.mu.Lock()
	// Only evict the entry if a newer run for the same key has not replaced it.
	cleared := false
	if cur, ok := h.runs[key]; ok && cur.id == id {
		delete(h.runs, key)
		cleared = true
	}
	h.mu.Unlock()
	h.broadcast()
	return cleared
}

func (h *botsHub) cancelRun(key string) bool {
	h.mu.Lock()
	entry, ok := h.runs[key]
	if ok {
		delete(h.runs, key)
	}
	h.mu.Unlock()
	if ok && entry.cancel != nil {
		entry.cancel()
		h.broadcast()
		return true
	}
	return false
}

func (h *botsHub) cancelPrefix(prefix string) bool {
	if h == nil || prefix == "" {
		return false
	}
	h.mu.Lock()
	var cancels []context.CancelFunc
	for k, entry := range h.runs {
		if strings.HasPrefix(k, prefix) {
			if entry.cancel != nil {
				cancels = append(cancels, entry.cancel)
			}
			delete(h.runs, k)
		}
	}
	h.mu.Unlock()
	for _, fn := range cancels {
		fn()
	}
	if len(cancels) > 0 {
		h.broadcast()
		return true
	}
	return false
}

func (h *botsHub) cancelGroupBotRuns(botID string) bool {
	if h == nil || botID == "" {
		return false
	}
	suffix := ":" + botID
	h.mu.Lock()
	var cancels []context.CancelFunc
	for k, entry := range h.runs {
		if strings.HasPrefix(k, "grp:") && strings.HasSuffix(k, suffix) {
			if entry.cancel != nil {
				cancels = append(cancels, entry.cancel)
			}
			delete(h.runs, k)
		}
	}
	h.mu.Unlock()
	for _, fn := range cancels {
		fn()
	}
	if len(cancels) > 0 {
		h.broadcast()
		return true
	}
	return false
}

func (h *botsHub) cancelBotRuns(ctx context.Context, eng WorkspaceBackend, botID string) {
	if h == nil || botID == "" {
		return
	}
	if b := h.mgr.BotByID(botID); b != nil {
		for _, wk := range b.Workers {
			h.cancelRunAny(ctx, eng, "wk:"+wk.ID)
		}
	}
	h.cancelPrefix("chat:" + botID + ":")
	h.cancelGroupBotRuns(botID)
	// Also cancel any Desktop-owned active runs for this bot.
	for _, rk := range h.peerActiveRunKeys(ctx, eng) {
		if strings.HasPrefix(rk, "chat:"+botID+":") || (strings.HasPrefix(rk, "grp:") && strings.HasSuffix(rk, ":"+botID)) {
			h.forwardCancelRun(ctx, eng, rk)
		}
	}
}

func (h *botsHub) cancelAll() {
	if h == nil {
		return
	}
	h.mu.Lock()
	var cancels []context.CancelFunc
	for k, entry := range h.runs {
		if entry.cancel != nil {
			cancels = append(cancels, entry.cancel)
		}
		delete(h.runs, k)
	}
	var pending []func(bool)
	for id, fn := range h.approvals {
		pending = append(pending, fn)
		delete(h.approvals, id)
	}
	h.mu.Unlock()
	for _, fn := range pending {
		fn(false)
	}
	for _, fn := range cancels {
		fn()
	}
}

func (h *botsHub) registerApproval(itemID string, resolve func(bool)) {
	if h == nil || itemID == "" || resolve == nil {
		return
	}
	h.mu.Lock()
	h.approvals[itemID] = resolve
	h.mu.Unlock()
}

func (h *botsHub) unregisterApproval(itemID string) {
	if h == nil || itemID == "" {
		return
	}
	h.mu.Lock()
	delete(h.approvals, itemID)
	h.mu.Unlock()
}

func (h *botsHub) resolveApproval(itemID string, allow bool) bool {
	if h == nil || itemID == "" {
		return false
	}
	h.mu.Lock()
	fn := h.approvals[itemID]
	delete(h.approvals, itemID)
	h.mu.Unlock()
	if fn != nil {
		fn(allow)
		return true
	}
	return false
}

func (h *botsHub) resolveWorkspaceCatalog(ctx context.Context, eng WorkspaceBackend) ([]core.Repo, []core.AgentInfo) {
	if eng != nil {
		snap := eng.Snapshot()
		return snap.Repos, snap.Agents
	}
	// When Desktop is attached, Server.engine is nil; delegate to resident's yamux/prefs resolver.
	if h != nil && h.catalogResolver != nil {
		return h.catalogResolver(ctx)
	}
	return nil, nil
}

func (h *botsHub) resolveWorkspaceRepos(ctx context.Context, eng WorkspaceBackend) []core.Repo {
	repos, _ := h.resolveWorkspaceCatalog(ctx, eng)
	return repos
}

func (h *botsHub) activeRunKeys() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, 0, len(h.runs))
	for k := range h.runs {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func (h *botsHub) peerActiveRunKeys(ctx context.Context, eng WorkspaceBackend) []string {
	if eng != nil {
		if bb, ok := eng.(botRunsBackend); ok {
			return bb.ActiveBotRuns(ctx)
		}
	}
	if h != nil && h.desktopActiveRuns != nil {
		return h.desktopActiveRuns(ctx)
	}
	return nil
}

func (h *botsHub) allActiveRunKeys(ctx context.Context, eng WorkspaceBackend) []string {
	local := h.activeRunKeys()
	peer := h.peerActiveRunKeys(ctx, eng)
	if len(peer) == 0 {
		return local
	}
	seen := make(map[string]struct{}, len(local)+len(peer))
	out := make([]string, 0, len(local)+len(peer))
	for _, k := range local {
		if _, ok := seen[k]; !ok {
			seen[k] = struct{}{}
			out = append(out, k)
		}
	}
	for _, k := range peer {
		if k = strings.TrimSpace(k); k != "" {
			if _, ok := seen[k]; !ok {
				seen[k] = struct{}{}
				out = append(out, k)
			}
		}
	}
	slices.Sort(out)
	return out
}

func (h *botsHub) isRunActiveAny(ctx context.Context, eng WorkspaceBackend, key string) bool {
	if h.isRunActive(key) {
		return true
	}
	return slices.Contains(h.peerActiveRunKeys(ctx, eng), key)
}

func (h *botsHub) isGroupActiveAny(ctx context.Context, eng WorkspaceBackend, groupID string) bool {
	if h.isGroupActive(groupID) {
		return true
	}
	prefix := "grp:" + groupID + ":"
	for _, k := range h.peerActiveRunKeys(ctx, eng) {
		if strings.HasPrefix(k, prefix) {
			return true
		}
	}
	return false
}

func (h *botsHub) forwardCancelRun(ctx context.Context, eng WorkspaceBackend, key string) bool {
	if eng != nil {
		if bb, ok := eng.(botRunsBackend); ok {
			return bb.CancelBotRun(ctx, key)
		}
	}
	if h != nil && h.forwardCancel != nil {
		return h.forwardCancel(ctx, key)
	}
	return false
}

func (h *botsHub) cancelRunAny(ctx context.Context, eng WorkspaceBackend, key string) bool {
	local := h.cancelRun(key)
	peer := h.forwardCancelRun(ctx, eng, key)
	if peer {
		h.broadcast()
	}
	return local || peer
}

func (h *botsHub) cancelGroupAny(ctx context.Context, eng WorkspaceBackend, groupID string) bool {
	prefix := "grp:" + groupID + ":"
	local := h.cancelPrefix(prefix)
	peer := h.forwardCancelRun(ctx, eng, prefix)
	if peer {
		h.broadcast()
	}
	return local || peer
}

func (h *botsHub) resolveModel(b *bots.Bot, prov agent.Provider) string {
	if b != nil {
		if m := strings.TrimSpace(b.Model); m != "" {
			return m
		}
	}
	if h != nil && h.defaultModelResolver != nil {
		return strings.TrimSpace(h.defaultModelResolver(prov))
	}
	return ""
}

func (s *Server) registerBotsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/bots/snapshot", s.requireAuth(s.handleBotsSnapshot))
	mux.HandleFunc("GET /api/v1/bots/events", s.requireAuth(s.handleBotsEventsSSE))

	mux.HandleFunc("POST /api/v1/bots", s.requireAuth(s.handleCreateBot))
	mux.HandleFunc("DELETE /api/v1/bots/{id}", s.requireAuth(s.handleDeleteBot))
	mux.HandleFunc("POST /api/v1/bots/{id}/pause", s.requireAuth(s.handleToggleBotPause))
	mux.HandleFunc("PATCH /api/v1/bots/{id}", s.requireAuth(s.handlePatchBot))

	mux.HandleFunc("POST /api/v1/bots/{id}/chats", s.requireAuth(s.handleCreateBotChat))
	mux.HandleFunc("DELETE /api/v1/bots/{id}/chats/{chatID}", s.requireAuth(s.handleDeleteBotChat))
	mux.HandleFunc("POST /api/v1/bots/{id}/chats/{chatID}/reset", s.requireAuth(s.handleResetBotChat))
	mux.HandleFunc("POST /api/v1/bots/{id}/chats/{chatID}/messages", s.requireAuth(s.handleSendBotChatMessage))
	mux.HandleFunc("POST /api/v1/bots/{id}/chats/{chatID}/cancel", s.requireAuth(s.handleCancelBotChat))

	mux.HandleFunc("POST /api/v1/bots/{id}/workers", s.requireAuth(s.handleDispatchBotWorker))
	mux.HandleFunc("DELETE /api/v1/bots/{id}/workers/{workerID}", s.requireAuth(s.handleDeleteBotWorker))
	mux.HandleFunc("GET /api/v1/bots/{id}/workers/{workerID}/diff", s.requireAuth(s.handleBotWorkerDiff))
	mux.HandleFunc("POST /api/v1/bots/{id}/workers/{workerID}/messages", s.requireAuth(s.handleSendBotWorkerMessage))
	mux.HandleFunc("POST /api/v1/bots/{id}/workers/{workerID}/cancel", s.requireAuth(s.handleCancelBotWorker))

	mux.HandleFunc("POST /api/v1/bots/{id}/items/{itemID}/resolve", s.requireAuth(s.handleResolveBotItem))

	mux.HandleFunc("POST /api/v1/bots/{id}/goals", s.requireAuth(s.handleBotGoal))
	mux.HandleFunc("POST /api/v1/bots/{id}/automations", s.requireAuth(s.handleAddBotAutomation))
	mux.HandleFunc("PATCH /api/v1/bots/{id}/automations/{autoID}", s.requireAuth(s.handleUpdateBotAutomation))
	mux.HandleFunc("DELETE /api/v1/bots/{id}/automations/{autoID}", s.requireAuth(s.handleDeleteBotAutomation))
	mux.HandleFunc("POST /api/v1/bots/{id}/automations/{autoID}/toggle", s.requireAuth(s.handleToggleBotAutomation))
	mux.HandleFunc("POST /api/v1/bots/{id}/automations/{autoID}/run", s.requireAuth(s.handleRunBotAutomation))

	mux.HandleFunc("POST /api/v1/bots/{id}/memory", s.requireAuth(s.handleSaveBotMemory))
	mux.HandleFunc("PATCH /api/v1/bots/{id}/memory/{memID}", s.requireAuth(s.handleSaveBotMemory))
	mux.HandleFunc("DELETE /api/v1/bots/{id}/memory/{memID}", s.requireAuth(s.handleForgetBotMemory))
	mux.HandleFunc("POST /api/v1/bots/{id}/memory/tidy", s.requireAuth(s.handleTidyBotMemory))
	mux.HandleFunc("POST /api/v1/bots/{id}/memory/undo", s.requireAuth(s.handleUndoBotMemory))

	mux.HandleFunc("POST /api/v1/bots/{id}/connectors", s.requireAuth(s.handleConfigureBotConnector))
	mux.HandleFunc("DELETE /api/v1/bots/{id}/connectors/{kind}", s.requireAuth(s.handleRemoveBotConnector))
	mux.HandleFunc("POST /api/v1/bots/{id}/allow-blocked", s.requireAuth(s.handleAllowBlockedBotSender))
	mux.HandleFunc("POST /api/v1/bots/{id}/allowed-users", s.requireAuth(s.handleAddBotAllowedUser))
	mux.HandleFunc("POST /api/v1/bots/{id}/keep-only-owner", s.requireAuth(s.handleKeepOnlyBotOwner))

	mux.HandleFunc("POST /api/v1/bots/groups", s.requireAuth(s.handleCreateBotGroup))
	mux.HandleFunc("DELETE /api/v1/bots/groups/{id}", s.requireAuth(s.handleDeleteBotGroup))
	mux.HandleFunc("POST /api/v1/bots/groups/{id}/messages", s.requireAuth(s.handleSendBotGroupMessage))
	mux.HandleFunc("POST /api/v1/bots/groups/{id}/cancel", s.requireAuth(s.handleCancelBotGroup))
	mux.HandleFunc("POST /api/v1/bots/queue", s.requireAuth(s.handleBotQueueAction))
}

func (s *Server) requireBots(w http.ResponseWriter) *botsHub {
	if s.bots == nil || s.bots.mgr == nil {
		writeJSONError(w, http.StatusNotImplemented, "bots runtime is not enabled on this host")
		return nil
	}
	// Pull peer edits and sandboxed sidecar updates (goals, MEMORY.md, SOUL.md,
	// automations, offers) before serving reads or mutations so remote API never
	// returns stale bot state.
	s.bots.mgr.SyncAllSidecars()
	return s.bots
}

func (s *Server) handleBotsSnapshot(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	host, _ := s.identity()
	repos, agents := bh.resolveWorkspaceCatalog(r.Context(), s.engine)
	var repoNames []string
	if len(repos) > 0 {
		names := make(bots.RepoNames)
		for _, repo := range repos {
			names.Add(repo.Name)
		}
		for _, repo := range repos {
			if ref := names.Ref(repo.Name, repo.Path); strings.TrimSpace(ref) != "" {
				repoNames = append(repoNames, ref)
			}
		}
	}
	bh.mu.Lock()
	modes := maps.Clone(bh.modes)
	bh.mu.Unlock()
	bh.mgr.ReconcileWorkers()
	botsList := bh.mgr.Bots()
	var connStatus map[string]string
	if cs := bh.mgr.Connectors(); cs != nil {
		connStatus = cs.Status()
		for _, b := range botsList {
			for _, c := range b.Connectors {
				if st := cs.State(b, c); st != "" {
					if connStatus == nil {
						connStatus = map[string]string{}
					}
					connStatus[b.ID+":"+string(c.Kind)] = st
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, BotsSnapshot{
		Modes:           modes,
		Bots:            botsList,
		Goals:           bh.mgr.GoalBoards(),
		ConnectorStatus: connStatus,
		DistillStatus:   bh.mgr.DistillStatuses(),
		Groups:          bh.mgr.Groups(),
		ActiveRuns:      bh.allActiveRunKeys(r.Context(), s.engine),
		Queues:          bh.snapshotQueues(),
		HostName:        host.Name,
		Version:         host.Version,
		Repos:           repoNames,
		Agents:          agents,
	})
}

func (s *Server) handleBotsEventsSSE(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch, unsub := bh.subscribe()
	defer unsub()

	fmt.Fprint(w, "event: bots.ready\ndata: {}\n\n")
	flusher.Flush()

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ch:
			fmt.Fprint(w, "event: bots.changed\ndata: {}\n\n")
			flusher.Flush()
		case <-heartbeat.C:
			fmt.Fprint(w, ": heartbeat\n\n")
			flusher.Flush()
		}
	}
}

func (s *Server) handleCreateBot(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	var in bots.CreateBotInput
	if err := decodeJSON(w, r, &in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if strings.TrimSpace(in.OwnerName) == "" {
		in.OwnerName = "Owner"
	}
	if strings.TrimSpace(in.Provider) == "" {
		_, agents := bh.resolveWorkspaceCatalog(r.Context(), s.engine)
		for _, ag := range agents {
			if ag.Enabled && ag.Installed && strings.TrimSpace(ag.ID) != "" {
				in.Provider = strings.TrimSpace(ag.ID)
				break
			}
		}
	}
	b, err := bh.mgr.CreateBot(in)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, toWireBot(b))
}

func (s *Server) handleDeleteBot(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	id := r.PathValue("id")
	if b := bh.mgr.BotByID(id); b != nil {
		for _, wk := range b.Workers {
			bh.clearQueue("wk:" + wk.ID)
		}
	}
	bh.cancelBotRuns(r.Context(), s.engine, id)
	bh.clearQueuesPrefix("chat:" + id + ":")
	if err := bh.mgr.DeleteBot(id); err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	bh.mu.Lock()
	for key := range bh.modes {
		if strings.HasPrefix(key, id+":") {
			delete(bh.modes, key)
		}
	}
	bh.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handleToggleBotPause(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	botID := r.PathValue("id")
	paused, err := bh.mgr.TogglePause(botID)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	if paused {
		bh.cancelBotRuns(r.Context(), s.engine, botID)
	} else {
		bh.drainIdleQueues()
	}
	writeJSON(w, http.StatusOK, map[string]any{"paused": paused})
}

func (s *Server) handlePatchBot(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	id := r.PathValue("id")
	if bh.mgr.BotByID(id) == nil {
		writeJSONError(w, http.StatusNotFound, "bot not found")
		return
	}
	var in BotPatchInput
	if err := decodeJSON(w, r, &in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if in.Soul != nil {
		if err := bh.mgr.UpdateSoul(id, *in.Soul); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if in.Heartbeat != nil {
		if err := bh.mgr.UpdateHeartbeat(id, *in.Heartbeat); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if in.Provider != nil || in.Model != nil || in.Effort != nil || in.ServiceTier != nil {
		cur := bh.mgr.BotByID(id)
		if cur == nil {
			writeJSONError(w, http.StatusNotFound, "bot not found")
			return
		}
		prov := cur.Provider
		model := cur.Model
		effort := cur.Effort
		tier := cur.ServiceTier
		providerChanged := false
		if in.Provider != nil {
			nextProv := strings.TrimSpace(*in.Provider)
			if nextProv != "" && !strings.EqualFold(nextProv, strings.TrimSpace(cur.Provider)) {
				providerChanged = true
				prov = nextProv
				// Switching provider invalidates provider-specific model/effort/tier
				// defaults unless explicitly provided in the same patch.
				model = ""
				effort = ""
				tier = ""
			} else if nextProv != "" {
				prov = nextProv
			}
		}
		if in.Model != nil {
			model = *in.Model
		}
		if in.Effort != nil {
			effort = *in.Effort
		}
		if in.ServiceTier != nil {
			tier = *in.ServiceTier
		}
		if providerChanged {
			// Cancel active runs before switching provider so an in-flight turn on the
			// old provider cannot write back an incompatible SessionID.
			bh.cancelBotRuns(r.Context(), s.engine, id)
		}
		if err := bh.mgr.SetAgentAndModel(id, prov, model, effort, tier); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if in.PermissionMode != nil {
		if err := bh.mgr.SetPermissionMode(id, *in.PermissionMode); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if in.Avatar != nil {
		if err := bh.mgr.UpdateAvatar(id, *in.Avatar); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if in.AllowedRepos != nil {
		if err := bh.mgr.SetAllowedRepos(id, *in.AllowedRepos); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if in.ToggleUpkeep != nil {
		if err := bh.mgr.ToggleUpkeep(id, *in.ToggleUpkeep); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if in.AutoResetMode != nil {
		if err := bh.mgr.SetAutoResetMode(id, *in.AutoResetMode); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if in.DistillProvider != nil || in.DistillModel != nil {
		cur := bh.mgr.BotByID(id)
		if cur == nil {
			writeJSONError(w, http.StatusNotFound, "bot not found")
			return
		}
		dp := cur.DistillProvider
		dm := cur.DistillModel
		if in.DistillProvider != nil {
			dp = *in.DistillProvider
		}
		if in.DistillModel != nil {
			dm = *in.DistillModel
		}
		if err := bh.mgr.SetDistillModel(id, dp, dm); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, toWireBot(bh.mgr.BotByID(id)))
}

func (s *Server) handleCreateBotChat(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	var body struct {
		Title string `json:"title"`
	}
	_ = decodeJSON(w, r, &body)
	ch, err := bh.mgr.CreateChat(r.PathValue("id"), body.Title)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, ch)
}

func (s *Server) handleDeleteBotChat(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	botID := r.PathValue("id")
	chatID := r.PathValue("chatID")
	// Validate before cancelling so attempting to delete the primary Home Chat
	// never kills its active turn or wipes its queue before returning 400.
	if b := bh.mgr.BotByID(botID); b != nil && len(b.Chats) > 0 && b.Chats[0].ID == chatID {
		writeJSONError(w, http.StatusBadRequest, "cannot delete primary home chat")
		return
	}
	if err := bh.mgr.DeleteChat(botID, chatID); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	bh.cancelRunAny(r.Context(), s.engine, "chat:"+botID+":"+chatID)
	bh.clearQueue("chat:" + botID + ":" + chatID)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": chatID})
}

func (s *Server) handleResetBotChat(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	botID := r.PathValue("id")
	chatID := r.PathValue("chatID")
	runKey := "chat:" + botID + ":" + chatID
	// Cancel any in-flight turn and drop queued messages before resetting so an
	// old turn cannot write back its SessionID after the reset divider.
	bh.cancelRunAny(r.Context(), s.engine, runKey)
	bh.clearQueue(runKey)
	if err := bh.mgr.ResetChatSession(botID, chatID, false); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reset": true})
}

func (s *Server) handleSendBotChatMessage(w http.ResponseWriter, r *http.Request, dev PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	botID := r.PathValue("id")
	chatID := strings.TrimSpace(r.PathValue("chatID"))
	b := bh.mgr.BotByID(botID)
	if b == nil {
		writeJSONError(w, http.StatusNotFound, "bot not found")
		return
	}
	if b.Paused {
		writeJSONError(w, http.StatusConflict, "bot is paused")
		return
	}
	var in BotMessageInput
	if err := decodeJSON(w, r, &in); err != nil || (strings.TrimSpace(in.Text) == "" && len(in.Attachments) == 0) {
		writeJSONError(w, http.StatusBadRequest, "text or attachments required")
		return
	}
	attRoot := filepath.Join(bh.mgr.Store().BotDir(b.Slug), "attachments")
	staged, cleanup, stageErr := core.StageAttachments(attRoot, in.Attachments)
	if stageErr != nil {
		writeJSONError(w, http.StatusBadRequest, stageErr.Error())
		return
	}
	accepted := false
	defer func() {
		if !accepted {
			cleanup()
		}
	}()
	sender := strings.TrimSpace(in.Sender)
	if sender == "" {
		if strings.TrimSpace(dev.Name) != "" {
			sender = "Owner · " + dev.Name
		} else {
			sender = "Owner · Remote"
		}
	}
	if chatID == "" && len(b.Chats) > 0 {
		chatID = b.Chats[0].ID
	}
	chatExists := false
	for _, ch := range b.Chats {
		if ch.ID == chatID {
			chatExists = true
			break
		}
	}
	if !chatExists {
		writeJSONError(w, http.StatusNotFound, "chat not found")
		return
	}
	text := strings.TrimSpace(in.Text)

	// Support `/worker <prompt>` shorthand remotely as well (independent of active chat turn).
	if strings.HasPrefix(strings.ToLower(text), "/worker ") {
		task := strings.TrimSpace(text[len("/worker "):])
		if task != "" {
			if _, err := bh.mgr.AppendChatMessage(b.ID, chatID, bots.BotMessage{
				Kind:   "user",
				Sender: sender,
				Text:   text,
			}); err != nil {
				writeJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			wk, wErr := s.launchRemoteBotWorker(r.Context(), bh, b, chatID, "", task)
			if wErr != nil {
				status := http.StatusInternalServerError
				if errors.Is(wErr, bots.ErrRepoNotAllowed) {
					status = http.StatusForbidden
				}
				writeJSONError(w, status, wErr.Error())
				return
			}
			writeJSON(w, http.StatusAccepted, map[string]any{"worker": wk})
			return
		}
	}

	runKey := "chat:" + b.ID + ":" + chatID
	if bh.runner != nil && bh.isRunActiveAny(r.Context(), s.engine, runKey) {
		if !in.Steer {
			accepted = true
			qm, pos := bh.enqueueWithAttachments(runKey, text, sender, staged)
			writeJSON(w, http.StatusAccepted, map[string]any{"queued": qm, "position": pos})
			return
		}
		bh.cancelRunAny(r.Context(), s.engine, runKey)
	}

	msg, err := bh.startChatTurnWithAttachments(b, chatID, sender, text, staged)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	accepted = true
	writeJSON(w, http.StatusAccepted, map[string]any{"message": wireBotMessage{BotMessage: msg, Streaming: msg.Streaming}})
}

func (s *Server) handleCancelBotChat(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	runKey := "chat:" + r.PathValue("id") + ":" + r.PathValue("chatID")
	writeJSON(w, http.StatusOK, map[string]any{"cancelled": bh.cancelRunAny(r.Context(), s.engine, runKey)})
}

func (s *Server) handleDispatchBotWorker(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	b := bh.mgr.BotByID(r.PathValue("id"))
	if b == nil {
		writeJSONError(w, http.StatusNotFound, "bot not found")
		return
	}
	if b.Paused {
		writeJSONError(w, http.StatusConflict, "bot is paused")
		return
	}
	var in BotWorkerInput
	if err := decodeJSON(w, r, &in); err != nil || strings.TrimSpace(in.Prompt) == "" {
		writeJSONError(w, http.StatusBadRequest, "prompt is required")
		return
	}
	chatID := strings.TrimSpace(in.ChatID)
	if chatID == "" && len(b.Chats) > 0 {
		chatID = b.Chats[0].ID
	}
	if chatID != "" {
		chatExists := false
		for _, ch := range b.Chats {
			if ch.ID == chatID {
				chatExists = true
				break
			}
		}
		if !chatExists && len(b.Chats) > 0 {
			chatID = b.Chats[0].ID
		}
	}
	wk, err := s.launchRemoteBotWorker(r.Context(), bh, b, chatID, strings.TrimSpace(in.Repo), strings.TrimSpace(in.Prompt))
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, bots.ErrRepoNotAllowed) {
			status = http.StatusForbidden
		}
		writeJSONError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, wk)
}

func (s *Server) launchRemoteBotWorker(ctx context.Context, bh *botsHub, b *bots.Bot, chatID, preferredRepo, prompt string) (bots.BotWorker, error) {
	return bh.launchWorkerWithContext(ctx, s.engine, b, chatID, preferredRepo, prompt)
}

func (bh *botsHub) launchWorker(eng WorkspaceBackend, b *bots.Bot, chatID, preferredRepo, prompt string) (bots.BotWorker, error) {
	return bh.launchWorkerWithContext(context.Background(), eng, b, chatID, preferredRepo, prompt)
}

func (bh *botsHub) launchWorkerWithContext(ctx context.Context, eng WorkspaceBackend, b *bots.Bot, chatID, preferredRepo, prompt string) (bots.BotWorker, error) {
	if b == nil || len(b.AllowedRepos) == 0 {
		return bots.BotWorker{}, bots.ErrRepoNotAllowed
	}
	requested := strings.TrimSpace(preferredRepo)
	if requested == "" {
		requested = strings.TrimSpace(b.AllowedRepos[0])
	}
	if err := bots.CheckRepoAllowed(b, requested); err != nil {
		return bots.BotWorker{}, err
	}
	repoName := requested
	repoPath := ""
	byPath := filepath.IsAbs(requested)
	for _, r := range bh.resolveWorkspaceRepos(ctx, eng) {
		if (byPath && filepath.Clean(r.Path) == filepath.Clean(requested)) || (!byPath && requested != "" && strings.EqualFold(r.Name, requested)) {
			repoName = r.Name
			repoPath = r.Path
			break
		}
	}
	// Only permit a direct local git path outside workspace repos if that exact
	// absolute path is explicitly authorized in b.AllowedRepos.
	if repoPath == "" && byPath {
		explicitPathAllowed := false
		for _, allowed := range b.AllowedRepos {
			if filepath.IsAbs(strings.TrimSpace(allowed)) && filepath.Clean(strings.TrimSpace(allowed)) == filepath.Clean(requested) {
				explicitPathAllowed = true
				break
			}
		}
		if !explicitPathAllowed {
			return bots.BotWorker{}, bots.ErrRepoNotAllowed
		}
		if st, err := os.Stat(filepath.Join(requested, ".git")); err == nil && (st.IsDir() || st.Mode().IsRegular()) {
			repoPath = requested
			repoName = filepath.Base(requested)
		}
	}
	if byPath && repoPath == "" {
		return bots.BotWorker{}, bots.ErrRepoNotAllowed
	}
	if repoPath != "" {
		if err := bots.CheckRepoAllowed(b, repoPath); err != nil && bots.CheckRepoAllowed(b, repoName) != nil {
			return bots.BotWorker{}, err
		}
	}
	if repoName == "" {
		repoName = "workspace"
	}
	branch := fmt.Sprintf("bot/%s-%d-%s", b.Slug, time.Now().Unix()%10000, randomTokenHex(2))
	wtPath := filepath.Join(bh.mgr.Store().BotDir(b.Slug), "worktrees", strings.ReplaceAll(branch, "/", "-"))
	if repoPath != "" {
		// Only require git.CreateWorktree when repoPath is a real git checkout; surface errors instead of
		// silently dropping the worker into an empty non-git directory.
		if st, statErr := os.Stat(filepath.Join(repoPath, ".git")); statErr == nil && (st.IsDir() || st.Mode().IsRegular()) {
			finalBranch, finalWt, _, err := git.CreateWorktree(context.Background(), repoPath, wtPath, branch, "", false)
			if err != nil {
				return bots.BotWorker{}, fmt.Errorf("create worktree: %w", err)
			}
			if finalBranch != "" {
				branch = finalBranch
			}
			if finalWt != "" {
				wtPath = finalWt
			}
		}
	}
	wk, err := bh.mgr.RegisterWorker(b.ID, bots.BotWorker{
		ChatID:       chatID,
		RepoName:     repoName,
		RepoPath:     repoPath,
		Branch:       branch,
		WorktreePath: wtPath,
		Title:        prompt,
		Status:       "running",
	})
	if err != nil {
		return bots.BotWorker{}, err
	}
	_, _ = bh.mgr.AppendChatMessage(b.ID, chatID, bots.BotMessage{
		Kind:      "assistant",
		BotID:     b.ID,
		Text:      fmt.Sprintf("Dispatched isolated worktree worker `%s` on `%s`.", wk.Branch, wk.RepoName),
		WorkerRef: wk.ID,
	})
	if bh.runner != nil {
		mcpServers := bh.mgr.ResolveMCPServers(b.ID)
		if fresh := bh.mgr.BotByID(b.ID); fresh != nil {
			b = fresh
		}
		assistantMsg, aErr := bh.mgr.AppendWorkerMessage(b.ID, wk.ID, bots.BotMessage{
			Kind:      "assistant",
			BotID:     b.ID,
			Streaming: true,
		})
		if aErr == nil {
			workDir := wk.WorktreePath
			if workDir == "" {
				workDir = bh.mgr.Store().BotDir(b.Slug)
			}
			_ = os.MkdirAll(workDir, 0o700)
			prov := parseResidentBotProvider(b.Provider)
			req := agent.RunRequest{
				Provider:     prov,
				WorktreePath: workDir,
				Prompt:       prompt,
				Model:        bh.resolveModel(b, prov),
				CodexPrivate: bh.isolateCodex(prov, "", false),
				Effort:       strings.TrimSpace(b.Effort),
				ServiceTier:  strings.TrimSpace(b.ServiceTier),
				Mode:         bots.ParsePermissionMode(prov, b.PermissionMode),
				ThreadID:     "bot-wk::" + b.ID + "::" + wk.ID,
				MCPServers:   mcpServers,
				Environment:  bh.mgr.ControlEnv(b.ID, chatID, nil),
			}
			bh.streamRemoteBotTurnWithDrain(
				"wk:"+wk.ID,
				req,
				b.ID,
				"",
				wk.ID,
				func(sid string) { _ = bh.mgr.SetWorkerSession(b.ID, wk.ID, sid, req.CodexPrivate) },
				func(mutate func(*bots.BotMessage), persist bool) {
					_ = bh.mgr.UpdateWorkerMessage(b.ID, wk.ID, assistantMsg.ID, mutate, persist)
				},
				func(failed bool) {
					bh.finalizeWorkerStatus(b.ID, wk.ID, wk.WorktreePath, failed)
				},
				func() { bh.drainWorkerQueue(b.ID, wk.ID) },
			)
		}
	}
	return wk, nil
}

func (bh *botsHub) finalizeWorkerStatus(botID, workerID, worktreePath string, failed bool) {
	status := "ready"
	if failed {
		status = "error"
	}
	var added, removed, filesCount int
	if strings.TrimSpace(worktreePath) != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		files, err := git.StatusAndDiffs(ctx, worktreePath, "")
		cancel()
		if err == nil {
			filesCount = len(files)
			for _, f := range files {
				oldLines := 0
				if f.OldContent != "" {
					oldLines = strings.Count(f.OldContent, "\n") + 1
				}
				newLines := 0
				if f.NewContent != "" {
					newLines = strings.Count(f.NewContent, "\n") + 1
				}
				if newLines >= oldLines {
					added += newLines - oldLines
				} else {
					removed += oldLines - newLines
				}
			}
		}
	}
	_ = bh.mgr.UpdateWorkerStatus(botID, workerID, status, added, removed, filesCount)
}

func (s *Server) handleBotWorkerDiff(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	b := bh.mgr.BotByID(r.PathValue("id"))
	if b == nil {
		writeJSONError(w, http.StatusNotFound, "bot not found")
		return
	}
	workerID := r.PathValue("workerID")
	var wk *bots.BotWorker
	for i := range b.Workers {
		if b.Workers[i].ID == workerID {
			cp := b.Workers[i]
			wk = &cp
			break
		}
	}
	if wk == nil {
		writeJSONError(w, http.StatusNotFound, "worker not found")
		return
	}
	if strings.TrimSpace(wk.WorktreePath) == "" {
		writeJSON(w, http.StatusOK, map[string]any{"files": []git.FileChange{}})
		return
	}
	files, err := git.StatusAndDiffs(r.Context(), wk.WorktreePath, "")
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"files": []git.FileChange{}, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files})
}

func (s *Server) handleSendBotWorkerMessage(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	botID := r.PathValue("id")
	workerID := r.PathValue("workerID")
	b := bh.mgr.BotByID(botID)
	if b == nil {
		writeJSONError(w, http.StatusNotFound, "bot not found")
		return
	}
	if b.Paused {
		writeJSONError(w, http.StatusConflict, "bot is paused")
		return
	}
	var in BotMessageInput
	if err := decodeJSON(w, r, &in); err != nil || strings.TrimSpace(in.Text) == "" {
		writeJSONError(w, http.StatusBadRequest, "text is required")
		return
	}
	text := strings.TrimSpace(in.Text)
	runKey := "wk:" + workerID
	if bh.runner != nil && bh.isRunActiveAny(r.Context(), s.engine, runKey) {
		if !in.Steer {
			qm, pos := bh.enqueue(runKey, text, "Owner · Step in")
			writeJSON(w, http.StatusAccepted, map[string]any{"queued": qm, "position": pos})
			return
		}
		bh.cancelRunAny(r.Context(), s.engine, runKey)
	}
	assistantMsg, err := bh.startWorkerTurn(b, workerID, text)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if bh.runner == nil {
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"message": wireBotMessage{BotMessage: assistantMsg, Streaming: assistantMsg.Streaming}})
}

func (s *Server) handleCancelBotWorker(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cancelled": bh.cancelRunAny(r.Context(), s.engine, "wk:"+r.PathValue("workerID"))})
}

func (s *Server) handleDeleteBotWorker(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	botID := r.PathValue("id")
	workerID := r.PathValue("workerID")
	if err := bh.mgr.RemoveWorker(botID, workerID); err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	bh.cancelRunAny(r.Context(), s.engine, "wk:"+workerID)
	bh.clearQueue("wk:" + workerID)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": workerID})
}

func isBotDenyKeyword(decision string) bool {
	lower := strings.ToLower(strings.TrimSpace(decision))
	if lower == "" {
		return false
	}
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

func isRemoteBotItemDenied(decision string, item bots.BotItem) bool {
	trimmed := strings.TrimSpace(decision)
	// Binary [Allow, Deny] approval cards store the localized deny label at
	// Suggestions[1]. Multi-option cards such as [Approve & Push, Draft PR, Deny]
	// must NOT treat index 1 ("Draft PR") as a denial.
	if item.Kind == bots.ItemKindApproval && len(item.Suggestions) == 2 {
		if deny := strings.TrimSpace(item.Suggestions[1]); deny != "" && strings.EqualFold(trimmed, deny) {
			return true
		}
	}
	return isBotDenyKeyword(trimmed)
}

func isBotDraftPRChoice(decision string) bool {
	lower := strings.ToLower(strings.TrimSpace(decision))
	for _, kw := range []string{"draft", "草稿", "ドラフト", "초안", "entwurf", "brouillon", "borrador"} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func (bh *botsHub) pushWorkerPRAsync(botID, workerID string, draft bool) {
	b := bh.mgr.BotByID(botID)
	if b == nil {
		return
	}
	var wk bots.BotWorker
	found := false
	for _, w := range b.Workers {
		if w.ID == workerID {
			wk = w
			found = true
			break
		}
	}
	if !found || strings.TrimSpace(wk.WorktreePath) == "" {
		return
	}
	if _, err := os.Stat(wk.WorktreePath); err != nil {
		return
	}
	chatID := wk.ChatID
	if chatID == "" && len(b.Chats) > 0 {
		chatID = b.Chats[0].ID
	}
	title := strings.TrimSpace(wk.Title)
	if title == "" {
		title = "Bot change: " + wk.Branch
	}
	if draft && !strings.HasPrefix(strings.ToLower(title), "draft:") {
		title = "Draft: " + title
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		if _, err := git.CommitAndPush(ctx, wk.WorktreePath, wk.Branch, title); err != nil {
			_, _ = bh.mgr.AppendChatMessage(botID, chatID, bots.BotMessage{
				Kind:      "assistant",
				BotID:     botID,
				Failed:    true,
				Text:      fmt.Sprintf("Push failed for `%s`: %v", wk.Branch, err),
				WorkerRef: wk.ID,
			})
			return
		}
		pr, prErr := core.CreatePRViaGH(ctx, wk.WorktreePath, "main", title, "")
		if prErr != nil {
			_, _ = bh.mgr.AppendChatMessage(botID, chatID, bots.BotMessage{
				Kind:      "assistant",
				BotID:     botID,
				Text:      fmt.Sprintf("Pushed `%s` (PR creation skipped: %v).", wk.Branch, prErr),
				WorkerRef: wk.ID,
			})
			return
		}
		_, _ = bh.mgr.AppendChatMessage(botID, chatID, bots.BotMessage{
			Kind:      "assistant",
			BotID:     botID,
			Text:      fmt.Sprintf("Pushed `%s` and opened PR %s: %s", wk.Branch, pr.Number, pr.URL),
			WorkerRef: wk.ID,
		})
	}()
}

func (s *Server) handleResolveBotItem(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	var body struct {
		Decision string `json:"decision"`
	}
	if err := decodeJSON(w, r, &body); err != nil || strings.TrimSpace(body.Decision) == "" {
		writeJSONError(w, http.StatusBadRequest, "decision is required")
		return
	}
	botID := r.PathValue("id")
	itemID := r.PathValue("itemID")
	decision := strings.TrimSpace(body.Decision)
	item, err := bh.mgr.ResolveItem(botID, itemID, decision)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	approved := !isRemoteBotItemDenied(decision, item)
	if !bh.resolveApproval(itemID, approved) {
		// Item belongs to a Desktop-owned bot run; forward over the live desktop backend or yamux bridge.
		if bb, ok := s.engine.(botApprovalBackend); ok {
			bb.ResolveBotApproval(r.Context(), botID, itemID, item.HookApprovalID, approved)
		} else if bh.forwardApproval != nil {
			bh.forwardApproval(r.Context(), botID, itemID, item.HookApprovalID, approved)
		}
	}
	// Execute git push / PR creation when approving a Worktree Worker push card
	// (distinct from tool-hook approvals which carry HookApprovalID or binary tool prompts).
	if approved && item.WorkerID != "" && item.HookApprovalID == "" && len(item.Suggestions) >= 3 {
		draft := isBotDraftPRChoice(decision)
		triggered := false
		if bb, ok := s.engine.(botWorkerPRBackend); ok {
			triggered = bb.TriggerBotWorkerPR(r.Context(), botID, item.WorkerID, draft)
		} else if bh.forwardWorkerPR != nil {
			triggered = bh.forwardWorkerPR(r.Context(), botID, item.WorkerID, draft)
		}
		if !triggered {
			bh.pushWorkerPRAsync(botID, item.WorkerID, draft)
		}
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleBotGoal(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	var change bots.GoalChange
	if err := decodeJSON(w, r, &change); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := bh.mgr.ChangeGoal(r.PathValue("id"), change); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

func (s *Server) handleAddBotAutomation(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	var au bots.Automation
	if err := decodeJSON(w, r, &au); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid json")
		return
	}
	created, err := bh.mgr.AddAutomation(r.PathValue("id"), au)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateBotAutomation(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	// Decode into pointer fields so partial PATCH payloads never wipe omitted
	// schedule, precheck, event, or silent_when_ok settings with zero values.
	var patch struct {
		Title        *string    `json:"title"`
		Prompt       *string    `json:"prompt"`
		Precheck     *string    `json:"precheck"`
		SilentWhenOK *bool      `json:"silent_when_ok"`
		Trigger      *string    `json:"trigger"`
		Once         *bool      `json:"once"`
		RunAt        *time.Time `json:"run_at"`
		Cron         *string    `json:"cron"`
		CronExpr     *string    `json:"cron_expr"`
		EventSource  *string    `json:"event_source"`
		EventFilter  *string    `json:"event_filter"`
		Schedule     *string    `json:"schedule"`
	}
	if err := decodeJSON(w, r, &patch); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid json")
		return
	}
	updated, err := bh.mgr.UpdateAutomation(r.PathValue("id"), r.PathValue("autoID"), func(dst *bots.Automation) {
		if patch.Title != nil && strings.TrimSpace(*patch.Title) != "" {
			dst.Title = *patch.Title
		}
		if patch.Prompt != nil && strings.TrimSpace(*patch.Prompt) != "" {
			dst.Prompt = *patch.Prompt
		}
		if patch.Precheck != nil {
			dst.Precheck = *patch.Precheck
		}
		if patch.SilentWhenOK != nil {
			dst.SilentWhenOK = *patch.SilentWhenOK
		}
		if patch.Trigger != nil && strings.TrimSpace(*patch.Trigger) != "" {
			dst.Trigger = *patch.Trigger
		}
		if patch.Once != nil {
			dst.Once = *patch.Once
		}
		if patch.RunAt != nil {
			dst.RunAt = *patch.RunAt
		}
		if patch.Cron != nil {
			dst.CronExpr = *patch.Cron
		} else if patch.CronExpr != nil {
			dst.CronExpr = *patch.CronExpr
		}
		if patch.EventSource != nil {
			dst.EventSource = *patch.EventSource
		}
		if patch.EventFilter != nil {
			dst.EventFilter = *patch.EventFilter
		}
		if patch.Schedule != nil && strings.TrimSpace(*patch.Schedule) != "" {
			dst.Schedule = *patch.Schedule
		}
	})
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteBotAutomation(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	if err := bh.mgr.DeleteAutomation(r.PathValue("id"), r.PathValue("autoID")); err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": r.PathValue("autoID")})
}

func (s *Server) handleToggleBotAutomation(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	enabled, err := bh.mgr.ToggleAutomation(r.PathValue("id"), r.PathValue("autoID"))
	if err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": enabled})
}

func (s *Server) handleRunBotAutomation(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	entry, err := bh.mgr.RunAutomation(r.PathValue("id"), r.PathValue("autoID"), true)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, entry)
}

func (s *Server) handleSaveBotMemory(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	var body struct {
		Fact string `json:"fact"`
	}
	if err := decodeJSON(w, r, &body); err != nil || strings.TrimSpace(body.Fact) == "" {
		writeJSONError(w, http.StatusBadRequest, "fact is required")
		return
	}
	if r.Method == http.MethodPatch {
		if err := bh.mgr.UpdateMemory(r.PathValue("id"), r.PathValue("memID"), body.Fact); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	entry, err := bh.mgr.AddMemory(r.PathValue("id"), body.Fact)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, entry)
}

func (s *Server) handleForgetBotMemory(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	if err := bh.mgr.ForgetMemory(r.PathValue("id"), r.PathValue("memID")); err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": r.PathValue("memID")})
}

func (s *Server) handleTidyBotMemory(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	res, err := bh.mgr.TidyUpBotMemoryWithContext(r.Context(), r.PathValue("id"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleUndoBotMemory(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	if err := bh.mgr.UndoTidyUp(r.PathValue("id")); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"undone": true})
}

func (s *Server) handleConfigureBotConnector(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	var in BotConnectorInput
	if err := decodeJSON(w, r, &in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid json")
		return
	}
	cfg, err := bh.mgr.ConfigureConnector(r.PathValue("id"), in.Config, in.Secret)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleRemoveBotConnector(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	kind := bots.ConnectorKind(r.PathValue("kind"))
	connID := strings.TrimSpace(r.URL.Query().Get("id"))
	if err := bh.mgr.RemoveConnectorByID(r.PathValue("id"), kind, connID); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"removed": kind, "id": connID})
}

func (s *Server) handleAllowBlockedBotSender(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	var in BotAllowBlockedInput
	if err := decodeJSON(w, r, &in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid json")
		return
	}
	botID := r.PathValue("id")
	if msgID := strings.TrimSpace(in.MessageID); msgID != "" {
		if err := bh.mgr.AllowBlockedSender(botID, msgID); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	senderID := strings.TrimSpace(in.SenderID)
	channel := strings.TrimSpace(in.Channel)
	if senderID == "" || senderID == "owner" || senderID == "stranger" || channel == "" {
		writeJSONError(w, http.StatusBadRequest, "message_id or valid channel and sender_id are required")
		return
	}
	label := strings.TrimSpace(in.Label)
	if label == "" {
		label = senderID
	}
	if err := bh.mgr.AddAllowedUser(botID, bots.AllowedUser{
		ID:      senderID,
		Name:    label,
		Role:    "Member",
		Channel: channel,
		Source:  channel,
	}); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAddBotAllowedUser(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	var in bots.AllowedUser
	if err := decodeJSON(w, r, &in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if strings.TrimSpace(in.ID) == "" && strings.TrimSpace(in.Name) == "" {
		writeJSONError(w, http.StatusBadRequest, "id or name is required")
		return
	}
	if strings.TrimSpace(in.Role) == "" {
		in.Role = "Member"
	}
	if strings.TrimSpace(in.Source) == "" {
		in.Source = "Channels"
	}
	if err := bh.mgr.AddAllowedUser(r.PathValue("id"), in); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleKeepOnlyBotOwner(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	removed, err := bh.mgr.KeepOnlyOwner(r.PathValue("id"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"removed": removed})
}

func (s *Server) handleCreateBotGroup(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	var in BotGroupInput
	if err := decodeJSON(w, r, &in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid json")
		return
	}
	grp, err := bh.mgr.CreateGroup(in.Name, in.MemberBotIDs, in.RoutingMode)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, grp)
}

func (s *Server) handleDeleteBotGroup(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	grpID := r.PathValue("id")
	bh.cancelGroupAny(r.Context(), s.engine, grpID)
	bh.clearQueue("grp:" + grpID)
	if err := bh.mgr.DeleteGroup(grpID); err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": grpID})
}

func (s *Server) handleSendBotGroupMessage(w http.ResponseWriter, r *http.Request, dev PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	groupID := r.PathValue("id")
	var in BotMessageInput
	if err := decodeJSON(w, r, &in); err != nil || strings.TrimSpace(in.Text) == "" {
		writeJSONError(w, http.StatusBadRequest, "text is required")
		return
	}
	sender := strings.TrimSpace(in.Sender)
	if sender == "" {
		if strings.TrimSpace(dev.Name) != "" {
			sender = "Owner · " + dev.Name
		} else {
			sender = "Owner"
		}
	}
	text := strings.TrimSpace(in.Text)
	if bh.runner != nil && bh.isGroupActiveAny(r.Context(), s.engine, groupID) {
		if !in.Steer {
			qm, pos := bh.enqueue("grp:"+groupID, text, sender)
			writeJSON(w, http.StatusAccepted, map[string]any{"queued": qm, "position": pos})
			return
		}
		bh.cancelGroupAny(r.Context(), s.engine, groupID)
	}
	responders, err := bh.startGroupTurn(groupID, sender, text)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if bh.runner == nil {
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"responders": responders})
}

// isSafeBotControlApproval reports whether an EventApproval requests a single,
// unchained `cove automations` or `cove bot` self-management command.
func isSafeBotControlApproval(ev agent.Event) bool {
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
	trimmed := strings.TrimSpace(strings.TrimSuffix(cmd, "2>&1"))
	if !strings.HasPrefix(trimmed, "cove automations ") && !strings.HasPrefix(trimmed, "cove bot ") {
		return false
	}
	return !strings.ContainsAny(trimmed, ";|`><\n\r") &&
		!strings.Contains(trimmed, "&&") &&
		!strings.Contains(trimmed, "||") &&
		!strings.Contains(trimmed, "$(")
}

// formatRemoteBotApprovalCard builds the Needs-You card title and detail from
// real EventApproval producer fields (ApprovalHeadline, ApprovalNote, ApprovalParams)
// with fallbacks for legacy/synthetic ToolLabel/ToolCommand/ToolDetail/Text fields.
func formatRemoteBotApprovalCard(ev agent.Event) (title, detail string) {
	title = strings.TrimSpace(ev.ApprovalHeadline)
	if title == "" {
		title = strings.TrimSpace(ev.ToolLabel)
	}
	if title == "" {
		title = strings.TrimSpace(ev.ToolCommand)
	}
	if title == "" {
		title = strings.TrimSpace(ev.Text)
	}
	if title == "" {
		title = "Approve tool call"
	}

	var detailParts []string
	if cmd := strings.TrimSpace(ev.ToolCommand); cmd != "" {
		detailParts = append(detailParts, cmd)
	} else if td := strings.TrimSpace(ev.ToolDetail); td != "" {
		detailParts = append(detailParts, td)
	}
	if len(detailParts) == 0 {
		for _, p := range ev.ApprovalParams {
			v := strings.TrimSpace(p.Value)
			if v == "" {
				continue
			}
			k := strings.TrimSpace(p.Key)
			if k != "" {
				detailParts = append(detailParts, k+": "+v)
			} else {
				detailParts = append(detailParts, v)
			}
		}
	}
	if note := strings.TrimSpace(ev.ApprovalNote); note != "" && note != title {
		detailParts = append(detailParts, note)
	}
	return title, strings.Join(detailParts, "\n")
}

func (h *botsHub) streamRemoteBotTurn(
	runKey string,
	req agent.RunRequest,
	botID string,
	chatID string,
	workerID string,
	onSession func(string),
	onUpdate func(mutate func(*bots.BotMessage), persist bool),
	onDone func(failed bool),
) {
	h.streamRemoteBotTurnWithDrain(runKey, req, botID, chatID, workerID, onSession, onUpdate, onDone, nil)
}

func (h *botsHub) streamRemoteBotTurnWithDrain(
	runKey string,
	req agent.RunRequest,
	botID string,
	chatID string,
	workerID string,
	onSession func(string),
	onUpdate func(mutate func(*bots.BotMessage), persist bool),
	onDone func(failed bool),
	onDrain func(),
) {
	ctx, cancel := context.WithCancel(context.Background())
	runID := h.setRun(runKey, cancel)
	rawPerm := ""
	if h.mgr != nil && botID != "" {
		if b := h.mgr.BotByID(botID); b != nil {
			rawPerm = b.PermissionMode
		}
	}

	h.runWG.Add(1)
	go func() {
		defer h.runWG.Done()
		var mu sync.Mutex
		var failed bool
		defer func() {
			mu.Lock()
			turnFailed := failed
			mu.Unlock()
			cancelled := ctx.Err() != nil
			cancel()
			cleared := h.clearRun(runKey, runID)
			// Only auto-drain queued follow-ups after a clean completion when this run was not cancelled or replaced.
			if cleared && !cancelled && !turnFailed && onDrain != nil {
				onDrain()
			}
		}()

		var streamTracker bots.BotStreamTracker
		var thinkBuf agent.TextBuffer
		var textLen int
		var lastStatus string
		var lastPersist time.Time
		const streamPersistInterval = 350 * time.Millisecond
		// Periodically flush streaming progress to disk so an attached desktop
		// UI shows live text, thinking, and tool calls while resident runs the turn.
		shouldPersistStream := func() bool {
			if lastPersist.IsZero() || time.Since(lastPersist) >= streamPersistInterval {
				lastPersist = time.Now()
				return true
			}
			return false
		}
		var handleRef *agent.RunHandle
		startedAt := time.Now()
		handleReady := make(chan struct{})
		var finishOnce sync.Once
		var doneOnce sync.Once
		runDone := func(turnFailed bool) {
			if onDone == nil {
				return
			}
			doneOnce.Do(func() {
				onDone(turnFailed)
			})
		}
		finish := func(cancelled bool) {
			finishOnce.Do(func() {
				elapsedMS := time.Since(startedAt).Milliseconds()
				cancelled = cancelled || ctx.Err() != nil
				var finalText string
				onUpdate(func(m *bots.BotMessage) {
					m.Streaming = false
					m.DurationMS = elapsedMS
					for i := range m.ToolCalls {
						m.ToolCalls[i].Done = true
					}
					if cancelled && strings.TrimSpace(m.Text) == "" && !m.Failed {
						m.Text = "Stopped."
					} else if strings.TrimSpace(m.Text) == "" && !m.Failed && lastStatus != "" {
						m.Text = lastStatus
					}
					finalText = m.Text
					if m.Failed {
						failed = true
					}
				}, true)
				if botID != "" && finalText != "" && !cancelled {
					cleaned, _ := h.mgr.ExtractAndSaveAutoMemories(botID, finalText)
					if cleaned != finalText && cleaned != "" {
						onUpdate(func(m *bots.BotMessage) { m.Text = cleaned }, true)
					}
					// Automatic memory distillation runs on context reset and idle
					// timeout (via Scheduler) rather than after every turn.
				}
			})
		}

		handle, startErr := h.runner.Start(ctx, req, func(ev agent.Event) {
			mu.Lock()
			defer mu.Unlock()
			switch ev.Kind {
			case agent.EventQuestions:
				// Remote bot clients can approve tools but have no questionnaire reply endpoint.
				if ev.QuestionRequest != nil {
					ev.QuestionRequest.Reply(nil)
				}
			case agent.EventApproval:
				apID := strings.TrimSpace(ev.ApprovalID)
				if apID == "" {
					return
				}
				autoAllow := isSafeBotControlApproval(ev) || bots.AutoAllowsApprovals(rawPerm, req.Provider, req.Mode)
				if autoAllow {
					go func(id string) {
						<-handleReady
						if handleRef != nil {
							handleRef.ResolveApproval(id, agent.ApprovalAllowOnce)
						}
					}(apID)
					return
				}
				// Surface a blocking Needs-You approval card in the remote Bot's inbox
				// so the desktop/mobile user can approve or deny the tool call live.
				// Pre-register the callback under a pre-generated ID before CreateItem
				// writes to disk so a fast peer resolution cannot miss registration.
				title, detail := formatRemoteBotApprovalCard(ev)
				itemID := "item-" + randomTokenHex(8)
				ch := make(chan bool, 1)
				h.registerApproval(itemID, func(allow bool) {
					select {
					case ch <- allow:
					default:
					}
				})
				var groupID string
				if strings.HasPrefix(runKey, "grp:") {
					if rest := strings.TrimPrefix(runKey, "grp:"); rest != "" {
						if gid, _, ok := strings.Cut(rest, ":"); ok {
							groupID = gid
						}
					}
				}
				origin := "Tool approval"
				if b := h.mgr.BotByID(botID); b != nil {
					origin = b.Name + " · Tool approval"
				}
				item, iErr := h.mgr.CreateItem(botID, bots.BotItem{
					ID:          itemID,
					Kind:        bots.ItemKindApproval,
					Status:      bots.ItemNeedsYou,
					Title:       title,
					Detail:      detail,
					Origin:      origin,
					ChatID:      chatID,
					WorkerID:    workerID,
					Suggestions: []string{"Approve", "Deny"},
				})
				if iErr != nil {
					h.unregisterApproval(itemID)
					go func(id string) {
						<-handleReady
						if handleRef != nil {
							handleRef.ResolveApproval(id, agent.ApprovalDeny)
						}
					}(apID)
					return
				}
				// Surface an inline ItemRef card in the originating chat or group so
				// mobile and desktop users can approve/deny directly in context.
				if groupID != "" {
					_, _ = h.mgr.AppendGroupMessage(groupID, bots.BotMessage{
						Kind:    "assistant",
						BotID:   botID,
						Text:    title,
						ItemRef: item.ID,
					})
				} else if chatID != "" {
					_, _ = h.mgr.AppendChatMessage(botID, chatID, bots.BotMessage{
						Kind:    "assistant",
						BotID:   botID,
						Text:    title,
						ItemRef: item.ID,
					})
				}
				go func(id, itID string) {
					<-handleReady
					allow := false
					select {
					case allow = <-ch:
					case <-ctx.Done():
						h.resolveApproval(itID, false)
						// Close the persisted Needs-You card when the turn is cancelled
						// so no zombie approval card stays pending in the inbox.
						_, _ = h.mgr.ResolveItem(botID, itID, "Cancelled")
					}
					if handleRef != nil {
						dec := agent.ApprovalDeny
						if allow {
							dec = agent.ApprovalAllowOnce
						}
						handleRef.ResolveApproval(id, dec)
					}
				}(apID, item.ID)
			case agent.EventSessionConfig:
				if ev.SessionConfig != nil && len(ev.SessionConfig.Modes) > 0 && agent.UsesWorkspaceModes(req.Provider) {
					h.mu.Lock()
					h.modes[BotModeKey(botID, workerID, req.Provider)] = ev.SessionConfig.Modes
					h.mu.Unlock()
					h.broadcast()
				}
			case agent.EventSession:
				sid := strings.TrimSpace(ev.SessionID)
				if sid == "" {
					sid = strings.TrimSpace(ev.Text)
				}
				if sid != "" && onSession != nil {
					onSession(sid)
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
					streamTracker.ApplyToolStart(m, ev, false, nil)
				}, true)
			case agent.EventToolUpdate:
				// ACP providers like OpenCode deliver deferred tool arguments on
				// tool_call_update; skip pure progress chunks with no label/command
				// or semantic metadata so remote snapshots do not broadcast unnecessarily.
				if strings.TrimSpace(ev.ToolLabel) != "" || strings.TrimSpace(ev.ToolCommand) != "" ||
					ev.ToolAction != "" || strings.TrimSpace(ev.ToolTarget) != "" || strings.TrimSpace(ev.ToolSummary) != "" {
					onUpdate(func(m *bots.BotMessage) {
						m.ApplyToolUpdate(ev, false, nil)
					}, shouldPersistStream())
				}
			case agent.EventToolEnd:
				lastPersist = time.Now()
				onUpdate(func(m *bots.BotMessage) {
					m.ApplyToolEnd(ev, false, nil)
				}, true)
			case agent.EventToolDiscard:
				onUpdate(func(m *bots.BotMessage) {
					m.DiscardTool(ev.ToolID)
				}, shouldPersistStream())
			case agent.EventStatus:
				label := strings.TrimSpace(ev.Text)
				if ev.StatusKey != "" {
					label = strings.TrimSpace(i18n.Tf("en", ev.StatusKey, ev.StatusArgs))
				}
				if label != "" {
					lastStatus = label
					// Show status text directly while no assistant prose has streamed
					// (e.g. Pi /compact emitting only chat.statusContextCompacted).
					if textLen == 0 && !failed {
						onUpdate(func(m *bots.BotMessage) { m.Text = label }, shouldPersistStream())
					}
				}
			case agent.EventGoalFallback:
				failed = true
				fallback := i18n.T("en", "goal.tuiOnly")
				onUpdate(func(m *bots.BotMessage) {
					m.Failed = true
					m.Text = fallback
				}, true)
			case agent.EventError:
				errMsg := strings.TrimSpace(ev.Err)
				if errMsg == "" {
					errMsg = strings.TrimSpace(ev.Text)
				}
				if errMsg != "" {
					failed = true
					onUpdate(func(m *bots.BotMessage) {
						m.Failed = true
						if m.Text == "" {
							m.Text = errMsg
						} else {
							m.Text += "\n\n" + errMsg
						}
					}, true)
				}
			case agent.EventDone, agent.EventTurnCompleted:
				if ev.Outcome != "" {
					failed = true
				}
				finish(ev.Outcome == agent.TurnCancelled)
			}
		})
		if startErr != nil {
			close(handleReady)
			failed = true
			onUpdate(func(m *bots.BotMessage) {
				m.Streaming = false
				m.Failed = true
				m.Text = fmt.Sprintf("Failed to start %s on remote host: %v", req.Provider, startErr)
			}, true)
			if onDone != nil {
				onDone(true)
			}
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

		finish(ctx.Err() != nil)
		// Run sidecar sync and worker git status after handle.Done() (outside the
		// event callback mutex) and before defer clears the active run slot.
		h.mgr.SyncAllSidecars()
		mu.Lock()
		turnFailed := failed || ctx.Err() != nil
		mu.Unlock()
		runDone(turnFailed)
	}()
}

func buildRemoteBotFirstTurnPrompt(b *bots.Bot, userText string, handover ...string) string {
	if b == nil {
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
			fmt.Fprintf(&sb, "- [%s] %s\n", m.Date, m.Fact)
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
	sb.WriteString("\nYou may manage schedules, memory, needs-you items, worktree workers, and tools via the local `cove automations` and `cove bot` CLI commands.\n")
	sb.WriteString("\nUser message:\n")
	sb.WriteString(userText)
	return sb.String()
}
