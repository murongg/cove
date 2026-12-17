package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"
)

func clearProxyEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(k, "")
	}
}

func TestParseScutilProxy(t *testing.T) {
	t.Run("http https socks and exceptions", func(t *testing.T) {
		raw := `<dictionary> {
  ExceptionsList : <array> {
    0 : *.local
    1 : 169.254/16
    2 : localhost
    3 : 127.0.0.1
    4 : 192.168.0.0/16
  }
  ExcludeSimpleHostnames : 1
  FTPPassive : 1
  HTTPEnable : 1
  HTTPPort : 7890
  HTTPProxy : 127.0.0.1
  HTTPSEnable : 1
  HTTPSPort : 7890
  HTTPSProxy : 127.0.0.1
  ProxyAutoConfigEnable : 0
  SOCKSEnable : 1
  SOCKSPort : 7891
  SOCKSProxy : 127.0.0.1
}
`
		cfg := parseScutilProxy(raw)
		if cfg.httpProxy != "http://127.0.0.1:7890" {
			t.Fatalf("httpProxy = %q, want http://127.0.0.1:7890", cfg.httpProxy)
		}
		// macOS HTTPSProxy is an HTTP CONNECT proxy unless an explicit https:// scheme is provided.
		if cfg.httpsProxy != "http://127.0.0.1:7890" {
			t.Fatalf("httpsProxy = %q, want http://127.0.0.1:7890", cfg.httpsProxy)
		}
		if cfg.socksProxy != "socks5://127.0.0.1:7891" {
			t.Fatalf("socksProxy = %q, want socks5://127.0.0.1:7891", cfg.socksProxy)
		}
		if !cfg.excludeSimpleHostnames {
			t.Fatalf("expected excludeSimpleHostnames=true")
		}
		wantEx := []string{"*.local", "169.254/16", "localhost", "127.0.0.1", "192.168.0.0/16"}
		if len(cfg.exceptions) != len(wantEx) {
			t.Fatalf("exceptions = %v, want %v", cfg.exceptions, wantEx)
		}
		for i, want := range wantEx {
			if cfg.exceptions[i] != want {
				t.Fatalf("exceptions[%d] = %q, want %q", i, cfg.exceptions[i], want)
			}
		}
	})

	t.Run("disabled proxies ignored even with host and port present", func(t *testing.T) {
		raw := `<dictionary> {
  ExcludeSimpleHostnames : 0
  HTTPEnable : 0
  HTTPPort : 7890
  HTTPProxy : 127.0.0.1
  HTTPSEnable : 0
  HTTPSPort : 7890
  HTTPSProxy : 127.0.0.1
  SOCKSEnable : 0
  SOCKSPort : 7891
  SOCKSProxy : 127.0.0.1
}
`
		cfg := parseScutilProxy(raw)
		if cfg.httpProxy != "" || cfg.httpsProxy != "" || cfg.socksProxy != "" {
			t.Fatalf("expected all proxies empty when disabled, got %+v", cfg)
		}
		if cfg.excludeSimpleHostnames {
			t.Fatalf("expected excludeSimpleHostnames=false")
		}
	})

	t.Run("socks only and ipv6 host and nested dict ignored", func(t *testing.T) {
		raw := `<dictionary> {
  HTTPEnable : 0
  HTTPSEnable : 0
  SOCKSEnable : 1
  SOCKSProxy : ::1
  SOCKSPort : 1080
  __SCOPED__ : <dictionary> {
    en0 : <dictionary> {
      HTTPEnable : 1
      HTTPProxy : 10.0.0.1
      HTTPPort : 8888
    }
  }
}
`
		cfg := parseScutilProxy(raw)
		if cfg.httpProxy != "" || cfg.httpsProxy != "" {
			t.Fatalf("nested __SCOPED__ dict leaked into top-level config: %+v", cfg)
		}
		if cfg.socksProxy != "socks5://[::1]:1080" {
			t.Fatalf("socksProxy = %q, want socks5://[::1]:1080", cfg.socksProxy)
		}
	})
}

