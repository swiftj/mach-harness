package lanes

import (
	"fmt"
	"strings"

	"mach/internal/num"
)

// Duration is seconds as a person reads them: "42 s", "3 min 05 s", "1 h 02 min"; "not recorded" for none.
func Duration(seconds *float64) string {
	if seconds == nil {
		return "not recorded"
	}
	total := num.Whole(*seconds)
	if total < 60 {
		return fmt.Sprintf("%d s", total)
	}
	minutes, secs := total/60, total%60
	if minutes < 60 {
		return fmt.Sprintf("%d min %02d s", minutes, secs)
	}
	return fmt.Sprintf("%d h %02d min", minutes/60, minutes%60)
}

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func ratio(base *float64, value float64) string {
	if base == nil || *base == 0 || value <= 0 {
		return "-"
	}
	return fmt.Sprintf("%.1fx", *base/value)
}

// DescribePlan is a lane plan in words, each line indented two spaces.
func DescribePlan(p Plan, tasks int) []string {
	part, longest := 0, 0
	for _, lane := range p.Lanes {
		part += len(lane.Tasks)
		longest = max(longest, len(lane.Tasks))
	}
	out := []string{
		fmt.Sprintf("  Tasks: %d (%d before the lanes, %d in the lanes part, %d after).", tasks, len(p.Before), part, len(p.After)),
		fmt.Sprintf("  Lanes: %d. Longest lane: %s.", len(p.Lanes), plural(longest, "task")),
	}
	if len(p.Lanes) <= 1 {
		if part > 1 {
			if p.SingleReason != nil {
				out = append(out, "  One lane: "+*p.SingleReason)
			} else {
				out = append(out, "  One lane.")
			}
			switch {
			case len(p.Ties) > 0:
				out = append(out, "  The files that tie the tasks together, most-shared first:")
				for _, tie := range p.Ties[:min(10, len(p.Ties))] {
					names := strings.Join(tie.Tasks[:min(12, len(tie.Tasks))], ", ")
					if len(tie.Tasks) > 12 {
						names += ", ..."
					}
					out = append(out, fmt.Sprintf("    %s: %d tasks (%s)", tie.File, len(tie.Tasks), names))
				}
				if len(p.Ties) > 10 {
					out = append(out, fmt.Sprintf("    and %d more files", len(p.Ties)-10))
				}
			case p.SingleReason == nil:
				out = append(out, "  No file ties the tasks together; requirements or 'after' do, listed below.")
			}
		}
	} else {
		for _, lane := range p.Lanes {
			out = append(out, fmt.Sprintf("    %s: %s (%s; %s)", lane.Lane, strings.Join(lane.Tasks, ", "), plural(len(lane.Tasks), "task"), plural(len(lane.Files), "file")))
		}
	}
	if len(p.JoinedBecause) > 0 {
		out = append(out, "  Why tasks were joined:")
		for _, j := range p.JoinedBecause[:min(40, len(p.JoinedBecause))] {
			out = append(out, "    "+j.Why)
		}
		if len(p.JoinedBecause) > 40 {
			out = append(out, fmt.Sprintf("    and %d more", len(p.JoinedBecause)-40))
		}
	}
	return out
}

