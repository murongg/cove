package remote

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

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
	// launchd does not inherit the desktop process's custom workspace paths.
	var env string
	for _, key := range []string{"COVE_PREFS_PATH", "COVE_BOTS_DIR"} {
		if val := os.Getenv(key); val != "" {
			env += "<key>" + key + "</key><string>" + html.EscapeString(val) + "</string>"
		}
	}
	identity := c.root + "\x00" + c.executable
	if env != "" {
		identity += "\x00" + env
	}
	digest := sha256.Sum256([]byte(identity))
	label := fmt.Sprintf("dev.cove.core.%x", digest[:8])
	target := fmt.Sprintf("gui/%d", os.Getuid())
	plist := filepath.Join(c.root, "CoreLaunchAgent.plist")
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
`, label, html.EscapeString(c.executable), html.EscapeString(c.root), env, html.EscapeString(filepath.Join(c.root, "serve.log")))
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
