package normalize

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"mach/observer/internal/event"
)

// 0.52.0, revision 12: a project's own review seats ("team-panel") sit beside MACH's four. They are
// passed on by their own names; an advisory seat is marked, and its vote is kept apart from the
// counting votes. A value that is not a seat's name still falls back as before.

func TestReviewerLabelsNameAnyOfTheSeats(t *testing.T) {
	cases := []struct {
		label string
		want  [3]string
	}{
		{"LOCAL-001: architecture reviewer", [3]string{"LOCAL-001", "review", "architecture"}},
		{"LOCAL-001: team-panel reviewer", [3]string{"LOCAL-001", "review", "team-panel"}},
		{"LOCAL-001: a11y reviewer", [3]string{"LOCAL-001", "review", "a11y"}},
		{"LOCAL-001: seat the panel", [3]string{"LOCAL-001", "", ""}},
		{"LOCAL-001: build", [3]string{"LOCAL-001", "build", ""}},
		// Not a seat's form: never read.
		{"LOCAL-001: Team-Panel reviewer", [3]string{}},
		{"LOCAL-001: x reviewer", [3]string{}},
		{"LOCAL-001: -panel reviewer", [3]string{}},
		{"LOCAL-001: team panel reviewer", [3]string{}},
		{"LOCAL-001: a-seat-name-much-too-long-for-mach reviewer", [3]string{}},
	}
	for _, c := range cases {
		a, b, s := parseLabel(c.label)
		if got := [3]string{a, b, s}; got != c.want {
			t.Errorf("%q: %v, want %v", c.label, got, c.want)
		}
	}
}

func TestTheRoundStartNamesExtraSeatsAndMarksTheAdvisoryOnes(t *testing.T) {
	l := NewLifecycle("T-1", "0a1b2c3d", provRoot, NewIdentity())
	start := map[string]any{"risk": "Medium", "max_rounds": 3, "tuning": false, "approvals_needed": 3, "human_approval_required": false,
		"seats":          []any{"architecture", "security", "product", "team-panel", "docs-check", "Jane Doe"},
		"models":         map[string]any{"architecture": "opus", "team-panel": "sonnet", "docs-check": "haiku"},
		"advisory_seats": []any{"docs-check", "Not A Seat"}, "delta": false}
	ev := m15Lifecycle(t, l, 1, "review.round_started", "review", "review#1", 1, start)
	d := m15Served(t, ev)
	want := []any{
		map[string]any{"seat": "architecture", "model": "opus"},
		map[string]any{"seat": "security", "model": nil},
		map[string]any{"seat": "product", "model": nil},
		map[string]any{"seat": "team-panel", "model": "sonnet"},
		map[string]any{"seat": "docs-check", "model": "haiku", "advisory": true},
	}
	if !reflect.DeepEqual(d["panel"], want) {
		t.Fatalf("panel %v", d["panel"])
	}
	if !reflect.DeepEqual(d["advisory_seats"], []any{"docs-check"}) {
		t.Fatalf("advisory seats %v", d["advisory_seats"])
	}
	seatRefs := 0
	for _, r := range ev.Entities {
		if r == "seat:T-1/review#1/team-panel" || r == "seat:T-1/review#1/docs-check" {
			seatRefs++
		}
	}
	if seatRefs != 2 {
		t.Fatalf("the extra seats are entities too: %v", ev.Entities)
	}
	// A record from before 0.52.0 is served exactly as before: no advisory keys at all.
	delete(start, "advisory_seats")
	start["seats"] = []any{"architecture", "security"}
	d = m15Served(t, m15Lifecycle(t, NewLifecycle("T-1", "0a1b2c3e", provRoot, NewIdentity()), 1, "review.round_started", "review", "review#1", 1, start))
	if _, ok := d["advisory_seats"]; ok {
		t.Fatalf("advisory_seats on an old record: %v", d)
	}
	for _, p := range d["panel"].([]any) {
		if _, ok := p.(map[string]any)["advisory"]; ok {
			t.Fatalf("advisory on an old panel: %v", d["panel"])
		}
	}
}

func TestAVerdictKeepsItsSeatAndItsAdvisoryMarks(t *testing.T) {
	cases := []struct {
		name string
		in   map[string]any
		seat string
		want map[string]any // fields checked in the served data; nil means absent
	}{
		{"an extra counting seat", map[string]any{"seat": "team-panel", "vote": "REJECT", "blockers": 1, "notes": 0},
			"team-panel", map[string]any{"vote": "REJECT", "advisory": nil, "text": nil}},
		{"an advisory seat", map[string]any{"seat": "docs-check", "vote": "approve", "blockers": 0, "notes": 2, "advisory": true},
			"docs-check", map[string]any{"vote": "APPROVE", "advisory": true, "text": nil}},
		{"free text only", map[string]any{"seat": "docs-check", "vote": "NONE", "blockers": 0, "notes": 1, "advisory": true, "text": true},
			"docs-check", map[string]any{"vote": "NONE", "advisory": true, "text": true}},
		{"a flag that is not true", map[string]any{"seat": "product", "vote": "APPROVE", "blockers": 0, "notes": 0, "advisory": "yes", "text": false},
			"product", map[string]any{"vote": "APPROVE", "advisory": nil, "text": nil}},
		// Not a seat's name: the fallback is unchanged.
		{"not a seat", map[string]any{"seat": "Jane Doe", "vote": "APPROVE", "blockers": 0, "notes": 0},
			"general", map[string]any{"vote": "APPROVE"}},
	}
	for i, c := range cases {
		l := NewLifecycle("T-1", "0a1b2c3d", provRoot, NewIdentity())
		ev := m15Lifecycle(t, l, i+1, "review.verdict_submitted", "review", "review#1", 1, c.in)
		d := m15Served(t, ev)
		if d["seat"] != c.seat || ev.IDs.Seat != c.seat {
			t.Errorf("%s: seat %v (ids %q), want %s", c.name, d["seat"], ev.IDs.Seat, c.seat)
		}
		for k, v := range c.want {
			got, ok := d[k]
			if v == nil && ok || v != nil && got != v {
				t.Errorf("%s: %s is %v (present %v), want %v", c.name, k, got, ok, v)
			}
		}
	}
}

