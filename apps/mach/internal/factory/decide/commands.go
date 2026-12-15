package decide

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/factory/decide/explain"
	"mach/internal/factory/decide/notify"
	"mach/internal/factory/decide/report"
	"mach/internal/fault"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/work"
)

// Commands are this area's verbs, as a person or the run skill types them after mach: decide (and decide do), explain,
// park, unpark, notify and report.
func Commands(n Needs) []*cli.Command {
	return []*cli.Command{
		decideCommand(&n), explainCommand(&n), parkCommand(&n), unparkCommand(&n), notifyCommand(&n), reportCommand(&n),
	}
}

// person refuses a person's command inside a supervised Factory execution: nobody is there to decide.
func person(c *cli.Call, what string) error {
	if c.Env != nil && c.Env(work.ExecutionEnv) != "" {
		return refusal.New("unattended", what+" is a person's, and this runs inside a supervised Factory execution, where nobody is here to decide.").
			Then("A person runs it in Claude Code, or decides in the Factory Floor.")
	}
	return nil
}

func (n *Needs) resolve(c *cli.Call, typed string) (string, error) {
	typed = strings.TrimSpace(typed)
	if n.Resolve != nil {
		return n.Resolve(c, typed)
	}
	if err := work.CheckID(typed); err != nil {
		return "", refusal.Newf("ticket-id-invalid", "'%s' is not a usable ticket ID.", cut(typed, 80)).Then(n.runSkill() + " decide lists what waits for a person.")
	}
	return typed, nil
}

type decideFlags struct {
	by, reason, testCmd, answersFile, guidance, via, holder string
	bySet, reasonSet, testCmdSet, guidanceSet, viaSet       bool
	adr, check                                              cli.List
	toFactory                                               bool
	fromPR                                                  optionalValue
}

// optionalValue is a flag that may be given bare (--from-pr) or with a value (--from-pr=<address>).
type optionalValue struct {
	set   bool
	value string
}

func (o *optionalValue) String() string   { return o.value }
func (o *optionalValue) IsBoolFlag() bool { return true }
func (o *optionalValue) Set(v string) error {
	o.set = true
	if v != "true" {
		o.value = v
	}
	return nil
}

type setString struct {
	v   *string
	set *bool
}

func (s setString) String() string {
	if s.v == nil {
		return ""
	}
	return *s.v
}
func (s setString) Set(v string) error { *s.v, *s.set = v, true; return nil }

