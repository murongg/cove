package agent

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

func grokACPConfig(req RunRequest) acpConfig {
	return acpConfig{
		Label:        "grok agent stdio",
		ProviderName: "Grok Build",
		Args:         []string{"--no-auto-update", "agent", "stdio"},
		AuthMethod:   func(raw json.RawMessage) (string, error) { return grokAuthMethod(raw, req.getenv("XAI_API_KEY")) },
		Notification: (&grokNotifications{workflows: make(map[string]string)}).handle,
	}
}

type grokNotifications struct {
	workflows    map[string]string
	timers       []Schedule
	hookBatchSeq int
	legacyIDs    map[string][]string
	legacySeq    int
	seenTasks    map[string]bool
}

// Older Grok notifications omit IDs. Pair them in arrival order so one
// completion cannot release the session while another monitor is pending.
func (n *grokNotifications) taskID(kind, id string, started bool) string {
	if id != "" {
		return kind + ":" + id
	}
	if started {
		if n.legacyIDs == nil {
			n.legacyIDs = make(map[string][]string)
		}
		n.legacySeq++
		id = fmt.Sprintf("legacy:%s:%d", kind, n.legacySeq)
		n.legacyIDs[kind] = append(n.legacyIDs[kind], id)
	} else if ids := n.legacyIDs[kind]; len(ids) > 0 {
		id, n.legacyIDs[kind] = ids[0], ids[1:]
	}
	return id
}

