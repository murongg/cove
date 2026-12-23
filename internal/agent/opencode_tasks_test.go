package agent

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sqlite3 "github.com/ncruces/go-sqlite3"
)

func mockOpenCodeDB(t *testing.T) *sqlite3.Conn {
	t.Helper()
	path := filepath.Join(t.TempDir(), "mock.db")
	t.Setenv("OPENCODE_DB", path)
	db, err := sqlite3.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	// The monitor can still hold a read lock when the fixture writes a follow-up.
	if err := db.BusyTimeout(time.Second); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`
		CREATE TABLE session_message(id TEXT,session_id TEXT,seq INTEGER,type TEXT,data TEXT,time_created INTEGER);
		CREATE TABLE session_part(message_id TEXT,session_id TEXT,ordinal INTEGER,type TEXT,data TEXT);
		CREATE TABLE automation(id TEXT,session_id TEXT,name TEXT,trigger TEXT,action TEXT,status TEXT,last_outcome TEXT,time_created INTEGER,run_count INTEGER DEFAULT 0,last_output TEXT,last_message_id TEXT,time_updated INTEGER AS (4000000000000));
		INSERT INTO session_message VALUES ('first','acp-sess-101',1,'idle','{"outcome":"succeeded"}',4000000000000);
	`); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestOpenCodeBackgroundShell(t *testing.T) {
	db := mockOpenCodeDB(t)
	if runtime.GOOS != "windows" {
		mockOpenCodePipes(t, "")
	}
	t.Setenv("COVE_TEST_ACP_HELPER", "1")
	t.Setenv("COVE_TEST_ACP_SCENARIO", "opencode_background")
	pool := newACPSessionPool()
	defer pool.CloseAll()
	events := make(chan Event, 32)
	req := RunRequest{Provider: ProviderOpenCode, MonitorTasks: true, WorktreePath: t.TempDir(), ThreadID: "mock-thread", Prompt: "watch mock build"}
	h, err := startOpenCodeACPWithArgsAndPool(t.Context(), pool, os.Args[0], []string{"-test.run=^TestHelperACPServer$"}, req, func(e Event) { events <- e })
	if err != nil {
		t.Fatal(err)
	}
	defer h.Cancel()
	var task, ready, followed bool
	follow := func() {
		followed = true
		pool.CloseThread(req.ThreadID)
		if !task || !h.CanSteer() || !h.Steer("follow up", nil) {
			t.Fatal("the first end_turn lost the background shell or its follow-up channel")
		}
	}
	deadline := time.After(10 * time.Second)
	for {
		select {
		case <-deadline:
			t.Fatal("background shell did not settle")
		case e := <-events:
			switch e.Kind {
			case EventError:
				t.Fatal(e.Err)
			case EventBackgroundTasks:
				if len(e.Tasks) == 1 {
					if !task {
						task = e.Tasks[0].ID == "sh_mock" && e.Tasks[0].ToolID == "mock-tool" && e.Tasks[0].Label == "watch mock build"
						if runtime.GOOS != "windows" && (!e.Tasks[0].CanStopOpenCode() || !h.StopTask("sh_mock")) {
							t.Fatal("unable to interrupt the matching shell")
						}
					} else if ready && !followed && e.Tasks[0].ShellExited && !e.Tasks[0].CanStopOpenCode() {
						follow()
					}
				}
			case EventTurnCompleted:
				ready = true
				if !followed && runtime.GOOS == "windows" {
					follow()
				}
			case EventText:
				if e.Text == "follow-up received" {
					if err := db.Exec(`INSERT INTO session_message VALUES
						('notice','acp-sess-101',2,'synthetic','{"metadata":{"shellID":"sh_mock","jobID":"sh_mock"}}',4000000000001),
						('last','acp-sess-101',3,'idle','{"outcome":"succeeded"}',4000000000002)`); err != nil {
						t.Fatal(err)
					}
				}
			case EventDone:
				if !followed || e.Outcome != "" || h.CanSteer() {
					t.Fatalf("premature completion: followed=%v outcome=%q", followed, e.Outcome)
				}
				return
			}
		}
	}
}

