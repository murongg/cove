package agent

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	droidAPIBaseURL          = "https://api.factory.ai"
	droidAuthMePath          = "/api/app/auth/me"
	droidBillingLimitsPath   = "/api/billing/limits"
	droidSubscriptionPath    = "/api/organization/subscription/usage"
	droidKeychainService     = "Factory CLI"
	droidKeychainAccount     = "auth-encryption-key"
	droidKeychainReadTimeout = 5 * time.Second
)

func (s quotaSource) droid(ctx context.Context) (Quota, error) {
	token := s.droidToken(ctx)
	if strings.TrimSpace(token) == "" || strings.ContainsAny(token, "\r\n") {
		return Quota{}, ErrQuotaUnavailable
	}

	var (
		plan   string
		userID string
	)
	if body, status, err := s.droidGET(ctx, droidAPIBaseURL+droidAuthMePath, token); err == nil {
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			return Quota{}, ErrQuotaUnavailable
		}
		if status == http.StatusOK {
			plan, userID = parseDroidAuthMe(body)
		}
	}

	// Prefer Factory's rolling token-rate-limits endpoint when enabled for the account.
	if body, status, err := s.droidGET(ctx, droidAPIBaseURL+droidBillingLimitsPath, token); err == nil {
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			return Quota{}, ErrQuotaUnavailable
		}
		if status == http.StatusOK {
			if q, ok, parseErr := parseDroidBillingLimits(body, time.Now()); ok && parseErr == nil {
				q.Plan = firstNonEmpty(plan, q.Plan)
				return q.reading()
			}
		}
	}

	// Fall back to Factory's organization subscription usage endpoint.
	usageURL := droidAPIBaseURL + droidSubscriptionPath + "?useCache=true"
	if userID != "" {
		usageURL += "&userId=" + url.QueryEscape(userID)
	}
	q, err := s.fetch(ctx, usageURL, token, droidQuotaHeaders(), parseDroidSubscriptionUsage)
	if err != nil {
		return Quota{}, err
	}
	q.Plan = firstNonEmpty(plan, q.Plan)
	return q.reading()
}

func droidQuotaHeaders() map[string]string {
	return map[string]string{
		"Content-Type":     "application/json",
		"Origin":           "https://app.factory.ai",
		"Referer":          "https://app.factory.ai/",
		"x-factory-client": "web-app",
	}
}

func (s quotaSource) droidGET(ctx context.Context, rawURL, token string) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(ctx, quotaHTTPTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, 0, errQuotaRead
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	for k, v := range droidQuotaHeaders() {
		req.Header.Set(k, v)
	}
	client := *s.http
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req)
	if err != nil {
		return nil, 0, errQuotaRead
	}
	defer res.Body.Close()
	body, err := readQuotaBytes(res.Body)
	if err != nil {
		return nil, res.StatusCode, errQuotaRead
	}
	return body, res.StatusCode, nil
}

func (s quotaSource) droidToken(ctx context.Context) string {
	if tok := strings.TrimSpace(s.getenv("FACTORY_API_KEY")); tok != "" {
		return tok
	}
	dir := s.dir("FACTORY_HOME", ".factory")
	if dir == "" {
		return ""
	}
	for _, name := range []string{"auth.json", "credentials.json"} {
		if tok := readDroidJSONToken(filepath.Join(dir, name)); tok != "" {
			return tok
		}
	}
	if tok := s.readDroidAuthV2Token(ctx, dir); tok != "" {
		return tok
	}
	return ""
}

func readDroidJSONToken(path string) string {
	raw, ok := quotaJSON[map[string]any](path)
	if !ok {
		return ""
	}
	return extractDroidTokenFromMap(raw)
}

