package core

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"cove/internal/agent"
)

// DiscoverFastProviderModels reads local CLI configuration files (never spawning
// subprocesses) so snapshots immediately expose user- and project-configured
// models (such as Claude settings.json custom models, Codex models_cache.json,
// and Hermes config.yaml) without blocking on CLI probes.
func DiscoverFastProviderModels(p agent.Provider, repoDirs []string) []agent.ModelChoice {
	switch p {
	case agent.ProviderClaude:
		base, err := agent.FetchClaudeModels()
		if err != nil || len(base) == 0 {
			base = agent.DefaultModels(agent.ProviderClaude)
		}
		var repoExtras []agent.ModelChoice
		seenDir := make(map[string]bool, len(repoDirs))
		for _, dir := range repoDirs {
			dir = strings.TrimSpace(dir)
			if dir == "" {
				continue
			}
			clean := filepath.Clean(expandHomeDir(dir))
			if seenDir[clean] {
				continue
			}
			seenDir[clean] = true
			for _, name := range []string{"settings.local.json", "settings.json"} {
				raw, readErr := os.ReadFile(filepath.Join(clean, ".claude", name))
				if readErr == nil && len(raw) > 0 {
					repoExtras = append(repoExtras, agent.ParseClaudeSettingsModels(raw)...)
				}
			}
		}
		if len(repoExtras) == 0 {
			return base
		}
		return MergeModelChoices(repoExtras, base)

	case agent.ProviderCodex:
		if models, err := agent.FetchCodexModels(); err == nil && len(models) > 0 {
			return models
		}
		return nil

	case agent.ProviderHermes:
		if models, err := agent.FetchHermesModels(); err == nil && len(models) > 0 {
			return models
		}
		return nil

	case agent.ProviderDroid:
		factoryHome := strings.TrimSpace(os.Getenv("FACTORY_HOME"))
		if factoryHome == "" {
			if home, err := os.UserHomeDir(); err == nil && home != "" {
				factoryHome = filepath.Join(home, ".factory")
			}
		}
		if factoryHome == "" {
			return nil
		}
		var parsed []agent.ModelChoice
		for _, name := range []string{"settings.local.json", "settings.json"} {
			if raw, err := os.ReadFile(filepath.Join(factoryHome, name)); err == nil {
				parsed = append(parsed, agent.ParseDroidSettingsModels(raw)...)
			}
		}
		if len(parsed) == 0 {
			return nil
		}
		return MergeModelChoices(parsed, agent.DefaultModels(agent.ProviderDroid))

	case agent.ProviderKimi:
		var candidates []string
		if kimiHome := strings.TrimSpace(os.Getenv("KIMI_CODE_HOME")); kimiHome != "" {
			candidates = append(candidates, filepath.Join(kimiHome, "config.toml"))
		} else if home, err := os.UserHomeDir(); err == nil && home != "" {
			candidates = append(candidates,
				filepath.Join(home, ".kimi-code", "config.toml"),
				filepath.Join(home, ".kimi", "config.toml"),
			)
		}
		for _, path := range candidates {
			if raw, err := os.ReadFile(path); err == nil {
				if parsed := agent.ParseKimiConfigModels(raw); len(parsed) > 0 {
					return MergeModelChoices(parsed, agent.DefaultModels(agent.ProviderKimi))
				}
				break
			}
		}
		return nil

	case agent.ProviderDSH:
		dshHome := strings.TrimSpace(os.Getenv("DSH_HOME"))
		if dshHome == "" {
			if home, err := os.UserHomeDir(); err == nil && home != "" {
				dshHome = filepath.Join(home, ".dsh")
			}
		}
		if dshHome == "" {
			return nil
		}
		if raw, err := os.ReadFile(filepath.Join(dshHome, "settings.yaml")); err == nil {
			if parsed := agent.ParseDSHSettingsModels(raw); len(parsed) > 0 {
				return MergeModelChoices(parsed, agent.DefaultModels(agent.ProviderDSH))
			}
		}
		return nil

	default:
		return nil
	}
}

// DiscoverAllFastModels collects zero-subprocess config-file models for all
// file-backed providers. Safe to call off the UI thread and outside Engine.mu.
func DiscoverAllFastModels(repoDirs []string) map[agent.Provider][]agent.ModelChoice {
	providers := []agent.Provider{
		agent.ProviderClaude,
		agent.ProviderCodex,
		agent.ProviderHermes,
		agent.ProviderDroid,
		agent.ProviderKimi,
		agent.ProviderDSH,
	}
	out := make(map[agent.Provider][]agent.ModelChoice, len(providers))
	for _, p := range providers {
		if models := DiscoverFastProviderModels(p, repoDirs); len(models) > 0 {
			out[p] = models
		}
	}
	return out
}

