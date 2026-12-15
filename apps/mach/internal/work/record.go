package work

import (
	"encoding/json/jsontext"
	"encoding/json/v2"

	"mach/internal/adr"
	"mach/internal/store"
)

// Cell is a ticket's cell.json: where the ticket stands and what was decided about it. The fields 0.38.1 always writes
// are always written (null where it writes null); every other field is left out until it is set, as 0.38.1 leaves it out.
type Cell struct {
	TicketID  string   `json:"ticket_id"`
	Title     string   `json:"title"`
	Mode      string   `json:"mode"` // "interactive" or "headless"
	Stage     Stage    `json:"stage"`
	Isolation string   `json:"isolation"` // "worktree" (the ticket has its own working copy) or "none" (the project's own folder)
	Branch    *string  `json:"branch"`
	SliceID   *string  `json:"slice_id"`
	SpecPath  *string  `json:"spec_path"` // relative to the working copy
	Risk      *string  `json:"risk"`
	AppType   *string  `json:"app_type"`
	Contracts []string `json:"contracts"`
	CreatedAt string   `json:"created_at"`
	UpdatedAt string   `json:"updated_at,omitzero"`

	Checkout string `json:"checkout,omitzero"` // how the working copy was made: "worktree" or "clone"
	Note     string `json:"note,omitzero"`

	// A small change (M18): Kind "small", where it came from, and once it left the light path, why.
	Kind    string   `json:"kind,omitzero"`
	Small   *Small   `json:"small,omitzero"`
	Widened *Widened `json:"widened,omitzero"`

	// Product is where a slice Product Studio handed over came from. Written by intake.
	Product *Product `json:"product,omitzero"`
	// StartedBefore names, at most 5, the slices this one depends on that were not merged when a person dispatched it
	// anyway, so a failure later says so once. Written by intake.
	StartedBefore []string `json:"started_before,omitzero"`

	SpecSHA256         string           `json:"spec_sha256,omitzero"`
	SpecCommit         *string          `json:"spec_commit,omitzero"`
	Shipped            *ShippedCheck    `json:"shipped,omitzero"`
	RiskFloor          *RiskFloor       `json:"risk_floor,omitzero"`
	RiskReason         *RiskReason      `json:"risk_reason,omitzero"`    // why the tier is what it is (0.50.0)
	RiskByPerson       []PersonRisk     `json:"risk_by_person,omitzero"` // a person's tiers, latest last (0.50.0)
	PolicyConcernsOpen *int             `json:"policy_concerns_open,omitzero"`
	Replans            int              `json:"replans,omitzero"`
	SpecQuestion       *SpecQuestion    `json:"spec_question,omitzero"`
	SpecAnswers        []SpecAnswer     `json:"spec_answers,omitzero"`
	AmendmentOpen      *Decision        `json:"amendment_open,omitzero"`
	Amendments         []Amendment      `json:"amendments,omitzero"`
	DependencyWaived   *Waiver          `json:"dependency_waived,omitzero"`
	Parked             *Parking         `json:"parked,omitzero"`
	Parkings           []Parking        `json:"parkings,omitzero"`
	ADRs               *adr.Planned     `json:"adrs,omitzero"`
	ADRConflict        *ADRConflict     `json:"adr_conflict,omitzero"`
	ADRExceptions      []adr.Exception  `json:"adr_exceptions,omitzero"`
	ADRAcceptances     []adr.Acceptance `json:"adr_acceptances,omitzero"`
	ADRReplans         []ADRReplan      `json:"adr_replans,omitzero"`
	// The plan brief and the plan skeleton (0.50.0): each file as last written, with its digest. Written by the intent
	// station's plan-brief and plan-skeleton.
	PlanBrief    *PlanFile `json:"plan_brief,omitzero"`
	PlanSkeleton *PlanFile `json:"plan_skeleton,omitzero"`
	// PlanSize is how big the plan checked last is (0.52.0, plan_size.go). Written by check-plan and size-accept.
	PlanSize *PlanSize `json:"plan_size,omitzero"`

	// The records the policy and principle packages describe; kept here as they were written, because their shape is
	// theirs (policies.py, cell.py principles), not this package's.
	Policies          jsontext.Value `json:"policies,omitzero"`
	Principles        jsontext.Value `json:"principles,omitzero"`
	PolicyAcceptances jsontext.Value `json:"policy_acceptances,omitzero"`

	// The fields the other stations own (stations.go).
	StationFields

	Rest store.Rest `json:"-"`
}

