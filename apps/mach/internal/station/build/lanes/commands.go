package lanes

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"mach/internal/cli"
	"mach/internal/refusal"
	"mach/internal/station/build/plan"
)

// Commands are the two read-only lane reports, for the build station to put under `mach build`:
//
//	lanes-show <plan.md>                   the lanes a plan gives, and what is wrong with its lanes additions
//	lanes-measure [<ticket>...] [--file <ticket folder or archive>]... [--worktree-seconds N] [--landing-seconds N]
//	                                       past builds: what they took and what lanes would have given
func Commands() []*cli.Command {
	return []*cli.Command{
		{
			Name:    "lanes-show",
			Summary: "the lanes a plan gives, and what is wrong with its lanes additions (reads only)",
			Args:    "<plan.md>",
			Run:     runShow,
		},
		{
			Name:    "lanes-measure",
			Summary: "past builds: what they took and what lanes would have given, as estimates from recorded numbers (reads only)",
			Args:    "[<ticket>...]",
			Flags: func(fs *flag.FlagSet) any {
				f := &measureFlags{}
				fs.Var(&f.files, "file", "a ticket folder or a cleanup archive (.tar.gz) to measure, instead of the project's tickets (repeatable)")
				fs.Func("worktree-seconds", fmt.Sprintf("time to make one batch's worktrees (assumed %.0f)", AssumedWorktreeSeconds), seconds(&f.costs.WorktreeSeconds))
				fs.Func("landing-seconds", fmt.Sprintf("time to land the lanes (assumed %.0f)", AssumedLandingSeconds), seconds(&f.costs.LandingSeconds))
				return f
			},
			Run: runMeasure,
		},
	}
}

type measureFlags struct {
	files cli.List
	costs Costs
}

func seconds(into **float64) func(string) error {
	return func(s string) error {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil || v < 0 {
			return fmt.Errorf("%q is not a number of seconds", s)
		}
		*into = &v
		return nil
	}
}

func from(c *cli.Call, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(c.Dir, path)
}

// Shown is the answer of lanes-show: the lane plan and its problems.
type Shown struct {
	Plan
	Problems []string `json:"problems"`
	tasks    int
}

func (s Shown) Words() string {
	out := DescribePlan(s.Plan, s.tasks)
	for _, p := range s.Problems {
		out = append(out, "  Problem: "+p)
	}
	return strings.Join(out, "\n")
}

func runShow(c *cli.Call) (any, error) {
	if len(c.Args) != 1 {
		return nil, cli.Usagef("name one plan, such as .factory/worktrees/LOCAL-001/plan.md")
	}
	path := from(c, c.Args[0])
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, refusal.Newf("no-plan", "%s is not a file.", c.Args[0]).Then("Name a plan.md, such as .factory/worktrees/<ticket>/plan.md.")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	text := strings.ToValidUTF8(string(data), "�")
	tasks, _ := plan.Parse(text)
	return Shown{Plan: Make(text, tasks), Problems: Problems(text, tasks), tasks: len(tasks)}, nil
}

// MeasuredBuilds is the answer of lanes-measure.
type MeasuredBuilds struct {
	Label   string      `json:"label"`
	Builds  []*Measured `json:"builds"`
	NotRead []NotRead   `json:"not_read"`
	// NotKept counts the finished tickets whose archive cleanup did not keep; Covers says what the measure covers then.
	NotKept int    `json:"not_kept,omitzero"`
	Covers  string `json:"covers,omitzero"`
	none    bool
}

// NotRead is a ticket measure could not read, and why.
type NotRead struct {
	Ticket string `json:"ticket"`
	Why    string `json:"why"`
}

func (m MeasuredBuilds) Words() string {
	if m.none {
		return "No ticket in this project has a ticket folder with a plan or an archive."
	}
	var out []string
	for _, b := range m.Builds {
		out = append(append(out, Describe(b)...), "")
	}
	var failures []Source
	for _, n := range m.NotRead {
		failures = append(failures, Source{Ticket: n.Ticket, Problem: n.Why})
	}
	out = append(out, Table(m.Builds, failures)...)
	if m.Covers != "" {
		out = append(out, "", m.Covers)
	}
	return strings.Join(out, "\n")
}

func runMeasure(c *cli.Call) (any, error) {
	f := c.Flags.(*measureFlags)
	var sources []Source
	if len(f.files) > 0 {
		if len(c.Args) > 0 {
			return nil, cli.Usagef("name tickets of the project, or ticket folders and archives with --file, not both")
		}
		for _, raw := range f.files {
			path := from(c, raw)
			if _, err := os.Stat(path); err != nil {
				sources = append(sources, Source{Ticket: filepath.Base(raw), Problem: "no such file or folder"})
				continue
			}
			sources = append(sources, Source{Ticket: filepath.Base(raw), Path: path})
		}
	} else {
		if info, err := os.Stat(filepath.Join(c.Project, ".factory")); err != nil || !info.IsDir() {
			return nil, refusal.Newf("not-a-project", "%s has no .factory folder, so it is not a project where MACH has run.", c.Project).
				Then("Name the project with --project, or ticket folders and archives with --file.")
		}
		sources = Sources(c.Project, c.Args)
	}
	return MeasureSources(sources, len(f.files) == 0, f.costs), nil
}

// MeasureSources measures each source; a ticket that cannot be read is listed with why, never fatal to the others.
// byTicket names each build by the ticket it was asked for (a project's tickets) rather than the folder it was read from.
func MeasureSources(sources []Source, byTicket bool, costs Costs) MeasuredBuilds {
	out := MeasuredBuilds{Label: Prediction, Builds: []*Measured{}, NotRead: []NotRead{}, none: len(sources) == 0}
	for _, s := range sources {
		if s.Path == "" {
			why := s.Problem
			if why == "" {
				why = "not found"
			}
			out.NotRead = append(out.NotRead, NotRead{s.Ticket, why})
			continue
		}
		m, err := MeasureOne(s.Path, costs)
		if err != nil {
			out.NotRead = append(out.NotRead, NotRead{s.Ticket, err.Error()})
			continue
		}
		if byTicket {
			m.Ticket = s.Ticket
		}
		out.Builds = append(out.Builds, m)
	}
	for _, n := range out.NotRead {
		if n.Why == NotKept {
			out.NotKept++
		}
	}
	if out.NotKept > 0 {
		out.Covers = fmt.Sprintf("%d finished ticket(s) could not be read: their archives were not kept after cleanup (cleanup.archive). "+
			"This covers the open tickets and the finished ones whose archive was kept.", out.NotKept)
	}
	return out
}
