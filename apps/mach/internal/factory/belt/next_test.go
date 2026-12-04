package belt_test

import (
	"os"
	"strings"
	"testing"
)

// At every point of a 0.38.1 ticket's life the belt names the step 0.38.1 named, and only reads the ticket's records.
// From tests/test_run.py (GroomingTest, BuildGateTest, BeltTest, StatusTest) and tests/test_run_lanes.py RoutingTest.
func TestWhatNextAtEveryPointOfA0381Ticket(t *testing.T) {
	t.Parallel()
	cases := []struct {
		fixture, ticket, action, needs, reasonHas, agent string
	}{
		{"groomed", ticketID, "plan", "", "contracts and the plan are not written", ""},
		{"planned", ticketID, "audit", "", "Building is gated on it", ""},
		{"small-change", ticketID, "audit", "", "Building is gated on it", ""},
		{"building", ticketID, "build", "", "The build is in progress", "mach-builder"},
		{"built", ticketID, "verify", "", "not yet verified", "mach-verifier"},
		{"verified", ticketID, "review", "", "ready for the review panel", ""},
		{"review-round-1", ticketID, "review", "", "ready for the review panel", ""},
		{"revising", ticketID, "build", "", "(revision 1)", "mach-builder"},
		{"approved", ticketID, "merge", "", "the project's settings let the line merge it", ""},
		{"merged", ticketID, "cleanup", "", "Merged.", ""},
		{"awaiting-human", ticketID, "stop", "human-approval", "a person must approve before merge", ""},
		{"stopped", ticketID, "stop", "person-to-take-over", "with no rounds left", ""},
		{"parked", ticketID, "stop", "parked", "until a person unparks it", ""},
		{"lanes-open", ticketID, "build-lanes", "", "lanes are built", ""},
		{"factory-enabled", "2", "plan", "", "contracts and the plan are not written", ""},
		{"waiting-on-dependency", "2", "plan", "", "contracts and the plan are not written", ""},
		{"waiting-on-dependency", "3", "stop", "dispatch", "SLICE-002 was handed over by Product Studio", ""},
	}
	for _, tc := range cases {
		t.Run(tc.fixture+"/"+tc.ticket, func(t *testing.T) {
			t.Parallel()
			p := fixture(t, tc.fixture)
			before, _ := os.ReadFile(p.Path(".factory", "worktrees", tc.ticket, "cell.json"))
			got := answer(p.Mach("next", tc.ticket))
			if s(got, "action") != tc.action || s(got, "needs") != tc.needs || !strings.Contains(s(got, "reason"), tc.reasonHas) {
				t.Fatalf("next %s: action %q needs %q reason %q", tc.ticket, s(got, "action"), s(got, "needs"), s(got, "reason"))
			}
			if s(got, "agent_type") != tc.agent {
				t.Errorf("agent_type %q, want %q", s(got, "agent_type"), tc.agent)
			}
			if got["stop"] != (tc.action == "stop") {
				t.Errorf("stop %v for %s", got["stop"], tc.action)
			}
			if tc.action != "stop" && tc.action != "review" && tc.action != "build-lanes" && s(got, "prompt") == "" {
				t.Errorf("the %s step has no prompt", tc.action)
			}
			if tc.agent != "" && s(got, "model") == "" {
				t.Errorf("the %s step names no model", tc.action)
			}
			digest, _ := got["digest"].(map[string]any)
			if digest == nil || !strings.HasPrefix(s(digest, "where"), tc.ticket+":") || s(digest, "needs_person") == "" {
				t.Errorf("digest: %v", digest)
			}
			after, _ := os.ReadFile(p.Path(".factory", "worktrees", tc.ticket, "cell.json"))
			if string(before) != string(after) {
				t.Error("next changed cell.json")
			}
		})
	}
}

