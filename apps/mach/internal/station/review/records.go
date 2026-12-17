package review

import (
	"encoding/json/jsontext"

	"mach/internal/adr"
	"mach/internal/store"
	"mach/internal/work"
)

// The records this package writes, with 0.38.1's file and field names. Where a record copies a block another station
// wrote (the verify station's summary, the observe station's eval comparison), the copied values are kept as
// jsontext.Value: their shape is that station's, and review only passes them on to the reviewers.

// Seat is one seat of a panel.
type Seat struct {
	Role  string `json:"role"`
	Focus string `json:"focus"`
	Model string `json:"model"`
	// The project's own seat (0.52.0): the skill its reviewer loads, and whether it is advisory (its vote never
	// changes the outcome) or counting (a voting member).
	Skill    string     `json:"skill,omitzero"`
	Extra    bool       `json:"extra,omitzero"`
	Advisory bool       `json:"advisory,omitzero"`
	Rest     store.Rest `json:"-"`
}

// Counting reports whether the seat's vote counts: MACH's own seats and a project's counting seat.
func (s Seat) Counting() bool { return !s.Advisory }

// Packet is a round's packet.json: everything the panel reads, by path, and the rules it is held to.
type Packet struct {
	TicketID              string          `json:"ticket_id"`
	SliceID               *string         `json:"slice_id"`
	Round                 int             `json:"round"`
	MaxRounds             int             `json:"max_rounds"`
	RoundsBase            int             `json:"rounds_base"`
	Risk                  string          `json:"risk"`
	ApprovalsNeeded       int             `json:"approvals_needed"`
	HumanApprovalRequired bool            `json:"human_approval_required"`
	HumanApprovalReasons  []string        `json:"human_approval_reasons"`
	Head                  string          `json:"head"`
	Baseline              *string         `json:"baseline"`
	Branch                *string         `json:"branch"`
	StartedAt             string          `json:"started_at"`
	RepeatOf              *string         `json:"repeat_of"`
	Panel                 []Seat          `json:"panel"`
	Delta                 *Delta          `json:"delta"`
	Recheck               *Recheck        `json:"recheck_after_landing,omitzero"`
	FollowOn              *FollowOn       `json:"follow_on,omitzero"`
	RiskFloor             *work.RiskFloor `json:"risk_floor,omitzero"`
	Paths                 PacketPaths     `json:"paths"`
	DiffStat              string          `json:"diff_stat"`
	FilesChanged          []string        `json:"files_changed"`
	Tuning                bool            `json:"tuning"`
	Evals                 jsontext.Value  `json:"evals,omitzero"` // the observe station's comparison, as it gives it
	ADRs                  *PacketADRs     `json:"adrs,omitzero"`
	Principles            *Principles     `json:"principles,omitzero"`
	Policies              *PacketPolicies `json:"policies,omitzero"`
	Amendments            *Amendments     `json:"amendments,omitzero"`
	NitCap                int             `json:"nit_cap"`
	Neighbours            *Neighbours     `json:"neighbours,omitzero"`
	EvidenceMode          *EvidenceMode   `json:"evidence_mode,omitzero"`
	Proof                 *Proof          `json:"proof,omitzero"`
	OwedAfterRelease      *AfterRelease   `json:"owed_after_release,omitzero"`
	SecurityScan          *ScanFound      `json:"security_scan,omitzero"`
	Size                  *PacketSize     `json:"size,omitzero"`  // the change by kind of file (0.52.0); see size.go
	Large                 bool            `json:"large,omitzero"` // true when the product code is past review.large_change_lines
	// ExtraSeatsSaid is one sentence for each of the project's own seats that is not seated, with what to do (0.52.0).
	ExtraSeatsSaid []string `json:"extra_seats_said,omitzero"`
	// NotesPass is, for a round that reviews a notes pass's fix (0.54.0), the earlier notes and the builder's answers.
	NotesPass *PacketNotes `json:"notes_pass,omitzero"`
	Rest      store.Rest   `json:"-"`
}

