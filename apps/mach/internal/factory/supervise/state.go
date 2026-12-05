package supervise

import (
	"encoding/json/jsontext"

	"mach/internal/factory/supervise/executor"
	"mach/internal/store"
)

// State is the intake ledger's "supervisor" section: the supervisor's claims, executions, attempts and the tickets it
// parked for a person. Only this package changes it.
type State struct {
	Executions      map[string]*Execution `json:"executions"`
	Attempts        map[string]*Attempt   `json:"attempts"`
	Parked          map[string]*Parked    `json:"parked"`
	Observed        map[string]string     `json:"observed"`
	LastTick        string                `json:"last_tick,omitzero"`
	LastDecision    *Decision             `json:"last_decision,omitzero"`
	Told            map[string]string     `json:"told,omitzero"`
	ObserveReported *int                  `json:"observe_reported,omitzero"`
	Rest            store.Rest            `json:"-"`
}

// Fill makes the maps a state read from an older or empty ledger lacks.
func (s *State) Fill() {
	if s.Executions == nil {
		s.Executions = map[string]*Execution{}
	}
	if s.Attempts == nil {
		s.Attempts = map[string]*Attempt{}
	}
	if s.Parked == nil {
		s.Parked = map[string]*Parked{}
	}
	if s.Observed == nil {
		s.Observed = map[string]string{}
	}
	if s.Told == nil {
		s.Told = map[string]string{}
	}
}

// Execution states.
const (
	Claimed  = "claimed"
	Begun    = "started"
	Finished = "finished"
	Unknown  = "unknown"
	Released = "released"
)

// Live reports whether an execution has not ended: claimed or started.
func (e *Execution) Live() bool { return e.State == Claimed || e.State == Begun }

// Execution is one execution's record in the ledger.
type Execution struct {
	ExecutionID     string            `json:"execution_id"`
	TicketID        string            `json:"ticket_id"`
	SliceID         *string           `json:"slice_id"`
	State           string            `json:"state"`
	ClaimedAt       string            `json:"claimed_at,omitzero"`
	RunnerID        string            `json:"runner_id,omitzero"`
	Instance        string            `json:"instance,omitzero"`
	SessionID       string            `json:"session_id,omitzero"`
	StageAtStart    *string           `json:"stage_at_start"`
	ActionAtStart   *string           `json:"action_at_start"`
	Until           *string           `json:"until"`
	Attempt         int               `json:"attempt"`
	WrapperPid      *int              `json:"wrapper_pid"`
	StartedAt       *string           `json:"started_at"`
	BudgetUSD       *float64          `json:"budget_usd"`
	ModelAtStart    *string           `json:"model_at_start"`
	ModelChange     *ModelChange      `json:"model_change,omitzero"`
	Provenance      jsontext.Value    `json:"provenance,omitzero"` // provenance.Snapshot, or null when the capture failed
	ProvenanceWhy   string            `json:"provenance_reason,omitzero"`
	TiedToSession   *bool             `json:"tied_to_session,omitzero"`
	StopRequestedAt string            `json:"stop_requested_at,omitzero"`
	TakenOverAt     string            `json:"taken_over_at,omitzero"`
	EndedAt         string            `json:"ended_at,omitzero"`
	How             string            `json:"how,omitzero"`
	ExitCode        *int              `json:"exit_code,omitzero"`
	CostUSD         *float64          `json:"cost_usd,omitzero"`
	RefusedTools    []string          `json:"refused_tools,omitzero"`
	StageAtEnd      *string           `json:"stage_at_end,omitzero"`
	NextAtEnd       *string           `json:"next_at_end,omitzero"`
	Moved           *bool             `json:"moved,omitzero"`
	BuildAtEnd      *BuildAt          `json:"build_at_end,omitzero"`
	CannotStart     *executor.Reason  `json:"cannot_start,omitzero"`
	ModelRefused    *ModelRefusalNote `json:"model_refused,omitzero"`
	Rest            store.Rest        `json:"-"`
}

