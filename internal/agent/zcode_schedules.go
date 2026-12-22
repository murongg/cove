package agent

import (
	"context"
	"encoding/json"
	"time"

	sqlite3 "github.com/ncruces/go-sqlite3"
)

func zcodeSchedules(ctx context.Context, session string) ([]Schedule, error) {
	db, err := sqlite3.OpenFlags(zcodeSessionDB(), sqlite3.OPEN_READONLY)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	db.SetInterrupt(ctx)
	stmt, _, err := db.Prepare(`SELECT p.data->>'tool', p.data->>'$.state.output'
		FROM message m JOIN part p ON p.message_id=m.id AND p.session_id=m.session_id
		WHERE m.session_id=? AND m.data->>'role'='assistant' AND p.data->>'type'='tool'
		AND p.data->>'$.state.status'='completed'
		AND p.data->>'tool' IN ('CronCreate','CronUpdate','CronList','CronDelete','CronPauseSelf')
		ORDER BY m.sequence,p.sequence`)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()
	if err := stmt.BindText(1, session); err != nil {
		return nil, err
	}
	type automation struct {
		AutomationID, Title, CronExpr, LifecycleStatus string
		Enabled, Recurring                             bool
		NextRunAt                                      int64
	}
	owned := map[string]automation{}
	for stmt.Step() {
		var result struct {
			Automation      automation
			Automations     []automation
			ID              string
			Deleted, Paused bool
		}
		if json.Unmarshal([]byte(stmt.ColumnText(1)), &result) != nil {
			continue
		}
		a := result.Automation
		switch stmt.ColumnText(0) {
		case "CronCreate":
			owned[a.AutomationID] = a
		case "CronUpdate":
			if _, ok := owned[a.AutomationID]; ok {
				owned[a.AutomationID] = a
			}
		case "CronList":
			// CronList is workspace-wide and omits targetTaskId. Only refresh
			// jobs already created by this session.
			if result.Automations != nil {
				current := map[string]automation{}
				for _, row := range result.Automations {
					if _, ok := owned[row.AutomationID]; ok {
						current[row.AutomationID] = row
					}
				}
				owned = current
			}
		default:
			if result.Deleted || result.Paused {
				delete(owned, result.ID)
			}
		}
	}
	var jobs []Schedule
	for id, a := range owned {
		if a.Enabled && a.LifecycleStatus == "active" && a.NextRunAt > 0 {
			// A receipt confirms only the next occurrence, even for a recurring job.
			j := Schedule{ID: id, Name: a.Title, Next: time.UnixMilli(a.NextRunAt), Once: true}
			if a.Recurring {
				j.Rule = a.CronExpr
			}
			jobs = append(jobs, j)
		}
	}
	return activeSchedules(jobs), stmt.Err()
}
