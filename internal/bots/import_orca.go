package bots

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// DefaultOrcaBotsDir returns ~/.orca/bots.
func DefaultOrcaBotsDir() string {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".orca", "bots")
}

// ImportCandidate summarizes one external bot discovered on disk (read-only).
type ImportCandidate struct {
	Source          string   `json:"source"` // "orca" | "openclaw" | "folder"
	Name            string   `json:"name"`
	Slug            string   `json:"slug"`
	Path            string   `json:"path"`
	HasSoul         bool     `json:"has_soul"`
	MemoryCount     int      `json:"memory_count"`
	HasHeartbeat    bool     `json:"has_heartbeat"`
	AbilityCount    int      `json:"ability_count"`
	AutomationCount int      `json:"automation_count"`
	SkippedSecrets  []string `json:"skipped_secrets,omitempty"`
}

// ExpandHomePath expands a leading "~" or "~/" using os.UserHomeDir.
func ExpandHomePath(raw string) string {
	dir := strings.TrimSpace(raw)
	if dir == "~" || strings.HasPrefix(dir, "~/") || strings.HasPrefix(dir, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
			if dir == "~" {
				return home
			}
			return filepath.Join(home, dir[2:])
		}
	}
	return dir
}

// DiscoverOrcaBots scans ~/.orca/bots (or customDir) strictly read-only.
func DiscoverOrcaBots(customDir string) []ImportCandidate {
	dir := ExpandHomePath(customDir)
	if dir == "" {
		dir = DefaultOrcaBotsDir()
	}
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []ImportCandidate
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		cand := inspectExternalBotDir("orca", filepath.Join(dir, e.Name()))
		if cand.HasSoul || cand.MemoryCount > 0 || cand.AutomationCount > 0 || cand.AbilityCount > 0 {
			out = append(out, cand)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	return out
}

func inspectExternalBotDir(source, dir string) ImportCandidate {
	slug := SanitizeSlug(filepath.Base(dir))
	cand := ImportCandidate{
		Source: source,
		Name:   titleCaseSlug(slug),
		Slug:   slug,
		Path:   dir,
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "SOUL.md")); err == nil && strings.TrimSpace(string(raw)) != "" {
		cand.HasSoul = true
		if h := firstHeading(string(raw)); h != "" {
			cand.Name = h
		}
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "MEMORY.md")); err == nil {
		cand.MemoryCount = len(ParseMemoryMarkdown(string(raw)))
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "HEARTBEAT.md")); err == nil && strings.TrimSpace(string(raw)) != "" {
		cand.HasHeartbeat = true
	}
	if abEntries, err := os.ReadDir(filepath.Join(dir, "abilities")); err == nil {
		for _, a := range abEntries {
			if !strings.HasPrefix(a.Name(), ".") {
				cand.AbilityCount++
			}
		}
	}
	cand.AutomationCount = len(readExternalAutomations(dir))

	// Report secret files that will strictly be skipped ("keys stay behind").
	if files, err := os.ReadDir(dir); err == nil {
		for _, f := range files {
			if isSecretFileName(f.Name()) {
				cand.SkippedSecrets = append(cand.SkippedSecrets, f.Name())
			}
		}
	}
	return cand
}

