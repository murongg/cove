package coveui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"cove/internal/agent"
	"cove/internal/chatquote"
	"cove/internal/config"
	"cove/internal/core"
	"cove/internal/remote"

	"github.com/egoist/mygo/ui"
)

func TestRelayMessages(t *testing.T) {
	for _, tc := range []struct {
		locale string
		theme  int
	}{{"en", 1}, {"zh-Hans", 2}} {
		t.Run(tc.locale, func(t *testing.T) {
			a := NewApp()
			a.DisableLiveTerminal()
			a.ApplyPreferences("", config.Preferences{Onboarded: true, ThemeMode: tc.theme, Threads: []config.SavedThread{
				{ID: "shared", Title: "Frontend", Messages: []config.SavedMessage{{ID: "mock-reply", Text: "Synthetic API ready"}}},
			}})
			tester := ui.NewTester(a.View, 1320, 840)
			tester.SetLocale(tc.locale)
			local := a.activeThread()
			localMode := local.Mode
			localTab := a.activeTab()
			localTab.ComposerInput = "Local unsent"
			quote := chatquote.List{{ID: "mock-reply", Source: "Mock", Text: "API ready"}}
			localTab.quote.signal().Set(quote)
			var attempts atomic.Int32
			mux := http.NewServeMux()
			th := core.Thread{ID: "shared", Title: "Backend", Provider: "codex", Status: "ready"}
			mux.HandleFunc("GET /api/v1/snapshot", func(w http.ResponseWriter, req *http.Request) {
				json.NewEncoder(w).Encode(core.Snapshot{Threads: []core.Thread{th}})
			})
			mux.HandleFunc("GET /api/v1/events", func(w http.ResponseWriter, req *http.Request) {
				fmt.Fprint(w, ": connected\n\n")
				w.(http.Flusher).Flush()
				<-req.Context().Done()
			})
			mux.HandleFunc("GET /api/v1/threads/shared", func(w http.ResponseWriter, req *http.Request) {
				reply := th
				reply.Messages = []core.Message{{ID: "remote-reply", Role: "assistant", Text: "Mock API received"}}
				json.NewEncoder(w).Encode(reply)
			})
			mux.HandleFunc("POST /api/v1/threads/shared/messages", func(w http.ResponseWriter, req *http.Request) {
				if req.Header.Get("X-Cove-Control-Mode") != "soft" || req.Header.Get("X-Cove-Force-Control") != "" {
					t.Error("relay bypassed control checks")
				}
				var in core.SendMessageInput
				if json.NewDecoder(req.Body).Decode(&in) != nil || in.Text != "Edited API notice" || in.PermissionMode != "" || len(in.QuotedFiles) != 0 || len(in.Attachments) != 0 {
					t.Errorf("unexpected relay payload %+v", in)
				}
				if attempts.Add(1) == 1 {
					http.Error(w, "mock failure", http.StatusForbidden)
					return
				}
				fmt.Fprint(w, "{}")
			})
			server := httptest.NewServer(mux)
			defer server.Close()
			defer a.Close()
			host := remote.Host{Name: "Mock host", URL: server.URL, Token: "test"}
			r := a.ensureRemoteSession(host)
			frameUntil(t, tester, "remote online", func() bool { return r.online && len(r.snapshot.Threads) > 0 })
			r.draft(th.ID).Set("Remote unsent")
			tester.Advance(time.Second)
			click := func(s string) {
				t.Helper()
				if err := tester.Click(s); err != nil {
					t.Fatal(err)
				}
			}
			click(a.t("relay.open"))
			tester.Advance(time.Second)
			click("Mock host · Backend")
			if a.relay.text.Peek() != "Synthetic API ready" || attempts.Load() != 0 {
				t.Fatal("expected preview before sending")
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "relay-"+tc.locale+".png"), tester.Image())
			}
			if err := tester.Focus(a.t("relay.message")); err != nil {
				t.Fatal(err)
			}
			tester.Key(ui.Cmd, ui.KeyA)
			tester.Type("Edited API notice")
			click(a.t("relay.send"))
			frameUntil(t, tester, "remote rejected send", func() bool { return attempts.Load() == 1 && !r.busy })
			if a.relay == nil || a.relay.problem.Peek() == "" || a.relay.text.Peek() != "Edited API notice" {
				t.Fatal("failed send lost preview or error feedback")
			}
			click(a.t("relay.send"))
			frameUntil(t, tester, "successful explicit retry", func() bool { return r.writeCount == 1 })
			if attempts.Load() != 2 || len(local.Messages) != 1 || r.draft(th.ID).Peek() != "Remote unsent" {
				t.Fatal("wrong recipient or draft changed")
			}
			a.switchHost(host)
			frameUntil(t, tester, "remote reply", func() bool { _, ok := tester.Find("Mock API received"); return ok })
			tester.Advance(time.Second)
			click(a.t("relay.open"))
			tester.Advance(time.Second)
			click(a.t("hosts.local") + " · Frontend")
			click(a.t("relay.send"))
			if len(local.Messages) < 2 || local.Messages[1].Text != "Mock API received" || !local.Messages[1].IsUser || local.Mode != localMode || localTab.ComposerInput != "Local unsent" || localTab.quote.signal().Peek().Prompt("") != quote.Prompt("") {
				t.Fatal("remote reply was not forwarded to local thread with original draft and permissions intact")
			}
		})
	}
}

