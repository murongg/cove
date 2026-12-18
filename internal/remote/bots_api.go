package remote

import (
	"context"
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
	DistillProvider *string   `json:"distill_provider,omitempty"`
	DistillModel    *string   `json:"distill_model,omitempty"`
}

// BotMessageInput posts a user turn to a remote Bot chat, worker, or group.
type BotMessageInput struct {
	Text   string `json:"text"`
	Sender string `json:"sender,omitempty"`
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
	modes           map[string][]agent.PermissionOption
	mgr             *bots.Manager
	runner          agent.Runner
	catalogResolver func(context.Context) ([]core.Repo, []core.AgentInfo)
	forwardApproval func(ctx context.Context, botID, itemID, hookApprovalID string, allow bool) bool

	mu        sync.Mutex
	nextRunID uint64
	runs      map[string]runEntry
	approvals map[string]func(bool)
	subs      map[chan struct{}]struct{}
}

func newBotsHub(mgr *bots.Manager, runner agent.Runner) *botsHub {
	h := &botsHub{
		modes:     make(map[string][]agent.PermissionOption),
		mgr:       mgr,
		runner:    runner,
		runs:      map[string]runEntry{},
		approvals: map[string]func(bool){},
		subs:      map[chan struct{}]struct{}{},
	}
	if mgr != nil {
		mgr.SetOnChange(h.broadcast)
	}
	return h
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

func (h *botsHub) clearRun(key string, id uint64) {
	h.mu.Lock()
	// Only evict the entry if a newer run for the same key has not replaced it.
	if cur, ok := h.runs[key]; ok && cur.id == id {
		delete(h.runs, key)
	}
	h.mu.Unlock()
	h.broadcast()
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

func (h *botsHub) cancelPrefix(prefix string) {
	if h == nil || prefix == "" {
		return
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
}

func (s *Server) requireBots(w http.ResponseWriter) *botsHub {
	if s.bots == nil || s.bots.mgr == nil {
		writeJSONError(w, http.StatusNotImplemented, "bots runtime is not enabled on this host")
		return nil
	}
	// Pull peer edits (Desktop/CLI) before serving reads or mutations so remote API never returns stale bot state.
	s.bots.mgr.SyncWorkspace()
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
		ActiveRuns:      bh.activeRunKeys(),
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
			bh.cancelRun("wk:" + wk.ID)
		}
	}
	bh.cancelPrefix("chat:" + id + ":")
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
	paused, err := bh.mgr.TogglePause(r.PathValue("id"))
	if err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"paused": paused})
}

