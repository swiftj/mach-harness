// Package cleanup is the cleanup station: after a ticket's branch is merged, or a person abandons the ticket, it
// removes the ticket's checkouts, its folder and its local branch, keeps what the project or the person wants kept,
// and appends one line to the run log (.factory/archive/runs.jsonl) that the observe station learns from.
//
// Whether a merged ticket's folder is first packed into an archive (.factory/archive/<ticket>.tar.gz) is the setting
// cleanup.archive: "none" (the default), "raised" (only for a ticket a person decided something on, by rule: Raised)
// or "all". With no archive, MACH's own refs for the ticket stay in Git, and what only the lanes' checkouts hold is
// kept under refs/mach/ first; the answer names each with the commands that show it and bring it back.
//
// An abandoned ticket's work is deleted from this machine for good: its folder, its checkouts, its local branch and
// every ref MACH kept for it, whatever cleanup.archive says. Only a person's --keep-archive keeps it (then it is
// archived). The plan says first how many unmerged commits and uncommitted files go. Cleanup never merges, never
// pushes, never deletes a remote branch and never touches code in the project's own folder.
//
// The only paths it deletes are .factory/worktrees/<ticket>/ and its own partial files under .factory/tmp/ (and,
// with forget --confirm, a finished ticket's archives). When it keeps an archive it archives first, checks the
// archive, and only then deletes.
package cleanup

import (
	"context"
	"flag"
	"strconv"

	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/refusal"
	"mach/internal/work"
	"mach/internal/workspace"
)

// PlanFor is what cleaning up a ticket would do and whether it may, changing nothing.
func PlanFor(ctx context.Context, project, id string, cfg *config.Config, req Request) (*Plan, error) {
	c, err := openCell(project, id)
	if err != nil {
		return nil, err
	}
	p := survey(ctx, c, cfg, req)
	if !p.Allowed {
		p.Next = "Not allowed yet. Resolve each refusal; do not work around it."
		return p, nil
	}
	next := "Show the person what will be removed, then: "
	if p.DeletesForGood {
		next = "Say in_words to the person first: the work is deleted for good. Then: "
	}
	next += "mach cleanup run " + id
	if req.Abandon != nil {
		next += ` --abandon "<the same reason>"`
	}
	if p.MergedAs != nil {
		next += " --merged-as " + *p.MergedAs
	}
	next += map[string]string{"keep": " --keep-archive", "drop": " --no-archive"}[req.Archive]
	p.Next = next
	return p, nil
}

// optional is a string flag that knows whether it was given.
type optional struct {
	value string
	set   bool
}

func (o *optional) String() string     { return o.value }
func (o *optional) Set(v string) error { o.value, o.set = v, true; return nil }

type ticketFlags struct {
	holder, mergedAs *string
	abandon          *optional
	keep, drop       *bool
}

func (f *ticketFlags) request() (Request, error) {
	if *f.keep && *f.drop {
		return Request{}, cli.Usagef("--keep-archive and --no-archive say opposite things: give one of them")
	}
	r := Request{MergedAs: *f.mergedAs}
	if f.abandon.set {
		r.Abandon = &f.abandon.value
	}
	if *f.keep {
		r.Archive = "keep"
	} else if *f.drop {
		r.Archive = "drop"
	}
	return r, nil
}

