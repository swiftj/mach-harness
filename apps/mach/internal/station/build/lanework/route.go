package lanework

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"mach/internal/refusal"
	"mach/internal/station/build/core"
	"mach/internal/station/build/lanes"
	"mach/internal/station/build/plan"
	"mach/internal/station/build/suite"
)

// Record is build.json's lane record, or nil for a build without lanes (every build of a plan written without the
// parts). 0.38.1: build.py lane_record.
func Record(b *core.Build) *core.Lanes {
	ticket := ticketOf(b)
	if l := ticket.Record.Lanes; l != nil && l.Lanes != nil {
		return l
	}
	return nil
}

// ticketOf is the ticket's own build of any view.
func ticketOf(b *core.Build) *core.Build {
	if b.Parent != nil {
		return b.Parent
	}
	return b
}

// LaneOf is the lane a task is built in, from build.json's lane plan; "" for a task before or after the lanes, or a
// build without lanes or built one task at a time. 0.38.1: build.py lane_of.
func LaneOf(b *core.Build, taskID string) string {
	l := Record(b)
	if l == nil || l.State == "sequential" {
		return ""
	}
	for _, e := range l.Lanes {
		if slices.Contains(e.Tasks, taskID) {
			return e.Lane
		}
	}
	return ""
}

// LanesOpenRefusal refuses a step in the ticket's own working copy while its lanes are open (lanes-open). 0.38.1:
// build.py lanes_open_refusal.
func LanesOpenRefusal(b *core.Build) *refusal.Refusal {
	names := strings.Join(Record(b).Names(), ", ")
	return refusal.Newf("lanes-open", "The lanes of %s are open (%s), so nothing is built in the ticket's own working copy until they are joined.",
		b.ID, names).Then(fmt.Sprintf(`A lane's builder runs: %[1]s next %[2]s --lane <L>. A lane that cannot finish is handed back to the ticket's `+
		`builder: %[1]s hand-back %[2]s --lane <L> --reason "<why>". When every lane is done or handed back, the line runs: %[1]s join %[2]s.`, b.Command(), b.ID))
}

// CheckHolder lets a lane's command given a holder run only for the holder the lane is handed to now (lane-taken-over).
// Without a holder nothing is checked. 0.38.1: build.py check_holder.
func CheckHolder(lane *core.Build, holder string) error {
	current := lane.Record.Holder
	if holder == "" || current == nil || *current == "" || holder == *current {
		return nil
	}
	when := lane.Record.HandedAt
	if when == "" {
		when = "a later time"
	}
	return refusal.Newf("lane-taken-over", "Lane %s of %s has been taken over: it was handed to another holder at %s, so this builder's work on it stops here.",
		lane.LaneName, lane.ID, when).Then(fmt.Sprintf("Stop and report, and leave the lane's files as they are. Nothing is lost: every task this lane "+
		"completed is committed on its branch and recorded, and the new holder's builder carries on from %s next %s --lane %s.", core.Cmd, lane.ID, lane.LaneName))
}

