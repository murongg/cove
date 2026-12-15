package bots

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// ConnectorCLISpec describes a local CLI that a Bot can invoke directly via shell
// (as an alternative to remote MCP or manual tokens) once installed and signed in.
type ConnectorCLISpec struct {
	Binary                string   // Executable name resolved via PATH (e.g. "gws", "gog", "glab")
	Label                 string   // Human-friendly CLI name shown in connector config
	CheckArgs             []string // Non-interactive command to verify authentication (exit 0 = signed in)
	RequireNonEmptyOutput bool     // True for CLIs like `gcloud auth list` that exit 0 with empty output when signed out
	LoginHint             string   // Terminal command shown when installed but not yet signed in
	InstallURL            string   // Official CLI installation / documentation page
}

// ConnectorCLIStatus holds the live probe result for a single ConnectorCLISpec.
type ConnectorCLIStatus struct {
	Spec          ConnectorCLISpec
	Installed     bool
	BinaryPath    string
	Authenticated bool
	AccountHint   string
	Error         string
}

// ConnectorCLIsForKind returns the candidate local CLIs declared for kind.
func ConnectorCLIsForKind(kind ConnectorKind) []ConnectorCLISpec {
	for _, meta := range ConnectorCatalog() {
		if meta.Kind == kind {
			if len(meta.CLIs) == 0 {
				return nil
			}
			out := make([]ConnectorCLISpec, len(meta.CLIs))
			copy(out, meta.CLIs)
			return out
		}
	}
	return nil
}

// ProbeConnectorCLIs inspects local PATH and auth status for every CLI declared on kind.
// Tests may inject lookPath and runCmd to remain deterministic and avoid shelling out.
func ProbeConnectorCLIs(
	ctx context.Context,
	kind ConnectorKind,
	lookPath func(string) (string, error),
	runCmd func(ctx context.Context, bin string, args ...string) ([]byte, error),
) []ConnectorCLIStatus {
	specs := ConnectorCLIsForKind(kind)
	if len(specs) == 0 {
		return nil
	}
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	if runCmd == nil {
		runCmd = func(c context.Context, bin string, args ...string) ([]byte, error) {
			return exec.CommandContext(c, bin, args...).CombinedOutput()
		}
	}

	results := make([]ConnectorCLIStatus, 0, len(specs))
	for _, spec := range specs {
		st := ConnectorCLIStatus{Spec: spec}
		binPath, err := lookPath(spec.Binary)
		if err != nil || strings.TrimSpace(binPath) == "" {
			results = append(results, st)
			continue
		}
		st.Installed = true
		st.BinaryPath = strings.TrimSpace(binPath)
		if len(spec.CheckArgs) == 0 {
			st.Authenticated = true
			results = append(results, st)
			continue
		}
		checkCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		out, cErr := runCmd(checkCtx, st.BinaryPath, spec.CheckArgs...)
		cancel()
		summary := firstNonEmptyLine(string(out))
		if cErr != nil {
			st.Error = summary
			if st.Error == "" {
				st.Error = cErr.Error()
			}
			results = append(results, st)
			continue
		}
		// Some CLIs (e.g. `gcloud auth list --filter=status:ACTIVE`) return exit 0 with
		// blank stdout when unauthenticated; treat blank output as signed out.
		if spec.RequireNonEmptyOutput && summary == "" {
			results = append(results, st)
			continue
		}
		st.Authenticated = true
		st.AccountHint = truncateCLISummary(summary, 72)
		results = append(results, st)
	}
	return results
}

func firstNonEmptyLine(raw string) string {
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return line
		}
	}
	return ""
}

func truncateCLISummary(s string, maxRunes int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxRunes {
		return string(r)
	}
	return string(r[:maxRunes-1]) + "…"
}

// IsCLIConnector reports whether cfg is enabled in local CLI shell mode.
func IsCLIConnector(cfg ConnectorConfig) bool {
	return cfg.Enabled &&
		strings.EqualFold(strings.TrimSpace(cfg.Settings["transport"]), "cli") &&
		strings.TrimSpace(cfg.Settings["cli_bin"]) != ""
}

// FormatConnectedCLIsPrompt returns a concise prompt block listing every enabled
// local CLI-mode connector on bot so the agent uses those CLIs directly instead of
// asking the owner for MCP URLs or API keys.
func FormatConnectedCLIsPrompt(bot *Bot) string {
	if bot == nil || len(bot.Connectors) == 0 {
		return ""
	}
	metaByKind := map[ConnectorKind]ConnectorMeta{}
	for _, m := range ConnectorCatalog() {
		metaByKind[m.Kind] = m
	}
	var lines []string
	for _, c := range bot.Connectors {
		if !IsCLIConnector(c) {
			continue
		}
		bin := strings.TrimSpace(c.Settings["cli_bin"])
		name := string(c.Kind)
		desc := ""
		if m, ok := metaByKind[c.Kind]; ok {
			if m.Name != "" {
				name = m.Name
			}
			desc = m.Desc
		}
		if desc != "" {
			lines = append(lines, fmt.Sprintf("- %s: `%s` (%s; run `%s --help` to inspect subcommands)", name, bin, desc, bin))
		} else {
			lines = append(lines, fmt.Sprintf("- %s: `%s` (run `%s --help` to inspect subcommands)", name, bin, bin))
		}
	}
	if len(lines) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("\n<connected_cli_tools>\n")
	sb.WriteString("The owner has enabled these authenticated local CLIs for this bot. Prefer invoking them directly via shell commands instead of asking for API keys or MCP URLs:\n")
	for _, l := range lines {
		sb.WriteString(l)
		sb.WriteByte('\n')
	}
	sb.WriteString("</connected_cli_tools>\n")
	return sb.String()
}

// EnableCLIConnector configures a Bot connector to run in local CLI mode using the
// specified executable (e.g. "gws", "gog", "glab", "vercel"). Credentials stay in the
// CLI's own local store and are never copied into prompts or bot.json.
func (m *Manager) EnableCLIConnector(botID string, kind ConnectorKind, binary string) (ConnectorConfig, error) {
	bin := strings.TrimSpace(binary)
	if bin == "" {
		if specs := ConnectorCLIsForKind(kind); len(specs) > 0 {
			bin = specs[0].Binary
		}
	}
	if bin == "" {
		return ConnectorConfig{}, errors.New("CLI binary name is required")
	}
	// Reject whitespace or shell metacharacters so cli_bin stays a single executable name.
	if strings.ContainsAny(bin, " \t\r\n;&|$`") {
		return ConnectorConfig{}, fmt.Errorf("invalid CLI binary name %q", bin)
	}
	return m.ConfigureConnector(botID, ConnectorConfig{
		Kind:    kind,
		Enabled: true,
		Target:  "cli:" + bin,
		Settings: map[string]string{
			"transport": "cli",
			"cli_bin":   bin,
			"auth":      "local_cli",
		},
	}, "")
}
