package extsync

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	sqlite3 "github.com/ncruces/go-sqlite3"
)

// DefaultOrcaDataDir resolves the OS-standard Orca desktop application data directory.
func DefaultOrcaDataDir() string {
	switch runtime.GOOS {
	case "darwin":
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return ""
		}
		return filepath.Join(home, "Library", "Application Support", "Orca")
	case "windows":
		if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
			return filepath.Join(appData, "Orca")
		}
		dir, err := os.UserConfigDir()
		if err != nil || dir == "" {
			return ""
		}
		return filepath.Join(dir, "Orca")
	default:
		dir, err := os.UserConfigDir()
		if err != nil || dir == "" {
			return ""
		}
		return filepath.Join(dir, "Orca")
	}
}

func resolveOrcaPaths(opts Options) (dataDir, profileDB, sessionDB string) {
	dir := cleanLocalPath(opts.OrcaDataDir)
	if dir == "" {
		dir = DefaultOrcaDataDir()
	}
	if dir == "" {
		return "", "", ""
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return "", "", ""
	}

	// Prefer local-default profile, falling back to any discovered profile DB.
	defaultProfile := filepath.Join(dir, "profiles", "local-default", "profile-state.db")
	if st, err := os.Stat(defaultProfile); err == nil && st.Mode().IsRegular() {
		profileDB = defaultProfile
	} else if matches, _ := filepath.Glob(filepath.Join(dir, "profiles", "*", "profile-state.db")); len(matches) > 0 {
		sort.Strings(matches)
		profileDB = matches[0]
	}

	candSession := filepath.Join(dir, "agent-session-domain.db")
	if st, err := os.Stat(candSession); err == nil && st.Mode().IsRegular() {
		sessionDB = candSession
	}
	if profileDB == "" && sessionDB == "" {
		return "", "", ""
	}
	return dir, profileDB, sessionDB
}

// DetectOrca checks whether a local Orca desktop profile/session store exists.
func DetectOrca(opts Options) SourceStatus {
	dir, profileDB, sessionDB := resolveOrcaPaths(opts)
	return SourceStatus{
		Source:   SourceOrca,
		Detected: dir != "" && (profileDB != "" || sessionDB != ""),
		Path:     dir,
	}
}

type orcaWorktreeMeta struct {
	DisplayName    string
	LastActivityAt time.Time
}

