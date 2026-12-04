package brief

import (
	"context"
	"encoding/json/jsontext"

	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/slice"
	"mach/internal/store"
	"mach/internal/studio/product"
	"mach/internal/work"
)

// What the brief side of Product Studio needs from areas written beside it, as function values: the handoff to GitHub
// and its ledger (handoff.py, from_github.py, join.py: internal/studio/shape), requests (requests_in.py), shaping
// (shape_route.py), moving a project (project_import.py: internal/studio/projects) and the Factory's current-behaviour
// view (shipped.py). internal/joined fills them; a test gives stand-ins.
//
// A need left nil is handled the way 0.38.1 handled that area having nothing to say where that is what an empty area
// means (no ledger yet: nothing handed over; no import: nothing reserved; no shipped specs read: an empty list with a
// note), and refuses under not-joined where the answer would otherwise be wrong (publishing, a slice made from an
// idea or a request, a project on GitHub).

// NotJoined is the refusal code of a step that needs an area of Product Studio this program does not have yet.
const NotJoined = work.NotJoined

func notJoined(area string) error {
	return refusal.Newf(NotJoined, "This step needs %s, which this program does not have yet.", area).
		Then("Run this step with MACH 0.38.1 until it is part of this program.")
}

// Needs is every outside function the brief side calls.
type Needs struct {
	// Shipped is the shipped rules at the integration branch's local head (0.38.1 shipped.read through studio.py
	// Studio.shipped): never fails; what cannot be read is an empty list and a note. Nil: an empty list, noted.
	Shipped func(ctx context.Context, project string) work.Shipped

	// GitHub is what the handoff's ledger knows of GitHub, read from the local record only (handoff.Handoff.load and its
	// views: slice_view, published_view, text_changed_view, epic_same_moment, order_rows, saved_state's part). Nil: an
	// empty ledger, as for a project nothing was ever handed over from.
	GitHub func(c *cli.Call, m *product.Memory) (*GitHubView, error)

	// Publish is handoff.Handoff.publish_set: the principles or the technical needs saved on the project's GitHub issue
	// or to the ready folder. Nil refuses not-joined.
	Publish func(c *cli.Call, m *product.Memory, set PublishSet) (*Published, error)

	// ProjectOnGitHub is from_github.read for `project init`: what GitHub holds for this repository's project. When
	// GitHub holds a readable project, it is taken whole (join.join and studio.py refreshed) and Taken is the answer.
	// Called only when the shared remote is on GitHub; nil refuses not-joined there.
	ProjectOnGitHub func(c *cli.Call, m *product.Memory) (*ProjectRead, error)

	// LinkProject is handoff.Handoff.link_project: the project defined here is linked to its issue on GitHub.
	LinkProject func(c *cli.Call, m *product.Memory, repository string, issue ProjectIssue, wordsKept bool) error

	// Request is requests_in.Requests.fenced_for: the text of the request a slice came from, fenced as data, as it was
	// when the slice was started. Nil refuses not-joined for a slice that has an origin.
	Request func(c *cli.Call, m *product.Memory, sliceID string, origin product.Origin) (jsontext.Value, error)

	// IdeaField and IdeaProblems are shape_route.resume_field and shape_route.slice_problems: for a slice made from an
	// idea, the brief fenced as the product manager's earlier words, and what its why leaves out. Nil refuses
	// not-joined for a slice that serves an idea.
	IdeaField    func(c *cli.Call, m *product.Memory, s *product.Slice) (jsontext.Value, error)
	IdeaProblems func(c *cli.Call, m *product.Memory, s *product.Slice) ([]string, error)

	// Import is what an unfinished or finished import of a project archive holds (project_import.py).
	Import ImportNeeds

	// StatusParts is what other areas add to status: ideas by stage (shape.status_field), requests' updates waiting
	// (github_updates_waiting), imports (import_not_saved), joining's notes. Nil adds nothing.
	StatusParts func(c *cli.Call, m *product.Memory) (*StatusParts, error)

	// NumbersInUse is studio.py numbers_in_use (M20): the numbers GitHub's issues hold are read before anything is
	// numbered, so none is given out twice. Nil: not read, and said so.
	NumbersInUse func(c *cli.Call, m *product.Memory) Numbers
}

// ImportNeeds is project_import.py's part.
type ImportNeeds struct {
	// Pending is pending_rules: the rules of slices that came with this one from another repository, that it depends
	// on and that have not shipped here yet. Nil: none.
	Pending func(m *product.Memory, sliceID string) []slice.ShippedRule
	// NotAssessedProblems is not_assessed_problems: the 'Not assessed' principle rows of a spec no import wrote. Nil:
	// no import wrote any, so every such row is a problem.
	NotAssessedProblems func(m *product.Memory, sliceID string, rows []slice.NotAssessed) []string
	// NotAssessedReady is not_assessed_ready: (slice, principle) pairs an import says were ready before the principle
	// came. Nil: none.
	NotAssessedReady func(m *product.Memory) map[[2]string]bool
	// WaitingOn is waiting_on: the slices a small change brought in waits for. Nil: none.
	WaitingOn func(m *product.Memory, sliceID string) []string
}

