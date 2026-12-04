package build

// Commands is the command table: each sub-command's name and the Go function of its build.py cmd_* (the parser's
// set_defaults(func=...)). Each function lives in the file of the part of build.py it comes from.
var Commands = map[string]Handler{
	"start": CmdStart, "red": CmdRed, "green": CmdGreen, "done": CmdDone, "try": CmdTry, "add-task": CmdAddTask,
	"edit-task": CmdEditTask, "revise": CmdRevise, "carry-on": CmdCarryOn, "next": CmdNext, "finish": CmdFinish,
	"status": CmdStatus, "lanes": CmdLanes, "join": CmdJoin, "update": CmdUpdate, "resolve-main": CmdResolveMain,
	"set-commands": CmdSetCommandsWithSetup, "lint": CmdLint, "format": CmdFormat, "remove": CmdRemove,
	"install": CmdInstall, "hand-back": CmdHandBack, "lanes-open": CmdLanesOpen,
}

// cmd_set_commands is reached only through cmd_set_commands_with_setup.
var _ Handler = CmdSetCommands
