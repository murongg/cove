//go:build !darwin && !windows

package updater

// loadSystemProxy is a no-op on platforms where proxy configuration is supplied
// via standard HTTP_PROXY / HTTPS_PROXY / NO_PROXY environment variables.
func loadSystemProxy() (systemProxyConfig, error) {
	return systemProxyConfig{}, nil
}
