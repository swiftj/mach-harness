package lanework

import (
	"encoding/json/jsontext"
	"encoding/json/v2"

	"mach/internal/station/build/core"
	"mach/internal/station/build/landing"
	"mach/internal/store"
)

// The parts of build.json's lane record this package alone writes. core keeps them as jsontext.Value (lanes.batches,
// lanes.waiting, lanes.join, a lane entry's handed_back) or in a Rest (the others); these are their shapes.

// Batch is one lanes-open that handed lanes out (lanes.batches).
type Batch struct {
	At         string        `json:"at"`
	Lanes      []string      `json:"lanes"`
	Granted    int           `json:"granted"`
	FreePlaces int           `json:"free_places"`
	Others     []OtherTicket `json:"others"`
	Rest       store.Rest    `json:"-"`
}

// Waiting is lanes.waiting: the lanes that could start but wait for a place, the limit, who uses the places, and one
// sentence a person reads (the Factory Floor, the Factory's next and status, /mach decide and explain show it).
type Waiting struct {
	At           string     `json:"at"`
	Lanes        []string   `json:"lanes"`
	Granted      int        `json:"granted"`
	MaxBuilders  int        `json:"max_builders"`
	UsedByOthers int        `json:"used_by_others"`
	OtherTickets []string   `json:"other_tickets"`
	Why          string     `json:"why"`
	Rest         store.Rest `json:"-"`
}

// HandedBack is a lane entry's handed_back: why its builder gave its remaining tasks back, and, after the join, which
// were built on the ticket's branch.
type HandedBack struct {
	At             string     `json:"at"`
	Reason         string     `json:"reason"`
	Holder         *string    `json:"holder"`
	FinishedThen   []string   `json:"finished_then"`
	UnfinishedThen []string   `json:"unfinished_then"`
	SuiteThen      *string    `json:"suite_then"` // the lane's own suite as its last step left it
	BuiltInCell    []string   `json:"built_in_cell,omitzero"`
	Rest           store.Rest `json:"-"`
}

// MadeFresh is one time a lane's folder, branch or lane.json, left by another build of the ticket, was set aside and
// the lane started fresh (a lane entry's made_fresh).
type MadeFresh struct {
	At        string   `json:"at"`
	Why       string   `json:"why"` // "another-build"
	Detail    string   `json:"detail"`
	Ref       *string  `json:"ref"`
	FilesRef  *string  `json:"files_ref"`
	StateFile *string  `json:"state_file"`
	Commits   []string `json:"commits"`
}

// EntryJoined is what the join writes on each lane entry: its times, its tests' time and what it changed.
type EntryJoined struct {
	HandedAt        *string      `json:"handed_at"`
	OpenedAt        *string      `json:"opened_at"`
	StartedAt       *string      `json:"started_at"`
	FinishedAt      *string      `json:"finished_at"`
	WorktreeSeconds *float64     `json:"worktree_seconds"`
	TestSeconds     float64      `json:"test_seconds"`
	FilesChanged    []string     `json:"files_changed"`
	Commits         []LaneCommit `json:"commits"`
}

// LaneCommit is one task of a lane and the commit it made there.
type LaneCommit struct {
	Task       string   `json:"task"`
	LaneCommit *string  `json:"lane_commit"`
	Files      []string `json:"files"`
}

// Decided is what go_sequential writes on the lane record besides its state: why, when, and the facts of the cause.
type Decided struct {
	Why        string        `json:"why"`
	DecidedAt  string        `json:"decided_at"`
	Suite      string        `json:"suite,omitzero"`
	FreePlaces *int          `json:"free_places,omitzero"`
	Others     []OtherTicket `json:"others,omitzero"`
	Cause      string        `json:"cause"` // "suite-not-green" or "no-free-places"
}

// JoinRunning names the process doing a join, removed when the join has its result.
type JoinRunning struct {
	Since string `json:"since"`
	PID   int    `json:"pid"`
	Host  string `json:"host"`
}

// JoinRefusal is one join that landed nothing (lanes.join_refusals).
type JoinRefusal struct {
	At     string   `json:"at"`
	Reason string   `json:"reason"` // the code
	Why    string   `json:"why"`
	Commit *string  `json:"commit"`
	Left   []string `json:"left"`
}

