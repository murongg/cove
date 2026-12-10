package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"
)

func (s quotaSource) claude(ctx context.Context) (Quota, error) {
	if token := strings.TrimSpace(s.getenv("CLAUDE_CODE_OAUTH_TOKEN")); token != "" {
		return s.claudeWeb(ctx, token)
	}
	for _, name := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY"} {
		if v := s.getenv(name); v != "" && v != "0" && v != "false" {
			return Quota{}, ErrQuotaUnavailable
		}
	}
	type credential struct {
		OAuth struct {
			Access string `json:"accessToken"`
			Plan   string `json:"subscriptionType"`
		} `json:"claudeAiOauth"`
	}
	var auth credential
	dir := s.dir("CLAUDE_CONFIG_DIR", ".claude")
	if runtime.GOOS == "darwin" {
		service := "Claude Code-credentials"
		if s.getenv("CLAUDE_CONFIG_DIR") != "" {
			digest := sha256.Sum256([]byte(norm.NFC.String(filepath.Clean(dir))))
			service += "-" + hex.EncodeToString(digest[:4])
		}
		args := []string{"find-generic-password", "-s", service, "-w"}
		user := firstNonEmpty(s.getenv("USER"), s.getenv("USERNAME"))
		if user != "" {
			args = append(args, "-a", user)
		}
		keychainCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		raw, err := s.run(keychainCtx, "/usr/bin/security", nil, args...)
		cancel()
		if err == nil {
			_ = json.Unmarshal(raw, &auth)
		}
	}
	if auth.OAuth.Access == "" && dir != "" {
		auth, _ = quotaJSON[credential](filepath.Join(dir, ".credentials.json"))
	}
	q, err := s.claudeWeb(ctx, auth.OAuth.Access)
	if err == nil {
		q.Plan = auth.OAuth.Plan
	}
	return q, err
}

func (s quotaSource) claudeWeb(ctx context.Context, token string) (Quota, error) {
	headers := map[string]string{
		"anthropic-beta": "oauth-2025-04-20",
		"User-Agent":     "claude-code/2.1.0",
	}
	return s.fetch(ctx, claudeUsageURL, token, headers, parseClaudeQuota)
}

func (s quotaSource) openCode(ctx context.Context) (Quota, error) {
	type keyEntry struct {
		Type string `json:"type"`
		Key  string `json:"key"`
	}
	readKey := func(entries map[string]keyEntry) string {
		if entry := entries["opencode-go"]; entry.Type == "api" {
			return entry.Key
		}
		return ""
	}
	key := strings.TrimSpace(s.getenv("OPENCODE_GO_API_KEY"))
	var console openCodeConsoleLogin
	dir := s.dir("XDG_DATA_HOME", ".local", "share")
	if key == "" && dir != "" {
		dataDir := filepath.Join(dir, "opencode")
		key, console = s.openCodeDatabaseLogin(ctx, dataDir)
		if key == "" {
			var inline map[string]keyEntry
			if json.Unmarshal([]byte(s.getenv("OPENCODE_AUTH_CONTENT")), &inline) == nil && inline != nil {
				key = readKey(inline)
			} else {
				entries, _ := quotaJSON[map[string]keyEntry](filepath.Join(dataDir, "auth.json"))
				key = readKey(entries)
			}
		}
	}
	key = firstNonEmpty(key, s.getenv("OPENCODE_API_KEY"))
	if key != "" {
		return s.fetch(ctx, openCodeUsageURL, key, nil, parseOpenCodeQuota)
	}
	return s.fetch(ctx, openCodeUsageURL, console.key, map[string]string{"x-opencode-org-id": console.org}, parseOpenCodeQuota)
}

type openCodeConsoleLogin struct{ key, org string }

func (s quotaSource) openCodeDatabaseLogin(ctx context.Context, dir string) (string, openCodeConsoleLogin) {
	var console openCodeConsoleLogin
	db := strings.TrimSpace(s.getenv("OPENCODE_DB"))
	if db == ":memory:" {
		return "", console
	}
	if !filepath.IsAbs(db) {
		db = filepath.Join(dir, firstNonEmpty(db, "opencode.db"))
	}
	if st, err := os.Stat(db); err != nil || !st.Mode().IsRegular() {
		return "", console
	}
	// OpenCode 2 stores /connect credentials in SQLite. Use the system CLI
	// read-only, with no startup script and a fixed query.
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	const query = `PRAGMA trusted_schema=OFF;
SELECT json_object('integration_id', integration_id, 'value', value) FROM credential
WHERE integration_id IN ('opencode-go', 'opencode') ORDER BY active DESC, time_created DESC, id DESC LIMIT 16;`
	raw, err := s.run(ctx, "sqlite3", nil, "-readonly", "-batch", "-noheader", "-init", os.DevNull, db, query)
	if err != nil {
		return "", console
	}
	for _, line := range bytes.Split(raw, []byte("\n")) {
		var row struct {
			Integration string `json:"integration_id"`
			Value       string `json:"value"`
		}
		var entry struct {
			Type     string `json:"type"`
			Key      string `json:"key"`
			Access   string `json:"access"`
			Expires  int64  `json:"expires"`
			Metadata struct {
				Server string `json:"server"`
				Org    string `json:"orgID"`
			} `json:"metadata"`
		}
		if json.Unmarshal(line, &row) != nil || json.Unmarshal([]byte(row.Value), &entry) != nil {
			continue
		}
		if row.Integration == "opencode-go" && entry.Type == "key" && strings.TrimSpace(entry.Key) != "" {
			return entry.Key, console
		}
		if row.Integration != "opencode" || console.org != "" || entry.Metadata.Org == "" || !openCodeConsoleServer(entry.Metadata.Server) {
			continue
		}
		if entry.Type == "oauth" && (entry.Expires == 0 || entry.Expires > time.Now().UnixMilli()) {
			console = openCodeConsoleLogin{key: entry.Access, org: entry.Metadata.Org}
		} else if entry.Type == "key" {
			console = openCodeConsoleLogin{key: entry.Key, org: entry.Metadata.Org}
		}
	}
	return "", console
}

