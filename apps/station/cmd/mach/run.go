package main

import (
	"mach/station/internal/build"
	"mach/station/internal/faults"
)

// runBuild is the build station's entry: build.Main(argv), with the fault recorder installed first (as build.py's own
// `if __name__ == "__main__":` does) so an exception build.py would not catch is recorded for /mach report.
func runBuild(argv []string) (code int) {
	defer faults.Install(build.ScriptPath(argv))()
	return build.Main(argv)
}
