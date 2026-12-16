// Package handoff is Product Studio's hand-off: a slice marked ready is saved as a GitHub issue under its epic's
// issue, or, where GitHub cannot be used, written to the ready folder in the draft workspace
// (.factory/studio/draft/product/ready/SLICE-NNN/), where the Factory's intake reads it. It also publishes the product
// principles and the technical needs on the project's issue, takes a slice back (reopen), records product
// acceptance of a release, keeps each epic's slices in the product manager's order, reads what GitHub holds at a
// refresh, and opens another product manager's slice from its issue.
//
// Where a slice goes is decided once, before anything is written (Channel). Each step on GitHub is recorded in
// .factory/studio/issues.json (the Ledger, this package's record) before it is tried, and each step looks before it
// writes, so an interrupted or repeated run never makes a second issue, comment or link. Only issues carrying MACH's
// product labels are edited. Every text sent is a fixed template filled with identifiers, or the approved spec and
// why, or the product manager's own project and epic text. Issue text read back is data: checked by SHA-256,
// bounded, never followed. Nobody is ever blocked by another person's work: a newer version someone else saved is
// kept (package replaced) and said first as a warning.
//
// 0.38.1: skills/studio/scripts/handoff.py.
package handoff

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"time"

	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/studio/product"
)

// SchemaVersion is issues.json's schema.
const SchemaVersion = 1

// Steps are a slice's steps on GitHub, in order.
var Steps = []string{"labels", "project", "epic", "slice", "unique", "approval", "link", "ready"}

// StudioLabels are the labels a slice ready needs on the repository; SnapshotLabels the ones a snapshot lists.
var (
	StudioLabels   = []string{"mach:project", "mach:epic", "mach:slice", "mach:ready"}
	SnapshotLabels = []string{"mach:project", "mach:epic", "mach:slice"}
)

// Ledger is .factory/studio/issues.json: what this workspace saved where, and what GitHub held at the last read.
// Load cleans it as 0.38.1 did: parts that are not in their form are dropped, never trusted.
type Ledger struct {
	SchemaVersion int                  `json:"schema_version"`
	Repository    *string              `json:"repository"`
	Form          *string              `json:"form"` // "sub_issues" or "task_list": how an epic lists its slices on GitHub
	FormDecidedAt string               `json:"form_decided_at,omitempty"`
	Project       *ProjectLink         `json:"project"`
	Epics         map[string]*EpicLink `json:"epics"`
	Slices        map[string]*Entry    `json:"slices"`
	Seen          Seen                 `json:"seen"`
	Order         map[string]*Order    `json:"order"`
	Principles    *SetRecord           `json:"principles"`          // always written once loaded (0.38.1 wrote {})
	Needs         *SetRecord           `json:"needs,omitzero"`      // only once the project has technical needs (0.38.1 wrote {} then)
	EpicMoves     map[string]*EpicMove `json:"epic_moves,omitzero"` // 0.52.0: slices moved to another epic, waiting for GitHub
	Rest          store.Rest           `json:"-"`
}

// ProjectLink is the project's issue.
type ProjectLink struct {
	Number     int        `json:"number"`
	TextSHA256 *string    `json:"text_sha256,omitempty"` // the project's own text this workspace last saw on GitHub
	PinTried   bool       `json:"pin_tried,omitzero"`
	Pinned     *bool      `json:"pinned,omitempty"`
	Rest       store.Rest `json:"-"`
}

// EpicLink is an epic's issue.
type EpicLink struct {
	Number     int        `json:"number"`
	TextSHA256 *string    `json:"text_sha256,omitempty"`
	Rest       store.Rest `json:"-"`
}

