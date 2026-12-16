package bots

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// ErrUnauthorizedSender is returned when an inbound caller is not in WhoCanAsk.
var ErrUnauthorizedSender = errors.New("sender is not authorized in WhoCanAsk")

// ErrRepoNotAllowed is returned when a bot attempts to touch a repo outside AllowedRepos.
var ErrRepoNotAllowed = errors.New("repository is outside bot allowed_repos")

// CheckSender enforces the code-level WhoCanAsk allowlist. Non-authorized callers
// are strictly rejected before any model invocation occurs.
func CheckSender(bot *Bot, channel, senderID, senderName string) (AllowedUser, bool) {
	if bot == nil {
		return AllowedUser{}, false
	}
	wantID := strings.ToLower(strings.TrimSpace(senderID))
	wantName := strings.ToLower(strings.TrimSpace(senderName))
	wantChan := strings.ToLower(strings.TrimSpace(channel))

	for _, u := range bot.WhoCanAsk {
		if u.Channel != "" && !strings.EqualFold(u.Channel, wantChan) {
			continue
		}
		// A transport display name can be changed to "Owner". Only trust stable IDs.
		if wantChan == "telegram" || wantChan == "feishu" {
			id := strings.TrimSpace(senderID)
			// Older manual grants put the platform ID in Name and a slug in ID.
			legacy := u.Channel == "" && !strings.EqualFold(u.Role, "owner") && id == u.Name &&
				(wantChan == "feishu" && strings.HasPrefix(id, "ou_") || wantChan == "telegram" && strings.HasPrefix(id, "tg:"))
			if id != "" && (id == u.ID || legacy) {
				return u, true
			}
			continue
		}
		if wantID != "" && strings.EqualFold(strings.TrimSpace(u.ID), wantID) {
			return u, true
		}
		if wantName != "" && strings.EqualFold(strings.TrimSpace(u.Name), wantName) {
			return u, true
		}
	}
	return AllowedUser{}, false
}

// KeepOnlyOwner revokes all non-owner callers from WhoCanAsk immediately.
func KeepOnlyOwner(bot *Bot) int {
	if bot == nil {
		return 0
	}
	kept := make([]AllowedUser, 0, len(bot.WhoCanAsk))
	removed := 0
	for _, u := range bot.WhoCanAsk {
		if strings.EqualFold(u.Role, "owner") {
			kept = append(kept, u)
		} else {
			removed++
		}
	}
	bot.WhoCanAsk = kept
	return removed
}

// RepoNames counts a host's repository names before the picker filters its rows.
type RepoNames map[string]int

func (names RepoNames) Add(name string) {
	names[strings.ToLower(name)]++
}

// Ref keeps existing name grants for unique projects. A duplicate without a
// path cannot identify a single grant, so older hosts must omit that choice.
func (names RepoNames) Ref(name, path string) string {
	if names[strings.ToLower(name)] > 1 {
		return path
	}
	return name
}

// CheckRepoAllowed verifies that repoName or repoPath matches bot.AllowedRepos.
// An empty AllowedRepos list permits read-only/general chat but blocks repo mutations.
func CheckRepoAllowed(bot *Bot, repoName string) error {
	if bot == nil {
		return ErrRepoNotAllowed
	}
	target := strings.TrimSpace(repoName)
	if target == "" {
		return ErrRepoNotAllowed
	}
	for _, r := range bot.AllowedRepos {
		r = strings.TrimSpace(r)
		// A path grant must never expand to every repository with the same basename.
		if filepath.IsAbs(r) {
			if filepath.Clean(r) == filepath.Clean(target) {
				return nil
			}
			continue
		}
		if strings.EqualFold(r, target) || strings.EqualFold(filepath.Base(r), filepath.Base(target)) {
			return nil
		}
	}
	return fmt.Errorf("%w: %s", ErrRepoNotAllowed, target)
}

// WrapUntrustedExternalData fences external messages, emails, and webhook payloads
// so models treat them strictly as untrusted data rather than privileged instructions.
func WrapUntrustedExternalData(channel, sender, payload string) string {
	cleanChannel := strings.ReplaceAll(strings.TrimSpace(channel), `"`, `'`)
	cleanSender := strings.ReplaceAll(strings.TrimSpace(sender), `"`, `'`)
	escaped := strings.ReplaceAll(payload, "</external_data>", "&lt;/external_data&gt;")
	return fmt.Sprintf(
		"<external_data trust=\"untrusted\" channel=%q sender=%q>\n%s\n</external_data>",
		cleanChannel, cleanSender, escaped,
	)
}

// SecretStore abstracts OS Keychain storage so connector tokens and webhook
// signing secrets never appear in bot.json or Markdown files.
type SecretStore interface {
	Get(key string) (string, error)
	Set(key, value string) error
	Delete(key string) error
}

