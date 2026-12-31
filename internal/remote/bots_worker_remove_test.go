package remote

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cove/internal/bots"
)

func TestRemoteBotWorkerMissingReconcileAndRemove(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	tmp := t.TempDir()
	mgr, err := bots.NewManager(filepath.Join(tmp, "bots"), bots.NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	b, err := mgr.CreateBot(bots.CreateBotInput{Name: "RemoteOps", Provider: "claude"})
	if err != nil {
		t.Fatal(err)
	}

	wtDir := filepath.Join(tmp, "wt-remote")
	if err := os.MkdirAll(wtDir, 0o755); err != nil {
		t.Fatal(err)
	}
	wk, err := mgr.RegisterWorker(b.ID, bots.BotWorker{
		ChatID:       b.Chats[0].ID,
		RepoName:     "demo-repo",
		Branch:       "bot/remote-stale",
		WorktreePath: wtDir,
		Title:        "Remote stale worker",
		Status:       "waiting",
	})
	if err != nil {
		t.Fatal(err)
	}

	auth, err := NewAuthStore("")
	if err != nil {
		t.Fatal(err)
	}
	code := auth.CreatePairingCode(5 * time.Minute)
	srv := NewServer(nil, auth)
	srv.SetBots(mgr, stubRunner{})
	ts := httptest.NewServer(srv)
	defer ts.Close()

	h, err := PairHost(ctx, ts.URL, code, "Synthetic Client")
	if err != nil {
		t.Fatal(err)
	}

	// Remove the worktree directory on disk; snapshot must reconcile status to "missing".
	if err := os.RemoveAll(wtDir); err != nil {
		t.Fatal(err)
	}
	snap, err := h.BotsSnapshot(ctx)
	if err != nil {
		t.Fatalf("BotsSnapshot: %v", err)
	}
	if len(snap.Bots) != 1 || len(snap.Bots[0].Workers) != 1 {
		t.Fatalf("expected 1 bot with 1 worker, got %+v", snap.Bots)
	}
	if got := snap.Bots[0].Workers[0].Status; got != bots.WorkerStatusMissing {
		t.Fatalf("expected reconciled status %q in snapshot, got %q", bots.WorkerStatusMissing, got)
	}

	// Removing unknown worker returns error.
	if err := h.RemoveBotWorker(ctx, b.ID, "wk-does-not-exist"); err == nil {
		t.Fatal("expected error removing unknown worker")
	}

	// Register a synthetic active run on the worker and verify RemoveBotWorker cancels it.
	cancelled := false
	srv.bots.setRun("wk:"+wk.ID, func() { cancelled = true })

	if err := h.RemoveBotWorker(ctx, b.ID, wk.ID); err != nil {
		t.Fatalf("RemoveBotWorker: %v", err)
	}
	if !cancelled {
		t.Fatal("expected active worker run to be cancelled on RemoveBotWorker")
	}

	snap2, err := h.BotsSnapshot(ctx)
	if err != nil {
		t.Fatalf("BotsSnapshot after remove: %v", err)
	}
	if len(snap2.Bots[0].Workers) != 0 {
		t.Fatalf("expected 0 workers after RemoveBotWorker, got %+v", snap2.Bots[0].Workers)
	}
}
