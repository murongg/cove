package coveui

import (
	"os"
	"strings"
	"sync"

	"cove/internal/agent"

	"github.com/egoist/mygo/ui"
)

var (
	cachedHomeOnce sync.Once
	cachedHomeDir  string
)

func userHomeDir() string {
	cachedHomeOnce.Do(func() {
		if h, err := os.UserHomeDir(); err == nil {
			cachedHomeDir = h
		}
	})
	return cachedHomeDir
}

// resolvedToolDisplay carries the localized semantic verb, cleaned target,
// typography hints, and expanded detail content for one ToolCallItem row.
type resolvedToolDisplay struct {
	Action          agent.ToolAction
	Kind            string
	Verb            string
	Target          string
	FileRef         *toolFileRef
	TargetMono      bool
	TargetPrimary   bool
	AccessibleLabel string
	ExpandedDetail  string
}

func resolveToolSemantic(item *ToolCallItem) agent.SemanticTool {
	if item == nil {
		return agent.SemanticTool{Action: agent.ToolActionTool, Kind: "file"}
	}
	if item.Action != "" {
		return agent.SemanticTool{
			Action:  item.Action,
			Kind:    agent.KindForAction(item.Action, item.Kind),
			Target:  strings.TrimSpace(item.Target),
			Summary: strings.TrimSpace(item.Summary),
			Label:   strings.TrimSpace(item.Label),
		}
	}
	return agent.ParseSemanticTool(item.Kind, item.Label, item.command)
}

func (a *App) localizeAgentStatus(raw string) string {
	trimmed := strings.TrimSpace(raw)
	switch strings.ToLower(trimmed) {
	case "context compacted":
		return a.t("chat.statusContextCompacted")
	case "checkpoint saved":
		return a.t("chat.statusCheckpointSaved")
	case "reconnecting…", "reconnecting...":
		return a.t("chat.statusReconnecting")
	default:
		return trimmed
	}
}

func (a *App) localizedActionVerb(action agent.ToolAction, running, emptyTarget bool) string {
	switch action {
	case agent.ToolActionRead:
		if running {
			return a.t("tool.reading")
		}
		return a.t("tool.read")
	case agent.ToolActionEdit:
		if running {
			return a.t("tool.editing")
		}
		return a.t("tool.edit")
	case agent.ToolActionWrite:
		if running {
			return a.t("tool.writing")
		}
		return a.t("tool.write")
	case agent.ToolActionDelete:
		if running {
			return a.t("tool.deleting")
		}
		return a.t("tool.delete")
	case agent.ToolActionSearch:
		if running {
			return a.t("tool.searching")
		}
		return a.t("tool.search")
	case agent.ToolActionFind:
		if running {
			return a.t("tool.finding")
		}
		return a.t("tool.find")
	case agent.ToolActionCommand:
		if emptyTarget {
			if running {
				return a.t("tool.runningCommandEmpty")
			}
			return a.t("tool.commandEmpty")
		}
		if running {
			return a.t("tool.runningCommand")
		}
		return a.t("tool.command")
	case agent.ToolActionWebSearch:
		if running {
			return a.t("tool.searchingWeb")
		}
		return a.t("tool.webSearch")
	case agent.ToolActionWebFetch:
		if running {
			return a.t("tool.fetchingWeb")
		}
		return a.t("tool.webFetch")
	case agent.ToolActionSubagent:
		if running {
			return a.t("tool.runningSubagent")
		}
		return a.t("tool.subagent")
	case agent.ToolActionPlan:
		if running {
			return a.t("tool.updatingPlan")
		}
		return a.t("tool.plan")
	case agent.ToolActionMCP:
		if running {
			return a.t("tool.callingMCP")
		}
		return a.t("tool.mcp")
	case agent.ToolActionAsk:
		if running {
			return a.t("tool.asking")
		}
		return a.t("tool.ask")
	default:
		return ""
	}
}

