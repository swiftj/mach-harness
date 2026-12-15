// Package project folds the observer's version 3 events into the Factory's projected state:
// the Factory's mode, the project, slices (each with its epic and issue) with their scheduler state and
// recorded waits, cells with their station history, executions with their measured cost and
// tokens, workflow agents and main-loop tool calls, open human gates, run records, and the
// analytics aggregates.
//
// The fold is deterministic: the same events in the same position order give byte-identical
// state (maps are encoded with sorted keys; lists grow in position order). That is what makes
// checkpoints, snapshots at a cursor and the "snapshot at N plus events (N, M] equals snapshot at
// M" guarantee possible. The projection decides nothing about the Factory; it reports what was
// recorded, and says where something is unknown.
package project

import (
	"strings"

	"mach/observer/internal/metrics"
)

// FormatVersion changes whenever State's shape or a fold rule changes: a persisted projection
// built under another version is discarded and rebuilt.
const FormatVersion = 11 // 11: a cell carries its round limit and each time a person carried it on; 10: M18, a cell carries what its groom exit recorded of a small change; 9: M11, waves gone, a slice and a cell carry their epic and issue; 8: a person's decision at the approval gate (M9: approved or sent back); 7: M7 released claims, slice revision changes and pending revisions, wave revisions from intake, killed executions; 2: gap classes; 3: wait history, capacity waits, recovery and gap times, limit history; 4: slice capacity waits; 5: dropped waits folded, source tallies; 6: slice titles and holds, a required gate ended by the approval it waited for

// Bounds on lists one hostile source could grow without limit; what is dropped is counted.
const (
	maxGatesPerCell   = 1000
	maxListPerCell    = 1000
	maxToolsPerExec   = 2000
	maxAgentsPerExec  = 1000
	maxRefusedPerExec = 500
	maxGapsKept       = 200
	maxWaitsPerSlice  = 200 // dependency waits kept per slice (oldest dropped, counted)
	maxCapacityWaits  = 500 // closed capacity waits kept (oldest dropped, counted)
	maxRecoveries     = 1000
	maxLimitHistory   = 200
	maxSliceHolds     = 8 // distinct hold reasons kept per slice (the first ones)
)

// State is the projection at one position.
type State struct {
	Format  int              `json:"format"`
	Epoch   string           `json:"epoch"`
	Pos     uint64           `json:"pos"`
	Applied int64            `json:"applied"`
	NotV3   int64            `json:"not_v3"`
	Kinds   map[string]int64 `json:"kinds"`
	// Partial says why history before some position is missing from this projection.
	Partial    string                `json:"partial,omitempty"`
	Factory    Factory               `json:"factory"`
	Project    Project               `json:"project"`
	Slices     map[string]*Slice     `json:"slices"`
	Cells      map[string]*Cell      `json:"cells"`
	Executions map[string]*Execution `json:"executions"`
	Gates      map[string]*HumanGate `json:"gates"`
	Runs       []*RunRecord          `json:"runs"`
	Gaps       []Gap                 `json:"gaps"`
	GapCounts  map[string]int64      `json:"gap_counts"`
	GapClasses map[string]int64      `json:"gap_classes"`
	Stream     StreamInfo            `json:"stream"`
	Metrics    *metrics.Table        `json:"metrics"`
	Pending    Pending               `json:"pending"`
	// CapacityWaits are closed execution-capacity waits (capacity.wait_changed waiting to released),
	// oldest first; the open ones are Pending.Capacity.
	CapacityWaits        []CapacityWait `json:"capacity_waits"`
	CapacityWaitsDropped int64          `json:"capacity_waits_dropped"`
	// SliceCapacityWaits are closed waits of a ready slice for a free place (scheduling.decided's
	// held[] with the supervisor's fixed sentence), oldest first; the open ones are
	// Pending.SliceCapacity.
	SliceCapacityWaits        []*SliceCapacityWait `json:"slice_capacity_waits"`
	SliceCapacityWaitsDropped int64                `json:"slice_capacity_waits_dropped"`
	// Recoveries are recovery.started events with their time, oldest first.
	Recoveries        []Recovery `json:"recoveries"`
	RecoveriesDropped int64      `json:"recoveries_dropped"`
	// LastMS is the latest order time of any event applied: what the projection holds up to.
	LastMS int64 `json:"last_ms"`
	// DroppedWaits are the waits no longer kept one by one, folded into flow cells as they were
	// dropped (flow_dropped.go); Sources tallies applied events per source class (flow_sources.go).
	DroppedWaits map[string]*WaitCell    `json:"dropped_waits"`
	Sources      map[string]*SourceTally `json:"sources"`

	// Derived lists cached for the position they were built at (never encoded).
	spanCache *spanSet
	markCache *markSet

	// dirty names the entities (cells, slices, executions) an event has touched since the
	// last checkpoint, so a checkpoint re-encodes only those and shares the rest (checkpoint.go).
	dirty map[string]struct{}
}

// Entity keys for checkpoints: one letter for the map, NUL, the id.
const (
	entCell      = "c\x00"
	entSlice     = "s\x00"
	entExecution = "x\x00"
)

// touch notes that an entity may have changed.
func (s *State) touch(prefix, id string) {
	if s.dirty == nil {
		s.dirty = map[string]struct{}{}
	}
	s.dirty[prefix+id] = struct{}{}
}