// OpenLane is the lane a builder works in (its view: lane.json and its working copy), refused unless it is open and
// handed out (to holder, when the call names one). It records the call (the lane is alive), records a task an
// interrupted step had committed (b.Recovered on the lane's view), and sets the lane's working copy up when it needs it.
// 0.38.1: build.py open_lane.
func OpenLane(b *core.Build, name, holder, step string, h Hooks) (*core.Build, error) {
	b = ticketOf(b)
	l := Record(b)
	if l == nil {
		return nil, refusal.Newf("no-lanes", "%s is not built in lanes; there is no lane %s.", b.ID, name).Then(fmt.Sprintf("Run: %s next %s", b.Command(), b.ID))
	}
	entry := l.Entry(name)
	if entry == nil {
		return nil, refusal.Newf("unknown-lane", "%s has no lane %s. Its lanes: %s.", b.ID, name, strings.Join(l.Names(), ", "))
	}
	if l.State == "joined" || entry.Status == "joined" || entry.Status == "set-aside" {
		return nil, refusal.Newf("lane-joined", "Lane %s of %s has been joined; nothing more is built in it.", name, b.ID).
			Then(fmt.Sprintf("Run: %s next %s", b.Command(), b.ID))
	}
	if entry.Status == "handed-back" {
		why := "it could not finish"
		if hb := handedBackOf(entry); hb != nil && hb.Reason != "" {
			why = hb.Reason
		}
		return nil, refusal.Newf("lane-handed-back", "Lane %s of %s was handed back to the ticket's builder (%s), so nothing more is built in it.", name, b.ID, why).
			Then("Stop and report. Its finished tasks land at the join, and its other tasks are built on the ticket's branch, one at a time, after it.")
	}
	if l.State != "open" || entry.Status == "planned" {
		return nil, refusal.Newf("lane-not-open", "Lane %s of %s is not open yet; the line opens it.", name, b.ID).
			Then(fmt.Sprintf("%s lanes-open %s --holder <holder>", b.Command(), b.ID))
	}
	lane, err := b.Lane(name)
	if err != nil {
		return nil, err
	}
	if len(lane.Record.Tasks) == 0 || !isDir(lane.Work()) {
		return nil, refusal.Newf("lane-not-open", "Lane %s of %s has no working copy; the line makes it again.", name, b.ID).
			Then(fmt.Sprintf("%s lanes-open %s --holder <holder>", b.Command(), b.ID))
	}
	if err := CheckHolder(lane, holder); err != nil {
		return nil, err
	}
	err = lane.WithLanesLock(false, func() error {
		disk, err := core.ReadRecord(lane.Path)
		if err != nil {
			return err
		}
		lane.Record = core.MergeLane(lane.Record, disk)
		if lane.Recovered, err = RecoverInterrupted(lane, step); err != nil {
			return err
		}
		return lane.Touch()
	})
	if err != nil {
		return nil, err
	}
	// A lane's working copy is a new checkout: set up at its first step, and again when its dependency files change.
	if _, err := suite.New(lane, h.Suite).EnsureSetup(suite.SetupOptions{}); err != nil {
		return nil, err
	}
	return lane, nil
}

// Route is where red, green and done work on a task: its lane's view while the lanes are open, else the ticket's build.
// A builder cannot work a task in the wrong lane, nor any task in the ticket's working copy while lanes are open
// (lanes-open); a lane's task asked for before the lanes open is refused (lanes-not-open). An unknown task is left to
// the step to refuse. 0.38.1: build.py route.
func Route(b *core.Build, taskID, holder, step string, h Hooks) (*core.Build, error) {
	if b.Kind == core.LaneBuild {
		return b, nil
	}
	l := Record(b)
	if l == nil {
		return b, nil
	}
	name := LaneOf(b, taskID)
	switch {
	case l.State == "open":
		if name == "" {
			if b.Record.Task(taskID) == nil {
				return b, nil
			}
			return nil, LanesOpenRefusal(b)
		}
		return OpenLane(b, name, holder, step, h)
	case l.State == "planned" && name != "":
		if first := b.Record.NextTask(); first != nil && first.ID == taskID {
			return nil, refusal.Newf("lanes-not-open", "%s is built in lane %s, and the lanes are not open yet.", taskID, name).Then(LanesNext)
		}
	}
	return b, nil
}

// LaneNextAnswer is a lane's next task (next --lane), or LANE_DONE.
type LaneNextAnswer struct {
	Status       string `json:"status,omitzero"` // "LANE_DONE" when the lane has nothing left
	Task         string `json:"task,omitzero"`
	Kind         string `json:"kind,omitzero"`
	CompleteWith string `json:"complete_with,omitzero"`
	Text         string `json:"text,omitzero"`
	// Files are the task's files, or a sentence saying the plan names none.
	Files       any     `json:"files,omitzero"`
	Progress    string  `json:"progress,omitzero"`
	Suite       string  `json:"suite,omitzero"`
	Workdir     string  `json:"workdir,omitzero"`
	Lane        string  `json:"lane"`
	Spec        any     `json:"spec,omitzero"`
	Brief       *string `json:"brief,omitzero"`
	ADRsForTask any     `json:"adrs_for_task,omitzero"`
	Next        string  `json:"next,omitzero"`
}

// Words is the answer for a person.
func (a *LaneNextAnswer) Words() string {
	if a.Status == "LANE_DONE" {
		return fmt.Sprintf("Lane %s is done. %s", a.Lane, a.Next)
	}
	return fmt.Sprintf("Lane %s, next: %s [%s] %s\nComplete it with %s. %s. Work in %s.", a.Lane, a.Task, a.Kind, a.Text, a.CompleteWith, a.Progress, a.Workdir)
}

