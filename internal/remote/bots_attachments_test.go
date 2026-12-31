package remote

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cove/internal/agent"
	"cove/internal/bots"
	"cove/internal/core"
)

type captureBotRunner struct {
	mu   sync.Mutex
	reqs []agent.RunRequest
}

func (r *captureBotRunner) Start(_ context.Context, req agent.RunRequest, onEvent func(agent.Event)) (*agent.RunHandle, error) {
	r.mu.Lock()
	r.reqs = append(r.reqs, req)
	r.mu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		onEvent(agent.Event{Kind: agent.EventText, Text: "Received attachment"})
	}()
	return agent.NewRunHandle(func() {}, done), nil
}

func TestRemoteBotChatMessageWithAttachmentsAndCustomModelPatch(t *testing.T) {
	tmp := t.TempDir()
	eng, err := core.NewEngine(core.Options{
		PrefsPath: filepath.Join(tmp, "prefs.json"),
		HostName:  "Remote Bot Host",
		HookPort:  "0",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	mgr, err := bots.NewManager(filepath.Join(tmp, "bots"), bots.NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	b, err := mgr.CreateBot(bots.CreateBotInput{
		Name:      "Attach Bot",
		Provider:  "claude",
		OwnerName: "Owner",
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &captureBotRunner{}
	auth, err := NewAuthStore("")
	if err != nil {
		t.Fatal(err)
	}
	code := auth.CreatePairingCode(5 * time.Minute)
	srv := NewServer(eng, auth)
	srv.SetBots(mgr, runner)
	ts := httptest.NewServer(srv)
	defer ts.Close()

	host, err := PairHost(context.Background(), ts.URL, code, "Desktop")
	if err != nil {
		t.Fatal(err)
	}

	// Patch bot to a custom Claude model ID + effort.
	customModel := "claude-proxy-custom-4-6"
	effort := "high"
	patched, err := host.PatchBot(context.Background(), b.ID, BotPatchInput{
		Model:  &customModel,
		Effort: &effort,
	})
	if err != nil {
		t.Fatalf("PatchBot: %v", err)
	}
	if patched.Model != customModel || patched.Effort != effort {
		t.Fatalf("patched bot model/effort = %q/%q, want %q/%q", patched.Model, patched.Effort, customModel, effort)
	}

	// Send a message with an attachment (empty text is allowed when attachments exist).
	err = host.SendBotChatMessageWithAttachments(
		context.Background(),
		b.ID,
		b.Chats[0].ID,
		"",
		false,
		[]core.AttachmentUpload{{Name: "notes.txt", Data: []byte("synthetic note body")}},
	)
	if err != nil {
		t.Fatalf("SendBotChatMessageWithAttachments: %v", err)
	}
	srv.bots.waitRuns()

	runner.mu.Lock()
	defer runner.mu.Unlock()
	if len(runner.reqs) != 1 {
		t.Fatalf("expected 1 agent run, got %d", len(runner.reqs))
	}
	req := runner.reqs[0]
	if req.Model != customModel || req.Effort != effort {
		t.Fatalf("agent run model/effort = %q/%q, want %q/%q", req.Model, req.Effort, customModel, effort)
	}
	if len(req.Files) != 1 || !strings.HasSuffix(req.Files[0], "notes.txt") {
		t.Fatalf("expected staged notes.txt file, got %v", req.Files)
	}
	if !strings.Contains(req.Prompt, "[Attached file:") {
		t.Fatalf("expected attachment path in prompt, got %q", req.Prompt)
	}

	fresh := mgr.BotByID(b.ID)
	foundUser := false
	for _, m := range fresh.Chats[0].Messages {
		if m.Kind == "user" && len(m.Attachments) == 1 && m.Attachments[0] == "notes.txt" {
			foundUser = true
			break
		}
	}
	if !foundUser {
		t.Fatalf("expected persisted user message with attachment name, got %+v", fresh.Chats[0].Messages)
	}
}