func decideCommand(n *Needs) *cli.Command {
	return &cli.Command{Name: "decide", Args: "[<ticket>...] | do <ticket> <option>",
		Summary: "each ticket waiting on a person, with the options it really has (reads only); 'decide do <ticket> <option>' records a person's decision",
		Flags: func(fs *flag.FlagSet) any {
			f := &decideFlags{}
			fs.Var(setString{&f.by, &f.bySet}, "by", "decide do: the person who decided (default: git config user.name)")
			fs.Var(setString{&f.reason, &f.reasonSet}, "reason", "decide do: the person's reason, in their own words")
			fs.Var(&f.adr, "adr", "decide do: an ADR an accept is for (repeatable; default: every one on offer)")
			fs.Var(setString{&f.testCmd, &f.testCmdSet}, "test-cmd", "decide do set-test-command: the command that runs the tests")
			fs.StringVar(&f.answersFile, "answers-file", "", `decide do answers: a JSON file, [{"n": 1, "answer": "..."}, {"n": 2, "leave_open": true}]`)
			fs.Var(setString{&f.guidance, &f.guidanceSet}, "guidance", "decide do carry-on: what the builder should do differently, in the person's words")
			fs.Var(&f.check, "check", "decide do after-release: a check that could not be proven, such as AC-03 (repeatable)")
			fs.StringVar(&f.holder, "holder", "", "this conversation's holder token: its own claim on a ticket is not another worker's")
			fs.Var(setString{&f.via, &f.viaSet}, "via", "decide do: where the person decided, terminal (default) or floor")
			fs.Var(&f.fromPR, "from-pr", "decide do send-back: read the review on the ticket's pull request as findings; =<address> names another pull request")
			fs.BoolVar(&f.toFactory, "to-factory", false, "decide do take-over: the Factory carries the ticket on afterwards (with --via=floor it always does)")
			return f
		},
		Run: func(c *cli.Call) (any, error) {
			f := c.Flags.(*decideFlags)
			if err := person(c, "Deciding about a ticket"); err != nil {
				return nil, err
			}
			if len(c.Args) > 0 && c.Args[0] == "do" {
				if f.fromPR.set && f.fromPR.value == "" && len(c.Args) == 4 {
					// --from-pr <address>: the bare flag's address is the word that names a pull request, else the last one.
					at := 3
					for i := 1; i < 4; i++ {
						if strings.Contains(c.Args[i], "/") {
							at = i
						}
					}
					f.fromPR.value = c.Args[at]
					c.Args = slices.Delete(slices.Clone(c.Args), at, at+1)
				}
				if len(c.Args) != 3 {
					return nil, cli.Usagef("decide do takes a ticket and one option key: decide do <ticket> <option> [--by NAME] [--reason WHY] ...")
				}
				ticket, err := n.resolve(c, c.Args[1])
				if err != nil {
					return nil, err
				}
				a := Args{By: f.by, ADRs: f.adr, Checks: f.check, Via: f.via, ToFactory: f.toFactory, Holder: f.holder, FromPR: f.fromPR.set, PRAddress: f.fromPR.value}
				if f.reasonSet {
					a.Reason = &f.reason
				}
				if f.testCmdSet {
					a.TestCmd = &f.testCmd
				}
				if f.guidanceSet {
					a.Guidance = &f.guidance
				}
				if f.answersFile != "" {
					path := f.answersFile
					if !filepath.IsAbs(path) {
						path = filepath.Join(c.Dir, path)
					}
					a.AnswersFile = path
				}
				if a.Via == "" || a.Via == "terminal" {
					a.OnWait = func() {
						c.Out.Note("Another decision on this project is being recorded. MACH records this one as soon as it finishes.")
					}
				}
				return Do(c, n, ticket, c.Args[2], a)
			}
			var given []string
			for _, name := range []struct {
				flag string
				set  bool
			}{{"--by", f.bySet}, {"--reason", f.reasonSet}, {"--adr", len(f.adr) > 0}, {"--test-cmd", f.testCmdSet}, {"--answers-file", f.answersFile != ""},
				{"--guidance", f.guidanceSet}, {"--check", len(f.check) > 0}, {"--via", f.viaSet}, {"--to-factory", f.toFactory}, {"--from-pr", f.fromPR.set}} {
				if name.set {
					given = append(given, name.flag)
				}
			}
			if len(given) > 0 {
				return nil, cli.Usagef("%s %s for decide do <ticket> <option>; decide on its own only lists.", strings.Join(given, ", "),
					explain.Plural(len(given), "is", "are"))
			}
			var tickets []string
			resolved := map[string]string{}
			for _, typed := range c.Args {
				id, err := n.resolve(c, typed)
				if err != nil {
					return nil, err
				}
				if id != typed {
					resolved[id] = typed
				}
				tickets = append(tickets, id)
			}
			listing, err := List(c, n, tickets, f.holder)
			if err != nil {
				return nil, err
			}
			if len(resolved) > 0 {
				listing.ResolvedFrom = resolved
			}
			return listing, nil
		}}
}

