package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	kimiQuotaPath  = "/coding/v1/usages"
	dshBalanceURL  = "https://api.deepseek.com/user/balance"
	kimiChinaHost  = "api.kimi.com"
	kimiGlobalHost = "api.kimi.ai"
)

func (s quotaSource) kimi(ctx context.Context) (Quota, error) {
	host, token := s.kimiCredentials()
	if token == "" {
		return Quota{}, ErrQuotaUnavailable
	}
	return s.fetch(ctx, "https://"+host+kimiQuotaPath, token, nil, parseKimiQuota)
}

func (s quotaSource) kimiCredentials() (host, token string) {
	host = kimiChinaHost
	var dirs []string
	if strings.TrimSpace(s.getenv("KIMI_CODE_HOME")) != "" {
		dirs = append(dirs, s.dir("KIMI_CODE_HOME"))
	} else if s.home != "" {
		dirs = append(dirs, filepath.Join(s.home, ".kimi-code"), filepath.Join(s.home, ".kimi"))
	}

	// Read config.toml first to determine regional host (api.kimi.com vs api.kimi.ai)
	// and any configured Kimi provider API key.
	var configKey string
	for _, dir := range dirs {
		if raw, err := os.ReadFile(filepath.Join(dir, "config.toml")); err == nil && len(raw) > 0 {
			h, k := parseKimiConfigAuth(raw)
			if h != "" {
				host = h
			}
			if k != "" && configKey == "" {
				configKey = k
			}
		}
		for _, name := range []string{"credentials.json", "oauth.json", "auth.json"} {
			if tok := readKimiJSONToken(filepath.Join(dir, name)); tok != "" {
				return host, tok
			}
		}
	}
	if configKey != "" {
		return host, configKey
	}
	return host, firstNonEmpty(s.getenv("KIMI_API_KEY"), s.getenv("MOONSHOT_API_KEY"))
}

func kimiQuotaHost(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	switch strings.ToLower(u.Hostname()) {
	case kimiGlobalHost:
		return kimiGlobalHost
	case kimiChinaHost:
		return kimiChinaHost
	default:
		return ""
	}
}

func parseKimiConfigAuth(raw []byte) (host, apiKey string) {
	unquote := func(s string) string {
		s = strings.TrimSpace(s)
		if idx := strings.Index(s, " #"); idx >= 0 {
			s = strings.TrimSpace(s[:idx])
		}
		return strings.Trim(s, `"'`)
	}
	inKimiProvider := false
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			hdr := strings.ToLower(strings.TrimSpace(trimmed[1 : len(trimmed)-1]))
			inKimiProvider = strings.HasPrefix(hdr, "providers.") && (strings.Contains(hdr, "kimi") || strings.Contains(hdr, "moonshot"))
			continue
		}
		if !inKimiProvider {
			continue
		}
		key, val, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		v := unquote(val)
		switch key {
		case "base_url":
			if h := kimiQuotaHost(v); h != "" {
				host = h
			}
		case "api_key":
			if v != "" && apiKey == "" {
				apiKey = v
			}
		}
	}
	return host, apiKey
}

