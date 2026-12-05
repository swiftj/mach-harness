package cleanup

import "testing"

// 0.38.1's tests/test_jira.py::MergeTest (the run record): cleanup's run record keeps the slice's Jira key when it is in
// Jira's form, and leaves it out otherwise.
func TestTheRunRecordKeepsTheJiraKey(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.mergedByTheLine()
	for _, c := range []struct {
		product map[string]any
		want    string
	}{
		{map[string]any{"slice_id": "SLICE-001", "revision": 1, "jira": "TEAM-42"}, "TEAM-42"},
		{map[string]any{"slice_id": "SLICE-001", "jira": "nope"}, ""},
		{map[string]any{"slice_id": "SLICE-001"}, ""},
	} {
		s.cell(map[string]any{"product": c.product})
		opened, err := openCell(s.Dir, "LOCAL-001")
		if err != nil {
			t.Fatal(err)
		}
		if got := runRecord(opened, &Plan{Outcome: "merged"}, "2026-12-04T09:00:00Z", "x.tar.gz").Jira; got != c.want {
			t.Errorf("%v: jira %q, want %q", c.product, got, c.want)
		}
	}
}