// PlanFile is a file the intent station wrote for planning: its name in the ticket's folder, its SHA-256, and when it
// was written. It is written again only when what it says changes, so At is when its content last changed.
type PlanFile struct {
	Path   string     `json:"path"`
	SHA256 string     `json:"sha256"`
	At     string     `json:"at"`
	Rest   store.Rest `json:"-"`
}

// Small is cell.json's "small": where a small change came from.
type Small struct {
	From        string     `json:"from"` // "engineer", "label" or "product-studio"
	Change      string     `json:"change,omitzero"`
	ShippedRule string     `json:"shipped_rule,omitzero"`
	Rest        store.Rest `json:"-"`
}

// Widened is why a small change left the light path: a rule's fixed sentence, or a person's words (Rule nil).
type Widened struct {
	At     string     `json:"at"`
	Reason string     `json:"reason"`
	Rule   *string    `json:"rule"`
	By     string     `json:"by,omitzero"`
	Rest   store.Rest `json:"-"`
}

// Product is cell.json's "product", as intake writes it. Revision is kept as written: a number in every record seen,
// compared only for equality with an amendment's base_revision.
type Product struct {
	SliceID  string         `json:"slice_id"`
	Revision jsontext.Value `json:"revision,omitzero"`
	// Digest is the slice revision's digest in intake's ledger, and SpecSHA256 its spec's; 0.38.1 writes both, null
	// when the ledger had none.
	Digest     *string       `json:"digest"`
	SpecSHA256 *string       `json:"spec_sha256"`
	EpicID     *string       `json:"epic_id,omitzero"`
	Issue      *ProductIssue `json:"issue,omitzero"` // the slice's GitHub issue, when it has one
	DependsOn  []string      `json:"depends_on,omitzero"`
	Rest       store.Rest    `json:"-"`
}

// ProductIssue is the GitHub issue of a slice: "product"."issue".
type ProductIssue struct {
	Repository string     `json:"repository"`
	Number     *int       `json:"number"`
	Rest       store.Rest `json:"-"`
}

// DigestText is the slice revision's digest, or "".
func (p *Product) DigestText() string {
	if p == nil || p.Digest == nil {
		return ""
	}
	return *p.Digest
}

// RevisionText is the revision as words ("1"), or "" when there is none.
func (p *Product) RevisionText() string {
	if p == nil || len(p.Revision) == 0 || string(p.Revision) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(p.Revision, &s) == nil {
		return s
	}
	return string(p.Revision)
}

// ShippedCheck is what a spec's effects were checked against: the integration branch's commit then.
type ShippedCheck struct {
	Commit    *string    `json:"commit"`
	Branch    *string    `json:"branch"`
	Rules     int        `json:"rules"`
	CheckedAt string     `json:"checked_at"`
	Rest      store.Rest `json:"-"`
}

// RiskFloor is a tier raised to the lowest a ticket may have.
type RiskFloor struct {
	From string     `json:"from"`
	To   string     `json:"to"`
	Why  string     `json:"why"`
	Rest store.Rest `json:"-"`
}

// RiskReason is why a ticket's tier is what it is: the rule's stable code (the risk package's codes), its reason in
// words, and what set it: "grooming" (intent.md), "plan" (plan.md), "scan-floor" (a security scan's label) or
// "person" (mach intent risk). File is the file whose rule decided, when one did.
type RiskReason struct {
	Tier   string     `json:"tier"`
	Code   string     `json:"code"`
	Reason string     `json:"reason"`
	SetBy  string     `json:"set_by"`
	File   string     `json:"file,omitzero"`
	At     string     `json:"at"`
	Rest   store.Rest `json:"-"`
}