// Describe is one measured build in words.
func Describe(m *Measured) []string {
	out := []string{fmt.Sprintf("%s (from the %s %s)", m.Ticket, m.From, m.Source)}
	out = append(out, DescribePlan(m.Plan, m.Tasks)...)
	if len(m.RevisionTasksLeftOut) > 0 {
		out = append(out, fmt.Sprintf("  Revision tasks left out: %s (revisions never run in lanes).", strings.Join(m.RevisionTasksLeftOut, ", ")))
	}
	p := m.Prediction
	if r := p.Recorded; r != nil {
		out = append(out, fmt.Sprintf("  Build time recorded: %s elapsed, from start to finish (it includes any time the build sat idle).", Duration(r.ElapsedSeconds)))
		line := "  Test runs: " + Duration(r.TestSecondsTotal)
		if r.TestShare != nil {
			line += fmt.Sprintf(", %.0f%% of it", *r.TestShare*100)
		}
		if r.TestRuns != nil {
			line += fmt.Sprintf(", in %d runs.", *r.TestRuns)
		} else {
			line += "."
		}
		out = append(out, line)
		if r.RevisionRoundsLeftOut {
			out = append(out, fmt.Sprintf("  First round, start to its last task: %s. Revision rounds are left out of the estimates.", Duration(r.FirstRoundSeconds)))
		}
		if len(r.Tasks) > 0 {
			out = append(out, "  Per task (time since the previous step, of which test runs):")
			for _, e := range r.Tasks {
				where := "-"
				switch {
				case e.Lane != nil:
					where = *e.Lane
				case e.Part != nil:
					where = *e.Part
				case !e.FirstRound:
					where = "revision"
				}
				kind := ""
				if e.Kind != nil {
					kind = *e.Kind
				}
				out = append(out, fmt.Sprintf("    %-8s %-8s %-7s %14s   tests %s", e.Task, kind, where, Duration(e.Seconds), Duration(e.TestSeconds)))
			}
		}
	}
	for _, note := range p.NotRecorded {
		out = append(out, "  Not recorded: "+note)
	}
	switch {
	case p.OneLane:
		out = append(out, "  Lanes would not change this build: the plan as written is one lane.")
	case len(p.Estimates) > 0:
		in := p.Inputs
		out = append(out, "  "+Prediction+" The same build in lanes, from these numbers:",
			fmt.Sprintf("    reading the ground again (G): %s, from %s", Duration(in.GroundSeconds), in.GroundFrom),
			fmt.Sprintf("    the joined suite run (S): %s, from %s", Duration(in.SuiteSeconds), in.SuiteFrom),
			fmt.Sprintf("    making the worktrees (W): %s per batch, %s", Duration(&in.WorktreeSeconds), in.WorktreeFrom),
			fmt.Sprintf("    landing (J): %s, %s", Duration(&in.LandingSeconds), in.LandingFrom),
			"    not counted: "+in.NotCounted)
		base := p.Recorded.BaseSeconds
		for _, e := range p.Estimates {
			if e.LanesUsed < e.LanesAtOnce {
				out = append(out, fmt.Sprintf("    %d lanes at once: the same as %d, as the plan has %d lanes.", e.LanesAtOnce, e.LanesUsed, e.LanesUsed))
				continue
			}
			low, high := ratio(base, e.SecondsTestsAlone), ratio(base, e.SecondsTestsShared)
			speed := low
			if low != high {
				speed = low + " to " + high
			}
			line := fmt.Sprintf("    %d lanes at once: about %s if test runs do not slow each other, about %s if they share the machine (%s as fast as the %s recorded)",
				e.LanesAtOnce, Duration(&e.SecondsTestsAlone), Duration(&e.SecondsTestsShared), speed, Duration(base))
			if e.Batches > 1 {
				line += fmt.Sprintf(", in %d batches", e.Batches)
			}
			out = append(out, line+".")
		}
	}
	return out
}

// Table is the measured builds side by side, then the tickets that could not be read.
func Table(measured []*Measured, failures []Source) []string {
	out := []string{fmt.Sprintf("%-18s %5s %5s %7s %14s %5s   %-24s %-24s %-24s", "ticket", "tasks", "lanes", "longest", "recorded", "tests", "2 at once", "3 at once", "4 at once")}
	for _, m := range measured {
		p := m.Prediction
		var base, share *float64
		if p.Recorded != nil {
			base, share = p.Recorded.BaseSeconds, p.Recorded.TestShare
		}
		byK := map[int]AtOnceIs{}
		for _, e := range p.Estimates {
			byK[e.LanesAtOnce] = e
		}
		var cells []string
		for _, k := range AtOnce {
			e, ok := byK[k]
			switch {
			case p.OneLane:
				cells = append(cells, "one lane: no change")
			case !ok:
				cells = append(cells, "not recorded")
			default:
				cells = append(cells, Duration(&e.SecondsTestsAlone)+" - "+Duration(&e.SecondsTestsShared))
			}
		}
		shareText := "-"
		if share != nil {
			shareText = fmt.Sprintf("%.0f%%", *share*100)
		}
		line := fmt.Sprintf("%-18s %5d %5d %7d %14s %5s   ", clip18(m.Ticket), m.Tasks, p.Lanes, p.LongestLaneTasks, Duration(base), shareText)
		for i, c := range cells {
			if i > 0 {
				line += " "
			}
			line += fmt.Sprintf("%-24s", c)
		}
		out = append(out, line)
	}
	for _, f := range failures {
		out = append(out, fmt.Sprintf("%-18s not read: %s", clip18(f.Ticket), f.Problem))
	}
	return append(out, "Recorded is the build's elapsed time (its first round when it had revisions). Each 'at once' column is an estimate from recorded "+
		"numbers, not a promise: test runs not slowing each other - sharing the machine.")
}

func clip18(s string) string {
	if r := []rune(s); len(r) > 18 {
		return string(r[:18])
	}
	return s
}
