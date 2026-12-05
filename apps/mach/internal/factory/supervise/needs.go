package supervise

import (
	"context"
	"encoding/json/jsontext"
	"time"

	"mach/internal/cli"
	"mach/internal/factory/supervise/policy"
	"mach/internal/issues"
	"mach/internal/work"
)

// What the supervisor needs from the other parts of the Factory, written at the same time as this package, as function
// values: internal/joined fills them, a test gives stand-ins. A need left nil refuses under not-joined where the
// command cannot go on without it, and is left out where 0.38.1 went on without it (a message channel, the managed
// settings, the observe pass).
type Needs struct {
	// Line is the intake line for the project (0.38.1 intake.Factory, made by run.py factory(project)): the ledger, its
	// lock and events, the plan, reconcile and the guarded dispatch. An error is why product intake is not available;
	// its message is said.
	Line func(c *cli.Call) (Line, error)

	// NextStep is the belt's "what does this ticket need next" for an unattended run (0.38.1 run.py
	// next_step(project, ticket, headless=True)).
	NextStep func(ctx context.Context, project, ticket string) (Step, error)

	// HeldBeside is the schedule's rule for one ticket beside the executions running now (0.38.1 schedule.decide, as
	// supervisor.held_beside asked it): the sentence that holds it, for High-risk work beyond the High-risk ceiling or a
	// file in common with a running ticket; "" when neither holds it.
	HeldBeside func(ctx context.Context, project, ticket string, running []string, maxParallel, maxHigh int) string

	// ObserveDue is the cleanup station's answer to whether an observe pass is due (0.38.1 run.py observe_status).
	ObserveDue func(ctx context.Context, project string) ObserveDue

	// Notifier is the project's message channel (0.38.1 notify.Notifier); nil for none.
	Notifier func(c *cli.Call) Notifier

	// SideloadSwitchedOff is the doctor's reading of the organization's managed settings (0.38.1
	// doctor.sideload_switched_off): the settings file that switches --plugin-dir off and the key, or "" for none.
	// getenv is the command's environment (MACH_MANAGED_SETTINGS names the one file to read instead).
	SideloadSwitchedOff func(getenv func(string) string) (path, key string)

	// NotTheWork is pickup.classify: the code for an error's words when they say the ending was not about the work
	// ("network", "rate-limit", ...), "" otherwise.
	NotTheWork func(text string) string

	// PickupWhy is pickup.CODES[code]: the end of the sentence "the step ended because ...".
	PickupWhy func(code string) string

	// SaidStopped is pickup.said_stopped: the sentence a ticket parked after its last start again says; at is read
	// against now.
	SaidStopped func(ticket, step, code, at string, now time.Time) string

	// HeldByWorker is run.py held_by_worker: who holds a fresh claim on this ticket's current step, in a sentence; ""
	// when nobody does, or the holder was a Factory execution that has stopped.
	HeldByWorker func(ctx context.Context, project, ticket string) string

	// AfterStart is what run.py did after a person's start or resume really happened: every ticket's rounds count from
	// zero again (fresh_rounds) and the apps out of date are replaced (outdated_apps). It returns the sentences to say
	// before the answer's own words (the rounds) and after them (the apps), and the fields to add to the answer.
	AfterStart func(c *cli.Call, supervisorRunning bool) (first, last []string, fields map[string]any)

	// Tracker opens the project's issue tracker (issues.Station.OpenCall), for monitoring requests.
	Tracker func(c *cli.Call, provider string) (*issues.Tracker, error)
}

// Line is the intake line as the supervisor uses it. The ledger is intake's record; the supervisor's own state lives
// in it (Ledger.Supervisor), written under intake's lock and reported through intake's event log, so there is one
// record and one order of events.
type Line interface {
	// Locked runs change with the ledger as it is on disk, under the intake lock (purpose names who holds it). When
	// change returns nil the ledger is saved with the events it queued; Ledger.Save saves part way.
	Locked(ctx context.Context, purpose string, change func(Ledger) error) error
	// Read is the ledger as it is on disk, without the lock: for reading only.
	Read(ctx context.Context) (Ledger, error)
	// Plan is the dependency-aware plan (0.38.1 intake.Factory.plan). l nil: the line reads its own ledger. record:
	// recorded in l, which the caller saves.
	Plan(ctx context.Context, l Ledger, record bool) (*Plan, error)
	// Reconcile is intake and a recorded plan in one locked step, with the status writes to slices' issues; never
	// dispatches. It answers intake's summary (created, updated, applied, needs_person, not_accepted, refused).
	Reconcile(ctx context.Context) (jsontext.Value, error)
	// Dispatch opens tickets for these slices, by "supervisor", asking authorize immediately before it does. A refusal
	// error is intake's reason for refusing the whole dispatch.
	Dispatch(ctx context.Context, sliceIDs []string, by string, authorize func() (bool, string)) (*Dispatched, error)
	// Integration is the integration branch and what is wrong with it.
	Integration(ctx context.Context) policy.Integration
	// Settled is, of these tickets, those whose work left the line (abandoned or merged) with no ticket folder open:
	// ticket -> outcome.
	Settled(ctx context.Context, tickets []string) map[string]string
	// MaxParallel is the ceiling on tickets in the line at once in force for this line; SetMaxParallel lowers it to this
	// machine's limit for every plan made after it. MaxParallelHigh is the High-risk ceiling.
	MaxParallel() int
	SetMaxParallel(n int)
	MaxParallelHigh() int
	// Attribute names who the events queued from now on are by: the supervisor's runner and "supervisor", or nobody's
	// runner and "engineer".
	Attribute(runnerID, source string)
}

