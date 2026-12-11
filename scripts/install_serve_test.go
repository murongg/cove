package scripts_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func installScriptPath(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs("install-serve.sh")
	if err != nil {
		t.Fatalf("resolve script path: %v", err)
	}
	return p
}

func makeTarGzArchive(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		hdr := &tar.Header{
			Name: name,
			Mode: 0o755,
			Size: int64(len(content)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write tar header %s: %v", name, err)
		}
		if _, err := tw.Write(content); err != nil {
			t.Fatalf("write tar body %s: %v", name, err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	return buf.Bytes()
}

func makeZipArchive(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		hdr := &zip.FileHeader{
			Name:   name,
			Method: zip.Deflate,
		}
		hdr.SetMode(0o755)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", name, err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatalf("write zip entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

type mockReleaseServer struct {
	server  *httptest.Server
	version string
}

func startMockReleaseServer(t *testing.T, version string, assets map[string][]byte, overrideChecksums string) *mockReleaseServer {
	t.Helper()
	var checksumLines []string
	for name, data := range assets {
		checksumLines = append(checksumLines, fmt.Sprintf("%s  %s", sha256Hex(data), name))
	}
	checksums := strings.Join(checksumLines, "\n") + "\n"
	if overrideChecksums != "" {
		checksums = overrideChecksums
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/releases/tag/"+version, http.StatusFound)
	})
	mux.HandleFunc("/releases/tag/"+version, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("release page"))
	})
	mux.HandleFunc("/releases/download/"+version+"/SHA256SUMS.txt", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(checksums))
	})
	for name, data := range assets {
		assetName := name
		assetData := data
		mux.HandleFunc("/releases/download/"+version+"/"+assetName, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(assetData)
		})
	}

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &mockReleaseServer{server: srv, version: version}
}

func syntheticBinaryScript(binName, version string) []byte {
	return []byte(fmt.Sprintf(`#!/usr/bin/env sh
if [ "${1:-}" = "--version" ]; then
  echo "%s %s"
  exit 0
fi
echo "synthetic %s $*"
`, binName, version, binName))
}

func syntheticCoveScript(version string) []byte {
	return syntheticBinaryScript("cove", version)
}

