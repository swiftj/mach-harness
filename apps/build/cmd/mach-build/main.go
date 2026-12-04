// mach-build is the build station (skills/build/scripts/build.py) as a native program: the same
// commands, arguments, answers, exit codes and files. build.py stays; where this program is
// installed and switched on, build.py hands its arguments to it.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/pprof"
	"strconv"
)

// version is set at build time (-ldflags "-X main.version=...").
var version = "dev"

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println("mach-build " + version)
		return
	}
	// MACH_BUILD_PROFILE=<folder>: write this run's CPU profile there (one file per run), to make default.pgo from real use.
	stop := func() {}
	if dir := os.Getenv("MACH_BUILD_PROFILE"); dir != "" {
		if f, err := os.Create(filepath.Join(dir, "mach-build-"+strconv.Itoa(os.Getpid())+".pprof")); err == nil {
			if pprof.StartCPUProfile(f) == nil {
				stop = func() { pprof.StopCPUProfile(); f.Close() }
			}
		}
	}
	code := run(os.Args[1:])
	stop()
	os.Exit(code)
}
