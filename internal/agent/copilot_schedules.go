package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func copilotSchedules(ctx context.Context, session string) ([]Schedule, error) {
	if !filepath.IsLocal(session) || session == "." || strings.ContainsAny(session, `/\:`) {
		return nil, os.ErrInvalid
	}
	root := os.Getenv("COPILOT_HOME")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		root = filepath.Join(home, ".copilot")
	}
	path := filepath.Join(root, "session-state", session, "events.jsonl")
	jobs := map[int64]Schedule{}
	var mismatch bool
	err := readJSONLLines(ctx, path, defaultAgentLineLimit, func(line []byte) {
		if !bytes.Contains(line, []byte(`"session.schedule_`)) && !bytes.Contains(line, []byte(`"session.start"`)) {
			return
		}
		var e struct {
			Type, AgentID string
			Timestamp     time.Time
			Data          struct {
				SessionID, Prompt, DisplayPrompt, Cron, TZ string
				ID                                         *int64
				At, IntervalMs, NextRunAt                  int64
				SelfPaced, Recurring                       bool
			}
		}
		if json.Unmarshal(line, &e) != nil || e.AgentID != "" {
			return
		}
		d := e.Data
		if e.Type == "session.start" && d.SessionID != session {
			mismatch = true
		}
		if d.ID == nil {
			return
		}
		id := *d.ID
		switch e.Type {
		case "session.schedule_cancelled":
			delete(jobs, id)
		case "session.schedule_rearmed":
			if job, ok := jobs[id]; ok && d.NextRunAt > 0 {
				job.Next = time.UnixMilli(d.NextRunAt)
				jobs[id] = job
			}
		case "session.schedule_created":
			j := Schedule{ID: strconv.FormatInt(id, 10), Name: truncateLine(firstNonEmpty(d.DisplayPrompt, d.Prompt), 120)}
			switch {
			case d.SelfPaced:
				// A dynamic loop is only armed once its next wakeup is recorded.
				j.Once = true
			case d.At > 0:
				j.Once, j.Next = true, time.UnixMilli(d.At)
			case d.Cron != "":
				j.Rule = strings.TrimSpace(d.Cron + " " + d.TZ)
			case d.IntervalMs > 0 && d.IntervalMs <= int64((1<<63-1)/time.Millisecond) && !e.Timestamp.IsZero():
				delay := time.Duration(d.IntervalMs) * time.Millisecond
				j.Once, j.Next = !d.Recurring, e.Timestamp.Add(delay)
				if d.Recurring {
					j.Interval = delay.String()
					if delay%time.Minute == 0 {
						j.Interval = strconv.FormatInt(d.IntervalMs/60000, 10) + " min"
					}
				}
			default:
				return
			}
			jobs[id] = j
		}
	})
	if err != nil || mismatch {
		return nil, err
	}
	var rows []Schedule
	for _, j := range jobs {
		if !j.Once || !j.Next.IsZero() {
			rows = append(rows, j)
		}
	}
	return activeSchedules(rows), nil
}