func extractDroidTokenFromMap(m map[string]any) string {
	for _, key := range []string{"access_token", "accessToken", "token", "apiKey", "api_key"} {
		if v, ok := m[key].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	for _, nested := range []string{"auth", "oauth", "credentials", "session"} {
		if sub, ok := m[nested].(map[string]any); ok {
			if tok := extractDroidTokenFromMap(sub); tok != "" {
				return tok
			}
		}
	}
	return ""
}

// readDroidAuthV2Token decrypts Factory CLI's AES-256-GCM auth.v2.file using
// either the plaintext fallback auth.v2.key or the macOS Keychain encryption key
// stored under service "Factory CLI" / account "auth-encryption-key".
func (s quotaSource) readDroidAuthV2Token(ctx context.Context, dir string) string {
	encPath := filepath.Join(dir, "auth.v2.file")
	info, err := os.Stat(encPath)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxQuotaResponse {
		return ""
	}
	encRaw, err := os.ReadFile(encPath)
	if err != nil || len(encRaw) == 0 {
		return ""
	}
	key := s.readDroidAuthV2Key(ctx, dir)
	if len(key) == 0 {
		return ""
	}
	plain, err := decryptDroidAuthV2(encRaw, key)
	if err != nil {
		return ""
	}
	var doc map[string]any
	if json.Unmarshal(plain, &doc) != nil {
		return ""
	}
	return extractDroidTokenFromMap(doc)
}

func (s quotaSource) readDroidAuthV2Key(ctx context.Context, dir string) []byte {
	keyPath := filepath.Join(dir, "auth.v2.key")
	if info, err := os.Stat(keyPath); err == nil && info.Mode().IsRegular() && info.Size() <= 4096 {
		if raw, err := os.ReadFile(keyPath); err == nil {
			if k := decodeDroidAESKey(raw); len(k) > 0 {
				return k
			}
		}
	}
	if runtime.GOOS == "darwin" && s.run != nil {
		keyCtx, cancel := context.WithTimeout(ctx, droidKeychainReadTimeout)
		raw, err := s.run(keyCtx, "/usr/bin/security", nil, "find-generic-password", "-s", droidKeychainService, "-a", droidKeychainAccount, "-w")
		cancel()
		if err == nil {
			if k := decodeDroidAESKey(raw); len(k) > 0 {
				return k
			}
		}
	}
	return nil
}

func decodeDroidAESKey(raw []byte) []byte {
	if len(raw) == 32 || len(raw) == 24 || len(raw) == 16 {
		return raw
	}
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return nil
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil && (len(b) == 32 || len(b) == 24 || len(b) == 16) {
			return b
		}
	}
	return nil
}

