package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

type claudeCommandCacheKey struct {
	bin     string
	workDir string
	wsl     bool
}

type claudeCommandCacheEntry struct {
	commands  []SlashCommand
	expiresAt time.Time
}

const claudeCommandCacheTTL = 2 * time.Minute

var (
	claudeCommandCacheMu sync.Mutex
	claudeCommandCache   = map[claudeCommandCacheKey]claudeCommandCacheEntry{}
)

func resetClaudeCommandCache() {
	claudeCommandCacheMu.Lock()
	clear(claudeCommandCache)
	claudeCommandCacheMu.Unlock()
}

func claudeCommandProbeArgs() []string {
	return []string{
		"-p",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
		"--no-session-persistence",
	}
}

// FetchClaudeCommands queries Claude Code's stream-json initialize control
// handshake for the slash commands and skills available in dir without running
// a model turn or persisting a session.
func FetchClaudeCommands(ctx context.Context, cli CLIStatus, dir string) ([]SlashCommand, error) {
	return fetchClaudeCommandsWithArgs(ctx, cli, claudeCommandProbeArgs(), dir)
}

func fetchClaudeCommandsWithArgs(ctx context.Context, cli CLIStatus, args []string, dir string) ([]SlashCommand, error) {
	if !cli.Installed || strings.TrimSpace(cli.Path) == "" {
		return nil, nil
	}
	req := RunRequest{Provider: ProviderClaude, WorktreePath: dir}
	if cli.InWSL() {
		var err error
		req, err = cli.wsl.linuxRequest(ctx, req)
		if err != nil {
			return nil, err
		}
	}

	key := claudeCommandCacheKey{
		bin:     cli.Path,
		workDir: req.WorktreePath,
		wsl:     cli.InWSL(),
	}
	now := time.Now()
	claudeCommandCacheMu.Lock()
	if cached, ok := claudeCommandCache[key]; ok {
		if now.Before(cached.expiresAt) {
			cmds := slices.Clone(cached.commands)
			claudeCommandCacheMu.Unlock()
			return cmds, nil
		}
		delete(claudeCommandCache, key)
	}
	claudeCommandCacheMu.Unlock()

	cmd, err := newCLIProcess(req, cli.Path, args, nil)
	if err != nil {
		return nil, err
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}

	var stopOnce sync.Once
	stop := func() {
		stopOnce.Do(func() {
			_ = stdin.Close()
			_ = cmd.kill()
		})
	}
	stopWatch := context.AfterFunc(ctx, stop)
	defer func() {
		stopWatch()
		stop()
		_ = cmd.Wait()
	}()

	const reqID = "cove-init"
	initLine, err := json.Marshal(map[string]any{
		"type":       "control_request",
		"request_id": reqID,
		"request": map[string]any{
			"subtype": "initialize",
		},
	})
	if err != nil {
		return nil, err
	}
	if _, err := stdin.Write(append(initLine, '\n')); err != nil {
		return nil, err
	}

	// Claude initialize payloads with many skills can exceed bufio.Scanner's 64 KiB default.
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		cmds, done, parseErr := parseClaudeInitCommandsLine(line, reqID)
		if parseErr != nil {
			return nil, parseErr
		}
		if !done {
			continue
		}
		if len(cmds) > 0 {
			claudeCommandCacheMu.Lock()
			if len(claudeCommandCache) >= 64 {
				clear(claudeCommandCache)
			}
			claudeCommandCache[key] = claudeCommandCacheEntry{
				commands:  slices.Clone(cmds),
				expiresAt: time.Now().Add(claudeCommandCacheTTL),
			}
			claudeCommandCacheMu.Unlock()
		}
		return cmds, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return nil, errors.New("claude initialize closed before reporting commands")
}

type claudeInitCommand struct {
	Name            string `json:"name"`
	Description     string `json:"description"`
	MenuDescription string `json:"menuDescription"`
	ArgumentHint    string `json:"argumentHint"`
}

func parseClaudeInitCommandsLine(line, reqID string) ([]SlashCommand, bool, error) {
	var env struct {
		Type             string   `json:"type"`
		Subtype          string   `json:"subtype"`
		SlashCommands    []string `json:"slash_commands"`
		TerminalCommands []string `json:"terminal_slash_commands"`
		Response         *struct {
			Subtype   string `json:"subtype"`
			RequestID string `json:"request_id"`
			Error     string `json:"error"`
			Response  *struct {
				Commands []claudeInitCommand `json:"commands"`
			} `json:"response"`
		} `json:"response"`
	}
	if json.Unmarshal([]byte(line), &env) != nil {
		return nil, false, nil
	}

	if env.Type == "control_response" && env.Response != nil && env.Response.RequestID == reqID {
		if env.Response.Subtype == "error" {
			return nil, true, fmt.Errorf("claude initialize failed: %s", firstNonEmpty(strings.TrimSpace(env.Response.Error), "unknown error"))
		}
		if env.Response.Subtype != "success" || env.Response.Response == nil {
			return nil, true, nil
		}
		seen := map[string]bool{}
		out := make([]SlashCommand, 0, len(env.Response.Response.Commands))
		for _, item := range env.Response.Response.Commands {
			name := slashCommandName(item.Name)
			if name == "" || strings.HasPrefix(name, "__") {
				continue
			}
			key := strings.ToLower(name)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, SlashCommand{
				Name:        name,
				Description: firstNonEmpty(strings.TrimSpace(item.MenuDescription), strings.TrimSpace(item.Description)),
				InputHint:   strings.TrimSpace(item.ArgumentHint),
			})
		}
		return out, true, nil
	}

	if env.Type == "system" && env.Subtype == "init" && env.SlashCommands != nil {
		terminal := make(map[string]bool, len(env.TerminalCommands))
		for _, raw := range env.TerminalCommands {
			terminal[slashCommandName(raw)] = true
		}
		seen := map[string]bool{}
		out := make([]SlashCommand, 0, len(env.SlashCommands))
		for _, raw := range env.SlashCommands {
			name := slashCommandName(raw)
			if name == "" || terminal[name] || strings.HasPrefix(name, "__") {
				continue
			}
			key := strings.ToLower(name)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, SlashCommand{Name: name})
		}
		return out, true, nil
	}

	return nil, false, nil
}
