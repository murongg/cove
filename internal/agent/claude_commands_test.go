package agent

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"testing"
)

func TestHelperClaudeCommands(t *testing.T) {
	mode := os.Getenv("COVE_TEST_CLAUDE_COMMANDS_MODE")
	if mode == "" {
		return
	}
	sc := bufio.NewScanner(os.Stdin)
	if !sc.Scan() {
		os.Exit(2)
	}
	var req struct {
		Type      string `json:"type"`
		RequestID string `json:"request_id"`
		Request   struct {
			Subtype string `json:"subtype"`
		} `json:"request"`
	}
	if err := json.Unmarshal(sc.Bytes(), &req); err != nil || req.Type != "control_request" || req.Request.Subtype != "initialize" {
		fmt.Fprintf(os.Stderr, "unexpected probe request: %s\n", sc.Text())
		os.Exit(3)
	}
	switch mode {
	case "control_response":
		// Emit a hook line before control_response to mirror real Claude Code output.
		fmt.Println(`{"type":"system","subtype":"hook_started","hook_id":"h1","hook_name":"SessionStart:startup"}`)
		resp := map[string]any{
			"type": "control_response",
			"response": map[string]any{
				"subtype":    "success",
				"request_id": req.RequestID,
				"response": map[string]any{
					"commands": []map[string]any{
						{"name": "skill:check", "description": "Run synthetic checks", "argumentHint": "<target>", "source": "user"},
						{"name": "/deploy", "menuDescription": "Deploy preview", "description": "Longer description", "argumentHint": "[env]"},
						{"name": "DEPLOY", "description": "Duplicate case should be skipped"},
						{"name": "__internal-only", "description": "Hidden internal command", "builtin": true},
						{"name": "goal", "description": "Goal mode", "builtin": true},
					},
				},
			},
		}
		b, _ := json.Marshal(resp)
		fmt.Println(string(b))
	case "system_init":
		fmt.Println(`{"type":"system","subtype":"init","slash_commands":["/compact","/skill:legacy","/exit"],"terminal_slash_commands":["/exit"]}`)
	case "error":
		resp := map[string]any{
			"type": "control_response",
			"response": map[string]any{
				"subtype":    "error",
				"request_id": req.RequestID,
				"error":      "synthetic initialize error",
			},
		}
		b, _ := json.Marshal(resp)
		fmt.Println(string(b))
	}
	os.Exit(0)
}

func TestFetchClaudeCommandsControlResponse(t *testing.T) {
	resetClaudeCommandCache()
	t.Cleanup(resetClaudeCommandCache)
	t.Setenv("COVE_TEST_CLAUDE_COMMANDS_MODE", "control_response")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cmds, err := fetchClaudeCommandsWithArgs(t.Context(), CLIStatus{Installed: true, Path: exe}, []string{"-test.run=^TestHelperClaudeCommands$"}, dir)
	if err != nil {
		t.Fatalf("fetchClaudeCommandsWithArgs: %v", err)
	}
	want := []SlashCommand{
		{Name: "skill:check", Description: "Run synthetic checks", InputHint: "<target>"},
		{Name: "deploy", Description: "Deploy preview", InputHint: "[env]"},
		{Name: "goal", Description: "Goal mode"},
	}
	if !slices.Equal(cmds, want) {
		t.Fatalf("got %+v, want %+v", cmds, want)
	}
}

func TestFetchClaudeCommandsSystemInitFallback(t *testing.T) {
	resetClaudeCommandCache()
	t.Cleanup(resetClaudeCommandCache)
	t.Setenv("COVE_TEST_CLAUDE_COMMANDS_MODE", "system_init")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cmds, err := fetchClaudeCommandsWithArgs(t.Context(), CLIStatus{Installed: true, Path: exe}, []string{"-test.run=^TestHelperClaudeCommands$"}, dir)
	if err != nil {
		t.Fatalf("fetchClaudeCommandsWithArgs: %v", err)
	}
	want := []SlashCommand{
		{Name: "compact"},
		{Name: "skill:legacy"},
	}
	if !slices.Equal(cmds, want) {
		t.Fatalf("got %+v, want %+v", cmds, want)
	}
}

func TestFetchClaudeCommandsError(t *testing.T) {
	resetClaudeCommandCache()
	t.Cleanup(resetClaudeCommandCache)
	t.Setenv("COVE_TEST_CLAUDE_COMMANDS_MODE", "error")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if _, err := fetchClaudeCommandsWithArgs(t.Context(), CLIStatus{Installed: true, Path: exe}, []string{"-test.run=^TestHelperClaudeCommands$"}, dir); err == nil {
		t.Fatal("expected error for failed initialize control_response")
	}
}
