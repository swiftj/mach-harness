package core

import (
	"encoding/json/jsontext"
	"fmt"

	"mach/internal/store"
	"mach/internal/work"
)

// Record is build.json, a ticket's build, and lane.json, one lane's: the two have one shape, since a lane is the
// ticket's build with another working copy and its own tasks. The fields only a lane's record holds are marked; the
// ticket's build never writes them.
//
// A field more than one part of the station reads is typed here. A record one part owns alone (the test runner's
// calibrations, a lane's batches) may be typed by that part and reached with Extra and SetExtra, as work.Cell does for
// the stations' fields of cell.json; nothing another version wrote is lost either way.
type Record struct {
	TicketID string  `json:"ticket_id,omitzero"`
	SliceID  *string `json:"slice_id,omitzero"`

	// A lane's record only: its name, branch, the commit its branch forked from, and its life.
	Lane           string           `json:"lane,omitzero"`
	Branch         string           `json:"branch,omitzero"`
	Fork           string           `json:"fork,omitzero"`
	Status         string           `json:"status,omitzero"` // "open", "done"
	OpenedAt       string           `json:"opened_at,omitzero"`
	MadeAt         string           `json:"made_at,omitzero"` // when its working copy was made; a lane made again has another
	Build          string           `json:"build,omitzero"`   // the build (its started_at) the lane belongs to
	Holder         *string          `json:"holder,omitzero"`
	HandedAt       string           `json:"handed_at,omitzero"`
	EarlierHolders []jsontext.Value `json:"earlier_holders,omitzero"`
	WorktreeSecs   *float64         `json:"worktree_seconds,omitzero"`
	Restarted      jsontext.Value   `json:"restarted,omitzero"`
	Remade         []jsontext.Value `json:"remade,omitzero"`
	LastStepAt     string           `json:"last_step_at,omitzero"`
	FinishedAt     string           `json:"finished_at,omitzero"`
	FinalSuite     *string          `json:"final_suite,omitzero"`

	Loop      int     `json:"loop"`
	StartedAt string  `json:"started_at,omitzero"`
	Baseline  string  `json:"baseline,omitzero"` // the commit the build started from
	Audit     *Audit  `json:"audit,omitzero"`
	Hardening bool    `json:"hardening"`
	TestCmd   *string `json:"test_cmd"`
	LintCmd   *string `json:"lint_cmd"`
	FormatCmd *string `json:"format_cmd,omitzero"`
	SetupCmd  *string `json:"setup_cmd,omitzero"`

	// What the start ran before any change, and how long it expects the build's tests to take.
	BaselineRun *BaselineRun `json:"baseline_run,omitzero"`
	Estimate    *Estimate    `json:"estimate,omitzero"`
	// Where the setup command last ran, by working copy; and how lint did before any change.
	SetupRuns   map[string]SetupRun `json:"setup_runs,omitzero"`
	LintAtStart *LintAtStart        `json:"lint_at_start,omitzero"`
	// The whole-suite runs that failed outside the ticket and passed when run once more.
	SuspectedFlaky []FlakyEntry `json:"suspected_flaky,omitzero"`

	// Suite is how the whole suite stood after the last step: "green", "red" or "unknown".
	Suite      string      `json:"suite,omitzero"`
	Tasks      []Task      `json:"tasks"`
	TestFiles  []string    `json:"test_files"`
	Deviations []Deviation `json:"deviations"`

	MainMerges     []MainMerge `json:"main_merges,omitzero"`
	UpdateFromMain *bool       `json:"update_from_main,omitzero"`
	MainFetch      *MainFetch  `json:"main_fetch,omitzero"`
	MainSeen       []string    `json:"main_seen,omitzero"`

	// How one test file, and one test, are run (the test runner's calibration). A change of test command makes them
	// stale: set-commands removes them and they are worked out again. Their shapes are the test runner's.
	TestFileCmd   *string        `json:"test_file_cmd,omitzero"`
	TestOne       *string        `json:"test_one,omitzero"`
	TestFileCheck jsontext.Value `json:"test_file_check,omitzero"`
	Focused       jsontext.Value `json:"focused,omitzero"`

	SuiteMode  string      `json:"suite_mode,omitzero"` // "checkpoints" or "every-task"
	WholeSuite *WholeSuite `json:"whole_suite,omitzero"`
	TestTime   *TestTime   `json:"test_time,omitzero"`

	Lanes *Lanes `json:"lanes,omitzero"` // the ticket's build only: its lane plan, or nil for a build without lanes
	// TestsAtOnce records that the test tasks from First on were handed out to be written at the same time (0.50.6).
	TestsAtOnce *TestsAtOnce `json:"tests_at_once,omitzero"`
	LanesFolded []string     `json:"lanes_folded,omitzero"`

	CommandChanges []jsontext.Value `json:"command_changes,omitzero"`
	Brief          *Brief           `json:"brief,omitzero"`
	// NotesPass is the review's notes pass at this station (0.54.0): the notes the panel approved with, and the
	// builder's answer to each. Open while the pass is under way; the finish records the answers with the review station.
	NotesPass *NotesWork `json:"notes_pass,omitzero"`

	UpdatedAt string `json:"updated_at,omitzero"`

	Rest store.Rest `json:"-"`
}

