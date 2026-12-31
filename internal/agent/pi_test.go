package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPiRunner(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a Unix shell fixture")
	}
	root := t.TempDir()
	bin := filepath.Join(root, "pi")
	script := `#!/bin/sh
set -eu
[ "$PWD" = "$TEST_PI_WORKTREE" ]
[ "$*" = "--mode rpc --session test-session" ]
IFS= read -r request
case "$request" in
  *get_commands*) printf '%s\n' '{"type":"response","command":"get_commands","success":true,"data":{"commands":[{"name":"check-example","description":"Check example"}]}}'; exit 0 ;;
  *notes*compact*) printf '%s\n' '{"type":"response","command":"compact","success":true,"data":{}}'; exit 0 ;;
  *get_state*) printf '%s\n' '{"type":"response","command":"get_state","success":true,"data":{"sessionId":"test-session"}}' ;;
  *) exit 1 ;;
esac
IFS= read -r prompt
case "$prompt" in *'"message":"@test-prompt\n"'*) ;; *) exit 2 ;; esac
case "$prompt" in *'"data":"bW9jaw=="'*'"mimeType":"image/png"'*) ;; *) exit 3 ;; esac
printf '%s\n' '{"type":"response","command":"prompt","success":true,"data":{"disposition":"started"}}'
printf '%s\n' '{"type":"agent_end","willRetry":true}'
printf '%s\n' '{"type":"extension_ui_request","id":"ignored","method":"notify","message":"Mock"}'
printf '%s\n' '{"type":"extension_ui_request","id":"choice","method":"select","title":"Color?","options":["1. Amber","2. Blue (Recommended)"]}'
IFS= read -r response
case "$response" in *'"id":"choice"'*'"type":"extension_ui_response"'*'"value":"2. Blue (Recommended)"'*) ;; *) exit 4 ;; esac
printf '%s\n' '{"type":"extension_ui_request","id":42,"method":"confirm","title":"Include labels?","message":"Mock detail"}'
IFS= read -r response
case "$response" in *'"confirmed":false'*'"id":42'*) ;; *) exit 5 ;; esac
printf '%s\n' '{"type":"extension_ui_request","id":"note","method":"input","title":"Note?"}'
IFS= read -r response
case "$response" in *'"id":"note"'*'"value":"example"'*) ;; *) exit 6 ;; esac
printf '%s\n' '{"type":"extension_ui_request","id":"edit","method":"editor","title":"Edit","prefill":"old"}'
IFS= read -r response
case "$response" in *'"id":"edit"'*'"value":"  new\nline\n"'*) ;; *) exit 7 ;; esac
printf '%s\n' '{"type":"extension_ui_request","id":"skip","method":"input","title":"Skip?"}'
IFS= read -r response
case "$response" in *'"cancelled":true'*'"id":"skip"'*) ;; *) exit 8 ;; esac
printf '%s\n' '{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"Mock reply"}}'
printf '%s\n' '{"type":"message_end","message":{"role":"assistant","stopReason":"stop"}}'
printf '%s\n' '{"type":"agent_end"}' '{"type":"agent_settled","aborted":false}'
if IFS= read -r extra; then exit 9; fi
`
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	// Use the canonical path as the shell can resolve a symlink in the temp directory.
	worktree, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root)
	t.Setenv("TEST_PI_WORKTREE", worktree)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	image := filepath.Join(root, "mock.png")
	if err := os.WriteFile(image, []byte("mock"), 0600); err != nil {
		t.Fatal(err)
	}
	events := make(chan Event, 16)
	h, err := NewExecRunner().Start(ctx, RunRequest{Provider: ProviderPi, WorktreePath: worktree, SessionID: "test-session", Prompt: "@test-prompt\n", Images: []string{image}}, func(e Event) {
		events <- e
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Cancel()
	var kinds []EventKind
	var replies int
	for {
		var e Event
		select {
		case e = <-events:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		if e.Kind == EventQuestions {
			if len(e.Questions) != 1 || e.QuestionRequest == nil {
				t.Fatalf("bad question %+v", e)
			}
			q := e.Questions[0]
			var answer []QuestionAnswer
			switch q.Prompt {
			case "Color?", "Include labels?\nMock detail":
				if !q.HasOther || len(q.Options) != 2 || e.QuestionRequest.Reply([]QuestionAnswer{{Other: "invalid"}}) {
					t.Fatalf("invalid choice handling: %+v", q)
				}
				if q.Prompt == "Color?" && (q.Options[0].Label != "Amber" || q.Options[1].Label != "Blue" || !q.Options[1].Recommended) {
					t.Fatalf("unexpected numbered labels: %+v", q.Options)
				}
				answer = []QuestionAnswer{{Selected: []int{1}}}
			case "Note?":
				answer = []QuestionAnswer{{Other: "example"}}
			case "Edit":
				answer = []QuestionAnswer{{Other: "  new\nline\n"}}
			case "Skip?":
			default:
				t.Fatalf("unexpected question %+v", q)
			}
			if !e.QuestionRequest.Reply(answer) || e.QuestionRequest.Reply(answer) {
				t.Fatal("expected exactly one reply")
			}
			replies++
			continue
		}
		kinds = append(kinds, e.Kind)
		if e.Kind == EventDone {
			break
		}
		if e.Kind == EventSession && e.SessionID != "test-session" {
			t.Fatalf("session: %q", e.SessionID)
		}
		if e.Kind == EventCommands && (len(e.Commands) != 1 || e.Commands[0].Name != "check-example") {
			t.Fatalf("Pi command list = %+v", e.Commands)
		}
		if e.Kind == EventError {
			t.Fatalf("Pi runner failed: %s", e.Err)
		}
	}
	<-h.Done()
	if replies != 5 {
		t.Fatalf("got %d dialogs", replies)
	}
	if !slices.Equal(kinds, []EventKind{EventCommands, EventText, EventSession, EventDone}) {
		t.Fatalf("Pi runner event kinds = %v", kinds)
	}

	events = make(chan Event, 16)
	h, err = NewExecRunner().Start(ctx, RunRequest{Provider: ProviderPi, WorktreePath: worktree, SessionID: "test-session", Prompt: "/compact notes"}, func(ev Event) {
		events <- ev
	})
	if err != nil {
		t.Fatal(err)
	}
	<-h.Done()
	close(events)
	kinds = nil
	for ev := range events {
		kinds = append(kinds, ev.Kind)
	}
	if !slices.Equal(kinds, []EventKind{EventStatus, EventDone}) {
		t.Fatalf("Pi compaction event kinds = %v", kinds)
	}
}

func TestPiCommands(t *testing.T) {
	req := RunRequest{Provider: ProviderPi, SessionID: "test-session", Model: "example/test-model", Effort: "high", Images: []string{"/test/example.png"}}
	want := []string{"--session", "test-session", "--model", "example/test-model", "--thinking", "high"}
	spec, err := BuildInteractiveCommand(req, false)
	if err != nil || !slices.Equal(spec.Command, append([]string{"pi"}, want...)) {
		t.Fatalf("interactive command = %+v, %v", spec, err)
	}
	wantRPC := append([]string{"--mode", "rpc"}, want...)
	if got := buildPiArgs(req, true); !slices.Equal(got, wantRPC) {
		t.Fatalf("RPC args = %q, want %q", got, wantRPC)
	}
}

func TestPiStream(t *testing.T) {
	stream := []string{
		`{"type":"session","id":"test-session"}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","delta":"Check notes"}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"Results "}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":" "}}`,
		`{"type":"message_end","message":{"role":"assistant","stopReason":"toolUse","usage":{"input":3,"output":2,"totalTokens":5}}}`,
		`{"type":"tool_execution_start","toolCallId":"test-call","toolName":"bash","args":{"command":"echo example"}}`,
		`{"type":"tool_execution_update","toolCallId":"test-call","partialResult":{"content":[{"type":"text","text":"exam"}]}}`,
		`{"type":"tool_execution_end","toolCallId":"test-call","result":{"content":[{"type":"text","text":"example"}]},"isError":true}`,
		`{"type":"message_end","message":{"role":"assistant","stopReason":"error","errorMessage":"temporary error"}}`,
		`{"type":"agent_start"}`,
		`{"type":"message_end","message":{"role":"assistant","stopReason":"stop","usage":{"input":4,"output":3,"cacheRead":2,"totalTokens":9}}}`,
	}
	var got []Event
	emit := func(e Event) { got = append(got, e) }
	p := piStream{}
	for _, line := range stream {
		p.parse(line, emit)
	}
	p.finish(Event{Kind: EventDone}, emit)
	want := []EventKind{EventThinking, EventText, EventText, EventSession, EventUsage, EventToolStart, EventLog, EventToolUpdate, EventToolEnd, EventUsage, EventDone}
	if len(got) != len(want) {
		t.Fatalf("events = %+v", got)
	}
	for i, kind := range want {
		if got[i].Kind != kind {
			t.Fatalf("event %d = %+v, want kind %v", i, got[i], kind)
		}
	}
	if got[2].Text != " " || got[3].SessionID != "test-session" || got[5].ToolCommand != "echo example" ||
		got[7].ToolDetail != "exam" || !got[8].ToolError || got[8].ToolID != got[5].ToolID || got[8].ToolDetail != "example" ||
		got[9].Usage.TotalTokens != 14 || got[9].Usage.CachedTokens != 2 {
		t.Fatalf("unexpected stream payloads: %+v", got)
	}

	got = nil
	p.parse(`{"type":"message_end","message":{"role":"assistant","stopReason":"error","errorMessage":"mock provider failure"}}`, emit)
	p.finish(Event{Kind: EventDone}, emit)
	if len(got) != 2 || got[0].Kind != EventError || got[0].Err != "mock provider failure" || got[1].Kind != EventDone {
		t.Fatalf("failure events = %+v", got)
	}
}

func TestPiModelList(t *testing.T) {
	raw := strings.Join([]string{
		"diagnostic line",
		"provider  model                 context  max-out  thinking",
		"example   vendor/test           32K      4K       yes",
		"example   simple                8K       1K       no",
		"acme      prefixed-model        64K      8K       yes",
		"acme      acme/double-prefixed  64K      8K       no",
		"vendor    test                  32K      4K       no",
		"builtin   model-a               128K     16K      yes",
		"custom    opaque-ep-1           32K      4K       no",
		"custom    blank-name            32K      4K       no",
		"Custom    Mixed-Case            32K      4K       no",
	}, "\n")

	t.Run("without-models-json-falls-back-to-raw-id", func(t *testing.T) {
		models := parsePiModels(raw, nil)
		if len(models) != 10 || models[0].ID != "" {
			t.Fatalf("model choices = %+v", models)
		}
		if models[1].ID != "example/vendor/test" || models[1].Label != "example/vendor/test" || len(models[1].Efforts) == 0 {
			t.Fatalf("models[1] = %+v", models[1])
		}
		if models[2].ID != "example/simple" || models[2].Label != "example/simple" || len(models[2].Efforts) != 0 {
			t.Fatalf("models[2] = %+v", models[2])
		}
	})

	t.Run("configured-display-names-and-fallbacks", func(t *testing.T) {
		cfg := []byte(`{
			"providers": {
				"example": {
					"models": [
						{"id": "vendor/test", "name": "  Vendor Test  "}
					]
				},
				"acme": {
					"models": [
						{"id": "acme/prefixed-model", "name": "Acme Prefixed"},
						{"id": "acme/double-prefixed", "name": "Double Prefixed"}
					]
				},
				"builtin": {
					"modelOverrides": {
						"model-a": {"name": "Overridden A"}
					}
				},
				"custom": {
					"models": [
						{"id": "opaque-ep-1", "name": "Claude Custom"},
						{"id": "blank-name", "name": "   "},
						{"id": "mixed-case", "name": "Mixed Display"}
					]
				}
			}
		}`)
		names := parsePiModelNames(cfg)
		models := parsePiModels(raw, names)
		byID := make(map[string]ModelChoice, len(models))
		for _, m := range models {
			byID[m.ID] = m
		}
		wantLabels := map[string]string{
			"example/vendor/test":       "Vendor Test",
			"example/simple":            "example/simple",
			"acme/prefixed-model":       "Acme Prefixed",
			"acme/acme/double-prefixed": "Double Prefixed",
			// example's "vendor/test" entry must not leak into a separate "vendor" provider.
			"vendor/test":        "vendor/test",
			"builtin/model-a":    "Overridden A",
			"custom/opaque-ep-1": "Claude Custom",
			"custom/blank-name":  "custom/blank-name",
			"Custom/Mixed-Case":  "Mixed Display",
		}
		for id, wantLabel := range wantLabels {
			got, ok := byID[id]
			if !ok {
				t.Fatalf("missing model %q in %+v", id, models)
			}
			if got.ID != id || got.Label != wantLabel {
				t.Fatalf("model %q = (ID=%q, Label=%q), want Label=%q", id, got.ID, got.Label, wantLabel)
			}
		}
		if byID["custom/opaque-ep-1"].IconKind != "claude" {
			t.Fatalf("IconKind = %q, want claude", byID["custom/opaque-ep-1"].IconKind)
		}
		if byID["example/vendor/test"].IconKind != "pi" {
			t.Fatalf("IconKind = %q, want pi", byID["example/vendor/test"].IconKind)
		}
	})

	t.Run("unprefixed-entry-takes-precedence-over-prefixed-duplicate", func(t *testing.T) {
		cfg := []byte(`{
			"providers": {
				"acme": {
					"models": [
						{"id": "acme/shared", "name": "Prefixed Name"},
						{"id": "shared", "name": "Exact Name"}
					]
				}
			}
		}`)
		names := parsePiModelNames(cfg)
		models := parsePiModels("acme   shared       32K  4K  no\nacme   acme/shared  32K  4K  no\n", names)
		if len(models) != 3 {
			t.Fatalf("models = %+v", models)
		}
		if models[1].ID != "acme/shared" || models[1].Label != "Exact Name" {
			t.Fatalf("models[1] = %+v, want Exact Name", models[1])
		}
		if models[2].ID != "acme/acme/shared" || models[2].Label != "Prefixed Name" {
			t.Fatalf("models[2] = %+v, want Prefixed Name", models[2])
		}
	})

	t.Run("corrupt-models-json-falls-back-gracefully", func(t *testing.T) {
		if names := parsePiModelNames([]byte("{not valid json")); len(names) != 0 {
			t.Fatalf("corrupt JSON names = %+v, want empty", names)
		}
	})
}

func TestFetchPiModelsReadsModelsJSON(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a Unix shell fixture")
	}
	root := t.TempDir()
	bin := filepath.Join(root, "pi")
	script := `#!/bin/sh
set -eu
[ "$*" = "--list-models" ]
printf '%s\n' \
  'provider  model       context  max-out  thinking' \
  'custom    fast-model  64K      8K       yes' \
  'custom    raw-model   32K      4K       no'
`
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	t.Run("env-dir-override", func(t *testing.T) {
		agentDir := t.TempDir()
		cfg := `{"providers":{"custom":{"models":[{"id":"fast-model","name":"Fast Synthetic"}]}}}`
		if err := os.WriteFile(filepath.Join(agentDir, "models.json"), []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PI_CODING_AGENT_DIR", agentDir)

		models, err := FetchPiModels(t.Context(), bin)
		if err != nil {
			t.Fatalf("FetchPiModels: %v", err)
		}
		if len(models) != 3 {
			t.Fatalf("models = %+v", models)
		}
		if models[1].ID != "custom/fast-model" || models[1].Label != "Fast Synthetic" {
			t.Fatalf("models[1] = %+v, want ID=custom/fast-model Label=Fast Synthetic", models[1])
		}
		if models[2].ID != "custom/raw-model" || models[2].Label != "custom/raw-model" {
			t.Fatalf("models[2] = %+v, want raw fallback", models[2])
		}
	})

	t.Run("home-dir-default", func(t *testing.T) {
		fakeHome := t.TempDir()
		agentDir := filepath.Join(fakeHome, ".pi", "agent")
		if err := os.MkdirAll(agentDir, 0o700); err != nil {
			t.Fatal(err)
		}
		cfg := `{"providers":{"custom":{"models":[{"id":"fast-model","name":"Home Fast"}]}}}`
		if err := os.WriteFile(filepath.Join(agentDir, "models.json"), []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PI_CODING_AGENT_DIR", "")
		t.Setenv("HOME", fakeHome)

		models, err := FetchPiModels(t.Context(), bin)
		if err != nil {
			t.Fatalf("FetchPiModels: %v", err)
		}
		if len(models) != 3 || models[1].ID != "custom/fast-model" || models[1].Label != "Home Fast" {
			t.Fatalf("models = %+v, want Home Fast", models)
		}
	})

	t.Run("missing-and-corrupt-models-json", func(t *testing.T) {
		agentDir := t.TempDir()
		t.Setenv("PI_CODING_AGENT_DIR", agentDir)

		models, err := FetchPiModels(t.Context(), bin)
		if err != nil {
			t.Fatalf("missing models.json should not fail FetchPiModels: %v", err)
		}
		if len(models) != 3 || models[1].ID != "custom/fast-model" || models[1].Label != "custom/fast-model" {
			t.Fatalf("missing models.json result = %+v", models)
		}

		if err := os.WriteFile(filepath.Join(agentDir, "models.json"), []byte("{corrupt"), 0o600); err != nil {
			t.Fatal(err)
		}
		models, err = FetchPiModels(t.Context(), bin)
		if err != nil {
			t.Fatalf("corrupt models.json should not fail FetchPiModels: %v", err)
		}
		if len(models) != 3 || models[1].Label != "custom/fast-model" {
			t.Fatalf("corrupt models.json result = %+v", models)
		}
	})
}

func TestPiSessionNames(t *testing.T) {
	p := piStream{}
	var titles, statuses []string
	for _, line := range []string{
		`{"type":"session_info_changed","name":"  mock session  "}`,
		`{"type":"session_info_changed","name":"   "}`,
		`{"type":"session_info_changed","name":"new name"}`,
		`{"type":"session_info_changed"}`,
	} {
		p.parse(line, func(e Event) {
			switch e.Kind {
			case EventSessionInfo:
				titles = append(titles, e.SessionTitle)
			case EventStatus:
				statuses = append(statuses, e.StatusKey)
			}
		})
	}
	if !slices.Equal(titles, []string{"mock session", "new name"}) {
		t.Fatalf("session titles = %q", titles)
	}
	if !slices.Equal(statuses, []string{"pi.status.name", "pi.status.nameCleared", "pi.status.name", "pi.status.nameCleared"}) {
		t.Fatalf("session statuses = %q", statuses)
	}
}

func TestPiRichStream(t *testing.T) {
	mediaDirOverride = t.TempDir()
	t.Cleanup(func() { mediaDirOverride = "" })
	var events []Event
	emit := func(e Event) { events = append(events, e) }
	p := piStream{}
	for _, line := range []string{
		`{"type":"message_start","message":{"role":"assistant"}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"draft"}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_end","contentIndex":0,"content":"edited"}}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"final"},{"type":"thinking","thinking":"final thought"}]}}`,
		`{"type":"tool_execution_end","toolCallId":"test-tool","parentToolCallId":"test-parent","toolName":"read","durationMs":750,"result":{"content":[{"type":"text","text":"result"},{"type":"image","mimeType":"image/png","data":"YWJj"}],"details":{"exitCode":0}}}`,
		`{"type":"auto_retry_start","attempt":1,"maxAttempts":3,"delayMs":2000}`,
		`{"type":"compaction_end","result":{"summary":"kept context"}}`,
		`{"type":"queue_update","steering":["a"],"followUp":[]}`,
		`{"type":"session_info_changed"}`,
		`{"type":"thinking_level_changed","level":"high"}`,
		`{"type":"agent_settled","aborted":true}`,
	} {
		p.parse(line, emit)
	}
	p.finish(Event{Kind: EventDone}, emit)
	if len(events) != 11 {
		t.Fatalf("events = %+v", events)
	}
	if !events[1].ReplaceBlock || events[1].Text != "edited" || events[2].BlockID != events[0].BlockID || events[2].Text != "final" || events[3].Kind != EventThinking {
		t.Fatalf("uncorrected content: %+v", events[:4])
	}
	tool := events[4]
	if tool.ToolMeta != "750ms" || tool.ToolParentID != "test-parent" || len(tool.ToolImages) != 1 || tool.ToolDetail != "result\n\n{\n  \"exitCode\": 0\n}" {
		t.Fatalf("tool = %+v", tool)
	}
	for i, key := range []string{"pi.status.retry", "chat.statusContextCompacted", "pi.status.queue", "pi.status.nameCleared", "pi.status.thinking"} {
		if e := events[i+5]; e.Kind != EventStatus || e.StatusKey != key {
			t.Fatalf("status = %+v, want %q", e, key)
		}
	}
	if events[10].Outcome != TurnCancelled {
		t.Fatalf("settled outcome = %+v", events[10])
	}
}

func TestPiStreamUsageAndBlockBoundaries(t *testing.T) {
	p := piStream{}
	var blocks []Event
	var totals []int
	for _, line := range []string{
		`{"type":"message_start","message":{"role":"assistant"}}`,
		`{"type":"message_update","usage":{"totalTokens":4},"assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"draft"}}`,
		`{"type":"message_update","usage":{"totalTokens":6},"assistantMessageEvent":{"type":"thinking_delta","contentIndex":1,"delta":"keep"}}`,
		`{"type":"message_end","message":{"role":"assistant","usage":{"totalTokens":8},"content":[{"type":"toolCall"},{"type":"thinking","thinking":"keep"}]}}`,
		`{"type":"message_start","message":{"role":"assistant"}}`,
		`{"type":"message_update","usage":{"totalTokens":3},"assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"second"}}`,
		`{"type":"message_end","message":{"role":"assistant","usage":{"totalTokens":5},"content":[{"type":"text","text":"second"}]}}`,
	} {
		p.parse(line, func(e Event) {
			if e.BlockID != "" {
				blocks = append(blocks, e)
			}
			if e.Usage != nil {
				totals = append(totals, e.Usage.TotalTokens)
			}
		})
	}
	if !slices.Equal(totals, []int{4, 6, 8, 11, 13}) {
		t.Fatalf("usage totals = %v", totals)
	}
	if len(blocks) != 4 || blocks[2].BlockID != blocks[0].BlockID || !blocks[2].ReplaceBlock || blocks[2].Text != "" || blocks[3].BlockID == blocks[0].BlockID {
		t.Fatalf("incorrect block boundaries: %+v", blocks)
	}
}

func TestPiPreparingToolAndRetriedReply(t *testing.T) {
	p := piStream{}
	var events []Event
	for _, line := range []string{
		`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"failed draft"}}`,
		`{"type":"message_end","message":{"role":"assistant","stopReason":"error","errorMessage":"temporary failure"}}`,
		`{"type":"auto_retry_start","attempt":1,"maxAttempts":3}`,
		`{"type":"message_start","message":{"role":"assistant"}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"toolcall_start","id":"test-call","toolName":"read","contentIndex":0}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"toolcall_delta","contentIndex":0,"delta":"{\"path\":"}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"toolcall_end","contentIndex":0,"toolCall":{"id":"test-call","name":"read","arguments":{"path":"example.txt"}}}}`,
		`{"type":"tool_execution_start","toolCallId":"test-call","toolName":"read","args":{"path":"example.txt"}}`,
	} {
		p.parse(line, func(e Event) { events = append(events, e) })
	}
	if len(events) != 8 || events[2].BlockID != events[0].BlockID || !events[2].ReplaceBlock || events[2].Text != "" {
		t.Fatalf("failed retry output was not replaced: %+v", events)
	}
	for _, e := range events[3:7] {
		if e.ToolID != "test-call" {
			t.Fatalf("tool call identity was lost: %+v", events[3:7])
		}
	}
	if events[4].ToolDetail != `{"path":` || events[5].ToolTarget != "example.txt" || events[6].Kind != EventToolStart {
		t.Fatalf("missing tool call progress: %+v", events[3:7])
	}
}

func TestPiLegacyQueuedFollowUp(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	p := piRPC{stdin: w}
	emit := func(Event) {}
	for _, line := range []string{`{"type":"response","command":"prompt","success":true}`, `{"type":"queue_update","steering":[],"followUp":["mock follow-up"]}`, `{"type":"agent_end"}`} {
		p.parse(line, emit)
	}
	if p.finished {
		t.Fatal("lost queued follow-up after first agent_end")
	}
	p.parse(`{"type":"queue_update","steering":[],"followUp":[]}`, emit)
	p.parse(`{"type":"agent_start"}`, emit)
	p.parse(`{"type":"agent_end"}`, emit)
	if !p.finished {
		t.Fatal("legacy run did not settle after the queue drained")
	}
}

func TestPiRPCCompletion(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a Unix shell fixture")
	}
	for _, tc := range []struct{ name, reply, fail string }{
		{"handled", `{"type":"response","command":"prompt","success":true,"data":{"disposition":"handled"}}`, ""},
		{"failed", `{"type":"response","command":"prompt","success":false,"error":"mock rejection"}`, "mock rejection"},
		{"premature-exit", `{"type":"response","command":"prompt","success":true,"data":{"disposition":"started"}}`, "before"},
		{"legacy", `{"type":"response","command":"prompt","success":true}
{"type":"agent_end"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			bin := filepath.Join(root, "pi")
			script := `#!/bin/sh
set -eu
IFS= read -r req
case "$req" in *get_commands*) exit 0 ;; esac
echo '{"type":"response","command":"get_state","success":true,"data":{"sessionId":"new-session"}}'
IFS= read -r req
printf '%s\n' '` + tc.reply + `'
`
			if tc.name != "premature-exit" {
				script += "IFS= read -r extra || :\n"
			}
			if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var failure string
			h, err := startPi(ctx, bin, RunRequest{Provider: ProviderPi, WorktreePath: root, Prompt: "mock"}, func(e Event) {
				if e.Kind == EventError {
					failure = e.Err
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			<-h.Done()
			if ctx.Err() != nil || (tc.fail == "" && failure != "") || !strings.Contains(failure, tc.fail) {
				t.Fatalf("failure=%q ctx=%v", failure, ctx.Err())
			}
		})
	}
}

func TestPiCompactQuestion(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a Unix shell fixture")
	}
	root := t.TempDir()
	bin := filepath.Join(root, "pi")
	script := `#!/bin/sh
set -eu
IFS= read -r command
printf '%s\n' '{"type":"extension_ui_request","method":"confirm","id":"mock-compact","title":"Keep labels?"}'
IFS= read -r reply
case "$reply" in *'"confirmed":true'*'"id":"mock-compact"'*) ;; *) exit 2 ;; esac
printf '%s\n' '{"type":"response","command":"compact","success":true,"data":{}}'
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	var asked, completed bool
	h := startPiCompact(ctx, bin, RunRequest{Provider: ProviderPi, WorktreePath: root}, "", func(e Event) {
		if e.Kind == EventQuestions {
			asked = e.QuestionRequest.Reply([]QuestionAnswer{{Selected: []int{0}}})
		}
		if e.Kind == EventStatus && e.StatusKey == "chat.statusContextCompacted" {
			completed = true
		}
	})
	<-h.Done()
	if !asked || !completed {
		t.Fatalf("asked %t completed %t", asked, completed)
	}
}

func TestPiSelectPreservesNonSequentialLabels(t *testing.T) {
	for _, labels := range [][]string{{"1. Start"}, {"1. Start", "Finish"}, {"1. Start", "3. Finish"}, {"1. Start", "2. "}} {
		for i, option := range piSelectOptions(labels) {
			if option.Label != strings.TrimSpace(labels[i]) {
				t.Errorf("labels %q: option %d changed to %q", labels, i, option.Label)
			}
		}
	}
}

func TestPiDialogTimeoutEmitsWithdrawal(t *testing.T) {
	t.Run("timeout-emits-withdrawal", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		events := make(chan Event, 4)
		var out strings.Builder
		raw := []byte(`{"type":"extension_ui_request","method":"confirm","id":"mock-timeout","title":"Proceed?","timeout":25}`)
		handlePiDialog(ctx, &out, raw, func(ev Event) { events <- ev })

		var first Event
		select {
		case first = <-events:
		case <-ctx.Done():
			t.Fatal("missing initial question event")
		}
		if first.Kind != EventQuestions || len(first.Questions) != 1 || first.QuestionRequest == nil || !first.QuestionRequest.Pending() {
			t.Fatalf("unexpected initial event: %+v", first)
		}

		var withdraw Event
		select {
		case withdraw = <-events:
		case <-ctx.Done():
			t.Fatal("timed out waiting for withdrawal EventQuestions")
		}
		if withdraw.Kind != EventQuestions || len(withdraw.Questions) != 0 || withdraw.QuestionRequest != nil {
			t.Fatalf("unexpected withdrawal event: %+v", withdraw)
		}
		if first.QuestionRequest.Pending() {
			t.Fatal("expired dialog responder must no longer be pending")
		}
		if first.QuestionRequest.Reply([]QuestionAnswer{{Selected: []int{0}}}) {
			t.Fatal("late reply after timeout must be rejected")
		}
	})

	t.Run("answered-before-timeout-does-not-withdraw", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		events := make(chan Event, 4)
		var out strings.Builder
		raw := []byte(`{"type":"extension_ui_request","method":"confirm","id":"mock-reply","title":"Proceed?","timeout":40}`)
		handlePiDialog(ctx, &out, raw, func(ev Event) { events <- ev })

		first := <-events
		if !first.QuestionRequest.Reply([]QuestionAnswer{{Selected: []int{0}}}) {
			t.Fatal("expected reply before timeout to succeed")
		}
		select {
		case extra := <-events:
			t.Fatalf("unexpected withdrawal after answer: %+v", extra)
		case <-time.After(100 * time.Millisecond):
		}
	})
}