// Seats are the roles on the packet's panel, in its order.
func (p *Packet) Seats() []string {
	var roles []string
	for _, s := range p.Panel {
		roles = append(roles, s.Role)
	}
	return roles
}

// Seat is the panel's seat with this role, nil when there is none.
func (p *Packet) Seat(role string) *Seat {
	for i := range p.Panel {
		if p.Panel[i].Role == role {
			return &p.Panel[i]
		}
	}
	return nil
}

// Delta is a later round's view of the fix: what changed since the round before.
type Delta struct {
	SinceCommit         string     `json:"since_commit"`
	Diff                string     `json:"diff"`
	FilesChanged        []string   `json:"files_changed"`
	EarlierBlockerFiles []string   `json:"earlier_blocker_files"`
	MainMergedAfter     string     `json:"main_merged_after,omitzero"`
	Rest                store.Rest `json:"-"`
}

// FollowOn is a review of the fix a person asked for after the ticket landed (0.51.0): the diff is only the fix, the
// difference from the commit that landed.
type FollowOn struct {
	Landing      int        `json:"landing"` // which earlier landing the fix follows: 1 for the first
	SentBackBy   string     `json:"sent_back_by"`
	SentBackAt   string     `json:"sent_back_at"`
	Findings     *string    `json:"findings"`      // the person's findings the fix answers
	ChangeRecord *string    `json:"change_record"` // the earlier landing's change record, in the ticket's working copy
	SinceCommit  string     `json:"since_commit"`  // where the diff starts: what landed, or main merged on top of it
	Landed       string     `json:"landed"`        // the branch's commit that landed
	PullRequest  string     `json:"pull_request,omitzero"`
	ReviewFrom   string     `json:"review_from,omitzero"`
	Rest         store.Rest `json:"-"`
}

// Recheck says why the panel looks again after the merge station found that what landed on main touches the same
// ground (M13).
type Recheck struct {
	Why          string     `json:"why"`
	Details      *string    `json:"details"`
	LandedFiles  []string   `json:"landed_files"`
	LandedSlices []string   `json:"landed_slices"`
	Note         string     `json:"note"`
	Rest         store.Rest `json:"-"`
}

// PacketPaths are the absolute paths of what the panel reads.
type PacketPaths struct {
	Workdir         string     `json:"workdir"`
	Diff            string     `json:"diff"`
	ReviewRules     *string    `json:"review_rules"`
	Intent          string     `json:"intent"`
	Spec            string     `json:"spec"`
	Plan            string     `json:"plan"`
	BuildReport     string     `json:"build_report"`
	EvidenceSummary string     `json:"evidence_summary"`
	EvidenceDir     string     `json:"evidence_dir"`
	ReviewDir       string     `json:"review_dir"`
	EarlierFindings []string   `json:"earlier_findings"`
	Rest            store.Rest `json:"-"`
}

// PacketADRs are the architecture decisions the change is held to.
type PacketADRs struct {
	Apply            []ADRInForce   `json:"apply"`
	InForce          []ADRInForce   `json:"in_force"`
	Exceptions       []ADRException `json:"exceptions"`
	Proposed         []ADRProposal  `json:"proposed"`
	ChangedSincePlan []adr.Drifted  `json:"changed_since_plan"`
	Note             string         `json:"note"`
	Rest             store.Rest     `json:"-"`
}

// ADRInForce is one decision the plan was made under, with the copy the ticket keeps ("read").
type ADRInForce struct {
	ID      string     `json:"id"`
	Title   *string    `json:"title"`
	Digest  *string    `json:"digest"`
	Origin  *string    `json:"origin"`
	File    *string    `json:"file"`
	Read    *string    `json:"read"`
	Because []string   `json:"because,omitzero"`
	Rest    store.Rest `json:"-"`
}

// ADRException is a person's exception to a decision, as the panel is shown it.
type ADRException struct {
	ADR    string `json:"adr"`
	By     string `json:"by"`
	Reason string `json:"reason"`
	At     string `json:"at"`
}

