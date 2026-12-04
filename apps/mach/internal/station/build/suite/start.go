package suite

import (
	"fmt"
	"math"
	"strings"

	"mach/internal/station/build/core"
)

// What the start says about the tests: which runners the plan's test files need and whether a focused run can be
// trusted for them, the time limit from now on, and the estimate.

// RunnersSaid is the start's word on the runners.
type RunnersSaid struct {
	Runners map[string]RunnerCheck `json:"runners"`
	Needed  []string               `json:"needed"`
	Note    string                 `json:"note,omitzero"` // one note when steps will run the whole suite because nothing can be trusted
	Fast    bool                   `json:"fast"`          // every runner needed is trusted
}

// RunnersAtStart checks, at the start, each runner the plan's test files need (Python's check is CalibrateTestFile's,
// kept in test_file_check before this runs). 0.38.1: build.py runners_at_start.
func (s *Suite) RunnersAtStart(tasks []core.Task) (RunnersSaid, error) {
	var needed []string
	for _, t := range tasks {
		for _, name := range t.Files {
			if kind := s.TestKind(name, false); kind != "" {
				needed = append(needed, kind)
			}
		}
	}
	needed = sortedSet(needed)
	if needed == nil {
		needed = []string{}
	}
	for _, kind := range needed {
		if _, err := s.RunnerCheck(kind); err != nil {
			return RunnersSaid{}, err
		}
	}
	record := Focused(s.B.Record)
	s.B.Record.Focused = core.Raw(record)
	var untrusted []string
	for _, kind := range needed {
		if !record[kind].Trusted {
			untrusted = append(untrusted, kind)
		}
	}
	trustedAny := false
	for _, c := range record {
		trustedAny = trustedAny || c.Trusted
	}
	said := RunnersSaid{Runners: record, Needed: needed, Fast: len(untrusted) == 0 && trustedAny}
	switch {
	case len(untrusted) > 0:
		var names []string
		for _, kind := range untrusted {
			names = append(names, runnerName(kind))
		}
		said.Note = fmt.Sprintf("No focused run can be trusted for this plan's %s test files, so a step that changes them runs the whole suite. "+
			"To make those steps fast, set %s.", strings.Join(names, ", "), FocusedSetting)
	case !trustedAny:
		said.Note = "No focused run can be trusted in this project, so every step runs the whole suite. To make steps fast, set " + FocusedSetting + "."
	}
	return said, nil
}

// Estimate is build.json's estimate: how long this build should spend on tests, and what the whole suite at every task
// would have cost.
type Estimate struct {
	At                  string  `json:"at"`
	Tasks               int     `json:"tasks"`
	WholeSuiteSeconds   float64 `json:"whole_suite_seconds"`
	ExpectedWholeRuns   int     `json:"expected_whole_runs"`
	ExpectedTestSeconds float64 `json:"expected_test_seconds"`
	OldWaySeconds       float64 `json:"old_way_seconds"`
	Says                string  `json:"says"`
}

// EstimateAtStart is the start's estimate, or nil before a whole run has finished or with no tasks. fast: every runner
// the plan needs is trusted (RunnersSaid.Fast). 0.38.1: build.py estimate_at_start.
func (s *Suite) EstimateAtStart(fast bool) *Estimate {
	rec := s.B.Record
	if rec.WholeSuite == nil || rec.WholeSuite.LastSeconds == nil || len(rec.Tasks) == 0 {
		return nil
	}
	suite := *rec.WholeSuite.LastSeconds
	focused := Focused(rec)
	one := suite
	if checks := trustedSeconds(focused); len(checks) > 0 {
		one = checks[0]
		for _, c := range checks {
			one = max(one, c)
		}
	}
	tests := 0
	for _, t := range rec.Tasks {
		if t.Kind == "test" {
			tests++
		}
	}
	code := len(rec.Tasks) - tests
	lanes := 0
	if rec.Lanes != nil {
		lanes = len(rec.Lanes.Lanes)
	}
	pythonAlone := focused["python"].Trusted
	fixed := 2 // the baseline and the finish, and the join with lanes
	if lanes > 0 {
		fixed++
	}
	perTest := suite
	if pythonAlone {
		perTest = one
	}
	old := suite*float64(fixed+code) + float64(tests)*perTest
	every := s.SuiteMode() == "every-task" || !fast || suite < AlwaysWholeSeconds
	var whole int
	var expected float64
	if every {
		whole, expected = fixed+code, old
	} else {
		working := float64(len(rec.Tasks)) * (AssumedTaskSeconds + one)
		checkpoints := code
		if suite > 0 {
			checkpoints = min(code, int(math.Floor(working/(CheckpointShare*suite))))
		}
		whole = fixed + checkpoints + lanes
		expected = float64(whole)*suite + float64(tests+code-checkpoints)*one
	}
	oldRuns := fixed + code
	if !pythonAlone {
		oldRuns += tests
	}
	how := ", one at every step"
	if !every {
		how = ", the rest on the ticket's own tests"
	}
	says := fmt.Sprintf("%d tasks; one whole run of the tests takes %s, so this build should spend about %s on tests (%d whole run%s%s), "+
		"where running the whole suite at every task would cost about %s (%d whole runs).", len(rec.Tasks), DurationWords(suite),
		DurationWords(expected), whole, plural(whole), how, DurationWords(old), oldRuns)
	return &Estimate{At: s.B.Stamp(), Tasks: len(rec.Tasks), WholeSuiteSeconds: suite, ExpectedWholeRuns: whole,
		ExpectedTestSeconds: core.Round1(expected), OldWaySeconds: core.Round1(old), Says: says}
}

func trustedSeconds(focused map[string]RunnerCheck) []float64 {
	var out []float64
	for _, c := range focused {
		if c.Trusted && c.Seconds != nil {
			out = append(out, *c.Seconds)
		}
	}
	return out
}

// LimitSaid is the start's word on the time limit for one whole run.
type LimitSaid struct {
	LimitSeconds int    `json:"limit_seconds"`
	SetBy        string `json:"set_by"`
	Warning      string `json:"warning,omitzero"` // the baseline came near the limit
}

// LimitAtStart records the limit for one whole run from now on (whole_suite.limit_seconds) and says it, with a warning
// when the baseline came near it. 0.38.1: build.py limit_at_start.
func (s *Suite) LimitAtStart(baseline *Run) LimitSaid {
	limit := s.LimitAfterBaseline(baseline.Seconds)
	s.B.Record.Whole().LimitSeconds = &limit
	said := LimitSaid{LimitSeconds: limit, SetBy: "three times the baseline, and never under 300 seconds (audit.timeouts.test is not set)"}
	if s.SetTestLimit() > 0 {
		said.SetBy = "audit.timeouts.test"
	}
	if baseline.Seconds > LimitWarningShare*float64(limit) {
		said.Warning = fmt.Sprintf("The baseline took %s, %d%% of the %d-second limit for one whole run, so a slower run may be stopped by it: "+
			"set audit.timeouts.test in .factory/config.json higher (to %d seconds, say).", DurationWords(baseline.Seconds),
			int(math.RoundToEven(100*baseline.Seconds/float64(limit))), limit, MoreTime(float64(limit), baseline.Seconds))
	}
	return said
}
