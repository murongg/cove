package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Schedule is a provider-owned timer attached to a single conversation.
type Schedule struct {
	ID, Name       string
	Rule, Interval string
	Next           time.Time
	Once           bool
}

func ListSchedules(ctx context.Context, p Provider, session string) ([]Schedule, error) {
	return ListSessionSchedules(ctx, SessionHistoryRequest{Provider: p, SessionID: session})
}

func ListSessionSchedules(ctx context.Context, req SessionHistoryRequest) ([]Schedule, error) {
	p, session := req.Provider, req.SessionID
	if strings.TrimSpace(session) == "" {
		return nil, nil
	}
	switch p {
	case ProviderCodex:
		return codexSchedules(ctx, req.codexHome(), session)
	case ProviderDSH:
		return dshSchedules(session)
	case ProviderHermes:
		return hermesSchedules(ctx, session)
	case ProviderCopilot:
		return copilotSchedules(ctx, session)
	case ProviderZCode:
		return zcodeSchedules(ctx, session)
	case ProviderOpenCode:
		return openCodeSchedules(ctx, session)
	}
	return nil, errors.ErrUnsupported
}

func activeSchedules(jobs []Schedule) []Schedule {
	now := time.Now()
	seen := make(map[string]bool)
	jobs = slices.DeleteFunc(jobs, func(j Schedule) bool {
		if j.ID == "" || seen[j.ID] || j.Once && !j.Next.IsZero() && !j.Next.After(now) {
			return true
		}
		seen[j.ID] = true
		return false
	})
	slices.SortStableFunc(jobs, func(a, b Schedule) int {
		if a.Next.IsZero() != b.Next.IsZero() {
			if a.Next.IsZero() {
				return 1
			}
			return -1
		}
		return a.Next.Compare(b.Next)
	})
	return jobs
}

var simpleInterval = regexp.MustCompile(`^(?:RRULE:)?FREQ=(MINUTELY|HOURLY);INTERVAL=([1-9][0-9]*)$`)

func codexSchedules(ctx context.Context, root, session string) ([]Schedule, error) {
	if root == "" {
		return nil, os.ErrNotExist
	}
	db, closeDB, err := openReadOnlySQLiteSnapshot(ctx, filepath.Join(root, "sqlite", "codex.db"))
	if err != nil {
		return nil, err
	}
	defer closeDB()
	stmt, _, err := db.Prepare(`SELECT id, name, rrule, next_run_at FROM automations WHERE target_thread_id = ? AND status = 'ACTIVE'`)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()
	if err := stmt.BindText(1, session); err != nil {
		return nil, err
	}
	var jobs []Schedule
	for stmt.Step() {
		j := Schedule{ID: stmt.ColumnText(0), Name: stmt.ColumnText(1), Rule: stmt.ColumnText(2)}
		if m := simpleInterval.FindStringSubmatch(j.Rule); m != nil {
			j.Interval = m[2] + " min"
			if m[1] == "HOURLY" {
				j.Interval = m[2] + " h"
			}
		}
		if ms := stmt.ColumnInt64(3); ms > 0 {
			j.Next = time.UnixMilli(ms)
		}
		jobs = append(jobs, j)
	}
	return activeSchedules(jobs), stmt.Err()
}

func openCodeSchedules(ctx context.Context, session string) ([]Schedule, error) {
	bin, err := ResolveCLI("opencode")
	if err != nil {
		return nil, err
	}
	return listOpenCodeTimers(ctx, bin, session)
}

func listOpenCodeTimers(ctx context.Context, bin, session string) ([]Schedule, error) {
	raw, err := openCodeAutomation(ctx, bin, "list", "sessionID="+session)
	if err != nil {
		return nil, err
	}
	return parseOpenCodeSchedules(raw, session)
}

var automationID = regexp.MustCompile(`^aut_[a-zA-Z0-9_-]+$`)

func DeleteOpenCodeSchedule(ctx context.Context, session, id string) error {
	if strings.TrimSpace(session) == "" || !automationID.MatchString(id) {
		return os.ErrInvalid
	}
	bin, err := ResolveCLI("opencode")
	if err != nil {
		return err
	}
	// The delete endpoint takes only an ID. Recheck ownership with the same
	// CLI immediately before deleting, even if the row is still visible.
	jobs, err := listOpenCodeTimers(ctx, bin, session)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(jobs, func(j Schedule) bool { return j.ID == id }) {
		return os.ErrNotExist
	}
	_, err = openCodeAutomation(ctx, bin, "delete", "automationID="+id)
	return err
}

func openCodeAutomation(ctx context.Context, bin, operation, param string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	// OpenCode applies --param only when addressed by operation ID.
	cmd := newAgentProcess(exec.CommandContext(ctx, bin, "api", "experimental.automation."+operation, "--param", param))
	cmd.Dir, _ = os.UserHomeDir()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(out, 4<<20))
	out.Close()
	if waitErr := cmd.Wait(); waitErr != nil {
		return nil, waitErr
	}
	return raw, err
}

func parseOpenCodeSchedules(raw []byte, session string) ([]Schedule, error) {
	var response struct {
		Data []struct {
			ID, Name, SessionID, Status, TZ string
			NextDueAt, Expires              int64
			Trigger                         struct{ Type, Every, Cron, At string }
		}
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		return nil, err
	}
	var jobs []Schedule
	for _, row := range response.Data {
		if row.SessionID != session || row.Status != "active" || row.Expires > 0 && row.Expires <= time.Now().UnixMilli() {
			continue
		}
		j := Schedule{ID: row.ID, Name: row.Name}
		if row.NextDueAt > 0 {
			j.Next = time.UnixMilli(row.NextDueAt)
		}
		switch row.Trigger.Type {
		case "cron":
			j.Rule = row.Trigger.Cron
			if row.TZ != "" {
				j.Rule += " · " + row.TZ
			}
		case "every":
			j.Interval = row.Trigger.Every
		case "at":
			j.Once = true
			if j.Next.IsZero() {
				j.Rule = row.Trigger.At
			}
		default:
			continue // Event subscriptions have no schedule.
		}
		jobs = append(jobs, j)
	}
	return activeSchedules(jobs), nil
}
