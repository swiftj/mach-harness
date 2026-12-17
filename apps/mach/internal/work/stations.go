package work

import (
	"encoding/json/v2"

	"mach/internal/store"
)

// The fields of cell.json the other stations own. Each is written by its station alone (named on the field); this
// package names them so every station reads and writes them typed, and keeps them on the Cell. Their types live here
// because every station imports this package and this package can import none of them; a station refers to its own
// with a type alias (merge.Merged = work.MergedRecord).
type StationFields struct {
	// Review is the review's outcome: "APPROVED", "AWAITING_HUMAN", "REJECTED", "ESCALATE", "NOTES_TO_FIX" (0.54.0: the
	// panel approved, and its notes go back to the builder once), or "VOID" once the merge voided an approval. Written by
	// review and merge.
	Review string `json:"review,omitzero"`
	// NotesPass is this review life's notes pass (0.54.0): the panel approved a round holding notes at the level
	// review.fix_notes asks to have fixed, or a person asked for them to be fixed, and the ticket went back to the builder
	// once, using no judging round. NotesPassesBefore keeps the passes of earlier lives: a person's send-back and a
	// re-plan each start a fresh life of review, in which one more pass may be made. Written by review.
	NotesPass         *NotesPass  `json:"notes_pass,omitzero"`
	NotesPassesBefore []NotesPass `json:"notes_passes_before,omitzero"`
	// HumanReviewRequired: a person must approve before merge (the audit's Silver tier, a hardening ticket on a Bronze
	// repository, or High risk). Written by the build's start.
	HumanReviewRequired *bool `json:"human_review_required,omitzero"`
	// Verification is verify's verdict ("PASS", "FAIL_WITH_EVIDENCE", "NEEDS_PERSON", ...), set to null (Cleared) once a
	// later change means the ticket is verified again. Written by verify, merge and the intent station's ADR acceptance.
	Verification Verification `json:"verification,omitzero"`
	// ProvenAfterRelease is a person's word, per check ID, that an unproven check is proven after release. Verify's.
	ProvenAfterRelease map[string]AfterReleaseMark `json:"proven_after_release,omitzero"`

	// Merge's records.
	Revalidated         *Revalidated     `json:"revalidated,omitzero"`
	ChangeRecord        *ChangeRecord    `json:"change_record,omitzero"`
	Merged              *MergedRecord    `json:"merged,omitzero"`
	MergeRetry          *MergeRetry      `json:"merge_retry,omitzero"`
	LandedFirst         *LandedFirst     `json:"landed_first,omitzero"`
	PullRequest         string           `json:"pull_request,omitzero"` // the pull request's address
	PullRequestFindings *PostedFindings  `json:"pull_request_findings,omitzero"`
	Renumbered          *Renumbered      `json:"renumbered,omitzero"`
	RenumberedOther     *RenumberedOther `json:"renumbered_other,omitzero"`
	// PullRequestReview is what people's reviews on the open pull request say, as the merge station last read them.
	// Merge writes and clears it; the Factory's line and a person's choices read it.
	PullRequestReview *PullRequestReview `json:"pull_request_review,omitzero"`
	// LandedBefore is each earlier landing of this ticket that a person sent back with a review from outside MACH,
	// oldest first. The review station writes it when it sends a landed ticket back; merge and cleanup read it.
	LandedBefore []Landing `json:"landed_before,omitzero"`

	// A conflict with main and its resolution. main_conflict is written by the build station (internal/station/build/
	// mainline) and by merge; main_resolution and main_resolved by the build station.
	MainConflict   *MainConflict   `json:"main_conflict,omitzero"`
	MainResolution *MainResolution `json:"main_resolution,omitzero"`
	MainResolved   *MainMerge      `json:"main_resolved,omitzero"`

	// CleanupRemoval: Git began removing the ticket's checkout and was refused part of the way. Cleanup's.
	CleanupRemoval *CleanupRemoval `json:"cleanup_removal,omitzero"`
}