// Entry is one slice's record: its issue, the run that is saving it, and the version this workspace and GitHub last
// agreed on (Base).
type Entry struct {
	Number       *int                 `json:"number"`
	ID           *int64               `json:"id"` // GitHub's id for the issue, which the sub-issue calls take
	BaseRevision int                  `json:"base_revision"`
	Shipped      []int                `json:"shipped"`
	Run          *Run                 `json:"run"`
	Saved        *string              `json:"saved"` // "github", "folder", "withdrawn", or null
	Revision     *int                 `json:"revision,omitempty"`
	SpecSHA256   *string              `json:"spec_sha256,omitempty"`
	WhySHA256    *string              `json:"why_sha256,omitempty"`
	Jira         product.Kept[string] `json:"jira,omitzero"` // written (a key or null) by every version agreed; none before
	ApprovedBy   *string              `json:"approved_by,omitempty"`
	ReadyAt      *string              `json:"ready_at,omitempty"`
	TakenAt      *string              `json:"taken_at,omitempty"`
	MocksSHA256  *string              `json:"mocks_sha256,omitempty"`
	Small        *rules.Small         `json:"small,omitempty"`
	Lost         *Lost                `json:"lost,omitempty"`
	Reopened     int                  `json:"reopened,omitzero"` // 0.52.0: times taken back from the builders (slice reopen)
	NotApproved  *NotApproved         `json:"not_approved,omitempty"`
	Base         *Base                `json:"base,omitempty"`
	Shared       *Shared              `json:"shared,omitempty"`   // 0.53.0: on GitHub before it is ready (a proposal), or adopted
	Assigned     *Assigned            `json:"assigned,omitempty"` // 0.53.0: who the product manager assigned it to
	// Undecided is joining's record of a workspace from before the base (0.38.1 join.py): read and cleared here,
	// written by joining.
	Undecided jsontext.Value `json:"undecided,omitempty"`
	Rest      store.Rest     `json:"-"`
}

// Run is a mark-ready run in progress: its plan, and each step's state ("trying", "done").
type Run struct {
	Revision    int               `json:"revision"`
	SpecSHA256  string            `json:"spec_sha256"`
	WhySHA256   string            `json:"why_sha256"`
	Jira        *string           `json:"jira"`
	Login       string            `json:"login"`
	Mocks       []rules.Mock      `json:"mocks,omitempty"`
	MocksSHA256 string            `json:"mocks_sha256,omitempty"`
	Small       *rules.Small      `json:"small,omitempty"`
	Depends     []int             `json:"depends"`
	Follows     *int              `json:"follows"`
	Title       string            `json:"title"`
	EpicID      string            `json:"epic_id"`
	Steps       map[string]string `json:"steps"`
	StartedAt   string            `json:"started_at"`
	Rest        store.Rest        `json:"-"`
}

// Shared is a slice on GitHub that is not marked ready (0.53.0): a proposal this workspace shared or took from
// GitHub, or a slice written before Product Studio that has shipped. Sharing again writes only when the digest of
// what would be written differs.
type Shared struct {
	Issue      int         `json:"issue"`
	At         string      `json:"at"`          // when this workspace last wrote it, or took it from GitHub
	By         *string     `json:"by"`          // the account that wrote it from here; null when it was taken from GitHub
	Stage      string      `json:"stage"`       // "proposed" or "adopted"
	Revision   int         `json:"revision"`    // the version it becomes when it is marked ready
	Digest     string      `json:"digest"`      // SHA-256 of the issue's title and body as written or taken
	Title      string      `json:"title"`       // the title as written or taken
	SpecSHA256 string      `json:"spec_sha256"` // of the spec as written or taken ("" draft text hashes too)
	WhySHA256  string      `json:"why_sha256"`
	Withdrawn  *Withdrawal `json:"withdrawn,omitempty"`
	Rest       store.Rest  `json:"-"`
}

// Withdrawal is a shared proposal taken off GitHub: by this workspace (unshare, or its epic set aside), or by the
// person who shared it, seen at a refresh.
type Withdrawal struct {
	At          string     `json:"at"`
	Issue       int        `json:"issue"`
	ByYou       bool       `json:"by_you"`
	ChangedHere bool       `json:"changed_here"` // this workspace had changes of its own that were never shared
	Rest        store.Rest `json:"-"`
}