func runInstaller(t *testing.T, home string, extraEnv []string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("sh", append([]string{installScriptPath(t)}, args...)...)
	env := []string{
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"PATH=" + os.Getenv("PATH"),
		"USER=testuser",
	}
	env = append(env, extraEnv...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestInstallServeScriptSyntax(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script test skipped on Windows")
	}
	script := installScriptPath(t)
	out, err := exec.Command("sh", "-n", script).CombinedOutput()
	if err != nil {
		t.Fatalf("sh -n failed: %v\n%s", err, out)
	}
}

func TestInstallServeLinuxFlowAndUninstall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script test skipped on Windows")
	}
	version := "v9.9.1"
	assetName := fmt.Sprintf("Cove-%s-linux-amd64.tar.gz", version)
	archive := makeTarGzArchive(t, map[string][]byte{
		"cove":    syntheticCoveScript(version),
		"LICENSE": []byte("MIT"),
	})
	srv := startMockReleaseServer(t, version, map[string][]byte{assetName: archive}, "")

	home := t.TempDir()
	binDir := filepath.Join(home, "bin")
	repoDir := filepath.Join(home, "projects", "my repo %1")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}

	env := []string{
		"COVE_RELEASE_BASE_URL=" + srv.server.URL + "/releases",
		"COVE_OS=linux",
		"COVE_ARCH=amd64",
	}

	out, err := runInstaller(t, home, env,
		"--bin-dir", binDir,
		"--addr", "0.0.0.0:9420",
		"--host-name", `Lab "Box" \1`,
		"--repo", repoDir,
		"--no-tailscale",
		"--no-start",
	)
	if err != nil {
		t.Fatalf("install failed: %v\n%s", err, out)
	}

	binPath := filepath.Join(binDir, "cove")
	verOut, err := exec.Command(binPath, "--version").CombinedOutput()
	if err != nil {
		t.Fatalf("installed binary failed: %v\n%s", err, verOut)
	}
	if strings.TrimSpace(string(verOut)) != "cove "+version {
		t.Fatalf("unexpected version output: %q", string(verOut))
	}

	unitPath := filepath.Join(home, ".config", "systemd", "user", "cove-serve.service")
	unitBytes, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatalf("read systemd unit: %v", err)
	}
	unit := string(unitBytes)
	for _, want := range []string{
		`ExecStart=`,
		`--addr`,
		`0.0.0.0:9420`,
		`--host-name`,
		`"Lab \"Box\" \\1"`,
		`--no-tailscale`,
		`--repo`,
		`my repo %%1`,
		`Restart=on-failure`,
	} {
		if !strings.Contains(unit, want) {
			t.Fatalf("systemd unit missing %q:\n%s", want, unit)
		}
	}

	// Re-running without serve flags must upgrade the binary while preserving the existing unit file.
	v2 := "v9.9.2"
	assetV2 := fmt.Sprintf("Cove-%s-linux-amd64.tar.gz", v2)
	archiveV2 := makeTarGzArchive(t, map[string][]byte{
		"cove":    syntheticCoveScript(v2),
		"LICENSE": []byte("MIT"),
	})
	srv2 := startMockReleaseServer(t, v2, map[string][]byte{assetV2: archiveV2}, "")
	env2 := []string{
		"COVE_RELEASE_BASE_URL=" + srv2.server.URL + "/releases",
		"COVE_OS=linux",
		"COVE_ARCH=amd64",
	}

	out2, err := runInstaller(t, home, env2, "--bin-dir", binDir, "--no-start")
	if err != nil {
		t.Fatalf("upgrade failed: %v\n%s", err, out2)
	}
	verOut2, err := exec.Command(binPath, "--version").CombinedOutput()
	if err != nil {
		t.Fatalf("upgraded binary failed: %v\n%s", err, verOut2)
	}
	if strings.TrimSpace(string(verOut2)) != "cove "+v2 {
		t.Fatalf("unexpected upgraded version: %q", string(verOut2))
	}
	unitAfterUpgrade, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatalf("read unit after upgrade: %v", err)
	}
	if string(unitAfterUpgrade) != unit {
		t.Fatalf("expected upgrade without serve flags to preserve existing unit.\nbefore:\n%s\nafter:\n%s", unit, string(unitAfterUpgrade))
	}

	// Passing --reconfigure should rewrite the unit file with defaults.
	outReconf, err := runInstaller(t, home, env2, "--bin-dir", binDir, "--reconfigure", "--no-start")
	if err != nil {
		t.Fatalf("reconfigure failed: %v\n%s", err, outReconf)
	}
	unitReconf, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatalf("read unit after reconfigure: %v", err)
	}
	if !strings.Contains(string(unitReconf), "0.0.0.0:8420") || strings.Contains(string(unitReconf), "9420") {
		t.Fatalf("expected --reconfigure to reset unit to defaults:\n%s", string(unitReconf))
	}

	// Uninstall should remove binary and service file.
	uninstOut, err := runInstaller(t, home, env2, "--bin-dir", binDir, "--uninstall")
	if err != nil {
		t.Fatalf("uninstall failed: %v\n%s", err, uninstOut)
	}
	if _, err := os.Stat(binPath); !os.IsNotExist(err) {
		t.Fatalf("expected binary %s to be removed, stat err=%v", binPath, err)
	}
	if _, err := os.Stat(unitPath); !os.IsNotExist(err) {
		t.Fatalf("expected unit %s to be removed, stat err=%v", unitPath, err)
	}
}

