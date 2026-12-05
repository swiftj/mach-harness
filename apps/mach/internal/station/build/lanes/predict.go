package lanes

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"mach/internal/num"
)

// Prediction is the label every estimate carries.
const Prediction = "Estimate from recorded numbers, not a promise."

// AtOnce are the numbers of lanes at once an estimate is made for; and the costs no build records, assumed.
var AtOnce = []int{2, 3, 4}

const (
	AssumedWorktreeSeconds = 30.0
	AssumedLandingSeconds  = 30.0
)

// Step is one task's work as lanes would run it: its writing time and its test run.
type Step struct{ Writing, Testing float64 }

// Wall is the wall time of lanes that start together, each its tasks in order (design 11.2). With sharedTests false a
// test run takes its recorded time; with it true a test run is slowed by the number of lanes still running at that
// moment, so once the short lanes are done the long one runs alone. Writing time is never slowed. 0.38.1: lanes_wall.
func Wall(lanes [][]Step, sharedTests bool) float64 {
	var queues [][]Step
	for _, lane := range lanes {
		if len(lane) == 0 {
			continue
		}
		q := make([]Step, len(lane))
		for i, s := range lane {
			q[i] = Step{max(s.Writing, 0), max(s.Testing, 0)}
		}
		queues = append(queues, q)
	}
	type state struct {
		at               int
		writing, testing float64
	}
	running := make([]state, len(queues))
	live := make([]int, len(queues))
	for k, q := range queues {
		running[k] = state{0, q[0].Writing, q[0].Testing}
		live[k] = k
	}
	const eps = 1e-9
	clock := 0.0
	for len(live) > 0 {
		// Finish zero-length phases and tasks before measuring a step.
		var still []int
		for _, k := range live {
			s := &running[k]
			done := false
			for s.writing <= eps && s.testing <= eps {
				s.at++
				if s.at >= len(queues[k]) {
					done = true
					break
				}
				s.writing, s.testing = queues[k][s.at].Writing, queues[k][s.at].Testing
			}
			if !done {
				still = append(still, k)
			}
		}
		live = still
		if len(live) == 0 {
			break
		}
		c := 1.0
		if sharedTests {
			c = float64(len(live))
		}
		dt := math.Inf(1)
		for _, k := range live {
			step := running[k].testing * c
			if running[k].writing > eps {
				step = running[k].writing
			}
			dt = min(dt, step)
		}
		clock += dt
		for _, k := range live {
			s := &running[k]
			if s.writing > eps {
				s.writing = max(s.writing-dt, 0)
			} else {
				s.testing = max(s.testing-dt/c, 0)
			}
		}
	}
	return clock
}

// Estimate is the design's formula for one build in lanes: fixed + per batch (W + G + the batch's wall time) + J + S.
type Estimate struct {
	Seconds          float64 `json:"seconds"`
	Batches          int     `json:"batches"`
	LanesWallSeconds float64 `json:"lanes_wall_seconds"`
}

// EstimateOf works the formula out. fixed is everything that stays sequential (the first reading of the ground, the
// tasks before and after the lanes, the start and the finish). Lanes run at most atOnce together, in batches in lane
// order, each batch waited for before the next. Each batch makes its worktrees (W) and its builders read the ground
// again (G), at the same time. 0.38.1: lanes.py estimate.
func EstimateOf(fixed float64, lanes [][]Step, atOnce int, sharedTests bool, ground, worktree, landing, suite float64) Estimate {
	atOnce = max(atOnce, 1)
	walls, batches := 0.0, 0
	for k := 0; k < len(lanes); k += atOnce {
		walls += Wall(lanes[k:min(k+atOnce, len(lanes))], sharedTests)
		batches++
	}
	total := fixed + walls + float64(batches)*(worktree+ground) + landing + suite
	return Estimate{Seconds: round1(total), Batches: batches, LanesWallSeconds: round1(walls)}
}

