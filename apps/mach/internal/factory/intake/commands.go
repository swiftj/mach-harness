package intake

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"mach/internal/cli"
	"mach/internal/factory/intake/current"
	"mach/internal/factory/intake/pickup"
	"mach/internal/factory/intake/schedule"
	"mach/internal/gitx"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/work"
)

// Commands is this part of the Factory's verbs, as a person or the run skill types them after `mach`:
//
//	mach pull [--limit n] [--sequential] [--here] [--dry-run] [--first SLICE]...
//	mach product status|intake|import|plan|reconcile|dispatch|events
//	mach schedule <ticket>... [--running T]... [--limit n] [--sequential] [--by-person] [--named] [--dry-run] [--holder H]
//	mach current [--epic E] [--all] [--at COMMIT]
//	mach interrupted <ticket> --step S --why CODE [--by WHO] | --wait
//
// `adr baseline` is the baseline package's (baseline.Commands).
func Commands(n *Needs) []*cli.Command {
	if n == nil {
		n = &Needs{}
	}
	return []*cli.Command{pullCommand(n), productCommand(n), scheduleCommand(n), currentCommand(), interruptedCommand(n)}
}

type list = cli.List

func pullCommand(n *Needs) *cli.Command {
	type flags struct {
		limit                    optInt
		sequential, here, dryRun bool
		first                    list
	}
	return &cli.Command{Name: "pull", Summary: "take in every slice marked ready and hand the next batch to the Factory, or run it here",
		Flags: func(fs *flag.FlagSet) any {
			f := &flags{}
			fs.Var(&f.limit, "limit", "at most this many tickets at once (never above the settings)")
			fs.BoolVar(&f.sequential, "sequential", false, "one ticket at a time")
			fs.BoolVar(&f.here, "here", false, "run the batch in this conversation; hand nothing to the Factory")
			fs.BoolVar(&f.dryRun, "dry-run", false, "say what would happen; change nothing")
			fs.Var(&f.first, "first", "a slice (or its issue number) to take first; may be given more than once")
			return f
		},
		Run: func(c *cli.Call) (any, error) {
			f := c.Flags.(*flags)
			if scope, inside := n.scope(c); inside {
				_ = scope
				return nil, refusal.New("supervised", "Pulling ready work is an engineer's command, in conversation; a supervised execution does not take in or dispatch work.").
					Then("Run /mach pull from Claude Code.")
			}
			var fresh Fresh
			if !f.dryRun && n.FreshRounds != nil {
				fresh = n.FreshRounds(c, LineTickets(c.Project), "factory")
			}
			l, err := New(c, n)
			if err != nil {
				return nil, err
			}
			rep, err := l.Pull(PullRequest{Limit: f.limit.v, LimitGiven: f.limit.set, Sequential: f.sequential, Here: f.here, DryRun: f.dryRun, First: f.first})
			sayNotes(c, l)
			if err != nil {
				return nil, err
			}
			if len(fresh.Reset) > 0 {
				rep.FreshRounds = map[string][]string{"reset": fresh.Reset, "carried_on": nonNil(fresh.CarriedOn)}
				rep.InWords = append(slices.Clone(fresh.Words), rep.InWords...)
			}
			if len(rep.Run) > 0 && n.BeltPlace != nil {
				for k, v := range n.BeltPlace(c) {
					rep.WorkflowArgs[k] = v
				}
			}
			return rep, nil
		}}
}

// optInt is a number flag that knows whether it was given.
type optInt struct {
	v   int
	set bool
}

func (o *optInt) String() string { return strconv.Itoa(o.v) }
func (o *optInt) Set(s string) error {
	n, err := strconv.Atoi(s)
	if err != nil {
		return fmt.Errorf("not a whole number: %s", s)
	}
	o.v, o.set = n, true
	return nil
}

func sayNotes(c *cli.Call, l *Line) {
	for _, note := range l.Notes() {
		c.Out.Note("%s", note)
	}
}

