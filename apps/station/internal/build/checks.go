package build

// build.py's "lint and format checks": lint, format, remove.

// CmdLint is cmd_lint. Not ported yet: it refuses with not-ported.
func CmdLint(cell *Cell, args *Args) (int, error) { return 0, notPorted("lint") }

// CmdFormat is cmd_format. Not ported yet: it refuses with not-ported.
func CmdFormat(cell *Cell, args *Args) (int, error) { return 0, notPorted("format") }

// CmdRemove is cmd_remove. Not ported yet: it refuses with not-ported.
func CmdRemove(cell *Cell, args *Args) (int, error) { return 0, notPorted("remove") }
