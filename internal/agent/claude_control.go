package agent

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
)

type claudeControl struct {
	ctx        context.Context
	closeInput func()
	write      func(any) error
	mu         sync.Mutex
	approvals  map[string]chan ApprovalDecision
	questions  map[string]*questionRequest
}

func newClaudeControl(ctx context.Context, input io.WriteCloser) *claudeControl {
	var mu sync.Mutex
	encoder := json.NewEncoder(input)
	return &claudeControl{
		ctx:        ctx,
		closeInput: func() { _ = input.Close() },
		approvals:  make(map[string]chan ApprovalDecision),
		questions:  make(map[string]*questionRequest),
		write: func(v any) error {
			mu.Lock()
			defer mu.Unlock()
			return encoder.Encode(v)
		},
	}
}

func (c *claudeControl) prompt(text string, images []string) error {
	content := []map[string]any{{"type": "text", "text": text}}
	for _, path := range images {
		mime, data, err := readPromptImage(path)
		if err != nil {
			return err
		}
		content = append(content, map[string]any{
			"type": "image", "source": map[string]any{"type": "base64", "media_type": mime, "data": data},
		})
	}
	return c.write(map[string]any{
		"type": "user", "session_id": "", "parent_tool_use_id": nil,
		"message": map[string]any{"role": "user", "content": content},
	})
}

func (c *claudeControl) line(line string, emit func(Event)) bool {
	var frame struct {
		Type    string `json:"type"`
		ID      string `json:"request_id"`
		Request struct {
			Kind   string          `json:"subtype"`
			Tool   string          `json:"tool_name"`
			ToolID string          `json:"tool_use_id"`
			Input  json.RawMessage `json:"input"`
		} `json:"request"`
	}
	if json.Unmarshal([]byte(line), &frame) != nil {
		return false
	}
	switch frame.Type {
	case "result":
		// Streaming print mode waits for another user frame after each result.
		c.closeInput()
		return false
	case "control_cancel_request":
		if question := c.questions[frame.ID]; question != nil {
			question.cancel()
			delete(c.questions, frame.ID)
			emit(Event{Kind: EventQuestions})
		}
		return true
	case "control_request":
		req := frame.Request
		deny := map[string]any{"behavior": "deny", "message": "The user did not approve this tool call."}
		send := func(response any) {
			_ = c.write(map[string]any{"type": "control_response", "response": map[string]any{
				"subtype": "success", "request_id": frame.ID, "response": response,
			}})
		}
		if req.Kind != "can_use_tool" || frame.ID == "" {
			_ = c.write(map[string]any{"type": "control_response", "response": map[string]any{
				"subtype": "error", "request_id": frame.ID, "error": "Unsupported control request.",
			}})
			return true
		}
		if strings.EqualFold(req.Tool, "AskUserQuestion") {
			questions := ParseStructuredQuestions(req.Input)
			if len(questions) == 0 {
				send(deny)
				return true
			}
			for i := range questions {
				questions[i].Required = true
			}
			for id, question := range c.questions {
				if !question.Pending() {
					delete(c.questions, id)
				}
			}
			reply := newQuestionRequest(c.ctx, func(answers []QuestionAnswer) (any, bool) {
				if answers == nil {
					return deny, true
				}
				values, ok := claudeQuestionAnswers(questions, answers)
				if !ok {
					return nil, false
				}
				var input map[string]any
				if json.Unmarshal(req.Input, &input) != nil {
					return nil, false
				}
				input["answers"] = values
				return map[string]any{"behavior": "allow", "updatedInput": input}, true
			}, send)
			c.questions[frame.ID] = reply
			emit(Event{Kind: EventQuestions, Questions: questions, QuestionRequest: reply})
			return true
		}
		ch := make(chan ApprovalDecision, 1)
		c.mu.Lock()
		c.approvals[frame.ID] = ch
		c.mu.Unlock()
		event := buildACPApprovalEvent(frame.ID, "Claude Code", acpPermissionParams{
			ToolCall: acpPermissionToolCall{ToolCallID: req.ToolID, Name: req.Tool, RawInput: req.Input},
			Options:  []acpPermissionOption{{Kind: "allow_once", OptionID: "allow"}},
		}, "")
		emit(event)
		go func() {
			select {
			case decision := <-ch:
				response := deny
				if decision == ApprovalAllowOnce {
					response = map[string]any{"behavior": "allow", "updatedInput": req.Input}
				}
				send(response)
			case <-c.ctx.Done():
			}
		}()
		return true
	}
	return false
}

func (c *claudeControl) resolveApproval(id string, decision ApprovalDecision) bool {
	if decision != ApprovalAllowOnce && decision != ApprovalDeny {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := c.approvals[id]
	if ch == nil || c.ctx.Err() != nil {
		return false
	}
	delete(c.approvals, id)
	ch <- decision
	return true
}

func claudeQuestionAnswers(questions []QuestionItem, answers []QuestionAnswer) (map[string]string, bool) {
	if len(answers) != len(questions) {
		return nil, false
	}
	values := make(map[string]string, len(questions))
	for i, question := range questions {
		var selected []string
		for _, index := range answers[i].Selected {
			if index < 0 || index >= len(question.Options) {
				return nil, false
			}
			// Claude matches its original option labels, including recommendation tags.
			option := question.Options[index]
			selected = append(selected, firstNonEmpty(option.Value, option.Label))
		}
		if answers[i].Other != "" {
			selected = append(selected, answers[i].Other)
		}
		if len(selected) == 0 || (!question.MultiSelect && len(selected) > 1) {
			return nil, false
		}
		values[question.Prompt] = strings.Join(selected, ", ")
	}
	return values, true
}