// NewState is the empty projection.
func NewState(epoch string) *State {
	s := &State{Format: FormatVersion, Epoch: epoch, Metrics: metrics.NewTable()}
	s.fill()
	return s
}

// fill makes every map non-nil (after decoding a checkpoint as well).
func (s *State) fill() {
	if s.Kinds == nil {
		s.Kinds = map[string]int64{}
	}
	if s.Slices == nil {
		s.Slices = map[string]*Slice{}
	}
	if s.Cells == nil {
		s.Cells = map[string]*Cell{}
	}
	if s.Executions == nil {
		s.Executions = map[string]*Execution{}
	}
	if s.Gates == nil {
		s.Gates = map[string]*HumanGate{}
	}
	if s.GapCounts == nil {
		s.GapCounts = map[string]int64{}
	}
	if s.GapClasses == nil {
		s.GapClasses = map[string]int64{}
	}
	if s.Metrics == nil {
		s.Metrics = metrics.NewTable()
	}
	if s.Metrics.Cells == nil {
		s.Metrics.Cells = map[string]map[string]*metrics.Agg{}
	}
	if s.Pending.Capacity == nil {
		s.Pending.Capacity = map[string]*Stamp{}
	}
	if s.Pending.SliceCapacity == nil {
		s.Pending.SliceCapacity = map[string]*SliceCapacityWait{}
	}
	if s.Pending.CostTickets == nil {
		s.Pending.CostTickets = map[string]bool{}
	}
	if s.Pending.LifecycleTickets == nil {
		s.Pending.LifecycleTickets = map[string]bool{}
	}
	for _, x := range s.Executions {
		fillExecution(x)
	}
}

func fillExecution(x *Execution) {
	if x.Agents == nil {
		x.Agents = map[string]*Agent{}
	}
	if x.Queued == nil {
		x.Queued = map[string]*Agent{}
	}
	if x.Tools == nil {
		x.Tools = map[string]*Tool{}
	}
	if x.Workflows == nil {
		x.Workflows = map[string]*Workflow{}
	}
}

// Pending holds fold bookkeeping that is part of the state (so checkpoints carry it).
type Pending struct {
	Capacity map[string]*Stamp `json:"capacity"` // ticket -> capacity wait opened
	// SliceCapacity is slice -> its open wait for a free place.
	SliceCapacity    map[string]*SliceCapacityWait `json:"slice_capacity"`
	CostTickets      map[string]bool               `json:"cost_tickets"`      // tickets already counted in K4's denominator
	LifecycleTickets map[string]bool               `json:"lifecycle_tickets"` // tickets already counted in C2's denominator
}

// StreamInfo is what the execution stream said about itself.
type StreamInfo struct {
	ClaudeCodeVersion string `json:"claude_code_version,omitempty"`
	Sessions          int64  `json:"sessions"`
}

// Factory is the Factory's recorded mode and the scheduler's last decision.
type Factory struct {
	State          string             `json:"state"` // unknown | observe | supervised | paused | disabled
	Autonomy       string             `json:"autonomy,omitempty"`
	AllowMerge     *bool              `json:"allow_merge"`
	Persistent     *bool              `json:"persistent"`
	Limits         map[string]float64 `json:"limits,omitempty"`
	PausedReason   string             `json:"paused_reason,omitempty"`
	Since          *Stamp             `json:"since"`
	SchedulerState string             `json:"scheduler_state,omitempty"`
	LastDecision   *Stamp             `json:"last_decision"`
	Held           []Held             `json:"held"`
	Dispatched     []string           `json:"dispatched"`
	Started        []string           `json:"started"`
	// LimitHistory is every limit factory.activated recorded and when it applied, oldest first.
	LimitHistory []LimitSpan `json:"limit_history"`
}

// LimitSpan is one recorded Factory limit (max_parallel, ...) from the activation that set it to
// the next activation or disablement (open while it still applies).
type LimitSpan struct {
	Name  string  `json:"name"`
	Value float64 `json:"value"`
	From  *Stamp  `json:"from"`
	To    *Stamp  `json:"to"`
}

// CapacityWait is one closed execution-capacity wait for a ticket.
type CapacityWait struct {
	TicketID string `json:"ticket_id"`
	Opened   *Stamp `json:"opened"`
	Released *Stamp `json:"released"`
}

// SliceCapacityWait is a ready slice's wait for a free place, reconstructed from the scheduler's
// recorded decisions (rule "held-sentence"): a decision is a sample, not the moment the wait began
// or ended, so both ends are bounded by decisions (Opened: from the previous decision to the one
// that first held it; Released: from the last decision that held it to what ended it).
type SliceCapacityWait struct {
	SliceID string `json:"slice_id"`
	EpicID  string `json:"epic_id,omitempty"`
	// Limit is the number of places the sentence says were in use of ("<n> of <limit> in use").
	Limit    int64  `json:"limit"`
	Why      string `json:"why"`
	Opened   *Stamp `json:"opened"`
	LastHeld *Stamp `json:"last_held"`
	Released *Stamp `json:"released"`
}

// Recovery is one recovery.started, with its time.
type Recovery struct {
	Kind        string `json:"kind"`
	ExecutionID string `json:"execution_id,omitempty"`
	TicketID    string `json:"ticket_id,omitempty"`
	At          *Stamp `json:"at"`
}

// Held is one item the scheduler held, with its recorded reason (MACH-written prose, scrubbed).
type Held struct {
	SliceID  string `json:"slice_id,omitempty"`
	TicketID string `json:"ticket_id,omitempty"`
	Why      string `json:"why"`
}

