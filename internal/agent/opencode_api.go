package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os/exec"
	"slices"
	"strings"
	"time"

	"cove/internal/process"

	sqlite3 "github.com/ncruces/go-sqlite3"
)

// Let the same CLI select its service and credentials, including inside WSL.
func openCodeTaskAPI(req RunRequest, bin string) func(context.Context, string, string, any) error {
	return func(ctx context.Context, method, path string, out any) error {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		run := func(args ...string) ([]byte, error) {
			argv := append([]string{bin}, args...)
			dir := req.WorktreePath
			if req.wsl != nil {
				argv = req.wsl.cli.command(dir, bin, args...)
				dir = req.wsl.hostDir
			}
			cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
			cmd.Dir, cmd.Env, cmd.WaitDelay = dir, req.environ(), time.Second
			process.HideConsoleWindow(cmd)
			return cmd.Output()
		}
		// `api` auto-starts a stopped service, whose restart sweep can run
		// a still-live private ACP job a second time.
		status, err := run("service", "status")
		if err != nil || !strings.HasPrefix(strings.TrimSpace(string(status)), "http") {
			return fmt.Errorf("OpenCode background service is unavailable")
		}
		data, err := run("api", method, path)
		if err != nil {
			return fmt.Errorf("OpenCode API %s: %w", method, err)
		}
		return json.Unmarshal(data, out)
	}
}

func (m *openCodeTasks) stop(ctx context.Context, sid, id string, closeChild func(string) bool) bool {
	target := m.current.lookup(id)
	if id == sid || strings.ContainsAny(id, "./\\?#%") {
		return false
	}
	if strings.HasPrefix(id, "sh_") && target.ShellStop {
		return m.stopShell(ctx, sid, target)
	}
	if !target.CanStopOpenCode() {
		return false
	}
	if target.Timer != "" {
		var result struct{ Data openCodeSchedule }
		err := m.api(ctx, "post", "/api/experimental/automation/"+url.PathEscape(id)+"/pause", &result)
		return err == nil && result.Data.ID == id && result.Data.SessionID == sid && result.Data.Status == "paused"
	}
	return m.ownsChild(ctx, sid, id) && closeChild(id)
}

func (t BackgroundTask) recurring() bool {
	return t.Trigger == "cron" || t.Trigger == "every" || t.Trigger == "event"
}

func (t BackgroundTask) CanStopOpenCode() bool {
	if t.Timer != "" {
		return t.Timer != "draining" && (t.Timer != "fired" || t.recurring())
	}
	return strings.HasPrefix(t.ID, "ses_") || (strings.HasPrefix(t.ID, "sh_") && t.ShellStop && !t.ShellExited)
}

func (m *openCodeTasks) ownsChild(ctx context.Context, sid, id string) bool {
	// Only the parent can request an interrupt of this child. Projected tool
	// metadata alone is not authority to close an arbitrary session.
	if m.dbPath != "" {
		db, err := sqlite3.OpenFlags(m.dbPath, sqlite3.OPEN_READONLY)
		if err != nil {
			return false
		}
		defer db.Close()
		db.SetInterrupt(ctx)
		stmt, _, err := db.Prepare(`SELECT 1 FROM job WHERE session_id=?1 AND child_session_id=?2 AND id=?2 AND kind='subagent' AND status='running'`)
		if err != nil {
			return false
		}
		defer stmt.Close()
		return stmt.BindText(1, sid) == nil && stmt.BindText(2, id) == nil && stmt.Step()
	}
	var jobs struct {
		Data []struct{ ID, SessionID, ChildSessionID, Kind, Status string }
	}
	if m.api(ctx, "get", "/api/experimental/job?sessionID="+url.QueryEscape(sid), &jobs) != nil {
		return false
	}
	for _, job := range jobs.Data {
		if job.SessionID == sid && job.Kind == "subagent" && job.ChildSessionID == id && job.Status == "running" && job.ID == id {
			return true
		}
	}
	return false
}

type openCodeMessage struct {
	ID, Type, Outcome string
	Time              struct{ Created int64 }
	Metadata          struct {
		ShellID, ChildID string
		Automation       struct {
			ID  string
			Run int64
		}
	}
	Content []struct {
		Type, Text, Visibility string
		Synthetic              bool
		State                  struct {
			Input    struct{ Command, Description string }
			Metadata struct{ Status, ShellID, SessionID string }
		}
	}
}

// WSL owns the SQLite WAL and its locks. Page through the Linux service
// instead of opening a live database through a Windows network share.
func (m *openCodeTasks) apiRecords(sid string) ([]openCodeRecord, error) {
	var messages []openCodeMessage
	query := "order=desc"
pages:
	for {
		var page struct {
			Data   []openCodeMessage
			Cursor struct{ Next string }
		}
		path := "/api/session/" + url.PathEscape(sid) + "/message?limit=32&" + query
		if err := m.api(m.ctx, "get", path, &page); err != nil {
			return nil, err
		}
		for _, msg := range page.Data {
			if msg.ID == m.idleID || msg.Time.Created < m.started {
				break pages
			}
			if len(messages) > 0 || msg.Type == "idle" {
				messages = append(messages, msg)
			}
		}
		if page.Cursor.Next == "" || len(page.Data) == 0 {
			break
		}
		query = "cursor=" + url.QueryEscape(page.Cursor.Next)
	}
	slices.Reverse(messages)
	var rows []openCodeRecord
	for i, msg := range messages {
		r := openCodeRecord{kind: msg.Type, seq: m.seq + int64(i) + 1, id: msg.ID, value: msg.Outcome}
		switch msg.Type {
		case "synthetic":
			meta := msg.Metadata
			r.value, r.run = firstNonEmpty(meta.ShellID, meta.ChildID, meta.Automation.ID), meta.Automation.Run
		case "assistant":
			for _, p := range msg.Content {
				if p.Synthetic || p.Visibility == "model-only" || (p.Type != "text" && p.Type != "tool") {
					continue
				}
				part := openCodeRecord{kind: p.Type, value: p.Text}
				if meta := p.State.Metadata; p.Type == "tool" && meta.Status == "running" {
					part.value = firstNonEmpty(meta.ShellID, meta.SessionID)
					part.label = firstNonEmpty(p.State.Input.Command, p.State.Input.Description)
				}
				rows = append(rows, part)
			}
			continue
		}
		rows = append(rows, r)
	}
	return rows, nil
}
