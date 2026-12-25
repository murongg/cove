package agent

import "testing"

func TestClaudeSessionTitleChanged(t *testing.T) {
	parse := newClaudeParser()
	var sessions []string
	var titles []Event
	for _, line := range []string{
		`{"type":"system","subtype":"init","session_id":"main"}`,
		`{"type":"system","subtype":"session_title_changed","session_id":"main","title":"  Repair fixture parser  ","uuid":"event-1","written_at":"2026-01-01T00:00:00Z"}`,
		`{"type":"system","subtype":"session_title_changed","session_id":"main","title":"  "}`,
		`{"type":"system","subtype":"session_title_changed","session_id":"child","parent_tool_use_id":"agent-1","title":"Inspect fixtures"}`,
		`{"type":"system","subtype":"task_notification","task_id":"task-1","summary":"Task complete","title":"Task title"}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"tool-1","name":"Artifact","input":{"title":"Preview"}}]}}`,
	} {
		parse(line, func(ev Event) {
			switch ev.Kind {
			case EventSession:
				sessions = append(sessions, ev.SessionID)
			case EventSessionInfo:
				titles = append(titles, ev)
			case EventStatus:
				t.Errorf("unexpected status: %q", ev.Text)
			}
		})
	}
	if len(sessions) != 1 || sessions[0] != "main" {
		t.Errorf("expected only the initial session binding, got %v", sessions)
	}
	if len(titles) != 1 || titles[0].SessionID != "main" || titles[0].SessionTitle != "Repair fixture parser" {
		t.Fatalf("unexpected session title updates: %+v", titles)
	}
}

func TestClaudeParserContextUsedUsesLastMainCall(t *testing.T) {
	parse := newClaudeParser()
	var usages []*UsageStats
	for _, line := range []string{
		`{"type":"system","subtype":"init","session_id":"sess-1"}`,
		// API call 1 (main)
		`{"type":"stream_event","event":{"type":"message_start","message":{"usage":{"input_tokens":10,"cache_read_input_tokens":0,"cache_creation_input_tokens":1000}}}}`,
		`{"type":"assistant","message":{"usage":{"input_tokens":10,"cache_read_input_tokens":0,"cache_creation_input_tokens":1000,"output_tokens":50},"content":[{"type":"tool_use","id":"t1","name":"Read","input":{"file_path":"a.go"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]}}`,
		// API call 2 (main)
		`{"type":"stream_event","event":{"type":"message_start","message":{"usage":{"input_tokens":10,"cache_read_input_tokens":1000,"cache_creation_input_tokens":200}}}}`,
		`{"type":"assistant","message":{"usage":{"input_tokens":10,"cache_read_input_tokens":1000,"cache_creation_input_tokens":200,"output_tokens":80},"content":[{"type":"tool_use","id":"sub1","name":"Agent","input":{"description":"sub"}}]}}`,
		// Subagent call must NOT overwrite main session's context occupancy
		`{"type":"stream_event","parent_tool_use_id":"sub1","event":{"type":"message_start","message":{"usage":{"input_tokens":5,"cache_read_input_tokens":50,"cache_creation_input_tokens":0}}}}`,
		`{"type":"assistant","parent_tool_use_id":"sub1","message":{"usage":{"input_tokens":5,"cache_read_input_tokens":50,"cache_creation_input_tokens":0,"output_tokens":20},"content":[{"type":"text","text":"sub done"}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"sub1","content":"sub done"}]}}`,
		// API call 3 (main, final call of the turn)
		`{"type":"stream_event","event":{"type":"message_start","message":{"usage":{"input_tokens":12,"cache_read_input_tokens":1200,"cache_creation_input_tokens":90}}}}`,
		`{"type":"assistant","message":{"usage":{"input_tokens":12,"cache_read_input_tokens":1200,"cache_creation_input_tokens":90,"output_tokens":100},"content":[{"type":"text","text":"done"}]}}`,
		// Synthetic assistant event must NOT overwrite context occupancy
		`{"type":"assistant","isSynthetic":true,"message":{"usage":{"input_tokens":1,"cache_read_input_tokens":0,"cache_creation_input_tokens":0},"content":[{"type":"text","text":"synthetic"}]}}`,
		// Cumulative result across the turn (exceeds contextWindow if treated as ContextUsed)
		`{"type":"result","subtype":"success","total_cost_usd":1.25,"usage":{"input_tokens":32,"cache_read_input_tokens":2200,"cache_creation_input_tokens":1290,"output_tokens":230},"modelUsage":{"mock-model":{"contextWindow":2000}}}`,
	} {
		parse(line, func(ev Event) {
			if ev.Kind == EventUsage && ev.Usage != nil {
				usages = append(usages, ev.Usage)
			}
		})
	}
	if len(usages) != 1 {
		t.Fatalf("expected 1 usage event, got %d", len(usages))
	}
	got := usages[0]
	wantContext := 12 + 1200 + 90
	wantTotal := 32 + 2200 + 1290 + 230
	if got.ContextUsed != wantContext {
		t.Fatalf("ContextUsed = %d, want %d (last main call, not cumulative %d)", got.ContextUsed, wantContext, 32+2200+1290)
	}
	if got.TotalTokens != wantTotal {
		t.Fatalf("TotalTokens = %d, want %d", got.TotalTokens, wantTotal)
	}
	if got.ContextWindow != 2000 || got.CostUSD != 1.25 {
		t.Fatalf("unexpected window/cost: %+v", got)
	}
}

func TestClaudeParserContextUsedFromMessageStartAndResetsPerTurn(t *testing.T) {
	parse := newClaudeParser()
	var usages []*UsageStats
	for _, line := range []string{
		// Turn 1: usage only appears in stream_event message_start
		`{"type":"stream_event","event":{"type":"message_start","message":{"usage":{"input_tokens":4,"cache_read_input_tokens":600,"cache_creation_input_tokens":40}}}}`,
		`{"type":"result","subtype":"success","usage":{"input_tokens":8,"cache_read_input_tokens":1200,"cache_creation_input_tokens":80,"output_tokens":50},"modelUsage":{"mock-model":{"contextWindow":10000}}}`,
		// Turn 2: no per-call usage emitted -> falls back cleanly to turn 2's result.usage (does not leak turn 1)
		`{"type":"result","subtype":"success","usage":{"input_tokens":100,"cache_read_input_tokens":200,"cache_creation_input_tokens":0,"output_tokens":25},"modelUsage":{"mock-model":{"contextWindow":10000}}}`,
	} {
		parse(line, func(ev Event) {
			if ev.Kind == EventUsage && ev.Usage != nil {
				usages = append(usages, ev.Usage)
			}
		})
	}
	if len(usages) != 2 {
		t.Fatalf("expected 2 usage events, got %d", len(usages))
	}
	if usages[0].ContextUsed != 644 || usages[0].TotalTokens != 1338 {
		t.Fatalf("turn 1 usage = %+v, want ContextUsed=644 TotalTokens=1338", usages[0])
	}
	if usages[1].ContextUsed != 300 || usages[1].TotalTokens != 325 {
		t.Fatalf("turn 2 usage = %+v, want ContextUsed=300 TotalTokens=325", usages[1])
	}
}
