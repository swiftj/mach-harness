package shape

import (
	"context"
	"encoding/json/jsontext"

	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/studio/shape/handoff"
	"mach/internal/studio/shape/requests"
)

// What shaping and handing off need from the rest of Product Studio, as function values: the product memory's model
// and the brief side (internal/studio/product, written beside this package), joining and bringing a project in
// (internal/studio/projects), and two readers of the Factory's side (the shipped rules, the risk rule). Each names the
// 0.38.1 function it stands for. A need left nil refuses under NotJoined; the lead joins them where the command tree
// is built. Tests give stand-ins that read and write the same files 0.38.1 does.

// NotJoined is the refusal code of a command that needs an area of MACH this program does not have joined yet.
const NotJoined = "not-joined"

func notJoined(area string) error {
	return refusal.Newf(NotJoined, "This step needs %s, which this program does not have yet.", area).
		Then("Run this step with MACH 0.38.1 until it is part of this program.")
}

// Needs is every outside function this package calls.
type Needs struct {
	// ---- the product memory (studio.py Studio, product.py) ----

	// Project is the workspace's project (studio.load("project")); ok false when none is defined yet.
	Project func(project string) (p handoff.Project, ok bool, err error)
	// Epics are the workspace's epics by ID (studio.all("epic")).
	Epics func(project string) (map[string]Epic, error)
	// Slices are the workspace's slice drafts by ID (studio.all("slice")).
	Slices func(project string) (map[string]Slice, error)
	// SpecPath is the slice's spec file in the workspace, "" for none (studio.spec_of); IntentPath its why
	// (studio.intent_path), whether or not it exists.
	SpecPath   func(project, sliceID string) (string, error)
	IntentPath func(project, sliceID string) string
	// NextSliceID is the next free slice ID (studio.next_id("slice")), counting the IDs GitHub holds.
	NextSliceID func(ctx context.Context, project string) (string, error)
	// NextEpicID is studio.next_id("epic").
	NextEpicID func(ctx context.Context, project string) (string, error)

	// CheckSlice is studio.check_slice with small_change.widen_if_needed: the spec, why and work order checked.
	CheckSlice func(ctx context.Context, project, sliceID string, ready bool) (*SliceCheck, error)
	// ApprovalProblems is studio.approval_problems: the check, and every reason the slice cannot be approved yet.
	ApprovalProblems func(ctx context.Context, project, sliceID string) (*SliceCheck, []string, error)
	// Approve is studio.approve_locally: the slice approved for engineering with its spec's SHA-256, the shipped rules
	// it was checked against recorded, its withdrawn note cleared.
	Approve func(ctx context.Context, project, sliceID string) error
	// Reopen is cmd_slice_reopen's local half: the slice back to interviewing, its approval withdrawn with reason.
	Reopen func(ctx context.Context, project, sliceID, reason string) error
	// UndoApproval is studio.undo_approval: an approved slice back to ready_for_approval, withdrawn with reason.
	UndoApproval func(ctx context.Context, project, sliceID, reason string) error
	// Renumber is studio.renumber: an unpublished draft (kind "slice" or "epic") given the next free number, with every
	// reference moved. It returns the new ID.
	Renumber func(ctx context.Context, project, kind, old string) (string, error)
	// SetJira is studio.link_slice / link_epic: a slice's or epic's Jira key stored ("" removes it). A slice that is
	// not editable is refused. For an epic it returns the slices already marked ready without a key of their own.
	SetJira func(ctx context.Context, project, kind, id, key string) (alreadyReady []string, err error)
	// SetOrigin is cmd_request_link's local half: the draft records the request it serves (refused when not editable).
	SetOrigin func(ctx context.Context, project, sliceID string, origin requests.Origin) error
	// StartSlice is studio.start_slice: a new draft slice in an epic, with where it came from.
	StartSlice func(ctx context.Context, project string, s NewSlice) (jsontext.Value, string, error)
	// OpenSlice is take_slice's writing: an epic made when it is not here, the spec and why written, and the slice's
	// work order saved (studio.commit_or_restore).
	OpenSlice func(ctx context.Context, project string, o OpenedSlice) error
	// AdoptText is studio.adopt_text: the project's ("project") or an epic's text as GitHub holds it, taken in.
	AdoptText func(project, kind, epicID string, text handoff.Text) error
	// Principles are the draft principles (studio.principles); SavePrinciples writes them (save_principles).
	Principles     func(project string) ([]rules.Principle, error)
	SavePrinciples func(project string, items []rules.Principle, what string) error
	// SliceJSON is the slice's work order as JSON, for an answer (studio.load("slice")).
	SliceJSON func(project, sliceID string) (jsontext.Value, error)

	// ---- the brief side ----

	// MocksForReady is mocks.for_ready: the slice's design mocks, each picture checked again, and their files.
	MocksForReady func(ctx context.Context, project, sliceID string) ([]rules.Mock, map[string][]byte, error)
	// MocksDeliver is mocks.deliver: the pictures put where the product manager commits them; nil when there are none.
	MocksDeliver func(ctx context.Context, project, sliceID string, mocks []rules.Mock, files map[string][]byte) (jsontext.Value, string, error)
	// MocksForTake is mocks.for_take: a slice's pictures brought from the main branch, or why not.
	MocksForTake func(ctx context.Context, project, sliceID string, issue int, mocks []rules.Mock, into string) (bool, string, error)
	// SmallRecord is small_change.handoff_record: the small-change record the slice travels with, nil for a full one.
	SmallRecord func(project, sliceID string) (*rules.Small, error)
	// SmallLimit is the intent.small_change.changed_shipped_rules setting (small_change.limits).
	SmallLimit func(project string) int
	// BriefCheck is validate_brief.analyze: a brief checked against its grammar, with the shipped rules and the IDs an
	// earlier revision removed.
	BriefCheck func(text string, shipped []ShippedRule, removed []string) BriefResult
	// CaseCheck is validate_brief.analyze_case: the case for an idea checked against its brief's model.
	CaseCheck func(text string, model *BriefModel) CaseResult
	// TakeNeeds is needs.take_at_refresh: technical needs another product manager published, taken at a refresh.
	TakeNeeds func(ctx context.Context, project string, github handoff.Block) (jsontext.Value, error)

	// ---- joining and bringing a project in (internal/studio/projects) ----

	// Join is join.join: what GitHub holds and this workspace lacks, taken in. found is what from_github read.
	Join func(ctx context.Context, project string, found *Found) (jsontext.Value, error)
	// BeforeReady is join.before_ready: a sentence said first when marking ready ("" for none), or a refusal.
	BeforeReady func(ctx context.Context, project, sliceID string, withoutMocks bool) (string, error)
	// SetAside and Restore are join.set_aside and join.restore: the product manager's copy of a slice kept before
	// GitHub's version is taken, and put back if taking it fails.
	SetAside func(ctx context.Context, project, sliceID string) (where string, err error)
	Restore  func(ctx context.Context, project, where string) error
	// ReservedNumbers is project_import.reserved_numbers: the numbers of one kind (IDEA, SLICE, EPIC, PP) an unfinished
	// import holds.
	ReservedNumbers func(project, prefix string) []int
	// RenamedHere is project_import.renamed_here: an import's records following a new number.
	RenamedHere func(project, old, new string) []string
	// RowsOnReopen is project_import.rows_on_reopen: principles that came with an import after the slice was marked
	// ready, written into its spec as Not assessed rows.
	RowsOnReopen func(ctx context.Context, project, sliceID string) ([]string, error)

	// ---- the Factory's side ----

	// ShippedRules is shipped.read: every shipped rule at the integration branch's local head, and its commit.
	ShippedRules func(ctx context.Context, project string) (commit string, found []ShippedRule)
	// PolicyOwners are every policy pack's and statement's ID with the pack's owner (shape.policy_owners).
	PolicyOwners func(ctx context.Context, project string) map[string]*string
	// RiskFor is the ticket station's scans.risk_for: the risk tier of a file in the project, and why.
	RiskFor func(ctx context.Context, project, file string) (tier, why string)
}

