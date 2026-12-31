package bots

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemoveWorkerPersistsAndHandlesMissingWorktree(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewManager(dir, NewMemorySecretStore())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	b, err := mgr.CreateBot(CreateBotInput{Name: "Builder", Provider: "claude", AllowedRepos: []string{"demo-repo"}})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}

	existingWT := t.TempDir()
	missingWT := filepath.Join(t.TempDir(), "already-removed-worktree")

	wkMissing, err := mgr.RegisterWorker(b.ID, BotWorker{
		ChatID:       b.Chats[0].ID,
		RepoName:     "demo-repo",
		Branch:       "bot/stale-branch",
		WorktreePath: missingWT,
		Title:        "Stale task",
		Status:       "waiting",
	})
	if err != nil {
		t.Fatalf("RegisterWorker missing: %v", err)
	}
	wkAlive, err := mgr.RegisterWorker(b.ID, BotWorker{
		ChatID:       b.Chats[0].ID,
		RepoName:     "demo-repo",
		Branch:       "bot/active-branch",
		WorktreePath: existingWT,
		Title:        "Active task",
		Status:       "ready",
	})
	if err != nil {
		t.Fatalf("RegisterWorker alive: %v", err)
	}

	// Create an unresolved item tied to wkMissing to verify removing the worker closes it cleanly.
	item, err := mgr.CreateItem(b.ID, BotItem{
		Kind:     ItemKindApproval,
		Title:    "Approve push for stale branch",
		WorkerID: wkMissing.ID,
		ChatID:   b.Chats[0].ID,
	})
	if err != nil {
		t.Fatalf("CreateItem: %v", err)
	}

	// Reject unknown bot and unknown worker cleanly.
	if err := mgr.RemoveWorker("unknown-bot", wkMissing.ID); err == nil {
		t.Fatal("expected error removing worker from unknown bot")
	}
	if err := mgr.RemoveWorker(b.ID, "wk-nonexistent"); err == nil {
		t.Fatal("expected error removing unknown worker")
	}
	if err := mgr.RemoveWorker(b.ID, ""); err == nil {
		t.Fatal("expected error removing empty worker id")
	}

	var removedCallbackBot, removedCallbackWorker string
	changed := 0
	mgr.SetOnChange(func() { changed++ })
	mgr.SetOnWorkerRemove(func(botID, workerID string) {
		removedCallbackBot = botID
		removedCallbackWorker = workerID
	})

	// Removing a worker whose worktree does not exist on disk must succeed cleanly.
	if err := mgr.RemoveWorker(b.ID, wkMissing.ID); err != nil {
		t.Fatalf("RemoveWorker(missing): %v", err)
	}
	if changed == 0 {
		t.Fatal("expected onChange callback after RemoveWorker")
	}
	if removedCallbackBot != b.ID || removedCallbackWorker != wkMissing.ID {
		t.Fatalf("unexpected onWorkerRemove callback: bot=%q worker=%q", removedCallbackBot, removedCallbackWorker)
	}

	cur := mgr.BotByID(b.ID)
	if len(cur.Workers) != 1 || cur.Workers[0].ID != wkAlive.ID {
		t.Fatalf("expected only alive worker to remain, got %+v", cur.Workers)
	}
	for _, it := range cur.Items {
		if it.ID == item.ID && it.Status != ItemClosed {
			t.Fatalf("expected worker-linked item %s to be closed after worker removal, got status=%q resolved=%q", it.ID, it.Status, it.Resolved)
		}
	}

	// Verify workers.json on disk persisted the removal across fresh reload.
	mgr2, err := NewManager(dir, NewMemorySecretStore())
	if err != nil {
		t.Fatalf("NewManager reload: %v", err)
	}
	reloaded := mgr2.BotByID(b.ID)
	if len(reloaded.Workers) != 1 || reloaded.Workers[0].ID != wkAlive.ID {
		t.Fatalf("expected workers.json to persist removal, got %+v", reloaded.Workers)
	}
	// Removing a worker record must not delete an existing worktree directory on disk.
	if err := mgr2.RemoveWorker(b.ID, wkAlive.ID); err != nil {
		t.Fatalf("RemoveWorker(alive): %v", err)
	}
	if _, err := os.Stat(existingWT); err != nil {
		t.Fatalf("expected existing worktree directory to remain untouched on disk: %v", err)
	}
}

