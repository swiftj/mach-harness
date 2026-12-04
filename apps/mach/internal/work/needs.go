package work

import (
	"context"
	"encoding/json/jsontext"
	"errors"
)

// What this package needs from the packages being written beside it (validate_slice, workspace, adr, policies, scan,
// diagrams, the ticket station, the build station's plan reader, the run station's current-behaviour view). Each is a
// function value in Needs, with the Python function it stands for. The lead joins them: tree builds a Needs from the real
// packages and passes it to Commands; a test passes stand-ins. A need left nil answers NotJoined.

// NotJoined is the error of a need nobody supplied.
var NotJoined = errors.New("this part of MACH is not joined to the intent station yet")

// Needs is every outside function the intent station calls.
type Needs struct {
	// CheckSpec is validate_slice.analyze through cell.py analyze_spec: the spec's findings and its model (the
	// `--export` form, kept as JSON because its shape is validate_slice's). The caller has gathered the specs that
	// share the slice ID space (SpecInput.Others), the published principles, the shipped rules and the policy packs.
	CheckSpec func(ctx context.Context, in SpecInput) ([]Finding, jsontext.Value, error)

	// CreateCheckout is workspace.create_checkout: a ticket's working copy at dest on branch, made the way
	// workspace.isolation says. Returns how it was made ("worktree" or "clone") and, when it fell back to a clone just
	// now, the sentence for a person. An error means nothing was made and the ticket must not be opened.
	CreateCheckout func(ctx context.Context, project, dest, branch string) (checkout, notice string, err error)

	// Protected is workspace.protected: a path under a .claude folder or a .mcp.json, which a ticket's working copy
	// never holds.
	Protected func(name string) bool

	// RiskFloor is scan.risk_floor with scan.SCAN_FLOOR_WHY: the lowest tier a security-scan ticket's labels allow
	// ("" when none), and the sentence why.
	RiskFloor func(labels []string) (tier, why string)
	// FloorReasons is scan.SCAN_FLOOR_WHY's values: a risk_floor record with one of these was written by RiskFloor.
	FloorReasons []string

	// RiskFor is the ticket station's scans.risk_for: the risk tier of a file in the project, and why.
	RiskFor func(project, file string) (tier, why string)

	// ParsePlan is the build station's parse_plan: the plan's tasks and its file touch map (file -> task IDs).
	ParsePlan func(ctx context.Context, project, text string) ([]PlanTask, map[string][]string, error)

	// LanePlan is the build station's lanes.plan (M22): which tasks run before, in and after the lanes. nil where the
	// lane calculator is not there.
	LanePlan func(text string, tasks []PlanTask, touch map[string][]string) (*LanePlan, error)

	// ShippedRules is shipped.read: every shipped rule at the integration branch's local head, the rules in force with
	// their text, and notes on what could not be read. Never fails: what cannot be read is an empty list and a note.
	ShippedRules func(ctx context.Context, project string) Shipped

	// CleanText is issue_rules.clean_text: a shipped rule's text made safe to fence as data.
	CleanText func(string) string

	// Principles is cell.py published_principles (through the ticket station's principles-check, else the committed
	// ready folder): the project's published product principles, verified.
	Principles func(ctx context.Context, project string) PublishedPrinciples

	// Policies is policies.py, the organisation's policy packs: what the validator, the interview and the plan read.
	Policies PolicyNeeds

	// ADR is adr.py, the architecture decision records.
	ADR ADRNeeds

	// DiagramProblems is diagrams.problems: what is wrong with the Mermaid diagrams in a plan or a proposed ADR.
	DiagramProblems func(text, name string) []string
	// DiagramLines is diagrams.blocks: the line numbers inside diagrams, where <<interface>> is not a placeholder.
	DiagramLines func(text string) map[int]bool

	// FileTicket is the ticket station's `create`: file an engineer's ticket where tickets.provider says. ok is false
	// when the station is not there (the ticket is then made here, as a local ticket).
	FileTicket func(ctx context.Context, project, provider, title, body string, labels []string) (filed map[string]string, ok bool, err error)

	// SliceIDsOnTracker is the ticket station's `slice-ids`: every slice issue's ID on GitHub, open or closed. A failure
	// is said in the answer, never hidden.
	SliceIDsOnTracker func(ctx context.Context, project string) (ids []string, failure string)

	// AroundStation is workspace.around: for a ticket whose working copy is a clone, the project and the clone take each
	// other's refs before and after a command.
	AroundStation func(ctx context.Context, project, ticket string, run func() error) error

	// VoidApproval is merge.py void_approval: a reviewed ticket that gets a new commit (an ADR accepted on its branch)
	// is sent back to be verified and reviewed again. nil where the merge station is not there.
	VoidApproval func(ctx context.Context, project, ticket, reason string, accepted []string) error
}

