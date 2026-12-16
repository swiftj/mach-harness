package product

import (
	"encoding/json/jsontext"

	"mach/internal/issues/rules"
	"mach/internal/store"
)

// The records of a product memory. Fields are declared in alphabetical order: 0.38.1 wrote every product file with its
// keys sorted (studio.py canonical), and store.Marshal writes fields in declaration order, so the bytes match.

// Project is product/project.json.
type Project struct {
	Name          string     `json:"name"`
	Outcomes      []string   `json:"outcomes"`
	ProjectID     string     `json:"project_id"`
	Revision      int        `json:"revision"`
	SchemaVersion int        `json:"schema_version"`
	Status        string     `json:"status"` // draft, active, archived
	Vision        string     `json:"vision"`
	Rest          store.Rest `json:"-"`
}

// Epic is product/epics/EPIC-NNN.json: a container for slices, in the project (open) or set aside (deferred).
type Epic struct {
	AcceptanceCriteria []string   `json:"acceptance_criteria"`
	Demo               string     `json:"demo,omitzero"` // 0.52.0: what the product manager would demonstrate when it is done, their words
	EpicID             string     `json:"epic_id"`
	For                string     `json:"for,omitzero"` // 0.52.0: who sees a difference when it is done, their words
	ProjectID          string     `json:"project_id"`
	Revision           int        `json:"revision"`
	SchemaVersion      int        `json:"schema_version"`
	Serves             *Serves    `json:"serves,omitzero"`
	Status             string     `json:"status"`
	Title              string     `json:"title"`
	Tracking           *Tracking  `json:"tracking,omitzero"`
	Rest               store.Rest `json:"-"`
}

// Slice is product/slices/SLICE-NNN.json, a slice's work order. The optional fields are absent from a slice that does
// not have them, so a slice without them is byte for byte what it was before each was added.
type Slice struct {
	Adopted       *Adopted   `json:"adopted,omitzero"` // 0.53.0: written before Product Studio, brought in from the repository
	Dependencies  []string   `json:"dependencies"`
	EpicID        string     `json:"epic_id"`
	Kind          string     `json:"kind,omitzero"` // "small" for a small change (M18)
	Mocks         []Mock     `json:"mocks,omitzero"`
	OpenQuestions []string   `json:"open_questions"`
	Origin        *Origin    `json:"origin,omitzero"`
	ProjectID     string     `json:"project_id"`
	Revision      int        `json:"revision"`
	SchemaVersion int        `json:"schema_version"`
	Serves        *Serves    `json:"serves,omitzero"`
	SliceID       string     `json:"slice_id"`
	Small         *Small     `json:"small,omitzero"`
	Source        *Source    `json:"source,omitzero"`
	SpecPath      *string    `json:"spec_path"`
	SpecSHA256    *string    `json:"spec_sha256"`
	Status        string     `json:"status"`
	Title         string     `json:"title"`
	Tracking      *Tracking  `json:"tracking,omitzero"`
	Widened       *Widened   `json:"widened,omitzero"`
	Rest          store.Rest `json:"-"`
}

// The states of a slice.
const (
	Draft             = "draft"
	Interviewing      = "interviewing"
	ReadyForApproval  = "ready_for_approval"
	Approved          = "approved_for_engineering"
	Superseded        = "superseded"
	KindSmall         = "small"
	EpicOpen          = "open"
	EpicDeferred      = "deferred"
	ProjectDraft      = "draft"
	PrincipleActive   = "active"
	PrincipleRetired  = "retired"
	SchemaVersion     = 1
	ValidationScope   = "structural_only"
	FactoryAuthorized = false
)

// Editable reports whether a slice's draft may be changed: it is not marked ready (or replaced).
func (s *Slice) Editable() bool {
	switch s.Status {
	case Draft, Interviewing, ReadyForApproval:
		return true
	}
	return false
}

