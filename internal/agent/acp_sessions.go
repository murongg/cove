package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
)

type acpInitialization struct {
	RawResult json.RawMessage `json:"-"`
	Meta      struct {
		Steering struct {
			Supported bool `json:"supported"`
		} `json:"steering"`
	} `json:"_meta"`
}

func supportsACPCLISessions(provider Provider) bool {
	switch provider {
	case ProviderOhMyPi, ProviderCodeBuddy, ProviderCursor, ProviderCopilot, ProviderQwen, ProviderKiro, ProviderCline:
		return true
	}
	return false
}

func (w *acpPersistentWorker) initialize(ctx context.Context, provider Provider) (acpInitialization, error) {
	var init acpInitialization
	capabilities := acpClientCapabilities()
	if provider == ProviderCursor {
		capabilities["_meta"] = cursorModelCapabilities()
	}
	params := map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": capabilities,
		"clientInfo":         map[string]string{"name": "cove", "version": "1.0.0"},
	}
	if provider == ProviderQwen {
		params["_meta"] = map[string]any{"qwen.daemon.activeWorkHeartbeat": map[string]any{
			"v": 1, "intervalMs": 5000, "categories": []string{"agent", "notification", "shell", "session", "workflow", "tool"},
		}}
	}
	resp, err := w.callRPC(ctx, "initialize", params)
	if err == nil && resp.Error != nil && resp.Error.Code == -32602 {
		// Strict ACP v1 servers predating elicitation reject unknown clientCapabilities keys.
		fallbackCaps := map[string]any{}
		if provider == ProviderCursor {
			fallbackCaps["_meta"] = cursorModelCapabilities()
		}
		resp, err = w.callRPC(ctx, "initialize", map[string]any{
			"protocolVersion":    1,
			"clientCapabilities": fallbackCaps,
			"clientInfo":         map[string]string{"name": "cove", "version": "1.0.0"},
		})
	}
	if err != nil {
		return init, fmt.Errorf("%s initialize failed: %w", w.label, err)
	}
	if resp.Error != nil {
		return init, fmt.Errorf("%s initialize: %s", w.label, resp.Error.Message)
	}
	// Some older agents omit capabilities. They can still run ordinary prompts.
	init.RawResult = resp.Result
	_ = json.Unmarshal(resp.Result, &init)
	return init, nil
}

func (w *acpPersistentWorker) steer(ctx context.Context, sessionID, prompt string, images []string) bool {
	resp, err := w.callRPC(ctx, "_session/steering", map[string]any{
		"sessionId": sessionID,
		"prompt":    buildACPPromptBlocks(prompt, images),
	})
	if err != nil || resp.Error != nil {
		return false
	}
	var result struct {
		Outcome string `json:"outcome"`
	}
	return json.Unmarshal(resp.Result, &result) == nil && result.Outcome == "injected"
}

func (r acpSessionResult) configOption(id string) acpConfigOptionEntry {
	for _, option := range r.ConfigOptions {
		if option.ID == id || option.Category == id {
			return option
		}
	}
	return acpConfigOptionEntry{}
}

func (o acpConfigOptionEntry) value() string {
	var value string
	_ = json.Unmarshal(o.CurrentValue, &value)
	return value
}

func (r *acpSessionResult) setConfigOptions(options []acpConfigOptionEntry) {
	r.ConfigOptions = options
	if mode := r.configOption("mode").value(); mode != "" {
		r.reportedMode = PermissionMode(mode)
	}
}

func (r acpSessionResult) contextWindow() ContextWindowConfig {
	option := r.configOption("context_window")
	window := ContextWindowConfig{Current: option.value()}
	for _, item := range option.allOptions() {
		value := strings.TrimSpace(item.Value)
		if value == "" || slices.ContainsFunc(window.Choices, func(choice ContextWindowChoice) bool {
			return choice.Value == value
		}) {
			continue
		}
		window.Choices = append(window.Choices, ContextWindowChoice{Value: value, Label: firstNonEmpty(item.Name, item.Label, value)})
	}
	return window
}

