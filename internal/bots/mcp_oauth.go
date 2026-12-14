package bots

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// MCPOAuthMetadata holds discovered RFC 9728 + RFC 8414 endpoints for a remote MCP server.
type MCPOAuthMetadata struct {
	Resource              string
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	RegistrationEndpoint  string   `json:"registration_endpoint,omitempty"`
	ScopesSupported       []string `json:"scopes_supported,omitempty"`
}

// MCPOAuthToken is serialized inside SecretStore (OS Keychain / 0600 file),
// never written to bot.json, and automatically refreshed before expiry.
type MCPOAuthToken struct {
	AccessToken   string    `json:"access_token"`
	RefreshToken  string    `json:"refresh_token,omitempty"`
	TokenType     string    `json:"token_type,omitempty"`
	Scope         string    `json:"scope,omitempty"`
	TokenEndpoint string    `json:"token_endpoint,omitempty"`
	ClientID      string    `json:"client_id,omitempty"`
	ClientSecret  string    `json:"client_secret,omitempty"`
	ExpiresAt     time.Time `json:"expires_at,omitempty"`
}

var (
	wwwAuthMetaRe  = regexp.MustCompile(`resource_metadata="([^"]+)"`)
	wwwAuthScopeRe = regexp.MustCompile(`scope="([^"]+)"`)
)

func generatePKCE() (verifier, challenge string) {
	buf := make([]byte, 32)
	_, _ = rand.Read(buf)
	verifier = base64.RawURLEncoding.EncodeToString(buf)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge
}

func randomOAuthState() string {
	buf := make([]byte, 24)
	_, _ = rand.Read(buf)
	return base64.RawURLEncoding.EncodeToString(buf)
}

func originOf(rawURL string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("invalid URL %q", rawURL)
	}
	return u.Scheme + "://" + u.Host, nil
}

func fetchJSON(ctx context.Context, client *http.Client, targetURL string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Cove/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d from %s", resp.StatusCode, targetURL)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

// DiscoverMCPOAuth resolves OAuth 2.1 authorization server metadata for an MCP URL
// following RFC 9728 (Protected Resource Metadata) and RFC 8414 (AS Metadata).
func DiscoverMCPOAuth(ctx context.Context, client *http.Client, mcpURL string) (MCPOAuthMetadata, error) {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	mcpURL = strings.TrimSpace(mcpURL)
	mcpOrigin, err := originOf(mcpURL)
	if err != nil {
		return MCPOAuthMetadata{}, err
	}

	var resourceMetaURLs []string
	var challengeScopes []string
	// Step 1: Probe the MCP endpoint for WWW-Authenticate: Bearer resource_metadata="..."
	if probeReq, err := http.NewRequestWithContext(ctx, http.MethodPost, mcpURL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)); err == nil {
		probeReq.Header.Set("Content-Type", "application/json")
		probeReq.Header.Set("Accept", "application/json, text/event-stream")
		probeReq.Header.Set("User-Agent", "Cove/1.0")
		if resp, pErr := client.Do(probeReq); pErr == nil {
			wwwAuth := resp.Header.Get("WWW-Authenticate")
			_ = resp.Body.Close()
			if m := wwwAuthMetaRe.FindStringSubmatch(wwwAuth); len(m) == 2 && m[1] != "" {
				resourceMetaURLs = append(resourceMetaURLs, m[1])
			}
			if sm := wwwAuthScopeRe.FindStringSubmatch(wwwAuth); len(sm) == 2 && strings.TrimSpace(sm[1]) != "" {
				challengeScopes = strings.Fields(sm[1])
			}
		}
	}
	if parsed, err := url.Parse(mcpURL); err == nil && parsed.Path != "" && parsed.Path != "/" {
		resourceMetaURLs = append(resourceMetaURLs, mcpOrigin+"/.well-known/oauth-protected-resource"+strings.TrimRight(parsed.Path, "/"))
	}
	resourceMetaURLs = append(resourceMetaURLs, mcpOrigin+"/.well-known/oauth-protected-resource")

	var authServerBases []string
	var resourceScopes []string
	resourceURI := mcpURL
	for _, rmURL := range resourceMetaURLs {
		var prm struct {
			Resource             string   `json:"resource"`
			AuthorizationServers []string `json:"authorization_servers"`
			ScopesSupported      []string `json:"scopes_supported"`
		}
		if fetchJSON(ctx, client, rmURL, &prm) == nil && len(prm.AuthorizationServers) > 0 {
			authServerBases = append(authServerBases, prm.AuthorizationServers...)
			if len(prm.ScopesSupported) > 0 {
				resourceScopes = prm.ScopesSupported
			}
			if prm.Resource != "" {
				resourceURI = prm.Resource
			}
			break
		}
	}
	if len(authServerBases) == 0 {
		authServerBases = append(authServerBases, mcpOrigin)
	}

	// Step 2: Fetch RFC 8414 / OIDC authorization server metadata (including path-insertion form).
	for _, base := range authServerBases {
		base = strings.TrimRight(strings.TrimSpace(base), "/")
		origin, oErr := originOf(base)
		var candidates []string
		if parsedBase, pErr := url.Parse(base); pErr == nil && oErr == nil && parsedBase.Path != "" && parsedBase.Path != "/" {
			p := strings.TrimRight(parsedBase.Path, "/")
			candidates = append(candidates,
				origin+"/.well-known/oauth-authorization-server"+p,
				origin+"/.well-known/openid-configuration"+p,
			)
		}
		candidates = append(candidates,
			base+"/.well-known/oauth-authorization-server",
			base+"/.well-known/openid-configuration",
		)
		if oErr == nil && origin != base {
			candidates = append(candidates,
				origin+"/.well-known/oauth-authorization-server",
				origin+"/.well-known/openid-configuration",
			)
		}
		for _, metaURL := range candidates {
			var meta MCPOAuthMetadata
			if fetchJSON(ctx, client, metaURL, &meta) == nil && meta.AuthorizationEndpoint != "" && meta.TokenEndpoint != "" {
				meta.Resource = resourceURI
				// Follow MCP Authorization Spec scope priority:
				// 1. WWW-Authenticate scope challenge (e.g. GitLab "mcp", Notion "default")
				// 2. Protected Resource Metadata scopes_supported (e.g. Vercel "openid")
				// 3. Authorization Server scopes_supported as last fallback.
				switch {
				case len(challengeScopes) > 0:
					meta.ScopesSupported = challengeScopes
				case len(resourceScopes) > 0:
					meta.ScopesSupported = resourceScopes
				}
				return meta, nil
			}
		}
	}
	return MCPOAuthMetadata{}, fmt.Errorf("OAuth 2.1 metadata not advertised by %s (paste a static Bearer token instead)", mcpURL)
}

