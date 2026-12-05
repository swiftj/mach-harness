// Package core is the build station's one way to hold a ticket's build: its records (build.json, a lane's lane.json),
// the ticket's own record and the project's settings read once, the working copy the build works in, and the few
// things every part of the station does the same way (running a project command, Git, the lanes' lock, a refusal).
//
// A Build is the ticket's build, or one lane of it (Lane), or the ticket's build seen in another working copy (the
// join's, InCheckout). The three differ only in where they work and what Save writes:
//
//	b, err := core.Open(c, "LOCAL-001")          // refuses bad-ticket-id, no-cell
//	task := b.Record.NextTask()
//	b.Save()                                      // build.json; a lane's view writes lane.json, merged with the disk
//	b.UpdateInfo(func(c *work.Cell) error {...})  // cell.json, through the work package, its one writer
//
// Every other part of the station (suite, mainline, lanes, landing, the commands) takes a *Build.
package core

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"mach/internal/cli"
	"mach/internal/commandenv"
	"mach/internal/config"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/work"
)

// Cmd is how a message names this station's commands where no build is at hand.
const Cmd = "mach build"

// Command is this station's commands as a worker runs them: the project's own program by its path, quoted for a shell
// (work.MachCommand), which is what an unattended run is allowed to start.
func (b *Build) Command() string { return work.MachCommand(b.Project) + " build" }

// Kind is what a Build is a view of.
type Kind int

const (
	TicketBuild   Kind = iota // the ticket's own build: build.json, the ticket's working copy
	LaneBuild                 // one lane: lane.json, the lane's working copy
	CheckoutBuild             // the ticket's build in another working copy (the join's): saves go to build.json
)

// Build is one build as the station holds it for one command.
type Build struct {
	Ctx     context.Context
	Project string
	ID      string
	Ticket  *work.Ticket
	Info    *work.Cell // cell.json, as last read or written
	Config  *config.Config
	Record  *Record // build.json, or a lane's lane.json
	Path    string  // the file Record is saved to

	Kind     Kind
	LaneName string // a lane's name; "" otherwise
	Parent   *Build // a lane's or a checkout's ticket build; nil for the ticket's own

	// Per command, not recorded: a task an interrupted step had committed and the lane recorded when it was opened, and
	// what the last bring-up-to-date took "main" to be.
	Recovered *Task
	FreshMain *Fresh

	work   string
	shared *shared
}

// Fresh is what "main" is when a ticket's branch is brought up to date (freshest_main).
type Fresh struct {
	Main        string  `json:"main"`         // the local main branch's name
	Local       string  `json:"local"`        // its commit
	Commit      string  `json:"commit"`       // the commit to bring in
	Source      *string `json:"source"`       // the remote-tracking name when that is the commit brought in
	LocalBehind int     `json:"local_behind"` // how many commits local main lacks
	Note        *string `json:"note"`         // one sentence for the record
	Said        *string `json:"said"`         // said once: the remote could not be reached
}

// shared is what a ticket's build and its views share for one command.
type shared struct {
	now    func() time.Time
	getenv func(string) string
	warn   func(string)
	env    *commandenv.Env

	mu   sync.Mutex
	held map[string]*heldLock
	// laneFinished is told when a lane's last task is done and its lane.json is written (lanes.waiting is refreshed).
	laneFinished func(lane *Build)
}

type heldLock struct {
	depth  int
	unlock func()
}

// Options are what a Build takes from outside: the clock, the environment, where a warning goes.
type Options struct {
	Now     func() time.Time
	Getenv  func(string) string
	Environ []string     // the person's environment, for the project's commands; nil for this process's
	Warn    func(string) // a line for a person; nil drops it
}

// OptionsOf is a command's clock, environment and standard error.
func OptionsOf(c *cli.Call) Options {
	return Options{Now: c.Now, Getenv: c.Env, Environ: c.Environ, Warn: func(s string) { c.Out.Note("%s", s) }}
}

