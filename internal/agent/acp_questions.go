package agent

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
)

type acpChoice struct {
	Value       string `json:"const"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

type acpFormField struct {
	Type        string        `json:"type"`
	Title       string        `json:"title"`
	Description string        `json:"description"`
	Enum        []string      `json:"enum"`
	OneOf       []acpChoice   `json:"oneOf"`
	AnyOf       []acpChoice   `json:"anyOf"`
	Items       *acpFormField `json:"items"`
	MinItems    int           `json:"minItems"`
	MaxItems    *int          `json:"maxItems"`
	Minimum     *float64      `json:"minimum"`
	Maximum     *float64      `json:"maximum"`
}

type acpForm struct {
	Mode       string `json:"mode"`
	Message    string `json:"message"`
	ServerName string `json:"serverName"`
	Schema     struct {
		Type       string                  `json:"type"`
		Properties map[string]acpFormField `json:"properties"`
		Required   []string                `json:"required"`
	} `json:"requestedSchema"`
}

type acpQuestionField struct {
	key      string
	custom   string
	values   []string
	multi    bool
	minItems int
	maxItems *int
}

func parseACPForm(raw json.RawMessage) ([]QuestionItem, func([]QuestionAnswer) (any, bool)) {
	return parseACPFormForMethod(raw, "action")
}

func parseACPFormForMethod(raw json.RawMessage, actionKey string) ([]QuestionItem, func([]QuestionAnswer) (any, bool)) {
	var form acpForm
	if json.Unmarshal(raw, &form) != nil || (form.Mode != "" && form.Mode != "form") || form.Schema.Type != "object" {
		return nil, nil
	}
	properties := form.Schema.Properties
	keys := slices.Sorted(maps.Keys(properties))
	// OpenCode and Oh My Pi put a write-in answer in a sibling property.
	custom := make(map[string]string)
	skip := make(map[string]bool)
	for _, key := range keys {
		if len(acpFormChoices(properties[key])) == 0 {
			continue
		}
		for _, suffix := range []string{"_custom", "__other", "_other"} {
			other := key + suffix
			if spec := properties[other]; spec.Type == "string" && len(acpFormChoices(spec)) == 0 && !slices.Contains(form.Schema.Required, other) {
				custom[key] = other
				skip[other] = true
				break
			}
		}
	}
	// Kimi joins the q0, q1, ... question texts with newlines in message.
	prompts := strings.Split(form.Message, "\n")
	for index, key := range keys {
		if key != "q"+strconv.Itoa(index) || len(prompts) != len(keys) {
			prompts = nil
			break
		}
	}
	var questions []QuestionItem
	var fields []acpQuestionField
	for _, key := range keys {
		if skip[key] {
			continue
		}
		spec := properties[key]
		options := acpFormChoices(spec)
		multi := spec.Type == "array" && spec.Items != nil && (spec.Items.Type == "" || spec.Items.Type == "string")
		field := acpQuestionField{key: key, custom: custom[key], multi: multi, minItems: spec.MinItems, maxItems: spec.MaxItems}
		prompt := questionPrompt(spec.Title, spec.Description)
		if len(prompts) > 1 {
			prompt = questionPrompt(prompts[len(questions)], spec.Title, spec.Description)
		} else if len(questions) == 0 || prompt == "" {
			prompt = questionPrompt(form.ServerName, form.Message, spec.Title, spec.Description)
		}
		question := QuestionItem{
			Prompt:      firstNonEmpty(prompt, key),
			Required:    slices.Contains(form.Schema.Required, key),
			MultiSelect: multi,
			HasOther:    len(options) > 0 && field.custom == "",
		}
		switch spec.Type {
		case "boolean":
			question.Options = yesNoOptions()
			question.HasOther = true
		case "integer", "number":
			question.Number = &QuestionNumber{Integer: spec.Type == "integer", Minimum: spec.Minimum, Maximum: spec.Maximum}
		case "string":
		case "array":
			if !multi || len(options) == 0 {
				return nil, nil
			}
		default:
			return nil, nil
		}
		if spec.Type != "string" && !multi && len(options) > 0 {
			return nil, nil
		}
		for i, choice := range options {
			option := buildQuestionOption(i+1, firstNonEmpty(choice.Title, choice.Value))
			option.Description = choice.Description
			question.Options = append(question.Options, option)
			field.values = append(field.values, choice.Value)
		}
		questions = append(questions, question)
		fields = append(fields, field)
	}
	return questions, func(answers []QuestionAnswer) (any, bool) {
		if answers == nil {
			return map[string]any{actionKey: "decline"}, true
		}
		if len(answers) != len(fields) {
			return nil, false
		}
		content := map[string]any{}
		for i, field := range fields {
			answer := answers[i]
			if len(answer.Selected) == 0 && answer.Other == "" {
				if questions[i].Required {
					return nil, false
				}
				continue
			}
			if !field.multi && (len(answer.Selected) > 1 || (len(answer.Selected) == 1 && answer.Other != "")) {
				return nil, false
			}
			if questions[i].Number != nil {
				value, ok := questions[i].Number.Parse(answer.Other)
				if !ok || len(answer.Selected) != 0 {
					return nil, false
				}
				content[field.key] = value
				continue
			}
			if properties[field.key].Type == "boolean" {
				if len(answer.Selected) != 1 || answer.Selected[0] < 0 || answer.Selected[0] > 1 {
					return nil, false
				}
				content[field.key] = answer.Selected[0] == 0
				continue
			}
			if answer.Other != "" {
				switch {
				case field.custom != "":
					content[field.custom] = answer.Other
				case len(field.values) == 0:
					content[field.key] = answer.Other
				default:
					return nil, false
				}
			}
			var selected []string
			for j, index := range answer.Selected {
				if index < 0 || index >= len(field.values) || slices.Contains(answer.Selected[:j], index) {
					return nil, false
				}
				selected = append(selected, field.values[index])
			}
			if field.multi {
				count := len(selected)
				if answer.Other != "" {
					count++
				}
				if count < field.minItems || (field.maxItems != nil && count > *field.maxItems) {
					return nil, false
				}
				if len(selected) > 0 {
					content[field.key] = selected
				}
			} else if len(selected) > 0 {
				content[field.key] = selected[0]
			}
		}
		return map[string]any{actionKey: "accept", "content": content}, true
	}
}

func acpFormChoices(field acpFormField) []acpChoice {
	if field.Type == "array" && field.Items != nil {
		field = *field.Items
	}
	if len(field.OneOf) > 0 {
		return field.OneOf
	}
	if len(field.AnyOf) > 0 {
		return field.AnyOf
	}
	choices := make([]acpChoice, len(field.Enum))
	for i, value := range field.Enum {
		choices[i] = acpChoice{Value: value}
	}
	return choices
}

// These clients tunnel questions through request_permission. Several choices
// share allow_once, so the normal approval decision would lose their option IDs.
func (q *acpQuestions) permission(provider Provider, id json.RawMessage, p acpPermissionParams) bool {
	prompt := p.ToolCall.Title
	var prefix string
	switch {
	case provider == ProviderHermes && strings.HasPrefix(p.ToolCall.ToolCallID, "clarify-"):
		prefix = "choice-"
	case provider == ProviderKimi && p.ToolCall.Title == "AskUserQuestion":
		prefix = "q0_opt_"
		prompt = firstNonEmpty(extractACPToolOutput(p.ToolCall.Content, nil), prompt)
	case provider == ProviderAntigravity && strings.HasPrefix(p.ToolCall.ToolCallID, "interaction_"):
		prompt = firstNonEmpty(prompt, extractACPToolOutput(p.ToolCall.Content, nil))
	default:
		return false
	}
	question := QuestionItem{Prompt: prompt, Required: true, HasOther: true}
	var ids []string
	for _, opt := range p.Options {
		if prefix != "" && opt.Kind == "reject_once" {
			continue
		}
		if opt.Name == "" || opt.OptionID == "" || !strings.HasPrefix(opt.OptionID, prefix) ||
			(opt.Kind != "allow_once" && !(provider == ProviderAntigravity && opt.Kind == "reject_once")) {
			return false
		}
		question.Options = append(question.Options, buildQuestionOption(len(ids)+1, opt.Name))
		ids = append(ids, opt.OptionID)
	}
	if len(ids) == 0 {
		return false
	}
	q.ask(id, p.ToolCall.ToolCallID, []QuestionItem{question}, func(answers []QuestionAnswer) (any, bool) {
		if answers == nil {
			return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, true
		}
		if len(answers) != 1 || len(answers[0].Selected) != 1 || answers[0].Other != "" {
			return nil, false
		}
		index := answers[0].Selected[0]
		if index < 0 || index >= len(ids) {
			return nil, false
		}
		return map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": ids[index]}}, true
	})
	return true
}

func newACPQuestion(ctx context.Context, id json.RawMessage, prepare func([]QuestionAnswer) (any, bool), write func(any) error) *questionRequest {
	return newQuestionRequest(ctx, prepare, func(response any) {
		_ = write(map[string]any{"jsonrpc": "2.0", "id": id, "result": response})
	})
}

// Each worker dispatches reverse requests and their cancellation on its stdout reader.
type acpQuestions struct {
	ctx     context.Context
	emit    func(Event)
	write   func(any) error
	pending map[string]*questionRequest
}

func acpClientCapabilities() map[string]any {
	return map[string]any{"elicitation": map[string]any{"form": map[string]any{}}}
}

func (q *acpQuestions) ask(id json.RawMessage, toolID string, items []QuestionItem, prepare func([]QuestionAnswer) (any, bool)) {
	if q.ctx.Err() != nil {
		return
	}
	if q.pending == nil {
		q.pending = make(map[string]*questionRequest)
	}
	for key, old := range q.pending {
		if !old.Pending() {
			delete(q.pending, key)
		}
	}
	request := newACPQuestion(q.ctx, id, prepare, q.write)
	q.pending[string(id)] = request
	q.emit(Event{Kind: EventQuestions, ToolID: toolID, Questions: items, QuestionRequest: request})
}

func (q *acpQuestions) handle(provider Provider, msg acpMessage) bool {
	if msg.Method == "$/cancel_request" {
		q.cancel(msg.Params)
		return true
	}
	var meta struct {
		ToolID string `json:"toolCallId"`
	}
	_ = json.Unmarshal(msg.Params, &meta)
	if provider == ProviderGrok && (msg.Method == "_x.ai/ask_user_question" || msg.Method == "x.ai/ask_user_question") {
		items, prepare := parseGrokQuestions(msg.Params)
		if len(items) == 0 {
			_ = q.write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32602, "message": "Invalid Grok question request"}})
		} else {
			q.ask(msg.ID, meta.ToolID, items, prepare)
		}
		return true
	}
	key := "action"
	if provider == ProviderGrok && (msg.Method == "_x.ai/mcp/elicit" || msg.Method == "x.ai/mcp/elicit") {
		key = "outcome"
	} else if msg.Method != "elicitation/create" {
		return false
	}
	items, prepare := parseACPFormForMethod(msg.Params, key)
	if len(items) > 0 {
		q.ask(msg.ID, meta.ToolID, items, prepare)
	} else {
		_ = q.write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]string{key: "decline"}})
	}
	return true
}

func (q *acpQuestions) cancel(raw json.RawMessage) {
	var params struct {
		RequestID json.RawMessage `json:"requestId"`
	}
	if json.Unmarshal(raw, &params) != nil {
		return
	}
	id := string(params.RequestID)
	if request := q.pending[id]; request != nil {
		request.cancel()
		delete(q.pending, id)
		q.emit(Event{Kind: EventQuestions})
	}
}