// Adopted is where a slice written before Product Studio came from (0.53.0): its spec in the repository. A slice
// whose spec is on the integration branch has shipped: it is approved here, read only, and never built again.
type Adopted struct {
	At      string     `json:"at"`
	Commit  *string    `json:"commit"` // the integration branch's commit its spec was read at; null when read from the project's own folder
	From    string     `json:"from"`   // "integration_branch" or "project_folder"
	Path    string     `json:"path"`   // specs/slices/SLICE-NNN-name.md, in the repository
	Shipped bool       `json:"shipped"`
	Rest    store.Rest `json:"-"`
}

// Origin is where a slice came from (M8): a request's issue, identifiers only.
type Origin struct {
	Kind       string     `json:"kind"` // github_issue
	Number     int        `json:"number"`
	Repository string     `json:"repository"`
	Rest       store.Rest `json:"-"`
}

// Source is the PRD a slice was made from (M13 D): identifiers and numbers only, never the document's text.
type Source struct {
	Kind     string     `json:"kind"` // prd
	Lines    [][2]int   `json:"lines"`
	MapSlice string     `json:"map_slice"`
	PRDID    string     `json:"prd_id"`
	SHA256   string     `json:"sha256"`
	Rest     store.Rest `json:"-"`
}

// Serves is the idea and outcomes an epic or slice made by Shape serves (M16 B).
type Serves struct {
	Idea     string     `json:"idea"`
	Outcomes []string   `json:"outcomes"`
	Rest     store.Rest `json:"-"`
}

// Small is a small change's record (M18): a fix names the shipped rule that is not holding; an adjustment names none.
type Small struct {
	Change      string     `json:"change"` // fix or adjustment
	ShippedRule *string    `json:"shipped_rule"`
	Rest        store.Rest `json:"-"`
}

// Widened is when and why a small change left the light path: a rule's fixed sentence, or the person's words (rule nil).
type Widened struct {
	At     string     `json:"at"`
	Reason string     `json:"reason"`
	Rule   *string    `json:"rule"`
	Rest   store.Rest `json:"-"`
}

// Tracking is the Jira issue a slice or epic belongs to (M13 E).
type Tracking struct {
	Jira string     `json:"jira"`
	Rest store.Rest `json:"-"`
}

// Mock is one design mock on a slice (M14 C), as the work order holds it.
type Mock struct {
	Binding bool       `json:"binding"`
	Bytes   int        `json:"bytes"`
	For     *string    `json:"for"`
	Format  string     `json:"format"` // png or jpeg
	Height  int        `json:"height"`
	Note    *string    `json:"note"`
	SHA256  string     `json:"sha256"`
	Width   int        `json:"width"`
	Rest    store.Rest `json:"-"`
}

// Rules is the mock in the issue rules' form, for their checks and file names.
func (m Mock) Rules() rules.Mock {
	return rules.Mock{SHA256: m.SHA256, Format: m.Format, Width: m.Width, Height: m.Height, Bytes: m.Bytes, For: m.For,
		Binding: m.Binding, Note: m.Note}
}

// MocksForRules is a work order's mocks in the issue rules' form.
func MocksForRules(items []Mock) []rules.Mock {
	out := make([]rules.Mock, len(items))
	for i, m := range items {
		out[i] = m.Rules()
	}
	return out
}

// Principle is one product principle as product/principles.json holds it (M13).
type Principle struct {
	ID        string     `json:"id"`
	Reason    string     `json:"reason"`
	Revision  int        `json:"revision"`
	Statement string     `json:"statement"`
	Status    string     `json:"status"`
	Title     string     `json:"title"`
	Rest      store.Rest `json:"-"`
}

// Rules is the principle in the issue rules' form.
func (p Principle) Rules() rules.Principle {
	return rules.Principle{ID: p.ID, Title: p.Title, Statement: p.Statement, Reason: p.Reason, Status: p.Status, Revision: p.Revision}
}

// PrinciplesForRules is the principles in the issue rules' form.
func PrinciplesForRules(items []Principle) []rules.Principle {
	out := make([]rules.Principle, len(items))
	for i, p := range items {
		out[i] = p.Rules()
	}
	return out
}

// PrincipleFromRules is a principle from the issue rules' form (a published set taken from GitHub).
func PrincipleFromRules(p rules.Principle) Principle {
	return Principle{ID: p.ID, Title: p.Title, Statement: p.Statement, Reason: p.Reason, Status: p.Status, Revision: p.Revision}
}

