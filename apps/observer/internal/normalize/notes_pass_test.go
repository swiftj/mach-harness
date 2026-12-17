package normalize

import "testing"

// 0.54.0, revision 13: a round the panel approved whose notes go back to the builder once is decided NOTES_TO_FIX. It
// is served as itself, never as the REJECTED an unknown outcome falls back to.
func TestANotesPassIsServedAsItselfNeverAsARejection(t *testing.T) {
	l := NewLifecycle("T-1", "0a1b2c3d", provRoot, NewIdentity())
	decided := map[string]any{"decision": "NOTES_TO_FIX", "approvals": 3, "needed": 2, "votes": map[string]any{"architecture": "APPROVE"},
		"blockers": 0, "security_veto": false, "human_approval_required": false}
	d := m15Served(t, m15Lifecycle(t, l, 1, "review.decided", "review", "review#1", 1, decided))
	if d["outcome"] != "NOTES_TO_FIX" {
		t.Fatalf("outcome %v", d["outcome"])
	}
}