func (s *Server) handlePatchBot(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	id := r.PathValue("id")
	b := bh.mgr.BotByID(id)
	if b == nil {
		writeJSONError(w, http.StatusNotFound, "bot not found")
		return
	}
	var in BotPatchInput
	if err := decodeJSON(w, r, &in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if in.Soul != nil {
		if err := bh.mgr.UpdateSoul(b.ID, *in.Soul); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if in.Heartbeat != nil {
		if err := bh.mgr.UpdateHeartbeat(b.ID, *in.Heartbeat); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if in.Provider != nil || in.Model != nil || in.Effort != nil || in.ServiceTier != nil {
		prov := b.Provider
		model := b.Model
		effort := b.Effort
		tier := b.ServiceTier
		if in.Provider != nil {
			prov = *in.Provider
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
		if err := bh.mgr.SetAgentAndModel(b.ID, prov, model, effort, tier); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if in.PermissionMode != nil {
		if err := bh.mgr.SetPermissionMode(b.ID, *in.PermissionMode); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if in.Avatar != nil {
		if err := bh.mgr.UpdateAvatar(b.ID, *in.Avatar); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if in.AllowedRepos != nil {
		if err := bh.mgr.SetAllowedRepos(b.ID, *in.AllowedRepos); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if in.ToggleUpkeep != nil {
		if err := bh.mgr.ToggleUpkeep(b.ID, *in.ToggleUpkeep); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if in.DistillProvider != nil || in.DistillModel != nil {
		dp := b.DistillProvider
		dm := b.DistillModel
		if in.DistillProvider != nil {
			dp = *in.DistillProvider
		}
		if in.DistillModel != nil {
			dm = *in.DistillModel
		}
		if err := bh.mgr.SetDistillModel(b.ID, dp, dm); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, toWireBot(bh.mgr.BotByID(b.ID)))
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
	bh.cancelRun("chat:" + botID + ":" + chatID)
	if err := bh.mgr.DeleteChat(botID, chatID); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": r.PathValue("chatID")})
}

func (s *Server) handleResetBotChat(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	if err := bh.mgr.ResetChatSession(r.PathValue("id"), r.PathValue("chatID"), false); err != nil {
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
	chatID := r.PathValue("chatID")
	b := bh.mgr.BotByID(botID)
	if b == nil {
		writeJSONError(w, http.StatusNotFound, "bot not found")
		return
	}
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
			sender = "Owner · Remote"
		}
	}
	if chatID == "" && len(b.Chats) > 0 {
		chatID = b.Chats[0].ID
	}
	_, err := bh.mgr.AppendChatMessage(b.ID, chatID, bots.BotMessage{
		Kind:   "user",
		Sender: sender,
		Text:   strings.TrimSpace(in.Text),
	})
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	// Support `/worker <prompt>` shorthand remotely as well.
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(in.Text)), "/worker ") {
		task := strings.TrimSpace(strings.TrimSpace(in.Text)[len("/worker "):])
		if task != "" {
			wk, wErr := s.launchRemoteBotWorker(r.Context(), bh, b, chatID, "", task)
			if wErr != nil {
				writeJSONError(w, http.StatusInternalServerError, wErr.Error())
				return
			}
			writeJSON(w, http.StatusAccepted, map[string]any{"worker": wk})
			return
		}
	}

	if bh.runner == nil {
		// Deterministic offline/test reply when no CLI runner is configured.
		rep, _ := bh.mgr.AppendChatMessage(b.ID, chatID, bots.BotMessage{
			Kind:  "assistant",
			BotID: b.ID,
			Text:  fmt.Sprintf("%s received your message on remote host.", b.Name),
		})
		writeJSON(w, http.StatusAccepted, map[string]any{"message": rep})
		return
	}

	sessionID := ""
	for _, ch := range b.Chats {
		if ch.ID == chatID {
			sessionID = ch.SessionID
			break
		}
	}
	assistantMsg, err := bh.mgr.AppendChatMessage(b.ID, chatID, bots.BotMessage{
		Kind:      "assistant",
		BotID:     b.ID,
		Streaming: true,
	})
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	workDir := bh.mgr.Store().BotDir(b.Slug)
	_ = os.MkdirAll(workDir, 0o700)
	prov := parseResidentBotProvider(b.Provider)
	prompt := strings.TrimSpace(in.Text)
	if sessionID == "" {
		prompt = buildRemoteBotFirstTurnPrompt(b, prompt)
	}
	req := agent.RunRequest{
		Provider:     prov,
		WorktreePath: workDir,
		Prompt:       prompt,
		SessionID:    sessionID,
		Model:        strings.TrimSpace(b.Model),
		Effort:       strings.TrimSpace(b.Effort),
		ServiceTier:  strings.TrimSpace(b.ServiceTier),
		Mode:         bots.ParsePermissionMode(prov, b.PermissionMode),
		ThreadID:     "bot::" + b.ID + "::" + chatID,
		MCPServers:   bh.mgr.ResolveMCPServers(b.ID),
		Environment:  bh.mgr.ControlEnv(b.ID, chatID, nil),
	}
	runKey := "chat:" + b.ID + ":" + chatID
	bh.streamRemoteBotTurn(
		runKey,
		req,
		b.ID,
		chatID,
		"",
		func(sid string) { _ = bh.mgr.SetChatSessionID(b.ID, chatID, sid) },
		func(mutate func(*bots.BotMessage), persist bool) {
			_ = bh.mgr.UpdateChatMessage(b.ID, chatID, assistantMsg.ID, mutate, persist)
		},
		nil,
	)
	writeJSON(w, http.StatusAccepted, map[string]any{"message": assistantMsg})
}

func (s *Server) handleCancelBotChat(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	runKey := "chat:" + r.PathValue("id") + ":" + r.PathValue("chatID")
	writeJSON(w, http.StatusOK, map[string]any{"cancelled": bh.cancelRun(runKey)})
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
	var in BotWorkerInput
	if err := decodeJSON(w, r, &in); err != nil || strings.TrimSpace(in.Prompt) == "" {
		writeJSONError(w, http.StatusBadRequest, "prompt is required")
		return
	}
	chatID := strings.TrimSpace(in.ChatID)
	if chatID == "" && len(b.Chats) > 0 {
		chatID = b.Chats[0].ID
	}
	wk, err := s.launchRemoteBotWorker(r.Context(), bh, b, chatID, strings.TrimSpace(in.Repo), strings.TrimSpace(in.Prompt))
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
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
	requested := strings.TrimSpace(preferredRepo)
	if requested == "" && len(b.AllowedRepos) > 0 {
		requested = strings.TrimSpace(b.AllowedRepos[0])
	}
	repoName := requested
	repoPath := ""
	byPath := filepath.IsAbs(requested)
	var fallbackName, fallbackPath string
	// Match against requested separately from fallback so a non-matching first repo never clobbers repoName.
	for _, r := range bh.resolveWorkspaceRepos(ctx, eng) {
		if (byPath && r.Path == requested) || (!byPath && requested != "" && strings.EqualFold(r.Name, requested)) {
			repoName = r.Name
			repoPath = r.Path
			break
		}
		if !byPath && fallbackPath == "" {
			fallbackName = r.Name
			fallbackPath = r.Path
		}
	}
	if repoPath == "" && !byPath && requested == "" && fallbackPath != "" {
		repoName = fallbackName
		repoPath = fallbackPath
	}
	// Fallback: if AllowedRepos / preferredRepo directly points to a local git repo path.
	if repoPath == "" && repoName != "" {
		if st, err := os.Stat(filepath.Join(repoName, ".git")); err == nil && (st.IsDir() || st.Mode().IsRegular()) {
			repoPath = repoName
			repoName = filepath.Base(repoName)
		}
	}
	if byPath && repoPath == "" {
		return bots.BotWorker{}, bots.ErrRepoNotAllowed
	}
	if repoName == "" {
		repoName = "workspace"
	}
	branch := fmt.Sprintf("bot/%s-%d", b.Slug, time.Now().Unix()%10000)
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
				Model:        strings.TrimSpace(b.Model),
				Effort:       strings.TrimSpace(b.Effort),
				ServiceTier:  strings.TrimSpace(b.ServiceTier),
				Mode:         bots.ParsePermissionMode(prov, b.PermissionMode),
				ThreadID:     "bot-wk::" + b.ID + "::" + wk.ID,
				MCPServers:   bh.mgr.ResolveMCPServers(b.ID),
				Environment:  bh.mgr.ControlEnv(b.ID, chatID, nil),
			}
			bh.streamRemoteBotTurn(
				"wk:"+wk.ID,
				req,
				b.ID,
				"",
				wk.ID,
				func(sid string) { _ = bh.mgr.SetWorkerSessionID(b.ID, wk.ID, sid) },
				func(mutate func(*bots.BotMessage), persist bool) {
					_ = bh.mgr.UpdateWorkerMessage(b.ID, wk.ID, assistantMsg.ID, mutate, persist)
				},
				func(failed bool) {
					bh.finalizeWorkerStatus(b.ID, wk.ID, wk.WorktreePath, failed)
				},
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
	var in BotMessageInput
	if err := decodeJSON(w, r, &in); err != nil || strings.TrimSpace(in.Text) == "" {
		writeJSONError(w, http.StatusBadRequest, "text is required")
		return
	}
	_, err := bh.mgr.AppendWorkerMessage(b.ID, workerID, bots.BotMessage{
		Kind:   "user",
		Sender: "Owner · Step in",
		Text:   strings.TrimSpace(in.Text),
	})
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if bh.runner == nil {
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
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
		writeJSONError(w, http.StatusNotFound, "worker not found")
		return
	}
	assistantMsg, err := bh.mgr.AppendWorkerMessage(b.ID, workerID, bots.BotMessage{
		Kind:      "assistant",
		BotID:     b.ID,
		Streaming: true,
	})
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	workDir := wk.WorktreePath
	if workDir == "" {
		workDir = bh.mgr.Store().BotDir(b.Slug)
	}
	_ = os.MkdirAll(workDir, 0o700)
	prov := parseResidentBotProvider(b.Provider)
	req := agent.RunRequest{
		Provider:     prov,
		WorktreePath: workDir,
		Prompt:       strings.TrimSpace(in.Text),
		SessionID:    wk.SessionID,
		Model:        strings.TrimSpace(b.Model),
		Effort:       strings.TrimSpace(b.Effort),
		ServiceTier:  strings.TrimSpace(b.ServiceTier),
		Mode:         bots.ParsePermissionMode(prov, b.PermissionMode),
		ThreadID:     "bot-wk::" + b.ID + "::" + workerID,
		MCPServers:   bh.mgr.ResolveMCPServers(b.ID),
		Environment:  bh.mgr.ControlEnv(b.ID, wk.ChatID, nil),
	}
	bh.streamRemoteBotTurn(
		"wk:"+workerID,
		req,
		b.ID,
		"",
		workerID,
		func(sid string) { _ = bh.mgr.SetWorkerSessionID(b.ID, workerID, sid) },
		func(mutate func(*bots.BotMessage), persist bool) {
			_ = bh.mgr.UpdateWorkerMessage(b.ID, workerID, assistantMsg.ID, mutate, persist)
		},
		func(failed bool) {
			bh.finalizeWorkerStatus(b.ID, workerID, wk.WorktreePath, failed)
		},
	)
	writeJSON(w, http.StatusAccepted, map[string]any{"message": assistantMsg})
}

func (s *Server) handleCancelBotWorker(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cancelled": bh.cancelRun("wk:" + r.PathValue("workerID"))})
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
	itemID := r.PathValue("itemID")
	decision := strings.TrimSpace(body.Decision)
	item, err := bh.mgr.ResolveItem(r.PathValue("id"), itemID, decision)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	lower := strings.ToLower(decision)
	approved := !strings.Contains(lower, "deny") &&
		!strings.Contains(lower, "decline") &&
		!strings.Contains(lower, "reject") &&
		!strings.Contains(lower, "cancel") &&
		!strings.Contains(lower, "拒绝") &&
		!strings.Contains(lower, "取消")
	if !bh.resolveApproval(itemID, approved) {
		// Item belongs to a Desktop-owned bot run; forward over the live desktop backend or yamux bridge.
		if bb, ok := s.engine.(botApprovalBackend); ok {
			bb.ResolveBotApproval(r.Context(), r.PathValue("id"), itemID, item.HookApprovalID, approved)
		} else if bh.forwardApproval != nil {
			bh.forwardApproval(r.Context(), r.PathValue("id"), itemID, item.HookApprovalID, approved)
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
	var au bots.Automation
	if err := decodeJSON(w, r, &au); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid json")
		return
	}
	updated, err := bh.mgr.UpdateAutomation(r.PathValue("id"), r.PathValue("autoID"), func(dst *bots.Automation) {
		if strings.TrimSpace(au.Title) != "" {
			dst.Title = au.Title
		}
		if strings.TrimSpace(au.Prompt) != "" {
			dst.Prompt = au.Prompt
		}
		dst.Precheck = au.Precheck
		dst.SilentWhenOK = au.SilentWhenOK
		if strings.TrimSpace(au.Trigger) != "" {
			dst.Trigger = au.Trigger
		}
		dst.Once = au.Once
		dst.RunAt = au.RunAt
		dst.CronExpr = au.CronExpr
		dst.EventSource = au.EventSource
		dst.EventFilter = au.EventFilter
		if strings.TrimSpace(au.Schedule) != "" {
			dst.Schedule = au.Schedule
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
	bh.cancelPrefix("grp:" + grpID + ":")
	if err := bh.mgr.DeleteGroup(grpID); err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": r.PathValue("id")})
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
	if bh.runner == nil {
		_, err := bh.mgr.RouteGroupMessage(groupID, sender, strings.TrimSpace(in.Text))
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
		return
	}
	if _, err := bh.mgr.AppendGroupMessage(groupID, bots.BotMessage{
		Kind:   "user",
		Sender: sender,
		Text:   strings.TrimSpace(in.Text),
	}); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	responders := bh.mgr.ResolveGroupResponders(groupID, strings.TrimSpace(in.Text))
	for _, responder := range responders {
		b := responder
		msg, err := bh.mgr.AppendGroupMessage(groupID, bots.BotMessage{
			Kind:      "assistant",
			BotID:     b.ID,
			Streaming: true,
		})
		if err != nil {
			continue
		}
		workDir := bh.mgr.Store().BotDir(b.Slug)
		_ = os.MkdirAll(workDir, 0o700)
		prov := parseResidentBotProvider(b.Provider)
		req := agent.RunRequest{
			Provider:     prov,
			WorktreePath: workDir,
			Prompt:       buildRemoteBotFirstTurnPrompt(b, strings.TrimSpace(in.Text)),
			Model:        strings.TrimSpace(b.Model),
			Effort:       strings.TrimSpace(b.Effort),
			ServiceTier:  strings.TrimSpace(b.ServiceTier),
			Mode:         bots.ParsePermissionMode(prov, b.PermissionMode),
			ThreadID:     "bot-grp::" + groupID + "::" + b.ID,
			MCPServers:   bh.mgr.ResolveMCPServers(b.ID),
			Environment:  bh.mgr.ControlEnv(b.ID, "", nil),
		}
		bh.streamRemoteBotTurn(
			"grp:"+groupID+":"+b.ID,
			req,
			b.ID,
			"",
			"",
			nil,
			func(mutate func(*bots.BotMessage), persist bool) {
				_ = bh.mgr.UpdateGroupMessage(groupID, msg.ID, mutate, persist)
			},
			nil,
		)
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"responders": len(responders)})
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
	ctx, cancel := context.WithCancel(context.Background())
	runID := h.setRun(runKey, cancel)
	rawPerm := ""
	if h.mgr != nil && botID != "" {
		if b := h.mgr.BotByID(botID); b != nil {
			rawPerm = b.PermissionMode
		}
	}

	go func() {
		defer func() {
			cancel()
			h.clearRun(runKey, runID)
		}()

		var mu sync.Mutex
		var streamTracker bots.BotStreamTracker
		var thinkBuf agent.TextBuffer
		var textLen int
		var lastStatus string
		var failed bool
		var handleRef *agent.RunHandle
		startedAt := time.Now()
		handleReady := make(chan struct{})
		var finishOnce sync.Once
		finish := func() {
			finishOnce.Do(func() {
				elapsedMS := time.Since(startedAt).Milliseconds()
				var finalText string
				onUpdate(func(m *bots.BotMessage) {
					m.Streaming = false
					m.DurationMS = elapsedMS
					for i := range m.ToolCalls {
						m.ToolCalls[i].Done = true
					}
					if strings.TrimSpace(m.Text) == "" && !m.Failed && lastStatus != "" {
						m.Text = lastStatus
					}
					finalText = m.Text
					if m.Failed {
						failed = true
					}
				}, true)
				if botID != "" && finalText != "" {
					cleaned, added := h.mgr.ExtractAndSaveAutoMemories(botID, finalText)
					if cleaned != finalText && cleaned != "" {
						onUpdate(func(m *bots.BotMessage) { m.Text = cleaned }, true)
					}
					if len(added) == 0 && chatID != "" {
						h.mgr.ScheduleAutoDistill(botID, chatID)
					}
				}
				h.mgr.SyncAllSidecars()
				if onDone != nil {
					onDone(failed)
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
				item, iErr := h.mgr.CreateItem(botID, bots.BotItem{
					ID:          itemID,
					Kind:        bots.ItemKindApproval,
					Status:      bots.ItemNeedsYou,
					Title:       title,
					Detail:      detail,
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
				go func(id, itID string) {
					<-handleReady
					allow := false
					select {
					case allow = <-ch:
					case <-ctx.Done():
						h.resolveApproval(itID, false)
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
					onUpdate(func(m *bots.BotMessage) { streamTracker.ApplyThinking(m, ev) }, false)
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
				}, false)
			case agent.EventToolStart:
				onUpdate(func(m *bots.BotMessage) {
					streamTracker.ApplyToolStart(m, ev, false, nil)
				}, false)
			case agent.EventToolUpdate:
				// ACP providers like OpenCode deliver deferred tool arguments on
				// tool_call_update; skip pure progress chunks with no label/command
				// or semantic metadata so remote snapshots do not broadcast unnecessarily.
				if strings.TrimSpace(ev.ToolLabel) != "" || strings.TrimSpace(ev.ToolCommand) != "" ||
					ev.ToolAction != "" || strings.TrimSpace(ev.ToolTarget) != "" || strings.TrimSpace(ev.ToolSummary) != "" {
					onUpdate(func(m *bots.BotMessage) {
						m.ApplyToolUpdate(ev, false, nil)
					}, false)
				}
			case agent.EventToolEnd:
				onUpdate(func(m *bots.BotMessage) {
					m.ApplyToolEnd(ev, false, nil)
				}, false)
			case agent.EventToolDiscard:
				onUpdate(func(m *bots.BotMessage) {
					m.DiscardTool(ev.ToolID)
				}, false)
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
						onUpdate(func(m *bots.BotMessage) { m.Text = label }, false)
					}
				}
			case agent.EventGoalFallback:
				failed = true
				fallback := i18n.T("en", "goal.tuiOnly")
				onUpdate(func(m *bots.BotMessage) {
					m.Failed = true
					m.Text = fallback
				}, false)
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
					}, false)
				}
			case agent.EventDone, agent.EventTurnCompleted:
				if ev.Outcome != "" {
					failed = true
				}
				finish()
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

		finish()
	}()
}

func buildRemoteBotFirstTurnPrompt(b *bots.Bot, userText string) string {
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
