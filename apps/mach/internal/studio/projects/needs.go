package projects

import (
	"context"
	"encoding/json/jsontext"

	"mach/internal/cli"
	"mach/internal/refusal"
	"mach/internal/studio/shape"
	"mach/internal/studio/shape/tracker"
	"mach/internal/work"
)

// What moving and sharing a project needs that it does not call directly. This package is the top of Product
// Studio's parts (product < brief < shape < projects): it imports the product memory (internal/studio/product: its
// records, structural check and reference rewriter), the brief side (document and map checks), the hand-off record
// and GitHub (shape/handoff, shape/tracker), and Shape's reader of the project as GitHub holds it, and calls them.
// What is left here is another part's whole command, run with that part's own needs (marking ready, publishing,
// `slice take`, a refresh), and what is outside Product Studio. Each names the 0.38.1 function it stands for. A need
// nobody supplied refuses under NotJoined, naming the area, only when a command reaches it.

// NotJoined is the refusal code of a step that needs an area of mach not joined yet.
const NotJoined = work.NotJoined

func notJoined(area string) error {
	return refusal.Newf(NotJoined, "This step needs %s, which this program does not have yet.", area).
		Then("Run this step with MACH 0.38.1 until it is part of this program.")
}

// Needs is what this package needs that it does not call directly.
type Needs struct {
	// GitHub is Product Studio's GitHub. Nil: the real one, through gh.
	GitHub tracker.GitHub

	// Shipped is the shipped rules at the integration branch's local head (0.38.1: shipped.read through
	// studio.shipped). Nil: none could be read.
	Shipped func(ctx context.Context, project string) work.Shipped

	// SharedSliceIDs is the slice numbers taken where this computer's folders cannot see them: the specs on
	// origin/<main> as last fetched and every slice issue's ID through the ticket station; notes on what could not be
	// read, and whether origin's main was read (0.38.1: cell.shared_slice_ids and cell.shared_main_ref). Nil: none read.
	SharedSliceIDs func(c *cli.Call) (ids map[int]string, notes []string, originRead bool)

	// Ready is marking ready and publishing, for marking ready in one step what was ready in the old repository.
	Ready ReadyNeeds

	// Join is what taking the project from GitHub runs of shaping's commands.
	Join JoinNeeds
}

// ReadyNeeds is marking ready and publishing (shape's `slice ready`, brief's `principle publish` and `need publish`).
type ReadyNeeds struct {
	// MarkReady is studio.mark_ready (`slice ready`'s act, without what joining says first): the slice approved and
	// handed over, or a refusal. The answer is `slice ready`'s.
	MarkReady func(c *cli.Call, app bool, sliceID string) (shape.Answer, error)
	// PublishPrinciples is studio.publish_principles (`principle publish`'s act).
	PublishPrinciples func(c *cli.Call, app bool) error
	// PublishNeeds is needs.cmd_publish (`need publish`'s act).
	PublishNeeds func(c *cli.Call, app bool) error
}

// JoinNeeds is what taking the project from GitHub runs of shaping.
type JoinNeeds struct {
	// TakeSlice is studio.take_slice with the listing already read (found), shipped_ok and ours_only: one slice issue
	// opened here as `slice take` opens it; the answer is `slice take`'s.
	TakeSlice func(c *cli.Call, app bool, issue int, found *shape.Found, oursOnly bool) (shape.Answer, error)
	// Refresh is studio.refreshed after a join that took everything: the rest of a refresh from what found holds (what
	// changed on GitHub for what is here, the principles and needs someone else published, the builders' progress, the
	// requests), with joined, the join's own answer, standing for the join a refresh starts with. The answer is
	// refresh's.
	Refresh func(c *cli.Call, app bool, found *shape.Found, joined jsontext.Value) (shape.Answer, error)
	// RenumberEpic is studio.renumber("epic"): this person's epic, never saved, given the next free number with every
	// reference moved; the new ID.
	RenumberEpic func(c *cli.Call, epicID string) (string, error)
}
