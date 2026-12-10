package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// TokenSigner mints short-lived ES256 JWTs for the App Store Connect API.
type TokenSigner struct {
	key    *ecdsa.PrivateKey
	keyID  string
	issuer string
}

// NewTokenSigner parses an App Store Connect .p8 key given as raw PEM or as
// base64-encoded PEM (both forms are common in CI secret stores).
func NewTokenSigner(rawKey, keyID, issuer string) (*TokenSigner, error) {
	raw := strings.TrimSpace(rawKey)
	if !strings.Contains(raw, "BEGIN PRIVATE KEY") {
		if dec, err := base64.StdEncoding.DecodeString(raw); err == nil {
			raw = string(dec)
		}
	}
	blk, _ := pem.Decode([]byte(raw))
	if blk == nil {
		return nil, errors.New("APPLE_API_KEY_P8 is not a PEM private key")
	}
	k, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse API key: %w", err)
	}
	ec, ok := k.(*ecdsa.PrivateKey)
	if !ok {
		return nil, errors.New("API key is not an ECDSA (ES256) key")
	}
	if keyID == "" || issuer == "" {
		return nil, errors.New("APPLE_API_KEY_ID and APPLE_API_ISSUER_ID are required")
	}
	return &TokenSigner{key: ec, keyID: keyID, issuer: issuer}, nil
}

// Token returns a JWT valid for 10 minutes from now (Apple's hard cap is 20).
func (s *TokenSigner) Token(now time.Time) (string, error) {
	enc := base64.RawURLEncoding.EncodeToString
	hdr, _ := json.Marshal(map[string]string{"alg": "ES256", "kid": s.keyID, "typ": "JWT"})
	claims, _ := json.Marshal(map[string]any{
		"iss": s.issuer,
		"iat": now.Unix(),
		"exp": now.Add(10 * time.Minute).Unix(),
		"aud": "appstoreconnect-v1",
	})
	signing := enc(hdr) + "." + enc(claims)
	sum := sha256.Sum256([]byte(signing))
	r, sv, err := ecdsa.Sign(rand.Reader, s.key, sum[:])
	if err != nil {
		return "", err
	}
	// JWS ES256 wants fixed-width r||s, not ASN.1 DER.
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	sv.FillBytes(sig[32:])
	return signing + "." + enc(sig), nil
}

// Client is a minimal App Store Connect API client.
type Client struct {
	BaseURL string
	HTTP    *http.Client
	Signer  *TokenSigner
}

// APIError is a non-2xx App Store Connect response.
type APIError struct {
	Status int
	Body   string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("App Store Connect API %d: %s", e.Status, strings.TrimSpace(e.Body))
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, body, out any) error {
	u := strings.TrimRight(c.BaseURL, "/") + path
	if strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		base, err := url.Parse(c.BaseURL)
		if err != nil {
			return err
		}
		target, err := url.Parse(path)
		if err != nil {
			return err
		}
		if !strings.EqualFold(base.Host, target.Host) {
			return fmt.Errorf("refusing to follow pagination link to unexpected host %q", target.Host)
		}
		u = path
	}
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rdr)
	if err != nil {
		return err
	}
	// Mint per request: build processing polls can outlive a single token.
	tok, err := c.Signer.Token(time.Now())
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &APIError{Status: resp.StatusCode, Body: string(data)}
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

type resource struct {
	ID         string          `json:"id"`
	Attributes json.RawMessage `json:"attributes"`
}

type listResponse struct {
	Data  []resource `json:"data"`
	Links struct {
		Next string `json:"next"`
	} `json:"links"`
}

// NextBuildNumber scans every uploaded build of bundleID in App Store Connect
// and returns (highest numeric CFBundleVersion) + 1 (or 1 if none exist).
// Numeric comparison across all pages avoids Apple's lexicographic string sort
// ("99" > "102") and lets multiple TestFlight betas share one marketing version.
func NextBuildNumber(ctx context.Context, c *Client, bundleID string) (int, error) {
	appID, _, err := findApp(ctx, c, bundleID)
	if err != nil {
		return 0, err
	}
	path := "/v1/builds"
	query := url.Values{
		"filter[app]":    {appID},
		"fields[builds]": {"version"},
		"limit":          {"200"},
	}
	maxBuild := 0
	for page := 0; page < 50; page++ {
		var out listResponse
		if err := c.do(ctx, http.MethodGet, path, query, nil, &out); err != nil {
			return 0, fmt.Errorf("list builds: %w", err)
		}
		for _, r := range out.Data {
			var a struct {
				Version string `json:"version"`
			}
			_ = json.Unmarshal(r.Attributes, &a)
			if n, err := strconv.Atoi(strings.TrimSpace(a.Version)); err == nil && n > maxBuild {
				maxBuild = n
			}
		}
		if out.Links.Next == "" {
			break
		}
		path = out.Links.Next
		query = nil
	}
	return maxBuild + 1, nil
}