// Project is the project's own facts.
type Project struct {
	ProjectID     string `json:"project_id,omitempty"`
	CommitSeen    string `json:"commit_seen,omitempty"`
	CommitAt      *Stamp `json:"commit_at"`
	LastValidated *Stamp `json:"last_validated"`
	IntakeRefused int64  `json:"intake_refused"`
}

// Slice is a product slice and its current revision's scheduler facts.
type Slice struct {
	SliceID      string   `json:"slice_id"`
	EpicID       string   `json:"epic_id,omitempty"` // M11: the epic it belongs to, "" when not recorded
	Issue        int64    `json:"issue,omitempty"`   // M11: its GitHub issue number, 0 when it came from a folder or is not recorded
	Revision     *int64   `json:"revision"`
	TicketID     string   `json:"ticket_id,omitempty"`
	State        string   `json:"state"` // completed | active | ready | blocked | superseded | unknown
	Dependencies []string `json:"dependencies"`
	DependsOn    []string `json:"depends_on"`
	Reasons      []string `json:"last_reasons"`
	Commit       string   `json:"commit,omitempty"`
	Materialized *Stamp   `json:"materialized"`
	// FirstMaterialized is when the current revision was first materialized: a reissue of the same
	// revision to another ticket does not make the slice newly eligible (M6.5); a new revision does.
	FirstMaterialized *Stamp          `json:"first_materialized,omitempty"`
	Blocked           *Stamp          `json:"blocked"`
	Resolved          *Stamp          `json:"resolved"`
	Scheduled         *Stamp          `json:"scheduled"`
	Integrated        *Stamp          `json:"integrated"`
	Superseded        *Stamp          `json:"superseded"`
	Revisions         []SliceRevision `json:"revisions"`
	// PendingRevision is a newer approved revision that waits while work in the line builds the
	// current one (intake never changes work in progress; a person decides). nil when none.
	PendingRevision *int64        `json:"pending_revision,omitempty"`
	History         []StateChange `json:"history"`
	// Waits is every dependency wait (dependency.blocked to dependency.resolved), oldest first;
	// an unresolved one has no end. WaitsDropped counts the oldest ones no longer kept.
	Waits        []*DependencyWait `json:"waits"`
	WaitsDropped int64             `json:"waits_dropped"`
	// Title is the slice's title for its current revision, as the intake ledger records it
	// (slice.materialized data.title, product prose: see redact.FreeTextFields); "" when not recorded.
	Title string `json:"title,omitempty"`
	// EpicTitle is the name of its epic, recorded the same way (slice.materialized data.epic_title, M11).
	EpicTitle string `json:"epic_title,omitempty"`
	// Holds are the scheduler's recorded reasons for holding the slice other than a free place
	// (scheduling.decided held[].why, prose), each with the first decision that recorded it,
	// oldest first, at most maxSliceHolds. A capacity hold is a SliceCapacityWait instead.
	Holds []SliceHold `json:"holds,omitempty"`
}

// SliceHold is one recorded reason the scheduler held a slice (M6.6 D2). Only the words are
// recorded, not a code: nothing classifies them (a person, a policy, a limit).
type SliceHold struct {
	Why string `json:"why"`
	At  *Stamp `json:"at"`
}

// DependencyWait is one recorded dependency wait of a slice.
type DependencyWait struct {
	Revision   *int64   `json:"revision"`
	Blocked    *Stamp   `json:"blocked"`
	Resolved   *Stamp   `json:"resolved"`
	Superseded *Stamp   `json:"superseded"` // a new revision (or a supersession) replaced the slice while it waited
	Reasons    []string `json:"reasons"`
	DependsOn  []string `json:"depends_on"`
}

// open reports a wait with no recorded end.
func (w *DependencyWait) open() bool { return w.Resolved == nil && w.Superseded == nil }

// SliceRevision is an earlier revision of a slice, as it stood when the next one arrived.
type SliceRevision struct {
	Revision *int64 `json:"revision"`
	TicketID string `json:"ticket_id,omitempty"`
	State    string `json:"state"`
	At       *Stamp `json:"materialized"`
}

// StateChange is one scheduler state a slice entered.
type StateChange struct {
	State   string `json:"state"`
	EventID string `json:"event_id"`
	Pos     uint64 `json:"pos"`
	At      *int64 `json:"at_ms"`
}

