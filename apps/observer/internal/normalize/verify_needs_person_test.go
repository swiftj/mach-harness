package normalize

import "testing"

// 0.29.0: verify.py's NEEDS_PERSON verdict (a check nothing could prove, and nothing failed) is kept as the verification's
// status, so the Floor reads it as a stop for a person and never as a failed verification.
func TestTheNeedsPersonVerdictKeepsItsStatus(t *testing.T) {
	l := NewLifecycle("T-1", "0a1b2c3d", provRoot, NewIdentity())
	m15Lifecycle(t, l, 1, "station.entered", "verify", "verify#1", 1, map[string]any{"stage": "built"})
	ev := m15Lifecycle(t, l, 2, "gate.evaluated", "verify", "verify#1", 1, map[string]any{"gate": "verify.verdict", "outcome": "refuse",
		"reason_code": "NEEDS_PERSON", "overridden_by_reason": false})
	d := m15Served(t, ev)
	if d["status"] != "NEEDS_PERSON" || d["reason_code"] != "NEEDS_PERSON" {
		t.Fatalf("the NEEDS_PERSON verdict lost its status: %v", d)
	}
	ev = m15Lifecycle(t, l, 3, "gate.evaluated", "verify", "verify#1", 1, map[string]any{"gate": "verify.verdict", "outcome": "refuse",
		"reason_code": "SOMETHING_ELSE", "overridden_by_reason": false})
	if d := m15Served(t, ev); d["status"] != nil {
		t.Fatalf("an unknown verdict is served as a status: %v", d)
	}
}
