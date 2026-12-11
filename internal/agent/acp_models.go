package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"
)

const acpModelProbeTimeout = 6 * time.Second

type acpConfigSelectOption struct {
	Value   string                  `json:"value"`
	ID      string                  `json:"id"`
	Name    string                  `json:"name"`
	Label   string                  `json:"label"`
	Options []acpConfigSelectOption `json:"options"`
}

type acpConfigOptionEntry struct {
	ID           string                  `json:"id"`
	Category     string                  `json:"category"`
	CurrentValue json.RawMessage         `json:"currentValue"`
	Options      []acpConfigSelectOption `json:"options"`
	Groups       []struct {
		Options []acpConfigSelectOption `json:"options"`
	} `json:"groups"`
}

func (o acpConfigOptionEntry) allOptions() []acpConfigSelectOption {
	out := make([]acpConfigSelectOption, 0, len(o.Options)+len(o.Groups)*4)
	for _, item := range o.Options {
		if len(item.Options) > 0 {
			out = append(out, item.Options...)
		} else {
			out = append(out, item)
		}
	}
	for _, g := range o.Groups {
		out = append(out, g.Options...)
	}
	return out
}

type acpSessionProbeResult struct {
	SessionID     string                 `json:"sessionId"`
	ConfigOptions []acpConfigOptionEntry `json:"configOptions"`
	Models        *struct {
		AvailableModels []struct {
			ModelID string `json:"modelId"`
			Name    string `json:"name"`
			Meta    struct {
				ReasoningEfforts []string `json:"reasoningEfforts"`
			} `json:"_meta"`
		} `json:"availableModels"`
	} `json:"models"`
}

// probeACPModels spawns an ACP server briefly, runs `initialize` + `session/new`,
// and extracts advertised models and thinking-effort tiers from `models` and
// `configOptions` without executing any prompt turn.
func probeACPModels(ctx context.Context, binPath string, args []string, fallbackIcon string) ([]ModelChoice, error) {
	if strings.TrimSpace(binPath) == "" {
		return nil, errors.New("empty ACP binary path")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	probeCtx, cancel := context.WithTimeout(ctx, acpModelProbeTimeout)
	defer cancel()

	cmd := newAgentProcess(exec.Command(binPath, args...))
	cwd := os.TempDir()
	if cwd != "" {
		cmd.Dir = cwd
	}
	cmd.Env = os.Environ()

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		return nil, err
	}
	stopWatch := context.AfterFunc(probeCtx, func() {
		_ = stdin.Close()
		_ = cmd.kill()
	})
	defer func() {
		stopWatch()
		_ = stdin.Close()
		_ = cmd.kill()
		_ = cmd.Wait()
	}()

	writeRPC := func(id int64, method string, params any) error {
		raw, err := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"method":  method,
			"params":  params,
		})
		if err != nil {
			return err
		}
		_, err = stdin.Write(append(raw, '\n'))
		return err
	}

	replyCh := make(chan acpMessage, 8)
	scanDone := make(chan struct{})
	go func() {
		defer close(scanDone)
		scanLines(stdout, func(line string) {
			line = strings.TrimSpace(line)
			if line == "" {
				return
			}
			var msg acpMessage
			if json.Unmarshal([]byte(line), &msg) != nil {
				return
			}
			if len(msg.ID) > 0 && string(msg.ID) != "null" && msg.Method == "" {
				select {
				case replyCh <- msg:
				case <-probeCtx.Done():
				}
			}
		}, func(error) {})
	}()

	waitReply := func(wantID int64) (acpMessage, error) {
		for {
			select {
			case msg := <-replyCh:
				if num, ok := parseRPCNumericID(msg.ID); ok && num == wantID {
					if msg.Error != nil {
						return acpMessage{}, fmt.Errorf("%s", msg.Error.Message)
					}
					return msg, nil
				}
			case <-scanDone:
				return acpMessage{}, io.EOF
			case <-probeCtx.Done():
				return acpMessage{}, probeCtx.Err()
			}
		}
	}

	if err := writeRPC(1, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo":         map[string]any{"name": "cove", "version": "1.0.0"},
	}); err != nil {
		return nil, err
	}
	if _, err := waitReply(1); err != nil {
		return nil, err
	}

	if err := writeRPC(2, "session/new", map[string]any{
		"cwd":        cwd,
		"mcpServers": []any{},
	}); err != nil {
		return nil, err
	}
	sessMsg, err := waitReply(2)
	if err != nil {
		return nil, err
	}

	var parsed acpSessionProbeResult
	if err := json.Unmarshal(sessMsg.Result, &parsed); err != nil {
		return nil, err
	}
	return extractACPProbeModels(parsed, fallbackIcon), nil
}