// Options configures one TestFlight distribution run.
type Options struct {
	BundleID string
	Version  string // CFBundleShortVersionString, e.g. "0.1.1"
	Build    string // CFBundleVersion, e.g. "101"
	WhatsNew string // "What to Test" notes shown to testers
	// Groups limits distribution to these external group names
	// (case-insensitive). Empty means every external group of the app.
	Groups       []string
	PollInterval time.Duration
	Timeout      time.Duration
	Logf         func(format string, args ...any)
}

// Result summarizes what Distribute did.
type Result struct {
	BuildID            string
	Groups             []string
	SubmittedForReview bool
}

// Distribute waits for the uploaded build to finish processing, sets its
// "What to Test" notes, submits it for Beta App Review, and adds it to the
// external TestFlight groups. Testers get it automatically once approved.
func Distribute(ctx context.Context, c *Client, opt Options) (Result, error) {
	logf := opt.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	var res Result

	appID, primaryLocale, err := findApp(ctx, c, opt.BundleID)
	if err != nil {
		return res, err
	}
	// Resolve groups before waiting so a typo fails fast instead of after
	// a long processing wait.
	groups, err := externalGroups(ctx, c, appID, opt.Groups)
	if err != nil {
		return res, err
	}

	buildID, err := waitForBuild(ctx, c, appID, opt, logf)
	if err != nil {
		return res, err
	}
	res.BuildID = buildID

	if strings.TrimSpace(opt.WhatsNew) != "" {
		if err := setWhatsNew(ctx, c, buildID, primaryLocale, opt.WhatsNew); err != nil {
			return res, fmt.Errorf("set What to Test: %w", err)
		}
		logf("Set What to Test notes")
	}

	submitted, err := submitForReview(ctx, c, buildID)
	if err != nil {
		return res, fmt.Errorf("submit for Beta App Review (check Test Information in App Store Connect): %w", err)
	}
	res.SubmittedForReview = submitted
	if submitted {
		logf("Submitted build for Beta App Review")
	} else {
		logf("Build already submitted or approved for Beta App Review")
	}

	for _, g := range groups {
		body := map[string]any{"data": []map[string]string{{"type": "builds", "id": buildID}}}
		if err := c.do(ctx, http.MethodPost, "/v1/betaGroups/"+g.id+"/relationships/builds", nil, body, nil); err != nil {
			return res, fmt.Errorf("add build to group %q: %w", g.name, err)
		}
		res.Groups = append(res.Groups, g.name)
		logf("Added build to external group %q", g.name)
	}
	return res, nil
}

func findApp(ctx context.Context, c *Client, bundleID string) (string, string, error) {
	var out listResponse
	q := url.Values{"filter[bundleId]": {bundleID}, "fields[apps]": {"bundleId,primaryLocale"}}
	if err := c.do(ctx, http.MethodGet, "/v1/apps", q, nil, &out); err != nil {
		return "", "", fmt.Errorf("find app %s: %w", bundleID, err)
	}
	if len(out.Data) == 0 {
		return "", "", fmt.Errorf("no App Store Connect app with bundle ID %s", bundleID)
	}
	var attrs struct {
		PrimaryLocale string `json:"primaryLocale"`
	}
	_ = json.Unmarshal(out.Data[0].Attributes, &attrs)
	if attrs.PrimaryLocale == "" {
		attrs.PrimaryLocale = "en-US"
	}
	return out.Data[0].ID, attrs.PrimaryLocale, nil
}

type group struct{ id, name string }

