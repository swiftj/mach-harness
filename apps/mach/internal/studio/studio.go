// Package studio is Product Studio's whole command line, `mach studio ...`: the verbs of its parts (brief: the product
// memory's interview, checks, principles, needs, designs and PRDs; shape: ideas, handing off to GitHub, requests,
// Jira; projects: moving a project and taking it from GitHub) put in one group, each part given the others' functions.
//
// The parts were written apart and meet only here. Each declares what it needs from the others in its own Needs; the
// join files (join_*.go) supply every one of them with the real function. What is left in this package's Needs belongs
// outside Product Studio: the Factory's view of shipped work and the ticket station's numbers and risk. A need left
// nil refuses under not-joined where a step needs it.
//
// 0.38.1: skills/studio/scripts/studio.py's command line.
package studio

import (
	"context"
	"flag"
	"fmt"
	"slices"
	"strings"

	"mach/internal/cli"
	"mach/internal/refusal"
	"mach/internal/studio/brief"
	"mach/internal/studio/product"
	"mach/internal/studio/projects"
	"mach/internal/studio/shape"
	"mach/internal/studio/shape/tracker"
	"mach/internal/work"
)

// NotJoined is the refusal code of a step that needs an area of MACH not joined to Product Studio yet.
const NotJoined = work.NotJoined

func notJoined(area string) error {
	return refusal.Newf(NotJoined, "This step needs %s, which this program does not have yet.", area).
		Then("Run this step with MACH 0.38.1 until it is part of this program.")
}

// Needs is what Product Studio needs from outside itself.
type Needs struct {
	// Shipped is the shipped rules at the integration branch's local head, read from local Git objects only (0.38.1:
	// skills/intent/scripts/shipped.py read, through studio.py Studio.shipped). It never fails: what cannot be read is
	// an empty list and a note. Nil: an empty list, noted.
	Shipped func(ctx context.Context, project string) work.Shipped

	// EpicCurrent is how an epic works today, compiled from the slices merged on this computer's copy of the
	// integration branch (0.38.1: skills/run/scripts/current.py integration and report, through studio.py
	// cmd_epic_current). epic is "EPIC-NNN" or an issue number. Nil refuses not-joined.
	EpicCurrent func(c *cli.Call, epic string) (brief.EpicNow, error)

	// RiskFor is the ticket station's risk tier of a file in the project, and why (0.38.1: scans.risk_for).
	RiskFor func(ctx context.Context, project, file string) (tier, why string)

	// SharedSliceIDs is the slice numbers taken where this computer's folders cannot see them: the specs on
	// origin/<main> as last fetched and every slice issue's ID through the ticket station; notes on what could not be
	// read, and whether origin's main was read (0.38.1: cell.shared_slice_ids and cell.shared_main_ref).
	SharedSliceIDs func(c *cli.Call) (ids map[int]string, notes []string, originRead bool)

	// GitHub is Product Studio's GitHub. Nil: the real one, through gh.
	GitHub tracker.GitHub
}

// Commands is `mach studio`: one group holding every verb of Product Studio.
func Commands(n Needs) []*cli.Command {
	j := join(n)
	sub := merge(brief.Commands(j.brief), shape.Commands(j.shape, n.GitHub), projects.Commands(j.projects))
	for _, c := range sub {
		withApp(c)
	}
	return []*cli.Command{{Name: "studio", Summary: "Product Studio: the product memory, shaping, handing off to GitHub, moving a project", Sub: sub}}
}

// merge puts the parts' commands in one list: groups of the same name become one group holding both's verbs. Two
// verbs of the same name are a mistake in the program, found by the tests.
func merge(parts ...[]*cli.Command) []*cli.Command {
	var out []*cli.Command
	for _, part := range parts {
		for _, c := range part {
			i := slices.IndexFunc(out, func(o *cli.Command) bool { return o.Name == c.Name })
			if i < 0 {
				copied := *c
				out = append(out, &copied)
				continue
			}
			have := out[i]
			if have.Run != nil || c.Run != nil {
				panic(fmt.Sprintf("studio: two parts both have the verb %q", c.Name))
			}
			merged := *have
			merged.Sub = merge(have.Sub, c.Sub)
			out[i] = &merged
		}
	}
	return out
}

// withApp gives every verb the one --app flag (word the answer and refusals for Product Studio's own app: no terminal
// commands or file names), declared here when a part's verb does not declare it itself. With --app a refusal's next step
// is part of its message, as 0.38.1's was: the app shows the message whole, so the person reads what to do next there
// (appNext words the few next steps that name a terminal command). `next` is then empty.
func withApp(c *cli.Command) {
	for _, s := range c.Sub {
		withApp(s)
	}
	if c.Run == nil {
		return
	}
	flags, run := c.Flags, c.Run
	type appAnd struct {
		app   *flag.Flag
		inner any
	}
	c.Flags = func(fs *flag.FlagSet) any {
		var inner any
		if flags != nil {
			inner = flags(fs)
		}
		if fs.Lookup("app") == nil {
			fs.Bool("app", false, "word refusals and answers for Product Studio's app: no terminal commands or file names")
		}
		return &appAnd{app: fs.Lookup("app"), inner: inner}
	}
	c.Run = func(call *cli.Call) (any, error) {
		app := false
		if w, ok := call.Flags.(*appAnd); ok {
			app = w.app.Value.String() == "true"
			call.Flags = w.inner
		}
		out, err := run(call)
		if r, ok := refusal.As(err); ok && app {
			if next := appNext(r); next != "" {
				r.Message = strings.TrimRight(r.Message, " ") + " " + next
			}
			r.Next = ""
		}
		return out, err
	}
}

// appNext is a refusal's next step as the app shows it. The product memory's own refusals are shared with the terminal
// and name its commands; in the app they say what 0.38.1's app said. Any other next step that still names a command is
// left out rather than shown.
func appNext(r *refusal.Refusal) string {
	switch r.Code {
	case product.CodeNoProject:
		return "Define the project first."
	case product.CodeNoEpic, product.CodeNoSlice:
		return ""
	case product.CodeReopenSlice, product.CodeNotEditable:
		return "To change an approved slice, reopen it first."
	}
	if strings.Contains(r.Next, "mach ") || strings.Contains(r.Next, "/mach") {
		return ""
	}
	return r.Next
}
