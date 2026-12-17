//go:build windows

package updater

import (
	"errors"

	"golang.org/x/sys/windows/registry"
)

const windowsInternetSettingsKey = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

// loadSystemProxy reads the current user's WinINet proxy configuration directly
// from the Windows registry in pure Go (CGO_ENABLED=0).
func loadSystemProxy() (systemProxyConfig, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, windowsInternetSettingsKey, registry.QUERY_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return systemProxyConfig{}, nil
		}
		return systemProxyConfig{}, err
	}
	defer key.Close()

	enabled, _, err := key.GetIntegerValue("ProxyEnable")
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return systemProxyConfig{}, nil
		}
		return systemProxyConfig{}, err
	}
	if enabled == 0 {
		return systemProxyConfig{}, nil
	}

	proxyServer, _, err := key.GetStringValue("ProxyServer")
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return systemProxyConfig{}, nil
		}
		return systemProxyConfig{}, err
	}

	proxyOverride, _, err := key.GetStringValue("ProxyOverride")
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return systemProxyConfig{}, err
	}

	return parseWindowsProxySettings(true, proxyServer, proxyOverride), nil
}
