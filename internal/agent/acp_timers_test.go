package agent

import (
	"encoding/json"
	"testing"
)

func TestAntigravitySessionTimers(t *testing.T) {
	timers := SessionTimers{provider: ProviderAntigravity, session: "chat"}
	start := acpUpdate{SessionUpdate: "tool_call", ToolCallID: "a", Title: "schedule", RawInput: json.RawMessage(`{"DurationSeconds":120,"Prompt":"Check build"}`)}
	timers.update("chat", start)
	end := acpUpdate{SessionUpdate: "tool_call_update", ToolCallID: "a", Status: "completed", RawOutput: json.RawMessage(`{"output_for_prompt":"Tool is running as a background task with task id: task-1"}`)}
	timers.update("other", end)
	if got, _ := timers.Snapshot(); len(got) != 0 {
		t.Fatal("unconfirmed timer")
	}
	timers.update("chat", end)
	start.ToolCallID, end.ToolCallID = "b", "b"
	start.RawInput = json.RawMessage(`{"CronExpression":"*/5 * * * *","Prompt":"Check reviews"}`)
	end.RawOutput = json.RawMessage(`{"taskId":"task-2"}`)
	timers.update("chat", start)
	timers.update("chat", end)
	got, _ := timers.Snapshot()
	if len(got) != 2 || !got[0].Once || got[0].ID != "task-1" || got[0].Next.IsZero() || got[1].Rule != "*/5 * * * *" {
		t.Fatalf("timers: %+v", got)
	}
	timers.update("chat", acpUpdate{SessionUpdate: "tool_call", ToolCallID: "c", Title: "manage_task", RawInput: json.RawMessage(`{"Action":"kill","TaskId":"task-2"}`), Status: "completed"})
	if got, _ := timers.Snapshot(); len(got) != 1 || got[0].Name != "Check build" {
		t.Fatalf("after kill: %+v", got)
	}
}

func TestQwenSessionTimers(t *testing.T) {
	timers := SessionTimers{provider: ProviderQwen, session: "chat"}
	timers.update("other", acpUpdate{SessionUpdate: "tool_call", ToolCallID: "call", Name: "cron_delete"})
	update := func(data string) {
		var u acpUpdate
		if err := json.Unmarshal([]byte(data), &u); err != nil {
			t.Fatal(err)
		}
		timers.update("chat", u)
	}
	update(`{"sessionUpdate":"tool_call","toolCallId":"call","_meta":{"toolName":"cron_create"},"rawInput":{"cron":"*/5 * * * *","prompt":"Check CI"}}`)
	update(`{"sessionUpdate":"tool_call_update","toolCallId":"call","status":"completed","rawOutput":"Scheduled job1 (every five minutes)"}`)
	update(`{"sessionUpdate":"tool_call","toolCallId":"other","name":"cron_create","rawInput":{"cron":"0 * * * *","prompt":"Other","durable":true},"status":"completed","rawOutput":"Scheduled global (hourly)"}`)
	update(`{"sessionUpdate":"tool_call","toolCallId":"failed","name":"cron_create","status":"failed","rawInput":{"cron":"0 * * * *"},"rawOutput":"Scheduled bad (hourly)"}`)
	update(`{"sessionUpdate":"tool_call","toolCallId":"loop","name":"loop_wakeup","rawInput":{"reason":"Check logs"},"status":"completed","rawOutput":"Loop wakeup w1 scheduled for 2099-05-01T10:00:00.000Z — Check logs"}`)
	jobs, changed := timers.Snapshot()
	if len(jobs) != 2 || !jobs[0].Once || jobs[0].Next.Year() != 2099 || jobs[1].ID != "job1" || jobs[1].Name != "Check CI" {
		t.Fatalf("unexpected timers: %+v", jobs)
	}
	update(`{"sessionUpdate":"tool_call","toolCallId":"delete","name":"cron_delete","rawInput":{"id":"job1"},"status":"completed","rawOutput":"Cancelled job1"}`)
	select {
	case <-changed:
	default:
		t.Fatal("did not notify observer")
	}
	if got, _ := timers.Snapshot(); len(got) != 1 || got[0].Name != "Check logs" || len(jobs) != 2 {
		t.Fatalf("after cancellation: %+v", got)
	}
}
