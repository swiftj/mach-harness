package evals

import (
	"flag"
	"os"
	"path/filepath"

	"mach/internal/cli"
	"mach/internal/work"
)

// Of is the eval suite of the project a command runs in.
func Of(c *cli.Call, n Needs) *Evals {
	tmp := c.Env("TMPDIR")
	if tmp == "" {
		tmp = os.TempDir()
	}
	if t, err := filepath.EvalSymlinks(tmp); err == nil {
		tmp = t
	}
	return &Evals{Project: c.Project, Env: work.EnvOf(c), Needs: n, TempDir: tmp}
}

func abs(c *cli.Call, p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(c.Dir, p)
}

// Command is `mach observe eval <verb>`.
func Command(n Needs) *cli.Command {
	return &cli.Command{Name: "eval", Summary: "Factory evals: past tickets replayed when the Factory's rules, skills or models change",
		Sub: []*cli.Command{
			{Name: "collect", Summary: "cases from merged tickets' archives, redacted, without evidence media",
				Flags: func(fs *flag.FlagSet) any {
					var l cli.List
					fs.Var(&l, "ticket", "only this ticket (repeatable)")
					return &l
				},
				Run: func(c *cli.Call) (any, error) { return Of(c, n).Collect(c, *c.Flags.(*cli.List)) }},
			{Name: "add", Summary: "an escaped defect (--from-ticket), a case by hand (--spec, --base), or mark a case (--case)",
				Flags: func(fs *flag.FlagSet) any {
					q := &addFlags{}
					fs.StringVar(&q.FromTicket, "from-ticket", "", "a merged ticket whose defect escaped")
					fs.StringVar(&q.Spec, "spec", "", "a slice spec, SLICE-NNN-name.md")
					fs.StringVar(&q.Base, "base", "", "with --spec: the commit the work starts from")
					fs.StringVar(&q.Intent, "intent", "", "with --spec: its intent.md")
					fs.StringVar(&q.Title, "title", "", "with --spec: the case's title")
					fs.StringVar(&q.Reason, "reason", "", "the person's words: why this case is kept")
					fs.StringVar(&q.CaseID, "case", "", "an existing case, with --must-pass or --no-must-pass")
					fs.BoolVar(&q.must, "must-pass", false, "the case must pass")
					fs.BoolVar(&q.mustNot, "no-must-pass", false, "the case need not pass")
					return q
				},
				Run: func(c *cli.Call) (any, error) {
					q := c.Flags.(*addFlags)
					switch {
					case q.must && q.mustNot:
						return nil, cli.Usagef("say --must-pass or --no-must-pass, not both")
					case q.must:
						q.MustPass = ptr(true)
					case q.mustNot:
						q.MustPass = ptr(false)
					}
					q.Spec, q.Intent = abs(c, q.Spec), abs(c, q.Intent)
					return Of(c, n).Add(c, q.AddRequest)
				}},
			{Name: "status", Summary: "cases, the last run, and what changed in the configuration since; starts nothing",
				Flags: func(fs *flag.FlagSet) any {
					return fs.String("ticket", "", "the configuration on this ticket's branch")
				},
				Run: func(c *cli.Call) (any, error) { return Of(c, n).Status(c, *c.Flags.(*string)) }},
			{Name: "run", Summary: "--plan shows what would run and spends nothing; --confirm runs it, on a person's yes",
				Flags: func(fs *flag.FlagSet) any {
					f := &runFlags{}
					fs.BoolVar(&f.plan, "plan", false, "show what would run, its ceiling and the boundary; spends nothing")
					fs.Float64Var(&f.q.Budget, "budget", 0, "with --plan: the most the whole run may spend, in US dollars")
					fs.Var(&f.cases, "cases", "with --plan: only this case (repeatable)")
					fs.IntVar(&f.q.Limit, "limit", 0, "with --plan: at most this many cases")
					fs.StringVar(&f.q.Ticket, "ticket", "", "with --plan: evaluate the configuration on this ticket's branch")
					fs.IntVar(&f.q.MaxMinutes, "max-minutes", 0, "with --plan: stop one case after this many minutes (5 to 720, default 120)")
					fs.StringVar(&f.r.Code, "confirm", "", "the code the plan printed, after the person has said yes")
					fs.BoolVar(&f.r.AcceptRisk, "accept-execution-risk", false, "with --confirm: the person accepts the execution risk")
					fs.BoolVar(&f.r.Keep, "keep", false, "with --confirm: keep each throwaway clone for inspection")
					return f
				},
				Run: func(c *cli.Call) (any, error) {
					f := c.Flags.(*runFlags)
					e := Of(c, n)
					switch {
					case f.r.Code != "":
						f.r.Path = c.Env("PATH")
						return e.RunConfirmed(c, f.r)
					case f.plan:
						f.q.Cases = f.cases
						return e.Plan(c, f.q)
					}
					if err := e.personOnly("An eval run"); err != nil {
						return nil, err
					}
					return nil, failed("An eval run starts with its plan: mach observe eval run --plan --budget <USD>. It shows what would " +
						"run and gives a code; nothing is spent.")
				}},
			{Name: "compare", Args: "<before-run> <after-run>", Summary: "two runs, deterministically: pass rate, changed outcomes, cost and time",
				Run: func(c *cli.Call) (any, error) {
					if len(c.Args) != 2 {
						return nil, cli.Usagef("name two runs: mach observe eval compare <before> <after>")
					}
					return Of(c, n).Compare(c.Args[0], c.Args[1])
				}},
			{Name: "show", Args: "<case|run|comparison>", Summary: "one case, run or comparison",
				Run: func(c *cli.Call) (any, error) {
					if len(c.Args) != 1 {
						return nil, cli.Usagef("name one case, run or comparison")
					}
					return Of(c, n).Show(c.Args[0])
				}},
		}}
}

type addFlags struct {
	AddRequest
	must, mustNot bool
}

type runFlags struct {
	plan  bool
	cases cli.List
	q     PlanRequest
	r     RunRequest
}