func fetch(c *cli.Call) error {
	res, err := gitx.At(c.Project).Run(c, "fetch", "origin")
	if err != nil || !res.OK() {
		said := "no message"
		if err != nil {
			said = err.Error()
		} else if lines := strings.Split(strings.TrimSpace(res.Stderr), "\n"); lines[len(lines)-1] != "" {
			said = lines[len(lines)-1]
		}
		return refusal.New("fetch-failed", "Could not fetch from the shared repository: "+said).Then("Check the connection and the remote, then run it again.")
	}
	return nil
}

// ProductStatus is `product status`: what is marked ready, against the ledger, and the plan's summary.
type ProductStatus struct {
	*Discovered
	PlanSummary        map[string]any `json:"plan_summary"`
	IssueStatusUpdates map[string]int `json:"issue_status_updates,omitzero"`
	FactoryStarted     bool           `json:"factory_started"`
}

func productCommand(n *Needs) *cli.Command {
	open := func(c *cli.Call) (*Line, error) { return New(c, n) }
	type intakeFlags struct {
		dryRun, fetch bool
		reissue       list
	}
	type dispatchFlags struct {
		ready, takeOver, byPerson bool
		limit                     int
		first                     list
	}
	type planFlags struct{ first list }
	type reconcileFlags struct{ fetch bool }
	type eventsFlags struct{ since int }
	return &cli.Command{Name: "product", Summary: "slices Product Studio marked ready: take them in, plan them, dispatch them", Sub: []*cli.Command{
		{Name: "status", Summary: "ready slice issues and folders against the intake ledger, and what is not accepted; reads only", Run: func(c *cli.Call) (any, error) {
			l, err := open(c)
			if err != nil {
				return nil, err
			}
			found := l.Discover(l.Read(), true)
			plan, err := l.Plan(nil)
			if err != nil {
				return nil, err
			}
			return &ProductStatus{Discovered: found, PlanSummary: map[string]any{"counts": plan.Counts, "order": plan.Order, "dispatchable": plan.Dispatchable,
				"waiting_for_a_place": plan.WaitingForAPlace, "needs_person": plan.NeedsPerson, "intake_is_current": plan.IntakeIsCurrent, "limits": plan.Limits},
				IssueStatusUpdates: l.StatusSummary()}, nil
		}},
		{Name: "intake", Summary: "take ready slices in: a slice issue is its own ticket; a ready folder gets a local ticket",
			Flags: func(fs *flag.FlagSet) any {
				f := &intakeFlags{}
				fs.BoolVar(&f.dryRun, "dry-run", false, "say what would be taken in; change nothing")
				fs.BoolVar(&f.fetch, "fetch", false, "fetch from the shared repository first")
				fs.Var(&f.reissue, "reissue", "put a slice whose work was abandoned back in the queue (an engineer's word)")
				return f
			},
			Run: func(c *cli.Call) (any, error) {
				f := c.Flags.(*intakeFlags)
				if _, inside := n.scope(c); inside && len(f.reissue) > 0 {
					return nil, refusal.New("supervised", "Reissuing abandoned work is an engineer's act, in conversation; a supervised execution does not reissue.").
						Then("Reissue it from Claude Code.")
				}
				if f.fetch {
					if err := fetch(c); err != nil {
						return nil, err
					}
				}
				l, err := open(c)
				if err != nil {
					return nil, err
				}
				rep, err := l.Intake(f.dryRun, f.reissue)
				sayNotes(c, l)
				return rep, err
			}},
		{Name: "import", Args: "<folder>", Summary: "take in a ready folder handed over outside Git; only on an engineer's explicit command", Run: func(c *cli.Call) (any, error) {
			if _, inside := n.scope(c); inside {
				return nil, refusal.New("supervised", "Importing a ready folder is an engineer's act, in conversation; a supervised execution does not import.").
					Then("Import it from Claude Code.")
			}
			if c.Arg(0) == "" {
				return nil, cli.Usagef("name the folder to import")
			}
			folder := c.Arg(0)
			if strings.HasPrefix(folder, "~/") {
				if home, err := os.UserHomeDir(); err == nil {
					folder = filepath.Join(home, folder[2:])
				}
			}
			if !filepath.IsAbs(folder) {
				folder = filepath.Join(c.Dir, folder)
			}
			l, err := open(c)
			if err != nil {
				return nil, err
			}
			rep, err := l.ImportFolder(folder)
			sayNotes(c, l)
			return rep, err
		}},
		{Name: "plan", Summary: "the dependency-aware execution plan; reads only", Flags: func(fs *flag.FlagSet) any {
			f := &planFlags{}
			fs.Var(&f.first, "first", "a slice to put ahead of the other ready ones, for this look only")
			return f
		}, Run: func(c *cli.Call) (any, error) {
			l, err := open(c)
			if err != nil {
				return nil, err
			}
			return l.Plan(c.Flags.(*planFlags).first)
		}},
		{Name: "reconcile", Summary: "intake and a recorded plan in one locked step; never dispatches", Flags: func(fs *flag.FlagSet) any {
			f := &reconcileFlags{}
			fs.BoolVar(&f.fetch, "fetch", false, "fetch from the shared repository first")
			return f
		}, Run: func(c *cli.Call) (any, error) {
			if c.Flags.(*reconcileFlags).fetch {
				if err := fetch(c); err != nil {
					return nil, err
				}
			}
			l, err := open(c)
			if err != nil {
				return nil, err
			}
			rec, err := l.Reconcile(nil)
			sayNotes(c, l)
			return rec, err
		}},
		{Name: "dispatch", Args: "<slice or issue>...", Summary: "open tickets for ready slices; starts no agent", Flags: func(fs *flag.FlagSet) any {
			f := &dispatchFlags{}
			fs.BoolVar(&f.ready, "ready", false, "dispatch every slice the plan marks dispatchable (the Factory's own choice)")
			fs.IntVar(&f.limit, "limit", 0, "at most this many")
			fs.BoolVar(&f.takeOver, "take-over", false, "take a named slice over from another Factory (an engineer's word)")
			fs.BoolVar(&f.byPerson, "by-person", false, "an engineer named these slices: whatever else holds them is a warning")
			fs.Var(&f.first, "first", "a slice to put ahead of the other ready ones")
			return f
		}, Run: func(c *cli.Call) (any, error) {
			f := c.Flags.(*dispatchFlags)
			_, supervised := n.scope(c)
			takeOver := f.takeOver || f.byPerson
			if takeOver && supervised {
				return nil, refusal.New("supervised", "Taking a slice over from another Factory is an engineer's act, on their explicit word in conversation; "+
					"a supervised execution never takes one over.").Then("Dispatch it from Claude Code.")
			}
			if takeOver && (f.ready || len(c.Args) == 0) {
				return nil, refusal.New("name-the-slice", "Name the slice to take over (its ID or issue number). --take-over is never used with --ready.").
					Then("Give the slice's ID or issue number.")
			}
			person := takeOver && len(c.Args) > 0 && !f.ready && !supervised
			l, err := open(c)
			if err != nil {
				return nil, err
			}
			var before map[string]any
			if person {
				before = l.prepareNamed(c.Args)
			}
			res, err := l.Dispatch(DispatchRequest{Slices: c.Args, AllReady: f.ready, Limit: f.limit, TakeOver: takeOver, Person: person, First: f.first})
			sayNotes(c, l)
			if err != nil {
				return nil, err
			}
			if len(before) > 0 {
				res.Prepared = before
				if w, ok := before["warnings"].([]string); ok {
					res.Warnings = append(slices.Clone(w), res.Warnings...)
				}
			}
			if person && n.FreshRounds != nil {
				fresh := n.FreshRounds(c, res.Tickets, "ticket")
				res.Warnings = append(res.Warnings, fresh.Said...)
			}
			res.Workflow = n.workflow()
			res.RunOne = []string{}
			for _, t := range res.Tickets {
				res.RunOne = append(res.RunOne, n.runSkill()+" "+t)
			}
			return res, nil
		}},
		{Name: "events", Summary: "the intake ledger's transitions, in order", Flags: func(fs *flag.FlagSet) any {
			f := &eventsFlags{}
			fs.IntVar(&f.since, "since", 0, "only events after this sequence number")
			return f
		}, Run: func(c *cli.Call) (any, error) {
			l, err := open(c)
			if err != nil {
				return nil, err
			}
			events, err := l.Events(c.Flags.(*eventsFlags).since)
			if err != nil {
				return nil, err
			}
			return map[string]any{"events": events, "event_types": EventTypes, "schema_version": EventVersion}, nil
		}},
	}}
}