// Open reads a ticket's build for a command: refused under bad-ticket-id for an ID that cannot name a folder, and
// no-cell when MACH has no work on this machine for it. A build that has not started has an empty Record.
func Open(c *cli.Call, id string) (*Build, error) { return OpenIn(c, c.Project, id, OptionsOf(c)) }

// OpenIn is Open without a command.
func OpenIn(ctx context.Context, project, id string, o Options) (*Build, error) {
	if err := work.CheckID(id); err != nil {
		return nil, refusal.Newf("bad-ticket-id", "'%s' is not a usable ticket ID.", id)
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Getenv == nil {
		o.Getenv = os.Getenv
	}
	if o.Warn == nil {
		o.Warn = func(string) {}
	}
	t, err := work.At(project, id, work.Env{Now: o.Now, Getenv: o.Getenv})
	if err != nil {
		return nil, err
	}
	info, err := t.Cell()
	if err != nil {
		if refusal.Is(err, "no-cell") {
			return nil, refusal.Newf("no-cell", "MACH has no work on this machine for %s.", id).Then("Groom the ticket first: /mach " + id)
		}
		return nil, err
	}
	cfg, err := t.Config()
	if err != nil {
		return nil, err
	}
	b := &Build{Ctx: ctx, Project: project, ID: id, Ticket: t, Info: info, Config: cfg, Path: t.Path("build.json"),
		shared: &shared{now: o.Now, getenv: o.Getenv, warn: o.Warn, env: commandenv.New(project, o.Environ, o.Now),
			held: map[string]*heldLock{}}}
	if b.Record, err = ReadRecord(b.Path); err != nil {
		return nil, err
	}
	return b, nil
}

// ReadRecord reads build.json or a lane.json; a file that is not there is an empty record.
func ReadRecord(path string) (*Record, error) {
	var r Record
	if _, err := store.ReadOr(path, &r); err != nil {
		return nil, fmt.Errorf("reading %s: %w", filepath.Base(path), err)
	}
	return &r, nil
}

// Root is the ticket's folder (.factory/worktrees/<ticket>).
func (b *Build) Root() string { return b.Ticket.Dir }

// File is a file in the ticket's folder.
func (b *Build) File(name ...string) string { return b.Ticket.Path(name...) }

// Work is the working copy this build works in: a lane's own, the join's, or the ticket's (the project's own folder for
// a ticket without one).
func (b *Build) Work() string {
	if b.work != "" {
		return b.work
	}
	return b.Ticket.Work(b.Info)
}

// GitHome is where the Git that holds the ticket's branch, its lane branches and its lanes' working copies runs: the
// ticket's clone when its working copy is a clone, else the project, whose refs a worktree shares.
func (b *Build) GitHome() string {
	if b.Info.Isolation == "worktree" {
		return workspaceGitHome(b.Project, b.Ticket.Work(b.Info))
	}
	return b.Project
}

// Now is the command's clock.
func (b *Build) Now() time.Time { return b.shared.now().UTC() }

// Stamp is now as records hold it.
func (b *Build) Stamp() string { return store.Stamp(b.Now()) }

// Getenv is the command's environment.
func (b *Build) Getenv(name string) string { return b.shared.getenv(name) }

// Warn says a line to the person at the terminal (standard error); never part of the answer.
func (b *Build) Warn(format string, args ...any) { b.shared.warn(fmt.Sprintf(format, args...)) }

// Env is the environment maker of the project's commands for this command.
func (b *Build) Env() *commandenv.Env { return b.shared.env }

// OnLaneFinished sets what is told when a lane's last task is done.
func (b *Build) OnLaneFinished(f func(lane *Build)) { b.shared.laneFinished = f }

// Supervised reports whether this runs inside an execution the Factory supervises.
func (b *Build) Supervised() bool { return b.Getenv(work.ExecutionEnv) != "" }

// Log is the ticket's lifecycle log.
func (b *Build) Log() *work.Log { return b.Ticket.Log() }

// Gate records gate.evaluated for the build station.
func (b *Build) Gate(gate, outcome string, code string, overridden bool, more map[string]any) {
	var c *string
	if code != "" {
		c = &code
	}
	b.Log().Gate("build", gate, outcome, c, overridden, more)
}

// Started reports whether building has started (build.json has tasks).
func (b *Build) Started() bool { return len(b.Record.Tasks) > 0 }

// RequireStarted refuses a build that has not started.
func (b *Build) RequireStarted() error {
	if !b.Started() {
		return refusal.Newf("not-started", "Building has not started for %s.", b.ID).Then(fmt.Sprintf("Run: %s start %s", b.Command(), b.ID))
	}
	return nil
}

// Task is the task with that ID, or the unknown-task refusal naming every task.
func (b *Build) Task(id string) (*Task, error) {
	if t := b.Record.Task(id); t != nil {
		return t, nil
	}
	return nil, refusal.Newf("unknown-task", "%s is not a task in this plan. Tasks: %s.", id, joinComma(b.Record.TaskIDs()))
}

// Deviation records an override for the reviewers in this build's record (not yet saved).
func (b *Build) Deviation(task, kind, detail string) *Deviation {
	var t *string
	if task != "" {
		t = &task
	}
	b.Record.Deviations = append(b.Record.Deviations, Deviation{Task: t, Type: kind, Detail: detail, Loop: b.Record.Loop, At: b.Stamp()})
	return &b.Record.Deviations[len(b.Record.Deviations)-1]
}

// OverriddenGate is the gate each recorded override passes, for the lifecycle log.
var OverriddenGate = map[string]string{"test-amended": "frozen-tests", "files-outside-plan": "scope", "test-passed-first-run": "red-before-green",
	"red-not-attributed": "red-attribution", "test-written-early": "red-before-green", "no-baseline": "baseline",
	"impl-already-done": "changed-no-files", "not-a-secret": "secrets"}

// ReportOverrides records, for the lifecycle log, each gate this step passed by an override recorded in this round.
func (b *Build) ReportOverrides(task string) {
	for _, d := range b.Record.Deviations {
		same := d.Task == nil && task == "" || d.Task != nil && *d.Task == task
		if !same || d.Loop != b.Record.Loop {
			continue
		}
		gate := OverriddenGate[d.Type]
		if gate == "" {
			gate = d.Type
		}
		var t any
		if task != "" {
			t = task
		}
		b.Gate(gate, "override", d.Type, true, map[string]any{"task": t})
	}
}

// Save writes the record: build.json for the ticket's build and a checkout's; for a lane, lane.json merged with what
// is on disk now, under the lanes' lock (MergeLane), finishing the lane when its last task is done.
func (b *Build) Save() error {
	switch b.Kind {
	case LaneBuild:
		return b.saveLane()
	case CheckoutBuild:
		return b.Parent.Save()
	}
	b.Record.UpdatedAt = b.Stamp()
	return store.Write(b.Path, b.Record)
}

// UpdateInfo changes cell.json through the work package, under its lock, and keeps the result as Info. A lane never
// writes cell.json.
func (b *Build) UpdateInfo(change func(*work.Cell) error) error {
	if b.Kind == LaneBuild {
		return refusal.New("lane-state", "A lane never writes cell.json.")
	}
	cell, err := b.Ticket.Update(change)
	if err != nil {
		return err
	}
	b.Info = cell
	if b.Parent != nil {
		b.Parent.Info = cell
	}
	return nil
}

// Tick marks a task done in plan.md. A lane never writes plan.md: the join ticks its tasks once.
func (b *Build) Tick(taskID string) error {
	if b.Kind == LaneBuild {
		return nil
	}
	return TickPlan(b.File("plan.md"), taskID)
}

// AllDoneHint is what the answer says when every task is done.
func (b *Build) AllDoneHint() string {
	if b.Kind == LaneBuild {
		return fmt.Sprintf("Lane %s is done. %s", b.LaneName, LaneDoneNext)
	}
	return fmt.Sprintf("All tasks are done. Run: %s finish %s", b.Command(), b.ID)
}

// LaneDoneNext is what a lane's builder does when its lane is done.
const LaneDoneNext = "Report and stop. The line joins the lanes."

// InCheckout is this build seen in another working copy (the join's): the same records, saved to build.json.
func (b *Build) InCheckout(work string) *Build {
	v := *b
	v.Kind, v.Parent, v.work = CheckoutBuild, b, work
	return &v
}

// Lane is the view of one lane: its lane.json and its working copy. It does not check that the lane is open; the
// commands do. A build whose commands changed (set-commands) gives every lane its commands from build.json, so a
// change reaches every lane without anyone else writing a lane's record.
func (b *Build) Lane(name string) (*Build, error) {
	ticket := b
	if b.Parent != nil {
		ticket = b.Parent
	}
	path := ticket.File("lanes", name, "lane.json")
	rec, err := ReadRecord(path)
	if err != nil {
		return nil, err
	}
	if len(rec.Tasks) > 0 && len(ticket.Record.CommandChanges) > 0 {
		CopyCommands(rec, ticket.Record)
	}
	return &Build{Ctx: b.Ctx, Project: b.Project, ID: b.ID, Ticket: b.Ticket, Info: ticket.Info, Config: b.Config, Record: rec, Path: path,
		Kind: LaneBuild, LaneName: name, Parent: ticket, work: ticket.File("lanes", name, "repo"), shared: b.shared}, nil
}

// LaneFolder is a lane's folder in the ticket's folder.
func (b *Build) LaneFolder(name string) string { return b.File("lanes", name) }

// CopyCommands gives to a record the project commands (and how one test file and one test are run) another holds.
func CopyCommands(to, from *Record) {
	to.TestCmd, to.LintCmd, to.FormatCmd = from.TestCmd, from.LintCmd, from.FormatCmd
	to.TestFileCmd, to.TestOne, to.TestFileCheck, to.Focused = from.TestFileCmd, from.TestOne, from.TestFileCheck, from.Focused
}

// ForeignFiles are the files the lane plan gives every lane but this one.
func (b *Build) ForeignFiles() []string {
	if b.Kind != LaneBuild || b.Parent.Record.Lanes == nil {
		return nil
	}
	var out []string
	for _, e := range b.Parent.Record.Lanes.Lanes {
		if e.Lane != b.LaneName {
			out = append(out, e.Files...)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Touch records that a lane is alive: every station call in a lane does.
func (b *Build) Touch() error {
	b.Record.LastStepAt = b.Stamp()
	if b.Record.StartedAt == "" {
		b.Record.StartedAt = b.Record.LastStepAt
	}
	return b.Save()
}

func (b *Build) saveLane() error {
	return b.WithLanesLock(false, func() error {
		disk, err := ReadRecord(b.Path)
		if err != nil {
			return err
		}
		b.Record = MergeLane(b.Record, disk)
		now := b.Stamp()
		b.Record.UpdatedAt = now
		finished := false
		if b.Record.Status == "open" && len(b.Record.Tasks) > 0 && b.Record.DoneCount() == len(b.Record.Tasks) {
			b.Record.Status, b.Record.FinishedAt = "done", now
			suite := b.Record.Suite
			b.Record.FinalSuite = &suite // the lane's own suite as its last step left it, for the join to say
			finished = true
		}
		if err := store.Write(b.Path, b.Record); err != nil {
			return err
		}
		if finished && b.shared.laneFinished != nil {
			b.shared.laneFinished(b)
		}
		return nil
	})
}

func joinComma(items []string) string {
	out := ""
	for i, s := range items {
		if i > 0 {
			out += ", "
		}
		out += s
	}
	return out
}