// NotesWork is a notes pass at the build station: the panel approved a round with notes the project (or a person) asks
// to have fixed once, and the builder answers each, by changing the code or with its reason for leaving it. A note
// answered with a reason is neither a deviation nor a gate override: it is the builder's answer, shown to the next
// review round, to a person approving, on the pull request and in the change record.
type NotesWork struct {
	Round    string       `json:"round"`    // the label of the review round that approved with the notes
	Findings string       `json:"findings"` // the notes, in the ticket's folder (review-notes-<round>.md)
	Head     string       `json:"head"`     // the commit the panel approved
	Loop     int          `json:"loop"`
	Notes    []NoteRef    `json:"notes"`
	Answers  []NoteAnswer `json:"answers"`
	Open     bool         `json:"open"`
	Rest     store.Rest   `json:"-"`
}

// NoteRef is one note of a notes pass, as the builder answers it.
type NoteRef struct {
	N      int        `json:"n"`
	Seat   string     `json:"seat"`
	Weight string     `json:"weight"`
	Title  string     `json:"title"`
	File   *string    `json:"file"`
	Line   *int       `json:"line"`
	Rest   store.Rest `json:"-"`
}

// NoteAnswer is the builder's answer to one note: it changed the code, or it left the code and gave its reason.
type NoteAnswer struct {
	N       int        `json:"n"`
	Changed bool       `json:"changed"`
	Reason  string     `json:"reason,omitzero"`
	At      string     `json:"at"`
	Rest    store.Rest `json:"-"`
}

// NotesOpen reports whether a notes pass is under way.
func (r *Record) NotesOpen() bool { return r.NotesPass != nil && r.NotesPass.Open }

// Audit is the readiness audit as the start read it.
type Audit struct {
	Tier                *string    `json:"tier"`
	HumanReviewRequired bool       `json:"human_review_required"`
	Note                string     `json:"note"`
	Rest                store.Rest `json:"-"`
}

// Task is one task of the build, as the plan gave it and as its steps recorded it.
type Task struct {
	ID     string   `json:"id"`
	Kind   string   `json:"kind"`
	Text   string   `json:"text"`
	IDs    []string `json:"ids"`
	Status string   `json:"status"` // "pending" or "done"
	Files  []string `json:"files"`

	AddedBy string `json:"added_by,omitzero"` // a revision's task: who added it

	// What its step recorded.
	TestsFirstRun jsontext.Value `json:"tests_first_run,omitzero"`
	FirstRun      string         `json:"first_run,omitzero"` // red: "fail", or how it passed
	FailureTail   string         `json:"failure_tail,omitzero"`
	Commit        *string        `json:"commit,omitzero"`
	FilesChanged  []string       `json:"files_changed,omitzero"`
	Note          string         `json:"note,omitzero"`
	At            string         `json:"at,omitzero"`
	TaskLoop      *int           `json:"loop,omitzero"`
	TestRun       *TestRun       `json:"test_run,omitzero"`
	Attempts      *Attempts      `json:"attempts,omitzero"`
	Installs      jsontext.Value `json:"installs,omitzero"`
	SuspectFlaky  jsontext.Value `json:"suspected_flaky,omitzero"`

	// Built in a lane: which, the commit there, and the commit the join landed (ran_on: the commit its tests ran on).
	Lane       string `json:"lane,omitzero"`
	LaneCommit string `json:"lane_commit,omitzero"`
	RanOn      string `json:"ran_on,omitzero"`
	HandedBack bool   `json:"handed_back,omitzero"`
	SetAside   bool   `json:"set_aside,omitzero"`
	// Recovered is set on a task an interrupted step had committed and the station recorded afterwards: {at, commit}.
	Recovered jsontext.Value `json:"recovered,omitzero"`

	Rest store.Rest `json:"-"`
}