func TestOpenCodeStopShellConfirmsExit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix sockets are required")
	}
	for _, tc := range []struct{ name, lostReply string }{
		{"already exited", ""},
		{"signal reply lost", "signal"},
		{"wait timed out", "wait"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exited, signals := mockOpenCodePipes(t, tc.lostReply)
			exited.Store(tc.lostReply == "")
			m := &openCodeTasks{ptyRoot: filepath.Join(os.Getenv("XDG_STATE_HOME"), "opencode", "pty")}
			task := BackgroundTask{ID: "sh_mock", ToolID: "mock-tool", ShellStop: true}
			m.current.replace([]BackgroundTask{task})
			if m.stop(t.Context(), "wrong-session", task.ID, nil) {
				t.Fatal("accepted a shell owned by a different session")
			}
			m.current.replace([]BackgroundTask{{ID: task.ID, ToolID: "wrong-tool", ShellStop: true}})
			if m.stop(t.Context(), "acp-sess-101", task.ID, nil) {
				t.Fatal("accepted a shell owned by a different tool call")
			}
			m.current.replace([]BackgroundTask{task})
			if !m.stop(t.Context(), "acp-sess-101", task.ID, nil) {
				t.Fatal("the daemon confirmed the owned shell exited")
			}
			if !m.stop(t.Context(), "acp-sess-101", task.ID, nil) {
				t.Fatal("a repeated stop should succeed")
			}
			var wantSignals int32
			if tc.lostReply != "" {
				wantSignals = 1
			}
			if got := signals.Load(); got != wantSignals {
				t.Fatalf("sent %d signals, want %d", got, wantSignals)
			}
		})
	}
}

func mockOpenCodePipes(t *testing.T, lostReply string) (*atomic.Bool, *atomic.Int32) {
	t.Helper()
	var exited atomic.Bool
	var signals atomic.Int32
	root := t.TempDir()
	t.Setenv("XDG_STATE_HOME", root)
	dir := filepath.Join(root, "opencode", "pty", "mock")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	socket, err := os.MkdirTemp("/tmp", "mock-pty") // Unix socket paths have a short length limit.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(socket) })
	ln, err := net.Listen("unix", filepath.Join(socket, "test.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	reg, _ := json.Marshal(map[string]any{"socket": ln.Addr().String(), "token": "mock", "protocol": 9})
	if err := os.WriteFile(filepath.Join(dir, "service.json"), reg, 0600); err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			var size uint32
			var frame struct {
				Token   string
				Request struct {
					Op, Mode, Signal string
					ID               int64
				}
			}
			if binary.Read(conn, binary.BigEndian, &size) != nil || json.NewDecoder(io.LimitReader(conn, int64(size))).Decode(&frame) != nil || frame.Token != "mock" {
				t.Error("invalid pipe frame")
				conn.Close()
				return
			}
			r := frame.Request
			var reply string
			switch {
			case r.Op == "list" && r.Mode == "pipe":
				status := "running"
				if exited.Load() {
					status = "exited"
				}
				reply = `{"type":"processes","processes":[
				{"id":1,"mode":"pipe","lifecycle":{"status":"running"},"pipe":{"metadata":{"id":"sh_mock","toolCall":{"sessionID":"other","callID":"mock-tool"}}}},
					{"id":2,"mode":"pipe","lifecycle":{"status":"exited"},"pipe":{"metadata":{"id":"sh_mock","toolCall":{"sessionID":"acp-sess-101","callID":"mock-tool"}}}},
				{"id":3,"mode":"pipe","lifecycle":{"status":"running"},"pipe":{"metadata":{"id":"sh_other","toolCall":{"sessionID":"acp-sess-101","callID":"mock-tool"}}}},
					{"id":4,"mode":"pipe","lifecycle":{"status":"` + status + `"},"pipe":{"metadata":{"id":"sh_mock","toolCall":{"sessionID":"acp-sess-101","callID":"mock-tool"}}}}]}`
			case r.Op == "signal" && r.ID == 4 && r.Signal == "SIGKILL":
				signals.Add(1)
				exited.Store(true)
				if lostReply == "signal" {
					conn.Close()
					continue
				}
				reply = `{"type":"ok"}`
			case r.Op == "wait" && r.ID == 4:
				if lostReply == "wait" {
					// The client closes the pipe when its deadline expires.
					_, _ = conn.Read(make([]byte, 1))
					conn.Close()
					continue
				}
				reply = `{"type":"exited","signal":"SIGKILL"}`
			default:
				t.Errorf("unexpected pipe request: %+v", r)
			}
			binary.Write(conn, binary.BigEndian, uint32(len(reply)))
			io.WriteString(conn, reply)
			conn.Close()
		}
	}()
	return &exited, &signals
}