// NotesPass is "notes_pass": one notes pass, from the approved round that held the notes to how the builder answered them.
type NotesPass struct {
	Round    int    `json:"round"`             // the judging round whose approval held the notes (build loop + 1)
	Label    string `json:"label"`             // that round's folder label: "2", or "2.1" for a repeat
	Notes    int    `json:"notes"`             // how many notes went to the builder
	Level    string `json:"level"`             // the level in force: "important" or "all"
	Held     string `json:"held"`              // the approval held back: "APPROVED" or "AWAITING_HUMAN"
	Head     string `json:"head"`              // the commit the panel approved
	Findings string `json:"findings"`          // the notes to fix, relative to the ticket's folder
	AskedBy  string `json:"asked_by,omitzero"` // the person who asked for it when the setting did not
	Landing  int    `json:"landing"`           // how many earlier landings the ticket had (landed_before) when it was made
	At       string `json:"at"`
	// Status is "to-fix" (waiting for the builder), "fixing" (the builder's revision is under way), "fixed" (the code
	// changed: verified and reviewed again), "answered" (every note answered with a reason and no code changed: the
	// earlier approval is in force again) or "skipped" (a person let the ticket go on without the pass).
	Status     string     `json:"status"`
	Changed    int        `json:"changed,omitzero"`              // notes the builder answered by changing the code
	Reasoned   int        `json:"answered_with_reason,omitzero"` // notes the builder answered with its reason for leaving them
	SkippedBy  string     `json:"skipped_by,omitzero"`
	ReviewedIn string     `json:"reviewed_in,omitzero"` // the label of the round that reviewed the fix
	Rest       store.Rest `json:"-"`
}

// The notes pass's statuses.
const (
	NotesToFix    = "to-fix"
	NotesFixing   = "fixing"
	NotesFixed    = "fixed"
	NotesAnswered = "answered"
	NotesSkipped  = "skipped"
)

// FreshReviewLife starts a fresh life of review (a person's send-back, a re-plan): this life's notes pass is kept with
// the earlier ones, and one more pass may be made.
func (c *Cell) FreshReviewLife() {
	if c.NotesPass != nil {
		c.NotesPassesBefore = append(c.NotesPassesBefore, *c.NotesPass)
		c.NotesPass = nil
	}
}

// Verification is cell.json's "verification", which 0.38.1 leaves out, sets to null, or sets to a verdict; read and
// written back it stays as it was.
type Verification struct {
	Value string // the verdict; "" when null or not there
	Null  bool   // the record holds null: the verdict was cleared
}

// VerifiedAs is a verdict; "" is no verdict at all.
func VerifiedAs(s string) Verification { return Verification{Value: s} }

// Cleared is the verdict a later change clears: written as null, as 0.38.1 writes it.
var Cleared = Verification{Null: true}

// IsZero reports whether the field is left out of the record.
func (v Verification) IsZero() bool { return v.Value == "" && !v.Null }

func (v Verification) MarshalJSON() ([]byte, error) {
	if v.Value == "" {
		return []byte("null"), nil
	}
	return json.Marshal(v.Value)
}

func (v *Verification) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*v = Cleared
		return nil
	}
	*v = Verification{}
	return json.Unmarshal(data, &v.Value)
}

// AfterReleaseMark is one check a person let through as proven after release.
type AfterReleaseMark struct {
	By     string     `json:"by"`
	Reason string     `json:"reason"`
	Via    string     `json:"via"`
	At     string     `json:"at"`
	Head   string     `json:"head"`
	Rest   store.Rest `json:"-"`
}

// Revalidated is "revalidated": the branch brought up to date with main and tested again.
type Revalidated struct {
	Head           string     `json:"head"`
	Onto           string     `json:"onto"`
	At             string     `json:"at"`
	Tests          string     `json:"tests"`
	SuspectedFlaky *Flaky     `json:"suspected_flaky,omitzero"`
	Rest           store.Rest `json:"-"`
}

// Flaky is tests that failed once with main merged in, outside the ticket's files, and passed on a second run.
type Flaky struct {
	Tests                []string   `json:"tests"`
	FirstExitCode        int        `json:"first_exit_code"`
	At                   string     `json:"at"`
	Said                 string     `json:"said"`
	AlsoSuspectedByBuild []string   `json:"also_suspected_by_build,omitzero"`
	Rest                 store.Rest `json:"-"`
}

// ChangeRecord is "change_record": where the ticket's change record is and the commit that added it.
type ChangeRecord struct {
	Version int        `json:"version,omitzero"`
	Path    string     `json:"path"`
	SHA256  string     `json:"sha256"`
	Parent  string     `json:"parent"`
	At      string     `json:"at,omitzero"`
	Commit  *string    `json:"commit"` // null when the same text was already on the branch
	Rest    store.Rest `json:"-"`
}

// MergedRecord is "merged": how the ticket landed.
type MergedRecord struct {
	Commit        *string    `json:"commit"`
	At            string     `json:"at"`
	Method        string     `json:"method"`
	LandedCommit  string     `json:"landed_commit"`
	AlreadyOnMain string     `json:"already_on_main,omitzero"`
	ByPerson      bool       `json:"by_person,omitzero"`
	DespiteReview []string   `json:"despite_review,omitzero"` // who had asked for changes when a person merged anyway
	Rest          store.Rest `json:"-"`
}

