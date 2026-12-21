package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCheckpointRestoresWorktreeAndKeepsIndex(t *testing.T) {
	dir := initSyntheticRepo(t)
	ctx := context.Background()
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, path), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(path, want string) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(dir, path))
		if err != nil || strings.ReplaceAll(string(got), "\r\n", "\n") != want {
			t.Fatalf("%s = %q, %v", path, got, err)
		}
	}
	write(".gitignore", ".env\n")
	// Simulate a same-size edit within a coarse filesystem timestamp tick.
	if _, err := runGit(ctx, dir, "config", "core.trustctime", "false"); err != nil {
		t.Fatal(err)
	}
	tick := time.Unix(1700000000, 0)
	stamp := func(name string) {
		t.Helper()
		if err := os.Chtimes(filepath.Join(dir, name), tick, tick); err != nil {
			t.Fatal(err)
		}
	}
	write("hello.go", "staged\n")
	stamp("hello.go")
	if _, err := runGit(ctx, dir, "add", "hello.go"); err != nil {
		t.Fatal(err)
	}
	write("hello.go", "before\n")
	stamp("hello.go")
	stamp(".git/index")
	write("draft note", "own draft")
	target, err := Checkpoint(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}

	write("hello.go", "after\n")
	write(".env", "keep ignored")
	write("draft note", "edited")
	write("generated", "new")
	if err := os.Remove(filepath.Join(dir, "remove_me.txt")); err != nil {
		t.Fatal(err)
	}
	head := HeadSHA(ctx, dir)
	plan, err := PreviewRestore(ctx, dir, target)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan.Diff, "-after\n+before") || strings.Contains(plan.Diff, "keep ignored") {
		t.Fatalf("wrong restore direction or scope: %s", plan.Diff)
	}
	check("hello.go", "after\n")
	write("generated", "later")
	if !errors.Is(plan.Apply(ctx), ErrCheckpointChanged) {
		t.Fatal("applied stale preview")
	}
	check("generated", "later")
	plan, err = PreviewRestore(ctx, dir, target)
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	check("hello.go", "before\n")
	check("remove_me.txt", "bye\n")
	check("draft note", "own draft")
	check(".env", "keep ignored")
	if _, err := os.Stat(filepath.Join(dir, "generated")); !os.IsNotExist(err) {
		t.Fatal("new file still exists")
	}
	if staged, err := runGit(ctx, dir, "show", ":hello.go"); err != nil || staged != "staged\n" || HeadSHA(ctx, dir) != head {
		t.Fatalf("index or HEAD changed: %q, %v", staged, err)
	}
	undo, err := PreviewRestore(ctx, dir, plan.Before)
	if err != nil {
		t.Fatal(err)
	}
	if err := undo.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	check("generated", "later")
	check("draft note", "edited")
}

func TestCheckpointRejectsIgnoredCollision(t *testing.T) {
	dir := initSyntheticRepo(t)
	ctx := context.Background()
	target, err := Checkpoint(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(".env\n"), 0600); err != nil {
		t.Fatal(err)
	}
	plan, err := PreviewRestore(ctx, dir, target)
	if err == nil && plan.Apply(ctx) == nil {
		t.Fatal("overwrote ignored file")
	}
	if data, err := os.ReadFile(filepath.Join(dir, ".env")); err != nil || string(data) != "DEMO_FLAG=1\n" {
		t.Fatalf("ignored file lost: %q, %v", data, err)
	}
}

func TestCheckpointSkipsLargeUntrackedInput(t *testing.T) {
	dir := initSyntheticRepo(t)
	path := filepath.Join(dir, "large.bin")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, 65<<20); err != nil {
		t.Fatal(err)
	}
	if _, err := Checkpoint(context.Background(), dir); err == nil {
		t.Fatal("captured oversized draft")
	}
}

func TestCheckpointCanRestoreCommittedEdit(t *testing.T) {
	dir := initSyntheticRepo(t)
	ctx := context.Background()
	target, err := Checkpoint(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "remove_me.txt"), []byte("after commit\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, dir, "commit", "-am", "update"); err != nil {
		t.Fatal(err)
	}
	head := HeadSHA(ctx, dir)
	plan, err := PreviewRestore(ctx, dir, target)
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "remove_me.txt")); err != nil || strings.ReplaceAll(string(b), "\r\n", "\n") != "bye\n" || HeadSHA(ctx, dir) != head {
		t.Fatalf("unexpected state after committed edit: %q %v", b, err)
	}
}

func TestCheckpointRejectsRemovedIgnoreRuleBeforeWritingBlobs(t *testing.T) {
	dir := initSyntheticRepo(t)
	ctx := t.Context()
	ignore := filepath.Join(dir, ".gitignore")
	if err := os.WriteFile(ignore, []byte(".env\n"), 0600); err != nil {
		t.Fatal(err)
	}
	target, err := Checkpoint(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ignore, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := PreviewRestore(ctx, dir, target); err == nil {
		t.Error("preview would delete a previously ignored file")
	}
	oid, err := runGit(ctx, dir, "hash-object", ".env")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, dir, "cat-file", "-e", strings.TrimSpace(oid)); err == nil {
		t.Error("stored previously ignored content")
	}
}

func TestCheckpointRestoresOrdinaryModeNumber(t *testing.T) {
	dir := initSyntheticRepo(t)
	target, err := Checkpoint(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "hello.go"), []byte("const n = 160000\n"), 0644); err != nil {
		t.Fatal(err)
	}
	plan, err := PreviewRestore(t.Context(), dir, target)
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(t.Context()); err != nil {
		t.Fatal(err)
	}
}