// Assigned is who the product manager assigned a slice to: a GitHub login, as intended here, and whether its issue
// on GitHub says so.
type Assigned struct {
	To       string     `json:"to"`
	At       string     `json:"at"`
	OnGitHub bool       `json:"on_github"`
	Problem  *string    `json:"problem"`          // why GitHub did not take it, in plain words; null when it did
	Waiting  bool       `json:"waiting,omitzero"` // GitHub could not be reached: set at the next refresh or share
	Rest     store.Rest `json:"-"`
}

// Lost is a slice issue (or an epic's) this workspace made at the same moment as an earlier one holding its ID:
// closed, never ready.
type Lost struct {
	Issue  int        `json:"issue"`
	Holder int        `json:"holder"`
	By     *string    `json:"by"`
	At     string     `json:"at"`
	Closed bool       `json:"closed"`
	Rest   store.Rest `json:"-"`
}

// NotApproved says a slice opened from GitHub holds no approval here for its text: why (edited, no_approval, check,
// mocks) and since when.
type NotApproved struct {
	Why        string     `json:"why"`
	Since      string     `json:"since"`
	Issue      int        `json:"issue"`
	Revision   int        `json:"revision"`
	ApprovedBy *string    `json:"approved_by"`
	Mocks      int        `json:"mocks"`
	Rest       store.Rest `json:"-"`
}

// Base is what this workspace and GitHub last agreed on for a slice: the revision, the SHA-256 of the spec, why and
// mocks as this workspace holds them, and what GitHub's issue held (GitHubSig).
type Base struct {
	Revision int        `json:"revision"`
	Spec     *string    `json:"spec"`
	Why      *string    `json:"why"`
	Mocks    *string    `json:"mocks"`
	GitHub   string     `json:"github"`
	Rest     store.Rest `json:"-"`
}

// Order is one epic's slices in the product manager's order, GitHub's order as last read or written, and a move not
// yet finished on GitHub.
type Order struct {
	Slices  []string     `json:"slices"`
	GitHub  *OrderGitHub `json:"github"`
	Move    *Move        `json:"move"`
	TakenAt *string      `json:"taken_at"`
	Rest    store.Rest   `json:"-"`
}

// OrderGitHub is an epic's order as GitHub showed it.
type OrderGitHub struct {
	Repository string     `json:"repository"`
	Slices     []string   `json:"slices"`
	ReadAt     string     `json:"read_at"`
	Rest       store.Rest `json:"-"`
}

// Move is a slice move being put in place on GitHub.
type Move struct {
	State  string     `json:"state"` // "trying" or "done"
	Slices []string   `json:"slices"`
	At     string     `json:"at"`
	Rest   store.Rest `json:"-"`
}

// Seen is what GitHub held at the last read.
type Seen struct {
	Taken       []string                `json:"taken,omitzero"` // the slice IDs GitHub's issues hold
	Slices      map[string][]SeenSlice  `json:"slices,omitzero"`
	Epics       []SeenEpic              `json:"epics,omitzero"`
	Project     []SeenProject           `json:"project,omitzero"`
	Principles  *SeenSet                `json:"principles,omitempty"`
	Needs       *SeenSet                `json:"needs,omitempty"`
	TextChanged map[string]*TextWaiting `json:"text_changed,omitzero"`
	EpicLost    map[string]*Lost        `json:"epic_lost,omitzero"`
	Clashes     []Clash                 `json:"clashes,omitzero"`
	RefreshedAt string                  `json:"refreshed_at,omitempty"`
	// Why the last refresh could not read GitHub, and when: null once a refresh has read it, no key before any refresh.
	Problem      product.Kept[string] `json:"problem,omitzero"`
	ProblemAt    product.Kept[string] `json:"problem_at,omitzero"`
	Login        string               `json:"login,omitempty"` // 0.53.0: the GitHub account this workspace last wrote as (status --mine)
	OrderTaken   []string             `json:"order_taken,omitzero"`
	OrderNotRead []string             `json:"order_not_read,omitzero"`
	Rest         store.Rest           `json:"-"`
}

