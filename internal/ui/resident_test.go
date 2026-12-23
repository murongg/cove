package coveui

import (
	"path/filepath"
	"testing"

	"cove/internal/bots"
	"cove/internal/config"
	"cove/internal/remote"

	"github.com/egoist/mygo/ui"
)

func TestResidentDesktopPersistenceAndPairing(t *testing.T) {
	app := NewApp()
	app.DisableLiveTerminal()
	app.PrefsPath = filepath.Join(t.TempDir(), "preferences.json")
	var saved config.WorkspaceUpdate
	app.resident = &residentDesktop{save: func(batch config.WorkspaceUpdate) error { saved = batch; return nil }}
	app.WorkspaceName = "synthetic workspace"
	app.MobileSyncEnabled = true
	app.applyResidentStatus(remote.SyncStatus{Addr: "127.0.0.1:12345", PairCode: "SYNTHETIC", Devices: 2, Relay: remote.RelayStatus{State: remote.RelayConnected, PublicURL: "https://relay.invalid/h/fixture"}})
	if !app.RemoteRunning() || app.RemotePairingCode() != "SYNTHETIC" || app.RemotePairedDeviceCount() != 2 || app.RemotePairingURL() != "https://relay.invalid/h/fixture" {
		t.Fatal("missing service pairing status")
	}
	app.Close()
	if saved.Index.WorkspaceName != "synthetic workspace" || !saved.Index.MobileSyncOn() {
		t.Fatalf("close failed to persist workspace through service: %+v", saved.Index)
	}
}

func TestResidentQueuedPromptRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	app := NewApp()
	app.DisableLiveTerminal()
	p := config.DefaultPreferences()
	p.Onboarded = true
	p.Threads = []config.SavedThread{{ID: "thread", Workspace: "quick", Provider: "codex"}}
	app.ApplyPreferences(path, p)
	app.enqueueMessage(app.Threads[0], QueuedMessage{ID: "msg-24", Text: "synthetic", QuotedRefs: []string{"sample.txt"}, Attachments: []Attachment{{ID: "attachment", Path: "synthetic.png", IsImage: true}}})
	app.Close()
	next := NewApp()
	next.DisableLiveTerminal()
	defer next.Close()
	saved, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	next.ApplyPreferences(path, saved)
	q := next.Threads[0].Queue
	if len(q) != 1 || q[0].ID != "msg-24" || len(q[0].Attachments) != 1 || !q[0].Attachments[0].IsImage || len(q[0].QuotedRefs) != 1 {
		t.Fatalf("queue not restored: %+v", q)
	}
}

func TestResidentBotActiveRunsDriveDesktopStreamingUI(t *testing.T) {
	app := NewApp()
	app.DisableLiveTerminal()
	app.ShowOnboarding = false
	mgr, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	b, err := mgr.CreateBot(bots.CreateBotInput{Name: "Resident Sync Bot", Provider: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	chatID := b.Chats[0].ID
	if _, err := mgr.AppendChatMessage(b.ID, chatID, bots.BotMessage{Kind: "user", Sender: "Owner · Mobile", Text: "Check build"}); err != nil {
		t.Fatal(err)
	}
	// Disk-reloaded assistant placeholder has Streaming=false because Streaming is json:"-".
	if _, err := mgr.AppendChatMessage(b.ID, chatID, bots.BotMessage{Kind: "assistant", BotID: b.ID, Text: ""}); err != nil {
		t.Fatal(err)
	}
	app.InitBotsManager(mgr)
	app.activePage = "bots"
	app.openBotChat(b.ID, chatID)

	tt := ui.NewTester(app.View, 1280, 820)
	tt.Frame()

	runKey := app.botRunKey(botViewChat, b.ID+":"+chatID)
	if app.isBotRunActive(runKey) {
		t.Fatal("expected bot run inactive before resident status arrives")
	}

	// Resident reports active chat run -> Desktop must treat run as active, show Stop, and render Working state.
	app.applyResidentStatus(remote.SyncStatus{BotActiveRuns: []string{"chat:" + b.ID + ":" + chatID}})
	tt.Frame()

	if !app.isBotRunActive(runKey) {
		t.Fatal("expected isBotRunActive=true while resident reports active Bot chat run")
	}
	if !tt.HasText(app.t("chat.working")) {
		t.Fatalf("expected desktop Bot view to render %q while resident run is active", app.t("chat.working"))
	}

	// Resident clears active run -> Desktop returns to idle and drops the live working header.
	app.applyResidentStatus(remote.SyncStatus{BotActiveRuns: nil})
	tt.Frame()

	if app.isBotRunActive(runKey) {
		t.Fatal("expected isBotRunActive=false once resident clears BotActiveRuns")
	}
	if tt.HasText(app.t("chat.working")) {
		t.Fatalf("expected %q to clear once resident run finishes", app.t("chat.working"))
	}
}
