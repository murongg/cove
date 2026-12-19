package remote

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"cove/internal/pty"
)

const (
	terminalScrollbackMax = 512 * 1024 // 512 KiB replay buffer for reconnect recovery
	terminalWriteQueueCap = 256
	terminalChunkSize     = 32 * 1024
	maxActiveTerminals    = 32
	exitedTerminalTTL     = 2 * time.Minute
)

var (
	ErrTerminalNotFound = errors.New("terminal session not found")
	ErrTerminalNotOwner = errors.New("not active terminal controller")
	ErrTerminalLimit    = errors.New("maximum concurrent terminal sessions reached")
)

// TerminalInfo describes one persistent host-side PTY session.
type TerminalInfo struct {
	ID             string    `json:"id"`
	ThreadID       string    `json:"thread_id,omitempty"`
	Kind           string    `json:"kind"` // "shell" or "tui"
	Cwd            string    `json:"cwd,omitempty"`
	Cols           int       `json:"cols"`
	Rows           int       `json:"rows"`
	Running        bool      `json:"running"`
	ExitCode       int       `json:"exit_code,omitempty"`
	ControllerID   string    `json:"controller_id,omitempty"`
	ControllerName string    `json:"controller_name,omitempty"`
	Viewers        int       `json:"viewers"`
	CreatedAt      time.Time `json:"created_at"`
}

// TerminalCreateInput configures creating or reattaching to a host PTY session.
type TerminalCreateInput struct {
	ThreadID string `json:"thread_id,omitempty"`
	Kind     string `json:"kind,omitempty"` // "shell" (default) or "tui"
	Cols     int    `json:"cols,omitempty"`
	Rows     int    `json:"rows,omitempty"`
	Reuse    bool   `json:"reuse,omitempty"`
}

// TerminalControlFrame is the JSON payload carried in 0x01 WebSocket control frames.
type TerminalControlFrame struct {
	Type           string `json:"type"`
	SessionID      string `json:"session_id,omitempty"`
	Cols           int    `json:"cols,omitempty"`
	Rows           int    `json:"rows,omitempty"`
	Width          int    `json:"width,omitempty"`
	Height         int    `json:"height,omitempty"`
	ControllerID   string `json:"controller_id,omitempty"`
	ControllerName string `json:"controller_name,omitempty"`
	IsController   bool   `json:"is_controller,omitempty"`
	Viewers        int    `json:"viewers,omitempty"`
	Running        bool   `json:"running,omitempty"`
	ExitCode       int    `json:"exit_code,omitempty"`
	Rejected       bool   `json:"rejected,omitempty"`
	Message        string `json:"message,omitempty"`
}

const (
	wsFrameData    byte = 0x00
	wsFrameControl byte = 0x01
)

func encodeWSData(data []byte) []byte {
	buf := make([]byte, 1+len(data))
	buf[0] = wsFrameData
	copy(buf[1:], data)
	return buf
}

func encodeWSControl(f TerminalControlFrame) ([]byte, error) {
	raw, err := json.Marshal(f)
	if err != nil {
		return nil, err
	}
	buf := make([]byte, 1+len(raw))
	buf[0] = wsFrameControl
	copy(buf[1:], raw)
	return buf, nil
}

type scrollbackRing struct {
	buf  []byte
	max  int
	full bool
	pos  int
}

func newScrollbackRing(maxBytes int) *scrollbackRing {
	if maxBytes <= 0 {
		maxBytes = terminalScrollbackMax
	}
	return &scrollbackRing{max: maxBytes}
}

func (r *scrollbackRing) Write(p []byte) {
	if len(p) == 0 {
		return
	}
	if len(p) >= r.max {
		r.buf = append(r.buf[:0], p[len(p)-r.max:]...)
		r.full = true
		r.pos = 0
		return
	}
	if !r.full {
		if len(r.buf)+len(p) <= r.max {
			r.buf = append(r.buf, p...)
			if len(r.buf) == r.max {
				r.full = true
				r.pos = 0
			}
			return
		}
		// Fill to max, then wrap the remainder.
		rem := r.max - len(r.buf)
		r.buf = append(r.buf, p[:rem]...)
		r.full = true
		r.pos = 0
		p = p[rem:]
	}
	for len(p) > 0 {
		n := copy(r.buf[r.pos:], p)
		r.pos = (r.pos + n) % r.max
		p = p[n:]
	}
}

