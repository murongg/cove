package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hashicorp/yamux"

	"cove/internal/agent"
	"cove/internal/bots"
	"cove/internal/config"
	"cove/internal/core"
	"cove/internal/i18n"
	"cove/internal/process"
)

// resident owns the provider processes and public API for one preferences directory.
// Only one workspace writer is admitted. Switches cancel SSE streams and drain
// requests before the next writer loads the persisted workspace.
type resident struct {
	managed         bool
	opts            core.Options
	auth            *AuthStore
	client          *DesktopClient
	private         *http.Server
	lock            *os.File
	runs            *desktopRuns
	terminals       *TerminalManager
	control         *controlTracker
	botsMgr         *bots.Manager
	botsHub         *botsHub
	botsDesktopOnly bool
	botsRunning     atomic.Bool
	attached        atomic.Bool

	stopRequested   chan struct{}
	transition      sync.Mutex
	closed          bool
	session         *yamux.Session
	workspaceClient *http.Client
	released        chan struct{}
	engine          *core.Engine

	mu      sync.RWMutex
	ctx     context.Context
	cancel  context.CancelFunc
	api     http.Handler
	network residentNetwork
}

func acquireService(dir string) (*os.File, error) {
	if err := privateDesktopDirectory(dir); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "service.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := process.TryLock(f); err != nil {
		f.Close()
		return nil, fmt.Errorf("Cove service already running for %s: %w", dir, err)
	}
	return f, nil
}

func listenPrivate(dir string) (net.Listener, error) {
	socket := filepath.Join(dir, coreSocketName)
	if info, err := os.Lstat(socket); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("background socket path is occupied: %s", socket)
		}
		// Never unlink a live or slow socket.
		conn, err := net.DialTimeout("unix", socket, time.Second)
		if err == nil {
			conn.Close()
			return nil, errors.New("Cove background service already running")
		}
		if !errors.Is(err, serviceConnectionRefused) {
			return nil, err
		}
		if err := os.Remove(socket); err != nil {
			return nil, err
		}
	}
	return net.Listen("unix", socket)
}

type startup struct {
	botsDesktopOnly bool
	threads         []config.SavedThread
	addr            string
	manual          bool
	repos           []string
	settings        SyncSettings
}

