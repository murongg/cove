package remote

import (
	"context"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// launchAgentEnvKeys lists non-secret configuration variables that launchd
// omits when spawning a LaunchAgent. Forwarding them ensures resident bots,
// connectors, and background CLI agents use the same workspace profile, proxy,
// binary shim, and provider endpoints as the desktop process without writing
// credentials or API keys into plist files on disk.
var launchAgentEnvKeys = []string{
	"COVE_PREFS_PATH",
	"COVE_BOTS_DIR",
	"COVE_DISABLE_KEYCHAIN",
	"COVE_BIN",
	"HTTP_PROXY",
	"HTTPS_PROXY",
	"ALL_PROXY",
	"NO_PROXY",
	"http_proxy",
	"https_proxy",
	"all_proxy",
	"no_proxy",
	"CLAUDE_CONFIG_DIR",
	"CODEX_HOME",
	"ANTHROPIC_BASE_URL",
	"OPENAI_BASE_URL",
	"PI_CODING_AGENT_DIR",
	"OPENCODE_CONFIG",
	"OPENCODE_CONFIG_DIR",
}

func escapeXML(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func (c *DesktopClient) renderLaunchAgentPlist(getenv func(string) string) (string, string) {
	// launchd does not inherit the desktop process's custom workspace paths,
	// proxy settings, or provider config directories.
	var env strings.Builder
	for _, key := range launchAgentEnvKeys {
		if val := getenv(key); val != "" {
			env.WriteString("<key>")
			env.WriteString(escapeXML(key))
			env.WriteString("</key><string>")
			env.WriteString(escapeXML(val))
			env.WriteString("</string>")
		}
	}
	envXML := env.String()
	// Include the forwarded environment in the LaunchAgent label digest so
	// changing profile, proxy, or provider env vars bootstraps a new launchd
	// job instead of kickstarting an existing job with a stale environment.
	identity := c.root + "\x00" + c.executable
	if envXML != "" {
		identity += "\x00" + envXML
	}
	digest := sha256.Sum256([]byte(identity))
	label := fmt.Sprintf("dev.cove.core.%x", digest[:8])
	data := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>%s</string>
		<string>serve</string>
		<string>--desktop-dir</string>
		<string>%s</string>
	</array>
	<key>EnvironmentVariables</key>
 <dict>%s</dict>
 <key>RunAtLoad</key>
	<true/>
	<key>StandardErrorPath</key>
	<string>%s</string>
</dict>
</plist>
`, label, escapeXML(c.executable), escapeXML(c.root), envXML, escapeXML(filepath.Join(c.root, "serve.log")))
	return label, data
}

func (c *DesktopClient) launch(ctx context.Context) error {
	if c.executable == "" {
		return errors.New("Cove core is unavailable")
	}
	if err := privateDesktopDirectory(c.root); err != nil {
		return err
	}
	if runtime.GOOS != "darwin" {
		cmd := exec.Command(c.executable, "serve", "--desktop-dir", c.root)
		detachService(cmd)
		if err := cmd.Start(); err != nil {
			return err
		}
		return cmd.Process.Release()
	}
	label, data := c.renderLaunchAgentPlist(os.Getenv)
	target := fmt.Sprintf("gui/%d", os.Getuid())
	plist := filepath.Join(c.root, "CoreLaunchAgent.plist")
	if err := os.WriteFile(plist, []byte(data), 0600); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "/bin/launchctl", "bootstrap", target, plist)
	if output, err := cmd.CombinedOutput(); err != nil {
		// A previous Cove instance may already have registered the job. Without
		// -k, kickstart preserves any agent tasks in the existing process.
		restart := exec.CommandContext(ctx, "/bin/launchctl", "kickstart", target+"/"+label)
		if restartOutput, kickErr := restart.CombinedOutput(); kickErr != nil && c.ping(ctx) != nil {
			return fmt.Errorf("start Cove background service: %s%s%w", output, restartOutput, kickErr)
		}
	}
	return nil
}

func privateDesktopDirectory(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || runtime.GOOS != "windows" && info.Mode().Perm() != 0700 {
		return fmt.Errorf("expected a private Cove background directory: %s", dir)
	}
	return nil
}
