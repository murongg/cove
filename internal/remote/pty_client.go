package remote

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/websocket"
)

// TerminalControlState describes the live control & connection state of a
// RemoteTerminalConn attached to a host PTY session.
type TerminalControlState struct {
	SessionID      string
	Connected      bool
	Reconnecting   bool
	Running        bool
	ExitCode       int
	Cols           int
	Rows           int
	ControllerID   string
	ControllerName string
	IsController   bool
	Viewers        int
	Error          string
}

// RemoteTerminalConn implements io.ReadWriteCloser plus Resize and ResizePixels
// so it plugs directly into MyGo's plugins/terminal.Options.Conn. It handles
// automatic WebSocket reconnect and host scrollback replay seamlessly.
type RemoteTerminalConn struct {
	host      Host
	sessionID string

	ctx    context.Context
	cancel context.CancelFunc

	pr *io.PipeReader
	pw *io.PipeWriter

	mu            sync.Mutex
	writeMu       sync.Mutex
	ws            *websocket.Conn
	state         TerminalControlState
	lastCols      int
	lastRows      int
	lastW         int
	lastH         int
	closed        bool
	onStateChange func(TerminalControlState)
}

// DialTerminal attaches to an existing host PTY session over WebSocket and
// returns a RemoteTerminalConn ready for terminal.Options.Conn.
func (h Host) DialTerminal(ctx context.Context, sessionID string, onStateChange func(TerminalControlState)) (*RemoteTerminalConn, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, errors.New("terminal session id required")
	}
	connCtx, cancel := context.WithCancel(ctx)
	pr, pw := io.Pipe()
	rc := &RemoteTerminalConn{
		host:          h,
		sessionID:     sessionID,
		ctx:           connCtx,
		cancel:        cancel,
		pr:            pr,
		pw:            pw,
		onStateChange: onStateChange,
		state: TerminalControlState{
			SessionID: sessionID,
			Running:   true,
		},
	}
	ws, err := rc.dialOnce(connCtx)
	if err != nil {
		cancel()
		_ = pr.Close()
		_ = pw.Close()
		return nil, err
	}
	rc.mu.Lock()
	rc.ws = ws
	rc.state.Connected = true
	rc.mu.Unlock()
	go rc.loop(ws)
	return rc, nil
}