// prepareNamed does first what is missing for the slices a person named, never refusing: a slice not in the ledger
// yet, or whose ticket is not filed, is taken in; a slice whose work was abandoned is put back in the queue.
func (l *Line) prepareNamed(names []string) map[string]any {
	led := l.Read()
	chosen := ResolveNames(names, led)
	var missing, abandoned []string
	for _, k := range chosen {
		if e := led.Slices[k]; e == nil || e.PendingTicket || e.TicketID == nil {
			missing = append(missing, k)
		}
	}
	plan, err := l.PlanFor(led, false, nil)
	if err != nil {
		return nil
	}
	for _, k := range chosen {
		if r := plan.Row(k); r != nil && r.Abandoned && !slices.Contains(missing, k) {
			abandoned = append(abandoned, k)
		}
	}
	if len(missing) == 0 && len(abandoned) == 0 {
		return nil
	}
	rep, err := l.Intake(false, abandoned)
	if err != nil {
		return map[string]any{"warnings": []string{"MACH tried to take in the named slices first and could not: " + messageOf(err)}}
	}
	done := map[string]any{}
	in := map[string]any{}
	if len(rep.Created) > 0 {
		in["created"] = rep.Created
	}
	if len(rep.Updated) > 0 {
		in["updated"] = rep.Updated
	}
	if len(rep.Applied) > 0 {
		in["applied"] = rep.Applied
	}
	if len(rep.Refused) > 0 {
		in["refused"] = rep.Refused
	}
	if len(rep.NotAccepted) > 0 {
		in["not_accepted"] = rep.NotAccepted
	}
	done["intake"] = in
	var said []string
	if len(missing) > 0 {
		verb := "were"
		if len(missing) == 1 {
			verb = "was"
		}
		said = append(said, fmt.Sprintf("MACH took in what is marked ready first, because %s %s not in the line yet.", strings.Join(missing, ", "), verb))
	}
	if len(abandoned) > 0 {
		its := "their"
		if len(abandoned) == 1 {
			its = "its"
		}
		said = append(said, fmt.Sprintf("MACH put %s back in the queue first: %s earlier work had been abandoned.", strings.Join(abandoned, ", "), its))
	}
	done["warnings"] = said
	return done
}

