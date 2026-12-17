package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"time"

	"github.com/hashicorp/yamux"

	"cove/internal/config"
)

// The reverse direction of the private session carries storage requests. The
// public API cannot reach these routes. A stale session cannot commit changes.
func (h *resident) serveStorage(session *yamux.Session) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /preferences", func(w http.ResponseWriter, r *http.Request) {
		h.transition.Lock()
		defer h.transition.Unlock()
		if h.closed || h.session != session {
			http.Error(w, "workspace disconnected", http.StatusConflict)
			return
		}
		prefs, err := config.Load(h.opts.PrefsPath)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, prefs)
	})
	mux.HandleFunc("PUT /preferences", func(w http.ResponseWriter, r *http.Request) {
		var batch config.WorkspaceUpdate
		if err := json.NewDecoder(r.Body).Decode(&batch); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		h.transition.Lock()
		defer h.transition.Unlock()
		if h.closed || h.session != session {
			http.Error(w, "workspace disconnected", http.StatusConflict)
			return
		}
		if err := batch.Save(h.opts.PrefsPath); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		h.botsDesktopOnly = !batch.Index.BotsResidentOn()
		if runner, ok := h.runs.runner.(interface{ SetPreventSleep(bool) }); ok {
			runner.SetPreventSleep(batch.Index.PreventSleep)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	_ = srv.Serve(session)
}

func sessionTransport(session *yamux.Session) *http.Transport {
	return &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) { return session.Open() }}
}

func (l *DesktopLease) Load() (config.Preferences, error) {
	resp, err := l.storage.Get("http://core/preferences")
	if err != nil {
		return config.Preferences{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return config.Preferences{}, checkDesktopResponse(resp, nil)
	}
	defer resp.Body.Close()
	var prefs config.Preferences
	err = json.NewDecoder(resp.Body).Decode(&prefs)
	return prefs, err
}

func (l *DesktopLease) Save(batch config.WorkspaceUpdate) error {
	data, err := json.Marshal(batch)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPut, "http://core/preferences", bytes.NewReader(data))
	if err != nil {
		return err
	}
	resp, err := l.storage.Do(req)
	return checkDesktopResponse(resp, err)
}
