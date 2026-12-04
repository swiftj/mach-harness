package executor

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"mach/internal/store"
)

// InstallError is MACH not installed in the project as an unattended run needs it; nothing is started.
type InstallError struct{ Message string }

func (e *InstallError) Error() string { return e.Message }

func installErr(format string, args ...any) error { return &InstallError{fmt.Sprintf(format, args...)} }

// oldPluginFolder is where MACH before 0.50.0 wrote a plugin generated from the project's .claude for each run.
const oldPluginFolder = "claude-plugin"

// Boundary is where the run loads MACH from, and the workflow's name there.
type Boundary struct {
	Kind      string   `json:"kind"` // "project": the project's own .claude folder
	PluginDir string   `json:"plugin_dir"`
	Workflow  string   `json:"workflow"`
	AddDirs   []string `json:"add_dirs"`
	Denied    []string `json:"denied"`
}

// Load is where a run loads MACH from: the project's own .claude folder, as mach install put MACH there (the skills
// mach and mach-<station>, the agents mach-<role>, the workflow mach-belt), named as they are installed. Restricted
// mode does not read the project's .claude by itself, so the folder is given to Claude Code with --plugin-dir. The
// plugin earlier versions generated under .factory/local is removed: nothing reads it any more.
func Load(project string) (Boundary, error) {
	dir := filepath.Join(project, ".claude")
	if !regular(filepath.Join(dir, "skills", "mach", "SKILL.md")) {
		return Boundary{}, installErr("MACH's run skill is not installed in this project's .claude/skills.")
	}
	if !regular(filepath.Join(dir, "workflows", "mach-belt.js")) {
		return Boundary{}, installErr("The MACH belt workflow is not installed in this project's .claude/workflows.")
	}
	if old := store.In(project).Local(oldPluginFolder); !isLink(old) {
		_ = os.RemoveAll(old)
	}
	return Boundary{Kind: "project", PluginDir: dir, Workflow: Workflow, AddDirs: []string{}, Denied: Protected(project, dir)}, nil
}

func regular(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

func isLink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

// stampZ is a time as the Factory's machine-local records hold it ("2026-12-04T09:15:02Z", as 0.38.1 wrote them).
func stampZ(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }
