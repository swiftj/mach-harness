package belt

import (
	"context"

	"mach/internal/adr"
	"mach/internal/cli"
	"mach/internal/station/build"
	"mach/internal/station/review"
	"mach/internal/work"
)

// Needs is what the belt calls of the other parts of the Factory, written at the same time as this one, and of the
// stations whose needs internal/joined fills. A need left nil is either refused under work.NotJoined (where the belt
// cannot go on without it) or left out, as 0.38.1 went on when a helper could not be loaded (each says which).
type Needs struct {
	// Build and Review are the stations the belt hands work to in this process: lanes-start, lanes-join and
	// lanes-hand-back are the build station's lanes-open, join and hand-back; review-start and review-tally its start and
	// tally, with the seats named. nil refuses those commands under not-joined.
	Build  *build.Station
	Review *review.Station

	// Version is mach's own version, for which internal errors are offered for a report (fault.Unreported).
	Version string
	// Program is the path of the mach program, for `where`; "" says "mach".
	Program string

	// AlreadyLanded is intake.already_landed with intake.landed_message (M20): the sentence when this slice revision is
	// already on the main branch at one of refs, from another copy; "" when it is not. nil: not asked (0.38.1 always had
	// it; without it a second copy is not stopped before its merge, where the merge station asks the same).
	AlreadyLanded func(ctx context.Context, project, sliceID, specSHA256 string, refs []string) string

	// DependencyStanding is intake.Factory.dependency_standing: for each slice, whether the intake ledger knows it and
	// where it stands, read on ref ("" for the local main). nil, or an error: the build is not held by what cannot be
	// seen (0.38.1 the same).
	DependencyStanding func(c *cli.Call, slices []string, ref string) (map[string]Standing, error)

	// SyncStatus is intake.Factory.sync_status: the slices' issues are told what shipped or stopped, for work a person
	// drove here. nil: nothing is told (it stays queued for the next pull).
	SyncStatus func(c *cli.Call)
	// TellAmendments is intake.Factory.tell_amendments for one ticket. nil: told on the next pull instead.
	TellAmendments func(c *cli.Call, ticket string)
	// TakenElsewhere is intake's Line.TakenElsewhere for a ticket a person named: whether another engineer's Factory has
	// claimed or moved the ticket's slice, by its issue, since this copy last moved; or a line saying that could not be
	// looked up. At most one read of the issue. Asked only on a person's word, never by a supervised execution or a
	// routine call. nil, or a nil answer: nothing is said.
	TakenElsewhere func(c *cli.Call, ticket string) *Elsewhere
	// ReleaseHolds is run.py release_holds: the supervisor's attempt count and hold for these tickets cleared under the
	// intake lock after a person's start (a hold for its risk tier, or a merge or cleanup of unknown outcome, stays). nil:
	// left for factory resume --retry.
	ReleaseHolds func(c *cli.Call, tickets []string)

	// TrustedAnswers is act.trusted_answers with act.answers_path: the file holding a person's written answers to the
	// spec's open questions, when decide do recorded its hash for this spec; "" when there is none. nil: none.
	TrustedAnswers func(project, ticket, specSHA256 string) string

	// StopExecution is the supervisor's stop for one execution (supervisor.stop_executions), recorded as taken over by a
	// person: the IDs it ended. nil: the station gates still stop the worker, and the person is told so.
	StopExecution func(c *cli.Call, executionID, reason string) ([]string, error)
	// Wake is activation.wake_note: a running supervisor looks again now. nil: it looks at its next pass.
	Wake func(c *cli.Call, event string)
	// Alive is executor.alive on the supervisor's machine: whether pid is still the wrapper of this execution. For
	// StoppedHolders. nil: an execution the ledger records as running counts as running.
	Alive func(ctx context.Context, pid *int, executionID string) bool
	// CannotStart is executor.read_cannot_start: why no Factory execution can start on this machine, since when, and the
	// tickets it gave back; nil when it can. nil need: the status says nothing about it.
	CannotStart func(project string) *CannotStart

	// TimeLines is timing.facts' lines for a building or built ticket (its time on tests, the estimate, each struggling
	// task, the waiting). nil: no lines.
	TimeLines func(ticketDir string) ([]string, error)
	// Waiting is timing.waiting: the seconds of a ticket's elapsed time that were waiting, and timing.span's words for
	// them. nil: not said.
	Waiting func(ticketDir string) (seconds float64, words string, ok bool)
	// LanesWaiting is timing.lanes_waiting on the ticket's build.json: why its lanes wait for a builder's place. nil: not
	// said.
	LanesWaiting func(ticketDir string) string
	// LanesLine is explain.lanes_line: one sentence about a build's lanes for the digest. nil: not said.
	LanesLine func(ticketDir string) string
	// NotifyWait is notify.Notifier.wait: a headless step that stopped for a person tells the channels on for this
	// machine, once per wait. nil: nothing is sent.
	NotifyWait func(c *cli.Call, ticket, stage, needs string)

	// RulesChanged is cell.py rules_changed (M15): principles, policy packs and shipped rules that changed after the
	// ticket's spec answered them, one line each. cache is shared across one status. nil: not flagged.
	RulesChanged func(c *cli.Call, t *work.Ticket, cell *work.Cell, cache map[string]any) []string

	// Baseline is the ADR baseline's drafting (baseline.py and documents.py), for `adr new --baseline` and
	// `--document-decision` and the needs `adr list` and `adr overview` show. nil: those refuse under not-joined, and
	// adr list leaves the serves flags out.
	Baseline *BaselineNeeds
}

// BaselineNeeds is what `adr` reads of the ADR baseline and the published technical needs and designs.
type BaselineNeeds struct {
	// Draft is the evidence, the open points and the applies-to for a draft of a required topic (topic) or of another
	// decision the technical documents make (decision, 0 for none): baseline.py baseline_evidence with documents.py.
	Draft func(c *cli.Call, topic string, decision int) (*Drafted, error)
	// Recorded is record_baseline_draft and record_documents_draft: the draft written as id in file.
	Recorded func(c *cli.Call, topic string, decision int, id, file string, d *Drafted) error
	// PublishedNeeds is baseline.published_needs at commit: every published technical need, and a problem reading them
	// ("" for none).
	PublishedNeeds func(ctx context.Context, project, commit string) (needs []adr.Need, problem string)
	// OverviewNeeds is baseline.active_needs of the published needs (redacted), as the overview lists them.
	OverviewNeeds func(ctx context.Context, project, commit string) []adr.OverviewNeed
	// OverviewFacts is what the overview's read form shows of the published needs and designs (run.py overview_view):
	// needs, needs_published, needs_problem, designs and designs_problems. nil: left out.
	OverviewFacts func(ctx context.Context, project, commit string) map[string]any
}

// Drafted is what a baseline draft lists.
type Drafted struct {
	Evidence   []string `json:"evidence"`
	OpenPoints []string `json:"open_points"`
	AppliesTo  []string `json:"applies_to"`
}

// Standing is where a slice a ticket depends on stands, as the intake ledger sees it.
type Standing struct {
	Known      bool    `json:"known"`
	Integrated bool    `json:"integrated"`
	Parked     bool    `json:"parked"`
	Status     string  `json:"status"` // "active", "merged-unverified", "abandoned", ...
	Stage      string  `json:"stage"`
	TicketID   *string `json:"ticket_id"`
}

// Elsewhere is another engineer's Factory on this ticket's slice, as the slice's issue says: the account whose claim
// holds it now (a GitHub account, which the issue shows to everyone; never a holder token), when it claimed, its last
// activity and where its copy stands. Unknown says why the issue could not be read, when it could not. Words is the
// warning, said first.
type Elsewhere struct {
	SliceID   string `json:"slice_id"`
	Issue     *int   `json:"issue"`
	By        string `json:"by,omitzero"`
	At        string `json:"at,omitzero"`
	ActiveAt  string `json:"active_at,omitzero"`
	Stage     string `json:"stage,omitzero"`
	TakeOver  bool   `json:"take_over,omitzero"`
	MovedHere string `json:"moved_here,omitzero"`
	Unknown   string `json:"unknown,omitzero"`
	Words     string `json:"words"`
}

// CannotStart is why no Factory execution can start on this machine.
type CannotStart struct {
	Why       string   `json:"why"`
	At        string   `json:"at"`
	GivenBack []string `json:"given_back"`
}

// NotJoined refuses a command whose part of the Factory is not in this program yet.
func notJoined(area string) error { return work.NotJoinedIn(area) }