func startResident(opts core.Options, auth *AuthStore, runner agent.Runner, lock *os.File, init startup) (*resident, error) {
	client := NewDesktopClient(opts.PrefsPath, "")
	ln, err := listenPrivate(client.root)
	if err != nil {
		lock.Close()
		return nil, err
	}
	runs := newDesktopRuns(filepath.Join(client.root, "runs"), runner)
	runs.hooks, err = agent.StartHookServer(opts.HookPort, runs.hook)
	if err != nil {
		ln.Close()
		lock.Close()
		return nil, err
	}
	runs.followLegacy(client.root, init.threads)
	opts.Journal = runJournal{client}
	var botsMgr *bots.Manager
	var hub *botsHub
	botsDir := bots.WorkspaceDir(opts.PrefsPath)
	if bm, bmErr := bots.NewManager(botsDir, nil); bmErr == nil {
		botsMgr = bm
		if len(bm.Bots()) == 0 {
			log.Printf("bots: no registered bots in %s", botsDir)
		}
		if runner != nil {
			botsMgr.SetExecutor(newResidentBotExecutor(runner, botsMgr, opts.PrefsPath))
			botsMgr.SetMemoryExecutor(newResidentMemoryExecutor(runner))
			botsMgr.SetGoalExecutor(bots.NewGoalExecutor(runner))
		}
		_, _ = botsMgr.StartControlServer()
		hub = newBotsHub(botsMgr, runner)
		hub.prefsPath = opts.PrefsPath
	} else {
		log.Printf("bots runtime unavailable: %v", bmErr)
	}
	h := &resident{
		stopRequested:   make(chan struct{}),
		opts:            opts,
		managed:         !init.manual,
		auth:            auth,
		lock:            lock,
		runs:            runs,
		terminals:       NewTerminalManager(),
		control:         newControlTracker(),
		botsMgr:         botsMgr,
		botsHub:         hub,
		botsDesktopOnly: init.botsDesktopOnly,
		client:          client,
		released:        make(chan struct{}),
	}
	if botsMgr != nil && hub != nil {
		hub.catalogResolver = h.workspaceCatalog
		hub.forwardApproval = h.forwardBotApproval
		hub.desktopActiveRuns = h.desktopBotActiveRuns
		hub.forwardCancel = h.forwardBotCancel
		hub.forwardWorkerPR = h.forwardBotWorkerPR
		hub.defaultModelResolver = h.defaultModelForProvider
		botsMgr.SetWorkerLauncher(func(botID, chatID, repoName, prompt string) (bots.BotWorker, error) {
			botsMgr.SyncWorkspace()
			b := botsMgr.BotByID(botID)
			if b == nil {
				return bots.BotWorker{}, errors.New("bot not found")
			}
			h.transition.Lock()
			// Avoid boxing a typed-nil (*core.Engine)(nil) into a non-nil WorkspaceBackend interface.
			var eng WorkspaceBackend
			if h.engine != nil {
				eng = h.engine
			}
			h.transition.Unlock()
			return hub.launchWorker(eng, b, chatID, repoName, prompt)
		})
	}
	h.runBots(!h.botsDesktopOnly)
	close(h.released)
	h.network.addr = init.addr
	h.network.manual = init.manual && init.settings.RelayURL != ""
	runs.mux.HandleFunc("POST /stop", h.requestStop)
	runs.mux.HandleFunc("POST /upgrade", h.requestStop)
	runs.mux.HandleFunc("POST /workspace", h.attach)
	runs.mux.HandleFunc("POST /sync", h.syncSettings)
	runs.mux.HandleFunc("GET /sync", h.status)
	runs.mux.HandleFunc("POST /devices/scopes", h.updateDeviceScopesLocal)
	runs.mux.HandleFunc("POST /devices/revoke", h.revokeDeviceLocal)
	runs.mux.HandleFunc("POST /bots/resolve-approval", h.resolveBotApproval)
	runs.mux.HandleFunc("GET /bots/events", h.watchBotEventsLocal)
	runs.mux.HandleFunc("POST /bots/cancel", h.cancelBotRunLocal)
	h.private = &http.Server{Handler: runs, ReadHeaderTimeout: 5 * time.Second}
	h.transition.Lock()
	go h.private.Serve(ln)
	err = h.load()
	if err == nil {
		for _, dir := range init.repos {
			if _, regErr := h.engine.RegisterRepo(context.Background(), dir); regErr != nil {
				log.Printf("could not register repo %q: %v", dir, regErr)
			}
		}
		if networkErr := h.configure(init.settings); networkErr != nil {
			if init.manual {
				err = networkErr
			} else {
				log.Printf("Mobile sync unavailable: %v", networkErr)
			}
		}
	}
	h.transition.Unlock()
	if err != nil {
		h.close()
		return nil, err
	}
	return h, nil
}

// Only the resident owns transports and schedules, including while the UI is attached.
func (h *resident) runBots(on bool) {
	if h.botsMgr == nil || h.botsRunning.Swap(on) == on {
		return
	}
	if on {
		h.botsMgr.SyncWorkspace()
		h.botsMgr.Scheduler().Start(context.Background())
		h.botsMgr.Connectors().Start(context.Background())
	} else {
		h.botsMgr.Connectors().Stop()
		h.botsMgr.Scheduler().Stop()
	}
}

func (h *resident) load() error {
	eng, err := core.NewEngine(h.opts)
	if err != nil {
		return err
	}
	h.engine = eng
	srv := NewServer(eng, h.auth)
	srv.setBotsHub(h.botsHub)
	h.terminals.ResolveCommand = srv.resolveTerminalCommand
	srv.SetTerminals(h.terminals)
	srv.setControlTracker(h.control)
	h.install(srv)
	return nil
}

func (h *resident) install(api http.Handler) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ctx, h.cancel = context.WithCancel(context.Background())
	h.api = api
}

