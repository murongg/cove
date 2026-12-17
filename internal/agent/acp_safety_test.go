package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestACPConfigOptionAcceptsValue(t *testing.T) {
	if (acpConfigOptionEntry{}).acceptsValue("high") {
		t.Fatal("zero acpConfigOptionEntry must not accept any value")
	}
	boolTyped := acpConfigOptionEntry{ID: "thinking", Category: "thought_level", Type: "boolean"}
	if boolTyped.acceptsValue("high") {
		t.Fatal("boolean-typed config option must not accept string effort")
	}
	boolVal := acpConfigOptionEntry{ID: "thinking", Category: "thought_level", CurrentValue: json.RawMessage(`true`)}
	if boolVal.acceptsValue("high") {
		t.Fatal("boolean-valued config option must not accept string effort")
	}
	optionless := acpConfigOptionEntry{ID: "effort", Category: "thought_level"}
	if !optionless.acceptsValue("high") {
		t.Fatal("non-boolean optionless config option should accept value")
	}
	selectOpt := acpConfigOptionEntry{
		ID:       "effort",
		Category: "thought_level",
		Type:     "select",
		Options:  []acpConfigSelectOption{{Value: "low"}, {Value: "high"}},
	}
	if !selectOpt.acceptsValue("high") || selectOpt.acceptsValue("medium") {
		t.Fatal("select config option must only accept listed values")
	}
}

func TestACPAvailableModeIDsWithoutCategory(t *testing.T) {
	sess := acpSessionResult{
		ConfigOptions: []acpConfigOptionEntry{
			{
				ID: "mode",
				Options: []acpConfigSelectOption{
					{Value: "default"},
					{Value: "use-spec"},
				},
			},
		},
	}
	got := sess.availableModeIDs()
	if !slices.Equal(got, []string{"default", "use-spec"}) {
		t.Fatalf("availableModeIDs = %v, want [default use-spec]", got)
	}
	if resolved := resolveDroidACPMode(sess, "spec"); resolved != "use-spec" {
		t.Fatalf("resolveDroidACPMode(spec) = %q, want use-spec", resolved)
	}
}

