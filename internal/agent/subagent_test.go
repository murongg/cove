package agent

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestClaudeChildStreamIsolation(t *testing.T) {
	parse := newClaudeParser()
	var parent, child, session string
	for _, line := range []string{
		`{"type":"system","subtype":"init","session_id":"mock-root"}`,
		`{"type":"stream_event","session_id":"mock-child","parent_tool_use_id":"mock-worker","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"child"}}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"parent"}]}}`,
		`{"type":"assistant","parent_tool_use_id":"mock-worker","message":{"content":[{"type":"text","text":"child"}]}}`,
	} {
		parse(line, func(e Event) {
			switch e.Kind {
			case EventSession:
				session = e.SessionID
			case EventText:
				parent += e.Text
			case EventToolUpdate:
				if e.ToolID == "mock-worker" {
					child = e.ToolDetail
				}
			}
		})
	}
	if parent != "parent" || child != "child" || session != "mock-root" {
		t.Fatalf("root %q child %q session %q", parent, child, session)
	}
}

func TestCodexWorkerSummary(t *testing.T) {
	ev, ok := codexRichTool(&codexItem{ID: "worker", Type: "collab_tool_call", AgentsStates: json.RawMessage(`{"mock-child":{"status":"completed","message":"Mock result"}}`)}, EventToolEnd)
	if !ok || strings.Contains(ev.ToolDetail, "{") || !strings.Contains(ev.ToolDetail, "Mock result") {
		t.Fatalf("worker details %q", ev.ToolDetail)
	}
}
