package decide

import (
	"encoding/json/jsontext"

	"mach/internal/cli"
	"mach/internal/factory/decide/explain"
	"mach/internal/factory/decide/notify"
	"mach/internal/factory/decide/report"
	"mach/internal/store"
	"mach/internal/work"
)

// Needs is what this area calls in the other parts of the Factory, written apart (0.38.1 skills/run/scripts), and in
// mach's own command tree. internal/joined fills it from the real packages; a test gives stand-ins. A need nobody
// supplied refuses under work.NotJoined where it is needed, or is left out where 0.38.1 went on without it.
type Needs struct {
	// NextStep is the belt's next step for one ticket, for a person and never headless (0.38.1 run.py next_step(project,
	// ticket, False)), as explain.Step. Required by decide, decide do, explain and park.
	NextStep func(c *cli.Call, ticket string) (explain.Step, error)

	// Resolve is the ticket a person typed, as the Factory resolves it (0.38.1 run.py resolve_ticket with
	// known_tickets: "14" or "#14" names the ticket whose number it is), and what was typed when it differed. Nil: what
	// was typed is the ticket's ID.
	Resolve func(c *cli.Call, typed string) (id string, err error)

	// HeldBy is who holds a fresh claim on the ticket's current step, in a sentence, or "" when nobody does or the holder
	// was a Factory execution that has stopped (0.38.1 run.py held_by_worker). Nil: every fresh claim counts.
	HeldBy func(c *cli.Call, ticket string) string

	// FactoryRun reports whether the fresh claim on the ticket's step is a supervised execution's (0.38.1 run.py
	// held_by_factory_run), for what "Take it over" says. Nil: it is not.
	FactoryRun func(c *cli.Call, ticket string) bool

	// TakeOver takes the ticket's step from the worker that holds it, for a person (0.38.1 run.py decide_take_over: the
	// take-over `next` makes for a person who names the ticket). toFactory: the person said the Factory carries the
	// ticket on afterwards. It refuses, changing nothing, when the step could not be taken. Nil: an option that takes a
	// step over refuses under not-joined.
	TakeOver func(c *cli.Call, ticket, by, via string, toFactory bool) (*TookOver, error)

	// CarryOn wakes the Factory supervisor for this project, or starts one when start is true, and gives it the ticket a
	// person just released (0.38.1 activation.carry_on, started_by "decide"). Nil: no supervisor runs here, and the
	// answer says that /mach <ticket> carries it on.
	CarryOn func(c *cli.Call, ticket string, start bool) (*Going, error)

	// ReleaseHold removes the supervisor's hold on the ticket (the intake ledger's supervisor.parked entry) and its
	// attempt count, under the intake lock; with announce, it writes the factory.resumed event `factory resume --retry`
	// writes (0.38.1 act.unpark). removed is whether a hold was there. Nil: a hold that is there is said, with how to lift it.
	ReleaseHold func(c *cli.Call, ticket string, announce bool) (removed bool, err error)

	// RecordAnswers records, in the intake ledger under its lock, the SHA-256 of a person's answers file (0.38.1
	// act.write_answers: ledger decisions.answers[ticket]). Grooming trusts the file only with that digest. Nil: answers
	// are refused under not-joined.
	RecordAnswers func(c *cli.Call, ticket string, entry AnswersEntry) error

	// AskProduct posts the contract engineer's question on the slice's issue for the product manager (0.38.1
	// intake.Factory.ask_product). Nil: the next pull posts it.
	AskProduct func(c *cli.Call, ticket string) (*Asked, error)

	// TellAmendments tells the product manager, on the slice's issue, of the ticket's amendments not told yet (0.38.1
	// intake.Factory.tell_amendments). Nil: the next pull tells them.
	TellAmendments func(c *cli.Call, ticket string) (jsontext.Value, error)

	// LiftInterrupted lifts the stop after agents that kept ending on errors outside the work (0.38.1
	// pickup.carry_on). Nil: "Carry on" refuses under not-joined.
	LiftInterrupted func(c *cli.Call, ticket, by string) error

	// FactoryOn reports whether the Factory works on this machine for this project (0.38.1 policy.running(policy.read)):
	// then the banner is on by default. Nil: it does not.
	FactoryOn func(project string) bool

	// DoctorChecks is the doctor's checks on this machine, as (name, state) pairs (0.38.1 doctor.diagnose), for a
	// report. Nil or failing: the report says the doctor could not be run.
	DoctorChecks func(c *cli.Call) ([][2]string, error)

	// RulesChanged is the intent station's lines on principles, policy packs and shipped rules that changed after the
	// ticket's spec answered them (0.38.1 cell.py rules_changed), for a digest. Nil: the lines are left out.
	RulesChanged func(c *cli.Call, ticket string) []string

	// Landed is the tickets cleanup closed out as merged and kept a way back for (cleanup.Landed), newest first, at most
	// limit: a person can still send one back with a review. It reads files only, never Git. Nil: only merged tickets whose
	// folder is here are listed under "landed".
	Landed func(project string, limit int) []LandedTicket

	// Station runs one command of mach's own tree in this process, as `mach <argv...>` would and with that station's
	// own gates, and returns its answer (0.38.1 act.station_runner). Every option a person chooses is carried out
	// through it. InTree makes it from the tree. Nil: decide do refuses under not-joined.
	Station func(c *cli.Call, argv ...string) (any, error)

	// Machine is the machine notifications are sent from; the zero Machine is this one (notify.System).
	Machine *notify.Machine

	// GH runs the GitHub command-line program for a report; nil finds gh on PATH.
	GH report.Runner

	// Version is mach's own version, for a report of a problem with no internal error recorded.
	Version string
}