func TestInstallServeMacOSFlowAndUninstall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script test skipped on Windows")
	}
	if _, err := exec.LookPath("unzip"); err != nil {
		if _, err2 := exec.LookPath("ditto"); err2 != nil {
			t.Skip("neither ditto nor unzip available")
		}
	}

	version := "v9.9.3"
	assetName := fmt.Sprintf("Cove-%s-macos-arm64.zip", version)
	archive := makeZipArchive(t, map[string][]byte{
		"Cove.app/Contents/MacOS/Cove":   syntheticCoveScript(version),
		"Cove.app/Contents/Info.plist":   []byte("<plist/>"),
		"Cove.app/Contents/Resources/OK": []byte("ok"),
	})
	srv := startMockReleaseServer(t, version, map[string][]byte{assetName: archive}, "")

	home := t.TempDir()
	binDir := filepath.Join(home, "bin")
	appDir := filepath.Join(home, "apps")
	repoDir := filepath.Join(home, "code", "r&d")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}

	env := []string{
		"COVE_RELEASE_BASE_URL=" + srv.server.URL + "/releases",
		"COVE_OS=darwin",
		"COVE_ARCH=arm64",
		"COVE_APP_DIR=" + appDir,
	}

	out, err := runInstaller(t, home, env,
		"--bin-dir", binDir,
		"--version", version,
		"--host-name", `Mini's <1> & "Co"`,
		"--repo", repoDir,
		"--no-start",
	)
	if err != nil {
		t.Fatalf("macOS install failed: %v\n%s", err, out)
	}

	binPath := filepath.Join(binDir, "cove")
	target, err := os.Readlink(binPath)
	if err != nil {
		t.Fatalf("expected symlink at %s: %v", binPath, err)
	}
	wantTarget := filepath.Join(appDir, "Cove.app", "Contents", "MacOS", "Cove")
	if target != wantTarget {
		t.Fatalf("symlink target = %q, want %q", target, wantTarget)
	}

	verOut, err := exec.Command(binPath, "--version").CombinedOutput()
	if err != nil {
		t.Fatalf("installed macOS binary failed: %v\n%s", err, verOut)
	}
	if strings.TrimSpace(string(verOut)) != "cove "+version {
		t.Fatalf("unexpected version output: %q", string(verOut))
	}

	plistPath := filepath.Join(home, "Library", "LaunchAgents", "dev.cove.serve.plist")
	plistBytes, err := os.ReadFile(plistPath)
	if err != nil {
		t.Fatalf("read launchd plist: %v", err)
	}
	plist := string(plistBytes)
	for _, want := range []string{
		`<string>dev.cove.serve</string>`,
		`<string>` + wantTarget + `</string>`,
		`<string>Mini&apos;s &lt;1&gt; &amp; &quot;Co&quot;</string>`,
		`<string>` + filepath.Join(home, "code", "r&amp;d") + `</string>`,
		`<key>KeepAlive</key>`,
	} {
		if !strings.Contains(plist, want) {
			t.Fatalf("launchd plist missing %q:\n%s", want, plist)
		}
	}

	uninstOut, err := runInstaller(t, home, env, "--bin-dir", binDir, "--uninstall")
	if err != nil {
		t.Fatalf("macOS uninstall failed: %v\n%s", err, uninstOut)
	}
	for _, removed := range []string{binPath, filepath.Join(appDir, "Cove.app"), plistPath} {
		if _, err := os.Lstat(removed); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be removed, lstat err=%v", removed, err)
		}
	}
}

func TestInstallServeRejectsBadChecksum(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script test skipped on Windows")
	}
	version := "v9.9.4"
	assetName := fmt.Sprintf("Cove-%s-linux-amd64.tar.gz", version)
	archive := makeTarGzArchive(t, map[string][]byte{
		"cove": syntheticCoveScript(version),
	})
	badSums := fmt.Sprintf("%s  %s\n", strings.Repeat("0", 64), assetName)
	srv := startMockReleaseServer(t, version, map[string][]byte{assetName: archive}, badSums)

	home := t.TempDir()
	binDir := filepath.Join(home, "bin")
	env := []string{
		"COVE_RELEASE_BASE_URL=" + srv.server.URL + "/releases",
		"COVE_OS=linux",
		"COVE_ARCH=amd64",
	}

	out, err := runInstaller(t, home, env, "--bin-dir", binDir, "--no-service")
	if err == nil {
		t.Fatalf("expected checksum mismatch to fail, output:\n%s", out)
	}
	if !strings.Contains(strings.ToLower(out), "checksum") && !strings.Contains(strings.ToLower(out), "sha256") {
		t.Fatalf("expected checksum error message, got:\n%s", out)
	}
	if _, statErr := os.Stat(filepath.Join(binDir, "cove")); !os.IsNotExist(statErr) {
		t.Fatalf("binary must not be installed on checksum mismatch")
	}
}

func TestInstallServeNoServiceAndAPIFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script test skipped on Windows")
	}
	version := "v9.9.5"
	assetName := fmt.Sprintf("Cove-%s-linux-arm64.tar.gz", version)
	archive := makeTarGzArchive(t, map[string][]byte{
		"cove": syntheticCoveScript(version),
	})
	sums := fmt.Sprintf("%s  %s\n", sha256Hex(archive), assetName)

	mux := http.NewServeMux()
	// /releases/latest returns 200 without /tag/ redirect so the script must fall back to API JSON.
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/api/repos/acme/cove/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"tag_name": "%s"}`, version)
	})
	mux.HandleFunc("/releases/download/"+version+"/SHA256SUMS.txt", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(sums))
	})
	mux.HandleFunc("/releases/download/"+version+"/"+assetName, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	home := t.TempDir()
	binDir := filepath.Join(home, "bin")
	env := []string{
		"COVE_REPO=acme/cove",
		"COVE_RELEASE_BASE_URL=" + srv.URL + "/releases",
		"COVE_API_URL=" + srv.URL + "/api",
		"COVE_OS=linux",
		"COVE_ARCH=arm64",
	}

	out, err := runInstaller(t, home, env, "--bin-dir", binDir, "--no-service")
	if err != nil {
		t.Fatalf("--no-service install failed: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(binDir, "cove")); err != nil {
		t.Fatalf("expected binary installed: %v", err)
	}
	unitPath := filepath.Join(home, ".config", "systemd", "user", "cove-serve.service")
	if _, err := os.Stat(unitPath); !os.IsNotExist(err) {
		t.Fatalf("expected no systemd unit when --no-service is set")
	}
}

func findPowerShell(t *testing.T) []string {
	t.Helper()
	var shells []string
	if runtime.GOOS == "windows" {
		if p, err := exec.LookPath("powershell.exe"); err == nil {
			shells = append(shells, p)
		}
	}
	if p, err := exec.LookPath("pwsh"); err == nil {
		shells = append(shells, p)
	}
	if len(shells) == 0 {
		t.Skip("no PowerShell interpreter (powershell.exe / pwsh) found on PATH")
	}
	return shells
}

func runWindowsInstaller(t *testing.T, shellPath string, extraEnv []string, args ...string) (string, error) {
	t.Helper()
	scriptPath, err := filepath.Abs("install-serve.ps1")
	if err != nil {
		t.Fatalf("resolve ps1 path: %v", err)
	}
	cmdArgs := []string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", scriptPath}
	cmdArgs = append(cmdArgs, args...)
	cmd := exec.Command(shellPath, cmdArgs...)
	cmd.Env = append(os.Environ(), extraEnv...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestInstallServeWindowsFlowAndUninstall(t *testing.T) {
	shells := findPowerShell(t)
	for _, shellPath := range shells {
		shellPath := shellPath
		t.Run(filepath.Base(shellPath), func(t *testing.T) {
			version := "v9.9.6"
			assetName := fmt.Sprintf("Cove-%s-windows-amd64.zip", version)
			exeV1 := []byte("synthetic-windows-exe-v1")
			archive := makeZipArchive(t, map[string][]byte{
				"Cove.exe": exeV1,
				"LICENSE":  []byte("MIT"),
			})
			srv := startMockReleaseServer(t, version, map[string][]byte{assetName: archive}, "")

			root := t.TempDir()
			installDir := filepath.Join(root, "Programs", "Cove")
			dataDir := filepath.Join(root, "Data")
			repoDir := filepath.Join(root, "my projects", "cove demo")
			if err := os.MkdirAll(repoDir, 0o755); err != nil {
				t.Fatal(err)
			}

			env := []string{
				"COVE_RELEASE_BASE_URL=" + srv.server.URL + "/releases",
				"COVE_ARCH=amd64",
			}

			out, err := runWindowsInstaller(t, shellPath, env,
				"-InstallDir", installDir,
				"-DataDir", dataDir,
				"-Addr", "0.0.0.0:9420",
				"-HostName", "Lab 'Win' Box",
				"-Repo", repoDir,
				"-NoTailscale",
				"-NoStart",
				"-NoPath",
			)
			if err != nil {
				t.Fatalf("Windows install failed: %v\n%s", err, out)
			}

			exePath := filepath.Join(installDir, "Cove.exe")
			gotExe, err := os.ReadFile(exePath)
			if err != nil {
				t.Fatalf("read installed Cove.exe: %v", err)
			}
			if !bytes.Equal(gotExe, exeV1) {
				t.Fatalf("installed Cove.exe mismatch: got %q, want %q", gotExe, exeV1)
			}

			launcherPath := filepath.Join(dataDir, "run-cove-serve.ps1")
			launcherBytes, err := os.ReadFile(launcherPath)
			if err != nil {
				t.Fatalf("read launcher script: %v", err)
			}
			launcher := string(launcherBytes)
			for _, want := range []string{
				`--addr 0.0.0.0:9420`,
				`--host-name "Lab ''Win'' Box"`,
				`--no-tailscale`,
				`--repo "` + repoDir + `"`,
				`-RedirectStandardOutput`,
			} {
				if !strings.Contains(launcher, want) {
					t.Fatalf("launcher script missing %q:\n%s", want, launcher)
				}
			}

			// Flagless upgrade should update Cove.exe while preserving existing launcher config.
			v2 := "v9.9.7"
			assetV2 := fmt.Sprintf("Cove-%s-windows-amd64.zip", v2)
			exeV2 := []byte("synthetic-windows-exe-v2")
			archiveV2 := makeZipArchive(t, map[string][]byte{
				"Cove.exe": exeV2,
				"LICENSE":  []byte("MIT"),
			})
			srv2 := startMockReleaseServer(t, v2, map[string][]byte{assetV2: archiveV2}, "")
			env2 := []string{
				"COVE_RELEASE_BASE_URL=" + srv2.server.URL + "/releases",
				"COVE_ARCH=amd64",
			}

			out2, err := runWindowsInstaller(t, shellPath, env2,
				"-InstallDir", installDir,
				"-DataDir", dataDir,
				"-NoStart",
				"-NoPath",
			)
			if err != nil {
				t.Fatalf("Windows upgrade failed: %v\n%s", err, out2)
			}
			gotExe2, err := os.ReadFile(exePath)
			if err != nil {
				t.Fatalf("read upgraded Cove.exe: %v", err)
			}
			if !bytes.Equal(gotExe2, exeV2) {
				t.Fatalf("upgraded Cove.exe mismatch: got %q, want %q", gotExe2, exeV2)
			}
			launcherAfterUpgrade, err := os.ReadFile(launcherPath)
			if err != nil {
				t.Fatalf("read launcher after upgrade: %v", err)
			}
			if string(launcherAfterUpgrade) != launcher {
				t.Fatalf("expected flagless upgrade to preserve launcher.\nbefore:\n%s\nafter:\n%s", launcher, string(launcherAfterUpgrade))
			}

			// -Reconfigure should rewrite the launcher with default arguments.
			outReconf, err := runWindowsInstaller(t, shellPath, env2,
				"-InstallDir", installDir,
				"-DataDir", dataDir,
				"-Reconfigure",
				"-NoStart",
				"-NoPath",
			)
			if err != nil {
				t.Fatalf("Windows reconfigure failed: %v\n%s", err, outReconf)
			}
			launcherReconf, err := os.ReadFile(launcherPath)
			if err != nil {
				t.Fatalf("read reconfigured launcher: %v", err)
			}
			if !strings.Contains(string(launcherReconf), "--addr 0.0.0.0:8420") || strings.Contains(string(launcherReconf), "9420") {
				t.Fatalf("expected -Reconfigure to reset launcher to defaults:\n%s", string(launcherReconf))
			}

			// Uninstall should remove Cove.exe, LICENSE, and launcher script.
			uninstOut, err := runWindowsInstaller(t, shellPath, env2,
				"-InstallDir", installDir,
				"-DataDir", dataDir,
				"-Uninstall",
				"-NoPath",
			)
			if err != nil {
				t.Fatalf("Windows uninstall failed: %v\n%s", err, uninstOut)
			}
			for _, removed := range []string{exePath, launcherPath} {
				if _, err := os.Stat(removed); !os.IsNotExist(err) {
					t.Fatalf("expected %s to be removed, stat err=%v", removed, err)
				}
			}
		})
	}
}

func TestInstallServeWindowsRejectsBadChecksum(t *testing.T) {
	shells := findPowerShell(t)
	shellPath := shells[0]

	version := "v9.9.8"
	assetName := fmt.Sprintf("Cove-%s-windows-amd64.zip", version)
	archive := makeZipArchive(t, map[string][]byte{
		"Cove.exe": []byte("tampered"),
	})
	badSums := fmt.Sprintf("%s  %s\n", strings.Repeat("0", 64), assetName)
	srv := startMockReleaseServer(t, version, map[string][]byte{assetName: archive}, badSums)

	root := t.TempDir()
	installDir := filepath.Join(root, "Cove")
	dataDir := filepath.Join(root, "Data")
	env := []string{
		"COVE_RELEASE_BASE_URL=" + srv.server.URL + "/releases",
		"COVE_ARCH=amd64",
	}

	out, err := runWindowsInstaller(t, shellPath, env,
		"-InstallDir", installDir,
		"-DataDir", dataDir,
		"-NoService",
		"-NoPath",
	)
	if err == nil {
		t.Fatalf("expected checksum mismatch to fail, output:\n%s", out)
	}
	if !strings.Contains(strings.ToLower(out), "checksum") && !strings.Contains(strings.ToLower(out), "sha-256") {
		t.Fatalf("expected checksum error message, got:\n%s", out)
	}
	if _, statErr := os.Stat(filepath.Join(installDir, "Cove.exe")); !os.IsNotExist(statErr) {
		t.Fatalf("Cove.exe must not be installed on checksum mismatch")
	}
}

func TestInstallServePrefersHeadlessPackageOnLinuxAndMacOS(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script test skipped on Windows")
	}
	for _, tc := range []struct {
		name      string
		osName    string
		arch      string
		assetName string
	}{
		{"linux-amd64", "linux", "amd64", "cove-serve-v9.10.0-linux-amd64.tar.gz"},
		{"macos-arm64", "darwin", "arm64", "cove-serve-v9.10.0-macos-arm64.tar.gz"},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			version := "v9.10.0"
			headlessArchive := makeTarGzArchive(t, map[string][]byte{
				"cove-serve": syntheticBinaryScript("cove-serve", version),
				"LICENSE":    []byte("MIT"),
			})
			// Include both headless and full assets in SHA256SUMS.txt; installer must pick headless.
			fullAsset := fmt.Sprintf("Cove-%s-%s-%s.tar.gz", version, tc.osName, tc.arch)
			if tc.osName == "darwin" {
				fullAsset = fmt.Sprintf("Cove-%s-macos-%s.zip", version, tc.arch)
			}
			srv := startMockReleaseServer(t, version, map[string][]byte{
				tc.assetName: headlessArchive,
				fullAsset:    []byte("should-not-be-used"),
			}, "")

			home := t.TempDir()
			binDir := filepath.Join(home, "bin")
			env := []string{
				"COVE_RELEASE_BASE_URL=" + srv.server.URL + "/releases",
				"COVE_OS=" + tc.osName,
				"COVE_ARCH=" + tc.arch,
			}

			out, err := runInstaller(t, home, env, "--bin-dir", binDir, "--addr", "127.0.0.1:8420", "--no-start")
			if err != nil {
				t.Fatalf("headless install failed: %v\n%s", err, out)
			}

			binPath := filepath.Join(binDir, "cove-serve")
			verOut, err := exec.Command(binPath, "--version").CombinedOutput()
			if err != nil {
				t.Fatalf("installed cove-serve failed: %v\n%s", err, verOut)
			}
			if strings.TrimSpace(string(verOut)) != "cove-serve "+version {
				t.Fatalf("unexpected version output: %q", string(verOut))
			}

			if tc.osName == "linux" {
				unit, err := os.ReadFile(filepath.Join(home, ".config", "systemd", "user", "cove-serve.service"))
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(string(unit), binPath+" --addr 127.0.0.1:8420") {
					t.Fatalf("expected systemd unit to run cove-serve directly:\n%s", string(unit))
				}
			} else {
				plist, err := os.ReadFile(filepath.Join(home, "Library", "LaunchAgents", "dev.cove.serve.plist"))
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(string(plist), "<string>"+binPath+"</string>") || strings.Contains(string(plist), "<string>serve</string>") {
					t.Fatalf("expected launchd plist to run standalone cove-serve directly:\n%s", string(plist))
				}
			}

			if uninstOut, err := runInstaller(t, home, env, "--bin-dir", binDir, "--uninstall"); err != nil {
				t.Fatalf("uninstall failed: %v\n%s", err, uninstOut)
			}
			if _, err := os.Stat(binPath); !os.IsNotExist(err) {
				t.Fatalf("expected %s to be removed", binPath)
			}
		})
	}
}

func TestInstallServeWindowsPrefersHeadlessPackageAndPreservesDesktop(t *testing.T) {
	shells := findPowerShell(t)
	shellPath := shells[0]

	version := "v9.10.1"
	headlessAsset := fmt.Sprintf("cove-serve-%s-windows-arm64.zip", version)
	exeBytes := []byte("synthetic-headless-arm64-exe")
	headlessArchive := makeZipArchive(t, map[string][]byte{
		"cove-serve.exe": exeBytes,
		"LICENSE":        []byte("MIT"),
	})
	srv := startMockReleaseServer(t, version, map[string][]byte{
		headlessAsset: headlessArchive,
		fmt.Sprintf("Cove-%s-windows-amd64.zip", version): []byte("should-not-be-used"),
	}, "")

	root := t.TempDir()
	installDir := filepath.Join(root, "Programs", "Cove")
	dataDir := filepath.Join(root, "Data")
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Simulate a pre-existing desktop Cove.exe that must remain intact during headless install/uninstall.
	desktopExe := filepath.Join(installDir, "Cove.exe")
	if err := os.WriteFile(desktopExe, []byte("desktop-cove"), 0o755); err != nil {
		t.Fatal(err)
	}

	env := []string{
		"COVE_RELEASE_BASE_URL=" + srv.server.URL + "/releases",
		"COVE_ARCH=arm64",
	}

	out, err := runWindowsInstaller(t, shellPath, env,
		"-InstallDir", installDir,
		"-DataDir", dataDir,
		"-Addr", "127.0.0.1:8420",
		"-NoStart",
		"-NoPath",
	)
	if err != nil {
		t.Fatalf("Windows headless install failed: %v\n%s", err, out)
	}

	headlessExe := filepath.Join(installDir, "cove-serve.exe")
	got, err := os.ReadFile(headlessExe)
	if err != nil {
		t.Fatalf("read cove-serve.exe: %v", err)
	}
	if !bytes.Equal(got, exeBytes) {
		t.Fatalf("cove-serve.exe content mismatch: got %q, want %q", got, exeBytes)
	}

	launcher, err := os.ReadFile(filepath.Join(dataDir, "run-cove-serve.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(launcher), "cove-serve.exe") || strings.Contains(string(launcher), "'serve ") {
		t.Fatalf("expected launcher to invoke cove-serve.exe directly:\n%s", string(launcher))
	}

	if uninstOut, err := runWindowsInstaller(t, shellPath, env,
		"-InstallDir", installDir,
		"-DataDir", dataDir,
		"-Uninstall",
		"-NoPath",
	); err != nil {
		t.Fatalf("Windows headless uninstall failed: %v\n%s", err, uninstOut)
	}
	if _, err := os.Stat(headlessExe); !os.IsNotExist(err) {
		t.Fatalf("expected cove-serve.exe to be removed")
	}
	if _, err := os.Stat(desktopExe); err != nil {
		t.Fatalf("expected coexisting desktop Cove.exe to be preserved: %v", err)
	}
}
