package coveui

import (
	"fmt"
	"path"
	"strings"
	"unicode/utf8"

	"cove/internal/agent"
	"cove/internal/git"

	"github.com/egoist/mygo/ui/editor"
)

type handoffKind int

const (
	handoffContinue handoffKind = iota
	handoffReview
	handoffVerify
)

const handoffBudget = 36000
const omitted = "\n[… omitted …]\n"

// Preserve both the request and its closing constraints, including for CJK text.
func handoffClip(text string, limit int) string {
	if len(text) <= limit || utf8.RuneCountInString(text) <= limit {
		return text
	}
	keep := limit - utf8.RuneCountInString(omitted)
	if keep < 2 {
		return ""
	}
	head, tail := 0, len(text)
	for range keep / 2 {
		_, size := utf8.DecodeRuneInString(text[head:])
		head += size
	}
	for range keep - keep/2 {
		_, size := utf8.DecodeLastRuneInString(text[:tail])
		tail -= size
	}
	return text[:head] + omitted + text[tail:]
}

func handoffFiles(th *Thread) string {
	var b strings.Builder
	if th.Branch != "" {
		fmt.Fprintf(&b, "Branch %q\n", th.Branch)
	}
	for _, f := range th.Files {
		if f == nil {
			continue
		}
		fmt.Fprintf(&b, "%q (+%d -%d)\n", f.Path, f.Added, f.Deleted)
		if b.Len() > 3000 {
			b.WriteString(omitted)
			break
		}
	}
	return handoffClip(b.String(), 3000)
}