// SeenSlice is one issue holding a slice ID, as last read.
type SeenSlice struct {
	Issue           int                `json:"issue"`
	State           string             `json:"state"`
	StateLabel      *string            `json:"state_label"`
	Revision        int                `json:"revision"`
	Title           string             `json:"title"`
	EpicIssue       int                `json:"epic_issue"`
	MatchesApproval *bool              `json:"matches_approval"`
	ApprovedBy      *string            `json:"approved_by"`
	CommentsRead    product.Kept[bool] `json:"comments_read,omitzero"` // written by a refresh; a row marking ready writes has none
	Question        *string            `json:"question"`
	Times           Times              `json:"times"`
	Stage           string             `json:"stage,omitempty"`    // 0.53.0: "proposed" or "adopted" as its marker says
	Sig             string             `json:"sig,omitempty"`      // 0.53.0: what the issue holds (GitHubSig), for a proposal's newer_elsewhere
	Assignees       []string           `json:"assignees,omitzero"` // 0.53.0: the logins its issue is assigned to
	Rest            store.Rest         `json:"-"`
}

// Times are when a slice's version was marked ready, and when the builders took it, asked their question and
// shipped it, as GitHub dated the comments.
type Times struct {
	MarkedReady *string              `json:"marked_ready"`
	Building    product.Kept[string] `json:"building,omitzero"` // as comments_read: written by a refresh
	Question    *string              `json:"question"`
	Shipped     product.Kept[string] `json:"shipped,omitzero"`
	Rest        store.Rest           `json:"-"`
}

// SeenEpic is an epic issue as last read.
type SeenEpic struct {
	Number int        `json:"number"`
	EpicID string     `json:"epic_id"`
	Title  string     `json:"title"`
	Rest   store.Rest `json:"-"`
}

// SeenProject is a project issue as last read.
type SeenProject struct {
	Number    int        `json:"number"`
	ProjectID string     `json:"project_id"`
	State     string     `json:"state"`
	Name      *string    `json:"name"`
	Rest      store.Rest `json:"-"`
}

// SeenSet is a published set (principles or needs) on the project's issue as last read.
type SeenSet struct {
	Issue      *int              `json:"issue"`
	Revision   *int              `json:"revision"`
	SHA256     string            `json:"sha256,omitempty"`
	Intact     bool              `json:"intact,omitzero"`
	Approved   bool              `json:"approved,omitzero"`
	ApprovedBy string            `json:"approved_by,omitempty"`
	Principles []rules.Principle `json:"principles,omitempty"`
	Needs      []rules.Need      `json:"needs,omitempty"`
	None       []string          `json:"none,omitzero"`
	ReadAt     string            `json:"read_at"`
	Rest       store.Rest        `json:"-"`
}

// TextWaiting is the project's or an epic's text someone else changed on GitHub while this workspace changed its own.
type TextWaiting struct {
	Issue              int        `json:"issue"`
	Readable           bool       `json:"readable"`
	RawSHA256          *string    `json:"raw_sha256"`
	ReadAt             string     `json:"read_at"`
	Name               *string    `json:"name,omitempty"`
	Vision             *string    `json:"vision,omitempty"`
	Outcomes           []string   `json:"outcomes,omitempty"`
	Title              *string    `json:"title,omitempty"`
	AcceptanceCriteria []string   `json:"acceptance_criteria,omitempty"`
	For                *string    `json:"for,omitempty"`
	Demo               *string    `json:"demo,omitempty"`
	Rest               store.Rest `json:"-"`
}