// Done reports whether the task is done.
func (t *Task) Done() bool { return t.Status == "done" }

// TestRun is the run that judged a task's step.
type TestRun struct {
	ExitCode int        `json:"exit_code"`
	Seconds  float64    `json:"seconds"`
	Scope    string     `json:"scope"` // "whole suite", "new tests only", "the ticket's tests", ...
	Command  *string    `json:"command"`
	Rest     store.Rest `json:"-"`
}

// Attempts counts a task's refused green or done steps, so a builder that keeps failing is seen.
type Attempts struct {
	GreenFailed int        `json:"green_failed"`
	FirstAt     string     `json:"first_at"`
	LastAt      string     `json:"last_at"`
	Seconds     float64    `json:"seconds"`
	Rest        store.Rest `json:"-"`
}

// Deviation is one override recorded for the reviewers: what was let through, by whose reason, in which round.
type Deviation struct {
	Task   *string `json:"task"`
	Type   string  `json:"type"`
	Detail string  `json:"detail"`
	Loop   int     `json:"loop"`
	At     string  `json:"at"`
	Lane   string  `json:"lane,omitzero"`
	// Set by MACH itself: the commit a deviation concerns, the commits made outside the stations, and who recorded it.
	Commit  string     `json:"commit,omitzero"`
	Commits []string   `json:"commits,omitzero"`
	By      string     `json:"by,omitzero"`
	Rest    store.Rest `json:"-"`
}

// MainMerge is the main branch brought into the ticket's branch: by this station, by the builder resolving a
// conflict, or by a person. It is also cell.json's main_resolved, so its type is the work package's.
type MainMerge = work.MainMerge

// MainFetch is when the main branch's upstream was last fetched, and whether it could be reached.
type MainFetch struct {
	At string `json:"at"`
	OK *bool  `json:"ok"`
	// Upstream is written as null when the branch had no upstream to fetch, and left out otherwise: kept as written.
	Upstream jsontext.Value `json:"upstream,omitzero"`
	Remote   string         `json:"remote,omitzero"`
	Why      string         `json:"why,omitzero"`
	Said     bool           `json:"said,omitzero"`
	Rest     store.Rest     `json:"-"`
}

// WholeSuite counts the whole-suite runs of one working copy and remembers the last full one.
type WholeSuite struct {
	Runs         int      `json:"runs"`
	SecondsTotal float64  `json:"seconds_total"`
	LastAt       string   `json:"last_at,omitzero"`
	LastSeconds  *float64 `json:"last_seconds,omitzero"`
	LastPassed   *bool    `json:"last_passed,omitzero"`
	LimitSeconds *int     `json:"limit_seconds,omitzero"`
	// AfterMain is set when main was brought in between tasks: the next green or done runs the whole suite. The merge
	// commit, or true.
	AfterMain jsontext.Value `json:"after_main,omitzero"`
	Rest      store.Rest     `json:"-"`
}

// TestTime counts the focused runs (a test file, or a test, run on its own).
type TestTime struct {
	FocusedRuns    int        `json:"focused_runs"`
	FocusedSeconds float64    `json:"focused_seconds"`
	Rest           store.Rest `json:"-"`
}

// Brief is the build brief (build-brief.md) as last written.
type Brief struct {
	Path   string     `json:"path"`
	SHA256 string     `json:"sha256"`
	At     string     `json:"at"`
	ADRs   []string   `json:"adrs"`
	Rest   store.Rest `json:"-"`
}

// Lanes is build.json's lane plan and where the lanes stand.
type Lanes struct {
	State     string      `json:"state"` // "planned", "open", "joined", "sequential"
	Setting   int         `json:"setting"`
	PlannedAt string      `json:"planned_at,omitzero"`
	Fork      *string     `json:"fork"`
	Plan      LanesPlan   `json:"plan"`
	Lanes     []LaneEntry `json:"lanes"`
	OpenedAt  string      `json:"opened_at,omitzero"`
	// Batches are the lanes handed out at each lanes-open; Waiting says why lanes wait for a place. Their shapes are
	// the lanes commands'.
	// Join is the join's record: what landed, what was set aside and why, the joined suite (landing.Result).
	Join    jsontext.Value `json:"join,omitzero"`
	Batches jsontext.Value `json:"batches,omitzero"`
	Waiting jsontext.Value `json:"waiting,omitzero"`
	Rest    store.Rest     `json:"-"`
}

