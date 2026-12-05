package belt_test

import (
	"context"
	"strings"
	"testing"

	"mach/internal/factory/intake/specs"
	"mach/internal/store"
	"mach/internal/testkit"
)

// From 0.38.1's tests/test_team_factory.py::ShippedOnceTest, the routing sheet's part (run.py next_step): a copy of a slice whose
// revision already landed on main from another Factory stops before its merge, says where it landed, and never
// suggests abandoning. AlreadyLanded is not joined to the belt yet; it stands in here with what 0.38.1 joined to it
// (intake.already_landed with intake.landed_message, in Go specs.AlreadyLanded and specs.LandedMessage).
func TestACopyWhoseSliceLandedElsewhereStopsBeforeItsMerge(t *testing.T) {
	t.Parallel()
	n := needs()
	var asked []string
	n.AlreadyLanded = func(ctx context.Context, project, sliceID, sha string, refs []string) string {
		asked = append(asked, sliceID)
		found, err := specs.AlreadyLanded(ctx, project, sliceID, sha, refs)
		if err != nil || found == nil {
			return ""
		}
		return specs.LandedMessage(sliceID, found)
	}
	p := on(t, testkit.Fixture(t, "waiting-on-dependency"), n)
	// Before: nothing of SLICE-001 is on main, and ticket 2 goes on as 0.38.1 named it.
	if got := answer(p.Mach("next", "2", "--headless")); s(got, "action") != "plan" || len(asked) != 1 {
		t.Fatalf("%v (asked %v)", got, asked)
	}
	// Another Factory's copy of the same revision lands on main.
	name := "specs/slices/SLICE-001-invite-a-teammate-by-email.md"
	p.Write(name, p.Read(".factory/worktrees/2/repo/"+name))
	p.Git("add", name)
	p.Git("commit", "-q", "-m", "Merge SLICE-001 from another Factory")
	landed := strings.TrimSpace(p.Git("rev-parse", "HEAD"))
	// The Factory's own step (a supervised execution's; 0.38.1 run.next_step(project, ticket, True)).
	var led map[string]any
	if err := store.Read(p.Path(".factory", "intake", "ledger.json"), &led); err != nil {
		t.Fatal(err)
	}
	supervisor, _ := led["supervisor"].(map[string]any)
	if supervisor == nil {
		supervisor = map[string]any{}
	}
	supervisor["executions"] = map[string]any{"x0123456789ab": map[string]any{"ticket_id": "2", "state": "running"}}
	led["supervisor"] = supervisor
	p.Record(".factory/intake/ledger.json", led)
	p.Env["MACH_EXECUTION_ID"] = "x0123456789ab"
	got := answer(p.Mach("next", "2", "--headless"))
	p.Env["MACH_EXECUTION_ID"] = ""
	reason := s(got, "reason")
	if s(got, "action") != "stop" || s(got, "needs") != "landed-elsewhere" {
		t.Fatalf("%v", got)
	}
	if !strings.HasPrefix(reason, "SLICE-001 was already shipped from another Factory (merged as "+landed[:12]+"). This copy was not merged.") {
		t.Fatal(reason)
	}
	if strings.Contains(reason, "--abandon") || !strings.Contains(reason, "A person who names this ticket (/mach 2, or merge 2) carries it on") {
		t.Fatal(reason)
	}
	// A person who names the ticket carries it on, told the same.
	named := answer(p.Mach("next", "2"))
	if s(named, "action") == "stop" || !strings.Contains(flat(named["warnings"]), "SLICE-001 was already shipped from another Factory") {
		t.Fatalf("%v", named)
	}
}