// MergeModelChoices merges two model catalogs while keeping the empty-ID CLI
// default entry first and deduplicating subsequent models by ID.
func MergeModelChoices(primary, fallback []agent.ModelChoice) []agent.ModelChoice {
	var defaultChoice *agent.ModelChoice
	for i := range fallback {
		if fallback[i].ID == "" {
			cp := fallback[i]
			defaultChoice = &cp
			break
		}
	}
	if defaultChoice == nil {
		for i := range primary {
			if primary[i].ID == "" {
				cp := primary[i]
				defaultChoice = &cp
				break
			}
		}
	}

	out := make([]agent.ModelChoice, 0, len(primary)+len(fallback))
	seen := make(map[string]bool, len(primary)+len(fallback))
	if defaultChoice != nil {
		out = append(out, *defaultChoice)
		seen[""] = true
	}
	appendUnique := func(list []agent.ModelChoice) {
		for _, m := range list {
			if m.ID == "" || seen[m.ID] {
				continue
			}
			seen[m.ID] = true
			out = append(out, m)
		}
	}
	appendUnique(primary)
	appendUnique(fallback)
	return out
}

func (e *Engine) repoDirsSnapshot() []string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	dirs := make([]string, 0, len(e.repos))
	for _, r := range e.repos {
		if strings.TrimSpace(r.Path) != "" {
			dirs = append(dirs, r.Path)
		}
	}
	return dirs
}

// discoverProviderModels combines background CLI-probed catalogs with fresh
// local config-file reads (outside Engine.mu so Snapshot never stalls turns).
func (e *Engine) discoverProviderModels(repoDirs []string) map[agent.Provider][]agent.ModelChoice {
	out := make(map[agent.Provider][]agent.ModelChoice)

	e.modelCacheMu.RLock()
	for p, list := range e.modelCache {
		if len(list) > 0 {
			out[p] = slices.Clone(list)
		}
	}
	e.modelCacheMu.RUnlock()

	for p, fast := range DiscoverAllFastModels(repoDirs) {
		if existing := out[p]; len(existing) > 0 {
			// For Claude, keep freshly read settings.json models ahead of cached probe
			// results so edits to settings.json appear without restarting the daemon.
			if p == agent.ProviderClaude {
				out[p] = MergeModelChoices(fast, existing)
			}
			continue
		}
		out[p] = fast
	}
	return out
}

// RefreshModelCatalogs asynchronously probes installed non-WSL CLIs for live
// model catalogs (e.g. Pi, OpenCode, Antigravity, Codex app-server, ACP CLIs)
// and publishes a workspace.updated event when discovered models change.
func (e *Engine) RefreshModelCatalogs() {
	e.bgWG.Add(1)
	go func() {
		defer e.bgWG.Done()
		cliMap := agent.DetectCLIs()
		sem := make(chan struct{}, 4)
		var wg sync.WaitGroup
		var changedMu sync.Mutex
		changed := false

		for prov, status := range cliMap {
			if !status.Installed || status.InWSL() {
				continue
			}
			p, st := prov, status
			wg.Add(1)
			go func() {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
				case <-e.closeCtx.Done():
					return
				}
				defer func() { <-sem }()

				probeCtx, cancel := context.WithTimeout(e.closeCtx, 12*time.Second)
				defer cancel()
				var models []agent.ModelChoice
				var err error
				switch {
				case agent.UsesWorkspaceModels(p):
					models, err = agent.FetchWorkspaceModels(probeCtx, p, st.Path, "")
				case p == agent.ProviderPi:
					models, err = agent.FetchPiModels(probeCtx, st.Path)
				case p == agent.ProviderAntigravity:
					models, err = agent.FetchAntigravityModels(probeCtx)
				case p == agent.ProviderHermes:
					models, err = agent.FetchHermesModels()
				case p == agent.ProviderZCode:
					models, err = agent.ProbeZCodeCatalog(probeCtx, st.Path)
				}
				if err != nil || len(models) == 0 {
					return
				}
				e.modelCacheMu.Lock()
				if e.modelCache == nil {
					e.modelCache = make(map[agent.Provider][]agent.ModelChoice)
				}
				if !reflect.DeepEqual(e.modelCache[p], models) {
					e.modelCache[p] = models
					changedMu.Lock()
					changed = true
					changedMu.Unlock()
				}
				e.modelCacheMu.Unlock()
			}()
		}
		wg.Wait()
		if changed && e.closeCtx.Err() == nil {
			e.bus.Publish("workspace.updated", map[string]any{"models_refreshed": true})
		}
	}()
}
