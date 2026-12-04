package build

// build.py's set-commands, up to "lanes (M22)".

// CmdSetCommands is cmd_set_commands. Not ported yet: it refuses with not-ported.
func CmdSetCommands(cell *Cell, args *Args) (int, error) { return 0, notPorted("set-commands") }

// CmdSetCommandsWithSetup is cmd_set_commands_with_setup. Not ported yet: it refuses with not-ported.
func CmdSetCommandsWithSetup(cell *Cell, args *Args) (int, error) {
	return 0, notPorted("set-commands")
}
