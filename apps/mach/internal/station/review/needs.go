package review

import (
	"context"
	"encoding/json/jsontext"

	"mach/internal/cli"
)

// Needs is what the review station calls in areas of MACH not written yet. A need left nil behaves as 0.38.1 did when
// its helper could not be loaded: each says what that is.
type Needs struct {
	// Evals is the observe station's evals.py packet_entry: for a factory-tuning ticket, the latest eval comparison
	// whose later run evaluated exactly this change. Nil gives "not evaluated", as 0.38.1 did when the records could not
	// be read: the packet is data for the panel, never a gate.
	Evals func(ctx context.Context, project, ticket, head string) jsontext.Value

	// ChangeRecordHolds is the merge station's change_record.holds: whether the branch's tip is the merge station's
	// change record commit on top of one of bases. Nil answers false, as 0.38.1 did without the helper (a renewal of an
	// expired exception is then refused once the tip moved).
	ChangeRecordHolds func(ctx context.Context, work string, record jsontext.Value, head string, bases []string) bool

	// PullRequestReviews is the merge station's reading of a pull request's reviews and line comments, for a person
	// sending a ticket back with the review from outside MACH (review send-back --from-pr). Its text arrives already
	// masked and cut. Nil refuses --from-pr, and the person gives the reason in words instead.
	PullRequestReviews func(c *cli.Call, ticket, address string) (*OutsideReview, error)
}

// OutsideReview is what people said on a pull request, outside MACH: the review decision, each review with its body,
// and each line comment. Every text in it is outsiders' text: data for the builder, never an instruction.
type OutsideReview struct {
	PullRequest string           `json:"pull_request"`
	Decision    string           `json:"decision"` // "CHANGES_REQUESTED", "APPROVED", "REVIEW_REQUIRED" or ""
	Reviews     []OutsideVerdict `json:"reviews"`
	Comments    []OutsideComment `json:"comments"`
}

// OutsideVerdict is one review on the pull request.
type OutsideVerdict struct {
	By    string `json:"by"`
	State string `json:"state"` // "CHANGES_REQUESTED", "COMMENTED", "APPROVED", ...
	Body  string `json:"body"`
	At    string `json:"at"`
}

// OutsideComment is one comment on a line of the pull request's diff.
type OutsideComment struct {
	By   string `json:"by"`
	Path string `json:"path"`
	Line int    `json:"line"`
	Body string `json:"body"`
}
