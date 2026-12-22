package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHelperTaskServer(t *testing.T) {
	if os.Getenv("COVE_TEST_TASKS") != "1" {
		return
	}
	stopped := false
	failList := os.Getenv("COVE_TEST_RETRY_LIST") == "1"
	write := func(v any) { data, _ := json.Marshal(v); fmt.Println(string(data)) }
	input := bufio.NewScanner(os.Stdin)
	for input.Scan() {
		var req codexRPCMessage
		_ = json.Unmarshal(input.Bytes(), &req)
		reply := func(result any) { write(map[string]any{"id": req.ID, "result": result}) }
		switch req.Method {
		case "initialize":
			var init struct {
				Capabilities struct{ ExperimentalAPI bool }
			}
			if json.Unmarshal(req.Params, &init) != nil || !init.Capabilities.ExperimentalAPI {
				write(map[string]any{"id": req.ID, "error": map[string]any{"code": -32600, "message": "background terminals require experimentalApi"}})
				continue
			}
			reply(map[string]any{})
		case "skills/list":
			reply(map[string]any{})
		case "thread/start":
			reply(map[string]any{"thread": map[string]string{"id": "mock-thread"}})
		case "turn/start":
			var params struct{ ApprovalPolicy string }
			if json.Unmarshal(req.Params, &params) != nil || params.ApprovalPolicy == "" {
				write(map[string]any{"id": req.ID, "error": map[string]any{"code": -32602, "message": "missing approval settings"}})
				continue
			}
			reply(json.RawMessage(`{"turn":{"id":"mock-turn"}}`))
			if os.Getenv("COVE_TEST_CHILD") == "1" {
				write(json.RawMessage(`{"method":"item/completed","params":{"threadId":"mock-thread","item":{"id":"spawn","type":"collabAgentToolCall","tool":"spawnAgent","status":"completed","prompt":"mock review","agentsStates":{"mock-child":{"status":"running"}}}}}`))
				write(json.RawMessage(`{"method":"turn/completed","params":{"threadId":"mock-thread","turn":{"status":"completed"}}}`))
				continue
			}
			write(json.RawMessage(`{"method":"item/started","params":{"item":{"type":"commandExecution","command":"mock-serve","id":"mock-item","processId":"mock-process"}}}`))
			write(json.RawMessage(`{"method":"item/commandExecution/outputDelta","params":{"itemId":"mock-item","delta":"mock output"}}`))
			write(json.RawMessage(`{"method":"turn/completed","params":{"turn":{"id":"mock-turn","status":"completed"}}}`))
		case "thread/read":
			var p struct {
				ThreadID     string
				IncludeTurns bool
			}
			if json.Unmarshal(req.Params, &p) != nil || p.ThreadID != "mock-child" || p.IncludeTurns {
				os.Exit(93)
			}
			reply(json.RawMessage(`{"thread":{"id":"mock-child","parentThreadId":"mock-thread","status":{"type":"idle"}}}`))
		case "thread/turns/list":
			var p struct {
				ThreadID string
				Limit    int
			}
			if json.Unmarshal(req.Params, &p) != nil || p.ThreadID != "mock-child" || p.Limit != 1 {
				os.Exit(94)
			}
			reply(json.RawMessage(`{"data":[{"status":"completed","items":[{"type":"agentMessage","text":"mock child result"}]}]}`))
		case "thread/backgroundTerminals/list":
			if failList {
				failList = false
				write(json.RawMessage(fmt.Sprintf(`{"id":%s,"error":{"code":-32603,"message":"temporary"}}`, req.ID)))
				continue
			}
			if stopped {
				reply(json.RawMessage(`{"data":[]}`))
			} else {
				reply(json.RawMessage(`{"data":[{"processId":"mock-other","itemId":"other","command":"unrelated"},{"processId":"mock-process","itemId":"mock-item","command":"mock-serve"}]}`))
			}
		case "thread/backgroundTerminals/terminate":
			var p struct{ ThreadID, ProcessID string }
			_ = json.Unmarshal(req.Params, &p)
			stopped = p.ThreadID == "mock-thread" && p.ProcessID == "mock-process"
			reply(map[string]bool{"terminated": stopped})
		}
	}
}