func handoffUserBounds(th *Thread) (first, last int) {
	first, last = -1, -1
	for i, m := range th.Messages {
		if m != nil && m.IsUser && strings.TrimSpace(m.Text) != "" {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	return
}

func handoffGoal(th *Thread) string {
	first, last := handoffUserBounds(th)
	if first < 0 {
		return strings.TrimSpace(th.displayTitle())
	}
	goal := handoffClip(strings.TrimSpace(th.Messages[first].Text), 4000)
	if th.HandoffGoal != "" {
		goal = th.HandoffGoal
	}
	if last != first {
		latest := strings.TrimSpace(th.Messages[last].Text)
		if latest != goal {
			goal += "\n" + handoffClip(latest, 4000)
		}
	}
	return goal
}

// A bounded, deterministic excerpt. Keep evidence separate so noisy tools
// cannot displace the original request or the latest exchange.
func handoffExcerpt(th *Thread, limit int) string {
	first, last := handoffUserBounds(th)
	latest, plan := -1, -1
	for i, m := range th.Messages {
		if m == nil || m.IsUser || m.ThinkingLive {
			continue
		}
		if len(m.PlanSteps) > 0 {
			plan = i
		}
		if strings.TrimSpace(m.Text) != "" && m.outcome != agent.TurnFailed {
			latest = i
		}
	}
	prefix := handoffFiles(th)
	if th.HandoffGoal != "" {
		prefix += "[original goal] " + handoffClip(th.HandoffGoal, 4000) + "\n"
	}
	remaining := limit - utf8.RuneCountInString(prefix+omitted) - 2
	entries := make([]string, len(th.Messages))
	shortened := false
	add := func(i int, text string, cap int) int {
		clipped := handoffClip(text, min(remaining, cap))
		if clipped != text {
			shortened = true
		}
		entries[i] += clipped
		used := utf8.RuneCountInString(clipped)
		remaining -= used
		return used
	}
	message := func(i int) {
		m := th.Messages[i]
		if m == nil || m.ThinkingLive || m.outcome == agent.TurnFailed || strings.TrimSpace(m.Text) == "" {
			return
		}
		role := "[assistant] "
		if m.IsUser {
			role = "[user] "
		}
		add(i, role+strings.TrimSpace(m.Text)+"\n\n", 8000)
	}
	for _, i := range []int{last, latest, first} {
		if i >= 0 && entries[i] == "" {
			message(i)
		}
	}
	reserve := min(8000, remaining)
	for i := len(th.Messages) - 1; i >= 0; i-- {
		m := th.Messages[i]
		if m == nil || m.ThinkingLive {
			continue
		}
		if i == plan {
			for _, step := range m.PlanSteps {
				if reserve < 80 {
					shortened = true
					break
				}
				reserve -= add(i, fmt.Sprintf("[plan %s] %s\n", step.Status, step.Title), min(512, reserve))
			}
		}
		if m.Tools == nil {
			continue
		}
		for _, it := range m.Tools.Items {
			if it == nil || it.Running || it.Kind == "reasoning" || it.Kind == "status" || it.HookName != "" {
				continue
			}
			// Raw output and command arguments may contain secrets or entire files.
			label := strings.TrimSpace(it.Summary)
			if label == "" && it.command == "" && it.Target == "" {
				label = strings.TrimSpace(it.Label)
			}
			if label == "" || strings.EqualFold(label, it.Kind) ||
				label == strings.TrimSpace(it.command) || label == strings.TrimSpace(it.Target) {
				continue
			}
			if reserve < 80 {
				shortened = true
				break
			}
			state := ""
			if it.ExitCode != nil {
				state = fmt.Sprintf(" exit=%d", *it.ExitCode)
			} else if it.Failed {
				state = " failed"
			}
			reserve -= add(i, fmt.Sprintf("[tool%s] %s\n", state, label), min(512, reserve))
		}
	}
	// Use the remaining space for recent turns, then restore chronological
	// order. Unused evidence capacity is available to conversation text.
	for i := len(th.Messages) - 1; i >= 0; i-- {
		if i == first || i == last || i == latest {
			continue
		}
		if remaining < 256 {
			shortened = true
			break
		}
		evidence := entries[i]
		entries[i] = ""
		message(i)
		entries[i] += evidence
	}
	if shortened {
		prefix += omitted
	}
	return strings.TrimSpace(prefix + "\n\n" + strings.Join(entries, ""))
}

type handoffInput struct {
	kind              handoffKind
	goal              string
	sourceID          string
	messages          int
	from, target      Provider
	model, effort     string
	serviceTier       string
	mode              agent.PermissionMode
	context, snapshot string
}

func handoffMode(kind handoffKind, target Provider) agent.PermissionMode {
	if kind == handoffReview && target == ProviderCodex {
		return agent.ModeCodexReadOnly
	}
	return agent.NormalizePermissionMode(agent.Provider(target), agent.ModeAsk)
}

func (a *App) makeHandoff(th *Thread, kind handoffKind, target Provider, goal, patch string, extended bool) *handoffInput {
	if kind == handoffContinue {
		goal = handoffGoal(th)
	}
	h := &handoffInput{
		kind: kind, goal: goal,
		sourceID: th.ID, messages: len(th.Messages),
		from: th.Provider, target: target,
		mode: handoffMode(kind, target),
	}
	var task, background string
	switch kind {
	case handoffReview:
		task = a.t("handoff.reviewPrompt")
		background = a.t("handoff.goal") + "\n" + goal + "\n\nDiff\n" + patch
	case handoffVerify:
		task = a.t("handoff.verifyPrompt")
		background = handoffFiles(th) + "\n" + a.t("handoff.goal") + "\n" + goal
	default:
		task = a.t("handoff.continuePrompt")
		background = handoffExcerpt(th, handoffBudget)
		if extended {
			h.snapshot = handoffExcerpt(th, 180000)
		}
	}
	h.context = fmt.Sprintf("%s\n\n[Cove · %s] %s\n%s\n[/Cove]\n\n", task, providerDisplayName(th.Provider), a.t("handoff.reference"), background)
	return h
}

func (h *handoffInput) prompt(text string) string { return h.context + text }

// The preview and the outgoing request must use the same patch. Exclude
// binary/truncated placeholders and common secret files. An omitted file
// is explicitly marked so a reviewer cannot claim full coverage.
func handoffPatch(changes []git.FileChange) string {
	var b strings.Builder
	for _, f := range changes {
		name := strings.ToLower(path.Base(f.Path))
		skip := name == ".env" || strings.HasPrefix(name, ".env.") || strings.HasSuffix(name, ".pem") || strings.HasSuffix(name, ".key") || name == ".npmrc" || name == "credentials.json" || strings.HasPrefix(name, "id_rsa") || strings.HasPrefix(name, "id_ed25519")
		for _, s := range []string{f.OldContent, f.NewContent} {
			if s == "[binary file]" || strings.HasPrefix(s, "[file truncated:") || strings.ContainsRune(s, 0) || !utf8.ValidString(s) {
				skip = true
			}
		}
		if skip {
			b.WriteString(omitted)
			continue
		}
		old, newName := f.Path, f.Path
		switch f.ChangeKind {
		case "A":
			old = ""
		case "D":
			newName = ""
		}
		diff := editor.DiffPatch(old, newName, f.OldContent, f.NewContent).Format()
		if b.Len()+len(diff) > handoffBudget {
			b.WriteString(omitted)
			break
		}
		b.WriteString(diff)
	}
	return b.String()
}