func ticketCommand(name, summary string, changes bool) *cli.Command {
	return &cli.Command{Name: name, Summary: summary, Args: "<ticket>",
		Flags: func(fs *flag.FlagSet) any {
			f := &ticketFlags{abandon: &optional{}}
			f.holder = fs.String("holder", "", "the holder this step was claimed for")
			f.mergedAs = fs.String("merged-as", "", "the commit on the default branch a squash or rebase merge of this ticket created")
			fs.Var(f.abandon, "abandon", "abandon an unmerged ticket, on a person's explicit request, with their reason: its work is deleted from this machine for good")
			f.keep = fs.Bool("keep-archive", false, "a person's word: keep this ticket's archive, whatever cleanup.archive says")
			f.drop = fs.Bool("no-archive", false, "a person's word: keep no archive of this ticket, whatever cleanup.archive says")
			return f
		},
		Run: func(c *cli.Call) (any, error) {
			f := c.Flags.(*ticketFlags)
			if len(c.Args) != 1 {
				return nil, cli.Usagef("name one ticket: mach cleanup %s <ticket>", name)
			}
			req, err := f.request()
			if err != nil {
				return nil, err
			}
			id := c.Args[0]
			if err := checkID(id); err != nil {
				return nil, err
			}
			cfg, err := config.Load(c.Project)
			if err != nil {
				return nil, refusal.Newf("settings-unreadable", "The project's settings cannot be read: %v.", err).Then("Correct .factory/config.json, then run cleanup again.")
			}
			t, err := work.At(c.Project, id, work.EnvOf(c))
			if err != nil {
				return nil, err
			}
			if stop := t.StationStop(*f.holder, changes, work.ClaimMinutes(cfg)); stop != "" {
				return nil, refusal.New("taken-over", stop)
			}
			if !changes {
				return PlanFor(c, c.Project, id, cfg, req)
			}
			value, err := runGuarded(c, t, cfg, req)
			if r, ok := refusal.As(err); ok {
				code := r.Code
				t.Log().Gate("cleanup", "cleanup.run", "refuse", &code, false, map[string]any{"abandon": req.Abandon != nil})
			}
			return value, err
		}}
}

// runGuarded runs a cleanup with the take-over watch around it, and a clone's refs kept in line with the project's.
func runGuarded(c *cli.Call, t *work.Ticket, cfg *config.Config, req Request) (*Result, error) {
	if said := t.Watch(c); said != "" {
		c.Out.Note("warning: %s", said)
	}
	var res *Result
	step := func() error {
		var err error
		res, err = Run(c, t, cfg, req, c.Now)
		return err
	}
	var err error
	if cell, cellErr := t.Cell(); cellErr == nil && workspace.IsClone(t.Path("repo")) {
		ws := workspace.Ticket{ID: t.ID, Branch: work.Val(cell.Branch), Checkout: workspace.CheckoutOf(cell.Isolation, cell.Checkout), Merged: cell.Stage == work.Merged}
		err = workspace.Around(c, c.Project, ws, false, c.Now(), func(s string) { c.Out.Note("warning: %s", s) }, step)
	} else {
		err = step()
	}
	if err != nil {
		return nil, err
	}
	return res, nil
}

type forgetFlags struct {
	olderThan *optional
	confirm   *bool
}

// Commands is the cleanup station's commands, `mach cleanup <verb>`.
func Commands() []*cli.Command {
	return []*cli.Command{{Name: "cleanup", Summary: "remove a finished ticket, keep what is wanted, and record how it went", Sub: []*cli.Command{
		ticketCommand("plan", "say what cleaning up a ticket would do and whether it may; changes nothing", false),
		ticketCommand("run", "clean up a merged or abandoned ticket: archive or keep in Git, then remove", true),
		{Name: "forget", Summary: "list, and with --confirm delete, what cleanup kept for finished tickets", Args: "[<ticket>]",
			Flags: func(fs *flag.FlagSet) any {
				f := &forgetFlags{olderThan: &optional{}}
				fs.Var(f.olderThan, "older-than", "every finished ticket cleaned up at least this many days ago")
				f.confirm = fs.Bool("confirm", false, "delete what is listed; without it nothing is deleted")
				return f
			},
			Run: func(c *cli.Call) (any, error) {
				f := c.Flags.(*forgetFlags)
				var days *int
				if f.olderThan.set {
					n, err := strconv.Atoi(f.olderThan.value)
					if err != nil {
						return nil, cli.Usagef("--older-than takes a whole number of days, not %q", f.olderThan.value)
					}
					days = &n
				}
				if len(c.Args) > 1 {
					return nil, cli.Usagef("name at most one ticket")
				}
				return Forget(c, c.Project, c.Arg(0), days, *f.confirm, c.Now())
			}},
		{Name: "orphans", Summary: "list tickets that look finished or broken; removes nothing",
			Flags: func(fs *flag.FlagSet) any {
				return fs.Bool("prune", false, "also run 'git worktree prune' (drops Git's stale records, never files)")
			},
			Run: func(c *cli.Call) (any, error) { return ListOrphans(c, c.Project, *c.Flags.(*bool)) }},
		{Name: "status", Summary: "every ticket with its stage and whether its branch is merged",
			Run: func(c *cli.Call) (any, error) { return ListStatus(c, c.Project), nil }},
	}}}
}