func (n *grokNotifications) handle(method, sessionID string, raw json.RawMessage, tasks *acpTasks, emit func(Event)) {
	switch method {
	case "session/update", "_x.ai/session/update", "x.ai/session/update", "x.ai/session_notification":
	case "_x.ai/session_notification":
		var wrapped struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(raw, &wrapped) != nil || wrapped.Method != "x.ai/session_notification" {
			return
		}
		raw = wrapped.Params
	default:
		return
	}
	var envelope struct {
		SessionID string `json:"sessionId"`
		Meta      struct {
			EventID string `json:"eventId"`
		} `json:"_meta"`
		Update struct {
			Kind               string          `json:"sessionUpdate"`
			TaskID             json.RawMessage `json:"task_id"`
			SubagentID         string          `json:"subagent_id"`
			Status             string          `json:"status"`
			ID                 json.RawMessage `json:"id"`
			HumanSchedule      string          `json:"human_schedule"`
			NextFireAt         json.RawMessage `json:"next_fire_at"`
			Prompt             string          `json:"prompt"`
			SubagentType       string          `json:"subagent_type"`
			Output             string          `json:"output"`
			MonitorDescription string          `json:"monitor_description"`
			RunID              string          `json:"run_id"`
			Objective          string          `json:"objective"`
			LastEvent          string          `json:"last_event"`
			LastEventDetail    string          `json:"last_event_detail"`
			ResultSummary      string          `json:"result_summary"`
			HookEventName      string          `json:"event_name"`
			HookRuns           []grokHookRun   `json:"runs"`
		} `json:"update"`
	}
	if json.Unmarshal(raw, &envelope) != nil || envelope.SessionID != sessionID {
		return
	}
	u := envelope.Update
	var taskID string
	if len(u.TaskID) > 0 && json.Unmarshal(u.TaskID, &taskID) != nil {
		taskID = normalizeRPCID(u.TaskID)
	}
	// A notification can arrive on both the generic and vendor-specific routes.
	switch u.Kind {
	case "task_backgrounded", "task_completed", "task_failed", "task_cancelled", "subagent_spawned", "subagent_finished":
		if id := envelope.Meta.EventID; id != "" {
			if n.seenTasks[id] {
				return
			}
			if n.seenTasks == nil {
				n.seenTasks = make(map[string]bool)
			}
			n.seenTasks[id] = true
		}
	}
	status := Event{Kind: EventStatus}
	switch u.Kind {
	case "scheduled_task_created", "scheduled_task_fired", "scheduled_task_deleted":
		id := firstNonEmpty(taskID, strings.Trim(string(firstMeaningfulRaw(u.ID)), `"`))
		if id == "" || sessionID == "" {
			return
		}
		job := Schedule{ID: id, Next: quotaTimestamp(u.NextFireAt), Once: true}
		n.timers = slices.DeleteFunc(n.timers, func(old Schedule) bool {
			if old.ID != id {
				return false
			}
			job.Name, job.Rule = old.Name, old.Rule
			return true
		})
		// A recurring task reports another deadline when it fires.
		if u.Kind != "scheduled_task_deleted" && !job.Next.IsZero() {
			job.Name = truncateLine(firstNonEmpty(u.Prompt, job.Name), 120)
			job.Rule = firstNonEmpty(u.HumanSchedule, job.Rule)
			n.timers = append(n.timers, job)
		}
		n.timers = activeSchedules(n.timers)
		emit(Event{Kind: EventSchedules, SessionID: sessionID, Schedules: slices.Clone(n.timers)})
		return
	case "hook_execution":
		n.emitHooks(envelope.Meta.EventID, u.HookEventName, u.HookRuns, emit)
		return
	case "auto_compact_completed":
		status.StatusKey = "chat.statusContextCompacted"
	case "subagent_spawned":
		tasks.set(n.taskID("subagent", u.SubagentID, true), "", u.SubagentType, true)
		status.StatusKey, status.ToolDetail = "chat.grok.subagentStarted", u.SubagentType
	case "subagent_finished":
		defer tasks.set(n.taskID("subagent", u.SubagentID, false), "", "", false)
		status.StatusKey, status.ToolDetail = "chat.grok.subagentFinished", firstNonEmpty(u.Output, u.SubagentType)
	case "task_backgrounded":
		tasks.set(n.taskID("task", taskID, true), "", u.MonitorDescription, true)
		status.StatusKey, status.ToolDetail = "chat.grok.taskStarted", u.MonitorDescription
	case "task_completed", "task_failed", "task_cancelled":
		defer tasks.set(n.taskID("task", taskID, false), "", "", false)
		status.StatusKey, status.ToolDetail = "chat.grok.taskFinished", firstNonEmpty(u.Output, u.ResultSummary)
	case "workflow_updated":
		if u.RunID != "" {
			switch firstNonEmpty(u.Status, u.LastEvent) {
			case "running", "started":
				tasks.set("workflow:"+u.RunID, "", u.Objective, true)
			case "completed", "failed", "cancelled", "stopped":
				defer tasks.set("workflow:"+u.RunID, "", "", false)
			}
		}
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

type grokHookRun struct {
	Name   string `json:"name"`
	Output string `json:"output"`
	Status struct {
		Kind      string `json:"status"`
		Error     string `json:"error"`
		Blocked   bool   `json:"blocked"`
		ElapsedMS *int64 `json:"elapsed_ms"`
	} `json:"status"`
}

func (n *grokNotifications) emitHooks(eventID, eventName string, runs []grokHookRun, emit func(Event)) {
	var name strings.Builder
	for part := range strings.SplitSeq(eventName, "_") {
		if part != "" {
			name.WriteString(strings.ToUpper(part[:1]))
			name.WriteString(part[1:])
		}
	}
	if name.Len() == 0 || len(runs) == 0 {
		return
	}
	hookName := name.String()
	if eventID == "" {
		n.hookBatchSeq++
		eventID = fmt.Sprintf("legacy-%d", n.hookBatchSeq)
	}
	for i, run := range runs {
		if run.Status.Kind != "success" && run.Status.Kind != "failed" {
			continue
		}
		label := hookName
		if run.Name != "" {
			label += " · " + run.Name
		}
		// A live batch and its replay have the same event ID and run order.
		ev := Event{
			Kind:         EventToolEnd,
			ToolID:       fmt.Sprintf("grok-hook-%s-%d", eventID, i),
			ToolKind:     "status",
			ToolTarget:   run.Name,
			ToolLabel:    truncateLine(label, 100),
			ToolHookName: hookName,
			ToolDetail:   truncateBlock(strings.TrimSpace(run.Status.Error+"\n"+run.Output), 6000),
			ToolError:    run.Status.Kind == "failed" && !run.Status.Blocked,
		}
		if run.Status.Blocked {
			ev.ToolMeta = "denied"
		} else if run.Status.ElapsedMS != nil && *run.Status.ElapsedMS >= 0 {
			ev.ToolMeta = (time.Duration(*run.Status.ElapsedMS) * time.Millisecond).String()
		}
		emit(ev)
	}
}

func grokAuthMethod(raw json.RawMessage, apiKey string) (string, error) {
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
	if strings.TrimSpace(apiKey) != "" && slices.Contains(init.AuthMethods, authMethod{"xai.api_key"}) {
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