// GitHubView is what the handoff's ledger knows, as status and the lists show it. Values another area produces and
// this one only passes on are kept as JSON (Raw): their shape is the handoff's.
type GitHubView struct {
	Repository   *string
	Form         *string
	LastRead     *string
	Connected    bool           // the shared remote's address is on GitHub (nothing is read there)
	ProjectIssue *int           // the project's issue
	EpicIssues   map[string]int // each epic's issue
	Slices       map[string]Raw // per slice: slice_view with here_vs_base
	Principles   SetView
	Needs        SetView
	Changed      []ChangedText  // text_changed_view: the project's or an epic's text changed on GitHub and here
	EpicMoments  map[string]Raw // epic_same_moment
	Order        jsontext.Value // order_rows
	Clashes      jsontext.Value // IDs more than one open issue held at the last refresh
	OnGitHub     jsontext.Value // project_on_github
	NotSaved     []NotSaved     // saved_state's slice part: saves unfinished, slices changed since ready
	Check        jsontext.Value // github_check
	EpicCounts   func(rows []jsontext.Value) jsontext.Value
	Joinable     bool // no project here, and GitHub may hold one: it is brought in, never defined again
	// URL is an issue's address in the repository, "" without one.
	URL func(number int) string
}

// SetView is the published state of the principles or the needs (handoff.published_view and the ledger's record).
type SetView struct {
	View               jsontext.Value // published_view as is
	NewerElsewhere     bool
	Unfinished         bool
	Run                bool           // a publish stopped part way
	SHA256             string         // of what was last published or taken
	None               []string       // needs only: the kinds with nothing to say then
	Saved              bool           // ever published
	UsedIDs            []string       // IDs published and seen on GitHub: a new one never reuses them
	PublishedRevisions map[string]int // needs only: each published need's revision
}

// ChangedText is the project's or an epic's text changed on GitHub and here (text_changed_view).
type ChangedText struct {
	Target string `json:"target"`
	Note   string `json:"note"`
}

// NotSaved is one thing not yet where it is kept.
type NotSaved struct {
	Kind   string  `json:"kind"`
	Target *string `json:"target"`
	Text   string  `json:"text"`
}

// PublishSet is what is published.
type PublishSet struct {
	Kind       string // "principles" or "needs"
	Project    *product.Project
	Principles []product.Principle
	Needs      []product.Need
	None       []string
}

// Published is what publish_set did: saved_to "github" (issue, revision) or "folder", the folder written, and lines
// that say what it did over someone else's work (warned). Kept whole for the answer.
type Published struct {
	SavedTo  string     `json:"saved_to"`
	Folder   string     `json:"folder"`
	Issue    *int       `json:"issue,omitzero"`
	Revision *int       `json:"revision,omitzero"`
	Warned   []string   `json:"warned,omitzero"`
	Rest     store.Rest `json:"-"`
}

// ProjectRead is what GitHub holds for this repository's project (from_github.read).
type ProjectRead struct {
	Checked    bool   // GitHub was read
	Connected  bool   // the shared remote is on GitHub
	NoGH       bool   // the GitHub tool is not installed
	Problem    string // why GitHub could not be read
	Repository string
	// Taken is the whole answer when a readable project on GitHub was brought in instead (taken_from_github).
	Taken jsontext.Value
	// Projects are the open project issues, oldest first.
	Projects []ProjectIssue
}

// ProjectIssue is one project issue on GitHub. Text is nil when its text is not in the form MACH writes.
type ProjectIssue struct {
	Number int
	ID     string
	Text   *ProjectText
	Raw    Raw // as from_github read it, for LinkProject
}

// ProjectText is a project issue's name, vision and outcomes.
type ProjectText struct {
	Name     string
	Vision   string
	Outcomes []string
}

// StatusParts is what other areas add to status.
type StatusParts struct {
	Fields   map[string]jsontext.Value // merged into the answer (ideas_on_github, from_github, ideas, github_updates_waiting, ...)
	NotSaved []NotSaved
	First    []Action // next actions that come before every other (import_waiting)
}

// Numbers is whether GitHub's numbers were read before numbering (numbers_in_use).
type Numbers struct {
	Checked bool       `json:"checked"`
	Problem *string    `json:"problem"`
	Rest    store.Rest `json:"-"`
}

// Raw is a JSON object another area produced, kept as written.
type Raw = rules.Raw

func bit(r Raw, key string) bool {
	v, ok := r[key]
	return ok && v.Kind() == 't'
}

func str(r Raw, key string) string {
	s, _ := rules.String(r[key])
	return s
}

func integer(r Raw, key string) (int64, bool) { return rules.Int(r[key]) }

func object(r Raw, key string) Raw { return rules.Object(r[key]) }

// truthy is Python's truth of a JSON value.
func truthy(v jsontext.Value) bool {
	switch string(v) {
	case "", "null", "false", "0", `""`, "[]", "{}":
		return false
	}
	return true
}
