package bots

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestLocalSecretStoreScopesKeychainService(t *testing.T) {
	t.Setenv("COVE_DISABLE_KEYCHAIN", "1")
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("XDG_CONFIG_HOME", "")

	cfgDir, err := os.UserConfigDir()
	if err != nil {
		t.Fatalf("UserConfigDir: %v", err)
	}
	defaultDir := filepath.Join(cfgDir, "cove", "bots")
	legacyDir := filepath.Join(cfgDir, "cove", "background", "bots")

	if got := NewLocalSecretStore(defaultDir).service; got != "app.cove.bots" {
		t.Fatalf("default bots dir service = %q, want %q", got, "app.cove.bots")
	}
	if got := NewLocalSecretStore(legacyDir).service; got != "app.cove.bots" {
		t.Fatalf("legacy bots dir service = %q, want %q", got, "app.cove.bots")
	}

	isolatedA := filepath.Join(tmp, "profile-a", "bots")
	isolatedB := filepath.Join(tmp, "profile-b", "bots")
	// Even when COVE_PREFS_PATH and COVE_BOTS_DIR point to the isolated profile,
	// its Keychain service must remain scoped rather than colliding with the
	// unoverridden default desktop profile.
	t.Setenv("COVE_PREFS_PATH", filepath.Join(tmp, "profile-a", "preferences.json"))
	t.Setenv("COVE_BOTS_DIR", isolatedA)

	svcA := NewLocalSecretStore(isolatedA).service
	if svcA == "app.cove.bots" || !strings.HasPrefix(svcA, "app.cove.bots.") {
		t.Fatalf("isolated profile A service = %q, want scoped app.cove.bots.<hash>", svcA)
	}
	if svcA2 := NewLocalSecretStore(isolatedA).service; svcA2 != svcA {
		t.Fatalf("isolated profile A service not deterministic: %q vs %q", svcA, svcA2)
	}
	svcB := NewLocalSecretStore(isolatedB).service
	if svcB == "app.cove.bots" || !strings.HasPrefix(svcB, "app.cove.bots.") {
		t.Fatalf("isolated profile B service = %q, want scoped app.cove.bots.<hash>", svcB)
	}
	if svcA == svcB {
		t.Fatalf("distinct isolated profiles collided on service %q", svcA)
	}

	// Symlinked paths to the same isolated directory must resolve to the same service.
	if runtime.GOOS != "windows" {
		if err := os.MkdirAll(isolatedA, 0o700); err != nil {
			t.Fatal(err)
		}
		linkA := filepath.Join(tmp, "profile-a-link")
		if err := os.Symlink(isolatedA, linkA); err != nil {
			t.Fatal(err)
		}
		if got := NewLocalSecretStore(linkA).service; got != svcA {
			t.Fatalf("symlinked isolated dir service = %q, want %q", got, svcA)
		}
	}
}

func TestLocalSecretStoreConcurrentFallbackAccess(t *testing.T) {
	t.Setenv("COVE_DISABLE_KEYCHAIN", "1")
	root := t.TempDir()

	const workers = 12
	const keysPerWorker = 10
	start := make(chan struct{})
	var wg sync.WaitGroup
	errCh := make(chan error, workers*keysPerWorker*3)

	for w := 0; w < workers; w++ {
		w := w
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Separate LocalSecretStore instances simulate independent Desktop
			// and Resident processes sharing the same .secrets.json fallback file.
			store := NewLocalSecretStore(root)
			<-start
			for i := 0; i < keysPerWorker; i++ {
				keepKey := fmt.Sprintf("bot/w%d/keep/%d", w, i)
				keepVal := fmt.Sprintf("tok_synthetic_w%d_%d", w, i)
				if err := store.Set(keepKey, keepVal); err != nil {
					errCh <- fmt.Errorf("Set(%s): %w", keepKey, err)
					return
				}
				tmpKey := fmt.Sprintf("bot/w%d/tmp/%d", w, i)
				if err := store.Set(tmpKey, "tok_ephemeral"); err != nil {
					errCh <- fmt.Errorf("Set(%s): %w", tmpKey, err)
					return
				}
				if got, err := store.Get(keepKey); err != nil || got != keepVal {
					errCh <- fmt.Errorf("Get(%s) = (%q, %v), want %q", keepKey, got, err, keepVal)
					return
				}
				if err := store.Delete(tmpKey); err != nil {
					errCh <- fmt.Errorf("Delete(%s): %w", tmpKey, err)
					return
				}
			}
		}()
	}

	close(start)
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	verify := NewLocalSecretStore(root)
	for w := 0; w < workers; w++ {
		for i := 0; i < keysPerWorker; i++ {
			keepKey := fmt.Sprintf("bot/w%d/keep/%d", w, i)
			want := fmt.Sprintf("tok_synthetic_w%d_%d", w, i)
			got, err := verify.Get(keepKey)
			if err != nil || got != want {
				t.Fatalf("after concurrent writes Get(%s) = (%q, %v), want %q", keepKey, got, err, want)
			}
			tmpKey := fmt.Sprintf("bot/w%d/tmp/%d", w, i)
			if _, err := verify.Get(tmpKey); err == nil {
				t.Fatalf("deleted key %s still present", tmpKey)
			}
		}
	}
}

