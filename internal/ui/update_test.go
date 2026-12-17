package coveui

import (
	"archive/zip"
	"bytes"
	"context"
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
	"cove/internal/remote"
	"cove/internal/updater"

	"github.com/egoist/mygo/ui"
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

func waitForUpdatePhase(t *testing.T, app *App, tester *ui.Tester, want UpdatePhase) {
	t.Helper()
	frameUntil(t, tester, fmt.Sprintf("software update phase %v", want), func() bool {
		if app.Update.Phase == UpdateError && want != UpdateError {
			t.Fatalf("unexpected UpdateError while waiting for %v: %s", want, app.Update.ErrorMsg)
		}
		return app.Update.Phase == want
	})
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
	autoUpdToggle := app.tf("settings.toggleOption", map[string]any{"label": app.t("settings.general.autoUpdate")})
	if err := tester.Click(autoUpdToggle); err != nil {
		t.Fatalf("toggle auto-update switch off: %v", err)
	}
	if !app.DisableAutoUpdate {
		t.Fatalf("expected DisableAutoUpdate=true after toggle")
	}
	saved, err := config.Load(prefsPath)
	if err != nil || !saved.DisableAutoUpdate {
		t.Fatalf("expected DisableAutoUpdate persisted, got %+v err=%v", saved, err)
	}
	if err := tester.Click(autoUpdToggle); err != nil {
		t.Fatalf("toggle auto-update switch back on: %v", err)
	}

	// Trigger "检查更新" from Settings -> General.
	if err := tester.Click("检查更新"); err != nil {
		t.Fatalf("click 检查更新 in Settings: %v", err)
	}
	waitForUpdatePhase(t, app, tester, UpdateAvailable)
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
	waitForUpdatePhase(t, app, tester, UpdateReady)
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
	waitForUpdatePhase(t, app, tester, UpdateAvailable)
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
	waitForUpdatePhase(t, app, tester, UpdateUpToDate)
	tester.Frame()
	tester.Advance(260 * time.Millisecond)
	if !tester.HasText("Cove is up to date") {
		t.Fatalf("expected 'Cove is up to date' text in modal")
	}
}

func TestInAppUpdatePreflightActiveRunsAndStopRuns(t *testing.T) {
	_, client := buildTestReleaseServer(t, "v0.2.0", "- Bug fixes")

	app, tester := newHeadlessApp(false, "zh-Hans")
	app.AppVersion = "v0.1.0"
	app.Updater = client

	var applied *updater.StagedUpdate
	quitCalled := false
	app.checkResidentUpdateFunc = func(context.Context) (remote.SyncStatus, error) {
		return remote.SyncStatus{
			ServiceVersion: "v0.1.0",
			DesktopManaged: true,
			ActiveRuns:     2,
		}, nil
	}
	app.applyUpdateFunc = func(staged *updater.StagedUpdate) error {
		applied = staged
		return nil
	}
	app.quitAppFunc = func() {
		quitCalled = true
	}

	app.Update.ModalOpen = true
	app.Update.Phase = UpdateReady
	app.Update.Staged = &updater.StagedUpdate{
		Version:    "v0.2.0",
		StageDir:   t.TempDir(),
		NewPath:    "/tmp/Cove.app",
		TargetPath: "/Applications/Cove.app",
		IsBundle:   true,
	}
	app.Sync()
	tester.Frame()
	tester.Advance(260 * time.Millisecond)

	// Clicking "重启并更新" with active background turns must NOT quit silently.
	if err := tester.Click("重启并更新"); err != nil {
		t.Fatalf("click 重启并更新: %v", err)
	}
	frameUntil(t, tester, "busy warning shown", func() bool {
		return app.Update.ActiveRuns == 2 && !app.Update.Applying
	})
	tester.Frame()
	tester.Advance(260 * time.Millisecond)
	if applied != nil || quitCalled {
		t.Fatalf("update proceeded while 2 runs were active: applied=%+v quit=%v", applied, quitCalled)
	}
	if !tester.HasText("停止任务并更新") {
		t.Fatalf("expected stop-and-update confirmation button when runs are active")
	}
	if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
		savePNG(t, filepath.Join(dir, "cove-update-busy-light-zh.png"), tester.Image())
		app.ThemeMode = 2
		app.Sync()
		tester.Frame()
		tester.Advance(260 * time.Millisecond)
		savePNG(t, filepath.Join(dir, "cove-update-busy-dark-zh.png"), tester.Image())
		app.ThemeMode = 1
		app.Sync()
		tester.Frame()
	}

	// Explicit confirmation passes StopActiveRuns=true and quits cleanly.
	if err := tester.Click("停止任务并更新"); err != nil {
		t.Fatalf("click 停止任务并更新: %v", err)
	}
	frameUntil(t, tester, "force update applied", func() bool {
		return applied != nil && quitCalled
	})
	if !applied.StopActiveRuns {
		t.Fatalf("expected StopActiveRuns=true after explicit confirmation, got %+v", applied)
	}
}

func TestInAppUpdatePreflightExternalServiceBlocksRestart(t *testing.T) {
	app, tester := newHeadlessApp(false, "en")
	app.AppVersion = "v0.1.0"

	var applied *updater.StagedUpdate
	quitCalled := false
	app.checkResidentUpdateFunc = func(context.Context) (remote.SyncStatus, error) {
		return remote.SyncStatus{
			ServiceVersion: "v0.1.0",
			DesktopManaged: false,
		}, nil
	}
	app.applyUpdateFunc = func(staged *updater.StagedUpdate) error {
		applied = staged
		return nil
	}
	app.quitAppFunc = func() {
		quitCalled = true
	}

	app.Update.ModalOpen = true
	app.Update.Phase = UpdateReady
	app.Update.Staged = &updater.StagedUpdate{
		Version:    "v0.2.0",
		StageDir:   t.TempDir(),
		NewPath:    "/tmp/Cove.app",
		TargetPath: "/Applications/Cove.app",
		IsBundle:   true,
	}
	app.Sync()
	tester.Frame()
	tester.Advance(260 * time.Millisecond)

	if err := tester.Click("Restart & Update"); err != nil {
		t.Fatalf("click Restart & Update: %v", err)
	}
	frameUntil(t, tester, "external service warning shown", func() bool {
		return app.Update.ExternalService && !app.Update.Applying
	})
	tester.Frame()
	if applied != nil || quitCalled {
		t.Fatalf("update proceeded while external service was running: applied=%+v quit=%v", applied, quitCalled)
	}
	if !tester.HasText("cove serve") {
		t.Fatalf("expected external service guidance in update modal")
	}
}
