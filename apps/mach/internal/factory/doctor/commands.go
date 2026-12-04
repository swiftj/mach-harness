package doctor

import (
	"flag"
	"strings"

	"mach/internal/cli"
	"mach/internal/factory/doctor/apps"
	"mach/internal/factory/doctor/qualify"
)

type doctorFlags struct {
	fix, models, noModels, quick *bool
}

// Commands are this area's verbs: `mach doctor`, `mach help`, `mach release ...` (qualify), and `mach app ...` and
// `mach floor ...` (apps).
func Commands(n Needs) []*cli.Command {
	cmds := []*cli.Command{
		{Name: "doctor", NoProject: true,
			Summary: "check this machine and the project, with what to do about each problem; --fix makes missing MACH folders",
			Flags: func(fs *flag.FlagSet) any {
				return &doctorFlags{
					fix:      fs.Bool("fix", false, "create the installer's standard folders that are missing; nothing else"),
					models:   fs.Bool("models", false, "ask each model one short question now, to see which this account can use"),
					noModels: fs.Bool("no-models", false, "ask no model, even when it has not been checked on this machine yet"),
					quick:    fs.Bool("quick", false, "leave out the network, the models, the throwaway checkout and the browser"),
				}
			},
			Run: func(c *cli.Call) (any, error) {
				f := c.Flags.(*doctorFlags)
				if len(c.Args) > 0 {
					return nil, cli.Usagef("doctor takes no arguments; it checks the project it is run in (--project names another)")
				}
				if *f.models && *f.noModels {
					return nil, cli.Usagef("give --models or --no-models, not both")
				}
				opts := Options{Fix: *f.fix, Quick: *f.quick}
				switch {
				case *f.models:
					opts.Models = "ask"
				case *f.noModels:
					opts.Models = "skip"
				}
				return Diagnose(c, inputOf(c), n, opts), nil
			}},
		{Name: "help", Args: "[<word>]", NoProject: true,
			Summary: "what a person can type after /mach, grouped by what it is for; reads nothing",
			Run: func(c *cli.Call) (any, error) {
				return NewHelp(strings.Join(c.Args, " ")), nil
			}},
	}
	cmds = append(cmds, qualify.Commands(n.Qualify)...)
	return append(cmds, apps.Commands(n.Apps)...)
}

// inputOf is a command's call as the doctor's input. Outside any project the doctor checks the folder it was run
// from: it is how a project without MACH is set right.
func inputOf(c *cli.Call) Input {
	project := c.Project
	if project == "" {
		project = c.Dir
	}
	return Input{Project: project, Env: c.Env, Environ: c.Environ, Now: c.Now}
}
