package qualify

import (
	"mach/internal/store"
)

// The records of one release, .factory/release/<release-id>/: readiness.json (the decision, the same bytes for the same
// inputs), run.json (when and how long), exceptions.jsonl (a person's exceptions, one per line) and logs/*.log. Field
// names and values are 0.38.1's (qualify.py); readiness.json's key order is this program's, which changes no meaning.

// Schema and SchemaVersion name readiness.json's shape. 3: each slice read from its committed change record.
const (
	Schema        = "mach.release-readiness"
	SchemaVersion = 3
)

// The outcomes of a qualification.
const (
	Qualified               = "qualified"
	QualifiedWithExceptions = "qualified_with_exceptions"
	Blocked                 = "blocked"
	Incomplete              = "incomplete"
)

// Readiness is readiness.json.
type Readiness struct {
	Schema               string             `json:"schema"`
	SchemaVersion        int                `json:"schema_version"`
	Release              ReleaseRef         `json:"release"`
	Scope                ScopeRecord        `json:"scope"`
	Slices               []*SliceRow        `json:"slices"`
	AcceptanceScenarios  []ScenarioRow      `json:"acceptance_scenarios"`
	Commands             map[string]Command `json:"commands"`
	Security             Security           `json:"security"`
	UnresolvedBlockers   []string           `json:"unresolved_blockers"`
	Incomplete           []string           `json:"incomplete"`
	NotAssessed          []string           `json:"not_assessed"`
	OutcomeSummary       string             `json:"outcome_summary"`
	Checks               []*Check           `json:"checks"`
	Exceptions           []Exception        `json:"exceptions"`
	ExceptionsNotApplied []Exception        `json:"exceptions_not_applied"`
	HumanApprovals       []Approval         `json:"human_approvals"`
	ProductAcceptance    Acceptance         `json:"product_acceptance"`
	Outcome              string             `json:"outcome"`
	Rest                 store.Rest         `json:"-"`
}

// ReleaseRef is the release and its one commit.
type ReleaseRef struct {
	ReleaseID         string     `json:"release_id"`
	Commit            string     `json:"commit"`
	IntegrationBranch string     `json:"integration_branch"`
	Rest              store.Rest `json:"-"`
}

// ScopeRecord is what the release holds.
type ScopeRecord struct {
	Epic             *EpicScope `json:"epic"`
	Slices           []string   `json:"slices"`
	IssuesNotTakenIn []int64    `json:"issues_not_taken_in"`
	Rest             store.Rest `json:"-"`
}

// EpicScope is the epic a release qualifies.
type EpicScope struct {
	EpicID string     `json:"epic_id"`
	Issue  *int64     `json:"issue"`
	Rest   store.Rest `json:"-"`
}

// SliceRow is one slice of the release, as read from its change record.
type SliceRow struct {
	SliceID      string         `json:"slice_id"`
	Issue        *int64         `json:"issue"`
	EpicID       *string        `json:"epic_id"`
	Revision     *int64         `json:"revision"`
	SpecPath     *string        `json:"spec_path"`
	SpecSHA256   *string        `json:"spec_sha256"`
	TicketID     *string        `json:"ticket_id"`
	Dependencies []string       `json:"dependencies"`
	ChangeRecord *RecordRef     `json:"change_record"`
	Integration  IntegrationRow `json:"integration"`
	Verification Verification   `json:"verification"`
	Review       ReviewRow      `json:"review"`
	Contracts    []ContractRow  `json:"contracts"`
	Rest         store.Rest     `json:"-"`
}

// RecordRef names a change record: its path, its SHA-256 and the commit that added it.
type RecordRef struct {
	Path   string     `json:"path"`
	SHA256 string     `json:"sha256"`
	Commit *string    `json:"commit"`
	Rest   store.Rest `json:"-"`
}

// IntegrationRow is how a slice is on the integration branch. (Integration is the branch itself, a need's answer.)
type IntegrationRow struct {
	Status        string     `json:"status"` // "integrated" or "not integrated"
	Commit        *string    `json:"commit"`
	EstablishedBy *string    `json:"established_by"`
	RecordedIn    *string    `json:"recorded_in"`
	Rest          store.Rest `json:"-"`
}

// Verification is the verdict the change record holds.
type Verification struct {
	Verdict *string    `json:"verdict"`
	Head    *string    `json:"head"`
	Source  *string    `json:"source"`
	Rest    store.Rest `json:"-"`
}

// ReviewRow is the review decision the change record holds.
type ReviewRow struct {
	Decision              *string    `json:"decision"`
	Risk                  *string    `json:"risk"`
	Round                 *int64     `json:"round"`
	ApprovedCommit        *string    `json:"approved_commit"`
	HumanApprovalRequired *bool      `json:"human_approval_required"`
	Source                *string    `json:"source"`
	Rest                  store.Rest `json:"-"`
}

// ContractRow is one contract a slice's plan named, as it stands at the release.
type ContractRow struct {
	Path            string     `json:"path"`
	SHA256AtRelease *string    `json:"sha256_at_release"`
	SHA256Approved  *string    `json:"sha256_approved"`
	SupersededBy    *string    `json:"superseded_by"`
	Rest            store.Rest `json:"-"`
}

// ScenarioRow is one acceptance scenario of a slice.
type ScenarioRow struct {
	SliceID    string         `json:"slice_id"`
	ScenarioID string         `json:"scenario_id"`
	Status     string         `json:"status"`
	Evidence   []EvidenceFile `json:"evidence"`
	Rest       store.Rest     `json:"-"`
}

// EvidenceFile is an evidence file the change record names, with its recorded SHA-256.
type EvidenceFile struct {
	File   string     `json:"file"`
	SHA256 *string    `json:"sha256"`
	Rest   store.Rest `json:"-"`
}