// ADRProposal is one of the ticket's own proposed decisions.
type ADRProposal struct {
	ID         string  `json:"id"`
	File       string  `json:"file"`
	Title      string  `json:"title"`
	AcceptedBy *string `json:"accepted_by"`
}

// Principles are the product principles the spec answers (M13), with those the slice predates (M21).
type Principles struct {
	Applies         []PrincipleApplies   `json:"applies"`
	DoesNotApply    []PrincipleNot       `json:"does_not_apply"`
	Exceptions      []PrincipleException `json:"exceptions"`
	Note            string               `json:"note"`
	NotAssessed     []string             `json:"not_assessed,omitzero"`
	NotAssessedNote string               `json:"not_assessed_note,omitzero"`
	Rest            store.Rest           `json:"-"`
}

// PrincipleApplies is a principle the spec says applies, and what upholds it.
type PrincipleApplies struct {
	ID        string         `json:"id"`
	Revision  jsontext.Value `json:"revision"`
	Statement jsontext.Value `json:"statement"`
	UpheldBy  jsontext.Value `json:"upheld_by"`
}

// PrincipleNot is a principle the spec says does not apply.
type PrincipleNot struct {
	ID        string         `json:"id"`
	Statement jsontext.Value `json:"statement"`
	Reason    jsontext.Value `json:"reason"`
}

// PrincipleException is the product manager's exception to a principle for this slice.
type PrincipleException struct {
	ID        string         `json:"id"`
	Statement jsontext.Value `json:"statement"`
	Reason    jsontext.Value `json:"reason"`
	DecidedBy string         `json:"decided_by"`
	Note      string         `json:"note"`
}

// PacketPolicies are the policy packs the spec answers (M14).
type PacketPolicies struct {
	Packs             []PacketPack   `json:"packs"`
	ChangedSinceReady []PolicyChange `json:"changed_since_ready"`
	Note              string         `json:"note"`
	Rest              store.Rest     `json:"-"`
}

// PolicyChange is a pack that changed after the spec answered it.
type PolicyChange struct {
	ID       string `json:"id"`
	Change   string `json:"change"`
	Answered string `json:"answered,omitzero"`
	Now      string `json:"now,omitzero"`
}

// PacketPack is one pack, the seats that check it and the owners' decisions.
type PacketPack struct {
	ID                   string           `json:"id"`
	SHA256               jsontext.Value   `json:"sha256"`
	Answer               jsontext.Value   `json:"answer"`
	Title                jsontext.Value   `json:"title"`
	Owner                jsontext.Value   `json:"owner"`
	Seats                []string         `json:"seats"`
	Read                 *string          `json:"read"`
	Statements           []string         `json:"statements"` // null when the kept text could not be read
	AcceptedByOwner      []OwnerAccepted  `json:"accepted_by_owner"`
	MetByChangingTheSpec []jsontext.Value `json:"met_by_changing_the_spec"`
}

// OwnerAccepted is a concern a pack's owner accepted for this slice, in their words.
type OwnerAccepted struct {
	StatementID jsontext.Value `json:"statement_id"`
	Statement   jsontext.Value `json:"statement"`
	Why         jsontext.Value `json:"why"`
	Owner       jsontext.Value `json:"owner"`
	By          jsontext.Value `json:"by"`
	On          jsontext.Value `json:"on"`
	Words       jsontext.Value `json:"words"`
	Note        string         `json:"note"`
}

// Amendments are a person's decisions that amended the spec (0.34.0).
type Amendments struct {
	Spec       string           `json:"spec"`
	Amendments []AmendmentShown `json:"amendments"`
	Note       string           `json:"note"`
	Rest       store.Rest       `json:"-"`
}