func TestOpenCodeTimerWaitsForReplyAfterDelivery(t *testing.T) {
	db := mockOpenCodeDB(t)
	if err := db.Exec(`INSERT INTO automation VALUES
		('aut_mock','acp-sess-101','mock reminder','{"type":"at"}','{"type":"prompt","to":{"session":"acp-sess-101"}}','done','fired',4000000000001,1,NULL,'wake'),
		('aut_other','other','another reminder','{"type":"at"}','{"type":"prompt","to":{"session":"other"}}','active',NULL,4000000000001,0,NULL,NULL),
		('aut_repeat','acp-sess-101','repeat','{"type":"every"}','{"type":"prompt","to":{"session":"other"}}','active',NULL,4000000000001,0,NULL,NULL);
		INSERT INTO session_message VALUES ('wake','acp-sess-101',2,'synthetic','{"metadata":{"automation":{"id":"aut_mock"}}}',4000000000002);`); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COVE_TEST_ACP_HELPER", "1")
	t.Setenv("COVE_TEST_ACP_SCENARIO", "opencode_timer")
	events := make(chan Event, 32)
	req := RunRequest{Provider: ProviderOpenCode, MonitorTasks: true, WorktreePath: t.TempDir(), Prompt: "schedule mock reminder"}
	h, err := startOpenCodeACPWithArgs(t.Context(), os.Args[0], []string{"-test.run=^TestHelperACPServer$"}, req, func(e Event) { events <- e })
	if err != nil {
		t.Fatal(err)
	}
	defer h.Cancel()
	var text string
	deadline := time.After(10 * time.Second)
	for {
		select {
		case <-deadline:
			t.Fatal("timer did not finish")
		case e := <-events:
			switch e.Kind {
			case EventError:
				t.Fatal(e.Err)
			case EventBackgroundTasks:
				if len(e.Tasks) == 0 {
					continue
				}
				if len(e.Tasks) != 1 || e.Tasks[0].ID != "aut_mock" || e.Tasks[0].Label != "mock reminder" {
					t.Fatalf("wrong tasks: %+v", e.Tasks)
				}
				if err := db.Exec(`INSERT INTO session_message VALUES
					('reply','acp-sess-101',3,'assistant','{}',4000000000003),
					('last','acp-sess-101',4,'idle','{"outcome":"succeeded"}',4000000000004);
					INSERT INTO session_part VALUES ('reply','acp-sess-101',0,'text','{"text":"mock result"}');`); err != nil {
					t.Fatal(err)
				}
			case EventText:
				text += e.Text
			case EventDone:
				if strings.TrimSpace(text) != "mock result" || e.Outcome != "" {
					t.Fatalf("timer delivery lost the wake-up reply: %q outcome=%q", text, e.Outcome)
				}
				return
			}
		}
	}
}