func (rc *RemoteTerminalConn) wsURL() (string, error) {
	u, err := url.Parse(rc.host.URL)
	if err != nil {
		return "", err
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		u.Scheme = "wss"
	default:
		u.Scheme = "ws"
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/api/v1/terminals/" + url.PathEscape(rc.sessionID) + "/ws"
	return u.String(), nil
}

func (rc *RemoteTerminalConn) dialOnce(ctx context.Context) (*websocket.Conn, error) {
	wsURL, err := rc.wsURL()
	if err != nil {
		return nil, err
	}
	origin := rc.host.URL
	if origin == "" {
		origin = "http://localhost"
	}
	cfg, err := websocket.NewConfig(wsURL, origin)
	if err != nil {
		return nil, err
	}
	if rc.host.Token != "" {
		cfg.Header = http.Header{"Authorization": {"Bearer " + rc.host.Token}}
	}
	type dialRes struct {
		ws  *websocket.Conn
		err error
	}
	ch := make(chan dialRes, 1)
	go func() {
		ws, dErr := websocket.DialConfig(cfg)
		ch <- dialRes{ws: ws, err: dErr}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-ch:
		if r.err != nil {
			return nil, r.err
		}
		r.ws.PayloadType = websocket.BinaryFrame
		return r.ws, nil
	}
}

func (rc *RemoteTerminalConn) emitStateLocked() {
	st := rc.state
	cb := rc.onStateChange
	if cb != nil {
		go cb(st)
	}
}

func (rc *RemoteTerminalConn) State() TerminalControlState {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return rc.state
}

func (rc *RemoteTerminalConn) loop(initial *websocket.Conn) {
	defer rc.pw.Close()
	ws := initial
	first := true
	delay := time.Second

	for rc.ctx.Err() == nil {
		if ws == nil {
			rc.mu.Lock()
			rc.state.Connected = false
			rc.state.Reconnecting = true
			rc.emitStateLocked()
			rc.mu.Unlock()

			select {
			case <-rc.ctx.Done():
				return
			case <-time.After(delay):
			}
			var err error
			ws, err = rc.dialOnce(rc.ctx)
			if err != nil {
				rc.mu.Lock()
				rc.state.Error = err.Error()
				rc.emitStateLocked()
				rc.mu.Unlock()
				delay = min(10*time.Second, delay*2)
				continue
			}
			delay = time.Second
			rc.mu.Lock()
			rc.ws = ws
			rc.state.Connected = true
			rc.state.Reconnecting = false
			rc.state.Error = ""
			cols, rows, w, h := rc.lastCols, rc.lastRows, rc.lastW, rc.lastH
			rc.emitStateLocked()
			rc.mu.Unlock()
			// Reset local screen before server scrollback replay so reconnected
			// terminal doesn't duplicate lines.
			if !first {
				_, _ = rc.pw.Write([]byte("\x1b[2J\x1b[H"))
			}
			if cols > 0 && rows > 0 {
				_ = rc.sendControl(ws, TerminalControlFrame{Type: "resize", Cols: cols, Rows: rows, Width: w, Height: h})
			}
		}
		first = false

		exited := rc.readConn(ws)
		_ = ws.Close()
		rc.mu.Lock()
		if rc.ws == ws {
			rc.ws = nil
		}
		closed := rc.closed
		rc.mu.Unlock()
		ws = nil
		if closed || exited || rc.ctx.Err() != nil {
			return
		}
	}
}

func (rc *RemoteTerminalConn) readConn(ws *websocket.Conn) (exited bool) {
	for {
		var msg []byte
		if err := websocket.Message.Receive(ws, &msg); err != nil {
			return false
		}
		if len(msg) == 0 {
			continue
		}
		switch msg[0] {
		case wsFrameData:
			if len(msg) > 1 {
				if _, err := rc.pw.Write(msg[1:]); err != nil {
					return true
				}
			}
		case wsFrameControl:
			var ctrl TerminalControlFrame
			if err := json.Unmarshal(msg[1:], &ctrl); err != nil {
				continue
			}
			switch ctrl.Type {
			case "hello", "control":
				rc.mu.Lock()
				rc.state.Connected = true
				rc.state.Reconnecting = false
				rc.state.Cols = ctrl.Cols
				rc.state.Rows = ctrl.Rows
				rc.state.ControllerID = ctrl.ControllerID
				rc.state.ControllerName = ctrl.ControllerName
				rc.state.IsController = ctrl.IsController
				rc.state.Viewers = ctrl.Viewers
				rc.state.Running = ctrl.Running
				rc.state.ExitCode = ctrl.ExitCode
				rc.emitStateLocked()
				rc.mu.Unlock()
			case "resized":
				rc.mu.Lock()
				rc.state.Cols = ctrl.Cols
				rc.state.Rows = ctrl.Rows
				rc.emitStateLocked()
				rc.mu.Unlock()
			case "exit":
				rc.mu.Lock()
				rc.state.Running = false
				rc.state.ExitCode = ctrl.ExitCode
				rc.emitStateLocked()
				rc.mu.Unlock()
				return true
			case "ping":
				_ = rc.sendControl(ws, TerminalControlFrame{Type: "pong", SessionID: rc.sessionID})
			}
		}
	}
}

func (rc *RemoteTerminalConn) sendFrame(ws *websocket.Conn, frame []byte) error {
	if ws == nil {
		return io.ErrClosedPipe
	}
	// Serialize all WebSocket sends across Write, Resize, TakeControl, and pong
	// goroutines because x/net/websocket.Conn is not safe for concurrent writes.
	rc.writeMu.Lock()
	defer rc.writeMu.Unlock()
	return websocket.Message.Send(ws, frame)
}

func (rc *RemoteTerminalConn) sendControl(ws *websocket.Conn, f TerminalControlFrame) error {
	if ws == nil {
		return io.ErrClosedPipe
	}
	frame, err := encodeWSControl(f)
	if err != nil {
		return err
	}
	return rc.sendFrame(ws, frame)
}

// Read implements io.Reader for MyGo's plugins/terminal.
func (rc *RemoteTerminalConn) Read(p []byte) (int, error) {
	return rc.pr.Read(p)
}

// Write forwards user keystrokes to the remote PTY when connected.
func (rc *RemoteTerminalConn) Write(p []byte) (int, error) {
	rc.mu.Lock()
	ws := rc.ws
	closed := rc.closed
	rc.mu.Unlock()
	if closed {
		return 0, io.ErrClosedPipe
	}
	if ws == nil {
		return len(p), nil
	}
	if err := rc.sendFrame(ws, encodeWSData(p)); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Resize informs the host PTY of the new terminal grid dimensions.
func (rc *RemoteTerminalConn) Resize(cols, rows int) error {
	return rc.ResizePixels(cols, rows, 0, 0)
}

// ResizePixels informs the host PTY of grid dimensions plus pixel cell size.
func (rc *RemoteTerminalConn) ResizePixels(cols, rows, cellWidth, cellHeight int) error {
	rc.mu.Lock()
	rc.lastCols, rc.lastRows = cols, rows
	rc.lastW, rc.lastH = cols*cellWidth, rows*cellHeight
	ws := rc.ws
	rc.mu.Unlock()
	if ws == nil {
		return nil
	}
	return rc.sendControl(ws, TerminalControlFrame{
		Type:      "resize",
		SessionID: rc.sessionID,
		Cols:      cols,
		Rows:      rows,
		Width:     cols * cellWidth,
		Height:    rows * cellHeight,
	})
}

// TakeControl claims active keyboard and resize control over the remote PTY.
func (rc *RemoteTerminalConn) TakeControl() error {
	rc.mu.Lock()
	ws := rc.ws
	rc.mu.Unlock()
	if ws == nil {
		return io.ErrClosedPipe
	}
	return rc.sendControl(ws, TerminalControlFrame{
		Type:      "take_control",
		SessionID: rc.sessionID,
	})
}

// Close detaches this client from the remote PTY (the host session stays alive
// unless explicitly deleted via Host.CloseTerminal).
func (rc *RemoteTerminalConn) Close() error {
	rc.mu.Lock()
	rc.closed = true
	ws := rc.ws
	rc.ws = nil
	rc.mu.Unlock()
	rc.cancel()
	if ws != nil {
		_ = ws.Close()
	}
	_ = rc.pr.Close()
	_ = rc.pw.Close()
	return nil
}