func TestParseWindowsProxySettings(t *testing.T) {
	t.Run("disabled returns empty", func(t *testing.T) {
		cfg := parseWindowsProxySettings(false, "127.0.0.1:7890", "<local>")
		if cfg.httpProxy != "" || cfg.httpsProxy != "" || cfg.socksProxy != "" {
			t.Fatalf("expected empty config when disabled, got %+v", cfg)
		}
	})

	t.Run("single proxy server applies to http and https", func(t *testing.T) {
		cfg := parseWindowsProxySettings(true, "127.0.0.1:7890", "localhost;127.*;192.168.*;*.local;<local>")
		if cfg.httpProxy != "http://127.0.0.1:7890" {
			t.Fatalf("httpProxy = %q, want http://127.0.0.1:7890", cfg.httpProxy)
		}
		if cfg.httpsProxy != "http://127.0.0.1:7890" {
			t.Fatalf("httpsProxy = %q, want http://127.0.0.1:7890", cfg.httpsProxy)
		}
		if !cfg.excludeSimpleHostnames {
			t.Fatalf("expected <local> to enable excludeSimpleHostnames")
		}
		wantEx := []string{"localhost", "127.*", "192.168.*", "*.local"}
		if len(cfg.exceptions) != len(wantEx) {
			t.Fatalf("exceptions = %v, want %v", cfg.exceptions, wantEx)
		}
	})

	t.Run("per-scheme proxy server", func(t *testing.T) {
		cfg := parseWindowsProxySettings(true, "http=127.0.0.1:7890;https=127.0.0.1:7891;socks=127.0.0.1:7892;ftp=127.0.0.1:7893", "*.corp.local")
		if cfg.httpProxy != "http://127.0.0.1:7890" {
			t.Fatalf("httpProxy = %q, want http://127.0.0.1:7890", cfg.httpProxy)
		}
		if cfg.httpsProxy != "http://127.0.0.1:7891" {
			t.Fatalf("httpsProxy = %q, want http://127.0.0.1:7891", cfg.httpsProxy)
		}
		if cfg.socksProxy != "socks5://127.0.0.1:7892" {
			t.Fatalf("socksProxy = %q, want socks5://127.0.0.1:7892", cfg.socksProxy)
		}
		if cfg.excludeSimpleHostnames {
			t.Fatalf("expected excludeSimpleHostnames=false without <local>")
		}
	})

	t.Run("single socks server normalizes socks scheme", func(t *testing.T) {
		cfg := parseWindowsProxySettings(true, "socks://127.0.0.1:1080", "")
		if cfg.socksProxy != "socks5://127.0.0.1:1080" {
			t.Fatalf("socksProxy = %q, want socks5://127.0.0.1:1080", cfg.socksProxy)
		}
	})

	t.Run("whitespace-separated per-scheme and explicit https proxy scheme", func(t *testing.T) {
		cfg := parseWindowsProxySettings(true, "HTTP=127.0.0.1:7890 HTTPS=https://secure-proxy.example:8443", "")
		if cfg.httpProxy != "http://127.0.0.1:7890" {
			t.Fatalf("httpProxy = %q, want http://127.0.0.1:7890", cfg.httpProxy)
		}
		if cfg.httpsProxy != "https://secure-proxy.example:8443" {
			t.Fatalf("httpsProxy = %q, want https://secure-proxy.example:8443", cfg.httpsProxy)
		}
	})
}

func TestSystemProxyBypassAndSchemeSelection(t *testing.T) {
	cfg := systemProxyConfig{
		httpProxy:              "http://127.0.0.1:7890",
		httpsProxy:             "http://127.0.0.1:7891",
		socksProxy:             "socks5://127.0.0.1:7892",
		exceptions:             []string{"*.local", ".corp.example", "169.254/16", "192.168.0.0/16", "10.*", "port.example:8443", "http://onlyhttp.example"},
		excludeSimpleHostnames: true,
	}

	cases := []struct {
		rawURL string
		want   string // empty means direct (nil proxy)
	}{
		{"https://api.github.com/repos/murongg/cove/releases/latest", "http://127.0.0.1:7891"},
		{"http://updates.example.test/file.zip", "http://127.0.0.1:7890"},
		// Loopback is always direct even when not listed in exceptions.
		{"http://127.0.0.1:54321/api", ""},
		{"http://localhost:8080/api", ""},
		{"http://[::1]:8080/api", ""},
		// ExcludeSimpleHostnames.
		{"http://intranet/release", ""},
		// Wildcard suffix.
		{"https://printer.local/status", ""},
		{"https://a.b.local/status", ""},
		{"https://notlocal.test/status", "http://127.0.0.1:7891"},
		// Leading-dot domain suffix.
		{"https://git.corp.example/repo", ""},
		{"https://corp.example/repo", ""},
		{"https://mycorp.example/repo", "http://127.0.0.1:7891"},
		// macOS short CIDR and standard CIDR.
		{"http://169.254.10.20/meta", ""},
		{"http://169.255.10.20/meta", "http://127.0.0.1:7890"},
		{"http://192.168.42.1/api", ""},
		// Windows IP wildcard.
		{"http://10.20.30.40/api", ""},
		{"http://100.20.30.40/api", "http://127.0.0.1:7890"},
		// Port-scoped exception.
		{"https://port.example:8443/api", ""},
		{"https://port.example:9443/api", "http://127.0.0.1:7891"},
		// Scheme-scoped exception.
		{"http://onlyhttp.example/api", ""},
		{"https://onlyhttp.example/api", "http://127.0.0.1:7891"},
	}

	clearProxyEnv(t)
	r := newProxyResolver(func() (systemProxyConfig, error) {
		return cfg, nil
	})

	for _, tc := range cases {
		req, err := http.NewRequest(http.MethodGet, tc.rawURL, nil)
		if err != nil {
			t.Fatalf("NewRequest(%q): %v", tc.rawURL, err)
		}
		got, err := r.Proxy(req)
		if err != nil {
			t.Fatalf("Proxy(%q) error: %v", tc.rawURL, err)
		}
		gotStr := ""
		if got != nil {
			gotStr = got.String()
		}
		if gotStr != tc.want {
			t.Errorf("Proxy(%q) = %q, want %q", tc.rawURL, gotStr, tc.want)
		}
	}

	// SOCKS-only fallback for HTTPS when HTTPS proxy is unset.
	socksOnly := newProxyResolver(func() (systemProxyConfig, error) {
		return systemProxyConfig{socksProxy: "socks5://127.0.0.1:1080"}, nil
	})
	req, _ := http.NewRequest(http.MethodGet, "https://api.github.com/", nil)
	got, err := socksOnly.Proxy(req)
	if err != nil || got == nil || got.String() != "socks5://127.0.0.1:1080" {
		t.Fatalf("SOCKS fallback = (%v, %v), want socks5://127.0.0.1:1080", got, err)
	}
}