func explainCommand(n *Needs) *cli.Command {
	return &cli.Command{Name: "explain", Args: "<ticket>", Summary: "why a ticket failed, was sent back or is waiting; reads only",
		Run: func(c *cli.Call) (any, error) {
			if len(c.Args) != 1 {
				return nil, cli.Usagef("name the ticket: mach explain <ticket>")
			}
			id, err := n.resolve(c, c.Args[0])
			if err != nil {
				return nil, err
			}
			if n.NextStep == nil {
				return nil, notJoined("the belt's next step for a ticket")
			}
			cfg, err := config.Load(c.Project)
			if err != nil {
				return nil, refusal.Newf("config-unreadable", "The project's settings cannot be read: %v", err).Then("Fix .factory/config.json, then run this again.")
			}
			step, err := n.NextStep(c, id)
			if err != nil {
				return nil, err
			}
			now := c.Now().UTC()
			r := explain.Of(c, explain.Input{Project: c.Project, Ticket: id, Step: step, Config: cfg, Now: now})
			var rules func(string) []string
			if n.RulesChanged != nil {
				rules = func(t string) []string { return n.RulesChanged(c, t) }
			}
			r.Digest = explain.DigestOf(c, explain.DigestInput{Project: c.Project, Step: step, Config: cfg, Now: now, RulesChanged: rules})
			if offer := faultOffer(c, n); offer != "" {
				r.Digest.Faults = offer
			}
			if id != c.Args[0] {
				r.ResolvedFrom = c.Args[0]
			}
			if r.Unknown {
				return nil, refusal.New("unknown-ticket", r.Detail).Then(n.runSkill() + " status lists the tickets this project knows.")
			}
			return r, nil
		}}
}

// faultOffer is the one line said while unreported faults exist, where reporting is on.
func faultOffer(c *cli.Call, n *Needs) string {
	cfg, err := config.Load(c.Project)
	if err != nil || !cfg.Report.Enabled {
		return ""
	}
	if waiting := fault.Unreported(c.Project, ""); len(waiting) > 0 {
		return fault.Offer(len(waiting), n.runSkill()+" report")
	}
	return ""
}

type parkFlags struct {
	by, via string
}

func gitName(c *cli.Call) string {
	name, _ := gitxName(c)
	if len([]rune(name)) < 2 {
		return "a person"
	}
	return name
}

// Parked is the answer of park and unpark: the intent station's, with what happens now.
type Parked struct {
	Fields       map[string]any `json:"-"`
	ResolvedFrom string         `json:"-"`
	Now          string         `json:"-"`
}

func (p *Parked) MarshalJSON() ([]byte, error) {
	out := map[string]any{}
	for k, v := range p.Fields {
		out[k] = v
	}
	if p.Now != "" {
		out["now"] = p.Now
	}
	if p.ResolvedFrom != "" {
		out["resolved_from"] = p.ResolvedFrom
	}
	return store.Marshal(out)
}

func (p *Parked) Words() string {
	if p.Now != "" {
		return p.Now
	}
	if next, ok := p.Fields["next"].(string); ok {
		return next
	}
	return ""
}

func fieldsOf(v any) map[string]any {
	data, err := store.Marshal(v)
	out := map[string]any{}
	if err == nil {
		_ = store.Unmarshal(data, &out)
	}
	return out
}

func parkCommand(n *Needs) *cli.Command {
	return &cli.Command{Name: "park", Args: `<ticket> "<why>"`,
		Summary: "a person's 'not now': the ticket is left exactly as it is, takes no place, and the Factory starts nothing on it until a person unparks it",
		Flags: func(fs *flag.FlagSet) any {
			f := &parkFlags{}
			fs.StringVar(&f.by, "by", "", "the person who parked it (default: git config user.name)")
			fs.StringVar(&f.via, "via", "terminal", "where the person decided: terminal (default) or floor")
			return f
		},
		Run: func(c *cli.Call) (any, error) {
			f := c.Flags.(*parkFlags)
			if err := person(c, "Parking a ticket"); err != nil {
				return nil, err
			}
			if len(c.Args) != 2 {
				return nil, cli.Usagef(`park takes a ticket and why, in the person's own words: park <ticket> "<why>"`)
			}
			id, err := n.resolve(c, c.Args[0])
			if err != nil {
				return nil, err
			}
			t, err := work.At(c.Project, id, work.EnvOf(c))
			if err != nil {
				return nil, err
			}
			if !t.Started() {
				return nil, refusal.Newf("no-cell", "MACH has no work for %s on this machine, so there is nothing to park.", id).Then(n.runSkill() + " " + id + " starts it.")
			}
			if n.NextStep == nil {
				return nil, notJoined("the belt's next step for a ticket")
			}
			step, err := n.NextStep(c, id)
			if err != nil {
				return nil, err
			}
			needs := ""
			if step.Stop && step.Needs != nil && *step.Needs != "parked" && *step.Needs != "nothing" {
				needs = *step.Needs
			}
			by := f.by
			if by == "" {
				by = gitName(c)
			}
			r, err := t.Park(by, c.Args[1], f.via, needs)
			if err != nil {
				return nil, err
			}
			out := &Parked{Fields: fieldsOf(r), Now: r.Now}
			if id != c.Args[0] {
				out.ResolvedFrom = c.Args[0]
			}
			return out, nil
		}}
}

