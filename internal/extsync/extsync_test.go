package extsync

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"cove/internal/agent"

	sqlite3 "github.com/ncruces/go-sqlite3"
)

func createSyntheticDB(t *testing.T, path string, wal bool, stmts ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	conn, err := sqlite3.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer conn.Close()
	if wal {
		if err := conn.Exec(`PRAGMA journal_mode=WAL;`); err != nil {
			t.Fatalf("enable wal: %v", err)
		}
	}
	for _, q := range stmts {
		if err := conn.Exec(q); err != nil {
			t.Fatalf("exec %q: %v", q, err)
		}
	}
	if wal {
		// Keep WAL file non-empty by preventing automatic checkpoint truncation while open,
		// and verify our reader handles live WAL files cleanly without locking/modifying them.
		_ = conn.Exec(`PRAGMA wal_autocheckpoint=0;`)
	}
}

func TestNormalizeProvider(t *testing.T) {
	cases := map[string]agent.Provider{
		"claude":       agent.ProviderClaude,
		"claude-code":  agent.ProviderClaude,
		"ClaudeAgent":  agent.ProviderClaude,
		"codex":        agent.ProviderCodex,
		"antigravity":  agent.ProviderAntigravity,
		"agy":          agent.ProviderAntigravity,
		"opencode":     agent.ProviderOpenCode,
		"pi":           agent.ProviderPi,
		"cursor-agent": agent.ProviderCursor,
		"unknown-xyz":  "",
	}
	for in, want := range cases {
		if got := NormalizeProvider(in); got != want {
			t.Errorf("NormalizeProvider(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPullMissingSourcesReturnsUndetected(t *testing.T) {
	dir := t.TempDir()
	snap := PullAll(context.Background(), Options{
		OrcaDataDir: filepath.Join(dir, "no-orca"),
		T3CodeHome:  filepath.Join(dir, "no-t3"),
	})
	if len(snap.Sources) != 2 {
		t.Fatalf("expected 2 source statuses, got %d", len(snap.Sources))
	}
	for _, s := range snap.Sources {
		if s.Detected {
			t.Errorf("expected %s undetected, got detected at %q", s.Source, s.Path)
		}
		if s.Err != "" {
			t.Errorf("expected no error for missing %s, got %q", s.Source, s.Err)
		}
	}
	if len(snap.Repos) != 0 || len(snap.Threads) != 0 {
		t.Fatalf("expected empty snapshot, got repos=%d threads=%d", len(snap.Repos), len(snap.Threads))
	}
}

func TestPullT3CodeV2AndWAL(t *testing.T) {
	dir := t.TempDir()
	repoA := filepath.Join(dir, "alpha")
	wtA := filepath.Join(dir, "alpha-wt")
	dbPath := filepath.Join(dir, "t3home", "userdata", "statev2.sqlite")

	threadPayloadWT, _ := json.Marshal(map[string]any{
		"branch":       "feat/sync",
		"worktreePath": wtA,
		"pinnedAt":     "2026-12-10T10:00:00Z",
		"modelSelection": map[string]any{
			"model": "gpt-5.4",
			"options": map[string]any{
				"reasoningEffort": "high",
			},
		},
	})
	threadPayloadMain, _ := json.Marshal(map[string]any{
		"branch": "main",
	})
	ptPayload, _ := json.Marshal(map[string]any{
		"driver": "codex",
		"nativeThreadRef": map[string]any{
			"driver":   "codex",
			"nativeId": "codex-native-99",
		},
	})
	userMsgPayload, _ := json.Marshal(map[string]any{"text": "Fix the build error"})
	asstMsgPayload, _ := json.Marshal(map[string]any{"text": "Updated the import path."})
	reasonPayload, _ := json.Marshal(map[string]any{"text": "Checking go.mod dependencies"})
	cmdPayload, _ := json.Marshal(map[string]any{
		"id":       "ti-cmd",
		"title":    "go test ./...",
		"input":    map[string]any{"command": "go test ./..."},
		"output":   map[string]any{"stdout": "PASS"},
		"exitCode": 0,
	})
	filePayload, _ := json.Marshal(map[string]any{
		"id":       "ti-file",
		"fileName": "main.go",
		"diffStr":  "+fmt.Println()",
	})

	createSyntheticDB(t, dbPath, true,
		`CREATE TABLE projection_projects (
			project_id TEXT PRIMARY KEY,
			title TEXT NOT NULL,
			workspace_root TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			deleted_at TEXT,
			archived_at TEXT
		);`,
		`CREATE TABLE orchestration_v2_projection_threads (
			thread_id TEXT PRIMARY KEY,
			project_id TEXT NOT NULL,
			title TEXT NOT NULL,
			default_provider TEXT NOT NULL,
			active_provider_thread_id TEXT,
			updated_at TEXT NOT NULL,
			archived_at TEXT,
			deleted_at TEXT,
			payload_json TEXT NOT NULL
		);`,
		`CREATE TABLE orchestration_v2_projection_provider_threads (
			provider_thread_id TEXT PRIMARY KEY,
			thread_id TEXT,
			provider TEXT NOT NULL,
			provider_session_id TEXT,
			updated_at TEXT NOT NULL,
			payload_json TEXT NOT NULL
		);`,
		`CREATE TABLE orchestration_v2_projection_provider_sessions (
			provider_session_id TEXT PRIMARY KEY,
			model TEXT
		);`,
		`CREATE TABLE orchestration_v2_projection_messages (
			message_id TEXT PRIMARY KEY,
			thread_id TEXT NOT NULL,
			run_id TEXT,
			role TEXT NOT NULL,
			created_at TEXT NOT NULL,
			payload_json TEXT NOT NULL
		);`,
		`CREATE TABLE orchestration_v2_projection_turn_items (
			turn_item_id TEXT PRIMARY KEY,
			thread_id TEXT NOT NULL,
			run_id TEXT,
			ordinal INTEGER NOT NULL,
			type TEXT NOT NULL,
			status TEXT NOT NULL,
			payload_json TEXT NOT NULL
		);`,
		`INSERT INTO projection_projects VALUES
			('proj-1', 'Alpha', `+sqlite3.Quote(repoA)+`, '2026-12-10T10:00:00Z', NULL, NULL),
			('proj-del', 'Deleted', '/tmp/del', '2026-12-10T10:00:00Z', '2026-12-11T00:00:00Z', NULL),
			('proj-arch', 'Archived', '/tmp/arch', '2026-12-10T10:00:00Z', NULL, '2026-12-11T00:00:00Z');`,
		`INSERT INTO orchestration_v2_projection_provider_sessions VALUES ('ps-1', 'gpt-5.4');`,
		`INSERT INTO orchestration_v2_projection_provider_threads VALUES
			('pt-1', 'th-wt', 'codex', 'ps-1', '2026-12-10T10:05:00Z', `+sqlite3.Quote(string(ptPayload))+`);`,
		`INSERT INTO orchestration_v2_projection_threads VALUES
			('th-wt', 'proj-1', 'Fix sync', 'codex', 'pt-1', '2026-12-10T10:06:00Z', NULL, NULL, `+sqlite3.Quote(string(threadPayloadWT))+`),
			('th-main', 'proj-1', 'Main chat', 'claude', NULL, '2026-12-10T09:00:00Z', NULL, NULL, `+sqlite3.Quote(string(threadPayloadMain))+`),
			('th-arch', 'proj-1', 'Old archived', 'codex', NULL, '2026-12-09T09:00:00Z', '2026-12-09T12:00:00Z', NULL, `+sqlite3.Quote(string(threadPayloadMain))+`),
			('th-del', 'proj-1', 'Removed', 'codex', NULL, '2026-12-09T09:00:00Z', NULL, '2026-12-09T12:00:00Z', `+sqlite3.Quote(string(threadPayloadMain))+`);`,
		`INSERT INTO orchestration_v2_projection_messages VALUES
			('m-1', 'th-wt', 'run-1', 'user', '2026-12-10T10:01:00Z', `+sqlite3.Quote(string(userMsgPayload))+`),
			('m-2', 'th-wt', 'run-1', 'assistant', '2026-12-10T10:02:00Z', `+sqlite3.Quote(string(asstMsgPayload))+`);`,
		`INSERT INTO orchestration_v2_projection_turn_items VALUES
			('ti-r', 'th-wt', 'run-1', 1, 'reasoning', 'completed', `+sqlite3.Quote(string(reasonPayload))+`),
			('ti-c', 'th-wt', 'run-1', 2, 'command_execution', 'completed', `+sqlite3.Quote(string(cmdPayload))+`),
			('ti-f', 'th-wt', 'run-1', 3, 'file_change', 'completed', `+sqlite3.Quote(string(filePayload))+`);`,
	)

	opts := Options{T3CodeHome: filepath.Join(dir, "t3home")}
	snap := PullT3Code(context.Background(), opts)
	if len(snap.Sources) != 1 || !snap.Sources[0].Detected || snap.Sources[0].Err != "" {
		t.Fatalf("unexpected source status: %+v", snap.Sources)
	}
	if len(snap.Repos) != 1 || snap.Repos[0].Name != "Alpha" || snap.Repos[0].Path != repoA {
		t.Fatalf("unexpected repos: %+v", snap.Repos)
	}
	if len(snap.Threads) != 2 {
		t.Fatalf("expected 2 non-archived threads, got %d: %+v", len(snap.Threads), snap.Threads)
	}

	wt := snap.Threads[0]
	if wt.ExternalID != "th-wt" || wt.IsMainRepo || wt.WorktreePath != wtA || wt.Branch != "feat/sync" {
		t.Fatalf("unexpected worktree thread: %+v", wt)
	}
	if wt.Provider != agent.ProviderCodex || wt.ModelID != "gpt-5.4" || wt.Effort != "high" {
		t.Fatalf("unexpected model/provider: %+v", wt)
	}
	if wt.NativeSessionID != "codex-native-99" || !wt.Pinned {
		t.Fatalf("expected native session ID and pinned flag, got %+v", wt)
	}
	if len(wt.Messages) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(wt.Messages))
	}
	if !wt.Messages[0].IsUser || wt.Messages[0].Text != "Fix the build error" {
		t.Fatalf("unexpected user message: %+v", wt.Messages[0])
	}
	asst := wt.Messages[1]
	if asst.IsUser || asst.Text != "Updated the import path." {
		t.Fatalf("unexpected assistant message: %+v", asst)
	}
	if len(asst.ReasoningSteps) != 1 || asst.ReasoningSteps[0] != "Checking go.mod dependencies" {
		t.Fatalf("unexpected reasoning steps: %+v", asst.ReasoningSteps)
	}
	if len(asst.Tools) != 2 || asst.Tools[0].Kind != "command" || asst.Tools[1].Kind != "edit" {
		t.Fatalf("unexpected tools: %+v", asst.Tools)
	}

	mainTh := snap.Threads[1]
	if !mainTh.IsMainRepo || mainTh.WorktreePath != repoA || mainTh.Provider != agent.ProviderClaude {
		t.Fatalf("unexpected main thread: %+v", mainTh)
	}

	// Verify IncludeArchived picks up archived project & thread.
	opts.IncludeArchived = true
	snapArch := PullT3Code(context.Background(), opts)
	if len(snapArch.Repos) != 2 || len(snapArch.Threads) != 3 {
		t.Fatalf("expected 2 repos and 3 threads with IncludeArchived, got repos=%d threads=%d", len(snapArch.Repos), len(snapArch.Threads))
	}
}

func TestPullT3CodeV1Fallback(t *testing.T) {
	dir := t.TempDir()
	repoPath := filepath.Join(dir, "legacy")
	dbPath := filepath.Join(dir, "t3", "userdata", "state.sqlite")

	createSyntheticDB(t, dbPath, false,
		`CREATE TABLE projection_projects (
			project_id TEXT PRIMARY KEY,
			title TEXT NOT NULL,
			workspace_root TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			deleted_at TEXT
		);`,
		`CREATE TABLE projection_threads (
			thread_id TEXT PRIMARY KEY,
			project_id TEXT NOT NULL,
			title TEXT NOT NULL,
			branch TEXT,
			worktree_path TEXT,
			updated_at TEXT NOT NULL,
			deleted_at TEXT
		);`,
		`CREATE TABLE projection_thread_sessions (
			thread_id TEXT PRIMARY KEY,
			provider_name TEXT,
			provider_session_id TEXT,
			provider_thread_id TEXT
		);`,
		`CREATE TABLE projection_thread_messages (
			message_id TEXT PRIMARY KEY,
			thread_id TEXT NOT NULL,
			role TEXT NOT NULL,
			text TEXT NOT NULL,
			created_at TEXT NOT NULL
		);`,
		`INSERT INTO projection_projects VALUES ('p1', 'Legacy', `+sqlite3.Quote(repoPath)+`, '2026-10-01T00:00:00Z', NULL);`,
		`INSERT INTO projection_threads VALUES ('t1', 'p1', 'Old Task', 'main', NULL, '2026-10-01T01:00:00Z', NULL);`,
		`INSERT INTO projection_thread_sessions VALUES ('t1', 'claude', 'claude-sess-7', '');`,
		`INSERT INTO projection_thread_messages VALUES
			('m1', 't1', 'user', 'Hello', '2026-10-01T01:00:00Z'),
			('m2', 't1', 'assistant', 'Hi there', '2026-10-01T01:00:05Z');`,
	)

	snap := PullT3Code(context.Background(), Options{T3CodeHome: filepath.Join(dir, "t3")})
	if len(snap.Repos) != 1 || len(snap.Threads) != 1 {
		t.Fatalf("expected 1 repo and 1 thread from V1 fallback, got repos=%d threads=%d", len(snap.Repos), len(snap.Threads))
	}
	th := snap.Threads[0]
	if th.Provider != agent.ProviderClaude || th.NativeSessionID != "claude-sess-7" || !th.IsMainRepo || len(th.Messages) != 2 {
		t.Fatalf("unexpected V1 thread: %+v", th)
	}
}

func TestPullOrcaProfileAndSessions(t *testing.T) {
	dir := t.TempDir()
	orcaDir := filepath.Join(dir, "Orca")
	repoPath := filepath.Join(dir, "workspace", "app")
	wtPath := filepath.Join(dir, "workspace", "app-wt")
	folderPath := filepath.Join(dir, "notes")

	profileDB := filepath.Join(orcaDir, "profiles", "local-default", "profile-state.db")
	sessionDB := filepath.Join(orcaDir, "agent-session-domain.db")

	reposJSON, _ := json.Marshal([]map[string]any{
		{"id": "repo-1", "path": repoPath, "displayName": "MyApp", "kind": "git", "addedAt": 1765000000000},
	})
	foldersJSON, _ := json.Marshal([]map[string]any{
		{"id": "fld-1", "name": "Notes", "folderPath": folderPath, "isArchived": false, "updatedAt": 1765000001000},
		{"id": "fld-arch", "name": "OldNotes", "folderPath": filepath.Join(dir, "old-notes"), "isArchived": true, "updatedAt": 1765000001000},
	})
	wtPartJSON, _ := json.Marshal(map[string]any{
		"displayName":    "Feature Branch",
		"lastActivityAt": 1765000005000,
	})
	extraWTPath := filepath.Join(dir, "workspace", "app-wt-extra")
	extraWTPartJSON, _ := json.Marshal(map[string]any{
		"displayName":    "Terminal Only Task",
		"lastActivityAt": 1765000002000,
	})

	createSyntheticDB(t, profileDB, false,
		`CREATE TABLE profile_state_documents (
			domain TEXT PRIMARY KEY NOT NULL,
			payload TEXT NOT NULL,
			updated_at INTEGER NOT NULL
		);`,
		`CREATE TABLE profile_state_document_parts (
			domain TEXT NOT NULL,
			part_key TEXT NOT NULL,
			ordinal INTEGER NOT NULL,
			payload TEXT NOT NULL,
			PRIMARY KEY (domain, part_key)
		);`,
		`INSERT INTO profile_state_documents VALUES
			('repos', `+sqlite3.Quote(string(reposJSON))+`, 1765000000000),
			('folderWorkspaces', `+sqlite3.Quote(string(foldersJSON))+`, 1765000001000);`,
		`INSERT INTO profile_state_document_parts VALUES
			('worktreeMeta', `+sqlite3.Quote("repo-1::"+wtPath)+`, 0, `+sqlite3.Quote(string(wtPartJSON))+`),
			('worktreeMeta', `+sqlite3.Quote("repo-1::"+extraWTPath)+`, 1, `+sqlite3.Quote(string(extraWTPartJSON))+`);`,
	)

	recWT, _ := json.Marshal(map[string]any{
		"sessionId":        "orca-sess-1",
		"provider":         "opencode",
		"conversationName": "",
		"location": map[string]any{
			"workspaceId":   "repo-1::" + wtPath,
			"workspaceKind": "git-worktree",
		},
		"options": map[string]any{
			"model":  "claude-sonnet-4-6",
			"effort": "medium",
		},
		"providerHandleChain": []map[string]any{
			{"handle": map[string]any{"sessionId": "oc-native-42"}},
		},
		"updatedAt": 1765000010000,
	})
	recFolder, _ := json.Marshal(map[string]any{
		"sessionId":        "orca-sess-2",
		"provider":         "antigravity",
		"conversationName": "Brainstorm",
		"location": map[string]any{
			"workspaceId":   "folder:fld-1",
			"workspaceKind": "folder",
		},
		"providerHandleChain": []map[string]any{
			{"handle": map[string]any{"nativeId": "agy-conv-88"}},
		},
		"updatedAt": 1765000008000,
	})

	msgUser, _ := json.Marshal(map[string]any{
		"observedAt": 1765000009000,
		"body": map[string]any{
			"kind": "message",
			"role": "user",
			"blocks": []map[string]any{
				{"type": "text", "text": "Run tests"},
			},
		},
	})
	msgReason, _ := json.Marshal(map[string]any{
		"observedAt": 1765000009100,
		"body": map[string]any{
			"kind": "message",
			"role": "reasoning",
			"blocks": []map[string]any{
				{"type": "text", "text": "Inspecting test suite"},
			},
		},
	})
	toolCall, _ := json.Marshal(map[string]any{
		"observedAt": 1765000009200,
		"body": map[string]any{
			"kind":     "tool-call",
			"callId":   "call-1",
			"name":     "bash",
			"input":    map[string]any{"command": "go test ./..."},
			"state":    "completed",
			"exitCode": 0,
			"output":   "ok",
		},
	})
	msgAsst, _ := json.Marshal(map[string]any{
		"observedAt": 1765000009300,
		"body": map[string]any{
			"kind": "message",
			"role": "assistant",
			"blocks": []map[string]any{
				{"type": "text", "text": "All tests pass."},
			},
		},
	})
	oldEpochMsg, _ := json.Marshal(map[string]any{
		"observedAt": 1764000000000,
		"body": map[string]any{
			"kind":   "message",
			"role":   "user",
			"blocks": []map[string]any{{"type": "text", "text": "Stale epoch message"}},
		},
	})

	createSyntheticDB(t, sessionDB, true,
		`CREATE TABLE agent_session_records (
			session_id TEXT PRIMARY KEY,
			record_json TEXT NOT NULL
		);`,
		`CREATE TABLE journal_chat_state (
			session_id TEXT PRIMARY KEY,
			epoch TEXT
		);`,
		`CREATE TABLE journal_items (
			session_id TEXT NOT NULL,
			epoch TEXT NOT NULL,
			item_id TEXT NOT NULL,
			ordinal INTEGER NOT NULL,
			sequence INTEGER NOT NULL,
			sequence_index INTEGER NOT NULL,
			hidden INTEGER NOT NULL DEFAULT 0,
			subagent_row INTEGER NOT NULL DEFAULT 0,
			kind TEXT,
			message_role TEXT,
			payload_json TEXT NOT NULL,
			PRIMARY KEY (session_id, epoch, item_id)
		);`,
		`INSERT INTO agent_session_records VALUES
			('orca-sess-1', `+sqlite3.Quote(string(recWT))+`),
			('orca-sess-2', `+sqlite3.Quote(string(recFolder))+`);`,
		`INSERT INTO journal_chat_state VALUES ('orca-sess-1', 'ep-2');`,
		`INSERT INTO journal_items VALUES
			('orca-sess-1', 'ep-1', 'i-old', 0, 1, 0, 0, 0, 'message', 'user', `+sqlite3.Quote(string(oldEpochMsg))+`),
			('orca-sess-1', 'ep-2', 'i-1', 1, 1, 0, 0, 0, 'message', 'user', `+sqlite3.Quote(string(msgUser))+`),
			('orca-sess-1', 'ep-2', 'i-2', 2, 2, 0, 0, 0, 'message', 'reasoning', `+sqlite3.Quote(string(msgReason))+`),
			('orca-sess-1', 'ep-2', 'i-3', 3, 3, 0, 0, 0, 'tool-call', NULL, `+sqlite3.Quote(string(toolCall))+`),
			('orca-sess-1', 'ep-2', 'i-4', 4, 4, 0, 0, 0, 'message', 'assistant', `+sqlite3.Quote(string(msgAsst))+`),
			('orca-sess-1', 'ep-2', 'i-hidden', 5, 5, 0, 1, 0, 'message', 'user', `+sqlite3.Quote(string(oldEpochMsg))+`);`,
	)

	filtered := PullOrca(context.Background(), Options{OrcaDataDir: orcaDir, SkipOrcaFolders: true})
	if len(filtered.Repos) != 1 || len(filtered.Threads) != 2 || filtered.Threads[0].ExternalID != "orca-sess-1" || filtered.Threads[1].WorktreePath != extraWTPath {
		t.Fatalf("filtered repos=%d threads=%d", len(filtered.Repos), len(filtered.Threads))
	}
	snap := PullOrca(context.Background(), Options{OrcaDataDir: orcaDir})
	if len(snap.Sources) != 1 || !snap.Sources[0].Detected || snap.Sources[0].Err != "" {
		t.Fatalf("unexpected orca status: %+v", snap.Sources)
	}
	if len(snap.Repos) != 2 {
		t.Fatalf("expected 2 non-archived repos (1 git + 1 folder), got %d: %+v", len(snap.Repos), snap.Repos)
	}
	if len(snap.Threads) != 3 {
		t.Fatalf("expected 3 threads (2 structured sessions + 1 sessionless worktree), got %d: %+v", len(snap.Threads), snap.Threads)
	}

	th1 := snap.Threads[0]
	if th1.ExternalID != "orca-sess-1" || th1.Title != "Feature Branch" || th1.IsMainRepo || th1.WorktreePath != wtPath {
		t.Fatalf("unexpected orca worktree session: %+v", th1)
	}
	if th1.Provider != agent.ProviderOpenCode || th1.NativeSessionID != "oc-native-42" || th1.ModelID != "claude-sonnet-4-6" {
		t.Fatalf("unexpected provider/session metadata: %+v", th1)
	}
	if len(th1.Messages) != 2 {
		t.Fatalf("expected 2 active-epoch non-hidden messages, got %d: %+v", len(th1.Messages), th1.Messages)
	}
	if !th1.Messages[0].IsUser || th1.Messages[0].Text != "Run tests" {
		t.Fatalf("unexpected user msg: %+v", th1.Messages[0])
	}
	asst := th1.Messages[1]
	if asst.IsUser || asst.Text != "All tests pass." || len(asst.ReasoningSteps) != 1 || len(asst.Tools) != 1 {
		t.Fatalf("unexpected assistant msg: %+v", asst)
	}
	if asst.Tools[0].Kind != "command" || asst.Tools[0].Command != "go test ./..." {
		t.Fatalf("unexpected tool item: %+v", asst.Tools[0])
	}

	th2 := snap.Threads[1]
	if th2.ExternalID != "orca-sess-2" || th2.Title != "Brainstorm" || !th2.IsMainRepo || th2.WorktreePath != folderPath || th2.NativeSessionID != "agy-conv-88" {
		t.Fatalf("unexpected orca folder session: %+v", th2)
	}
	th3 := snap.Threads[2]
	if th3.ExternalID != "wt:repo-1::"+extraWTPath || th3.Title != "Terminal Only Task" || th3.IsMainRepo || th3.WorktreePath != extraWTPath {
		t.Fatalf("unexpected sessionless orca worktree: %+v", th3)
	}
}

func TestReadGitBranchRegularAndWorktree(t *testing.T) {
	dir := t.TempDir()
	mainRepo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(filepath.Join(mainRepo, ".git", "worktrees", "wt1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mainRepo, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := readGitBranch(mainRepo); got != "main" {
		t.Fatalf("regular repo branch = %q, want main", got)
	}

	wtDir := filepath.Join(dir, "wt1")
	if err := os.MkdirAll(wtDir, 0o755); err != nil {
		t.Fatal(err)
	}
	wtGitDir := filepath.Join(mainRepo, ".git", "worktrees", "wt1")
	if err := os.WriteFile(filepath.Join(wtDir, ".git"), []byte("gitdir: "+wtGitDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtGitDir, "HEAD"), []byte("ref: refs/heads/feat/orca-sync\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := readGitBranch(wtDir); got != "feat/orca-sync" {
		t.Fatalf("linked worktree branch = %q, want feat/orca-sync", got)
	}
}