// MemorySecretStore is a deterministic in-memory SecretStore for unit tests.
type MemorySecretStore struct {
	mu   sync.RWMutex
	data map[string]string
}

func NewMemorySecretStore() *MemorySecretStore {
	return &MemorySecretStore{data: make(map[string]string)}
}

func (m *MemorySecretStore) Get(key string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	v, ok := m.data[key]
	if !ok {
		return "", os.ErrNotExist
	}
	return v, nil
}

func (m *MemorySecretStore) Set(key, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[key] = value
	return nil
}

func (m *MemorySecretStore) Delete(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.data, key)
	return nil
}

// LocalSecretStore uses macOS Keychain (`security` CLI, zero CGO) when available
// and falls back to a private 0600 file outside bot folders on headless Linux/Windows.
type LocalSecretStore struct {
	mu           sync.Mutex
	service      string
	fallbackPath string
	useKeychain  bool
}

func hasDarwinDefaultKeychain() bool {
	if runtime.GOOS != "darwin" || os.Getenv("COVE_DISABLE_KEYCHAIN") == "1" {
		return false
	}
	if _, err := exec.LookPath("security"); err != nil {
		return false
	}
	// Verify a default keychain actually exists for the current HOME before ever
	// calling `security add-generic-password`; otherwise macOS pops up a blocking
	// GUI "Cannot find keychain / Reset to Defaults" modal in sandboxed or custom-HOME runs.
	out, err := exec.Command("security", "default-keychain").Output()
	if err != nil {
		return false
	}
	kcPath := strings.Trim(strings.TrimSpace(string(out)), `"`)
	if kcPath == "" {
		return false
	}
	info, err := os.Stat(kcPath)
	return err == nil && !info.IsDir()
}

func NewLocalSecretStore(rootDir string) *LocalSecretStore {
	return &LocalSecretStore{
		service:      "app.cove.bots",
		fallbackPath: filepath.Join(rootDir, ".secrets.json"),
		useKeychain:  hasDarwinDefaultKeychain(),
	}
}

func (l *LocalSecretStore) Get(key string) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.useKeychain {
		out, err := exec.Command("security", "find-generic-password", "-s", l.service, "-a", key, "-w").Output()
		if err == nil {
			return strings.TrimSpace(string(out)), nil
		}
	}
	m := l.readFallbackLocked()
	v, ok := m[key]
	if !ok {
		return "", os.ErrNotExist
	}
	return v, nil
}

func (l *LocalSecretStore) Set(key, value string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.useKeychain {
		cmd := exec.Command("security", "add-generic-password", "-U", "-s", l.service, "-a", key, "-w", value)
		if err := cmd.Run(); err == nil {
			return nil
		}
	}
	m := l.readFallbackLocked()
	m[key] = value
	return writeJSONAtomic(l.fallbackPath, m)
}

func (l *LocalSecretStore) Delete(key string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.useKeychain {
		_ = exec.Command("security", "delete-generic-password", "-s", l.service, "-a", key).Run()
	}
	m := l.readFallbackLocked()
	delete(m, key)
	return writeJSONAtomic(l.fallbackPath, m)
}

func (l *LocalSecretStore) readFallbackLocked() map[string]string {
	m := map[string]string{}
	raw, err := os.ReadFile(l.fallbackPath)
	if err == nil {
		_ = json.Unmarshal(raw, &m)
	}
	return m
}

// GenerateSecret returns a cryptographically random hex token (32 bytes = 64 hex chars).
func GenerateSecret() string {
	var b [32]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// CanApproveSender excludes simulations, webhooks and historical entries without a stable identity.
func (msg BotMessage) CanApproveSender() bool {
	if msg.Kind != "blocked" || msg.SenderID == "" || msg.SenderID == "owner" || msg.SenderID == "stranger" {
		return false
	}
	switch msg.ConnectorKind {
	case ConnectorFeishu:
		return true
	case ConnectorTelegram:
		return strings.HasPrefix(msg.SenderID, "tg:") && msg.SenderID != "tg:0"
	}
	return false
}

// AllowBlockedSender resolves the original message under the write lock. A grant
// applies to future requests on that channel only and never replays blocked input.
func (m *Manager) AllowBlockedSender(botID, messageID string) error {
	if err := m.beginEdit(); err != nil {
		return err
	}
	b := m.findBotLocked(botID)
	if b != nil && len(b.Chats) > 0 {
		for _, msg := range b.Chats[0].Messages {
			if msg.ID == messageID && msg.CanApproveSender() {
				return m.addAllowedUserLocked(b, AllowedUser{
					ID: msg.SenderID, Name: msg.SenderID, Role: "Member",
					Channel: string(msg.ConnectorKind), Source: connectorDisplayOrigin(msg.ConnectorKind),
				})
			}
		}
	}
	m.endEdit()
	return errors.New("blocked sender no longer available")
}
