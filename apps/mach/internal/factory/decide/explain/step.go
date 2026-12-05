package explain

import (
	"mach/internal/store"
	"mach/internal/work"
)

// Step is what the Factory's next step for a ticket says (0.38.1 run.py next_step, read without a person's claim): the
// fields this area reads, under 0.38.1's names, so the belt's own answer converts to it through JSON.
type Step struct {
	TicketID    string  `json:"ticket_id"`
	Stage       *string `json:"stage"`
	Action      string  `json:"action"`
	Stop        bool    `json:"stop"`
	Needs       *string `json:"needs"`
	Reason      string  `json:"reason"`
	Interactive bool    `json:"interactive"`

	// A build that waits for a slice it depends on (needs "dependency").
	WaitsFor []Wait `json:"waits_for,omitzero"`
	// The required architecture topics with no accepted ADR (needs "adr-baseline").
	MissingTopics []string `json:"missing_topics,omitzero"`
	// The security exceptions that expired (needs "security-exception-expired").
	Exceptions []string `json:"exceptions,omitzero"`
	// A stop after agents that kept ending on errors outside the work (needs "interrupted").
	StoppedAt string `json:"stopped_at,omitzero"`
	Why       string `json:"why,omitzero"`
	// A person's parking (needs "parked").
	Parked *work.Parking `json:"parked,omitzero"`

	Rest store.Rest `json:"-"`
}

// Wait is one slice a build waits for.
type Wait struct {
	SliceID  string     `json:"slice_id"`
	TicketID *string    `json:"ticket_id"`
	State    string     `json:"state"`
	From     string     `json:"from"`
	Rest     store.Rest `json:"-"`
}

// NeedsIs reports whether the step stops for needs.
func (s Step) NeedsIs(needs string) bool { return s.Needs != nil && *s.Needs == needs }

// NeedsText is the step's needs, "" for none.
func (s Step) NeedsText() string { return Val(s.Needs) }

// StageText is the step's stage, "" for none.
func (s Step) StageText() string { return Val(s.Stage) }

// Next is the part of the next step a report repeats.
type Next struct {
	Action string  `json:"action"`
	Stop   bool    `json:"stop"`
	Needs  *string `json:"needs"`
	Reason string  `json:"reason"`
	Stage  *string `json:"stage"`
}

// NextOf is the part of s a report repeats.
func NextOf(s Step) Next {
	return Next{Action: s.Action, Stop: s.Stop, Needs: s.Needs, Reason: s.Reason, Stage: s.Stage}
}