func TestACPEffortValidationAcrossProviders(t *testing.T) {
	providers := []Provider{
		ProviderOpenCode,
		ProviderHermes,
		ProviderDSH,
		ProviderKimi,
		ProviderDroid,
		ProviderMiMoCode,
		ProviderCursor,
	}

	t.Run("omitted_thought_level_skips_fallback_for_all_providers", func(t *testing.T) {
		for _, prov := range providers {
			t.Run(string(prov), func(t *testing.T) {
				sess := acpSessionResult{
					SessionID: "sess-omit",
					ConfigOptions: []acpConfigOptionEntry{
						{ID: "model", Category: "model"},
						{ID: "effort", Category: "thought_level", Type: "select", Options: []acpConfigSelectOption{{Value: "high"}}},
					},
				}
				var calls []string
				call := func(_ context.Context, method string, raw any) (acpMessage, error) {
					params := raw.(map[string]any)
					cid, _ := params["configId"].(string)
					calls = append(calls, method+":"+cid)
					if method == "session/set_config_option" && cid == "model" {
						// Model switch drops thought_level from configOptions.
						return acpMessage{Result: json.RawMessage(`{"configOptions":[{"id":"model","category":"model","currentValue":"fast-model"}]}`)}, nil
					}
					return acpMessage{Error: &acpRPCError{Code: -32602, Message: "unknown configId: " + cid}}, nil
				}
				err := configureACPSession(t.Context(), call, &sess, string(prov), "", RunRequest{
					Provider: prov,
					Model:    "fast-model",
					Effort:   "high",
				})
				if err != nil {
					t.Fatalf("expected omitted thought_level to skip effort without error, got %v (calls=%v)", err, calls)
				}
				if !slices.Equal(calls, []string{"session/set_config_option:model"}) {
					t.Fatalf("unexpected RPC calls: %v", calls)
				}
			})
		}
	})

	t.Run("model_switch_dropping_all_config_options_skips_fallback", func(t *testing.T) {
		sess := acpSessionResult{
			SessionID: "sess-drop-all",
			ConfigOptions: []acpConfigOptionEntry{
				{ID: "model", Category: "model"},
				{ID: "effort", Category: "thought_level", Type: "select", Options: []acpConfigSelectOption{{Value: "high"}}},
			},
		}
		var calls []string
		call := func(_ context.Context, method string, raw any) (acpMessage, error) {
			params := raw.(map[string]any)
			cid, _ := params["configId"].(string)
			calls = append(calls, cid)
			if cid == "model" {
				return acpMessage{Result: json.RawMessage(`{"configOptions":[]}`)}, nil
			}
			return acpMessage{Error: &acpRPCError{Code: -32602, Message: "unknown configId"}}, nil
		}
		if err := configureACPSession(t.Context(), call, &sess, "opencode", "", RunRequest{
			Provider: ProviderOpenCode,
			Model:    "plain-model",
			Effort:   "high",
		}); err != nil {
			t.Fatalf("expected empty refreshed configOptions to skip effort, got %v (calls=%v)", err, calls)
		}
		if !slices.Equal(calls, []string{"model"}) {
			t.Fatalf("unexpected calls: %v", calls)
		}
	})

	t.Run("narrowed_effort_options_skip_unsupported_value_for_all_providers", func(t *testing.T) {
		for _, prov := range providers {
			t.Run(string(prov), func(t *testing.T) {
				sess := acpSessionResult{
					SessionID: "sess-narrow",
					ConfigOptions: []acpConfigOptionEntry{
						{ID: "model", Category: "model"},
						{ID: "effort", Category: "thought_level", Type: "select", Options: []acpConfigSelectOption{{Value: "medium"}, {Value: "high"}}},
					},
				}
				var calls []string
				call := func(_ context.Context, method string, raw any) (acpMessage, error) {
					params := raw.(map[string]any)
					cid, _ := params["configId"].(string)
					val, _ := params["value"].(string)
					calls = append(calls, cid+"="+val)
					if cid == "model" {
						return acpMessage{Result: json.RawMessage(`{"configOptions":[{"id":"model","category":"model","currentValue":"narrow-model"},{"id":"effort","category":"thought_level","type":"select","options":[{"value":"low"},{"value":"high"}]}]}`)}, nil
					}
					return acpMessage{Error: &acpRPCError{Code: -32602, Message: "invalid effort"}}, nil
				}
				err := configureACPSession(t.Context(), call, &sess, string(prov), "", RunRequest{
					Provider: prov,
					Model:    "narrow-model",
					Effort:   "medium",
				})
				if err != nil {
					t.Fatalf("expected unsupported effort to be skipped, got %v (calls=%v)", err, calls)
				}
				if !slices.Equal(calls, []string{"model=narrow-model"}) {
					t.Fatalf("unexpected calls: %v", calls)
				}
			})
		}
	})

	t.Run("boolean_thought_level_skipped_without_fallback_loop", func(t *testing.T) {
		for _, prov := range []Provider{ProviderCursor, ProviderOpenCode, ProviderHermes, ProviderDSH} {
			t.Run(string(prov), func(t *testing.T) {
				sess := acpSessionResult{
					SessionID: "sess-bool",
					ConfigOptions: []acpConfigOptionEntry{
						{ID: "model", Category: "model"},
						{ID: "thinking", Category: "thought_level", Type: "boolean", CurrentValue: json.RawMessage(`true`)},
					},
				}
				var calls []string
				call := func(_ context.Context, method string, raw any) (acpMessage, error) {
					params := raw.(map[string]any)
					cid, _ := params["configId"].(string)
					calls = append(calls, cid)
					return acpMessage{Error: &acpRPCError{Code: -32602, Message: "expected boolean"}}, nil
				}
				err := configureACPSession(t.Context(), call, &sess, string(prov), "", RunRequest{
					Provider: prov,
					Effort:   "high",
				})
				if err != nil {
					t.Fatalf("expected boolean thought_level to be skipped cleanly, got %v (calls=%v)", err, calls)
				}
				if len(calls) != 0 {
					t.Fatalf("expected zero set_config_option calls for boolean toggle, got %v", calls)
				}
			})
		}
	})

	t.Run("select_thought_level_chosen_over_leading_boolean_toggle", func(t *testing.T) {
		for _, prov := range []Provider{ProviderCursor, ProviderDSH, ProviderHermes} {
			t.Run(string(prov), func(t *testing.T) {
				sess := acpSessionResult{
					SessionID: "sess-mixed",
					ConfigOptions: []acpConfigOptionEntry{
						{ID: "thinking", Category: "thought_level", Type: "boolean", CurrentValue: json.RawMessage(`true`)},
						{ID: "reasoning_effort", Category: "thought_level", Type: "select", Options: []acpConfigSelectOption{{Value: "low"}, {Value: "high"}}},
					},
				}
				var applied string
				call := func(_ context.Context, method string, raw any) (acpMessage, error) {
					params := raw.(map[string]any)
					if params["configId"] != "reasoning_effort" {
						return acpMessage{Error: &acpRPCError{Code: -32602, Message: "wrong configId"}}, nil
					}
					applied = params["value"].(string)
					return acpMessage{Result: json.RawMessage(`{}`)}, nil
				}
				if err := configureACPSession(t.Context(), call, &sess, string(prov), "", RunRequest{
					Provider: prov,
					Effort:   "high",
				}); err != nil {
					t.Fatalf("configureACPSession: %v", err)
				}
				if applied != "high" {
					t.Fatalf("applied effort = %q, want high", applied)
				}
			})
		}
	})

	t.Run("omitted_config_options_preserves_fallback_loop", func(t *testing.T) {
		sess := acpSessionResult{SessionID: "sess-load-empty"}
		var tried []string
		call := func(_ context.Context, method string, raw any) (acpMessage, error) {
			params := raw.(map[string]any)
			cid, _ := params["configId"].(string)
			tried = append(tried, cid)
			if cid == "reasoning_effort" {
				return acpMessage{Result: json.RawMessage(`{}`)}, nil
			}
			return acpMessage{Error: &acpRPCError{Code: -32602, Message: "unknown configId"}}, nil
		}
		if err := configureACPSession(t.Context(), call, &sess, "hermes", "", RunRequest{
			Provider: ProviderHermes,
			Effort:   "high",
		}); err != nil {
			t.Fatalf("expected fallback loop to succeed when configOptions omitted, got %v", err)
		}
		if !slices.Equal(tried, []string{"thought_level", "reasoning_effort"}) {
			t.Fatalf("tried = %v, want [thought_level reasoning_effort]", tried)
		}
	})
}