func TestPiSelectCustomInputSentinel(t *testing.T) {
	runDialog := func(t *testing.T, id string, options []string) (Event, <-chan map[string]any) {
		t.Helper()
		raw, err := json.Marshal(map[string]any{
			"type":    "extension_ui_request",
			"id":      id,
			"method":  "select",
			"title":   "Pick a color",
			"options": options,
		})
		if err != nil {
			t.Fatal(err)
		}
		events := make(chan Event, 2)
		replies := make(chan map[string]any, 1)
		writer := funcWriter(func(p []byte) (int, error) {
			var payload map[string]any
			if err := json.Unmarshal(p, &payload); err != nil {
				t.Errorf("invalid response JSON %q: %v", string(p), err)
			} else {
				replies <- payload
			}
			return len(p), nil
		})
		handlePiDialog(t.Context(), writer, raw, func(ev Event) { events <- ev })
		select {
		case ev := <-events:
			if ev.Kind != EventQuestions || len(ev.Questions) != 1 || ev.QuestionRequest == nil {
				t.Fatalf("unexpected question event: %+v", ev)
			}
			return ev, replies
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for question event")
			return Event{}, nil
		}
	}

	t.Run("sentinel-variants-strip-and-enable-inline-other", func(t *testing.T) {
		cases := []struct {
			name       string
			options    []string
			wantLabels []string
		}{
			{
				name:       "numbered-dot-period",
				options:    []string{"1. Amber", "2. Blue (Recommended)", "3. Type something."},
				wantLabels: []string{"Amber", "Blue"},
			},
			{
				name:       "single-numbered-option-with-numbered-sentinel",
				options:    []string{"1. Amber", "2. Type something."},
				wantLabels: []string{"Amber"},
			},
			{
				name:       "numbered-options-with-unnumbered-sentinel",
				options:    []string{"1. Amber", "2. Blue", "Type something."},
				wantLabels: []string{"Amber", "Blue"},
			},
			{
				name:       "unnumbered-period",
				options:    []string{"Amber", "Blue", "Type something."},
				wantLabels: []string{"Amber", "Blue"},
			},
			{
				name:       "numbered-paren",
				options:    []string{"1) Amber", "2) Blue", "3) Type something."},
				wantLabels: []string{"1) Amber", "2) Blue"},
			},
			{
				name:       "no-punctuation",
				options:    []string{"Amber", "Type something"},
				wantLabels: []string{"Amber"},
			},
			{
				name:       "ascii-ellipsis",
				options:    []string{"Amber", "Type something..."},
				wantLabels: []string{"Amber"},
			},
			{
				name:       "unicode-ellipsis",
				options:    []string{"Amber", "Type something…"},
				wantLabels: []string{"Amber"},
			},
			{
				name:       "case-and-whitespace-insensitive",
				options:    []string{"Amber", "  2.  TYPE SOMETHING.  "},
				wantLabels: []string{"Amber"},
			},
			{
				name:       "sole-option-unnumbered",
				options:    []string{"Type something."},
				wantLabels: nil,
			},
			{
				name:       "sole-option-numbered",
				options:    []string{"1. Type something."},
				wantLabels: nil,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				ev, replies := runDialog(t, "sent-"+tc.name, tc.options)
				q := ev.Questions[0]
				if q.HasOther {
					t.Fatalf("HasOther = true, want false so Cove renders inline Other input")
				}
				var gotLabels []string
				for _, opt := range q.Options {
					gotLabels = append(gotLabels, opt.Label)
				}
				if !slices.Equal(gotLabels, tc.wantLabels) {
					t.Fatalf("option labels = %q, want %q", gotLabels, tc.wantLabels)
				}
				// Reject invalid combinations before sending a valid custom answer.
				if ev.QuestionRequest.Reply([]QuestionAnswer{{}}) {
					t.Fatal("empty answer should be rejected")
				}
				if ev.QuestionRequest.Reply([]QuestionAnswer{{Other: "   \t "}}) {
					t.Fatal("whitespace-only Other answer should be rejected")
				}
				if len(q.Options) > 0 {
					if ev.QuestionRequest.Reply([]QuestionAnswer{{Selected: []int{0}, Other: "custom"}}) {
						t.Fatal("both preset and Other should be rejected")
					}
					if ev.QuestionRequest.Reply([]QuestionAnswer{{Selected: []int{len(q.Options)}}}) {
						t.Fatal("stripped sentinel index should be rejected")
					}
				} else if ev.QuestionRequest.Reply([]QuestionAnswer{{Selected: []int{0}}}) {
					t.Fatal("out-of-bounds preset selection on sole-sentinel dialog should be rejected")
				}
				if !ev.QuestionRequest.Reply([]QuestionAnswer{{Other: "  Crimson  "}}) {
					t.Fatal("expected custom Other reply to succeed")
				}
				select {
				case got := <-replies:
					if got["type"] != "extension_ui_response" || got["id"] != "sent-"+tc.name || got["value"] != "Crimson" {
						t.Fatalf("unexpected custom reply payload: %+v", got)
					}
				case <-time.After(time.Second):
					t.Fatal("timed out waiting for custom reply payload")
				}
			})
		}
	})

	t.Run("preset-reply-keeps-original-option-index-and-string", func(t *testing.T) {
		ev, replies := runDialog(t, "preset-1", []string{"1. Amber", "2. Blue (Recommended)", "3. Type something."})
		if ev.Questions[0].HasOther || len(ev.Questions[0].Options) != 2 || !ev.Questions[0].Options[1].Recommended {
			t.Fatalf("unexpected question item: %+v", ev.Questions[0])
		}
		if !ev.QuestionRequest.Reply([]QuestionAnswer{{Selected: []int{1}}}) {
			t.Fatal("expected preset selection reply to succeed")
		}
		select {
		case got := <-replies:
			if got["value"] != "2. Blue (Recommended)" {
				t.Fatalf("preset reply value = %#v, want %q", got["value"], "2. Blue (Recommended)")
			}
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for preset reply payload")
		}
	})

	t.Run("non-sentinel-dialogs-keep-strict-preset-only-mode", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			options []string
		}{
			{"plain-options", []string{"1. Amber", "2. Blue"}},
			{"non-trailing-sentinel", []string{"Type something.", "Amber", "Blue"}},
			{"similar-phrase", []string{"Amber", "Type something else."}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ev, replies := runDialog(t, "strict-"+tc.name, tc.options)
				q := ev.Questions[0]
				if !q.HasOther {
					t.Fatalf("HasOther = false, want true for non-sentinel select")
				}
				if len(q.Options) != len(tc.options) {
					t.Fatalf("option count = %d, want %d", len(q.Options), len(tc.options))
				}
				if ev.QuestionRequest.Reply([]QuestionAnswer{{Other: "unexpected custom"}}) {
					t.Fatal("custom Other answer must be rejected when no sentinel is present")
				}
				if !ev.QuestionRequest.Reply([]QuestionAnswer{{Selected: []int{0}}}) {
					t.Fatal("preset selection should still succeed")
				}
				select {
				case got := <-replies:
					if got["value"] != tc.options[0] {
						t.Fatalf("preset reply value = %#v, want %q", got["value"], tc.options[0])
					}
				case <-time.After(time.Second):
					t.Fatal("timed out waiting for strict reply payload")
				}
			})
		}
	})
}

