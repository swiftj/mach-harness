package audit

import (
	"slices"
	"strings"
	"testing"
)

// 0.38.1's tests/test_adr.py AuditNoteTest: the audit notes the required topics with no accepted ADR on the main branch, and the
// note changes neither the score nor the blockers.

func adrLBaseline(topics ...string) string {
	head := []string{"---", "status: accepted", "date: 2026-11-18", "applies-to:"}
	for _, t := range topics {
		head = append(head, "  - topic:"+t)
	}
	return strings.Join(append(head, "---", "", "# The project's basic technical decisions", "", "## Decision Outcome", "", "Python.", ""), "\n")
}

func TestTheAuditNotesMissingRequiredTopicsAndKeepsTheScore(t *testing.T) {
	t.Parallel()
	p := project(t, hardened(), "docs/adr/0000-baseline.md", adrLBaseline("language", "framework", "storage", "testing", "deployment", "coding-standards"))
	covered := audit(t, p, "--no-run")
	if len(covered.Notes) != 0 {
		t.Fatalf("notes with every topic covered: %v", covered.Notes)
	}
	p.Write("docs/adr/0000-baseline.md", adrLBaseline("language", "framework", "deployment", "coding-standards"))
	p.Commit("two topics fewer")
	without := audit(t, p, "--no-run")
	if len(without.Notes) == 0 {
		t.Fatal("no note")
	}
	for _, want := range []string{"Required topics with no accepted architecture decision (ADR) on the main branch in docs/adr: storage, testing.",
		"No ticket is planned until each has one"} {
		if !strings.Contains(without.Notes[0], want) {
			t.Errorf("want %q in %q", want, without.Notes[0])
		}
	}
	if without.ReadinessScore != covered.ReadinessScore || !slices.Equal(without.Blockers, covered.Blockers) {
		t.Errorf("score %d -> %d, blockers %v -> %v", covered.ReadinessScore, without.ReadinessScore, covered.Blockers, without.Blockers)
	}
}
