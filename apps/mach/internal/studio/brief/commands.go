package brief

import (
	"flag"
	"fmt"
	"strconv"

	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/issues"
	"mach/internal/studio/product"
)

// Answer is a command's answer: JSON members by name. Answers are not records; their member order is free.
type Answer map[string]any

// env is one run of a command: the call, the product memory, the needs and whether the answer is for the app.
type env struct {
	c   *cli.Call
	m   *product.Memory
	n   Needs
	app bool
	o   *Options
	cfg *config.Config
}

// say is the terminal's words or the app's: with --app (Product Studio's own host passes it), text a person reads
// leaves out commands and file names. Decisions are the same either way.
func (e *env) say(terminal, app string) string {
	if e.app {
		return app
	}
	return terminal
}

// config is the project's settings, read once; settings that cannot be read are the defaults, as 0.38.1 read them for
// Product Studio (a broken settings file never stops a product manager).
func (e *env) config() *config.Config {
	if e.cfg == nil {
		cfg, err := config.Load(e.c.Project)
		if err != nil {
			cfg = config.Default()
		}
		e.cfg = cfg
	}
	return e.cfg
}

// now is a moment as Product Studio's records and answers write it: UTC, to the second, ending in Z (0.38.1:
// studio.py now). store.Stamp's +00:00 is the Factory's form, not Product Studio's.
func (e *env) now() string { return e.c.Now().UTC().Format("2006-01-02T15:04:05Z") }

// text is a string flag that knows whether it was given (0.38.1's None).
type text struct {
	v   string
	set bool
}

func (t *text) Set(v string) error { t.v, t.set = v, true; return nil }
func (t *text) String() string     { return t.v }

// number is an int flag that knows whether it was given.
type number struct {
	v   int
	set bool
}

func (n *number) Set(v string) error {
	i, err := strconv.Atoi(v)
	if err != nil {
		return fmt.Errorf("%q is not a whole number", v)
	}
	n.v, n.set = i, true
	return nil
}
func (n *number) String() string { return strconv.Itoa(n.v) }

// Options are every flag a brief-side command takes; each command declares its own.
type Options struct {
	App                                      bool
	ID, Name, Vision, Status, Title, Epic    text
	Jira, Change, Rule, Note, Statement      text
	Reason, Kind, Why, SaidBy, SaidOn, Lines text
	From, As, Accept, Discuss, By, ByRule    text
	For, Demo                                text
	Outcomes, Criteria, DependsOn            cli.List
	dependsSet, outcomesSet, criteriaSet     bool
	Anyway, NoJira, Small, Ready, Binding    bool
	Policy, WithoutMocks, Mine               bool
	Section, Conflict                        number
}

type flagSpec func(fs *flag.FlagSet, o *Options)

func strFlag(name, usage string, field func(o *Options) *text) flagSpec {
	return func(fs *flag.FlagSet, o *Options) { fs.Var(field(o), name, usage) }
}

func boolFlag(name, usage string, field func(o *Options) *bool) flagSpec {
	return func(fs *flag.FlagSet, o *Options) { fs.BoolVar(field(o), name, false, usage) }
}

func numFlag(name, usage string, field func(o *Options) *number) flagSpec {
	return func(fs *flag.FlagSet, o *Options) { fs.Var(field(o), name, usage) }
}

// listFlag is a flag given once per item; set records that it was given at all.
type listFlag struct {
	l   *cli.List
	set *bool
}

func (f listFlag) Set(v string) error { *f.set = true; return f.l.Set(v) }
func (f listFlag) String() string {
	if f.l == nil {
		return ""
	}
	return f.l.String()
}

func listOf(name, usage string, field func(o *Options) (*cli.List, *bool)) flagSpec {
	return func(fs *flag.FlagSet, o *Options) {
		l, set := field(o)
		fs.Var(listFlag{l, set}, name, usage)
	}
}

// verb is one command of the brief side.
type verb struct {
	name, summary, args string
	flags               []flagSpec
	min, most           int  // positional arguments
	changes             bool // keeps the records committed afterwards when git.keep_records is on
	run                 func(e *env) (any, error)
}

func (n Needs) command(v verb) *cli.Command {
	return &cli.Command{Name: v.name, Summary: v.summary, Args: v.args,
		Flags: func(fs *flag.FlagSet) any {
			o := &Options{}
			fs.BoolVar(&o.App, "app", false, "word refusals and answers for Product Studio's app: no commands or file names")
			for _, f := range v.flags {
				f(fs, o)
			}
			return o
		},
		Run: func(c *cli.Call) (any, error) {
			if len(c.Args) < v.min || len(c.Args) > v.most {
				return nil, cli.Usagef("%s takes %s", v.name, argsWords(v))
			}
			m, err := product.Open(c.Project)
			if err != nil {
				return nil, err
			}
			e := &env{c: c, m: m, n: n, o: c.Flags.(*Options)}
			e.app = e.o.App
			out, err := v.run(e)
			if v.changes && err == nil {
				if note := issues.KeepRecords(c, c.Project); note != "" {
					c.Out.Note("%s", note)
				}
			}
			return out, err // with --app, studio.withApp puts the next step in the message
		}}
}

func argsWords(v verb) string {
	if v.args == "" {
		return "no arguments"
	}
	return v.args
}