// PullRequestReview is "pull_request_review": people asked for changes on the pull request, so nothing was merged.
type PullRequestReview struct {
	PullRequest string     `json:"pull_request"`
	Decision    string     `json:"decision"` // "CHANGES_REQUESTED"
	By          []string   `json:"by"`       // who asked for changes
	Head        string     `json:"head"`     // the commit they reviewed against, as the branch stood
	At          string     `json:"at"`
	Rest        store.Rest `json:"-"`
}

// Landing is one entry of "landed_before": how the ticket had landed when a person sent it back, and who did. The
// fix that follows is reviewed as the difference from Head, lands a second time, and gets a change record of its own.
type Landing struct {
	Merged       *MergedRecord `json:"merged,omitzero"`        // how it had landed
	PullRequest  string        `json:"pull_request,omitzero"`  // the pull request of that landing
	ChangeRecord *ChangeRecord `json:"change_record,omitzero"` // the record that landed; never edited afterwards
	Head         string        `json:"head"`                   // the branch's commit that landed
	SentBackBy   string        `json:"sent_back_by"`
	SentBackAt   string        `json:"sent_back_at"`
	ReviewFrom   string        `json:"review_from,omitzero"` // the pull request whose review became the findings, if one did
	Findings     string        `json:"findings,omitzero"`    // the person's findings the fix answers, relative to the ticket's folder
	Rest         store.Rest    `json:"-"`
}

// MergeRetry is "merge_retry": the merge stopped for a person after tests outside the ticket failed twice.
type MergeRetry struct {
	Head         string     `json:"head"`
	BranchCommit string     `json:"branch_commit"`
	Approved     string     `json:"approved"`
	Onto         string     `json:"onto"`
	Tests        []string   `json:"tests"`
	Command      string     `json:"command"`
	ExitCode     int        `json:"exit_code"`
	At           string     `json:"at"`
	OutputTail   string     `json:"output_tail"`
	Stops        int        `json:"stops"`
	Findings     string     `json:"findings"`
	Rest         store.Rest `json:"-"`
}

// LandedFirst is "landed_first": another copy of this slice landed on main first.
type LandedFirst struct {
	SliceID   string     `json:"slice_id"`
	Commit    *string    `json:"commit"`
	Ref       string     `json:"ref"`
	Rechecked string     `json:"rechecked,omitzero"`
	Rest      store.Rest `json:"-"`
}

// PostedFindings is "pull_request_findings": what was posted on the pull request, once.
type PostedFindings struct {
	PullRequest  string     `json:"pull_request"`
	Round        int        `json:"round"`
	Head         string     `json:"head"`
	At           string     `json:"at"`
	How          string     `json:"how"` // "review", "comment", "nothing to post" or "failed"
	Attempts     int        `json:"attempts"`
	Inline       *int       `json:"inline,omitzero"`
	Summary      *int       `json:"summary,omitzero"`
	NotShown     *int       `json:"not_shown,omitzero"`
	ReviewFailed string     `json:"review_failed,omitzero"`
	Reason       string     `json:"reason,omitzero"`
	Rest         store.Rest `json:"-"`
}

// Renumbered is "renumbered": this ticket's slice was given a new number because another spec took its number first.
type Renumbered struct {
	From    string     `json:"from"`
	To      string     `json:"to"`
	Because string     `json:"because"`
	Commit  string     `json:"commit"`
	At      string     `json:"at"`
	Rest    store.Rest `json:"-"`
}

// RenumberedOther is "renumbered_other": another slice's spec under this ticket's number was renamed as it landed.
type RenumberedOther struct {
	SliceID string     `json:"slice_id"`
	Spec    string     `json:"spec"`
	To      string     `json:"to"`
	As      string     `json:"as"`
	Commit  string     `json:"commit"`
	At      string     `json:"at"`
	Rest    store.Rest `json:"-"`
}

