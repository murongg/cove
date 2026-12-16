package remote

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"cove/internal/core"
)

func TestCoreUpgradePolicy(t *testing.T) {
	for _, tc := range []struct {
		version, desktop string
		manual, want     bool
	}{
		{"v1.0.0", "v1.1.0", false, true},
		{"v1.0.0", "v1.1.0", true, false},
		{"v1.1.0", "v1.0.0", false, false},
		{"v1.1.0", "v1.1.0", false, false},
		{"dev", "v1.1.0", false, false},
		{"v1.1.0", "dev", false, false},
	} {
		info := SyncStatus{ServiceVersion: tc.version, DesktopManaged: !tc.manual}
		if info.shouldUpgrade(tc.desktop) != tc.want {
			t.Errorf("unexpected upgrade decision for %+v", tc)
		}
	}
}

func TestCoreRejectsUnknownWorkspaceProtocol(t *testing.T) {
	var writes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(desktopProtocolHeader, desktopProtocolVersion)
		if r.Method != http.MethodGet {
			writes.Add(1)
		}
		writeJSON(w, 200, SyncStatus{WorkspaceProtocol: 99, ServiceVersion: "v2.0.0", DesktopManaged: true})
	}))
	defer srv.Close()
	c := NewDesktopClient(shortPreferences(t), "")
	c.http = srv.Client()
	c.http.Transport = &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", srv.Listener.Addr().String())
	}}
	if _, err := c.Attach(t.Context(), "dev"); !errors.Is(err, errDesktopProtocol) || writes.Load() != 0 {
		t.Fatalf("protocol mismatch: %v, %d writes", err, writes.Load())
	}
}

func TestOnlyIdleManagedCoreAcceptsUpgrade(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for _, manual := range []bool{false, true} {
		path := shortPreferences(t)
		auth, _ := NewAuthStore("")
		client := NewDesktopClient(path, "")
		lock, err := acquireService(client.root)
		if err != nil {
			t.Fatal(err)
		}
		host, err := startResident(core.Options{PrefsPath: path, Version: "v1.0.0"}, auth, &approvalRunner{}, lock, startup{manual: manual, addr: "127.0.0.1:0"})
		if err != nil {
			t.Fatal(err)
		}
		defer host.close()
		st, err := client.Sync(ctx, nil)
		if err != nil || st.ServiceVersion != "v1.0.0" || st.DesktopManaged == manual || st.WorkspaceProtocol != workspaceProtocol {
			t.Fatalf("status: %+v %v", st, err)
		}
		lease, err := client.Attach(ctx, "dev")
		if err != nil {
			t.Fatal(err)
		}
		check := func(version string, want bool) {
			t.Helper()
			ok, err := client.requestUpgrade(ctx, version)
			if err != nil || ok != want {
				t.Fatalf("manual=%t, version=%s: got %t, %v", manual, version, ok, err)
			}
		}
		check("v1.0.0", false)
		lease.Close()
		select {
		case <-host.detached():
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		check("v0.9.0", false)
		check("v1.0.0", !manual)
		if !manual && client.ping(ctx) == nil {
			t.Fatal("retiring core still advertises readiness")
		}
	}
}

func TestRestartReusesConcurrentReplacement(t *testing.T) {
	path := shortPreferences(t)
	auth, _ := NewAuthStore("")
	host, err := newResident(core.Options{PrefsPath: path, Version: "v1.1.0"}, auth, &approvalRunner{})
	if err != nil {
		t.Fatal(err)
	}
	defer host.close()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	client := NewDesktopClient(path, "")
	if err := client.restart(ctx); err != nil {
		t.Fatalf("another client already started a healthy replacement: %v", err)
	}
}

func TestPrepareUpdateWaitsForManagedService(t *testing.T) {
	path := shortPreferences(t)
	t.Setenv("COVE_PREFS_PATH", path)
	client := NewDesktopClient(path, "")
	lock, err := acquireService(client.root)
	if err != nil {
		t.Fatal(err)
	}
	auth, _ := NewAuthStore("")
	host, err := startResident(core.Options{PrefsPath: path, Version: "v1.0.0"}, auth, &approvalRunner{}, lock, startup{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-host.stopRequested:
		case <-ctx.Done():
		}
		host.close()
	}()
	defer func() { cancel(); <-done }()
	lease, err := client.Attach(ctx, "dev")
	if err != nil {
		t.Fatal(err)
	}
	prepare := func() error { return RunServeCLI([]string{"--prepare-update"}, "v1.1.0") }
	if err := prepare(); err == nil {
		t.Fatal("stopped attached service")
	}
	lease.Close()
	select {
	case <-host.detached():
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := prepare(); err != nil {
		t.Fatal(err)
	}
	released, err := acquireService(client.root)
	if err != nil {
		t.Fatal("returned before service released lock", err)
	}
	released.Close()
	if err := prepare(); err != nil {
		t.Fatal("absent service blocked update", err)
	}
}
