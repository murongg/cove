package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// DSH stores reminders by host. Only a fixed delivery target ties one to a chat.
func dshSchedules(session string) ([]Schedule, error) {
	root := strings.TrimSpace(os.Getenv("DSH_HOME"))
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		root = filepath.Join(home, ".dsh")
	}
	raw, err := os.ReadFile(filepath.Join(root, "storages", "schedule.json"))
	if err != nil {
		return nil, err
	}
	var store struct {
		Unit struct {
			Name    string
			Version int
		}
		Tables struct {
			Tasks map[string]struct {
				Status, SessionID string
				Target            *struct{ Kind, SessionID string }
				Record            struct {
					ID, Kind, Title, Prompt, ScheduledAt string
					Expression, TimeZone, RRule          string
					EverySeconds                         int
				}
			}
		}
	}
	if err := json.Unmarshal(raw, &store); err != nil {
		return nil, err
	}
	if store.Unit.Name != "schedule" || (store.Unit.Version != 1 && store.Unit.Version != 2) {
		return nil, nil
	}
	var jobs []Schedule
	for id, row := range store.Tables.Tasks {
		target := row.SessionID
		if row.Target != nil {
			if row.Target.Kind != "session" && row.Target.Kind != "new_once" {
				continue
			}
			target = row.Target.SessionID
		}
		r := row.Record
		if target != session || id != r.ID || (row.Status != "" && row.Status != "active") {
			continue
		}
		next, err := time.Parse(time.RFC3339, r.ScheduledAt)
		if err != nil {
			continue
		}
		job := Schedule{ID: id, Name: truncateLine(firstNonEmpty(r.Title, r.Prompt), 120), Next: next}
		switch r.Kind {
		case "after", "at":
			job.Once = true
		case "every":
			if r.EverySeconds > 0 && r.EverySeconds%60 == 0 {
				job.Interval = strconv.Itoa(r.EverySeconds/60) + " min"
			}
		case "cron":
			job.Rule = strings.TrimSpace(r.Expression + " " + r.TimeZone)
		case "rrule":
			_, job.Rule, _ = strings.Cut(r.RRule, "\nRRULE:")
		case "daily", "weekly": // The host supplies the next zoned occurrence.
		default:
			continue
		}
		jobs = append(jobs, job)
	}
	return activeSchedules(jobs), nil
}