func TestACPSetConfigEmptyAckUpdatesReportedModeForAllProviders(t *testing.T) {
	for _, prov := range []Provider{ProviderHermes, ProviderDroid, ProviderKimi, ProviderAntigravity} {
		t.Run(string(prov), func(t *testing.T) {
			sess := acpSessionResult{
				SessionID: "sess-empty-ack",
				ConfigOptions: []acpConfigOptionEntry{
					{
						ID:           "mode",
						Category:     "mode",
						CurrentValue: json.RawMessage(`"default"`),
						Options: []acpConfigSelectOption{
							{Value: "default"},
							{Value: "accept_edits"},
						},
					},
				},
			}
			call := func(_ context.Context, method string, raw any) (acpMessage, error) {
				if method != "session/set_config_option" {
					t.Fatalf("unexpected RPC %q", method)
				}
				return acpMessage{Result: json.RawMessage(`{}`)}, nil
			}
			if err := configureACPSession(t.Context(), call, &sess, string(prov), "accept_edits", RunRequest{
				Provider: prov,
			}); err != nil {
				t.Fatalf("configureACPSession: %v", err)
			}
			if sess.reportedMode != "accept_edits" {
				t.Fatalf("reportedMode = %q, want accept_edits", sess.reportedMode)
			}
			if got := sess.configEvent(prov).SessionConfig.Mode; got != "accept_edits" {
				t.Fatalf("configEvent.Mode = %q, want accept_edits", got)
			}
		})
	}
}

