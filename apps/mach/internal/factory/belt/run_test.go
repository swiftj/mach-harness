package belt_test

import (
	"os"
	"strings"
	"testing"

	"mach/internal/factory/belt"
	"mach/internal/testkit"
)

// `where` tells the belt workflow the program to run and whether the folder is a MACH project; without a .factory folder
// every command that reads a ticket is refused under not-a-mach-project. The Factory's agents and skills go by their
// installed, hyphenated names. From 0.38.1's tests/test_run.py NamingTest.
func TestWhereAndAFolderThatIsNotAMACHProject(t *testing.T) {
	t.Parallel()
	p := on(t, testkit.New(t), needs())
	if err := os.RemoveAll(p.Path(".factory")); err != nil {
		t.Fatal(err)
	}
	w := answer(p.Mach("where"))
	if w["is_mach_project"] != false || s(w, "project") != p.Dir || s(w, "mach") != "/usr/local/bin/mach" {
		t.Fatalf("where: %v", w)
	}
	for _, args := range [][]string{{"next", ticketID}, {"status"}, {"review-start", ticketID}} {
		p.Mach(args...).Refused("not-a-mach-project")
	}
	p.Write(".factory/config.json", "{}")
	if w := answer(p.Mach("where")); w["is_mach_project"] != true {
		t.Fatalf("where with a .factory folder: %v", w)
	}

	q := fixture(t, "planned")
	audit(q)
	if got := answer(q.Mach("next", ticketID)); s(got, "agent_type") != "mach-builder" {
		t.Fatalf("the builder: %v", got)
	}
	if got := answer(q.Mach("next", "LOCAL-005")); s(got, "prompt") != "Use the MACH intent skill: /mach-intent LOCAL-005" {
		t.Fatalf("grooming: %v", got)
	}
	// Inside a supervised execution MACH is the generated plugin, so its agents and skills have the plugin's names.
	executing := func(ticket string) {
		q.Env["MACH_EXECUTION_ID"] = "x0123456789ab"
		q.Record(".factory/intake/ledger.json", map[string]any{"schema_version": 2, "slices": map[string]any{},
			"supervisor": map[string]any{"executions": map[string]any{"x0123456789ab": map[string]any{"ticket_id": ticket, "state": "started"}}}})
	}
	executing(ticketID)
	if got := answer(q.Mach("next", ticketID)); s(got, "agent_type") != "mach:builder" {
		t.Fatalf("the builder in an execution: %v", got)
	}
	executing("LOCAL-005")
	if got := answer(q.Mach("next", "LOCAL-005")); s(got, "prompt") != "Use the MACH intent skill: /mach:intent LOCAL-005" {
		t.Fatalf("grooming in an execution: %v", got)
	}
	delete(q.Env, "MACH_EXECUTION_ID")
}

// A ticket's next step carries a digest: where it is, what a person must decide, and time and cost as recorded. The
// step itself is unchanged. From 0.38.1's tests/test_run.py DigestTest.
func TestTheDigestOfANextStep(t *testing.T) {
	t.Parallel()
	p := fixture(t, "planned")
	audit(p)
	got := answer(p.Mach("next", ticketID))
	digest, _ := got["digest"].(map[string]any)
	if s(got, "action") != "build" || digest == nil {
		t.Fatalf("next: %v", got)
	}
	if want := "LOCAL-001: stage planned; next: build. " + s(got, "reason"); s(digest, "where") != want || !strings.HasPrefix(s(got, "reason"), "Groomed and cleared to build.") {
		t.Errorf("where %q, want %q", s(digest, "where"), want)
	}
	if s(digest, "needs_person") != "Nothing" || !strings.HasSuffix(s(digest, "time_and_cost"), "; cost not recorded") || digest["cost_usd"] != nil {
		t.Errorf("digest: %v", digest)
	}

	// A stop says what a person decides; a ticket not started says the grooming interview waits.
	q := fixture(t, "awaiting-human")
	if d := answer(q.Mach("next", ticketID))["digest"].(map[string]any); s(d, "needs_person") != belt.NeedsWords("human-approval", ticketID, "") {
		t.Errorf("awaiting a person: %v", d)
	}
	if d := answer(q.Mach("next", "LOCAL-002"))["digest"].(map[string]any); s(d, "needs_person") != "Answer the grooming interview, one question at a time." {
		t.Errorf("not started: %v", d)
	}
}

