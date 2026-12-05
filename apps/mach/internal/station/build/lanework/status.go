package lanework

import (
	"encoding/json/jsontext"
	"fmt"
	"slices"
	"strings"

	"mach/internal/num"
	"mach/internal/station/build/core"
	"mach/internal/station/build/report"
	"mach/internal/station/build/suite"
)

// LaneSaid is one lane as the lanes command says it.
type LaneSaid struct {
	Lane       string   `json:"lane"`
	Tasks      []string `json:"tasks"`
	Files      []string `json:"files"`
	Status     string   `json:"status"`
	Done       int      `json:"done"`
	Workdir    *string  `json:"workdir"`
	Branch     *string  `json:"branch"`
	Live       bool     `json:"live"`
	LastStepAt *string  `json:"last_step_at"`
}

// LanesAnswer is where the lanes stand (the lanes command).
type LanesAnswer struct {
	TicketID string     `json:"ticket_id"`
	State    string     `json:"state"` // "none", "planned", "open", "joined", "sequential"
	Setting  *int       `json:"setting,omitzero"`
	Fork     *string    `json:"fork,omitzero"`
	Ready    *bool      `json:"ready,omitzero"`
	Before   []string   `json:"before,omitzero"`
	After    []string   `json:"after,omitzero"`
	Lanes    []LaneSaid `json:"lanes"`
	Why      *string    `json:"why"`
	Next     string     `json:"next,omitzero"`
}

// Words is the answer for a person.
func (a *LanesAnswer) Words() string {
	if a.State == "none" {
		return deref0(a.Why)
	}
	out := []string{fmt.Sprintf("The lanes of %s are %s.", a.TicketID, a.State)}
	for _, l := range a.Lanes {
		live := ""
		if l.Live {
			live = ", its builder at work"
		}
		out = append(out, fmt.Sprintf("  %s: %s, %d of %d done (%s)%s", l.Lane, l.Status, l.Done, len(l.Tasks), strings.Join(l.Tasks, ", "), live))
	}
	if a.Why != nil && *a.Why != "" {
		out = append(out, *a.Why)
	}
	return strings.Join(append(out, "Next: "+a.Next), "\n")
}

// Lanes is where the ticket's lanes stand: each lane, how far it is, whether its builder is at work, and what the line
// does next. 0.38.1: build.py cmd_lanes.
func Lanes(b *core.Build) (*LanesAnswer, error) {
	if err := b.RequireStarted(); err != nil {
		return nil, err
	}
	l := Record(b)
	if l == nil {
		why := "This build has no lanes: its plan is built one task at a time."
		return &LanesAnswer{TicketID: b.ID, State: "none", Lanes: []LaneSaid{}, Why: &why}, nil
	}
	minutes := core.ClaimLimit(b.Config)
	now := b.Now()
	a := &LanesAnswer{TicketID: b.ID, State: l.State, Setting: &l.Setting, Fork: l.Fork, Before: orEmpty(l.Plan.Before), After: orEmpty(l.Plan.After),
		Lanes: []LaneSaid{}}
	var why string
	if restGet(l.Rest, "why", &why) {
		a.Why = &why
	}
	for i := range l.Lanes {
		e := &l.Lanes[i]
		lane, err := b.Lane(e.Lane)
		if err != nil {
			return nil, err
		}
		last := lane.Record.LastStepAt
		if last == "" {
			last = lane.Record.HandedAt
		}
		said := LaneSaid{Lane: e.Lane, Tasks: e.Tasks, Files: orEmpty(e.Files), Status: LaneStatus(b, e), Done: lane.Record.DoneCount(),
			Branch: strOr(e.Branch), Live: lane.Record.Status == "open" && fresh(last, minutes, now), LastStepAt: strOr(lane.Record.LastStepAt)}
		if isDir(lane.Work()) {
			said.Workdir = str(lane.Work())
		}
		a.Lanes = append(a.Lanes, said)
	}
	beforeDone := true
	for _, t := range b.Record.Tasks {
		if slices.Contains(l.Plan.Before, t.ID) && !t.Done() {
			beforeDone = false
		}
	}
	ready := l.State == "planned" && beforeDone
	a.Ready = &ready
	open := fmt.Sprintf("%s lanes-open %s --holder <holder>", b.Command(), b.ID)
	switch l.State {
	case "planned":
		a.Next = fmt.Sprintf("%s next %s", b.Command(), b.ID)
		if beforeDone {
			a.Next = open
		}
	case "open":
		a.Next = fmt.Sprintf("%s join %s", b.Command(), b.ID)
		for _, s := range a.Lanes {
			if s.Status != "done" && s.Status != "handed-back" {
				a.Next = open
			}
		}
	default:
		a.Next = fmt.Sprintf("%s next %s", b.Command(), b.ID)
	}
	return a, nil
}

