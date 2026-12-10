package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestClaudeQuestionControl(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wire bytes.Buffer
	replies := make(chan json.RawMessage, 2)
	controller := &claudeControl{
		ctx: ctx, approvals: make(map[string]chan ApprovalDecision), questions: make(map[string]*questionRequest),
		write: func(frame any) error {
			raw, err := json.Marshal(frame)
			if err == nil {
				replies <- raw
			}
			return err
		},
	}
	wire.WriteString(`{"type":"control_request","request_id":"mock-question","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion","input":{"questions":[{"question":"Which color?","options":[{"label":"Amber (Recommended)"},{"label":"Blue"}]}]}}}`)
	if !controller.line(wire.String(), func(ev Event) {
		if ev.Kind != EventQuestions || !ev.Questions[0].Options[0].Recommended {
			t.Fatalf("unexpected question event: %+v", ev)
		}
		if !ev.QuestionRequest.Reply([]QuestionAnswer{{Selected: []int{0}}}) {
			t.Fatal("question did not accept the selected option")
		}
	}) {
		t.Fatal("control request reached the text parser")
	}
	waitReply := func() struct {
		Response struct {
			ID       string `json:"request_id"`
			Decision struct {
				Behavior string `json:"behavior"`
				Input    struct {
					Answers map[string]string `json:"answers"`
				} `json:"updatedInput"`
			} `json:"response"`
		} `json:"response"`
	} {
		var frame struct {
			Response struct {
				ID       string `json:"request_id"`
				Decision struct {
					Behavior string `json:"behavior"`
					Input    struct {
						Answers map[string]string `json:"answers"`
					} `json:"updatedInput"`
				} `json:"response"`
			} `json:"response"`
		}
		select {
		case raw := <-replies:
			if err := json.Unmarshal(raw, &frame); err != nil {
				t.Fatal(err)
			}
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for control response")
		}
		return frame
	}
	question := waitReply()
	if question.Response.ID != "mock-question" || question.Response.Decision.Behavior != "allow" ||
		question.Response.Decision.Input.Answers["Which color?"] != "Amber (Recommended)" {
		t.Fatalf("unexpected question response: %+v", question)
	}

	controller.line(`{"type":"control_request","request_id":"mock-approval","request":{"subtype":"can_use_tool","tool_name":"Write","tool_use_id":"mock-tool","input":{"file_path":"sample.txt","content":"sample"}}}`, func(ev Event) {
		if ev.Kind != EventApproval || controller.resolveApproval(ev.ApprovalID, ApprovalAllowAlways) ||
			!controller.resolveApproval(ev.ApprovalID, ApprovalDeny) {
			t.Fatalf("unexpected approval handling: %+v", ev)
		}
	})
	approval := waitReply()
	if approval.Response.ID != "mock-approval" || approval.Response.Decision.Behavior != "deny" {
		t.Fatalf("unexpected approval response: %+v", approval)
	}
}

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
	handle, err := startSubprocess(ctx, os.Args[0], []string{"-test.run=^TestClaudePrintWire$", "--", "--input-format"}, req, newClaudeParser(), func(ev Event) { events <- ev })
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
