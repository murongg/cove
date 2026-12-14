package extsync

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"cove/internal/agent"

	sqlite3 "github.com/ncruces/go-sqlite3"
)

// DefaultT3CodeHome resolves the default T3 Code home directory (`T3CODE_HOME` or `~/.t3`).
func DefaultT3CodeHome() string {
	if env := strings.TrimSpace(os.Getenv("T3CODE_HOME")); env != "" {
		return cleanLocalPath(env)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".t3")
}

func resolveT3CodeDBPath(opts Options) string {
	base := cleanLocalPath(opts.T3CodeHome)
	if base == "" {
		base = DefaultT3CodeHome()
	}
	if base == "" {
		return ""
	}
	if st, err := os.Stat(base); err == nil && st.Mode().IsRegular() {
		return base
	}
	candidates := []string{
		filepath.Join(base, "userdata", "statev2.sqlite"),
		filepath.Join(base, "userdata", "state.sqlite"),
		filepath.Join(base, "statev2.sqlite"),
		filepath.Join(base, "state.sqlite"),
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && st.Mode().IsRegular() {
			return c
		}
	}
	return ""
}

// DetectT3Code checks whether a local T3 Code SQLite database exists.
func DetectT3Code(opts Options) SourceStatus {
	dbPath := resolveT3CodeDBPath(opts)
	return SourceStatus{
		Source:   SourceT3Code,
		Detected: dbPath != "",
		Path:     dbPath,
	}
}

// PullT3Code reads projects, worktree/main threads, native session IDs, and
// conversation histories from T3 Code's local SQLite store in read-only mode.
func PullT3Code(ctx context.Context, opts Options) Snapshot {
	status := DetectT3Code(opts)
	snap := Snapshot{Sources: []SourceStatus{status}}
	if !status.Detected {
		return snap
	}

	conn, cleanup, err := openReadOnlySQLite(ctx, status.Path)
	if err != nil {
		snap.Sources[0].Err = fmt.Sprintf("open t3code db: %v", err)
		return snap
	}
	defer cleanup()

	repos, repoByID, err := readT3Projects(conn, opts.IncludeArchived)
	if err != nil {
		snap.Sources[0].Err = fmt.Sprintf("read t3code projects: %v", err)
		return snap
	}
	snap.Repos = repos

	var threads []ThreadSnapshot
	if sqliteHasTable(conn, "orchestration_v2_projection_threads") {
		threads, err = readT3V2Threads(conn, repoByID, opts.IncludeArchived)
		if err != nil {
			snap.Sources[0].Err = fmt.Sprintf("read t3code v2 threads: %v", err)
			return snap
		}
	}
	if len(threads) == 0 && sqliteHasTable(conn, "projection_threads") {
		v1Threads, v1Err := readT3V1Threads(conn, repoByID, opts.IncludeArchived)
		if v1Err != nil {
			snap.Sources[0].Err = fmt.Sprintf("read t3code v1 threads: %v", v1Err)
			return snap
		}
		threads = v1Threads
	}

	snap.Threads = threads
	return snap
}