type funcWriter func([]byte) (int, error)

func (f funcWriter) Write(p []byte) (int, error) { return f(p) }

func TestFetchPiCommands(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a Unix shell fixture")
	}
	root := t.TempDir()
	bin := filepath.Join(root, "pi")
	script := `#!/bin/sh
set -eu
IFS= read -r request
case "$request" in
  *get_commands*) printf '%s\n' '{"type":"response","command":"get_commands","success":true,"data":{"commands":[{"name":"/skill:sample","description":"Synthetic Pi skill"}]}}'; exit 0 ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	cmds, err := FetchPiCommands(t.Context(), CLIStatus{Installed: true, Path: bin}, root)
	if err != nil {
		t.Fatalf("FetchPiCommands: %v", err)
	}
	want := []SlashCommand{{Name: "skill:sample", Description: "Synthetic Pi skill"}}
	if !slices.Equal(cmds, want) {
		t.Fatalf("FetchPiCommands = %+v, want %+v", cmds, want)
	}
}

func TestPiSessionPersistenceOnInterruptedFirstTurn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a Unix shell fixture")
	}

	t.Run("persisted-on-user-message-before-cancel-emits-session", func(t *testing.T) {
		root := t.TempDir()
		sessionFile := filepath.Join(root, "2026-01-01T00_00_00_000Z_pi-sess-1.jsonl")
		bin := filepath.Join(root, "pi")
		script := `#!/bin/sh
