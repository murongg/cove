package releasenotes

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreviousTag(t *testing.T) {
	tags := []string{
		"v8.1.1", "v8.1.9", "v8.1.10", "v8.2.0-rc.2", "v8.2.0", "v8.3.0",
		"ios-v8.1.0", "ios-v8.2.0-beta.2", "ios-v8.2.0-beta.10",
		"android-v8.0.0", "android-v8.1.5", "android-v8.2.0-rc.1",
		"mobile-v8.1.1", "mobile-v8.1.7-invalid.1",
	}
	tests := []struct{ name, track, tag, want string }{
		{"desktop stable", "desktop", "v8.2.0", "v8.1.10"},
		{"desktop preview", "desktop", "v8.2.0-rc.3", "v8.2.0-rc.2"},
		{"iOS beta numbers", "ios", "ios-v8.2.0-beta.11", "ios-v8.2.0-beta.10"},
		{"Android skips other platforms and previews", "android", "android-v8.2.0", "android-v8.1.5"},
		{"combined iOS baseline", "ios", "mobile-v8.2.0", "mobile-v8.1.1"},
		{"combined Android baseline", "android", "mobile-v8.2.0", "android-v8.1.5"},
		{"first stable desktop release", "desktop", "v8.0.0", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := PreviousTag(tt.tag, tt.track, tags); got != tt.want {
				t.Fatalf("previous tag = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestReleaseNotesUseTargetHistoryPlatformAndExcludeReleaseCommits(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=Test User", "-c", "user.email=test@example.test", "-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	commit := func(path, subject string) {
		t.Helper()
		file := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(subject), 0o644); err != nil {
			t.Fatal(err)
		}
		git("add", path)
		git("commit", "-qm", subject)
	}

	git("init", "-qb", "main", "--template=")
	commit("mobile/ios/example.txt", "Earlier iOS feature")
	git("tag", "ios-v8.0.0")
	git("tag", "v8.0.0")
	git("switch", "-qc", "unreleased")
	commit("mobile/ios/example.txt", "Unmerged iOS feature")
	git("tag", "ios-v8.1.0")
	git("switch", "-q", "main")
	commit("mobile/ios/example.txt", "Current iOS feature")
	commit("mobile/android/example.txt", "Current Android feature")
	commit("CHANGELOG.md", "chore(release): mobile-v8.2.0")
	git("tag", "mobile-v8.2.0")
	commit("internal/ui/example.txt", "Desktop improvement")
	commit("CHANGELOG.md", "chore(release): v8.1.0 (#42)")
	git("tag", "v8.1.0")
	commit("mobile/ios/example.txt", "Work after the release tag")

	target, previous, err := ReleaseRange(dir, "mobile-v8.2.0", "ios")
	if err != nil || previous != "ios-v8.0.0" {
		t.Fatalf("previous tag = %q, error = %v", previous, err)
	}
	notes, err := RenderNotes(dir, target, previous, "ios")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(notes, "Current iOS feature") || strings.Contains(notes, "Earlier iOS feature") ||
		strings.Contains(notes, "Current Android feature") || strings.Contains(notes, "Work after the release tag") ||
		strings.Contains(notes, "chore(release):") {
		t.Fatalf("unexpected iOS release notes:\n%s", notes)
	}

	desktopTarget, desktopPrev, err := ReleaseRange(dir, "v8.1.0", "desktop")
	if err != nil || desktopPrev != "v8.0.0" {
		t.Fatalf("desktop previous tag = %q, error = %v", desktopPrev, err)
	}
	desktopNotes, err := RenderNotes(dir, desktopTarget, desktopPrev, "desktop")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(desktopNotes, "Desktop improvement") {
		t.Fatalf("desktop notes missing expected commit:\n%s", desktopNotes)
	}
	if strings.Contains(desktopNotes, "chore(release):") {
		t.Fatalf("desktop notes should exclude release commits:\n%s", desktopNotes)
	}

	target, previous, err = ReleaseRange(dir, "android-v8.3.0", "android")
	if err != nil || previous != "mobile-v8.2.0" || target != "HEAD" {
		t.Fatalf("manual release target = %q, previous = %q, error = %v", target, previous, err)
	}
	_, previous, err = ReleaseRange(dir, "android-v8.0.0", "android")
	if err != nil || previous != "" {
		t.Fatalf("first Android release previous = %q, error = %v", previous, err)
	}
}
