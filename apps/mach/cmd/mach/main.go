// mach is MACH as one native program: every command of every area in one tree (internal/tree), run through
// fault.Guard so an error that is the program's own failure, and a panic, leave a fault record in the project.
//
// Two answers stay for the Python scripts still on this branch: `mach --version` prints `mach <version>`, and
// `mach stations` prints `[]`, so every Python script runs its own station and none is handed to this program.
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime/pprof"
	"strconv"

	"mach/internal/cli"
	"mach/internal/fault"
	"mach/internal/tree"
)

// version is set at build time (-ldflags "-X main.version=...").
var version = "dev"

func main() {
	args := os.Args[1:]
	switch {
	case len(args) == 1 && args[0] == "--version":
		fmt.Println("mach " + version)
		return
	case len(args) == 1 && args[0] == "stations":
		fmt.Println("[]")
		return
	}
	os.Exit(profiled(func() int { return run(args) }))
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

// profiled runs a command, writing this run's CPU profile into MACH_STATION_PROFILE (a folder) when that is set:
// profiles of real use are merged into cmd/mach/default.pgo for the profile-guided build.
func profiled(run func() int) int {
	dir := os.Getenv("MACH_STATION_PROFILE")
	if dir == "" {
		return run()
	}
	f, err := os.Create(filepath.Join(dir, "mach-"+strconv.Itoa(os.Getpid())+".pprof"))
	if err != nil || pprof.StartCPUProfile(f) != nil {
		return run()
	}
	code := run()
	pprof.StopCPUProfile()
	f.Close()
	return code
}
