package projects

import (
	"encoding/json/jsontext"

	"mach/internal/cli"
	"mach/internal/refusal"
)

// What moving and sharing a project needs from the rest of Product Studio, as function values: the product memory's
// own model (its structural check, the shapes of its records, writing the project-wide sets), the reference
// rewriter (project_ids.py), the hand-off ledger and GitHub (handoff.py, from_github.py), Shape and the PRD on-ramp's
// checks, marking ready and publishing. Each names the Python function it stands for. A need nobody supplied refuses
// under NotJoined, naming the area, only when a command reaches it.
//
// Called directly instead (pure rules already in Go): the archive format (archive), the issue rules (rules: mocks,
// principles and needs canonical forms and problems, logins, repositories, titles), the spec validator (slice:
// Analyze, the effects parser, the Not assessed reasons), the secrets shapes (scan.InLine), the engineers' slice
// allocator (work.SliceIDs) and whether a supervised execution is running (adr.IsUnattended).

// NotJoined is the refusal code of a step that needs an area of mach not written yet.
const NotJoined = "not-joined"

func notJoined(area string) error {
	return refusal.Newf(NotJoined, "This step needs %s, which this program does not have yet.", area).
		Then("Run this step with MACH 0.38.1 until it is part of this program.")
}

// Needs is every outside function this package calls.
type Needs struct {
	// Structural is product.validate_workspace(draft)["errors"]: the structural problems of a draft workspace (the
	// project's own, or a folder an archive's records were written to for checking). Empty when it is valid.
	Structural func(draft string) []string

	// CheckRecord is product._shape for "project", "epic" and "slice", and product._principles / product._needs with
	// issue_rules.principle_problems / need_problems / needs_none_problems for "principles" and "needs" (projectID is
	// the project the set must name): the problems of one record against the form Product Studio writes.
	CheckRecord func(kind string, record jsontext.Value, projectID string) []string

	// SaveSet is Studio.save_product_file for product/principles.json ("principles") or product/needs.json ("needs"):
	// the whole record written, then the workspace checked; a new structural problem puts the file back and refuses
	// with `what` named.
	SaveSet func(c *cli.Call, kind string, record jsontext.Value, what string) error

	// KeepReplaced is replaced.keep: a person's version of some files kept whole under .factory/studio/replaced/
	// before MACH replaces them; where is the folder, relative to the project.
	KeepReplaced func(c *cli.Call, name string, files map[string]string, about map[string]string) (where string, err error)

	// IDs is the reference rewriter (project_ids.py).
	IDs IDNeeds

	// CheckIdea is shape.record_problems: an idea record's problems against the form Shape writes.
	CheckIdea func(record jsontext.Value) []string

	// Document is prd.check_document, prd.document_lines and prd.sections_of for a PRD ("PRD") or design ("DES")
	// document brought in: its line count and sections as Studio records them, or why it cannot be used.
	Document func(kind string, raw []byte, suffix string) (lineCount int, sections jsontext.Value, problem string)

	// CheckMap is prd.check_map over a map's epics and slices (cites as "a-b" ranges), as recording a map checks it;
	// kind "IDEA" also checks each slice's outcomes as Shape's map does. The problems, none when it is well formed.
	CheckMap func(kind string, epics, slices jsontext.Value, lineCount int) []string

	// Hand is the hand-off ledger and GitHub (handoff.py, from_github.py).
	Hand HandNeeds

	// Ready is marking ready and publishing, for marking ready in one step what was ready in the old repository.
	Ready ReadyNeeds

	// Join is what taking the project from GitHub writes through other areas (join.py's calls into studio.py and
	// handoff.py).
	Join JoinNeeds
}

