package agent

import (
	"encoding/json"
	"slices"
	"time"
)

// Claude's background_tasks_changed snapshot excludes both cron jobs and /loop.
type claudeSchedules struct {
	calls map[string]claudeBlock
	tasks []BackgroundTask
}

func (s *claudeSchedules) observe(e claudeEnvelope) bool {
	switch e.Type {
	case "assistant":
		if e.Message == nil {
			return false
		}
		for _, b := range e.Message.Content {
			if b.Type == "tool_use" && b.ID != "" && (b.Name == "CronCreate" || b.Name == "CronDelete" || b.Name == "ScheduleWakeup") {
				if s.calls == nil {
					s.calls = make(map[string]claudeBlock)
				}
				s.calls[b.ID] = b
			}
		}
	case "user":
		if e.Message == nil || len(s.calls) == 0 {
			return false
		}
		for _, b := range e.Message.Content {
			call, ok := s.calls[b.ToolUseID]
			if !ok || b.Type != "tool_result" {
				continue
			}
			delete(s.calls, b.ToolUseID)
			var input struct {
				ID, Prompt string
				Stop       bool
			}
			// Claude adds fractional milliseconds of jitter to recurring jobs.
			var result struct {
				ID                       string
				Recurring                bool
				Stopped                  bool
				NextFireAt, ScheduledFor float64
			}
			if b.IsError || json.Unmarshal(call.Input, &input) != nil || json.Unmarshal(e.ToolResult, &result) != nil {
				continue
			}
			task := BackgroundTask{ID: "cron:" + result.ID, ToolID: call.ID, Label: input.Prompt, Timer: "scheduled", Run: int64(result.NextFireAt)}
			switch call.Name {
			case "CronDelete":
				return result.ID == input.ID && s.remove("cron:"+input.ID)
			case "CronCreate":
				if result.ID == "" || result.NextFireAt <= 0 {
					continue
				}
				if result.Recurring {
					task.Timer = "cron"
				}
			case "ScheduleWakeup":
				task.ID, task.Run = "wakeup", int64(result.ScheduledFor)
				if input.Stop {
					return result.Stopped && s.remove(task.ID)
				}
				if task.Run <= 0 {
					continue
				}
			}
			s.remove(task.ID)
			s.tasks = append(s.tasks, task)
			return true
		}
	case "command_lifecycle":
		if e.State != "started" {
			return false
		}
		if e.WakeupSource == "loop_wakeup" {
			for i, t := range s.tasks {
				if t.ID == "wakeup" && t.Run == e.ScheduledFor {
					s.tasks[i].Timer = "fired"
					return true
				}
			}
			return false
		}
		// No job ID is sent. Only consume one-shots due at this scheduled wake,
		// never an ordinary follow-up or an unrelated shell notification.
		if e.WakeupSource != "schedule_wakeup" {
			return false
		}
		at, err := time.Parse(time.RFC3339Nano, e.WrittenAt)
		if err != nil {
			return false
		}
		changed := false
		for i, t := range s.tasks {
			if t.ID != "wakeup" && t.Timer == "scheduled" && t.Run <= at.UnixMilli() {
				s.tasks[i].Timer = "fired"
				changed = true
			}
		}
		return changed
	case "result":
		clear(s.calls)
		before := len(s.tasks)
		s.tasks = slices.DeleteFunc(s.tasks, func(t BackgroundTask) bool { return t.Timer == "fired" })
		return len(s.tasks) != before
	}
	return false
}

func (s *claudeSchedules) remove(id string) bool {
	before := len(s.tasks)
	s.tasks = slices.DeleteFunc(s.tasks, func(t BackgroundTask) bool { return t.ID == id })
	return len(s.tasks) != before
}