// Cell is one ticket's cell and its station history.
type Cell struct {
	TicketID     string `json:"ticket_id"`
	CellInstance string `json:"cell_instance,omitempty"`
	SliceID      string `json:"slice_id,omitempty"`
	EpicID       string `json:"epic_id,omitempty"`
	Issue        int64  `json:"issue,omitempty"`
	Revision     *int64 `json:"revision"`
	Stage        string `json:"stage,omitempty"`
	StageSource  string `json:"stage_source,omitempty"` // the event kind that set it
	Risk         string `json:"risk,omitempty"`
	AppType      string `json:"app_type,omitempty"`
	// AppTypeSource is the event that recorded the app type (the plan's exit), "" when a run
	// record gave it. Contracts and TasksPlanned are the plan exit's counts.
	AppTypeSource string `json:"app_type_source,omitempty"`
	Contracts     *int64 `json:"contracts,omitempty"`
	TasksPlanned  *int64 `json:"tasks_planned,omitempty"`
	FirstSeen     *Stamp `json:"first_seen"`
	Updated       *Stamp `json:"updated"`
	Lifecycle     bool   `json:"lifecycle"`
	CurrentVisit  string `json:"current_visit,omitempty"`
	Round         *int64 `json:"round"`
	// RoundMax is the round limit a person's carry-on record set (nil: the configured limit), and
	// CarriedOn each carry-on, oldest first: a fresh allowance ("person-start") or one more round
	// ("person-decision").
	RoundMax     *int64         `json:"round_max"`
	RoundBase    *int64         `json:"round_base"`
	CarriedOn    []*CarriedOn   `json:"carried_on,omitempty"`
	Visits       []*Visit       `json:"visits"`
	Gates        []*Gate        `json:"gates"`
	GatesDropped int64          `json:"gates_dropped"`
	Tasks        []*Task        `json:"tasks"`
	Checks       []*Check       `json:"checks"`
	Targets      []Target       `json:"targets"`
	Reviews      []*ReviewRound `json:"reviews"`
	Findings     []Finding      `json:"findings"`
	Approvals    []*Approval    `json:"approvals"`
	Merge        *Merge         `json:"merge"`
	Cleanup      *Cleanup       `json:"cleanup"`
	Executions   []string       `json:"executions"`
	Archived     bool           `json:"archived"`
	// Abandoned is cleanup's abandon run record (run.recorded outcome "abandoned"; M7 N7): the
	// ticket is closed, not waiting on anyone. ReissuedAs is the ticket intake reissued its slice
	// to afterwards (slice.materialized for the same slice with another ticket), else "".
	Abandoned  *Stamp         `json:"abandoned,omitempty"`
	ReissuedAs string         `json:"reissued_as,omitempty"`
	Began      *Began         `json:"history_began"`
	Artifacts  ArtifactCounts `json:"artifacts"`
	Dropped    int64          `json:"dropped"`
	// MOpen are the indexes of visits C1 counts as open or inferred: the ones a later record can
	// still reclassify (metric_visits.go).
	MOpen []int `json:"m_open,omitempty"`
	// MT1Day is the day T1's coverage counts this ticket as merged by its run record with no merge in
	// its lifecycle log ("" when not; "-" for no day).
	MT1Day string `json:"m_t1_day,omitempty"`
	// MRunBlockers is the blockers the ticket's run record counts; MR2Day and MR2Ex are how many of
	// them R2's coverage shows as excluded (no review finding for them) and on which day.
	MRunBlockers int64  `json:"m_run_blockers,omitempty"`
	MR2Day       string `json:"m_r2_day,omitempty"`
	MR2Ex        int64  `json:"m_r2_ex,omitempty"`
	// Change is what the groom station's last exit recorded of the ticket's size (M18): "small" for a
	// small change, "full" for a full slice (an exit that names no kind, as every exit did before
	// M18). A small change that became a full slice is "full", with Widened set and the rule's code in
	// WidenedRule ("" on a person's word). "" until a groom exit is read.
	Change      string `json:"change,omitempty"`
	Widened     bool   `json:"widened,omitempty"`
	WidenedRule string `json:"widened_rule,omitempty"`
	// A ticket used again for a new run (a slice reissued after its work was abandoned keeps its
	// ticket; its new cell folder is a new cell instance). RunStarted is when the run the cell's
	// state describes began (its first record); RunFrom is where that run's entries begin in the
	// lists above, which keep every run's entries for the metrics keyed by ticket. EarlierRuns are
	// the runs before it, oldest first. RunRecordsUnattributed counts run records that could not
	// be told to belong to one run.
	RunStarted *Stamp `json:"run_started,omitempty"`
	ClosedAt   *Stamp `json:"closed_at,omitempty"` // when cleanup's record or the run record closed the run

	RunFrom                RunFrom       `json:"run_from"`
	EarlierRuns            []*EarlierRun `json:"earlier_runs,omitempty"`
	RunRecordsUnattributed int64         `json:"run_records_unattributed,omitempty"`
	// RunRecords counts the run records of the run at work (cleanup writes one as it closes a run).
	RunRecords int `json:"run_records,omitempty"`
	// Parked is a person's "not now" (ticket.parked, 0.37.0) until ticket.unparked: when, how it was
	// recorded and the stage it was at. Nil when the ticket is not parked. Who and why stay in cell.json.
	Parked *Parked `json:"parked,omitempty"`
}

// Parked is a ticket a person set aside (0.37.0): codes and the moment only.
type Parked struct {
	Via   string `json:"via,omitempty"`
	Stage string `json:"stage,omitempty"`
	At    *Stamp `json:"at"`
}

// RunFrom: where the current run's entries begin in a cell's lists.
type RunFrom struct {
	Visits    int `json:"visits"`
	Gates     int `json:"gates"`
	Tasks     int `json:"tasks"`
	Checks    int `json:"checks"`
	Reviews   int `json:"reviews"`
	Findings  int `json:"findings"`
	Approvals int `json:"approvals"`
}

// EarlierRun is one finished run of a ticket used again: its cell instance, when its records
// begin and end, and how it ended as its own records say. Outcome is "" when no record of it says.
type EarlierRun struct {
	CellInstance string `json:"cell_instance"`
	Started      *Stamp `json:"started"`
	Ended        *Stamp `json:"ended"`
	Stage        string `json:"stage,omitempty"`
	Outcome      string `json:"outcome,omitempty"`
	Merged       bool   `json:"merged"`
	Abandoned    bool   `json:"abandoned"`
	Archived     bool   `json:"archived"`
	Visits       int    `json:"visits"`
	RunRecords   int    `json:"run_records"`
}