// IDNeeds is project_ids.py, the reference rewriter.
type IDNeeds struct {
	// Numbering is project_ids.numbering: old ID to new ID for every incoming ID; a kind whose first free number is nil
	// keeps its IDs.
	Numbering func(incoming map[string][]string, firstFree map[string]*int) map[string]string
	// RewriteText is project_ids.rewrite_text: the text with every ID token the map holds replaced in one pass, and the
	// notes for a person (in code, not in the archive, near miss).
	RewriteText func(text string, mapping map[string]string) (string, []IDNote)
	// RewriteRecord is project_ids.rewrite_record_noted: a record of a kind (project, epic, slice, principles, needs,
	// idea, lookups, idea_map, prd_meta, prd_map, prd_answers, design_meta, design_map) with its ID and text fields
	// rewritten; projectID, when given, is written as the record's project.
	RewriteRecord func(kind string, record jsontext.Value, mapping map[string]string, projectID *string) (jsontext.Value, []IDNote, error)
}

// IDNote is one note of the rewriter: an ID it left as written, and why ("in_code", "not_in_archive", "near_miss").
type IDNote struct {
	Line  *int   `json:"line"`
	ID    string `json:"id"`
	Why   string `json:"why"`
	Field string `json:"field,omitzero"`
}

// HandNeeds is the hand-off ledger (.factory/studio/issues.json, handoff.py) and GitHub as Product Studio reads it.
type HandNeeds struct {
	// Ledger is Handoff.load, read only: what this package reads of it.
	Ledger func(project string) (Ledger, error)
	// SliceView is handoff.slice_view: where a slice of this workspace stands, as status shows it.
	SliceView func(project, sliceID string, work jsontext.Value) SliceView
	// EffectiveOrder is handoff.effective_order with Handoff.rank: an epic's slices in the order the builders follow.
	EffectiveOrder func(project, epicID string, local map[string]jsontext.Value) []string
	// PlaceOrder is Handoff.exclusive + load + save of `order`: each epic's order written where that epic has none yet,
	// or has exactly `before` (the order an import placed before a resume renumbered one of its slices). Returns how
	// many epics already had one, and how many were written.
	PlaceOrder func(project string, orders map[string][]string, before map[string][]string) (there, placed int, err error)
	// HandedOver is Handoff.handed_over: the slices this workspace handed to the builders (saved as an issue or folder).
	HandedOver func(project string) []string
	// Numbers is every number in use that is not in this workspace's own files: Handoff.refresh_numbers, taken_ids and
	// epic_numbers; the principles and needs as published and as last seen, and the project issue's sections read now
	// (project_import.read_sections); the ideas the idea ledger saw and the idea issues listed now. Reads only, besides
	// Studio's cache of GitHub.
	Numbers func(c *cli.Call) GitHubNumbers
	// SharedSliceIDs is cell.shared_slice_ids and cell.shared_main_ref: the slice IDs on origin/<main> as last fetched
	// and every slice issue's ID through the ticket station, notes on what could not be read, and whether origin's main
	// was read.
	SharedSliceIDs func(c *cli.Call) (ids []int, notes []string, originRead bool)
	// Project is Handoff.github_project: the open project issues GitHub holds for this repository, read now.
	Project func(c *cli.Call) GitHubProjects
	// Shipped is studio.shipped() (shipped.read): the shipped rules at the integration branch's local head and those in
	// force; ok false when they could not be read.
	Shipped func(c *cli.Call) (rules []string, inForce []string, ok bool)
	// Read is from_github.read: the project's, epics' and slices' issues and the idea issues, read once, now. Nothing is
	// recorded.
	Read func(c *cli.Call) GitHubRead
	// Complete is the GitHub half of project export (project_export._FromGitHub with handoff.read_slice_issue, the
	// take check and the spec validator): what GitHub holds that this workspace lacks, read into memory.
	Complete func(c *cli.Call, in Completion) (Completed, error)
}

// Ledger is what this package reads of the hand-off ledger.
type Ledger struct {
	Repository     string                 `json:"repository"`
	ProjectIssue   int                    `json:"project_issue"`
	Slices         map[string]LedgerSlice `json:"slices"`
	Epics          map[string]int         `json:"epics"` // epic ID -> its issue
	SeenRefreshed  string                 `json:"seen_refreshed_at"`
	SeenSlices     map[string]int         `json:"seen_slices"` // slice ID -> its issue, as GitHub held them at the last refresh
	OrderOfEpics   map[string][]string    `json:"order"`
	RecordedLogins []string               `json:"logins"` // every GitHub login the ledger names
}

