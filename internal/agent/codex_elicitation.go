package agent

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// codexAppServerLineLimit allows single JSON-RPC notifications carrying inline
// base64 screenshots from Computer Use or MCP tools (up to maxInlineMediaBytes
// raw = ~20 MiB base64) without tripping bufio.Scanner's 4 MiB default.
const codexAppServerLineLimit = 24 * 1024 * 1024

type codexElicitationParamDisplay struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	Value       any    `json:"value"`
}

type codexElicitationMeta struct {
	ApprovalKind      string                         `json:"codex_approval_kind"`
	ConnectorID       string                         `json:"connector_id"`
	ConnectorName     string                         `json:"connector_name"`
	Persist           json.RawMessage                `json:"persist"`
	RiskLevel         string                         `json:"riskLevel"`
	Subtitle          string                         `json:"subtitle"`
	ToolCallID        string                         `json:"tool_call_id"`
	ToolName          string                         `json:"tool_name"`
	ToolTitle         string                         `json:"tool_title"`
	ToolParamsDisplay []codexElicitationParamDisplay `json:"tool_params_display"`
}

type codexElicitationParams struct {
	ServerName      string                `json:"serverName"`
	Mode            string                `json:"mode"`
	Message         string                `json:"message"`
	URL             string                `json:"url"`
	RequestedSchema json.RawMessage       `json:"requestedSchema"`
	Meta            *codexElicitationMeta `json:"_meta"`
}

type codexElicitationKind int

const (
	codexElicitationDecline codexElicitationKind = iota
	codexElicitationApproval
	codexElicitationForm
)

type parsedCodexElicitation struct {
	kind           codexElicitationKind
	toolID         string
	headline       string
	risk           string
	note           string
	params         []ApprovalParam
	options        []ApprovalDecision
	alwaysPersist  string
	includeContent bool
	questions      []QuestionItem
	prepareForm    func([]QuestionAnswer) (any, bool)
}

func parseCodexElicitation(raw json.RawMessage) parsedCodexElicitation {
	var p codexElicitationParams
	if json.Unmarshal(raw, &p) != nil {
		return parsedCodexElicitation{kind: codexElicitationDecline}
	}
	meta := p.Meta
	if meta == nil {
		meta = &codexElicitationMeta{}
	}

	mode := strings.TrimSpace(p.Mode)
	switch mode {
	case "", "form":
		if codexElicitationHasProperties(p.RequestedSchema) {
			items, prepare := parseACPFormForMethod(raw, "action")
			if len(items) == 0 || prepare == nil {
				return parsedCodexElicitation{kind: codexElicitationDecline}
			}
			return parsedCodexElicitation{
				kind:        codexElicitationForm,
				toolID:      strings.TrimSpace(meta.ToolCallID),
				questions:   items,
				prepareForm: prepare,
			}
		}
		return buildCodexElicitationApproval(p, meta, true)

	case "url":
		return buildCodexElicitationApproval(p, meta, false)

	default:
		return parsedCodexElicitation{kind: codexElicitationDecline}
	}
}

func buildCodexElicitationApproval(p codexElicitationParams, meta *codexElicitationMeta, includeContent bool) parsedCodexElicitation {
	source := firstNonEmpty(strings.TrimSpace(meta.ConnectorName), strings.TrimSpace(p.ServerName), "MCP")
	tool := firstNonEmpty(strings.TrimSpace(meta.ToolTitle), strings.TrimSpace(meta.ToolName))
	headline := truncateLine(firstNonEmpty(strings.TrimSpace(p.Message), tool, source, "Approve MCP request"), 140)
	note := strings.TrimSpace(meta.Subtitle)
	if note == "" {
		if strings.TrimSpace(p.Mode) == "url" {
			note = fmt.Sprintf("%s requested confirmation at an external URL.", source)
		} else {
			note = fmt.Sprintf("%s requires your confirmation to continue.", source)
		}
	}

	var params []ApprovalParam
	if source != "" {
		params = append(params, ApprovalParam{Key: "Source", Value: source})
	}
	if tool != "" {
		params = append(params, ApprovalParam{Key: "Tool", Value: tool})
	}
	for _, d := range meta.ToolParamsDisplay {
		k := firstNonEmpty(strings.TrimSpace(d.DisplayName), strings.TrimSpace(d.Name))
		v := formatCodexElicitationValue(d.Value)
		if k != "" && v != "" {
			params = append(params, ApprovalParam{Key: k, Value: v})
		}
	}
	if url := strings.TrimSpace(p.URL); url != "" {
		params = append(params, ApprovalParam{Key: "URL", Value: truncateLine(url, 180)})
	}

	alwaysPersist := ""
	if includeContent {
		alwaysPersist = codexElicitationPersistForAlways(parseCodexPersistOptions(meta.Persist))
	}
	options := []ApprovalDecision{ApprovalDeny, ApprovalAllowOnce}
	if alwaysPersist != "" {
		options = append(options, ApprovalAllowAlways)
	}

	return parsedCodexElicitation{
		kind:           codexElicitationApproval,
		toolID:         strings.TrimSpace(meta.ToolCallID),
		headline:       headline,
		risk:           normalizeCodexElicitationRisk(meta.RiskLevel),
		note:           note,
		params:         params,
		options:        options,
		alwaysPersist:  alwaysPersist,
		includeContent: includeContent,
	}
}

func codexElicitationApprovalResponse(dec ApprovalDecision, alwaysPersist string, includeContent bool) map[string]any {
	if dec == ApprovalDeny {
		return map[string]any{"action": "decline"}
	}
	res := map[string]any{"action": "accept"}
	if includeContent {
		res["content"] = map[string]any{}
	}
	if dec == ApprovalAllowAlways && alwaysPersist != "" {
		res["_meta"] = map[string]any{"persist": alwaysPersist}
	}
	return res
}

func codexElicitationHasProperties(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if json.Unmarshal(raw, &schema) != nil {
		return false
	}
	return len(schema.Properties) > 0
}

func parseCodexPersistOptions(raw json.RawMessage) []string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	var single string
	if json.Unmarshal(raw, &single) == nil {
		if s := strings.TrimSpace(single); s != "" {
			return []string{s}
		}
		return nil
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		out := make([]string, 0, len(list))
		for _, item := range list {
			if s := strings.TrimSpace(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// codexElicitationPersistForAlways selects the strongest persistence scope
// advertised by the server. Never return "always" unless advertised: Codex
// Computer Use explicitly rejects persist="always" when persistent approval is
// disallowed for the action (e.g. session-only audio capture).
func codexElicitationPersistForAlways(advertised []string) string {
	if slices.Contains(advertised, "always") {
		return "always"
	}
	if slices.Contains(advertised, "session") {
		return "session"
	}
	return ""
}

func normalizeCodexElicitationRisk(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "low":
		return "low"
	case "high":
		return "high"
	default:
		return "medium"
	}
}

func formatCodexElicitationValue(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return truncateLine(strings.TrimSpace(x), 180)
	case bool, float64, int, int64:
		return fmt.Sprint(x)
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return ""
		}
		return truncateLine(string(b), 180)
	}
}

func extractMCPArgumentTitle(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var obj struct {
		Title string `json:"title"`
	}
	if json.Unmarshal(raw, &obj) != nil {
		return ""
	}
	return strings.TrimSpace(obj.Title)
}