func (r *scrollbackRing) Bytes() []byte {
	if len(r.buf) == 0 {
		return nil
	}
	if !r.full || r.pos == 0 {
		out := make([]byte, len(r.buf))
		copy(out, r.buf)
		return out
	}
	out := make([]byte, len(r.buf))
	n := copy(out, r.buf[r.pos:])
	copy(out[n:], r.buf[:r.pos])
	return out
}

type terminalSub struct {
	key        string
	deviceID   string
	deviceName string
	send       chan []byte
	kick       func()
	closed     bool
}

type managedTerminal struct {
	mu             sync.Mutex
	id             string
	threadID       string
	kind           string
	cwd            string
	cols           int
	rows           int
	createdAt      time.Time
	exitedAt       time.Time
	running        bool
	exitCode       int
	sess           pty.Session
	scroll         *scrollbackRing
	controllerKey  string
	controllerID   string
	controllerName string
	subs           []*terminalSub
	onExit         func(id, threadID, kind string, exitCode int)
}

func (t *managedTerminal) infoLocked() TerminalInfo {
	return TerminalInfo{
		ID:             t.id,
		ThreadID:       t.threadID,
		Kind:           t.kind,
		Cwd:            t.cwd,
		Cols:           t.cols,
		Rows:           t.rows,
		Running:        t.running,
		ExitCode:       t.exitCode,
		ControllerID:   t.controllerID,
		ControllerName: t.controllerName,
		Viewers:        len(t.subs),
		CreatedAt:      t.createdAt,
	}
}

func (t *managedTerminal) info() TerminalInfo {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.infoLocked()
}

func (t *managedTerminal) runPump() {
	buf := make([]byte, 16*1024)
	for {
		n, err := t.sess.Read(buf)
		if n > 0 {
			chunk := make([]byte, n)
			copy(chunk, buf[:n])
			frame := encodeWSData(chunk)
			t.mu.Lock()
			t.scroll.Write(chunk)
			t.broadcastLocked(frame)
			t.mu.Unlock()
		}
		if err != nil {
			break
		}
	}
	<-t.sess.Exited()
	code := t.sess.ExitCode()
	t.mu.Lock()
	t.running = false
	t.exitCode = code
	t.exitedAt = time.Now().UTC()
	if frame, err := encodeWSControl(TerminalControlFrame{
		Type:      "exit",
		SessionID: t.id,
		Running:   false,
		ExitCode:  code,
	}); err == nil {
		t.broadcastLocked(frame)
	}
	cb := t.onExit
	id, threadID, kind := t.id, t.threadID, t.kind
	t.mu.Unlock()
	if cb != nil {
		cb(id, threadID, kind, code)
	}
}

func (t *managedTerminal) broadcastLocked(frame []byte) {
	for _, sub := range t.subs {
		if sub.closed {
			continue
		}
		select {
		case sub.send <- frame:
		default:
			// Slow consumer: drop oldest frame to keep live terminal latency bounded.
			select {
			case <-sub.send:
			default:
			}
			select {
			case sub.send <- frame:
			default:
			}
		}
	}
}

func (t *managedTerminal) broadcastControlLocked() {
	for _, sub := range t.subs {
		if sub.closed {
			continue
		}
		frame, err := encodeWSControl(TerminalControlFrame{
			Type:           "control",
			SessionID:      t.id,
			Cols:           t.cols,
			Rows:           t.rows,
			ControllerID:   t.controllerID,
			ControllerName: t.controllerName,
			IsController:   sub.key == t.controllerKey,
			Viewers:        len(t.subs),
			Running:        t.running,
			ExitCode:       t.exitCode,
		})
		if err != nil {
			continue
		}
		select {
		case sub.send <- frame:
		default:
		}
	}
}