// ResolveTicket is a ticket as a person typed it: its full ID, or a bare number that matches one ticket's number.
// Refused when a number matches more than one, with the candidates.
func ResolveTicket(project, given string) (ticket, typed string, err error) {
	if isFile(store.In(project).Ticket(given, "cell.json")) || strings.Trim(given, "0123456789") != "" || given == "" {
		return given, "", nil
	}
	n, _ := strconv.Atoi(given)
	var found []string
	entries, _ := os.ReadDir(store.In(project).Tickets())
	for _, e := range entries {
		if e.IsDir() && e.Name() != given && strings.Trim(e.Name(), "0123456789") != e.Name() {
			if m := trailingNumber.FindStringSubmatch(e.Name()); m != nil {
				if x, _ := strconv.Atoi(m[1]); x == n && strings.Contains(e.Name(), "-") {
					found = append(found, e.Name())
				}
			}
		}
	}
	switch len(found) {
	case 0:
		return given, "", nil
	case 1:
		return found[0], given, nil
	}
	slices.Sort(found)
	return "", "", refusal.Newf("ambiguous-ticket", "%s matches more than one ticket: %s.", given, strings.Join(found, ", ")).Then("Name the ticket in full.")
}

var trailingNumber = regexp.MustCompile(`(\d+)$`)

