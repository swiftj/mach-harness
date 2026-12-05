package observe

import "testing"

// 0.38.1's tests/test_security_exception.py::UnattendedTest (observe's part): an improvement proposal never targets a review
// decision or the project's settings, so observe can never propose a security exception.
func TestObserveNeverProposesAnException(t *testing.T) {
	t.Parallel()
	for _, target := range []string{".factory/worktrees/LOCAL-001/review/round-1/decision.json", ".factory/worktrees/LOCAL-001/review/decision.json",
		".factory/config.json"} {
		if AllowedTarget(target) {
			t.Errorf("%s may be proposed", target)
		}
	}
}