func (h *resident) drain() {
	if h.cancel != nil {
		h.cancel()
	}
	h.mu.Lock()
	h.api = nil
	h.mu.Unlock()
	if h.engine != nil {
		h.engine.Close()
		h.engine = nil
	}
}

func (h *resident) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Route Bot inbound webhooks directly (authenticated via per-hook HMAC-SHA256)
	// so webhooks stay reachable even while desktop attaches or detaches.
	if h.botsMgr != nil && strings.HasPrefix(r.URL.Path, "/api/bots/") {
		if !h.botsRunning.Load() {
			http.Error(w, "bots paused", http.StatusServiceUnavailable)
			return
		}
		h.botsMgr.WebhookHandler().ServeHTTP(w, r)
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.api == nil || h.ctx.Err() != nil {
		http.Error(w, "workspace switching", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(h.ctx, cancel)
	defer stop()
	h.api.ServeHTTP(w, r.WithContext(ctx))
}

func (h *resident) close() {
	h.transition.Lock()
	h.closed = true
	h.attached.Store(false)
	if h.session != nil {
		h.session.Close()
	}
	h.drain()
	h.transition.Unlock()
	h.private.Close()
	h.network.stop()
	if h.terminals != nil {
		h.terminals.CloseAll()
	}
	if h.botsHub != nil {
		h.botsHub.cancelAll()
	}
	if h.botsMgr != nil {
		h.botsMgr.StopControlServer()
		h.runBots(false)
	}
	h.runs.close()
	h.client.http.CloseIdleConnections()
	h.lock.Close()
}

func (h *resident) detached() <-chan struct{} {
	h.transition.Lock()
	defer h.transition.Unlock()
	return h.released
}

func (h *resident) attach(w http.ResponseWriter, r *http.Request) {
	h.transition.Lock()
	defer h.transition.Unlock()
	if h.closed || h.session != nil || h.engine == nil {
		http.Error(w, "workspace is already attached", http.StatusConflict)
		return
	}
	if r.Header.Get("Upgrade") != "cove-workspace" {
		http.Error(w, "workspace upgrade required", http.StatusBadRequest)
		return
	}
	conn, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	// Keep device management and pairing in the daemon, even while the live
	// desktop adapter serves workspace operations over the private session.
	public := NewServer(nil, h.auth)
	public.host = h.engine.Host()
	public.setBotsHub(h.botsHub)
	h.terminals.ResolveCommand = public.resolveTerminalCommand
	public.SetTerminals(h.terminals)
	public.setControlTracker(h.control)
	h.drain()
	fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: cove-workspace\r\n%s: %s\r\n\r\n", desktopProtocolHeader, desktopProtocolVersion)
	if err = rw.Flush(); err == nil {
		h.session, err = yamux.Client(conn, nil)
	}
	if err != nil {
		conn.Close()
		if err := h.load(); err != nil {
			log.Printf("restore workspace: %v", err)
		}
		return
	}
	h.runBots(true)
	h.attached.Store(true)
	h.released = make(chan struct{})
	session := h.session
	go h.serveStorage(session)
	transport := sessionTransport(session)
	// Reuse the authenticated yamux transport for internal resident -> desktop queries
	// (workspace repos and cross-process bot approval forwarding) while h.engine == nil.
	h.workspaceClient = &http.Client{Transport: transport, Timeout: 5 * time.Second}
	proxy := &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.Scheme = "http"
			p.Out.URL.Host = "workspace"
			p.Out.Header.Del("Authorization")
			q := p.Out.URL.Query()
			q.Del("token")
			p.Out.URL.RawQuery = q.Encode()
		},
	}
	public.workspace = proxy
	h.install(public)
	go func() {
		<-session.CloseChan()
		transport.CloseIdleConnections()
		h.transition.Lock()
		defer h.transition.Unlock()
		defer close(h.released)
		h.session = nil
		h.attached.Store(false)
		h.workspaceClient = nil
		if !h.closed {
			h.runBots(!h.botsDesktopOnly)
			h.drain()
			if err := h.load(); err != nil {
				log.Printf("restore workspace: %v", err)
			}
		}
	}()
}

