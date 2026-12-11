package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var ErrSessionListUnsupported = errors.New("ACP session history listing is unavailable")

type HistorySession struct {
	ID        string `json:"sessionId"`
	Cwd       string `json:"cwd"`
	Title     string `json:"title"`
	UpdatedAt string `json:"updatedAt"`
}

type HistoryPage struct {
	Sessions   []HistorySession `json:"sessions"`
	NextCursor string           `json:"nextCursor"`
}

type HistoryMessage struct {
	IsUser bool
	Text   string
}

// SessionHistory is the optional history API for local ACP agents.
type SessionHistory interface {
	ListSessions(ctx context.Context, provider Provider, binPath, cwd, cursor string) (HistoryPage, error)
	LoadSession(ctx context.Context, provider Provider, binPath, cwd, sessionID string) ([]HistoryMessage, error)
}

func openACPHistory(ctx context.Context, provider Provider, binPath, cwd string) (*acpPersistentWorker, acpInitialization, error) {
	if !supportsACPCLISessions(provider) || !filepath.IsAbs(cwd) {
		return nil, acpInitialization{}, fmt.Errorf("ACP history requires a supported CLI and an absolute workspace path")
	}
	cfg := acpCLIConfig(RunRequest{Provider: provider})
	bin, args, err := acpCLICommand(provider, binPath, cfg.Args)
	if err != nil {
		return nil, acpInitialization{}, err
	}
	cfg.Args = args
	worker, err := spawnACPPersistentWorker(bin, cfg, RunRequest{WorktreePath: cwd}, "")
	if err != nil {
		return nil, acpInitialization{}, err
	}
	init, err := worker.initialize(ctx)
	if err != nil {
		worker.close()
		return nil, init, err
	}
	return worker, init, nil
}

func (r *ExecRunner) ListSessions(ctx context.Context, provider Provider, binPath, cwd, cursor string) (HistoryPage, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	worker, init, err := openACPHistory(ctx, provider, binPath, cwd)
	if err != nil {
		return HistoryPage{}, err
	}
	defer worker.close()
	if init.AgentCapabilities.SessionCapabilities.List == nil {
		return HistoryPage{}, ErrSessionListUnsupported
	}
	params := map[string]any{"cwd": cwd}
	if cursor != "" {
		params["cursor"] = cursor
	}
	var page HistoryPage
	err = callACPSetup(ctx, worker.callRPC, "session/list", params, &page)
	return page, err
}

func (r *ExecRunner) LoadSession(ctx context.Context, provider Provider, binPath, cwd, sessionID string) ([]HistoryMessage, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, errors.New("missing ACP session ID")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	worker, init, err := openACPHistory(ctx, provider, binPath, cwd)
	if err != nil {
		return nil, err
	}
	defer worker.close()
	if !init.AgentCapabilities.LoadSession {
		return nil, errors.New("ACP session history replay is unavailable")
	}

	var mu sync.Mutex
	replaying := true
	var messages []HistoryMessage
	var lastID string
	worker.sink.reset(func(raw json.RawMessage) {
		var env acpUpdateEnvelope
		var update acpUpdate
		if json.Unmarshal(raw, &env) != nil || env.SessionID != sessionID || json.Unmarshal(env.Update, &update) != nil {
			return
		}
		isUser := update.SessionUpdate == "user_message_chunk"
		if !isUser && update.SessionUpdate != "agent_message_chunk" {
			return
		}
		text := extractACPTextContent(update.Content, update.Text)
		if text == "" {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if !replaying {
			return
		}
		last := len(messages) - 1
		if last >= 0 && messages[last].IsUser == isUser && lastID == update.MessageID {
			messages[last].Text += text
		} else {
			messages = append(messages, HistoryMessage{IsUser: isUser, Text: text})
		}
		lastID = update.MessageID
	}, nil, nil, nil)
	defer worker.sink.clear()

	var session acpSessionResult
	err = callACPSetup(ctx, worker.callRPC, "session/load", map[string]any{
		"sessionId": sessionID, "cwd": cwd, "mcpServers": []any{},
	}, &session)
	// The load reply closes the replay window. Bootstrap notifications can follow it.
	mu.Lock()
	replaying = false
	mu.Unlock()
	if err != nil {
		return nil, err
	}
	if session.SessionID != "" && session.SessionID != sessionID {
		return nil, errors.New("ACP returned a different session while loading history")
	}
	return messages, nil
}