// MainConflict is "main_conflict": a conflict with main found by one of its sources, which the builder resolves with
// resolve-main (or a person, on the ticket's branch). Every source writes this one shape.
type MainConflict struct {
	During     string `json:"during"` // "start", "revise", "between tasks", "renumber", "meeting", "revalidate"
	Main       string `json:"main"`
	MainCommit string `json:"main_commit"` // the project's own folder's HEAD when it was found
	// MergeWith is the commit to merge when it is not MainCommit (the remote's, or the commit another copy landed as),
	// and Source the remote-tracking name it came from.
	MergeWith    string             `json:"merge_with,omitzero"`
	Source       string             `json:"source,omitzero"`
	BranchCommit string             `json:"branch_commit"`
	Behind       *int               `json:"behind"`
	Files        []string           `json:"files"`
	Folder       string             `json:"folder"`
	Findings     *string            `json:"findings"`
	Loop         *int               `json:"loop,omitzero"`
	At           string             `json:"at"`
	Resolving    *ConflictResolving `json:"resolving,omitzero"`
	// BuilderStopped is the builder's word that it cannot be resolved without changing what the spec asks; AskedAgain a
	// person's word to let it try again.
	BuilderStopped *ConflictStopped `json:"builder_stopped,omitzero"`
	AskedAgain     *ConflictAsked   `json:"asked_again,omitzero"`
	Rest           store.Rest       `json:"-"`
}

// ConflictResolving is the builder's resolution under way.
type ConflictResolving struct {
	By           string     `json:"by"`
	StartedAt    string     `json:"started_at"`
	MainCommit   string     `json:"main_commit"`
	BranchCommit string     `json:"branch_commit"`
	Files        []string   `json:"files"`
	Rest         store.Rest `json:"-"`
}

// ConflictStopped is why the builder said it cannot resolve the conflict.
type ConflictStopped struct {
	Reason string     `json:"reason"`
	At     string     `json:"at"`
	Rest   store.Rest `json:"-"`
}

// ConflictAsked is a person letting the builder try again.
type ConflictAsked struct {
	By       string     `json:"by"`
	Via      *string    `json:"via"`
	At       string     `json:"at"`
	After    string     `json:"after,omitzero"`    // the builder's earlier reason
	Guidance string     `json:"guidance,omitzero"` // the file in the ticket's folder holding the person's words
	Rest     store.Rest `json:"-"`
}

// MainResolution is "main_resolution": the last conflict with main resolved, for the routing sheet and the Factory
// Floor.
type MainResolution struct {
	When         string      `json:"when"`
	By           string      `json:"by"`
	Name         string      `json:"name,omitzero"`
	Main         string      `json:"main"`
	MainCommit   *string     `json:"main_commit"`
	BranchCommit *string     `json:"branch_commit"`
	MergeCommit  string      `json:"merge_commit"`
	Files        []string    `json:"files"`
	ExtraFiles   []string    `json:"extra_files,omitzero"`
	TestsAfter   *TestsAfter `json:"tests_after,omitzero"`
	At           string      `json:"at"`
	Rest         store.Rest  `json:"-"`
}

// TestsAfter is the test run on a merge of main: by resolve-main --done, and by a revision after its merge.
type TestsAfter struct {
	Passed   bool       `json:"passed"`
	ExitCode int        `json:"exit_code"`
	Seconds  float64    `json:"seconds"`
	Command  string     `json:"command"`
	Rest     store.Rest `json:"-"`
}

// MainMerge is one merge of main into a ticket's branch: an entry of build.json's main_merges, and cell.json's
// "main_resolved" (a resolution the start or revision that found the conflict takes as its own). The build station's
// core.MainMerge is this type.
type MainMerge struct {
	When         string  `json:"when"` // "start", "revise", "between tasks", "update"
	Loop         int     `json:"loop"`
	By           string  `json:"by,omitzero"` // "build station", "builder", "person"
	Main         string  `json:"main,omitzero"`
	MainCommit   *string `json:"main_commit"`
	BranchCommit *string `json:"branch_commit"` // null in a person's record
	MergeCommit  string  `json:"merge_commit,omitzero"`
	Behind       *int    `json:"behind,omitzero"`
	At           string  `json:"at,omitzero"`
	Source       string  `json:"source,omitzero"` // the remote-tracking branch when its commit was the one brought in
	LocalMain    string  `json:"local_main,omitzero"`
	LocalBehind  *int    `json:"local_behind,omitzero"`
	Note         string  `json:"note,omitzero"`
	// Findings are, in main_resolved only, the findings of the revision that met the conflict, carried to the
	// revision that takes the merge as its own. 0.38.1 wrote null when there were none; that is not written back.
	Findings *string    `json:"findings,omitzero"`
	Rest     store.Rest `json:"-"`
}

// CleanupRemoval is "cleanup_removal": Git began removing the checkout and was refused part of the way.
type CleanupRemoval struct {
	At           string     `json:"at"`
	GitSaid      string     `json:"git_said"`
	SandboxNames []string   `json:"sandbox_names"`
	Rest         store.Rest `json:"-"`
}
