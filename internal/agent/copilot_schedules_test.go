package agent

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCopilotSessionSchedules(t *testing.T) {
	root := t.TempDir()
	t.Setenv("COPILOT_HOME", root)
	dir := filepath.Join(root, "session-state", "chat")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const log = `{"type":"session.start","data":{"sessionId":"chat"}}
{"type":"session.schedule_created","timestamp":"2099-01-01T12:00:00Z","data":{"id":1,"prompt":"Internal","displayPrompt":"Check CI","intervalMs":300000,"recurring":true}}
{"type":"session.schedule_created","data":{"id":2,"prompt":"Removed","at":2200000000000}}
{"type":"session.schedule_cancelled","data":{"id":2}}
{"type":"session.schedule_created","data":{"id":3,"prompt":"Loop","selfPaced":true}}
{"type":"session.schedule_rearmed","data":{"id":3,"nextRunAt":2200000000000}}
{"type":"session.schedule_created","data":{"id":4,"prompt":"Past","at":1}}
{"type":"session.schedule_created","agentId":"child","data":{"id":5,"at":2200000000000}}
{"type":"session.schedule_created","timestamp":"2099-01-01T12:00:00Z","data":{"id":6,"prompt":"Check again","intervalMs":60000,"recurring":false}}
{"type":"session.schedule_`
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), []byte(log), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := ListSchedules(t.Context(), ProviderCopilot, "chat")
	if err != nil || len(got) != 3 || got[0].Name != "Loop" || got[0].Next.UnixMilli() != 2200000000000 || !got[1].Once || got[1].Next.Minute() != 1 || got[2].Interval != "5 min" || got[2].Name != "Check CI" {
		t.Fatalf("schedules: %+v, %v", got, err)
	}
	if jobs, _ := ListSchedules(t.Context(), ProviderCopilot, "../session-state/chat"); len(jobs) != 0 {
		t.Fatal("accepted a path as a session id")
	}
}