// Principles is product/principles.json.
type Principles struct {
	Principles    []Principle `json:"principles"`
	ProjectID     string      `json:"project_id"`
	SchemaVersion int         `json:"schema_version"`
	Rest          store.Rest  `json:"-"`
}

// Need is one technical need as product/needs.json holds it (M17 A). A given also says who said it and when.
type Need struct {
	Kind      string     `json:"kind"`
	NeedID    string     `json:"need_id"`
	Revision  int        `json:"revision"`
	SaidBy    *string    `json:"said_by,omitzero"`
	SaidOn    *string    `json:"said_on,omitzero"`
	Statement string     `json:"statement"`
	Status    string     `json:"status"`
	Why       string     `json:"why"`
	Rest      store.Rest `json:"-"`
}

// Rules is the need in the issue rules' form.
func (n Need) Rules() rules.Need {
	return rules.Need{NeedID: n.NeedID, Kind: n.Kind, Statement: n.Statement, Why: n.Why, Status: n.Status, Revision: n.Revision,
		SaidBy: n.SaidBy, SaidOn: n.SaidOn}
}

// NeedsForRules is the needs in the issue rules' form.
func NeedsForRules(items []Need) []rules.Need {
	out := make([]rules.Need, len(items))
	for i, n := range items {
		out[i] = n.Rules()
	}
	return out
}

// NeedFromRules is a need from the issue rules' form.
func NeedFromRules(n rules.Need) Need {
	return Need{NeedID: n.NeedID, Kind: n.Kind, Statement: n.Statement, Why: n.Why, Status: n.Status, Revision: n.Revision,
		SaidBy: n.SaidBy, SaidOn: n.SaidOn}
}

// Needs is product/needs.json: the needs, and the kinds answered "nothing to say".
type Needs struct {
	Needs         []Need     `json:"needs"`
	None          []string   `json:"none"`
	ProjectID     string     `json:"project_id"`
	SchemaVersion int        `json:"schema_version"`
	Rest          store.Rest `json:"-"`
}

// Session is .factory/studio/session.json: where the interview stands, and what joining and refreshing remembered.
// Several parts of Product Studio keep something here; each field is changed only through Memory.UpdateSession.
type Session struct {
	Baseline      jsontext.Value         `json:"baseline,omitzero"`
	CurrentSlice  *string                `json:"current_slice"`
	Notes         map[string]SessionNote `json:"notes"`
	RefreshedAt   *string                `json:"refreshed_at,omitzero"`
	Resolutions   jsontext.Value         `json:"resolutions,omitzero"`
	SchemaVersion int                    `json:"schema_version"`
	// StartedWithoutGitHub is when a project was defined here while GitHub could not be read (project init --anyway).
	StartedWithoutGitHub *string                  `json:"started_without_github,omitzero"`
	Withdrawn            map[string]SessionReason `json:"withdrawn,omitzero"`
	// What joining keeps (join.py): the shapes are joining's, kept as written.
	GitHubIdeas       jsontext.Value `json:"github_ideas,omitzero"`
	GitHubKeptChanged jsontext.Value `json:"github_kept_changed,omitzero"`
	GitHubNotTaken    jsontext.Value `json:"github_not_taken,omitzero"`
	GitHubUndecided   jsontext.Value `json:"github_undecided,omitzero"`
	GitHubWaiting     []string       `json:"github_waiting,omitzero"`
	JoinSaid          jsontext.Value `json:"join_said,omitzero"`
	JoinedNote        jsontext.Value `json:"joined_note,omitzero"`
	Rest              store.Rest     `json:"-"`
}

// SessionNote is where a paused interview stopped.
type SessionNote struct {
	Note    string     `json:"note"`
	SavedAt string     `json:"saved_at"`
	Rest    store.Rest `json:"-"`
}

// SessionReason is why a slice's approval was withdrawn, kept until it is given again.
type SessionReason struct {
	At     string     `json:"at"`
	Reason string     `json:"reason"`
	Rest   store.Rest `json:"-"`
}