set -eu
IFS= read -r request
case "$request" in
  *get_commands*) printf '%s\n' '{"type":"response","command":"get_commands","success":true,"data":{"commands":[]}}'; exit 0 ;;
  *get_state*) printf '{"type":"response","command":"get_state","success":true,"data":{"sessionId":"pi-sess-1","sessionFile":"%s"}}\n' "$TEST_PI_SESSION_FILE" ;;
  *) exit 1 ;;
esac
IFS= read -r _prompt
printf '%s\n' '{"type":"session","id":"pi-sess-1"}' > "$TEST_PI_SESSION_FILE"
printf '%s\n' '{"type":"message","message":{"role":"user","content":"first message"}}' >> "$TEST_PI_SESSION_FILE"
printf '%s\n' '{"type":"response","command":"prompt","success":true,"data":{"disposition":"started"}}'
printf '%s\n' '{"type":"agent_start"}'
printf '%s\n' '{"type":"message_start","message":{"role":"user"}}'
printf '%s\n' '{"type":"message_end","message":{"role":"user"}}'
printf '%s\n' '{"type":"message_start","message":{"role":"assistant"}}'
trap 'kill $pid 2>/dev/null || :; exit 0' TERM
sleep 30 &
pid=$!
wait "$pid" || :
`
		if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("TEST_PI_SESSION_FILE", sessionFile)
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		sessionCh := make(chan string, 2)
		doneCh := make(chan Event, 1)
		h, err := startPi(ctx, bin, RunRequest{Provider: ProviderPi, WorktreePath: root, Prompt: "first message"}, func(ev Event) {
			switch ev.Kind {
			case EventSession:
				sessionCh <- ev.SessionID
			case EventDone:
				doneCh <- ev
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		defer h.Cancel()

		select {
		case sid := <-sessionCh:
			if sid != "pi-sess-1" {
				t.Fatalf("session ID = %q, want pi-sess-1", sid)
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for EventSession after user message persistence")
		}
		h.Cancel()
		<-h.Done()
		doneEv := <-doneCh
		if doneEv.Outcome != TurnCancelled {
			t.Fatalf("done outcome = %q, want %q", doneEv.Outcome, TurnCancelled)
		}
	})

	t.Run("persisted-without-user-message-end-emits-session-on-finish", func(t *testing.T) {
		root := t.TempDir()
		sessionFile := filepath.Join(root, "2026-01-01T00_00_00_000Z_pi-sess-2.jsonl")
		bin := filepath.Join(root, "pi")
		script := `#!/bin/sh
