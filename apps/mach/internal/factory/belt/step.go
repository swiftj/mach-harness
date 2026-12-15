package belt

import (
	"strings"

	"mach/internal/factory/models"
	"mach/internal/work"
)

// Actions are the steps a ticket's next step can be. "stop" is not work: the ticket waits, and Needs says for what.
var Actions = []string{"audit", "groom", "plan", "build", "build-lanes", "revise", "resolve-main", "verify", "review", "merge", "cleanup", "stop"}

// Skill is how a person invokes a station's skill in a project: /mach for the Factory's own, /mach-<name> for a
// station's. A step for an agent names it as work.Names says, by where it runs.
func Skill(name string) string { return work.Names{}.Skill(name) }

// Step is a ticket's one next step: work for an agent, or a stop that says what it waits for. The fields every step
// carries are always written (null where there is nothing); the others only where they apply. These are the names the
// run skill, the belt workflow, decide and the Factory Floor read (0.38.1 run.py step).
type Step struct {
	TicketID    string  `json:"ticket_id"`
	Stage       *string `json:"stage"`
	Action      string  `json:"action"`
	Stop        bool    `json:"stop"`
	Reason      string  `json:"reason"`
	Needs       *string `json:"needs"`
	AgentType   *string `json:"agent_type"`
	Model       *string `json:"model"`
	Prompt      *string `json:"prompt"`
	Interactive bool    `json:"interactive"`

	// A model this machine substituted: what was asked, why, and for which tier.
	ModelAsked string `json:"model_asked,omitzero"`
	ModelWhy   string `json:"model_why,omitzero"`
	ModelTier  string `json:"model_tier,omitzero"`

	// What the step concerns.
	Findings      *string       `json:"findings,omitzero"`
	Guidance      *string       `json:"guidance,omitzero"`
	Files         []string      `json:"files,omitzero"`
	Folder        string        `json:"folder,omitzero"`
	ADR           string        `json:"adr,omitzero"`
	ADRs          []string      `json:"adrs,omitzero"`
	MissingTopics []string      `json:"missing_topics,omitzero"`
	Command       string        `json:"command,omitzero"`
	AuditDue      string        `json:"audit_due,omitzero"`
	Risk          *string       `json:"risk,omitzero"`
	Exceptions    []string      `json:"exceptions,omitzero"`
	WaitsFor      []Wait        `json:"waits_for,omitzero"`
	Lanes         []LaneView    `json:"lanes,omitzero"`
	Engineer      *Engineer     `json:"engineer,omitzero"`
	Parked        *work.Parking `json:"parked,omitzero"`
	StoppedAt     string        `json:"stopped_at,omitzero"`
	Why           string        `json:"why,omitzero"`
	// Read is the pages of the run skill's references folder that say what to do at this stop, when a person is here.
	Read []string `json:"read,omitzero"`

	// Who works on it: the claim made for the holder, what was taken over, another worker's claim, a take-over that
	// displaced this holder.
	Holder     string          `json:"holder,omitzero"`
	Claim      *work.ClaimView `json:"claim,omitzero"`
	TookOver   *work.ClaimView `json:"took_over,omitzero"`
	OtherClaim *OtherClaim     `json:"other_claim,omitzero"`
	TakenOver  *TakenOver      `json:"taken_over,omitzero"`
	// TakenElsewhere is another engineer's Factory on this ticket's slice, by the slice's issue, when a person named the
	// ticket; its words are the first warning.
	TakenElsewhere *Elsewhere `json:"taken_elsewhere,omitzero"`
	Warnings       []string   `json:"warnings,omitzero"`

	// The review panel, when the belt asked for it with the step (next --seat).
	Seats       []Seat `json:"seats,omitzero"`
	SeatRefused string `json:"seat_refused,omitzero"`
}

// OtherClaim is what anyone may be shown of another worker on the ticket: a claim, or lanes whose builders are at work.
// Never the holder.
type OtherClaim struct {
	Step      string   `json:"step"`
	Stage     string   `json:"stage"`
	At        string   `json:"at"`
	RenewedAt string   `json:"renewed_at"`
	LapsesAt  string   `json:"lapses_at"`
	Lanes     []string `json:"lanes,omitzero"`
}

// TakenOver is when a person took this holder's work over, and at which step.
type TakenOver struct {
	At   string `json:"at"`
	Step string `json:"step"`
}

// Wait is one slice a ticket's build waits for.
type Wait struct {
	SliceID   string  `json:"slice_id"`
	TicketID  *string `json:"ticket_id"`
	State     string  `json:"state"` // "parked", "waits-for-merge", "building", "stopped", "not-started"
	From      string  `json:"from"`
	Amendment int     `json:"amendment"`
}

// LaneView is one lane as the routing sheet shows it.
type LaneView struct {
	Lane   string   `json:"lane"`
	Tasks  []string `json:"tasks"`
	Status string   `json:"status"`
	Done   int      `json:"done"`
	Of     int      `json:"of"`
}

// Engineer is what starting the contract engineer directly takes: its agent, the effort that agent's definition runs
// at (high for a High-risk ticket, medium otherwise), and the three files its prompt names.
type Engineer struct {
	AgentType    string `json:"agent_type"`
	Effort       string `json:"effort"`
	Brief        string `json:"brief"`
	PlanTemplate string `json:"plan_template"`
	Command      string `json:"command"`
}

// Seat is one review seat as the belt starts it.
type Seat struct {
	Role      string `json:"role"`
	Model     string `json:"model"`
	AgentType string `json:"agent_type"`
	Prompt    string `json:"prompt"`
	// A model this machine substituted.
	ModelAsked string `json:"model_asked,omitzero"`
	ModelWhy   string `json:"model_why,omitzero"`
}

