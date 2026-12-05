package work

import (
	"crypto/sha256"
	"encoding/hex"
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
func MachCommand(project string) string { return proc.Quote(MachProgram(project)) }

// MachProgram is the project's .factory/bin/mach by its absolute path, unquoted.
func MachProgram(project string) string { return filepath.Join(store.In(project).Bin(), "mach") }

// Place is what a belt run starts with, so that it looks for nothing: the project's folder, MACH's program and the
// holder the run works under. `where` answers these, `pull` and `schedule` put them in workflow_args, and the
// Factory's executor puts them in the workflow arguments of every execution it starts. 0.38.1: run.py belt_place.
type Place struct {
	Project string `json:"project"`
	Mach    string `json:"mach"`
	Holder  string `json:"holder"`
}

// Args is the place as workflow_args carries it.
func (p Place) Args() map[string]any {
	return map[string]any{"project": p.Project, "mach": p.Mach, "holder": p.Holder}
}

// ExecutionHolder is the holder token of a supervised execution: one per execution, worked out from its ID, so the
// supervisor's next execution of the same ticket can tell its predecessor's claims and lanes from anyone else's. A holder
// is a coordination token, not a secret.
func ExecutionHolder(executionID string) string {
	sum := sha256.Sum256([]byte("mach execution holder " + executionID))
	return hex.EncodeToString(sum[:])[:32]
}