set -eu
IFS= read -r request
case "$request" in
  *get_commands*) printf '%s\n' '{"type":"response","command":"get_commands","success":true,"data":{"commands":[]}}'; exit 0 ;;
  *get_state*) printf '{"type":"response","command":"get_state","success":true,"data":{"sessionId":"pi-sess-2","sessionFile":"%s"}}\n' "$TEST_PI_SESSION_FILE" ;;
  *) exit 1 ;;
esac
IFS= read -r _prompt
printf '%s\n' '{"type":"session","id":"pi-sess-2"}' > "$TEST_PI_SESSION_FILE"
printf '%s\n' '{"type":"message","message":{"role":"user","content":"first message"}}' >> "$TEST_PI_SESSION_FILE"
printf '%s\n' '{"type":"response","command":"prompt","success":true,"data":{"disposition":"started"}}'
printf '%s\n' '{"type":"agent_start"}'
printf '%s\n' '{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","delta":"working"}}'
trap 'kill $pid 2>/dev/null || :; exit 0' TERM
sleep 30 &
pid=$!
wait "$pid" || :
`
		if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("TEST_PI_SESSION_FILE", sessionFile)
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		thinkingCh := make(chan struct{}, 1)
		var sessions []string
		var doneEv Event
		h, err := startPi(ctx, bin, RunRequest{Provider: ProviderPi, WorktreePath: root, Prompt: "first message"}, func(ev Event) {
			switch ev.Kind {
			case EventThinking:
				select {
				case thinkingCh <- struct{}{}:
				default:
				}
			case EventSession:
				sessions = append(sessions, ev.SessionID)
			case EventDone:
				doneEv = ev
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		defer h.Cancel()

		select {
		case <-thinkingCh:
		case <-ctx.Done():
			t.Fatal("timed out waiting for thinking event")
		}
		h.Cancel()
		<-h.Done()
		if !slices.Equal(sessions, []string{"pi-sess-2"}) {
			t.Fatalf("sessions = %q, want [pi-sess-2]", sessions)
		}
		if doneEv.Outcome != TurnCancelled {
			t.Fatalf("done outcome = %q, want %q", doneEv.Outcome, TurnCancelled)
		}
	})

	t.Run("older-pi-unflushed-session-file-not-emitted-on-cancel", func(t *testing.T) {
		root := t.TempDir()
		missingSessionFile := filepath.Join(root, "does-not-exist.jsonl")
		bin := filepath.Join(root, "pi")
		script := `#!/bin/sh
