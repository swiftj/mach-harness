package belt_test

import (
	"strings"
	"testing"
)

// 0.54.0: an approval whose notes go back to the builder once is the builder's revision, never a stop; it says it is not
// a rejection and uses no round. A person asking for it says who.
func TestANotesPassIsTheBuildersRevisionNotAStop(t *testing.T) {
	t.Parallel()
	p := fixture(t, "approved")
	notes := p.Path(".factory", "worktrees", ticketID, "review", "round-1", "notes-to-fix.md")
	p.Write(".factory/worktrees/"+ticketID+"/review/round-1/notes-to-fix.md", "# Notes to fix\n")
	pass := map[string]any{"round": 1, "label": "1", "notes": 1, "level": "important", "held": "APPROVED", "head": "abc",
		"findings": "review/round-1/notes-to-fix.md", "landing": 0, "at": "2026-12-16T09:00:00Z", "status": "to-fix"}
	edit(t, p, "cell.json", map[string]any{"stage": "built", "review": "NOTES_TO_FIX", "notes_pass": pass})
	decision := map[string]any{"outcome": "NOTES_TO_FIX", "round": 1, "approved_as": "APPROVED", "notes_pass": map[string]any{"level": "important",
		"findings": notes, "notes": []any{map[string]any{"n": 1, "ref": "1/architecture/1", "seat": "architecture", "weight": "important", "title": "Name it"}}}}
	edit(t, p, "review/round-1/decision.json", decision)
	edit(t, p, "review/decision.json", decision)
	got := answer(p.Mach("next", ticketID))
	if s(got, "action") != "revise" || !strings.Contains(s(got, "reason"), "It uses no round") || s(got, "findings") != notes {
		t.Fatalf("%v", got)
	}
	if strings.Contains(strings.ToLower(s(got, "reason")), "rejected") {
		t.Fatalf("called a rejection: %v", got)
	}
	pass["asked_by"] = "Dana Smith"
	edit(t, p, "cell.json", map[string]any{"notes_pass": pass})
	if got := answer(p.Mach("next", ticketID)); !strings.Contains(s(got, "reason"), "Dana Smith asked to have its notes fixed first") {
		t.Fatalf("%v", got)
	}
}