func (t *managedTerminal) attach(deviceID, deviceName string, kick func()) (*terminalSub, []byte, TerminalControlFrame) {
	t.mu.Lock()
	defer t.mu.Unlock()
	sub := &terminalSub{
		key:        "sub-" + randomTokenHex(6),
		deviceID:   deviceID,
		deviceName: deviceName,
		send:       make(chan []byte, terminalWriteQueueCap),
		kick:       kick,
	}
	t.subs = append(t.subs, sub)
	if t.controllerKey == "" {
		t.controllerKey = sub.key
		t.controllerID = deviceID
		t.controllerName = deviceName
	}
	hello := TerminalControlFrame{
		Type:           "hello",
		SessionID:      t.id,
		Cols:           t.cols,
		Rows:           t.rows,
		ControllerID:   t.controllerID,
		ControllerName: t.controllerName,
		IsController:   sub.key == t.controllerKey,
		Viewers:        len(t.subs),
		Running:        t.running,
		ExitCode:       t.exitCode,
	}
	history := t.scroll.Bytes()
	// Notify existing viewers about updated viewer count / controller.
	for _, other := range t.subs {
		if other == sub || other.closed {
			continue
		}
		if frame, err := encodeWSControl(TerminalControlFrame{
			Type:           "control",
			SessionID:      t.id,
			Cols:           t.cols,
			Rows:           t.rows,
			ControllerID:   t.controllerID,
			ControllerName: t.controllerName,
			IsController:   other.key == t.controllerKey,
			Viewers:        len(t.subs),
			Running:        t.running,
			ExitCode:       t.exitCode,
		}); err == nil {
			select {
			case other.send <- frame:
			default:
			}
		}
	}
	return sub, history, hello
}

func (t *managedTerminal) detach(sub *terminalSub) {
	t.mu.Lock()
	defer t.mu.Unlock()
	sub.closed = true
	for i, s := range t.subs {
		if s == sub {
			t.subs = append(t.subs[:i], t.subs[i+1:]...)
			break
		}
	}
	if t.controllerKey == sub.key {
		if len(t.subs) > 0 {
			next := t.subs[0]
			t.controllerKey = next.key
			t.controllerID = next.deviceID
			t.controllerName = next.deviceName
		} else {
			t.controllerKey = ""
			t.controllerID = ""
			t.controllerName = ""
		}
	}
	t.broadcastControlLocked()
}

func (t *managedTerminal) takeControl(sub *terminalSub) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.controllerKey = sub.key
	t.controllerID = sub.deviceID
	t.controllerName = sub.deviceName
	t.broadcastControlLocked()
}

func (t *managedTerminal) takeControlByDevice(deviceID, deviceName string) TerminalInfo {
	t.mu.Lock()
	defer t.mu.Unlock()
	var matched *terminalSub
	for _, s := range t.subs {
		if s.deviceID == deviceID {
			matched = s
		}
	}
	if matched != nil {
		t.controllerKey = matched.key
		t.controllerID = matched.deviceID
		t.controllerName = matched.deviceName
	} else {
		t.controllerKey = "dev:" + deviceID
		t.controllerID = deviceID
		t.controllerName = deviceName
	}
	t.broadcastControlLocked()
	return t.infoLocked()
}

func (t *managedTerminal) writeInput(sub *terminalSub, data []byte) error {
	t.mu.Lock()
	isOwner := sub.key == t.controllerKey
	running := t.running
	sess := t.sess
	t.mu.Unlock()
	if !isOwner {
		return ErrTerminalNotOwner
	}
	if !running || sess == nil {
		return io.ErrClosedPipe
	}
	_, err := sess.Write(data)
	return err
}

func (t *managedTerminal) resize(sub *terminalSub, cols, rows, width, height int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	t.mu.Lock()
	isOwner := sub.key == t.controllerKey
	running := t.running
	sess := t.sess
	if !isOwner {
		t.mu.Unlock()
		return ErrTerminalNotOwner
	}
	t.cols = cols
	t.rows = rows
	if frame, err := encodeWSControl(TerminalControlFrame{
		Type:      "resized",
		SessionID: t.id,
		Cols:      cols,
		Rows:      rows,
	}); err == nil {
		t.broadcastLocked(frame)
	}
	t.mu.Unlock()
	if !running || sess == nil {
		return nil
	}
	return sess.Resize(cols, rows, width, height)
}