func TestProxyResolverEnvPrecedenceAndCaching(t *testing.T) {
	clearProxyEnv(t)

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	loads := 0
	currentSys := systemProxyConfig{httpsProxy: "http://127.0.0.1:7890"}

	r := newProxyResolver(func() (systemProxyConfig, error) {
		loads++
		return currentSys, nil
	})
	r.ttl = 5 * time.Second
	r.now = func() time.Time { return now }

	req, _ := http.NewRequest(http.MethodGet, "https://api.github.com/repos/murongg/cove/releases/latest", nil)

	// 1. No env vars -> falls back to system proxy and caches within TTL.
	got, err := r.Proxy(req)
	if err != nil || got == nil || got.String() != "http://127.0.0.1:7890" {
		t.Fatalf("first lookup = (%v, %v), want http://127.0.0.1:7890", got, err)
	}
	now = now.Add(2 * time.Second)
	got, err = r.Proxy(req)
	if err != nil || got == nil || got.String() != "http://127.0.0.1:7890" {
		t.Fatalf("cached lookup = (%v, %v), want http://127.0.0.1:7890", got, err)
	}
	if loads != 1 {
		t.Fatalf("expected 1 cached load within TTL, got %d", loads)
	}

	// 2. Advancing clock past TTL refreshes system proxy settings.
	currentSys = systemProxyConfig{httpsProxy: "http://127.0.0.1:9999"}
	now = now.Add(4 * time.Second)
	got, err = r.Proxy(req)
	if err != nil || got == nil || got.String() != "http://127.0.0.1:9999" {
		t.Fatalf("refreshed lookup = (%v, %v), want http://127.0.0.1:9999", got, err)
	}
	if loads != 2 {
		t.Fatalf("expected 2 loads after TTL expiry, got %d", loads)
	}

	// 3. Explicit HTTPS_PROXY env var overrides system proxy.
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:18080")
	got, err = r.Proxy(req)
	if err != nil || got == nil || got.String() != "http://127.0.0.1:18080" {
		t.Fatalf("env override = (%v, %v), want http://127.0.0.1:18080", got, err)
	}

	// 4. Explicit NO_PROXY bypasses both env and system proxy for matching hosts,
	// while non-matching hosts still fall back to the system proxy.
	t.Setenv("NO_PROXY", "api.github.com")
	got, err = r.Proxy(req)
	if err != nil || got != nil {
		t.Fatalf("NO_PROXY bypass = (%v, %v), want (nil, nil)", got, err)
	}
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("NO_PROXY", "unrelated.example")
	got, err = r.Proxy(req)
	if err != nil || got == nil || got.String() != "http://127.0.0.1:9999" {
		t.Fatalf("non-matching NO_PROXY fallback = (%v, %v), want http://127.0.0.1:9999", got, err)
	}

	// 5. System proxy read errors degrade gracefully to direct connection.
	clearProxyEnv(t)
	errResolver := newProxyResolver(func() (systemProxyConfig, error) {
		return systemProxyConfig{}, errors.New("scutil failed")
	})
	got, err = errResolver.Proxy(req)
	if err != nil || got != nil {
		t.Fatalf("error fallback = (%v, %v), want (nil, nil)", got, err)
	}
}