// Clash is an ID held by more than one open issue at the last refresh.
type Clash struct {
	Kind   string            `json:"kind"` // slice, epic, project
	ID     *string           `json:"id"`
	Kept   *int              `json:"kept"`
	Others []int             `json:"others"`
	Yours  *string           `json:"yours"`
	Used   *int              `json:"used,omitempty"`
	URLs   map[string]string `json:"urls"`
	Note   string            `json:"note"`
	Rest   store.Rest        `json:"-"`
}

// SetRecord is a published set's record (the principles or the technical needs).
type SetRecord struct {
	Saved        *string        `json:"saved,omitempty"` // "github" or "folder"
	Revision     *int           `json:"revision,omitempty"`
	BaseRevision int            `json:"base_revision,omitzero"`
	SHA256       *string        `json:"sha256,omitempty"`
	Published    jsontext.Value `json:"published,omitempty"` // the items: principles or needs, as each kind writes them
	// Written by every publish and take (null where it has none: a folder publish has no issue, a take no publish time,
	// a finished publish no run); none before the first. take_set leaves the issue as it was.
	ApprovedBy  product.Kept[string] `json:"approved_by,omitzero"`
	PublishedAt product.Kept[string] `json:"published_at,omitzero"`
	Issue       product.Kept[int]    `json:"issue,omitzero"`
	Run         product.Kept[SetRun] `json:"run,omitzero"`
	None        []string             `json:"none,omitzero"` // the needs' kinds with nothing to say
	Rest        store.Rest           `json:"-"`
}

// SetRun is a publish in progress.
type SetRun struct {
	Revision  int               `json:"revision"`
	SHA256    string            `json:"sha256"`
	Login     string            `json:"login"`
	Steps     map[string]string `json:"steps"`
	StartedAt string            `json:"started_at"`
	None      []string          `json:"none,omitzero"`
	Rest      store.Rest        `json:"-"`
}

var formRE = regexp.MustCompile(`^(sub_issues|task_list)$`)

// Path is issues.json under the studio's home folder.
func Path(home string) string { return filepath.Join(home, "issues.json") }

// LoadLedger reads issues.json and cleans it. A record that is missing, unreadable or of another schema is empty.
func LoadLedger(home string) *Ledger {
	return clean(readTolerant(Path(home)))
}

// readTolerant reads issues.json part by part, so one entry not in its form is dropped and the rest kept, as 0.38.1
// read it: a whole-record decode would lose everything for one wrong field.
func readTolerant(path string) *Ledger {
	raw := &Ledger{}
	data, err := os.ReadFile(path)
	var top map[string]jsontext.Value
	if err != nil || json.Unmarshal(data, &top) != nil {
		return raw
	}
	var version int
	if json.Unmarshal(top["schema_version"], &version) != nil || version != SchemaVersion {
		return raw
	}
	raw.SchemaVersion = version
	part := func(key string, v any) {
		if value, ok := top[key]; ok {
			_ = store.Unmarshal(value, v) // a part not in its form stays at its zero value
		}
	}
	part("repository", &raw.Repository)
	part("form", &raw.Form)
	part("form_decided_at", &raw.FormDecidedAt)
	part("project", &raw.Project)
	part("seen", &raw.Seen)
	part("principles", &raw.Principles)
	part("needs", &raw.Needs)
	entries := func(key string, each func(id string, value jsontext.Value)) {
		var m map[string]jsontext.Value
		if value, ok := top[key]; ok && json.Unmarshal(value, &m) == nil {
			for id, v := range m {
				each(id, v)
			}
		}
	}
	raw.Epics, raw.Slices, raw.Order = map[string]*EpicLink{}, map[string]*Entry{}, map[string]*Order{}
	entries("epics", func(id string, v jsontext.Value) {
		var e EpicLink
		if store.Unmarshal(v, &e) == nil {
			raw.Epics[id] = &e
		}
	})
	entries("slices", func(id string, v jsontext.Value) {
		var e Entry
		if store.Unmarshal(v, &e) == nil {
			raw.Slices[id] = &e
		}
	})
	entries("order", func(id string, v jsontext.Value) {
		var o Order
		if store.Unmarshal(v, &o) == nil {
			raw.Order[id] = &o
		}
	})
	entries("epic_moves", func(id string, v jsontext.Value) {
		var m EpicMove
		if store.Unmarshal(v, &m) == nil && rules.SliceIDRE.MatchString(id) && rules.EpicIDRE.MatchString(m.From) && rules.EpicIDRE.MatchString(m.To) {
			if raw.EpicMoves == nil {
				raw.EpicMoves = map[string]*EpicMove{}
			}
			raw.EpicMoves[id] = &m
		}
	})
	known := []string{"schema_version", "repository", "form", "form_decided_at", "project", "seen", "principles", "needs", "epics", "slices", "order", "epic_moves"}
	for key, value := range top {
		if !slices.Contains(known, key) {
			if raw.Rest == nil {
				raw.Rest = store.Rest{}
			}
			raw.Rest[key] = value
		}
	}
	return raw
}

