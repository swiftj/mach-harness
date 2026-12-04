package work

import (
	"path/filepath"

	"mach/internal/proc"
	"mach/internal/store"
)

// Names are MACH's skills, agents and workflow as whoever asks can reach them. A supervised execution loads MACH as a
// plugin generated from the project's .claude (the executor's plugin.go), so inside one they carry the plugin's names:
// /mach:run, /mach:merge, mach:builder, mach:belt. Anywhere else (a person's conversation, the belt workflow a person
// started) they are the project install's: /mach, /mach-merge, mach-builder, mach-belt. 0.38.1 told the two apart by
// where run.py ran from (run.py PROJECT_INSTALL); the program is the same file in both, so it reads the environment.
type Names struct{ Execution bool }

// NamesFor is the names for a command run with this environment.
func NamesFor(getenv func(string) string) Names {
	return Names{Execution: getenv != nil && getenv(ExecutionEnv) != ""}
}

// Skill is how a station's skill is invoked: run is the Factory's own (/mach, /mach:run).
func (n Names) Skill(name string) string {
	switch {
	case n.Execution:
		return "/mach:" + name
	case name == "run":
		return "/mach"
	}
	return "/mach-" + name
}

// Agent is a MACH agent's type: builder, verifier, reviewer, contract-engineer.
func (n Names) Agent(role string) string {
	if n.Execution {
		return "mach:" + role
	}
	return "mach-" + role
}

// Workflow is the belt workflow's name.
func (n Names) Workflow() string { return n.Agent("belt") }

// MachCommand is the program as a worker runs it: the project's .factory/bin/mach by its absolute path, quoted as a
// shell is given it (proc.Quote). An unattended run is allowed exactly the commands that start with it (the executor's
// MachRule), so a bare "mach" would be refused there.
func MachCommand(project string) string {
	return proc.Quote(filepath.Join(store.In(project).Bin(), "mach"))
}