func TestClientRoutesCheckAndDownloadThroughSystemProxy(t *testing.T) {
	clearProxyEnv(t)

	zipBytes := buildSyntheticZip(t, map[string]string{
		"Cove.app/Contents/Info.plist": "<plist/>",
		"Cove.app/Contents/MacOS/Cove": "#!/bin/sh\necho proxied\n",
	})
	sumBytes := sha256.Sum256(zipBytes)
	sumHex := hex.EncodeToString(sumBytes[:])
	assetName := "Cove-v0.2.0-macos-arm64.zip"
	const syntheticOrigin = "http://updates.example.test"

	var (
		mu          sync.Mutex
		proxiedURLs []string
	)
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		proxiedURLs = append(proxiedURLs, r.URL.String())
		mu.Unlock()

		switch r.URL.Path {
		case "/repos/example/cove/releases/latest":
			_ = json.NewEncoder(w).Encode(ghRelease{
				TagName: "v0.2.0",
				Name:    "Cove v0.2.0",
				Body:    "Proxied update",
				HTMLURL: syntheticOrigin + "/releases/tag/v0.2.0",
				Assets: []ghAsset{
					{
						Name:               assetName,
						Size:               int64(len(zipBytes)),
						BrowserDownloadURL: syntheticOrigin + "/download/" + assetName,
					},
					{
						Name:               ChecksumAssetName,
						BrowserDownloadURL: syntheticOrigin + "/download/" + ChecksumAssetName,
					},
				},
			})
		case "/download/" + ChecksumAssetName:
			_, _ = fmt.Fprintf(w, "%s  %s\n", sumHex, assetName)
		case "/download/" + assetName:
			_, _ = w.Write(zipBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer proxySrv.Close()

	proxyURL, err := url.Parse(proxySrv.URL)
	if err != nil {
		t.Fatalf("parse proxy URL: %v", err)
	}
	resolver := newProxyResolver(func() (systemProxyConfig, error) {
		return systemProxyConfig{
			httpProxy: proxyURL.String(),
		}, nil
	})

	client := &Client{
		Repo:    "example/cove",
		APIBase: syntheticOrigin,
		HTTPClient: &http.Client{
			Timeout:   20 * time.Second,
			Transport: newProxyTransport(resolver),
		},
		GOOS:   "darwin",
		GOARCH: "arm64",
	}

	res, err := client.Check(context.Background(), "v0.1.0")
	if err != nil {
		t.Fatalf("Check via system proxy: %v", err)
	}
	if !res.UpdateAvailable || res.Release == nil || res.Release.Version != "v0.2.0" {
		t.Fatalf("unexpected CheckResult: %+v", res)
	}

	archivePath, err := client.DownloadAndVerify(context.Background(), res.Release, t.TempDir(), nil)
	if err != nil {
		t.Fatalf("DownloadAndVerify via system proxy: %v", err)
	}
	if archivePath == "" {
		t.Fatalf("expected non-empty archivePath")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(proxiedURLs) != 3 {
		t.Fatalf("expected all 3 updater requests (latest, checksums, archive) to route through proxy, got %d: %v", len(proxiedURLs), proxiedURLs)
	}
}

func TestNewClientUsesProxyAwareTransportAndLoopbackStaysDirect(t *testing.T) {
	clearProxyEnv(t)

	client := NewClient()
	if client.HTTPClient == nil {
		t.Fatalf("expected NewClient to configure HTTPClient")
	}
	tr, ok := client.HTTPClient.Transport.(*http.Transport)
	if !ok || tr == nil || tr.Proxy == nil {
		t.Fatalf("expected NewClient HTTPClient to use a proxy-aware *http.Transport, got %T", client.HTTPClient.Transport)
	}

	// Zero-value Client should also use the shared proxy-aware transport for
	// both API checks and downloads.
	zero := &Client{}
	apiTr, ok1 := zero.apiHTTPClient().Transport.(*http.Transport)
	dlTr, ok2 := zero.downloadHTTPClient().Transport.(*http.Transport)
	if !ok1 || !ok2 || apiTr == nil || apiTr != dlTr || apiTr.Proxy == nil {
		t.Fatalf("expected zero-value Client api/download clients to share proxy-aware transport, got api=%T dl=%T", zero.apiHTTPClient().Transport, zero.downloadHTTPClient().Transport)
	}

	// Verify loopback httptest servers are never intercepted by any OS system proxy.
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()

	client.Repo = "example/cove"
	client.APIBase = srv.URL
	res, err := client.Check(context.Background(), "v0.1.0")
	if err != nil {
		t.Fatalf("NewClient loopback Check failed: %v", err)
	}
	if !res.NoReleaseYet {
		t.Fatalf("expected NoReleaseYet=true on loopback 404, got %+v", res)
	}
}
