package report

import (
	"encoding/json/jsontext"

	"mach/internal/station/build/core"
	"mach/internal/station/build/suite"
	"mach/internal/store"
)

// Timing is where the build's time went, from what each step recorded.
type Timing struct {
	StartedAt        *string        `json:"started_at"`
	FinishedAt       string         `json:"finished_at"`
	ElapsedSeconds   *float64       `json:"elapsed_seconds"`
	TestSecondsTotal float64        `json:"test_seconds_total"`
	TestRuns         int            `json:"test_runs"`
	WholeSuiteRuns   int            `json:"whole_suite_runs"`
	NewTestsOnlyRuns int            `json:"new_tests_only_runs"`
	BaselineSeconds  *float64       `json:"baseline_test_seconds"`
	FinalSeconds     *float64       `json:"final_test_seconds"`
	FinalReusedFrom  *string        `json:"final_run_reused_from"`
	NewTestsRunAlone jsontext.Value `json:"new_tests_run_alone"` // build.json's test_file_check, as the test runner wrote it
	Note             string         `json:"note"`
	Steps            []Step         `json:"steps"`
	// Lanes is the lanes part's wall time against its lanes' summed time (lanes_timing); its shape is the lanes commands'.
	Lanes             jsontext.Value `json:"lanes,omitzero"`
	WholeSuiteSeconds *float64       `json:"whole_suite_seconds"`
	FocusedRuns       int            `json:"focused_runs"`
	FocusedSeconds    float64        `json:"focused_seconds"`
	Struggling        []string       `json:"struggling"`
	SuiteMode         string         `json:"suite_mode"`
	Rest              store.Rest     `json:"-"`
}

// Step is one task's step as timed.
type Step struct {
	Task        string     `json:"task"`
	Kind        string     `json:"kind"`
	Loop        *int       `json:"loop"`
	Tests       *string    `json:"tests"` // the run's scope
	TestSeconds *float64   `json:"test_seconds"`
	SinceStep   *float64   `json:"seconds_since_previous_step"`
	Lane        string     `json:"lane,omitzero"`
	Rest        store.Rest `json:"-"`
}

// TimingNote is what the report says of its elapsed time.
const TimingNote = "Elapsed time is the clock from start to finish and includes any time the build sat idle or was resumed later."

// SecondsBetween is the seconds from one record time to another, to a tenth, never below 0; false when either cannot be
// read. 0.38.1: build.py seconds_between.
func SecondsBetween(earlier, later string) (float64, bool) {
	return suite.SecondsBetween(earlier, later)
}

func between(earlier, later string) *float64 {
	if earlier == "" || later == "" {
		return nil
	}
	if s, ok := SecondsBetween(earlier, later); ok {
		return &s
	}
	return nil
}

// joinRecord is the part of the lanes' join record (lanes.join, the landing's) the report reads.
type joinRecord struct {
	FinishedAt string     `json:"finished_at,omitzero"`
	Suite      *joinSuite `json:"suite,omitzero"`
	Rest       store.Rest `json:"-"`
}

type joinSuite struct {
	Passed  bool       `json:"passed"`
	Command string     `json:"command"`
	RanOn   string     `json:"ran_on"`
	Seconds *float64   `json:"seconds"`
	Rest    store.Rest `json:"-"`
}

// joined is build.json's lane record when the lanes were joined, else nil.
func joined(rec *core.Record) *core.Lanes {
	if rec.Lanes != nil && rec.Lanes.State == "joined" {
		return rec.Lanes
	}
	return nil
}

func joinOf(l *core.Lanes) joinRecord {
	var j joinRecord
	core.Decode(l.Join, &j)
	return j
}

// handedAt is when a lane was handed to its builder, from the lane plan's entry.
func handedAt(l *core.Lanes, name string) string {
	var at string
	if e := l.Entry(name); e != nil {
		if raw, ok := e.Rest["handed_at"]; ok {
			core.Decode(raw, &at)
		}
	}
	return at
}