// AmendmentShown is one amendment as the panel reads it.
type AmendmentShown struct {
	N            int        `json:"n"`
	By           string     `json:"by"`
	DecidedAt    string     `json:"decided_at"`
	RecordedAt   string     `json:"recorded_at"`
	Words        string     `json:"words"`
	Summary      string     `json:"summary"`
	IDsRemoved   []string   `json:"ids_removed"`
	IDsAdded     []string   `json:"ids_added"`
	Moved        []MovedIDs `json:"moved"`
	EffectsAdded []string   `json:"effects_added"`
	Note         string     `json:"note"`
	Rest         store.Rest `json:"-"`
}

// MovedIDs are IDs an amendment moved to another slice.
type MovedIDs struct {
	IDs []string `json:"ids"`
	To  string   `json:"to"`
}

// Neighbours are the shipped scenarios of neighbouring slices the verifier proved again on this build (M15).
type Neighbours struct {
	ForSeat string           `json:"for_seat"`
	Commit  jsontext.Value   `json:"commit"`
	Branch  jsontext.Value   `json:"branch"`
	EpicID  jsontext.Value   `json:"epic_id"`
	Checks  []jsontext.Value `json:"checks"` // the verify station's own entries
	Note    string           `json:"note"`
}

// EvidenceMode says the change was verified without screenshots.
type EvidenceMode struct {
	Mode   string `json:"mode"`
	Reason string `json:"reason"`
	Why    string `json:"why"`
	Said   string `json:"said"`
	Note   string `json:"note"`
}

// Proof is how the verify station proved each check (0.29.0).
type Proof struct {
	Proof     string            `json:"proof"`   // "drive", "tests" or "both"
	Setting   string            `json:"setting"` // the setting in force: "drive" or "tests"
	Source    string            `json:"source"`
	Why       string            `json:"why"`
	Said      string            `json:"said,omitzero"`
	ByTests   []string          `json:"by_tests"`
	Driven    []string          `json:"driven"`
	NotDriven map[string]string `json:"not_driven"`
	Fallback  jsontext.Value    `json:"fallback,omitzero"`
	Unproven  jsontext.Value    `json:"unproven"`
	Tries     jsontext.Value    `json:"tries"`
	RunRecipe *RunRecipe        `json:"run_recipe"`
	KitAdded  []KitFile         `json:"kit_added"`
	TagsAdded []string          `json:"tags_added_by_build,omitzero"`
	TagsNote  string            `json:"tags_note,omitzero"`
	ForSeat   string            `json:"for_seat"`
	Note      string            `json:"note"`
}

// RunRecipe is the verify.run in force, as the verify station recorded it.
type RunRecipe struct {
	Recipe              jsontext.Value `json:"recipe"`
	SavedByThisTicket   jsontext.Value `json:"saved_by_this_ticket"`
	ChangedByThisTicket jsontext.Value `json:"changed_by_this_ticket"`
	Said                jsontext.Value `json:"said"`
}

// KitFile is a kit file the ticket added.
type KitFile struct {
	Name        jsontext.Value `json:"name"`
	SHA256      jsontext.Value `json:"sha256"`
	RenamedFrom jsontext.Value `json:"renamed_from"`
}

// AfterRelease are the checks verification deferred as owed after release.
type AfterRelease struct {
	Checks  []Deferred `json:"checks"`
	Said    []string   `json:"said"`
	ForSeat string     `json:"for_seat"`
	Note    string     `json:"note"`
}

// Deferred is one check owed after release, and who let it through.
type Deferred struct {
	Check   string `json:"check"`
	Route   string `json:"route"` // "person" or "setting"
	Reason  string `json:"reason"`
	By      string `json:"by,omitzero"`
	At      string `json:"at,omitzero"`
	Setting string `json:"setting,omitzero"`
}

