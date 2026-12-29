package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"cove/internal/process"
)

func buildPiArgs(req RunRequest, rpc bool) []string {
	var args []string
	if rpc {
		args = append(args, "--mode", "rpc")
	}
	if req.SessionID != "" {
		args = append(args, "--session", req.SessionID)
	}
	if model := strings.TrimSpace(req.Model); model != "" {
		args = append(args, "--model", model)
	}
	if effort := strings.TrimSpace(req.Effort); effort != "" {
		args = append(args, "--thinking", effort)
	}
	return args
}

func startPi(ctx context.Context, bin string, req RunRequest, emit func(Event)) (*RunHandle, error) {
	if name, args := SplitSlashCommand(req.Prompt); name == "compact" && len(req.Images) == 0 {
		return startPiCompact(ctx, bin, req, args, emit), nil
	}
	if h := discoverGoalCommands(ctx, bin, req, emit, piCommands); h != nil {
		return h, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return startPiRPC(ctx, bin, req, emit)
}

func piCommand(bin string, args []string) (string, []string, error) {
	if runtime.GOOS != "windows" || !strings.EqualFold(filepath.Ext(bin), ".cmd") {
		return bin, args, nil
	}
	// Use the official launcher or npm entry point directly so argv doesn't go through cmd.exe.
	dir := filepath.Dir(bin)
	for _, script := range []string{
		filepath.Join(dir, "pi-launcher.js"),
		filepath.Join(dir, "node_modules", "@earendil-works", "pi-coding-agent", "dist", "cli.js"),
		filepath.Join(dir, "node_modules", "@mariozechner", "pi-coding-agent", "dist", "cli.js"),
	} {
		if info, err := os.Stat(script); err == nil && info.Mode().IsRegular() {
			node := filepath.Join(dir, "node.exe")
			if info, err := os.Stat(node); err != nil || !info.Mode().IsRegular() {
				node, err = ResolveCLI("node")
				if err != nil {
					return "", nil, err
				}
			}
			return node, append([]string{script}, args...), nil
		}
	}
	return "", nil, fmt.Errorf("Pi launcher not found next to %s", bin)
}

// FetchPiModels lists models available to the installed Pi CLI.
func FetchPiModels(ctx context.Context, bin string) ([]ModelChoice, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	bin, args, err := piCommand(bin, []string{"--list-models"})
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	process.HideConsoleWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	// `pi --list-models` omits human-readable names; overlay display names from
	// Pi's models.json while keeping full provider/model IDs for CLI requests.
	return parsePiModels(string(out), loadPiModelNames()), nil
}

func piAgentDir() string {
	if d := strings.TrimSpace(os.Getenv("PI_CODING_AGENT_DIR")); d != "" {
		if d == "~" || strings.HasPrefix(d, "~/") || strings.HasPrefix(d, `~\`) {
			if home, err := os.UserHomeDir(); err == nil && home != "" {
				if d == "~" {
					return home
				}
				return filepath.Join(home, d[2:])
			}
		}
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".pi", "agent")
}

// loadPiModelNames reads optional display names from Pi's models.json. Missing
// or malformed config files fall back cleanly to raw provider/model IDs.
func loadPiModelNames() map[string]string {
	dir := piAgentDir()
	if dir == "" {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, "models.json"))
	if err != nil {
		return nil
	}
	return parsePiModelNames(raw)
}

func parsePiModelNames(raw []byte) map[string]string {
	var doc struct {
		Providers map[string]struct {
			Models []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"models"`
			ModelOverrides map[string]struct {
				Name string `json:"name"`
			} `json:"modelOverrides"`
		} `json:"providers"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &doc) != nil || len(doc.Providers) == 0 {
		return nil
	}
	// Keep exact provider/id mappings separate from provider-prefixed fallbacks
	// so an explicit unprefixed entry wins if both appear under the same provider.
	exact := make(map[string]string)
	prefixed := make(map[string]string)
	record := func(provider, modelID, name string) {
		provider = strings.TrimSpace(provider)
		modelID = strings.TrimSpace(modelID)
		name = strings.TrimSpace(name)
		if provider == "" || modelID == "" || name == "" {
			return
		}
		lowerProv := strings.ToLower(provider)
		lowerID := strings.ToLower(modelID)
		exact[lowerProv+"/"+lowerID] = name
		// Only index already-prefixed IDs when the prefix matches this provider
		// so nested vendor IDs (e.g. provider "example", id "vendor/test") do
		// not leak into a separate "vendor" provider.
		if strings.HasPrefix(lowerID, lowerProv+"/") {
			prefixed[lowerID] = name
		}
	}
	for provider, cfg := range doc.Providers {
		for _, m := range cfg.Models {
			record(provider, m.ID, m.Name)
		}
		for modelID, ov := range cfg.ModelOverrides {
			record(provider, modelID, ov.Name)
		}
	}
	if len(exact) == 0 && len(prefixed) == 0 {
		return nil
	}
	for k, v := range prefixed {
		if _, exists := exact[k]; !exists {
			exact[k] = v
		}
	}
	return exact
}

func lookupPiModelName(names map[string]string, id string) string {
	if len(names) == 0 {
		return ""
	}
	if name := strings.TrimSpace(names[id]); name != "" {
		return name
	}
	return strings.TrimSpace(names[strings.ToLower(id)])
}

func parsePiModels(out string, names map[string]string) []ModelChoice {
	models := DefaultModels(ProviderPi)
	seen := make(map[string]bool)
	for line := range strings.SplitSeq(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 || (fields[4] != "yes" && fields[4] != "no") {
			continue
		}
		id := fields[0] + "/" + fields[1]
		if seen[id] {
			continue
		}
		seen[id] = true
		label := id
		if name := lookupPiModelName(names, id); name != "" {
			label = name
		}
		model := ModelChoice{ID: id, Label: label, IconKind: inferIconKindWithFallback(id, label, "pi")}
		if fields[4] == "yes" {
			model.Efforts = standardEfforts(false)
		}
		models = append(models, model)
	}
	return models
}
