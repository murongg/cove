package coveui

import (
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"cove/internal/agent"
	"cove/internal/config"
)

func TestCodexIsolationSetting(t *testing.T) {
	a, tester := newHeadlessApp(false, "en")
	t.Cleanup(a.Close)
	path := filepath.Join(t.TempDir(), "preferences.json")
	prefs := config.DefaultPreferences()
	if prefs.CodexIsolationOn() != (runtime.GOOS != "windows") {
		t.Fatal("unexpected isolation default")
	}
	prefs.IsolateCodex = boolPtr(true)
	a.ApplyPreferences(path, prefs)
	a.CLIStatus = agentQuotaTestCLIs()
	a.SettingsSection = settingsSecAgents
	a.OpenSettings()
	tester.Frame()
	th := &Thread{Provider: ProviderCodex}
	if !a.isolateCodex(th) || a.isolateCodex(&Thread{Provider: ProviderCodex, SessionID: "imported"}) || a.isolateCodex(&Thread{Provider: ProviderClaude}) {
		t.Fatal("unexpected initial routing")
	}
	th.CodexPrivate = true
	th.SessionID = "mock"
	th.ID = "mock-id"
	th.Workspace = WorkspaceQuick
	a.Threads = append(a.Threads, th)
	for _, enabled := range []bool{false, true} {
		if err := tester.Click("Isolate Codex sessions"); err != nil {
			t.Fatal(err)
		}
		tester.Frame()
		saved, err := config.Load(path)
		if err != nil || saved.CodexIsolationOn() != enabled {
			t.Fatalf("persist switch: %v, %v", saved.CodexIsolationOn(), err)
		}
		reopened := NewApp()
		reopened.DisableLiveTerminal()
		reopened.ApplyPreferences("", saved)
		restored := reopened.threadByID(th.ID)
		if restored == nil || !restored.CodexPrivate || reopened.IsolateCodex != enabled || config.LoadCodexIsolation(path) != enabled {
			t.Fatal("lost isolated session or preference on restart")
		}
		reopened.Close()
		if !a.isolateCodex(th) || a.isolateCodex(&Thread{Provider: ProviderCodex}) != enabled {
			t.Fatal("switch must only affect new sessions")
		}
	}
}

func TestCodexIsolationInteractive(t *testing.T) {
	mockCLIPath(t, ProviderCodex)
	root := t.TempDir()
	t.Setenv("CODEX_HOME", root)
	spec, err := agent.BuildInteractiveCommand(agent.RunRequest{Provider: agent.ProviderCodex, SessionID: "mock", CodexPrivate: true}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(spec.Env, "CODEX_HOME="+filepath.Join(root, "cove")) || !slices.Contains(spec.Command, "resume") || !slices.Contains(spec.Command, "mock") {
		t.Fatalf("isolated terminal: %+v", spec)
	}
}