func (t *managedTerminal) close() {
	t.mu.Lock()
	sess := t.sess
	t.running = false
	t.mu.Unlock()
	if sess != nil {
		_ = sess.Close()
		_ = sess.Kill()
	}
}

// TerminalManager owns persistent host-side PTY sessions for remote clients.
type TerminalManager struct {
	mu       sync.RWMutex
	sessions map[string]*managedTerminal

	// Spawn creates a PTY session; defaults to pty.Start. Tests inject a synthetic PTY.
	Spawn func(opts pty.Options) (pty.Session, error)
	// ResolveCommand maps (threadID, kind) to PTY command/cwd/env.
	ResolveCommand func(threadID, kind string) (pty.Options, error)
	// OnExit is notified when a PTY exits (used to trigger TUI transcript sync).
	OnExit func(id, threadID, kind string, exitCode int)
}

// NewTerminalManager creates a host PTY session manager.
func NewTerminalManager() *TerminalManager {
	return &TerminalManager{
		sessions: make(map[string]*managedTerminal),
		Spawn: func(opts pty.Options) (pty.Session, error) {
			return pty.Start(opts)
		},
	}
}

// List returns metadata for all active (and recently exited) terminal sessions.
func (m *TerminalManager) List(threadID string) []TerminalInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]TerminalInfo, 0, len(m.sessions))
	for _, s := range m.sessions {
		if threadID != "" && s.threadID != threadID {
			continue
		}
		out = append(out, s.info())
	}
	return out
}

// Get returns metadata for one terminal session.
func (m *TerminalManager) Get(id string) (TerminalInfo, error) {
	m.mu.RLock()
	s := m.sessions[id]
	m.mu.RUnlock()
	if s == nil {
		return TerminalInfo{}, ErrTerminalNotFound
	}
	return s.info(), nil
}

// Create spawns a new PTY session or reattaches to an existing running one when Reuse is true.
func (m *TerminalManager) Create(in TerminalCreateInput) (TerminalInfo, error) {
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if kind == "" {
		kind = "shell"
	}
	if kind != "shell" && kind != "tui" {
		return TerminalInfo{}, fmt.Errorf("unsupported terminal kind %q", kind)
	}
	cols, rows := in.Cols, in.Rows
	if cols <= 0 {
		cols = 100
	}
	if rows <= 0 {
		rows = 28
	}

	if in.Reuse && in.ThreadID != "" {
		m.mu.RLock()
		for _, s := range m.sessions {
			info := s.info()
			if info.ThreadID == in.ThreadID && info.Kind == kind && info.Running {
				m.mu.RUnlock()
				return info, nil
			}
		}
		m.mu.RUnlock()
	}

	// Prune stale exited sessions with no viewers and enforce max active cap
	// to prevent scrollback memory leaks or PTY exhaustion.
	m.pruneExited()
	m.mu.RLock()
	activeCount := 0
	for _, s := range m.sessions {
		if s.info().Running {
			activeCount++
		}
	}
	m.mu.RUnlock()
	if activeCount >= maxActiveTerminals {
		return TerminalInfo{}, ErrTerminalLimit
	}

	var opts pty.Options
	if m.ResolveCommand != nil {
		var err error
		opts, err = m.ResolveCommand(in.ThreadID, kind)
		if err != nil {
			return TerminalInfo{}, err
		}
	}
	if opts.Dir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			opts.Dir = home
		}
	}
	if opts.Cols <= 0 {
		opts.Cols = cols
	}
	if opts.Rows <= 0 {
		opts.Rows = rows
	}
	if len(opts.Env) == 0 {
		opts.Env = pty.DefaultEnv(nil)
	}

	spawn := m.Spawn
	if spawn == nil {
		spawn = func(o pty.Options) (pty.Session, error) { return pty.Start(o) }
	}
	sess, err := spawn(opts)
	if err != nil {
		return TerminalInfo{}, err
	}

	mt := &managedTerminal{
		id:        "term-" + randomTokenHex(6),
		threadID:  in.ThreadID,
		kind:      kind,
		cwd:       opts.Dir,
		cols:      opts.Cols,
		rows:      opts.Rows,
		createdAt: time.Now().UTC(),
		running:   true,
		sess:      sess,
		scroll:    newScrollbackRing(terminalScrollbackMax),
		onExit:    m.OnExit,
	}

	m.mu.Lock()
	m.sessions[mt.id] = mt
	m.mu.Unlock()

	go mt.runPump()
	return mt.info(), nil
}

