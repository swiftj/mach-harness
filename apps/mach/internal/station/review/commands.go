package review

import (
	"flag"
	"slices"
	"sort"
	"strings"

	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/work"
	"mach/internal/workspace"
)

// Station is the review station, joined to what it needs from areas not written yet.
type Station struct{ n Needs }

// New is the review station with its needs.
func New(n Needs) *Station { return &Station{n: n} }

// Commands is `mach review <verb>`.
func Commands(n Needs) []*cli.Command { return New(n).Commands() }

type flags struct {
	holder, reviewer, findings, textFile, by, note, via, reason, expires, finding *string
	findingList                                                                   cli.List
	useful, notUseful                                                             *bool
	fromPR                                                                        optionalValue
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

// verb is one review command: whether it changes the ticket (a holderless call is then refused while a take-over
// stands) and which lifecycle station a refusal is recorded under.
type verb struct {
	name, summary, args string
	changes             bool
	station             string
	flags               func(fs *flag.FlagSet, f *flags)
	run                 func(c *cli.Call, t *work.Ticket, f *flags) (any, error)
}

// Commands is the review station's commands.
func (s *Station) Commands() []*cli.Command {
	via := func(fs *flag.FlagSet, f *flags) {
		f.via = fs.String("via", "terminal", "where the person decided: terminal (in conversation) or floor (the Factory Floor)")
	}
	verbs := []verb{
		{name: "start", summary: "check the gates and write the review packet", args: "<ticket>", changes: true, station: "review",
			run: func(c *cli.Call, t *work.Ticket, _ *flags) (any, error) {
				out, err := s.Start(c, t)
				if err != nil {
					return nil, err
				}
				// Every seat is the reviewer, by the name this install gives it: said so a seat is never started as anything else.
				out.AgentType = work.NamesFor(c.Env).Agent("reviewer")
				return out, nil
			}},
		{name: "submit", summary: "record one reviewer's findings; the vote follows from them", args: "<ticket> --reviewer <seat>", station: "review",
			flags: func(fs *flag.FlagSet, f *flags) {
				f.reviewer = fs.String("reviewer", "", "the seat: architecture, security, product, general, or one of the project's own seats")
				f.findings = fs.String("findings", "", "the findings file (default: findings-<seat>.json in the round's review folder)")
				f.textFile = fs.String("text-file", "", "the project's own seats only: plain words, when findings in MACH's format could not be written")
			},
			run: func(c *cli.Call, t *work.Ticket, f *flags) (any, error) {
				roles := make([]string, 0, len(Roles))
				for r := range Roles {
					roles = append(roles, r)
				}
				sort.Strings(roles)
				if !slices.Contains(roles, *f.reviewer) && !config.SeatName(*f.reviewer) {
					return nil, cli.Usagef("--reviewer must be one of %s, or the name of one of the project's own seats", strings.Join(roles, ", "))
				}
				if *f.textFile != "" {
					if *f.findings != "" {
						return nil, cli.Usagef("give --findings or --text-file, not both")
					}
					return s.SubmitText(c, t, *f.reviewer, *f.textFile, c.Dir)
				}
				return s.Submit(c, t, *f.reviewer, *f.findings, c.Dir)
			}},
		{name: "tally", summary: "count the votes and decide", args: "<ticket>", changes: true, station: "review",
			run: func(c *cli.Call, t *work.Ticket, _ *flags) (any, error) { return s.Tally(c, t) }},
		{name: "approve-human", summary: "record a person's sign-off after the panel approved", args: "<ticket> --by <name>", changes: true, station: "human-approval",
			flags: func(fs *flag.FlagSet, f *flags) {
				f.by = fs.String("by", "", "the name of the person who approved")
				f.note = fs.String("note", "", "their words, if they gave a reason")
				via(fs, f)
			},
			run: func(c *cli.Call, t *work.Ticket, f *flags) (any, error) {
				if *f.by == "" {
					return nil, cli.Usagef("--by is required")
				}
				return s.ApproveHuman(c, t, *f.by, *f.note, *f.via)
			}},
		{name: "send-back", summary: "record a person sending the change back to the build station: after the panel approved, while its pull request is open, or after it landed",
			args: "<ticket> --by <name> --reason <text> | --from-pr[=<address>]", changes: true, station: "human-approval",
			flags: func(fs *flag.FlagSet, f *flags) {
				f.by = fs.String("by", "", "the name of the person who sent it back")
				f.reason = fs.String("reason", "", "what has to change, in the person's own words (not needed when --from-pr finds review comments)")
				fs.Var(&f.fromPR, "from-pr", "read the review on the ticket's pull request as findings; =<address> names another pull request")
				via(fs, f)
			},
			run: func(c *cli.Call, t *work.Ticket, f *flags) (any, error) {
				if *f.by == "" || (*f.reason == "" && !f.fromPR.set) {
					return nil, cli.Usagef("--by, and --reason or --from-pr, are required")
				}
				return s.SendBack(c, t, SendBackArgs{By: *f.by, Reason: *f.reason, Via: *f.via, FromPR: f.fromPR.set, Address: f.fromPR.value})
			}},
		{name: "skip-notes", summary: "a person lets a ticket about to have its review's notes fixed go on without it (a person's act)",
			args: "<ticket> --by <name>", changes: true, station: "human-approval",
			flags: func(fs *flag.FlagSet, f *flags) {
				f.by = fs.String("by", "", "the name of the person who lets it go on")
				via(fs, f)
			},
			run: func(c *cli.Call, t *work.Ticket, f *flags) (any, error) {
				if *f.by == "" {
					return nil, cli.Usagef("--by is required")
				}
				return s.SkipNotes(c, t, *f.by, *f.via)
			}},
		{name: "fix-notes", summary: "a person deciding on an approved ticket has its review's notes fixed first, using no round (a person's act)",
			args: "<ticket> --by <name>", changes: true, station: "human-approval",
			flags: func(fs *flag.FlagSet, f *flags) {
				f.by = fs.String("by", "", "the name of the person who asks for it")
				via(fs, f)
			},
			run: func(c *cli.Call, t *work.Ticket, f *flags) (any, error) {
				if *f.by == "" {
					return nil, cli.Usagef("--by is required")
				}
				return s.FixNotesFirst(c, t, *f.by, *f.via)
			}},
		{name: "except", summary: "record a person's exception to a vetoing security blocker, for the commit reviewed (a person's act, never unattended)",
			args: "<ticket> --finding <round>/<seat>/<n> --by <name> --reason <text>", changes: true, station: "review",
			flags: func(fs *flag.FlagSet, f *flags) {
				fs.Var(&f.findingList, "finding", "<round>/<seat>/<n>; repeat for several")
				f.by = fs.String("by", "", "the name of the person who decided")
				f.reason = fs.String("reason", "", "why the finding is accepted for this commit, in the person's own words")
				f.expires = fs.String("expires", "", "YYYY-MM-DD: the last day (UTC) it holds")
			},
			run: func(c *cli.Call, t *work.Ticket, f *flags) (any, error) {
				if len(f.findingList) == 0 || *f.by == "" || *f.reason == "" {
					return nil, cli.Usagef("--finding, --by and --reason are required")
				}
				return s.Except(c, t, ExceptArgs{Findings: f.findingList, By: *f.by, Reason: *f.reason, Expires: *f.expires})
			}},
		{name: "rate", summary: "record a person's rating of one finding, useful or not (a person's word, never unattended)",
			args: "<ticket> --finding <round>/<seat>/<n> --useful|--not-useful", changes: true, station: "review",
			flags: func(fs *flag.FlagSet, f *flags) {
				f.finding = fs.String("finding", "", "<round>/<seat>/<n>")
				f.useful = fs.Bool("useful", false, "the finding was worth the reader's time")
				f.notUseful = fs.Bool("not-useful", false, "the finding was noise")
				f.by = fs.String("by", "", "the person's name, or their role (default: a person)")
			},
			run: func(c *cli.Call, t *work.Ticket, f *flags) (any, error) {
				if *f.finding == "" || *f.useful == *f.notUseful {
					return nil, cli.Usagef("--finding and one of --useful or --not-useful are required")
				}
				return s.Rate(c, t, *f.finding, *f.useful, *f.by)
			}},
		{name: "status", summary: "show the panel and who has voted", args: "<ticket>",
			run: func(c *cli.Call, t *work.Ticket, _ *flags) (any, error) { return s.Status(c, t) }},
	}
	var cmds []*cli.Command
	for _, v := range verbs {
		cmds = append(cmds, s.command(v))
	}
	return []*cli.Command{{Name: "review", Summary: "the review panel: start, submit, tally, a person's approval or send-back, the notes pass, exceptions, ratings", Sub: cmds}}
}

// command makes one verb a command. Every review command takes --holder (the holder its step was claimed for) and runs
// through work's station call (0.38.1 review.main and guarded): a holder a person's take-over displaced is refused
// before anything is done; a holderless call that changes something is refused while a take-over stands; a ticket whose
// checkout is a clone is kept in line with the project around the command; a refusal is recorded as the gate
// review.<verb> (under human-approval for a person's approval or send-back), except for status.
func (s *Station) command(v verb) *cli.Command {
	return &cli.Command{Name: v.name, Summary: v.summary, Args: v.args,
		Flags: func(fs *flag.FlagSet) any {
			f := &flags{holder: fs.String("holder", "", "the holder this step was claimed for")}
			if v.flags != nil {
				v.flags(fs, f)
			}
			return f
		},
		Run: func(c *cli.Call) (any, error) {
			f := c.Flags.(*flags)
			if f.fromPR.set && f.fromPR.value == "" && len(c.Args) == 2 {
				// --from-pr <address>: the bare flag's address is the word that is not the ticket.
				ticket, address := c.Args[0], c.Args[1]
				if work.CheckID(ticket) != nil && work.CheckID(address) == nil {
					ticket, address = address, ticket
				}
				f.fromPR.value, c.Args = address, []string{ticket}
			}
			if len(c.Args) != 1 {
				return nil, cli.Usagef("name the ticket: mach review %s %s", v.name, v.args)
			}
			t, err := work.At(c.Project, c.Args[0], work.EnvOf(c))
			if err != nil {
				return nil, err
			}
			call := work.StationCall{Holder: *f.holder, Changes: v.changes, Station: v.station, Settle: workspace.Settle}
			if v.name != "status" {
				var seat any
				if f.reviewer != nil && *f.reviewer != "" {
					seat = *f.reviewer
				}
				call.Gate, call.GateData = "review."+v.name, map[string]any{"seat": seat}
			}
			return t.RunStation(c, call, func() (any, error) { return v.run(c, t, f) })
		}}
}
