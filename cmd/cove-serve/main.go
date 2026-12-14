package main

import (
	"fmt"
	"log"
	"os"

	"cove/internal/bots"
	"cove/internal/remote"
)

// version is overridden at release build time via -ldflags "-X main.version=vX.Y.Z".
var version = "dev"

func main() {
	args := os.Args[1:]
	if len(args) > 0 {
		switch args[0] {
		case "--version", "-version", "-v":
			fmt.Printf("cove-serve %s\n", version)
			return
		case "relay":
			if err := remote.RunRelayCLI(args[1:], version); err != nil {
				log.Fatal(err)
			}
			return
		case "automations", "automation", "bot":
			if err := bots.RunCLI(args, os.Stdout, os.Stderr); err != nil {
				fmt.Fprintf(os.Stderr, "cove %s: %v\n", args[0], err)
				os.Exit(1)
			}
			return
		case "serve":
			// Accept an optional leading "serve" subcommand so scripts and launchd plists
			// written for `cove serve ...` also work with `cove-serve`.
			args = args[1:]
		}
	}

	if err := remote.RunServeCLI(args, version); err != nil {
		log.Fatal(err)
	}
}
