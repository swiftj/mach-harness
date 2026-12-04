package main

import (
	"context"

	"mach/internal/cli"
	"mach/internal/tree"
)

// next runs a command of the one command tree (docs/mach-next/M50_ONE_PROGRAM.md). Until the build station is moved
// onto it, `mach build`, `mach stations` and `mach --version` still take the older path in main.
func next(args []string) int {
	return cli.Run(context.Background(), tree.Root(version), args, cli.System())
}