func TestDroidSpecFailsClosedWhenUnavailableOrOverwritten(t *testing.T) {
	t.Run("missing_spec_in_advertised_catalog_errors_before_prompt", func(t *testing.T) {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("COVE_TEST_ACP_SAFETY_HELPER", "1")
		t.Setenv("COVE_TEST_ACP_SAFETY_SCENARIO", "droid_missing_spec")

		var (
			mu      sync.Mutex
			gotText string
			gotErr  string
		)
		h, err := startDroidACPWithArgs(
			context.Background(),
			exe,
			[]string{"-test.run=^TestHelperACPSafetyServer$"},
			RunRequest{
				Provider:     ProviderDroid,
				WorktreePath: t.TempDir(),
				Mode:         ModeDroidSpec,
				Prompt:       "Inspect safely without writing",
			},
			func(ev Event) {
				mu.Lock()
				defer mu.Unlock()
				if ev.Kind == EventText {
					gotText += ev.Text
				}
				if ev.Kind == EventError {
					gotErr = ev.Err
				}
			},
		)
		if err != nil {
			t.Fatalf("startDroidACPWithArgs: %v", err)
		}
		select {
		case <-h.Done():
		case <-time.After(10 * time.Second):
			h.Cancel()
			t.Fatal("timed out waiting for Droid spec fail-closed turn")
		}
		mu.Lock()
		defer mu.Unlock()
		if gotText != "" {
			t.Fatalf("prompt must not be sent when spec mode is unavailable, got text %q", gotText)
		}
		if gotErr == "" || (!strings.Contains(strings.ToLower(gotErr), "spec") && !strings.Contains(strings.ToLower(gotErr), "plan")) {
			t.Fatalf("expected clear read-only spec/plan error, got %q", gotErr)
		}
	})

	t.Run("model_switch_overwriting_spec_mode_fails_closed", func(t *testing.T) {
		sess := acpSessionResult{
			SessionID: "droid-sess-1",
			ConfigOptions: []acpConfigOptionEntry{
				{ID: "mode", Category: "mode", CurrentValue: json.RawMessage(`"auto-medium"`), Options: []acpConfigSelectOption{{Value: "auto-medium"}, {Value: "spec"}}},
				{ID: "model", Category: "model"},
			},
		}
		call := func(_ context.Context, method string, raw any) (acpMessage, error) {
			params := raw.(map[string]any)
			if params["configId"] == "mode" {
				return acpMessage{Result: json.RawMessage(`{"configOptions":[{"id":"mode","category":"mode","currentValue":"spec"},{"id":"model","category":"model"}]}`)}, nil
			}
			if params["configId"] == "model" {
				return acpMessage{Result: json.RawMessage(`{"configOptions":[{"id":"mode","category":"mode","currentValue":"auto-medium"},{"id":"model","category":"model","currentValue":"new-model"}]}`)}, nil
			}
			return acpMessage{}, nil
		}
		err := configureACPSession(t.Context(), call, &sess, "droid exec --output-format acp", "spec", RunRequest{
			Provider: ProviderDroid,
			Mode:     ModeDroidSpec,
			Model:    "new-model",
		})
		if err == nil {
			t.Fatal("expected error when model switch replaced Droid spec mode with auto-medium")
		}
	})

	t.Run("plan_mode_on_other_acp_providers_fails_closed_when_empty", func(t *testing.T) {
		for _, tc := range []struct {
			provider Provider
			mode     PermissionMode
		}{
			{ProviderAntigravity, ModeAgyPlan},
			{ProviderKimi, ModeKimiPlan},
			{ProviderDroid, ModePlan},
		} {
			sess := acpSessionResult{SessionID: "sess-ro"}
			err := configureACPSession(t.Context(), func(context.Context, string, any) (acpMessage, error) {
				t.Fatal("unexpected RPC call when read-only mode is empty")
				return acpMessage{}, nil
			}, &sess, string(tc.provider), "", RunRequest{Provider: tc.provider, Mode: tc.mode})
			if err == nil {
				t.Fatalf("%s/%s: expected read-only mode error when resolved mode is empty", tc.provider, tc.mode)
			}
		}
	})
}