// ArtifactCounts counts artifact.recorded events by nature and integrity.
type ArtifactCounts struct {
	Recorded int64 `json:"recorded"`
	Evidence int64 `json:"evidence"`
	Verified int64 `json:"verified"` // evidence with integrity match
	Mismatch int64 `json:"mismatch"`
	Missing  int64 `json:"missing"`
}

// Visit is one station visit.
type Visit struct {
	VisitID     string `json:"visit_id"`
	Station     string `json:"station"`
	Round       *int64 `json:"round"`
	Entered     *Stamp `json:"entered"`
	Exited      *Stamp `json:"exited"`
	Outcome     string `json:"outcome,omitempty"`
	StageIn     string `json:"stage_in,omitempty"`
	StageOut    string `json:"stage_out,omitempty"`
	Action      string `json:"action,omitempty"`
	Resumed     bool   `json:"resumed"`
	Head        string `json:"head,omitempty"`
	ClosedBy    string `json:"closed_by,omitempty"`
	DurationMS  *int64 `json:"recorded_duration_ms"`
	ExecutionID string `json:"execution_id,omitempty"`
	Restarts    int64  `json:"restarts"`
	// MBasis and MDay are how C1 counts this visit now (open, inferred, measured, bounded,
	// unknown) and on which day: the visit span's own classification (visitEnd), so the metric and
	// its contributors agree by construction (metric_visits.go).
	MBasis string `json:"m_basis,omitempty"`
	MDay   string `json:"m_day,omitempty"`
}

// Gate is one gate evaluation.
type Gate struct {
	Gate       string `json:"gate"`
	Verdict    string `json:"verdict"`
	ReasonCode string `json:"reason_code,omitempty"`
	Subject    string `json:"subject,omitempty"`
	Status     string `json:"status,omitempty"`
	AuditTier  string `json:"audit_tier,omitempty"`
	Lane       string `json:"lane,omitempty"` // revision 9 (M22): the lane a build gate names
	VisitID    string `json:"visit_id,omitempty"`
	Round      *int64 `json:"round"`
	At         *Stamp `json:"at"`
}

// Task is one recorded build task step.
type Task struct {
	TaskID   string `json:"task_id"`
	Kind     string `json:"kind,omitempty"`
	Step     string `json:"step,omitempty"`
	FirstRun string `json:"first_run,omitempty"`
	Suite    string `json:"suite,omitempty"`
	Commit   string `json:"commit,omitempty"`
	Lane     string `json:"lane,omitempty"` // revision 9 (M22): built in this lane; Commit is then the lane's own commit
	VisitID  string `json:"visit_id,omitempty"`
	Round    *int64 `json:"round"`
	At       *Stamp `json:"at"`
}

// Check is one recorded verification check.
type Check struct {
	TargetID   string     `json:"target_id"`
	TargetKind string     `json:"target_kind,omitempty"`
	Result     string     `json:"result"`
	Evidence   []Evidence `json:"evidence"`
	Rerecorded bool       `json:"rerecorded"`
	VisitID    string     `json:"visit_id,omitempty"`
	Round      *int64     `json:"round"`
	At         *Stamp     `json:"at"`
}

// Evidence is one file a check names.
type Evidence struct {
	File   string `json:"file"`
	SHA256 string `json:"sha256"`
	Bytes  *int64 `json:"bytes"`
}

// Target is one verification target listed for a visit.
type Target struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
}

// ReviewRound is one judging round's review.
type ReviewRound struct {
	Round                 *int64 `json:"round"`
	VisitID               string `json:"visit_id,omitempty"`
	Risk                  string `json:"risk,omitempty"`
	MaxRounds             *int64 `json:"max_rounds"`
	ApprovalsNeeded       *int64 `json:"approvals_needed"`
	HumanApprovalRequired bool   `json:"human_approval_required"`
	Tuning                bool   `json:"tuning"`
	Delta                 bool   `json:"delta"`
	Restarted             int64  `json:"restarted"`
	// Repeats counts decisions this judging round took again after an earlier one (a repeat in
	// review/round-N.k after the merge station voided an approval, M7); the round is still one
	// judging round, and its standing decision is the last.
	Repeats   int64             `json:"repeats,omitempty"`
	Panel     []Seat            `json:"panel"`
	Started   *Stamp            `json:"started"`
	Verdicts  []Verdict         `json:"verdicts"`
	Outcome   string            `json:"outcome,omitempty"`
	Approvals *int64            `json:"approvals"`
	Votes     map[string]string `json:"votes,omitempty"`
	// AdvisoryVotes are the advisory seats' votes (0.52.0), kept apart from Votes: an advisory
	// seat's vote never changes the outcome. AdvisoryFindings counts their findings.
	AdvisoryVotes    map[string]string `json:"advisory_votes,omitempty"`
	AdvisoryFindings *int64            `json:"advisory_findings,omitempty"`
	Blockers         *int64            `json:"blockers"`
	SecurityVeto     bool              `json:"security_veto"`
	Decided          *Stamp            `json:"decided"`
	// SecuritySeat: the standing decision was counted in R3 (its panel had a security seat), so a
	// repeat's decision takes its place there as it does in R1 (M15).
	SecuritySeat bool `json:"security_seat,omitempty"`
}