func TestAgentTaskControls(t *testing.T) {
	t.Setenv("COVE_TEST_TASKS", "1")
	t.Setenv("COVE_TEST_RETRY_LIST", "1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan Event, 64)
	req := RunRequest{Provider: ProviderCodex, WorktreePath: t.TempDir(), MonitorTasks: true}
	h, err := startCodexAppServerWithArgs(t.Context(), exe, []string{"-test.run=^TestHelperTaskServer$"}, req, func(e Event) { events <- e })
	if err != nil {
		t.Fatal(err)
	}
	defer h.Cancel()
	timeout := time.After(5 * time.Second)
	completed := 0
	stopped := false
	for {
		select {
		case e := <-events:
			switch e.Kind {
			case EventError:
				t.Fatal(e.Err)
			case EventTurnCompleted:
				completed++
				if completed == 2 {
					if h.StopTask("mock-other") || !h.StopTask("mock-process") {
						t.Fatal("expected scoped stop")
					}
					stopped = true
				}
			case EventBackgroundTasks:
				if len(e.Tasks) > 0 {
					if len(e.Tasks) != 1 || e.Tasks[0].ID != "mock-process" {
						t.Fatal("unrelated task exposed")
					}
					if completed == 1 && !h.Steer("mock follow-up", nil) {
						t.Fatal("cannot continue on this thread")
					}
				}
			case EventDone:
				if !stopped {
					t.Fatal("released provider with a live terminal")
				}
				return
			}
		case <-timeout:
			t.Fatal("terminal watch did not settle")
		}
	}
}

func TestCodexBackgroundChild(t *testing.T) {
	t.Setenv("COVE_TEST_TASKS", "1")
	t.Setenv("COVE_TEST_CHILD", "1")
	req := RunRequest{Provider: ProviderCodex, WorktreePath: t.TempDir(), MonitorTasks: true}
	events := make(chan Event, 64)
	h, err := startCodexAppServerWithArgs(t.Context(), os.Args[0], []string{"-test.run=^TestHelperTaskServer$"}, req, func(e Event) { events <- e })
	if err != nil {
		t.Fatal(err)
	}
	defer h.Cancel()
	var result, observed bool
	timeout := time.After(5 * time.Second)
	for {
		select {
		case e := <-events:
			switch e.Kind {
			case EventBackgroundTasks:
				if len(e.Tasks) == 1 && e.Tasks[0].ToolID == "spawn" {
					observed = true
				}
			case EventToolEnd:
				if e.ToolID == "spawn" && e.ToolDetail == "mock child result" {
					result = true
				}
			case EventError:
				t.Fatal(e.Err)
			case EventDone:
				if !observed || !result {
					t.Fatalf("child observed %v, result %v", observed, result)
				}
				return
			}
		case <-timeout:
			t.Fatal("child not released")
		}
	}
}

func TestCodexChildOwnershipAndCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name, parent, status   string
		fallback, done, failed bool
	}{
		{"active", "mock", "active", false, false, false},
		{"foreign", "other", "idle", false, true, true},
		{"legacy", "mock", "idle", true, true, false},
		{"missing parent in fallback", "mock", "idle", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := 0
			c := codexTerminals{rpc: func(_ context.Context, method string, _ any) (codexRPCMessage, error) {
				reads++
				switch method {
				case "thread/read":
					if reads == 1 {
						return codexRPCMessage{Result: json.RawMessage(fmt.Sprintf(`{"thread":{"id":"child","parentThreadId":%q,"status":{"type":%q}}}`, tc.parent, tc.status))}, nil
					}
					parent := `"parentThreadId":"mock",`
					if tc.failed {
						parent = ""
					}
					return codexRPCMessage{Result: json.RawMessage(`{"thread":{"id":"child",` + parent + `"turns":[{"status":"completed","items":[{"type":"agentMessage","text":"mock legacy result"}]}]}}`)}, nil
				case "thread/turns/list":
					return codexRPCMessage{Error: &acpRPCError{Code: -32601}}, nil
				default:
					t.Fatalf("unexpected method %s", method)
					return codexRPCMessage{}, nil
				}
			}}
			e, done := c.readChild(t.Context(), "mock", "child", BackgroundTask{ToolID: "mock-tool"})
			if tc.done != done || tc.failed != e.ToolError || (reads > 1) != tc.fallback || (e.ToolDetail != "") != (tc.done && !tc.failed) {
				t.Fatalf("reads %d, done %v, failed %v, output %q", reads, done, e.ToolError, e.ToolDetail)
			}
		})
	}
}