// Epic is what this package needs of an epic draft.
type Epic struct {
	EpicID             string
	Title              string
	AcceptanceCriteria []string
	Jira               string
	Status             string
}

// Slice is what this package needs of a slice draft.
type Slice struct {
	SliceID      string
	EpicID       string
	Title        string
	Revision     int
	Status       string
	Dependencies []string
	Jira         string           // its own Jira key
	Origin       *requests.Origin // the request it came from
	Mocks        []rules.Mock     // its design mocks, nil for none
	ServesIdea   string           // the idea it serves (M16), "" for none
	Serves       []string         // the outcomes it serves
	Editable     bool
	SpecSHA256   string // the SHA-256 of the spec it was approved with, "" while it is not approved
	Light        bool   // a small change on the light path
}

// SliceCheck is what check_slice says of a slice.
type SliceCheck struct {
	Ready         bool           `json:"ready"`
	Errors        []string       `json:"errors"`
	Warnings      []string       `json:"warnings"`
	OpenQuestions []string       `json:"open_questions"`
	Risk          *string        `json:"risk"`
	Counts        jsontext.Value `json:"counts,omitempty"`
	SmallChange   jsontext.Value `json:"small_change,omitempty"`
	WidenedNow    bool           `json:"-"`
	WidenedReason string         `json:"-"`
}

