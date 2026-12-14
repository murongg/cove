package remote

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"cove/internal/agent"
	"cove/internal/bots"
	"cove/internal/git"
)

// BotsSnapshot is the authenticated remote Bots state returned by
// GET /api/v1/bots/snapshot. Secrets are never included (OS Keychain only).
type BotsSnapshot struct {
	Bots       []*bots.Bot     `json:"bots"`
	Groups     []bots.BotGroup `json:"groups"`
	ActiveRuns []string        `json:"active_runs,omitempty"`
	HostName   string          `json:"host_name,omitempty"`
	Version    string          `json:"version,omitempty"`
	Repos      []string        `json:"repos,omitempty"`
}

// BotPatchInput updates non-secret metadata and settings on a remote Bot.
type BotPatchInput struct {
	Soul           *string   `json:"soul,omitempty"`
	Heartbeat      *string   `json:"heartbeat,omitempty"`
	Provider       *string   `json:"provider,omitempty"`
	Model          *string   `json:"model,omitempty"`
	Effort         *string   `json:"effort,omitempty"`
	ServiceTier    *string   `json:"service_tier,omitempty"`
	PermissionMode *string   `json:"permission_mode,omitempty"`
	Avatar         *string   `json:"avatar,omitempty"`
	AllowedRepos   *[]string `json:"allowed_repos,omitempty"`
	ToggleUpkeep   *string   `json:"toggle_upkeep,omitempty"` // "tidy_up"|"look_around"|"auto_memory"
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

// botsHub coordinates remote Bot REST handlers, live CLI streaming runs,
// and SSE invalidation broadcasts for Server.
type botsHub struct {
	mgr    *bots.Manager
	runner agent.Runner

	mu   sync.Mutex
	runs map[string]context.CancelFunc
	subs map[chan struct{}]struct{}
}

func newBotsHub(mgr *bots.Manager, runner agent.Runner) *botsHub {
	h := &botsHub{
		mgr:    mgr,
		runner: runner,
		runs:   map[string]context.CancelFunc{},
		subs:   map[chan struct{}]struct{}{},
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

func (h *botsHub) setRun(key string, cancel context.CancelFunc) {
	h.mu.Lock()
	if prev := h.runs[key]; prev != nil {
		prev()
	}
	h.runs[key] = cancel
	h.mu.Unlock()
	h.broadcast()
}

func (h *botsHub) clearRun(key string) {
	h.mu.Lock()
	delete(h.runs, key)
	h.mu.Unlock()
	h.broadcast()
}

func (h *botsHub) cancelRun(key string) bool {
	h.mu.Lock()
	fn := h.runs[key]
	delete(h.runs, key)
	h.mu.Unlock()
	if fn != nil {
		fn()
		h.broadcast()
		return true
	}
	return false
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

	mux.HandleFunc("POST /api/v1/bots/{id}/automations", s.requireAuth(s.handleAddBotAutomation))
	mux.HandleFunc("PATCH /api/v1/bots/{id}/automations/{autoID}", s.requireAuth(s.handleUpdateBotAutomation))
	mux.HandleFunc("DELETE /api/v1/bots/{id}/automations/{autoID}", s.requireAuth(s.handleDeleteBotAutomation))
	mux.HandleFunc("POST /api/v1/bots/{id}/automations/{autoID}/toggle", s.requireAuth(s.handleToggleBotAutomation))
	mux.HandleFunc("POST /api/v1/bots/{id}/automations/{autoID}/run", s.requireAuth(s.handleRunBotAutomation))

	mux.HandleFunc("POST /api/v1/bots/{id}/memory", s.requireAuth(s.handleAddBotMemory))
	mux.HandleFunc("DELETE /api/v1/bots/{id}/memory/{memID}", s.requireAuth(s.handleForgetBotMemory))
	mux.HandleFunc("POST /api/v1/bots/{id}/memory/tidy", s.requireAuth(s.handleTidyBotMemory))
	mux.HandleFunc("POST /api/v1/bots/{id}/memory/undo", s.requireAuth(s.handleUndoBotMemory))

	mux.HandleFunc("POST /api/v1/bots/{id}/connectors", s.requireAuth(s.handleConfigureBotConnector))
	mux.HandleFunc("DELETE /api/v1/bots/{id}/connectors/{kind}", s.requireAuth(s.handleRemoveBotConnector))

	mux.HandleFunc("POST /api/v1/bots/groups", s.requireAuth(s.handleCreateBotGroup))
	mux.HandleFunc("DELETE /api/v1/bots/groups/{id}", s.requireAuth(s.handleDeleteBotGroup))
	mux.HandleFunc("POST /api/v1/bots/groups/{id}/messages", s.requireAuth(s.handleSendBotGroupMessage))
}

func (s *Server) requireBots(w http.ResponseWriter) *botsHub {
	if s.bots == nil || s.bots.mgr == nil {
		writeJSONError(w, http.StatusNotImplemented, "bots runtime is not enabled on this host")
		return nil
	}
	return s.bots
}

func (s *Server) handleBotsSnapshot(w http.ResponseWriter, _ *http.Request, _ PairedDevice) {
	bh := s.requireBots(w)
	if bh == nil {
		return
	}
	host, _ := s.identity()
	var repoNames []string
	if s.engine != nil {
		snap := s.engine.Snapshot()
		for _, r := range snap.Repos {
			if strings.TrimSpace(r.Name) != "" {
				repoNames = append(repoNames, r.Name)
			}
		}
	}
	writeJSON(w, http.StatusOK, BotsSnapshot{
		Bots:       bh.mgr.Bots(),
		Groups:     bh.mgr.Groups(),
		ActiveRuns: bh.activeRunKeys(),
		HostName:   host.Name,
		Version:    host.Version,
		Repos:      repoNames,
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
	if err := bh.mgr.DeleteBot(id); err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}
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
	if err := bh.mgr.DeleteChat(r.PathValue("id"), r.PathValue("chatID")); err != nil {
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
			wk, wErr := s.launchRemoteBotWorker(bh, b, chatID, "", task)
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
		Mode:         parseResidentBotMode(prov, b.PermissionMode),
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
		func(sid string) { _ = bh.mgr.SetChatSessionID(b.ID, chatID, sid) },
		func(mutate func(*bots.BotMessage), persist bool) {
			_ = bh.mgr.UpdateChatMessage(b.ID, chatID, assistantMsg.ID, mutate, persist)
		},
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
	wk, err := s.launchRemoteBotWorker(bh, b, chatID, strings.TrimSpace(in.Repo), strings.TrimSpace(in.Prompt))
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, wk)
}

func (s *Server) launchRemoteBotWorker(bh *botsHub, b *bots.Bot, chatID, preferredRepo, prompt string) (bots.BotWorker, error) {
	repoName := preferredRepo
	repoPath := ""
	if repoName == "" && len(b.AllowedRepos) > 0 {
		repoName = b.AllowedRepos[0]
	}
	if s.engine != nil {
		snap := s.engine.Snapshot()
		for _, r := range snap.Repos {
			if strings.EqualFold(r.Name, repoName) || (repoName != "" && r.Path == repoName) {
				repoName = r.Name
				repoPath = r.Path
				break
			}
			if repoPath == "" {
				repoName = r.Name
				repoPath = r.Path
			}
		}
	}
	// Fallback: if AllowedRepos / preferredRepo directly points to a local git repo path.
	if repoPath == "" && repoName != "" {
		if st, err := os.Stat(filepath.Join(repoName, ".git")); err == nil && (st.IsDir() || st.Mode().IsRegular()) {
			repoPath = repoName
			repoName = filepath.Base(repoName)
		}
	}
	if repoName == "" {
		repoName = "workspace"
	}
	branch := fmt.Sprintf("bot/%s-%d", b.Slug, time.Now().Unix()%10000)
	wtPath := filepath.Join(bh.mgr.Store().BotDir(b.Slug), "worktrees", strings.ReplaceAll(branch, "/", "-"))
	if repoPath != "" {
		if finalBranch, finalWt, _, err := git.CreateWorktree(context.Background(), repoPath, wtPath, branch, "", false); err == nil && finalWt != "" {
			branch = finalBranch
			wtPath = finalWt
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
				Mode:         parseResidentBotMode(prov, b.PermissionMode),
				ThreadID:     "bot-wk::" + b.ID + "::" + wk.ID,
				MCPServers:   bh.mgr.ResolveMCPServers(b.ID),
				Environment:  bh.mgr.ControlEnv(b.ID, chatID, nil),
			}
			bh.streamRemoteBotTurn(
				"wk:"+wk.ID,
				req,
				b.ID,
				"",
				func(sid string) { _ = bh.mgr.SetWorkerSessionID(b.ID, wk.ID, sid) },
				func(mutate func(*bots.BotMessage), persist bool) {
					_ = bh.mgr.UpdateWorkerMessage(b.ID, wk.ID, assistantMsg.ID, mutate, persist)
				},
			)
		}
	}
	return wk, nil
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
		Mode:         parseResidentBotMode(prov, b.PermissionMode),
		ThreadID:     "bot-wk::" + b.ID + "::" + workerID,
		MCPServers:   bh.mgr.ResolveMCPServers(b.ID),
		Environment:  bh.mgr.ControlEnv(b.ID, wk.ChatID, nil),
	}
	bh.streamRemoteBotTurn(
		"wk:"+workerID,
		req,
		b.ID,
		"",
		func(sid string) { _ = bh.mgr.SetWorkerSessionID(b.ID, workerID, sid) },
		func(mutate func(*bots.BotMessage), persist bool) {
			_ = bh.mgr.UpdateWorkerMessage(b.ID, workerID, assistantMsg.ID, mutate, persist)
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
	item, err := bh.mgr.ResolveItem(r.PathValue("id"), r.PathValue("itemID"), strings.TrimSpace(body.Decision))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, item)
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

func (s *Server) handleAddBotMemory(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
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
	if err := bh.mgr.RemoveConnector(r.PathValue("id"), kind); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"removed": kind})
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
	if err := bh.mgr.DeleteGroup(r.PathValue("id")); err != nil {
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
			Mode:         parseResidentBotMode(prov, b.PermissionMode),
			ThreadID:     "bot-grp::" + groupID + "::" + b.ID,
			MCPServers:   bh.mgr.ResolveMCPServers(b.ID),
			Environment:  bh.mgr.ControlEnv(b.ID, "", nil),
		}
		bh.streamRemoteBotTurn(
			"grp:"+groupID+":"+b.ID,
			req,
			b.ID,
			"",
			nil,
			func(mutate func(*bots.BotMessage), persist bool) {
				_ = bh.mgr.UpdateGroupMessage(groupID, msg.ID, mutate, persist)
			},
		)
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"responders": len(responders)})
}

