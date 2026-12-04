package build

// build.py's revise, carry-on and status.

// CmdRevise is cmd_revise. Not ported yet: it refuses with not-ported.
func CmdRevise(cell *Cell, args *Args) (int, error) { return 0, notPorted("revise") }

// CmdCarryOn is cmd_carry_on. Not ported yet: it refuses with not-ported.
func CmdCarryOn(cell *Cell, args *Args) (int, error) { return 0, notPorted("carry-on") }

// CmdStatus is cmd_status. Not ported yet: it refuses with not-ported.
func CmdStatus(cell *Cell, args *Args) (int, error) { return 0, notPorted("status") }