func registerMCPOAuthClient(ctx context.Context, client *http.Client, regEndpoint, redirectURI string) (clientID, clientSecret string, err error) {
	if strings.TrimSpace(regEndpoint) == "" {
		return "", "", errors.New("OAuth server does not support dynamic client registration; use local CLI login or paste a Bearer token")
	}
	payload, _ := json.Marshal(map[string]any{
		"client_name":                "Cove Desktop",
		"redirect_uris":              []string{redirectURI},
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, regEndpoint, bytes.NewReader(payload))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Cove/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", "", fmt.Errorf("OAuth dynamic client registration failed (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", "", err
	}
	if strings.TrimSpace(out.ClientID) == "" {
		return "", "", errors.New("OAuth registration returned empty client_id")
	}
	return strings.TrimSpace(out.ClientID), strings.TrimSpace(out.ClientSecret), nil
}

// RunMCPOAuthLogin performs a 100% local OAuth 2.1 + PKCE + Dynamic Client
// Registration login using an ephemeral 127.0.0.1 callback server (zero cloud relay).
func RunMCPOAuthLogin(ctx context.Context, client *http.Client, mcpURL string, openBrowser func(authURL string) error) (MCPOAuthToken, error) {
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	if openBrowser == nil {
		openBrowser = OpenSystemBrowser
	}

	meta, err := DiscoverMCPOAuth(ctx, client, mcpURL)
	if err != nil {
		return MCPOAuthToken{}, err
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return MCPOAuthToken{}, fmt.Errorf("listen loopback oauth callback: %w", err)
	}
	defer ln.Close()

	redirectURI := fmt.Sprintf("http://%s/callback", ln.Addr().String())
	clientID, clientSecret, err := registerMCPOAuthClient(ctx, client, meta.RegistrationEndpoint, redirectURI)
	if err != nil {
		return MCPOAuthToken{}, err
	}

	verifier, challenge := generatePKCE()
	state := randomOAuthState()

	authU, err := url.Parse(meta.AuthorizationEndpoint)
	if err != nil {
		return MCPOAuthToken{}, fmt.Errorf("invalid authorization_endpoint: %w", err)
	}
	q := authU.Query()
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	q.Set("state", state)
	if meta.Resource != "" {
		q.Set("resource", meta.Resource)
	}
	if len(meta.ScopesSupported) > 0 {
		q.Set("scope", strings.Join(meta.ScopesSupported, " "))
	}
	authU.RawQuery = q.Encode()

	type cbResult struct {
		code string
		err  error
	}
	resCh := make(chan cbResult, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		if errParam := r.URL.Query().Get("error"); errParam != "" {
			desc := r.URL.Query().Get("error_description")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, "<html><body style='font-family:system-ui;padding:32px'><h3>Authorization declined</h3><p>%s %s</p><p>You can close this tab.</p></body></html>", errParam, desc)
			select {
			case resCh <- cbResult{err: fmt.Errorf("oauth error: %s (%s)", errParam, desc)}:
			default:
			}
			return
		}
		gotState := r.URL.Query().Get("state")
		code := r.URL.Query().Get("code")
		if subtle.ConstantTimeCompare([]byte(gotState), []byte(state)) != 1 || code == "" {
			http.Error(w, "invalid oauth state", http.StatusBadRequest)
			select {
			case resCh <- cbResult{err: errors.New("invalid OAuth callback state")}:
			default:
			}
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<html><body style='font-family:system-ui;padding:32px'><h3>Connected to Cove</h3><p>Authorization succeeded locally. You can close this browser tab and return to Cove.</p></body></html>")
		select {
		case resCh <- cbResult{code: code}:
		default:
		}
	})

	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	if err := openBrowser(authU.String()); err != nil {
		return MCPOAuthToken{}, fmt.Errorf("open browser for OAuth: %w", err)
	}

	var code string
	select {
	case res := <-resCh:
		if res.err != nil {
			return MCPOAuthToken{}, res.err
		}
		code = res.code
	case <-ctx.Done():
		return MCPOAuthToken{}, ctx.Err()
	}

	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {clientID},
		"code_verifier": {verifier},
	}
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}
	if meta.Resource != "" {
		form.Set("resource", meta.Resource)
	}
	return exchangeMCPOAuthToken(ctx, client, meta.TokenEndpoint, clientID, clientSecret, form)
}

