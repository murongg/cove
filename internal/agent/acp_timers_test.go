package agent

import (
	"encoding/json"
	"testing"
)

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
