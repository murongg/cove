package coveui

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

func installSyntheticTerminalHooks(app *App, mountCount, closeCount *atomic.Int32) {
	app.renderTerminalView = func(term *terminal.Terminal) ui.Element {
		if mountCount != nil {
			mountCount.Add(1)
		}
		return ui.Text("synthetic-live-terminal")
	}
	app.closeTerminalFunc = func(term *terminal.Terminal) {
		if closeCount != nil {
			closeCount.Add(1)
		}
	}
}

func TestTerminalTrayAsyncOpenTransitionsToLiveTerminal(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{name: "light", dark: false},
		{name: "dark", dark: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, tester := newHeadlessApp(tc.dark, "en")
			defer app.Close()

			var mounts, closes atomic.Int32
			installSyntheticTerminalHooks(app, &mounts, &closes)

			th := app.activeThread()
			if th == nil {
				t.Fatal("expected active thread")
			}

			started := make(chan struct{})
			release := make(chan struct{})
			releaseOnce := sync.OnceFunc(func() { close(release) })
			defer releaseOnce()
			var opens atomic.Int32
			app.openTerminal = func(dir string, env []string) (*terminal.Terminal, error) {
				opens.Add(1)
				close(started)
				<-release
				return &terminal.Terminal{}, nil
			}

			if err := tester.Click("Terminal"); err != nil {
				t.Fatalf("click Terminal: %v", err)
			}
			<-started
			tester.Frame()

			if !app.activeTab().ShowTray {
				t.Fatal("expected ShowTray true after clicking Terminal")
			}
			if !th.termOpening {
				t.Fatal("expected th.termOpening true while async PTY open is in flight")
			}
			if !tester.HasText("Starting terminal…") {
				t.Fatal("expected opening indicator while PTY is starting")
			}
			if img := tester.Image(); img == nil || img.Bounds().Dx() != 1320 || img.Bounds().Dy() != 840 {
				t.Fatalf("unexpected opening frame bounds: %v", img)
			} else if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "cove-tray-opening-"+tc.name+".png"), img)
			}
			if _, ok := tester.Find("Run a shell command in this worktree (Enter to send)…"); ok {
				t.Fatal("fallback command input should not flash while PTY is starting")
			}

			// Complete PTY opening after the tray has already rendered.
			releaseOnce()
			frameUntil(t, tester, "live terminal ready", func() bool {
				return !th.termOpening && th.Term != nil
			})
			tester.Frame()

			if opens.Load() != 1 {
				t.Fatalf("expected 1 openTerminal call, got %d", opens.Load())
			}
			if !tester.HasText("synthetic-live-terminal") {
				t.Fatal("expected tray to switch automatically to live terminal view")
			}
			if mounts.Load() != 1 {
				t.Fatalf("expected live terminal view to mount once, got %d", mounts.Load())
			}
			if tester.HasText("Starting terminal…") {
				t.Fatal("opening indicator should disappear once live terminal is mounted")
			}
			if _, ok := tester.Find("Run a shell command in this worktree (Enter to send)…"); ok {
				t.Fatal("tray remained on fallback view after PTY became ready")
			}
			if th.TermErr != "" {
				t.Fatalf("expected empty TermErr, got %q", th.TermErr)
			}

			// Unrelated chatRev / terminalRev bumps (e.g. streaming chat or logs)
			// must not tear down and recreate the mounted terminal view.
			app.markChat()
			app.bumpTerminalRev(th)
			app.Sync()
			tester.Frame()
			if mounts.Load() != 1 {
				t.Fatalf("unrelated chat/terminal updates remounted live terminal view (mounts=%d)", mounts.Load())
			}
			if !tester.HasText("synthetic-live-terminal") {
				t.Fatal("unrelated chat update disrupted live terminal view")
			}
		})
	}
}

