package verify

import (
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
	return append(out, s.doCommand())
}

// command makes a *cli.Command of a verb. Every verify command takes --holder (the holder its step was claimed for) and
// runs through work's station call (0.38.1 verify.main and guarded): a holder a person's take-over displaced is refused
// before anything is done, a clone is kept in line with the project, the commits made outside the stations since a
// take-over are said once in the answer, and a refusal is recorded as the gate verify.<verb>, except for status.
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
			call := work.StationCall{Holder: *h.holder, Changes: !vb.reads, Station: "verify", Settle: workspace.Settle, WatchInAnswer: true}
			if vb.name != "status" {
				var item any
				if vb.name == "record" && len(c.Args) > 1 {
					item = c.Args[1]
				}
				call.Gate, call.GateData = "verify."+vb.name, map[string]any{"item": item}
			}
			return t.RunStation(c, call, func() (any, error) {
				v, err := open(c, s.n, id)
				if err != nil {
					return nil, err
				}
				return vb.run(v, h.inner)
			})
		}}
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