// hasVerdict reports whether the cell already holds a verify.verdict evaluation of a round (a
// re-verification in the same round after the merge station voided an approval, M13).
func hasVerdict(c *Cell, round int64) bool {
	for _, g := range c.Gates {
		if g.Gate == "verify.verdict" && g.Round != nil && *g.Round == round {
			return true
		}
	}
	return false
}

// Seat is a panel seat.
type Seat struct {
	Seat     string `json:"seat"`
	Model    string `json:"model,omitempty"`
	Advisory bool   `json:"advisory,omitempty"` // 0.52.0: a project's advisory seat; its vote never counts
}

// Verdict is one seat's vote.
type Verdict struct {
	Seat     string   `json:"seat"`
	Vote     string   `json:"vote"`
	Blockers int64    `json:"blockers"`
	Notes    int64    `json:"notes"`
	Rules    []string `json:"rules"`
	Model    string   `json:"model,omitempty"`
	At       *Stamp   `json:"at"`
	Advisory bool     `json:"advisory,omitempty"` // 0.52.0: an advisory seat's verdict, never counted
	Text     bool     `json:"text,omitempty"`     // 0.52.0: the seat handed in free text only (vote NONE)
}

// Finding is a reconstructed review finding (model-written title, shown as text).
type Finding struct {
	Round    *int64 `json:"round"`
	Seat     string `json:"seat"`
	N        int64  `json:"n"`
	Severity string `json:"severity"`
	Rule     string `json:"rule,omitempty"`
	FileRel  string `json:"file_rel,omitempty"`
	Title    string `json:"title"`
	Nature   string `json:"nature"` // always "prose": written by an agent
	// Advisory: a finding of an advisory seat (0.52.0). It never blocks, so R2 never counts it.
	Advisory bool `json:"advisory,omitempty"`
}

// Approval is a recorded human approval (never a name).
type Approval struct {
	Round     *int64 `json:"round"`
	ByRole    string `json:"by_role"`
	NoteGiven bool   `json:"note_given"`
	// Decision is what the person answered: APPROVED, or SENT_BACK (M9: the change went back to
	// the build station). A record with no decision, or one this observer does not know, is an
	// approval, as it always was. The cell's approvals list carries both; a reader counting
	// approvals counts only APPROVED.
	Decision string `json:"decision"`
	At       *Stamp `json:"at"`
}

// The person's answers at the approval gate.
const (
	DecisionApproved = "APPROVED"
	DecisionSentBack = "SENT_BACK"
	// ClosedSentBack is a human gate's closed_by (and its wait span's outcome) when the person
	// sent the change back; an approval keeps closed_by human.approval_recorded.
	ClosedSentBack = "sent-back"
)

// HumanDecision reads human.approval_recorded's decision: SENT_BACK in any case is a send-back;
// anything else, a missing or unknown value included, is an approval.
func HumanDecision(v any) string {
	if s, ok := v.(string); ok && strings.EqualFold(strings.TrimSpace(s), DecisionSentBack) {
		return DecisionSentBack
	}
	return DecisionApproved
}

// Approved reports whether the person approved (not sent the change back).
func (a *Approval) Approved() bool { return a.Decision != DecisionSentBack }

// Merge is the cell's merge.
type Merge struct {
	Method         string `json:"method,omitempty"`
	MergeCommit    string `json:"merge_commit,omitempty"`
	ApprovedCommit string `json:"approved_commit,omitempty"`
	LandedCommit   string `json:"landed_commit,omitempty"`
	Revalidated    bool   `json:"revalidated"`
	PullRequest    *int64 `json:"pull_request"`
	At             *Stamp `json:"at"`
}

// Cleanup is the cell's cleanup.
type Cleanup struct {
	Outcome string `json:"outcome,omitempty"`
	Archive string `json:"archive,omitempty"`
	Bundle  bool   `json:"bundle"`
	At      *Stamp `json:"at"`
}

// Began says history for the cell begins part-way.
type Began struct {
	Reason string `json:"reason"`
	Stage  string `json:"stage,omitempty"`
	At     *Stamp `json:"at"`
}

// HumanGate is a wait for a person: an approval a review asked for, or a ticket the supervisor
// parked for a person.
type HumanGate struct {
	Key      string `json:"key"`
	Kind     string `json:"kind"` // approval | required
	TicketID string `json:"ticket_id,omitempty"`
	SliceID  string `json:"slice_id,omitempty"`
	Round    *int64 `json:"round"`
	Reason   string `json:"reason,omitempty"`
	// Code is why the supervisor parked the ticket, when the execution it parked after recorded it:
	// not_progressing (workflow-stuck | same-refusal, M7). The words are the page's.
	Code     string `json:"code,omitempty"`
	Opened   *Stamp `json:"opened"`
	Closed   *Stamp `json:"closed"`
	ClosedBy string `json:"closed_by,omitempty"`
}