// TakeControl transfers active keyboard/resize control of session id to deviceID.
func (m *TerminalManager) TakeControl(id, deviceID, deviceName string) (TerminalInfo, error) {
	m.mu.RLock()
	s := m.sessions[id]
	m.mu.RUnlock()
	if s == nil {
		return TerminalInfo{}, ErrTerminalNotFound
	}
	return s.takeControlByDevice(deviceID, deviceName), nil
}

// Close terminates and removes a terminal session.
func (m *TerminalManager) Close(id string) error {
	m.mu.Lock()
	s := m.sessions[id]
	delete(m.sessions, id)
	m.mu.Unlock()
	if s == nil {
		return ErrTerminalNotFound
	}
	s.close()
	return nil
}

// CloseThread closes all terminal sessions belonging to threadID.
func (m *TerminalManager) CloseThread(threadID string) {
	if threadID == "" {
		return
	}
	m.mu.Lock()
	var victims []*managedTerminal
	for id, s := range m.sessions {
		if s.threadID == threadID {
			victims = append(victims, s)
			delete(m.sessions, id)
		}
	}
	m.mu.Unlock()
	for _, s := range victims {
		s.close()
	}
}

// CloseAll terminates every running terminal session (called on host shutdown).
func (m *TerminalManager) CloseAll() {
	m.mu.Lock()
	victims := make([]*managedTerminal, 0, len(m.sessions))
	for id, s := range m.sessions {
		victims = append(victims, s)
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	for _, s := range victims {
		s.close()
	}
}

// KickDevice immediately disconnects all active terminal WebSocket subscribers
// belonging to deviceID (called on device revocation or terminal scope removal).
func (m *TerminalManager) KickDevice(deviceID string) {
	if deviceID == "" {
		return
	}
	m.mu.RLock()
	sessions := make([]*managedTerminal, 0, len(m.sessions))
	for _, s := range m.sessions {
		sessions = append(sessions, s)
	}
	m.mu.RUnlock()

	for _, s := range sessions {
		var kicks []func()
		s.mu.Lock()
		for _, sub := range s.subs {
			if sub.deviceID == deviceID && sub.kick != nil {
				kicks = append(kicks, sub.kick)
			}
		}
		s.mu.Unlock()
		for _, fn := range kicks {
			fn()
		}
	}
}

func (m *TerminalManager) pruneExited() {
	now := time.Now().UTC()
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, s := range m.sessions {
		s.mu.Lock()
		stale := !s.running && len(s.subs) == 0 && !s.exitedAt.IsZero() && now.Sub(s.exitedAt) > exitedTerminalTTL
		s.mu.Unlock()
		if stale {
			delete(m.sessions, id)
		}
	}
}

func (m *TerminalManager) lookup(id string) *managedTerminal {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.sessions[id]
}

// chunkBytes splits b into slices of at most maxChunk bytes for WebSocket framing.
func chunkBytes(b []byte, maxChunk int) [][]byte {
	if len(b) == 0 {
		return nil
	}
	if maxChunk <= 0 {
		maxChunk = terminalChunkSize
	}
	var out [][]byte
	for len(b) > 0 {
		n := min(len(b), maxChunk)
		out = append(out, bytes.Clone(b[:n]))
		b = b[n:]
	}
	return out
}
