// Package tree is mach's whole command line: one tree, each area's commands added here and nowhere else.
package tree

import (
	"fmt"
	"os"

	"mach/internal/cli"
	"mach/internal/joined"
	"mach/internal/setup"
	"mach/internal/slice"
	"mach/internal/station/audit"
	"mach/internal/station/build"
	"mach/internal/station/cleanup"
	"mach/internal/station/idea"
	"mach/internal/station/merge"
	"mach/internal/station/observe"
	"mach/internal/station/review"
	"mach/internal/station/verify"
	"mach/internal/studio"
	"mach/internal/tooling"
	"mach/internal/work"
)

// Root is the command tree of a mach built as version, run as this process's own program.
func Root(version string) *cli.Command {
	self, _ := os.Executable()
	return RootWith(joined.Options{Version: version, Self: self})
}

// RootWith is the command tree with the Factory joined as opts say (Tree is set here). A test gives its own System so
// that nothing detached outlives it.
func RootWith(opts joined.Options) *cli.Command {
	root := &cli.Command{Name: "mach", Summary: "MACH, an agentic software factory for Claude Code", Sub: []*cli.Command{
		{Name: "version", Summary: "say which version of MACH this is", NoProject: true,
			Run: func(*cli.Call) (any, error) { return Version{Version: opts.Version}, nil }},
	}}
	opts.Tree = func() *cli.Command { return root }
	// One ticket station serves `mach ticket` and every station that files or reads tickets.
	tickets := joined.Tickets()
	observeNeeds, evalsNeeds := joined.Observe(tickets)
	factory := joined.JoinFactory(tickets, opts)
	// Each area adds its commands here, in the order of docs/mach-next/M50_ONE_PROGRAM.md.
	for _, area := range [][]*cli.Command{
		work.Commands(joined.Intent(tickets)),
		tickets.Commands(),
		slice.Commands(),
		build.Commands(joined.Build()),
		verify.Commands(joined.Verify()),
		review.Commands(joined.Review()),
		merge.Commands(joined.Merge(tickets)),
		cleanup.Commands(),
		audit.Commands(),
		tooling.Commands(),
		observe.Commands(observeNeeds, evalsNeeds),
		idea.Commands(),
		factory.Commands(),
		studio.Commands(joined.Studio(tickets)),
		setup.Commands(joined.Setup(opts)),
	} {
		for _, c := range area {
			add(root, c)
		}
	}
	// `mach eval ...` and `mach bands ...` are what a person types (/mach eval, /mach bands); they run the observe
	// station's own commands.
	if o := find(root, "observe"); o != nil {
		for _, name := range []string{"eval", "bands"} {
			if c := find(o, name); c != nil {
				add(root, c)
			}
		}
	}
	// Inside a supervised execution: its own project only, and nothing that is a person's (execution.go).
	guard(root, nil)
	return root
}

// add puts c under parent. Two areas may share a group (`adr`: the belt's verbs and intake's `adr baseline`): their
// verbs are put in one. Any other name given twice is a mistake in the tree, found by its test.
func add(parent, c *cli.Command) {
	if have := find(parent, c.Name); have != nil {
		if have.Run == nil && c.Run == nil && len(have.Sub) > 0 && len(c.Sub) > 0 {
			for _, s := range c.Sub {
				add(have, s)
			}
			return
		}
		panic(fmt.Sprintf("mach %s is given twice", c.Name)) // a programming mistake, caught by the tree's test
	}
	parent.Sub = append(parent.Sub, c)
}

func find(parent *cli.Command, name string) *cli.Command {
	for _, s := range parent.Sub {
		if s.Name == name {
			return s
		}
	}
	return nil
}

// Version is the answer of `mach version`.
type Version struct {
	Version string `json:"version"`
}

func (v Version) Words() string { return "mach " + v.Version }
