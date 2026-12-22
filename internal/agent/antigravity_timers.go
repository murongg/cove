package agent

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
)

func (t *SessionTimers) antigravityResult(call, result acpUpdate) {
	var in struct {
		DurationSeconds                        int64
		Prompt, CronExpression, Action, TaskID string
	}
	if json.Unmarshal(call.RawInput, &in) != nil {
		return
	}
	var out struct {
		TaskID  string
		Error   json.RawMessage
		Success *bool
	}
	_ = json.Unmarshal(result.RawOutput, &out)
	if extractAgyToolError(out.Error) != "" || out.Success != nil && !*out.Success {
		return
	}
	jobs, _ := t.Snapshot()
	if call.Name == "manage_task" {
		if in.Action == "kill" && in.TaskID != "" {
			t.replace(slices.DeleteFunc(jobs, func(j Schedule) bool { return j.ID == in.TaskID }))
		}
		return
	}
	if out.TaskID == "" {
		// The CLI may return the background task receipt as plain text.
		_, tail, ok := strings.Cut(extractACPToolOutput(result.Content, result.RawOutput), "background task with task id: ")
		fields := strings.Fields(tail)
		if !ok || len(fields) == 0 {
			return
		}
		out.TaskID = fields[0]
	}
	j := Schedule{ID: out.TaskID, Name: truncateLine(in.Prompt, 120), Rule: in.CronExpression}
	if j.Rule == "" {
		if in.DurationSeconds <= 0 || in.DurationSeconds > int64((1<<63-1)/time.Second) {
			return
		}
		// Relative timers report a duration, not a server deadline.
		j.Once, j.Next = true, time.Now().Add(time.Duration(in.DurationSeconds)*time.Second)
	}
	t.replace(append(jobs, j))
}
