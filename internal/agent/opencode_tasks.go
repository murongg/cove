package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	sqlite3 "github.com/ncruces/go-sqlite3"
)

// OpenCode reports end_turn before background jobs and automations
// wake the session. ACP has no second prompt response for those executions.
type openCodeTasks struct {
	ctx     context.Context
	api     func(context.Context, string, string, any) error
	current taskList
	dbPath  string
	ptyRoot string
	mu      sync.Mutex
	jobs    []BackgroundTask
	timers  bool
	ready   atomic.Bool
	prompts chan []map[string]any

	started int64
	seq     int64
	idleID  string
	settled map[string]bool
	runs    map[string]int64
}

func (m *openCodeTasks) observe(u acpUpdate, label string) {
	if u.Status != "completed" || len(u.RawOutput) == 0 {
		return
	}
	var result struct {
		Metadata struct {
			ShellID, SessionID, Status string
			ToolCalls                  []struct {
				Tool, Status string
			}
		}
	}
	if json.Unmarshal(u.RawOutput, &result) != nil {
		return
	}
	meta := result.Metadata
	m.mu.Lock()
	defer m.mu.Unlock()
	if id := firstNonEmpty(meta.ShellID, meta.SessionID); id != "" && meta.Status == "running" {
		m.jobs = uniqueTasks(append(m.jobs, BackgroundTask{ID: id, ToolID: u.ToolCallID, Label: label}))
	}
	for _, call := range meta.ToolCalls {
		if strings.HasPrefix(call.Tool, "automation.") && call.Status == "completed" {
			m.timers = true
		}
	}
}

type openCodeSchedule struct {
	ID, Name, SessionID, Status, LastOutcome, LastOutput string
	RunCount                                             int64
	Time                                                 struct{ Created int64 }
	Trigger                                              struct{ Type string }
	Action                                               struct {
		Type string
		To   struct{ Session string }
	}
	LastMessageID string
}

func (m *openCodeTasks) schedules(db *sqlite3.Conn, sid string) ([]openCodeSchedule, error) {
	if db == nil {
		var result struct{ Data []openCodeSchedule }
		err := m.api(m.ctx, "get", "/api/experimental/automation?sessionID="+url.QueryEscape(sid), &result)
		return result.Data, err
	}
	stmt, _, err := db.Prepare(`SELECT id,name,status,last_outcome,time_created,run_count,last_output,last_message_id,
		json_extract(trigger,'$.type'),json_extract(action,'$.type'),json_extract(action,'$.to.session')
		FROM automation WHERE session_id=? AND (status='active' OR time_updated>=?) ORDER BY time_created,id`)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()
	if err := stmt.BindText(1, sid); err != nil {
		return nil, err
	}
	if err := stmt.BindInt64(2, m.started); err != nil {
		return nil, err
	}
	var rows []openCodeSchedule
	for stmt.Step() {
		r := openCodeSchedule{
			ID: stmt.ColumnText(0), Name: stmt.ColumnText(1), SessionID: sid,
			Status: stmt.ColumnText(2), LastOutcome: stmt.ColumnText(3), RunCount: stmt.ColumnInt64(5),
			LastOutput: stmt.ColumnText(6), LastMessageID: stmt.ColumnText(7),
		}
		r.Time.Created, r.Trigger.Type = stmt.ColumnInt64(4), stmt.ColumnText(8)
		r.Action.Type, r.Action.To.Session = stmt.ColumnText(9), stmt.ColumnText(10)
		rows = append(rows, r)
	}
	return rows, stmt.Err()
}

