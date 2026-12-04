package work

import (
	"os"
	"strings"
	"testing"

	"mach/internal/config"
)

// From tests/test_cell.py (HandOffTest): the product manager's draft of a handed-over slice is the same slice.
func TestHandOffIsOneSlice(t *testing.T) {
	t.Parallel()
	p := project(t)
	p.Write(".factory/studio/draft/specs/slices/SLICE-001-allow-list-access.md", testSpec)
	groom(t, p)
	msg, _ := p.Mach("intent", "finalize", "LOCAL-001", "--spec", "specs/slices/SLICE-001-invite-teammate.md", "--no-commit").Refused("spec-invalid")
	if !strings.Contains(msg, "SLICE-001 is already used by SLICE-001-allow-list-access.md") {
		t.Error(msg)
	}
	p.Mach("intent", "finalize", "LOCAL-001", "--spec", "specs/slices/SLICE-001-invite-teammate.md", "--from-studio", "SLICE-002").Refused("spec-invalid")
	p.Mach("intent", "finalize", "LOCAL-001", "--spec", "specs/slices/SLICE-001-invite-teammate.md", "--from-studio", "../x").Refused("slice-id-invalid")
	answerOf(p.Mach("intent", "finalize", "LOCAL-001", "--spec", "specs/slices/SLICE-001-invite-teammate.md", "--from-studio", "SLICE-001"))
}

// From tests/test_spec_amend.py (CheckPlanGateTest): a decision that changed nothing in the spec is carried by the plan.
func TestCheckPlanClearsAnUnusedDecision(t *testing.T) {
	t.Parallel()
	p := project(t)
	tk := studioTicket(t, p)
	answerOf(p.Mach("intent", "amend-open", "LOCAL-001", "--by", "Dana Smith", "--words", "Name the button Invite."))
	os.WriteFile(tk.Path("plan.md"), []byte(testPlan), 0o644)
	got := answerOf(p.Mach("intent", "check-plan", "LOCAL-001"))
	if got["amendment_cleared"] == nil || cellOf(t, tk).AmendmentOpen != nil {
		t.Errorf("%v", got)
	}
}

// From tests/test_cell_lanes.py (MaxLanesTest).
func TestMaxLanes(t *testing.T) {
	t.Parallel()
	p := project(t)
	tk := ticket(t, p, "LOCAL-001")
	if MaxLanes(tk) != config.Default().Build.MaxLanes {
		t.Error("default")
	}
	p.Write(".factory/config.json", `{"build": {"max_lanes": 1}}`)
	if MaxLanes(tk) != 1 {
		t.Error("1")
	}
	p.Write(".factory/config.json", `{"build": {"max_lanes": true}}`)
	if MaxLanes(tk) != config.Default().Build.MaxLanes {
		t.Error("true is not a number")
	}
}