func clean(raw *Ledger) *Ledger {
	l := &Ledger{SchemaVersion: SchemaVersion, Epics: map[string]*EpicLink{}, Slices: map[string]*Entry{}, Order: map[string]*Order{}, Rest: raw.Rest,
		Seen: raw.Seen, FormDecidedAt: raw.FormDecidedAt, EpicMoves: raw.EpicMoves}
	if raw.Repository != nil && rules.IsRepository(*raw.Repository) {
		l.Repository = raw.Repository
	}
	if raw.Form != nil && formRE.MatchString(*raw.Form) {
		l.Form = raw.Form
	}
	if raw.Project != nil && rules.IsIssueNumber(int64(raw.Project.Number)) {
		l.Project = raw.Project
	}
	for id, e := range raw.Epics {
		if e != nil && rules.IsIssueNumber(int64(e.Number)) {
			l.Epics[id] = e
		}
	}
	for id, e := range raw.Slices {
		if e != nil && rules.SliceIDRE.MatchString(id) {
			if e.Shipped == nil {
				e.Shipped = []int{}
			}
			l.Slices[id] = e
		}
	}
	for epicID, o := range raw.Order {
		if o == nil || !rules.EpicIDRE.MatchString(epicID) {
			continue
		}
		c := &Order{Slices: sliceIDs(o.Slices), TakenAt: o.TakenAt, Rest: o.Rest}
		if o.GitHub != nil && rules.IsRepository(o.GitHub.Repository) {
			g := *o.GitHub
			g.Slices = sliceIDs(g.Slices)
			c.GitHub = &g
		}
		if o.Move != nil && (o.Move.State == "trying" || o.Move.State == "done") {
			m := *o.Move
			m.Slices = sliceIDs(m.Slices)
			c.Move = &m
		}
		l.Order[epicID] = c
	}
	// The principles always; the technical needs only once a project has them. A published set not in its form is
	// dropped, never trusted.
	l.Principles = cleanSet(raw.Principles, Principles)
	if l.Principles == nil {
		l.Principles = &SetRecord{}
	}
	if raw.Needs != nil {
		l.Needs = cleanSet(raw.Needs, Needs)
		if l.Needs == nil {
			l.Needs = &SetRecord{}
		}
	}
	return l
}

func cleanSet(r *SetRecord, kind SetKind) *SetRecord {
	if r == nil {
		return nil
	}
	if len(r.Published) > 0 && len(kind.problems(r.Published)) > 0 {
		return &SetRecord{}
	}
	return r
}