func (m *openCodeTasks) snapshot(db *sqlite3.Conn, sid string, emit func(Event)) ([]BackgroundTask, error) {
	m.mu.Lock()
	tasks, timers := slices.Clone(m.jobs), m.timers
	m.mu.Unlock()
	if !timers {
		return tasks, nil
	}
	rows, err := m.schedules(db, sid)
	if err != nil {
		return nil, err
	}
	if m.runs == nil {
		m.runs = map[string]int64{}
	}
	var failure error
	for _, r := range rows {
		if m.settled[r.ID] || r.SessionID != sid || (r.Action.Type == "prompt" && r.Action.To.Session != sid) {
			continue
		}
		previous, seen := m.runs[r.ID]
		if !seen && r.Time.Created < m.started {
			// Reattach to future firings without replaying the previous conversation.
			if r.Status != "active" {
				continue
			}
			previous = r.RunCount
			m.runs[r.ID] = previous
		}
		task := BackgroundTask{ID: r.ID, Label: r.Name, Timer: r.Trigger.Type, Trigger: r.Trigger.Type, Run: r.RunCount}
		if task.Timer == "at" {
			task.Timer = "scheduled"
		}
		success := r.LastOutcome == "fired" || r.LastOutcome == "late"
		if r.Status == "done" && !success {
			m.settled[r.ID] = true
			if r.LastOutcome != "" {
				emit(Event{Kind: EventText, Text: "\n\n" + r.Name + ": " + r.LastOutcome})
				if r.LastOutcome != "expired" {
					failure = fmt.Errorf("OpenCode automation %s: %s", r.ID, r.LastOutcome)
				}
			}
			continue
		}
		// Code actions can send their result to another session. The API omits
		// last_message_id but includes the delivery target before any log output.
		delivery, _, _ := strings.Cut(r.LastOutput, "\n")
		if r.Action.Type == "prompt" || (r.Action.Type == "code" && delivery == "Prompted "+sid && (db == nil || r.LastMessageID == fmt.Sprintf("msg_%s_%d_send", r.ID, r.RunCount))) {
			if success && (r.RunCount > previous || (r.Status == "done" && !seen)) {
				task.Timer = "fired"
				if r.Status == "paused" || (r.Status == "done" && task.recurring()) {
					// A paused or ended schedule still owns its last pending reply.
					task.Timer = "draining"
				}
			} else if r.Status != "active" {
				continue
			}
		} else if r.LastOutcome != "" {
			if r.RunCount > previous {
				m.runs[r.ID] = r.RunCount
				emit(Event{Kind: EventText, Text: "\n\n" + r.Name + ": " + firstNonEmpty(r.LastOutput, r.LastOutcome)})
			}
			if r.Status == "done" {
				continue
			}
		}
		if r.Status != "paused" || task.Timer == "draining" {
			tasks = append(tasks, task)
		}
	}
	if len(tasks) == 0 {
		return nil, failure
	}
	return tasks, nil
}

// A synthetic notice means delivery, not completion. Consume only through an
// idle marker so an interrupted read cannot lose the pending reply. Shell wakes
// stream over ACP; timer-only wakes have to be read from the local transcript.
func (m *openCodeTasks) records(db *sqlite3.Conn, sid string) ([]openCodeRecord, error) {
	if db == nil {
		return m.apiRecords(sid)
	}
	stmt, _, err := db.Prepare(`SELECT m.seq,coalesce(p.type,m.type),
		CASE m.type WHEN 'synthetic' THEN coalesce(json_extract(m.data,'$.metadata.shellID'),json_extract(m.data,'$.metadata.childID'),json_extract(m.data,'$.metadata.automation.id'))
		WHEN 'idle' THEN json_extract(m.data,'$.outcome')
		WHEN 'assistant' THEN CASE WHEN p.type='text' THEN json_extract(p.data,'$.text')
			WHEN json_extract(p.data,'$.state.metadata.status')='running' THEN coalesce(json_extract(p.data,'$.state.metadata.shellID'),json_extract(p.data,'$.state.metadata.sessionID')) END END,
		CASE WHEN p.type='tool' THEN coalesce(json_extract(p.data,'$.state.input.command'),json_extract(p.data,'$.state.input.description')) END,
		json_extract(m.data,'$.metadata.automation.run')
		FROM session_message m LEFT JOIN session_part p ON m.type='assistant' AND p.session_id=m.session_id
		AND p.message_id=m.id AND p.type IN ('text','tool') AND NOT coalesce(json_extract(p.data,'$.synthetic'),0)
		AND coalesce(json_extract(p.data,'$.visibility'),'')!='model-only'
		WHERE m.session_id=?1 AND m.time_created>=?2 AND m.seq>?3
		AND m.seq<=(SELECT max(seq) FROM session_message WHERE session_id=?1 AND type='idle')
		ORDER BY m.seq,p.ordinal`)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()
	if err := stmt.BindText(1, sid); err != nil {
		return nil, err
	}
	if err := stmt.BindInt64(2, m.started); err != nil {
		return nil, err
	}
	if err := stmt.BindInt64(3, m.seq); err != nil {
		return nil, err
	}
	var rows []openCodeRecord
	for stmt.Step() {
		rows = append(rows, openCodeRecord{seq: stmt.ColumnInt64(0), kind: stmt.ColumnText(1), value: stmt.ColumnText(2), label: stmt.ColumnText(3), run: stmt.ColumnInt64(4)})
	}
	return rows, stmt.Err()
}

