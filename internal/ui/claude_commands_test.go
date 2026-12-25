package coveui

import (
	"context"
	"sync/atomic"
	"testing"

	"cove/internal/agent"
)

func TestNewClaudeThreadPreloadsSlashCommandsBeforeFirstRun(t *testing.T) {
	a, tt := newHeadlessApp(false, "en")
	defer a.Close()

	workDir := t.TempDir()
	th := &Thread{
		ID:           "th-empty-claude",
		Title:        "Empty Claude thread",
		Workspace:    WorkspaceWorktree,
		WorktreePath: workDir,
		Provider:     ProviderClaude,
		Status:       StatusReady,
	}
	a.Threads = []*Thread{th}
	a.ActiveThreadID = th.ID
	a.resetChatPanes()
	a.CLIStatus = map[agent.Provider]agent.CLIStatus{
		agent.ProviderClaude: {Installed: true, Path: "/mock/claude"},
	}

	var calls atomic.Int32
	a.fetchClaudeCommands = func(_ context.Context, cli agent.CLIStatus, dir string) ([]agent.SlashCommand, error) {
		calls.Add(1)
		if cli.Path != "/mock/claude" || dir != workDir {
			t.Errorf("unexpected probe args: cli=%+v dir=%q", cli, dir)
		}
		return []agent.SlashCommand{
			{Name: "skill:synth", Description: "Synthetic Claude skill", InputHint: "<arg>"},
			{Name: "deploy", Description: "Deploy preview"},
		}, nil
	}

	a.Sync()
	tt.Frame()

	frameUntil(t, tt, "claude preloaded commands", func() bool {
		return len(th.AvailableCommands) == 2
	})
	if calls.Load() != 1 {
		t.Fatalf("expected 1 probe call, got %d", calls.Load())
	}

	if err := tt.Focus(a.t("chat.composerPlaceholder")); err != nil {
		t.Fatal(err)
	}
	tt.Type("/")
	tt.Frame()
	if !tt.HasExactText("/skill:synth") || !tt.HasExactText("/deploy") {
		t.Fatalf("expected preloaded Claude commands in slash menu before first turn")
	}

	// Subsequent live EventCommands from system/init stays authoritative for the
	// command set while preserving descriptions already learned from initialize.
	a.applyAgentEvent(th, &Message{}, agent.Event{
		Kind: agent.EventCommands,
		Commands: []agent.SlashCommand{
			{Name: "skill:synth"},
			{Name: "fresh-cmd"},
		},
	}, nil, false)
	if len(th.AvailableCommands) != 2 || th.AvailableCommands[0].Name != "skill:synth" || th.AvailableCommands[0].Description != "Synthetic Claude skill" || th.AvailableCommands[0].InputHint != "<arg>" || th.AvailableCommands[1].Name != "fresh-cmd" {
		t.Fatalf("unexpected merged live commands: %+v", th.AvailableCommands)
	}
}
