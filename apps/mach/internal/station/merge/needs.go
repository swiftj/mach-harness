package merge

import (
	"context"

	"mach/internal/cli"
	"mach/internal/work"
)

// What the merge station needs from areas of MACH being written at the same time as it, as function values, as
// work/needs.go does. internal/joined fills them from the real packages; a test gives stand-ins. A need left nil
// answers work.NotJoined where 0.38.1 refused because the other station could not be loaded, and is done without
// where 0.38.1 went on without it (each comment says which).

// Needs is every outside function the merge station calls.
type Needs struct {
	// ParsePlan is the build station's parse_plan: a plan's tasks and its file touch map (file -> task IDs). The merge
	// reads it to know which files are the ticket's when a test fails with main merged in. Nil: the ticket's own diff
	// alone says which files are its (0.38.1 when build.py could not be loaded).
	ParsePlan func(ctx context.Context, project, text string) ([]work.PlanTask, map[string][]string, error)

	// AlreadyLanded is the Factory's intake.already_landed: where this slice revision's approved spec (by the SHA-256
	// of its text without MACH's header line) is already on one of refs, or nil. Nil need: a ticket from Product Studio
	// is refused under not-joined before anything is merged (0.38.1 refused it under landed-unknown).
	AlreadyLanded func(ctx context.Context, project, sliceID, specSHA256 string, refs []string) (*Landed, error)

	// SpecSHA256 is intake.text_sha(intake.without_header(text)): a spec's SHA-256 as intake takes it, which the change
	// record's facts carry for release qualification. Nil: the facts say null (0.38.1 when intake could not be loaded).
	SpecSHA256 func(text string) string

	// SharedSliceIDs is cell.py shared_slice_ids: the slice numbers the project's GitHub holds, read when a person's
	// merge gives a slice the next free number. Nil: that renumbering is refused under not-joined.
	SharedSliceIDs func(c *cli.Call) ([]int, error)
}

// Landed is where a slice revision already is on the main branch: the ref, the spec's path and the commit that first
// brought it there ("" when Git could not say).
type Landed struct {
	Ref    string `json:"ref"`
	Path   string `json:"path"`
	Commit string `json:"commit"`
}