// JoinRecord is lanes.join: what landed, what was set aside and why, the joined suite (landing's Result, turned into
// the station's record).
type JoinRecord struct {
	State              string               `json:"state"` // "joined"
	StartedAt          string               `json:"started_at"`
	FinishedAt         string               `json:"finished_at"`
	Status             string               `json:"status"` // JOINED or INTERACTION
	Fork               string               `json:"fork"`
	Base               *string              `json:"base"`
	MovedBranch        *landing.MovedBranch `json:"moved_branch"`
	Tip                *string              `json:"tip"`
	BranchMoved        bool                 `json:"branch_moved"`
	Resumed            bool                 `json:"resumed"`
	Order              []string             `json:"order"`
	Landed             []landing.Landed     `json:"landed"`
	TasksWithoutCommit []string             `json:"tasks_without_commit"`
	SetAside           []SetAside           `json:"set_aside"`
	HandedBack         map[string][]string  `json:"handed_back"`
	Suite              *landing.Suite       `json:"suite"`
	Interaction        *landing.Interacted  `json:"interaction"`
	Removed            []string             `json:"removed"`
	Left               []string             `json:"left"`
	Seconds            map[string]float64   `json:"seconds"`
	LandingSeconds     *float64             `json:"landing_seconds"`
	FilesSetAside      []KeptFiles          `json:"files_set_aside,omitzero"`
	Rest               store.Rest           `json:"-"`
}

// SetAside is a lane that did not land, as landing said, with the command that brings one of its commits back when its
// tip is kept under a ref.
type SetAside struct {
	landing.SetAside `json:",inline"`
	BringBack        string `json:"bring_back,omitzero"`
}

// KeptFiles is a lane's uncommitted files that no task held, set aside at the join under a ref.
type KeptFiles struct {
	Lane   string   `json:"lane"`
	Ref    string   `json:"ref"`
	Commit string   `json:"commit"`
	Paths  []string `json:"paths"`
	// The commands to bring one back and to see them; in the answer and the deviation, not in lanes.join.
	BringBack string `json:"bring_back,omitzero"`
	See       string `json:"see,omitzero"`
}

// Reading and writing those parts.

func batchesOf(l *core.Lanes) []Batch {
	var out []Batch
	core.Decode(l.Batches, &out)
	return out
}

func waitingOf(l *core.Lanes) *Waiting {
	var w Waiting
	if l == nil || !core.Decode(l.Waiting, &w) {
		return nil
	}
	return &w
}

// setWaiting writes lanes.waiting: the record, or null when no lane waits.
func setWaiting(l *core.Lanes, w *Waiting) {
	if w == nil {
		l.Waiting = jsontext.Value("null")
		return
	}
	l.Waiting = core.Raw(w)
}

// clearWaiting sets lanes.waiting to null when the record has the field (0.38.1: `if "waiting" in record`).
func clearWaiting(l *core.Lanes) {
	if len(l.Waiting) > 0 {
		l.Waiting = jsontext.Value("null")
	}
}

func handedBackOf(e *core.LaneEntry) *HandedBack {
	var h HandedBack
	if e == nil || !core.Decode(e.HandedBack, &h) {
		return nil
	}
	return &h
}

func joinOf(l *core.Lanes) *JoinRecord {
	var j JoinRecord
	if l == nil || !core.Decode(l.Join, &j) {
		return nil
	}
	return &j
}

// restGet reads a field kept in a Rest into v; false when it is not there or not v's shape.
func restGet(rest store.Rest, key string, v any) bool {
	raw, ok := rest[key]
	return ok && core.Decode(raw, v)
}

// restSet sets a field kept in a Rest; nil removes it.
func restSet(rest *store.Rest, key string, v any) {
	if *rest == nil {
		*rest = store.Rest{}
	}
	if v == nil {
		delete(*rest, key)
		return
	}
	if raw := core.Raw(v); raw != nil {
		(*rest)[key] = raw
	}
}

// restMerge sets each field of v (a struct) in a Rest.
func restMerge(rest *store.Rest, v any) {
	raw := core.Raw(v)
	var fields map[string]jsontext.Value
	if raw == nil || json.Unmarshal(raw, &fields) != nil {
		return
	}
	if *rest == nil {
		*rest = store.Rest{}
	}
	for k, value := range fields {
		(*rest)[k] = value
	}
}

// devSet adds fields MACH records on a deviation beyond the typed ones (a ref, a reason, the lanes involved).
func devSet(d *core.Deviation, fields map[string]any) {
	for k, v := range fields {
		raw := core.Raw(v)
		if raw == nil {
			continue
		}
		if d.Rest == nil {
			d.Rest = store.Rest{}
		}
		d.Rest[k] = raw
	}
}

func str(s string) *string { return &s }

// strOr is s, or nil when it is empty (0.38.1 wrote null for a value it did not have).
func strOr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func short(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
