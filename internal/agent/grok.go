package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
)

func grokACPConfig() acpConfig {
	return acpConfig{
		Label:        "grok agent stdio",
		ProviderName: "Grok Build",
		Args:         []string{"--no-auto-update", "agent", "stdio"},
		AuthMethod:   grokAuthMethod,
		Notification: (&grokNotifications{workflows: make(map[string]string)}).handle,
	}
}

type grokNotifications struct {
	workflows map[string]string
}

func (n *grokNotifications) handle(method, sessionID string, raw json.RawMessage, emit func(Event)) {
	switch method {
	case "session/update", "_x.ai/session/update", "x.ai/session/update", "x.ai/session_notification":
	default:
		return
	}
	var envelope struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			Kind               string `json:"sessionUpdate"`
			SubagentType       string `json:"subagent_type"`
			Output             string `json:"output"`
			MonitorDescription string `json:"monitor_description"`
			RunID              string `json:"run_id"`
			Objective          string `json:"objective"`
			LastEvent          string `json:"last_event"`
			LastEventDetail    string `json:"last_event_detail"`
			ResultSummary      string `json:"result_summary"`
		} `json:"update"`
	}
	if json.Unmarshal(raw, &envelope) != nil || envelope.SessionID != sessionID {
		return
	}
	u := envelope.Update
	status := Event{Kind: EventStatus}
	switch u.Kind {
	case "auto_compact_completed":
		status.StatusKey = "chat.statusContextCompacted"
	case "subagent_spawned":
		status.StatusKey, status.ToolDetail = "chat.grok.subagentStarted", u.SubagentType
	case "subagent_finished":
		status.StatusKey, status.ToolDetail = "chat.grok.subagentFinished", firstNonEmpty(u.Output, u.SubagentType)
	case "task_backgrounded":
		status.StatusKey, status.ToolDetail = "chat.grok.taskStarted", u.MonitorDescription
	case "task_completed":
		status.StatusKey = "chat.grok.taskFinished"
	case "workflow_updated":
		detail := firstNonEmpty(u.ResultSummary, u.LastEventDetail, u.LastEvent)
		if u.RunID == "" || detail == "" {
			return
		}
		if u.Objective != "" {
			detail = u.Objective + " · " + detail
		}
		// Grok sends workflow snapshots repeatedly, even when visible progress has not changed.
		if n.workflows[u.RunID] == detail {
			return
		}
		n.workflows[u.RunID] = detail
		status.StatusKey, status.ToolDetail = "chat.grok.workflow", detail
	default:
		return
	}
	status.ToolDetail = truncateBlock(status.ToolDetail, 600)
	emit(status)
}

func grokAuthMethod(raw json.RawMessage) (string, error) {
	type authMethod struct{ ID string }
	var init struct {
		AuthMethods []authMethod `json:"authMethods"`
		Meta        struct {
			DefaultAuthMethodID string `json:"defaultAuthMethodId"`
		} `json:"_meta"`
	}
	if err := json.Unmarshal(raw, &init); err != nil {
		return "", fmt.Errorf("decode Grok Build authentication methods: %w", err)
	}
	if len(init.AuthMethods) == 0 {
		return "", nil
	}
	if strings.TrimSpace(os.Getenv("XAI_API_KEY")) != "" && slices.Contains(init.AuthMethods, authMethod{"xai.api_key"}) {
		return "xai.api_key", nil
	}
	// Newer Grok builds advertise the method for their saved credentials in initialization metadata.
	if id := init.Meta.DefaultAuthMethodID; id != "" && slices.Contains(init.AuthMethods, authMethod{id}) {
		return id, nil
	}
	if slices.Contains(init.AuthMethods, authMethod{"cached_token"}) {
		return "cached_token", nil
	}
	return "", fmt.Errorf("Grok Build: run `grok login` or set XAI_API_KEY")
}

func grokInteractiveArgs(req RunRequest) []string {
	var args []string
	if req.SessionID != "" {
		args = append(args, "--resume", req.SessionID)
	}
	if model := strings.TrimSpace(req.Model); model != "" {
		args = append(args, "--model", model)
	}
	if effort := strings.TrimSpace(req.Effort); effort != "" {
		args = append(args, "--effort", effort)
	}
	return args
}