// LedgerSlice is one slice's entry in the ledger.
type LedgerSlice struct {
	Number       int    `json:"number"`
	SpecSHA256   string `json:"spec_sha256"`
	WhySHA256    string `json:"why_sha256"`
	MocksSHA256  string `json:"mocks_sha256"`
	Revision     int    `json:"revision"`
	BaseRevision int    `json:"base_revision"`
	TakenAt      string `json:"taken_at"`
	Saved        string `json:"saved"`
	Run          bool   `json:"run"`
	Undecided    *int   `json:"undecided"` // the issue a workspace from before the base cannot decide about
	Base         *Base  `json:"base"`
}

// Base is what this workspace and GitHub last agreed on for a slice (handoff.agreed_base).
type Base struct {
	Spec   string `json:"spec"`
	Why    string `json:"why"`
	Mocks  string `json:"mocks"`
	GitHub string `json:"github"`
}

// SliceView is where a slice stands (handoff.slice_view).
type SliceView struct {
	Progress       string `json:"progress"` // one of handoff.PROGRESS
	Revision       *int   `json:"revision"`
	NewerElsewhere bool   `json:"newer_elsewhere"`
	Saved          bool   `json:"saved"`
	Unfinished     bool   `json:"unfinished"`
}

// GitHubNumbers is every number counted outside this workspace's own files.
type GitHubNumbers struct {
	Checked       bool   // GitHub's slices and epics were read now
	Problem       string // why not, when not
	Slices        []int
	Epics         []int
	Principles    []int
	Needs         []int
	SectionsRead  bool // the project issue's principles and needs sections were read now
	Ideas         []int
	IdeasListed   bool
	NumbersAsRead string // prd.numbers_note: a sentence when numbering went on without GitHub, else ""
}

// GitHubProjects is Handoff.github_project.
type GitHubProjects struct {
	Reachable bool
	Projects  []int // the open project issues' numbers, oldest first
	Problem   string
}

// GitHubRead is from_github.read.
type GitHubRead struct {
	Checked    bool
	Connected  bool
	Problem    string
	Kind       string // why it could not be read: "no_gh", "auth", ...
	Repository string
	ReadAt     string
	Projects   []ProjectIssue
	Epics      []EpicIssue
	Slices     []SliceIssue
	Ideas      []IdeaItem
	Unmarked   []int    // issues labelled as slices that Product Studio did not write
	Incomplete []string // labels GitHub held more issues of than could be read
}

// ProjectIssue is one project issue.
type ProjectIssue struct {
	Number int
	State  string // "open" or "closed"
	ID     string // the project ID its marker names
	// Text is its name, vision and outcomes in the form MACH writes (handoff.parse_project_text); nil when not.
	Text *ProjectText
}

// ProjectText is a project issue's text.
type ProjectText struct {
	Name     string
	Vision   string
	Outcomes []string
}

// EpicIssue is one epic issue.
type EpicIssue struct {
	Number   int
	State    string
	ID       string
	Title    string
	Criteria []string
}

// SliceIssue is one slice issue as listed.
type SliceIssue struct {
	Number     int
	State      string
	Labels     []string
	SliceID    string
	Revision   *int
	Epic       *int  // its epic's issue
	Depends    []int // the issues it depends on
	BodySHA256 string
}

// IdeaItem is a published idea.
type IdeaItem struct {
	IdeaID string  `json:"idea_id"`
	Issue  int     `json:"issue"`
	URL    *string `json:"url"`
	Title  string  `json:"title"`
	State  string  `json:"state"`
	Brief  string  `json:"brief"`
	Fenced any     `json:"fenced"`
}

// Completion is what export hands the GitHub half: what this workspace holds.
type Completion struct {
	Project      obj
	ProjectIssue *int
	HaveSets     map[string]bool // "principles", "needs": this workspace has its own
	Local        map[string]obj  // slices here
	LocalEpics   map[string]obj
	SpecNames    map[string]string
	ChangedHere  []string
	LocalIdeas   []string
	OnlyMine     bool
}