func round1(x float64) float64 { return num.Round(x, 1) }

// ---------------------------------------------------------------- the build report as measure reads it

// Report is what Predict reads of a build-report.json. Its numbers are read leniently: a value that is not a number
// at or above zero counts as not recorded, never as an error, because a report is read to estimate, not to judge.
type Report struct {
	Timing *Timing `json:"timing"`
}

// Timing is a build report's timing.
type Timing struct {
	ElapsedSeconds      Number      `json:"elapsed_seconds"`
	TestSecondsTotal    Number      `json:"test_seconds_total"`
	TestRuns            Number      `json:"test_runs"`
	BaselineTestSeconds Number      `json:"baseline_test_seconds"`
	FinalTestSeconds    Number      `json:"final_test_seconds"`
	Steps               []TimedStep `json:"steps"`
}

// TimedStep is one step of a build report's timing.
type TimedStep struct {
	Task                     Text   `json:"task"`
	Kind                     Text   `json:"kind"`
	Loop                     Number `json:"loop"`
	Tests                    Text   `json:"tests"`
	TestSeconds              Number `json:"test_seconds"`
	SecondsSincePreviousStep Number `json:"seconds_since_previous_step"`
}

// Number is a JSON value read as a number when it is one at or above zero. Set says the field held anything but null.
type Number struct {
	Value float64
	OK    bool
	Set   bool
}

func (n *Number) UnmarshalJSON(data []byte) error {
	text := strings.TrimSpace(string(data))
	*n = Number{Set: text != "null"}
	if v, err := strconv.ParseFloat(text, 64); err == nil && v >= 0 && !strings.HasPrefix(text, "\"") {
		n.Value, n.OK = v, true
	}
	return nil
}

func (n Number) ptr() *float64 {
	if !n.OK {
		return nil
	}
	v := n.Value
	return &v
}

// Text is a JSON value read as text: a string as it is, a number as written, anything else empty.
type Text struct {
	Value string
	Set   bool
}

func (t *Text) UnmarshalJSON(data []byte) error {
	text := strings.TrimSpace(string(data))
	*t = Text{Set: text != "null"}
	var s string
	if json.Unmarshal(data, &s) == nil {
		t.Value = s
	} else if _, err := strconv.ParseFloat(text, 64); err == nil {
		t.Value = text
	}
	return nil
}

// ReadReport reads a build report's text; one that is not a JSON object is nil.
func ReadReport(data []byte) *Report {
	var probe map[string]jsontext.Value
	if json.Unmarshal(data, &probe) != nil || probe == nil || len(probe) == 0 {
		return nil
	}
	var r Report
	if raw, ok := probe["timing"]; ok {
		var t Timing
		if json.Unmarshal(raw, &t) == nil {
			r.Timing = &t
		}
	}
	return &r
}

func firstRound(s TimedStep) bool {
	return !strings.HasPrefix(s.Task.Value, "R") && (!s.Loop.Set || s.Loop.OK && s.Loop.Value == 0)
}

// ---------------------------------------------------------------- the prediction

// Predicted is what a past build took, and what the same build would have taken in lanes.
type Predicted struct {
	Label            string     `json:"label"`
	OneLane          bool       `json:"one_lane"`
	Lanes            int        `json:"lanes"`
	LongestLaneTasks int        `json:"longest_lane_tasks"`
	Recorded         *Recorded  `json:"recorded"`
	Inputs           *Inputs    `json:"inputs"`
	Estimates        []AtOnceIs `json:"estimates"`
	NotRecorded      []string   `json:"not_recorded"`
}

// Recorded is what the build recorded.
type Recorded struct {
	ElapsedSeconds        *float64   `json:"elapsed_seconds"`
	TestSecondsTotal      *float64   `json:"test_seconds_total"`
	TestShare             *float64   `json:"test_share"`
	TestRuns              *int       `json:"test_runs"`
	RevisionRoundsLeftOut bool       `json:"revision_rounds_left_out"`
	FirstRoundSeconds     *float64   `json:"first_round_seconds"`
	BaseSeconds           *float64   `json:"base_seconds"`
	BaseIs                string     `json:"base_is"`
	Tasks                 []TaskTime `json:"tasks"`
}