// NewSlice is a draft slice to start.
type NewSlice struct {
	EpicID string
	Title  string
	ID     string // an ID an earlier spec reserved; "" for the next free one
	Origin *requests.Origin
	Small  jsontext.Value // small_change.start_fields, nil for a full slice
}

// OpenedSlice is a slice opened here from GitHub.
type OpenedSlice struct {
	SliceID       string
	EpicID        string
	NewEpic       *Epic // the epic to make here first, nil when it is here
	Title         string
	Spec, Why     string
	SpecPath      string // the spec's file, relative to the draft workspace
	Dependencies  []string
	Approved      bool
	Jira          string
	Mocks         []rules.Mock
	Status        string
	OpenQuestions []string
}

// ShippedRule is a rule that has shipped.
type ShippedRule struct {
	Rule    string  `json:"rule"`
	InForce bool    `json:"in_force"`
	EpicID  *string `json:"epic_id"`
	Path    string  `json:"-"` // the slice's spec on the integration branch
}

// BriefResult is a brief checked.
type BriefResult struct {
	Passes   bool           `json:"passes"`
	Errors   []string       `json:"errors"`
	Warnings []string       `json:"warnings"`
	Findings jsontext.Value `json:"findings"`
	Model    *BriefModel    `json:"model"`
}

// BriefModel is a brief's parsed model.
type BriefModel struct {
	Outcomes      []BriefItem `json:"outcomes"`
	Assumptions   []BriefItem `json:"assumptions"`
	OpenQuestions []string    `json:"open_questions"`
	Touches       struct {
		Capabilities []Capability `json:"capabilities"`
		ShippedRules []string     `json:"shipped_rules"`
	} `json:"touches"`
	Raw jsontext.Value `json:"-"` // the whole model as the checker gives it, for answers
}

// BriefItem is one outcome or assumption of a brief.
type BriefItem struct {
	ID             string `json:"id"`
	Text           string `json:"text"`
	HowWeWouldKnow string `json:"how_we_would_know,omitempty"`
	State          string `json:"state,omitempty"`
}

// Capability is one capability a brief touches.
type Capability struct {
	Name   string  `json:"name"`
	EpicID *string `json:"epic_id"`
}

// CaseResult is a case checked.
type CaseResult struct {
	Passes      bool           `json:"passes"`
	Errors      []string       `json:"errors"`
	Warnings    []string       `json:"warnings"`
	Findings    jsontext.Value `json:"findings"`
	Model       jsontext.Value `json:"model"`
	Answered    int            `json:"answered"`
	NotAnswered int            `json:"not_answered"`
	Open        int            `json:"open"`
}
