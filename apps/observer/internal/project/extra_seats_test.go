package project

import (
	"reflect"
	"testing"

	"mach/observer/internal/feedtest"
)

// 0.52.0: a project's own review seats. A counting extra seat is a seat like MACH's own; an
// advisory seat's verdict and findings are kept and marked, and never counted: not as a blocker
// in R2, not as a security seat in R3.
func extraSeatEvents() []map[string]any {
	c := func(typ string, ms int64) *feedtest.Ev {
		return feedtest.New("cell-lifecycle", typ, ms).Ticket("T-1").Visit("T-1", "review#1", 1)
	}
	finding := func(ms int64, seat string, n int, advisory bool) map[string]any {
		d := map[string]any{"seat": seat, "n": n, "severity": "blocker", "rule": "FR-01", "title": "A finding"}
		if advisory {
			d["advisory"] = true
		}
		return feedtest.New("observer", "review.finding", ms).Ticket("T-1").ID("round", 1).Data(d).Build()
	}
	return []map[string]any{
		c("review.round_started", 1000).Data(map[string]any{"risk": "Medium", "approvals_needed": 3, "delta": false,
			"panel": []map[string]any{{"seat": "architecture"}, {"seat": "product"}, {"seat": "team-panel", "model": "sonnet"},
				{"seat": "docs-check", "advisory": true}}, "advisory_seats": []string{"docs-check"}}).Build(),
		c("review.verdict_submitted", 2000).ID("seat", "team-panel").Data(map[string]any{"seat": "team-panel", "vote": "REJECT", "blockers": 1, "notes": 0, "rules": []string{}}).Build(),
		c("review.verdict_submitted", 3000).ID("seat", "docs-check").Data(map[string]any{"seat": "docs-check", "vote": "NONE", "blockers": 0, "notes": 1,
			"rules": []string{}, "advisory": true, "text": true}).Build(),
		finding(3100, "team-panel", 1, false),
		finding(3200, "docs-check", 1, true),
		finding(3300, "docs-check", 2, true),
		c("review.decided", 4000).Data(map[string]any{"outcome": "REJECTED", "approvals": 2, "approvals_needed": 3,
			"votes":          map[string]string{"architecture": "APPROVE", "product": "APPROVE", "team-panel": "REJECT"},
			"advisory_votes": map[string]string{"docs-check": "NONE"}, "advisory_findings": 2, "blockers": 1, "security_veto": false}).Build(),
	}
}

func TestAdvisorySeatsAreKeptAndNeverCounted(t *testing.T) {
	evs := extraSeatEvents()
	rows := rowsOf(t, evs, []string{"R2", "R3"}, "")
	if r := rows["R2"]; r.Value == nil || *r.Value != 1 {
		t.Fatalf("R2 counts the counting seat's blocker only: %+v", r)
	}
	if r := rows["R3"]; r.Value != nil {
		t.Fatalf("R3 has no security seat to count: %+v", r)
	}

	m := feedtest.NewMem("", 0)
	m.Append(evs...)
	var s *State
	New(Options{Log: m}).View(func(st *State) { s = st })
	c := s.Cells["T-1"]
	if c == nil || len(c.Reviews) != 1 {
		t.Fatalf("cell %+v", c)
	}
	rv := c.Reviews[0]
	wantPanel := []Seat{{Seat: "architecture"}, {Seat: "product"}, {Seat: "team-panel", Model: "sonnet"}, {Seat: "docs-check", Advisory: true}}
	if !reflect.DeepEqual(rv.Panel, wantPanel) {
		t.Fatalf("panel %+v", rv.Panel)
	}
	if len(rv.Verdicts) != 2 || rv.Verdicts[0].Advisory || !rv.Verdicts[1].Advisory || !rv.Verdicts[1].Text || rv.Verdicts[1].Vote != "NONE" {
		t.Fatalf("verdicts %+v", rv.Verdicts)
	}
	if len(rv.Votes) != 3 || !reflect.DeepEqual(rv.AdvisoryVotes, map[string]string{"docs-check": "NONE"}) || rv.AdvisoryFindings == nil || *rv.AdvisoryFindings != 2 {
		t.Fatalf("votes %v, advisory %v %v", rv.Votes, rv.AdvisoryVotes, rv.AdvisoryFindings)
	}
	advisory := 0
	for _, f := range c.Findings {
		if f.Advisory {
			advisory++
		}
	}
	if len(c.Findings) != 3 || advisory != 2 {
		t.Fatalf("findings %+v", c.Findings)
	}

	ix := BuildFlow(s, allSpans(s))
	p := ix.Contributors("R2", ContributorQuery{Order: "impact", Limit: 500})
	if p.Total != 1 || p.Items[0].Ref != "finding:T-1/r1/team-panel/1" {
		t.Fatalf("R2 contributors %+v", p)
	}

	labels := map[string]string{}
	for _, mk := range allMarks(s) {
		if mk.Kind == "review" && mk.Entity != nil {
			labels[*mk.Entity] = mk.Label
		}
	}
	want := map[string]string{
		"seat:T-1/review#1/team-panel": "The team-panel reviewer voted reject.",
		"seat:T-1/review#1/docs-check": "The docs-check reviewer, an advisory seat whose vote does not count, handed in notes only, with no vote.",
	}
	for entity, label := range want {
		if labels[entity] != label {
			t.Errorf("%s: %q, want %q", entity, labels[entity], label)
		}
	}
}