func readT3Projects(conn *sqlite3.Conn, includeArchived bool) ([]RepoSnapshot, map[string]RepoSnapshot, error) {
	if !sqliteHasTable(conn, "projection_projects") {
		return nil, map[string]RepoSnapshot{}, nil
	}
	cols := sqliteTableColumns(conn, "projection_projects")
	archivedExpr := "NULL"
	if cols["archived_at"] {
		archivedExpr = "archived_at"
	}
	deletedExpr := "NULL"
	if cols["deleted_at"] {
		deletedExpr = "deleted_at"
	}
	query := fmt.Sprintf(`
SELECT project_id, title, workspace_root, updated_at, %s, %s
FROM projection_projects
ORDER BY updated_at DESC`, deletedExpr, archivedExpr)

	stmt, _, err := conn.Prepare(query)
	if err != nil {
		return nil, nil, err
	}
	defer stmt.Close()

	var repos []RepoSnapshot
	byID := make(map[string]RepoSnapshot)
	for stmt.Step() {
		deletedAt := strings.TrimSpace(stmt.ColumnText(4))
		if deletedAt != "" {
			continue
		}
		archived := strings.TrimSpace(stmt.ColumnText(5)) != ""
		if archived && !includeArchived {
			continue
		}
		id := strings.TrimSpace(stmt.ColumnText(0))
		root := cleanLocalPath(stmt.ColumnText(2))
		if id == "" || root == "" {
			continue
		}
		name := strings.TrimSpace(stmt.ColumnText(1))
		if name == "" {
			name = filepath.Base(root)
		}
		r := RepoSnapshot{
			Source:     SourceT3Code,
			ExternalID: id,
			Name:       name,
			Path:       root,
			Archived:   archived,
			UpdatedAt:  parseTimestamp(stmt.ColumnText(3)),
		}
		repos = append(repos, r)
		byID[id] = r
	}
	if err := stmt.Err(); err != nil {
		return nil, nil, err
	}
	return repos, byID, nil
}

type t3V2ProviderThreadInfo struct {
	provider        agent.Provider
	nativeSessionID string
	sessionID       string
}

func readT3V2ProviderThreads(conn *sqlite3.Conn) (byProviderThreadID map[string]t3V2ProviderThreadInfo, latestByThreadID map[string]t3V2ProviderThreadInfo) {
	byProviderThreadID = make(map[string]t3V2ProviderThreadInfo)
	latestByThreadID = make(map[string]t3V2ProviderThreadInfo)
	if !sqliteHasTable(conn, "orchestration_v2_projection_provider_threads") {
		return byProviderThreadID, latestByThreadID
	}

	stmt, _, err := conn.Prepare(`
SELECT provider_thread_id, thread_id, provider, provider_session_id, payload_json
FROM orchestration_v2_projection_provider_threads
ORDER BY updated_at ASC`)
	if err != nil {
		return byProviderThreadID, latestByThreadID
	}
	defer stmt.Close()

	for stmt.Step() {
		ptID := strings.TrimSpace(stmt.ColumnText(0))
		thID := strings.TrimSpace(stmt.ColumnText(1))
		prov := NormalizeProvider(stmt.ColumnText(2))
		psID := strings.TrimSpace(stmt.ColumnText(3))
		raw := stmt.ColumnRawText(4)

		var payload struct {
			Driver          string `json:"driver"`
			NativeThreadRef struct {
				Driver   string `json:"driver"`
				NativeID string `json:"nativeId"`
			} `json:"nativeThreadRef"`
		}
		_ = json.Unmarshal(raw, &payload)
		if prov == "" {
			prov = NormalizeProvider(payload.NativeThreadRef.Driver)
		}
		if prov == "" {
			prov = NormalizeProvider(payload.Driver)
		}
		nativeID := strings.TrimSpace(payload.NativeThreadRef.NativeID)
		info := t3V2ProviderThreadInfo{
			provider:        prov,
			nativeSessionID: nativeID,
			sessionID:       psID,
		}
		if ptID != "" {
			byProviderThreadID[ptID] = info
		}
		if thID != "" && (nativeID != "" || latestByThreadID[thID].nativeSessionID == "") {
			latestByThreadID[thID] = info
		}
	}
	return byProviderThreadID, latestByThreadID
}

func readT3V2SessionModels(conn *sqlite3.Conn) map[string]string {
	models := make(map[string]string)
	if !sqliteHasTable(conn, "orchestration_v2_projection_provider_sessions") {
		return models
	}
	stmt, _, err := conn.Prepare(`SELECT provider_session_id, model FROM orchestration_v2_projection_provider_sessions`)
	if err != nil {
		return models
	}
	defer stmt.Close()
	for stmt.Step() {
		id := strings.TrimSpace(stmt.ColumnText(0))
		model := strings.TrimSpace(stmt.ColumnText(1))
		if id != "" && model != "" {
			models[id] = model
		}
	}
	return models
}