// Completed is what export takes from GitHub.
type Completed struct {
	Files       map[string][]byte    // archive members, already stripped
	IDs         []string             // what came, in the order said ("project", "principles", "needs", EPIC, SLICE)
	Epics       map[string]obj       // epics read from GitHub
	Slices      map[string]obj       // slices read from GitHub (work orders as `slice take` writes them)
	Replaced    []string             // slices here whose newer version on GitHub the archive holds
	Numbers     map[string]int       // epic or slice ID read from GitHub -> its issue
	SliceFacts  map[string]SliceFact // facts.json rows of slices read from GitHub
	NotIncluded []NotIncluded
	Chosen      []Chosen
	Notes       []string
	Logins      []string // logins GitHub's issues named, for the scan
	Mocks       int
}

// NotIncluded is one thing GitHub holds that the archive lacks, and why.
type NotIncluded struct {
	ID     string `json:"id"`
	What   string `json:"what"`
	Issue  *int   `json:"issue"`
	Reason string `json:"reason"`
}

// Chosen is a slice both this workspace and GitHub had: which was used, and why.
type Chosen struct {
	ID    string `json:"id"`
	Used  string `json:"used"`
	Issue *int   `json:"issue"`
	Note  string `json:"note"`
}

// ReadyNeeds is marking ready and publishing (studio.py, needs.py).
type ReadyNeeds struct {
	// PrinciplesUnpublished is Studio.unpublished: the draft principles differ from what was last published.
	PrinciplesUnpublished func(c *cli.Call) bool
	// NeedsUnpublished is needs.unpublished.
	NeedsUnpublished func(c *cli.Call) bool
	// PublishPrinciples is studio.publish_principles (`principle publish`'s act).
	PublishPrinciples func(c *cli.Call) error
	// PublishNeeds is needs.cmd_publish (`need publish`'s act).
	PublishNeeds func(c *cli.Call) error
	// MarkReady is studio.mark_ready (`slice ready`'s act): the slice approved and handed over, or a refusal.
	MarkReady func(c *cli.Call, sliceID string) (MarkedReady, error)
}

// MarkedReady is what `slice ready` answered.
type MarkedReady struct {
	Ready    bool     `json:"ready"`
	SavedTo  *string  `json:"saved_to"`
	Issue    *int     `json:"issue"`
	Folder   *string  `json:"folder"`
	Note     string   `json:"note"`
	Mocks    any      `json:"mocks"`
	Warnings []string `json:"warnings"`
	// MocksHeld is mocks.factory_waits with its note: the builders wait for the slice's mocks to reach the main branch.
	MocksHeld string `json:"-"`
}