// Only a cost a supervised execution recorded for this ticket is shown, summed, with the executions that recorded none
// counted apart (a null or a true is no cost); time is the span of the ticket's own records. A ticket with neither says
// so. Nothing under .factory/local is read for it. From 0.38.1's tests/test_run.py DigestTest.
func TestOnlyARecordedCostIsShownAndTimeComesFromTheTicket(t *testing.T) {
	t.Parallel()
	p := on(t, testkit.New(t), needs())
	p.Record(".factory/intake/ledger.json", map[string]any{"supervisor": map[string]any{"executions": map[string]any{
		"x000000000001": map[string]any{"ticket_id": ticketID, "cost_usd": 0.5},
		"x000000000002": map[string]any{"ticket_id": ticketID, "cost_usd": 0.25},
		"x000000000003": map[string]any{"ticket_id": ticketID, "cost_usd": nil},
		"x000000000004": map[string]any{"ticket_id": ticketID, "cost_usd": true},
		"x000000000005": map[string]any{"ticket_id": "LOCAL-002", "cost_usd": 9.0}}}})
	p.Record(".factory/worktrees/LOCAL-001/cell.json", map[string]any{"ticket_id": ticketID, "stage": "verified",
		"created_at": "2026-11-12T10:00:00+00:00", "updated_at": "2026-11-12T12:05:00+00:00"})
	p.Record(".factory/local/runner.json", map[string]any{"cost_usd": 99.0, "tickets": map[string]any{"LOCAL-003": map[string]any{"cost_usd": 5.0}}})
	d := answer(p.Mach("next", ticketID))["digest"].(map[string]any)
	if s(d, "time_and_cost") != "2 h 5 min recorded; cost $0.75 recorded over 2 executions (2 more with no cost recorded)" {
		t.Errorf("time and cost: %q", s(d, "time_and_cost"))
	}
	if d["cost_usd"] != 0.75 || d["elapsed_seconds"] != 7500.0 {
		t.Errorf("digest: %v", d)
	}
	if d := answer(p.Mach("next", "LOCAL-003"))["digest"].(map[string]any); s(d, "time_and_cost") != "time not recorded; cost not recorded" || d["cost_usd"] != nil {
		t.Errorf("nothing recorded: %v", d)
	}
}

// The status leads with a digest of every open ticket: how many are ready and how many wait on a person, and what each
// waiting one needs. From 0.38.1's tests/test_run.py DigestTest.
func TestTheStatusCarriesADigest(t *testing.T) {
	t.Parallel()
	p := fixture(t, "planned")
	audit(p)
	p.Record(".factory/worktrees/LOCAL-009/cell.json", map[string]any{"ticket_id": "LOCAL-009", "stage": "blocked"})
	p.Record(".factory/worktrees/LOCAL-009/build.json", map[string]any{"loop": 2, "tasks": []any{map[string]any{"id": "T01", "status": "done"}}})
	d := answer(p.Mach("status"))["digest"].(map[string]any)
	if s(d, "where") != "2 tickets: 1 ready to run, 1 waiting on a person" {
		t.Errorf("where: %q", s(d, "where"))
	}
	if s(d, "needs_person") != "LOCAL-009: "+belt.NeedsWords("person-to-take-over", "LOCAL-009", "") {
		t.Errorf("needs a person: %q", s(d, "needs_person"))
	}
	if !strings.HasSuffix(s(d, "time_and_cost"), "cost not recorded") {
		t.Errorf("time and cost: %q", s(d, "time_and_cost"))
	}
}

// A project on GitHub: a ticket's ID is its bare issue number, which the belt takes as it is (the tracker numbers its
// own tickets). On a Bronze repository the hardening ticket is built because its issue carries repo-hardening, as the
// ticket station's inbox record holds the issue's labels; without that record it is held like any other ticket. Its
// build needs a person's review. From 0.38.1's tests/test_run.py GitHubHardeningTest. The issue itself (made, labelled, its state
// changed through gh) is the ticket station's: internal/issues. Ticket 2 is a GitHub slice from the factory-enabled
// fixture, planned here.
func TestAHardeningTicketOnGitHubIsBuiltByItsNumber(t *testing.T) {
	t.Parallel()
	p := fixture(t, "factory-enabled")
	p.Record(".factory/config.json", map[string]any{"tickets": map[string]any{"provider": "github"}})
	if got := answer(p.Mach("next", "1")); s(got, "ticket_id") != "1" || s(got, "action") != "groom" || got["resolved_from"] != nil {
		t.Fatalf("a GitHub issue not started: %v", got)
	}
	plan, err := os.ReadFile("../../testkit/fixtures/planned/.factory/worktrees/LOCAL-001/plan.md")
	if err != nil {
		t.Fatal(err)
	}
	p.Write(".factory/worktrees/2/plan.md", strings.Replace(string(plan), "**Risk tier:** Medium", "**Risk tier:** High", 1))
	answer(p.Mach("intent", "check-plan", "2"))
	head := strings.TrimSpace(p.Git("rev-parse", "HEAD"))
	p.Record(".factory/audit-report.json", map[string]any{"timestamp": "2026-12-04T08:00:00+00:00", "head": head, "readiness_tier": "Bronze",
		"blockers": []string{"No CI runs the tests."}, "commands": map[string]any{"test": map[string]any{"command": testCmd}}})
	issue := map[string]any{"ticket_id": "2", "provider": "github", "title": "Harden repository for autonomous work", "state": "open", "labels": []string{"repo-hardening"}}
	p.Record(".factory/inbox/2.json", issue)
	if got := answer(p.Mach("next", "2")); s(got, "action") != "build" || s(got, "prompt") != "Build MACH ticket 2." {
		t.Fatalf("Bronze, with the issue's label: %v", got)
	}
	if err := os.Remove(p.Path(".factory/inbox/2.json")); err != nil {
		t.Fatal(err)
	}
	if got := answer(p.Mach("next", "2")); s(got, "action") != "stop" || s(got, "needs") != "repository-hardening" {
		t.Fatalf("without its labels: %v", got)
	}
	p.Record(".factory/inbox/2.json", issue) // the ticket station read the issue again (ticket view)
	if got := answer(p.Mach("next", "2")); s(got, "action") != "build" {
		t.Fatalf("labels read again: %v", got)
	}
	started := answer(p.Mach("build", "start", "2"))
	if a, _ := started["audit"].(map[string]any); a == nil || a["human_review_required"] != true {
		t.Fatalf("a person reviews every hardening ticket: %v", started)
	}
}
