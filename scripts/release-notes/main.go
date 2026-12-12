package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"cove/scripts/internal/releasenotes"
)

func main() {
	if err := run(".", os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(dir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("release-notes", flag.ContinueOnError)
	notes := fs.Bool("notes", false, "print a Markdown changelog instead of the previous tag")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 2 {
		return fmt.Errorf("usage: release-notes [-notes] <release-tag> <desktop|ios|android>")
	}
	tag, track := fs.Arg(0), fs.Arg(1)
	target, previous, err := releasenotes.ReleaseRange(dir, tag, track)
	if err != nil {
		return err
	}
	if *notes {
		body, err := releasenotes.RenderNotes(dir, target, previous, track)
		if err != nil {
			return err
		}
		_, err = io.WriteString(stdout, body)
		return err
	}
	_, err = fmt.Fprintln(stdout, previous)
	return err
}