// PersonRisk is a person's decision on a ticket's tier, made with mach intent risk: from and to, who, when, why and
// where. It holds over grooming's tier and a security scan's floor, and the plan may not go below it. Lapsed is set when
// the plan later raised the tier above what the person lowered it from: new information the person has not seen.
type PersonRisk struct {
	From   string     `json:"from"`
	To     string     `json:"to"`
	By     string     `json:"by"`
	At     string     `json:"at"`
	Why    string     `json:"why"`
	Via    string     `json:"via"`
	Lapsed string     `json:"lapsed,omitzero"`
	Rest   store.Rest `json:"-"`
}

// PersonTier is the person's decision on the tier in force, or nil.
func (c *Cell) PersonTier() *PersonRisk {
	if n := len(c.RiskByPerson); n > 0 && c.RiskByPerson[n-1].Lapsed == "" {
		return &c.RiskByPerson[n-1]
	}
	return nil
}

// SpecQuestion is the contract engineer's question about a spec Product Studio handed over.
type SpecQuestion struct {
	Text        string         `json:"text"`
	At          string         `json:"at"`
	Revision    jsontext.Value `json:"revision"`
	SmallChange string         `json:"small_change,omitzero"` // the small-change rule that stopped it, for a question MACH asked itself
	Ask         *Person        `json:"ask,omitzero"`          // a person's word that it goes to the product manager
	Rest        store.Rest     `json:"-"`
}

// Person is who decided something, when, and where (RecordedBy says "in conversation" or "in the Factory Floor").
type Person struct {
	By         string `json:"by"`
	At         string `json:"at"`
	RecordedBy string `json:"recorded_by"`
	// On a spec question's ask (and the answer's asked_on_issue): when intake posted the question on the slice's issue,
	// and, until then, why it could not. Written by intake.
	PostedAt string     `json:"posted_at,omitzero"`
	Problem  string     `json:"problem,omitzero"`
	Rest     store.Rest `json:"-"`
}

// SpecAnswer is a person's answer to a question about the spec.
type SpecAnswer struct {
	Question     string         `json:"question"`
	AskedAt      string         `json:"asked_at"`
	Revision     jsontext.Value `json:"revision"`
	Answer       string         `json:"answer"`
	By           string         `json:"by"`
	At           string         `json:"at"`
	RecordedBy   string         `json:"recorded_by"`
	AskedOnIssue *Person        `json:"asked_on_issue,omitzero"`
	Rest         store.Rest     `json:"-"`
}

// Decision is a person's decision that may amend a spec, not yet carried out ("amendment_open").
type Decision struct {
	By         string     `json:"by"`
	At         string     `json:"at"`
	Words      string     `json:"words"`
	RecordedBy string     `json:"recorded_by"`
	Question   *string    `json:"question"`
	Rest       store.Rest `json:"-"`
}

// Amendment is one change a person's decision made to a spec Product Studio handed over.
type Amendment struct {
	N            int            `json:"n"`
	By           string         `json:"by"`
	At           string         `json:"at"`
	DecidedAt    string         `json:"decided_at"`
	Words        string         `json:"words"`
	Summary      string         `json:"summary"`
	DraftedBy    string         `json:"drafted_by"`
	BaseRevision jsontext.Value `json:"base_revision"`
	RecordedBy   string         `json:"recorded_by"`
	Question     *string        `json:"question"`
	DependsAdded []string       `json:"depends_added,omitzero"`
	FromSHA256   string         `json:"from_sha256"`
	ToSHA256     string         `json:"to_sha256"`
	Commit       *string        `json:"commit"`
	Diff         string         `json:"diff"`
	IDsRemoved   []string       `json:"ids_removed"`
	IDsAdded     []string       `json:"ids_added"`
	Moved        []Move         `json:"moved"`
	EffectsAdded []string       `json:"effects_added"`
	Told         jsontext.Value `json:"told"`
	Undone       *Undone        `json:"undone"`
	Rest         store.Rest     `json:"-"`
}

// Move is IDs an amendment moved to another slice.
type Move struct {
	IDs  []string       `json:"ids"`
	To   string         `json:"to"`
	Told jsontext.Value `json:"told"`
	// UndoneTold is whether the ticket or issue the IDs moved to was told the amendment was undone, in the shape of
	// Told. Written by intake.
	UndoneTold jsontext.Value `json:"undone_told,omitzero"`
	Rest       store.Rest     `json:"-"`
}

