package observe

import (
	"flag"

	"mach/internal/cli"
	"mach/internal/issues"
	"mach/internal/station/observe/evals"
	"mach/internal/work"
)

// Commands is the observe station's commands, `mach observe <verb>`, with the Factory evals under `mach observe eval`.
func Commands(n Needs, e evals.Needs) []*cli.Command {
	return []*cli.Command{{Name: "observe", Summary: "learn from finished tickets: the scorecard, recurring problems, control bands, evals",
		Sub: []*cli.Command{collectCommand(), reportCommand(), fileTicketCommand(n), statusCommand(), bandsCommand(), dueCommand(),
			evals.Command(e)}}}
}

func collectCommand() *cli.Command {
	return &cli.Command{Name: "collect", Summary: "measure the most recently finished tickets; writes .factory/observations/metrics.json",
		Flags: func(fs *flag.FlagSet) any {
			o := Defaults()
			fs.IntVar(&o.HistoryDepth, "history-depth", o.HistoryDepth, "how many of the most recently finished tickets to analyse")
			fs.IntVar(&o.MinTickets, "min-tickets", o.MinTickets, "fewer analysed tickets than this is not enough data to propose anything")
			fs.Float64Var(&o.MinShare, "min-share", o.MinShare, "a pattern must occur in at least this share of analysed tickets")
			fs.IntVar(&o.MinTicketsPerPattern, "min-tickets-per-pattern", o.MinTicketsPerPattern, "a pattern must occur in at least this many tickets")
			return &o
		},
		Run: func(c *cli.Call) (any, error) { return Collect(c.Project, *c.Flags.(*Options), work.EnvOf(c)) }}
}

func reportCommand() *cli.Command {
	return &cli.Command{Name: "report", Summary: "check the written report against the metrics and file it",
		Flags: func(fs *flag.FlagSet) any { return fs.String("file", "", "the report, in Markdown") },
		Run: func(c *cli.Call) (any, error) {
			file := *c.Flags.(*string)
			if file == "" {
				return nil, usage("Name the report: mach observe report --file <markdown>.")
			}
			if !isAbs(file) {
				file = join(c.Dir, file)
			}
			return FileReport(c.Project, file, c.Now())
		}}
}

func fileTicketCommand(n Needs) *cli.Command {
	return &cli.Command{Name: "file-ticket", Summary: "file the proposals of a filed report as one ticket, so they go through the line",
		Flags: func(fs *flag.FlagSet) any {
			return fs.String("report", "", "the filed observation report (default: the latest)")
		},
		Run: func(c *cli.Call) (any, error) {
			report := *c.Flags.(*string)
			if report != "" && !isAbs(report) {
				report = join(c.Dir, report)
			}
			return FileTicket(c.Project, report, func(title, body string, labels []string) (issues.Created, error) {
				t, err := n.tracker(c)
				if err != nil {
					return issues.Created{}, err
				}
				return t.Create(title, body, labels, "")
			})
		}}
}

func statusCommand() *cli.Command {
	return &cli.Command{Name: "status", Summary: "the latest metrics in short, whether they are up to date, and the reports filed",
		Run: func(c *cli.Call) (any, error) { return StatusOf(c.Project), nil }}
}

func dueCommand() *cli.Command {
	return &cli.Command{Name: "due", Summary: "whether an observe pass is due: observe.every finished tickets, or a control band",
		Run: func(c *cli.Call) (any, error) {
			cfg, err := loadConfig(c.Project)
			if err != nil {
				return nil, err
			}
			return Due(c.Project, cfg), nil
		}}
}

type dismissFlags struct{ reason, by *string }

func bandsCommand() *cli.Command {
	return &cli.Command{Name: "bands", Args: "[dismiss <measure>]",
		Summary: "each Factory measure against its control band; records new signals; dismiss: a person sets one breach aside",
		Flags: func(fs *flag.FlagSet) any {
			return &dismissFlags{fs.String("reason", "", "with dismiss: the person's reason, in their words"),
				fs.String("by", "", "with dismiss: the role of the person who decided")}
		},
		Run: func(c *cli.Call) (any, error) {
			f := c.Flags.(*dismissFlags)
			switch c.Arg(0) {
			case "dismiss":
				return Dismiss(c.Project, c.Arg(1), *f.reason, *f.by, work.EnvOf(c).Supervised(), c.Now())
			case "":
			default:
				return nil, usage("mach observe bands takes nothing, or dismiss <measure> --reason \"<why>\".")
			}
			b := BandsOf(c.Project)
			if b.Enabled != nil && *b.Enabled {
				n, err := RecordBands(c.Project, b, stampOf(c))
				if err != nil {
					return nil, err
				}
				b.Recorded = &n
			}
			b.Next = "Nothing to do."
			if b.Say != nil {
				b.Next = "A person decides whether a breach matters. To set one aside: mach observe bands dismiss <measure> --reason \"<why>\". " +
					"It is raised again only after the measure returns inside its band and leaves it again."
			}
			return b, nil
		}}
}