func decryptDroidAuthV2(raw, key []byte) ([]byte, error) {
	var env struct {
		IV         string `json:"iv"`
		Tag        string `json:"tag"`
		Ciphertext string `json:"ciphertext"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, err
	}
	decodeB64 := func(s string) ([]byte, error) {
		s = strings.TrimSpace(s)
		if b, err := base64.StdEncoding.DecodeString(s); err == nil {
			return b, nil
		}
		return base64.RawStdEncoding.DecodeString(s)
	}
	iv, err := decodeB64(env.IV)
	if err != nil {
		return nil, err
	}
	tag, err := decodeB64(env.Tag)
	if err != nil {
		return nil, err
	}
	ct, err := decodeB64(env.Ciphertext)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCMWithNonceSize(block, len(iv))
	if err != nil {
		return nil, err
	}
	combined := make([]byte, 0, len(ct)+len(tag))
	combined = append(combined, ct...)
	combined = append(combined, tag...)
	return gcm.Open(nil, iv, combined, nil)
}

func parseDroidAuthMe(data []byte) (plan, userID string) {
	var reply struct {
		UserProfile *struct {
			ID string `json:"id"`
		} `json:"userProfile"`
		Organization *struct {
			Subscription *struct {
				FactoryTier     string `json:"factoryTier"`
				OrbSubscription *struct {
					Plan *struct {
						Name string `json:"name"`
					} `json:"plan"`
				} `json:"orbSubscription"`
			} `json:"subscription"`
		} `json:"organization"`
	}
	if json.Unmarshal(data, &reply) != nil {
		return "", ""
	}
	if reply.UserProfile != nil {
		userID = strings.TrimSpace(reply.UserProfile.ID)
	}
	if reply.Organization != nil && reply.Organization.Subscription != nil {
		sub := reply.Organization.Subscription
		var planName string
		if sub.OrbSubscription != nil && sub.OrbSubscription.Plan != nil {
			planName = strings.TrimSpace(sub.OrbSubscription.Plan.Name)
		}
		tier := strings.TrimSpace(sub.FactoryTier)
		plan = firstNonEmpty(planName, tier)
	}
	return plan, userID
}

type droidBillingWindow struct {
	UsedPercent      float64         `json:"usedPercent"`
	WindowEnd        json.RawMessage `json:"windowEnd"`
	SecondsRemaining *float64        `json:"secondsRemaining"`
}

func (w droidBillingWindow) hasData() bool {
	return w.UsedPercent > 0 || len(w.WindowEnd) > 0 && string(w.WindowEnd) != "null" || w.SecondsRemaining != nil
}

func (w droidBillingWindow) resetAt(now time.Time) time.Time {
	if w.SecondsRemaining != nil && *w.SecondsRemaining > 0 {
		return now.Add(time.Duration(*w.SecondsRemaining * float64(time.Second)))
	}
	if len(w.WindowEnd) > 0 && string(w.WindowEnd) != "null" {
		if ts := quotaTimestamp(w.WindowEnd); ts.After(now) {
			return ts
		}
	}
	return time.Time{}
}

func (w droidBillingWindow) effectiveUsedPercent(now time.Time) float64 {
	// Factory can retain stale values after a short rolling window expires.
	// Mirror the web UI by treating expired windows without secondsRemaining as reset.
	if w.resetAt(now).IsZero() && len(w.WindowEnd) > 0 && string(w.WindowEnd) != "null" && w.SecondsRemaining == nil {
		return 0
	}
	return min(100, max(0, w.UsedPercent))
}

type droidLimitPool struct {
	FiveHour droidBillingWindow `json:"fiveHour"`
	Weekly   droidBillingWindow `json:"weekly"`
	Monthly  droidBillingWindow `json:"monthly"`
}

func (p droidLimitPool) hasUsageData() bool {
	return p.FiveHour.hasData() || p.Weekly.hasData() || p.Monthly.hasData()
}

func parseDroidBillingLimits(data []byte, now time.Time) (Quota, bool, error) {
	var reply struct {
		UsesTokenRateLimitsBilling bool `json:"usesTokenRateLimitsBilling"`
		Limits                     *struct {
			Standard droidLimitPool  `json:"standard"`
			Core     *droidLimitPool `json:"core"`
		} `json:"limits"`
		ExtraUsageBalanceCents int `json:"extraUsageBalanceCents"`
	}
	if err := json.Unmarshal(data, &reply); err != nil {
		return Quota{}, false, err
	}
	if !reply.UsesTokenRateLimitsBilling || reply.Limits == nil {
		return Quota{}, false, nil
	}

	var q Quota
	addPool := func(prefix string, pool droidLimitPool) {
		for _, item := range []struct {
			win     droidBillingWindow
			minutes int
		}{
			{pool.FiveHour, quotaFiveHours},
			{pool.Weekly, quotaWeek},
			{pool.Monthly, quotaMonth},
		} {
			used := item.win.effectiveUsedPercent(now)
			q.addWindow(prefix, item.minutes, &used, item.win.resetAt(now))
		}
	}
	addPool("", reply.Limits.Standard)
	if reply.Limits.Core != nil && reply.Limits.Core.hasUsageData() {
		addPool("Core", *reply.Limits.Core)
	}
	if reply.ExtraUsageBalanceCents > 0 {
		q.Details = append(q.Details, fmt.Sprintf("Extra usage $%.2f", float64(reply.ExtraUsageBalanceCents)/100.0))
	}
	out, err := q.reading()
	return out, true, err
}

func parseDroidSubscriptionUsage(data []byte) (Quota, error) {
	type tokenPool struct {
		UserTokens     int64    `json:"userTokens"`
		TotalAllowance int64    `json:"totalAllowance"`
		BasicAllowance int64    `json:"basicAllowance"`
		UsedRatio      *float64 `json:"usedRatio"`
	}
	var reply struct {
		Usage *struct {
			EndDate  json.RawMessage `json:"endDate"`
			Standard *tokenPool      `json:"standard"`
			Premium  *tokenPool      `json:"premium"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &reply); err != nil {
		return Quota{}, err
	}
	if reply.Usage == nil {
		return Quota{}, ErrQuotaUnavailable
	}

	reset := quotaTimestamp(reply.Usage.EndDate)
	calcPercent := func(p *tokenPool) *float64 {
		if p == nil {
			return nil
		}
		allowance := p.TotalAllowance
		if allowance <= 0 {
			allowance = p.BasicAllowance
		}
		if p.UsedRatio != nil && !math.IsNaN(*p.UsedRatio) && !math.IsInf(*p.UsedRatio, 0) {
			r := *p.UsedRatio
			var pct float64
			if allowance > 0 || r <= 1.0 {
				pct = r * 100.0
			} else {
				pct = r
			}
			pct = min(100, max(0, pct))
			return &pct
		}
		if allowance > 0 {
			pct := min(100, max(0, (float64(p.UserTokens)/float64(allowance))*100.0))
			return &pct
		}
		return nil
	}

	var q Quota
	if pct := calcPercent(reply.Usage.Standard); pct != nil {
		q.addWindow("Standard", quotaMonth, pct, reset)
	}
	if pct := calcPercent(reply.Usage.Premium); pct != nil {
		q.addWindow("Premium", quotaMonth, pct, reset)
	}
	return q.reading()
}