func TestOpenCodeTasksOptOut(t *testing.T) {
	t.Setenv("COVE_TEST_ACP_HELPER", "1")
	t.Setenv("COVE_TEST_ACP_SCENARIO", "opencode_background")
	t.Setenv("OPENCODE_DB", ":memory:")
	req := RunRequest{Provider: ProviderOpenCode, WorktreePath: t.TempDir(), Prompt: "mock task"}
	h, err := startOpenCodeACPWithArgs(t.Context(), os.Args[0], []string{"-test.run=^TestHelperACPServer$"}, req, func(e Event) {
		if e.Kind == EventError || e.Kind == EventBackgroundTasks {
			t.Errorf("monitoring was not requested: %s", e.Err)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	<-h.Done()
}

func TestOpenCodeTimerDeliveryChangesState(t *testing.T) {
	db := mockOpenCodeDB(t)
	if err := db.Exec(`INSERT INTO automation VALUES ('aut_mock','acp-sess-101','mock timer','{"type":"at"}','{"type":"prompt","to":{"session":"acp-sess-101"}}','active',NULL,4000000000001,0,NULL,NULL)`); err != nil {
		t.Fatal(err)
	}
	m := openCodeTasks{timers: true, settled: map[string]bool{}}
	before, err := m.snapshot(db, "acp-sess-101", nil)
	if err != nil || len(before) != 1 {
		t.Fatalf("scheduled: %+v %v", before, err)
	}
	if err := db.Exec(`UPDATE automation SET status='done',last_outcome='fired'`); err != nil {
		t.Fatal(err)
	}
	after, err := m.snapshot(db, "acp-sess-101", nil)
	if err != nil || len(after) != 1 || before[0] == after[0] || after[0].ID != before[0].ID {
		t.Fatalf("delivery must change the pending task state: %+v %v", after, err)
	}
	if err := db.Exec(`INSERT INTO session_message VALUES
		('wake','acp-sess-101',2,'synthetic','{"metadata":{"automation":{"id":"aut_mock"}}}',4000000000002),
		('unrelated','acp-sess-101',3,'user','{}',4000000000003),
		('reply','acp-sess-101',4,'assistant','{}',4000000000004),
		('idle','acp-sess-101',5,'idle','{"outcome":"succeeded"}',4000000000005);
		INSERT INTO session_part VALUES ('reply','acp-sess-101',0,'text','{"text":"unrelated"}');`); err != nil {
		t.Fatal(err)
	}
	if _, err := m.refresh(db, "acp-sess-101", func(Event) { t.Fatal("replayed an unrelated reply") }); err == nil {
		t.Fatal("a later user turn must not confirm an abandoned timer")
	}
}

func TestOpenCodeTimerContinuesThroughBackgroundShell(t *testing.T) {
	db := mockOpenCodeDB(t)
	if err := db.Exec(`INSERT INTO automation VALUES ('aut_test','acp-sess-101','mock timer','{"type":"at"}','{"type":"prompt","to":{"session":"acp-sess-101"}}','done','fired',4000000000000,1,NULL,'wake');
		INSERT INTO session_message VALUES
		('wake','acp-sess-101',2,'synthetic','{"metadata":{"automation":{"id":"aut_test"}}}',4000000000001),
		('step','acp-sess-101',3,'assistant','{}',4000000000002),
		('idle','acp-sess-101',4,'idle','{"outcome":"succeeded"}',4000000000003);
		INSERT INTO session_part VALUES ('step','acp-sess-101',0,'tool','{"name":"shell","state":{"input":{"command":"mock build"},"metadata":{"status":"running","shellID":"sh_child"}}}');`); err != nil {
		t.Fatal(err)
	}
	m := openCodeTasks{timers: true, settled: map[string]bool{}}
	var text string
	emit := func(e Event) { text += e.Text }
	tasks, err := m.refresh(db, "acp-sess-101", emit)
	if err != nil || len(tasks) != 1 || tasks[0].ID != "sh_child" || tasks[0].Label != "mock build" {
		t.Fatalf("lost timer's background work: %+v, %v", tasks, err)
	}
	if err := db.Exec(`INSERT INTO session_message VALUES
		('shell','acp-sess-101',5,'synthetic','{"metadata":{"shellID":"sh_child","jobID":"sh_child"}}',4000000000004),
		('reply','acp-sess-101',6,'assistant','{}',4000000000005),
		('last','acp-sess-101',7,'idle','{"outcome":"succeeded"}',4000000000006);
		INSERT INTO session_part VALUES ('reply','acp-sess-101',0,'text','{"text":"mock result"}'),
		('reply','acp-sess-101',1,'text','{"text":"hidden","visibility":"model-only"}');`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		tasks, err := m.refresh(db, "acp-sess-101", emit)
		if err != nil || len(tasks) != 0 || strings.TrimSpace(text) != "mock result" {
			t.Fatalf("after shell: %+v, %q, %v", tasks, text, err)
		}
	}
}

func TestOpenCodeRecurringTasks(t *testing.T) {
	db := mockOpenCodeDB(t)
	m := openCodeTasks{started: 100, settled: map[string]bool{}}
	m.observe(acpUpdate{Status: "completed", RawOutput: []byte(`{"metadata":{"toolCalls":[{"tool":"automation.create","status":"completed","input":{"trigger":{"type":"cron"},"action":{"type":"prompt"}}}]}}`)}, "")
	if !m.timers {
		t.Fatal("cron was not detected")
	}
	if err := db.Exec(`INSERT INTO automation VALUES
		('aut_cron','acp-sess-101','mock cron','{"type":"cron"}','{"type":"prompt","to":{"session":"acp-sess-101"}}','active','fired',10,3,NULL,'past'),
		('aut_event','acp-sess-101','mock event','{"type":"event"}','{"type":"prompt","to":{"session":"acp-sess-101"}}','active',NULL,110,0,NULL,NULL),
		('aut_every','acp-sess-101','mock interval','{"type":"every"}','{"type":"shell"}','active',NULL,120,0,NULL,NULL),
		('aut_old','acp-sess-101','old','{"type":"at"}','{"type":"prompt","to":{"session":"acp-sess-101"}}','done','fired',10,1,NULL,'past');`); err != nil {
		t.Fatal(err)
	}
	var text string
	emit := func(e Event) { text += e.Text }
	tasks, err := m.refresh(db, "acp-sess-101", emit)
	if err != nil || len(tasks) != 3 || tasks[0].Timer != "cron" || tasks[1].Timer != "event" || tasks[2].Timer != "every" || text != "" {
		t.Fatalf("resume: %+v %q %v", tasks, text, err)
	}
	if err := db.Exec(`UPDATE automation SET last_outcome='fired',run_count=1,last_message_id='wake' WHERE id='aut_event';
		UPDATE automation SET last_outcome='fired',run_count=1,last_output='mock output' WHERE id='aut_every';
		INSERT INTO session_message VALUES
		('wake','acp-sess-101',2,'synthetic','{"metadata":{"automation":{"id":"aut_event","run":1}}}',4000000000001),
		('reply','acp-sess-101',3,'assistant','{}',4000000000002),
		('idle','acp-sess-101',4,'idle','{"outcome":"succeeded"}',4000000000003);
		INSERT INTO session_part VALUES ('reply','acp-sess-101',0,'text','{"text":"first result"}');`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		tasks, err = m.refresh(db, "acp-sess-101", emit)
		if err != nil || len(tasks) != 3 || tasks[1].Timer != "event" || strings.Count(text, "first result") != 1 || strings.Count(text, "mock output") != 1 {
			t.Fatalf("first: %+v %q %v", tasks, text, err)
		}
	}
	if err := db.Exec(`UPDATE automation SET run_count=2,last_message_id='next' WHERE id='aut_event';
		UPDATE automation SET status='paused' WHERE id!='aut_event';`); err != nil {
		t.Fatal(err)
	}
	tasks, err = m.refresh(db, "acp-sess-101", emit)
	if err != nil || len(tasks) != 1 || tasks[0].Timer != "fired" {
		t.Fatalf("second trigger: %+v %v", tasks, err)
	}
	if err := db.Exec(`INSERT INTO session_message VALUES
		('next','acp-sess-101',5,'synthetic','{"metadata":{"automation":{"id":"aut_event","run":2}}}',4000000000004),
		('again','acp-sess-101',6,'assistant','{}',4000000000005),
		('end','acp-sess-101',7,'idle','{"outcome":"succeeded"}',4000000000006);
		INSERT INTO session_part VALUES ('again','acp-sess-101',0,'text','{"text":"second result"}');`); err != nil {
		t.Fatal(err)
	}
	tasks, err = m.refresh(db, "acp-sess-101", emit)
	if err != nil || len(tasks) != 1 || tasks[0].Timer != "event" || !strings.Contains(text, "second result") {
		t.Fatalf("second: %+v %q %v", tasks, text, err)
	}
}

func TestOpenCodeSubagentTask(t *testing.T) {
	db := mockOpenCodeDB(t)
	m := openCodeTasks{settled: map[string]bool{}}
	m.observe(acpUpdate{Status: "completed", ToolCallID: "mock-parent", RawOutput: []byte(`{"metadata":{"sessionID":"ses_child","status":"running"}}`)}, "Mock review")
	emit := func(e Event) { t.Fatalf("unexpected replay: %+v", e) }
	tasks, err := m.refresh(db, "acp-sess-101", emit)
	if err != nil || len(tasks) != 1 || tasks[0].ID != "ses_child" {
		t.Fatalf("child: %+v %v", tasks, err)
	}
	if err := db.Exec(`INSERT INTO session_message VALUES
		('notice','acp-sess-101',2,'synthetic','{"metadata":{"source":"subagent","childID":"ses_child"}}',4000000000001),
		('idle','acp-sess-101',3,'idle','{"outcome":"succeeded"}',4000000000002);`); err != nil {
		t.Fatal(err)
	}
	tasks, err = m.refresh(db, "acp-sess-101", emit)
	if err != nil || len(tasks) != 0 {
		t.Fatalf("completed child: %+v %v", tasks, err)
	}
	m.observe(acpUpdate{Status: "completed", ToolCallID: "mock-follow", RawOutput: []byte(`{"metadata":{"sessionID":"ses_child","status":"running"}}`)}, "Second review")
	tasks, err = m.refresh(db, "acp-sess-101", emit)
	if err != nil || len(tasks) != 1 || tasks[0].ToolID != "mock-follow" {
		t.Fatalf("reused child: %+v %v", tasks, err)
	}
}

func TestOpenCodeLocalChildStop(t *testing.T) {
	db := mockOpenCodeDB(t)
	if err := db.Exec(`CREATE TABLE job(id TEXT,session_id TEXT,child_session_id TEXT,kind TEXT,status TEXT);
	INSERT INTO job VALUES ('ses_child','ses_mock','ses_child','subagent','running'),('ses_other','ses_else','ses_other','subagent','running');`); err != nil {
		t.Fatal(err)
	}
	m := openCodeTasks{dbPath: os.Getenv("OPENCODE_DB"), api: func(context.Context, string, string, any) error {
		t.Fatal("starting another service can restart live jobs")
		return nil
	}}
	m.current.replace([]BackgroundTask{{ID: "ses_child"}, {ID: "ses_other"}})
	if m.stop(t.Context(), "ses_mock", "ses_other", func(string) bool { t.Fatal("closed unrelated session"); return true }) || !m.stop(t.Context(), "ses_mock", "ses_child", func(id string) bool { return id == "ses_child" }) {
		t.Fatal("expected only the local child to be stopped")
	}
}

func TestOpenCodeAPIDoesNotStartService(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("synthetic POSIX CLI")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "mock-cli")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nif [ \"$1 $2\" = 'service status' ]; then echo stopped; else echo '{}'; fi\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := openCodeTaskAPI(RunRequest{WorktreePath: dir}, bin)(t.Context(), "get", "/api/experimental/job", new(any)); err == nil {
		t.Fatal("issued an API request against a stopped service")
	}
}

func TestOpenCodeTaskControl(t *testing.T) {
	var posted []string
	api := func(_ context.Context, method, path string, out any) error {
		if method == "post" {
			posted = append(posted, path)
		}
		switch path {
		case "/api/experimental/automation/aut_mock/pause":
			return json.Unmarshal([]byte(`{"data":{"sessionID":"ses_mock","id":"aut_mock","status":"paused"}}`), out)
		case "/api/experimental/job?sessionID=ses_mock":
			return json.Unmarshal([]byte(`{"data":[{"id":"ses_other","childSessionID":"ses_other","kind":"subagent","sessionID":"ses_other_parent","status":"running"},{"id":"ses_child","childSessionID":"ses_child","kind":"subagent","sessionID":"ses_mock","status":"running"}]}`), out)
		}
		t.Fatalf("unexpected request %s %s", method, path)
		return nil
	}
	var closed string
	m := openCodeTasks{api: api}
	m.current.replace([]BackgroundTask{{ID: "aut_mock", Timer: "cron"}, {ID: "aut_done", Timer: "fired", Trigger: "at"}, {ID: "ses_child"}, {ID: "ses_other"}})
	stop := func(id string) bool {
		return m.stop(t.Context(), "ses_mock", id, func(child string) bool { closed = child; return true })
	}
	if stop("aut_unknown") || stop("aut_done") || stop("ses_other") || closed != "" || len(posted) != 0 {
		t.Fatal("stopped an unowned or already delivered task")
	}
	if !stop("aut_mock") || len(posted) != 1 || !stop("ses_child") || closed != "ses_child" {
		t.Fatalf("pause/stop: %v %q", posted, closed)
	}
}

func TestOpenCodeWSLTaskUpdates(t *testing.T) {
	m := openCodeTasks{timers: true, settled: map[string]bool{}, started: 100}
	m.api = func(_ context.Context, method, path string, out any) error {
		if method != "get" {
			t.Fatal(method)
		}
		switch {
		case path == "/api/experimental/automation?sessionID=ses_mock":
			return json.Unmarshal([]byte(`{"data":[{"id":"aut_mock","sessionID":"ses_mock","name":"watch","trigger":{"type":"event"},"action":{"type":"prompt","to":{"session":"ses_mock"}},"time":{"created":101},"runCount":1,"lastOutcome":"fired","status":"active"}]}`), out)
		case strings.HasPrefix(path, "/api/session/ses_mock/message?"):
			return json.Unmarshal([]byte(`{"data":[{"id":"last","type":"idle","time":{"created":106},"outcome":"succeeded"},{"id":"reply","type":"assistant","time":{"created":105},"content":[{"type":"text","text":"mock result"},{"type":"text","text":"hidden","visibility":"model-only"}]},{"id":"wake","type":"synthetic","time":{"created":104},"metadata":{"automation":{"id":"aut_mock","run":1}}},{"id":"first","time":{"created":103},"type":"idle","outcome":"succeeded"}]}`), out)
		}
		t.Fatal(path)
		return nil
	}
	var text string
	for range 2 {
		tasks, err := m.refresh(nil, "ses_mock", func(e Event) { text += e.Text })
		if err != nil || len(tasks) != 1 || tasks[0].Timer != "event" || strings.TrimSpace(text) != "mock result" {
			t.Fatalf("WSL: %+v %v %q", tasks, err, text)
		}
	}
}

func TestOpenCodeResumedTimerWaitsForCompletion(t *testing.T) {
	db := mockOpenCodeDB(t)
	if err := db.Exec(`INSERT INTO automation VALUES ('aut_pending','acp-sess-101','pending','{"type":"at"}','{"type":"prompt","to":{"session":"acp-sess-101"}}','active',NULL,1,0,NULL,NULL)`); err != nil {
		t.Fatal(err)
	}
	m := openCodeTasks{started: 100, timers: true, settled: map[string]bool{}}
	emit := func(Event) { t.Fatal("replayed past work") }
	if tasks, err := m.refresh(db, "acp-sess-101", emit); err != nil || len(tasks) != 1 {
		t.Fatalf("before: %+v %v", tasks, err)
	}
	if err := db.Exec(`UPDATE automation SET run_count=1,status='done',last_outcome='fired',last_message_id='wake'`); err != nil {
		t.Fatal(err)
	}
	if tasks, err := m.refresh(db, "acp-sess-101", emit); err != nil || len(tasks) != 1 || tasks[0].Timer != "fired" {
		t.Fatalf("lost resumed timer: %+v %v", tasks, err)
	}
}

func TestOpenCodeRecurringFailureKeepsWatching(t *testing.T) {
	db := mockOpenCodeDB(t)
	if err := db.Exec(`INSERT INTO automation VALUES ('aut_cron','acp-sess-101','mock recurring','{"type":"cron"}','{"type":"prompt","to":{"session":"acp-sess-101"}}','active','fired',1,1,NULL,'wake');
	INSERT INTO session_message VALUES
	('wake','acp-sess-101',2,'synthetic','{"metadata":{"automation":{"id":"aut_cron","run":1}}}',4000000000001),
	('last','acp-sess-101',3,'idle','{"outcome":"failed"}',4000000000002)`); err != nil {
		t.Fatal(err)
	}
	m := openCodeTasks{timers: true, settled: map[string]bool{}}
	var text string
	for range 2 {
		tasks, err := m.refresh(db, "acp-sess-101", func(e Event) { text += e.Text })
		if err != nil || len(tasks) != 1 || tasks[0].Timer != "cron" || strings.Count(text, "failed") != 1 {
			t.Fatalf("after failure: %+v %q %v", tasks, text, err)
		}
	}
}

func TestOpenCodePauseDrainsDeliveredRun(t *testing.T) {
	db := mockOpenCodeDB(t)
	if err := db.Exec(`INSERT INTO automation VALUES ('aut_mock','acp-sess-101','mock recurring','{"type":"cron"}','{"type":"prompt","to":{"session":"acp-sess-101"}}','active','fired',100,1,NULL,'wake');
	INSERT INTO session_message VALUES ('wake','acp-sess-101',2,'synthetic','{"metadata":{"automation":{"id":"aut_mock","run":1}}}',4000000000001)`); err != nil {
		t.Fatal(err)
	}
	m := openCodeTasks{timers: true, settled: map[string]bool{}}
	var text string
	emit := func(e Event) { text += e.Text }
	if tasks, err := m.refresh(db, "acp-sess-101", emit); err != nil || len(tasks) != 1 || tasks[0].Timer != "fired" {
		t.Fatalf("trigger: %+v %v", tasks, err)
	}
	if err := db.Exec(`UPDATE automation SET status='paused'`); err != nil {
		t.Fatal(err)
	}
	if tasks, err := m.refresh(db, "acp-sess-101", emit); err != nil || len(tasks) != 1 || tasks[0].CanStopOpenCode() {
		t.Fatalf("lost pending reply after pause: %+v %v", tasks, err)
	}
	if err := db.Exec(`INSERT INTO session_message VALUES ('reply','acp-sess-101',3,'assistant','{}',4000000000002),('last','acp-sess-101',4,'idle','{"outcome":"succeeded"}',4000000000003);
	INSERT INTO session_part VALUES ('reply','acp-sess-101',0,'text','{"text":"last reply"}')`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if tasks, err := m.refresh(db, "acp-sess-101", emit); err != nil || len(tasks) != 0 || strings.TrimSpace(text) != "last reply" {
			t.Fatalf("after pause: %+v %q %v", tasks, text, err)
		}
	}
}

func TestOpenCodeFinalCodeHandoff(t *testing.T) {
	db := mockOpenCodeDB(t)
	if err := db.Exec(`INSERT INTO automation VALUES ('aut_mock','acp-sess-101','mock recurring','{"type":"every"}','{"type":"code"}','done','fired',100,1,'Prompted acp-sess-101','msg_aut_mock_1_send');
	INSERT INTO session_message VALUES ('wake','acp-sess-101',2,'synthetic','{"metadata":{"automation":{"id":"aut_mock","run":1}}}',4000000000001),('reply','acp-sess-101',3,'assistant','{}',4000000000002),('last','acp-sess-101',4,'idle','{"outcome":"succeeded"}',4000000000003);
	INSERT INTO session_part VALUES ('reply','acp-sess-101',0,'text','{"text":"final result"}')`); err != nil {
		t.Fatal(err)
	}
	m := openCodeTasks{timers: true, settled: map[string]bool{}}
	var text string
	for range 2 {
		tasks, err := m.refresh(db, "acp-sess-101", func(e Event) { text += e.Text })
		if err != nil || len(tasks) != 0 || strings.TrimSpace(text) != "final result" {
			t.Fatalf("final code result: %+v %q %v", tasks, text, err)
		}
	}
}

func TestOpenCodeExpiredScheduleKeepsOtherTasks(t *testing.T) {
	db := mockOpenCodeDB(t)
	if err := db.Exec(`INSERT INTO automation VALUES ('aut_expired','acp-sess-101','mock expired','{"type":"every"}','{"type":"shell"}','done','expired',100,1,NULL,NULL),
	('aut_active','acp-sess-101','mock watch','{"type":"event"}','{"type":"prompt","to":{"session":"acp-sess-101"}}','active',NULL,101,0,NULL,NULL)`); err != nil {
		t.Fatal(err)
	}
	m := openCodeTasks{timers: true, settled: map[string]bool{}}
	var text string
	for range 2 {
		tasks, err := m.refresh(db, "acp-sess-101", func(e Event) { text += e.Text })
		if err != nil || len(tasks) != 1 || tasks[0].ID != "aut_active" || strings.Count(text, "mock expired: expired") != 1 {
			t.Fatalf("after expiry: %+v %q %v", tasks, text, err)
		}
	}
}
