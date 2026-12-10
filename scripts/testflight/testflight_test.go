package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeASC is a synthetic in-memory App Store Connect API used to exercise the
// distribution flow without touching Apple's servers.
type fakeASC struct {
	mu            sync.Mutex
	buildPolls    int
	buildStates   []string // processingState returned per poll; "" = not yet visible
	localizations []map[string]any
	reviewStatus  int
	calls         []string
	bodies        map[string]string
}

func (f *fakeASC) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, _ := io.ReadAll(r.Body)
		key := r.Method + " " + r.URL.Path
		f.calls = append(f.calls, key)
		if f.bodies == nil {
			f.bodies = map[string]string{}
		}
		f.bodies[key] = string(body)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case key == "GET /v1/apps":
			if r.URL.Query().Get("filter[bundleId]") != "dev.example.app" {
				t.Errorf("unexpected bundle filter %q", r.URL.RawQuery)
			}
			io.WriteString(w, `{"data":[{"id":"APP1","attributes":{"bundleId":"dev.example.app","primaryLocale":"en-US"}}]}`)
		case key == "GET /v1/builds":
			q := r.URL.Query()
			if q.Get("filter[app]") != "APP1" || q.Get("filter[version]") != "101" || q.Get("filter[preReleaseVersion.version]") != "0.1.1" {
				t.Errorf("unexpected build filter %q", r.URL.RawQuery)
			}
			state := f.buildStates[min(f.buildPolls, len(f.buildStates)-1)]
			f.buildPolls++
			if state == "" {
				io.WriteString(w, `{"data":[]}`)
				return
			}
			io.WriteString(w, `{"data":[{"id":"BUILD1","attributes":{"version":"101","processingState":"`+state+`"}}]}`)
		case key == "GET /v1/builds/BUILD1/betaBuildLocalizations":
			out, _ := json.Marshal(map[string]any{"data": f.localizations})
			w.Write(out)
		case key == "PATCH /v1/betaBuildLocalizations/LOC1", key == "POST /v1/betaBuildLocalizations":
			io.WriteString(w, `{"data":{"id":"LOC1"}}`)
		case key == "GET /v1/apps/APP1/betaGroups":
			io.WriteString(w, `{"data":[
				{"id":"G-INT","attributes":{"name":"Team","isInternalGroup":true}},
				{"id":"G-EXT1","attributes":{"name":"Public Beta","isInternalGroup":false}},
				{"id":"G-EXT2","attributes":{"name":"Friends","isInternalGroup":false}}]}`)
		case key == "POST /v1/betaAppReviewSubmissions":
			w.WriteHeader(f.reviewStatus)
			if f.reviewStatus >= 400 {
				io.WriteString(w, `{"errors":[{"status":"409","code":"ENTITY_ERROR","detail":"already submitted"}]}`)
				return
			}
			io.WriteString(w, `{"data":{"id":"SUB1"}}`)
		case strings.HasPrefix(key, "POST /v1/betaGroups/") && strings.HasSuffix(key, "/relationships/builds"):
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s", key)
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func testKeyPEM(t *testing.T) string {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func newTestClient(t *testing.T, srv *httptest.Server) *Client {
	t.Helper()
	signer, err := NewTokenSigner(testKeyPEM(t), "KEYID12345", "issuer-uuid")
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	return &Client{BaseURL: srv.URL, HTTP: srv.Client(), Signer: signer}
}

func TestDistributeWaitsForProcessingAndTargetsExternalGroups(t *testing.T) {
	f := &fakeASC{
		buildStates:   []string{"", "PROCESSING", "VALID"},
		localizations: []map[string]any{{"id": "LOC1", "attributes": map[string]any{"locale": "en-US"}}},
		reviewStatus:  http.StatusCreated,
	}
	srv := httptest.NewServer(f.handler(t))
	defer srv.Close()

	res, err := Distribute(context.Background(), newTestClient(t, srv), Options{
		BundleID:     "dev.example.app",
		Version:      "0.1.1",
		Build:        "101",
		WhatsNew:     "- Tailscale pairing",
		PollInterval: time.Millisecond,
		Timeout:      time.Second,
	})
	if err != nil {
		t.Fatalf("distribute: %v", err)
	}
	if f.buildPolls != 3 {
		t.Fatalf("expected 3 build polls until VALID, got %d", f.buildPolls)
	}
	if strings.Join(res.Groups, ",") != "Public Beta,Friends" {
		t.Fatalf("expected all external groups by default, got %v", res.Groups)
	}
	if !res.SubmittedForReview {
		t.Fatalf("expected beta review submission")
	}
	if !strings.Contains(f.bodies["PATCH /v1/betaBuildLocalizations/LOC1"], "Tailscale pairing") {
		t.Fatalf("expected whatsNew patched, got %q", f.bodies["PATCH /v1/betaBuildLocalizations/LOC1"])
	}
	for _, g := range []string{"G-EXT1", "G-EXT2"} {
		body := f.bodies["POST /v1/betaGroups/"+g+"/relationships/builds"]
		if !strings.Contains(body, `"BUILD1"`) {
			t.Fatalf("expected build linked to %s, body=%q", g, body)
		}
	}
	for _, c := range f.calls {
		if strings.Contains(c, "G-INT") {
			t.Fatalf("internal group must not be targeted: %v", f.calls)
		}
	}
	// What to Test must be set before review: Apple rejects submissions without it.
	idx := func(k string) int {
		for i, c := range f.calls {
			if c == k {
				return i
			}
		}
		return -1
	}
	if idx("PATCH /v1/betaBuildLocalizations/LOC1") > idx("POST /v1/betaAppReviewSubmissions") {
		t.Fatalf("whatsNew must be set before review submission: %v", f.calls)
	}
}

func TestDistributeCreatesLocalizationAndFiltersGroupsByName(t *testing.T) {
	f := &fakeASC{buildStates: []string{"VALID"}, reviewStatus: http.StatusConflict}
	srv := httptest.NewServer(f.handler(t))
	defer srv.Close()

	res, err := Distribute(context.Background(), newTestClient(t, srv), Options{
		BundleID:     "dev.example.app",
		Version:      "0.1.1",
		Build:        "101",
		WhatsNew:     "notes",
		Groups:       []string{"friends"},
		PollInterval: time.Millisecond,
		Timeout:      time.Second,
	})
	if err != nil {
		t.Fatalf("distribute: %v", err)
	}
	if !strings.Contains(f.bodies["POST /v1/betaBuildLocalizations"], `"en-US"`) {
		t.Fatalf("expected localization created with primary locale, got %q", f.bodies["POST /v1/betaBuildLocalizations"])
	}
	if strings.Join(res.Groups, ",") != "Friends" {
		t.Fatalf("expected case-insensitive name filter, got %v", res.Groups)
	}
	// A 409 (already submitted / approved) must not block adding testers.
	if res.SubmittedForReview {
		t.Fatalf("409 should be reported as not newly submitted")
	}
}

func TestDistributeFailsOnUnknownGroupAndInvalidBuild(t *testing.T) {
	f := &fakeASC{buildStates: []string{"VALID"}, reviewStatus: http.StatusCreated}
	srv := httptest.NewServer(f.handler(t))
	defer srv.Close()
	_, err := Distribute(context.Background(), newTestClient(t, srv), Options{
		BundleID: "dev.example.app", Version: "0.1.1", Build: "101",
		Groups: []string{"Nope"}, PollInterval: time.Millisecond, Timeout: time.Second,
	})
	if err == nil || !strings.Contains(err.Error(), "Nope") {
		t.Fatalf("expected unknown group error, got %v", err)
	}

	bad := &fakeASC{buildStates: []string{"INVALID"}, reviewStatus: http.StatusCreated}
	srv2 := httptest.NewServer(bad.handler(t))
	defer srv2.Close()
	_, err = Distribute(context.Background(), newTestClient(t, srv2), Options{
		BundleID: "dev.example.app", Version: "0.1.1", Build: "101",
		PollInterval: time.Millisecond, Timeout: time.Second,
	})
	if err == nil || !strings.Contains(err.Error(), "INVALID") {
		t.Fatalf("expected invalid build error, got %v", err)
	}
}

func TestDistributeTimesOutWhenBuildNeverAppears(t *testing.T) {
	f := &fakeASC{buildStates: []string{""}}
	srv := httptest.NewServer(f.handler(t))
	defer srv.Close()
	_, err := Distribute(context.Background(), newTestClient(t, srv), Options{
		BundleID: "dev.example.app", Version: "0.1.1", Build: "101",
		PollInterval: time.Millisecond, Timeout: 20 * time.Millisecond,
	})
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected timeout, got %v", err)
	}
}