// Ledger is the intake ledger as the supervisor reads and changes it.
type Ledger interface {
	// Supervisor is the ledger's "supervisor" section, changed in place.
	Supervisor() *State
	// Slices is every slice the ledger holds.
	Slices() []LineSlice
	// SetOwner gives a slice's ticket to "supervisor" or "engineer".
	SetOwner(sliceID, owner string)
	// Source is the commit and branch intake last read.
	Source() (commit, branch string)
	// Emit queues an event, written to the log when the ledger is saved.
	Emit(e Event)
	// Save writes the ledger and its queued events now.
	Save() error
	// Monitoring is the ledger's "monitoring" map, by ticket, changed in place (made when there is none).
	Monitoring() map[string]*MonitorEntry
}

// LineSlice is one slice in the ledger, as the supervisor reads it.
type LineSlice struct {
	SliceID    string
	TicketID   string
	Owner      string // "supervisor", "engineer"
	Dispatched bool   // it has dispatched_at
	Integrated bool
	Revision   *int64
	Digest     string
	SpecSHA256 string
}

// Event is one event for the intake log. The line fills its sequence, time, source commit, runner and source.
type Event struct {
	Type        string
	TicketID    string
	SliceID     string
	ExecutionID string
	EpicID      string
	Issue       *int64
	Revision    *int64
	Refs        map[string]string
	Data        map[string]any
}

// Plan is the part of intake's plan the supervisor reads.
type Plan struct {
	Counts           map[string]int `json:"counts"`
	Dispatchable     []string       `json:"dispatchable"`
	WaitingForAPlace []string       `json:"waiting_for_a_place"`
	Runnable         []Runnable     `json:"runnable"`
	NeedsPerson      []string       `json:"needs_person"`
	IntakeIsCurrent  bool           `json:"intake_is_current"`
	Limits           PlanLimits     `json:"limits"`
	Slices           []PlanSlice    `json:"-"`
}

// Runnable is dispatched work the line can move right now.
type Runnable struct {
	SliceID  string `json:"slice_id"`
	TicketID string `json:"ticket_id"`
	Next     string `json:"next"`
}

// PlanLimits are the places in the line.
type PlanLimits struct {
	MaxParallel     int `json:"max_parallel"`
	MaxParallelHigh int `json:"max_parallel_high"`
	Active          int `json:"active"`
	Free            int `json:"free"`
}

// PlanSlice is one slice's row in the plan.
type PlanSlice struct {
	SliceID     string
	TicketID    string
	Stage       string
	EpicID      string
	Issue       *int64
	Revision    *int64
	NeedsPerson bool
}

// Dispatched is what a dispatch did.
type Dispatched struct {
	Dispatched []DispatchedSlice
	Refused    []RefusedSlice
}

// DispatchedSlice is a slice that got its ticket.
type DispatchedSlice struct{ SliceID, TicketID string }

// RefusedSlice is a slice the dispatch refused, with intake's reasons.
type RefusedSlice struct {
	SliceID string
	Why     []string
}

// Step is where a ticket stands and what it needs next.
type Step struct {
	Stage      string `json:"stage"`
	Action     string `json:"action"` // the station to run next; "stop" or "" when the line has stopped for it
	Reason     string `json:"reason"`
	Stop       bool   `json:"stop"`
	Needs      string `json:"needs"` // who it waits for when it stopped: "person", "nothing", "worker-in-cell", ...
	Model      string `json:"model"`
	ModelTier  string `json:"model_tier"`
	ModelAsked string `json:"model_asked"` // set when the step runs on another model than the project's
	ModelWhy   string `json:"model_why"`
}

// ObserveDue is whether an observe pass is due.
type ObserveDue struct {
	Due                   bool
	FinishedSinceLastPass int
	Every                 int
}

// Notifier tells a channel when a ticket waits for a person. Each call never fails loudly.
type Notifier interface {
	Parked(ticket, stage, code string)
	Wait(ticket, stage, needs string)
	Retry(stillWaiting func(ticket, stage string) bool)
}

func notJoined(what string) error { return work.NotJoinedIn(what) }
