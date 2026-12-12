package releasenotes

import (
	"fmt"
	"os/exec"
	"regexp"
	"strings"

	"cove/internal/updater"
)

var releaseVersion = regexp.MustCompile(`^v\d+\.\d+\.\d+(-(alpha|beta|rc)\.\d+)?$`)

// ValidTag reports whether tag matches a supported Cove release tag
// (v*, ios-v*, android-v*, or mobile-v*).
func ValidTag(tag string) bool {
	return releaseVersion.MatchString(TagVersion(tag))
}

// TagVersion strips any mobile track prefix (ios-, android-, mobile-) from tag.
func TagVersion(tag string) string {
	for _, prefix := range []string{"ios-", "android-", "mobile-"} {
		if version, ok := strings.CutPrefix(tag, prefix); ok {
			return version
		}
	}
	return tag
}

// ReleaseRange resolves the git target ref and previous comparable release tag
// for tag on track ("desktop", "ios", or "android").
func ReleaseRange(dir, tag, track string) (target, previous string, err error) {
	if track != "desktop" && track != "ios" && track != "android" {
		return "", "", fmt.Errorf("unknown release track %q", track)
	}
	if !ValidTag(tag) {
		return "", "", fmt.Errorf("invalid release tag %q", tag)
	}
	matchingTag, err := gitOutput(dir, "tag", "--list", tag)
	if err != nil {
		return "", "", err
	}
	target = "HEAD"
	if matchingTag != "" {
		target = "refs/tags/" + tag
	}
	// A release on a maintenance branch can only compare against its own history.
	tags, err := gitOutput(dir, "for-each-ref", "--merged="+target, "--format=%(refname:lstrip=2)", "refs/tags")
	if err != nil {
		return "", "", err
	}
	return target, PreviousTag(tag, track, strings.Fields(tags)), nil
}

// PreviousTag picks the highest comparable release tag strictly older than tag
// on the requested track.
func PreviousTag(tag, track string, tags []string) string {
	current := TagVersion(tag)
	stable := !strings.Contains(current, "-")
	prefix := "v"
	if track != "desktop" {
		prefix = track + "-v"
	}
	var best, bestVersion string
	for _, candidate := range tags {
		dedicated := strings.HasPrefix(candidate, prefix)
		if !dedicated && (track == "desktop" || !strings.HasPrefix(candidate, "mobile-v")) {
			continue
		}
		version := TagVersion(candidate)
		// A stable release should include fixes that readers skipped in prereleases.
		if !releaseVersion.MatchString(version) || (stable && strings.Contains(version, "-")) || updater.CompareVersions(version, current) >= 0 {
			continue
		}
		if order := updater.CompareVersions(version, bestVersion); order > 0 || (order == 0 && dedicated) {
			best, bestVersion = candidate, version
		}
	}
	return best
}

// RenderNotes renders Markdown release notes for target relative to previous
// on track, excluding dedicated release commits ("chore(release): ...").
func RenderNotes(dir, target, previous, track string) (string, error) {
	intro := "First release on this track.\n\n"
	limit := "-15"
	if previous != "" {
		intro = fmt.Sprintf("Changes since `%s`.\n\n", previous)
		target = "refs/tags/" + previous + ".." + target
		limit = "-30"
	}
	// Exclude dedicated release commits (including squash-merged PRs) so release
	// commits from this or sibling tracks never pollute generated changelogs.
	args := []string{
		"log", limit, "--no-merges",
		"--extended-regexp", "--invert-grep", "--grep=^chore\\(release\\): ",
		"--pretty=format:- %s", target, "--",
	}
	if track != "desktop" {
		args = append(args, "mobile/"+track, "internal/remote", "internal/core", "internal/ui/remote_bridge.go")
	}
	changes, err := gitOutput(dir, args...)
	if err != nil {
		return "", err
	}
	if changes == "" {
		changes = "No recorded changes in this release range."
	}
	return intro + changes + "\n", nil
}

func gitOutput(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			return "", fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(string(exit.Stderr)))
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}