type openCodeRecord struct {
	seq, run               int64
	kind, value, label, id string
}

func (m *openCodeTasks) refresh(db *sqlite3.Conn, sid string, emit func(Event)) ([]BackgroundTask, error) {
	tasks, err := m.snapshot(db, sid, emit)
	if err != nil || len(tasks) == 0 {
		return nil, err
	}
	var notices []int
	var reply []string
	var replay, acted bool
	rows, err := m.records(db, sid)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		value := row.value
		switch row.kind {
		case "synthetic":
			for i, task := range tasks {
				if task.ID == value {
					notices = append(notices, i)
					if task.Trigger != "" {
						m.runs[value] = max(m.runs[value], row.run)
					}
					acted = false
					replay = m.seq > 0 && task.ToolID == ""
				}
			}
		case "user":
			// A later prompt can restart an abandoned session. Its reply is not
			// evidence that the scheduled instruction was ever executed.
			if replay && !acted {
				return nil, fmt.Errorf("OpenCode timer triggered without a response before the next prompt")
			}
			replay = false
		case "tool":
			acted = true
			// A timer can itself start a shell without an ACP tool notification.
			if replay && value != "" {
				task := BackgroundTask{ID: value, Label: row.label}
				m.mu.Lock()
				m.jobs = uniqueTasks(append(m.jobs, task))
				m.mu.Unlock()
				tasks = uniqueTasks(append(tasks, task))
			}
		case "text":
			if replay && strings.TrimSpace(value) != "" {
				acted = true
				reply = append(reply, value)
			}
		case "idle":
			m.seq, m.idleID = row.seq, row.id
			for _, i := range notices {
				task := &tasks[i]
				if task.Trigger == "" {
					// A later invocation can reuse a child session ID.
					m.mu.Lock()
					m.jobs = slices.DeleteFunc(m.jobs, func(job BackgroundTask) bool { return job.ID == task.ID })
					m.mu.Unlock()
					task.ID = ""
				} else if task.Timer == "draining" {
					task.ID = ""
				} else if task.Trigger == "at" {
					m.settled[task.ID] = true
				} else if m.runs[task.ID] >= task.Run {
					task.Timer = task.Trigger
				}
			}
			if len(reply) > 0 {
				emit(Event{Kind: EventText, Text: "\n\n" + strings.Join(reply, "\n\n")})
			}
			if len(notices) > 0 && (value != "succeeded" || (replay && !acted)) {
				if value == "succeeded" {
					value = "triggered without a response"
				}
				// A failed firing does not disable the next cron slot or event.
				if !slices.ContainsFunc(tasks, func(task BackgroundTask) bool { return task.recurring() }) {
					return nil, fmt.Errorf("OpenCode background execution: %s", value)
				}
				emit(Event{Kind: EventText, Text: "\n\n" + tasks[notices[0]].Label + ": " + value})
			}
			notices, reply, replay, acted = nil, nil, false, false
		}
	}
	return slices.DeleteFunc(tasks, func(t BackgroundTask) bool { return t.ID == "" || m.settled[t.ID] }), nil
}

