package remote

import (
	"context"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"cove/internal/agent"
	"cove/internal/config"
	"cove/internal/core"
)

func TestLegacyRunSurvivesCoreUpgrade(t *testing.T) {
	for _, scenario := range []string{"approve", "close", "lost-helper"} {
		t.Run(scenario, func(t *testing.T) { testLegacyRun(t, scenario) })
	}
}

func testLegacyRun(t *testing.T, scenario string) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	path := shortPreferences(t)
	client := NewDesktopClient(path, "")
	if err := privateDesktopDirectory(client.root); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(client.root, "cove.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	oldRunner := &approvalRunner{ready: make(chan struct{})}
	old := newDesktopRuns(filepath.Join(client.root, "runs"), oldRunner)
	defer old.close()
	server := &http.Server{Handler: old}
	defer server.Close()
	go server.Serve(listener)
	legacy := desktopClientAt(client.root, "", socket)
	id := NewDesktopRunID()
	req := DesktopRunRequest{RunRequest: agent.RunRequest{ThreadID: "thread", Provider: agent.ProviderCodex, Prompt: "synthetic prompt"}}
	resp, err := legacy.request(ctx, http.MethodPut, "/runs/"+id, req)
	if err := checkDesktopResponse(resp, err); err != nil {
		t.Fatal(err)
	}
	select {
	case <-oldRunner.ready:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	p := config.DefaultPreferences()
	p.Threads = []config.SavedThread{{ID: "thread", Workspace: "quick", Provider: "codex", Messages: []config.SavedMessage{{ID: "msg", BackgroundRun: &config.SavedAgentRun{ID: id}}}}}
	if err := config.Save(path, p); err != nil {
		t.Fatal(err)
	}
	runner := &approvalRunner{ready: make(chan struct{})}
	auth, _ := NewAuthStore("")
	host, err := newResident(core.Options{PrefsPath: path}, auth, runner)
	if err != nil {
		t.Fatal(err)
	}
	defer host.close()
	if err := client.stop(ctx); err == nil {
		t.Fatal("stopped with legacy work pending")
	}
	lease, err := client.Attach(ctx, "dev")
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	if err := client.Start(ctx, id, req); err != nil {
		t.Fatal(err)
	}
	if err := client.Start(ctx, NewDesktopRunID(), req); err == nil {
		t.Fatal("accepted overlapping turn")
	}
	client.Acknowledge(id)
	var result string
	var outcome agent.TurnOutcome
	if err := client.Watch(ctx, id, func(ev DesktopEvent) {
		if ev.Agent == nil {
			return
		}
		result += ev.Agent.Text
		if ev.Agent.Kind == agent.EventDone {
			outcome = ev.Agent.Outcome
		}
		if ev.Agent.Kind == agent.EventApproval {
			switch scenario {
			case "close":
				client.CloseThread("thread")
				return
			case "lost-helper":
				server.Close()
				return
			}
			if err := client.Action(ctx, id, DesktopAction{ApprovalID: ev.Agent.ApprovalID, Decision: agent.ApprovalAllowOnce}); err != nil {
				t.Fatal(err)
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if (scenario == "close" && outcome != agent.TurnCancelled) || (scenario == "lost-helper" && outcome != agent.TurnInterrupted) {
		t.Fatalf("unexpected outcome: %v", outcome)
	}
	if (scenario == "approve" && result != "before approval after approval") || oldRunner.starts.Load() != 1 || runner.starts.Load() != 0 {
		t.Fatalf("unexpected replay %q", result)
	}
	client.Acknowledge(id)
	if err := client.Start(ctx, NewDesktopRunID(), req); err != nil {
		t.Fatal(err)
	}
	select {
	case <-runner.ready:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if oldRunner.starts.Load() != 1 || runner.starts.Load() != 1 {
		t.Fatal("wrong runner after upgrade")
	}
}

func TestMissingLegacySocketEndsRetryAfterDialTimeout(t *testing.T) {
	socket := filepath.Join(filepath.Dir(shortPreferences(t)), "cove.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if legacySocketGone(socket, context.DeadlineExceeded) {
		t.Fatal("a slow helper is still running")
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if !legacySocketGone(socket, context.DeadlineExceeded) {
		t.Fatal("a removed socket cannot accept another connection")
	}
}