// DesktopLease is the exclusive right to load and persist the desktop model.
// Close only after the last desktop preference write has drained.
type DesktopLease struct {
	storage *http.Client
	session *yamux.Session
	server  http.Server
}

func (c *DesktopClient) Attach(ctx context.Context, desktopVersion string) (*DesktopLease, error) {
	if err := privateDesktopDirectory(c.root); err != nil {
		return nil, err
	}
	if err := c.prepareWorkspace(ctx, desktopVersion); err != nil {
		return nil, err
	}
	resp, err := c.request(ctx, http.MethodPost, "/workspace", nil)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		if resp.StatusCode == http.StatusNotFound {
			resp.Body.Close()
			return nil, errDesktopProtocol
		}
		if err := checkDesktopResponse(resp, nil); err != nil {
			return nil, err
		}
		return nil, errDesktopProtocol
	}
	conn, ok := resp.Body.(io.ReadWriteCloser)
	if !ok {
		resp.Body.Close()
		return nil, errDesktopProtocol
	}
	session, err := yamux.Server(conn, nil)
	if err != nil {
		conn.Close()
		return nil, err
	}
	return &DesktopLease{session: session, storage: &http.Client{Transport: sessionTransport(session), Timeout: 30 * time.Second}}, nil
}

func (l *DesktopLease) Serve(backend WorkspaceBackend) {
	// This listener accepts streams only from the authenticated resident proxy.
	mux := http.NewServeMux()
	s := &Server{engine: backend}
	s.workspaceRoutes(mux, func(next authedHandler) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { next(w, r, PairedDevice{}) }
	})
	// Private yamux-only routes (never registered on public Server mux) so Resident
	// can synchronize Desktop-owned bot runs, cancellations, tool approvals, and PR actions.
	mux.HandleFunc("POST /internal/bots/resolve-approval", func(w http.ResponseWriter, r *http.Request) {
		var body botApprovalForwardPayload
		if err := decodeJSON(w, r, &body); err != nil || strings.TrimSpace(body.ItemID) == "" {
			writeJSONError(w, http.StatusBadRequest, "item_id is required")
			return
		}
		resolved := false
		if bb, ok := backend.(botApprovalBackend); ok {
			resolved = bb.ResolveBotApproval(r.Context(), body.BotID, body.ItemID, body.HookApprovalID, body.Allow)
		}
		writeJSON(w, http.StatusOK, map[string]bool{"resolved": resolved})
	})
	mux.HandleFunc("GET /internal/bots/active-runs", func(w http.ResponseWriter, r *http.Request) {
		var keys []string
		if bb, ok := backend.(botRunsBackend); ok {
			keys = bb.ActiveBotRuns(r.Context())
		}
		writeJSON(w, http.StatusOK, map[string]any{"active_runs": keys})
	})
	mux.HandleFunc("POST /internal/bots/cancel-run", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Key string `json:"key"`
		}
		if err := decodeJSON(w, r, &body); err != nil || strings.TrimSpace(body.Key) == "" {
			writeJSONError(w, http.StatusBadRequest, "key is required")
			return
		}
		cancelled := false
		if bb, ok := backend.(botRunsBackend); ok {
			cancelled = bb.CancelBotRun(r.Context(), strings.TrimSpace(body.Key))
		}
		writeJSON(w, http.StatusOK, map[string]bool{"cancelled": cancelled})
	})
	mux.HandleFunc("POST /internal/bots/worker-pr", func(w http.ResponseWriter, r *http.Request) {
		var body botWorkerPRForwardPayload
		if err := decodeJSON(w, r, &body); err != nil || strings.TrimSpace(body.BotID) == "" || strings.TrimSpace(body.WorkerID) == "" {
			writeJSONError(w, http.StatusBadRequest, "bot_id and worker_id are required")
			return
		}
		triggered := false
		if bb, ok := backend.(botWorkerPRBackend); ok {
			triggered = bb.TriggerBotWorkerPR(r.Context(), body.BotID, body.WorkerID, body.Draft)
		}
		writeJSON(w, http.StatusOK, map[string]bool{"triggered": triggered})
	})
	l.server.Handler = mux
	go l.server.Serve(l.session)
}