func (h *botsHub) streamRemoteBotTurn(
	runKey string,
	req agent.RunRequest,
	botID string,
	chatID string,
	onSession func(string),
	onUpdate func(mutate func(*bots.BotMessage), persist bool),
) {
	ctx, cancel := context.WithCancel(context.Background())
	h.setRun(runKey, cancel)

	go func() {
		defer func() {
			cancel()
			h.clearRun(runKey)
		}()

		var mu sync.Mutex
		var textBuf, thinkBuf strings.Builder
		var finished bool
		var handleRef *agent.RunHandle
		startedAt := time.Now()
		handleReady := make(chan struct{})

		handle, startErr := h.runner.Start(ctx, req, func(ev agent.Event) {
			mu.Lock()
			defer mu.Unlock()
			switch ev.Kind {
			case agent.EventApproval:
				apID := strings.TrimSpace(ev.ApprovalID)
				if apID == "" {
					return
				}
				autoAllow := req.Mode == agent.ModeClaudeBypass || req.Mode == agent.ModeAuto
				go func(id string, allow bool) {
					<-handleReady
					if handleRef != nil {
						dec := agent.ApprovalDeny
						if allow {
							dec = agent.ApprovalAllowOnce
						}
						handleRef.ResolveApproval(id, dec)
					}
				}(apID, autoAllow)
			case agent.EventSession:
				sid := strings.TrimSpace(ev.SessionID)
				if sid == "" {
					sid = strings.TrimSpace(ev.Text)
				}
				if sid != "" && onSession != nil {
					onSession(sid)
				}
			case agent.EventThinking:
				if ev.Text != "" {
					thinkBuf.WriteString(ev.Text)
					snap := thinkBuf.String()
					onUpdate(func(m *bots.BotMessage) { m.Thinking = snap }, false)
				}
			case agent.EventText:
				if ev.Text != "" {
					textBuf.WriteString(ev.Text)
					snap := textBuf.String()
					onUpdate(func(m *bots.BotMessage) { m.Text = snap }, false)
				}
			case agent.EventToolStart:
				label := strings.TrimSpace(ev.ToolLabel)
				if label == "" {
					label = strings.TrimSpace(ev.ToolKind)
				}
				cmd := strings.TrimSpace(ev.ToolCommand)
				if label != "" {
					onUpdate(func(m *bots.BotMessage) {
						m.ToolCalls = append(m.ToolCalls, bots.BotToolCall{Label: label, Command: cmd})
					}, false)
				}
			case agent.EventToolEnd:
				onUpdate(func(m *bots.BotMessage) {
					for i := len(m.ToolCalls) - 1; i >= 0; i-- {
						if !m.ToolCalls[i].Done {
							m.ToolCalls[i].Done = true
							break
						}
					}
				}, false)
			case agent.EventError:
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
				elapsedMS := time.Since(startedAt).Milliseconds()
				var finalText string
				onUpdate(func(m *bots.BotMessage) {
					m.Streaming = false
					m.DurationMS = elapsedMS
					for i := range m.ToolCalls {
						m.ToolCalls[i].Done = true
					}
					finalText = m.Text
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
			}
		})
		if startErr != nil {
			close(handleReady)
			onUpdate(func(m *bots.BotMessage) {
				m.Streaming = false
				m.Failed = true
				m.Text = fmt.Sprintf("Failed to start %s on remote host: %v", req.Provider, startErr)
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

		mu.Lock()
		done := finished
		mu.Unlock()
		if !done {
			elapsedMS := time.Since(startedAt).Milliseconds()
			onUpdate(func(m *bots.BotMessage) {
				m.Streaming = false
				m.DurationMS = elapsedMS
				for i := range m.ToolCalls {
					m.ToolCalls[i].Done = true
				}
			}, true)
		}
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
	sb.WriteString("\nCurrent local time: ")
	sb.WriteString(time.Now().Format(time.RFC3339))
	sb.WriteString("\n\nUser message:\n")
	sb.WriteString(userText)
	return sb.String()
}