func extractACPProbeModels(res acpSessionProbeResult, fallbackIcon string) []ModelChoice {
	var sharedEfforts []EffortOption
	var defaultEffort string
	seenEfforts := map[string]bool{}
	for _, opt := range res.ConfigOptions {
		cat := strings.ToLower(strings.TrimSpace(opt.Category))
		id := strings.ToLower(strings.TrimSpace(opt.ID))
		if cat != "thought_level" && id != "thought_level" && id != "reasoning_effort" {
			continue
		}
		// ACP also advertises boolean options. Only select values carry an effort.
		var current string
		_ = json.Unmarshal(opt.CurrentValue, &current)
		if def := strings.ToLower(strings.TrimSpace(current)); def != "" && def != "off" && def != "none" {
			defaultEffort = def
		}
		for _, item := range opt.allOptions() {
			lvl := strings.ToLower(strings.TrimSpace(firstNonEmpty(item.Value, item.ID)))
			if lvl == "" || lvl == "off" || lvl == "none" || seenEfforts[lvl] {
				continue
			}
			seenEfforts[lvl] = true
			lbl := strings.TrimSpace(firstNonEmpty(item.Name, item.Label))
			if lbl == "" {
				lbl = EffortDisplayLabel(lvl)
			}
			sharedEfforts = append(sharedEfforts, EffortOption{Level: lvl, Label: lbl})
		}
	}
	if len(sharedEfforts) > 1 {
		sort.SliceStable(sharedEfforts, func(i, j int) bool {
			return effortRank(sharedEfforts[i].Level) < effortRank(sharedEfforts[j].Level)
		})
	}

	var order []string
	byID := map[string]*ModelChoice{}
	upsert := func(id, label string, perModelEfforts []string) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		label = strings.TrimSpace(label)
		if label == "" {
			label = id
		}
		m, exists := byID[id]
		if !exists {
			m = &ModelChoice{
				ID:       id,
				Label:    label,
				IconKind: inferIconKindWithFallback(id, label, fallbackIcon),
			}
			byID[id] = m
			order = append(order, id)
		} else if m.Label == m.ID && label != id {
			m.Label = label
		}
		if len(perModelEfforts) > 0 && len(m.Efforts) == 0 {
			for _, raw := range perModelEfforts {
				lvl := strings.ToLower(strings.TrimSpace(raw))
				if lvl == "" || lvl == "off" || lvl == "none" {
					continue
				}
				m.Efforts = append(m.Efforts, EffortOption{
					Level: lvl,
					Label: EffortDisplayLabel(lvl),
				})
			}
			if len(m.Efforts) > 1 {
				sort.SliceStable(m.Efforts, func(i, j int) bool {
					return effortRank(m.Efforts[i].Level) < effortRank(m.Efforts[j].Level)
				})
			}
		}
	}

	if res.Models != nil {
		for _, m := range res.Models.AvailableModels {
			upsert(m.ModelID, m.Name, m.Meta.ReasoningEfforts)
		}
	}
	for _, opt := range res.ConfigOptions {
		cat := strings.ToLower(strings.TrimSpace(opt.Category))
		id := strings.ToLower(strings.TrimSpace(opt.ID))
		if cat != "model" && id != "model" {
			continue
		}
		for _, item := range opt.allOptions() {
			val := firstNonEmpty(item.Value, item.ID)
			lbl := firstNonEmpty(item.Name, item.Label)
			upsert(val, lbl, nil)
		}
	}

	out := make([]ModelChoice, 0, len(order))
	for _, id := range order {
		m := byID[id]
		if len(m.Efforts) == 0 && len(sharedEfforts) > 0 {
			m.Efforts = append([]EffortOption(nil), sharedEfforts...)
			if m.DefaultEffort == "" && defaultEffort != "" {
				m.DefaultEffort = defaultEffort
			}
		}
		out = append(out, *m)
	}
	return out
}
