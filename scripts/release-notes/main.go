package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"

	"cove/internal/updater"
)

var releaseVersion = regexp.MustCompile(`^v\d+\.\d+\.\d+(-(alpha|beta|rc)\.\d+)?$`)

func main() {
	notes := flag.Bool("notes", false, "print a Markdown changelog instead of the previous tag")
	flag.Parse()
	if flag.NArg() != 2 {
		fmt.Fprintln(os.Stderr, "usage: release-notes [-notes] <release-tag> <desktop|ios|android>")
		os.Exit(2)
	}
	tag, track := flag.Arg(0), flag.Arg(1)
	target, previous, err := releaseRange(".", tag, track)
	if err == nil && *notes {
		var body string
		body, err = renderNotes(".", target, previous, track)
		if err == nil {
			fmt.Print(body)
		}
	} else if err == nil {
		fmt.Println(previous)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func releaseRange(dir, tag, track string) (target, previous string, err error) {
	if track != "desktop" && track != "ios" && track != "android" {
		return "", "", fmt.Errorf("unknown release track %q", track)
	}
	if !releaseVersion.MatchString(tagVersion(tag)) {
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
	return target, previousTag(tag, track, strings.Fields(tags)), nil
}

func previousTag(tag, track string, tags []string) string {
	current := tagVersion(tag)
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
		version := tagVersion(candidate)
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

func tagVersion(tag string) string {
	for _, prefix := range []string{"ios-", "android-", "mobile-"} {
		if version, ok := strings.CutPrefix(tag, prefix); ok {
			return version
		}
	}
	return tag
}

func renderNotes(dir, target, previous, track string) (string, error) {
	intro := "First release on this track.\n\n"
	limit := "-15"
	if previous != "" {
		intro = fmt.Sprintf("Changes since `%s`.\n\n", previous)
		target = "refs/tags/" + previous + ".." + target
		limit = "-30"
	}
	args := []string{"log", limit, "--no-merges", "--pretty=format:- %s", target, "--"}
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
