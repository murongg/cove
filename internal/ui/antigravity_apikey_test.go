package coveui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cove/internal/agent"
	"cove/internal/config"
)

func TestAntigravityAPIKeySettingsUI(t *testing.T) {
	for _, tc := range []struct {
		name, locale string
		dark         bool
	}{
		{"light-zh", "zh-Hans", false},
		{"dark-zh", "zh-Hans", true},
		{"light-en", "en", false},
		{"dark-en", "en", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, tt := newHeadlessApp(tc.dark, tc.locale)
			defer a.Close()

			prefsPath := filepath.Join(t.TempDir(), "cove", "preferences.json")
			a.PrefsPath = prefsPath
			a.CLIStatus = make(map[agent.Provider]agent.CLIStatus, len(availableModels))
			for _, m := range availableModels {
				a.CLIStatus[agent.Provider(m.Provider)] = agent.CLIStatus{Installed: false}
			}
			a.CLIStatus[agent.ProviderAntigravity] = agent.CLIStatus{
				Installed: true,
				Path:      "/usr/local/bin/agy",
			}
			a.CLIAuth = map[agent.Provider]agent.AuthStatus{
				agent.ProviderAntigravity: {Provider: agent.ProviderAntigravity, State: agent.AuthStateAuthenticated},
			}
			a.EnabledAgents[ProviderAntigravity] = true
			a.Sync()

			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
			}
			flushPrefs := func() {
				t.Helper()
				done := make(chan error, 1)
				a.savePreferencesAfter(func(err error) { done <- err })
				if err := <-done; err != nil {
					t.Fatalf("savePreferencesAfter: %v", err)
				}
			}

			click(a.t("agents.title"))
			click("Antigravity")
			if got := a.selectedAgentProvider().Provider; got != ProviderAntigravity {
				t.Fatalf("expected Antigravity selected, got %q", got)
			}
			if !tt.HasText(a.t("settings.agents.antigravityAPIKeyTitle")) {
				t.Fatal("expected Gemini API Key section on Antigravity profile")
			}

			// 1. Save a Gemini API key via the input & Save button.
			const firstKey = "AIzaSyTestExampleKey9876"
			a.sig.antigravityAPIKeyDraft.Set(firstKey)
			tt.Frame()
			click(a.t("settings.agents.antigravityAPIKeySave"))
			flushPrefs()

			if !a.AntigravityUseAPIKey {
				t.Fatal("expected saving first Gemini API key to enable API key mode")
			}
			if a.AntigravityAPIKey != firstKey {
				t.Fatalf("AntigravityAPIKey = %q, want %q", a.AntigravityAPIKey, firstKey)
			}
			if !tt.HasText(maskAntigravityAPIKey(firstKey)) {
				t.Fatalf("expected masked key %q in UI", maskAntigravityAPIKey(firstKey))
			}
			if tt.HasText(firstKey) {
				t.Fatal("plaintext API key must not remain visible after save")
			}
			if !tt.HasText(a.t("settings.agents.antigravityAPIKeyBadge")) {
				t.Fatal("expected API key auth badge when enabled")
			}

			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "agents-antigravity-apikey-"+tc.name+".png"), tt.Image())
			}

			// Verify secret file & preferences.json isolation.
			rawPrefs, err := os.ReadFile(prefsPath)
			if err != nil {
				t.Fatalf("read preferences.json: %v", err)
			}
			if strings.Contains(string(rawPrefs), firstKey) {
				t.Fatal("preferences.json must never contain the Gemini API key")
			}
			storedKey, err := config.LoadAntigravityAPIKey(config.AntigravityAPIKeyPath(prefsPath))
			if err != nil || storedKey != firstKey {
				t.Fatalf("LoadAntigravityAPIKey = (%q, %v), want (%q, nil)", storedKey, err, firstKey)
			}

			// Verify RunRequest receives AuthMode + GEMINI_API_KEY while enabled.
			req := agent.RunRequest{Provider: agent.ProviderAntigravity, Environment: []string{"PATH=/usr/bin"}}
			a.applyAntigravityAuth(&req)
			if req.AuthMode != agent.AuthModeGeminiAPIKey {
				t.Fatalf("req.AuthMode = %q, want %q", req.AuthMode, agent.AuthModeGeminiAPIKey)
			}
			if !strings.Contains(strings.Join(req.Environment, "\n"), "GEMINI_API_KEY="+firstKey) {
				t.Fatalf("expected GEMINI_API_KEY in req.Environment, got %v", req.Environment)
			}

			// 2. Toggle OFF preserves the saved key but stops applying API key auth.
			click(a.t("settings.agents.antigravityAPIKeyToggle"))
			flushPrefs()
			if a.AntigravityUseAPIKey {
				t.Fatal("expected toggle to disable API key mode")
			}
			if a.AntigravityAPIKey != firstKey {
				t.Fatal("expected disabling toggle to retain saved key")
			}
			reqOff := agent.RunRequest{Provider: agent.ProviderAntigravity}
			a.applyAntigravityAuth(&reqOff)
			if reqOff.AuthMode != agent.AuthModeOAuthPersonal || len(reqOff.Environment) != 0 {
				t.Fatalf("expected oauth-personal auth without API key when toggled off, got mode=%q env=%v", reqOff.AuthMode, reqOff.Environment)
			}

			// 3. Toggle ON, then replace key and verify reload persistence.
			click(a.t("settings.agents.antigravityAPIKeyToggle"))
			flushPrefs()
			click(a.t("settings.agents.antigravityAPIKeyReplace"))
			const secondKey = "AIzaSyRotatedKey1234"
			a.sig.antigravityAPIKeyDraft.Set(secondKey)
			tt.Frame()
			click(a.t("settings.agents.antigravityAPIKeySave"))
			flushPrefs()

			loadedPrefs, err := config.Load(prefsPath)
			if err != nil {
				t.Fatalf("config.Load: %v", err)
			}
			reloaded := NewApp()
			reloaded.DisableLiveTerminal()
			reloaded.ApplyPreferences(prefsPath, loadedPrefs)
			defer reloaded.Close()
			if !reloaded.AntigravityUseAPIKey || reloaded.AntigravityAPIKey != secondKey {
				t.Fatalf("reloaded app = (use=%v, key=%q), want (true, %q)", reloaded.AntigravityUseAPIKey, reloaded.AntigravityAPIKey, secondKey)
			}

			// 4. Delete key clears stored secret and reverts to Google account auth.
			click(a.t("settings.agents.antigravityAPIKeyDelete"))
			flushPrefs()
			if a.AntigravityUseAPIKey || a.AntigravityAPIKey != "" {
				t.Fatalf("expected cleared state, got use=%v key=%q", a.AntigravityUseAPIKey, a.AntigravityAPIKey)
			}
			if _, err := os.Stat(config.AntigravityAPIKeyPath(prefsPath)); !os.IsNotExist(err) {
				t.Fatalf("expected deleted key file, err=%v", err)
			}
		})
	}
}