func TestTerminalTrayFailureShowsErrorAndRetryRecovers(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{name: "light", dark: false},
		{name: "dark", dark: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, tester := newHeadlessApp(tc.dark, "en")
			defer app.Close()

			var mounts, closes atomic.Int32
			installSyntheticTerminalHooks(app, &mounts, &closes)

			th := app.activeThread()
			if th == nil {
				t.Fatal("expected active thread")
			}

			var mu sync.Mutex
			attempt := 0
			retryGate := make(chan struct{})
			retryGateOnce := sync.OnceFunc(func() { close(retryGate) })
			defer retryGateOnce()
			retryStarted := make(chan struct{})

			app.openTerminal = func(dir string, env []string) (*terminal.Terminal, error) {
				mu.Lock()
				attempt++
				cur := attempt
				mu.Unlock()
				if cur == 1 {
					return nil, errors.New("mock pty spawn failed")
				}
				close(retryStarted)
				<-retryGate
				return &terminal.Terminal{}, nil
			}

			if err := tester.Click("Terminal"); err != nil {
				t.Fatalf("click Terminal: %v", err)
			}
			frameUntil(t, tester, "terminal open error", func() bool {
				return !th.termOpening && th.TermErr != ""
			})
			tester.Frame()

			errRect, ok := tester.Find("✕ mock pty spawn failed")
			if !ok {
				t.Fatal("expected tray to display TermErr inline")
			}
			retryRect, ok := tester.Find("Retry terminal")
			if !ok || retryRect.W <= 0 || retryRect.H <= 0 {
				t.Fatal("expected tray to display Retry button on PTY failure")
			}
			if errRect.X+errRect.W > retryRect.X {
				t.Fatalf("error text %+v overlaps Retry button %+v", errRect, retryRect)
			}
			// Fallback shell input should still be available below the error banner.
			inputRect, ok := tester.Find("Run a shell command in this worktree (Enter to send)…")
			if !ok || inputRect.H <= 0 || inputRect.Y <= retryRect.Y {
				t.Fatalf("expected fallback command input below error banner, got input=%+v retry=%+v", inputRect, retryRect)
			}
			if img := tester.Image(); img == nil || img.Bounds().Dx() != 1320 || img.Bounds().Dy() != 840 {
				t.Fatalf("unexpected error frame bounds: %v", img)
			} else if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "cove-tray-error-"+tc.name+".png"), img)
			}

			// Click Retry and verify opening -> ready transition without toggling the tray.
			if err := tester.Click("Retry terminal"); err != nil {
				t.Fatalf("click Retry terminal: %v", err)
			}
			<-retryStarted
			tester.Frame()

			if !th.termOpening || th.TermErr != "" {
				t.Fatalf("expected retry to clear TermErr and enter opening state, got opening=%v err=%q", th.termOpening, th.TermErr)
			}
			if !tester.HasText("Starting terminal…") {
				t.Fatal("expected opening indicator during Retry")
			}

			retryGateOnce()
			frameUntil(t, tester, "retry terminal ready", func() bool {
				return !th.termOpening && th.Term != nil
			})
			tester.Frame()

			if !tester.HasText("synthetic-live-terminal") || mounts.Load() != 1 {
				t.Fatalf("expected live terminal view after Retry succeeds (mounts=%d)", mounts.Load())
			}
			if tester.HasText("✕ mock pty spawn failed") {
				t.Fatal("expected error banner to disappear after Retry succeeds")
			}
			if _, ok := tester.Find("Retry terminal"); ok {
				t.Fatal("expected Retry button to disappear after Retry succeeds")
			}
			if _, ok := tester.Find("Run a shell command in this worktree (Enter to send)…"); ok {
				t.Fatal("expected fallback view to switch to live terminal after Retry succeeds")
			}
		})
	}
}

func TestTerminalTrayHeadlessFallbackHasNoSpinnerOrRetry(t *testing.T) {
	app, tester := newHeadlessApp(false, "en")
	defer app.Close()

	if err := tester.Click("Terminal"); err != nil {
		t.Fatalf("click Terminal: %v", err)
	}
	tester.Frame()

	if !app.activeTab().ShowTray {
		t.Fatal("expected ShowTray true")
	}
	if tester.HasText("Starting terminal…") {
		t.Fatal("headless fallback must not show opening spinner when live terminal is disabled")
	}
	if _, ok := tester.Find("Retry terminal"); ok {
		t.Fatal("headless fallback must not show Retry button when live terminal is disabled")
	}
	if _, ok := tester.Find("Run a shell command in this worktree (Enter to send)…"); !ok {
		t.Fatal("expected fallback shell input when live terminal is disabled")
	}
}

func TestTerminalTrayIgnoresStaleOpenAfterWorktreeMove(t *testing.T) {
	app, tester := newHeadlessApp(false, "en")
	defer app.Close()

	var mounts, closes atomic.Int32
	installSyntheticTerminalHooks(app, &mounts, &closes)

	th := app.activeThread()
	if th == nil {
		t.Fatal("expected active thread")
	}

	started := make(chan struct{})
	release := make(chan struct{})
	releaseOnce := sync.OnceFunc(func() { close(release) })
	defer releaseOnce()
	app.openTerminal = func(dir string, env []string) (*terminal.Terminal, error) {
		close(started)
		<-release
		return &terminal.Terminal{}, nil
	}

	if err := tester.Click("Terminal"); err != nil {
		t.Fatalf("click Terminal: %v", err)
	}
	<-started

	// Simulate the thread moving to another worktree while the PTY was still opening.
	th.WorktreePath = "/tmp/other-worktree"
	releaseOnce()
	frameUntil(t, tester, "stale open settled", func() bool {
		return !th.termOpening
	})
	tester.Frame()

	if th.Term != nil {
		t.Fatal("stale PTY opened for previous worktree must not attach to moved thread")
	}
	if closes.Load() != 1 {
		t.Fatalf("expected stale PTY to be closed once, got %d", closes.Load())
	}
	if mounts.Load() != 0 {
		t.Fatalf("expected stale PTY never to mount, got %d", mounts.Load())
	}
}
