package remote

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"golang.org/x/net/websocket"
)

const (
	terminalPingInterval = 25 * time.Second
	terminalMaxWSPayload = 256 * 1024
)

func (s *Server) handleListTerminals(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	if s.terminals == nil {
		writeJSONError(w, http.StatusNotImplemented, "remote terminals unavailable")
		return
	}
	threadID := strings.TrimSpace(r.URL.Query().Get("thread_id"))
	writeJSON(w, http.StatusOK, map[string]any{
		"terminals": s.terminals.List(threadID),
	})
}

func (s *Server) handleCreateTerminal(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	if s.terminals == nil {
		writeJSONError(w, http.StatusNotImplemented, "remote terminals unavailable")
		return
	}
	var in TerminalCreateInput
	if err := decodeJSON(w, r, &in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid json")
		return
	}
	info, err := s.terminals.Create(in)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, info)
}

func (s *Server) handleDeleteTerminal(w http.ResponseWriter, r *http.Request, _ PairedDevice) {
	if s.terminals == nil {
		writeJSONError(w, http.StatusNotImplemented, "remote terminals unavailable")
		return
	}
	id := r.PathValue("id")
	if err := s.terminals.Close(id); err != nil {
		if errors.Is(err, ErrTerminalNotFound) {
			writeJSONError(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTerminalTakeControl(w http.ResponseWriter, r *http.Request, dev PairedDevice) {
	if s.terminals == nil {
		writeJSONError(w, http.StatusNotImplemented, "remote terminals unavailable")
		return
	}
	id := r.PathValue("id")
	info, err := s.terminals.TakeControl(id, dev.ID, dev.Name)
	if err != nil {
		if errors.Is(err, ErrTerminalNotFound) {
			writeJSONError(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleTerminalWS(w http.ResponseWriter, r *http.Request, dev PairedDevice) {
	if s.terminals == nil {
		writeJSONError(w, http.StatusNotImplemented, "remote terminals unavailable")
		return
	}
	id := r.PathValue("id")
	mt := s.terminals.lookup(id)
	if mt == nil {
		writeJSONError(w, http.StatusNotFound, ErrTerminalNotFound.Error())
		return
	}
	if !strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "websocket") {
		w.Header().Set("Upgrade", "websocket")
		writeJSONError(w, http.StatusUpgradeRequired, "websocket upgrade required")
		return
	}

	wsSrv := websocket.Server{
		Handshake: func(*websocket.Config, *http.Request) error { return nil },
		Handler: func(ws *websocket.Conn) {
			ws.PayloadType = websocket.BinaryFrame
			ws.MaxPayloadBytes = terminalMaxWSPayload
			defer ws.Close()

			sub, history, hello := mt.attach(dev.ID, dev.Name, func() { _ = ws.Close() })
			defer mt.detach(sub)

			// 1. Send hello metadata immediately.
			if frame, err := encodeWSControl(hello); err == nil {
				if err := websocket.Message.Send(ws, frame); err != nil {
					return
				}
			}
			// 2. Replay bounded scrollback so reconnecting clients restore terminal state.
			for _, chunk := range chunkBytes(history, terminalChunkSize) {
				if err := websocket.Message.Send(ws, encodeWSData(chunk)); err != nil {
					return
				}
			}
			// 3. Signal end of replay so client knows live stream begins.
			if frame, err := encodeWSControl(TerminalControlFrame{
				Type:      "replay_done",
				SessionID: mt.id,
			}); err == nil {
				if err := websocket.Message.Send(ws, frame); err != nil {
					return
				}
			}

			done := make(chan struct{})
			// Outbound writer + keepalive pings for reverse proxies and relay tunnels.
			go func() {
				ticker := time.NewTicker(terminalPingInterval)
				defer ticker.Stop()
				for {
					select {
					case <-done:
						return
					case frame := <-sub.send:
						if err := websocket.Message.Send(ws, frame); err != nil {
							_ = ws.Close()
							return
						}
					case <-ticker.C:
						if ping, err := encodeWSControl(TerminalControlFrame{Type: "ping", SessionID: mt.id}); err == nil {
							if err := websocket.Message.Send(ws, ping); err != nil {
								_ = ws.Close()
								return
							}
						}
					}
				}
			}()

			// Inbound reader loop.
			for {
				var msg []byte
				if err := websocket.Message.Receive(ws, &msg); err != nil {
					break
				}
				if len(msg) == 0 {
					continue
				}
				switch msg[0] {
				case wsFrameData:
					if err := mt.writeInput(sub, msg[1:]); errors.Is(err, ErrTerminalNotOwner) {
						info := mt.info()
						if rej, e := encodeWSControl(TerminalControlFrame{
							Type:           "control",
							SessionID:      mt.id,
							Cols:           info.Cols,
							Rows:           info.Rows,
							ControllerID:   info.ControllerID,
							ControllerName: info.ControllerName,
							IsController:   false,
							Viewers:        info.Viewers,
							Running:        info.Running,
							Rejected:       true,
						}); e == nil {
							select {
							case sub.send <- rej:
							default:
							}
						}
					}
				case wsFrameControl:
					var ctrl TerminalControlFrame
					if err := json.Unmarshal(msg[1:], &ctrl); err != nil {
						continue
					}
					switch ctrl.Type {
					case "resize":
						_ = mt.resize(sub, ctrl.Cols, ctrl.Rows, ctrl.Width, ctrl.Height)
					case "take_control":
						mt.takeControl(sub)
					case "ping":
						if pong, e := encodeWSControl(TerminalControlFrame{Type: "pong", SessionID: mt.id}); e == nil {
							select {
							case sub.send <- pong:
							default:
							}
						}
					}
				}
			}
			close(done)
		},
	}
	wsSrv.ServeHTTP(w, r)
}