func unparkCommand(n *Needs) *cli.Command {
	return &cli.Command{Name: "unpark", Args: "<ticket>", Summary: "a person puts a parked ticket back where it was",
		Flags: func(fs *flag.FlagSet) any {
			f := &parkFlags{}
			fs.StringVar(&f.by, "by", "", "the person who unparked it (default: git config user.name)")
			fs.StringVar(&f.via, "via", "terminal", "where the person decided: terminal (default) or floor")
			return f
		},
		Run: func(c *cli.Call) (any, error) {
			f := c.Flags.(*parkFlags)
			if err := person(c, "Unparking a ticket"); err != nil {
				return nil, err
			}
			if len(c.Args) != 1 {
				return nil, cli.Usagef("name the ticket: unpark <ticket>")
			}
			id, err := n.resolve(c, c.Args[0])
			if err != nil {
				return nil, err
			}
			t, err := work.FindIn(c.Project, id, work.EnvOf(c))
			if err != nil {
				return nil, err
			}
			by := f.by
			if by == "" {
				by = gitName(c)
			}
			r, err := t.Unpark(by, f.via, "command")
			if err != nil {
				return nil, err
			}
			out := &Parked{Fields: fieldsOf(r), Now: r.Now}
			if r.Status == "UNPARKED" && n.NextStep != nil {
				step, err := n.NextStep(c, id)
				if err == nil {
					out.Fields["next_step"] = map[string]any{"action": step.Action, "stop": step.Stop, "needs": step.Needs, "reason": step.Reason}
					if step.Stop && step.Needs != nil && *step.Needs != "nothing" {
						out.Now = fmt.Sprintf("%s It waits for a person again: %s decide %s shows its choices.", r.Now, n.runSkill(), id)
					} else {
						out.Now = fmt.Sprintf("%s Its next step is %s: the Factory, or %s %s, carries it on.", r.Now, step.Action, n.runSkill(), id)
					}
				}
			}
			if out.Now == "" {
				out.Now = strings.TrimSpace(r.Next)
			}
			if id != c.Args[0] {
				out.ResolvedFrom = c.Args[0]
			}
			return out, nil
		}}
}

// notifyUsage never repeats what was typed: it may be the address.
const notifyUsage = "That is not a notify command as written. Use: notify [status | set --from-file PATH | set --from-env NAME [--label WORDS] | " +
	"banner on|off [--label WORDS] | test | off]. The address is never taken on the command line: write it into a file or export it in your " +
	"shell. Nothing was stored or sent."

type notifyFlags struct {
	fromFile, fromEnv, label string
	labelSet                 bool
}

