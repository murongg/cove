package remote

import (
	"encoding/xml"
	"io"
	"strings"
	"testing"
)

func assertValidXML(t *testing.T, doc string) {
	t.Helper()
	dec := xml.NewDecoder(strings.NewReader(doc))
	for {
		_, err := dec.Token()
		if err == io.EOF {
			return
		}
		if err != nil {
			t.Fatalf("invalid XML plist: %v\n%s", err, doc)
		}
	}
}

func TestCoreLaunchAgentPlistForwardsRequiredEnvVars(t *testing.T) {
	client := &DesktopClient{
		root:       `/tmp/cove & dev/bg<1>`,
		executable: `/Applications/Cove's "Dev"/cove`,
	}

	emptyLabel, emptyPlist := client.renderLaunchAgentPlist(func(string) string { return "" })
	assertValidXML(t, emptyPlist)
	if !strings.HasPrefix(emptyLabel, "dev.cove.core.") {
		t.Fatalf("unexpected label %q", emptyLabel)
	}
	if !strings.Contains(emptyPlist, "<dict></dict>") {
		t.Fatalf("expected empty EnvironmentVariables dict when no vars set:\n%s", emptyPlist)
	}

	// Deterministic label when called again with the same environment.
	if againLabel, _ := client.renderLaunchAgentPlist(func(string) string { return "" }); againLabel != emptyLabel {
		t.Fatalf("label not deterministic: %q vs %q", emptyLabel, againLabel)
	}

	env := map[string]string{
		"COVE_PREFS_PATH":       "/tmp/a&b/preferences.json",
		"COVE_BOTS_DIR":         "/tmp/a&b/bots",
		"COVE_DISABLE_KEYCHAIN": "1",
		"COVE_BIN":              "/opt/cove/bin/cove",
		"HTTP_PROXY":            "http://proxy.local:8080",
		"HTTPS_PROXY":           "http://proxy.local:8443?a=1&b=2",
		"ALL_PROXY":             "socks5://proxy.local:1080",
		"NO_PROXY":              "localhost,127.0.0.1",
		"http_proxy":            "http://lower.local:8080",
		"https_proxy":           "http://lower.local:8443",
		"all_proxy":             "socks5://lower.local:1080",
		"no_proxy":              "127.0.0.1",
		"CLAUDE_CONFIG_DIR":     "/tmp/claude<cfg>",
		"CODEX_HOME":            "/tmp/codex-home",
		"ANTHROPIC_BASE_URL":    "https://anthropic.proxy.local/v1",
		"OPENAI_BASE_URL":       "https://openai.proxy.local/v1",
		"PI_CODING_AGENT_DIR":   "/tmp/pi-agent",
		"OPENCODE_CONFIG":       "/tmp/opencode/config.json",
		"OPENCODE_CONFIG_DIR":   "/tmp/opencode",
		// Secrets and unrelated vars must never be written into the plist.
		"ANTHROPIC_API_KEY": "sk-synthetic-secret",
		"OPENAI_API_KEY":    "sk-synthetic-openai",
		"COVE_RELAY_SECRET": "relay-secret",
		"UNRELATED_ENV":     "should-not-appear",
	}

	envLabel, envPlist := client.renderLaunchAgentPlist(func(k string) string { return env[k] })
	assertValidXML(t, envPlist)
	if envLabel == emptyLabel {
		t.Fatalf("expected LaunchAgent label to change when forwarded env changes, got %q", envLabel)
	}

	for _, key := range launchAgentEnvKeys {
		want := "<key>" + key + "</key><string>" + escapeXML(env[key]) + "</string>"
		if !strings.Contains(envPlist, want) {
			t.Fatalf("missing forwarded env %s (%q) in plist:\n%s", key, want, envPlist)
		}
	}
	for _, forbidden := range []string{"ANTHROPIC_API_KEY", "sk-synthetic-secret", "OPENAI_API_KEY", "COVE_RELAY_SECRET", "UNRELATED_ENV"} {
		if strings.Contains(envPlist, forbidden) {
			t.Fatalf("unexpected non-forwarded or secret token %q in plist:\n%s", forbidden, envPlist)
		}
	}
}

func TestRenderLaunchdPlistEscapesXMLAndForwardsEnv(t *testing.T) {
	// Ensure clean baseline for all forwarded env vars.
	for _, k := range launchAgentEnvKeys {
		t.Setenv(k, "")
	}

	plain := RenderLaunchdPlist(`/Applications/Cove & Dev/cove`, `127.0.0.1:8420`, `Alice's <Lab> "Mini" & Studio`)
	assertValidXML(t, plain)
	if strings.Contains(plain, "<key>EnvironmentVariables</key>") {
		t.Fatalf("expected no EnvironmentVariables block when no env vars are set:\n%s", plain)
	}
	for _, want := range []string{
		`/Applications/Cove &amp; Dev/cove`,
		`Alice&#39;s &lt;Lab&gt; &#34;Mini&#34; &amp; Studio`,
	} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expected escaped value %q in plist:\n%s", want, plain)
		}
	}

	// Verify custom log paths with XML metacharacters are also escaped cleanly.
	withLogs := renderLaunchdPlist(
		`/opt/cove & bin/cove`,
		`[::1]:8420`,
		`<Host>&"1"`,
		`/var/log/cove & out<1>.log`,
		`/var/log/cove & err"2".log`,
		func(string) string { return "" },
	)
	assertValidXML(t, withLogs)
	for _, want := range []string{
		`/var/log/cove &amp; out&lt;1&gt;.log`,
		`/var/log/cove &amp; err&#34;2&#34;.log`,
	} {
		if !strings.Contains(withLogs, want) {
			t.Fatalf("expected escaped log path %q in plist:\n%s", want, withLogs)
		}
	}

	t.Setenv("COVE_PREFS_PATH", "/tmp/a&b/preferences.json")
	t.Setenv("COVE_DISABLE_KEYCHAIN", "1")
	t.Setenv("HTTPS_PROXY", "http://proxy.example:8080?a=1&b=2")
	t.Setenv("CLAUDE_CONFIG_DIR", "/tmp/claude<cfg>")
	t.Setenv("ANTHROPIC_API_KEY", "sk-secret-must-not-leak")

	withEnv := RenderLaunchdPlist(`/usr/local/bin/cove`, `0.0.0.0:8420`, `Lab`)
	assertValidXML(t, withEnv)
	if !strings.Contains(withEnv, "<key>EnvironmentVariables</key>") {
		t.Fatalf("expected EnvironmentVariables block when env vars are set:\n%s", withEnv)
	}
	for _, want := range []string{
		`<key>COVE_PREFS_PATH</key>`,
		`/tmp/a&amp;b/preferences.json`,
		`<key>COVE_DISABLE_KEYCHAIN</key>`,
		`<key>HTTPS_PROXY</key>`,
		`http://proxy.example:8080?a=1&amp;b=2`,
		`<key>CLAUDE_CONFIG_DIR</key>`,
		`/tmp/claude&lt;cfg&gt;`,
	} {
		if !strings.Contains(withEnv, want) {
			t.Fatalf("missing %q in plist:\n%s", want, withEnv)
		}
	}
	if strings.Contains(withEnv, "ANTHROPIC_API_KEY") || strings.Contains(withEnv, "sk-secret-must-not-leak") {
		t.Fatalf("secret env var leaked into plist:\n%s", withEnv)
	}
}
