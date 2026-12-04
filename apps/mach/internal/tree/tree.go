// Package tree is mach's whole command line: one tree, each area's commands added here and nowhere else.
package tree

import (
	"mach/internal/cli"
	"mach/internal/issues"
	"mach/internal/joined"
	"mach/internal/slice"
	"mach/internal/work"
)

// Root is the command tree of a mach built as version.
func Root(version string) *cli.Command {
	root := &cli.Command{Name: "mach", Summary: "MACH, an agentic software factory for Claude Code", Sub: []*cli.Command{
		{Name: "version", Summary: "say which version of MACH this is", NoProject: true,
			Run: func(*cli.Call) (any, error) { return Version{Version: version}, nil }},
	}}
	// One ticket station serves `mach ticket` and the intent station's own tickets.
	tickets := issues.New()
	// Each area adds its commands here, in the order of docs/mach-next/M50_ONE_PROGRAM.md.
	for _, area := range [][]*cli.Command{
		work.Commands(joined.Intent(tickets)),
		tickets.Commands(),
		slice.Commands(),
	} {
		root.Sub = append(root.Sub, area...)
	}
	return root
}

// Version is the answer of `mach version`.
type Version struct {
	Version string `json:"version"`
}

func (v Version) Words() string { return "mach " + v.Version }
