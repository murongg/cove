package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync/atomic"
	"time"
)

// The stdout reader owns updates. The prompt loop alone decides when a
// completed turn can release the session, including after a follow-up.
type acpTasks struct {
	taskList
	provider   Provider
	changed    chan struct{}
	prompts    chan []map[string]any
	ready      atomic.Bool
	hermesRoot string
	qwen       qwenWork
}

func newACPTasks(req RunRequest) *acpTasks {
	if !req.MonitorTasks || req.Provider == ProviderOpenCode {
		return nil
	}
	m := &acpTasks{provider: req.Provider, changed: make(chan struct{}, 1), prompts: make(chan []map[string]any)}
	if req.Provider == ProviderHermes && req.wsl == nil {
		m.hermesRoot = hermesProcessRoot(req)
	}
	return m
}

func (m *acpTasks) set(id, tool, label string, running bool) {
	if m == nil || id == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.tasks, func(t BackgroundTask) bool { return t.ID == id })
	if running == (i >= 0) {
		return
	}
	if running {
		m.tasks = append(m.tasks, BackgroundTask{ID: id, ToolID: tool, Label: label, MonitorOnly: true})
	} else {
		m.tasks = slices.Delete(m.tasks, i, i+1)
	}
	select {
	case m.changed <- struct{}{}:
	default:
	}
}

func (m *acpTasks) observe(u acpUpdate) {
	if m == nil || u.ToolCallID == "" || (u.SessionUpdate != "tool_call" && u.SessionUpdate != "tool_call_update") {
		return
	}
	id := "tool:" + u.ToolCallID
	// Oh My Pi completes the launch call while the job still streams on that ID.
	if m.provider == ProviderOhMyPi && len(u.RawOutput) > 0 {
		var out struct {
			Details struct {
				Async struct{ State, JobID, Type string }
			}
		}
		job := &out.Details.Async
		if json.Unmarshal(u.RawOutput, &out) == nil && job.JobID != "" && job.State == "running" && (u.Status == "completed" || u.Status == "in_progress") {
			m.set(id, u.ToolCallID, firstNonEmpty(u.Title, job.Type, job.JobID), true)
			return
		}
	}
	switch u.Status {
	case "completed", "failed", "error", "cancelled", "canceled":
		m.set(id, "", "", false)
		if m.hermesRoot != "" && u.Status == "completed" && u.Kind == "execute" {
			if proc := hermesProcessID(u); proc != "" {
				m.set(proc, u.ToolCallID, u.Title, true)
			}
		}
	case "", "in_progress", "pending", "running":
		// An unfinished foreground tool alone is not proof of background work.
		var input struct {
			Background      bool
			RunInBackground bool `json:"run_in_background"`
			BackgroundCamel bool `json:"runInBackground"`
			Command         string
		}
		if json.Unmarshal(firstMeaningfulRaw(u.RawInput, u.Args), &input) == nil && (input.Background || input.RunInBackground || input.BackgroundCamel) {
			m.set(id, u.ToolCallID, firstNonEmpty(input.Command, u.Title, u.Name), true)
		}
	}
}

func (m *acpTasks) canSteer() bool { return m != nil && m.ready.Load() }

func (m *acpTasks) steer(ctx context.Context, prompt string, images []string) bool {
	if !m.canSteer() {
		return false
	}
	select {
	case m.prompts <- buildACPPromptBlocks(prompt, images):
		return true
	case <-ctx.Done():
		return false
	}
}

func (m *acpTasks) wait(ctx context.Context, eof <-chan struct{}, session *acpSessionResult, req RunRequest, cfg acpConfig, mode string, rpc func(context.Context, string, any) (acpMessage, error), drain miMoCodeDrain, emit func(Event)) error {
	if m == nil || !m.active() && m.qwen.latest.Load() == nil {
		return nil
	}
	defer m.ready.Store(false)
	var last []BackgroundTask
	var poll <-chan time.Time
	var qwenTasks []BackgroundTask
	var failures int
	for {
		m.mu.Lock()
		current := slices.Clone(m.tasks)
		m.mu.Unlock()
		if m.qwen.latest.Load() != nil {
			next, err := m.qwen.snapshot(ctx, session.SessionID, rpc)
			if err != nil {
				failures++
				if failures >= 3 {
					return err
				}
				if len(qwenTasks) == 0 {
					qwenTasks = []BackgroundTask{{ID: "qwen:session", MonitorOnly: true}}
				}
			} else {
				qwenTasks, failures = next, 0
			}
			current = append(current, qwenTasks...)
			poll = time.After(time.Second)
		}
		if m.hermesRoot != "" {
			owner := firstNonEmpty(session.Meta.Hermes.SessionProvenance.CurrentHermesSessionID, session.SessionID)
			current = m.hermesProcesses(owner, current, emit)
			poll = time.After(time.Second)
		}
		if !slices.Equal(last, current) {
			emit(Event{Kind: EventBackgroundTasks, Tasks: current})
			last = current
		}
		if len(current) == 0 {
			return nil
		}
		if !m.ready.Swap(true) {
			emit(Event{Kind: EventTurnCompleted})
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-eof:
			return fmt.Errorf("%s exited during background execution", cfg.Label)
		case <-m.changed:
		case <-poll:
		case prompt := <-m.prompts:
			m.ready.Store(false)
			if cfg.ModePerTurn || acpRequiresReadOnlyMode(req.Provider, req.Mode) {
				next := *session
				if err := configureACPSession(ctx, rpc, &next, cfg.Label, mode, req); err != nil {
					return err
				}
			}
			resp, err := rpc(ctx, "session/prompt", map[string]any{"sessionId": session.SessionID, "prompt": prompt})
			if err != nil {
				return err
			}
			if resp.Error != nil {
				return fmt.Errorf("%s follow-up: %s", cfg.Label, resp.Error.Message)
			}
			var result acpPromptResult
			if err := json.Unmarshal(resp.Result, &result); err != nil {
				return err
			}
			if result.StopReason != "end_turn" && result.StopReason != "" {
				return fmt.Errorf("%s follow-up: %s", cfg.Label, result.StopReason)
			}
			if err := drain.wait(ctx, eof); err != nil {
				return err
			}
		}
	}
}