// ScanFound is the packet's security_scan: what the shared scan found in the change, and who answers it.
type ScanFound struct {
	Enabled           bool         `json:"enabled"`
	Version           int          `json:"version,omitzero"`
	Flagged           bool         `json:"flagged"`
	Note              string       `json:"note,omitzero"`
	Secrets           []ScanSecret `json:"secrets"`
	SecretsTruncated  *bool        `json:"secrets_truncated,omitzero"`
	SecretsSkipped    *int         `json:"secrets_skipped,omitzero"`
	Dependencies      []ScanDep    `json:"dependencies"`
	DepsTruncated     *bool        `json:"dependencies_truncated,omitzero"`
	Manifests         []string     `json:"manifests,omitzero"`
	LockfileOnly      []string     `json:"lockfile_only"`
	VulnerabilityNote string       `json:"vulnerability_note,omitzero"`
	ScannerReports    []string     `json:"scanner_reports"`
	Answer            string       `json:"answer,omitzero"`
	PanelChange       []string     `json:"panel_change"`
	AnsweringSeat     string       `json:"answering_seat"`
	Rest              store.Rest   `json:"-"`
}

// Carried is an answer an earlier round gave, carried forward.
type Carried struct {
	Answer string     `json:"answer"`
	Reason string     `json:"reason"`
	Round  int        `json:"round"`
	Rest   store.Rest `json:"-"`
}

// ScanSecret is one secret candidate. It never holds the value.
type ScanSecret struct {
	File                string     `json:"file"`
	Line                int        `json:"line"`
	Kind                string     `json:"kind"`
	Preview             string     `json:"preview"`
	ID                  string     `json:"id"`
	Key                 string     `json:"key"`
	NeedsAnswer         bool       `json:"needs_answer"`
	OverriddenByBuilder string     `json:"overridden_by_builder,omitzero"`
	Carried             *Carried   `json:"carried,omitzero"`
	Rest                store.Rest `json:"-"`
}

// ScanDep is one dependency a manifest change adds or changes.
type ScanDep struct {
	Manifest    string     `json:"manifest"`
	Ecosystem   string     `json:"ecosystem"`
	Name        string     `json:"name"`
	Version     *string    `json:"version"`
	Change      string     `json:"change"`
	OldVersion  *string    `json:"old_version"`
	Dev         *bool      `json:"dev"`
	Scope       string     `json:"scope"`
	ID          string     `json:"id"`
	Key         string     `json:"key"`
	NeedsAnswer bool       `json:"needs_answer"`
	Carried     *Carried   `json:"carried,omitzero"`
	Rest        store.Rest `json:"-"`
}

// Finding is one finding as a vote stores it.
type Finding struct {
	Severity   string  `json:"severity"` // "blocker" or "note"
	Title      string  `json:"title"`
	Detail     string  `json:"detail"`
	File       *string `json:"file"`
	Line       *int    `json:"line"`
	Rule       *string `json:"rule"`
	Class      string  `json:"class,omitzero"`  // "security"
	Impact     string  `json:"impact,omitzero"` // critical, high, medium, low
	Weight     string  `json:"weight,omitzero"` // a note's: important or nit
	NewInDelta bool    `json:"new_in_delta,omitzero"`
	// Advisory: an advisory seat's finding (0.52.0). It is kept as written, shown marked advisory, and never changes the
	// outcome: its blocker counts as an important note.
	Advisory bool       `json:"advisory,omitzero"`
	Rest     store.Rest `json:"-"`
}

// Blocker reports whether the finding is a blocker that counts: an advisory seat's blocker is kept as written but
// counts as an important note.
func (f *Finding) Blocker() bool { return f.Severity == "blocker" && !f.Advisory }

// Nit reports whether the finding is a note weighted as a nit.
func (f *Finding) Nit() bool { return f.Severity == "note" && f.Weight == "nit" }

// Vetoes reports whether the finding is a security-class blocker of high or critical impact: never outvoted, never
// switched off, never confined to a later round's delta.
func (f *Finding) Vetoes() bool {
	return f.Blocker() && f.Class == "security" && (f.Impact == "critical" || f.Impact == "high")
}