// LaneTiming is one lane's times (design 13.1).
type LaneTiming struct {
	Lane            string   `json:"lane"`
	Status          string   `json:"status"`
	StartedAt       *string  `json:"started_at"`
	FinishedAt      *string  `json:"finished_at"`
	ElapsedSeconds  *float64 `json:"elapsed_seconds"`
	TestSeconds     *float64 `json:"test_seconds"`
	WorktreeSeconds *float64 `json:"worktree_seconds"`
}

// Timing is the lanes part's wall time against the sum of its lanes' times, and the fixed costs, each measured.
type Timing struct {
	WallSeconds        *float64     `json:"wall_seconds"`
	SummedLaneSeconds  float64      `json:"summed_lane_seconds"`
	Ratio              *float64     `json:"ratio"`
	WorktreeSeconds    float64      `json:"worktree_seconds"`
	LandingSeconds     *float64     `json:"landing_seconds"`
	JoinedSuiteSeconds *float64     `json:"joined_suite_seconds"`
	Lanes              []LaneTiming `json:"lanes"`
	Note               string       `json:"note"`
}

// LanesTiming is the joined lanes' timing as build-report.json's timing.lanes holds it (TimingOf), or nil when the
// lanes were not joined.
func LanesTiming(b *core.Build) jsontext.Value {
	l := Record(b)
	if l == nil || l.State != "joined" {
		return nil
	}
	return core.Raw(TimingOf(l))
}

// TimingOf is design 13.1: the lanes part's wall time against the sum of its lanes' times, and the fixed costs, each
// measured. 0.38.1: build.py lanes_timing.
func TimingOf(l *core.Lanes) Timing {
	t := Timing{Lanes: []LaneTiming{}, Note: "Wall time is from opening the lanes to the last lane done; the summed time adds each lane's own time, first " +
		"to last station call. The summed time is not what a build one task at a time would have taken, which was not run (it would have read the " +
		"ground once and run its tests alone). The measured facts are this ratio for the lanes part and the build's elapsed time; nothing is " +
		"claimed beyond them."}
	last := ""
	for i := range l.Lanes {
		e := &l.Lanes[i]
		var start, finished string
		if !restGet(e.Rest, "started_at", &start) || start == "" {
			restGet(e.Rest, "handed_at", &start)
		}
		restGet(e.Rest, "finished_at", &finished)
		item := LaneTiming{Lane: e.Lane, Status: e.Status, StartedAt: strOr(start), FinishedAt: strOr(finished)}
		var testSecs, worktreeSecs float64
		if restGet(e.Rest, "test_seconds", &testSecs) {
			item.TestSeconds = &testSecs
		}
		if restGet(e.Rest, "worktree_seconds", &worktreeSecs) {
			item.WorktreeSeconds = &worktreeSecs
			t.WorktreeSeconds += worktreeSecs
		}
		if start != "" && finished != "" {
			if secs, ok := suite.SecondsBetween(start, finished); ok {
				item.ElapsedSeconds = &secs
				t.SummedLaneSeconds += secs
			}
		}
		if finished > last {
			last = finished
		}
		t.Lanes = append(t.Lanes, item)
	}
	t.SummedLaneSeconds, t.WorktreeSeconds = core.Round1(t.SummedLaneSeconds), core.Round1(t.WorktreeSeconds)
	if l.OpenedAt != "" && last != "" {
		if wall, ok := suite.SecondsBetween(l.OpenedAt, last); ok {
			t.WallSeconds = &wall
			if wall != 0 {
				ratio := num.Round(t.SummedLaneSeconds/wall, 2)
				t.Ratio = &ratio
			}
		}
	}
	if j := joinOf(l); j != nil {
		t.LandingSeconds = j.LandingSeconds
		if j.Suite != nil {
			secs := j.Suite.Seconds
			t.JoinedSuiteSeconds = &secs
		}
	}
	return t
}

