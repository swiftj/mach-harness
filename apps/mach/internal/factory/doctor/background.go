package doctor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Readiness is whether a background Factory execution can start on this machine, and when not, why, in one sentence
// a person reads as it is.
type Readiness struct {
	CanRun bool   `json:"can_run"`
	Code   string `json:"code,omitzero"`
	Why    string `json:"why,omitzero"`
	// SeenIn is where the reason was found: "managed-settings", the executor's record ("execution" or "check"), or
	// "this-machine" for what the doctor found itself.
	SeenIn string `json:"seen_in,omitzero"`
}

// The codes Background answers with.
const (
	PluginDirRefused = "plugin-dir-refused" // the organization's managed settings switch off --plugin-dir
	NoClaude         = "no-claude"          // the claude program is not on PATH
	NoMach           = "no-mach"            // .factory/bin/mach is not there, or does not answer
)

// Background is the checks pull makes before it hands a batch to the Factory: can an execution start here at all? It
// never starts Claude Code and never asks a model; what the executor learnt from a real start is read from its record.
// In order: the organization's managed settings (every execution loads MACH with --plugin-dir), the executor's record
// that no execution can start here, Claude Code's program on PATH, and MACH's own program, which every execution
// runs. When it says no, pull runs the batch in the conversation and says Why; nothing else is needed.
//
// A need nobody supplied refuses under not-joined: pull must never say work has started in the background on a
// guess.
func Background(ctx context.Context, in Input, n Needs) (Readiness, error) {
	s := &session{project: in.Project, env: in.Env, environ: in.Environ, now: in.Now, needs: n}
	if s.env == nil {
		s.env = func(string) string { return "" }
	}
	if s.now == nil {
		s.now = time.Now
	}
	if n.Sideload == nil {
		return Readiness{}, notJoined("Reading the organization's managed settings")
	}
	if n.CannotStart == nil {
		return Readiness{}, notJoined("The executor's record of executions that cannot start")
	}
	if path, _ := n.Sideload(s.env); path != "" {
		return Readiness{Code: PluginDirRefused, SeenIn: "managed-settings", Why: fmt.Sprintf("Your organization's managed settings switch off "+
			"--plugin-dir (%s in %s), which the Factory uses to load MACH into each execution, so no execution can start here.", sideloadKey, path)}, nil
	}
	if found := n.CannotStart(in.Project, s.env, s.now()); found != nil && found.Why != "" {
		return Readiness{Code: found.Code, SeenIn: found.SeenIn, Why: found.Why}, nil
	}
	if s.which("claude") == "" {
		return Readiness{Code: NoClaude, SeenIn: "this-machine", Why: "The 'claude' program is not on PATH here, so the Factory cannot start " +
			"an execution; install Claude Code's command-line program for work to run in the background."}, nil
	}
	path := filepath.Join(in.Project, filepath.FromSlash(machPath))
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return Readiness{Code: NoMach, SeenIn: "this-machine", Why: machPath + " is not there, so an execution could not run MACH; " +
			"run install.sh in this project again to put it back."}, nil
	}
	if _, problem := s.machVersion(ctx, path); problem != "" {
		return Readiness{Code: NoMach, SeenIn: "this-machine", Why: fmt.Sprintf("%s %s, so an execution could not run MACH; run install.sh "+
			"in this project again for a fresh copy.", machPath, problem)}, nil
	}
	return Readiness{CanRun: true}, nil
}
