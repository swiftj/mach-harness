package intake

import (
	"context"
	"encoding/json/jsontext"

	"mach/internal/cli"
	"mach/internal/issues"
	"mach/internal/work"
)

// What intake needs from the parts of the Factory written at the same time as it (the belt's routing sheet, the
// supervisor and its hand-over, decide) and from the intent station's commands, as function values. internal/joined
// fills them; a test gives stand-ins. A need left nil refuses under work.NotJoined where it is used, unless its comment
// says what is done without it.

// Step is a ticket's next step as the routing sheet names it.
type Step struct {
	Action string // the next action; "stop" when a person is needed or nothing is left
	Stop   bool
	Needs  string // what a stop waits for: "person", "dependency", "nothing", ...
	Reason string
	Stage  string
}

// Needs is every outside function intake, pull and the schedule call.
type Needs struct {
	// NextStep is run.py next_step(project, ticket, headless): a ticket's next step, read only. Nil: every ticket reads as
	// having no next step known, and the plan says nothing of what it waits for.
	NextStep func(ctx context.Context, project, ticket string, headless bool) Step

	// CheckIntent is the intent station's cell.check_intent(path, header_fields): the problems of an intent.md (a slice's
	// why), checked with the header fields given. Nil: no slice is accepted (refused under not-joined).
	CheckIntent func(path string, header []string) []string

	// OpenTicket is `cell.py open <ticket> --title T [--branch B]` (the intent station's open): the ticket's folder and
	// working copy, made or found. It answers the working copy's folder and the path of the ticket's intent.md.
	OpenTicket func(c *cli.Call, ticket, title, branch string) (workdir, intentPath string, err error)

	// Finalize is `cell.py finalize <ticket> --spec <relative> --from-studio <slice>`: the intent station's gate on the
	// spec written into the ticket. A refusal comes back as the error, its words as the station said them.
	Finalize func(c *cli.Call, ticket, specRelative, fromStudio string) error

	// HandOver is activation.HandOver: the Factory on this machine as pull hands a batch to it (the supervisor's area),
	// working through pull's own line l, so what it writes while pull holds the intake lock goes through that hold. Nil,
	// or a nil answer: every batch runs here, in the conversation, and pull says so.
	HandOver func(c *cli.Call, l *Line, here bool) HandOver

	// NeedsYou is decide's list of tickets waiting for a person (run.py needs_you), each as `decide --json` gives it.
	// Nil: the list is empty.
	NeedsYou func(c *cli.Call) []jsontext.Value

	// FreshRounds is run.py fresh_rounds: a person's start gives each ticket a fresh set of rounds, and one stopped for its
	// rounds carries on. start is "factory" for pull, "ticket" for a person naming tickets. Nil: nothing is reset.
	FreshRounds func(c *cli.Call, tickets []string, start string) Fresh

	// ExecutionScope is run.py execution_scope: the ticket a supervised Factory execution runs for, "" outside one. An
	// execution the intake ledger does not record may work on no ticket: refused. Nil: a set MACH_EXECUTION_ID counts as
	// an execution for no ticket in particular.
	ExecutionScope func(c *cli.Call) (string, error)

	// StoppedHolders is run.py stopped_execution_holders: the claim holders of a ticket's executions known to have ended.
	StoppedHolders func(c *cli.Call, ticket string) []string

	// BeltPlace is run.py belt_place: what the belt workflow starts with (added to workflow_args). Nil: nothing added.
	BeltPlace func(c *cli.Call) map[string]any

	// PersonDriving is run.py person_driving: whether a person drives this conversation (not a supervised execution).
	// Nil: true unless MACH_EXECUTION_ID is set.
	PersonDriving func(c *cli.Call, holder string) bool

	// OutdatedApps is run.py outdated_apps: a person's pull stops this project's browser apps that run an older release,
	// and says so in one line each. Nil: nothing is replaced.
	OutdatedApps func(c *cli.Call) []string

	// OpenTickets is the belt's list of open tickets on this machine (every ticket with a folder, and every local ticket
	// not closed), for `mach progress`. Nil: the tickets that have a folder.
	OpenTickets func(c *cli.Call) []string

	// Tickets is the ticket station the intake files and reads slices through. Nil: issues.New().
	Tickets *issues.Station
}

// HandOver is the Factory on this machine, as pull hands a batch to it (activation.HandOver).
type HandOver interface {
	// Ready is "" when the batch may be handed over, else why not in one sentence.
	Ready() string
	// Take writes the authorization the first time.
	Take() error
	// Owner is who owns what is dispatched to the Factory ("supervisor").
	Owner() string
	// Authorize answers the supervisor's authorization for a dispatch shown the plan.
	Authorize(plan *Plan) (bool, string)
	// Reown gives the slices of tickets in the line to the supervisor.
	Reown(slices []string) error
	// CarryOn starts or wakes the supervisor after the lock is let go: "supervisor", "pid", "already_running",
	// "in_words" and the rest, as the report's factory part takes them.
	CarryOn() map[string]any
	// Running is what is said of a running Factory that was handed nothing this time; nil for none.
	Running() map[string]any
	// CannotStart is why no Factory execution can start on this machine; "" when one can.
	CannotStart() string
	// CameBack is the tickets the Factory gave back because it could not start them.
	CameBack() []string
	// Executing is the tickets an execution is working on now.
	Executing() []string
	// FirstTime: this pull wrote the authorization for the first time.
	FirstTime() bool
	// Lifted is the sentence said when a person's pull lifted "observe" on this machine; "" otherwise.
	Lifted() string
}

// Fresh is what fresh_rounds did.
type Fresh struct {
	Said      []string
	Reset     []string
	CarriedOn []string
	// Words is run.py fresh_words: the lines pull puts first in its words, said once pull knows where each ticket that had
	// used all its rounds really carries on (carrying: ticket -> "factory" or "here"). Nil: none.
	Words func(carrying map[string]string) []string
}

func (n *Needs) nextStep(ctx context.Context, project, ticket string, headless bool) Step {
	if n.NextStep == nil {
		return Step{}
	}
	return n.NextStep(ctx, project, ticket, headless)
}

func (n *Needs) tickets() *issues.Station {
	if n.Tickets != nil {
		return n.Tickets
	}
	return issues.New()
}

// runSkill is how the run skill is invoked, and workflow the belt workflow's name, where the command runs: mach-belt
// in a person's conversation, mach:belt inside a supervised execution (work.Names).
func (n *Needs) runSkill(getenv func(string) string) string {
	return work.NamesFor(getenv).Skill("run")
}

func (n *Needs) workflow(getenv func(string) string) string { return work.NamesFor(getenv).Workflow() }

// scope is the ticket a supervised execution runs for, and whether this runs inside one; err refuses an execution the
// intake ledger does not record.
func (n *Needs) scope(c *cli.Call) (string, bool, error) {
	if n.ExecutionScope != nil {
		s, err := n.ExecutionScope(c)
		return s, s != "" || c.Env(work.ExecutionEnv) != "", err
	}
	return "", c.Env(work.ExecutionEnv) != "", nil
}
