// Package tree is mach's whole command line: one tree, each area's commands added here and nowhere else.
package tree

import (
	"mach/internal/cli"
)

// Root is the command tree of a mach built as version.
func Root(version string) *cli.Command {
	return &cli.Command{Name: "mach", Summary: "MACH, an agentic software factory for Claude Code", Sub: []*cli.Command{
		{Name: "version", Summary: "say which version of MACH this is", NoProject: true,
			Run: func(*cli.Call) (any, error) { return Version{Version: version}, nil }},
		// Each area adds its commands below, in the order of docs/mach-next/M50_ONE_PROGRAM.md:
		//   work.Commands(), issues.Commands(), build.Commands(), ...
	}}
}

// Version is the answer of `mach version`.
type Version struct {
	Version string `json:"version"`
}

func (v Version) Words() string { return "mach " + v.Version }