// Vote is votes/<seat>.json.
type Vote struct {
	Reviewer    string       `json:"reviewer"`
	Vote        string       `json:"vote"` // "APPROVE" or "REJECT"
	Summary     string       `json:"summary"`
	Findings    []Finding    `json:"findings"`
	Head        string       `json:"head"`
	At          string       `json:"at"`
	ScanAnswers *ScanAnswers `json:"scan_answers,omitzero"`
	NitsDropped int          `json:"nits_dropped,omitzero"`
	NitCap      *int         `json:"nit_cap,omitzero"`
	// The project's own seat (0.52.0): its skill, whether it is advisory, and whether it handed in only free text (then
	// Vote is "NONE" and Findings hold one advisory note).
	Skill    string     `json:"skill,omitzero"`
	Advisory bool       `json:"advisory,omitzero"`
	Text     bool       `json:"text,omitzero"`
	Rest     store.Rest `json:"-"`
}

// Voted reports whether the vote is a vote: free text alone is not one.
func (v *Vote) Voted() bool { return v.Vote == "APPROVE" || v.Vote == "REJECT" }

// ScanAnswers are the answering seat's answers to the security scan.
type ScanAnswers struct {
	Secrets      []ScanAnswer `json:"secrets"`
	Dependencies []ScanAnswer `json:"dependencies"`
	Rest         store.Rest   `json:"-"`
}

// ScanAnswer is one item answered.
type ScanAnswer struct {
	ID     string     `json:"id"`
	Answer string     `json:"answer"`
	Reason string     `json:"reason"`
	Rest   store.Rest `json:"-"`
}

// Decision is decision.json, in the round's folder and (the latest) in review/.
type Decision struct {
	TicketID              string              `json:"ticket_id"`
	Round                 int                 `json:"round"`
	Risk                  string              `json:"risk"`
	Outcome               string              `json:"outcome"`
	Approvals             int                 `json:"approvals"`
	ApprovalsNeeded       int                 `json:"approvals_needed"`
	Votes                 map[string]string   `json:"votes"`
	Blockers              int                 `json:"blockers"`
	SecurityVeto          bool                `json:"security_veto"`
	SecurityBlockers      int                 `json:"security_blockers"`
	Vetoing               []string            `json:"vetoing,omitzero"` // nil for a round decided before it was recorded
	HumanApprovalRequired bool                `json:"human_approval_required"`
	HumanApprovalReasons  []string            `json:"human_approval_reasons"`
	HumanApproval         *HumanApproval      `json:"human_approval"`
	Head                  string              `json:"head"`
	Findings              *string             `json:"findings"`
	DecidedAt             string              `json:"decided_at"`
	BlockersBySeat        map[string]SeatRefs `json:"blockers_by_seat,omitzero"`
	Exceptable            *bool               `json:"exceptable,omitzero"`
	SecurityScan          *ScanDecision       `json:"security_scan,omitzero"`
	// The project's own seats (0.52.0): how each one that was seated did. An advisory seat is here and never in Votes;
	// a counting seat is in both.
	ExtraSeats       []ExtraSeatOutcome `json:"extra_seats,omitzero"`
	AdvisoryFindings int                `json:"advisory_findings,omitzero"`
	ExtraSeatsSaid   []string           `json:"extra_seats_said,omitzero"`

	// The notes pass (0.54.0, notes.go). ApprovedAs is what the panel's approval was ("APPROVED" or "AWAITING_HUMAN") on
	// a round whose outcome is NOTES_TO_FIX: recorded, not in force until the notes are answered. NotesPass is that
	// round's notes and the builder's answers; EarlierNotes, on the round that reviewed the fix, how they were answered.
	ApprovedAs   *string        `json:"approved_as,omitzero"`
	NotesPass    *DecisionNotes `json:"notes_pass,omitzero"`
	EarlierNotes *EarlierNotes  `json:"earlier_notes,omitzero"`

	// A person's exception to a security blocker (M12).
	Exceptions                []Exception `json:"exceptions,omitzero"`
	OutcomeBeforeException    *string     `json:"outcome_before_exception,omitzero"`
	ApprovalsBeforeException  *int        `json:"approvals_before_exception,omitzero"`
	ApprovalsAfterException   *int        `json:"approvals_after_exception,omitzero"`
	RejectsClearedByException []string    `json:"rejects_cleared_by_exception,omitzero"`

	// A person's send-back, or the merge station's.
	PanelFindings *string        `json:"panel_findings,omitzero"`
	RejectedBy    *string        `json:"rejected_by,omitzero"`
	HumanSendBack *SendBackNote  `json:"human_send_back,omitzero"`
	CarriedOn     *CarriedOnNote `json:"carried_on,omitzero"`

	// The merge station's void (Void).
	VoidReason        *string     `json:"void_reason,omitzero"`
	Void              *VoidRecord `json:"void,omitzero"`
	OutcomeBeforeVoid *string     `json:"outcome_before_void,omitzero"`

	Rest store.Rest `json:"-"`
}