func TestTheDecisionKeepsAdvisoryVotesApart(t *testing.T) {
	l := NewLifecycle("T-1", "0a1b2c3d", provRoot, NewIdentity())
	ev := m15Lifecycle(t, l, 1, "review.decided", "review", "review#1", 1, map[string]any{"decision": "APPROVED", "approvals": 4, "needed": 3,
		"votes":          map[string]any{"architecture": "APPROVE", "security": "APPROVE", "product": "APPROVE", "team-panel": "APPROVE", "Jane Doe": "APPROVE"},
		"advisory_votes": map[string]any{"docs-check": "REJECT", "style-notes": "NONE", "Bob Smith": "APPROVE"}, "advisory_findings": 3,
		"blockers": 0, "security_veto": false})
	d := m15Served(t, ev)
	if !reflect.DeepEqual(d["votes"], map[string]any{"architecture": "APPROVE", "security": "APPROVE", "product": "APPROVE", "team-panel": "APPROVE"}) {
		t.Fatalf("votes %v", d["votes"])
	}
	if !reflect.DeepEqual(d["advisory_votes"], map[string]any{"docs-check": "REJECT", "style-notes": "NONE"}) {
		t.Fatalf("advisory votes %v", d["advisory_votes"])
	}
	if d["advisory_findings"] != float64(3) || d["approvals"] != float64(4) {
		t.Fatalf("decision %v", d)
	}
	// Before 0.52.0: neither key.
	d = m15Served(t, m15Lifecycle(t, l, 2, "review.decided", "review", "review#1", 1, map[string]any{"decision": "APPROVED", "approvals": 2, "needed": 2,
		"votes": map[string]any{"architecture": "APPROVE"}, "blockers": 0}))
	if _, ok := d["advisory_votes"]; ok {
		t.Fatalf("advisory_votes on an old record: %v", d)
	}
	if _, ok := d["advisory_findings"]; ok {
		t.Fatalf("advisory_findings on an old record: %v", d)
	}
}

// An extra seat's findings are read from its own vote file (votes/team-panel.json, never
// votes/general.json), and an advisory seat's findings are marked advisory.
func TestFindingsOfExtraSeatsAreReadFromTheirOwnVoteFile(t *testing.T) {
	dir := t.TempDir()
	votes := filepath.Join(dir, "review", "round-1", "votes")
	if err := os.MkdirAll(votes, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(seat string, v map[string]any) {
		b, _ := json.Marshal(v)
		if err := os.WriteFile(filepath.Join(votes, seat+".json"), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("team-panel", map[string]any{"reviewer": "team-panel", "vote": "REJECT", "findings": []any{
		map[string]any{"severity": "blocker", "title": "The cache is never cleared", "rule": "FR-03"}}})
	write("docs-check", map[string]any{"reviewer": "docs-check", "vote": "APPROVE", "advisory": true, "findings": []any{
		map[string]any{"severity": "blocker", "title": "The guide is out of date", "advisory": true},
		map[string]any{"severity": "note", "title": "A typo"}}})
	write("general", map[string]any{"reviewer": "general", "vote": "APPROVE", "findings": []any{map[string]any{"severity": "blocker", "title": "wrong file"}}})

	l := NewLifecycle("T-1", "0a1b2c3d", provRoot, NewIdentity())
	l.Files = DirFiles{Dir: dir}
	findings := func(n int, seat string, advisory bool) []*event.Event {
		b, _ := json.Marshal(map[string]any{"v": 1, "seq": n, "at": "2026-11-20T10:00:0" + string(rune('0'+n)) + ".000Z", "ticket_id": "T-1",
			"type": "review.verdict_submitted", "station": "review", "visit": "review#1", "round": 1, "execution_id": nil,
			"data": map[string]any{"seat": seat, "vote": "APPROVE", "blockers": 0, "notes": 0, "advisory": advisory}})
		var out []*event.Event
		for _, ev := range l.Line(b, Read{Line: int64(n), At: m15Now}) {
			if ev.Type == "review.finding" {
				out = append(out, ev)
			}
		}
		return out
	}
	got := findings(1, "team-panel", false)
	if len(got) != 1 || got[0].IDs.Seat != "team-panel" {
		t.Fatalf("team-panel findings %v", got)
	}
	if d := m15Served(t, got[0]); d["seat"] != "team-panel" || d["title"] != "The cache is never cleared" || d["advisory"] != nil {
		t.Fatalf("team-panel finding %v", d)
	}
	got = findings(2, "docs-check", true)
	if len(got) != 2 {
		t.Fatalf("docs-check findings %v", got)
	}
	for _, ev := range got {
		// Every finding of an advisory seat's vote is advisory, marked on the finding or not.
		if d := m15Served(t, ev); d["seat"] != "docs-check" || d["advisory"] != true {
			t.Fatalf("docs-check finding %v", d)
		}
	}
}
