package agent

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

type piRPC struct {
	requiredSession string
	ctx             context.Context
	stdin           *os.File
	prompt          map[string]any
	stream          piStream
	legacy          bool
	ended           bool
	finished        bool
}

func startPiRPC(ctx context.Context, bin string, req RunRequest, emit func(Event)) (*RunHandle, error) {
	prompt := map[string]any{"type": "prompt", "message": req.Prompt}
	var images []map[string]any
	for _, path := range req.Images {
		mime, data, err := readPromptImage(path)
		if err != nil {
			return nil, err
		}
		images = append(images, map[string]any{"type": "image", "mimeType": mime, "data": data})
	}
	if len(images) > 0 {
		prompt["images"] = images
	}
	// The RPC child keeps reading stdin for dialog replies until the run settles.
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	dialogs, cancel := context.WithCancel(ctx)
	rpc := &piRPC{ctx: dialogs, stdin: writer, prompt: prompt, stream: piStream{wsl: req.wsl}}
	if req.RequireResume {
		rpc.requiredSession = req.SessionID
	}
	if emit == nil {
		emit = func(Event) {}
	}
	handle, err := startSubprocess(ctx, bin, buildPiArgs(req, true), req, reader, rpc.parse, func(event Event) {
		if event.Kind != EventDone {
			emit(event)
			return
		}
		cancel()
		_ = writer.Close()
		if !rpc.finished && event.Outcome == "" && rpc.stream.turnError == "" {
			rpc.stream.turnError = "Pi exited before completing the prompt"
		}
		rpc.stream.finish(event, emit)
	})
	if err != nil {
		cancel()
		_ = writer.Close()
		return nil, err
	}
	if err := json.NewEncoder(writer).Encode(map[string]string{"type": "get_state"}); err != nil {
		handle.Cancel()
		return nil, err
	}
	return handle, nil
}

func (p *piRPC) parse(line string, emit func(Event)) {
	if p.finished {
		return
	}
	var frame struct {
		Type    string `json:"type"`
		Command string `json:"command"`
		Success bool   `json:"success"`
		Error   string `json:"error"`
		Data    struct {
			SessionID   string `json:"sessionId"`
			SessionFile string `json:"sessionFile"`
			Disposition string `json:"disposition"`
		} `json:"data"`
		WillRetry bool `json:"willRetry"`
	}
	if json.Unmarshal([]byte(line), &frame) != nil {
		p.stream.parse(line, emit)
		return
	}
	switch frame.Type {
	case "extension_ui_request":
		handlePiDialog(p.ctx, p.stdin, []byte(line), emit)
		return
	case "response":
		if !frame.Success {
			p.stream.turnError = firstNonEmpty(frame.Error, "Pi "+frame.Command+" failed")
		} else if frame.Command == "get_state" && p.requiredSession != "" && frame.Data.SessionID != p.requiredSession {
			p.stream.turnError = "Pi could not resume imported session"
		} else if frame.Command == "get_state" && p.prompt != nil {
			p.stream.sessionID = frame.Data.SessionID
			p.stream.sessionFile = frame.Data.SessionFile
			err := json.NewEncoder(p.stdin).Encode(p.prompt)
			p.prompt = nil
			if err == nil {
				return
			}
			p.stream.turnError = err.Error()
		} else if frame.Command == "prompt" {
			// Current Pi acknowledges acceptance before retries and follow-ups.
			// Older versions omit disposition and only send agent_end.
			p.legacy = frame.Data.Disposition == ""
			if frame.Data.Disposition != "handled" && !(p.legacy && p.ended) {
				return
			}
		} else {
			return
		}
	default:
		p.stream.parse(line, emit)
		if frame.Type == "agent_start" {
			p.ended = false
		} else if frame.Type == "agent_end" {
			p.ended = !frame.WillRetry && !p.stream.queued
		}
		if frame.Type != "agent_settled" && !(frame.Type == "agent_end" && p.legacy && p.ended) {
			return
		}
	}
	p.finished = true
	_ = p.stdin.Close()
}

type piDialog struct {
	ID          json.RawMessage `json:"id"`
	Method      string          `json:"method"`
	Title       string          `json:"title"`
	Message     string          `json:"message"`
	Options     []string        `json:"options"`
	Prefill     string          `json:"prefill"`
	Placeholder string          `json:"placeholder"`
	Timeout     int64           `json:"timeout"`
}

// isPiCustomInputSentinel recognizes the trailing "Type something." option
// appended by Pi extensions such as @juicesharp/rpiv-ask-user-question, which
// treat any non-option string returned from ui.select() as a custom answer.
func isPiCustomInputSentinel(label string) bool {
	s := strings.TrimSpace(label)
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i > 0 && i < len(s) && (s[i] == '.' || s[i] == ')') {
		s = strings.TrimSpace(s[i+1:])
	}
	switch strings.ToLower(s) {
	case "type something", "type something.", "type something...", "type something…":
		return true
	default:
		return false
	}
}

