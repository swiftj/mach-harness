package main

import (
	"context"
	"os"

	"mach/internal/cli"
	"mach/internal/fault"
	"mach/internal/tree"
)

// next runs a command of the one command tree (docs/mach-next/M50_ONE_PROGRAM.md). An error that is the program's own
// failure, and a panic, leave a fault record in the project. Until the build station is moved onto the tree,
// `mach build`, `mach stations` and `mach --version` still take the older path in main.
func next(args []string) int {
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