func notifyCommand(n *Needs) *cli.Command {
	run := func(do func(c *cli.Call, f *notifyFlags, m notify.Machine) (any, error)) func(c *cli.Call) (any, error) {
		return func(c *cli.Call) (any, error) {
			if err := person(c, "The notification setting on this machine"); err != nil {
				return nil, err
			}
			f, _ := c.Flags.(*notifyFlags)
			if f == nil {
				f = &notifyFlags{}
			}
			m := n.machine()
			if m.Env == nil {
				m.Env = c.Env
			}
			if m.Now == nil {
				m.Now = c.Now
			}
			v, err := do(c, f, m)
			var ne *notify.Error
			if errors.As(err, &ne) {
				return nil, refusal.New("notify-refused", ne.Message)
			}
			return v, err
		}
	}
	labelFlag := func(fs *flag.FlagSet, f *notifyFlags) {
		fs.Var(setString{&f.label, &f.labelSet}, "label", "the person's own words to start each message with (default: the folder's name)")
	}
	noArgs := func(c *cli.Call) error {
		if len(c.Args) > 0 {
			return refusal.New("notify-usage", notifyUsage)
		}
		return nil
	}
	notifier := func(c *cli.Call, m notify.Machine) *notify.Notifier {
		return &notify.Notifier{Project: c.Project, Machine: m, NeedsText: explain.NeedsText, Command: n.runSkill() + " decide"}
	}
	status := run(func(c *cli.Call, _ *notifyFlags, m notify.Machine) (any, error) {
		if err := noArgs(c); err != nil {
			return nil, err
		}
		return notify.StatusOf(c, m, c.Project), nil
	})
	return &cli.Command{Name: "notify", Summary: "tell a channel when a ticket waits for a person: status, set, banner, test, off",
		Run: func(c *cli.Call) (any, error) {
			if len(c.Args) > 0 {
				return nil, refusal.New("notify-usage", notifyUsage)
			}
			return status(c)
		},
		Sub: []*cli.Command{
			{Name: "status", Summary: "whether it is on here, the host, the label, the last message and failures; changes nothing", Run: status},
			{Name: "set", Summary: "store the address from a file or an environment variable; sends nothing",
				Flags: func(fs *flag.FlagSet) any {
					f := &notifyFlags{}
					fs.StringVar(&f.fromFile, "from-file", "", "a file holding only the address, written by the person")
					fs.StringVar(&f.fromEnv, "from-env", "", "the name of an environment variable holding the address")
					labelFlag(fs, f)
					return f
				},
				Run: run(func(c *cli.Call, f *notifyFlags, m notify.Machine) (any, error) {
					if err := noArgs(c); err != nil {
						return nil, err
					}
					if (f.fromFile == "") == (f.fromEnv == "") {
						return nil, refusal.New("notify-usage", "Give exactly one of --from-file PATH or --from-env NAME. The address itself is never taken on the command line.")
					}
					var address string
					var err error
					if f.fromFile != "" {
						path := f.fromFile
						if !filepath.IsAbs(path) {
							path = filepath.Join(c.Dir, path)
						}
						address, err = notify.AddressFromFile(path)
					} else {
						address, err = notify.AddressFromEnv(m, f.fromEnv)
					}
					if err != nil {
						return nil, err
					}
					return notify.Store(c, m, c.Project, address, f.label, f.labelSet)
				})},
			{Name: "banner", Args: "on|off", Summary: "a macOS Notification Center banner on this Mac: on or off; sends nothing",
				Flags: func(fs *flag.FlagSet) any { f := &notifyFlags{}; labelFlag(fs, f); return f },
				Run: run(func(c *cli.Call, f *notifyFlags, m notify.Machine) (any, error) {
					if len(c.Args) != 1 || (c.Args[0] != "on" && c.Args[0] != "off") {
						return nil, refusal.New("notify-usage", notifyUsage)
					}
					return notify.SetBanner(c, m, c.Project, c.Args[0] == "on", f.label, f.labelSet)
				})},
			{Name: "test", Summary: "send one test message on each channel that is on",
				Run: run(func(c *cli.Call, _ *notifyFlags, m notify.Machine) (any, error) {
					if err := noArgs(c); err != nil {
						return nil, err
					}
					return notifier(c, m).Test(c, n.runSkill()+" notify")
				})},
			{Name: "off", Summary: "remove the stored address; the banner, if on, stays",
				Run: run(func(c *cli.Call, _ *notifyFlags, m notify.Machine) (any, error) {
					if err := noArgs(c); err != nil {
						return nil, err
					}
					return notify.Remove(c, m, c.Project)
				})},
		}}
}

// Notifier is the once-per-wait sender for the project, for the supervisor and the belt to tell a person a ticket
// waits (0.38.1 run.py notifier).
func (n *Needs) Notifier(project string) *notify.Notifier {
	return &notify.Notifier{Project: project, Machine: n.machine(), NeedsText: explain.NeedsText, Command: n.runSkill() + " decide"}
}