func TestPooledACPModeDriftInvalidationAndReadOnlyReapply(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	t.Run("current_mode_update_and_config_option_update_invalidate_lastMode", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			scenario string
			provider Provider
			mode     PermissionMode
			wantMode string
		}{
			{"hermes_current_mode_update", "drift_current_mode", ProviderHermes, ModeHermesAcceptEdits, "accept_edits"},
			{"antigravity_current_mode_update", "drift_current_mode", ProviderAntigravity, ModeAgyAuto, "auto"},
			{"kimi_config_option_update", "drift_config_option", ProviderKimi, ModeKimiYolo, "yolo"},
			{"droid_config_option_update", "drift_config_option", ProviderDroid, ModeDroidAutoMedium, "auto-medium"},
			{"hermes_set_model_mode_change", "drift_set_model", ProviderHermes, ModeHermesAcceptEdits, "accept_edits"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Setenv("COVE_TEST_ACP_SAFETY_HELPER", "1")
				t.Setenv("COVE_TEST_ACP_SAFETY_SCENARIO", tc.scenario)

				pool := newACPSessionPool()
				defer pool.CloseAll()
				workDir := t.TempDir()

				runTurn := func(prompt, model string) (string, []PermissionMode) {
					t.Helper()
					var (
						mu       sync.Mutex
						text     string
						cfgModes []PermissionMode
					)
					req := RunRequest{
						Provider:     tc.provider,
						ThreadID:     "pool-drift-thread",
						WorktreePath: workDir,
						Mode:         tc.mode,
						Model:        model,
						Prompt:       prompt,
					}
					var (
						h   *RunHandle
						err error
					)
					args := []string{"-test.run=^TestHelperACPSafetyServer$"}
					switch tc.provider {
					case ProviderHermes:
						h, err = startHermesACPWithArgsAndPool(context.Background(), pool, exe, args, req, func(ev Event) {
							mu.Lock()
							defer mu.Unlock()
							if ev.Kind == EventError {
								t.Errorf("unexpected error: %s", ev.Err)
							}
							if ev.Kind == EventText {
								text += ev.Text
							}
							if ev.Kind == EventSessionConfig && ev.SessionConfig != nil && ev.SessionConfig.Mode != "" {
								cfgModes = append(cfgModes, ev.SessionConfig.Mode)
							}
						})
					case ProviderAntigravity:
						h, err = startAntigravityACPWithArgsAndPool(context.Background(), pool, exe, args, req, func(ev Event) {
							mu.Lock()
							defer mu.Unlock()
							if ev.Kind == EventError {
								t.Errorf("unexpected error: %s", ev.Err)
							}
							if ev.Kind == EventText {
								text += ev.Text
							}
							if ev.Kind == EventSessionConfig && ev.SessionConfig != nil && ev.SessionConfig.Mode != "" {
								cfgModes = append(cfgModes, ev.SessionConfig.Mode)
							}
						})
					case ProviderKimi:
						h, err = startKimiACPWithArgsAndPool(context.Background(), pool, exe, args, req, func(ev Event) {
							mu.Lock()
							defer mu.Unlock()
							if ev.Kind == EventError {
								t.Errorf("unexpected error: %s", ev.Err)
							}
							if ev.Kind == EventText {
								text += ev.Text
							}
							if ev.Kind == EventSessionConfig && ev.SessionConfig != nil && ev.SessionConfig.Mode != "" {
								cfgModes = append(cfgModes, ev.SessionConfig.Mode)
							}
						})
					case ProviderDroid:
						h, err = startDroidACPWithArgsAndPool(context.Background(), pool, exe, args, req, func(ev Event) {
							mu.Lock()
							defer mu.Unlock()
							if ev.Kind == EventError {
								t.Errorf("unexpected error: %s", ev.Err)
							}
							if ev.Kind == EventText {
								text += ev.Text
							}
							if ev.Kind == EventSessionConfig && ev.SessionConfig != nil && ev.SessionConfig.Mode != "" {
								cfgModes = append(cfgModes, ev.SessionConfig.Mode)
							}
						})
					}
					if err != nil {
						t.Fatalf("start turn: %v", err)
					}
					select {
					case <-h.Done():
					case <-time.After(10 * time.Second):
						h.Cancel()
						t.Fatal("timed out waiting for pooled turn")
					}
					mu.Lock()
					defer mu.Unlock()
					return text, cfgModes
				}

				modelTurn1 := ""
				if tc.scenario == "drift_set_model" {
					modelTurn1 = "drifting-model"
				}
				reply1, _ := runTurn("turn 1", modelTurn1)
				if tc.scenario != "drift_set_model" && !strings.Contains(reply1, "mode="+tc.wantMode) {
					t.Fatalf("turn 1 reply = %q, want mode=%s", reply1, tc.wantMode)
				}

				// Turn 2 reuses the warm worker; after mid-turn drift, mode MUST be re-applied.
				reply2, _ := runTurn("turn 2", "")
				if !strings.Contains(reply2, "mode="+tc.wantMode) {
					t.Fatalf("turn 2 reply = %q, want mode=%s (mode was not re-applied after drift)", reply2, tc.wantMode)
				}
				if !strings.Contains(reply2, "set_count=2") {
					t.Fatalf("turn 2 reply = %q, want set_count=2 (expected mode to be re-applied on turn 2)", reply2)
				}
			})
		}
	})

	t.Run("read_only_plan_spec_reapplied_every_pooled_turn_even_without_update", func(t *testing.T) {
		for _, tc := range []struct {
			provider Provider
			mode     PermissionMode
			wantMode string
		}{
			{ProviderAntigravity, ModeAgyPlan, "plan"},
			{ProviderKimi, ModeKimiPlan, "plan"},
			{ProviderDroid, ModeDroidSpec, "spec"},
		} {
			t.Run(string(tc.provider), func(t *testing.T) {
				t.Setenv("COVE_TEST_ACP_SAFETY_HELPER", "1")
				t.Setenv("COVE_TEST_ACP_SAFETY_SCENARIO", "silent_plan_exit")

				pool := newACPSessionPool()
				defer pool.CloseAll()
				workDir := t.TempDir()
				args := []string{"-test.run=^TestHelperACPSafetyServer$"}

				runTurn := func(prompt string) string {
					t.Helper()
					var (
						mu   sync.Mutex
						text string
					)
					req := RunRequest{
						Provider:     tc.provider,
						ThreadID:     "pool-ro-thread",
						WorktreePath: workDir,
						Mode:         tc.mode,
						Prompt:       prompt,
					}
					var (
						h   *RunHandle
						err error
					)
					onEvent := func(ev Event) {
						mu.Lock()
						defer mu.Unlock()
						if ev.Kind == EventError {
							t.Errorf("unexpected error: %s", ev.Err)
						}
						if ev.Kind == EventText {
							text += ev.Text
						}
					}
					switch tc.provider {
					case ProviderAntigravity:
						h, err = startAntigravityACPWithArgsAndPool(context.Background(), pool, exe, args, req, onEvent)
					case ProviderKimi:
						h, err = startKimiACPWithArgsAndPool(context.Background(), pool, exe, args, req, onEvent)
					case ProviderDroid:
						h, err = startDroidACPWithArgsAndPool(context.Background(), pool, exe, args, req, onEvent)
					}
					if err != nil {
						t.Fatalf("start turn: %v", err)
					}
					select {
					case <-h.Done():
					case <-time.After(10 * time.Second):
						h.Cancel()
						t.Fatal("timed out waiting for read-only pooled turn")
					}
					mu.Lock()
					defer mu.Unlock()
					return text
				}

				if reply1 := runTurn("turn 1"); !strings.Contains(reply1, "mode="+tc.wantMode) {
					t.Fatalf("turn 1 reply = %q, want mode=%s", reply1, tc.wantMode)
				}
				// Server silently exited read-only mode at end of turn 1 without notifying us.
				if reply2 := runTurn("turn 2"); !strings.Contains(reply2, "mode="+tc.wantMode) || !strings.Contains(reply2, "set_count=2") {
					t.Fatalf("turn 2 reply = %q, want re-applied mode=%s with set_count=2", reply2, tc.wantMode)
				}
			})
		}
	})
}

