package agent

import (
	"bufio"
	"encoding/json"
	"os"
	"slices"
	"testing"
)

func TestCodexGoal(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		prompt string
		want   []string
		live   string
	}{
		{"/goal Check mock data\nand verify", []string{"active", "complete"}, ""},
		{"/goal blocked example", []string{"blocked"}, ""},
		{"/goal resume", []string{"active", "complete"}, ""},
		{"/goal", []string{"paused"}, ""},
		{"/goal pause", []string{"paused"}, ""},
		{"/goal clear", []string{"cleared"}, ""},
		{"/goal Check mock data\nand verify", []string{"active", "paused"}, "/goal pause"},
	} {
		t.Run(tc.prompt+tc.live, func(t *testing.T) {
			t.Setenv("COVE_GOAL_HELPER", "1")
			t.Setenv("COVE_GOAL_LIVE", tc.live)
			events := make(chan Event, 64)
			h, err := startCodexAppServerWithArgs(t.Context(), exe, []string{"-test.run=^TestHelperCodexGoal$"}, RunRequest{Provider: ProviderCodex, SessionID: "mock-thread", Prompt: tc.prompt, WorktreePath: t.TempDir()}, func(ev Event) { events <- ev })
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				select {
				case <-h.Done():
				default:
					h.Cancel()
				}
			})
			var states []string
			var turns int
			for ev := range events {
				switch ev.Kind {
				case EventGoal:
					if ev.SessionID != "mock-thread" {
						t.Fatalf("wrong thread %s", ev.SessionID)
					}
					status := "cleared"
					if ev.Goal != nil {
						status = ev.Goal.Status
					}
					states = append(states, status)
				case EventText:
					if tc.live != "" && ev.Text == "working" && !h.Steer(tc.live, nil) {
						t.Fatal("live pause rejected")
					}
				case EventTurnCompleted:
					turns++
				case EventError:
					t.Fatal(ev.Err)
				case EventDone:
					<-h.Done()
					if !slices.Equal(states, tc.want) || turns != 1 {
						t.Fatalf("states %v turns %d, want %v and one completion", states, turns, tc.want)
					}
					return
				}
			}
		})
	}
}

func TestHelperCodexGoal(t *testing.T) {
	if os.Getenv("COVE_GOAL_HELPER") == "" {
		return
	}
	scan := bufio.NewScanner(os.Stdin)
	enc := json.NewEncoder(os.Stdout)
	notify := func(method string, params any) { _ = enc.Encode(map[string]any{"method": method, "params": params}) }
	complete := func() { notify("turn/completed", json.RawMessage(`{"turn":{"status":"completed"}}`)) }
	goal := func(status string) any {
		return map[string]any{"goal": map[string]string{"threadId": "mock-thread", "status": status, "objective": "Check mock data\nand verify"}}
	}
	for scan.Scan() {
		var m codexRPCMessage
		_ = json.Unmarshal(scan.Bytes(), &m)
		reply := func(result any) { _ = enc.Encode(map[string]any{"id": m.ID, "result": result}) }
		var p map[string]any
		_ = json.Unmarshal(m.Params, &p)
		switch m.Method {
		case "initialize", "skills/list":
			reply(map[string]any{})
		case "initialized":
			continue
		case "thread/resume":
			reply(json.RawMessage(`{"thread":{"id":"mock-thread"}}`))
		case "thread/goal/get":
			reply(goal("paused"))
		case "thread/goal/clear":
			if p["threadId"] != "mock-thread" || p["origin"] != "user" {
				os.Exit(1)
			}
			notify("thread/goal/cleared", map[string]string{"threadId": "mock-thread"})
			reply(map[string]bool{"cleared": true})
		case "thread/goal/set":
			if p["objective"] == "blocked example" {
				reply(goal("blocked"))
				return
			}
			if p["threadId"] != "mock-thread" || p["origin"] != "user" || p["objective"] != nil && p["objective"] != "Check mock data\nand verify" {
				os.Exit(1)
			}
			if p["status"] == "paused" {
				reply(goal("paused"))
				if os.Getenv("COVE_GOAL_LIVE") != "" {
					complete()
				}
				continue
			}
			if p["status"] != "active" {
				os.Exit(1)
			}
			reply(goal("active"))
			notify("turn/started", json.RawMessage(`{"turn":{"id":"mock-turn"}}`))
			notify("item/agentMessage/delta", json.RawMessage(`{"itemId":"example","delta":"working"}`))
			if os.Getenv("COVE_GOAL_LIVE") != "" {
				continue
			}
			notify("thread/goal/cleared", map[string]string{"threadId": "child"})
			complete()
			notify("turn/started", json.RawMessage(`{"turn":{"id":"next-turn"}}`))
			notify("thread/goal/updated", map[string]any{"threadId": "mock-thread", "goal": map[string]string{"status": "complete", "objective": "Check mock data\nand verify"}})
			complete()
		default:
			os.Exit(1)
		}
	}
}
