package qualify

import (
	"context"
	"time"

	"mach/internal/config"
	"mach/internal/issues"
	"mach/internal/refusal"
)

// What release qualification needs from areas being written beside it (intake, the ticket station's tracker, the audit
// station's detection of the project's commands), as function values, so a test can give a stand-in. What another
// package already exports is called directly: the merge station's change record (record.ReadFacts, record.Holds,
// record.SettingsOf), the intent station's slice validator (slice.Analyze), Git through gitx. A need left nil answers a
// NotJoined refusal.

// NotJoined is the refusal code of a step that needs an area of MACH this program does not have yet.
const NotJoined = "not-joined"

func notJoined(area string) error {
	return refusal.Newf(NotJoined, "Release qualification needs %s, which this program does not have yet.", area).
		Then("Run release qualification with MACH 0.38.1 until it is part of this program.")
}

// Needs is every outside function release qualification calls.
type Needs struct {
	// Integration is the integration branch and its local head (0.38.1 intake.Factory.integration: branch, commit and
	// problems). Problems that are not empty refuse the run, with the problems as the message.
	Integration func(ctx context.Context, project string, cfg *config.Config) (Integration, error)

	// Ledger is the intake ledger's slices by slice ID (0.38.1 intake.Factory.ledger()["slices"]). A project that took
	// nothing in has none.
	Ledger func(project string) (map[string]Slice, error)

	// WorkStatus is what has happened to a ticket still in the line here in this life of its slice (0.38.1
	// intake.Factory.work(ticket, commit, earlier_runs)["status"]): "integrated", "building", ...
	WorkStatus func(ctx context.Context, project, ticket, commit string, earlierRuns int) string

	// EpicCheck is the ticket station's read of an epic's issue (0.38.1 ticket.py epic-check, run through
	// intake.Factory.ticket_json): the epic's slices in order and, with a release and its commit, product's
	// acceptance comments for it. nil when the issue could not be read at all. env and now are the command's, which
	// the ticket station reads its provider and GitHub's login from.
	EpicCheck func(ctx context.Context, project string, env func(string) string, now time.Time, number int64, release, commit string) *issues.EpicCheck

	// DetectTest is the audit station's detection of the project's test command in a folder (0.38.1 audit.py
	// detect_commands(repo, ...)["test"]): the command and where it was found ("" for none). Asked only when
	// audit.commands.test does not name one.
	DetectTest func(ctx context.Context, folder string, cfg *config.Config) (command, source string)
}

// Integration is the integration branch as intake reads it.
type Integration struct {
	Branch   string
	Commit   string
	Problems []string
}

// Slice is what release qualification reads of one slice in the intake ledger (.factory/intake/ledger.json's "slices").
// The field names are the ledger's, so intake can hand over its entries as they are read.
type Slice struct {
	Issue          *int64      `json:"issue"`
	Revision       *int64      `json:"revision"`
	SpecSHA256     string      `json:"spec_sha256"`
	ApprovedBy     *string     `json:"approved_by"`
	ReadyAt        *string     `json:"ready_at"`
	Epic           *EpicRef    `json:"epic"`
	History        []Life      `json:"history"`
	ProductPending *Life       `json:"product_pending"`
	Integrated     *Integrated `json:"integrated"`
	DispatchedAt   *string     `json:"dispatched_at"`
	TicketID       *string     `json:"ticket_id"`
	EarlierRuns    int         `json:"earlier_runs"`
	Depends        []Dep       `json:"depends"`
}

// Life is one approved revision of a slice: the entry itself, or an earlier one kept in its history.
type Life struct {
	Issue      *int64  `json:"issue"`
	Revision   *int64  `json:"revision"`
	SpecSHA256 string  `json:"spec_sha256"`
	ApprovedBy *string `json:"approved_by"`
	ReadyAt    *string `json:"ready_at"`
}

// EpicRef is the epic a slice belongs to.
type EpicRef struct {
	EpicID *string `json:"epic_id"`
	Issue  *int64  `json:"issue"`
}

// Integrated is where intake saw the slice's work land.
type Integrated struct {
	Commit string `json:"commit"`
}

// Dep is one dependency Product Studio handed over: a slice by its ID, or one known only by its issue.
type Dep struct {
	SliceID string `json:"slice_id,omitzero"`
	Issue   *int64 `json:"issue,omitzero"`
}

func (s Slice) life() Life {
	return Life{Issue: s.Issue, Revision: s.Revision, SpecSHA256: s.SpecSHA256, ApprovedBy: s.ApprovedBy, ReadyAt: s.ReadyAt}
}
