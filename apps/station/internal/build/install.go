package build

// build.py's "dependencies the plan adds": install.

// CmdInstall is cmd_install. Not ported yet: it refuses with not-ported.
func CmdInstall(cell *Cell, args *Args) (int, error) { return 0, notPorted("install") }
