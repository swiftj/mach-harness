package build

// build.py's lanes, lanes-open and hand-back commands.

// CmdLanes is cmd_lanes. Not ported yet: it refuses with not-ported.
func CmdLanes(cell *Cell, args *Args) (int, error) { return 0, notPorted("lanes") }

// CmdLanesOpen is cmd_lanes_open. Not ported yet: it refuses with not-ported.
func CmdLanesOpen(cell *Cell, args *Args) (int, error) { return 0, notPorted("lanes-open") }

// CmdHandBack is cmd_hand_back. Not ported yet: it refuses with not-ported.
func CmdHandBack(cell *Cell, args *Args) (int, error) { return 0, notPorted("hand-back") }