func externalGroups(ctx context.Context, c *Client, appID string, names []string) ([]group, error) {
	var out listResponse
	q := url.Values{"fields[betaGroups]": {"name,isInternalGroup"}, "limit": {"200"}}
	if err := c.do(ctx, http.MethodGet, "/v1/apps/"+appID+"/betaGroups", q, nil, &out); err != nil {
		return nil, fmt.Errorf("list beta groups: %w", err)
	}
	var all []group
	for _, r := range out.Data {
		var a struct {
			Name     string `json:"name"`
			Internal bool   `json:"isInternalGroup"`
		}
		_ = json.Unmarshal(r.Attributes, &a)
		// Internal groups receive every build automatically; linking builds
		// to them via this endpoint is rejected by the API.
		if !a.Internal {
			all = append(all, group{id: r.ID, name: a.Name})
		}
	}
	if len(names) == 0 {
		if len(all) == 0 {
			return nil, errors.New("app has no external TestFlight groups")
		}
		return all, nil
	}
	var picked []group
	for _, want := range names {
		found := false
		for _, g := range all {
			if strings.EqualFold(strings.TrimSpace(want), g.name) {
				picked = append(picked, g)
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("external TestFlight group %q not found", want)
		}
	}
	return picked, nil
}

func waitForBuild(ctx context.Context, c *Client, appID string, opt Options, logf func(string, ...any)) (string, error) {
	poll := opt.PollInterval
	if poll <= 0 {
		poll = 30 * time.Second
	}
	timeout := opt.Timeout
	if timeout <= 0 {
		timeout = 45 * time.Minute
	}
	deadline := time.Now().Add(timeout)
	q := url.Values{
		"filter[app]":                       {appID},
		"filter[version]":                   {opt.Build},
		"filter[preReleaseVersion.version]": {opt.Version},
		"fields[builds]":                    {"version,processingState"},
	}
	last := ""
	for {
		var out listResponse
		if err := c.do(ctx, http.MethodGet, "/v1/builds", q, nil, &out); err != nil {
			return "", fmt.Errorf("query build: %w", err)
		}
		state := "NOT_VISIBLE"
		if len(out.Data) > 0 {
			var a struct {
				State string `json:"processingState"`
			}
			_ = json.Unmarshal(out.Data[0].Attributes, &a)
			state = a.State
			switch state {
			case "VALID":
				logf("Build %s (%s) finished processing", opt.Version, opt.Build)
				return out.Data[0].ID, nil
			case "FAILED", "INVALID":
				return "", fmt.Errorf("build %s (%s) processing ended in state %s", opt.Version, opt.Build, state)
			}
		}
		if state != last {
			logf("Waiting for build %s (%s): %s", opt.Version, opt.Build, state)
			last = state
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("timed out after %s waiting for build %s (%s); last state %s", timeout, opt.Version, opt.Build, state)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(poll):
		}
	}
}

func setWhatsNew(ctx context.Context, c *Client, buildID, locale, text string) error {
	// Apple caps "What to Test" at 4000 characters.
	if r := []rune(text); len(r) > 4000 {
		text = string(r[:3997]) + "..."
	}
	var out listResponse
	if err := c.do(ctx, http.MethodGet, "/v1/builds/"+buildID+"/betaBuildLocalizations", nil, nil, &out); err != nil {
		return err
	}
	if len(out.Data) > 0 {
		for _, loc := range out.Data {
			body := map[string]any{"data": map[string]any{
				"type": "betaBuildLocalizations", "id": loc.ID,
				"attributes": map[string]string{"whatsNew": text},
			}}
			if err := c.do(ctx, http.MethodPatch, "/v1/betaBuildLocalizations/"+loc.ID, nil, body, nil); err != nil {
				return err
			}
		}
		return nil
	}
	body := map[string]any{"data": map[string]any{
		"type":       "betaBuildLocalizations",
		"attributes": map[string]string{"locale": locale, "whatsNew": text},
		"relationships": map[string]any{
			"build": map[string]any{"data": map[string]string{"type": "builds", "id": buildID}},
		},
	}}
	return c.do(ctx, http.MethodPost, "/v1/betaBuildLocalizations", nil, body, nil)
}

// submitForReview returns false (no error) when Apple reports the build is
// already submitted or approved (HTTP 409), which happens on re-runs.
func submitForReview(ctx context.Context, c *Client, buildID string) (bool, error) {
	body := map[string]any{"data": map[string]any{
		"type": "betaAppReviewSubmissions",
		"relationships": map[string]any{
			"build": map[string]any{"data": map[string]string{"type": "builds", "id": buildID}},
		},
	}}
	err := c.do(ctx, http.MethodPost, "/v1/betaAppReviewSubmissions", nil, body, nil)
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusConflict {
		return false, nil
	}
	return err == nil, err
}
