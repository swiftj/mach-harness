package review

import (
	"context"
	"encoding/json/jsontext"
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

	// SkillDir is the folder of the installed review skill (its references/ hold the reviewer brief and checklists),
	// for the seats' prompts. Nil is the project install's .claude/skills/mach-review. Written by the setup area.
	SkillDir func(project string) string

	// Mach is the command line a reviewer runs to submit, named in its prompt. Nil is the project's .factory/bin/mach.
	Mach func(project string) string
}
