package policy

import (
	"slices"
	"testing"

	"mach/internal/factory/supervise/executor"
)

// 0.38.1's tests/test_security_exception.py::UnattendedTest (the policy's part): recording a security exception adds nothing an
// unattended execution may use, and naming who may grant one weakens nothing the supervisor checks.

// The consented tool list is the base list and MACH's one program; 0.38.1's "Bash(python3 *)" became that program's
// rule when the stations became one program (the owner's change).
func TestTheConsentedToolListIsUnchanged(t *testing.T) {
	t.Parallel()
	base := []string{"Workflow", "Skill", "Agent", "Read", "Write", "Edit", "Glob", "Grep",
		"Bash(git status *)", "Bash(git log *)", "Bash(git diff *)", "Bash(git show *)"}
	if got := DefaultTools(""); !slices.Equal(got, base) {
		t.Errorf("without a project: %v", got)
	}
	if got := DefaultTools("/p"); !slices.Equal(got, append(slices.Clone(base), executor.MachRule("/p"))) {
		t.Errorf("with a project: %v", got)
	}
}

func TestTheSupervisorStillRefusesWeakenedReviewSettings(t *testing.T) {
	t.Parallel()
	p := project(t)
	weakened := settings(t, p, `{"review": {"security_veto": false, "security_exception_by": ["Dana Smith"]}}`)
	if problems := SecurityReviewProblems(weakened); len(problems) != 1 {
		t.Errorf("the veto switched off is one problem: %v", problems)
	}
	named := settings(t, p, `{"review": {"security_exception_by": ["Dana Smith"]}}`)
	if problems := SecurityReviewProblems(named); len(problems) != 0 {
		t.Errorf("naming who may grant an exception weakens nothing the supervisor checks: %v", problems)
	}
}