// ExtraSeatOutcome is how one of the project's own seats did in a round.
type ExtraSeatOutcome struct {
	Seat     string     `json:"seat"`
	Skill    string     `json:"skill"`
	Counts   bool       `json:"counts"`
	Advisory bool       `json:"advisory"`
	Vote     string     `json:"vote"` // "APPROVE", "REJECT", "NONE" (free text only) or "" (nothing)
	Gave     string     `json:"gave"` // "findings", "free text" or "no findings"
	Findings int        `json:"findings"`
	Rest     store.Rest `json:"-"`
}

// SeatRefs are one rejecting seat's blockers as finding references, split into those that vetoed and the rest.
type SeatRefs struct {
	Vetoing []string `json:"vetoing"`
	Other   []string `json:"other"`
}

// HumanApproval is a person's sign-off.
type HumanApproval struct {
	By         string        `json:"by"`
	Note       *string       `json:"note"`
	RecordedAt string        `json:"recorded_at"`
	RecordedBy string        `json:"recorded_by"`
	Size       *ApprovedSize `json:"size,omitzero"` // the size the person approved (0.52.0)
	Rest       store.Rest    `json:"-"`
}

// SendBackNote is a person sending an approved change back.
type SendBackNote struct {
	By         string `json:"by"`
	Reason     string `json:"reason"` // "" when the pull request's review alone was the reason (0.51.0)
	RecordedAt string `json:"recorded_at"`
	RecordedBy string `json:"recorded_by"`
	// After is the stage it was sent back from when that was after the approval: "pr-open" or "merged" (0.51.0).
	After string `json:"after,omitzero"`
	// FromPullRequest is the pull request whose review became findings, when one did (0.51.0).
	FromPullRequest string     `json:"from_pull_request,omitzero"`
	Rest            store.Rest `json:"-"`
}

// CarriedOnNote is the round a last-round send-back granted.
type CarriedOnNote struct {
	Round     int        `json:"round"`
	MaxRounds int        `json:"max_rounds"`
	Rest      store.Rest `json:"-"`
}

// Exception is a person's exception to one vetoing security blocker, for one commit.
type Exception struct {
	Round      string     `json:"round"` // the round's label: "1", or "1.1" for a repeat
	Seat       string     `json:"seat"`
	Index      int        `json:"index"`
	Title      string     `json:"title"`
	Rule       *string    `json:"rule"`
	File       *string    `json:"file"`
	Line       *int       `json:"line"`
	Class      *string    `json:"class"`
	Impact     *string    `json:"impact"`
	VetoedAs   string     `json:"vetoed_as"` // "security-class" or "security-seat"
	Head       string     `json:"head"`
	By         string     `json:"by"`
	Reason     string     `json:"reason"`
	Expires    *string    `json:"expires"` // YYYY-MM-DD, the last day (UTC) it holds
	RecordedAt string     `json:"recorded_at"`
	RecordedBy string     `json:"recorded_by"`
	Renews     *int       `json:"renews,omitzero"` // the index in exceptions of the one it renews
	Rest       store.Rest `json:"-"`
}

// Ref is the exception's finding reference, <round>/<seat>/<n>.
func (e *Exception) Ref() string { return e.Round + "/" + e.Seat + "/" + itoa(e.Index) }

