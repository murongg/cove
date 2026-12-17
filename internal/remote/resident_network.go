package remote

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"sync"
	"time"
)

// SyncSettings is sent only on the local socket. Desktop clients cannot widen
// the listen address selected by an explicitly launched daemon.
type SyncSettings struct {
	Enabled     bool
	Pair        bool
	RelayURL    string
	RelaySecret string
	RelayHostID string
}

type SyncStatus struct {
	ConnectorStatus   map[string]string `json:",omitempty"`
	ServiceVersion    string
	WorkspaceProtocol int
	DesktopManaged    bool
	Attached          bool `json:",omitempty"`
	ActiveRuns        int  `json:",omitempty"`
	Addr, PairCode    string
	Devices           int
	Relay             RelayStatus
}

type residentNetwork struct {
	mu       sync.Mutex
	addr     string
	server   *http.Server
	tunnel   *RelayTunnel
	settings SyncSettings
	manual   bool
}

func (n *residentNetwork) stop() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.stopLocked()
}

func (n *residentNetwork) stopLocked() {
	if n.server != nil {
		n.server.Close()
		n.server = nil
	}
	if n.tunnel != nil {
		n.tunnel.Stop()
		n.tunnel = nil
	}
}

func (h *resident) configure(settings SyncSettings) error {
	n := &h.network
	n.mu.Lock()
	defer n.mu.Unlock()
	if !settings.Enabled {
		n.stopLocked()
		n.settings.Enabled = false
		return nil
	}
	if n.server == nil {
		ln, err := net.Listen("tcp", n.addr)
		if err != nil {
			return err
		}
		srv := &http.Server{Handler: h, Addr: ln.Addr().String(), ReadHeaderTimeout: 10 * time.Second}
		n.server = srv
		go func() {
			if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("serve mobile sync: %v", err)
			}
		}()
	}
	settings.Pair = false
	if n.settings == settings {
		return nil
	}
	if n.tunnel != nil {
		n.tunnel.Stop()
		n.tunnel = nil
	}
	n.settings = SyncSettings{}
	if settings.RelayURL != "" {
		tunnel, err := NewRelayTunnel(RelayTunnelConfig{
			RelayURL: settings.RelayURL,
			Secret:   settings.RelaySecret,
			HostID:   settings.RelayHostID,
			HostName: h.opts.HostName,
			Handler:  h,
		})
		if err != nil {
			return err
		}
		n.tunnel = tunnel
		tunnel.Start(context.Background())
	}
	n.settings = settings
	return nil
}

func (h *resident) info(pair bool) SyncStatus {
	n := &h.network
	n.mu.Lock()
	defer n.mu.Unlock()
	st := SyncStatus{
		ServiceVersion:    h.opts.Version,
		WorkspaceProtocol: workspaceProtocol,
		DesktopManaged:    h.managed,
		Attached:          h.attached.Load(),
		ActiveRuns:        h.runs.activeCount(),
		Devices:           len(h.auth.ListDevices()),
		Relay:             RelayStatus{State: RelayDisconnected},
	}
	if h.botsMgr != nil {
		st.ConnectorStatus = h.botsMgr.Connectors().Status()
	}
	if n.server != nil {
		st.Addr = n.server.Addr
		if pair {
			st.PairCode = h.auth.CreatePairingCode(10 * time.Minute)
		}
	}
	if n.tunnel != nil {
		st.Relay = n.tunnel.Status()
	}
	return st
}

func (h *resident) syncSettings(w http.ResponseWriter, r *http.Request) {
	var settings SyncSettings
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&settings); err != nil {
		http.Error(w, "invalid sync settings", http.StatusBadRequest)
		return
	}
	// Serialize with attach/detach transitions so a Sync right after Attach
	// observes runBots(true) after 101 Switching Protocols has been flushed.
	h.transition.Lock()
	defer h.transition.Unlock()
	n := &h.network
	n.mu.Lock()
	if n.manual && n.settings.RelayURL != "" {
		// A CLI-specified relay belongs to that invocation.
		settings.RelayURL = n.settings.RelayURL
		settings.RelaySecret = n.settings.RelaySecret
		settings.RelayHostID = n.settings.RelayHostID
	}
	n.mu.Unlock()
	if err := h.configure(settings); err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, h.info(settings.Pair))
}

func (h *resident) status(w http.ResponseWriter, _ *http.Request) {
	// Wait for any in-flight attach/detach transition (including runBots) to complete
	// before syncing workspace state and reporting connector status.
	h.transition.Lock()
	defer h.transition.Unlock()
	if h.botsMgr != nil {
		h.botsMgr.SyncWorkspace()
	}
	writeJSON(w, http.StatusOK, h.info(false))
}

func (c *DesktopClient) Sync(ctx context.Context, settings *SyncSettings) (SyncStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	method := http.MethodGet
	if settings != nil {
		method = http.MethodPost
	}
	resp, err := c.request(ctx, method, "/sync", settings)
	if err != nil {
		return SyncStatus{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return SyncStatus{}, checkDesktopResponse(resp, nil)
	}
	defer resp.Body.Close()
	var status SyncStatus
	err = json.NewDecoder(resp.Body).Decode(&status)
	return status, err
}
