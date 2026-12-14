package remote

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"cove/internal/agent"
	"cove/internal/config"
)

// v0.30 helpers own only provider processes. Leave them running until their
// idle timeout, without ever launching one or sending them a new prompt.
func (s *desktopRuns) followLegacy(root string, threads []config.SavedThread) {
	socket := filepath.Join(root, "cove.sock")
	if info, err := os.Lstat(socket); err != nil || info.Mode()&os.ModeSocket == 0 {
		return
	}
	legacy := desktopClientAt(root, "", socket)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, thread := range threads {
		for _, msg := range thread.Messages {
			if msg.BackgroundRun == nil {
				continue
			}
			id := msg.BackgroundRun.ID
			if _, err := os.Stat(s.runPath(id)); err != nil || s.active[id] != nil {
				continue
			}
			ctx, cancel := context.WithCancel(context.Background())
			run := &desktopRun{legacy: legacy, cancel: cancel, changed: make(chan struct{})}
			s.active[id] = run
			s.threads[thread.ID] = id
			threadID := thread.ID
			s.wg.Go(func() { s.followRun(ctx, run, id, threadID, socket) })
		}
	}
}

func (s *desktopRuns) followRun(ctx context.Context, run *desktopRun, id, threadID, socket string) {
	defer run.cancel()
	// One observer per turn survives desktop detach. The old helper remains
	// the sole journal writer. A transient timeout must not interrupt a turn.
	_ = run.legacy.watch(ctx, id, func(ev DesktopEvent) {
		if ev.Agent != nil && ev.Agent.Kind == agent.EventDone {
			return
		}
		run.mu.Lock()
		run.available++
		close(run.changed)
		run.changed = make(chan struct{})
		run.mu.Unlock()
	}, func(ctx context.Context) error {
		err := run.legacy.ping(ctx)
		if err != nil && legacySocketGone(socket, err) {
			return ErrDesktopRunMissing
		}
		return err
	})
	// Release the thread before readers see completion. If the helper
	// disappeared, normal journal replay recovers its last durable frame.
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.active, id)
	if s.threads[threadID] == id {
		delete(s.threads, threadID)
	}
	run.mu.Lock()
	run.finished = true
	close(run.changed)
	run.mu.Unlock()
}

// A missing AF_UNIX endpoint can surface as a Winsock error or dial timeout
// on Windows. A timeout alone is insufficient evidence that the helper exited.
func legacySocketGone(socket string, err error) bool {
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, serviceConnectionRefused) {
		return true
	}
	_, statErr := os.Lstat(socket)
	return errors.Is(statErr, os.ErrNotExist)
}