// ReportedLanes is build-report.json's lanes once the lanes were joined.
type ReportedLanes struct {
	State   string           `json:"state"`
	Setting int              `json:"setting"`
	Granted []int            `json:"granted"`
	Fork    *string          `json:"fork"`
	Opened  *string          `json:"opened_at"`
	Batches []Batch          `json:"batches"`
	Plan    ReportedPlan     `json:"plan"`
	Lanes   []jsontext.Value `json:"lanes"`
	Join    jsontext.Value   `json:"join"`
	Reds    []Red            `json:"reds"`
	Note    string           `json:"note"`
}

// NotRun is build-report.json's lanes when lanes were planned but did not run.
type NotRun struct {
	State   string  `json:"state"`
	Setting int     `json:"setting"`
	Why     *string `json:"why"`
	Note    string  `json:"note"`
}

// ReportedPlan is the lane plan as the report keeps it.
type ReportedPlan struct {
	Before        []string       `json:"before"`
	After         []string       `json:"after"`
	JoinedBecause jsontext.Value `json:"joined_because"`
	Each          []PlannedLane  `json:"lanes"`
}

// PlannedLane is one lane of the plan: its tasks and files.
type PlannedLane struct {
	Lane  string   `json:"lane"`
	Tasks []string `json:"tasks"`
	Files []string `json:"files"`
}

// Red is a test task built in a lane, and the commit it was seen failing on.
type Red struct {
	Task          string  `json:"task"`
	Lane          string  `json:"lane"`
	SeenFailingOn *string `json:"seen_failing_on"`
	FirstRun      *string `json:"first_run"`
}

// ReportLanes is design 13.1, for the finish, only when lanes were planned (nothing is changed otherwise): each task
// built in a lane gains its lane, lane commit and the commit its tests ran on; the report gains the lane plan, each lane,
// and the join. 0.38.1: build.py report_lanes.
func ReportLanes(b *core.Build, rep *report.Report) {
	l := Record(b)
	if l == nil {
		return
	}
	if l.State != "joined" {
		n := NotRun{State: l.State, Setting: l.Setting, Note: "Lanes were planned but did not run: the plan was built one task at a time on the ticket's branch."}
		var why string
		if restGet(l.Rest, "why", &why) {
			n.Why = &why
		}
		rep.Lanes = core.Raw(n)
		return
	}
	for i := range rep.Tasks {
		item := &rep.Tasks[i]
		t := b.Record.Task(item.ID)
		if t == nil || t.Lane == "" {
			continue
		}
		aside, handed := t.SetAside, t.HandedBack
		item.Lane, item.LaneCommit, item.RanOn, item.SetAside, item.HandedBack = t.Lane, strOr(t.LaneCommit), strOr(t.RanOn), &aside, &handed
	}
	batches := batchesOf(l)
	r := ReportedLanes{State: "joined", Setting: l.Setting, Granted: []int{}, Fork: l.Fork, Opened: strOr(l.OpenedAt), Batches: batches,
		Plan:  ReportedPlan{Before: orEmpty(l.Plan.Before), After: orEmpty(l.Plan.After), JoinedBecause: l.Plan.JoinedBecause, Each: []PlannedLane{}},
		Lanes: []jsontext.Value{}, Join: l.Join, Reds: []Red{},
		Note: "Each lane's tests ran in its own worktree: the fork point plus that lane's earlier tasks. Each red was seen on the lane commit named. The " +
			"joined tip was run as a whole at the join; the commits between the fork point and the tip, landed in plan order across lanes, were never " +
			"run as such."}
	if r.Batches == nil {
		r.Batches = []Batch{}
	}
	if len(r.Join) == 0 {
		r.Join = jsontext.Value("{}")
	}
	for _, batch := range batches {
		r.Granted = append(r.Granted, batch.Granted)
	}
	for _, e := range l.Lanes {
		r.Plan.Each = append(r.Plan.Each, PlannedLane{Lane: e.Lane, Tasks: e.Tasks, Files: orEmpty(e.Files)})
		r.Lanes = append(r.Lanes, reportedLane(e))
	}
	for _, t := range b.Record.Tasks {
		if t.Kind == "test" && t.Lane != "" && !t.SetAside && !t.HandedBack {
			r.Reds = append(r.Reds, Red{Task: t.ID, Lane: t.Lane, SeenFailingOn: strOr(t.RanOn), FirstRun: strOr(t.FirstRun)})
		}
	}
	rep.Lanes = core.Raw(r)
}