type botApprovalForwardPayload struct {
	BotID          string `json:"bot_id"`
	ItemID         string `json:"item_id"`
	HookApprovalID string `json:"hook_approval_id"`
	Allow          bool   `json:"allow"`
}

type botWorkerPRForwardPayload struct {
	BotID    string `json:"bot_id"`
	WorkerID string `json:"worker_id"`
	Draft    bool   `json:"draft"`
}

// workspaceCatalog returns active workspace repositories and agent availability
// whether the resident owns the headless engine or an attached desktop owns the workspace over yamux.
func (h *resident) workspaceCatalog(ctx context.Context) ([]core.Repo, []core.AgentInfo) {
	h.transition.Lock()
	eng := h.engine
	client := h.workspaceClient
	h.transition.Unlock()
	if eng != nil {
		snap := eng.Snapshot()
		return snap.Repos, snap.Agents
	}
	if client != nil {
		reqCtx := ctx
		if reqCtx == nil {
			reqCtx = context.Background()
		}
		reqCtx, cancel := context.WithTimeout(reqCtx, 2*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, "http://workspace/api/v1/snapshot", nil)
		if err == nil {
			resp, err := client.Do(req)
			if err == nil {
				defer resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					var snap core.Snapshot
					if json.NewDecoder(resp.Body).Decode(&snap) == nil {
						return snap.Repos, snap.Agents
					}
				}
			}
		}
	}
	// Fallback to persisted preferences when Desktop has attached its lease but has not
	// started Serve() yet or is mid-transition.
	if h.opts.PrefsPath != "" {
		if prefs, err := config.Load(h.opts.PrefsPath); err == nil {
			repos := make([]core.Repo, 0, len(prefs.Repos))
			for _, r := range prefs.Repos {
				if strings.TrimSpace(r.Path) == "" {
					continue
				}
				repos = append(repos, core.Repo{
					ID:         r.ID,
					Name:       r.Name,
					Path:       r.Path,
					BaseBranch: r.BaseBranch,
					NonGit:     r.NonGit,
					SubRepos:   slices.Clone(r.SubRepos),
				})
			}
			return repos, nil
		}
	}
	return nil, nil
}

