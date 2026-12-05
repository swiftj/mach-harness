package cleanup

import (
	"encoding/json"
	"strings"
	"testing"
)

// From 0.38.1's tests/test_never_blocked.py MeetingPointTest: a copy the merge station closed out because everything in it was
// already on main (another copy of its slice landed first, as a commit of its own) is cleaned up as merged, never as
// abandoned, though its own branch never reached main.
func TestACopyClosedOutAsAlreadyOnMainIsCleanedUpAsMerged(t *testing.T) {
	t.Parallel()
	s := fixture(t, "approved")
	s.Git("merge", "-q", "--squash", "feature/LOCAL-001")
	s.Git("commit", "-q", "-m", "the other copy of SLICE-001")
	landed := strings.TrimSpace(s.Git("rev-parse", "HEAD"))
	var cell map[string]any
	if err := json.Unmarshal([]byte(s.Read(".factory/worktrees/LOCAL-001/cell.json")), &cell); err != nil {
		t.Fatal(err)
	}
	head := strings.TrimSpace(s.GitIn(s.work, "rev-parse", "HEAD"))
	cell["stage"] = "merged"
	cell["merged"] = map[string]any{"at": "2026-12-04T09:00:00+00:00", "method": "local", "landed_commit": head, "already_on_main": landed, "by_person": true}
	s.Record(".factory/worktrees/LOCAL-001/cell.json", cell)
	p := s.ok("plan", "LOCAL-001")
	if p.get("allowed") != true || p.str("outcome") != "merged" {
		t.Fatal(p)
	}
}
