package decide

import (
	"strings"
	"testing"
)

// A project's own counting seat (0.52.0) has a name with dashes; its vetoing blocker is offered for an exception like
// any seat's.
func TestAnExceptionIsOfferedForTheProjectsOwnSeat(t *testing.T) {
	o := exceptionOption("LOCAL-001", "", []string{"1/team-panel/2", "1.1/security/1", "1/../1"})
	if !strings.Contains(o.Does, "1/team-panel/2, 1.1/security/1") || strings.Contains(o.Does, "../") {
		t.Fatalf("offered: %s", o.Does)
	}
}

// An advisory seat's blocker never stopped the ticket, so explain does not give it as a cause; a counting seat's blocker
// is one, under the seat's own name.
func TestExplainLeavesOutAnAdvisoryBlocker(t *testing.T) {
	f := newFx(t)
	f.cell(ticket, map[string]any{"stage": "building"})
	f.write(ticket, "build.json", map[string]any{"loop": 1})
	f.write(ticket, "review/round-1/findings.md", "x")
	f.write(ticket, "review/round-1/votes/team-panel.json", map[string]any{"reviewer": "team-panel", "advisory": true, "findings": []any{
		map[string]any{"severity": "blocker", "advisory": true, "title": "Our house rule", "detail": "Retries need a limit.", "rule": "house 3", "file": "app/a.py"}}})
	f.write(ticket, "review/round-1/votes/house-rules.json", map[string]any{"reviewer": "house-rules", "findings": []any{
		map[string]any{"severity": "blocker", "title": "Logging rule", "detail": "Logs hold the email.", "rule": "FR-02", "file": "app/b.py"}}})
	f.write(ticket, "review/decision.json", map[string]any{"outcome": "REJECTED", "round": 1})
	r := f.explain(ticket)
	if len(r.Causes) != 1 || r.Causes[0].Seat != "house-rules" || *r.Causes[0].Ref != "1/house-rules/1" {
		t.Fatalf("%+v", r.Causes)
	}
}
