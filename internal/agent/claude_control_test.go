package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The fake print process stays open until the parent closes stdin after result.
func TestClaudePrintWire(t *testing.T) {
	if os.Getenv("COVE_TEST_CLAUDE_PRINT") != "1" {
		return
	}
	var frame struct {
		Type    string `json:"type"`
		Message struct {
			Content []struct {
				Type   string `json:"type"`
				Text   string `json:"text"`
				Source struct {
					Type      string `json:"type"`
					MediaType string `json:"media_type"`
					Data      []byte `json:"data"`
				} `json:"source"`
			} `json:"content"`
		} `json:"message"`
	}
	input := json.NewDecoder(os.Stdin)
	imageExpected := os.Getenv("COVE_TEST_CLAUDE_IMAGE") == "1"
	contentCount := 1
	if imageExpected {
		contentCount = 2
	}
	if input.Decode(&frame) != nil || frame.Type != "user" || len(frame.Message.Content) != contentCount ||
		frame.Message.Content[0].Type != "text" || frame.Message.Content[0].Text != "Synthetic prompt" {
		os.Exit(91)
	}
	if imageExpected {
		image := frame.Message.Content[1]
		if image.Type != "image" || image.Source.Type != "base64" || image.Source.MediaType != "image/png" ||
			string(image.Source.Data) != "\x89PNG\r\n\x1a\nsynthetic" {
			os.Exit(94)
		}
	}
	_, _ = os.Stdout.WriteString("{\"type\":\"result\",\"subtype\":\"success\",\"result\":\"Synthetic reply\"}\n")
	var extra json.RawMessage
	if input.Decode(&extra) == nil {
		os.Exit(92)
	}
	os.Exit(0)
}

func TestClaudePrintClosesInputAfterResult(t *testing.T) {
	t.Run("text", func(t *testing.T) { testClaudePrint(t, false) })
	t.Run("image", func(t *testing.T) { testClaudePrint(t, true) })
}