func TestUnpooledStartACPHandlesModeAndConfigUpdates(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("COVE_TEST_ACP_SAFETY_HELPER", "1")
	t.Setenv("COVE_TEST_ACP_SAFETY_SCENARIO", "unpooled_mode_updates")

	var (
		mu       sync.Mutex
		cfgModes []PermissionMode
		gotErr   string
	)
	h, err := startACP(
		context.Background(),
		exe,
		acpConfig{
			Label:        "unpooled-acp",
			ProviderName: "UnpooledACP",
			Args:         []string{"-test.run=^TestHelperACPSafetyServer$"},
			ModeID:       "accept_edits",
		},
		RunRequest{
			Provider:     ProviderHermes,
			WorktreePath: t.TempDir(),
			Mode:         ModeHermesAcceptEdits,
			Prompt:       "Trigger live mode updates",
		},
		func(ev Event) {
			mu.Lock()
			defer mu.Unlock()
			if ev.Kind == EventError {
				gotErr = ev.Err
			}
			if ev.Kind == EventSessionConfig && ev.SessionConfig != nil && ev.SessionConfig.Mode != "" {
				cfgModes = append(cfgModes, ev.SessionConfig.Mode)
			}
		},
	)
	if err != nil {
		t.Fatalf("startACP: %v", err)
	}
	select {
	case <-h.Done():
	case <-time.After(10 * time.Second):
		h.Cancel()
		t.Fatal("timed out waiting for unpooled ACP turn")
	}
	mu.Lock()
	defer mu.Unlock()
	if gotErr != "" {
		t.Fatalf("unexpected error: %s", gotErr)
	}
	if slices.Contains(cfgModes, PermissionMode("foreign-mode")) {
		t.Fatalf("must ignore updates for other sessionIds, got %v", cfgModes)
	}
	want := []PermissionMode{"accept_edits", "config-updated", "default"}
	if !slices.Equal(cfgModes, want) {
		t.Fatalf("EventSessionConfig modes = %v, want %v", cfgModes, want)
	}
}

