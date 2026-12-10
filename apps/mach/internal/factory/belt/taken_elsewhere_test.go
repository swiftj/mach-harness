package belt_test

import (
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/factory/belt"
)

// A person names a ticket whose slice another engineer's Factory has taken over since this copy last moved: that is said
// first, the step is still handed out (a person's request is carried out), and the answer names who and when. Without
// the person's word nothing is asked of the slice's issue: a look, a belt's routine call and a supervised execution run
// as before.
func TestAPersonNamingATicketIsToldFirstThatItsSliceWasTakenOverElsewhere(t *testing.T) {
	t.Parallel()
	p := fixture(t, "planned")
	audit(p)
	asked := 0
	n := needs()
	n.TakenElsewhere = func(c *cli.Call, ticket string) *belt.Elsewhere {
		asked++
		if ticket != ticketID {
			t.Errorf("asked for %s", ticket)
		}
		return &belt.Elsewhere{SliceID: "SLICE-001", By: "ada-pm", At: "2026-12-06T10:00:00Z", Stage: "building",
			Words: "@ada-pm's MACH took SLICE-001 over at 2026-12-06 10:00 UTC."}
	}
	on(t, p, n)

	look := answer(p.Mach("next", ticketID))
	headless := answer(p.Mach("next", ticketID, "--headless", "--holder", "new"))
	if asked != 0 || look["taken_elsewhere"] != nil || headless["taken_elsewhere"] != nil {
		t.Fatalf("the issue was read without a person's word (%d): %v", asked, look)
	}

	q := fixture(t, "planned")
	audit(q)
	on(t, q, n)
	got := answer(q.Mach("next", ticketID, "--by-person"))
	warnings, _ := got["warnings"].([]any)
	if asked != 1 || len(warnings) == 0 || !strings.HasPrefix(warnings[0].(string), "@ada-pm's MACH took SLICE-001 over") {
		t.Fatalf("asked %d times, warnings %v", asked, got["warnings"])
	}
	if got["stop"] != false || s(got, "action") != "build" || s(got, "holder") == "" {
		t.Fatalf("the person's request was not carried out: %v", got)
	}
	else1, _ := got["taken_elsewhere"].(map[string]any)
	if s(else1, "by") != "ada-pm" || s(else1, "stage") != "building" {
		t.Fatalf("%v", got["taken_elsewhere"])
	}
	// The belt's own answer carries the same warning first.
	r := fixture(t, "planned")
	audit(r)
	on(t, r, n)
	belted := answer(r.Mach("next", ticketID, "--by-person", "--belt"))
	if w, _ := belted["warnings"].([]any); len(w) == 0 || !strings.HasPrefix(w[0].(string), "@ada-pm's MACH") {
		t.Fatalf("%v", belted)
	}
}

// A look-up that could not be made (GitHub out of reach) is a line after the other warnings,
// and the step is handed out.
func TestALookUpThatCouldNotBeMadeIsALineAndStopsNothing(t *testing.T) {
	t.Parallel()
	p := fixture(t, "parked")
	n := needs()
	n.TakenElsewhere = func(*cli.Call, string) *belt.Elsewhere {
		return &belt.Elsewhere{SliceID: "SLICE-001", Unknown: "network", Words: "MACH could not read issue #2 on GitHub (network)."}
	}
	on(t, p, n)
	got := answer(p.Mach("next", ticketID, "--by-person"))
	warnings, _ := got["warnings"].([]any)
	if len(warnings) < 2 || !strings.Contains(warnings[0].(string), "was parked") || warnings[len(warnings)-1] != "MACH could not read issue #2 on GitHub (network)." {
		t.Fatalf("%v", got["warnings"])
	}
	if got["stop"] != false {
		t.Fatalf("it stopped: %v", got)
	}
}

// Nothing to say (nobody else has it, or the ticket came from no slice): the answer is as it was.
func TestNamingATicketNobodyElseHasSaysNothingNew(t *testing.T) {
	t.Parallel()
	p := fixture(t, "planned")
	audit(p)
	n := needs()
	n.TakenElsewhere = func(*cli.Call, string) *belt.Elsewhere { return nil }
	on(t, p, n)
	got := answer(p.Mach("next", ticketID, "--by-person"))
	if got["taken_elsewhere"] != nil || got["warnings"] != nil {
		t.Fatalf("%v", got)
	}
}

// Inside a supervised execution a person's word is refused as before, and the issue is not read.
func TestASupervisedExecutionNeverReadsTheIssueForATakeOver(t *testing.T) {
	t.Parallel()
	p := fixture(t, "planned")
	audit(p)
	n := needs()
	n.TakenElsewhere = func(*cli.Call, string) *belt.Elsewhere {
		t.Error("a supervised execution read the slice's issue")
		return nil
	}
	on(t, p, n)
	p.Env["MACH_EXECUTION_ID"] = "x0123456789ab"
	p.Record(".factory/intake/ledger.json", map[string]any{"schema_version": 2, "slices": map[string]any{},
		"supervisor": map[string]any{"executions": map[string]any{"x0123456789ab": map[string]any{"ticket_id": ticketID, "state": "started"}}}})
	answer(p.Mach("next", ticketID, "--headless", "--holder", "new"))
	p.Mach("next", ticketID, "--by-person").Refused("person-only")
}

// The slice's issue is asked before this copy's status is brought up to date: that sync records this copy as seen now,
// and "has the other copy moved since this one last did" would then always be no.
func TestTheSlicesIssueIsAskedBeforeThisCopysStatusIsSynced(t *testing.T) {
	t.Parallel()
	p := fixture(t, "planned")
	audit(p)
	var order []string
	n := needs()
	n.TakenElsewhere = func(*cli.Call, string) *belt.Elsewhere { order = append(order, "asked"); return nil }
	n.SyncStatus = func(*cli.Call) { order = append(order, "synced") }
	on(t, p, n)
	answer(p.Mach("next", ticketID, "--by-person"))
	if len(order) != 2 || order[0] != "asked" || order[1] != "synced" {
		t.Fatalf("%v", order)
	}
}
