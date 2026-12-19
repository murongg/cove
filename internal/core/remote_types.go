package core

import "cove/internal/git"

// WorktreeEntry describes an existing Git worktree under a registered repository.
type WorktreeEntry struct {
	Path   string `json:"path"`
	Branch string `json:"branch"`
}

// WorktreeRemovalInfo describes pre-delete safety checks for removing a thread's worktree.
type WorktreeRemovalInfo struct {
	WorktreePath string   `json:"worktree_path"`
	Branch       string   `json:"branch"`
	Dirty        bool     `json:"dirty"`
	DirtyCount   int      `json:"dirty_count"`
	Detached     bool     `json:"detached"`
	Unmerged     bool     `json:"unmerged"`
	BranchKept   bool     `json:"branch_kept"`
	IgnoredPaths []string `json:"ignored_paths,omitempty"`
	BusySiblings int      `json:"busy_siblings,omitempty"`
}

// FileEntry describes one file or subdirectory inside a thread's workspace root.
type FileEntry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	IsDir bool   `json:"is_dir"`
	Size  int64  `json:"size,omitempty"`
}

// FileContent holds a file read from a thread's workspace root.
type FileContent struct {
	Path      string `json:"path"`
	Content   string `json:"content"`
	Size      int64  `json:"size"`
	Binary    bool   `json:"binary,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	ReadOnly  bool   `json:"read_only,omitempty"`
}

// PRDetails carries full Pull Request status, CI checks, and review comments for a thread.
type PRDetails struct {
	Found          bool            `json:"found"`
	Number         string          `json:"number,omitempty"`
	URL            string          `json:"url,omitempty"`
	Title          string          `json:"title,omitempty"`
	State          string          `json:"state,omitempty"`
	ReviewDecision string          `json:"review_decision,omitempty"`
	HeadRefName    string          `json:"head_ref_name,omitempty"`
	HeadRefOID     string          `json:"head_ref_oid,omitempty"`
	IsDraft        bool            `json:"is_draft,omitempty"`
	CI             string          `json:"ci,omitempty"`
	Checks         []git.PRCheck   `json:"checks,omitempty"`
	Comments       []git.PRComment `json:"comments,omitempty"`
	Partial        bool            `json:"partial,omitempty"`
}

// HostSettings exposes host-level workspace and agent preferences for remote administration.
type HostSettings struct {
	WorktreeRoot   string            `json:"worktree_root"`
	RunSetupScript bool              `json:"run_setup_script"`
	EnabledAgents  []string          `json:"enabled_agents"`
	DefaultModels  map[string]string `json:"default_models,omitempty"`
}

// HostSettingsUpdate applies partial updates to host-level settings.
type HostSettingsUpdate struct {
	WorktreeRoot   *string           `json:"worktree_root,omitempty"`
	RunSetupScript *bool             `json:"run_setup_script,omitempty"`
	EnabledAgents  []string          `json:"enabled_agents,omitempty"`
	DefaultModels  map[string]string `json:"default_models,omitempty"`
}

// HostAgentStatus describes a CLI agent on the host, including version and auth status.
type HostAgentStatus struct {
	ID              string             `json:"id"`
	Name            string             `json:"name"`
	Label           string             `json:"label"`
	Enabled         bool               `json:"enabled"`
	Installed       bool               `json:"installed"`
	Version         string             `json:"version,omitempty"`
	LatestVersion   string             `json:"latest_version,omitempty"`
	UpdateAvailable bool               `json:"update_available,omitempty"`
	AuthStatus      string             `json:"auth_status,omitempty"`
	DefaultModel    string             `json:"default_model,omitempty"`
	Models          []ModelOption      `json:"models,omitempty"`
	Permissions     []PermissionOption `json:"permissions,omitempty"`
}

// HostQuotaEntry describes one agent's quota/usage snapshot on the host.
type HostQuotaEntry struct {
	Provider    string  `json:"provider"`
	Label       string  `json:"label"`
	Status      string  `json:"status"`
	Summary     string  `json:"summary"`
	UsedPercent float64 `json:"used_percent,omitempty"`
	ResetText   string  `json:"reset_text,omitempty"`
	Error       string  `json:"error,omitempty"`
}