func TestHelperACPSafetyServer(t *testing.T) {
	if os.Getenv("COVE_TEST_ACP_SAFETY_HELPER") != "1" {
		return
	}
	scenario := os.Getenv("COVE_TEST_ACP_SAFETY_SCENARIO")
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	writeLine := func(v any) {
		b, _ := json.Marshal(v)
		_, _ = fmt.Fprintln(os.Stdout, string(b))
	}

	const sid = "safety-sess-1"
	activeMode := "default"
	setModeCount := 0

	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var msg acpMessage
		if json.Unmarshal([]byte(line), &msg) != nil {
			continue
		}
		switch msg.Method {
		case "initialize":
			writeLine(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"protocolVersion": 1}})

		case "session/new":
			res := map[string]any{"sessionId": sid}
			switch scenario {
			case "droid_missing_spec":
				res["modes"] = map[string]any{
					"currentModeId": "auto-medium",
					"availableModes": []map[string]any{
						{"id": "normal", "name": "Normal"},
						{"id": "auto-medium", "name": "Auto Medium"},
						{"id": "auto-high", "name": "Auto High"},
					},
				}
			case "drift_config_option", "drift_set_model":
				res["configOptions"] = []map[string]any{
					{
						"id":           "mode",
						"category":     "mode",
						"currentValue": activeMode,
						"options": []map[string]any{
							{"value": "default"},
							{"value": "accept_edits"},
							{"value": "yolo"},
							{"value": "auto-medium"},
						},
					},
					{
						"id":       "model",
						"category": "model",
						"options": []map[string]any{
							{"value": "drifting-model"},
						},
					},
				}
			case "unpooled_mode_updates":
				res["configOptions"] = []map[string]any{
					{
						"id":           "mode",
						"category":     "mode",
						"currentValue": activeMode,
						"options": []map[string]any{
							{"value": "default"},
							{"value": "accept_edits"},
							{"value": "config-updated"},
						},
					},
				}
			}
			writeLine(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": res})

		case "session/set_mode":
			var p struct {
				ModeID string `json:"modeId"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			activeMode = p.ModeID
			setModeCount++
			writeLine(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})

		case "session/set_config_option":
			var p struct {
				ConfigID string `json:"configId"`
				Value    string `json:"value"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			if p.ConfigID == "mode" {
				activeMode = p.Value
				setModeCount++
				writeLine(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})
				continue
			}
			if p.ConfigID == "model" && scenario == "drift_set_model" {
				// Switching models implicitly resets mode back to default in echoed configOptions.
				activeMode = "default"
				writeLine(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"result": map[string]any{
						"configOptions": []map[string]any{
							{
								"id":           "mode",
								"category":     "mode",
								"currentValue": activeMode,
								"options": []map[string]any{
									{"value": "default"},
									{"value": "accept_edits"},
								},
							},
							{
								"id":           "model",
								"category":     "model",
								"currentValue": p.Value,
							},
						},
					},
				})
				continue
			}
			writeLine(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})

		case "session/prompt":
			reply := fmt.Sprintf("mode=%s set_count=%d", activeMode, setModeCount)
			writeLine(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": sid,
					"update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"content":       map[string]any{"type": "text", "text": reply},
					},
				},
			})
			switch scenario {
			case "drift_current_mode":
				activeMode = "default"
				writeLine(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "current_mode_update",
							"currentModeId": activeMode,
						},
					},
				})
			case "drift_config_option":
				activeMode = "default"
				writeLine(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "config_option_update",
							"configOptions": []map[string]any{
								{
									"id":           "mode",
									"category":     "mode",
									"currentValue": activeMode,
									"options": []map[string]any{
										{"value": "default"},
										{"value": "yolo"},
										{"value": "auto-medium"},
									},
								},
							},
						},
					},
				})
			case "silent_plan_exit":
				activeMode = "writable-default"
			case "unpooled_mode_updates":
				writeLine(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": "other-session",
						"update": map[string]any{
							"sessionUpdate": "current_mode_update",
							"currentModeId": "foreign-mode",
						},
					},
				})
				writeLine(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "config_option_update",
							"configOptions": []map[string]any{
								{"id": "mode", "category": "mode", "currentValue": "config-updated"},
							},
						},
					},
				})
				writeLine(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "current_mode_update",
							"currentModeId": "default",
						},
					},
				})
			}
			writeLine(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"stopReason": "end_turn"}})
		}
	}
	os.Exit(0)
}