func TestClaudeSchedules(t *testing.T) {
	parse := claudeParserForSession(RunRequest{Provider: ProviderClaude, MonitorTasks: true})
	var tasks []BackgroundTask
	feed := func(lines ...string) {
		for _, line := range lines {
			parse(line, func(e Event) {
				if e.Kind == EventBackgroundTasks {
					tasks = e.Tasks
				}
			})
		}
	}
	tool := func(name, input, result string) {
		feed(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"mock-tool","name":"`+name+`","input":`+input+`}]}}`, `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"mock-tool"}]},"tool_use_result":`+result+`}`)
	}
	tool("CronCreate", `{"prompt":"mock reminder"}`, `{"id":"job","recurring":false,"nextFireAt":1000}`)
	tool("CronCreate", `{"prompt":"mock repeat"}`, `{"id":"repeat","recurring":true,"nextFireAt":2000.5}`)
	feed(`{"type":"result"}`, `{"type":"system","subtype":"background_tasks_changed","tasks":[]}`, `{"type":"result"}`)
	if len(tasks) != 2 || tasks[0].Timer != "scheduled" || tasks[1].Timer != "cron" {
		t.Fatalf("lost schedules during follow-up: %v", tasks)
	}
	tool("CronDelete", `{"id":"job"}`, `{"id":"unrelated"}`)
	if len(tasks) != 2 {
		t.Fatal("mismatched delete acknowledged")
	}
	feed(`{"type":"command_lifecycle","state":"started","wakeup_source":"schedule_wakeup","written_at":"1970-01-01T00:00:01.100Z"}`)
	if len(tasks) != 2 || tasks[0].Timer != "fired" {
		t.Fatalf("wake must wait for result: %v", tasks)
	}
	feed(`{"type":"result"}`)
	if len(tasks) != 1 || tasks[0].Label != "mock repeat" {
		t.Fatalf("wrong schedule cleared: %v", tasks)
	}
	tool("CronDelete", `{"id":"repeat"}`, `{"id":"repeat"}`)
	if len(tasks) != 0 {
		t.Fatalf("deleted schedule remains: %v", tasks)
	}
	tool("ScheduleWakeup", `{"prompt":"mock loop"}`, `{"scheduledFor":3000}`)
	feed(`{"type":"result"}`, `{"type":"command_lifecycle","state":"started","wakeup_source":"loop_wakeup","scheduled_for":3000}`)
	if len(tasks) != 1 || tasks[0].Timer != "fired" {
		t.Fatalf("loop was not woken: %v", tasks)
	}
	tool("ScheduleWakeup", `{"prompt":"mock loop"}`, `{"scheduledFor":4000}`)
	feed(`{"type":"result"}`)
	if len(tasks) != 1 || tasks[0].Timer != "scheduled" {
		t.Fatalf("lost next wakeup: %v", tasks)
	}
	tool("ScheduleWakeup", `{"stop":true}`, `{"stopped":true}`)
	feed(`{"type":"system","subtype":"task_started","task_id":"mock-shell","is_backgrounded":true}`)
	if len(tasks) != 1 || tasks[0].ID != "mock-shell" {
		t.Fatalf("unexpected live tasks: %v", tasks)
	}
}

func TestACPBackgroundToolPhases(t *testing.T) {
	m := newACPTasks(RunRequest{Provider: ProviderKimi, MonitorTasks: true})
	m.observe(acpUpdate{SessionUpdate: "tool_call", ToolCallID: "mock", RawInput: json.RawMessage(`{"run_in_background":true}`)})
	m.observe(acpUpdate{SessionUpdate: "tool_call_update", ToolCallID: "mock", Status: "in_progress"})
	if !m.active() {
		t.Fatal("background input and progress can arrive separately")
	}
	m.observe(acpUpdate{SessionUpdate: "tool_call_update", ToolCallID: "mock", Status: "failed"})
	m.observe(acpUpdate{SessionUpdate: "tool_call", ToolCallID: "other", Status: "in_progress"})
	if m.active() {
		t.Fatal("unmarked foreground call must not hold a session open")
	}
}

func TestClaudeTaskSnapshot(t *testing.T) {
	parse := newClaudeParser()
	var updates [][]BackgroundTask
	for _, line := range []string{
		`{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"mock-job","description":"Mock job","status":"running"}]}`,
		`{"type":"system","subtype":"task_notification","task_id":"mock-job","status":"stopped"}`,
	} {
		parse(line, func(e Event) {
			if e.Kind == EventBackgroundTasks {
				updates = append(updates, e.Tasks)
			}
		})
	}
	if len(updates) != 2 || len(updates[0]) != 1 || updates[0][0].ID != "mock-job" || len(updates[1]) != 0 {
		t.Fatalf("stale Claude task after stop: %+v", updates)
	}
}

func TestHermesBackgroundProcess(t *testing.T) {
	root := t.TempDir()
	t.Setenv("COVE_TEST_ACP_HELPER", "1")
	t.Setenv("COVE_TEST_ACP_SCENARIO", "hermes_process")
	t.Setenv("HERMES_HOME", root)
	if err := os.MkdirAll(filepath.Join(root, "logs", "process-results"), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path, text string) {
		if err := os.WriteFile(filepath.Join(root, path), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("processes.json", `[{"session_id":"proc_ab12","parent_session_id":"acp-sess-101","command":"mock shell"},{"session_id":"proc_1234","parent_session_id":"other"}]`)
	write("logs/process-results/proc_ab12.json", `{"id":"proc_ab12","parent_session_id":"other","output":"unrelated"}`)
	req := RunRequest{Provider: ProviderHermes, ThreadID: "mock-thread", Prompt: "start", MonitorTasks: true, WorktreePath: root}
	pool := newACPSessionPool()
	defer pool.CloseAll()
	events := make(chan Event, 64)
	h, err := startACPWithPool(t.Context(), pool, os.Args[0], acpConfig{Args: []string{"-test.run=^TestHelperACPServer$"}}, req, func(e Event) { events <- e })
	if err != nil {
		t.Fatal(err)
	}
	defer h.Cancel()
	var live, output bool
	timeout := time.After(5 * time.Second)
	for {
		select {
		case e := <-events:
			switch e.Kind {
			case EventBackgroundTasks:
				if len(e.Tasks) > 0 {
					if len(e.Tasks) != 1 || e.Tasks[0].ID != "proc_ab12" {
						t.Fatal(e.Tasks)
					}
					live = true
					write("logs/process-results/proc_ab12.json", `{"id":"proc_ab12","parent_session_id":"acp-sess-101","output":"mock output","exit_code":2}`)
					write("processes.json", `[]`)
				}
			case EventToolEnd:
				if e.ToolDetail == "unrelated" {
					t.Fatal("wrong owner")
				}
				output = e.ToolDetail == "mock output" && e.ToolError
			case EventDone:
				if !live || !output {
					t.Fatalf("observed %v, got output %v", live, output)
				}
				return
			case EventError:
				t.Fatal(e.Err)
			}
		case <-timeout:
			t.Fatal("did not release Hermes")
		}
	}
}

func TestGrokConcurrentMonitors(t *testing.T) {
	req := RunRequest{Provider: ProviderGrok, MonitorTasks: true}
	tasks := newACPTasks(req)
	notify := grokACPConfig(req).Notification
	for i, kind := range []string{"task_backgrounded", "task_backgrounded", "task_completed", "task_completed"} {
		notify("x.ai/session_notification", "mock", json.RawMessage(`{"sessionId":"mock","update":{"sessionUpdate":"`+kind+`"}}`), tasks, func(Event) {})
		if got, want := len(tasks.tasks), []int{1, 2, 1, 0}[i]; got != want {
			t.Fatalf("step %d: %d live, want %d", i, got, want)
		}
	}
	for _, id := range []string{"mock-a", "mock-a", "mock-b"} {
		notify("x.ai/session_notification", "mock", json.RawMessage(`{"sessionId":"mock","_meta":{"eventId":"`+id+`"},"update":{"sessionUpdate":"task_backgrounded"}}`), tasks, func(Event) {})
	}
	if len(tasks.tasks) != 2 {
		t.Fatal("replayed event duplicated a monitor")
	}
}

func TestOhMyPiAsyncToolResult(t *testing.T) {
	m := newACPTasks(RunRequest{Provider: ProviderOhMyPi, MonitorTasks: true})
	u := acpUpdate{SessionUpdate: "tool_call_update", ToolCallID: "mock", Status: "completed", RawOutput: json.RawMessage(`{"details":{"async":{"state":"running","jobId":"mock-job","type":"bash"}}}`)}
	m.observe(u)
	if !m.active() {
		t.Fatal("tool returned before its background job finished")
	}
	u.RawOutput = json.RawMessage(`{"details":{"async":{"state":"completed","jobId":"mock-job","type":"bash"}}}`)
	m.observe(u)
	if m.active() {
		t.Fatal("job completion did not release the worker")
	}
}

func TestQwenTimerAndActiveTurn(t *testing.T) {
	t.Setenv("COVE_TEST_ACP_HELPER", "1")
	t.Setenv("COVE_TEST_ACP_SCENARIO", "qwen_tasks")
	req := RunRequest{Provider: ProviderQwen, ThreadID: "mock-thread", WorktreePath: t.TempDir(), MonitorTasks: true, Prompt: "mock schedule"}
	pool := newACPSessionPool()
	defer pool.CloseAll()
	events := make(chan Event, 32)
	h, err := startACPWithPool(t.Context(), pool, os.Args[0], acpConfig{Args: []string{"-test.run=^TestHelperACPServer$"}}, req, func(e Event) { events <- e })
	if err != nil {
		t.Fatal(err)
	}
	defer h.Cancel()
	var scheduled, result bool
	var notices int
	timeout := time.After(6 * time.Second)
	for {
		select {
		case e := <-events:
			switch e.Kind {
			case EventError:
				t.Fatal(e.Err)
			case EventBackgroundTasks:
				if len(e.Tasks) == 1 && e.Tasks[0].Timer == "scheduled" && e.Tasks[0].Label == "mock reminder" {
					scheduled = true
				}
				if len(e.Tasks) == 0 && !result {
					t.Fatal("released before the scheduled turn completed")
				}
			case EventText:
				if e.Text == "mock notice" || e.Text == "\n\nmock notice" {
					notices++
				}
				result = e.Text == "mock result"
			case EventDone:
				if notices != 1 {
					t.Fatalf("got %d notifications for a single completed task", notices)
				}
				if !scheduled || !result {
					t.Fatalf("scheduled %v, result %v", scheduled, result)
				}
				return
			}
		case <-timeout:
			t.Fatal("Qwen session did not settle")
		}
	}
}

func TestACPBackgroundTasks(t *testing.T) {
	for _, provider := range []Provider{ProviderGrok, ProviderHermes, ProviderMiMoCode, ProviderKimi, ProviderQwen, ProviderAntigravity, ProviderDSH, ProviderDroid, ProviderCopilot, ProviderKiro, ProviderCline, ProviderCursor, ProviderOhMyPi, ProviderCodeBuddy} {
		t.Run(string(provider), func(t *testing.T) {
			t.Setenv("COVE_TEST_ACP_HELPER", "1")
			t.Setenv("HERMES_HOME", t.TempDir())
			t.Setenv("COVE_TEST_ACP_SCENARIO", "background_tool")
			req := RunRequest{Provider: provider, ThreadID: "mock-thread", Prompt: "start", MonitorTasks: true, WorktreePath: t.TempDir()}
			pool := newACPSessionPool()
			defer pool.CloseAll()
			cfg := acpConfig{}
			if provider == ProviderGrok {
				cfg = grokACPConfig(req)
				req.ThreadID = ""
				t.Setenv("COVE_TEST_ACP_SCENARIO", "background_grok")
			}
			cfg.Args = []string{"-test.run=^TestHelperACPServer$"}
			events := make(chan Event, 64)
			h, err := startACPWithPool(t.Context(), pool, os.Args[0], cfg, req, func(e Event) { events <- e })
			if err != nil {
				t.Fatal(err)
			}
			defer h.Cancel()
			var sent, result, live bool
			timeout := time.After(5 * time.Second)
			for {
				select {
				case e := <-events:
					switch e.Kind {
					case EventBackgroundTasks:
						live = len(e.Tasks) == 1
					case EventTurnCompleted:
						if live && !sent {
							sent = h.Steer("follow up", nil)
							if !sent {
								t.Fatal("cannot send follow up")
							}
						}
					case EventText:
						result = e.Text == "mock result"
					case EventDone:
						if !sent || !result || live {
							t.Fatalf("sent %v, result %v, live %v", sent, result, live)
						}
						return
					case EventError:
						t.Fatal(e.Err)
					}
				case <-timeout:
					t.Fatal("did not finish")
				}
			}
		})
	}
}

func TestClaudeTaskWire(t *testing.T) {
	if os.Getenv("COVE_TEST_CLAUDE_TASKS") != "1" {
		return
	}
	in := json.NewDecoder(os.Stdin)
	var frame json.RawMessage
	if in.Decode(&frame) != nil {
		os.Exit(91)
	}
	fmt.Println(`{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"mock-job","description":"Mock job"}]}`)
	fmt.Println(`{"type":"result","result":"Mock reply"}`)
	var stop struct {
		RequestID string `json:"request_id"`
		Request   struct {
			Subtype string
			TaskID  string `json:"task_id"`
		}
	}
	if in.Decode(&stop) != nil || stop.Request.Subtype != "stop_task" || stop.Request.TaskID != "mock-job" {
		os.Exit(92)
	}
	fmt.Printf(`{"type":"control_response","response":{"subtype":"error","request_id":%q,"error":"Mock failure"}}`+"\n", stop.RequestID)
	fmt.Println(`{"type":"system","subtype":"task_notification","task_id":"mock-job","status":"completed"}`)
	if in.Decode(&frame) == nil {
		os.Exit(93)
	}
	os.Exit(0)
}

func TestClaudeTaskStopFailure(t *testing.T) {
	t.Setenv("COVE_TEST_CLAUDE_TASKS", "1")
	events := make(chan Event, 16)
	req := RunRequest{Provider: ProviderClaude, WorktreePath: t.TempDir(), MonitorTasks: true}
	h, err := startClaudeStreamWithArgs(t.Context(), os.Args[0], []string{"-test.run=^TestClaudeTaskWire$"}, req, func(e Event) { events <- e })
	if err != nil {
		t.Fatal(err)
	}
	defer h.Cancel()
	var reported, cleared bool
	timeout := time.After(5 * time.Second)
	for {
		select {
		case e := <-events:
			switch e.Kind {
			case EventTurnCompleted:
				if h.StopTask("mock-other") || !h.StopTask("mock-job") {
					t.Fatal("stop scope")
				}
			case EventStatus:
				reported = e.StatusKey == "chat.stopTaskFailed"
			case EventBackgroundTasks:
				cleared = len(e.Tasks) == 0
			case EventDone:
				if !reported || !cleared {
					t.Fatalf("stop failure reported %v, task cleared %v", reported, cleared)
				}
				return
			}
		case <-timeout:
			t.Fatal("monitor did not settle")
		}
	}
}

func TestClaudeFollowUpResult(t *testing.T) {
	parse := newClaudeParser()
	var texts []string
	for _, s := range []string{
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Mock first"}]}}`,
		`{"type":"result","result":"Mock first"}`,
		`{"type":"result","result":"Mock follow-up"}`,
	} {
		parse(s, func(e Event) {
			if e.Kind == EventText {
				texts = append(texts, e.Text)
			}
		})
	}
	if len(texts) != 2 || texts[1] != "Mock follow-up" {
		t.Fatalf("lost follow-up: %v", texts)
	}
}