func (h *resident) forwardBotApproval(ctx context.Context, botID, itemID, hookApprovalID string, allow bool) bool {
	h.transition.Lock()
	client := h.workspaceClient
	h.transition.Unlock()
	if client == nil {
		return false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	data, err := json.Marshal(botApprovalForwardPayload{
		BotID:          botID,
		ItemID:         itemID,
		HookApprovalID: hookApprovalID,
		Allow:          allow,
	})
	if err != nil {
		return false
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, "http://workspace/internal/bots/resolve-approval", bytes.NewReader(data))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var out struct {
		Resolved bool `json:"resolved"`
	}
	if json.NewDecoder(resp.Body).Decode(&out) != nil {
		return false
	}
	return out.Resolved
}

func (h *resident) desktopBotActiveRuns(ctx context.Context) []string {
	h.transition.Lock()
	client := h.workspaceClient
	h.transition.Unlock()
	if client == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	reqCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, "http://workspace/internal/bots/active-runs", nil)
	if err != nil {
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var out struct {
		ActiveRuns []string `json:"active_runs"`
	}
	if json.NewDecoder(resp.Body).Decode(&out) != nil {
		return nil
	}
	return out.ActiveRuns
}

func (h *resident) forwardBotCancel(ctx context.Context, key string) bool {
	h.transition.Lock()
	client := h.workspaceClient
	h.transition.Unlock()
	if client == nil || strings.TrimSpace(key) == "" {
		return false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	data, err := json.Marshal(struct {
		Key string `json:"key"`
	}{Key: key})
	if err != nil {
		return false
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, "http://workspace/internal/bots/cancel-run", bytes.NewReader(data))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var out struct {
		Cancelled bool `json:"cancelled"`
	}
	if json.NewDecoder(resp.Body).Decode(&out) != nil {
		return false
	}
	return out.Cancelled
}

func (h *resident) forwardBotWorkerPR(ctx context.Context, botID, workerID string, draft bool) bool {
	h.transition.Lock()
	client := h.workspaceClient
	h.transition.Unlock()
	if client == nil {
		return false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	data, err := json.Marshal(botWorkerPRForwardPayload{
		BotID:    botID,
		WorkerID: workerID,
		Draft:    draft,
	})
	if err != nil {
		return false
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, "http://workspace/internal/bots/worker-pr", bytes.NewReader(data))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var out struct {
		Triggered bool `json:"triggered"`
	}
	if json.NewDecoder(resp.Body).Decode(&out) != nil {
		return false
	}
	return out.Triggered
}

func (h *resident) defaultModelForProvider(prov agent.Provider) string {
	if h.opts.PrefsPath == "" || prov == "" {
		return ""
	}
	prefs, err := config.Load(h.opts.PrefsPath)
	if err != nil || len(prefs.DefaultModels) == 0 {
		return ""
	}
	return strings.TrimSpace(prefs.DefaultModels[string(prov)])
}

func (h *resident) resolveBotApproval(w http.ResponseWriter, r *http.Request) {
	var body struct {
		BotID  string `json:"bot_id"`
		ItemID string `json:"item_id"`
		Allow  bool   `json:"allow"`
	}
	if err := decodeJSON(w, r, &body); err != nil || strings.TrimSpace(body.ItemID) == "" {
		writeJSONError(w, http.StatusBadRequest, "item_id is required")
		return
	}
	if h.botsMgr != nil {
		h.botsMgr.SyncWorkspace()
	}
	resolved := false
	if h.botsHub != nil {
		resolved = h.botsHub.resolveApproval(strings.TrimSpace(body.ItemID), body.Allow)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"resolved": resolved})
}

func (h *resident) watchBotEventsLocal(w http.ResponseWriter, r *http.Request) {
	if h.botsHub == nil {
		http.Error(w, "bots runtime unavailable", http.StatusNotFound)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	ch, unsub := h.botsHub.subscribe()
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

func (h *resident) cancelBotRunLocal(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Key string `json:"key"`
	}
	if err := decodeJSON(w, r, &body); err != nil || strings.TrimSpace(body.Key) == "" {
		writeJSONError(w, http.StatusBadRequest, "key is required")
		return
	}
	key := strings.TrimSpace(body.Key)
	cancelled := false
	if h.botsHub != nil {
		if strings.HasSuffix(key, ":") {
			h.botsHub.cancelPrefix(key)
			cancelled = true
		} else {
			cancelled = h.botsHub.cancelRun(key)
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"cancelled": cancelled})
}

func (l *DesktopLease) Close() {
	// Closing an idle HTTP stream first sends a FIN that can block exit
	// or race the peer's reply against the closing socket.
	l.session.Close()
	l.storage.CloseIdleConnections()
	l.server.Close()
}

func (l *DesktopLease) Done() <-chan struct{} { return l.session.CloseChan() }

func (h *resident) requestStop(w http.ResponseWriter, r *http.Request) {
	h.transition.Lock()
	defer h.transition.Unlock()
	h.runs.mu.Lock()
	defer h.runs.mu.Unlock()
	// Only replace the managed instance the desktop actually inspected.
	if r.URL.Path == "/upgrade" && (!h.managed || h.opts.Version != r.URL.Query().Get("from")) {
		http.Error(w, "Cove service changed or is managed externally", http.StatusConflict)
		return
	}
	// Explicit update confirmation may cancel active runs once the desktop has
	// already detached, but never while a desktop session is still attached.
	force := r.URL.Path == "/upgrade" && r.URL.Query().Get("force") == "1"
	if h.closed || h.session != nil || (!force && len(h.runs.active) > 0) {
		http.Error(w, "close the desktop and finish running turns before stopping Cove", http.StatusConflict)
		return
	}
	h.closed = true
	h.runs.closed = true
	// Close stopRequested before flushing 204 so callers observe the signal as
	// soon as the response arrives. Holding h.transition blocks resident.close()
	// from closing the HTTP listener until the response is flushed.
	close(h.stopRequested)
	w.WriteHeader(http.StatusNoContent)
	_ = http.NewResponseController(w).Flush()
}

func (c *DesktopClient) stop(ctx context.Context) error {
	resp, err := c.request(ctx, http.MethodPost, "/stop", nil)
	return checkDesktopResponse(resp, err)
}

// parseResidentBotProvider mirrors desktop parseBotProvider so persisted
// display names (e.g. "Codex CLI", "Claude Code", "agy") resolve to their
// canonical provider IDs instead of falling back to Claude defaults.
func parseResidentBotProvider(raw string) agent.Provider {
	low := strings.ToLower(strings.TrimSpace(raw))
	switch low {
	case "", "claude", "claude code":
		return agent.ProviderClaude
	case "codex", "codex cli":
		return agent.ProviderCodex
	case "antigravity", "agy":
		return agent.ProviderAntigravity
	case "opencode":
		return agent.ProviderOpenCode
	case "hermes":
		return agent.ProviderHermes
	case "zcode":
		return agent.ProviderZCode
	case "pi":
		return agent.ProviderPi
	case "grok", "grok build":
		return agent.ProviderGrok
	case "mimo", "mimocode", "mimo code", "mimo-code":
		return agent.ProviderMiMoCode
	case "kimi", "kimi code", "kimi-code", "kimicode":
		return agent.ProviderKimi
	case "dsh", "deepseek", "deepseek harness", "deepseek-harness":
		return agent.ProviderDSH
	case "droid", "factory", "factory droid", "factory-droid", "factorydroid":
		return agent.ProviderDroid
	case "ohmypi", "oh-my-pi", "oh my pi", "omp":
		return agent.ProviderOhMyPi
	case "codebuddy", "codebuddy-code", "cbc":
		return agent.ProviderCodeBuddy
	case "cursor", "cursor-agent", "cursor agent":
		return agent.ProviderCursor
	case "copilot", "github copilot", "github copilot cli", "github-copilot":
		return agent.ProviderCopilot
	case "qwen", "qwen code", "qwen-code", "qwencode":
		return agent.ProviderQwen
	case "kiro", "kiro-cli", "kiro cli":
		return agent.ProviderKiro
	case "cline":
		return agent.ProviderCline
	default:
		return agent.Provider(low)
	}
}

// newResidentBotExecutor bridges bots.Manager automations, look-around checks,
// and live inbound connectors (Webhook / Telegram / Feishu) to the local CLI runner.
func newResidentBotExecutor(runner agent.Runner, mgr *bots.Manager, prefsPath string) bots.AgentExecutor {
	return func(ctx context.Context, bot *bots.Bot, prompt, workDir string) (string, error) {
		if runner == nil || bot == nil {
			return "", errors.New("agent runner unavailable")
		}
		prov := parseResidentBotProvider(bot.Provider)
		mode := bots.ParsePermissionMode(prov, bot.PermissionMode)
		var sb strings.Builder
		sb.WriteString("You are acting as a persistent Cove Bot.\n")
		if strings.TrimSpace(bot.Soul) != "" {
			sb.WriteString("\n<bot_soul>\n")
			sb.WriteString(strings.TrimSpace(bot.Soul))
			sb.WriteString("\n</bot_soul>\n")
		}
		if len(bot.Memories) > 0 {
			sb.WriteString("\n<bot_memory>\n")
			for _, m := range bot.Memories {
				sb.WriteString("- [")
				sb.WriteString(m.Date)
				sb.WriteString("] ")
				sb.WriteString(m.Fact)
				sb.WriteByte('\n')
			}
			sb.WriteString("</bot_memory>\n")
		}
		if len(bot.AllowedRepos) > 0 {
			sb.WriteString("\nAuthorized repositories: ")
			sb.WriteString(strings.Join(bot.AllowedRepos, ", "))
			sb.WriteByte('\n')
		}
		if cliPrompt := bots.FormatConnectedCLIsPrompt(bot); cliPrompt != "" {
			sb.WriteString(cliPrompt)
		}
		sb.WriteString("\nCurrent local time: ")
		sb.WriteString(time.Now().Format(time.RFC3339))
		sb.WriteString("\nYou may manage schedules, memory, needs-you items, worktree workers, and tools via the local `cove automations` (pass `--silent` on create/edit for checks that should stay quiet when OK) and `cove bot` CLI commands.\n")
		sb.WriteString("\nTask:\n")
		sb.WriteString(prompt)

		var outMu sync.Mutex
		var outBuf agent.FinalTextCollector
		var lastErr string
		var outcome agent.TurnOutcome
		var mcpServers []map[string]any
		var ctrlEnv []string
		if mgr != nil {
			mcpServers = mgr.ResolveMCPServers(bot.ID)
			homeChatID := ""
			if len(bot.Chats) > 0 {
				homeChatID = bot.Chats[0].ID
			}
			ctrlEnv = mgr.ControlEnv(bot.ID, homeChatID, nil)
		}
		var handleRef *agent.RunHandle
		handleReady := make(chan struct{})
		normMode := agent.NormalizePermissionMode(prov, mode)
		handle, err := runner.Start(ctx, agent.RunRequest{
			Provider:     prov,
			WorktreePath: workDir,
			Prompt:       sb.String(),
			Model:        strings.TrimSpace(bot.Model),
			Effort:       strings.TrimSpace(bot.Effort),
			ServiceTier:  strings.TrimSpace(bot.ServiceTier),
			Mode:         normMode,
			ThreadID:     "bot-resident-" + bot.ID,
			CodexPrivate: prov == agent.ProviderCodex && config.LoadCodexIsolation(prefsPath),
			MCPServers:   mcpServers,
			Environment:  ctrlEnv,
		}, func(ev agent.Event) {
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
				allow := isSafeBotControlApproval(ev) || bots.AutoAllowsApprovals(bot.PermissionMode, prov, normMode)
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
				lastErr = i18n.T("en", "goal.tuiOnly")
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
			return "", errors.New(errStr)
		}
		if doneOutcome != "" {
			return "", fmt.Errorf("bot turn %s", doneOutcome)
		}
		return text, nil
	}
}

// newResidentMemoryExecutor runs pure-text, ephemeral, tool-free background memory
// distillation and tidy-up turns without attaching MCP servers or CLI boilerplate.
func newResidentMemoryExecutor(runner agent.Runner) bots.AgentExecutor {
	return func(ctx context.Context, bot *bots.Bot, prompt, workDir string) (string, error) {
		if runner == nil || bot == nil {
			return "", errors.New("agent runner unavailable")
		}
		prov := parseResidentBotProvider(bot.Provider)
		var outMu sync.Mutex
		var outBuf agent.FinalTextCollector
		var lastErr string
		var outcome agent.TurnOutcome
		var handleRef *agent.RunHandle
		handleReady := make(chan struct{})
		handle, err := runner.Start(ctx, agent.RunRequest{
			Provider:     prov,
			WorktreePath: workDir,
			Prompt:       prompt,
			Model:        strings.TrimSpace(bot.Model),
			Effort:       strings.TrimSpace(bot.Effort),
			ServiceTier:  strings.TrimSpace(bot.ServiceTier),
			Mode:         agent.NormalizePermissionMode(prov, agent.ModePlan),
			ThreadID:     "bot-memory-" + bot.ID,
			Ephemeral:    true,
			NoTools:      true,
		}, func(ev agent.Event) {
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
			return "", errors.New(errStr)
		}
		if doneOutcome != "" {
			return "", fmt.Errorf("memory upkeep %s", doneOutcome)
		}
		return text, nil
	}
}

func (h *botsHub) isolateCodex(provider agent.Provider, session string, isolated bool) bool {
	if provider != agent.ProviderCodex {
		return false
	}
	if session != "" {
		return isolated
	}
	return config.LoadCodexIsolation(h.prefsPath)
}