// RefreshMCPOAuthToken exchanges a refresh_token directly with the authorization server.
func RefreshMCPOAuthToken(ctx context.Context, client *http.Client, tok MCPOAuthToken) (MCPOAuthToken, error) {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	if strings.TrimSpace(tok.RefreshToken) == "" || strings.TrimSpace(tok.TokenEndpoint) == "" {
		return tok, errors.New("refresh token or token endpoint missing")
	}
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {tok.RefreshToken},
		"client_id":     {tok.ClientID},
	}
	if tok.ClientSecret != "" {
		form.Set("client_secret", tok.ClientSecret)
	}
	refreshed, err := exchangeMCPOAuthToken(ctx, client, tok.TokenEndpoint, tok.ClientID, tok.ClientSecret, form)
	if err != nil {
		return tok, err
	}
	if refreshed.RefreshToken == "" {
		refreshed.RefreshToken = tok.RefreshToken
	}
	return refreshed, nil
}

func exchangeMCPOAuthToken(ctx context.Context, client *http.Client, tokenEndpoint, clientID, clientSecret string, form url.Values) (MCPOAuthToken, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return MCPOAuthToken{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Cove/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return MCPOAuthToken{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return MCPOAuthToken{}, fmt.Errorf("token exchange failed (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var wire struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		Scope        string `json:"scope"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&wire); err != nil {
		return MCPOAuthToken{}, err
	}
	if strings.TrimSpace(wire.AccessToken) == "" {
		return MCPOAuthToken{}, errors.New("token endpoint returned empty access_token")
	}
	tok := MCPOAuthToken{
		AccessToken:   strings.TrimSpace(wire.AccessToken),
		RefreshToken:  strings.TrimSpace(wire.RefreshToken),
		TokenType:     strings.TrimSpace(wire.TokenType),
		Scope:         strings.TrimSpace(wire.Scope),
		TokenEndpoint: tokenEndpoint,
		ClientID:      clientID,
		ClientSecret:  clientSecret,
	}
	if wire.ExpiresIn > 0 {
		tok.ExpiresAt = time.Now().UTC().Add(time.Duration(wire.ExpiresIn) * time.Second)
	}
	return tok, nil
}

// ParseStoredMCPSecret extracts an access token from either a plain static Bearer
// token or a serialized MCPOAuthToken JSON blob stored in SecretStore.
func ParseStoredMCPSecret(raw string) (accessToken string, oauthTok *MCPOAuthToken) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if strings.HasPrefix(raw, "{") {
		var tok MCPOAuthToken
		if json.Unmarshal([]byte(raw), &tok) == nil && tok.AccessToken != "" {
			return tok.AccessToken, &tok
		}
	}
	return raw, nil
}

// OpenSystemBrowser launches rawURL in the user's default system browser.
func OpenSystemBrowser(rawURL string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", rawURL).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", rawURL).Start()
	default:
		return exec.Command("xdg-open", rawURL).Start()
	}
}

// ReadLocalCLIToken reads an already-authenticated local developer CLI token
// (currently GitHub's `gh auth token`) so users can connect in 1 click without
// creating or pasting a PAT manually.
func ReadLocalCLIToken(ctx context.Context, kind ConnectorKind) (string, error) {
	switch kind {
	case ConnectorGitHub:
		ghPath, err := exec.LookPath("gh")
		if err != nil {
			return "", errors.New("gh CLI not found in PATH; install GitHub CLI or paste a Personal Access Token")
		}
		runCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		out, err := exec.CommandContext(runCtx, ghPath, "auth", "token").Output()
		if err != nil {
			return "", errors.New("gh CLI is not signed in; run `gh auth login` in terminal or paste a Personal Access Token")
		}
		tok := strings.TrimSpace(string(out))
		if tok == "" {
			return "", errors.New("gh auth token returned empty output; run `gh auth login` first")
		}
		return tok, nil
	default:
		return "", fmt.Errorf("local CLI login is not supported for %s", kind)
	}
}
