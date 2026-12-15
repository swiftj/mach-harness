package cleanup

import (
	"encoding/json/v2"
	"testing"
)

// An advisory seat's blocker (0.52.0) never stopped the ticket: the run record keeps it as an important note marked
// advisory, so the observe station does not count it among the blockers.
func TestTheRunRecordKeepsAnAdvisoryBlockerAsANote(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.mergedAndApproved()
	s.Write(".factory/worktrees/LOCAL-001/review/round-1/votes/team-panel.json", `{"reviewer": "team-panel", "vote": "REJECT", "advisory": true, "findings": [
		{"severity": "blocker", "advisory": true, "title": "House rule on retries", "detail": "No limit.", "file": "index.html", "rule": "house 3"}]}`)
	done := s.ok("run", "LOCAL-001", "--keep-archive")
	notes, _ := json.Marshal(done.get("record.notes"), json.Deterministic(true))
	if string(notes) != `[{"advisory":true,"file":"index.html","reviewer":"team-panel","round":1,"title":"House rule on retries","weight":"important"}]` {
		t.Fatal(string(notes))
	}
	if blockers, _ := done.get("record.blockers").([]any); len(blockers) != 0 {
		t.Fatal(blockers)
	}
}
