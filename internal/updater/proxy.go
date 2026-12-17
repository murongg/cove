package updater

import (
	"bufio"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/http/httpproxy"
)

const defaultSystemProxyTTL = 5 * time.Second

// systemProxyConfig holds normalized proxy endpoints and bypass rules loaded
// from the host operating system's network settings.
type systemProxyConfig struct {
	httpProxy              string
	httpsProxy             string
	socksProxy             string
	exceptions             []string
	excludeSimpleHostnames bool
}

// proxyResolver resolves the outbound proxy for updater HTTP requests.
// Environment variables always take precedence; when no env proxy applies, it
// falls back to a short-TTL cached OS system proxy lookup.
type proxyResolver struct {
	mu         sync.Mutex
	ttl        time.Duration
	now        func() time.Time
	loadSystem func() (systemProxyConfig, error)

	cached    systemProxyConfig
	cachedAt  time.Time
	hasCached bool
}

var (
	defaultUpdaterTransportOnce sync.Once
	defaultUpdaterTransportVal  *http.Transport
)

func newProxyResolver(loadSystem func() (systemProxyConfig, error)) *proxyResolver {
	return &proxyResolver{
		ttl:        defaultSystemProxyTTL,
		now:        time.Now,
		loadSystem: loadSystem,
	}
}

func defaultUpdaterTransport() *http.Transport {
	defaultUpdaterTransportOnce.Do(func() {
		defaultUpdaterTransportVal = newProxyTransport(newProxyResolver(loadSystemProxy))
	})
	return defaultUpdaterTransportVal
}

