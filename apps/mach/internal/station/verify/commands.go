package verify

import (
	"errors"
	"flag"
	"os"

	"mach/internal/cli"
	"mach/internal/refusal"
	"mach/internal/work"
	"mach/internal/workspace"
)

// fields is an answer's fields for a program; work.Answer says them to a person.
type fields = map[string]any

func answer(f fields, say ...string) *work.Answer { return &work.Answer{Fields: f, Say: say} }

// refused is the refusal of a gate; code "refused" where 0.38.1 named no reason.
func refused(code, format string, args ...any) error { return refusal.Newf(code, format, args...) }

type station struct{ n *Needs }

// Commands is the verify station's commands, `mach verify <verb>`.
func Commands(n Needs) []*cli.Command {
	s := &station{n: &n}
	return []*cli.Command{{Name: "verify", Summary: "independent evidence that a built ticket does what its spec says, and the verdict", Sub: s.commands()}}
}

// verb is one verify command.
type verb struct {
	name, summary, args string
	reads               bool // changes nothing: a holderless call is never refused while a take-over stands
	flags               func(fs *flag.FlagSet) any
	run                 func(v *vt, f any) (any, error)
}

type holderFlags struct {
	holder *string
	inner  any
}

func (s *station) commands() []*cli.Command {
	verbs := []verb{s.start(), s.capture(), s.record(), s.saveRun(), s.kit(), s.cannotDrive(), s.finish(), s.again(), s.afterRelease(),
		s.status(), s.browserCheck(), s.compare()}
	var out []*cli.Command
	for _, v := range verbs {
		out = append(out, s.command(v))
	}
	return out
}

// command makes a *cli.Command of a verb. Every verify command takes --holder (the holder its step was claimed for): a
// holder a person's take-over displaced is refused before anything is done. Around the command a ticket whose checkout
// is a clone is kept in line with the project, and after a take-over the commits made outside the stations are said
// once. A refusal is recorded on the lifecycle log as the gate verify.<verb>, except for status.
func (s *station) command(vb verb) *cli.Command {
	return &cli.Command{Name: vb.name, Summary: vb.summary, Args: vb.args,
		Flags: func(fs *flag.FlagSet) any {
			h := &holderFlags{holder: fs.String("holder", "", "the holder this step was claimed for")}
			if vb.flags != nil {
				h.inner = vb.flags(fs)
			}
			return h
		},
		Run: func(c *cli.Call) (any, error) {
			h := c.Flags.(*holderFlags)
			if len(c.Args) == 0 {
				return nil, cli.Usagef("name the ticket: mach verify %s %s", vb.name, vb.args)
			}
			id := c.Args[0]
			t, err := work.At(c.Project, id, work.EnvOf(c))
			if err != nil {
				return nil, err
			}
			if cfg, err := t.Config(); err == nil {
				if stop := t.StationStop(*h.holder, !vb.reads, work.ClaimMinutes(cfg)); stop != "" {
					return nil, s.gate(t, vb, c, refusal.New("taken-over", stop))
				}
			}
			watched := ""
			if t.Started() {
				watched = t.Watch(c)
			}
			value, err := s.around(c, t, func() (any, error) {
				v, err := open(c, s.n, id)
				if err != nil {
					return nil, err
				}
				return vb.run(v, h.inner)
			})
			if t.Started() {
				t.AfterStation(c)
			}
			if watched != "" {
				if a, ok := value.(*work.Answer); ok {
					a.Fields["warnings"] = []string{watched}
				} else {
					c.Out.Note("warning: %s", watched)
				}
			}
			return value, s.gate(t, vb, c, err)
		}}
}

// gate records a refusal on the ticket's lifecycle log (0.38.1 verify.main), and returns err.
func (s *station) gate(t *work.Ticket, vb verb, c *cli.Call, err error) error {
	r, ok := refusal.As(err)
	if !ok || vb.name == "status" || !t.Started() {
		return err
	}
	code := r.Code
	var item any
	if vb.name == "record" && len(c.Args) > 1 {
		item = c.Args[1]
	}
	t.Log().Gate("verify", "verify."+vb.name, "refuse", &code, false, map[string]any{"item": item})
	return err
}

// around keeps a ticket's clone in line with the project around one command (0.38.1 workspace.around).
func (s *station) around(c *cli.Call, t *work.Ticket, run func() (any, error)) (any, error) {
	cell, err := t.Cell()
	if err != nil {
		return run()
	}
	wt := workspace.Ticket{ID: t.ID, Branch: work.Val(cell.Branch), Checkout: workspace.CheckoutOf(cell.Isolation, cell.Checkout),
		Merged: cell.Stage == work.Merged, Recheckout: func(checkout string) error {
			_, err := t.Update(func(fresh *work.Cell) error { fresh.Checkout = checkout; return nil })
			return err
		}}
	if err := workspace.Settle(c, t.Project, wt, true, true, c.Now()); err != nil {
		return nil, syncRefusal(err)
	}
	value, err := run()
	if after := workspace.Settle(c, t.Project, wt, false, false, c.Now()); after != nil {
		if err == nil {
			return value, syncRefusal(after)
		}
		c.Out.Note("warning: %s", after.Error())
	}
	return value, err
}

func syncRefusal(err error) error {
	var e *workspace.Error
	if errors.As(err, &e) {
		return refusal.New(workspace.SyncFailed, e.Message)
	}
	return err
}

func readFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	return string(data), err
}

// flag helpers: each verb's flags are a small struct of pointers.
func list(fs *flag.FlagSet, name, usage string) *cli.List {
	l := &cli.List{}
	fs.Var(l, name, usage)
	return l
}