func scheduleCommand(n *Needs) *cli.Command {
	type flags struct {
		running                             list
		limit                               optInt
		sequential, byPerson, named, dryRun bool
		holder                              string
	}
	return &cli.Command{Name: "schedule", Args: "<ticket>...", Summary: "which of several tickets may start now, and why the others wait; reads only",
		Flags: func(fs *flag.FlagSet) any {
			f := &flags{}
			fs.Var(&f.running, "running", "a ticket already running")
			fs.Var(&f.limit, "limit", "at most this many at once")
			fs.BoolVar(&f.sequential, "sequential", false, "one ticket at a time")
			fs.BoolVar(&f.byPerson, "by-person", false, "a person raised the limit for this run (with --limit, at most 8)")
			fs.BoolVar(&f.named, "named", false, "a person named these tickets")
			fs.BoolVar(&f.dryRun, "dry-run", false, "only show what would start")
			fs.StringVar(&f.holder, "holder", "", "the caller's claim holder")
			return f
		},
		Run: func(c *cli.Call) (any, error) {
			f := c.Flags.(*flags)
			resolved := map[string]string{}
			resolve := func(names []string) ([]string, error) {
				var out []string
				for _, g := range names {
					t, typed, err := ResolveTicket(c.Project, g)
					if err != nil {
						return nil, err
					}
					if work.CheckID(t) != nil {
						return nil, refusal.Newf("ticket-id-invalid", "'%s' is not a usable ticket ID.", g).Then("Name the ticket by its ID or number.")
					}
					if typed != "" {
						resolved[typed] = t
					}
					out = append(out, t)
				}
				return out, nil
			}
			tickets, err := resolve(c.Args)
			if err != nil {
				return nil, err
			}
			running, err := resolve(f.running)
			if err != nil {
				return nil, err
			}
			scope, inside := n.scope(c)
			driving := !inside
			if n.PersonDriving != nil {
				driving = n.PersonDriving(c, f.holder)
			}
			if f.named && (inside || !driving) {
				return nil, refusal.New("supervised", "--named is a person's word (they named these tickets), and this runs inside a supervised Factory execution. Nothing was scheduled.").
					Then("Schedule without --named.")
			}
			if f.holder != "" && !work.ValidHolder(f.holder) {
				return nil, cli.Usagef("--holder takes the holder token an earlier answer printed (hex)")
			}
			var fresh Fresh
			if f.named && !f.dryRun && n.FreshRounds != nil {
				fresh = n.FreshRounds(c, tickets, "ticket")
			}
			var beside []string
			if scope != "" {
				var others []string
				for _, t := range tickets {
					if t != scope {
						others = append(others, t)
					}
				}
				if len(others) > 0 {
					return nil, refusal.Newf("out-of-scope", "This Factory execution was started for %s only. %s need(s) their own dispatch; nothing was scheduled.",
						scope, strings.Join(others, ", ")).Then("Schedule " + scope + " alone.")
				}
				beside = executionsBeside(c.Project, scope)
			}
			l, err := New(c, n)
			if err != nil {
				return nil, err
			}
			waits, known, err := l.Waits()
			if err != nil {
				return nil, err
			}
			var gone func(string) []string
			if n.StoppedHolders != nil {
				gone = func(t string) []string { return n.StoppedHolders(c, t) }
			}
			rep, err := schedule.Run(c, schedule.Request{Project: c.Project, Config: l.config(), Tickets: tickets, Running: running, Limit: f.limit.v,
				LimitGiven: f.limit.set, Sequential: f.sequential, ByPerson: f.byPerson, DryRun: f.dryRun, Holder: f.holder, Supervised: scope,
				Resolved: resolved, Beside: beside, Person: f.named, Waits: waits, DependenciesKnown: known, Gone: gone, Workflow: n.workflow(), Now: c.Now()})
			if err != nil {
				return nil, err
			}
			if len(resolved) > 0 {
				rep.ResolvedFrom = map[string]string{}
				for typed, t := range resolved {
					rep.ResolvedFrom[t] = typed
				}
			}
			rep.Warnings = append(rep.Warnings, fresh.Said...)
			if f.holder == "" && n.BeltPlace != nil {
				for k, v := range n.BeltPlace(c) {
					rep.WorkflowArgs[k] = v
				}
			}
			return rep, nil
		}}
}