// SpecInput is what a spec is checked with.
type SpecInput struct {
	Text       string
	Name       string            // the spec's file name
	Others     map[string]string // the other specs that share the slice ID space: file name -> text
	Ready      bool
	Principles jsontext.Value // the principles the cell recorded (principles.json's "principles"), or nil for none
	Shipped    []ShippedRule  // nil when the shipped rules are not checked
	Packs      jsontext.Value // policies.for_validator, or nil
}

// Finding is one problem a spec check found.
type Finding struct {
	Severity string `json:"severity"` // "error" or "warning"
	Line     int    `json:"line"`
	Rule     string `json:"rule"`
	Message  string `json:"message"`
}

// PlanTask is one task of a plan as the build station reads it.
type PlanTask struct {
	ID    string   `json:"id"`
	Kind  string   `json:"kind"` // test, impl, contract, refactor, docs
	IDs   []string `json:"ids"`  // the FR, INV and AC IDs it names
	Files []string `json:"files"`
}

// LanePlan is the build station's lane plan.
type LanePlan struct {
	Before        []string   `json:"before"`
	Lanes         []LaneTask `json:"lanes"`
	After         []string   `json:"after"`
	JoinedBecause []string   `json:"joined_because"`
	SingleReason  string     `json:"single_reason,omitzero"`
}

// LaneTask is one lane and its tasks.
type LaneTask struct {
	Lane  string   `json:"lane"`
	Tasks []string `json:"tasks"`
}

// Shipped is what shipped.read gives.
type Shipped struct {
	Commit  *string        `json:"commit"`
	Branch  *string        `json:"branch"`
	Rules   []ShippedRule  `json:"rules"`
	InForce []InForceRule  `json:"in_force"`
	Notes   []string       `json:"notes"`
	Rest    map[string]any `json:"-"`
}

// InForceRule is a shipped rule in force, with its text.
type InForceRule struct {
	Rule   string  `json:"rule"`
	Kind   string  `json:"kind"`
	EpicID *string `json:"epic_id"`
	Status string  `json:"status"` // "in force" or "not yet reconciled"
	Text   string  `json:"text"`
}

// PublishedPrinciples is what published_principles found.
type PublishedPrinciples struct {
	Source     string         // "github", "folder", or "" for none
	Issue      *int           // the project issue (github)
	Repository *string        // github
	Revision   jsontext.Value // the principles' revision
	SHA256     string
	ApprovedBy jsontext.Value
	Principles []Principle
	Several    []int    // more than one open project issue: grooming stops
	Tried      []string // what was tried and why it gave nothing
}

// Principle is one product principle.
type Principle struct {
	ID        string         `json:"id"`
	Title     string         `json:"title"`
	Statement string         `json:"statement"`
	Revision  jsontext.Value `json:"revision"`
	Status    string         `json:"status"`
	Rest      map[string]any `json:"-"`
}