// TaskTime is one recorded step.
type TaskTime struct {
	Task           string   `json:"task"`
	Kind           *string  `json:"kind"`
	Part           *string  `json:"phase"`
	Lane           *string  `json:"lane"`
	FirstRound     bool     `json:"first_round"`
	Seconds        *float64 `json:"seconds"`
	TestSeconds    *float64 `json:"test_seconds"`
	WritingSeconds *float64 `json:"writing_seconds"`
}

// Inputs are the numbers an estimate is made from, and where each came from.
type Inputs struct {
	GroundSeconds   *float64 `json:"ground_seconds"`
	GroundFrom      string   `json:"ground_from"`
	SuiteSeconds    *float64 `json:"suite_seconds"`
	SuiteFrom       string   `json:"suite_from"`
	WorktreeSeconds float64  `json:"worktree_seconds"`
	WorktreeFrom    string   `json:"worktree_from"`
	LandingSeconds  float64  `json:"landing_seconds"`
	LandingFrom     string   `json:"landing_from"`
	NotCounted      string   `json:"not_counted"`
}

// AtOnceIs is the estimate for one number of lanes at once.
type AtOnceIs struct {
	LanesAtOnce              int     `json:"lanes_at_once"`
	LanesUsed                int     `json:"lanes_used"`
	Batches                  int     `json:"batches"`
	SecondsTestsAlone        float64 `json:"seconds_tests_alone"`
	SecondsTestsShared       float64 `json:"seconds_tests_shared"`
	SavingSecondsTestsAlone  float64 `json:"saving_seconds_tests_alone"`
	SavingSecondsTestsShared float64 `json:"saving_seconds_tests_shared"`
}

// Costs are the two costs no build records: making one batch's worktrees and landing. Nil for the assumed ones.
type Costs struct {
	WorktreeSeconds *float64
	LandingSeconds  *float64
}

func median(values []float64) (float64, bool) {
	if len(values) == 0 {
		return 0, false
	}
	ordered := slices.Clone(values)
	slices.Sort(ordered)
	middle := len(ordered) / 2
	if len(ordered)%2 == 1 {
		return ordered[middle], true
	}
	return (ordered[middle-1] + ordered[middle]) / 2, true
}

func some(v float64) *float64 { return &v }

func str(s string) *string { return &s }