func str(s string) *string { return &s }

// stop is a stop for a person (or for nobody, needs "nothing").
func stop(id string, stage *string, needs, reason string) *Step {
	return &Step{TicketID: id, Stage: stage, Action: "stop", Stop: true, Reason: reason, Needs: str(needs)}
}

// pagesFor is the run skill's pages for a stop that waits for a person: the walk through the decisions, and the
// architecture decisions' page before it where the stop is about one. A stop nobody decides anything at has none.
func pagesFor(s *Step) []string {
	if !s.Stop || contains([]string{"", "nothing", "worker-in-cell", "taken-over", "interrupted"}, s.NeedsOf()) {
		return nil
	}
	if strings.HasPrefix(s.NeedsOf(), "adr-") {
		return []string{"references/adr.md", "references/decisions.md"}
	}
	return []string{"references/decisions.md"}
}

// work is a step of work.
func workStep(id string, stage *string, action, reason string) *Step {
	return &Step{TicketID: id, Stage: stage, Action: action, Reason: reason}
}

// withAgent names the agent a step starts.
func (s *Step) withAgent(agent, prompt string) *Step {
	s.AgentType, s.Prompt = str(agent), str(prompt)
	return s
}

// withModel names the model a step's skill runs on, with this machine's substitution.
func (s *Step) withModel(c models.Chosen, prompt string) *Step {
	s.setModel(c)
	if prompt != "" {
		s.Prompt = str(prompt)
	}
	return s
}

func (s *Step) setModel(c models.Chosen) {
	s.Model = str(c.Model)
	s.ModelAsked, s.ModelWhy, s.ModelTier = "", "", ""
	if c.Changed() {
		s.ModelAsked, s.ModelWhy, s.ModelTier = c.Asked, c.Why, c.Tier
	}
}

// NeedsOf is what the step waits for, "" for work.
func (s *Step) NeedsOf() string {
	if s.Needs == nil {
		return ""
	}
	return *s.Needs
}

// StageOf is the ticket's stage, "" for a ticket MACH has not started.
func (s *Step) StageOf() string {
	if s.Stage == nil {
		return ""
	}
	return *s.Stage
}

// needsText is what a person must decide for each stop, in a person's words (0.38.1 NEEDS_TEXT). <ticket> is replaced.
var needsText = map[string]string{
	"answers":                    "Answer the spec's open questions in the grooming interview.",
	"policy-owner":               "A policy's owner accepts the flagged concern, or the spec changes so the policy is met.",
	"human-approval":             "Approve the change, or not, after reading the review findings.",
	"merge":                      "Merge the approved branch; the project's settings keep merging for a person.",
	"person-to-take-over":        "It failed a round and has no rounds left. Carry it on with a fix: the builder gets one more round, with the findings and your words.",
	"repository-hardening":       "Harden the repository first: its readiness tier is Bronze.",
	"person":                     "Dispatch this ticket on its own.",
	"worker-in-cell":             "Another worker is on this ticket's step, so the Factory left it alone. Name the ticket (/mach <ticket>) and MACH takes it over at once.",
	"taken-over":                 "A person took this ticket over, so this worker's part stopped. Name the ticket (/mach <ticket>) to take it back.",
	"landed-elsewhere":           "Another copy of this slice landed on main first. Name the ticket (/mach <ticket>, or merge <ticket>) and MACH lands what this copy still changes.",
	"dispatch":                   "Dispatch this slice (product dispatch), or let the Factory do it on an enabled machine.",
	"product-answer":             "A person answers the contract engineer's question here, or has MACH post it on the slice's issue for the product manager.",
	"adr-decision":               "Decide about an architecture decision the plan cannot follow: record an exception, or supersede the ADR and plan again.",
	"adr-acceptance":             "Accept the architecture decision this High-risk ticket proposes, or not: the build waits for it.",
	"adr-fix":                    "Fix an architecture decision record the factory cannot read, by pull request.",
	"adr-baseline":               "Write down the project's basic technical decisions as accepted ADRs (adr baseline drafts them); no ticket is planned until then.",
	"security-exception-expired": "A person's exception to a security blocker has expired: record a new one, or let the builder fix the finding.",
	"main-conflict":              "The builder could not resolve the conflict with the main branch without changing what the spec asks: plan it again, or let the builder try again.",
	"merge-retry":                "Tests outside this ticket's files failed twice at the merge, and no round was used. Try the merge again.",
	"changes-requested":          "People asked for changes on the pull request. Send it back to the builder with their review, or merge it anyway.",
	"large-slice":                "The plan is past this project's size for one review. Build it as planned, or split the slice so each part makes a pull request a person can review.",
	"interrupted": "Its agent kept ending on errors that were not about the work (the API or the network), and MACH had started the step " +
		"again three times. Carry on: the same step starts again from where the records are.",
	"parked": "Nothing: a person parked it. Name it (/mach <ticket>) or unpark it (/mach unpark <ticket>) when it should carry on.",
	"dependency": "Nothing: its build starts by itself once the slice it depends on is merged. A person can build it now anyway, or park it " +
		"(/mach decide <ticket>).",
}

// NeedsWords is what a person must decide for a stop, in words; unknown is said for a need the list does not have ("" for
// "A person is needed (<needs>).").
func NeedsWords(needs, ticket, unknown string) string {
	text, ok := needsText[needs]
	if !ok {
		text = unknown
		if text == "" {
			text = "A person is needed (" + needs + ")."
		}
	}
	return strings.ReplaceAll(text, "<ticket>", ticket)
}