type t3RunExtras struct {
	reasoning []string
	tools     []ToolSnapshot
}

func readT3V2TurnExtras(conn *sqlite3.Conn) map[string]t3RunExtras {
	out := make(map[string]t3RunExtras)
	if !sqliteHasTable(conn, "orchestration_v2_projection_turn_items") {
		return out
	}
	stmt, _, err := conn.Prepare(`
SELECT thread_id, run_id, type, status, payload_json
FROM orchestration_v2_projection_turn_items
WHERE type IN ('reasoning', 'command_execution', 'file_change', 'dynamic_tool')
ORDER BY thread_id, ordinal ASC, rowid ASC`)
	if err != nil {
		return out
	}
	defer stmt.Close()

	for stmt.Step() {
		thID := strings.TrimSpace(stmt.ColumnText(0))
		runID := strings.TrimSpace(stmt.ColumnText(1))
		typ := strings.TrimSpace(stmt.ColumnText(2))
		status := strings.ToLower(strings.TrimSpace(stmt.ColumnText(3)))
		raw := stmt.ColumnRawText(4)
		if thID == "" || runID == "" {
			continue
		}
		key := thID + "\x00" + runID
		ex := out[key]

		switch typ {
		case "reasoning":
			var p struct {
				Text string `json:"text"`
			}
			if json.Unmarshal(raw, &p) == nil && strings.TrimSpace(p.Text) != "" {
				ex.reasoning = append(ex.reasoning, strings.TrimSpace(p.Text))
			}
		case "command_execution":
			var p struct {
				ID       string          `json:"id"`
				Title    string          `json:"title"`
				Input    json.RawMessage `json:"input"`
				Output   json.RawMessage `json:"output"`
				ExitCode *int            `json:"exitCode"`
			}
			if json.Unmarshal(raw, &p) == nil {
				cmd := extractJSONStringField(p.Input, "command", "cmd")
				label := strings.TrimSpace(p.Title)
				if label == "" {
					label = cmd
				}
				if label == "" {
					label = "Command"
				}
				failed := status == "failed" || status == "error" || (p.ExitCode != nil && *p.ExitCode != 0)
				ex.tools = append(ex.tools, ToolSnapshot{
					ID:       p.ID,
					Kind:     "command",
					Label:    label,
					Command:  cmd,
					Detail:   compactJSONText(p.Output),
					ExitCode: p.ExitCode,
					Failed:   failed,
				})
			}
		case "file_change":
			var p struct {
				ID       string `json:"id"`
				Title    string `json:"title"`
				FileName string `json:"fileName"`
				DiffStr  string `json:"diffStr"`
			}
			if json.Unmarshal(raw, &p) == nil {
				label := strings.TrimSpace(p.FileName)
				if label == "" {
					label = strings.TrimSpace(p.Title)
				}
				if label == "" {
					label = "File change"
				}
				ex.tools = append(ex.tools, ToolSnapshot{
					ID:     p.ID,
					Kind:   "edit",
					Label:  label,
					Detail: truncateDetail(p.DiffStr),
					Failed: status == "failed" || status == "error",
				})
			}
		case "dynamic_tool":
			var p struct {
				ID       string          `json:"id"`
				Title    string          `json:"title"`
				ToolName string          `json:"toolName"`
				Output   json.RawMessage `json:"output"`
			}
			if json.Unmarshal(raw, &p) == nil {
				label := strings.TrimSpace(p.Title)
				if label == "" {
					label = strings.TrimSpace(p.ToolName)
				}
				if label == "" {
					label = "Tool"
				}
				ex.tools = append(ex.tools, ToolSnapshot{
					ID:     p.ID,
					Kind:   mapToolKind(p.ToolName),
					Label:  label,
					Detail: compactJSONText(p.Output),
					Failed: status == "failed" || status == "error",
				})
			}
		}
		out[key] = ex
	}
	return out
}

