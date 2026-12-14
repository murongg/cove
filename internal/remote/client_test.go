package remote

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"cove/internal/core"
)

func TestWorkspaceClient(t *testing.T) {
	ctx := context.Background()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /h/demo/api/v1/pair", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		if decodeJSON(w, r, &in) != nil || in["code"] != "TESTCODE" || in["client_id"] == "" || r.Header.Get("Authorization") != "" {
			t.Error("invalid pairing")
		}
		fmt.Fprint(w, `{"token":"synthetic","host":{"name":"Demo"}}`)
	})
	mux.HandleFunc("GET /h/demo/api/v1/events", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("since") != "12" || r.Header.Get("Authorization") != "Bearer synthetic" {
			t.Error("invalid subscription")
		}
		fmt.Fprint(w, ": connected\n\nevent: message.delta\ndata: {}\n\nevent: resync_required\ndata: {}\n\n")
	})
	mux.HandleFunc("GET /h/demo/api/v1/snapshot", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/unexpected", 302)
	})
	mux.HandleFunc("GET /unexpected", func(w http.ResponseWriter, r *http.Request) { t.Error("followed redirect") })
	mux.HandleFunc("GET /h/demo/api/v1/threads/test", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "", 401) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	h, err := PairHost(ctx, srv.URL+"/h/demo/", "TESTCODE", "Desktop")
	if err != nil || h.Name != "Demo" {
		t.Fatal(h.Name, err)
	}
	path := filepath.Join(t.TempDir(), "hosts.json")
	if err = SaveHosts(path, []Host{h}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		t.Fatal("host credentials must stay private", err)
	}
	hosts, err := LoadHosts(path)
	if err != nil || len(hosts) != 1 || hosts[0] != h {
		t.Fatal("host round trip", err)
	}
	var events []string
	err = h.Watch(ctx, 12, func(kind string) { events = append(events, kind) })
	if err == nil || fmt.Sprint(events) != "[message.delta resync_required]" {
		t.Fatal(events, err)
	}
	if _, err = h.Snapshot(ctx); err == nil {
		t.Fatal("accepted redirect")
	}
	if _, err = h.Thread(ctx, "test"); !errors.Is(err, ErrUnauthorized) {
		t.Fatal(err)
	}
}

func TestWorkspaceClientWrites(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/threads", func(w http.ResponseWriter, r *http.Request) {
		var in core.CreateThreadInput
		if decodeJSON(w, r, &in) != nil || in.WorkspaceMode != "worktree" || in.RepoName != "repo" || r.Header.Get("Authorization") != "Bearer synthetic" {
			t.Error("wrong target")
		}
		fmt.Fprint(w, `{"id":"test"}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	host := Host{URL: srv.URL, Token: "synthetic"}
	th, err := host.CreateThread(context.Background(), core.CreateThreadInput{RepoName: "repo", WorkspaceMode: "worktree"})
	if err != nil || th.ID != "test" {
		t.Fatal(th, err)
	}
}

func TestWorkspaceClientWithHeadlessHost(t *testing.T) {
	dir := t.TempDir()
	eng, err := core.NewEngine(core.Options{PrefsPath: filepath.Join(dir, "prefs.json"), HostName: "Example", HookPort: "0", Runner: stubRunner{}})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	auth, err := NewAuthStore(filepath.Join(dir, "auth.json"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(NewServer(eng, auth))
	defer srv.Close()
	ctx := context.Background()
	host, err := PairHost(ctx, srv.URL, auth.CreatePairingCode(0), "Example desktop")
	if err != nil {
		t.Fatal(err)
	}
	th, err := host.CreateThread(ctx, core.CreateThreadInput{WorkspaceMode: "quick", Provider: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if err := host.Send(ctx, th.ID, core.SendMessageInput{Text: "Example prompt"}); err != nil {
		t.Fatal(err)
	}
	got, err := host.Thread(ctx, th.ID)
	if err != nil || got.CanManageQueue || len(got.Messages) == 0 || got.Messages[0].Text != "Example prompt" {
		t.Fatalf("unexpected thread %v %v", got, err)
	}
	renewed, err := PairHost(ctx, srv.URL, auth.CreatePairingCode(0), "Example desktop", host)
	if err != nil || renewed.ClientID != host.ClientID {
		t.Fatal("could not renew device", err)
	}
	if _, err = host.Snapshot(ctx); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("previous token still active", err)
	}
	snap, err := renewed.Snapshot(ctx)
	if err != nil || len(snap.Threads) != 1 || snap.Threads[0].ID != th.ID {
		t.Fatal("missing thread", err)
	}
}