// VoidRecord is how the merge station voided an approval.
type VoidRecord struct {
	Reason         string     `json:"reason"`
	VoidedAt       string     `json:"voided_at"`
	ApprovedCommit string     `json:"approved_commit"`
	BranchCommit   string     `json:"branch_commit"`
	By             string     `json:"by"`
	MainCommit     string     `json:"main_commit,omitzero"`
	FindingsPath   *string    `json:"findings_path,omitzero"`
	LandedFiles    []string   `json:"landed_files,omitzero"`
	LandedSlices   []string   `json:"landed_slices,omitzero"`
	ADRAcceptance  []string   `json:"adr_acceptance,omitzero"` // the decision records a person accepted on the branch after review
	Rest           store.Rest `json:"-"`
}

// ScanDecision is what the scan flagged and how each item was answered, as the decision records it.
type ScanDecision struct {
	Enabled           bool             `json:"enabled"`
	Flagged           bool             `json:"flagged"`
	Note              string           `json:"note,omitzero"`
	PanelChange       []string         `json:"panel_change,omitzero"`
	AnsweringSeat     string           `json:"answering_seat,omitzero"`
	Counts            *ScanCounts      `json:"counts"`
	Secrets           []SecretAnswered `json:"secrets,omitzero"`
	Dependencies      []DepAnswered    `json:"dependencies,omitzero"`
	LockfileOnly      []string         `json:"lockfile_only,omitzero"`
	ScannerReports    []string         `json:"scanner_reports,omitzero"`
	VulnerabilityNote *string          `json:"vulnerability_note,omitzero"`
	Rest              store.Rest       `json:"-"`
}

// ScanCounts are counts only: what the lifecycle log and the run record carry.
type ScanCounts struct {
	SecretCandidates    int `json:"secret_candidates"`
	Real                int `json:"real"`
	NotASecret          int `json:"not_a_secret"`
	OverriddenByBuilder int `json:"overridden_by_builder"`
	Dependencies        int `json:"dependencies"`
	DependenciesAdded   int `json:"dependencies_added"`
	Acceptable          int `json:"acceptable"`
	Concerns            int `json:"concerns"`
	LockfileOnly        int `json:"lockfile_only"`
}

// SecretAnswered is a secret candidate and its answer.
type SecretAnswered struct {
	ID                  string  `json:"id"`
	File                string  `json:"file"`
	Line                int     `json:"line"`
	Kind                string  `json:"kind"`
	Preview             string  `json:"preview"`
	OverriddenByBuilder bool    `json:"overridden_by_builder"`
	Answer              *string `json:"answer"`
	Reason              *string `json:"reason"`
	Round               *int    `json:"round"`
}

// DepAnswered is a dependency and its answer.
type DepAnswered struct {
	ID         string  `json:"id"`
	Manifest   string  `json:"manifest"`
	Ecosystem  string  `json:"ecosystem"`
	Name       string  `json:"name"`
	Version    *string `json:"version"`
	Change     string  `json:"change"`
	OldVersion *string `json:"old_version"`
	Dev        *bool   `json:"dev"`
	Answer     *string `json:"answer"`
	Reason     *string `json:"reason"`
	Round      *int    `json:"round"`
}

// Ratings is a round's ratings.json: people's ratings of findings, beside the votes.
type Ratings struct {
	TicketID string     `json:"ticket_id"`
	Round    string     `json:"round"`
	Ratings  []Rating   `json:"ratings"`
	Rest     store.Rest `json:"-"`
}

// Rating is one person's rating of one finding.
type Rating struct {
	Finding    string     `json:"finding"`
	Rating     string     `json:"rating"` // "useful" or "not-useful"
	By         string     `json:"by"`
	At         string     `json:"at"`
	RecordedBy string     `json:"recorded_by"`
	Seat       string     `json:"seat"`
	Severity   string     `json:"severity"`
	Weight     *string    `json:"weight"`
	Rule       *string    `json:"rule"`
	Title      string     `json:"title"`
	Rest       store.Rest `json:"-"`
}
