//go:build darwin

package updater

import (
	"context"
	"os/exec"
	"time"
)

// loadSystemProxy reads macOS dynamic store proxy settings via `scutil --proxy`.
// Cove enforces CGO_ENABLED=0, so invoking scutil avoids linking CFNetwork /
// SystemConfiguration while honoring GUI proxy tools (Clash, Surge, V2Ray, etc.).
func loadSystemProxy() (systemProxyConfig, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, "/usr/sbin/scutil", "--proxy").Output()
	if err != nil {
		return systemProxyConfig{}, err
	}
	return parseScutilProxy(string(out)), nil
}
