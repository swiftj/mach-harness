package build

// build.py's start: no_test_command_at_start ... cmd_start.

// CmdStart is cmd_start. Not ported yet: it refuses with not-ported.
func CmdStart(cell *Cell, args *Args) (int, error) { return 0, notPorted("start") }