func TestLocalSecretStoreReadOnlyGet(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("POSIX directory permission test")
	}
	t.Setenv("COVE_DISABLE_KEYCHAIN", "1")
	root := t.TempDir()
	store := NewLocalSecretStore(root)
	if err := store.Set("bot/ro/token", "tok_synthetic_ro"); err != nil {
		t.Fatalf("Set: %v", err)
	}

	t.Cleanup(func() { _ = os.Chmod(root, 0o700) })

	// Case 1: read-only rootDir when .secrets.lock already exists.
	if err := os.Chmod(root, 0o500); err != nil {
		t.Fatal(err)
	}
	got, err := NewLocalSecretStore(root).Get("bot/ro/token")
	if err != nil || got != "tok_synthetic_ro" {
		t.Fatalf("read-only Get (with lock file) = (%q, %v), want tok_synthetic_ro", got, err)
	}

	// Case 2: read-only rootDir with no .secrets.lock file present.
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(root, ".secrets.lock"))
	if err := os.Chmod(root, 0o500); err != nil {
		t.Fatal(err)
	}
	got, err = NewLocalSecretStore(root).Get("bot/ro/token")
	if err != nil || got != "tok_synthetic_ro" {
		t.Fatalf("read-only Get (without lock file) = (%q, %v), want tok_synthetic_ro", got, err)
	}
}

func TestEnsureCLIShimAtomicAndIdempotent(t *testing.T) {
	t.Setenv("COVE_DISABLE_KEYCHAIN", "1")
	root := t.TempDir()
	mgr, err := NewManager(root, NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}

	binV1 := filepath.Join(t.TempDir(), "cove-v1")
	t.Setenv("COVE_BIN", binV1)

	binDir := mgr.EnsureCLIShim()
	if binDir == "" {
		t.Fatal("EnsureCLIShim returned empty binDir")
	}
	shimName := "cove"
	if runtime.GOOS == "windows" {
		shimName = "cove.cmd"
	}
	shimPath := filepath.Join(binDir, shimName)

	info1, err := os.Stat(shimPath)
	if err != nil {
		t.Fatalf("Stat shim: %v", err)
	}
	if runtime.GOOS != "windows" && info1.Mode().Perm() != 0o755 {
		t.Fatalf("shim perm = %#o, want 0755", info1.Mode().Perm())
	}
	body1, err := os.ReadFile(shimPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body1), binV1) {
		t.Fatalf("shim body %q missing %q", string(body1), binV1)
	}

	// Second call with identical content must skip rewriting (preserving file identity).
	if gotDir := mgr.EnsureCLIShim(); gotDir != binDir {
		t.Fatalf("second EnsureCLIShim = %q, want %q", gotDir, binDir)
	}
	info2, err := os.Stat(shimPath)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(info1, info2) {
		t.Fatal("expected idempotent EnsureCLIShim to skip rewriting matching shim")
	}

	// Updating COVE_BIN must replace atomically via rename (new inode on Unix).
	binV2 := filepath.Join(t.TempDir(), "cove-v2")
	t.Setenv("COVE_BIN", binV2)
	if gotDir := mgr.EnsureCLIShim(); gotDir != binDir {
		t.Fatalf("updated EnsureCLIShim = %q, want %q", gotDir, binDir)
	}
	info3, err := os.Stat(shimPath)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && os.SameFile(info2, info3) {
		t.Fatal("expected atomic rename to replace shim with a new inode instead of truncating in place")
	}
	body3, err := os.ReadFile(shimPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body3), binV2) {
		t.Fatalf("updated shim body %q missing %q", string(body3), binV2)
	}

	// No stray temp files should remain in .bin.
	entries, err := os.ReadDir(binDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != shimName {
		t.Fatalf("unexpected .bin contents: %v", entries)
	}

	// Concurrent writers and readers must always observe a complete shim.
	var wg sync.WaitGroup
	errCh := make(chan error, 32)
	start := make(chan struct{})
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < 20; j++ {
				if d := mgr.EnsureCLIShim(); d != binDir {
					errCh <- fmt.Errorf("EnsureCLIShim returned %q", d)
					return
				}
				raw, err := os.ReadFile(shimPath)
				if err != nil {
					errCh <- fmt.Errorf("ReadFile shim: %w", err)
					return
				}
				if len(raw) == 0 || !strings.Contains(string(raw), binV2) {
					errCh <- fmt.Errorf("observed truncated/corrupt shim: %q", string(raw))
					return
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
}

func TestSchedulerAcquireOrRenewLeaseConcurrentContenders(t *testing.T) {
	t.Setenv("COVE_DISABLE_KEYCHAIN", "1")
	root := t.TempDir()

	const contenders = 10
	schedulers := make([]*Scheduler, contenders)
	for i := 0; i < contenders; i++ {
		mgr, err := NewManager(root, NewMemorySecretStore())
		if err != nil {
			t.Fatal(err)
		}
		schedulers[i] = mgr.Scheduler()
	}

	base := time.Date(2026, 4, 15, 10, 0, 0, 0, time.UTC)
	// Round 0 contends on an absent lease; rounds 1..5 contend simultaneously
	// right after the previous lease expires. Exactly one contender must win each round.
	for round := 0; round < 6; round++ {
		now := base.Add(time.Duration(round) * 2 * time.Minute)
		start := make(chan struct{})
		var winners atomic.Int32
		var wg sync.WaitGroup
		for _, sc := range schedulers {
			sc := sc
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				if sc.acquireOrRenewLease(now) {
					winners.Add(1)
				}
			}()
		}
		close(start)
		wg.Wait()
		if got := winners.Load(); got != 1 {
			t.Fatalf("round %d: got %d lease winners, want strictly 1", round, got)
		}
	}
}
