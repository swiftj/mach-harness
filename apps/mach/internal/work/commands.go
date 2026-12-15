package work

import (
	"errors"
	"flag"
	"slices"

	"mach/internal/cli"
	"mach/internal/refusal"
	"mach/internal/workspace"
)

// station is the intent station: its commands, with what it needs from the packages beside it.
type station struct{ n Needs }

// Commands is the intent station's commands, `mach intent <verb>`, joined to the packages they need.
func Commands(n Needs) []*cli.Command {
	s := &station{n: n}
	return []*cli.Command{{Name: "intent", Summary: "a ticket's own record: grooming, the spec, the plan, a person's decisions", Sub: s.commands()}}
}

// verb is one intent command: what it is called, whether it changes the ticket (a holder a take-over displaced is then
// refused), its gate for the lifecycle log when it refuses, and what it does.
type verb struct {
	name, summary, args string
	changes             bool   // a holderless call is refused while a take-over stands
	quiet               bool   // reads and writes cell.json alone: the working copy is not synced or looked at (park, unpark)
	station, gate       string // the lifecycle station and gate a refusal is recorded under; "" for none
	ticket              bool   // its first argument is a ticket
	mayTicket           bool   // its first argument, when given, is a ticket: a holder a take-over displaced is refused (status)
	flags               func(fs *flag.FlagSet) any
	run                 func(c *cli.Call) (any, error)
}

type withHolder struct {
	holder *string
	inner  any
}

// command makes a *cli.Command of a verb. Every intent command takes --holder (the holder its step was claimed for);
// one on a ticket runs through Ticket.RunStation.
func (s *station) command(v verb) *cli.Command {
	return &cli.Command{Name: v.name, Summary: v.summary, Args: v.args,
		Flags: func(fs *flag.FlagSet) any {
			w := &withHolder{holder: fs.String("holder", "", "the holder this step was claimed for")}
			if v.flags != nil {
				w.inner = v.flags(fs)
			}
			return w
		},
		Run: func(c *cli.Call) (any, error) {
			w := c.Flags.(*withHolder)
			if f, ok := w.inner.(flags); ok {
				f["holder"] = w.holder // claim keeps it; every other command only checks it
			}
			c.Flags = w.inner
			if v.mayTicket && len(c.Args) > 0 && *w.holder != "" {
				// 0.38.1: cell.py status with a holder a take-over displaced is refused like every other station call.
				if t, err := FindIn(c.Project, c.Args[0], EnvOf(c)); err == nil {
					return t.RunStation(c, StationCall{Holder: *w.holder, Station: v.station, Quiet: true}, func() (any, error) { return v.run(c) })
				}
			}
			id := ""
			if v.ticket {
				if len(c.Args) == 0 {
					return nil, cli.Usagef("name the ticket: mach intent %s %s", v.name, v.args)
				}
				id = c.Args[0]
			}
			if id == "" {
				return v.run(c)
			}
			t, err := At(c.Project, id, EnvOf(c))
			if err != nil {
				return nil, err
			}
			return t.RunStation(c, StationCall{Holder: *w.holder, Changes: v.changes, Station: v.station, Gate: v.gate, Settle: s.n.Settle,
				Quiet: v.quiet, WatchInAnswer: true}, func() (any, error) { return v.run(c) })
		}}
}

// workspaceTicket is what the workspace package needs of this ticket, from its record; a ticket with no readable
// record has no working copy to keep in line.
func (t *Ticket) workspaceTicket() workspace.Ticket {
	cell, err := t.Cell()
	if err != nil {
		return workspace.Ticket{}
	}
	return workspace.Ticket{ID: t.ID, Branch: Val(cell.Branch), Checkout: workspace.CheckoutOf(cell.Isolation, cell.Checkout), Merged: cell.Stage == Merged,
		Recheckout: func(checkout string) error {
			_, err := t.Update(func(fresh *Cell) error { fresh.Checkout = checkout; return nil })
			return err
		}}
}

func syncRefusal(err error) error {
	var e *workspace.Error
	if errors.As(err, &e) {
		return refusal.New(workspace.SyncFailed, e.Message)
	}
	return err
}

func (s *station) commands() []*cli.Command {
	verbs := []verb{
		s.open(), s.widen(), s.nextID(), s.validate(), s.principles(), s.shipped(), s.policies(), s.policyAccept(),
		s.finalize(), s.replan(), s.checkPlan(), s.claim(), s.adrs(), s.adrDraft(), s.adrConflict(), s.specQuestion(),
		s.specAnswer(), s.specQuestionAsk(), s.amendOpen(), s.specAmend(), s.amendUndo(), s.dependencyWaive(), s.sizeAccept(),
		s.adrException(), s.adrAccept(), s.park(), s.unpark(), s.riskSet(), s.status(), s.ticketNew(), s.ticketNote(), s.planBrief(), s.planSkeleton(), s.planScouts(), s.planMerge(),
	}
	var out []*cli.Command
	for _, v := range verbs {
		out = append(out, s.command(v))
	}
	slices.SortFunc(out, func(a, b *cli.Command) int {
		if a.Name < b.Name {
			return -1
		}
		return 1
	})
	return out
}

// strFlag and the like declare a flag and return where it is kept.
type flags map[string]any

func (f flags) str(name string) string {
	if p, ok := f[name].(*string); ok {
		return *p
	}
	return ""
}

func (f flags) bool(name string) bool {
	if p, ok := f[name].(*bool); ok {
		return *p
	}
	return false
}

func (f flags) list(name string) []string {
	if p, ok := f[name].(*cli.List); ok {
		return *p
	}
	return nil
}

func (f flags) int(name string) int {
	if p, ok := f[name].(*int); ok {
		return *p
	}
	return 0
}

// flagSet declares flags from a list: "name" a string, "name!" a switch, "name*" a repeatable string.
func flagSet(spec ...string) func(fs *flag.FlagSet) any {
	return func(fs *flag.FlagSet) any {
		f := flags{}
		for i := 0; i+1 < len(spec); i += 2 {
			name, usage := spec[i], spec[i+1]
			switch name[len(name)-1] {
			case '!':
				f[name[:len(name)-1]] = fs.Bool(name[:len(name)-1], false, usage)
			case '#':
				f[name[:len(name)-1]] = fs.Int(name[:len(name)-1], 0, usage)
			case '*':
				l := &cli.List{}
				fs.Var(l, name[:len(name)-1], usage)
				f[name[:len(name)-1]] = l
			default:
				f[name] = fs.String(name, "", usage)
			}
		}
		return f
	}
}

func fl(c *cli.Call) flags {
	if f, ok := c.Flags.(flags); ok {
		return f
	}
	return flags{}
}

// required refuses a command line that leaves out a flag it needs.
func required(c *cli.Call, names ...string) error {
	f := fl(c)
	for _, name := range names {
		if f.str(name) == "" && len(f.list(name)) == 0 {
			return cli.Usagef("--%s is required", name)
		}
	}
	return nil
}

func viaFlags(spec ...string) func(fs *flag.FlagSet) any {
	return flagSet(append(spec, "via", "where the person decided: terminal (in conversation, the default) or floor (the Factory Floor)")...)
}

func stageRefusal(id string, stage Stage, when string) error {
	return refusal.Newf("wrong-stage", "%s; %s is '%s'.", when, id, stage)
}
