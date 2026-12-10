package agent

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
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
}

type acpForm struct {
	Mode    string `json:"mode"`
	Message string `json:"message"`
	Schema  struct {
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
	var form acpForm
	if json.Unmarshal(raw, &form) != nil || (form.Mode != "" && form.Mode != "form") || form.Schema.Type != "object" {
		return nil, nil
	}
	properties := form.Schema.Properties
	keys := slices.Sorted(maps.Keys(properties))
	var questions []QuestionItem
	var fields []acpQuestionField
	for _, key := range keys {
		spec := properties[key]
		// OpenCode puts the free-text alternative in a sibling property.
		if parent, custom := strings.CutSuffix(key, "_custom"); custom {
			if candidate, exists := properties[parent]; exists && len(acpFormChoices(candidate)) > 0 && spec.Type == "string" {
				continue
			}
		}
		options := acpFormChoices(spec)
		multi := spec.Type == "array" && spec.Items != nil && (spec.Items.Type == "" || spec.Items.Type == "string")
		if spec.Type != "string" && !(multi && len(options) > 0) {
			return nil, nil
		}
		field := acpQuestionField{key: key, multi: multi, minItems: spec.MinItems, maxItems: spec.MaxItems}
		if other, ok := properties[key+"_custom"]; ok && other.Type == "string" && len(options) > 0 {
			field.custom = key + "_custom"
		}
		question := QuestionItem{
			Prompt:      firstNonEmpty(spec.Description, spec.Title, form.Message, key),
			Required:    slices.Contains(form.Schema.Required, key),
			MultiSelect: multi,
			HasOther:    len(options) > 0 && field.custom == "",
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
			return map[string]any{"action": "decline"}, true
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
			for _, index := range answer.Selected {
				if index < 0 || index >= len(field.values) {
					return nil, false
				}
				selected = append(selected, field.values[index])
			}
			if field.multi {
				if len(selected) < field.minItems || (field.maxItems != nil && len(selected) > *field.maxItems) {
					return nil, false
				}
				if len(selected) > 0 {
					content[field.key] = selected
				}
			} else if len(selected) > 0 {
				content[field.key] = selected[0]
			}
		}
		return map[string]any{"action": "accept", "content": content}, true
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

func hermesPermissionQuestion(p acpPermissionParams) ([]QuestionItem, func([]QuestionAnswer) (any, bool)) {
	if !strings.HasPrefix(p.ToolCall.ToolCallID, "clarify-") {
		return nil, nil
	}
	question := QuestionItem{Prompt: p.ToolCall.Title, Required: true, HasOther: true}
	var ids []string
	for _, opt := range p.Options {
		if opt.Kind == "allow_once" && strings.HasPrefix(opt.OptionID, "choice-") && opt.Name != "" {
			question.Options = append(question.Options, buildQuestionOption(len(ids)+1, opt.Name))
			ids = append(ids, opt.OptionID)
		}
	}
	return []QuestionItem{question}, func(answers []QuestionAnswer) (any, bool) {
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
	}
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

func (q *acpQuestions) ask(id json.RawMessage, items []QuestionItem, prepare func([]QuestionAnswer) (any, bool)) {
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
	q.emit(Event{Kind: EventQuestions, Questions: items, QuestionRequest: request})
}

func (q *acpQuestions) elicit(id, params json.RawMessage) {
	items, prepare := parseACPForm(params)
	if len(items) > 0 {
		q.ask(id, items, prepare)
		return
	}
	_ = q.write(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]string{"action": "decline"}})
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