func TestWorkerMissingWorktreeReconciliation(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewManager(dir, NewMemorySecretStore())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	b, err := mgr.CreateBot(CreateBotInput{Name: "Reconciler", Provider: "claude"})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}

	wtDir := filepath.Join(t.TempDir(), "wt-to-delete")
	if err := os.MkdirAll(wtDir, 0o755); err != nil {
		t.Fatal(err)
	}
	wkWithWT, err := mgr.RegisterWorker(b.ID, BotWorker{
		ChatID:       b.Chats[0].ID,
		RepoName:     "demo-repo",
		Branch:       "bot/gone-wt",
		WorktreePath: wtDir,
		Title:        "Deleted externally",
		Status:       "waiting",
	})
	if err != nil {
		t.Fatal(err)
	}
	wkNoPath, err := mgr.RegisterWorker(b.ID, BotWorker{
		ChatID:   b.Chats[0].ID,
		RepoName: "demo-repo",
		Branch:   "bot/no-path",
		Title:    "No path worker",
		Status:   "waiting",
	})
	if err != nil {
		t.Fatal(err)
	}

	// While wtDir exists, reconciliation should leave status unchanged.
	if wkWithWT.WorktreeMissing() {
		t.Fatal("expected WorktreeMissing=false while directory exists")
	}
	if mgr.ReconcileWorkers() {
		t.Fatal("expected ReconcileWorkers=false when all worktrees exist")
	}

	// Delete the worktree directory on disk to simulate external cleanup.
	if err := os.RemoveAll(wtDir); err != nil {
		t.Fatal(err)
	}

	changed := 0
	mgr.SetOnChange(func() { changed++ })
	if !mgr.ReconcileWorkers() {
		t.Fatal("expected ReconcileWorkers=true after worktree removal")
	}
	if changed == 0 {
		t.Fatal("expected onChange after ReconcileWorkers updated status")
	}

	findWorker := func(bot *Bot, id string) BotWorker {
		for _, w := range bot.Workers {
			if w.ID == id {
				return w
			}
		}
		t.Fatalf("worker %s not found", id)
		return BotWorker{}
	}

	got := findWorker(mgr.BotByID(b.ID), wkWithWT.ID)
	if got.Status != WorkerStatusMissing {
		t.Fatalf("expected status %q, got %q", WorkerStatusMissing, got.Status)
	}
	// Worker without a WorktreePath must keep its original status.
	gotNoPath := findWorker(mgr.BotByID(b.ID), wkNoPath.ID)
	if gotNoPath.Status != "waiting" {
		t.Fatalf("expected worker without WorktreePath to remain waiting, got %q", gotNoPath.Status)
	}

	// Calling ReconcileWorkers again is a no-op once already reconciled.
	if mgr.ReconcileWorkers() {
		t.Fatal("expected second ReconcileWorkers to be a no-op")
	}

	// Also verify fresh load from disk reconciles stale "waiting" workers automatically.
	if err := mgr.UpdateWorkerStatus(b.ID, wkWithWT.ID, "waiting", 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	mgrReloaded, err := NewManager(dir, NewMemorySecretStore())
	if err != nil {
		t.Fatalf("NewManager reload: %v", err)
	}
	gotReloaded := findWorker(mgrReloaded.BotByID(b.ID), wkWithWT.ID)
	if gotReloaded.Status != WorkerStatusMissing {
		t.Fatalf("expected Reload to reconcile missing worktree to %q, got %q", WorkerStatusMissing, gotReloaded.Status)
	}
}