// ComputeTiming is where the build's time went: each step's test time (measured) and the clock since the previous step
// (which includes the builder's work and any idle time), the baseline and final runs, every whole-suite and focused run
// as counted when it ran. With lanes, "since the previous step" is measured within each chain (a lane's from when it was
// handed out, the ticket's own from its previous step or from the join), never across lanes. final is the finish's
// suite run; lanesTiming is the lanes part's timing (lanes_timing), given by the lanes commands, nil without lanes.
// 0.38.1: build.py timing.
func TimingOf(b *core.Build, final Tests, lanesTiming jsontext.Value) Timing {
	rec := b.Record
	now := b.Stamp()
	j := joined(rec)
	var steps []Step
	previous := rec.StartedAt
	chains := map[string]string{}
	for i := range rec.Tasks {
		t := &rec.Tasks[i]
		step := Step{Task: t.ID, Kind: t.Kind, Loop: t.TaskLoop}
		if t.TestRun != nil {
			scope, secs := t.TestRun.Scope, t.TestRun.Seconds
			step.Tests, step.TestSeconds = &scope, &secs
		}
		if j == nil {
			step.SinceStep = between(previous, t.At)
			if t.At != "" {
				previous = t.At
			}
			steps = append(steps, step)
			continue
		}
		chain := ""
		if t.Lane != "" && !t.SetAside && !t.HandedBack {
			chain = t.Lane
		}
		var before string
		if chain != "" {
			before = chains[chain]
			if before == "" {
				before = handedAt(j, chain)
			}
		} else {
			before = previous
			joinAt := joinOf(j).FinishedAt
			if joinAt != "" && t.At != "" && t.At >= joinAt && (before == "" || before < joinAt) {
				before = joinAt
			}
		}
		step.SinceStep = between(before, t.At)
		if chain != "" {
			step.Lane = chain
			if t.At != "" {
				chains[chain] = t.At
			} else {
				chains[chain] = before
			}
		} else if t.At != "" {
			previous = t.At
		}
		steps = append(steps, step)
	}
	if steps == nil {
		steps = []Step{}
	}

	var baseline struct {
		Seconds *float64 `json:"seconds"`
	}
	_, _ = rec.Extra("baseline_run", &baseline)
	var measured []float64
	for _, s := range steps {
		if s.TestSeconds != nil {
			measured = append(measured, *s.TestSeconds)
		}
	}
	var finalSecs *float64
	if final.ReusedFrom == "" {
		s := final.Seconds
		finalSecs = &s
	}
	var extra []float64
	for _, v := range []*float64{baseline.Seconds, finalSecs} {
		if v != nil {
			extra = append(extra, *v)
		}
	}
	total := 0.0
	for _, v := range append(append([]float64{}, measured...), extra...) {
		total += v
	}
	whole, newOnly := 0, 0
	for _, s := range steps {
		if s.Tests != nil && *s.Tests == suite.ScopeWhole {
			whole++
		}
		if s.Tests != nil && *s.Tests == suite.ScopeNew {
			newOnly++
		}
	}
	var started *string
	if rec.StartedAt != "" {
		started = &rec.StartedAt
	}
	var reused *string
	if final.ReusedFrom != "" {
		reused = &final.ReusedFrom
	}
	alone := rec.TestFileCheck
	if len(alone) == 0 || string(alone) == "null" {
		alone = jsontext.Value(`{"trusted":false}`)
	}
	tm := Timing{StartedAt: started, FinishedAt: now, ElapsedSeconds: between(rec.StartedAt, now),
		TestSecondsTotal: core.Round1(total), TestRuns: len(measured) + len(extra), WholeSuiteRuns: whole + len(extra),
		NewTestsOnlyRuns: newOnly, BaselineSeconds: baseline.Seconds, FinalSeconds: finalSecs, FinalReusedFrom: reused,
		NewTestsRunAlone: alone, Note: TimingNote, Steps: steps}
	if j != nil {
		if s := joinOf(j).Suite; s != nil && s.Seconds != nil { // the joined suite run; a finish that reused it did not count it again
			tm.TestSecondsTotal = core.Round1(tm.TestSecondsTotal + *s.Seconds)
			tm.TestRuns++
			tm.WholeSuiteRuns++
		}
		tm.Lanes = lanesTiming
	}
	// 0.36.0: every whole-suite run and every focused run as it was counted when it ran (lanes' runs added at the join).
	if w := rec.WholeSuite; w != nil {
		tm.WholeSuiteRuns = w.Runs
		secs := w.SecondsTotal
		tm.WholeSuiteSeconds = &secs
	}
	if f := rec.TestTime; f != nil {
		tm.FocusedRuns, tm.FocusedSeconds = f.FocusedRuns, core.Round1(f.FocusedSeconds)
	}
	tm.Struggling = suite.StrugglingTasks(rec)
	if tm.Struggling == nil {
		tm.Struggling = []string{}
	}
	tm.SuiteMode = suite.New(b, suite.Hooks{}).SuiteMode()
	return tm
}
