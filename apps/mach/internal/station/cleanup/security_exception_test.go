package cleanup

import (
	"maps"
	"testing"
)

// 0.38.1's tests/test_security_exception.py::RunRecordTest: the run record counts a person's security exceptions by identifiers
// and codes only: never the reason, never the person's name; the blocker it excepted is marked.
func TestTheRunRecordCountsExceptionsWithoutTheReasonOrTheName(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.mergedByTheLine()
	rule := "REVIEW.md: no secrets in logs"
	s.Record(".factory/worktrees/LOCAL-001/review/round-1/votes/product.json", map[string]any{"reviewer": "product", "verdict": "REJECT",
		"findings": []any{map[string]any{"severity": "blocker", "class": "security", "impact": "high", "rule": rule, "title": "The token is logged",
			"file": "app/invite.py"}}})
	s.Record(".factory/worktrees/LOCAL-001/review/round-1/votes/security.json", map[string]any{"reviewer": "security", "verdict": "APPROVE",
		"findings": []any{}})
	exception := map[string]any{"round": "1", "seat": "product", "index": 1, "title": "The token is logged", "rule": rule, "file": "app/invite.py",
		"class": "security", "impact": "high", "vetoed_as": "security-class", "head": s.GitIn(s.work, "rev-parse", "HEAD"), "by": "Dana Smith",
		"reason": "We accept the verbose log line for this internal build; it is rotated hourly.", "expires": "2026-12-07", "renews": nil}
	s.Record(".factory/worktrees/LOCAL-001/review/round-1/decision.json", map[string]any{"ticket_id": "LOCAL-001", "round": 1, "outcome": "APPROVED",
		"head": s.GitIn(s.work, "rev-parse", "HEAD"), "exceptions": []any{exception}})

	done := s.ok("run", "LOCAL-001")
	if done.get("record.record_version") != 2.0 {
		t.Error("an optional field added: the version stays")
	}
	items := done.list("record.security_exceptions")
	if len(items) != 1 {
		t.Fatalf("exceptions: %v", done.get("record.security_exceptions"))
	}
	item := answer(items[0].(map[string]any))
	want := map[string]any{"round": 1.0, "seat": "product", "index": 1.0, "impact": "high", "class": "security", "rule": rule}
	got := map[string]any{}
	for k := range want {
		got[k] = item.get(k)
	}
	if !maps.Equal(got, want) || item.str("expires") == "" {
		t.Errorf("exception: %v", item)
	}
	for _, kept := range []string{"reason", "by"} {
		if _, ok := item[kept]; ok {
			t.Errorf("the run record holds the exception's %s", kept)
		}
	}
	found := false
	for _, b := range done.list("record.blockers") {
		b := answer(b.(map[string]any))
		if b.str("reviewer") == "product" {
			found = true
			if b.str("class") != "security" || b.str("impact") != "high" || b.get("excepted") != true {
				t.Errorf("blocker: %v", b)
			}
		}
	}
	if !found {
		t.Error("the excepted blocker is in the record")
	}
}