// Predict is what the build in the report took, and what the same build would have taken in lanes, from its recorded
// steps. Recorded: the build's elapsed time, its test time, and each task's time (the clock since the previous step,
// and the test run's seconds); a task's writing time is its time less its test time. Taken from those numbers: S, one
// whole-suite run (the median of the recorded whole-suite runs), and G, one reading of the ground (the first task's
// time, less the start's baseline run, beyond the median of the other first-round tasks). Not recorded by any build, so
// assumed and labelled: W, making the worktrees of one batch, and J, landing. Anything missing is reported as not
// recorded, and nothing is estimated from it. 0.38.1: lanes.py predict.
func Predict(lanePlan Plan, report *Report, costs Costs) Predicted {
	worktree, landing := AssumedWorktreeSeconds, AssumedLandingSeconds
	if costs.WorktreeSeconds != nil {
		worktree = *costs.WorktreeSeconds
	}
	if costs.LandingSeconds != nil {
		landing = *costs.LandingSeconds
	}
	var partIDs []string
	laneOf, partOf := map[string]string{}, map[string]string{}
	longest := 0
	for _, id := range lanePlan.Before {
		partOf[id] = "before"
	}
	for _, id := range lanePlan.After {
		partOf[id] = "after"
	}
	for _, lane := range lanePlan.Lanes {
		longest = max(longest, len(lane.Tasks))
		for _, id := range lane.Tasks {
			partIDs = append(partIDs, id)
			laneOf[id], partOf[id] = lane.Lane, "lanes"
		}
	}
	out := Predicted{Label: Prediction, OneLane: len(lanePlan.Lanes) <= 1, Lanes: len(lanePlan.Lanes), LongestLaneTasks: longest,
		Estimates: []AtOnceIs{}, NotRecorded: []string{}}
	if report == nil || report.Timing == nil {
		out.NotRecorded = append(out.NotRecorded, "The build report has no timing, so the build's time is not recorded.")
		return out
	}
	timing := report.Timing
	elapsed, testsTotal := timing.ElapsedSeconds.ptr(), timing.TestSecondsTotal.ptr()
	revisions := false
	for _, s := range timing.Steps {
		revisions = revisions || !firstRound(s)
	}
	var perTask []TaskTime
	byTask := map[string]TaskTime{}
	var wholeSuite []float64
	for _, s := range timing.Steps {
		seconds, testSeconds := s.SecondsSincePreviousStep.ptr(), s.TestSeconds.ptr()
		if testSeconds == nil && !s.Tests.Set && !s.TestSeconds.Set {
			testSeconds = some(0) // no test run at this step
		}
		entry := TaskTime{Task: s.Task.Value, FirstRound: firstRound(s), Seconds: seconds, TestSeconds: testSeconds}
		if s.Kind.Set {
			entry.Kind = str(s.Kind.Value)
		}
		if p, ok := partOf[entry.Task]; ok {
			entry.Part = str(p)
		}
		if l, ok := laneOf[entry.Task]; ok {
			entry.Lane = str(l)
		}
		if seconds != nil && testSeconds != nil {
			entry.WritingSeconds = some(round1(max(*seconds-*testSeconds, 0)))
		}
		perTask = append(perTask, entry)
		if _, seen := byTask[entry.Task]; !seen {
			byTask[entry.Task] = entry
		}
		if s.Tests.Value == "whole suite" && testSeconds != nil && *testSeconds != 0 {
			wholeSuite = append(wholeSuite, *testSeconds)
		}
	}
	var first []TaskTime
	for _, e := range perTask {
		if e.FirstRound {
			first = append(first, e)
		}
	}
	var firstTotal *float64
	if len(first) > 0 {
		sum, all := 0.0, true
		for _, e := range first {
			if e.Seconds == nil {
				all = false
				break
			}
			sum += *e.Seconds
		}
		if all {
			firstTotal = some(sum)
		}
	}
	base, baseIs := elapsed, "elapsed"
	if revisions {
		base, baseIs = firstTotal, "first round"
	}
	rec := &Recorded{ElapsedSeconds: elapsed, TestSecondsTotal: testsTotal, RevisionRoundsLeftOut: revisions, FirstRoundSeconds: firstTotal,
		BaseSeconds: base, BaseIs: baseIs, Tasks: perTask}
	if rec.Tasks == nil {
		rec.Tasks = []TaskTime{}
	}
	if elapsed != nil && *elapsed != 0 && testsTotal != nil {
		rec.TestShare = some(num.Round(*testsTotal/(*elapsed), 3))
	}
	if timing.TestRuns.OK && timing.TestRuns.Value == math.Trunc(timing.TestRuns.Value) {
		n := int(timing.TestRuns.Value)
		rec.TestRuns = &n
	}
	out.Recorded = rec
	if elapsed == nil {
		out.NotRecorded = append(out.NotRecorded, "The build's elapsed time is not recorded.")
	}
	if testsTotal == nil {
		out.NotRecorded = append(out.NotRecorded, "The build's total test time is not recorded.")
	}
	if out.OneLane {
		return out
	}

	var missing []string
	for _, id := range partIDs {
		e, ok := byTask[id]
		if !ok || e.Seconds == nil || e.TestSeconds == nil {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		names := strings.Join(missing[:min(8, len(missing))], ", ")
		if len(missing) > 8 {
			names += fmt.Sprintf(" and %d more", len(missing)-8)
		}
		out.NotRecorded = append(out.NotRecorded, "Task times are not recorded for "+names+", so no estimate is made.")
	}
	if base == nil {
		round := ""
		if revisions {
			round = " for its first round"
		}
		out.NotRecorded = append(out.NotRecorded, "The build's time is not recorded"+round+", so no estimate is made.")
	}

	suiteFrom := "the median of the build's recorded whole-suite runs"
	var suite *float64
	if m, ok := median(wholeSuite); ok {
		suite = some(m)
	} else if timing.FinalTestSeconds.OK {
		suite, suiteFrom = timing.FinalTestSeconds.ptr(), "the finish's recorded suite run"
	} else if timing.BaselineTestSeconds.OK {
		suite, suiteFrom = timing.BaselineTestSeconds.ptr(), "the start's recorded suite run"
	}
	if suite == nil {
		suiteFrom = "not recorded"
		out.NotRecorded = append(out.NotRecorded, "No whole-suite run time is recorded, so the joined suite run cannot be estimated.")
	}

	var ground *float64
	groundFrom := "not recorded"
	var rest []float64
	if len(first) > 1 {
		for _, e := range first[1:] {
			if e.Seconds != nil {
				rest = append(rest, *e.Seconds)
			}
		}
	}
	if len(first) > 0 && first[0].Seconds != nil && len(rest) > 0 {
		baseline := 0.0
		if timing.BaselineTestSeconds.OK {
			baseline = timing.BaselineTestSeconds.Value
		}
		m, _ := median(rest)
		ground = some(round1(max(*first[0].Seconds-baseline-m, 0)))
		groundFrom = "the first task's time, less the start's baseline run, beyond the median task"
	} else {
		out.NotRecorded = append(out.NotRecorded, "The time to read the ground cannot be told apart from the first task, so no estimate is made.")
	}
	out.Inputs = &Inputs{GroundSeconds: ground, GroundFrom: groundFrom, SuiteSeconds: suite, SuiteFrom: suiteFrom,
		WorktreeSeconds: worktree, WorktreeFrom: "assumed per batch of lanes; no build has recorded it",
		LandingSeconds: landing, LandingFrom: "assumed; no build has recorded it",
		NotCounted: "Anything the test command needs that Git does not hold (installed packages, node_modules) made again in each lane."}
	if costs.WorktreeSeconds != nil {
		out.Inputs.WorktreeFrom = "given"
	}
	if costs.LandingSeconds != nil {
		out.Inputs.LandingFrom = "given"
	}
	if len(missing) > 0 || base == nil || suite == nil || ground == nil {
		return out
	}

	fixed := *base
	for _, id := range partIDs {
		fixed -= *byTask[id].Seconds
	}
	var chains [][]Step
	for _, lane := range lanePlan.Lanes {
		var chain []Step
		for _, id := range lane.Tasks {
			chain = append(chain, Step{*byTask[id].WritingSeconds, *byTask[id].TestSeconds})
		}
		chains = append(chains, chain)
	}
	for _, k := range AtOnce {
		used := min(k, len(lanePlan.Lanes))
		low := EstimateOf(fixed, chains, used, false, *ground, worktree, landing, *suite)
		high := EstimateOf(fixed, chains, used, true, *ground, worktree, landing, *suite)
		out.Estimates = append(out.Estimates, AtOnceIs{LanesAtOnce: k, LanesUsed: used, Batches: low.Batches,
			SecondsTestsAlone: low.Seconds, SecondsTestsShared: high.Seconds,
			SavingSecondsTestsAlone: round1(*base - low.Seconds), SavingSecondsTestsShared: round1(*base - high.Seconds)})
	}
	return out
}