func (a *App) resolveToolDisplay(item *ToolCallItem) resolvedToolDisplay {
	if item == nil {
		return resolvedToolDisplay{Kind: "file"}
	}
	detail := strings.TrimSpace(item.Detail)

	if item.Kind == "status" {
		lbl := a.localizeAgentStatus(item.Label)
		return resolvedToolDisplay{
			Kind:            "status",
			Target:          lbl,
			AccessibleLabel: lbl,
			ExpandedDetail:  detail,
		}
	}

	sem := resolveToolSemantic(item)
	target := sem.Target
	summary := sem.Summary

	switch sem.Action {
	case agent.ToolActionRead, agent.ToolActionEdit, agent.ToolActionWrite, agent.ToolActionDelete:
		target = agent.RecoverTruncatedPath(target, detail)
		target = agent.RelativizeToolTarget(target, expandHome(a.renderingWorktreePath), userHomeDir())
	case agent.ToolActionSearch, agent.ToolActionFind:
		target = agent.RelativizeToolTarget(target, expandHome(a.renderingWorktreePath), userHomeDir())
	}

	disp := resolvedToolDisplay{
		Action:         sem.Action,
		Kind:           sem.Kind,
		ExpandedDetail: detail,
	}

	switch sem.Action {
	case agent.ToolActionCommand:
		// When the agent supplies an explicit human summary (e.g. Antigravity
		// toolSummary or Claude Bash description), display it as the semantic row
		// title while preserving the exact command inside the expandable detail box.
		rawCmd := strings.TrimSpace(agent.UnwrapShellCommand(item.command))
		if rawCmd == "" {
			rawCmd = target
		}
		if summary != "" {
			disp.Target = summary
			disp.TargetMono = false
			disp.TargetPrimary = true
			if rawCmd != "" {
				cmdLine := "$ " + rawCmd
				if detail == "" {
					disp.ExpandedDetail = cmdLine
				} else if !strings.HasPrefix(detail, cmdLine) && !strings.HasPrefix(detail, rawCmd) && !strings.HasPrefix(detail, "command: "+rawCmd) && !strings.HasPrefix(detail, "CommandLine: "+rawCmd) {
					disp.ExpandedDetail = cmdLine + "\n\n" + detail
				}
			}
		} else {
			disp.Target = target
			disp.TargetMono = true
			disp.TargetPrimary = true
		}
		disp.Verb = a.localizedActionVerb(sem.Action, item.Running, disp.Target == "")

	case agent.ToolActionTool:
		disp.Target = target
		if disp.Target == "" {
			disp.Target = strings.TrimSpace(item.Label)
		}
		if disp.Target == "" {
			disp.Target = a.t("chat.toolCall")
		}

	default:
		disp.Target = target
		disp.Verb = a.localizedActionVerb(sem.Action, item.Running, disp.Target == "")
		switch sem.Action {
		case agent.ToolActionRead, agent.ToolActionEdit, agent.ToolActionWrite, agent.ToolActionDelete:
			if ref, ok := parseToolFileRef(target); ok {
				disp.FileRef = &ref
				disp.Target = ref.headline()
			} else {
				disp.TargetMono = true
			}
			if sem.Action != agent.ToolActionRead {
				disp.TargetPrimary = true
			}
		case agent.ToolActionSearch, agent.ToolActionFind,
			agent.ToolActionWebFetch, agent.ToolActionMCP:
			disp.TargetMono = true
		}
	}

	switch {
	case disp.Verb != "" && disp.Target != "":
		disp.AccessibleLabel = disp.Verb + " " + disp.Target
	case disp.Verb != "":
		disp.AccessibleLabel = disp.Verb
	default:
		disp.AccessibleLabel = disp.Target
	}
	return disp
}

func (a *App) localizedApprovalHeadline(ap *ApprovalCard) string {
	if ap == nil {
		return ""
	}
	raw := strings.TrimSpace(ap.Headline)
	if raw == "" {
		return ""
	}
	sem := agent.ParseSemanticTool("", raw, "")
	if sem.Action == agent.ToolActionTool {
		return raw
	}
	target := sem.Target
	switch sem.Action {
	case agent.ToolActionRead, agent.ToolActionEdit, agent.ToolActionWrite,
		agent.ToolActionDelete, agent.ToolActionSearch, agent.ToolActionFind:
		target = agent.RelativizeToolTarget(target, expandHome(a.renderingWorktreePath), userHomeDir())
	}
	var verb string
	switch sem.Action {
	case agent.ToolActionCommand:
		verb = a.t("approval.run")
	case agent.ToolActionEdit:
		verb = a.t("approval.edit")
	case agent.ToolActionWrite:
		verb = a.t("approval.write")
	case agent.ToolActionDelete:
		verb = a.t("approval.delete")
	default:
		verb = a.localizedActionVerb(sem.Action, false, target == "")
	}
	if verb == "" {
		return raw
	}
	if target != "" {
		return verb + " " + target
	}
	return verb
}

func toolIconFor(kind string, action agent.ToolAction) *ui.SVG {
	switch {
	case kind == "status" || action == agent.ToolActionAsk:
		return icons.info
	case kind == "subagent" || action == agent.ToolActionSubagent:
		return icons.sparkles
	case kind == "command" || action == agent.ToolActionCommand:
		return icons.terminal
	case kind == "web" || action == agent.ToolActionWebSearch || action == agent.ToolActionWebFetch:
		return icons.globe
	case kind == "plan" || action == agent.ToolActionPlan:
		return icons.listChecks
	case kind == "delete" || action == agent.ToolActionDelete:
		return icons.trash
	case kind == "edit" || action == agent.ToolActionEdit || action == agent.ToolActionWrite:
		return icons.edit
	case kind == "find" || action == agent.ToolActionFind:
		return icons.folder
	case kind == "search" || action == agent.ToolActionSearch:
		return icons.search
	case kind == "mcp" || action == agent.ToolActionMCP:
		return icons.wrench
	case kind == "file" || action == agent.ToolActionRead:
		return icons.file
	default:
		return icons.wrench
	}
}

func capitalizeLeadingASCII(s string) string {
	if len(s) == 0 {
		return s
	}
	if s[0] >= 'a' && s[0] <= 'z' {
		return string(s[0]-'a'+'A') + s[1:]
	}
	return s
}