func newProxyTransport(r *proxyResolver) *http.Transport {
	var tr *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		tr = base.Clone()
	} else {
		tr = &http.Transport{
			DialContext: (&net.Dialer{
				Timeout:   30 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          100,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		}
	}
	tr.Proxy = r.Proxy
	return tr
}

// Proxy implements http.Transport.Proxy with env-var precedence and OS system
// proxy fallback.
func (r *proxyResolver) Proxy(req *http.Request) (*url.URL, error) {
	if req == nil || req.URL == nil {
		return nil, nil
	}

	// Priority 1: Explicit environment variables (HTTP_PROXY, HTTPS_PROXY,
	// NO_PROXY and lowercase equivalents) always win over OS system settings.
	// Using httpproxy.FromEnvironment directly matches http.ProxyFromEnvironment
	// without net/http's process-wide sync.Once cache.
	envURL, bypassedByNoProxy, err := envProxyForRequest(req)
	if err != nil || envURL != nil || bypassedByNoProxy {
		return envURL, err
	}

	// Never send loopback targets through an OS system proxy. This matches
	// Go's http.ProxyFromEnvironment behavior and keeps httptest.NewServer
	// hermetic even on machines with an active system proxy.
	if isLoopbackHost(req.URL.Hostname()) {
		return nil, nil
	}

	cfg := r.systemConfig()
	if cfg.isEmpty() || cfg.shouldBypass(req.URL) {
		return nil, nil
	}

	rawProxy := cfg.proxyForScheme(req.URL.Scheme)
	if rawProxy == "" {
		return nil, nil
	}
	parsed, err := url.Parse(rawProxy)
	if err != nil {
		return nil, nil
	}
	return parsed, nil
}

func (r *proxyResolver) systemConfig() systemProxyConfig {
	if r.loadSystem == nil {
		return systemProxyConfig{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	now := r.now()
	if r.hasCached && r.ttl > 0 && now.Sub(r.cachedAt) < r.ttl {
		return r.cached
	}

	cfg, err := r.loadSystem()
	if err != nil {
		// Degrade gracefully to direct connections when the OS proxy query
		// fails (e.g. restricted sandbox or missing utility).
		cfg = systemProxyConfig{}
	}
	r.cached = cfg
	r.cachedAt = now
	r.hasCached = true
	return cfg
}

func envProxyForRequest(req *http.Request) (proxyURL *url.URL, bypassedByNoProxy bool, err error) {
	envCfg := httpproxy.FromEnvironment()
	proxyURL, err = envCfg.ProxyFunc()(req.URL)
	if err != nil || proxyURL != nil {
		return proxyURL, false, err
	}

	// If NO_PROXY explicitly excluded this URL, do not fall back to the OS
	// system proxy and silently override the user's bypass rule.
	scheme := strings.ToLower(req.URL.Scheme)
	if strings.TrimSpace(envCfg.NoProxy) != "" && (scheme == "http" || scheme == "https") {
		probe := &httpproxy.Config{
			HTTPProxy:  "http://probe.invalid",
			HTTPSProxy: "http://probe.invalid",
			NoProxy:    envCfg.NoProxy,
		}
		if p, perr := probe.ProxyFunc()(req.URL); perr == nil && p == nil {
			return nil, true, nil
		}
	}
	return nil, false, nil
}

func (c systemProxyConfig) isEmpty() bool {
	return c.httpProxy == "" && c.httpsProxy == "" && c.socksProxy == ""
}

func (c systemProxyConfig) proxyForScheme(scheme string) string {
	switch strings.ToLower(scheme) {
	case "https":
		if c.httpsProxy != "" {
			return c.httpsProxy
		}
		return c.socksProxy
	case "http":
		if c.httpProxy != "" {
			return c.httpProxy
		}
		return c.socksProxy
	default:
		return c.socksProxy
	}
}

func (c systemProxyConfig) shouldBypass(u *url.URL) bool {
	if u == nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	port := u.Port()
	effectivePort := port
	if effectivePort == "" {
		switch scheme {
		case "http":
			effectivePort = "80"
		case "https":
			effectivePort = "443"
		}
	}

	if c.excludeSimpleHostnames && isSimpleHostname(host) {
		return true
	}

	reqIP := net.ParseIP(host)
	for _, raw := range c.exceptions {
		pat := strings.ToLower(strings.TrimSpace(raw))
		if pat == "" {
			continue
		}
		if pat == "<local>" {
			if isSimpleHostname(host) {
				return true
			}
			continue
		}
		if pat == "*" {
			return true
		}

		// Optional scheme prefix (supported by Windows ProxyOverride).
		if idx := strings.Index(pat, "://"); idx > 0 {
			if pat[:idx] != scheme {
				continue
			}
			pat = pat[idx+3:]
		}
		pat = strings.TrimSuffix(pat, "/")
		if pat == "" {
			continue
		}

		if ipNet, ok := parseFlexibleCIDR(pat); ok {
			if reqIP != nil && ipNet.Contains(reqIP) {
				return true
			}
			continue
		}

		if patHost, patPort, hasPort := splitPatternHostPort(pat); hasPort {
			if patPort != "*" && patPort != effectivePort && patPort != port {
				continue
			}
			pat = patHost
		} else {
			pat = patHost
		}

		if pat == host {
			return true
		}
		if strings.HasPrefix(pat, ".") {
			if strings.HasSuffix(host, pat) || host == pat[1:] {
				return true
			}
			continue
		}
		if strings.ContainsAny(pat, "*?") && wildcardMatch(pat, host) {
			return true
		}
	}
	return false
}

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return false
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

func isSimpleHostname(host string) bool {
	return !strings.Contains(host, ".") && net.ParseIP(host) == nil
}

// parseFlexibleCIDR parses standard CIDRs as well as macOS's shorthand IPv4
// CIDRs found in scutil --proxy ExceptionsList (e.g. "169.254/16", "10/8").
func parseFlexibleCIDR(pat string) (*net.IPNet, bool) {
	if !strings.Contains(pat, "/") {
		return nil, false
	}
	if _, ipNet, err := net.ParseCIDR(pat); err == nil {
		return ipNet, true
	}
	addr, prefix, ok := strings.Cut(pat, "/")
	if !ok || strings.Contains(addr, ":") {
		return nil, false
	}
	octets := strings.Split(addr, ".")
	if len(octets) < 1 || len(octets) >= 4 {
		return nil, false
	}
	for len(octets) < 4 {
		octets = append(octets, "0")
	}
	if _, ipNet, err := net.ParseCIDR(strings.Join(octets, ".") + "/" + prefix); err == nil {
		return ipNet, true
	}
	return nil, false
}

func splitPatternHostPort(pat string) (host, port string, hasPort bool) {
	if strings.HasPrefix(pat, "[") {
		if h, p, err := net.SplitHostPort(pat); err == nil {
			return h, p, true
		}
		return strings.Trim(pat, "[]"), "", false
	}
	if strings.Count(pat, ":") == 1 {
		idx := strings.IndexByte(pat, ':')
		return pat[:idx], pat[idx+1:], true
	}
	return pat, "", false
}

func wildcardMatch(pattern, text string) bool {
	p, t := 0, 0
	starIdx, matchIdx := -1, 0
	for t < len(text) {
		if p < len(pattern) && (pattern[p] == '?' || pattern[p] == text[t]) {
			p++
			t++
		} else if p < len(pattern) && pattern[p] == '*' {
			starIdx = p
			matchIdx = t
			p++
		} else if starIdx != -1 {
			p = starIdx + 1
			matchIdx++
			t = matchIdx
		} else {
			return false
		}
	}
	for p < len(pattern) && pattern[p] == '*' {
		p++
	}
	return p == len(pattern)
}

// parseScutilProxy parses the text output of macOS `scutil --proxy`.
// Only top-level dictionary keys and the top-level ExceptionsList array are
// inspected so nested per-interface (__SCOPED__) blocks do not override them.
func parseScutilProxy(output string) systemProxyConfig {
	var (
		httpEnable             bool
		httpsEnable            bool
		socksEnable            bool
		excludeSimpleHostnames bool
		httpHost, httpPort     string
		httpsHost, httpsPort   string
		socksHost, socksPort   string
		exceptions             []string
	)

	depth := 0
	inExceptions := false

	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if line == "}" {
			if inExceptions && depth == 2 {
				inExceptions = false
			}
			if depth > 0 {
				depth--
			}
			continue
		}

		opensBlock := strings.HasSuffix(line, "{")
		key, val, hasColon := strings.Cut(line, ":")
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)

		if depth == 1 && hasColon {
			if opensBlock {
				depth++
				if key == "ExceptionsList" {
					inExceptions = true
				}
				continue
			}
			switch key {
			case "HTTPEnable":
				httpEnable = val == "1"
			case "HTTPProxy":
				httpHost = val
			case "HTTPPort":
				httpPort = val
			case "HTTPSEnable":
				httpsEnable = val == "1"
			case "HTTPSProxy":
				httpsHost = val
			case "HTTPSPort":
				httpsPort = val
			case "SOCKSEnable":
				socksEnable = val == "1"
			case "SOCKSProxy":
				socksHost = val
			case "SOCKSPort":
				socksPort = val
			case "ExcludeSimpleHostnames":
				excludeSimpleHostnames = val == "1"
			}
			continue
		}

		if inExceptions && depth == 2 && hasColon && !opensBlock {
			if val != "" {
				exceptions = append(exceptions, val)
			}
			continue
		}

		if opensBlock {
			depth++
		}
	}

	var cfg systemProxyConfig
	cfg.exceptions = exceptions
	cfg.excludeSimpleHostnames = excludeSimpleHostnames
	if httpEnable {
		cfg.httpProxy = formatHostPortProxy("http", httpHost, httpPort)
	}
	if httpsEnable {
		// macOS HTTPSProxy is an HTTP CONNECT proxy (plain HTTP to the proxy
		// server), not a TLS-to-proxy endpoint, unless the host explicitly
		// includes an https:// scheme.
		cfg.httpsProxy = formatHostPortProxy("http", httpsHost, httpsPort)
	}
	if socksEnable {
		cfg.socksProxy = formatHostPortProxy("socks5", socksHost, socksPort)
	}
	return cfg
}

// parseWindowsProxySettings converts the HKCU Internet Settings registry values
// (ProxyEnable, ProxyServer, ProxyOverride) into a normalized systemProxyConfig.
func parseWindowsProxySettings(enabled bool, proxyServer, proxyOverride string) systemProxyConfig {
	if !enabled {
		return systemProxyConfig{}
	}
	proxyServer = strings.TrimSpace(proxyServer)
	if proxyServer == "" {
		return systemProxyConfig{}
	}

	var cfg systemProxyConfig
	if strings.Contains(proxyServer, "=") {
		// WinINet accepts either semicolons or whitespace between scheme=host:port entries.
		parts := strings.FieldsFunc(proxyServer, func(r rune) bool {
			return r == ';' || r == ' ' || r == '\t' || r == '\r' || r == '\n'
		})
		for _, part := range parts {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			scheme, addr, ok := strings.Cut(part, "=")
			if !ok {
				continue
			}
			scheme = strings.ToLower(strings.TrimSpace(scheme))
			addr = strings.TrimSpace(addr)
			if addr == "" {
				continue
			}
			switch scheme {
			case "http":
				cfg.httpProxy = normalizeProxyEntry("http", addr)
			case "https":
				// Windows `https=host:port` uses HTTP CONNECT to the proxy unless
				// the value itself specifies an explicit scheme.
				cfg.httpsProxy = normalizeProxyEntry("http", addr)
			case "socks", "socks5", "socks5h":
				cfg.socksProxy = normalizeProxyEntry("socks5", addr)
			}
		}
	} else {
		lower := strings.ToLower(proxyServer)
		if strings.HasPrefix(lower, "socks://") || strings.HasPrefix(lower, "socks5://") || strings.HasPrefix(lower, "socks5h://") {
			cfg.socksProxy = normalizeProxyEntry("socks5", proxyServer)
		} else {
			normalized := normalizeProxyEntry("http", proxyServer)
			cfg.httpProxy = normalized
			cfg.httpsProxy = normalized
		}
	}

	for _, item := range strings.Split(proxyOverride, ";") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if strings.EqualFold(item, "<local>") {
			cfg.excludeSimpleHostnames = true
			continue
		}
		cfg.exceptions = append(cfg.exceptions, item)
	}

	return cfg
}

