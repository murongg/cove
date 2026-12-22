package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	sqlite3 "github.com/ncruces/go-sqlite3"
)

func hermesSchedules(ctx context.Context, session string) ([]Schedule, error) {
	path := localSessionDB(ProviderHermes)
	if path == "" {
		return nil, os.ErrNotExist
	}
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(path), "cron", "jobs.json"))
	if err != nil {
		return nil, err
	}
	var store struct {
		Jobs []struct {
			ID, Name, State string
			Enabled         bool
			Next            string `json:"next_run_at"`
			Rule            string `json:"schedule_display"`
			Schedule        struct{ Kind string }
		}
	}
	if err := json.Unmarshal(raw, &store); err != nil || len(store.Jobs) == 0 {
		return nil, err
	}
	db, err := sqlite3.OpenFlags(path, sqlite3.OPEN_READONLY)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	db.SetInterrupt(ctx)
	// jobs.json is profile-wide. Only a successful create call and its matching
	// result prove ownership; listing or editing another chat's job does not.
	stmt, _, err := db.Prepare(`SELECT json_extract(r.content, '$.job_id')
		FROM messages m, json_each(m.tool_calls) c
		JOIN messages r ON r.session_id=m.session_id AND r.tool_call_id=c.value->>'id'
		WHERE m.session_id=? AND m.active AND m.role='assistant' AND json_valid(m.tool_calls)
		AND c.value->>'$.function.name' IN ('cronjob','cronjob_manage')
		AND json_valid(c.value->>'$.function.arguments') AND json_extract(c.value->>'$.function.arguments', '$.action')='create'
		AND r.active AND r.role='tool' AND json_valid(r.content) AND r.content->>'success'=1`)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()
	if err := stmt.BindText(1, session); err != nil {
		return nil, err
	}
	owned := map[string]bool{}
	for stmt.Step() {
		owned[stmt.ColumnText(0)] = true
	}
	var jobs []Schedule
	for _, row := range store.Jobs {
		if !owned[row.ID] || !row.Enabled || row.State == "paused" || row.State == "completed" {
			continue
		}
		next, err := time.Parse(time.RFC3339, row.Next)
		if err == nil {
			jobs = append(jobs, Schedule{ID: row.ID, Name: row.Name, Next: next, Rule: row.Rule, Once: row.Schedule.Kind == "once"})
		}
	}
	return activeSchedules(jobs), stmt.Err()
}