// A planned ticket waits for the readiness audit, a Bronze repository holds it unless it is a hardening ticket, and a
// Gold one builds it. From tests/test_run.py BuildGateTest.
func TestTheAuditGatesTheBuild(t *testing.T) {
	t.Parallel()
	p := fixture(t, "planned")
	if got := answer(p.Mach("next", ticketID)); s(got, "audit_due") != "missing" || s(got, "model") != "sonnet" {
		t.Fatalf("no audit: %v", got)
	}
	head := strings.TrimSpace(p.Git("rev-parse", "HEAD"))
	p.Record(".factory/audit-report.json", map[string]any{"timestamp": "2026-12-04T08:00:00+00:00", "head": head, "readiness_tier": "Bronze",
		"blockers": []string{"No CI runs the tests."}})
	if got := answer(p.Mach("next", ticketID)); s(got, "needs") != "repository-hardening" || !strings.Contains(s(got, "reason"), "No CI runs the tests.") {
		t.Fatalf("Bronze: %v", got)
	}
	audit(p)
	got := answer(p.Mach("next", ticketID))
	if s(got, "action") != "build" || s(got, "prompt") != "Build MACH ticket LOCAL-001." || s(got, "model") != "opus" {
		t.Fatalf("Gold: %v", got)
	}
}

// A bare number a person types is the one known ticket with that number; a full ID is never read another way, and a
// number nothing has is refused. From tests/test_run.py BareNumberTest.
func TestABareNumberIsTheTicketWithThatNumber(t *testing.T) {
	t.Parallel()
	p := fixture(t, "groomed")
	got := answer(p.Mach("next", "1"))
	if s(got, "ticket_id") != ticketID || s(got, "resolved_from") != "1" {
		t.Fatalf("next 1: %v", got)
	}
	p.Mach("next", "7").Refused("ticket-unknown")
	p.Write(".factory/tickets/GIT-1.md", "---\nstate: open\n---\n")
	p.Mach("next", "1").Refused("ticket-ambiguous")
}

// A ticket MACH has not started is groomed; one cleaned up is finished; a closed local ticket needs nothing. From
// tests/test_run.py GroomingTest.
func TestATicketWithNoFolder(t *testing.T) {
	t.Parallel()
	p := fixture(t, "groomed")
	got := answer(p.Mach("next", "LOCAL-009", "--headless"))
	if s(got, "action") != "groom" || got["interactive"] != false || !strings.Contains(s(got, "prompt"), "/mach-intent LOCAL-009 --headless") {
		t.Fatalf("not started: %v", got)
	}
	p.Write(".factory/archive/runs.jsonl", `{"ticket_id": "LOCAL-008", "outcome": "merged", "archive": null}`+"\n")
	if got := answer(p.Mach("next", "LOCAL-008")); s(got, "needs") != "nothing" || !strings.Contains(s(got, "reason"), "finished") {
		t.Fatalf("cleaned up: %v", got)
	}
	digest := answer(p.Mach("next", "LOCAL-008"))["digest"].(map[string]any)
	if !strings.Contains(s(digest, "where"), "finished") || s(digest, "needs_person") != "Nothing" {
		t.Errorf("digest: %v", digest)
	}
}

// --belt answers only what the belt reads, and --seat starts the review round with the step. From tests/test_run.py
// BeltAnswersTest and ReviewRelayTest.
func TestTheBeltsAnswerAndSeats(t *testing.T) {
	t.Parallel()
	p := fixture(t, "verified")
	p.Redigest(ticketID)
	got := answer(p.Mach("next", ticketID, "--headless", "--belt", "--seat"))
	if s(got, "action") != "review" || got["digest"] != nil || got["ticket_id"] != nil {
		t.Fatalf("the belt's answer: %v", got)
	}
	seats, _ := got["seats"].([]any)
	if len(seats) == 0 || s(got, "seat_refused") != "" {
		t.Fatalf("no seats: %v", got)
	}
	for _, seat := range seats {
		m := seat.(map[string]any)
		if s(m, "agent_type") != "mach-reviewer" || s(m, "model") == "" || s(m, "prompt") == "" || s(m, "role") == "" {
			t.Errorf("seat %v", m)
		}
	}
}