func readT3V2Messages(conn *sqlite3.Conn) map[string][]MessageSnapshot {
	msgsByThread := make(map[string][]MessageSnapshot)
	if !sqliteHasTable(conn, "orchestration_v2_projection_messages") {
		return msgsByThread
	}
	extras := readT3V2TurnExtras(conn)

	stmt, _, err := conn.Prepare(`
SELECT message_id, thread_id, run_id, role, created_at, payload_json
FROM orchestration_v2_projection_messages
ORDER BY thread_id, created_at ASC, rowid ASC`)
	if err != nil {
		return msgsByThread
	}
	defer stmt.Close()

	usedExtras := make(map[string]bool)
	for stmt.Step() {
		msgID := strings.TrimSpace(stmt.ColumnText(0))
		thID := strings.TrimSpace(stmt.ColumnText(1))
		runID := strings.TrimSpace(stmt.ColumnText(2))
		role := strings.ToLower(strings.TrimSpace(stmt.ColumnText(3)))
		createdAt := parseTimestamp(stmt.ColumnText(4))
		raw := stmt.ColumnRawText(5)
		if thID == "" || (role != "user" && role != "assistant") {
			continue
		}
		var payload struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(raw, &payload)
		text := strings.TrimSpace(payload.Text)

		msg := MessageSnapshot{
			ID:        msgID,
			IsUser:    role == "user",
			Text:      text,
			CreatedAt: createdAt,
		}
		if !msg.IsUser && runID != "" {
			key := thID + "\x00" + runID
			if ex, ok := extras[key]; ok && !usedExtras[key] {
				usedExtras[key] = true
				msg.ReasoningSteps = ex.reasoning
				msg.Tools = ex.tools
			}
		}
		if msg.Text == "" && len(msg.ReasoningSteps) == 0 && len(msg.Tools) == 0 {
			continue
		}
		msgsByThread[thID] = append(msgsByThread[thID], msg)
	}
	return msgsByThread
}