func testClaudePrint(t *testing.T, includeImage bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	t.Setenv("COVE_TEST_CLAUDE_PRINT", "1")
	events := make(chan Event, 16)
	req := RunRequest{
		Provider: ProviderClaude, Prompt: "Synthetic prompt", WorktreePath: t.TempDir(),
	}
	if includeImage {
		t.Setenv("COVE_TEST_CLAUDE_IMAGE", "1")
		path := filepath.Join(req.WorktreePath, "synthetic.png")
		if err := os.WriteFile(path, []byte("\x89PNG\r\n\x1a\nsynthetic"), 0o600); err != nil {
			t.Fatal(err)
		}
		req.Images = []string{path}
	}
	handle, err := startClaudeStreamWithArgs(ctx, os.Args[0], []string{"-test.run=^TestClaudePrintWire$"}, req, func(ev Event) { events <- ev })
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Cancel()
	select {
	case <-handle.Done():
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	close(events)
	var text string
	for ev := range events {
		switch ev.Kind {
		case EventError:
			t.Fatal(ev.Err)
		case EventText:
			text += ev.Text
		}
	}
	if text != "Synthetic reply" {
		t.Fatalf("reply = %q", text)
	}
}

func TestClaudeControlCancelApprovalWire(t *testing.T) {
	if os.Getenv("COVE_TEST_CLAUDE_CANCEL_PERM") != "1" {
		return
	}
	input := json.NewDecoder(os.Stdin)
	var first json.RawMessage
	if input.Decode(&first) != nil {
		os.Exit(91)
	}
	// Send a can_use_tool approval request, cancel it, then send a second request
	// so the turn remains active while the parent attempts a late ResolveApproval on req-perm-1.
	_, _ = os.Stdout.WriteString(`{"type":"control_request","request_id":"req-perm-1","request":{"subtype":"can_use_tool","tool_name":"Bash","tool_use_id":"tu-1","input":{"command":"echo first"}}}` + "\n")
	_, _ = os.Stdout.WriteString(`{"type":"control_cancel_request","request_id":"req-perm-1"}` + "\n")
	_, _ = os.Stdout.WriteString(`{"type":"control_request","request_id":"req-perm-2","request":{"subtype":"can_use_tool","tool_name":"Bash","tool_use_id":"tu-2","input":{"command":"echo second"}}}` + "\n")

	for {
		var msg struct {
			Type     string `json:"type"`
			Response struct {
				RequestID string `json:"request_id"`
			} `json:"response"`
		}
		if err := input.Decode(&msg); err != nil {
			os.Exit(93)
		}
		if msg.Type == "control_response" {
			if msg.Response.RequestID == "req-perm-1" {
				os.Exit(95)
			}
			if msg.Response.RequestID == "req-perm-2" {
				_, _ = os.Stdout.WriteString(`{"type":"result","subtype":"success","result":"Cancelled cleanly"}` + "\n")
				break
			}
		}
	}
	var extra json.RawMessage
	for input.Decode(&extra) == nil {
	}
	os.Exit(0)
}

func TestClaudeControlCancelRequestCancelsPendingApproval(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	t.Setenv("COVE_TEST_CLAUDE_CANCEL_PERM", "1")

	approvalIDs := make(chan string, 4)
	events := make(chan Event, 16)
	req := RunRequest{Provider: ProviderClaude, Prompt: "Synthetic prompt", WorktreePath: t.TempDir()}
	handle, err := startClaudeStreamWithArgs(ctx, os.Args[0], []string{"-test.run=^TestClaudeControlCancelApprovalWire$"}, req, func(ev Event) {
		if ev.Kind == EventApproval {
			approvalIDs <- ev.ApprovalID
		}
		events <- ev
	})
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Cancel()

	var firstID, secondID string
	for _, dst := range []*string{&firstID, &secondID} {
		select {
		case *dst = <-approvalIDs:
		case <-ctx.Done():
			t.Fatal("timed out waiting for EventApproval")
		}
	}

	// By the time req-perm-2 arrives, control_cancel_request for req-perm-1 has already
	// been processed on stdout while the turn is still live.
	if handle.ResolveApproval(firstID, ApprovalAllowOnce) {
		t.Fatalf("ResolveApproval(%q) returned true after control_cancel_request", firstID)
	}
	if !handle.ResolveApproval(secondID, ApprovalAllowOnce) {
		t.Fatalf("ResolveApproval(%q) returned false for live approval", secondID)
	}

	select {
	case <-handle.Done():
	case <-ctx.Done():
		t.Fatal("timed out waiting for handle.Done()")
	}
	close(events)

	var gotText string
	for ev := range events {
		if ev.Kind == EventError {
			t.Fatalf("unexpected error (e.g. stale control_response): %s", ev.Err)
		}
		if ev.Kind == EventText {
			gotText += ev.Text
		}
	}
	if gotText != "Cancelled cleanly" {
		t.Fatalf("text = %q, want %q", gotText, "Cancelled cleanly")
	}
}

func TestClaudeSteerWire(t *testing.T) {
	if os.Getenv("COVE_TEST_STEER") == "" {
		return
	}
	in := json.NewDecoder(os.Stdin)
	var initial json.RawMessage
	var absorbed, queued struct{ UUID string }
	if in.Decode(&initial) != nil || in.Decode(&absorbed) != nil || in.Decode(&queued) != nil {
		os.Exit(91)
	}
	start := func(id string) {
		json.NewEncoder(os.Stdout).Encode(map[string]string{"type": "command_lifecycle", "state": "started", "command_uuid": id})
	}
	printFrame := func(line string) { _, _ = os.Stdout.WriteString(line + "\n") }
	legacy := os.Getenv("COVE_TEST_STEER") == "legacy"
	if legacy {
		printFrame(`{"type":"result","result":"initial"}`)
	} else {
		start("unrelated")
		start(absorbed.UUID)
		start(absorbed.UUID)
	}
	printFrame(`{"type":"result","result":"first"}`)
	if !legacy {
		start(queued.UUID)
	}
	printFrame(`{"type":"system","subtype":"status","status":"requesting"}`)
	// A real queued turn must still be able to request input after the first result.
	printFrame(`{"type":"control_request","request_id":"mock","request":{"subtype":"unknown"}}`)
	var response struct{ Type string }
	if in.Decode(&response) != nil || response.Type != "control_response" {
		os.Exit(92)
	}
	printFrame(`{"type":"result","result":"second"}`)
	if in.Decode(&initial) == nil {
		os.Exit(93)
	}
	os.Exit(0)
}

func TestClaudeSteerCompletion(t *testing.T) {
	t.Run("absorbed and queued", func(t *testing.T) { testClaudeSteers(t, "mixed", 2) })
	t.Run("without lifecycle", func(t *testing.T) { testClaudeSteers(t, "legacy", 3) })
}

func testClaudeSteers(t *testing.T, mode string, want int) {
	t.Helper()
	t.Setenv("COVE_TEST_STEER", mode)
	events := make(chan Event, 16)
	req := RunRequest{Provider: ProviderClaude, WorktreePath: t.TempDir(), Prompt: "start", MonitorTasks: true}
	h, err := startClaudeStreamWithArgs(t.Context(), os.Args[0], []string{"-test.run=^TestClaudeSteerWire$"}, req, func(e Event) { events <- e })
	if err != nil {
		t.Fatal(err)
	}
	defer h.Cancel()
	if !h.Steer("first", nil) || !h.Steer("second", nil) {
		t.Fatal("steer rejected")
	}
	timeout := time.After(5 * time.Second)
	results := 0
	for {
		select {
		case e := <-events:
			switch e.Kind {
			case EventError:
				t.Fatal(e.Err)
			case EventTurnCompleted:
				results++
			case EventDone:
				if results != want {
					t.Fatalf("got %d results, want %d", results, want)
				}
				return
			}
		case <-timeout:
			t.Fatalf("still running after %d results", results)
		}
	}
}