func readKimiJSONToken(path string) string {
	raw, ok := quotaJSON[map[string]any](path)
	if !ok {
		return ""
	}
	for _, k := range []string{"access_token", "accessToken", "token", "api_key", "apiKey"} {
		if v, ok := raw[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	for _, nested := range []string{"oauth", "kimi", "credentials"} {
		if sub, ok := raw[nested].(map[string]any); ok {
			for _, k := range []string{"access_token", "accessToken", "token", "api_key", "apiKey"} {
				if v, ok := sub[k].(string); ok && strings.TrimSpace(v) != "" {
					return strings.TrimSpace(v)
				}
			}
		}
	}
	return ""
}

func parseKimiQuota(data []byte) (Quota, error) {
	type bucket struct {
		Limit     json.RawMessage `json:"limit"`
		Used      json.RawMessage `json:"used"`
		Remaining json.RawMessage `json:"remaining"`
		ResetTime string          `json:"resetTime"`
	}
	var reply struct {
		User struct {
			Membership struct {
				Level string `json:"level"`
			} `json:"membership"`
		} `json:"user"`
		Usage  *bucket `json:"usage"`
		Limits []struct {
			Window struct {
				Duration int    `json:"duration"`
				TimeUnit string `json:"timeUnit"`
			} `json:"window"`
			Detail bucket `json:"detail"`
		} `json:"limits"`
		Parallel *struct {
			Limit json.RawMessage `json:"limit"`
		} `json:"parallel"`
	}
	if err := json.Unmarshal(data, &reply); err != nil {
		return Quota{}, err
	}

	parseNum := func(raw json.RawMessage) (float64, bool) {
		s := strings.TrimSpace(strings.Trim(string(raw), `"`))
		if s == "" || s == "null" {
			return 0, false
		}
		v, err := strconv.ParseFloat(s, 64)
		return v, err == nil
	}
	bucketPercent := func(b bucket) *float64 {
		limit, okL := parseNum(b.Limit)
		if !okL || limit <= 0 {
			return nil
		}
		if used, okU := parseNum(b.Used); okU {
			pct := used / limit * 100
			return &pct
		}
		if rem, okR := parseNum(b.Remaining); okR {
			pct := (limit - rem) / limit * 100
			return &pct
		}
		return nil
	}

	q := Quota{Plan: formatKimiPlan(reply.User.Membership.Level)}
	for _, lim := range reply.Limits {
		mins := lim.Window.Duration
		switch strings.ToUpper(strings.TrimSpace(lim.Window.TimeUnit)) {
		case "TIME_UNIT_HOUR":
			mins *= 60
		case "TIME_UNIT_DAY":
			mins *= 1440
		case "TIME_UNIT_SECOND":
			mins /= 60
		}
		if mins <= 0 {
			mins = quotaFiveHours
		}
		q.addWindow("", mins, bucketPercent(lim.Detail), quotaTime(lim.Detail.ResetTime))
	}
	if reply.Usage != nil {
		if pct := bucketPercent(*reply.Usage); pct != nil {
			q.addWindow("", quotaWeek, pct, quotaTime(reply.Usage.ResetTime))
		}
	}
	return q.reading()
}

func formatKimiPlan(level string) string {
	s := strings.TrimSpace(level)
	s = strings.TrimPrefix(strings.ToUpper(s), "LEVEL_")
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	return strings.ToUpper(lower[:1]) + lower[1:]
}

func (s quotaSource) dsh(ctx context.Context) (Quota, error) {
	token := s.dshToken()
	if token == "" {
		return Quota{}, ErrQuotaUnavailable
	}
	return s.fetch(ctx, dshBalanceURL, token, nil, parseDSHQuota)
}

func (s quotaSource) dshToken() string {
	if key := strings.TrimSpace(s.getenv("DEEPSEEK_API_KEY")); key != "" {
		return key
	}
	dshHome := s.dir("DSH_HOME", ".dsh")
	if dshHome == "" {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(dshHome, ".credentials.yaml"))
	if err != nil || len(raw) == 0 {
		return ""
	}
	return parseDSHCredentialsKey(raw)
}

func parseDSHCredentialsKey(raw []byte) string {
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		k, v, ok := strings.Cut(trimmed, ":")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		if key != "apikey" && key != "api_key" && key != "deepseek_api_key" {
			continue
		}
		val := strings.TrimSpace(v)
		if idx := strings.Index(val, " #"); idx >= 0 {
			val = strings.TrimSpace(val[:idx])
		}
		val = strings.Trim(val, `"'`)
		if val != "" {
			return val
		}
	}
	return ""
}

func parseDSHQuota(data []byte) (Quota, error) {
	var reply struct {
		IsAvailable  *bool `json:"is_available"`
		BalanceInfos []struct {
			Currency        string `json:"currency"`
			TotalBalance    string `json:"total_balance"`
			GrantedBalance  string `json:"granted_balance"`
			ToppedUpBalance string `json:"topped_up_balance"`
		} `json:"balance_infos"`
	}
	if err := json.Unmarshal(data, &reply); err != nil {
		return Quota{}, err
	}
	if reply.IsAvailable == nil && len(reply.BalanceInfos) == 0 {
		return Quota{}, ErrQuotaUnavailable
	}
	q := Quota{}
	for _, info := range reply.BalanceInfos {
		bal := strings.TrimSpace(info.TotalBalance)
		cur := strings.ToUpper(strings.TrimSpace(info.Currency))
		if bal == "" {
			continue
		}
		if cur != "" {
			q.Details = append(q.Details, fmt.Sprintf("Balance: %s %s", bal, cur))
		} else {
			q.Details = append(q.Details, "Balance: "+bal)
		}
	}
	if len(q.Details) == 0 && reply.IsAvailable != nil && !*reply.IsAvailable {
		q.Details = append(q.Details, "Balance unavailable")
	}
	return q.reading()
}
