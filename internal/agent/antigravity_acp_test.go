package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestHelperACPServer acts as a hermetic in-process fake `agy acp` stdio
// JSON-RPC 2.0 server when re-executed by ACP unit tests with
// COVE_TEST_ACP_HELPER=1. It never runs during normal `go test` execution.
func TestHelperACPServer(t *testing.T) {
	if os.Getenv("COVE_TEST_ACP_HELPER") != "1" {
		return
	}
	runFixtureACPServer()
}

func runFixtureACPServer() {
	scenario := os.Getenv("COVE_TEST_ACP_SCENARIO")
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)

	write := func(v any) {
		b, _ := json.Marshal(v)
		_, _ = fmt.Fprintln(os.Stdout, string(b))
	}

	var sid string
	var qwenStep int
	var authMethod string
	var sawMode, sawModel, sawImage, exitedPlan bool
	var lastModeID, lastModelID, lastEffort string
	if scenario == "fixture_cli_modes" {
		lastModeID = "configured"
	}
	mimoOptions := []map[string]any{{"id": "mode", "category": "mode"}, {"id": "model", "category": "model"}}
	var lastAddDirs []string
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var msg acpMessage
		if json.Unmarshal([]byte(line), &msg) != nil {
			continue
		}
		if (scenario == "resume_rejected" && (msg.Method == "session/resume" || msg.Method == "session/load")) ||
			((scenario == "resume_via_load" || scenario == "fixture_cli") && msg.Method == "session/resume") ||
			scenario == "reject_"+msg.Method ||
			(scenario == "reject_model" && (msg.Method == "session/set_model" || msg.Method == "session/set_config_option")) {
			write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32602, "message": "Synthetic rejection"}})
			continue
		}

		switch msg.Method {
		case "initialize":
			if scenario == "qwen_tasks" && !strings.Contains(string(msg.Params), `"qwen.daemon.activeWorkHeartbeat"`) {
				write(map[string]any{"id": msg.ID, "error": map[string]any{"code": -32600, "message": "missing active work capability"}})
				continue
			}
			if scenario == "grok" {
				write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{
					"protocolVersion": 1,
					"authMethods":     []map[string]string{{"id": "cached_token"}, {"id": "xai.api_key"}},
				}})
				continue
			}
			if scenario == "antigravity_api_key" {
				write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{
					"protocolVersion": 1,
					"authMethods":     []map[string]string{{"id": "oauth-personal"}, {"id": "gemini-api-key"}},
				}})
				continue
			}
			write(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result": map[string]any{
					"protocolVersion": 1,
					"agentCapabilities": map[string]any{
						"loadSession":        true,
						"promptCapabilities": map[string]any{"image": true},
					},
				},
			})

		case "authenticate":
			var p struct {
				MethodID string                  `json:"methodId"`
				Meta     struct{ Headless bool } `json:"_meta"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			if p.Meta.Headless {
				authMethod = p.MethodID
			}
			write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})

		case "session/new":
			var newP struct {
				AdditionalDirectories []string `json:"additionalDirectories"`
			}
			_ = json.Unmarshal(msg.Params, &newP)
			lastAddDirs = newP.AdditionalDirectories
			sid = "acp-sess-101"
			var configOptions []map[string]any
			if scenario == "opencode_modes" {
				lastModeID = "configured"
				configOptions = []map[string]any{{
					"id": "mode", "category": "mode", "currentValue": lastModeID,
					"options": []map[string]string{{"value": "configured"}, {"value": "Sample-X"}, {"value": "yolo"}},
				}}
			} else if scenario == "advertised_effort" {
				configOptions = []map[string]any{{"id": "synthetic-effort", "category": "thought_level"}}
			} else if scenario == "mimocode" || scenario == "fixture_cli_modes" {
				configOptions = mimoOptions
			}
			if scenario == "acp_models_kimi" {
				configOptions = []map[string]any{
					{
						"id":       "model",
						"category": "model",
						"options": []map[string]any{
							{"value": "kimi-k3-pro", "name": "Kimi K3 Pro"},
							{"value": "kimi-for-coding", "name": "Kimi for Coding"},
						},
					},
					{
						"id":       "thought_level",
						"category": "thought_level",
						"options": []map[string]any{
							{"value": "low", "name": "Low"},
							{"value": "high", "name": "High"},
						},
					},
				}
			}
			if scenario == "acp_models_dsh" {
				configOptions = []map[string]any{
					{
						"id":       "model",
						"category": "model",
						"options": []map[string]any{
							{"value": "deepseek-v4-pro", "name": "DeepSeek V4 Pro"},
							{"value": "deepseek-v4-flash", "name": "DeepSeek V4 Flash"},
						},
					},
					{
						"id":       "reasoning_effort",
						"category": "thought_level",
						"options": []map[string]any{
							{"value": "low", "name": "Low"},
							{"value": "medium", "name": "Medium"},
							{"value": "high", "name": "High"},
							{"value": "max", "name": "Max"},
						},
					},
				}
			}
			var availModels []map[string]any
			if scenario == "acp_models_kimi" {
				availModels = []map[string]any{
					{"modelId": "kimi-k3-pro", "name": "Kimi K3 Pro"},
				}
			} else if scenario != "acp_models_dsh" {
				availModels = []map[string]any{
					{"modelId": "gemini-4-neon-high", "name": "Gemini 4 Neon (High)"},
				}
			}
			res := map[string]any{
				"sessionId":     sid,
				"configOptions": configOptions,
			}
			if len(availModels) > 0 {
				res["models"] = map[string]any{"availableModels": availModels}
			}
			write(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result":  res,
			})

		case "session/fork", "unstable_session/fork":
			want := "session/fork"
			if os.Getenv("COVE_TEST_ACP_BINARY") == "omp" {
				want = "unstable_session/fork"
			}
			if scenario != "fixture_cli" || msg.Method != want {
				write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32601, "message": "Unknown method"}})
				continue
			}
			sid = "mock-fork"
			write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]string{"sessionId": sid}})

		case "session/resume", "session/load":
			var p struct {
				SessionID string `json:"sessionId"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			sid = p.SessionID
			if scenario == "mimocode" || scenario == "fixture_cli_modes" {
				write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"configOptions": mimoOptions}})
				continue
			}
			if scenario == "resume_wrong_session" {
				write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{
					"_meta": map[string]any{"hermes": map[string]any{"sessionProvenance": map[string]any{"acpSessionId": "synthetic-replacement"}}},
				}})
				continue
			}
			write(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result":  map[string]any{"sessionId": sid},
			})

		case "session/set_mode":
			if scenario == "opencode_modes" {
				write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32602, "message": "mode not found"}})
				continue
			}
			var p struct {
				ModeID string `json:"modeId"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			lastModeID = p.ModeID
			sawMode = true
			write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})

		case "session/set_model":
			if scenario == "opencode_config_fallback" {
				write(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"error":   map[string]any{"code": -32601, "message": "method not found"},
				})
				continue
			}
			var p struct {
				ModelID string `json:"modelId"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			lastModelID = p.ModelID
			sawModel = true
			write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})

		case "session/set_config_option":
			var p struct {
				ConfigID string `json:"configId"`
				Value    string `json:"value"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			if scenario == "advertised_effort" && p.ConfigID != "synthetic-effort" {
				write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32602, "message": "Unknown config ID"}})
				continue
			}
			if scenario == "hermes_env" && p.ConfigID == "thought_level" {
				write(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"error":   map[string]any{"code": -32602, "message": "unknown configId thought_level"},
				})
				continue
			}
			switch p.ConfigID {
			case "mode":
				lastModeID = p.Value
				sawMode = true
			case "model":
				lastModelID = p.Value
				sawModel = true
			case "thought_level", "reasoning_effort":
				lastEffort = p.Value
			}
			write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})

		case "qwen/status/session/tasks":
			if scenario != "qwen_tasks" || !strings.Contains(string(msg.Params), sid) {
				os.Exit(92)
			}
			qwenStep++
			var timers []map[string]any
			if qwenStep == 1 {
				timers = append(timers, map[string]any{"id": "mock-timer", "enabled": true, "prompt": "mock reminder"})
			} else if qwenStep == 2 {
				for _, source := range []string{"background_task_completed", "background_notification"} {
					write(json.RawMessage(`{"method":"session/update","params":{"sessionId":"acp-sess-101","update":{"sessionUpdate":"agent_message_chunk","text":"mock notice","_meta":{"source":"` + source + `","qwenDiscreteMessage":true,"backgroundTask":{"taskId":"mock-id"}}}}}`))
				}
				write(json.RawMessage(`{"method":"qwen/notify/channel/active-work","params":{"v":1,"seq":2,"sessions":[{"sessionId":"acp-sess-101","holds":[{"category":"session","id":"session:active-turn"}]}]}}`))
			} else {
				write(json.RawMessage(`{"method":"session/update","params":{"sessionId":"acp-sess-101","update":{"sessionUpdate":"agent_message_chunk","text":"mock result"}}}`))
				write(json.RawMessage(`{"method":"qwen/notify/channel/active-work","params":{"v":1,"seq":3,"sessions":[{"sessionId":"other","hasRunningBackgroundTasks":true},{"sessionId":"acp-sess-101","holds":[]}]}}`))
			}
			write(map[string]any{"id": msg.ID, "result": map[string]any{"sessionId": sid, "tasks": []any{}, "scheduledTasks": timers}})
		case "session/prompt":
			if scenario == "qwen_tasks" {
				write(json.RawMessage(`{"method":"qwen/notify/channel/active-work","params":{"v":1,"seq":1,"sessions":[{"sessionId":"acp-sess-101","holds":[]}]}}`))
				write(map[string]any{"id": msg.ID, "result": map[string]string{"stopReason": "end_turn"}})
				continue
			}
			if scenario == "hermes_process" {
				write(json.RawMessage(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-sess-101","update":{"sessionUpdate":"tool_call_update","toolCallId":"mock-shell","kind":"execute","status":"completed","content":[{"type":"content","content":{"type":"text","text":"terminal result\n- **output:** Background process started\n- **session_id:** proc_ab12"}}]}}}`))
				write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]string{"stopReason": "end_turn"}})
				continue
			}
			if scenario == "background_grok" || scenario == "background_tool" {
				update := func(session, data string) {
					write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": session, "update": json.RawMessage(data)}})
				}
				if strings.Contains(string(msg.Params), "follow up") {
					update(sid, `{"sessionUpdate":"agent_message_chunk","text":"mock result"}`)
					if scenario == "background_grok" {
						update(sid, `{"sessionUpdate":"task_completed","output":"mock output"}`)
					} else {
						update(sid, `{"sessionUpdate":"tool_call_update","toolCallId":"build","status":"completed"}`)
					}
				} else if scenario == "background_grok" {
					update(sid, `{"sessionUpdate":"task_backgrounded","monitor_description":"mock task"}`)
					update("other", `{"sessionUpdate":"task_completed"}`)
				} else {
					update(sid, `{"sessionUpdate":"tool_call","toolCallId":"build","title":"mock task","status":"in_progress","rawInput":{"background":true}}`)
					update("other", `{"sessionUpdate":"tool_call_update","toolCallId":"build","status":"completed"}`)
				}
				write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]string{"stopReason": "end_turn"}})
				continue
			}
			if scenario == "opencode_background" || scenario == "opencode_timer" {
				update := func(data string) {
					write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": sid, "update": json.RawMessage(data)}})
				}
				if scenario == "opencode_timer" {
					update(`{"sessionUpdate":"tool_call_update","toolCallId":"mock-schedule","status":"completed","rawOutput":{"metadata":{"toolCalls":[{"tool":"automation.create","status":"completed","input":{"trigger":{"type":"at"},"action":{"type":"prompt"}}}]}}}`)
				} else if strings.Contains(string(msg.Params), "follow up") {
					update(`{"sessionUpdate":"agent_message_chunk","text":"follow-up received"}`)
				} else {
					update(`{"sessionUpdate":"tool_call","toolCallId":"mock-tool","kind":"execute","title":"watch mock build"}`)
					update(`{"sessionUpdate":"tool_call_update","toolCallId":"mock-tool","status":"completed","rawOutput":{"metadata":{"status":"running","shellID":"sh_mock"}}}`)
					update(`{"sessionUpdate":"agent_message_chunk","text":"waiting"}`)
				}
				write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]string{"stopReason": "end_turn"}})
				continue
			}
			if scenario == "fixture_cli_modes" || scenario == "opencode_modes" {
				write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"sessionId": sid,
					"update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"content":       map[string]string{"type": "text", "text": lastModeID},
					},
				}})
				// Both CLIs can exit plan mode within their own turn.
				if lastModeID == "plan" && !exitedPlan {
					lastModeID = "default"
					exitedPlan = true
				}
				write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]string{"stopReason": "end_turn"}})
				continue
			}
			if scenario == "grok" {
				update := func(method, session, data string) {
					write(map[string]any{"jsonrpc": "2.0", "method": method, "params": map[string]any{
						"sessionId": session, "update": json.RawMessage(data),
					}})
				}
				update("session/update", sid, `{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"Planning"}}`)
				update("session/update", sid, `{"sessionUpdate":"plan","entries":[{"content":"Check fixture","status":"in_progress"}]}`)
				hookBatch := json.RawMessage(`{"sessionUpdate":"hook_execution","event_name":"pre_tool_use","tool_name":"read_file","runs":[{"name":"global/check","status":{"status":"success","elapsed_ms":12}},{"name":"global/skip","status":{"status":"skipped"}},{"name":"project/check","status":{"status":"failed","error":"Synthetic failure","elapsed_ms":24},"output":"Synthetic output"},{"name":"project/gate","status":{"status":"failed","error":"Synthetic denial","elapsed_ms":20,"blocked":true}}]}`)
				hookParams := map[string]any{"sessionId": sid, "update": hookBatch, "_meta": map[string]string{"eventId": "fixture-hook-batch"}}
				write(map[string]any{"jsonrpc": "2.0", "method": "_x.ai/session_notification", "params": map[string]any{
					"method": "x.ai/session_notification", "params": hookParams,
				}})
				write(map[string]any{"jsonrpc": "2.0", "method": "_x.ai/session/update", "params": hookParams})
				update("session/update", sid, `{"sessionUpdate":"tool_call","toolCallId":"tool-1","title":"Build","kind":"execute","status":"in_progress"}`)
				update("session/update", sid, `{"sessionUpdate":"tool_call_update","toolCallId":"tool-1","status":"failed","rawOutput":{"type":"Bash","exit_code":2,"output_for_prompt":"mock shell output"}}`)
				update("session/update", sid, `{"sessionUpdate":"usage_update","inputTokens":12,"outputTokens":3}`)
				update("_x.ai/session/update", sid, `{"sessionUpdate":"subagent_spawned","subagent_type":"explore"}`)
				update("x.ai/session/update", sid, `{"sessionUpdate":"subagent_finished","subagent_type":"explore","output":"Checked fixture"}`)
				update("session/update", sid, `{"sessionUpdate":"agent_message_chunk","content":{"type":"image","mimeType":"image/png","data":"`+synthetic1x1PNGBase64+`"}}`)
				update("x.ai/session_notification", sid, `{"sessionUpdate":"task_backgrounded","monitor_description":"mock monitor"}`)
				update("x.ai/session_notification", sid, `{"sessionUpdate":"task_completed"}`)
				update("_x.ai/session/update", sid, `{"sessionUpdate":"workflow_updated","run_id":"workflow-1","objective":"Check fixture","last_event":"started"}`)
				update("x.ai/session/update", sid, `{"sessionUpdate":"workflow_updated","run_id":"workflow-1","objective":"Check fixture","last_event":"started"}`)
				update("x.ai/session_notification", sid, `{"sessionUpdate":"auto_compact_completed"}`)
				update("x.ai/session_notification", "unrelated-session", `{"sessionUpdate":"task_completed"}`)
				write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"sessionId": sid,
					"update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{
						"type": "text", "text": "Hello via " + authMethod,
					}},
				}})
				write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"stopReason": "end_turn"}})
				continue
			}
			if scenario == "antigravity_api_key" {
				write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"sessionId": sid,
					"update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{
						"type": "text",
						"text": fmt.Sprintf("pid=%d auth=%s key=%s", os.Getpid(), authMethod, os.Getenv("GEMINI_API_KEY")),
					}},
				}})
				write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"stopReason": "end_turn"}})
				continue
			}
			if scenario == "kimi_add_dirs" {
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"content":       map[string]any{"type": "text", "text": "addDirs=" + strings.Join(lastAddDirs, ",")},
						},
					},
				})
				write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"stopReason": "end_turn"}})
				continue
			}
			if strings.HasPrefix(scenario, "resume_") || strings.HasPrefix(scenario, "reject_") || scenario == "advertised_effort" {
				write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"stopReason": "end_turn"}})
				continue
			}
			if scenario == "hermes_rich_output" {
				// 1. Streaming thinking chunk.
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "agent_thought_chunk",
							"content":       map[string]any{"type": "text", "text": "Planning subagent delegation"},
						},
					},
				})
				// 2. Title-only Hermes delegate_task subagent call (ACP SDK omits `name`).
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call",
							"toolCallId":    "call_delegate_1",
							"title":         "delegate_task",
							"kind":          "other",
							"status":        "in_progress",
							"rawInput":      map[string]any{"goal": "Audit auth flow"},
						},
					},
				})
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    "call_delegate_1",
							"status":        "completed",
							"rawOutput":     map[string]any{"summary": "No auth issues found"},
						},
					},
				})
				// 3. Single-shot completed tool_call (memory).
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call",
							"toolCallId":    "call_memory_1",
							"title":         "memory",
							"kind":          "other",
							"status":        "completed",
							"rawInput":      map[string]any{"action": "add", "target": "memory"},
							"rawOutput":     map[string]any{"output": "Saved memory entry"},
						},
					},
				})
				// 4. Hermes todo tool call (populates EventPlan even without a separate plan frame).
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call",
							"toolCallId":    "call_todo_1",
							"title":         "todo",
							"kind":          "other",
							"status":        "completed",
							"rawInput": map[string]any{
								"todos": []map[string]any{
									{"id": "1", "content": "Audit auth", "status": "completed"},
									{"id": "2", "content": "Patch handler", "status": "in_progress"},
								},
							},
						},
					},
				})
				// 5. Hermes patch tool with ACP diff content block.
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call",
							"toolCallId":    "call_patch_1",
							"title":         "patch internal/auth.go",
							"kind":          "edit",
							"status":        "in_progress",
							"rawInput":      map[string]any{"path": "internal/auth.go"},
						},
					},
				})
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    "call_patch_1",
							"status":        "completed",
							"content": []map[string]any{
								{"type": "diff", "path": "internal/auth.go", "oldText": "return nil", "newText": "return err"},
							},
						},
					},
				})
				// 6. ACP usage_update notification with context utilization + cost.
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "usage_update",
							"used":          1540,
							"size":          200000,
							"cost":          map[string]any{"amount": 0.015, "currency": "USD"},
						},
					},
				})
				// 7. Assistant message chunk with array content blocks.
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"content": []map[string]any{
								{"type": "text", "text": "All checks finished."},
							},
						},
					},
				})
				// 8. Final PromptResponse with input/output breakdown (omitting totalTokens).
				write(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"result": map[string]any{
						"stopReason": "end_turn",
						"usage": map[string]any{
							"inputTokens":  1200,
							"outputTokens": 340,
						},
					},
				})
				continue
			}
			if scenario == "hermes_terminal" {
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call",
							"toolCallId":    "call_term_1",
							"name":          "terminal",
							"title":         "terminal",
							"status":        "in_progress",
							"rawInput":      map[string]any{"command": "go test ./pkg/sample"},
						},
					},
				})
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    "call_term_1",
							"status":        "completed",
							"rawOutput":     map[string]any{"output": "PASS\nok pkg/sample 0.1s", "exit_code": 0},
						},
					},
				})
				write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"stopReason": "end_turn"}})
				continue
			}
			if scenario == "opencode_codemode_execute" {
				// 1. Code Mode execute starts with empty rawInput, then delivers a tools.shell JS snippet.
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call",
							"toolCallId":    "call_cm_shell",
							"title":         "execute",
							"kind":          "execute",
							"status":        "pending",
							"rawInput":      map[string]any{},
						},
					},
				})
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    "call_cm_shell",
							"title":         "execute",
							"kind":          "execute",
							"status":        "in_progress",
							"rawInput": map[string]any{
								"code": "const r = await tools.shell({ command: \"git status --short\" });\nconsole.log(r);",
							},
						},
					},
				})
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    "call_cm_shell",
							"status":        "completed",
							"rawOutput": map[string]any{
								"output":   "M internal/agent/tool_semantic.go",
								"metadata": map[string]any{"exit": 0},
							},
						},
					},
				})
				// 2. Code Mode execute without any shell call falls back to a concise single-line code summary.
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call",
							"toolCallId":    "call_cm_js",
							"title":         "execute",
							"kind":          "execute",
							"status":        "pending",
							"rawInput":      map[string]any{},
						},
					},
				})
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    "call_cm_js",
							"title":         "execute",
							"kind":          "execute",
							"status":        "in_progress",
							"rawInput": map[string]any{
								"code": "\n  const files = await tools.glob({ pattern: \"**/*.go\" });\n  console.log(files.length);\n",
							},
						},
					},
				})
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    "call_cm_js",
							"status":        "completed",
							"rawOutput": map[string]any{
								"output": "12",
							},
						},
					},
				})
				// 3. Code Mode execute delivering rawInput immediately on tool_call.
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call",
							"toolCallId":    "call_cm_direct",
							"title":         "execute",
							"kind":          "execute",
							"status":        "in_progress",
							"rawInput": map[string]any{
								"code": "await tools.bash({ command: 'go vet ./...' })",
							},
						},
					},
				})
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    "call_cm_direct",
							"status":        "completed",
							"rawOutput": map[string]any{
								"output":   "ok",
								"metadata": map[string]any{"exit": 0},
							},
						},
					},
				})
				write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"stopReason": "end_turn"}})
				continue
			}
			if scenario == "opencode_tool_lifecycle" {
				// 1. Shell tool starts pending with bare title "shell" and empty rawInput.
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call",
							"toolCallId":    "call_sh_1",
							"title":         "shell",
							"kind":          "execute",
							"status":        "pending",
							"rawInput":      map[string]any{},
						},
					},
				})
				// 2. Shell tool enters in_progress with populated rawInput (no output yet).
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    "call_sh_1",
							"title":         "shell",
							"kind":          "execute",
							"status":        "in_progress",
							"rawInput": map[string]any{
								"command":     "go test ./...",
								"description": "Run synthetic test suite",
							},
						},
					},
				})
				// 3. Shell tool completes with structured rawOutput + metadata.exit (omitting rawInput/title).
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    "call_sh_1",
							"status":        "completed",
							"rawOutput": map[string]any{
								"output":   "ok\tpkg/demo\t0.1s",
								"metadata": map[string]any{"exit": 0},
							},
						},
					},
				})
				// 4. Grep tool starts pending with bare title "grep" and empty rawInput.
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call",
							"toolCallId":    "call_grep_1",
							"title":         "grep",
							"kind":          "search",
							"status":        "pending",
							"rawInput":      map[string]any{},
						},
					},
				})
				// 5. Grep tool updates in_progress with pattern/path/include (bare title stays "grep").
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    "call_grep_1",
							"title":         "grep",
							"kind":          "search",
							"status":        "in_progress",
							"rawInput": map[string]any{
								"pattern": "TODO|FIXME",
								"path":    "internal/ui",
								"include": "*.go",
							},
						},
					},
				})
				// 6. Grep tool completes with content text and bare title (no rawInput repeated).
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    "call_grep_1",
							"title":         "grep",
							"status":        "completed",
							"content": []map[string]any{
								{
									"type": "content",
									"content": map[string]any{
										"type": "text",
										"text": "internal/ui/sample.go:12: // TODO: synthetic match",
									},
								},
							},
						},
					},
				})
				// 7. Failing shell command with stdout + stderr + structured non-zero exit code.
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call",
							"toolCallId":    "call_sh_fail",
							"title":         "shell",
							"kind":          "execute",
							"status":        "in_progress",
							"rawInput":      map[string]any{"command": "go vet ./..."},
						},
					},
				})
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    "call_sh_fail",
							"status":        "completed",
							"rawOutput": map[string]any{
								"stdout":   "checking packages...",
								"stderr":   "vet diagnostic: synthetic issue",
								"metadata": map[string]any{"exit": 2},
							},
						},
					},
				})
				write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"stopReason": "end_turn"}})
				continue
			}
			if scenario == "opencode_config_fallback" {
				// Emit a standard ACP title-only tool_call + diff content block (no Name field).
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call",
							"toolCallId":    "call_edit_1",
							"title":         "Edit main.go",
							"kind":          "edit",
							"status":        "in_progress",
							"rawInput":      map[string]any{"filePath": "/repo/main.go"},
						},
					},
				})
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    "call_edit_1",
							"title":         "Edit main.go",
							"kind":          "edit",
							"status":        "completed",
							"content": []map[string]any{
								{"type": "diff", "path": "main.go", "oldText": "package old", "newText": "package main"},
							},
						},
					},
				})
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"content":       map[string]any{"type": "text", "text": "model=" + lastModelID},
						},
					},
				})
				write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"stopReason": "end_turn"}})
				continue
			}
			if scenario == "max-tokens" {
				write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"stopReason": "max_tokens"}})
				continue
			}

			var p struct {
				Prompt []struct {
					Type string `json:"type"`
				} `json:"prompt"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			for _, blk := range p.Prompt {
				if blk.Type == "image" {
					sawImage = true
				}
			}

			// 1. Stream live reasoning chunk.
			write(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": sid,
					"update": map[string]any{
						"sessionUpdate": "agent_thought_chunk",
						"content":       map[string]any{"type": "text", "text": "Checking branch and opening PR."},
					},
				},
			})

			// 2. Emit tool_call start.
			write(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": sid,
					"update": map[string]any{
						"sessionUpdate": "tool_call",
						"toolCallId":    "call_pr_1",
						"name":          "run_command",
						"status":        "in_progress",
						"kind":          "execute",
						"title":         "gh pr create --repo demo/repo",
						"rawInput": map[string]any{
							"CommandLine": "gh pr create --repo demo/repo",
							"toolSummary": "Create pull request",
						},
					},
				},
			})

			// 3. Request interactive permission from client (string JSON-RPC id "1").
			write(map[string]any{
				"jsonrpc": "2.0",
				"id":      "1",
				"method":  "session/request_permission",
				"params": map[string]any{
					"sessionId": sid,
					"toolCall": map[string]any{
						"toolCallId": "call_pr_1",
						"name":       "run_command",
						"status":     "pending",
						"kind":       "execute",
						"title":      "gh pr create --repo demo/repo",
						"rawInput": map[string]any{
							"CommandLine": "gh pr create --repo demo/repo",
							"toolSummary": "Create pull request",
						},
					},
					"options": []map[string]any{
						{"optionId": "allow", "name": "Allow", "kind": "allow_once"},
						{"optionId": "allow_always", "name": "Always Allow", "kind": "allow_always"},
						{"optionId": "deny", "name": "Deny", "kind": "reject_once"},
					},
				},
			})

			// Wait for client's permission response (or cancel).
			if scenario == "hang_cancel" {
				for sc.Scan() {
					// Stay blocked until client cancels / closes stdin.
				}
				os.Exit(0)
			}
			if scenario == "hang_ignore_eof" {
				// Simulate a real ACP CLI that does not exit on stdin EOF while busy.
				time.Sleep(10 * time.Second)
				os.Exit(0)
			}

			var chosenOption string
			for sc.Scan() {
				var resp acpMessage
				if json.Unmarshal([]byte(sc.Text()), &resp) != nil {
					continue
				}
				if string(resp.ID) == `"1"` {
					var res struct {
						Outcome struct {
							Outcome  string `json:"outcome"`
							OptionID string `json:"optionId"`
						} `json:"outcome"`
					}
					_ = json.Unmarshal(resp.Result, &res)
					chosenOption = res.Outcome.OptionID
					break
				}
			}

			if chosenOption == "allow" || chosenOption == "allow_always" {
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    "call_pr_1",
							"name":          "run_command",
							"status":        "completed",
							"rawOutput":     "Command exited with code 0.\nhttps://github.com/demo/repo/pull/42",
						},
					},
				})
				reply := fmt.Sprintf("PR created (mode=%v model=%v img=%v opt=%s)", sawMode, sawModel, sawImage, chosenOption)
				if scenario == "opencode_env" {
					reply = fmt.Sprintf("OpenCode ok (mode=%s model=%s perm=%s opt=%s)", lastModeID, lastModelID, os.Getenv("OPENCODE_PERMISSION"), chosenOption)
				} else if scenario == "mimocode" {
					reply = fmt.Sprintf("mode=%s model=%s opt=%s", lastModeID, lastModelID, chosenOption)
				} else if scenario == "hermes_env" {
					reply = fmt.Sprintf("Hermes ok (mode=%s model=%s effort=%s yolo=%s opt=%s)", lastModeID, lastModelID, lastEffort, os.Getenv("HERMES_YOLO_MODE"), chosenOption)
				}
				write(map[string]any{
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
			} else {
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    "call_pr_1",
							"name":          "run_command",
							"status":        "failed",
							"rawOutput":     "Command exited with code 1.\nUser denied permission",
						},
					},
				})
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"content":       map[string]any{"type": "text", "text": "Permission denied: " + chosenOption},
						},
					},
				})
			}

			write(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result": map[string]any{
					"stopReason": "end_turn",
					"usage": map[string]any{
						"thoughtTokens": 90,
						"totalTokens":   1200,
					},
				},
			})
		}
	}
	os.Exit(0)
}

func startMockACP(t *testing.T, scenario string, req RunRequest, onEvent func(Event)) *RunHandle {
	t.Helper()
	t.Setenv("COVE_TEST_ACP_HELPER", "1")
	t.Setenv("COVE_TEST_ACP_SCENARIO", scenario)
	h, err := startAntigravityACPWithArgs(
		context.Background(),
		os.Args[0],
		[]string{"-test.run=^TestHelperACPServer$"},
		req,
		onEvent,
	)
	if err != nil {
		t.Fatalf("startAntigravityACPWithArgs failed: %v", err)
	}
	return h
}

func startPooledMockACP(t *testing.T, scenario string, req RunRequest, onEvent func(Event)) *RunHandle {
	t.Helper()
	t.Setenv("COVE_TEST_ACP_HELPER", "1")
	t.Setenv("COVE_TEST_ACP_SCENARIO", scenario)
	pool := newACPSessionPool()
	t.Cleanup(pool.CloseAll)
	req.ThreadID = "mock-thread"
	h, err := startAntigravityACPWithArgsAndPool(t.Context(), pool, os.Args[0], []string{"-test.run=^TestHelperACPServer$"}, req, onEvent)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestACPDoesNotPromptWhenSessionSetupFails(t *testing.T) {
	for _, tc := range []struct {
		scenario  string
		sessionID string
		model     string
		effort    string
		wantError string
	}{
		{scenario: "resume_rejected", sessionID: "synthetic-session", wantError: "resume"},
		{scenario: "resume_wrong_session", sessionID: "synthetic-session", wantError: "different session ID"},
		{scenario: "reject_session/set_mode", wantError: "set_mode"},
		{scenario: "reject_model", model: "synthetic-model", wantError: "model"},
		{scenario: "reject_session/set_config_option", model: "synthetic-model", effort: "high", wantError: "reasoning_effort"},
		{scenario: "reject_session/set_config_option", effort: "high", wantError: "reasoning_effort"},
	} {
		t.Run(tc.scenario+"/"+tc.model, func(t *testing.T) {
			var mu sync.Mutex
			var events []Event
			h := startPooledMockACP(t, tc.scenario, RunRequest{
				WorktreePath: t.TempDir(), SessionID: tc.sessionID, Prompt: "Synthetic prompt",
				Mode: ModeAgyPlan, Model: tc.model, Effort: tc.effort,
			}, func(ev Event) {
				mu.Lock()
				events = append(events, ev)
				mu.Unlock()
			})
			defer h.Cancel()
			select {
			case <-h.Done():
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for setup failure")
			}
			mu.Lock()
			defer mu.Unlock()
			var reported bool
			for _, ev := range events {
				if ev.Kind == EventTurnCompleted || (tc.sessionID != "" && ev.Kind == EventSession && ev.SessionID != tc.sessionID) {
					t.Errorf("unexpected event after rejected setup: %+v", ev)
				}
				if ev.Kind == EventError && strings.Contains(ev.Err, tc.wantError) {
					reported = true
				}
			}
			if !reported {
				t.Fatalf("missing setup error containing %q: %+v", tc.wantError, events)
			}
		})
	}
}

func TestACPUsesAdvertisedReasoningOption(t *testing.T) {
	var errorText string
	var completed bool
	h := startPooledMockACP(t, "advertised_effort", RunRequest{
		WorktreePath: t.TempDir(), Prompt: "Synthetic prompt", Model: "synthetic-model", Effort: "high",
	}, func(ev Event) {
		switch ev.Kind {
		case EventError:
			errorText = ev.Err
		case EventTurnCompleted:
			completed = true
		}
	})
	defer h.Cancel()
	select {
	case <-h.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for ACP turn")
	}
	if !completed || errorText != "" {
		t.Fatalf("completed=%v, error=%q", completed, errorText)
	}
}

func TestBuildAntigravityACPArgs(t *testing.T) {
	if got := buildAntigravityACPArgs(RunRequest{Mode: ModeAgyAuto}); len(got) != 1 || got[0] != "acp" {
		t.Fatalf("expected [acp], got %v", got)
	}
	got := buildAntigravityACPArgs(RunRequest{Mode: ModeAgyBypass})
	if len(got) != 2 || got[0] != "acp" || got[1] != "--dangerously-skip-permissions" {
		t.Fatalf("expected [acp --dangerously-skip-permissions], got %v", got)
	}
}

func TestAntigravityACPInteractiveApproval(t *testing.T) {
	wt := t.TempDir()
	imgPath := filepath.Join(wt, "shot.png")
	// Minimal synthetic PNG header bytes for attachment block verification.
	if err := os.WriteFile(imgPath, []byte("\x89PNG\r\n\x1a\nfake"), 0o644); err != nil {
		t.Fatal(err)
	}

	var (
		mu         sync.Mutex
		events     []Event
		approvalCh = make(chan Event, 1)
	)
	h := startMockACP(t, "normal", RunRequest{
		Provider:     ProviderAntigravity,
		WorktreePath: wt,
		Prompt:       "open a PR",
		Images:       []string{imgPath},
		Model:        "gemini-4-neon-high",
		Mode:         ModeAgyAuto,
	}, func(ev Event) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
		if ev.Kind == EventApproval {
			approvalCh <- ev
		}
	})

	select {
	case ap := <-approvalCh:
		if ap.ApprovalRisk != "high" {
			t.Fatalf("expected high risk for gh pr create, got %q", ap.ApprovalRisk)
		}
		if !strings.Contains(ap.ApprovalHeadline, "gh pr create") {
			t.Fatalf("expected headline to contain command, got %q", ap.ApprovalHeadline)
		}
		if !h.ResolveApproval(ap.ApprovalID, ApprovalAllowOnce) {
			t.Fatalf("expected ResolveApproval(%q) to return true", ap.ApprovalID)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for EventApproval from ACP server")
	}

	select {
	case <-h.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for ACP turn completion")
	}

	mu.Lock()
	defer mu.Unlock()
	var gotSession, gotThinking, gotToolStart, gotToolEnd, gotCompleted, gotDone bool
	var fullText string
	for _, ev := range events {
		switch ev.Kind {
		case EventSession:
			gotSession = ev.SessionID == "acp-sess-101"
		case EventThinking:
			if strings.Contains(ev.Text, "Checking branch") {
				gotThinking = true
			}
		case EventToolStart:
			gotToolStart = ev.ToolID == "call_pr_1" && ev.ToolKind == "command" &&
				ev.ToolCommand == "gh pr create --repo demo/repo"
		case EventToolEnd:
			gotToolEnd = ev.ToolID == "call_pr_1" && ev.ToolExitCode != nil && *ev.ToolExitCode == 0
		case EventText:
			fullText += ev.Text
		case EventTurnCompleted:
			gotCompleted = true
		case EventDone:
			if !gotCompleted {
				t.Fatal("expected successful ACP turn completion before process completion")
			}
			gotDone = true
		case EventError:
			t.Fatalf("unexpected EventError: %s", ev.Err)
		}
	}
	if !gotSession || !gotThinking || !gotToolStart || !gotToolEnd || !gotDone {
		t.Fatalf("missing expected ACP events: session=%v thinking=%v toolStart=%v toolEnd=%v done=%v",
			gotSession, gotThinking, gotToolStart, gotToolEnd, gotDone)
	}
	if fullText != "PR created (mode=true model=true img=true opt=allow)" {
		t.Fatalf("unexpected reply text: %q", fullText)
	}
}

func TestAntigravityACPDenyPermission(t *testing.T) {
	wt := t.TempDir()
	approvalCh := make(chan Event, 1)
	var (
		mu       sync.Mutex
		fullText string
		exitCode *int
	)
	h := startMockACP(t, "normal", RunRequest{
		Provider:     ProviderAntigravity,
		WorktreePath: wt,
		Prompt:       "open a PR",
		Mode:         ModeAgyAuto,
	}, func(ev Event) {
		mu.Lock()
		if ev.Kind == EventText {
			fullText += ev.Text
		}
		if ev.Kind == EventToolEnd && ev.ToolExitCode != nil {
			c := *ev.ToolExitCode
			exitCode = &c
		}
		mu.Unlock()
		if ev.Kind == EventApproval {
			approvalCh <- ev
		}
	})

	select {
	case ap := <-approvalCh:
		if !h.ResolveApproval(ap.ApprovalID, ApprovalDeny) {
			t.Fatalf("expected ResolveApproval deny to return true")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for EventApproval")
	}

	select {
	case <-h.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for ACP turn completion after deny")
	}

	mu.Lock()
	defer mu.Unlock()
	if fullText != "Permission denied: deny" {
		t.Fatalf("expected deny acknowledgement from server, got %q", fullText)
	}
	if exitCode == nil || *exitCode != 1 {
		t.Fatalf("expected failed tool exit code 1, got %v", exitCode)
	}
}

func TestAntigravityACPResumeAndCancel(t *testing.T) {
	wt := t.TempDir()
	approvalCh := make(chan Event, 1)
	var (
		mu        sync.Mutex
		resumedID string
	)
	h := startMockACP(t, "hang_cancel", RunRequest{
		Provider:     ProviderAntigravity,
		WorktreePath: wt,
		SessionID:    "existing-sess-9",
		Prompt:       "continue",
		Mode:         ModeAgyAuto,
	}, func(ev Event) {
		if ev.Kind == EventSession {
			mu.Lock()
			resumedID = ev.SessionID
			mu.Unlock()
		}
		if ev.Kind == EventApproval {
			approvalCh <- ev
		}
	})

	select {
	case <-approvalCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for EventApproval before cancel")
	}

	h.Cancel()
	select {
	case <-h.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("ACP run did not terminate promptly after Cancel")
	}

	mu.Lock()
	defer mu.Unlock()
	if resumedID != "existing-sess-9" {
		t.Fatalf("expected resumed session id existing-sess-9, got %q", resumedID)
	}
}

func TestACPPoolCancelDoesNotWaitForGracefulEOF(t *testing.T) {
	wt := t.TempDir()
	approvalCh := make(chan Event, 1)
	var (
		mu       sync.Mutex
		doneEv   Event
		haveDone bool
	)
	h := startPooledMockACP(t, "hang_ignore_eof", RunRequest{
		Provider:     ProviderAntigravity,
		WorktreePath: wt,
		Prompt:       "synthetic prompt",
		Mode:         ModeAgyAuto,
	}, func(ev Event) {
		if ev.Kind == EventApproval {
			approvalCh <- ev
		}
		if ev.Kind == EventDone {
			mu.Lock()
			doneEv = ev
			haveDone = true
			mu.Unlock()
		}
	})

	select {
	case <-approvalCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for EventApproval before cancel")
	}

	started := time.Now()
	h.Cancel()
	if elapsed := time.Since(started); elapsed > 200*time.Millisecond {
		t.Fatalf("Cancel blocked caller for %v", elapsed)
	}
	select {
	case <-h.Done():
	case <-time.After(600 * time.Millisecond):
		t.Fatalf("pooled ACP run took >600ms to finish after Cancel (elapsed=%v)", time.Since(started))
	}

	mu.Lock()
	defer mu.Unlock()
	if !haveDone || doneEv.Outcome != TurnCancelled {
		t.Fatalf("expected TurnCancelled done event, got haveDone=%v event=%+v", haveDone, doneEv)
	}
}

func TestAntigravityStopsAtTokenLimit(t *testing.T) {
	var last Event
	h := startMockACP(t, "max-tokens", RunRequest{WorktreePath: t.TempDir()}, func(ev Event) {
		last = ev
	})
	select {
	case <-h.Done():
	case <-time.After(5 * time.Second):
		h.Cancel()
		t.Fatal("ACP turn did not finish")
	}
	if last.Kind != EventDone || last.Outcome != TurnInterrupted || last.Text != "max_tokens" {
		t.Fatalf("expected token limit to interrupt the turn, got %+v", last)
	}
}

func TestACPPermissionDecisionDoesNotBroadenConsent(t *testing.T) {
	always := acpPermissionOption{OptionID: "permanent", Kind: "allow_always"}
	once := acpPermissionOption{OptionID: "single", Kind: "allow_once"}
	if got := selectACPOptionID([]acpPermissionOption{always}, ApprovalAllowOnce); got != "" {
		t.Errorf("allow once must not pick permanent permission, got %q", got)
	}
	if got := selectACPOptionID([]acpPermissionOption{once}, ApprovalDeny); got != "" {
		t.Errorf("deny must not pick an allow option, got %q", got)
	}
	if got := selectACPOptionID([]acpPermissionOption{always, once}, ApprovalAllowOnce); got != "single" {
		t.Errorf("expected explicit allow once, got %q", got)
	}
}

func TestAntigravityOrchestratorVariantNotSentAsEffort(t *testing.T) {
	// ParseTabModels groups `gemini-pro-orchestrator` ("Orchestrator (Carbon)")
	// with EffortOption.Level="carbon" while ModelID has no "-carbon" suffix.
	req := RunRequest{
		Provider:     ProviderAntigravity,
		WorktreePath: t.TempDir(),
		Prompt:       "Inspect workspace",
		Model:        "gemini-pro-orchestrator",
		Effort:       "carbon",
		Mode:         ModeAgyAuto,
	}

	cliArgs := buildAntigravityArgs(req)
	for _, a := range cliArgs {
		if a == "--effort" || a == "carbon" {
			t.Fatalf("buildAntigravityArgs leaked Orchestrator variant as --effort: %v", cliArgs)
		}
	}

	spec, err := BuildInteractiveCommand(req, false)
	if err != nil {
		t.Fatalf("BuildInteractiveCommand: %v", err)
	}
	for _, a := range spec.Command {
		if a == "--effort" || a == "carbon" {
			t.Fatalf("BuildInteractiveCommand leaked Orchestrator variant as --effort: %v", spec.Command)
		}
	}

	// Valid reasoning effort on a non-suffixed model is still forwarded.
	validReq := req
	validReq.Model = "gemini-4-neon"
	validReq.Effort = "high"
	if !strings.Contains(strings.Join(buildAntigravityArgs(validReq), " "), "--effort high") {
		t.Fatalf("expected valid --effort high to be preserved: %v", buildAntigravityArgs(validReq))
	}

	// ACP setup must not send "carbon" to session/set_config_option("thought_level"/"reasoning_effort").
	t.Setenv("COVE_TEST_AGY_ORCH_HELPER", "1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	var gotText strings.Builder
	h, err := startAntigravityACPWithArgs(
		context.Background(),
		exe,
		[]string{"-test.run=^TestHelperAgyOrchestratorACPServer$"},
		req,
		func(ev Event) {
			if ev.Kind == EventError {
				t.Errorf("unexpected ACP error: %s", ev.Err)
			}
			if ev.Kind == EventText {
				gotText.WriteString(ev.Text)
			}
		},
	)
	if err != nil {
		t.Fatalf("startAntigravityACPWithArgs: %v", err)
	}
	select {
	case <-h.Done():
	case <-time.After(10 * time.Second):
		h.Cancel()
		t.Fatal("timed out waiting for Antigravity Orchestrator ACP turn")
	}
	if !strings.Contains(gotText.String(), "model=gemini-pro-orchestrator") {
		t.Fatalf("expected model=gemini-pro-orchestrator, got %q", gotText.String())
	}
}

func TestHelperAgyOrchestratorACPServer(t *testing.T) {
	if os.Getenv("COVE_TEST_AGY_ORCH_HELPER") != "1" {
		return
	}
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	writeLine := func(v any) {
		b, _ := json.Marshal(v)
		_, _ = fmt.Fprintln(os.Stdout, string(b))
	}
	var appliedModel string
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
			writeLine(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result": map[string]any{
					"sessionId": "agy-orch-1",
					"models": map[string]any{
						"availableModels": []map[string]any{
							{"modelId": "gemini-pro-orchestrator", "name": "Orchestrator (Carbon)"},
							{"modelId": "gemini-pro-orchestrator-neon", "name": "Orchestrator (Neon)"},
						},
					},
				},
			})
		case "session/set_mode":
			writeLine(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})
		case "session/set_model":
			var p struct {
				ModelID string `json:"modelId"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			appliedModel = p.ModelID
			writeLine(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})
		case "session/set_config_option":
			var p struct {
				ConfigID string `json:"configId"`
				Value    string `json:"value"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			if p.ConfigID == "thought_level" || p.ConfigID == "reasoning_effort" {
				writeLine(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"error":   map[string]any{"code": -32602, "message": "invalid reasoning effort: " + p.Value},
				})
				continue
			}
			writeLine(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})
		case "session/prompt":
			writeLine(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": "agy-orch-1",
					"update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"content":       map[string]any{"type": "text", "text": "model=" + appliedModel},
					},
				},
			})
			writeLine(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"stopReason": "end_turn"}})
		}
	}
	os.Exit(0)
}

func TestConfigureACPSessionRetriesAntigravityTransientUnknownModel(t *testing.T) {
	t.Run("recovers when empty catalog fails initially then succeeds", func(t *testing.T) {
		origDelays := acpAntigravityModelRetryDelays
		acpAntigravityModelRetryDelays = []time.Duration{time.Millisecond, time.Millisecond}
		t.Cleanup(func() { acpAntigravityModelRetryDelays = origDelays })

		var setModelCalls, setConfigCalls int
		sess := acpSessionResult{
			SessionID: "mock-sess-1",
			ConfigOptions: []acpConfigOptionEntry{
				{ID: "mode", Category: "mode"},
			},
		}
		err := configureACPSession(context.Background(), func(_ context.Context, method string, params any) (acpMessage, error) {
			switch method {
			case "session/set_model":
				setModelCalls++
				if setModelCalls == 1 {
					return acpMessage{Error: &acpRPCError{Code: -32602, Message: "Unknown model ID: gemini-4-neon-high"}}, nil
				}
				return acpMessage{Result: json.RawMessage(`{}`)}, nil
			case "session/set_config_option":
				setConfigCalls++
				return acpMessage{Error: &acpRPCError{Code: -32602, Message: "Unknown model ID: gemini-4-neon-high"}}, nil
			default:
				t.Fatalf("unexpected RPC method %q", method)
				return acpMessage{}, nil
			}
		}, &sess, "agy acp", "", RunRequest{
			Provider: ProviderAntigravity,
			Model:    "gemini-4-neon-high",
			Effort:   "high",
		})
		if err != nil {
			t.Fatalf("expected retry to recover, got error: %v", err)
		}
		if setModelCalls != 2 || setConfigCalls != 1 {
			t.Fatalf("expected 2 set_model calls and 1 fallback set_config_option call, got set_model=%d set_config=%d", setModelCalls, setConfigCalls)
		}
	})

	t.Run("recovers when advertised model fails transiently on warm session", func(t *testing.T) {
		origDelays := acpAntigravityModelRetryDelays
		acpAntigravityModelRetryDelays = []time.Duration{time.Millisecond}
		t.Cleanup(func() { acpAntigravityModelRetryDelays = origDelays })

		var setConfigCalls int
		sess := acpSessionResult{
			SessionID: "mock-sess-2",
			ConfigOptions: []acpConfigOptionEntry{
				{
					ID:       "model",
					Category: "model",
					Options: []acpConfigSelectOption{
						{Value: "gemini-4-neon", Name: "Gemini 4 Neon"},
					},
				},
			},
		}
		err := configureACPSession(context.Background(), func(_ context.Context, method string, _ any) (acpMessage, error) {
			if method != "session/set_config_option" {
				t.Fatalf("unexpected RPC method %q", method)
			}
			setConfigCalls++
			if setConfigCalls == 1 {
				return acpMessage{Error: &acpRPCError{Code: -32602, Message: "Unknown model ID: gemini-4-neon-high"}}, nil
			}
			return acpMessage{Result: json.RawMessage(`{"configOptions":[{"id":"model","category":"model","currentValue":"gemini-4-neon","options":[{"value":"gemini-4-neon","name":"Gemini 4 Neon"}]}]}`)}, nil
		}, &sess, "agy acp", "", RunRequest{
			Provider: ProviderAntigravity,
			Model:    "gemini-4-neon-high",
		})
		if err != nil {
			t.Fatalf("expected warm session retry to recover, got error: %v", err)
		}
		if setConfigCalls != 2 {
			t.Fatalf("expected 2 set_config_option calls, got %d", setConfigCalls)
		}
	})

	t.Run("reports clear catalog error after exhausting retries", func(t *testing.T) {
		origDelays := acpAntigravityModelRetryDelays
		acpAntigravityModelRetryDelays = []time.Duration{time.Millisecond, time.Millisecond}
		t.Cleanup(func() { acpAntigravityModelRetryDelays = origDelays })

		var setModelCalls int
		sess := acpSessionResult{SessionID: "mock-sess-3"}
		err := configureACPSession(context.Background(), func(_ context.Context, method string, _ any) (acpMessage, error) {
			if method == "session/set_model" {
				setModelCalls++
			}
			return acpMessage{Error: &acpRPCError{Code: -32602, Message: "Unknown model ID: gemini-4-neon-high"}}, nil
		}, &sess, "agy acp", "", RunRequest{
			Provider: ProviderAntigravity,
			Model:    "gemini-4-neon-high",
		})
		if err == nil {
			t.Fatal("expected error after exhausting retries")
		}
		if setModelCalls != 3 {
			t.Fatalf("expected 1 initial + 2 retries = 3 set_model calls, got %d", setModelCalls)
		}
		if !strings.Contains(err.Error(), "model catalog") || !strings.Contains(err.Error(), "Unknown model ID: gemini-4-neon-high") {
			t.Fatalf("unexpected error message: %v", err)
		}
	})

	t.Run("does not retry genuinely unknown model when catalog is populated", func(t *testing.T) {
		origDelays := acpAntigravityModelRetryDelays
		acpAntigravityModelRetryDelays = []time.Duration{time.Hour}
		t.Cleanup(func() { acpAntigravityModelRetryDelays = origDelays })

		var calls int
		sess := acpSessionResult{
			SessionID: "mock-sess-4",
			ConfigOptions: []acpConfigOptionEntry{
				{
					ID:       "model",
					Category: "model",
					Options: []acpConfigSelectOption{
						{Value: "gemini-4-neon", Name: "Gemini 4 Neon"},
					},
				},
			},
		}
		err := configureACPSession(context.Background(), func(_ context.Context, _ string, _ any) (acpMessage, error) {
			calls++
			return acpMessage{Error: &acpRPCError{Code: -32602, Message: "Unknown model ID: nonexistent-model"}}, nil
		}, &sess, "agy acp", "", RunRequest{
			Provider: ProviderAntigravity,
			Model:    "nonexistent-model",
		})
		if err == nil {
			t.Fatal("expected error for genuinely unknown model")
		}
		if calls != 1 {
			t.Fatalf("expected immediate failure without retries, got %d calls", calls)
		}
		if strings.Contains(err.Error(), "model catalog") {
			t.Fatalf("should not report missing catalog when catalog was populated: %v", err)
		}
	})

	t.Run("stops waiting when context is cancelled during retry backoff", func(t *testing.T) {
		origDelays := acpAntigravityModelRetryDelays
		acpAntigravityModelRetryDelays = []time.Duration{5 * time.Second}
		t.Cleanup(func() { acpAntigravityModelRetryDelays = origDelays })

		ctx, cancel := context.WithCancel(context.Background())
		var calls int
		sess := acpSessionResult{SessionID: "mock-sess-5"}
		err := configureACPSession(ctx, func(_ context.Context, method string, _ any) (acpMessage, error) {
			calls++
			if method == "session/set_config_option" {
				cancel()
			}
			return acpMessage{Error: &acpRPCError{Code: -32602, Message: "Unknown model ID: gemini-4-neon-high"}}, nil
		}, &sess, "agy acp", "", RunRequest{
			Provider: ProviderAntigravity,
			Model:    "gemini-4-neon-high",
		})
		if err == nil || !strings.Contains(err.Error(), context.Canceled.Error()) {
			t.Fatalf("expected context cancellation error, got %v", err)
		}
		if calls != 2 {
			t.Fatalf("expected only initial set_model + set_config_option before cancel, got %d calls", calls)
		}
	})
}

func TestAntigravityACPGeminiAPIKeyAuth(t *testing.T) {
	t.Setenv("COVE_TEST_ACP_HELPER", "1")
	t.Setenv("COVE_TEST_ACP_SCENARIO", "antigravity_api_key")
	t.Setenv("GEMINI_API_KEY", "")

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	args := []string{"-test.run=^TestHelperACPServer$"}
	workDir := t.TempDir()

	runTurn := func(t *testing.T, pool *acpSessionPool, req RunRequest) (string, string) {
		t.Helper()
		var mu sync.Mutex
		var text, errMsg strings.Builder
		h, err := startAntigravityACPWithArgsAndPool(context.Background(), pool, exe, args, req, func(ev Event) {
			mu.Lock()
			defer mu.Unlock()
			switch ev.Kind {
			case EventText:
				text.WriteString(ev.Text)
			case EventError:
				errMsg.WriteString(ev.Err)
			}
		})
		if err != nil {
			return "", err.Error()
		}
		select {
		case <-h.Done():
		case <-time.After(10 * time.Second):
			h.Cancel()
			t.Fatal("timed out waiting for ACP turn")
		}
		mu.Lock()
		defer mu.Unlock()
		return text.String(), errMsg.String()
	}

	// 1. Pooled worker authenticates with gemini-api-key and receives GEMINI_API_KEY.
	pool := newACPSessionPool()
	defer pool.CloseAll()

	baseEnv := os.Environ()
	out1, err1 := runTurn(t, pool, RunRequest{
		Provider:     ProviderAntigravity,
		ThreadID:     "th-agy-key",
		WorktreePath: workDir,
		Prompt:       "hello",
		AuthMode:     AuthModeGeminiAPIKey,
		Environment:  WithEnvVar(baseEnv, "GEMINI_API_KEY", "AIza-first-key"),
	})
	if err1 != "" {
		t.Fatalf("expected api key turn to succeed, got error: %s", err1)
	}
	if !strings.Contains(out1, "auth=gemini-api-key") || !strings.Contains(out1, "key=AIza-first-key") {
		t.Fatalf("unexpected api key response: %q", out1)
	}

	// 2. Rotating the API key recycles the pooled worker instead of reusing the old process.
	out2, err2 := runTurn(t, pool, RunRequest{
		Provider:     ProviderAntigravity,
		ThreadID:     "th-agy-key",
		WorktreePath: workDir,
		Prompt:       "hello again",
		AuthMode:     AuthModeGeminiAPIKey,
		Environment:  WithEnvVar(baseEnv, "GEMINI_API_KEY", "AIza-second-key"),
	})
	if err2 != "" {
		t.Fatalf("expected rotated api key turn to succeed, got error: %s", err2)
	}
	if !strings.Contains(out2, "auth=gemini-api-key") || !strings.Contains(out2, "key=AIza-second-key") {
		t.Fatalf("unexpected rotated response: %q", out2)
	}
	if strings.Split(out1, " ")[0] == strings.Split(out2, " ")[0] {
		t.Fatalf("expected rotated key to spawn a fresh worker PID, both got %q / %q", out1, out2)
	}

	// 3. Turning API key mode off recycles the pooled worker and skips gemini-api-key auth.
	out3, err3 := runTurn(t, pool, RunRequest{
		Provider:     ProviderAntigravity,
		ThreadID:     "th-agy-key",
		WorktreePath: workDir,
		Prompt:       "back to account",
		Environment:  WithEnvVar(baseEnv, "GEMINI_API_KEY", ""),
	})
	if err3 != "" {
		t.Fatalf("expected default account turn to succeed, got error: %s", err3)
	}
	if !strings.Contains(out3, "auth= ") || !strings.Contains(out3, "key=") || strings.Contains(out3, "AIza-") {
		t.Fatalf("expected account auth without API key, got %q", out3)
	}

	// 4. Missing GEMINI_API_KEY while AuthModeGeminiAPIKey is active returns a clear error.
	_, err4 := runTurn(t, nil, RunRequest{
		Provider:     ProviderAntigravity,
		WorktreePath: workDir,
		Prompt:       "missing key",
		AuthMode:     AuthModeGeminiAPIKey,
		Environment:  WithEnvVar(baseEnv, "GEMINI_API_KEY", ""),
	})
	if !strings.Contains(strings.ToLower(err4), "api key") {
		t.Fatalf("expected missing api key error, got %q", err4)
	}
}

func TestFetchAntigravityModelsWithAPIKey(t *testing.T) {
	if os.PathSeparator == '\\' {
		t.Skip("shell fixture test")
	}
	binDir := t.TempDir()
	fakeAgy := filepath.Join(binDir, "agy")
	script := `#!/bin/sh
if [ "$1" = "--settings" ] && [ "$2" = '{"modelProvider":"gemini"}' ] && [ "$3" = "models" ]; then
  if [ "$GEMINI_API_KEY" = "AIza-fake-models" ]; then
    printf "gemini-4-neon-high\tGemini 4 Neon (High)\n"
    printf "gemini-4-hydrogen-medium\tGemini 4 Hydrogen (Medium)\n"
    exit 0
  fi
  exit 2
fi
if [ "$1" = "models" ]; then
  printf "claude-opus-5-5-high\tClaude Opus 5.5 (High)\n"
  exit 0
fi
exit 1
`
	if err := os.WriteFile(fakeAgy, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake agy: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	apiModels, err := FetchAntigravityModelsWithAPIKey(context.Background(), "AIza-fake-models")
	if err != nil {
		t.Fatalf("FetchAntigravityModelsWithAPIKey: %v", err)
	}
	if len(apiModels) != 3 || apiModels[1].ID != "gemini-4-neon-high" {
		t.Fatalf("expected Gemini API model catalog, got %+v", apiModels)
	}

	acctModels, err := FetchAntigravityModelsWithAPIKey(context.Background(), "")
	if err != nil {
		t.Fatalf("FetchAntigravityModels default: %v", err)
	}
	if len(acctModels) != 2 || acctModels[1].ID != "claude-opus-5-5-high" {
		t.Fatalf("expected account model catalog, got %+v", acctModels)
	}
}

func TestAntigravityACPRecoversOAuthAfterGeminiAPIKey(t *testing.T) {
	if os.PathSeparator == '\\' {
		t.Skip("shell fixture test")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 required for fake agy acp fixture")
	}

	tmpDir := t.TempDir()
	stateFile := filepath.Join(tmpDir, "auth-state")
	fakeAgy := filepath.Join(tmpDir, "agy")
	workDir := filepath.Join(tmpDir, "work")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatalf("mkdir workDir: %v", err)
	}

	// Simulate real agy acp: `authenticate` persists the active auth method across
	// worker processes. When persisted auth is `gemini-api-key` and GEMINI_API_KEY
	// is absent, `session/new` fails with "Authentication required" until
	// `authenticate` switches back to `oauth-personal`.
	script := `#!/usr/bin/env python3
import json, os, sys

state_file = ` + fmt.Sprintf("%q", stateFile) + `

def read_auth():
    try:
        with open(state_file, "r") as f:
            return f.read().strip() or "oauth-personal"
    except FileNotFoundError:
        return "oauth-personal"

def write_auth(mode):
    with open(state_file, "w") as f:
        f.write(mode)

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    msg = json.loads(line)
    mid = msg.get("id")
    method = msg.get("method")
    params = msg.get("params") or {}
    if method == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {
            "protocolVersion": 1,
            "authMethods": [
                {"id": "oauth-personal", "name": "Continue with Google"},
                {"id": "gemini-api-key", "name": "Gemini API key"},
            ],
        }})
    elif method == "authenticate":
        m = params.get("methodId", "")
        if m == "gemini-api-key":
            if not os.environ.get("GEMINI_API_KEY"):
                send({"jsonrpc": "2.0", "id": mid, "error": {"code": -32000, "message": "GEMINI_API_KEY missing"}})
                continue
            write_auth("gemini-api-key")
            send({"jsonrpc": "2.0", "id": mid, "result": {}})
        elif m == "oauth-personal":
            write_auth("oauth-personal")
            send({"jsonrpc": "2.0", "id": mid, "result": {"_meta": {"antigravity": {"tier": {"name": "Google AI Pro"}}}}})
        else:
            send({"jsonrpc": "2.0", "id": mid, "error": {"code": -32000, "message": "unknown auth method"}})
    elif method == "session/new":
        active = read_auth()
        if active == "gemini-api-key" and not os.environ.get("GEMINI_API_KEY"):
            send({"jsonrpc": "2.0", "id": mid, "error": {"code": -32000, "message": "Authentication required"}})
            continue
        send({"jsonrpc": "2.0", "id": mid, "result": {
            "sessionId": "sess-" + active,
            "modes": {"currentModeId": "auto", "availableModes": [{"id": "auto", "name": "Auto"}]},
        }})
    elif method == "session/prompt":
        active = read_auth()
        sid = params.get("sessionId", "")
        send({"jsonrpc": "2.0", "method": "session/update", "params": {
            "sessionId": sid,
            "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": "active=" + active}},
        }})
        send({"jsonrpc": "2.0", "id": mid, "result": {"stopReason": "end_turn"}})
    elif mid is not None:
        send({"jsonrpc": "2.0", "id": mid, "result": {}})