func TestTokenSignerProducesVerifiableES256JWT(t *testing.T) {
	pemKey := testKeyPEM(t)
	for _, raw := range []string{pemKey, base64.StdEncoding.EncodeToString([]byte(pemKey))} {
		signer, err := NewTokenSigner(raw, "KEYID12345", "issuer-uuid")
		if err != nil {
			t.Fatalf("signer: %v", err)
		}
		tok, err := signer.Token(time.Unix(1_800_000_000, 0))
		if err != nil {
			t.Fatalf("token: %v", err)
		}
		parts := strings.Split(tok, ".")
		if len(parts) != 3 {
			t.Fatalf("expected 3 JWT parts, got %d", len(parts))
		}
		hdr, _ := base64.RawURLEncoding.DecodeString(parts[0])
		claims, _ := base64.RawURLEncoding.DecodeString(parts[1])
		if !strings.Contains(string(hdr), `"kid":"KEYID12345"`) || !strings.Contains(string(hdr), `"ES256"`) {
			t.Fatalf("bad header %s", hdr)
		}
		var c map[string]any
		_ = json.Unmarshal(claims, &c)
		if c["iss"] != "issuer-uuid" || c["aud"] != "appstoreconnect-v1" {
			t.Fatalf("bad claims %s", claims)
		}
		// Apple rejects tokens valid for more than 20 minutes.
		if exp, iat := c["exp"].(float64), c["iat"].(float64); exp-iat > 20*60 {
			t.Fatalf("token lifetime too long: %v", exp-iat)
		}
		sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
		sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		pub := &signer.key.PublicKey
		if len(sig) != 64 || !ecdsa.Verify(pub, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
			t.Fatalf("signature does not verify")
		}
	}
	if _, err := NewTokenSigner("garbage", "K", "I"); err == nil {
		t.Fatalf("expected error for invalid key")
	}
}