func TestControlServerAndCLIRemoveWorkerAndListMissing(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewManager(dir, NewMemorySecretStore())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	b, err := mgr.CreateBot(CreateBotInput{Name: "Ops", Provider: "claude", AllowedRepos: []string{"demo-repo"}})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}

	missingPath := filepath.Join(t.TempDir(), "missing-wt")
	wk1, err := mgr.RegisterWorker(b.ID, BotWorker{
		ChatID:       b.Chats[0].ID,
		RepoName:     "demo-repo",
		Branch:       "bot/stale-api",
		WorktreePath: missingPath,
		Title:        "Stale API worker",
		Status:       "waiting",
	})
	if err != nil {
		t.Fatal(err)
	}
	wk2, err := mgr.RegisterWorker(b.ID, BotWorker{
		ChatID:       b.Chats[0].ID,
		RepoName:     "demo-repo",
		Branch:       "bot/stale-local",
		WorktreePath: missingPath,
		Title:        "Stale local worker",
		Status:       "waiting",
	})
	if err != nil {
		t.Fatal(err)
	}

	apiURL, err := mgr.StartControlServer()
	if err != nil {
		t.Fatalf("StartControlServer: %v", err)
	}
	defer mgr.StopControlServer()

	// 1. Direct ControlServer DELETE returns 404 for unknown worker.
	req, _ := http.NewRequest(http.MethodDelete, apiURL+"/v1/bots/"+b.ID+"/workers/wk-nope", nil)
	req.Header.Set("Authorization", "Bearer "+mgr.ControlToken())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("delete unknown worker: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown worker, got %d", resp.StatusCode)
	}

	// 2. CLI via ControlServer: list reconciles missing status, rm deletes worker.
	t.Setenv("COVE_BOT_API", apiURL)
	t.Setenv("COVE_BOT_TOKEN", mgr.ControlToken())
	t.Setenv("COVE_BOT_ID", b.ID)
	t.Setenv("COVE_BOT_CHAT_ID", b.Chats[0].ID)
	t.Setenv("COVE_BOTS_DIR", dir)

	var out, errBuf bytes.Buffer
	if err := RunCLI([]string{"bot", "worker", "list", "--json"}, &out, &errBuf); err != nil {
		t.Fatalf("worker list: %v (stderr=%s)", err, errBuf.String())
	}
	var listed []BotWorker
	if err := json.Unmarshal(out.Bytes(), &listed); err != nil {
		t.Fatalf("decode worker list: %v", err)
	}
	for _, w := range listed {
		if w.Status != WorkerStatusMissing {
			t.Fatalf("expected listed worker %s status=%q, got %q", w.ID, WorkerStatusMissing, w.Status)
		}
	}

	out.Reset()
	errBuf.Reset()
	if err := RunCLI([]string{"bot", "worker", "rm", "--id", wk1.ID}, &out, &errBuf); err != nil {
		t.Fatalf("worker rm via API: %v (stderr=%s)", err, errBuf.String())
	}
	if !strings.Contains(out.String(), wk1.ID) {
		t.Fatalf("expected worker rm output to mention %s, got %q", wk1.ID, out.String())
	}
	if got := mgr.BotByID(b.ID).Workers; len(got) != 1 || got[0].ID != wk2.ID {
		t.Fatalf("expected wk1 removed via API, got %+v", got)
	}

	// 3. CLI direct local store mode (no COVE_BOT_API): delete positional worker ID.
	t.Setenv("COVE_BOT_API", "")
	t.Setenv("COVE_BOT_TOKEN", "")
	out.Reset()
	errBuf.Reset()
	if err := RunCLI([]string{"bot", "worker", "delete", wk2.ID, "--json"}, &out, &errBuf); err != nil {
		t.Fatalf("worker delete local: %v (stderr=%s)", err, errBuf.String())
	}
	var delResp map[string]string
	if err := json.Unmarshal(out.Bytes(), &delResp); err != nil || delResp["deleted"] != wk2.ID {
		t.Fatalf("unexpected delete json: %q err=%v", out.String(), err)
	}

	mgr.SyncWorkspace()
	if got := mgr.BotByID(b.ID).Workers; len(got) != 0 {
		t.Fatalf("expected all workers removed, got %+v", got)
	}
}
