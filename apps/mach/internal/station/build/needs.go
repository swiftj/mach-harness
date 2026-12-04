package build

// Needs is what the build station needs from areas of MACH that are not part of this program yet. Every module 0.38.1's
// build.py loaded beside it (claim, rounds, adr, audit_state, scan, workspace, command_env, dependencies, lanes.py,
// landing.py) has a Go package this one calls directly, so nothing is needed today; the struct stays so the program's
// join (internal/joined) has one place to give the station a need when one appears. A need left nil refuses under
// work.NotJoined, naming the area.
type Needs struct{}
