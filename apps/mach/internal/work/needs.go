package work

import (
	"context"
	"encoding/json/jsontext"
	"time"

	"mach/internal/adr"
	"mach/internal/cli"
	"mach/internal/issues"
	"mach/internal/issues/rules"
	"mach/internal/policies"
	"mach/internal/refusal"
	"mach/internal/slice"
	"mach/internal/workspace"
)

// What the intent station needs from other areas, as function values: the ones that read Git, a tracker or another
// station, so a test can give a stand-in. Pure rules of the packages written beside this one (adr's selection and
// status lines, policies' acceptance and drift, slice's effects grammar, scan's risk floor, workspace's protected
// paths, the issue rules' text cleaning) are called directly. internal/joined builds the Needs the program runs with;
// a need left nil answers a NotJoined refusal.

// NotJoined is the refusal code of a command that needs an area of MACH this program does not have yet: a refusal,
// not a fault, because nothing went wrong and the person can carry on with MACH 0.38.1 for that step.
const NotJoined = "not-joined"

// NotJoinedIn is the NotJoined refusal naming the area that is not written yet.
func NotJoinedIn(area string) error {
	return refusal.Newf(NotJoined, "This step needs %s, which this program does not have yet.", area).
		Then("Run this step with MACH 0.38.1 until it is part of this program.")
}

// Needs is every outside function the intent station calls.
type Needs struct {
	// CheckSpec is the spec validator (slice.Analyze; 0.38.1 validate_slice.analyze through cell.py analyze_spec): the
	// spec's findings and its model as JSON, the `--export` form spec.json is written from.
	CheckSpec func(ctx context.Context, in SpecInput) ([]Finding, jsontext.Value, error)

	// CreateCheckout is workspace.CreateCheckout: a ticket's working copy at repo on a new branch, made the way
	// workspace.isolation says. An error means nothing was made and the ticket must not be opened.
	CreateCheckout func(ctx context.Context, project, repo, branch string, now time.Time) (workspace.Made, error)

	// Settle is workspace.Settle: a ticket whose working copy is a clone and the project take each other's refs before
	// (before true) and after one command, and before it a working copy that is gone is made again (restoring).
	Settle func(ctx context.Context, project string, t workspace.Ticket, before, restoring bool, now time.Time) error

	// RiskFor is the ticket station's rule (issues.Station.RiskFor): the risk tier of a file in the project, and why.
	// The intent station no longer reads it: its small-change and plan rules call the risk package, the one
	// definition, directly. Kept so the areas that set it still build.
	RiskFor func(ctx context.Context, project, file string) (tier, why string)

	// ParsePlan is the build station's parse_plan: the plan's tasks and its file touch map (file -> task IDs).
	// Not joined until the build station is moved onto this package.
	ParsePlan func(ctx context.Context, project, text string) ([]PlanTask, map[string][]string, error)

	// LanePlan is the build station's lanes.plan (M22): which tasks run before, in and after the lanes. Not joined
	// until the build station is moved onto this package.
	LanePlan func(text string, tasks []PlanTask, touch map[string][]string) (*LanePlan, error)

	// ShippedRules is shipped.read: every shipped rule at the integration branch's local head, the rules in force with
	// their text, and notes on what could not be read. Never fails: what cannot be read is an empty list and a note.
	// Joined to the Factory intake's current.ForIntent.
	ShippedRules func(ctx context.Context, project string) Shipped

	// Principles is cell.py published_principles: the project's published product principles, verified, from the
	// project's GitHub issue (the ticket station's principles check), else the committed ready folder.
	Principles func(c *cli.Call) PublishedPrinciples

	// PolicyListing is policies.Read with the project's settings: the packs in the project's own folder at its HEAD.
	PolicyListing func(ctx context.Context, project string) (policies.Listing, error)

	// ADR is the decision records, as read from Git.
	ADR ADRNeeds

	// Tracker is the project's issue tracker (issues.Station.OpenCall): the ticket command files and changes tickets
	// through it, and next-id reads the slice IDs held on GitHub.
	Tracker func(c *cli.Call, provider string) (*issues.Tracker, error)

	// Tests is what MACH already knows of a project's tests, for the plan brief: the test command the build station
	// would run and where it comes from, and which of the files given are test files as the build station's suite
	// recognises them. nil: the brief says the tests are not known and the engineer looks.
	Tests func(ctx context.Context, t *Ticket, cell *Cell, files []string) TestFacts

	// VoidApproval is merge.py void_approval: a reviewed ticket that gets a new commit (an ADR accepted on its branch)
	// is sent back to be verified and reviewed again. Not joined until the merge station is written.
	VoidApproval func(ctx context.Context, project, ticket, reason string, accepted []string) error
}