// PullOrca reads repositories, folder workspaces, worktree metadata, and
// structured agent conversation sessions from Orca's local SQLite databases in
// strictly read-only mode.
func PullOrca(ctx context.Context, opts Options) Snapshot {
	dir, profileDB, sessionDB := resolveOrcaPaths(opts)
	status := SourceStatus{
		Source:   SourceOrca,
		Detected: dir != "" && (profileDB != "" || sessionDB != ""),
		Path:     dir,
	}
	snap := Snapshot{Sources: []SourceStatus{status}}
	if !status.Detected {
		return snap
	}

	repoByID := make(map[string]RepoSnapshot)
	folderByID := make(map[string]RepoSnapshot)
	wtMeta := make(map[string]orcaWorktreeMeta)

	if profileDB != "" {
		conn, cleanup, err := openReadOnlySQLite(ctx, profileDB)
		if err != nil {
			snap.Sources[0].Err = fmt.Sprintf("open orca profile db: %v", err)
			return snap
		}
		repos, folders, meta, readErr := readOrcaProfileState(conn, opts.IncludeArchived)
		cleanup()
		if readErr != nil {
			snap.Sources[0].Err = fmt.Sprintf("read orca profile state: %v", readErr)
			return snap
		}
		for _, r := range repos {
			snap.Repos = append(snap.Repos, r)
			repoByID[r.ExternalID] = r
		}
		// Folder sessions resolve through the same index as their projects.
		if opts.SkipOrcaFolders {
			folders = nil
		}
		for _, f := range folders {
			snap.Repos = append(snap.Repos, f)
			folderByID[f.ExternalID] = f
			if trimmed, ok := strings.CutPrefix(f.ExternalID, "folder:"); ok {
				folderByID[trimmed] = f
			}
		}
		wtMeta = meta
	}

	if sessionDB != "" {
		conn, cleanup, err := openReadOnlySQLite(ctx, sessionDB)
		if err != nil {
			snap.Sources[0].Err = fmt.Sprintf("open orca session db: %v", err)
			return snap
		}
		threads, readErr := readOrcaSessions(conn, repoByID, folderByID, wtMeta)
		cleanup()
		if readErr != nil {
			snap.Sources[0].Err = fmt.Sprintf("read orca sessions: %v", readErr)
			return snap
		}
		snap.Threads = threads
	}

	// Also emit tracked Orca worktrees from worktreeMeta that do not yet have a
	// structured chat session in agent_session_records so their Orca display names
	// and checkout paths appear in Cove immediately.
	if len(wtMeta) > 0 {
		coveredWorktrees := make(map[string]bool, len(snap.Threads))
		for _, th := range snap.Threads {
			if p := cleanLocalPath(th.WorktreePath); p != "" {
				coveredWorktrees[p] = true
			}
		}
		var wtKeys []string
		for k := range wtMeta {
			wtKeys = append(wtKeys, k)
		}
		sort.Strings(wtKeys)
		for _, wsID := range wtKeys {
			repoExtID, rawWT, ok := strings.Cut(wsID, "::")
			if !ok {
				continue
			}
			repoExtID = strings.TrimSpace(repoExtID)
			wtPath := cleanLocalPath(rawWT)
			if wtPath == "" || coveredWorktrees[wtPath] {
				continue
			}
			repo, hasRepo := repoByID[repoExtID]
			if !hasRepo {
				continue
			}
			// Skip the main repository checkout unless it has an explicit session;
			// Cove already provides the main repo workspace on the repo node.
			if wtPath == repo.Path {
				continue
			}
			meta := wtMeta[wsID]
			branch := readGitBranch(wtPath)
			title := strings.TrimSpace(meta.DisplayName)
			if title == "" {
				title = branch
			}
			if title == "" {
				title = filepath.Base(wtPath)
			}
			snap.Threads = append(snap.Threads, ThreadSnapshot{
				Source:         SourceOrca,
				ExternalID:     "wt:" + wsID,
				RepoExternalID: repoExtID,
				RepoPath:       repo.Path,
				Title:          title,
				Branch:         branch,
				WorktreePath:   wtPath,
				IsMainRepo:     false,
				UpdatedAt:      meta.LastActivityAt,
			})
			coveredWorktrees[wtPath] = true
		}
	}

	return snap
}

