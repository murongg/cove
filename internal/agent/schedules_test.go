package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sqlite3 "github.com/ncruces/go-sqlite3"
)

func TestCodexSessionSchedules(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CODEX_HOME", root)
	dir := filepath.Join(root, "sqlite")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite3.Open(filepath.Join(dir, "codex.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Exec(`CREATE TABLE automations(id TEXT, name TEXT, status TEXT, rrule TEXT, next_run_at INTEGER, target_thread_id TEXT);
		INSERT INTO automations VALUES ('a','Report','PAUSED','FREQ=WEEKLY;BYDAY=MO',2100000000000,'chat'),
		('b','Check','ACTIVE','FREQ=MINUTELY;INTERVAL=15',2200000000000,'chat'),
		('c','Other','ACTIVE','FREQ=HOURLY',2200000000000,'other'),
		('d','Global','ACTIVE','FREQ=HOURLY',2200000000000,'');`); err != nil {
		t.Fatal(err)
	}
	got, err := ListSchedules(t.Context(), ProviderCodex, "chat")
	if err != nil || len(got) != 1 || got[0].Name != "Check" || got[0].Interval != "15 min" || got[0].Next.UnixMilli() != 2200000000000 {
		t.Fatalf("schedules: %+v, %v", got, err)
	}
	if got, err := ListSchedules(t.Context(), ProviderCodex, ""); err != nil || len(got) != 0 {
		t.Fatalf("blank session got %+v, %v", got, err)
	}
}

func runAutomationFixture() {
	args := strings.Join(os.Args[1:], " ")
	if args == "api experimental.automation.list --param sessionID=chat" {
		fmt.Println(`{"data":[{"id":"aut_owned","sessionID":"chat","status":"active","trigger":{"type":"every","every":"1 hour"}},{"id":"aut_other","sessionID":"foreign","status":"active","trigger":{"type":"at"}}]}`)
		return
	}
	if err := os.WriteFile(os.Getenv("COVE_TEST_AUTOMATION_LOG"), []byte(args), 0600); err != nil {
		os.Exit(2)
	}
}

func TestDeleteOpenCodeSchedule(t *testing.T) {
	dir := t.TempDir()
	installFixtureACPBinary(t, dir, "opencode")
	t.Setenv("PATH", dir)
	t.Setenv("COVE_TEST_ACP_BINARY", "opencode")
	log := filepath.Join(dir, "command")
	t.Setenv("COVE_TEST_AUTOMATION_LOG", log)
	for _, id := range []string{"aut_other", "aut_missing", "aut_../path"} {
		if err := DeleteOpenCodeSchedule(t.Context(), "chat", id); err == nil {
			t.Fatalf("accepted %q", id)
		}
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("sent an unauthorized command")
	}
	if err := DeleteOpenCodeSchedule(t.Context(), "chat", "aut_owned"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(log); err != nil || string(got) != "api experimental.automation.delete --param automationID=aut_owned" {
		t.Fatalf("delete: %q, %v", got, err)
	}
}

func TestOpenCodeSessionSchedules(t *testing.T) {
	got, err := parseOpenCodeSchedules([]byte(`{"data":[
		{"id":"a","name":"Digest","sessionID":"chat","status":"active","trigger":{"type":"cron","cron":"0 8 * * *"},"tz":"UTC","nextDueAt":2200000000000},
		{"id":"b","sessionID":"chat","status":"paused","trigger":{"type":"every","every":"5 minutes"}},
		{"id":"c","sessionID":"chat","status":"done","trigger":{"type":"at","at":"2030-01-01T12:00Z"}},
		{"id":"d","sessionID":"chat","status":"active","trigger":{"type":"event"}},
		{"id":"e","sessionID":"other","status":"active","trigger":{"type":"every","every":"10 minutes"}},
		{"id":"f","sessionID":"chat","status":"active","trigger":{"type":"at","at":"in 5 minutes"},"nextDueAt":2100000000000},
		{"id":"g","sessionID":"chat","status":"active","trigger":{"type":"every","every":"1 hour"},"expires":100}]}`), "chat")
	if err != nil || len(got) != 2 || got[0].ID != "f" || !got[0].Once || got[1].Rule != "0 8 * * * · UTC" || got[1].Next.UnixMilli() != 2200000000000 {
		t.Fatalf("schedules: %+v, %v", got, err)
	}
}

func TestClaudeSessionSchedules(t *testing.T) {
	var updates [][]Schedule
	parse := newClaudeParser()
	for _, line := range []string{
		`{"type":"system","subtype":"init","session_id":"chat"}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"a","name":"CronCreate","input":{"prompt":"Check build"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"a"}]},"tool_use_result":{"id":"job","humanSchedule":"Every 5 minutes","recurring":true,"nextFireAt":2200000000000}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"b","name":"ScheduleWakeup","input":{"reason":"Check again"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"b"}]},"tool_use_result":{"scheduledFor":2100000000000}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"c","name":"CronDelete"}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"c","is_error":true}]},"tool_use_result":{"id":"job"}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"d","name":"CronDelete"}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"d"}]},"tool_use_result":{"id":"job"}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"e","name":"ScheduleWakeup"}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"e"}]},"tool_use_result":{"stopped":true}}`,
	} {
		parse(line, func(ev Event) {
			if ev.Kind == EventSchedules {
				if ev.SessionID != "chat" {
					t.Fatalf("wrong session %q", ev.SessionID)
				}
				updates = append(updates, ev.Schedules)
			}
		})
	}
	if len(updates) != 4 || len(updates[0]) != 1 || updates[0][0].Name != "Check build" || len(updates[1]) != 2 ||
		len(updates[2]) != 1 || updates[2][0].Next.UnixMilli() != 2100000000000 || len(updates[3]) != 0 {
		t.Fatalf("schedule snapshots: %+v", updates)
	}
}
