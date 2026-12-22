package agent

import (
	"encoding/json"
	"slices"
	"time"
)

type claudeTimers struct {
	pending map[string]claudeBlock
	jobs    []Schedule
}

func (t *claudeTimers) start(b claudeBlock) {
	switch b.Name {
	case "CronCreate", "CronDelete", "CronList", "ScheduleWakeup":
		if t.pending == nil {
			t.pending = make(map[string]claudeBlock)
		}
		t.pending[b.ID] = b
	}
}

type claudeCron struct {
	ID, Prompt, Cron, HumanSchedule string
	NextFireAt                      float64
	Recurring, Durable              bool
}

// Claude's jitter can produce fractional milliseconds in both timer views.
type claudeScheduleResult struct {
	claudeCron
	Jobs                     []claudeCron
	ScheduledFor             float64
	Stopped, EndedLoopWakeup bool
}

func (t *claudeTimers) add(c claudeCron) {
	if c.Durable || c.ID == "" {
		return
	}
	j := Schedule{ID: c.ID, Name: truncateLine(c.Prompt, 120), Rule: firstNonEmpty(c.HumanSchedule, c.Cron), Once: !c.Recurring}
	if c.NextFireAt > 0 {
		j.Next = time.UnixMilli(int64(c.NextFireAt))
	}
	t.jobs = append(t.jobs, j)
}

func (t *claudeTimers) finish(b claudeBlock, raw json.RawMessage) bool {
	call, ok := t.pending[b.ToolUseID]
	if !ok {
		return false
	}
	delete(t.pending, b.ToolUseID)
	// Only a successful structured result confirms a timer, including the CLI's jitter.
	var result claudeScheduleResult
	if b.IsError || json.Unmarshal(raw, &result) != nil {
		return false
	}
	var input struct{ Prompt, Reason, Cron string }
	_ = json.Unmarshal(call.Input, &input)
	const wakeup = "dynamic-wakeup"
	switch call.Name {
	case "CronCreate":
		result.Prompt, result.Cron = input.Prompt, input.Cron
		t.add(result.claudeCron)
	case "CronList":
		if result.Jobs == nil {
			return false
		}
		t.jobs = nil
		for _, job := range result.Jobs {
			t.add(job)
		}
	case "CronDelete":
		t.jobs = slices.DeleteFunc(t.jobs, func(j Schedule) bool { return j.ID == result.ID || result.EndedLoopWakeup && j.ID == wakeup })
	case "ScheduleWakeup":
		t.jobs = slices.DeleteFunc(t.jobs, func(j Schedule) bool { return j.ID == wakeup })
		if !result.Stopped && result.ScheduledFor > 0 {
			t.jobs = append(t.jobs, Schedule{ID: wakeup, Name: truncateLine(input.Reason, 120), Next: time.UnixMilli(int64(result.ScheduledFor)), Once: true})
		}
	}
	return true
}