func group(name, summary string, sub ...*cli.Command) *cli.Command {
	return &cli.Command{Name: name, Summary: summary, Sub: sub}
}

// Commands are the brief side's verbs of `mach studio`: where, status, validate, and the project, epic, slice,
// principle, need, design, prd and policy verbs listed in the report. They are not wrapped in a `studio` group; the
// groups project, epic and slice are shared with the other parts of Product Studio and are joined by the lead.
func Commands(n Needs) []*cli.Command {
	c := n.command
	return []*cli.Command{
		c(verb{name: "where", summary: "the workspace and the files the interview needs", run: cmdWhere}),
		c(verb{name: "status", summary: "every artifact with its state, and what to do next", flags: []flagSpec{
			boolFlag("mine", "list only the slices assigned to you on GitHub", func(o *Options) *bool { return &o.Mine })}, run: cmdStatus}),
		c(verb{name: "validate", summary: "the structural check of the whole workspace", flags: []flagSpec{
			boolFlag("policy", "also show the Factory's local policy (disabled unless set)", func(o *Options) *bool { return &o.Policy })}, run: cmdValidate}),
		group("project", "the project's name, vision and outcomes",
			c(verb{name: "init", summary: "define the project", changes: true, flags: projectFlags(true), run: cmdProjectInit}),
			c(verb{name: "set", summary: "change the project", changes: true, flags: projectFlags(false), run: cmdProjectSet})),
		group("epic", "epics",
			c(verb{name: "add", summary: "add an epic", changes: true, flags: epicFlags(false), run: cmdEpicAdd}),
			c(verb{name: "set", summary: "change an epic", args: "<EPIC-ID>", min: 1, most: 1, changes: true, flags: epicFlags(true), run: cmdEpicSet}),
			c(verb{name: "link", summary: "record the Jira issue this epic belongs to (only on the product manager's word)", args: "<EPIC-ID>", min: 1, most: 1,
				changes: true, flags: jiraFlags, run: cmdEpicLink}),
			c(verb{name: "current", summary: "how an epic works today, from the work merged on this computer; changes nothing", args: "<EPIC-ID|number>",
				min: 1, most: 1, run: cmdEpicCurrent})),
		group("slice", "slice work orders, their interview, and their checks", sliceCommands(n)...),
		group("principle", "product principles: one sentence each that must hold in every slice", principleCommands(n)...),
		group("need", "technical needs: what the product requires of whatever is built, without technology", needCommands(n)...),
		group("design", "bring in a design you already have: import it, map it, settle conflicts, publish", designCommands(n)...),
		group("prd", "start from an approved PRD: import it, map it to thin slices, confirm drafted answers", prdCommands(n)...),
		group("policy", "the organisation's policy packs: list them, or record an owner's acceptance of a concern",
			c(verb{name: "list", summary: "the policy packs, their problems, and slices answered under an older version; changes nothing", run: cmdPolicyList}),
			c(verb{name: "accept", summary: "a policy owner accepts one open concern in a slice's spec (only on a person's explicit word)",
				args: "<SLICE-ID> <POL-id>", min: 2, most: 2, changes: true, flags: []flagSpec{
					strFlag("by", "the owner who accepted it, as they gave their name or role", func(o *Options) *text { return &o.By }),
					strFlag("reason", "the owner's reason, in their own words", func(o *Options) *text { return &o.Reason })},
				run: cmdPolicyAccept})),
	}
}

var jiraFlags = []flagSpec{
	strFlag("jira", "the Jira issue key, such as ABC-123", func(o *Options) *text { return &o.Jira }),
	boolFlag("no-jira", "remove the key", func(o *Options) *bool { return &o.NoJira }),
}

func projectFlags(init bool) []flagSpec {
	flags := []flagSpec{
		strFlag("name", "the product's name", func(o *Options) *text { return &o.Name }),
		strFlag("vision", "what the product is for", func(o *Options) *text { return &o.Vision }),
		listOf("outcome", "an outcome; repeat for each (set: replaces the list)", func(o *Options) (*cli.List, *bool) { return &o.Outcomes, &o.outcomesSet }),
	}
	if init {
		return append(flags,
			strFlag("id", "the project's ID; left out, MACH makes it from the name", func(o *Options) *text { return &o.ID }),
			boolFlag("anyway", "start a product of your own while GitHub cannot be read (only on the product manager's word)", func(o *Options) *bool { return &o.Anyway }))
	}
	return append(flags, strFlag("status", "draft, active or archived", func(o *Options) *text { return &o.Status }))
}

func epicFlags(set bool) []flagSpec {
	flags := []flagSpec{
		strFlag("title", "the epic's title", func(o *Options) *text { return &o.Title }),
		listOf("criterion", "an acceptance criterion; repeat for each (set: replaces the list)", func(o *Options) (*cli.List, *bool) { return &o.Criteria, &o.criteriaSet }),
		strFlag("for", "who sees a difference when the epic is done, in the product manager's words (set: \"\" clears it)", func(o *Options) *text { return &o.For }),
		strFlag("demo", "what the product manager would demonstrate when the epic is done, in their words (set: \"\" clears it)", func(o *Options) *text { return &o.Demo }),
	}
	if set {
		flags = append(flags, strFlag("status", "deferred sets it aside; open brings it back", func(o *Options) *text { return &o.Status }))
	}
	return flags
}