// ModelChange is a step that runs on another model than the project's setting, because this machine found that one
// cannot be used for now.
type ModelChange struct {
	Tier  *string    `json:"tier"`
	Asked string     `json:"asked"`
	Used  string     `json:"used"`
	Why   string     `json:"why"`
	Rest  store.Rest `json:"-"`
}

// ModelRefusalNote is what an execution's record says of a model refused during it.
type ModelRefusalNote struct {
	Asked      string     `json:"asked"`
	Code       string     `json:"code"`
	Why        string     `json:"why"`
	Attributed string     `json:"attributed"`
	Until      *string    `json:"until"`
	Next       *string    `json:"next"`
	Rest       store.Rest `json:"-"`
}

// BuildAt is where the build stands at an execution's end, from the ticket's own records.
type BuildAt struct {
	Task           *string       `json:"task"`
	Refusal        *BuildRefusal `json:"refusal"`
	TasksCompleted int           `json:"tasks_completed"`
	Rest           store.Rest    `json:"-"`
}

// BuildRefusal is the last build gate that refused during an execution.
type BuildRefusal struct {
	Gate       *string `json:"gate"`
	ReasonCode *string `json:"reason_code"`
	Task       *string `json:"task"`
}

func (b *BuildRefusal) same(o *BuildRefusal) bool {
	eq := func(a, b *string) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }
	return b != nil && o != nil && eq(b.Gate, o.Gate) && eq(b.ReasonCode, o.ReasonCode) && eq(b.Task, o.Task)
}

// Attempt is how many executions ended without moving a ticket, and where.
type Attempt struct {
	Count       int          `json:"count"`
	At          string       `json:"at"`
	Interrupted *Interrupted `json:"interrupted,omitzero"`
	Rest        store.Rest   `json:"-"`
}

// Interrupted is a run that ended on something not about the work, and when the same step starts again.
type Interrupted struct {
	Tries   int        `json:"tries"`
	Code    string     `json:"code"`
	RetryAt *string    `json:"retry_at"`
	Step    string     `json:"step"`
	At      string     `json:"at"`
	Stopped bool       `json:"stopped,omitzero"`
	Rest    store.Rest `json:"-"`
}

// Parked is a ticket the supervisor took out of automatic execution until a person says to carry on.
type Parked struct {
	Reason string     `json:"reason"`
	At     string     `json:"at"`
	Code   string     `json:"code,omitzero"`
	Rest   store.Rest `json:"-"`
}

// Decision is what one pass decided, said once per distinct decision.
type Decision struct {
	State      string     `json:"state"`
	Dispatched []string   `json:"dispatched"`
	Started    []string   `json:"started"`
	Held       []Held     `json:"held"`
	Rest       store.Rest `json:"-"`
}

// Held is work a pass did not start, and why.
type Held struct {
	SliceID  string `json:"slice_id,omitzero"`
	TicketID string `json:"ticket_id,omitzero"`
	Why      string `json:"why"`
}

// MonitorEntry is one monitoring request in the ledger's "monitoring" map.
type MonitorEntry struct {
	Issue       int64          `json:"issue"`
	TicketID    string         `json:"ticket_id"`
	Title       *string        `json:"title"`
	Fault       string         `json:"fault"`
	Author      jsontext.Value `json:"author,omitzero"`
	LabelledBy  jsontext.Value `json:"labelled_by,omitzero"`
	CreatedAt   string         `json:"created_at"`
	TakenInAt   string         `json:"taken_in_at"`
	Open        bool           `json:"open"`
	Count       int            `json:"count"`
	State       string         `json:"state"` // taken_in, grooming, building, duplicate
	DuplicateOf *string        `json:"duplicate_of"`
	MovedAt     string         `json:"moved_at,omitzero"`
	Risk        string         `json:"risk,omitzero"`
	GroomedAt   string         `json:"groomed_at,omitzero"`
	Rest        store.Rest     `json:"-"`
}
