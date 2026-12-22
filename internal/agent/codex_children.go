package agent

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"time"
)

type codexChildren map[string]BackgroundTask

func (c codexChildren) observe(parent, toolID, tool, prompt string, raw json.RawMessage) {
	var states map[string]struct{ Status string }
	if json.Unmarshal(raw, &states) != nil {
		return
	}
	for id, state := range states {
		if id == "" || id == parent {
			continue
		}
		switch state.Status {
		case "pendingInit", "running":
			// listAgents and wait can include other agents from the same workspace.
			if tool == "spawnAgent" || tool == "resumeAgent" || tool == "followupTask" {
				c[id] = BackgroundTask{ID: "child:" + id, ToolID: toolID, Label: firstNonEmpty(prompt, tool), MonitorOnly: true}
			}
		case "interrupted", "completed", "errored", "shutdown", "notFound":
			delete(c, id)
		}
	}
}

func (c codexChildren) snapshot(shells []BackgroundTask) []BackgroundTask {
	list := slices.Clone(shells)
	for _, id := range slices.Sorted(maps.Keys(c)) {
		list = append(list, c[id])
	}
	return list
}

type codexChildTurn struct {
	Status string
	Error  *codexErr
	Items  []struct{ Type, Text string }
}

func (c *codexTerminals) readChild(ctx context.Context, parent, id string, task BackgroundTask) (Event, bool) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	resp, err := c.rpc(ctx, "thread/read", map[string]string{"threadId": id})
	var res struct {
		Thread struct {
			ID, ParentThreadID string
			Status             struct{ Type string }
			Turns              []codexChildTurn
		}
	}
	end := Event{Kind: EventToolEnd, ToolID: task.ToolID, ToolKind: "subagent", ToolAction: ToolActionSubagent, ToolLabel: task.Label, ToolError: true}
	if err != nil || resp.Error != nil || json.Unmarshal(resp.Result, &res) != nil {
		return end, false
	}
	thread := res.Thread
	if thread.ID != id || thread.ParentThreadID != parent || thread.Status.Type == "systemError" {
		return end, true
	}
	if thread.Status.Type == "active" {
		return Event{}, false
	}
	// Only fetch the latest turn after checking ownership and live status.
	resp, err = c.rpc(ctx, "thread/turns/list", map[string]any{"threadId": id, "sortDirection": "desc", "limit": 1, "itemsView": "full"})
	var page struct{ Data []codexChildTurn }
	if resp.Error != nil && resp.Error.Code == -32601 {
		resp, err = c.rpc(ctx, "thread/read", map[string]any{"threadId": id, "includeTurns": true})
		// Missing fields in a legacy reply must not inherit the first read's ownership.
		res.Thread.ID, res.Thread.ParentThreadID, res.Thread.Turns = "", "", nil
		if err != nil || resp.Error != nil || json.Unmarshal(resp.Result, &res) != nil || res.Thread.ID != id || res.Thread.ParentThreadID != parent {
			return end, false
		}
		page.Data = res.Thread.Turns
	} else if err != nil || resp.Error != nil || json.Unmarshal(resp.Result, &page) != nil {
		return end, false
	}
	if len(page.Data) == 0 {
		return end, false
	}
	last := page.Data[len(page.Data)-1]
	switch last.Status {
	case "completed":
		end.ToolError = false
		for _, item := range last.Items {
			if item.Type == "agentMessage" && item.Text != "" {
				end.ToolDetail = truncateBlock(item.Text, 6000)
			}
		}
	case "interrupted", "failed":
		end.ToolDetail = last.Error.message()
	default:
		return Event{}, false
	}
	return end, true
}