func TestRelayRejectedLocalPrompt(t *testing.T) {
	a, tester := newHeadlessApp(false, "en")
	defer a.Close()
	th := a.Threads[1]
	th.IsDemo = false
	th.Provider = ProviderOpenCode
	th.Status = StatusRunning
	th.Messages = []*Message{{ID: "synthetic", ThinkingLive: true}}
	th.Queue = []QueuedMessage{{ID: "queued", Text: "/goal pause"}}
	f := &relayForm{
		selected: ui.NewSignal(&relayTarget{id: th.ID, local: th}),
		text:     ui.NewSignal("/goal pause"), problem: ui.NewSignal(""), sending: ui.NewSignal(false),
	}
	f.targets = []*relayTarget{f.selected.Peek()}
	a.relay = f
	a.relayOpen.Set(true)
	tester.Frame()
	a.sendRelay(f)
	if !a.relayOpen.Peek() || len(th.Queue) != 1 || f.problem.Peek() == "" {
		t.Fatal("duplicate goal control must leave an error and preserve the draft")
	}
	f.text.Set("Synthetic follow-up")
	a.sendRelay(f)
	if a.relayOpen.Peek() || len(th.Queue) != 2 || th.Queue[1].Text != "Synthetic follow-up" {
		t.Fatal("ordinary follow-up did not queue on the busy session")
	}
}

func TestRelayToDesktop(t *testing.T) {
	for _, state := range []string{"starting terminal", "waiting", "running"} {
		t.Run(state, func(t *testing.T) {
			a := NewApp()
			a.DisableLiveTerminal()
			defer a.Close()
			a.Runner = &featureCaptureRunner{}
			th := &Thread{ID: "target", Provider: ProviderCodex, Workspace: WorkspaceQuick, Status: StatusReady, Mode: agent.ModeCodexReadOnly, Unread: true}
			a.Threads = []*Thread{th}
			cancelled := false
			if state == "starting terminal" {
				th.cancelTUIStart = func() { cancelled = true }
			} else {
				th.Status = StatusRunning
				if state == "waiting" {
					th.Status = StatusWaiting
				}
				th.Messages = []*Message{{ID: "active", ThinkingLive: true}}
			}
			before := len(th.Messages)
			adapter := &desktopRemoteAdapter{app: a}
			msg, err := adapter.SendMessage(t.Context(), th.ID, core.SendMessageInput{Text: "Synthetic follow-up"})
			if cancelled || len(th.Messages) != before || th.Mode != agent.ModeCodexReadOnly {
				t.Fatal("relay interrupted the destination or changed its permissions")
			}
			if state == "running" {
				if err != nil || len(th.Queue) != 1 || th.Queue[0].ID != msg.ID || th.Queue[0].Text != "Synthetic follow-up" || th.Queue[0].PermissionMode != "" {
					t.Fatalf("expected a queued follow-up without permission overrides, got %+v, %v", th.Queue, err)
				}
			} else if err == nil || msg.ID != "" || !th.Unread || len(th.Queue) != 0 {
				t.Fatalf("expected rejection without a receipt or state changes, got %+v, %v", msg, err)
			}
		})
	}
}
