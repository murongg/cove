package coveui

import (
	"os"
	"path/filepath"
	"testing"

	"cove/internal/agent"
)

func TestSidebarRowIsComparableForListReuse(t *testing.T) {
	// Compile-time and runtime check that sidebarRow stays strictly comparable
	// (no func/slice/map fields) so MyGo's ui.List reuses unchanged rows.
	a := sidebarRow{key: "sess-1", kind: sidebarRowSession, title: "Alpha", active: true}
	b := sidebarRow{key: "sess-1", kind: sidebarRowSession, title: "Alpha", active: true}
	if a != b {
		t.Fatal("expected identical sidebarRow values to compare equal")
	}
	b.active = false
	if a == b {
		t.Fatal("expected changed sidebarRow values to compare unequal")
	}
}

func TestFastLinkAndImageCandidateDetectors(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want bool
	}{
		{"plain markdown without urls", false},
		{"check https://example.com/path", true},
		{"check HTTP://EXAMPLE.COM", true},
		{"open FILE:///tmp/demo.go", true},
		{"not a url http:/broken", false},
	} {
		if got := hasLinkCandidate(tc.in); got != tc.want {
			t.Errorf("hasLinkCandidate(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}

	for _, tc := range []struct {
		in   string
		want bool
	}{
		{"regular go code main.go and README.md", false},
		{"see screenshot.PNG in output", true},
		{"preview diagram.webp", true},
		{"photo.JPEG", true},
		{"trailing dot.", false},
	} {
		if got := hasImageCandidate(tc.in); got != tc.want {
			t.Errorf("hasImageCandidate(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestCachedLocalStatCachesExistingAndMissingPaths(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(file, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := cachedLocalStat(file)
	if !st.exists || st.isDir || st.size != 5 {
		t.Fatalf("unexpected cachedLocalStat for file: %+v", st)
	}
	missing := cachedLocalStat(filepath.Join(dir, "missing.txt"))
	if missing.exists {
		t.Fatalf("expected missing file to report exists=false")
	}
}

func TestResolveToolDisplayCachesUnchangedItems(t *testing.T) {
	app := NewApp()
	app.DisableLiveTerminal()
	item := &ToolCallItem{
		ID:     "tool-1",
		Kind:   "file",
		Action: agent.ToolActionRead,
		Target: "internal/ui/chat.go",
	}
	d1 := app.resolveToolDisplay(item)
	if !item.hasCachedDisplay {
		t.Fatal("expected resolveToolDisplay to populate cache on ToolCallItem")
	}
	d2 := app.resolveToolDisplay(item)
	if d1.Target != d2.Target || d1.Verb != d2.Verb {
		t.Fatalf("cached display mismatch: %+v vs %+v", d1, d2)
	}
	item.Target = "internal/ui/app.go"
	d3 := app.resolveToolDisplay(item)
	if d3.Target == d1.Target {
		t.Fatalf("expected cache invalidation when item.Target changes, still got %q", d3.Target)
	}
}