func formatHostPortProxy(defaultScheme, host, port string) string {
	host = strings.TrimSpace(host)
	port = strings.TrimSpace(port)
	if host == "" {
		return ""
	}
	if strings.Contains(host, "://") {
		normalized := normalizeProxyEntry(defaultScheme, host)
		if port == "" || port == "0" {
			return normalized
		}
		u, err := url.Parse(normalized)
		if err != nil {
			return ""
		}
		if u.Port() == "" && u.Hostname() != "" {
			u.Host = net.JoinHostPort(u.Hostname(), port)
		}
		return u.String()
	}

	hostPort := host
	if port != "" && port != "0" {
		if _, _, err := net.SplitHostPort(host); err != nil {
			hostPort = net.JoinHostPort(strings.Trim(host, "[]"), port)
		}
	} else if ip := net.ParseIP(host); ip != nil && strings.Contains(host, ":") {
		hostPort = "[" + host + "]"
	}
	return normalizeProxyEntry(defaultScheme, hostPort)
}

func normalizeProxyEntry(defaultScheme, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if idx := strings.Index(raw, "://"); idx > 0 {
		scheme := strings.ToLower(raw[:idx])
		rest := raw[idx+3:]
		if scheme == "socks" {
			// Go's net/http Transport accepts socks5:// and socks5h://, not socks://.
			scheme = "socks5"
		}
		u, err := url.Parse(scheme + "://" + rest)
		if err != nil || u.Host == "" {
			return ""
		}
		return u.String()
	}
	u, err := url.Parse(defaultScheme + "://" + raw)
	if err != nil || u.Host == "" {
		return ""
	}
	return u.String()
}
