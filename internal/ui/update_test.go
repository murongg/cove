package coveui

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"cove/internal/config"
	"cove/internal/updater"
)

func buildTestReleaseServer(t *testing.T, version, notes string) (*httptest.Server, *updater.Client) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range map[string]string{
		"Cove.app/Contents/Info.plist": "<plist/>",
		"Cove.app/Contents/MacOS/Cove": "#!/bin/sh\necho " + version + "\n",
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	zipBytes := buf.Bytes()
	sumBytes := sha256.Sum256(zipBytes)
	sumHex := hex.EncodeToString(sumBytes[:])
	assetName := updater.ExpectedAssetName(version, "darwin", "arm64")

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/murongg/cove/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": version,
				"name":     "Cove " + version,
				"body":     notes,
				"html_url": srv.URL + "/releases/tag/" + version,
				"assets": []map[string]any{
					{
						"name":                 assetName,
						"size":                 len(zipBytes),
						"browser_download_url": srv.URL + "/download/" + assetName,
					},
					{
						"name":                 updater.ChecksumAssetName,
						"browser_download_url": srv.URL + "/download/" + updater.ChecksumAssetName,
					},
				},
			})
		case "/download/" + assetName:
			_, _ = w.Write(zipBytes)
		case "/download/" + updater.ChecksumAssetName:
			_, _ = fmt.Fprintf(w, "%s  %s\n", sumHex, assetName)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	client := &updater.Client{
		Repo:       "murongg/cove",
		APIBase:    srv.URL,
		HTTPClient: srv.Client(),
		GOOS:       "darwin",
		GOARCH:     "arm64",
	}
	return srv, client
}

func waitForUpdatePhase(t *testing.T, app *App, want UpdatePhase) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		app.testMu.Lock()
		got := app.Update.Phase
		errMsg := app.Update.ErrorMsg
		app.testMu.Unlock()
		if got == want {
			return
		}
		if got == UpdateError && want != UpdateError {
			t.Fatalf("unexpected UpdateError while waiting for %v: %s", want, errMsg)
		}
		time.Sleep(15 * time.Millisecond)
	}
	app.testMu.Lock()
	got := app.Update.Phase
	app.testMu.Unlock()
	t.Fatalf("timed out waiting for UpdatePhase=%v (last=%v)", want, got)
}

func TestInAppUpdateCheckDownloadStageAndRestartFlow(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Setenv("LOCALAPPDATA", t.TempDir())
	}
	_, client := buildTestReleaseServer(t, "v0.2.0", "### What's New\n- In-app auto updater with SHA-256 verification\n- 8 bundled display languages\n- Empty worktree starter canvas")

	prefsPath := filepath.Join(t.TempDir(), "cove", "preferences.json")
	app, tester := newHeadlessApp(false, "zh-Hans")
	app.PrefsPath = prefsPath
	app.AppVersion = "v0.1.0"
	app.Updater = client

	var applied *updater.StagedUpdate
	quitCalled := false
	app.stageUpdateFunc = func(archivePath, version, _ string) (*updater.StagedUpdate, error) {
		fakeExec := filepath.Join(t.TempDir(), "Cove.app", "Contents", "MacOS", "Cove")
		return updater.StageUpdate(archivePath, version, fakeExec)
	}
	app.applyUpdateFunc = func(staged *updater.StagedUpdate) error {
		applied = staged
		return nil
	}
	app.quitAppFunc = func() {
		quitCalled = true
	}

	// Open Settings and toggle auto-updates off/on to verify preference persistence.
	app.OpenSettings()
	tester.Frame()
	if err := tester.Click("Toggle 自动检查更新"); err != nil {
		t.Fatalf("toggle auto-update switch off: %v", err)
	}
	if !app.DisableAutoUpdate {
		t.Fatalf("expected DisableAutoUpdate=true after toggle")
	}
	saved, err := config.Load(prefsPath)
	if err != nil || !saved.DisableAutoUpdate {
		t.Fatalf("expected DisableAutoUpdate persisted, got %+v err=%v", saved, err)
	}
	if err := tester.Click("Toggle 自动检查更新"); err != nil {
		t.Fatalf("toggle auto-update switch back on: %v", err)
	}

	// Trigger "检查更新" from Settings -> General.
	if err := tester.Click("检查更新"); err != nil {
		t.Fatalf("click 检查更新 in Settings: %v", err)
	}
	waitForUpdatePhase(t, app, UpdateAvailable)
	tester.Frame()
	tester.Advance(260 * time.Millisecond)
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, "cove-update-available-zh.png"), tester.Image())
	}

	// Dismiss modal with "稍后" and return to workspace -> sidebar pill appears.
	if err := tester.Click("稍后"); err != nil {
		t.Fatalf("click 稍后: %v", err)
	}
	app.closeSettings()
	tester.Frame()
	tester.Advance(260 * time.Millisecond)
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, "cove-update-sidebar-pill-zh.png"), tester.Image())
	}

	// Click sidebar update pill to reopen the modal, then download & verify.
	if err := tester.Click("更新 v0.2.0"); err != nil {
		t.Fatalf("click sidebar update pill: %v", err)
	}
	tester.Advance(260 * time.Millisecond)
	if err := tester.Click("下载并安装"); err != nil {
		t.Fatalf("click 下载并安装: %v", err)
	}
	waitForUpdatePhase(t, app, UpdateReady)
	tester.Frame()
	tester.Advance(260 * time.Millisecond)
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, "cove-update-ready-zh.png"), tester.Image())
	}

	// Click "重启并更新" -> calls applyUpdateFunc + quitAppFunc.
	if err := tester.Click("重启并更新"); err != nil {
		t.Fatalf("click 重启并更新: %v", err)
	}
	if applied == nil || applied.Version != "v0.2.0" || !applied.IsBundle {
		t.Fatalf("expected staged v0.2.0 bundle passed to applyUpdateFunc, got %+v", applied)
	}
	if !quitCalled {
		t.Fatalf("expected quitAppFunc to be called after applying update")
	}
	_ = os.RemoveAll(applied.StageDir)
}

func TestInAppUpdateSkipVersionAndUpToDate(t *testing.T) {
	_, client := buildTestReleaseServer(t, "v0.2.0", "- Bug fixes")

	prefsPath := filepath.Join(t.TempDir(), "cove", "preferences.json")
	app, tester := newHeadlessApp(false, "en")
	app.PrefsPath = prefsPath
	app.AppVersion = "v0.1.0"
	app.Updater = client

	app.CheckForUpdates(true)
	waitForUpdatePhase(t, app, UpdateAvailable)
	tester.Frame()
	tester.Advance(260 * time.Millisecond)

	if err := tester.Click("Skip Version"); err != nil {
		t.Fatalf("click Skip Version: %v", err)
	}
	if app.SkippedVersion != "v0.2.0" || app.Update.ModalOpen {
		t.Fatalf("expected SkippedVersion=v0.2.0 and modal closed, got skip=%q open=%v", app.SkippedVersion, app.Update.ModalOpen)
	}
	if app.shouldShowSidebarUpdatePill() {
		t.Fatalf("expected sidebar update pill hidden for skipped version")
	}

	// When already running v0.2.0, checking transitions cleanly to UpdateUpToDate.
	app.AppVersion = "v0.2.0"
	app.Update.Phase = UpdateIdle
	app.CheckForUpdates(true)
	waitForUpdatePhase(t, app, UpdateUpToDate)
	tester.Frame()
	tester.Advance(260 * time.Millisecond)
	if !tester.HasText("Cove is up to date") {
		t.Fatalf("expected 'Cove is up to date' text in modal")
	}
}