type reportFlags struct {
	drafted, print, isNew bool
	confirm               string
	confirmSet            bool
}

func reportCommand(n *Needs) *cli.Command {
	return &cli.Command{Name: "report", Args: `[<fault-id>] ["<what went wrong>"]`,
		Summary: "MACH's own internal error as an issue text for MACH's repository: shown first, filed only with --confirm",
		Flags: func(fs *flag.FlagSet) any {
			f := &reportFlags{}
			fs.BoolVar(&f.drafted, "drafted", false, "the description was written by the agent and read by the person; the text says so")
			fs.BoolVar(&f.print, "print", false, "only print the text, to file by hand")
			fs.BoolVar(&f.isNew, "new", false, "a new issue even when an open one has the same fingerprint")
			fs.Var(setString{&f.confirm, &f.confirmSet}, "confirm", "file exactly the text the preview showed; only on the person's yes")
			return f
		},
		Run: func(c *cli.Call) (any, error) {
			f := c.Flags.(*reportFlags)
			if c.Env != nil && c.Env(work.ExecutionEnv) != "" {
				return nil, refusal.New("unattended", "A report to MACH's repository is a person's decision; it is never made inside a supervised Factory execution.")
			}
			cfg, err := config.Load(c.Project)
			if err != nil {
				return nil, refusal.Newf("config-unreadable", "The project's settings cannot be read: %v", err).Then("Fix .factory/config.json, then run this again.")
			}
			in := report.Input{Project: c.Project, Config: cfg, Target: c.Args, Print: f.print, New: f.isNew, Drafted: f.drafted,
				Command: n.runSkill() + " report", Version: n.Version, GH: n.GH, Now: c.Now().UTC(), Known: known(c)}
			if f.confirmSet {
				in.Confirm = &f.confirm
			}
			if in.GH == nil {
				in.GH = report.GH(c.Project)
			}
			if n.DoctorChecks != nil {
				in.Doctor = func() ([][2]string, error) { return n.DoctorChecks(c) }
			}
			return report.Run(c, in)
		}}
}

// known is the values of the person's, the project's and the machine's that never go into a report.
func known(c *cli.Call) []string {
	values := []string{c.Project}
	if home, err := os.UserHomeDir(); err == nil {
		values = append(values, home)
	}
	if host, err := os.Hostname(); err == nil {
		values = append(values, host)
	}
	if c.Env != nil {
		values = append(values, c.Env("USER"))
	}
	return values
}

// InTree is the Station need joined to mach's own command tree: one command run in this process, as `mach <argv>`
// would run it, with its flags parsed as the command line parses them. tree is called at each run, so the tree may be
// made after this area's commands are.
func InTree(tree func() *cli.Command) func(c *cli.Call, argv ...string) (any, error) {
	return func(c *cli.Call, argv ...string) (any, error) {
		cmd := tree()
		rest := argv
		for len(rest) > 0 {
			var next *cli.Command
			for _, s := range cmd.Sub {
				if s.Name == rest[0] {
					next = s
					break
				}
			}
			if next == nil {
				break
			}
			cmd, rest = next, rest[1:]
		}
		if cmd.Run == nil {
			return nil, fmt.Errorf("mach has no command %s", strings.Join(argv, " "))
		}
		fs := flag.NewFlagSet(cmd.Name, flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		fs.String("project", "", "")
		fs.Bool("json", false, "")
		var flags any
		if cmd.Flags != nil {
			flags = cmd.Flags(fs)
		}
		var positional []string
		for len(rest) > 0 {
			if err := fs.Parse(rest); err != nil {
				return nil, fmt.Errorf("mach %s: %w", strings.Join(argv, " "), err)
			}
			if rest = fs.Args(); len(rest) > 0 {
				positional, rest = append(positional, rest[0]), rest[1:]
			}
		}
		call := *c
		call.Args, call.Flags = positional, flags
		return cmd.Run(&call)
	}
}
