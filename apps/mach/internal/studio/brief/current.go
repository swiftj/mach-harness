package brief

import (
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
		return nil, refusal.Newf(product.CodeIDInvalid, "'%s' is not an epic. Name it as EPIC-NNN or by its issue number.", cutText(given, 40))
	}
	if e.n.EpicCurrent == nil {
		return nil, notJoined("the Factory's view of merged work (run/scripts/current.py)")
	}
	return e.n.EpicCurrent(e.c, wanted)
}