// executionsBeside are the tickets of the supervisor's other live executions, as the ledger's supervisor part holds them.
func executionsBeside(project, scope string) []string {
	var led struct {
		Supervisor struct {
			Executions map[string]struct {
				TicketID string `json:"ticket_id"`
				State    string `json:"state"`
			} `json:"executions"`
		} `json:"supervisor"`
	}
	_ = store.Read(store.In(project).Factory()+"/intake/ledger.json", &led)
	set := map[string]bool{}
	for _, e := range led.Supervisor.Executions {
		if (e.State == "claimed" || e.State == "started") && work.CheckID(e.TicketID) == nil && e.TicketID != scope {
			set[e.TicketID] = true
		}
	}
	return sortedMapKeys(set)
}

func currentCommand() *cli.Command {
	type flags struct {
		epic, at string
		all      bool
	}
	return &cli.Command{Name: "current", Summary: "how each epic works today, compiled from the shipped slice specs; reads only",
		Flags: func(fs *flag.FlagSet) any {
			f := &flags{}
			fs.StringVar(&f.epic, "epic", "", "one epic: its EPIC-ID or issue number")
			fs.BoolVar(&f.all, "all", false, "every epic in full")
			fs.StringVar(&f.at, "at", "", "a commit to look at instead of the integration branch")
			return f
		},
		Run: func(c *cli.Call) (any, error) {
			f := c.Flags.(*flags)
			if f.epic == "" && c.Arg(0) != "" {
				f.epic = c.Arg(0)
			}
			l, err := New(c, nil)
			if err != nil {
				return nil, err
			}
			source := l.Integration()
			commit, onBranch := source.Commit, true
			if f.at != "" {
				if commit, err = current.ResolveCommit(c, c.Project, f.at); err != nil {
					return nil, err
				}
				onBranch = current.Contains(c, c.Project, commit, source.Commit)
			} else if commit == "" {
				problems := source.Problems
				if len(problems) == 0 {
					problems = []string{"No integration branch was found."}
				}
				return nil, refusal.New("no-integration-branch", strings.Join(problems, " ")).Then("Name a commit with --at.")
			}
			return current.BuildReport(c, c.Project, commit, current.Options{Branch: source.Branch, Epic: f.epic, All: f.all, OnBranch: onBranch}), nil
		}}
}

func interruptedCommand(n *Needs) *cli.Command {
	type flags struct {
		step, why, by string
		wait          bool
	}
	return &cli.Command{Name: "interrupted", Args: "<ticket>",
		Summary: "a worker agent ended on something not about the work (API, network, cut off): record it, then wait and start the same step again",
		Flags: func(fs *flag.FlagSet) any {
			f := &flags{}
			fs.StringVar(&f.step, "step", "", "the step whose agent ended, such as build")
			fs.StringVar(&f.why, "why", "", "one of "+strings.Join(pickup.Codes, ", "))
			fs.StringVar(&f.by, "by", "conversation", "who saw it: conversation, belt or factory")
			fs.BoolVar(&f.wait, "wait", false, "wait until the recorded time to start again (at most two minutes a call)")
			return f
		},
		Run: func(c *cli.Call) (any, error) {
			f := c.Flags.(*flags)
			ticket := c.Arg(0)
			if work.CheckID(ticket) != nil {
				return nil, refusal.Newf("ticket-id-invalid", "'%s' is not a usable ticket ID.", ticket).Then("Name the ticket by its ID.")
			}
			if scope, inside := n.scope(c); inside && scope != "" && scope != ticket {
				return nil, refusal.Newf("out-of-scope", "This Factory execution was started for %s only.", scope).Then("Record it for " + scope + ".")
			}
			if f.wait {
				return pickup.Wait(c, c.Project, ticket, pickup.WaitAtMost, c.Now, nil), nil
			}
			if f.step == "" || f.why == "" {
				return nil, cli.Usagef("give --step (the step whose agent ended, such as build) and --why (one of %s), or --wait", strings.Join(pickup.Codes, ", "))
			}
			by := f.by
			if c.Env(work.ExecutionEnv) != "" {
				by = "factory"
			}
			answer, err := pickup.RecordEnding(c.Project, ticket, f.step, f.why, by, n.runSkill(), c.Now())
			if bad, ok := err.(*pickup.BadInput); ok {
				return nil, cli.Usagef("%s", bad.Message)
			}
			return answer, err
		}}
}