// PolicyNeeds is policies.py.
type PolicyNeeds struct {
	// Listing is policies.listing: the packs in the project's own folder at its HEAD, with the commit, the folder and
	// each pack's problems. Kept as JSON: its shape is the policies package's.
	Listing func(ctx context.Context, project string) (jsontext.Value, error)
	// ForValidator and ForInterview are policies.for_validator and policies.for_interview of a listing.
	ForValidator func(listing jsontext.Value) jsontext.Value
	ForInterview func(listing jsontext.Value) jsontext.Value
	// Record is cell.py record_policies with policies.parse_section, by_id and SHORT: cell.json's "policies" for a spec
	// (nil when the spec answers no pack), and the packs' texts to keep in the ticket's folder (policies/<id>.md).
	Record func(listing jsontext.Value, specText string, checked bool, at string) (record jsontext.Value, copies map[string]string)
	// Drift is policies.drift_text(policies.drift(...)): packs changed, retired or newly applying since the spec
	// answered them, in one sentence, or "".
	Drift func(specText string, listing jsontext.Value) string
	// Accept is policies.accept with accept_by: the spec with an owner's acceptance of one open concern written in,
	// and the owner check; an error says why it cannot be accepted.
	Accept func(specText, statement, by, reason string, allowed []string) (text, check string, err error)
	// OpenConcerns is policies.open_concerns: the statement IDs still open in a spec.
	OpenConcerns func(specText string) []string
	// Folder is policies.folder_of: the packs' folder in the project.
	Folder func(project string) string
	// AcceptGuard is policies.ACCEPT_GUARD, said with an acceptance.
	AcceptGuard string
}

// ADRNeeds is adr.py.
type ADRNeeds struct {
	// View is adr.cell_view: every decision record that binds this ticket (the main branch's and its own proposals),
	// with problems. Kept as the adr package's own type behind an interface.
	View func(ctx context.Context, project string, t *Ticket, c *Cell) (ADRView, error)
	// BaselineStop is adr.baseline_stop: a required topic with no accepted decision on the main branch stops planning.
	// "" when nothing stops it.
	BaselineStop func(ctx context.Context, project string, labels []string) string
	// GoverningNamed is adr.governing_named over adr.main_listing: the accepted decisions whose path rules match a file
	// the spec names, less the ticket's exceptions. Never fails a check.
	GoverningNamed func(ctx context.Context, project, specText string, excepted []string) []ADRHit
	// Draft is adr.next_number, adr.slug, adr.render and adr.check_applies: a new proposed record's file (relative to
	// the working copy) and text. An error is a refusal's words (a bad --applies-to, the folder setting).
	Draft func(ctx context.Context, project, title string, appliesTo []string) (id, file, text string, err error)
	// SetStatus is adr.set_status and adr.digest: the record's text with its status set, and its digest.
	SetStatus func(text, status string) (string, string, error)
	// InFolder is adr.in_folder: whether a path is inside a folder.
	InFolder func(path, folder string) bool
	// Select is adr.select: the binding records that apply to these files, app type, topics and names.
	Select func(binding []ADR, files []string, appType string, topics []string, named []string) []ADRChoice
	// Topics is adr.cell_topics and adr.words: the topic words of the spec and the plan's engineering decisions.
	Topics func(ticketDir string, extra []string) []string
	// AppTypes is adr.APP_TYPES.
	AppTypes []string
	// DataNote is adr.DATA_NOTE.
	DataNote string
	// Unattended is adr.UNATTENDED.
	Unattended string
}

// ADRView is adr.cell_view.
type ADRView struct {
	Dir        string
	MainCommit *string
	ADRs       []ADR // the main branch's and the ticket's own
	Own        []ADR // the ticket's own proposals
	Problems   map[string][]string
}

// ADR is one decision record as adr.py reads it.
type ADR struct {
	ID           string
	Title        string
	File         string
	Status       string
	Origin       string // "main" or "ticket"
	Binding      bool   // accepted and in force
	SupersededBy string
	Digest       string
	Text         string
	Problems     []string
	Public       jsontext.Value // adr.public of it, for an answer
	PathMatches  func(files []string) []string
}

// ADRChoice is a record adr.select chose, and why.
type ADRChoice struct {
	ID      string
	Because []string
	Shown   jsontext.Value // adr.shown of it
}

// ADRHit is a decision whose path rules match a file a spec names.
type ADRHit struct {
	ADR   string   `json:"adr"`
	Title string   `json:"title"`
	Files []string `json:"files"`
}
