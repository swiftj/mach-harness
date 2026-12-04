package build

import "mach/station/internal/pyjson"

// build.py's "the setup command": setup runs, the baseline, test files of one task.

// EnsureSetup is ensure_setup(cell, save=True, force=False, at_start=False): the setup command when it is due in this
// checkout; what ran, or nil when nothing needed to. A failure refuses with setup-failed.
func EnsureSetup(cell *Cell, save, force, atStart bool) (*pyjson.Map, error) {
	return nil, notPorted("ensure_setup")
}
