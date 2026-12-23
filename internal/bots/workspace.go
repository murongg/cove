package bots

import (
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"cove/internal/process"
)

// WorkspaceDir keeps a pre-existing serve-only workspace accessible on upgrade.
// An empty background directory containing only the scheduler lease is not a store.
func WorkspaceDir(prefsPath string) string {
	if dir := strings.TrimSpace(os.Getenv("COVE_BOTS_DIR")); dir != "" {
		return dir
	}
	base := filepath.Dir(prefsPath)
	dir := filepath.Join(base, "bots")
	legacy := filepath.Join(base, "background", "bots")
	if _, err := os.Stat(filepath.Join(legacy, registryFileName)); err == nil {
		if _, err := os.Stat(filepath.Join(dir, registryFileName)); errors.Is(err, os.ErrNotExist) {
			return legacy
		}
		log.Printf("bots: using %s, leaving separate legacy store at %s untouched", dir, legacy)
	}
	return dir
}

// The lock also holds a revision so a local edit never saves a stale snapshot.
// Keep the file inode stable and hold the lock through the last sidecar write.
func (m *Manager) lockWorkspace() (*os.File, string, error) {
	flags := os.O_CREATE | os.O_RDWR
	if m.readOnlyRoot {
		flags = os.O_RDONLY
	}
	f, err := os.OpenFile(filepath.Join(m.store.Root(), ".workspace.lock"), flags, 0600)
	if err != nil {
		return nil, "", err
	}
	if err = process.Lock(f); err != nil {
		f.Close()
		return nil, "", err
	}
	var buf [12]byte
	n, err := f.ReadAt(buf[:], 0)
	if err != nil && err != io.EOF {
		f.Close()
		return nil, "", err
	}
	return f, string(buf[:n]), nil
}

func (m *Manager) beginEdit(sidecarBots ...string) error {
	m.mu.Lock()
	f, rev, err := m.lockWorkspace()
	if err != nil {
		m.mu.Unlock()
		return err
	}
	m.editLock = f
	if rev != m.revision {
		if err = m.reloadLocked(); err != nil {
			m.endEdit()
			return err
		}
		m.reconcilePending = true
	}
	// Sandboxed writers share the lock but cannot bump its revision. Read the
	// affected files under that same lock before a full save or sidecar edit.
	for _, id := range sidecarBots {
		if b := m.findBotLocked(id); b != nil {
			changed, connChanged, err := m.store.refreshSidecars(b)
			// Failed or no-op edits can return without notifying subscribers.
			m.sidecarsPending = m.sidecarsPending || changed
			if connChanged {
				m.reconcilePending = true
			}
			if err != nil {
				m.endEdit()
				return err
			}
		}
	}
	m.revision = rev
	if err := m.invalidateWorkspace(f, rev); err != nil {
		m.endEdit()
		return err
	}
	return nil
}

// Invalidate before writing so even a partially failed edit is observed.
// A targeted goal update must not mark other, unseen changes as loaded.
func (m *Manager) invalidateWorkspace(f *os.File, rev string) error {
	if m.readOnlyRoot {
		return nil
	}
	next := newID()
	if _, err := f.WriteAt([]byte(next), 0); err != nil {
		return err
	}
	if m.revision == rev {
		m.revision = next
	}
	return nil
}

func (m *Manager) endEdit() {
	if m.editLock != nil {
		m.editLock.Close()
		m.editLock = nil
	}
	m.mu.Unlock()
}

// SyncWorkspace publishes peer changes without discarding local streaming text.
func (m *Manager) SyncWorkspace() bool {
	m.mu.Lock()
	f, rev, err := m.lockWorkspace()
	changed := false
	if err == nil {
		if rev != m.revision {
			err = m.reloadLocked()
			if err == nil {
				m.revision = rev
				changed = true
			}
		}
		f.Close()
	}
	reconcile := changed || m.reconcilePending
	changed = reconcile || m.sidecarsPending
	m.reconcilePending = false
	deliveries := m.deliveries
	m.deliveries = nil
	m.mu.Unlock()
	for _, d := range deliveries {
		m.notifyDelivery(d.bot, d.chat, d.bot.Name, d.body)
	}
	if err != nil {
		log.Printf("sync bots workspace: %v", err)
	}
	if reconcile {
		m.reconcileConnectors()
	}
	if changed {
		m.notifyChange()
	}
	return changed
}

func (m *Manager) trackLocalStreamLocked(msgID string, streaming bool) {
	if msgID == "" {
		return
	}
	if streaming {
		if m.localStreams == nil {
			m.localStreams = make(map[string]struct{})
		}
		m.localStreams[msgID] = struct{}{}
	} else {
		delete(m.localStreams, msgID)
	}
}

func (m *Manager) restoreStreams(loaded []*Bot, groups []BotGroup) {
	if len(m.localStreams) == 0 {
		return
	}
	streams := map[string]BotMessage{}
	collect := func(msgs []BotMessage) {
		for _, msg := range msgs {
			// Only restore streams owned by this Manager instance so peer reloads
			// never overwrite updates persisted by another process.
			if msg.Streaming {
				if _, owned := m.localStreams[msg.ID]; owned {
					streams[msg.ID] = msg
				}
			}
		}
	}
	restore := func(msgs []BotMessage) {
		for i := range msgs {
			if msg, ok := streams[msgs[i].ID]; ok {
				msgs[i] = msg
			}
		}
	}
	for _, b := range m.bots {
		for _, c := range b.Chats {
			collect(c.Messages)
		}
		for _, w := range b.Workers {
			collect(w.Messages)
		}
	}
	for _, g := range m.groups {
		collect(g.Messages)
	}
	if len(streams) == 0 {
		return
	}
	for _, b := range loaded {
		for _, c := range b.Chats {
			restore(c.Messages)
		}
		for _, w := range b.Workers {
			restore(w.Messages)
		}
	}
	for _, g := range groups {
		restore(g.Messages)
	}
}

// Revision changes only for persistent edits, not each streaming token.
func (m *Manager) Revision() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.revision
}

// ChangeToken combines workspace revision and goal-sidecar edits so attached
// desktop observers wake the resident daemon after goal changes without pulsing
// on every unpersisted streaming token.
func (m *Manager) ChangeToken() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.revision + ":" + strconv.FormatUint(m.goalChangeSeq, 10)
}

type delivery struct {
	bot        *Bot
	chat, body string
}

// A resident turn can arrive in two writes: an empty placeholder and a final reply.
func (m *Manager) collectDeliveries(loaded []*Bot) {
	if m.onDelivery == nil {
		return
	}
	known := map[string]bool{}
	for _, b := range m.bots {
		for _, c := range b.Chats {
			for _, msg := range c.Messages {
				if msg.Text != "" {
					known[msg.ID] = true
				}
			}
		}
	}
	for _, b := range loaded {
		for _, c := range b.Chats {
			for _, msg := range c.Messages {
				if known[msg.ID] || msg.Streaming || msg.Text == "" {
					continue
				}
				prefix, _, _ := strings.Cut(msg.ID, "-")
				background := prefix == "auto" || prefix == "goal" || prefix == "rep" || prefix == "look"
				if msg.Kind == "blocked" || msg.Kind == "assistant" && background {
					m.deliveries = append(m.deliveries, delivery{b, c.ID, msg.Text})
				}
			}
		}
	}
}
