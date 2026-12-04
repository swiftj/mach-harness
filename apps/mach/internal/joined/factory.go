package joined

import (
	"mach/internal/cli"
	"mach/internal/factory/belt"
	"mach/internal/factory/decide"
	"mach/internal/factory/decide/notify"
	"mach/internal/factory/doctor"
	"mach/internal/factory/intake"
	"mach/internal/factory/intake/baseline"
	"mach/internal/factory/supervise"
	"mach/internal/issues"
)

// The Factory (skills/run/scripts in 0.38.1) is five parts written apart: the belt (next, status, lanes, review
// seats, adr, policy), intake (pull, product, schedule, current, adr baseline), the supervisor (factory, stop, pause,
// resume, requests), decide (decide, explain, park, unpark, notify, report) and the doctor (doctor, release, app,
// floor). Each declares what it needs of the others in its needs.go; this file and the factory_*.go beside it fill
// those needs from the real parts, and nothing else does.

// Options is what the Factory is joined with: the program's own version and path, and the tree it runs in (for
// decide do, which carries out each option through the station's own command).
type Options struct {
	Version string
	// Self is the path of this mach program (os.Executable, taken when the tree is built); "" for "mach".
	Self string
	// Tree is the whole command tree, asked at each run (it is made after the Factory's commands are).
	Tree func() *cli.Command
	// System is the machine the supervisor starts, finds and stops programs on; the zero System is this computer.
	System *supervise.System
	// Notify is the machine decide's notifications are sent from (banners, posts); nil for this computer. A test gives
	// its own, so that no banner or message leaves it.
	Notify *notify.Machine
}

// Factory is the five parts joined: one value per part, each holding its needs filled from the others.
type Factory struct {
	opts    Options
	tickets *issues.Station

	Belt      *belt.Belt
	Intake    *intake.Needs
	Baseline  *baseline.Needs
	Supervise supervise.Needs
	System    supervise.System
	Decide    decide.Needs
	Doctor    doctor.Needs
}

// JoinFactory joins the Factory's parts to each other, to the stations and to the ticket station tickets.
func JoinFactory(tickets *issues.Station, opts Options) *Factory {
	f := &Factory{opts: opts, tickets: tickets}
	f.System = supervise.Machine()
	if opts.System != nil {
		f.System = *opts.System
	}
	// The belt is made first: the others ask it for a ticket's next step. Its needs may call the others lazily, through f.
	f.Belt = belt.New(f.beltNeeds())
	f.Intake = f.intakeNeeds()
	f.Baseline = f.baselineNeeds()
	f.Supervise = f.superviseNeeds()
	f.Decide = f.decideNeeds()
	f.Doctor = f.doctorNeeds()
	return f
}

// line is the project's intake line, as the call sees it (0.38.1 run.py factory(project)).
func (f *Factory) line(c *cli.Call) (*intake.Line, error) { return intake.New(c, f.Intake) }

// supervisor is the Factory supervisor of the call's project (0.38.1 supervisor.Supervisor), joined.
func (f *Factory) supervisor(c *cli.Call) (*supervise.Factory, error) {
	return supervise.Open(c, f.Supervise, f.System)
}

// Commands is every command of the Factory, as a person or the run skill types it after `mach`.
func (f *Factory) Commands() []*cli.Command {
	var out []*cli.Command
	out = append(out, f.Belt.Commands()...)
	out = append(out, intake.Commands(f.Intake)...)
	out = append(out, baseline.Commands(f.Baseline)...)
	out = append(out, supervise.Commands(f.Supervise, f.System)...)
	out = append(out, decide.Commands(f.Decide)...)
	out = append(out, doctor.Commands(f.Doctor)...)
	return out
}