func isSequentiallyNumbered(labels []string) bool {
	if len(labels) <= 1 {
		return false
	}
	for i, label := range labels {
		text, ok := strings.CutPrefix(label, strconv.Itoa(i+1)+". ")
		if !ok || strings.TrimSpace(text) == "" {
			return false
		}
	}
	return true
}

// Some Pi extensions number every option. Cove renders its own numbers,
// but Pi needs the original string back to identify the selected option.
// When the trailing option is a "Type something" sentinel, strip it and report
// allowOther=true so Cove renders its native inline Other input while keeping
// indices 0..len(options)-1 aligned with d.Options.
func parsePiSelectOptions(labels []string) ([]QuestionOption, bool) {
	allowOther := len(labels) > 0 && isPiCustomInputSentinel(labels[len(labels)-1])
	visible := labels
	if allowOther {
		visible = labels[:len(labels)-1]
	}
	numbered := isSequentiallyNumbered(visible) || (allowOther && isSequentiallyNumbered(labels))
	options := make([]QuestionOption, len(visible))
	for i, label := range visible {
		if numbered {
			_, label, _ = strings.Cut(label, ". ")
		}
		options[i] = buildQuestionOption(i+1, label)
	}
	return options, allowOther
}

func piSelectOptions(labels []string) []QuestionOption {
	options, _ := parsePiSelectOptions(labels)
	return options
}

func handlePiDialog(ctx context.Context, stdin io.Writer, raw []byte, emit func(Event)) {
	var d piDialog
	err := json.Unmarshal(raw, &d)
	if len(d.ID) == 0 || string(d.ID) == "null" {
		return
	}
	switch d.Method {
	case "notify", "setStatus", "setWidget", "setTitle", "set_editor_text":
		return
	}
	send := func(response any) {
		fields := response.(map[string]any)
		fields["type"] = "extension_ui_response"
		fields["id"] = d.ID
		_ = json.NewEncoder(stdin).Encode(fields)
	}
	cancelled := map[string]any{"cancelled": true}
	// Command discovery has no visible turn on which to ask the user.
	if emit == nil || err != nil {
		send(cancelled)
		return
	}
	item := QuestionItem{Prompt: questionPrompt(d.Title, d.Message), Required: true}
	switch d.Method {
	case "select":
		if len(d.Options) == 0 {
			send(cancelled)
			return
		}
		options, allowOther := parsePiSelectOptions(d.Options)
		item.Options = options
		// Gate Cove's inline Other input on sentinel detection so generic Pi
		// select dialogs that only accept preset choices never receive free text.
		item.HasOther = !allowOther
	case "confirm":
		item.Options = yesNoOptions()
		item.HasOther = true
	case "input", "editor":
		item.TextInput = &QuestionTextInput{Multiline: d.Method == "editor", Prefill: d.Prefill, Placeholder: d.Placeholder}
	default:
		send(cancelled)
		return
	}
	reply := newQuestionRequest(ctx, func(answers []QuestionAnswer) (any, bool) {
		if answers == nil {
			return cancelled, true
		}
		if len(answers) != 1 {
			return nil, false
		}
		answer := answers[0]
		if item.TextInput != nil {
			return map[string]any{"value": answer.Other}, len(answer.Selected) == 0
		}
		// Only allow arbitrary text replies for select dialogs that advertised a
		// custom-input sentinel (HasOther == false); generic select dialogs stay
		// restricted to preset indices.
		if d.Method == "select" && !item.HasOther && len(answer.Selected) == 0 {
			if custom := strings.TrimSpace(answer.Other); custom != "" {
				return map[string]any{"value": custom}, true
			}
			return nil, false
		}
		if len(answer.Selected) != 1 || answer.Selected[0] < 0 || answer.Selected[0] >= len(item.Options) || answer.Other != "" {
			return nil, false
		}
		idx := answer.Selected[0]
		if d.Method == "confirm" {
			return map[string]any{"confirmed": idx == 0}, true
		}
		return map[string]any{"value": d.Options[idx]}, true
	}, send)
	emit(Event{Kind: EventQuestions, Questions: []QuestionItem{item}, QuestionRequest: reply})
	if d.Timeout > 0 {
		timer := time.AfterFunc(time.Duration(d.Timeout)*time.Millisecond, func() {
			// Atomically claim expiration only while still pending so we never
			// race with a user reply or emit a withdrawal after the turn ends.
			if reply.Pending() && reply.closed.CompareAndSwap(false, true) {
				reply.cancel()
				emit(Event{Kind: EventQuestions})
			}
		})
		context.AfterFunc(reply.ctx, func() { timer.Stop() })
	}
}