func openCodeConsoleServer(server string) bool {
	if server == "" {
		return true
	}
	u, err := url.Parse(server)
	return err == nil && u.Scheme == "https" && u.Port() == "" && u.User == nil &&
		(u.Hostname() == "opencode.ai" || u.Hostname() == "console.opencode.ai")
}

func (s quotaSource) grok(ctx context.Context) (Quota, error) {
	dir := s.dir("GROK_HOME", ".grok")
	if dir == "" {
		return Quota{}, ErrQuotaUnavailable
	}
	type credential struct {
		Key     string `json:"key"`
		User    string `json:"user_id"`
		Expires string `json:"expires_at"`
	}
	entries, _ := quotaJSON[map[string]credential](filepath.Join(dir, "auth.json"))
	const issuer = "https://auth.x.ai"
	var auth credential
	for _, id := range slices.Sorted(maps.Keys(entries)) {
		if id != issuer && !strings.HasPrefix(id, issuer+"::") {
			continue
		}
		candidate := entries[id]
		if expires := quotaTime(candidate.Expires); candidate.Key != "" && (expires.IsZero() || expires.After(time.Now())) {
			auth = candidate
			break
		}
	}
	headers := map[string]string{"X-XAI-Token-Auth": "xai-grok-cli"}
	if auth.User != "" {
		headers["x-userid"] = auth.User
	}
	q, err := s.fetch(ctx, grokUsageURL+"?format=credits", auth.Key, headers, parseGrokQuota)
	if err != ErrQuotaUnavailable || auth.Key == "" {
		return q, err
	}
	return s.fetch(ctx, grokUsageURL, auth.Key, headers, parseGrokQuota)
}

func (s quotaSource) pi(ctx context.Context) (Quota, error) {
	dir := s.dir("PI_CODING_AGENT_DIR", ".pi", "agent")
	if dir == "" {
		return Quota{}, ErrQuotaUnavailable
	}
	type credential struct {
		Type    string `json:"type"`
		Key     string `json:"key"`
		Access  string `json:"access"`
		Account string `json:"accountId"`
		Expires int64  `json:"expires"`
	}
	auth, _ := quotaJSON[map[string]credential](filepath.Join(dir, "auth.json"))
	var result Quota
	var readErr error = ErrQuotaUnavailable
	for _, id := range []string{"openai-codex", "anthropic", "opencode-go", "zai", "zai-coding-cn"} {
		entry := auth[id]
		var q Quota
		var err error
		liveOAuth := entry.Type == "oauth" && (entry.Expires == 0 || entry.Expires > time.Now().UnixMilli())
		name := id
		switch {
		case id == "openai-codex" && liveOAuth:
			name = "Codex"
			q, err = s.codexWeb(ctx, entry.Access, entry.Account)
		case id == "anthropic" && liveOAuth:
			name = "Claude"
			q, err = s.claudeWeb(ctx, entry.Access)
		case id == "opencode-go":
			name = "OpenCode Go"
			key := firstNonEmpty(entry.Key, s.getenv("OPENCODE_GO_API_KEY"), s.getenv("OPENCODE_API_KEY"))
			if strings.HasPrefix(key, "!") {
				continue
			}
			q, err = s.fetch(ctx, openCodeUsageURL, key, nil, parseOpenCodeQuota)
		case id == "zai" || id == "zai-coding-cn":
			name = "GLM"
			host, key := "api.z.ai", firstNonEmpty(entry.Key, s.getenv("ZAI_API_KEY"))
			if id == "zai-coding-cn" {
				host, key = "open.bigmodel.cn", firstNonEmpty(entry.Key, s.getenv("ZAI_CODING_CN_API_KEY"))
			}
			q, err = s.zcodeWeb(ctx, host, key)
		default:
			continue
		}
		if err != nil {
			var limited *QuotaRateLimit
			if errors.As(err, &limited) || errors.Is(readErr, ErrQuotaUnavailable) {
				readErr = err
			}
			continue
		}
		for _, meter := range q.Windows {
			if meter.Name == "" {
				meter.Name = name
			} else {
				meter.Name = name + " · " + meter.Name
			}
			result.Windows = append(result.Windows, meter)
		}
	}
	if len(result.Windows) == 0 {
		return Quota{}, readErr
	}
	return result, nil
}

func zcodeQuotaHost(base string) string {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Port() != "" || u.User != nil {
		return ""
	}
	switch u.Hostname() {
	case "api.z.ai", "open.bigmodel.cn":
		return u.Hostname()
	}
	return ""
}

func (s quotaSource) zcodeWeb(ctx context.Context, host, key string) (Quota, error) {
	if host == "" || strings.HasPrefix(strings.TrimSpace(key), "!") {
		return Quota{}, ErrQuotaUnavailable
	}
	return s.fetch(ctx, "https://"+host+zcodeUsagePath, key, map[string]string{"Authorization": key}, parseZCodeQuota)
}
