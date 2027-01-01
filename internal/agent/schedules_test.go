package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sqlite3 "github.com/ncruces/go-sqlite3"
)

func TestHermesSessionSchedules(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HERMES_HOME", root)
	db, err := sqlite3.Open(filepath.Join(root, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Exec(`CREATE TABLE messages(session_id,role,active,tool_calls,tool_call_id,content);
	INSERT INTO messages VALUES ('chat','assistant',1,'[{"id":"a","function":{"name":"cronjob_manage","arguments":"{\"action\":\"create\"}"}},{"id":"b","function":{"name":"cronjob","arguments":{"action":"list"}}}]',null,null),
	('chat','tool',1,null,'a','{"success":true,"job_id":"one"}'),
	('other','tool',1,null,'a','{"success":true,"job_id":"foreign"}'),
	('chat','tool',1,null,'b','{"success":true,"job_id":"listed"}');`); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "cron"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "cron", "jobs.json")
	const data = `{"jobs":[{"id":"one","name":"Check","enabled":true,"schedule":{"kind":"once"},"next_run_at":"2099-01-01T10:00:00+08:00"},{"id":"foreign","enabled":true,"next_run_at":"2099-01-01T10:00:00Z"},{"id":"listed","enabled":true,"next_run_at":"2099-01-01T10:00:00Z"}]}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := ListSchedules(t.Context(), ProviderHermes, "chat")
	if err != nil || len(got) != 1 || !got[0].Once || got[0].Name != "Check" || got[0].Next.UTC().Hour() != 2 {
		t.Fatalf("Hermes timers: %+v, %v", got, err)
	}
	if err := os.WriteFile(path, []byte(`{"jobs":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := ListSchedules(t.Context(), ProviderHermes, "chat"); err != nil || len(got) != 0 {
		t.Fatalf("deleted timer: %+v, %v", got, err)
	}
}

func TestDSHSessionSchedules(t *testing.T) {
	root := t.TempDir()
	t.Setenv("DSH_HOME", root)
	dir := filepath.Join(root, "storages")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const data = `{"unit":{"name":"schedule","version":2},"tables":{"tasks":{
		"a":{"target":{"kind":"session","sessionId":"chat"},"record":{"id":"a","kind":"at","title":"Review","scheduledAt":"2099-01-01T12:00:00Z"}},
		"b":{"target":{"kind":"new","sessionId":"chat"},"sessionId":"chat","record":{"id":"b","kind":"at","scheduledAt":"2099-01-01T12:00:00Z"}},
		"c":{"target":{"kind":"session","sessionId":"other"},"sessionId":"chat","record":{"id":"c","kind":"at","scheduledAt":"2099-01-01T12:00:00Z"}},
		"d":{"sessionId":"chat","status":"paused","record":{"id":"d","kind":"at","scheduledAt":"2099-01-01T12:00:00Z"}},
		"e":{"sessionId":"chat","status":"active","record":{"id":"e","kind":"every","everySeconds":300,"scheduledAt":"2099-01-02T12:00:00Z"}}
	}}}`
	if err := os.WriteFile(filepath.Join(dir, "schedule.json"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := ListSchedules(t.Context(), ProviderDSH, "chat")
	if err != nil || len(got) != 2 || !got[0].Once || got[0].Name != "Review" || got[1].Interval != "5 min" {
		t.Fatalf("DSH timers: %+v, %v", got, err)
	}
}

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
	if got, _ := ListSessionSchedules(t.Context(), SessionHistoryRequest{Provider: ProviderCodex, SessionID: "chat", CodexPrivate: true}); len(got) != 0 {
		t.Fatal("isolated session read shared schedules")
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

func TestClaudeMonitoredTimer(t *testing.T) {
	parse := claudeParserForSession(RunRequest{Provider: ProviderClaude, MonitorTasks: true})
	var tasks []BackgroundTask
	var timers []Schedule
	for _, line := range []string{
		`{"type":"system","subtype":"init","session_id":"chat"}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"a","name":"CronCreate","input":{"prompt":"Check build"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"a"}]},"tool_use_result":{"id":"job","recurring":true,"nextFireAt":2200000000000.5}}`,
	} {
		parse(line, func(e Event) {
			switch e.Kind {
			case EventBackgroundTasks:
				tasks = e.Tasks
			case EventSchedules:
				timers = e.Schedules
			}
		})
	}
	if len(tasks) != 1 || len(timers) != 1 || timers[0].Next.UnixMilli() != tasks[0].Run || timers[0].Name != tasks[0].Label {
		t.Fatalf("background and inline schedules disagree: %+v vs %+v", tasks, timers)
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
