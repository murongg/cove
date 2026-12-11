package main

import (
	"fmt"
	"log"
	"os"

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