// ImportBotFromDir reads an Orca / OpenClaw bot directory strictly read-only,
// creates a Cove Bot in Store with all imported automations PAUSED, and never
// copies or reads secret files (.env, credentials, tokens, oauth).
func ImportBotFromDir(store *Store, source, dir, ownerName, defaultProvider, defaultModel string) (*Bot, ImportCandidate, error) {
	if store == nil {
		return nil, ImportCandidate{}, fmt.Errorf("nil store")
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return nil, ImportCandidate{}, fmt.Errorf("source bot directory not found: %s", dir)
	}
	cand := inspectExternalBotDir(source, dir)
	if defaultProvider == "" {
		defaultProvider = "claude"
	}
	if ownerName == "" {
		ownerName = "Owner"
	}

	soul := ""
	if raw, err := os.ReadFile(filepath.Join(dir, "SOUL.md")); err == nil {
		soul = strings.TrimSpace(string(raw))
	}
	if soul == "" {
		soul = fmt.Sprintf("# %s\n\nImported read-only from %s.", cand.Name, dir)
	}

	var memories []MemoryEntry
	if raw, err := os.ReadFile(filepath.Join(dir, "MEMORY.md")); err == nil {
		memories = ParseMemoryMarkdown(string(raw))
	}
	memories = append([]MemoryEntry{{
		ID:   "mem-import-" + newID(),
		Date: time.Now().Format("2006-01-02"),
		Fact: fmt.Sprintf("Imported read-only from %s (%s); original credentials skipped.", source, dir),
	}}, memories...)

	heartbeat := ""
	if raw, err := os.ReadFile(filepath.Join(dir, "HEARTBEAT.md")); err == nil {
		heartbeat = strings.TrimSpace(string(raw))
	}
	if heartbeat == "" {
		heartbeat = "# HEARTBEAT.md\n- Check pending items and open pull requests when idle"
	}

	var abilities []string
	if abEntries, err := os.ReadDir(filepath.Join(dir, "abilities")); err == nil {
		for _, a := range abEntries {
			if !strings.HasPrefix(a.Name(), ".") {
				abilities = append(abilities, strings.TrimSuffix(a.Name(), filepath.Ext(a.Name())))
			}
		}
	}

	// Imported automations ALWAYS start paused to prevent double-running with the source app.
	autos := readExternalAutomations(dir)
	for i := range autos {
		autos[i].Enabled = false
	}

	// Ensure unique slug in Cove store.
	slug := cand.Slug
	if _, err := store.LoadBot(slug); err == nil {
		slug = slug + "-" + newID()[:4]
	}

	now := time.Now().UTC()
	bot := &Bot{
		ID:             slug,
		Name:           cand.Name,
		Slug:           slug,
		Purpose:        fmt.Sprintf("Imported from %s (%s)", source, cand.Slug),
		Provider:       defaultProvider,
		Model:          defaultModel,
		PermissionMode: "Ask for approval",
		Abilities:      abilities,
		TidyUp:         true,
		LookAround:     false,
		WhoCanAsk: []AllowedUser{
			{ID: "owner", Name: ownerName, Role: "Owner", Source: "All channels"},
		},
		Automations: autos,
		Memories:    memories,
		Soul:        soul,
		Heartbeat:   heartbeat,
		Chats: []BotChat{
			{
				ID:        "home-" + slug,
				Title:     "Home Chat",
				Origin:    "Home",
				UpdatedAt: now,
				Messages: []BotMessage{
					{
						ID:        "msg-" + newID(),
						Kind:      "assistant",
						BotID:     slug,
						Text:      fmt.Sprintf("Imported **%s** read-only from `%s`. Imported automations (%d) are paused by default to prevent double-running, and old secrets were intentionally skipped.", cand.Name, dir, len(autos)),
						CreatedAt: now,
					},
					{
						ID:          "msg-" + newID(),
						Kind:        "offer_connect",
						BotID:       slug,
						ConnectorID: string(ConnectorFeishu),
						Text:        "Reconnect your Feishu / Telegram / Webhook channels in Cove Keychain when ready.",
						CreatedAt:   now,
					},
				},
			},
		},
	}

	if err := store.SaveBot(bot); err != nil {
		return nil, cand, err
	}
	_ = store.AppendActivity(bot.Slug, ActivityEntry{
		Trigger: "Read-only import (" + source + ")",
		Summary: fmt.Sprintf("Imported %d memories, %d abilities, %d paused automations; skipped %d secret files.", cand.MemoryCount, len(abilities), len(autos), len(cand.SkippedSecrets)),
		Status:  "ok",
	})
	return bot, cand, nil
}

func readExternalAutomations(dir string) []Automation {
	raw, err := os.ReadFile(filepath.Join(dir, "automations.json"))
	if err != nil {
		return nil
	}
	var direct []Automation
	if err := json.Unmarshal(raw, &direct); err == nil && len(direct) > 0 {
		return direct
	}
	var wrapper struct {
		Automations []Automation `json:"automations"`
	}
	if err := json.Unmarshal(raw, &wrapper); err == nil {
		return wrapper.Automations
	}
	return nil
}

func isSecretFileName(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasPrefix(lower, ".env") ||
		strings.Contains(lower, "secret") ||
		strings.Contains(lower, "token") ||
		strings.Contains(lower, "credential") ||
		strings.Contains(lower, "oauth") ||
		strings.HasSuffix(lower, ".key") ||
		strings.HasSuffix(lower, ".pem")
}

func firstHeading(md string) string {
	for _, line := range strings.Split(md, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "# ") {
			return strings.TrimSpace(t[2:])
		}
	}
	return ""
}

func titleCaseSlug(slug string) string {
	parts := strings.Split(slug, "-")
	for i, p := range parts {
		if len(p) > 0 {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, " ")
}
