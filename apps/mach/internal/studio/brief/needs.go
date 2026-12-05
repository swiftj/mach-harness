package brief

import (
	"context"
	"encoding/json/jsontext"

	"mach/internal/cli"
	"mach/internal/refusal"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/handoff"
	"mach/internal/studio/shape/tracker"
	"mach/internal/work"
)

// What the brief side of Product Studio needs from outside it, as function values. The hand-off and its ledger
// (shape/handoff), GitHub (shape/tracker) and the request cache (shape/requests) sit below this package and are called
// directly; what is left here goes up the packages' order (shaping: internal/studio/shape; moving a project:
// internal/studio/projects) or outside Product Studio (the Factory's shipped rules and how an epic works today).
// internal/studio's join_brief.go supplies them; a test gives stand-ins.
//
// A need left nil is handled the way 0.38.1 handled that area having nothing to say where that is what an empty area
// means (no import: nothing reserved; no shipped specs read: an empty list with a note), and refuses under not-joined
// where the answer would otherwise be wrong (a slice made from an idea, a project on GitHub, how an epic works today).

// NotJoined is the refusal code of a step that needs an area of Product Studio this program does not have yet.
const NotJoined = work.NotJoined

func notJoined(area string) error {
	return refusal.Newf(NotJoined, "This step needs %s, which this program does not have yet.", area).
		Then("Run this step with MACH 0.38.1 until it is part of this program.")
}

// Needs is every outside function the brief side calls.
type Needs struct {
	// Shipped is the shipped rules at the integration branch's local head (0.38.1 shipped.read through studio.py
	// Studio.shipped): never fails; what cannot be read is an empty list and a note. Nil: an empty list, noted.
	Shipped func(ctx context.Context, project string) work.Shipped

	// EpicCurrent is how an epic works today, compiled from the slices merged on this computer's copy of the
	// integration branch (0.38.1: skills/run/scripts/current.py, through studio.py cmd_epic_current). epic is
	// "EPIC-NNN" or an issue number, already checked. Nil refuses not-joined.
	EpicCurrent func(c *cli.Call, epic string) (EpicNow, error)

	// GitHub is Product Studio's GitHub. Nil: the real one, through gh.
	GitHub tracker.GitHub

	// ProjectOnGitHub is from_github.read for `project init`: what GitHub holds for this repository's project. When it
	// holds a project MACH can read, the whole of it is brought in (join.join, then studio.py refreshed) and Taken is
	// joining's answer. Called only when the shared remote is on GitHub; nil refuses not-joined there.
	ProjectOnGitHub func(c *cli.Call, app bool) (*ProjectRead, error)

	// IdeaField and IdeaProblems are shape_route.resume_field and shape_route.slice_problems: for a slice made from an
	// idea, the brief fenced as the product manager's earlier words (the answer's "idea" member, as a JSON object), and
	// what its why leaves out. Nil refuses not-joined for a slice that serves an idea.
	IdeaField    func(c *cli.Call, s *product.Slice, app bool) (jsontext.Value, error)
	IdeaProblems func(c *cli.Call, s *product.Slice) ([]string, error)

	// Import is what an unfinished or finished import of a project archive holds (project_import.py).
	Import ImportNeeds

	// StatusParts is what shaping and moving a project add to status: ideas by stage (shape.status_field) and ideas
	// whose save stopped part way (shape.not_saved), an import stopped part way (import_not_saved, import_waiting), and
	// joining's notes (ideas_on_github, from_github). Nil adds nothing.
	StatusParts func(c *cli.Call, app bool) (*StatusParts, error)
}

// ImportNeeds is project_import.py's part. shipped is the shipped rules' IDs (SLICE-NNN/ID).
type ImportNeeds struct {
	// Pending is pending_rules: the rules (SLICE-NNN/ID) of slices that came with this one from another repository,
	// that it depends on and that have not shipped here yet. Nil: none.
	Pending func(project, sliceID string, shipped []string) []string
	// NotAssessedProblems is not_assessed_problems: the 'Not assessed' principle rows of a spec no import wrote. Nil:
	// no import wrote any, so every such row is a problem.
	NotAssessedProblems func(project, sliceID string, rows []NotAssessedRow) []string
	// NotAssessedReady is not_assessed_ready: (slice, principle) pairs an import says were ready before the principle
	// came. Nil: none.
	NotAssessedReady func(project string) map[[2]string]bool
	// WaitingOn is waiting_on: the slices a small change brought in waits for. Nil: none.
	WaitingOn func(project, sliceID string, shipped []string) []string
}

// NotAssessedRow is a spec's Not assessed row as an import's record is checked against it: the principle, how it
// came (principle_came or slice_came), the project it came from and the day.
type NotAssessedRow struct {
	ID, How, Project, Day string
}

// ProjectRead is what GitHub holds for this repository's project (from_github.read).
type ProjectRead struct {
	Checked    bool   // GitHub was read
	Connected  bool   // the shared remote is on GitHub
	NoGH       bool   // the GitHub tool is not installed
	Problem    string // why GitHub could not be read
	Repository string
	// Taken is joining's answer when a readable project on GitHub was brought in instead (its warned and in_words
	// lines, principles_taken and needs_taken among them); TakenIssue is that project's issue.
	Taken      jsontext.Value
	TakenIssue int
	// Projects are the open project issues, oldest first.
	Projects []handoff.ProductItem
}

// StatusParts is what other areas add to status.
type StatusParts struct {
	Fields   map[string]jsontext.Value // merged into the answer (ideas, ideas_on_github, from_github, ...)
	NotSaved []NotSaved                // after the brief side's own, in this order
	First    []Action                  // next actions that come before every other (import_waiting)
}

// NotSaved is one thing not yet where it is kept.
type NotSaved struct {
	Kind   string  `json:"kind"`
	Target *string `json:"target"`
	Text   string  `json:"text"`
}
