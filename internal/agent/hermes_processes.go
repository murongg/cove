package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

func hermesProcessRoot(req RunRequest) string {
	root := req.getenv("HERMES_HOME")
	if root == "" {
		home, _ := os.UserHomeDir()
		root = filepath.Join(firstNonEmpty(req.getenv("HOME"), home), ".hermes")
	}
	if !filepath.IsAbs(root) {
		return ""
	}
	return root
}

// Hermes projects terminal results as Markdown instead of ACP rawOutput.
// Use the ID only as a lookup key; both registry and receipt must match the session.
var hermesProcessLine = regexp.MustCompile(`(?m)^- \*\*session_id:\*\* (proc_[a-zA-Z0-9_]+)$`)

func hermesProcessID(u acpUpdate) string {
	output := extractACPToolOutput(u.Content, u.RawOutput)
	if strings.HasPrefix(output, "terminal result\n") || strings.HasPrefix(output, "✅ terminal completed\n") {
		if match := hermesProcessLine.FindStringSubmatch(output); match != nil {
			return match[1]
		}
	}
	return ""
}

type hermesProcess struct {
	SessionID           string `json:"session_id"`
	Parent              string `json:"parent_session_id"`
	ID, Command, Output string
	ExitCode            *int `json:"exit_code"`
}

func (m *acpTasks) hermesProcesses(owner string, tasks []BackgroundTask, emit func(Event)) []BackgroundTask {
	var running []hermesProcess
	path := filepath.Join(m.hermesRoot, "processes.json")
	if regularSessionFile(path) {
		data, err := os.ReadFile(path)
		if err == nil {
			_ = json.Unmarshal(data, &running)
		}
	}
	for i, t := range tasks {
		if !strings.HasPrefix(t.ID, "proc_") {
			continue
		}
		path := filepath.Join(m.hermesRoot, "logs", "process-results", t.ID+".json")
		if regularSessionFile(path) {
			data, err := os.ReadFile(path)
			var result hermesProcess
			if err == nil && json.Unmarshal(data, &result) == nil && result.ID == t.ID && result.Parent == owner {
				emit(Event{Kind: EventToolEnd, ToolID: t.ToolID, ToolDetail: truncateBlock(result.Output, 6000), ToolExitCode: result.ExitCode, ToolError: result.ExitCode != nil && *result.ExitCode != 0})
				m.set(t.ID, "", "", false)
				tasks[i].ID = ""
				continue
			}
		}
		j := slices.IndexFunc(running, func(p hermesProcess) bool { return p.SessionID == t.ID && p.Parent == owner })
		if j < 0 {
			m.set(t.ID, "", "", false)
			tasks[i].ID = ""
		} else {
			tasks[i].Label = running[j].Command
		}
	}
	return uniqueTasks(tasks)
}