// Undone is who undid an amendment.
type Undone struct {
	By         string  `json:"by"`
	At         string  `json:"at"`
	Words      *string `json:"words"`
	RecordedBy string  `json:"recorded_by"`
	Commit     *string `json:"commit"`
	// Told is whether the product manager was told it was undone, in the shape of Amendment.Told. Written by intake.
	Told jsontext.Value `json:"told,omitzero"`
	Rest store.Rest     `json:"-"`
}

// Waiver is a person's word that the build starts before the slices it depends on are merged.
type Waiver struct {
	Slice  string     `json:"slice"`
	Slices []string   `json:"slices"`
	By     string     `json:"by"`
	At     string     `json:"at"`
	Why    string     `json:"why"`
	Via    string     `json:"via"`
	Rest   store.Rest `json:"-"`
}

// Parking is a person's "not now" (0.37.0), and once it is unparked, how it came back.
type Parking struct {
	By       string     `json:"by"`
	At       string     `json:"at"`
	Why      string     `json:"why"`
	Via      string     `json:"via"`
	Stage    *string    `json:"stage"`
	Needs    *string    `json:"needs"`
	Unparked *Unparked  `json:"unparked,omitzero"`
	Rest     store.Rest `json:"-"`
}

// Unparked is how a parked ticket came back: "named", "decide" or "command".
type Unparked struct {
	By   string     `json:"by"`
	At   string     `json:"at"`
	Via  string     `json:"via"`
	How  string     `json:"how"`
	Rest store.Rest `json:"-"`
}

// ADRConflict is a plan that cannot follow an accepted decision.
type ADRConflict struct {
	ADR    string     `json:"adr"`
	Digest string     `json:"digest"`
	Title  string     `json:"title"`
	File   string     `json:"file"`
	Reason string     `json:"reason"`
	At     string     `json:"at"`
	Rest   store.Rest `json:"-"`
}

// ADRReplan is a plan stopped at a decision that has since changed, planned again.
type ADRReplan struct {
	ADR        string     `json:"adr"`
	Was        string     `json:"was"`
	Now        string     `json:"now"`
	Reason     string     `json:"reason"`
	At         string     `json:"at"`
	By         string     `json:"by,omitzero"`
	RecordedBy string     `json:"recorded_by,omitzero"`
	Rest       store.Rest `json:"-"`
}

// Extra reads a field of cell.json this package does not name (a station's own) into v. False when it is not there.
func (c *Cell) Extra(key string, v any) (bool, error) {
	raw, ok := c.Rest[key]
	if !ok {
		return false, nil
	}
	return true, store.Unmarshal(raw, v)
}

// SetExtra sets a field of cell.json this package does not name; a nil v removes it. A struct's own Rest inside v is
// written with it.
func (c *Cell) SetExtra(key string, v any) error {
	if v == nil {
		delete(c.Rest, key)
		return nil
	}
	data, err := store.Marshal(v)
	if err != nil {
		return err
	}
	if err := (*jsontext.Value)(&data).Compact(); err != nil {
		return err
	}
	if c.Rest == nil {
		c.Rest = store.Rest{}
	}
	c.Rest[key] = jsontext.Value(data)
	return nil
}

// Str is a *string for a record field, nil for "".
func Str(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Val is the string a *string holds, "" for nil.
func Val(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// SmallChange reports whether the ticket is a small change still on the light path.
func (c *Cell) OnLightPath() bool { return c.Kind == KindSmall && c.Widened == nil }

// FromStudio reports whether Product Studio handed this slice over: its spec is the product manager's approved text.
func (c *Cell) FromStudio() bool {
	return c.Product != nil || c.Small != nil && c.Small.From == "product-studio"
}

// HandedOver is the slice ID Product Studio handed this ticket, as a one-item list; empty for any other ticket.
func (c *Cell) HandedOver() []string {
	if c.Product != nil && sliceIDRE.MatchString(c.Product.SliceID) {
		return []string{c.Product.SliceID}
	}
	return nil
}