func readOrcaProfileState(conn *sqlite3.Conn, includeArchived bool) (repos []RepoSnapshot, folders []RepoSnapshot, wtMeta map[string]orcaWorktreeMeta, err error) {
	wtMeta = make(map[string]orcaWorktreeMeta)
	if !sqliteHasTable(conn, "profile_state_documents") {
		return nil, nil, wtMeta, nil
	}

	stmt, _, err := conn.Prepare(`
SELECT domain, payload, updated_at
FROM profile_state_documents
WHERE domain IN ('repos', 'folderWorkspaces', 'worktreeMeta')`)
	if err != nil {
		return nil, nil, nil, err
	}
	defer stmt.Close()

	for stmt.Step() {
		domain := strings.TrimSpace(stmt.ColumnText(0))
		raw := stmt.ColumnRawText(1)
		docUpdated := parseEpochMillis(stmt.ColumnInt64(2))

		switch domain {
		case "repos":
			var entries []struct {
				ID          string `json:"id"`
				Path        string `json:"path"`
				DisplayName string `json:"displayName"`
				Kind        string `json:"kind"`
				AddedAt     int64  `json:"addedAt"`
			}
			if json.Unmarshal(raw, &entries) == nil {
				for _, e := range entries {
					p := cleanLocalPath(e.Path)
					if e.ID == "" || p == "" {
						continue
					}
					name := strings.TrimSpace(e.DisplayName)
					if name == "" {
						name = filepath.Base(p)
					}
					ts := parseEpochMillis(e.AddedAt)
					if ts.IsZero() {
						ts = docUpdated
					}
					repos = append(repos, RepoSnapshot{
						Source:     SourceOrca,
						ExternalID: e.ID,
						Name:       name,
						Path:       p,
						NonGit:     strings.EqualFold(strings.TrimSpace(e.Kind), "folder"),
						UpdatedAt:  ts,
					})
				}
			}
		case "folderWorkspaces":
			var entries []struct {
				ID         string `json:"id"`
				Name       string `json:"name"`
				FolderPath string `json:"folderPath"`
				IsArchived bool   `json:"isArchived"`
				UpdatedAt  int64  `json:"updatedAt"`
			}
			if json.Unmarshal(raw, &entries) == nil {
				for _, e := range entries {
					if e.IsArchived && !includeArchived {
						continue
					}
					p := cleanLocalPath(e.FolderPath)
					if e.ID == "" || p == "" {
						continue
					}
					name := strings.TrimSpace(e.Name)
					if name == "" {
						name = filepath.Base(p)
					}
					ts := parseEpochMillis(e.UpdatedAt)
					if ts.IsZero() {
						ts = docUpdated
					}
					extID := e.ID
					if !strings.HasPrefix(extID, "folder:") {
						extID = "folder:" + extID
					}
					folders = append(folders, RepoSnapshot{
						Source:     SourceOrca,
						ExternalID: extID,
						Name:       name,
						Path:       p,
						NonGit:     true,
						Archived:   e.IsArchived,
						UpdatedAt:  ts,
					})
				}
			}
		case "worktreeMeta":
			var entries map[string]struct {
				DisplayName    string `json:"displayName"`
				LastActivityAt int64  `json:"lastActivityAt"`
			}
			if json.Unmarshal(raw, &entries) == nil {
				for k, v := range entries {
					wtMeta[k] = orcaWorktreeMeta{
						DisplayName:    strings.TrimSpace(v.DisplayName),
						LastActivityAt: parseEpochMillis(v.LastActivityAt),
					}
				}
			}
		}
	}
	if err := stmt.Err(); err != nil {
		return nil, nil, nil, err
	}

	// Orca splits large worktreeMeta maps into profile_state_document_parts.
	if sqliteHasTable(conn, "profile_state_document_parts") {
		if pStmt, _, pErr := conn.Prepare(`SELECT part_key, payload FROM profile_state_document_parts WHERE domain='worktreeMeta'`); pErr == nil {
			for pStmt.Step() {
				key := strings.TrimSpace(pStmt.ColumnText(0))
				var entry struct {
					DisplayName    string `json:"displayName"`
					LastActivityAt int64  `json:"lastActivityAt"`
				}
				if key != "" && json.Unmarshal(pStmt.ColumnRawText(1), &entry) == nil {
					wtMeta[key] = orcaWorktreeMeta{
						DisplayName:    strings.TrimSpace(entry.DisplayName),
						LastActivityAt: parseEpochMillis(entry.LastActivityAt),
					}
				}
			}
			_ = pStmt.Close()
		}
	}

	return repos, folders, wtMeta, nil
}

func readOrcaActiveEpochs(conn *sqlite3.Conn) map[string]string {
	epochs := make(map[string]string)
	if !sqliteHasTable(conn, "journal_chat_state") {
		return epochs
	}
	stmt, _, err := conn.Prepare(`SELECT session_id, epoch FROM journal_chat_state`)
	if err != nil {
		return epochs
	}
	defer stmt.Close()
	for stmt.Step() {
		sid := strings.TrimSpace(stmt.ColumnText(0))
		ep := strings.TrimSpace(stmt.ColumnText(1))
		if sid != "" && ep != "" {
			epochs[sid] = ep
		}
	}
	return epochs
}