func (r acpSessionResult) hermesTiers() []ServiceTier {
	var tiers []ServiceTier
	for _, item := range r.configOption("service_tier").allOptions() {
		tiers = appendTier(tiers, ServiceTier{ID: item.Value, Name: firstNonEmpty(item.Name, item.Label)})
	}
	return tiers
}

func (r acpSessionResult) activeMode() string {
	return firstNonEmpty(string(r.reportedMode), r.configOption("mode").value(), string(r.Modes.CurrentModeID))
}

func (r acpSessionResult) applySessionUpdate(upd acpUpdate) (acpSessionResult, bool) {
	next := r
	switch upd.SessionUpdate {
	case "current_mode_update":
		if upd.CurrentModeID == "" {
			return r, false
		}
		next.reportedMode = upd.CurrentModeID
		return next, true
	case "config_option_update":
		if upd.ConfigOptions == nil {
			return r, false
		}
		next.setConfigOptions(upd.ConfigOptions)
		return next, true
	default:
		return r, false
	}
}

func updateACPSessionConfig(state *atomic.Pointer[acpSessionResult], sessionID string, upd acpUpdate) (prev, next *acpSessionResult) {
	for {
		current := state.Load()
		if current == nil || sessionID != current.SessionID {
			return nil, nil
		}
		updated, changed := current.applySessionUpdate(upd)
		if !changed {
			return nil, nil
		}
		if state.CompareAndSwap(current, &updated) {
			return current, &updated
		}
	}
}

func (r acpSessionResult) configEvent(provider Provider) Event {
	mode := r.activeMode()
	config := &SessionConfig{Mode: PermissionMode(mode)}
	if UsesWorkspaceModes(provider) {
		config.Modes = r.workspaceModes()
	}
	if provider == ProviderHermes {
		config.ServiceTiers = r.hermesTiers()
		config.CurrentTier = r.configOption("service_tier").value()
	}
	if provider == ProviderCodeBuddy {
		window := r.contextWindow()
		config.ContextWindow = &window
	}
	return Event{Kind: EventSessionConfig, SessionID: r.SessionID, SessionConfig: config}
}

func (w *acpPersistentWorker) getLastMode() string {
	w.modeMu.Lock()
	defer w.modeMu.Unlock()
	return w.lastMode
}

func (w *acpPersistentWorker) storeSession(session *acpSessionResult) {
	w.modeMu.Lock()
	w.session.Store(session)
	w.lastMode = ""
	w.modeMu.Unlock()
}

func (w *acpPersistentWorker) commitSessionSetup(expected, configured *acpSessionResult) {
	w.modeMu.Lock()
	defer w.modeMu.Unlock()
	// A live notification received during setup may be newer than the setup snapshot.
	// Hold modeMu across the CAS and lastMode update so concurrent mode updates from
	// the stdout reader cannot be overwritten by a stale setup value.
	if w.session.CompareAndSwap(expected, configured) {
		w.lastMode = configured.activeMode()
	} else if latest := w.session.Load(); latest != nil {
		w.lastMode = latest.activeMode()
	}
}

func (w *acpPersistentWorker) updateSessionConfig(sessionID string, upd acpUpdate) *acpSessionResult {
	w.modeMu.Lock()
	defer w.modeMu.Unlock()
	_, next := updateACPSessionConfig(&w.session, sessionID, upd)
	if next == nil {
		return nil
	}
	// A mid-turn mode or config update can drift the server's active mode away
	// from worker.lastMode. Record the newly reported mode (or invalidate if
	// unspecified) so the next pooled turn re-applies the requested mode.
	switch upd.SessionUpdate {
	case "current_mode_update":
		w.lastMode = string(upd.CurrentModeID)
	case "config_option_update":
		if opt := next.configOption("mode"); opt.ID != "" {
			w.lastMode = opt.value()
		}
	}
	return next
}