// Execution is one supervised execution.
type Execution struct {
	ExecutionID    string             `json:"execution_id"`
	TicketID       string             `json:"ticket_id,omitempty"`
	SliceID        string             `json:"slice_id,omitempty"`
	RunnerID       string             `json:"runner_id,omitempty"`
	Attempt        *int64             `json:"attempt"`
	Workflow       string             `json:"workflow,omitempty"`
	Until          string             `json:"until,omitempty"`
	Limits         map[string]float64 `json:"limits,omitempty"`
	Claimed        *Stamp             `json:"claimed"`
	Started        *Stamp             `json:"started"`
	ProcessStarted *Stamp             `json:"process_started"`
	ProcessEnded   *Stamp             `json:"process_ended"`
	Ended          string             `json:"ended,omitempty"` // exited | timed-out | interrupted | could-not-start
	ExitCode       *int64             `json:"exit_code"`
	Seconds        *int64             `json:"seconds"`
	Completed      *Stamp             `json:"completed"`
	Failed         *Stamp             `json:"failed"`
	StageAtStart   string             `json:"stage_at_start,omitempty"`
	StageAtEnd     string             `json:"stage_at_end,omitempty"`
	Next           string             `json:"next,omitempty"`
	WaitingFor     string             `json:"waiting_for,omitempty"`
	How            string             `json:"how,omitempty"`
	ClaudeError    string             `json:"claude_error,omitempty"`
	CostUSD        *float64           `json:"cost_usd"` // execution.completed (MACH-recorded)
	RefusedTools   []string           `json:"refused_tools"`
	RefusedFinal   bool               `json:"refused_final,omitempty"` // execution.completed recorded RefusedTools
	Recovery       []string           `json:"recovery"`
	// UnknownAt is the first outcome-unknown recovery for this execution: an execution with no
	// recorded end ended no later than it.
	UnknownAt *Stamp `json:"unknown_at,omitempty"`
	// Released is the scheduling decision that held this execution's ticket in the same pass that
	// claimed it, with nothing started: the supervisor released the claim without starting it
	// (ledger state "released", how "not-started"; M7 D10). Reconstructed from the pass, never
	// set once anything of the execution started or ended.
	Released *Stamp `json:"released,omitempty"`
	// NotProgressing is execution.failed's not_progressing (workflow-stuck | same-refusal; M7).
	NotProgressing string               `json:"not_progressing,omitempty"`
	Usage          *Usage               `json:"usage"`
	Session        *Session             `json:"session"`
	Workflows      map[string]*Workflow `json:"workflows"`
	Agents         map[string]*Agent    `json:"agents"`
	Queued         map[string]*Agent    `json:"queued"`
	Tools          map[string]*Tool     `json:"tools"`
	ToolsDropped   int64                `json:"tools_dropped"`
	Refused        []Refusal            `json:"refused"`
	Visits         []string             `json:"visits"`
	// Provenance is the snapshot the supervisor took once, when it started this execution (event
	// revision 3: execution.started.provenance), or nil; ProvenanceReason says why it is nil. It is
	// never filled in afterwards. SourceCommit is the intake log's product source commit on that start.
	Provenance       map[string]any `json:"provenance"`
	ProvenanceReason string         `json:"provenance_reason,omitempty"`
	SourceCommit     string         `json:"source_commit,omitempty"`
	// MUnknownDay is the day S2 counts this execution as of unknown outcome (ExecStateIn), or ""
	// while it does not (metric_visits.go syncExecutions).
	MUnknownDay string `json:"m_unknown_day,omitempty"`
	// MUsageDay is the day K2 and K3's coverage counts this completed execution as having no usage
	// record ("" when it has one or has not completed).
	MUsageDay string `json:"m_usage_day,omitempty"`
	// MK1FailedDay is the day K1's coverage counts this execution as failed (exK1Failed), "" when it
	// does not; a later execution.completed moves it out again.
	MK1FailedDay string `json:"m_k1_failed_day,omitempty"`
}

// Usage is execution.usage: Claude-reported cost and tokens, per execution and per model.
type Usage struct {
	TotalCostUSD    *float64               `json:"total_cost_usd"`
	Subtype         string                 `json:"subtype,omitempty"`
	IsError         *bool                  `json:"is_error"`
	TerminalReason  string                 `json:"terminal_reason,omitempty"`
	BudgetExhausted bool                   `json:"budget_exhausted"`
	Models          map[string]*ModelUsage `json:"models"`
	// CostComplete (schema revision 1): false when the stream says the reported spend may be
	// lower than what was spent; nil from a revision-0 event, which did not say.
	CostComplete          *bool    `json:"cost_complete"`
	CostIncompleteReasons []string `json:"cost_incomplete_reasons"`
	At                    *Stamp   `json:"at"`
}

// ModelUsage is one model's recorded use within one execution.
type ModelUsage struct {
	CostUSD             *float64 `json:"cost_usd"`
	InputTokens         *int64   `json:"input_tokens"`
	OutputTokens        *int64   `json:"output_tokens"`
	CacheReadTokens     *int64   `json:"cache_read_tokens"`
	CacheCreationTokens *int64   `json:"cache_creation_tokens"`
}

// Session is session.initialized.
type Session struct {
	ClaudeCodeVersion string `json:"claude_code_version,omitempty"`
	Model             string `json:"model,omitempty"`
	PermissionMode    string `json:"permission_mode,omitempty"`
}

// Workflow is one Dynamic Workflow run inside an execution.
type Workflow struct {
	Ref          string   `json:"ref"`
	Workflow     string   `json:"workflow,omitempty"`
	Tickets      []string `json:"tickets"`
	Phases       []Phase  `json:"phases"`
	Started      *Stamp   `json:"started"`
	Finished     *Stamp   `json:"finished"`
	Status       string   `json:"status,omitempty"` // completed | killed | unknown; never from result.subtype
	StopReason   string   `json:"stop_reason,omitempty"`
	TotalTokens  *int64   `json:"total_tokens"`
	ToolUses     *int64   `json:"tool_uses"`
	DurationMS   *int64   `json:"duration_ms"`
	WorkflowJSON bool     `json:"workflow_json"`
}