// Command is how one of the project's commands ran at the release commit.
type Command struct {
	Command  *string    `json:"command"`
	Source   *string    `json:"source"`
	Status   string     `json:"status"` // pass, fail, not_run, not_configured
	ExitCode *int       `json:"exit_code"`
	Rest     store.Rest `json:"-"`
}

// Security is the security part of the decision.
type Security struct {
	OpenReviewBlockers    []OpenBlocker `json:"open_review_blockers"`
	ScannerReports        []ScanReport  `json:"scanner_reports"`
	ScannerReportsIgnored []string      `json:"scanner_reports_ignored"`
	Rest                  store.Rest    `json:"-"`
}

// OpenBlocker is a blocker review outvoted that still stands, with a person's exception from review when one was given.
type OpenBlocker struct {
	Check            string     `json:"check"`
	SliceID          string     `json:"slice_id"`
	TicketID         *string    `json:"ticket_id"`
	Security         bool       `json:"security"`
	Round            *int64     `json:"round"`
	Reviewer         *string    `json:"reviewer"`
	Rule             *string    `json:"rule"`
	Title            *string    `json:"title"`
	File             *string    `json:"file"`
	Class            *string    `json:"class,omitzero"`
	Excepted         *Excepted  `json:"excepted,omitzero"`
	ExceptionExpired *Excepted  `json:"exception_expired,omitzero"`
	Rest             store.Rest `json:"-"`
}

// Excepted is a person's exception: from review (Source "review", with the finding and its expiry), or for this
// release (by, reason, when and the commit).
type Excepted struct {
	Source     string     `json:"source,omitzero"`
	Finding    string     `json:"finding,omitzero"`
	By         *string    `json:"by"`
	Reason     *string    `json:"reason"`
	RecordedAt *string    `json:"recorded_at"`
	Commit     *string    `json:"commit"`
	Expires    *string    `json:"expires,omitzero"`
	Rest       store.Rest `json:"-"`
}

// ScanReport is a scanner report left under .factory/release/scans/ for this commit.
type ScanReport struct {
	File      string        `json:"file"`
	SHA256    string        `json:"sha256"`
	Tool      string        `json:"tool"`
	NotRun    *string       `json:"not_run"`
	Version   *string       `json:"version"`
	ScannedAt *string       `json:"scanned_at"`
	ExitCode  *int64        `json:"exit_code"`
	Scanned   *int64        `json:"scanned"`
	Findings  []ScanFinding `json:"findings"`
	Rest      store.Rest    `json:"-"`
}

// ScanFinding is one finding of a scanner report.
type ScanFinding struct {
	ID       string     `json:"id"`
	Severity string     `json:"severity"`
	Title    string     `json:"title"`
	Rest     store.Rest `json:"-"`
}

// Check is one check of the evaluation.
type Check struct {
	ID        string     `json:"id"`
	Kind      string     `json:"kind"`
	Status    string     `json:"status"` // pass, fail, missing, not_run, not_configured
	Required  bool       `json:"required"`
	Detail    string     `json:"detail"`
	Reason    string     `json:"reason,omitzero"`
	Exception *Excepted  `json:"exception,omitzero"`
	Rest      store.Rest `json:"-"`
}

// Exception is one line of exceptions.jsonl: a person's exception for one check at one commit.
type Exception struct {
	ReleaseID         string     `json:"release_id"`
	Check             string     `json:"check"`
	Commit            string     `json:"commit"`
	By                string     `json:"by"`
	Reason            string     `json:"reason"`
	RecordedAt        string     `json:"recorded_at"`
	RecordedBy        string     `json:"recorded_by"`
	NotAppliedBecause string     `json:"not_applied_because,omitzero"`
	Rest              store.Rest `json:"-"`
}

// Approval is a person's approval the release rests on.
type Approval struct {
	Kind    string     `json:"kind"`
	Subject string     `json:"subject"`
	By      *string    `json:"by"`
	At      *string    `json:"at"`
	Source  *string    `json:"source"`
	Rest    store.Rest `json:"-"`
}

// Acceptance is product's decision on the release, as read from the epic's issue.
type Acceptance struct {
	Decision        string     `json:"decision"` // accepted, rejected, not_recorded
	Reason          string     `json:"reason,omitzero"`
	By              *string    `json:"by,omitzero"`
	At              *string    `json:"at,omitzero"`
	ReadinessSHA256 *string    `json:"readiness_sha256,omitzero"`
	Source          string     `json:"source,omitzero"`
	Epic            *EpicScope `json:"epic"`
	Ignored         []Ignored  `json:"ignored,omitzero"`
	Rest            store.Rest `json:"-"`
}

// Ignored is an acceptance comment that does not count, and why.
type Ignored struct {
	By   string     `json:"by"`
	Why  string     `json:"why"`
	Rest store.Rest `json:"-"`
}

// Run is run.json: when the evaluation ran, what it took, and where its evidence was checked. Outside the decision.
type Run struct {
	ReleaseID       string              `json:"release_id"`
	Commit          string              `json:"commit"`
	EvaluatedAt     string              `json:"evaluated_at"`
	ReadinessSHA256 string              `json:"readiness_sha256"`
	Seconds         map[string]*float64 `json:"seconds"`
	EvidenceFiles   EvidenceCount       `json:"evidence_files"`
	Logs            []string            `json:"logs"`
	Rest            store.Rest          `json:"-"`
}

// EvidenceCount is where each evidence file a scenario names was checked.
type EvidenceCount struct {
	CheckedHere      int        `json:"checked_in_this_machines_archive"`
	HeldElsewhere    int        `json:"held_on_another_machine"`
	BuiltHereNotKept int        `json:"built_here_not_kept"`
	Rest             store.Rest `json:"-"`
}