// JoinNeeds is what taking the project from GitHub writes through other areas.
type JoinNeeds struct {
	// Failed is Handoff.failed with studio.github_check: a failed read kept, so status says it; the sentence.
	Failed func(c *cli.Call, repository, problem string) string
	// TakeProject is studio.commit_or_restore of the project record from its issue, then Handoff.link_project.
	TakeProject func(c *cli.Call, repository string, issue ProjectIssue, record jsontext.Value) error
	// TakeOverProject is join.take_over_project with take_published_sets: this workspace's own project, never saved to
	// GitHub, replaced by the repository's; nil when GitHub holds none MACH can read.
	TakeOverProject func(c *cli.Call, read GitHubRead) (*ReplacedProject, error)
	// NeverSaved is join.never_saved: this workspace never saved anything to GitHub.
	NeverSaved func(c *cli.Call) bool
	// AdoptBases is join.adopt_bases: a workspace from before the base gets one for every linked slice; the undecided.
	AdoptBases func(c *cli.Call, read GitHubRead) []string
	// TakeEpic is studio.commit_or_restore of an epic record from its issue, then linking it (join.link_epic).
	TakeEpic func(c *cli.Call, epicID string, issue int, record jsontext.Value) error
	// LinkEpic is join.link_epic: an epic here linked to its issue.
	LinkEpic func(c *cli.Call, epicID string, issue int) error
	// RenumberEpic is studio.renumber("epic"): this person's epic given the next free number.
	RenumberEpic func(c *cli.Call, epicID string) (string, error)
	// TakeSlice is studio.take_slice with shipped_ok and ours_only: one slice issue opened here as `slice take` opens it.
	TakeSlice func(c *cli.Call, issue int, read GitHubRead) (Taken, error)
	// SetAside is join.set_aside (keep the copy here, take it off) and Restore puts it back if taking fails.
	SetAside func(c *cli.Call, sliceID string) (kept *KeptSlice, err error)
	Restore  func(c *cli.Call, kept *KeptSlice) error
	// UnchangedHere is join.unchanged_here: this workspace holds exactly the version it last agreed on with GitHub.
	UnchangedHere func(c *cli.Call, sliceID string) bool
	// ChangedOnGitHub is handoff.github_sig against the slice's base: GitHub's copy changed since the base.
	ChangedOnGitHub func(c *cli.Call, sliceID string, issue SliceIssue) bool
	// WaitingForMocks is join.waiting_for_mocks with `slice take` bringing them: the design mocks this copy lacks
	// brought in from the main branch; the sentence, or "".
	WaitingForMocks func(c *cli.Call, sliceID string, issue SliceIssue, read GitHubRead) string
	// LinkedIdeas is join.linked_ideas: (idea ID, issue) of every idea here saved as an issue.
	LinkedIdeas func(c *cli.Call) map[string]int
	// Session is the session record's fields join keeps for status (session.json): joined_note, github_ideas,
	// github_not_taken, github_waiting, github_kept_changed, github_undecided and join_said. Read returns them;
	// Write replaces those given.
	SessionRead  func(c *cli.Call) JoinSession
	SessionWrite func(c *cli.Call, s JoinSession) error
	// SliceState is join.dependency_view: the state label GitHub held at the last refresh and whether it is approved here.
	SliceState func(c *cli.Call, sliceID string) (label string, approvedHere bool)
	// Refresh is studio.refreshed after a join that took everything: the rest of a refresh (what changed on GitHub
	// for what is here, the principles and needs someone else published, the builders' progress, the requests), and
	// the join's own answer with what the refresh took (its project_words said again, taken.principles and
	// taken.needs). The joined_note's text is written by it once everything has come.
	Refresh func(c *cli.Call, read GitHubRead, joined *Joined) (*Joined, error)
}

// ReplacedProject is what take_over_project did.
type ReplacedProject struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Issue int    `json:"issue"`
	Kept  string `json:"kept"`
	Words string `json:"words"`
}

// Taken is what `slice take` opened.
type Taken struct {
	SliceID      string   `json:"slice_id"`
	Title        string   `json:"title"`
	EpicID       string   `json:"epic_id"`
	StateLabel   string   `json:"state_label"`
	ApprovedHere bool     `json:"approved_here"`
	ApprovedBy   *string  `json:"approved_by"`
	NotApproved  any      `json:"not_approved"`
	Warned       []string `json:"warned"`
	OpenedFirst  []string `json:"opened_first"`
	MocksBrought bool     `json:"mocks_brought"`
	Note         string   `json:"note"`
}

// KeptSlice is a copy set aside before a newer version replaced it.
type KeptSlice struct {
	Files map[string][]byte
	Where string
}

// JoinSession is what join keeps in the session for status to show.
type JoinSession struct {
	JoinedNote  *JoinedNote      `json:"joined_note"`
	Ideas       []IdeaItem       `json:"github_ideas"`
	NotTaken    []NotIncluded    `json:"github_not_taken"`
	Waiting     []string         `json:"github_waiting"`
	KeptChanged []map[string]any `json:"github_kept_changed"`
	Undecided   []map[string]any `json:"github_undecided"`
	Said        []string         `json:"join_said"`
}

// JoinedNote is the one note status carries about a project that came from GitHub.
type JoinedNote struct {
	At    string  `json:"at"`
	Issue int     `json:"issue"`
	URL   *string `json:"url"`
	Text  *string `json:"text"`
}
