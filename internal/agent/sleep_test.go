package agent

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestPreventSleepDuringRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		runner := NewExecRunner()
		var holds []context.Context
		runner.sleep.inhibit = func(ctx context.Context) error {
			holds = append(holds, ctx)
			<-ctx.Done()
			return nil
		}
		check := func(count int, active bool) {
			t.Helper()
			synctest.Wait()
			if len(holds) != count || (count > 0 && holds[count-1].Err() == nil) != active {
				t.Fatalf("expected %d sleep requests, active=%v, got %v", count, active, holds)
			}
		}
		first, second := make(chan struct{}), make(chan struct{})
		runner.sleep.track(first)
		check(0, false)
		runner.SetPreventSleep(true)
		check(1, true)
		runner.sleep.track(second)
		runner.SetPreventSleep(true)
		close(first)
		check(1, true)
		runner.SetPreventSleep(false)
		check(1, false)
		runner.SetPreventSleep(true)
		check(2, true)
		close(second)
		check(2, false)
		third := make(chan struct{})
		runner.sleep.track(third)
		check(3, true)
		runner.Close()
		check(3, false)
		close(third)
	})
}

func TestPreventSleepReleasedOnCancellation(t *testing.T) {
	worktree := startACPSessionFixture(t, ProviderOhMyPi, "steering")
	runner := NewExecRunner()
	defer runner.Close()
	held := make(chan context.Context, 1)
	runner.sleep.inhibit = func(ctx context.Context) error {
		held <- ctx
		<-ctx.Done()
		return nil
	}
	runner.SetPreventSleep(true)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	handle, err := runner.Start(ctx, RunRequest{
		Provider: ProviderOhMyPi, WorktreePath: worktree, ThreadID: "mock-thread", Prompt: "Mock task",
	}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	var hold context.Context
	select {
	case hold = <-held:
	case <-ctx.Done():
		t.Fatal("task did not request sleep prevention")
	}
	handle.Cancel()
	select {
	case <-hold.Done():
	case <-ctx.Done():
		t.Fatal("cancelled task kept the computer awake")
	}
}