func (m *openCodeTasks) wait(ctx context.Context, req RunRequest, sid string, worker *acpPersistentWorker, emit func(Event)) error {
	m.mu.Lock()
	active := len(m.jobs) > 0 || m.timers
	m.mu.Unlock()
	resume := req.SessionID == sid && sid != "" && !req.ForkSession
	if !active && !resume {
		return nil
	}
	var db *sqlite3.Conn
	if req.wsl == nil {
		home, _ := os.UserHomeDir()
		home = firstNonEmpty(req.getenv("HOME"), home)
		state := firstNonEmpty(req.getenv("XDG_STATE_HOME"), filepath.Join(home, ".local", "state"))
		if filepath.IsAbs(state) {
			m.ptyRoot = filepath.Join(state, "opencode", "pty")
		}
		path := openCodeDBPath(req.getenv, home)
		m.dbPath = path
		if !active && !regularSessionFile(path) {
			return nil
		}
		if path == "" {
			return fmt.Errorf("OpenCode background tasks require a local session database")
		}
		var err error
		db, err = sqlite3.OpenFlags(path, sqlite3.OPEN_READONLY)
		if err != nil {
			return err
		}
		defer db.Close()
		db.SetInterrupt(ctx)
		if err := db.BusyTimeout(time.Second); err != nil {
			return err
		}
		if !active && !hasSessionColumn(db, "automation", "run_count") {
			return nil
		}
	}
	if resume {
		m.mu.Lock()
		m.timers = true
		m.mu.Unlock()
	}
	m.settled = make(map[string]bool)
	defer m.ready.Store(false)
	interval := time.Second
	if req.wsl != nil {
		interval = 5 * time.Second
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	defer m.current.replace(nil)
	for {
		tasks, err := m.refresh(db, sid, emit)
		if err != nil {
			if !active && !m.current.active() {
				return nil
			}
			return err
		}
		for i, task := range tasks {
			if m.ptyRoot != "" && strings.HasPrefix(task.ID, "sh_") {
				previous := m.current.lookup(task.ID)
				tasks[i].ShellStop = previous.ShellStop || (previous.ID == "" && m.shellPipe(ctx, sid, task, false))
			}
		}
		if m.current.replace(tasks) {
			emit(Event{Kind: EventBackgroundTasks, Tasks: tasks})
		}
		if len(tasks) == 0 {
			return nil
		}
		if !m.ready.Swap(true) {
			emit(Event{Kind: EventTurnCompleted})
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-worker.stdoutEOF:
			return fmt.Errorf("OpenCode exited during background execution")
		case <-tick.C:
		case prompt := <-m.prompts:
			m.ready.Store(false)
			if acpRequiresReadOnlyMode(req.Provider, req.Mode) {
				session := *worker.session.Load()
				if err := configureACPSession(ctx, worker.callRPC, &session, worker.label, openCodeACPModeID(req), req); err != nil {
					return err
				}
			}
			resp, err := worker.callRPC(ctx, "session/prompt", map[string]any{"sessionId": sid, "prompt": prompt})
			if err != nil {
				return err
			}
			if resp.Error != nil {
				return fmt.Errorf("OpenCode follow-up: %s", resp.Error.Message)
			}
			var result acpPromptResult
			if err := json.Unmarshal(resp.Result, &result); err != nil {
				return err
			}
			if result.StopReason != "end_turn" {
				return fmt.Errorf("OpenCode follow-up: %s", result.StopReason)
			}
		}
	}
}
