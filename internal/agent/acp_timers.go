package agent

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"
)

// TimerSource publishes replacement snapshots until the worker exits or the pane detaches.
type TimerSource interface {
	Watch(context.Context, func([]Schedule) bool)
}

// SessionTimers lives with a pooled CLI, including the idle time between turns.
// Only its stdout reader writes. Each pane observes an immutable snapshot.
type SessionTimers struct {
	provider Provider
	session  string
	done     <-chan struct{}
	pending  map[string]acpUpdate
	mu       sync.Mutex
	jobs     []Schedule
	changed  chan struct{}
}

func (t *SessionTimers) Watch(ctx context.Context, yield func([]Schedule) bool) {
	for ctx.Err() == nil {
		rows, changed := t.Snapshot()
		if !yield(rows) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.done:
			return
		case <-changed:
		}
	}
}

func (t *SessionTimers) Snapshot() ([]Schedule, <-chan struct{}) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.changed == nil {
		t.changed = make(chan struct{})
	}
	return slices.Clone(t.jobs), t.changed
}

func (t *SessionTimers) replace(jobs []Schedule) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.jobs = activeSchedules(jobs)
	if t.changed != nil {
		close(t.changed)
		t.changed = nil
	}
}

func (t *SessionTimers) update(session string, u acpUpdate) {
	if session == "" || session != t.session {
		return
	}
	if t.provider == ProviderQwen && u.SessionUpdate == "user_message_chunk" && u.Meta.Source == "cron" {
		text := strings.TrimSpace(extractACPTextContent(u.Content, u.Text))
		jobs, _ := t.Snapshot()
		t.replace(slices.DeleteFunc(jobs, func(j Schedule) bool { return j.Once && j.Name == text }))
		return
	}
	if (u.SessionUpdate != "tool_call" && u.SessionUpdate != "tool_call_update") || u.ToolCallID == "" {
		return
	}
	id := u.ToolCallID
	call := t.pending[id]
	if name := firstNonEmpty(u.Meta.ToolName, u.Name, u.Title); call.Name == "" {
		name = strings.ToLower(name)
		if !(t.provider == ProviderQwen && (name == "cron_create" || name == "cron_delete" || name == "loop_wakeup") ||
			t.provider == ProviderAntigravity && (name == "schedule" || name == "manage_task")) {
			return
		}
		call.Name = name
	}
	if raw := firstMeaningfulRaw(u.RawInput, u.Args); len(raw) > 0 {
		call.RawInput = raw
	}
	switch u.Status {
	case "failed", "cancelled", "error":
		delete(t.pending, id)
	case "completed":
		delete(t.pending, id)
		if t.provider == ProviderAntigravity {
			t.antigravityResult(call, u)
		} else {
			t.qwenResult(call, extractACPToolOutput(u.Content, u.RawOutput))
		}
	default:
		if t.pending == nil {
			t.pending = map[string]acpUpdate{}
		}
		t.pending[id] = call
	}
}

func (t *SessionTimers) qwenResult(call acpUpdate, result string) {
	var input struct {
		Cron, Prompt, Reason, ID string
		Durable                  bool
		Recurring                *bool
	}
	if json.Unmarshal(call.RawInput, &input) != nil || input.Durable {
		return
	}
	jobs, _ := t.Snapshot()
	switch call.Name {
	case "cron_create":
		fields := strings.Fields(result)
		if len(fields) < 3 || fields[0] != "Scheduled" || input.Cron == "" || strings.Contains(result, "[durable]") {
			return
		}
		id := fields[1]
		if fields[1] == "recurring" || fields[1] == "one-shot" {
			if len(fields) < 4 {
				return
			}
			id = fields[3]
		}
		jobs = append(jobs, Schedule{ID: id, Name: input.Prompt, Rule: input.Cron, Once: input.Recurring != nil && !*input.Recurring})
	case "cron_delete":
		if !strings.HasPrefix(result, "Cancelled ") {
			return
		}
		jobs = slices.DeleteFunc(jobs, func(j Schedule) bool { return j.ID == input.ID })
	case "loop_wakeup":
		_, stamp, ok := strings.Cut(result, " scheduled for ")
		if !ok {
			_, stamp, _ = strings.Cut(result, "Scheduled for: ")
		}
		stamp, _, _ = strings.Cut(stamp, " ")
		next, err := time.Parse(time.RFC3339, stamp)
		if err != nil {
			return
		}
		// Qwen replaces the previous wakeup whenever a loop schedules its next step.
		jobs = slices.DeleteFunc(jobs, func(j Schedule) bool { return j.ID == "loop_wakeup" })
		jobs = append(jobs, Schedule{ID: "loop_wakeup", Name: firstNonEmpty(input.Reason, input.Prompt), Next: next, Once: true})
	}
	t.replace(jobs)
}