// Phase is a declared workflow phase (a list, never a moment).
type Phase struct {
	Index int64  `json:"index"`
	Title string `json:"title"`
}

// Agent is a workflow agent (or an Agent-tool sub-agent) as its snapshots showed it. It carries
// a token total and a tool-call count, never a cost and never individual tool calls.
type Agent struct {
	AgentID    string            `json:"agent_id,omitempty"`
	Workflow   string            `json:"workflow,omitempty"`
	Index      *int64            `json:"index"`
	Label      string            `json:"label,omitempty"`
	Phase      string            `json:"phase,omitempty"`
	PhaseIndex *int64            `json:"phase_index"`
	AgentType  string            `json:"agent_type,omitempty"`
	Model      string            `json:"model,omitempty"`
	AgentTry   *int64            `json:"agent_try"`
	TicketID   string            `json:"ticket_id,omitempty"`
	Station    string            `json:"station,omitempty"`
	Seat       string            `json:"seat,omitempty"`
	Inferred   map[string]string `json:"inferred,omitempty"`
	Queued     *Stamp            `json:"queued"`
	Started    *Stamp            `json:"started"`
	Progressed *Stamp            `json:"progressed"`
	Finished   *Stamp            `json:"finished"`
	Status     string            `json:"status"` // queued | running | done | error | unknown
	DurationMS *int64            `json:"duration_ms"`
	Tokens     *int64            `json:"tokens"`
	ToolCalls  *int64            `json:"tool_calls"`
	LastTool   string            `json:"last_tool,omitempty"`
	Refused    int64             `json:"refused"`
}

// Tool is one main-loop or Agent-tool sub-agent tool call (never a workflow agent's).
type Tool struct {
	ToolCallID  string `json:"tool_call_id"`
	AgentID     string `json:"agent_id,omitempty"`
	Tool        string `json:"tool"`
	TargetClass string `json:"target_class,omitempty"`
	Script      string `json:"script,omitempty"`
	PathRel     string `json:"path_rel,omitempty"`
	Called      *Stamp `json:"called"`
	Returned    *Stamp `json:"returned"`
	Status      string `json:"status"` // running | ok | error | unknown
	DurationMS  *int64 `json:"duration_ms"`
}

// Refusal is one refused tool call.
type Refusal struct {
	Tool    string `json:"tool"`
	Summary string `json:"summary,omitempty"`
	AgentID string `json:"agent_id,omitempty"`
	At      *Stamp `json:"at"`
}

// RunRecord is run.recorded: one finished ticket, as cleanup wrote it.
type RunRecord struct {
	TicketID               string   `json:"ticket_id"`
	SliceID                string   `json:"slice_id,omitempty"`
	RecordVersion          *int64   `json:"record_version"`
	Outcome                string   `json:"outcome"`
	Rounds                 *float64 `json:"rounds"` // a number: observe.py counts fractions too
	FirstPass              bool     `json:"first_pass"`
	VerifyFailures         int64    `json:"verify_failures"`
	ReviewRejections       int64    `json:"review_rejections"`
	Escalated              bool     `json:"escalated"`
	HumanApproval          bool     `json:"human_approval"`
	Deviations             int64    `json:"deviations"`
	Blockers               int64    `json:"blockers"`
	TestsSeenFailingFirst  float64  `json:"tests_seen_failing_first"`   // a number: observe.py sums fractions too
	TestsPassingOnFirstRun float64  `json:"tests_passing_on_first_run"` // as above
	Risk                   string   `json:"risk,omitempty"`
	AppType                string   `json:"app_type,omitempty"`
	MergeMethod            string   `json:"merge_method,omitempty"`
	MergeCommit            string   `json:"merge_commit,omitempty"`
	ClosedAt               *Stamp   `json:"closed_at"`
	EventID                string   `json:"event_id"`
}

// Gap is a recorded history gap.
type Gap struct {
	SourceKey string `json:"source_key"`
	FromSeq   *int64 `json:"from_seq"`
	ToSeq     *int64 `json:"to_seq"`
	Reason    string `json:"reason"`
	Class     string `json:"class"`
	Lost      bool   `json:"history_lost"`
	Count     *int64 `json:"count"`
	EventID   string `json:"event_id"`
	Pos       uint64 `json:"pos"`
	At        *Stamp `json:"at"`
	// NoticedMS is when the observer noticed it (the gap record's observed_at), Unix ms; nil when
	// not recorded.
	NoticedMS *int64 `json:"noticed_ms,omitempty"`
}

// CarriedOn is one record of a person changing a ticket's rounds (rounds.py): a carry-on past its stop
// ("carried-on-by-person") or a fresh count when a person started the Factory ("rounds-reset"); who
// gave them ("person-start", "person-decision"; "" when not recorded), the round a person reads and its
// limit, the round's own number since the ticket began, the rounds that no longer count, and when.
type CarriedOn struct {
	Outcome   string `json:"outcome"`
	Round     *int64 `json:"round"`
	Max       *int64 `json:"max"`
	Number    *int64 `json:"number"`
	Base      *int64 `json:"base"`
	By        string `json:"by,omitempty"`
	StoppedAt string `json:"stopped_at,omitempty"`
	At        *Stamp `json:"at"`
}