func readT3V2Threads(conn *sqlite3.Conn, repoByID map[string]RepoSnapshot, includeArchived bool) ([]ThreadSnapshot, error) {
	byPTID, latestByThID := readT3V2ProviderThreads(conn)
	sessionModels := readT3V2SessionModels(conn)
	msgsByThread := readT3V2Messages(conn)

	stmt, _, err := conn.Prepare(`
SELECT thread_id, project_id, title, default_provider, active_provider_thread_id, updated_at, archived_at, deleted_at, payload_json
FROM orchestration_v2_projection_threads
ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()

	var out []ThreadSnapshot
	for stmt.Step() {
		if strings.TrimSpace(stmt.ColumnText(7)) != "" {
			continue // soft-deleted
		}
		archived := strings.TrimSpace(stmt.ColumnText(6)) != ""
		if archived && !includeArchived {
			continue
		}
		threadID := strings.TrimSpace(stmt.ColumnText(0))
		projectID := strings.TrimSpace(stmt.ColumnText(1))
		title := strings.TrimSpace(stmt.ColumnText(2))
		defaultProv := NormalizeProvider(stmt.ColumnText(3))
		activePTID := strings.TrimSpace(stmt.ColumnText(4))
		updatedAt := parseTimestamp(stmt.ColumnText(5))
		raw := stmt.ColumnRawText(8)

		repo, hasRepo := repoByID[projectID]
		if !hasRepo {
			continue
		}

		var payload struct {
			Branch         string `json:"branch"`
			WorktreePath   string `json:"worktreePath"`
			PinnedAt       string `json:"pinnedAt"`
			ModelSelection struct {
				Model   string         `json:"model"`
				Options map[string]any `json:"options"`
			} `json:"modelSelection"`
		}
		_ = json.Unmarshal(raw, &payload)

		ptInfo, ok := byPTID[activePTID]
		if !ok {
			ptInfo = latestByThID[threadID]
		}
		prov := ptInfo.provider
		if prov == "" {
			prov = defaultProv
		}
		modelID := strings.TrimSpace(payload.ModelSelection.Model)
		if modelID == "" && ptInfo.sessionID != "" {
			modelID = sessionModels[ptInfo.sessionID]
		}
		effort := ""
		for _, k := range []string{"reasoningEffort", "effort", "thinkingEffort"} {
			if v, ok := payload.ModelSelection.Options[k].(string); ok && strings.TrimSpace(v) != "" {
				effort = strings.TrimSpace(v)
				break
			}
		}

		wtPath := cleanLocalPath(payload.WorktreePath)
		isMain := false
		if wtPath == "" || wtPath == repo.Path {
			wtPath = repo.Path
			isMain = true
		}

		branch := strings.TrimSpace(payload.Branch)
		if branch == "" {
			branch = readGitBranch(wtPath)
		}

		out = append(out, ThreadSnapshot{
			Source:          SourceT3Code,
			ExternalID:      threadID,
			RepoExternalID:  projectID,
			RepoPath:        repo.Path,
			Title:           title,
			Branch:          branch,
			WorktreePath:    wtPath,
			IsMainRepo:      isMain,
			Provider:        prov,
			ModelID:         modelID,
			Effort:          effort,
			NativeSessionID: ptInfo.nativeSessionID,
			Pinned:          strings.TrimSpace(payload.PinnedAt) != "",
			Archived:        archived,
			UpdatedAt:       updatedAt,
			Messages:        msgsByThread[threadID],
		})
	}
	if err := stmt.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func readT3V1Threads(conn *sqlite3.Conn, repoByID map[string]RepoSnapshot, includeArchived bool) ([]ThreadSnapshot, error) {
	sessions := make(map[string]struct {
		provider  agent.Provider
		sessionID string
	})
	if sqliteHasTable(conn, "projection_thread_sessions") {
		if stmt, _, err := conn.Prepare(`SELECT thread_id, provider_name, provider_session_id, provider_thread_id FROM projection_thread_sessions`); err == nil {
			for stmt.Step() {
				tid := strings.TrimSpace(stmt.ColumnText(0))
				prov := NormalizeProvider(stmt.ColumnText(1))
				sid := strings.TrimSpace(stmt.ColumnText(3))
				if sid == "" {
					sid = strings.TrimSpace(stmt.ColumnText(2))
				}
				if tid != "" {
					sessions[tid] = struct {
						provider  agent.Provider
						sessionID string
					}{provider: prov, sessionID: sid}
				}
			}
			_ = stmt.Close()
		}
	}

	msgsByThread := make(map[string][]MessageSnapshot)
	if sqliteHasTable(conn, "projection_thread_messages") {
		if stmt, _, err := conn.Prepare(`
SELECT message_id, thread_id, role, text, created_at
FROM projection_thread_messages
ORDER BY thread_id, created_at ASC, rowid ASC`); err == nil {
			for stmt.Step() {
				msgID := strings.TrimSpace(stmt.ColumnText(0))
				tid := strings.TrimSpace(stmt.ColumnText(1))
				role := strings.ToLower(strings.TrimSpace(stmt.ColumnText(2)))
				text := strings.TrimSpace(stmt.ColumnText(3))
				if tid == "" || text == "" || (role != "user" && role != "assistant") {
					continue
				}
				msgsByThread[tid] = append(msgsByThread[tid], MessageSnapshot{
					ID:        msgID,
					IsUser:    role == "user",
					Text:      text,
					CreatedAt: parseTimestamp(stmt.ColumnText(4)),
				})
			}
			_ = stmt.Close()
		}
	}

	cols := sqliteTableColumns(conn, "projection_threads")
	archivedExpr := "NULL"
	if cols["archived_at"] {
		archivedExpr = "archived_at"
	}
	pinnedExpr := "NULL"
	if cols["pinned_at"] {
		pinnedExpr = "pinned_at"
	}
	modelExpr := "NULL"
	if cols["model_selection_json"] {
		modelExpr = "model_selection_json"
	}
	query := fmt.Sprintf(`
SELECT thread_id, project_id, title, branch, worktree_path, updated_at, deleted_at, %s, %s, %s
FROM projection_threads
ORDER BY updated_at DESC`, archivedExpr, pinnedExpr, modelExpr)

	stmt, _, err := conn.Prepare(query)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()

	var out []ThreadSnapshot
	for stmt.Step() {
		if strings.TrimSpace(stmt.ColumnText(6)) != "" {
			continue
		}
		archived := strings.TrimSpace(stmt.ColumnText(7)) != ""
		if archived && !includeArchived {
			continue
		}
		threadID := strings.TrimSpace(stmt.ColumnText(0))
		projectID := strings.TrimSpace(stmt.ColumnText(1))
		repo, hasRepo := repoByID[projectID]
		if !hasRepo {
			continue
		}
		var modelSel struct {
			Provider string `json:"provider"`
			Model    string `json:"model"`
		}
		_ = json.Unmarshal(stmt.ColumnRawText(9), &modelSel)

		sess := sessions[threadID]
		prov := sess.provider
		if prov == "" {
			prov = NormalizeProvider(modelSel.Provider)
		}
		wtPath := cleanLocalPath(stmt.ColumnText(4))
		isMain := false
		if wtPath == "" || wtPath == repo.Path {
			wtPath = repo.Path
			isMain = true
		}

		out = append(out, ThreadSnapshot{
			Source:          SourceT3Code,
			ExternalID:      threadID,
			RepoExternalID:  projectID,
			RepoPath:        repo.Path,
			Title:           strings.TrimSpace(stmt.ColumnText(2)),
			Branch:          strings.TrimSpace(stmt.ColumnText(3)),
			WorktreePath:    wtPath,
			IsMainRepo:      isMain,
			Provider:        prov,
			ModelID:         strings.TrimSpace(modelSel.Model),
			NativeSessionID: sess.sessionID,
			Pinned:          strings.TrimSpace(stmt.ColumnText(8)) != "",
			Archived:        archived,
			UpdatedAt:       parseTimestamp(stmt.ColumnText(5)),
			Messages:        msgsByThread[threadID],
		})
	}
	if err := stmt.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func extractJSONStringField(raw json.RawMessage, keys ...string) string {
	if len(raw) == 0 {
		return ""
	}
	var direct string
	if json.Unmarshal(raw, &direct) == nil && strings.TrimSpace(direct) != "" {
		return strings.TrimSpace(direct)
	}
	var obj map[string]any
	if json.Unmarshal(raw, &obj) != nil {
		return ""
	}
	for _, k := range keys {
		if v, ok := obj[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func compactJSONText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return truncateDetail(s)
	}
	var obj map[string]any
	if json.Unmarshal(raw, &obj) == nil {
		for _, k := range []string{"text", "stdout", "output", "content", "summary"} {
			if v, ok := obj[k].(string); ok && strings.TrimSpace(v) != "" {
				return truncateDetail(v)
			}
		}
	}
	return truncateDetail(string(raw))
}

func truncateDetail(s string) string {
	const maxLen = 8000
	s = strings.TrimSpace(s)
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "\n..."
}

func mapToolKind(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	switch {
	case strings.Contains(n, "bash") || strings.Contains(n, "shell") || strings.Contains(n, "exec") || strings.Contains(n, "command") || strings.Contains(n, "terminal"):
		return "command"
	case strings.Contains(n, "edit") || strings.Contains(n, "write") || strings.Contains(n, "patch") || strings.Contains(n, "replace"):
		return "edit"
	case strings.Contains(n, "read") || strings.Contains(n, "view") || strings.Contains(n, "file"):
		return "file"
	case strings.Contains(n, "grep") || strings.Contains(n, "search") || strings.Contains(n, "find") || strings.Contains(n, "glob"):
		return "search"
	case strings.Contains(n, "web") || strings.Contains(n, "http") || strings.Contains(n, "fetch") || strings.Contains(n, "browser"):
		return "web"
	default:
		return "mcp"
	}
}
