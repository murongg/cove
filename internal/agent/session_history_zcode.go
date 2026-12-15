package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	sqlite3 "github.com/ncruces/go-sqlite3"
)

func zcodeSessionDB() string {
	home, _ := os.UserHomeDir()
	root := strings.TrimSpace(os.Getenv("ZCODE_HOME"))
	if base := strings.TrimSpace(os.Getenv("ZCODE_DATA_BASE_DIR")); base != "" {
		root = filepath.Join(base, ".zcode")
	} else if root == "" && home != "" {
		root = filepath.Join(home, ".zcode")
	}
	if root == "" {
		return ""
	}
	return filepath.Join(root, "cli", "db", "db.sqlite")
}

func listZCodeSessions(ctx context.Context) ([]LocalSession, error) {
	path := zcodeSessionDB()
	if !regularSessionFile(path) {
		return nil, nil
	}
	db, closeDB, err := openReadOnlySQLiteSnapshot(ctx, path)
	if err != nil {
		return nil, err
	}
	defer closeDB()
	stmt, _, err := db.Prepare(`
		SELECT id, title, directory, time_updated FROM session AS s
		WHERE COALESCE(parent_id,'')='' AND time_deleted IS NULL AND time_archived IS NULL
		AND EXISTS (SELECT 1 FROM message WHERE session_id=s.id)
		ORDER BY time_updated DESC, id`)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()
	var sessions []LocalSession
	for stmt.Step() {
		updated := time.UnixMilli(stmt.ColumnInt64(3))
		title := strings.TrimSpace(stmt.ColumnText(1))
		sessions = append(sessions, LocalSession{
			provider: ProviderZCode, path: path, named: title != "",
			ID: stmt.ColumnText(0), Dir: stmt.ColumnText(2), Updated: updated,
			Title: firstNonEmpty(title, updated.Format("2006-01-02")),
		})
	}
	return sessions, stmt.Err()
}

// The CLI stores internal context as separate user messages and as synthetic
// parts of real prompts. Neither belongs in the visible conversation.
func readZCodeTranscript(db *sqlite3.Conn, id string) (SessionTranscript, error) {
	stmt, _, err := db.Prepare(`
		SELECT m.id, json_extract(m.data,'$.role'), json_extract(m.data,'$.tokens'), p.data
		FROM message m JOIN part p ON p.message_id=m.id AND p.session_id=m.session_id
		JOIN session s ON s.id=m.session_id
		WHERE m.session_id=? AND s.time_deleted IS NULL AND s.time_archived IS NULL
		AND NOT COALESCE(json_extract(m.data,'$.synthetic'),0)
		AND COALESCE(json_extract(m.data,'$.visibility'),'') != 'model-only'
		ORDER BY m.sequence, p.sequence`)
	if err != nil {
		return SessionTranscript{}, err
	}
	defer stmt.Close()
	if err = stmt.BindText(1, id); err != nil {
		return SessionTranscript{}, err
	}
	var b transcriptBuilder
	var lastID string
	var usage UsageStats
	for stmt.Step() {
		var part struct {
			Type, Text, Tool, CallID, Visibility string
			Synthetic                            bool
			State                                struct {
				Status, Title string
				Input         json.RawMessage
			}
		}
		if json.Unmarshal(stmt.ColumnRawText(3), &part) != nil || part.Synthetic || part.Visibility == "model-only" {
			continue
		}
		mid := stmt.ColumnText(0)
		switch stmt.ColumnText(1) {
		case "user":
			if part.Type != "text" || strings.TrimSpace(part.Text) == "" {
				continue
			}
			if mid == lastID && len(b.turns) > 0 {
				b.turns[len(b.turns)-1].Text += "\n" + part.Text
			} else {
				b.addUser(part.Text)
				usage = UsageStats{}
			}
		case "assistant":
			// Tool steps can produce several messages per turn. Count each message once.
			if mid != lastID {
				var tokens struct {
					Input, Output, Reasoning, Total int
					Cache                           struct{ Read int }
				}
				if json.Unmarshal(stmt.ColumnRawText(2), &tokens) == nil {
					usage.InputTokens += tokens.Input
					usage.OutputTokens += tokens.Output
					usage.CachedTokens += tokens.Cache.Read
					usage.ThinkingTokens += tokens.Reasoning
					usage.TotalTokens += tokens.Total
				}
			}
			switch part.Type {
			case "text":
				b.appendAssistantText(part.Text, true)
			case "reasoning":
				b.appendThinking(part.Text)
			case "tool":
				sem := SemanticizeToolCall(part.Tool, part.State.Title, "", part.State.Input)
				b.addOrUpdateTool(SessionToolCall{
					ID: part.CallID, Kind: sem.Kind, Action: sem.Action, Target: sem.Target,
					Summary: sem.Summary, Label: sem.Label, Failed: part.State.Status == "error",
				})
			}
			b.setUsage(usage)
		}
		lastID = mid
	}
	return SessionTranscript{SessionID: id, Turns: b.build()}, stmt.Err()
}
