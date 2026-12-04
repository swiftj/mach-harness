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
	flags               func(fs *flag.FlagSet) any
	run                 func(c *cli.Call) (any, error)
}

type withHolder struct {
	holder *string
	inner  any
}

// command makes a *cli.Command of a verb. Every intent command takes --holder (the holder its step was claimed for);
// a holder a person's take-over displaced is refused before anything is done, and a command that changes a ticket
// says once what was committed outside the stations since the take-over.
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
			id := ""
			if v.ticket {
				if len(c.Args) == 0 {
					return nil, cli.Usagef("name the ticket: mach intent %s %s", v.name, v.args)
				}
				id = c.Args[0]
			}
			var t *Ticket
			if id != "" {
				var err error
				if t, err = At(c.Project, id, EnvOf(c)); err != nil {
					return nil, err
				}
				if cfg, err := t.Config(); err == nil {
					if stop := t.StationStop(*w.holder, v.changes, ClaimMinutes(cfg)); stop != "" {
						return nil, refusal.New("taken-over", stop)
					}
				}
			}
			around := t != nil && !v.quiet
			watched := ""
			if around && t.Started() {
				watched = t.Watch(c)
			}
			var value any
			var err error
			if around && s.n.Settle != nil {
				value, err = s.around(c, t, func() (any, error) { return v.run(c) })
			} else {
				value, err = v.run(c)
			}
			if around {
				t.AfterStation(c)
			}
			if r, ok := refusal.As(err); ok && v.gate != "" && t != nil {
				code := r.Code
				t.Log().Gate(v.station, v.gate, "refuse", &code, false, nil)
			}
			if watched != "" {
				if a, ok := value.(*Answer); ok {
					a.Fields["warnings"] = append(anyList(a.Fields["warnings"]), watched)
				} else {
					c.Out.Note("warning: %s", watched)
				}
			}
			return value, err
		}}
}

// around runs one command on a ticket with its clone kept in line (0.38.1 workspace.around): before it the project and
// the clone take each other's refs, and a working copy that is gone is made again; after it the project takes what it
// committed. A failed sync before stops the command, one after a command that went through fails it, both under
// workspace.SyncFailed; one after a command that itself failed is said as a warning. The ticket's record is read again
// after the command, so a ticket the command opened is settled too.
func (s *station) around(c *cli.Call, t *Ticket, run func() (any, error)) (any, error) {
	if err := s.n.Settle(c, t.Project, t.workspaceTicket(), true, true, c.Now()); err != nil {
		return nil, syncRefusal(err)
	}
	value, err := run()
	if after := s.n.Settle(c, t.Project, t.workspaceTicket(), false, false, c.Now()); after != nil {
		if err == nil {
			return value, syncRefusal(after)
		}
		c.Out.Note("warning: %s", after.Error())
	}
	return value, err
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

func anyList(v any) []any {
	if list, ok := v.([]any); ok {
		return list
	}
	return nil
}

func (s *station) commands() []*cli.Command {
	verbs := []verb{
		s.open(), s.widen(), s.nextID(), s.validate(), s.principles(), s.shipped(), s.policies(), s.policyAccept(),
		s.finalize(), s.replan(), s.checkPlan(), s.claim(), s.adrs(), s.adrDraft(), s.adrConflict(), s.specQuestion(),
		s.specAnswer(), s.specQuestionAsk(), s.amendOpen(), s.specAmend(), s.amendUndo(), s.dependencyWaive(),
		s.adrException(), s.adrAccept(), s.park(), s.unpark(), s.status(), s.ticketNew(), s.ticketNote(),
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