`
	if err := os.WriteFile(fakeAgy, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake agy: %v", err)
	}

	runTurn := func(t *testing.T, pool *acpSessionPool, req RunRequest) (string, string) {
		t.Helper()
		var mu sync.Mutex
		var text, errMsg strings.Builder
		h, err := startAntigravityACPWithPool(context.Background(), pool, fakeAgy, req, func(ev Event) {
			mu.Lock()
			defer mu.Unlock()
			switch ev.Kind {
			case EventText:
				text.WriteString(ev.Text)
			case EventError:
				errMsg.WriteString(ev.Err)
			}
		})
		if err != nil {
			return "", err.Error()
		}
		select {
		case <-h.Done():
		case <-time.After(10 * time.Second):
			h.Cancel()
			t.Fatal("timed out waiting for ACP turn")
		}
		mu.Lock()
		defer mu.Unlock()
		return text.String(), errMsg.String()
	}

	pool := newACPSessionPool()
	defer pool.CloseAll()
	baseEnv := os.Environ()

	// 1. Run in Gemini API key mode; agy persists gemini-api-key auth.
	out1, err1 := runTurn(t, pool, RunRequest{
		Provider:     ProviderAntigravity,
		ThreadID:     "th-recover",
		WorktreePath: workDir,
		Prompt:       "use api key",
		AuthMode:     AuthModeGeminiAPIKey,
		Environment:  WithEnvVar(baseEnv, "GEMINI_API_KEY", "AIza-test-key"),
	})
	if err1 != "" || !strings.Contains(out1, "active=gemini-api-key") {
		t.Fatalf("step 1 (api key) = (%q, %q), want active=gemini-api-key", out1, err1)
	}

	// 2. Explicit AuthModeOAuthPersonal switches back to subscription even if
	// GEMINI_API_KEY is still present in the inherited environment.
	out2, err2 := runTurn(t, pool, RunRequest{
		Provider:     ProviderAntigravity,
		ThreadID:     "th-recover",
		WorktreePath: workDir,
		Prompt:       "back to subscription",
		AuthMode:     AuthModeOAuthPersonal,
		Environment:  WithEnvVar(baseEnv, "GEMINI_API_KEY", "AIza-inherited-env"),
	})
	if err2 != "" || !strings.Contains(out2, "active=oauth-personal") {
		t.Fatalf("step 2 (oauth-personal) = (%q, %q), want active=oauth-personal", out2, err2)
	}

	// 3. Re-enter API key mode, then run with empty AuthMode and no GEMINI_API_KEY
	// (e.g. after clearing the saved key). The ACP fallback must recover from
	// "Authentication required" by switching back to oauth-personal.
	out3, err3 := runTurn(t, pool, RunRequest{
		Provider:     ProviderAntigravity,
		ThreadID:     "th-recover",
		WorktreePath: workDir,
		Prompt:       "use api key again",
		AuthMode:     AuthModeGeminiAPIKey,
		Environment:  WithEnvVar(baseEnv, "GEMINI_API_KEY", "AIza-test-key"),
	})
	if err3 != "" || !strings.Contains(out3, "active=gemini-api-key") {
		t.Fatalf("step 3 (api key again) = (%q, %q), want active=gemini-api-key", out3, err3)
	}

	out4, err4 := runTurn(t, pool, RunRequest{
		Provider:     ProviderAntigravity,
		ThreadID:     "th-recover",
		WorktreePath: workDir,
		Prompt:       "default after delete",
		Environment:  WithEnvVar(baseEnv, "GEMINI_API_KEY", ""),
	})
	if err4 != "" || !strings.Contains(out4, "active=oauth-personal") {
		t.Fatalf("step 4 (fallback recovery) = (%q, %q), want active=oauth-personal", out4, err4)
	}
}