// LanesPlan is which tasks run before the lanes, after them, and why tasks were put in the same lane.
type LanesPlan struct {
	Before        []string       `json:"before"`
	After         []string       `json:"after"`
	JoinedBecause jsontext.Value `json:"joined_because"`
	SingleReason  *string        `json:"single_reason"`
	Rest          store.Rest     `json:"-"`
}

// LaneEntry is one lane in build.json's plan.
type LaneEntry struct {
	Lane   string   `json:"lane"`
	Tasks  []string `json:"tasks"`
	Files  []string `json:"files"`
	Status string   `json:"status"` // "planned", "open", "done", "handed-back", "joined", "set-aside"
	Branch string   `json:"branch"`
	// HandedBack is why a lane's builder handed it back; its shape is hand-back's.
	HandedBack jsontext.Value `json:"handed_back,omitzero"`
	Rest       store.Rest     `json:"-"`
}

// Entry is the lane named, or nil.
func (l *Lanes) Entry(name string) *LaneEntry {
	if l == nil {
		return nil
	}
	for i := range l.Lanes {
		if l.Lanes[i].Lane == name {
			return &l.Lanes[i]
		}
	}
	return nil
}

// Names are the lanes' names in plan order.
func (l *Lanes) Names() []string {
	if l == nil {
		return nil
	}
	out := make([]string, len(l.Lanes))
	for i, e := range l.Lanes {
		out[i] = e.Lane
	}
	return out
}

// Extra reads a field this type does not name into v. False when it is not there.
func (r *Record) Extra(key string, v any) (bool, error) { return extra(r.Rest, key, v) }

// SetExtra sets a field this type does not name; a nil v removes it.
func (r *Record) SetExtra(key string, v any) error { return setExtra(&r.Rest, key, v) }

// Extra reads a field of a task this type does not name into v.
func (t *Task) Extra(key string, v any) (bool, error) { return extra(t.Rest, key, v) }

// SetExtra sets a field of a task this type does not name; a nil v removes it.
func (t *Task) SetExtra(key string, v any) error { return setExtra(&t.Rest, key, v) }

func extra(rest store.Rest, key string, v any) (bool, error) {
	raw, ok := rest[key]
	if !ok {
		return false, nil
	}
	return true, store.Unmarshal(raw, v)
}

func setExtra(rest *store.Rest, key string, v any) error {
	if v == nil {
		delete(*rest, key)
		return nil
	}
	data := Raw(v)
	if data == nil {
		return fmt.Errorf("%s cannot be written as JSON", key)
	}
	if *rest == nil {
		*rest = store.Rest{}
	}
	(*rest)[key] = jsontext.Value(data)
	return nil
}

// Raw is v as a JSON value, for a field kept as jsontext.Value; nil when v cannot be written.
func Raw(v any) jsontext.Value {
	data, err := store.Marshal(v) // store keeps every Rest inside v
	if err != nil {
		return nil
	}
	value := jsontext.Value(data)
	if value.Compact() != nil {
		return nil
	}
	return value
}

// Decode reads a field kept as jsontext.Value into v; false when it is empty, null or not v's shape.
func Decode(raw jsontext.Value, v any) bool {
	if len(raw) == 0 || string(raw) == "null" {
		return false
	}
	return store.Unmarshal(raw, v) == nil
}

// Task is the task with that ID, or nil.
func (r *Record) Task(id string) *Task {
	for i := range r.Tasks {
		if r.Tasks[i].ID == id {
			return &r.Tasks[i]
		}
	}
	return nil
}

// NextTask is the first task not done, or nil.
func (r *Record) NextTask() *Task {
	for i := range r.Tasks {
		if !r.Tasks[i].Done() {
			return &r.Tasks[i]
		}
	}
	return nil
}

// DoneCount is how many tasks are done.
func (r *Record) DoneCount() int {
	n := 0
	for i := range r.Tasks {
		if r.Tasks[i].Done() {
			n++
		}
	}
	return n
}

// TaskIDs are the tasks' IDs in order.
func (r *Record) TaskIDs() []string {
	out := make([]string, len(r.Tasks))
	for i, t := range r.Tasks {
		out[i] = t.ID
	}
	return out
}

// Whole is the whole_suite record, made empty when there is none yet.
func (r *Record) Whole() *WholeSuite {
	if r.WholeSuite == nil {
		r.WholeSuite = &WholeSuite{}
	}
	return r.WholeSuite
}

// TestsAtOnce is build.json's tests_at_once: the stretch of test tasks handed out to be written at the same time.
type TestsAtOnce struct {
	First string   `json:"first"` // the first test task of the stretch
	Tasks []string `json:"tasks"`
	At    string   `json:"at"`
}