// LaneNext is a lane's next task, in its own working copy, or LANE_DONE. 0.38.1: build.py lane_next.
func LaneNext(b *core.Build, name, holder string, h Hooks) (*LaneNextAnswer, error) {
	lane, err := OpenLane(b, name, holder, "next", h)
	if err != nil {
		return nil, err
	}
	task := lane.Record.NextTask()
	if task == nil {
		return &LaneNextAnswer{Status: "LANE_DONE", Lane: name, Next: core.LaneDoneNext}, nil
	}
	var files any = task.Files
	if len(task.Files) == 0 {
		files = "The plan names no files for this task."
	}
	a := &LaneNextAnswer{Task: task.ID, Kind: task.Kind, CompleteWith: plan.StepFor[task.Kind], Text: task.Text, Files: files,
		Progress: fmt.Sprintf("%d of %d done in lane %s", lane.Record.DoneCount(), len(lane.Record.Tasks), name),
		Suite:    lane.Record.Suite, Workdir: lane.Work(), Lane: name}
	ticket := ticketOf(b)
	if h.SpecExcerpt != nil {
		a.Spec = h.SpecExcerpt(ticket, task.IDs)
	}
	if h.BriefPath != nil { // the ticket's one brief: a lane writes none of its own
		a.Brief = strOr(h.BriefPath(ticket))
	}
	if h.ADRsForTask != nil {
		a.ADRsForTask = h.ADRsForTask(ticket, task)
	}
	return a, nil
}

// PlanAtStart is the lane plan start records in build.json, or nil: then nothing about lanes is written and the build
// is as before (design 7.1). text is plan.md; noBaseline is start's --no-baseline.
//
// Lanes apply only when all hold: the plan's author used the parts or `after` marks (a plan without them is built one
// task at a time whatever the lane rule would compute: its independence was never claimed); build.max_lanes is above
// 1; the plan gives two lanes or more and nothing is wrong with its lanes additions; the ticket is not a hardening
// ticket nor a small change; and it started from a passing suite. 0.38.1: build.py plan_lanes_at_start.
func PlanAtStart(b *core.Build, text string, noBaseline bool) *core.Lanes {
	setting := core.MaxLanes(b.Config)
	if setting < 2 || b.Record.Hardening || noBaseline || b.Record.Suite != "green" {
		return nil
	}
	if b.Info.Kind == "small" && b.Info.Widened == nil {
		return nil // a small change is built one task at a time: lanes and a join cost more than they save on so little work
	}
	if !lanes.UsesAdditions(text) {
		return nil
	}
	tasks, _ := plan.Parse(text)
	if len(lanes.Problems(text, tasks)) > 0 {
		return nil // check-plan refuses such a plan; one that reaches the build anyway is built one task at a time
	}
	p := lanes.Make(text, tasks)
	if len(p.Lanes) < 2 {
		return nil
	}
	l := &core.Lanes{State: "planned", Setting: setting, PlannedAt: b.Stamp(),
		Plan: core.LanesPlan{Before: orEmpty(p.Before), After: orEmpty(p.After), JoinedBecause: core.Raw(orEmptyJoined(p.JoinedBecause)), SingleReason: p.SingleReason}}
	for _, e := range p.Lanes {
		l.Lanes = append(l.Lanes, core.LaneEntry{Lane: e.Lane, Tasks: e.Tasks, Files: orEmpty(e.Files), Status: "planned", Branch: laneBranch(b.ID, e.Lane)})
	}
	return l
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func orEmptyJoined(j []lanes.Joined) []lanes.Joined {
	if j == nil {
		return []lanes.Joined{}
	}
	return j
}

// laneBranch is a lane's branch as lanes-open first makes it.
func laneBranch(ticket, lane string) string { return fmt.Sprintf("mach-lane/%s/%s", ticket, lane) }

// branchOf is a lane entry's branch, or the one lanes-open makes.
func branchOf(b *core.Build, e *core.LaneEntry) string {
	if e.Branch != "" {
		return e.Branch
	}
	return laneBranch(b.ID, e.Lane)
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
