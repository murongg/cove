package coveui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"cove/internal/agent"
	"cove/internal/bots"
)

type blockingWorkerRunner struct {
	started   atomic.Bool
	cancelled atomic.Bool
}

func (r *blockingWorkerRunner) Start(ctx context.Context, _ agent.RunRequest, _ func(agent.Event)) (*agent.RunHandle, error) {
	r.started.Store(true)
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-runCtx.Done()
		r.cancelled.Store(true)
	}()
	return agent.NewRunHandle(cancel, done), nil
}

func TestBotsWorkerMissingStatusAndRemoveFlow(t *testing.T) {
	for _, theme := range []struct {
		name string
		dark bool
	}{
		{"light", false},
		{"dark", true},
	} {
		t.Run(theme.name, func(t *testing.T) {
			a, tt := newHeadlessApp(theme.dark, "en")
			defer a.Close()

			storeDir := t.TempDir()
			mgr, err := bots.NewManager(storeDir, bots.NewMemorySecretStore())
			if err != nil {
				t.Fatalf("NewManager: %v", err)
			}
			a.InitBotsManager(mgr)

			bot, err := mgr.CreateBot(bots.CreateBotInput{
				Name:      "Cleanup Bot",
				Provider:  "claude",
				OwnerName: "Owner",
			})
			if err != nil {
				t.Fatalf("CreateBot: %v", err)
			}
			chatID := bot.Chats[0].ID

			wtStale := filepath.Join(t.TempDir(), "wt-stale")
			if err := os.MkdirAll(wtStale, 0o755); err != nil {
				t.Fatal(err)
			}
			wtAlive := t.TempDir()

			wkStale, err := mgr.RegisterWorker(bot.ID, bots.BotWorker{
				ChatID:       chatID,
				RepoName:     "demo-repo",
				Branch:       "bot/stale-wt",
				WorktreePath: wtStale,
				Title:        "Fix stale endpoint",
				AgentLabel:   "claude",
				Status:       "waiting",
			})
			if err != nil {
				t.Fatalf("RegisterWorker stale: %v", err)
			}
			wkAlive, err := mgr.RegisterWorker(bot.ID, bots.BotWorker{
				ChatID:       chatID,
				RepoName:     "demo-repo",
				Branch:       "bot/alive-wt",
				WorktreePath: wtAlive,
				Title:        "Active refactor",
				AgentLabel:   "claude",
				Status:       "ready",
			})
			if err != nil {
				t.Fatalf("RegisterWorker alive: %v", err)
			}

			// Simulate the worktree directory disappearing on disk externally.
			if err := os.RemoveAll(wtStale); err != nil {
				t.Fatal(err)
			}

			a.openBotWorker(bot.ID, wkStale.ID)
			a.bots.inspectorOpen = true
			a.bots.inspectorTab.Set(botInspDiff)

			// Background reconciliation triggered by openBotWorker / Bots page should
			// update status from "waiting" to "missing" off the UI thread.
			frameUntil(t, tt, "missing worktree reconciled", func() bool {
				cur := mgr.BotByID(bot.ID)
				if cur == nil {
					return false
				}
				for _, w := range cur.Workers {
					if w.ID == wkStale.ID {
						return w.Status == bots.WorkerStatusMissing
					}
				}
				return false
			})
			tt.Frame()

			texts := strings.Join(tt.Texts(), "\n")
			if !strings.Contains(texts, a.t("bots.workerStatus.missing")) {
				t.Fatalf("expected worker status pill %q in UI, got:\n%s", a.t("bots.workerStatus.missing"), texts)
			}
			if !strings.Contains(texts, a.t("bots.workerMissingShort")) {
				t.Fatalf("expected sidebar missing badge %q in UI, got:\n%s", a.t("bots.workerMissingShort"), texts)
			}
			if !strings.Contains(texts, a.t("bots.workerMissingDiff")) {
				t.Fatalf("expected diff inspector missing hint %q in UI, got:\n%s", a.t("bots.workerMissingDiff"), texts)
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "bots-worker-missing-"+theme.name+".png"), tt.Image())
			}

			// Click "Remove worker" from the worker stage; active selection should fall back to wkAlive.
			if err := tt.Click(a.t("bots.removeWorker")); err != nil {
				t.Fatalf("click remove worker: %v", err)
			}
			tt.Frame()

			cur := mgr.BotByID(bot.ID)
			if len(cur.Workers) != 1 || cur.Workers[0].ID != wkAlive.ID {
				t.Fatalf("expected only alive worker remaining, got %+v", cur.Workers)
			}
			if a.bots.viewKind != botViewWorker || a.bots.activeWkID != wkAlive.ID {
				t.Fatalf("expected selection to fall back to wkAlive (%s), got view=%v activeWkID=%q", wkAlive.ID, a.bots.viewKind, a.bots.activeWkID)
			}

			// Verify removal persisted in workers.json on disk.
			reloadedMgr, err := bots.NewManager(storeDir, bots.NewMemorySecretStore())
			if err != nil {
				t.Fatalf("reload manager: %v", err)
			}
			if got := reloadedMgr.BotByID(bot.ID).Workers; len(got) != 1 || got[0].ID != wkAlive.ID {
				t.Fatalf("expected persisted workers.json to have only wkAlive, got %+v", got)
			}

			// Start an active turn on wkAlive, then right-click wkAlive in sidebar and remove it.
			runner := &blockingWorkerRunner{}
			a.Runner = runner
			a.startBotWorkerTurn(cur, wkAlive.ID, "keep running")
			frameUntil(t, tt, "worker run active", func() bool {
				return runner.started.Load() && a.isBotRunActive(a.botRunKey(botViewWorker, wkAlive.ID))
			})
			tt.Frame()

			if err := tt.RightClick(wkAlive.Branch); err != nil {
				t.Fatalf("right click worker row: %v", err)
			}
			tt.Frame()
			if a.bots.ctxMenuKind != "worker" || a.bots.ctxMenuID != bot.ID+"::"+wkAlive.ID {
				t.Fatalf("expected worker context menu open, got kind=%q id=%q", a.bots.ctxMenuKind, a.bots.ctxMenuID)
			}
			if err := tt.Click(a.t("bots.removeWorker")); err != nil {
				t.Fatalf("click context menu remove worker: %v", err)
			}
			frameUntil(t, tt, "worker run cancelled on remove", func() bool {
				return runner.cancelled.Load() && !a.isBotRunActive(a.botRunKey(botViewWorker, wkAlive.ID))
			})
			tt.Frame()

			if got := mgr.BotByID(bot.ID).Workers; len(got) != 0 {
				t.Fatalf("expected 0 workers after removing last worker, got %+v", got)
			}
			if a.bots.viewKind != botViewChat || a.bots.activeWkID != "" || a.bots.activeChat != chatID {
				t.Fatalf("expected fallback to bot chat (%s), got view=%v activeWkID=%q activeChat=%q", chatID, a.bots.viewKind, a.bots.activeWkID, a.bots.activeChat)
			}
		})
	}
}