set -eu
IFS= read -r request
case "$request" in
  *get_commands*) printf '%s\n' '{"type":"response","command":"get_commands","success":true,"data":{"commands":[]}}'; exit 0 ;;
  *get_state*) printf '{"type":"response","command":"get_state","success":true,"data":{"sessionId":"pi-old-unflushed","sessionFile":"%s"}}\n' "$TEST_PI_SESSION_FILE" ;;
  *) exit 1 ;;
esac
IFS= read -r _prompt
printf '%s\n' '{"type":"response","command":"prompt","success":true,"data":{"disposition":"started"}}'
printf '%s\n' '{"type":"agent_start"}'
printf '%s\n' '{"type":"message_start","message":{"role":"user"}}'
printf '%s\n' '{"type":"message_end","message":{"role":"user"}}'
printf '%s\n' '{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","delta":"older pi"}}'
trap 'kill $pid 2>/dev/null || :; exit 0' TERM
sleep 30 &
pid=$!
wait "$pid" || :
`
		if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("TEST_PI_SESSION_FILE", missingSessionFile)
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		thinkingCh := make(chan struct{}, 1)
		var sessions []string
		var doneEv Event
		h, err := startPi(ctx, bin, RunRequest{Provider: ProviderPi, WorktreePath: root, Prompt: "first message"}, func(ev Event) {
			switch ev.Kind {
			case EventThinking:
				select {
				case thinkingCh <- struct{}{}:
				default:
				}
			case EventSession:
				sessions = append(sessions, ev.SessionID)
			case EventDone:
				doneEv = ev
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		defer h.Cancel()

		select {
		case <-thinkingCh:
		case <-ctx.Done():
			t.Fatal("timed out waiting for thinking event")
		}
		h.Cancel()
		<-h.Done()
		if len(sessions) != 0 {
			t.Fatalf("expected no EventSession when sessionFile was never flushed, got %q", sessions)
		}
		if doneEv.Outcome != TurnCancelled {
			t.Fatalf("done outcome = %q, want %q", doneEv.Outcome, TurnCancelled)
		}
	})

	t.Run("wsl-host-path-translation", func(t *testing.T) {
		cli := &wslCLI{distro: "Ubuntu"}
		if got := cli.hostPath("/home/user/.pi/agent/sessions/s.jsonl"); got != `\\wsl.localhost\Ubuntu\home\user\.pi\agent\sessions\s.jsonl` {
			t.Fatalf("hostPath = %q", got)
		}
		if got := cli.hostPath("relative/path.jsonl"); got != "" {
			t.Fatalf("relative hostPath = %q, want empty", got)
		}
		if got := cli.hostPath("//already/unc"); got != "" {
			t.Fatalf("UNC hostPath = %q, want empty", got)
		}
	})
}
