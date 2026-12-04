package brief

import (
	"fmt"
	"mach/internal/work"
	"regexp"
	"strings"

	"mach/internal/refusal"
	"mach/internal/studio/product"
)

var issueNumberRE = regexp.MustCompile(`^[0-9]+$`)

// cmdEpicCurrent is how an epic works today (M13 C), compiled from the slice specs on this computer's copy of the
// integration branch: local Git objects only, no GitHub, nothing saved. The epic is named as EPIC-NNN or by its
// issue number (with or without #). 0.38.1: studio.py cmd_epic_current; the compiling is the run skill's current.py.
func cmdEpicCurrent(e *env) (any, error) {
	given := e.c.Arg(0)
	wanted := strings.TrimLeft(strings.TrimSpace(given), "#")
	switch {
	case issueNumberRE.MatchString(wanted):
	case product.EpicRE.MatchString(strings.ToUpper(wanted)):
		wanted = strings.ToUpper(wanted)
	default:
		return nil, refusal.Newf(product.CodeIDInvalid, "'%s' is not an epic. Name it as EPIC-NNN or by its issue number.", work.Cut(given, 40))
	}
	if e.n.EpicCurrent == nil {
		return nil, notJoined("the Factory's view of merged work (run/scripts/current.py)")
	}
	now, err := e.n.EpicCurrent(e.c, wanted)
	if err != nil {
		return nil, err
	}
	if now.Commit == "" {
		problems := now.Problems
		if len(problems) == 0 {
			problems = []string{"No integration branch was found in this repository."}
		}
		return nil, refusal.New("no-integration-branch", e.say(strings.Join(problems, " "),
			"Nothing has been merged on this computer yet, so there is no shipped work to show."))
	}
	note := e.say(fmt.Sprintf("This shows what is merged on this machine's copy of the integration branch (%s at %s), "+
		"which may be behind GitHub. The slices are the authority.", now.Branch, work.Cut(now.Commit, 12)),
		"This shows the work merged on this computer, which may be behind GitHub. The slices are the authority.")
	var epicID any
	switch {
	case now.EpicID != "":
		epicID = now.EpicID
	case !issueNumberRE.MatchString(wanted):
		epicID = wanted
	}
	notes := now.Notes
	if notes == nil {
		notes = []string{}
	}
	var epic any
	if now.Epic != nil {
		epic = now.Epic
	}
	return Answer{"epic_id": epicID, "branch": now.Branch, "commit": now.Commit, "note": note, "epic": epic, "notes": notes,
		"factory_authorized": false}, nil
}

// EpicNow is the Factory's view of one epic at this computer's copy of the integration branch: the branch and its
// commit ("" with the problems when there is none), the epic's view (nil when no epic matched) and its ID, and notes on
// what could not be read.
type EpicNow struct {
	Branch, Commit string
	Problems       []string
	EpicID         string
	Epic           any
	Notes          []string
}
