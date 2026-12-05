package belt_test

import (
	"testing"

	"mach/internal/cli"
	"mach/internal/testkit"
)

// Where no Factory runs, a person drives each ticket in the conversation: the step a person asks for and the status a
// person asks for bring the slices' issues level (intake's SyncStatus, here a stand-in that counts its calls); a
// supervised execution leaves that to its supervisor. From 0.38.1's tests/test_status_by_hand.py ByHandTest; what SyncStatus does
// is intake's (internal/factory/intake TestTheSlicesIssuesAreToldOncePerStageForWorkAPersonDrove).
func TestThePersonsNextAndStatusTellTheSlicesIssues(t *testing.T) {
	t.Parallel()
	calls := 0
	n := needs()
	n.SyncStatus = func(*cli.Call) { calls++ }
	p := on(t, testkit.Fixture(t, "merged"), n)
	answer(p.Mach("next", ticketID))
	answer(p.Mach("status"))
	if calls != 2 {
		t.Fatalf("a person's next and status: %d calls", calls)
	}
	p.Env["MACH_EXECUTION_ID"] = "x000000000001"
	p.Mach("next", ticketID)
	p.Mach("status")
	if calls != 2 {
		t.Fatalf("a supervised execution told the issues: %d calls", calls)
	}
}