// reportedLane is one lane entry as the report keeps it: the keys 0.38.1 named, handed_back only when it is there.
func reportedLane(e core.LaneEntry) jsontext.Value {
	all := map[string]jsontext.Value{}
	for k, v := range e.Rest {
		all[k] = v
	}
	all["lane"], all["branch"], all["status"], all["tasks"] = core.Raw(e.Lane), core.Raw(e.Branch), core.Raw(e.Status), core.Raw(e.Tasks)
	if len(e.HandedBack) > 0 {
		all["handed_back"] = e.HandedBack
	}
	out := map[string]jsontext.Value{}
	for _, k := range []string{"lane", "branch", "status", "tasks", "handed_at", "started_at", "finished_at", "test_seconds", "worktree_seconds",
		"files_changed", "commits"} {
		if v, ok := all[k]; ok {
			out[k] = v
		} else {
			out[k] = jsontext.Value("null")
		}
	}
	if v, ok := all["handed_back"]; ok {
		out["handed_back"] = v
	}
	return core.Raw(out)
}

// ReusedRun is the join's whole-suite run, reused by the finish when it ran on exactly the code that is the tip now.
type ReusedRun struct {
	Command          string   `json:"command"`
	ExitCode         int      `json:"exit_code"`
	Passed           bool     `json:"passed"`
	Seconds          float64  `json:"seconds"`
	OutputTail       string   `json:"output_tail"`
	Output           string   `json:"output"`
	Scope            string   `json:"scope"`
	ReusedFrom       string   `json:"reused_from"`
	ReusedRunSeconds *float64 `json:"reused_run_seconds"`
	Note             string   `json:"note"`
}

// JoinedSuiteRun is the join's whole-suite run, when it ran on exactly the code that is the tip now and passed, with
// the test command that is recorded now; nil otherwise. 0.38.1: build.py joined_suite_run.
func JoinedSuiteRun(b *core.Build) *ReusedRun {
	l := Record(b)
	if l == nil || l.State != "joined" {
		return nil
	}
	j := joinOf(l)
	if j == nil || j.Suite == nil || !j.Suite.Passed || b.Record.TestCmd == nil || j.Suite.Command != *b.Record.TestCmd || b.Record.Suite != "green" {
		return nil
	}
	if j.Suite.RanOn != b.Head() {
		return nil
	}
	secs := j.Suite.Seconds
	return &ReusedRun{Command: j.Suite.Command, Passed: true, Scope: "whole suite", ReusedFrom: "join", ReusedRunSeconds: &secs,
		Note: "Not run again: the whole suite passed on exactly this code when the lanes were joined."}
}