// TookOver is what a take-over did (0.38.1 decide_take_over's answer).
type TookOver struct {
	Taken      bool     `json:"taken"`
	Step       *string  `json:"step"`
	Since      *string  `json:"since"`
	FactoryRun bool     `json:"factory_run"`
	Other      string   `json:"other"` // one sentence about what happened to the other worker
	Said       []string `json:"said"`  // any further sentences (files kept aside)
}

// LandedTicket is a ticket cleanup closed out as merged with a way back kept, and when it was closed out.
type LandedTicket struct {
	TicketID string
	At       string
}

// Going is what the Factory supervisor did with a released ticket (0.38.1 activation.carry_on's answer).
type Going struct {
	Supervisor     string         `json:"supervisor"` // "started", "woken" or "none"
	Pid            *int           `json:"pid"`
	WhyNot         *string        `json:"why_not"`
	Lifetime       *string        `json:"lifetime"` // "session" or "background"
	Given          []string       `json:"given,omitzero"`
	NotGiven       []NotGiven     `json:"not_given,omitzero"`
	AlreadyRunning jsontext.Value `json:"already_running,omitzero"`
}

// NotGiven is a ticket the supervisor was not given, and why.
type NotGiven struct {
	TicketID string `json:"ticket_id"`
	Why      string `json:"why"`
}

// Asked is what posting a question for the product manager did.
type Asked struct {
	Posted     bool       `json:"posted"`
	Issue      *int       `json:"issue,omitzero"`
	Repository string     `json:"repository,omitzero"`
	URL        string     `json:"url,omitzero"`
	Problem    string     `json:"problem,omitzero"`
	Rest       store.Rest `json:"-"`
}

// AnswersEntry is what the intake ledger keeps of a person's answers: the file's digest, who, from where and when.
type AnswersEntry struct {
	SHA256 string `json:"sha256"`
	By     string `json:"by"`
	Via    string `json:"via"`
	At     string `json:"at"`
}

// runSkill and intentSkill are the run and intent skills' commands as mach install puts them in the project.
func (n *Needs) runSkill() string { return "/mach" }

func (n *Needs) intentSkill() string { return "/mach-intent" }

func (n *Needs) machine() notify.Machine {
	m := notify.System()
	if n.Machine != nil {
		m = *n.Machine
	}
	if m.FactoryOn == nil {
		m.FactoryOn = n.FactoryOn
	}
	return m
}

func notJoined(what string) error { return work.NotJoinedIn(what) }
