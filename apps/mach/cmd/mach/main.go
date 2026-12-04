// mach is MACH as one native program: every command of every area in one tree (internal/tree), run through
// fault.Guard so an error that is the program's own failure, and a panic, leave a fault record in the project.
// `mach --version` is `mach version`.
package main

import (
	"context"
	"os"

	"mach/internal/cli"
	"mach/internal/fault"
	"mach/internal/tree"
)

// version is set at build time (-ldflags "-X main.version=...").
var version = "dev"

func main() {
	args := os.Args[1:]
	if len(args) == 1 && args[0] == "--version" {
		args = []string{"version"}
	}
	os.Exit(run(args))
}

// run runs one command of the tree.
func run(args []string) int {
	root := tree.Root(version)
	in := fault.System(root, args, version)
	sys := cli.System()
	sys.OnFault = func(err error) {
		if fault.Counts(err) {
			_, _ = fault.Write(in, fault.FromError(err))
		}
	}
	return fault.Guard(in, os.Stderr, func() int { return cli.Run(context.Background(), root, args, sys) })
}