func readOrcaJournalMessages(conn *sqlite3.Conn, activeEpochs map[string]string) map[string][]MessageSnapshot {
	msgsBySession := make(map[string][]MessageSnapshot)
	if !sqliteHasTable(conn, "journal_items") {
		return msgsBySession
	}
	cols := sqliteTableColumns(conn, "journal_items")
	subagentFilter := ""
	if cols["subagent_row"] {
		subagentFilter = " AND subagent_row = 0"
	}
	query := fmt.Sprintf(`
SELECT session_id, epoch, item_id, kind, message_role, payload_json
FROM journal_items
WHERE hidden = 0 AND kind IN ('message', 'tool-call')%s
ORDER BY session_id, ordinal ASC, sequence ASC, sequence_index ASC`, subagentFilter)

	stmt, _, err := conn.Prepare(query)
	if err != nil {
		return msgsBySession
	}
	defer stmt.Close()

	for stmt.Step() {
		sid := strings.TrimSpace(stmt.ColumnText(0))
		ep := strings.TrimSpace(stmt.ColumnText(1))
		itemID := strings.TrimSpace(stmt.ColumnText(2))
		kind := strings.TrimSpace(stmt.ColumnText(3))
		colRole := strings.ToLower(strings.TrimSpace(stmt.ColumnText(4)))
		raw := stmt.ColumnRawText(5)
		if sid == "" {
			continue
		}
		if wantEp, ok := activeEpochs[sid]; ok && wantEp != "" && ep != wantEp {
			continue
		}

		var env struct {
			ObservedAt int64           `json:"observedAt"`
			Body       json.RawMessage `json:"body"`
		}
		if json.Unmarshal(raw, &env) != nil || len(env.Body) == 0 {
			continue
		}
		ts := parseEpochMillis(env.ObservedAt)

		switch kind {
		case "message":
			var body struct {
				Role   string `json:"role"`
				Blocks []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"blocks"`
			}
			if json.Unmarshal(env.Body, &body) != nil {
				continue
			}
			role := strings.ToLower(strings.TrimSpace(body.Role))
			if role == "" {
				role = colRole
			}
			var parts []string
			for _, b := range body.Blocks {
				if b.Type == "" || b.Type == "text" {
					if t := strings.TrimSpace(b.Text); t != "" {
						parts = append(parts, t)
					}
				}
			}
			text := strings.Join(parts, "\n\n")
			if text == "" {
				continue
			}

			msgs := msgsBySession[sid]
			switch role {
			case "user":
				msgs = append(msgs, MessageSnapshot{
					ID:        itemID,
					IsUser:    true,
					Text:      text,
					CreatedAt: ts,
				})
			case "reasoning":
				idx := ensureAssistantMessage(&msgs, itemID, ts)
				msgs[idx].ReasoningSteps = append(msgs[idx].ReasoningSteps, text)
			case "assistant":
				idx := ensureAssistantMessage(&msgs, itemID, ts)
				if msgs[idx].Text == "" {
					msgs[idx].Text = text
				} else {
					msgs[idx].Text += "\n\n" + text
				}
			}
			msgsBySession[sid] = msgs

		case "tool-call":
			var body struct {
				CallID   string          `json:"callId"`
				Name     string          `json:"name"`
				Input    json.RawMessage `json:"input"`
				State    string          `json:"state"`
				ExitCode *int            `json:"exitCode"`
				Output   json.RawMessage `json:"output"`
			}
			if json.Unmarshal(env.Body, &body) != nil {
				continue
			}
			name := strings.TrimSpace(body.Name)
			if name == "" {
				name = "Tool"
			}
			cmd := extractJSONStringField(body.Input, "command", "cmd")
			state := strings.ToLower(strings.TrimSpace(body.State))
			failed := state == "failed" || state == "error" || (body.ExitCode != nil && *body.ExitCode != 0)
			toolID := strings.TrimSpace(body.CallID)
			if toolID == "" {
				toolID = itemID
			}
			msgs := msgsBySession[sid]
			idx := ensureAssistantMessage(&msgs, itemID, ts)
			msgs[idx].Tools = append(msgs[idx].Tools, ToolSnapshot{
				ID:       toolID,
				Kind:     mapToolKind(name),
				Label:    name,
				Command:  cmd,
				Detail:   compactJSONText(body.Output),
				ExitCode: body.ExitCode,
				Failed:   failed,
			})
			msgsBySession[sid] = msgs
		}
	}

	return msgsBySession
}

func ensureAssistantMessage(msgs *[]MessageSnapshot, fallbackID string, ts time.Time) int {
	if n := len(*msgs); n > 0 && !(*msgs)[n-1].IsUser {
		return n - 1
	}
	*msgs = append(*msgs, MessageSnapshot{
		ID:        fallbackID,
		IsUser:    false,
		CreatedAt: ts,
	})
	return len(*msgs) - 1
}

type orcaSessionRecord struct {
	SessionID        string `json:"sessionId"`
	Provider         string `json:"provider"`
	ConversationName string `json:"conversationName"`
	Location         struct {
		WorkspaceID   string `json:"workspaceId"`
		WorkspaceKind string `json:"workspaceKind"`
	} `json:"location"`
	Options struct {
		Model       string `json:"model"`
		Effort      string `json:"effort"`
		ServiceTier string `json:"serviceTier"`
	} `json:"options"`
	ProviderHandleChain []struct {
		Handle struct {
			NativeID  string `json:"nativeId"`
			SessionID string `json:"sessionId"`
			ThreadID  string `json:"threadId"`
		} `json:"handle"`
	} `json:"providerHandleChain"`
	CreatedAt json.RawMessage `json:"createdAt"`
	UpdatedAt json.RawMessage `json:"updatedAt"`
}

func (r orcaSessionRecord) nativeID() string {
	for i := len(r.ProviderHandleChain) - 1; i >= 0; i-- {
		h := r.ProviderHandleChain[i].Handle
		for _, cand := range []string{h.NativeID, h.SessionID, h.ThreadID} {
			if s := strings.TrimSpace(cand); s != "" {
				return s
			}
		}
	}
	return ""
}

func parseFlexibleTime(raw json.RawMessage) time.Time {
	if len(raw) == 0 {
		return time.Time{}
	}
	var ms int64
	if json.Unmarshal(raw, &ms) == nil && ms > 0 {
		return parseEpochMillis(ms)
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return parseTimestamp(s)
	}
	return time.Time{}
}

func readOrcaSessions(
	conn *sqlite3.Conn,
	repoByID map[string]RepoSnapshot,
	folderByID map[string]RepoSnapshot,
	wtMeta map[string]orcaWorktreeMeta,
) ([]ThreadSnapshot, error) {
	if !sqliteHasTable(conn, "agent_session_records") {
		return nil, nil
	}

	activeEpochs := readOrcaActiveEpochs(conn)
	msgsBySession := readOrcaJournalMessages(conn, activeEpochs)

	stmt, _, err := conn.Prepare(`SELECT session_id, record_json FROM agent_session_records`)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()

	var out []ThreadSnapshot
	for stmt.Step() {
		sid := strings.TrimSpace(stmt.ColumnText(0))
		var rec orcaSessionRecord
		if json.Unmarshal(stmt.ColumnRawText(1), &rec) != nil {
			continue
		}
		if sid == "" {
			sid = strings.TrimSpace(rec.SessionID)
		}
		if sid == "" {
			continue
		}

		wsID := strings.TrimSpace(rec.Location.WorkspaceID)
		wsKind := strings.ToLower(strings.TrimSpace(rec.Location.WorkspaceKind))

		var repoExtID, repoPath, wtPath string
		isMain := false

		if wsKind == "folder" || strings.HasPrefix(wsID, "folder:") {
			if f, ok := folderByID[wsID]; ok {
				repoExtID = f.ExternalID
				repoPath = f.Path
				wtPath = f.Path
				isMain = true
			} else if trimmed, cut := strings.CutPrefix(wsID, "folder:"); cut {
				if f, ok := folderByID[trimmed]; ok {
					repoExtID = f.ExternalID
					repoPath = f.Path
					wtPath = f.Path
					isMain = true
				}
			}
		} else if left, right, ok := strings.Cut(wsID, "::"); ok {
			repoExtID = strings.TrimSpace(left)
			wtPath = cleanLocalPath(right)
			if r, exists := repoByID[repoExtID]; exists {
				repoPath = r.Path
				isMain = wtPath == "" || wtPath == r.Path
				if wtPath == "" {
					wtPath = r.Path
				}
			} else if wtPath != "" {
				repoPath = wtPath
				isMain = true
			}
		}

		if wtPath == "" {
			continue
		}

		title := strings.TrimSpace(rec.ConversationName)
		if title == "" {
			if m, ok := wtMeta[wsID]; ok && m.DisplayName != "" {
				title = m.DisplayName
			}
		}
		if title == "" {
			title = filepath.Base(wtPath)
		}

		updatedAt := parseFlexibleTime(rec.UpdatedAt)
		if updatedAt.IsZero() {
			updatedAt = parseFlexibleTime(rec.CreatedAt)
		}
		if updatedAt.IsZero() {
			if m, ok := wtMeta[wsID]; ok {
				updatedAt = m.LastActivityAt
			}
		}

		branch := ""
		if wsKind != "folder" && !strings.HasPrefix(wsID, "folder:") {
			branch = readGitBranch(wtPath)
		}

		out = append(out, ThreadSnapshot{
			Source:          SourceOrca,
			ExternalID:      sid,
			RepoExternalID:  repoExtID,
			RepoPath:        repoPath,
			Title:           title,
			Branch:          branch,
			WorktreePath:    wtPath,
			IsMainRepo:      isMain,
			Provider:        NormalizeProvider(rec.Provider),
			ModelID:         strings.TrimSpace(rec.Options.Model),
			Effort:          strings.TrimSpace(rec.Options.Effort),
			ServiceTier:     strings.TrimSpace(rec.Options.ServiceTier),
			NativeSessionID: rec.nativeID(),
			UpdatedAt:       updatedAt,
			Messages:        msgsBySession[sid],
		})
	}
	if err := stmt.Err(); err != nil {
		return nil, err
	}

	sort.SliceStable(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out, nil
}
