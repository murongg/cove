package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"time"
)

const qwenActiveWork = "qwen/notify/channel/active-work"

type qwenHeartbeat struct {
	seq      int64
	active   bool
	received time.Time
}

type qwenWork struct {
	latest  atomic.Pointer[qwenHeartbeat]
	notices map[string]string
}

// Qwen repeats the same notice when it admits a completed task to the model.
func (q *qwenWork) message(raw json.RawMessage, text string) string {
	var frame struct {
		Meta struct {
			Source              string
			QwenDiscreteMessage bool
			BackgroundTask      struct{ TaskID string }
		} `json:"_meta"`
	}
	if json.Unmarshal(raw, &frame) != nil || !frame.Meta.QwenDiscreteMessage {
		return text
	}
	if id := frame.Meta.BackgroundTask.TaskID; id != "" {
		switch frame.Meta.Source {
		case "background_task_completed":
			if q.notices == nil {
				q.notices = make(map[string]string)
			}
			q.notices[id] = text
		case "background_notification":
			previous := q.notices[id]
			delete(q.notices, id)
			if previous == text {
				return ""
			}
		}
	}
	return "\n\n" + text
}

// Qwen flushes a heartbeat before resolving session/prompt. A command can
// disappear from the task list while its automatic reply still holds the session.
func (q *qwenWork) observe(sid string, raw json.RawMessage) {
	var frame struct {
		V        int
		Seq      int64
		Sessions []struct {
			SessionID                 string
			HasRunningBackgroundTasks bool
			Holds                     []json.RawMessage
		}
	}
	if json.Unmarshal(raw, &frame) != nil || frame.V != 1 {
		return
	}
	if last := q.latest.Load(); last != nil && frame.Seq <= last.seq {
		return
	}
	for _, s := range frame.Sessions {
		if s.SessionID == sid {
			q.latest.Store(&qwenHeartbeat{seq: frame.Seq, active: s.HasRunningBackgroundTasks || len(s.Holds) > 0, received: time.Now()})
			return
		}
	}
}

func (q *qwenWork) snapshot(ctx context.Context, sid string, rpc func(context.Context, string, any) (acpMessage, error)) ([]BackgroundTask, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	resp, err := rpc(ctx, "qwen/status/session/tasks", map[string]any{"sessionId": sid, "includeWorkflows": true, "includeWorkflowHistory": false})
	if err != nil {
		return nil, err
	}
	var status struct {
		SessionID      string
		Tasks          []struct{ ID, Label, ToolUseID, Status, ParentSessionID string }
		ScheduledTasks []struct {
			ID, Prompt         string
			Enabled, Recurring bool
		}
	}
	if resp.Error != nil || json.Unmarshal(resp.Result, &status) != nil || status.SessionID != sid || status.Tasks == nil {
		return nil, fmt.Errorf("Qwen: could not verify session tasks")
	}
	var tasks []BackgroundTask
	for _, t := range status.Tasks {
		if t.ID == "" || t.ParentSessionID != "" && t.ParentSessionID != sid {
			continue
		}
		if t.Status == "running" || t.Status == "pausing" {
			tasks = append(tasks, BackgroundTask{ID: "qwen:task:" + t.ID, Label: t.Label, ToolID: t.ToolUseID, MonitorOnly: true})
		}
	}
	for _, t := range status.ScheduledTasks {
		if t.ID == "" || !t.Enabled {
			continue
		}
		timer := "scheduled"
		if t.Recurring {
			timer = "cron"
		}
		tasks = append(tasks, BackgroundTask{ID: "qwen:timer:" + t.ID, Label: t.Prompt, Timer: timer, MonitorOnly: true})
	}
	if beat := q.latest.Load(); len(tasks) == 0 && beat.active {
		if time.Since(beat.received) > 15*time.Second {
			return nil, fmt.Errorf("Qwen: background heartbeat stopped")
		}
		tasks = append(tasks, BackgroundTask{ID: "qwen:session", Timer: "fired", MonitorOnly: true})
	}
	return uniqueTasks(tasks), nil
}