func TestNextBuildNumberPaginatesAndComparesNumerically(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/apps":
			io.WriteString(w, `{"data":[{"id":"APP1","attributes":{"bundleId":"dev.example.app"}}]}`)
		case r.URL.Path == "/v1/builds" && r.URL.Query().Get("cursor") == "":
			if r.URL.Query().Get("filter[app]") != "APP1" {
				t.Errorf("expected app filter, got %q", r.URL.RawQuery)
			}
			// Include "99" > "102" lexicographically and a non-numeric value to
			// verify numeric comparison and graceful skipping.
			io.WriteString(w, `{"data":[`+
				`{"id":"B1","attributes":{"version":"99"}},`+
				`{"id":"B2","attributes":{"version":"not-a-number"}},`+
				`{"id":"B3","attributes":{"version":"2"}}`+
				`],"links":{"next":"`+srv.URL+`/v1/builds?cursor=page2"}}`)
		case r.URL.Path == "/v1/builds" && r.URL.Query().Get("cursor") == "page2":
			io.WriteString(w, `{"data":[`+
				`{"id":"B4","attributes":{"version":"102"}},`+
				`{"id":"B5","attributes":{"version":"101"}}`+
				`],"links":{}}`)
		default:
			t.Errorf("unexpected request %s?%s", r.URL.Path, r.URL.RawQuery)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	got, err := NextBuildNumber(context.Background(), newTestClient(t, srv), "dev.example.app")
	if err != nil {
		t.Fatalf("NextBuildNumber: %v", err)
	}
	if got != 103 {
		t.Fatalf("NextBuildNumber = %d, want 103", got)
	}
}

func TestNextBuildNumberStartsAtOneWhenNoBuildsExist(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/apps":
			io.WriteString(w, `{"data":[{"id":"APP1","attributes":{"bundleId":"dev.example.app"}}]}`)
		case "/v1/builds":
			io.WriteString(w, `{"data":[]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	got, err := NextBuildNumber(context.Background(), newTestClient(t, srv), "dev.example.app")
	if err != nil {
		t.Fatalf("NextBuildNumber: %v", err)
	}
	if got != 1 {
		t.Fatalf("NextBuildNumber = %d, want 1", got)
	}
}
