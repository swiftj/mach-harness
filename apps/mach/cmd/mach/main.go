// mach is MACH's stations as one native program. The first argument names the station, and the rest
// are that station's own arguments exactly as its Python script takes them:
//
//	mach build --project <root> start 14
//
// The Python scripts stay and stay the reference. A station runs here only where this program lists
// it (`mach stations`) and nothing switches it off; where it runs here, its Python script is not used.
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

// stations are the ported stations, in the order `mach stations` lists them. A station is added here
// only when everything its Python script does is done here too.
var stations = []struct {
	name  string
	run   func(argv []string) int
	ready bool // false while its commands are still being written: not listed, and refused like a station that runs in Python
}{
	{"build", runBuild, true},
}

// unfinished lets this repository's own tests reach a station that is not ready yet (MACH_STATION_UNFINISHED=1).
func unfinished() bool { return os.Getenv("MACH_STATION_UNFINISHED") == "1" }

// installers are the commands of mach-installer, which lived at this program's path before it was renamed.
var installers = map[string]bool{"install": true, "uninstall": true, "status": true, "scaffold": true, "programs": true}

// python are MACH's stations that still run in Python: asking for one here is a plain refusal.
var python = map[string]bool{"run": true, "cell": true, "intent": true, "verify": true, "review": true, "merge": true, "cleanup": true,
	"audit": true, "ticket": true, "observe": true, "studio": true, "idea": true}

func main() {
	args := os.Args[1:]
	if len(args) == 1 && args[0] == "--version" {
		fmt.Println("mach " + version)
		return
	}
	if len(args) > 0 && (args[0] == "version" || args[0] == "slice" || args[0] == "intent" || args[0] == "ticket") {
		os.Exit(next(args))
	}
	if len(args) == 1 && args[0] == "stations" {
		out := ""
		for _, s := range stations {
			if s.ready {
				if out != "" {
					out += ", "
				}
				out += strconv.Quote(s.name)
			}
		}
		fmt.Println("[" + out + "]")
		return
	}
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: mach <station> <the station's own arguments>   (mach stations lists the stations; mach --version)")
		os.Exit(2)
	}
	for _, s := range stations {
		if s.name == args[0] && (s.ready || unfinished()) {
			os.Exit(profiled(func() int { return s.run(args[1:]) }))
		}
	}
	switch {
	case installers[args[0]]:
		fmt.Fprintf(os.Stderr, "mach %s is the installer's command. The installer is now mach-installer: run .factory/bin/mach-installer %s.\n", args[0], args[0])
	case python[args[0]] || args[0] == "build":
		fmt.Fprintf(os.Stderr, "The %s station runs in Python here: this program has not taken it over. Run its Python script as before.\n", args[0])
	default:
		fmt.Fprintf(os.Stderr, "'%s' is not a station of this program. mach stations lists the ones it runs.\n", args[0])
	}
	os.Exit(2)
}

// profiled runs a station, writing this run's CPU profile into MACH_STATION_PROFILE (a folder) when that is set:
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