// TestFacts is what Needs.Tests found.
type TestFacts struct {
	Command string // "" when none is known
	Source  string // where the command comes from, in words: "build.commands.test", "the readiness audit", ...
	// Files are the test files among those given, each with the runner the build station would run it alone with
	// ("python", "go", "javascript", ..., "unknown").
	Files map[string]string
}

// ADRNeeds is what the intent station reads of decision records from Git, each the adr package's function with the
// project's settings.
type ADRNeeds struct {
	// View is adr.TicketView: every decision record that binds or concerns this ticket (the main branch's and its own
	// proposals), with problems.
	View func(ctx context.Context, project string, t adr.Ticket) (adr.View, error)
	// BaselineStop is adr.BaselineStop: a required topic with no accepted decision on the main branch stops planning.
	// nil when nothing stops it.
	BaselineStop func(ctx context.Context, project string, labels []string) (*adr.Stop, error)
	// MainListing is adr.MainListing at the project's HEAD.
	MainListing func(ctx context.Context, project string) (adr.Listing, error)
	// NextNumber is adr.NextNumber: the next free ADR number.
	NextNumber func(ctx context.Context, project string) (int, error)
}

// SpecInput is what a spec is checked with.
type SpecInput struct {
	Text       string
	Name       string            // the spec's file name
	Others     map[string]string // the other specs that share the slice ID space: file name -> text
	Ready      bool
	Principles []slice.Principle // the principles the ticket recorded; nil for none
	Shipped    []ShippedRule     // nil when the shipped rules are not checked
	Packs      *policies.Packs   // policies.ForValidator of the project's packs, or nil
}

// Finding is one problem a spec check found.
type Finding = slice.Finding

// ShippedRule is a rule that has shipped, as the current-behaviour view lists it.
type ShippedRule = slice.ShippedRule

// PlanTask is one task of a plan as the build station reads it.
type PlanTask struct {
	ID    string   `json:"id"`
	Kind  string   `json:"kind"` // test, impl, contract, refactor, docs
	IDs   []string `json:"ids"`  // the FR, INV and AC IDs it names
	Files []string `json:"files"`
}

// LanePlan is the build station's lane plan.
type LanePlan struct {
	Before        []string      `json:"before"`
	Lanes         []LaneTask    `json:"lanes"`
	After         []string      `json:"after"`
	JoinedBecause []JoinedTasks `json:"joined_because"`
	SingleReason  string        `json:"single_reason,omitzero"`
}

// JoinedTasks is one join the lane rule made: two tasks put in one lane, and why (0.38.1 lanes.plan's
// joined_because entries, {"tasks", "why"}).
type JoinedTasks struct {
	Tasks []string `json:"tasks"`
	Why   string   `json:"why"`
}

// LaneTask is one lane and its tasks.
type LaneTask struct {
	Lane  string   `json:"lane"`
	Tasks []string `json:"tasks"`
}

// Shipped is what shipped.read gives.
type Shipped struct {
	Commit  *string       `json:"commit"`
	Branch  *string       `json:"branch"`
	Rules   []ShippedRule `json:"rules"`
	InForce []InForceRule `json:"in_force"`
	Notes   []string      `json:"notes"`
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
	Source     string  // "github", "folder", or "" for none
	Issue      *int64  // the project issue (github)
	Repository *string // github
	Revision   *int    // the principles' revision
	SHA256     *string
	ApprovedBy *string // the login whose approval counted (github)
	Principles []rules.Principle
	Several    []int    // more than one open project issue: grooming stops
	Tried      []string // what was tried and why it gave nothing
}
