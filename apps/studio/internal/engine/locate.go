package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ProjectMach is where MACH's program is in a project where MACH is installed.
var ProjectMach = filepath.Join(".factory", "bin", "mach")

// Located says where MACH's program was found and how.
type Located struct {
	Mach    string `json:"-"`
	Install string `json:"install"` // explicit (--mach) or project (.factory/bin/mach)
}

// LocateMach resolves MACH's program once, at start-up: the path given with --mach (as `mach app
// studio` starts the host, with the program it runs as), else <project>/.factory/bin/mach. It is
// made absolute but not resolved through symbolic links. It must be a file this host can run.
func LocateMach(explicit, project string) (Located, error) {
	located := Located{Mach: filepath.Join(project, ProjectMach), Install: "project"}
	if explicit != "" {
		abs, err := filepath.Abs(explicit)
		if err != nil {
			return Located{}, err
		}
		located = Located{Mach: abs, Install: "explicit"}
	}
	info, err := os.Stat(located.Mach)
	switch {
	case err != nil && explicit != "":
		return Located{}, fmt.Errorf("MACH's program %s does not exist", located.Mach)
	case err != nil:
		return Located{}, fmt.Errorf("could not find MACH's program at %s; install MACH in this project, or pass --mach <path to mach>", located.Mach)
	case !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0:
		return Located{}, fmt.Errorf("MACH's program %s is not a program this computer can run", located.Mach)
	}
	return located, nil
}

// FindProject mirrors the engine's own rule for the project root (cell.find_project): inside a
// cell, the folder that holds the cells; otherwise the nearest folder with the project's tool
// folder, else the nearest with Git, else start.
func FindProject(start string) (string, error) {
	abs, err := filepath.Abs(start)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	parts := strings.Split(filepath.ToSlash(abs), "/")
	for i := len(parts) - 2; i > 0; i-- {
		if parts[i] == "worktrees" && parts[i-1] == ".factory" {
			return filepath.FromSlash(strings.Join(parts[:i-1], "/")), nil
		}
	}
	for _, marker := range []string{".factory", ".git"} {
		for dir := abs; ; dir = filepath.Dir(dir) {
			info, err := os.Stat(filepath.Join(dir, marker))
			if err == nil && (marker == ".git" || info.IsDir()) {
				return dir, nil
			}
			if filepath.Dir(dir) == dir {
				break
			}
		}
	}
	return abs, nil
}
