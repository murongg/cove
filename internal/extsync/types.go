// Package extsync performs read-only, one-way imports of projects, Git
// worktrees, and agent conversation sessions from external local workspaces
// (Orca and T3 Code) into Cove.
//
// All database reads are strictly non-destructive: source SQLite databases and
// their WAL/SHM companions are never modified.
package extsync

import (
	"context"
	"strings"
	"time"

	"cove/internal/agent"
)

// Source identifies an external local coding workspace supported by one-way pull.
type Source string

const (
	SourceOrca   Source = "orca"
	SourceT3Code Source = "t3code"
)

// Options controls where external workspaces are probed and what gets included.
type Options struct {
	// OrcaDataDir overrides the OS-default Orca application data directory.
	OrcaDataDir string
	// T3CodeHome overrides T3CODE_HOME / ~/.t3.
	T3CodeHome string
	// IncludeArchived includes archived projects and threads when true.
	IncludeArchived bool
	SkipOrcaFolders bool
}

// SourceStatus reports whether an external source was discovered locally.
type SourceStatus struct {
	Source   Source
	Detected bool
	Path     string
	Err      string
}

// RepoSnapshot is one project, Git repository, or folder workspace read from an
// external source.
type RepoSnapshot struct {
	Source     Source
	ExternalID string
	Name       string
	Path       string
	NonGit     bool
	Archived   bool
	UpdatedAt  time.Time
}

// ToolSnapshot is a completed tool execution recorded inside an assistant turn.
type ToolSnapshot struct {
	ID       string
	Kind     string // Cove ToolCallItem.Kind ("command", "edit", "file", "search", "mcp", ...)
	Label    string
	Command  string
	Detail   string
	ExitCode *int
	Failed   bool
}

// MessageSnapshot is one user or assistant message in an imported conversation.
type MessageSnapshot struct {
	ID             string
	IsUser         bool
	Text           string
	ReasoningSteps []string
	Tools          []ToolSnapshot
	CreatedAt      time.Time
}

// ThreadSnapshot is one conversation session read from an external source.
type ThreadSnapshot struct {
	Source          Source
	ExternalID      string
	RepoExternalID  string
	RepoPath        string
	Title           string
	Branch          string
	WorktreePath    string
	IsMainRepo      bool
	Provider        agent.Provider
	ModelID         string
	Effort          string
	ServiceTier     string
	NativeSessionID string
	Pinned          bool
	Archived        bool
	UpdatedAt       time.Time
	Messages        []MessageSnapshot
}

// Snapshot aggregates everything discovered across one or more external sources.
type Snapshot struct {
	Sources []SourceStatus
	Repos   []RepoSnapshot
	Threads []ThreadSnapshot
}

// Detect probes which external workspaces (Orca, T3 Code) exist on this host.
func Detect(opts Options) []SourceStatus {
	return []SourceStatus{
		DetectOrca(opts),
		DetectT3Code(opts),
	}
}

// PullAll performs a read-only one-way pull from both Orca and T3 Code.
// Missing sources are reported in Snapshot.Sources with Detected=false without
// failing the overall pull.
func PullAll(ctx context.Context, opts Options) Snapshot {
	orcaSnap := PullOrca(ctx, opts)
	t3Snap := PullT3Code(ctx, opts)
	out := Snapshot{
		Sources: append(orcaSnap.Sources, t3Snap.Sources...),
		Repos:   append(orcaSnap.Repos, t3Snap.Repos...),
		Threads: append(orcaSnap.Threads, t3Snap.Threads...),
	}
	return out
}

// PullSource performs a read-only one-way pull for a single external source.
func PullSource(ctx context.Context, src Source, opts Options) Snapshot {
	switch src {
	case SourceOrca:
		return PullOrca(ctx, opts)
	case SourceT3Code:
		return PullT3Code(ctx, opts)
	default:
		return Snapshot{}
	}
}

// NormalizeProvider maps external Orca / T3 Code provider identifiers onto
// Cove's canonical agent.Provider values.
func NormalizeProvider(raw string) agent.Provider {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "claude", "claude-code", "claudecode", "claude_code", "claudeagent", "claude-agent":
		return agent.ProviderClaude
	case "codex", "openai-codex", "codex-cli", "codex_cli":
		return agent.ProviderCodex
	case "antigravity", "agy", "gemini-antigravity":
		return agent.ProviderAntigravity
	case "opencode", "open-code", "open_code":
		return agent.ProviderOpenCode
	case "hermes":
		return agent.ProviderHermes
	case "zcode", "z-code":
		return agent.ProviderZCode
	case "pi":
		return agent.ProviderPi
	case "ohmypi", "oh-my-pi", "omp":
		return agent.ProviderOhMyPi
	case "grok", "grok-build":
		return agent.ProviderGrok
	case "mimocode", "mimo", "mimo-code":
		return agent.ProviderMiMoCode
	case "kimi", "kimi-code":
		return agent.ProviderKimi
	case "dsh", "deepseek":
		return agent.ProviderDSH
	case "droid", "factory-droid":
		return agent.ProviderDroid
	case "codebuddy", "code-buddy":
		return agent.ProviderCodeBuddy
	case "cursor", "cursor-agent":
		return agent.ProviderCursor
	case "copilot", "github-copilot":
		return agent.ProviderCopilot
	case "qwen", "qwen-code":
		return agent.ProviderQwen
	case "kiro", "kiro-cli":
		return agent.ProviderKiro
	case "cline":
		return agent.ProviderCline
	default:
		return ""
	}
}
