package act

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// ProgramName is mach's file name on this system.
func ProgramName() string {
	if runtime.GOOS == "windows" {
		return "mach.exe"
	}
	return "mach"
}

// Located says where mach was found and how.
type Located struct {
	Program string
	Install string // explicit, project, beside (this program's own folder) or checkout (MACH's repository)
}

// LocateProgram resolves mach once, at start-up:
//
//  1. an explicit path (the --mach flag; `mach floor` passes its own path), used as given;
//  2. the project's own: <project>/.factory/bin/mach;
//  3. beside this program (a project's .factory/bin holds both);
//  4. in MACH's own repository, where this program is apps/observer/bin/mach-observer: apps/mach/bin/mach
//     in the folder it was built in, or any folder above it (up to eight levels).
//
// Nothing else is searched: no PATH, no interpreter. A path that is not a program that can be run
// is not used.
func LocateProgram(explicit, executable, project string) (Located, error) {
	if explicit != "" {
		abs, err := filepath.Abs(explicit)
		if err != nil {
			return Located{}, err
		}
		if !isProgram(abs) {
			return Located{}, fmt.Errorf("%s is not a program that can be run", abs)
		}
		return Located{Program: abs, Install: "explicit"}, nil
	}
	var tried []string
	try := func(candidate, install string) (Located, bool) {
		tried = append(tried, candidate)
		if isProgram(candidate) {
			return Located{Program: candidate, Install: install}, true
		}
		return Located{}, false
	}
	if project != "" {
		if found, ok := try(filepath.Join(project, ".factory", "bin", ProgramName()), "project"); ok {
			return found, nil
		}
	}
	if executable != "" {
		if resolved, err := filepath.EvalSymlinks(executable); err == nil {
			executable = resolved
		}
		dir := filepath.Dir(executable)
		if found, ok := try(filepath.Join(dir, ProgramName()), "beside"); ok {
			return found, nil
		}
		for level := 0; level <= 8; level++ {
			if found, ok := try(filepath.Join(dir, "apps", "mach", "bin", ProgramName()), "checkout"); ok {
				return found, nil
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return Located{}, fmt.Errorf("MACH's program was not found; looked in:\n  %s", strings.Join(tried, "\n  "))
}

// isProgram: a regular file (through links) that this user may run.
func isProgram(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	return runtime.GOOS == "windows" || info.Mode().Perm()&0o111 != 0
}