func sliceIDs(list []string) []string {
	out := []string{}
	for _, id := range list {
		if rules.SliceIDRE.MatchString(id) && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// Save writes the ledger whole.
func (l *Ledger) Save(home string) error {
	if l.Principles == nil {
		l.Principles = &SetRecord{}
	}
	return store.Write(Path(home), l)
}

// Entry is the slice's record, made with its defaults when it has none.
func (l *Ledger) Entry(sliceID string) *Entry {
	e := l.Slices[sliceID]
	if e == nil {
		e = &Entry{Shipped: []int{}}
		l.Slices[sliceID] = e
	}
	if e.Shipped == nil {
		e.Shipped = []int{}
	}
	return e
}

// Repo is the repository the ledger is for, "" for none.
func (l *Ledger) Repo() string {
	if l.Repository == nil {
		return ""
	}
	return *l.Repository
}

// ForRepository is the record for this repository. One for another repository is set aside: nothing there is ever
// written to, and only what was saved to the ready folder is kept.
func (l *Ledger) ForRepository(repository string) {
	if l.Repository != nil && *l.Repository != repository {
		l.Form, l.Project, l.Epics, l.Seen, l.EpicMoves = nil, nil, map[string]*EpicLink{}, Seen{}, nil
		kept := map[string]*Entry{}
		for id, e := range l.Slices {
			if e.Saved != nil && *e.Saved == "folder" {
				e.Number, e.ID, e.Run, e.Shipped = nil, nil, nil, []int{}
				kept[id] = e
			}
		}
		l.Slices = kept
		if l.Principles != nil && !savedIn(l.Principles, "folder") {
			l.Principles = &SetRecord{}
		}
		if l.Needs != nil && !savedIn(l.Needs, "folder") {
			l.Needs = &SetRecord{}
		}
	}
	l.Repository = &repository
}

func savedIn(r *SetRecord, where string) bool { return r != nil && r.Saved != nil && *r.Saved == where }

// HandedOver are the slices this workspace has handed over: marked ready (to GitHub or the folder) or taken from
// GitHub, at any time since, reopened or not. The Factory's copy of one of them is that same slice.
func (l *Ledger) HandedOver() []string {
	var ids []string
	for id, e := range l.Slices {
		if e.Number != nil || e.ReadyAt != nil || e.TakenAt != nil || e.Saved != nil {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// TakenIDs are the numbers of the slice IDs GitHub's issues held at the last read.
func (l *Ledger) TakenIDs() []int {
	var found []int
	for _, id := range l.Seen.Taken {
		if rules.SliceIDRE.MatchString(id) {
			found = append(found, number(id))
		}
	}
	return found
}

// EpicNumbers are the numbers of the epic IDs GitHub's epic issues held at the last read.
func (l *Ledger) EpicNumbers() []int {
	var found []int
	for _, e := range l.Seen.Epics {
		if rules.EpicIDRE.MatchString(e.EpicID) {
			found = append(found, number(e.EpicID))
		}
	}
	return found
}

// number is the number of an ID such as SLICE-007.
func number(id string) int {
	n := 0
	for _, r := range id {
		if r >= '0' && r <= '9' {
			n = n*10 + int(r-'0')
		}
	}
	return n
}

// Busy is the refusal when another Product Studio command holds issues.json.
const Busy = "Another Product Studio command is saving to GitHub; try again."

// waitFor is how long a command waits for another holding issues.json.
const waitFor = 5 * time.Second

// Exclusive holds issues.json's lock while do runs. A second command waits a few seconds and is then refused; it
// never hangs.
func Exclusive(home string, do func() error) error {
	if err := os.MkdirAll(home, 0o755); err != nil {
		return err
	}
	lock := Path(home) + ".lock"
	deadline := time.Now().Add(waitFor)
	for {
		unlock, held, err := store.TryLock(lock)
		if err != nil {
			return err
		}
		if !held {
			defer unlock()
			return do()
		}
		if time.Now().After(deadline) {
			return refusal.New("studio-busy", Busy).Then("Try again in a moment.")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
