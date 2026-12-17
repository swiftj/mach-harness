package decide

import (
	"slices"
	"strings"
	"testing"

	"mach/internal/factory/decide/explain"
)

// 0.54.0: the review's notes pass. A ticket about to have its notes fixed is not a stop; a person naming it may let it go
// on without the pass.
func TestATicketAboutToFixItsNotesIsNotAStopButANamedOneMayGoOnWithoutIt(t *testing.T) {
	f := newFx(t)
	f.cell(ticket, map[string]any{"stage": "built", "review": "NOTES_TO_FIX", "notes_pass": map[string]any{"round": 2, "label": "2", "notes": 2,
		"level": "important", "held": "APPROVED", "head": "abc", "findings": "review/round-2/notes-to-fix.md", "landing": 0, "at": "2026-12-16T10:00:00Z",
		"status": "to-fix"}})
	f.write(ticket, "review/round-2/notes-to-fix.md", "# Notes to fix\n")
	f.steps[ticket] = explain.Step{Stage: explain.Ptr("built"), Action: "revise", Reason: "The review panel approved round 2 with notes."}
	if l := f.decide(); len(l.Tickets) != 0 {
		t.Fatalf("the notes pass is listed as waiting for a person: %+v", l.Tickets)
	}
	item := f.one(ticket)
	if item.State != "notes-pass" || !slices.Equal(keys(item)[:2], []string{"wait", "skip-notes"}) || !item.Options[0].Recommended {
		t.Fatalf("named: %s %v", item.State, keys(item))
	}
	if item.Situation.NotesPass == nil || item.Situation.NotesPass.Notes != 2 || item.Situation.NotesPass.Round != "2" {
		t.Fatalf("the situation does not say the notes pass: %+v", item.Situation.NotesPass)
	}
	if strings.Contains(strings.ToLower(item.Situation.Summary), "rejected") || strings.Contains(item.Situation.Summary, "failed") {
		t.Fatalf("the notes pass is called a rejection: %s", item.Situation.Summary)
	}
	f.answers["review skip-notes"] = map[string]any{"outcome": "APPROVED"}
	r := f.do(ticket, "skip-notes", "--by", "Dana Smith")
	if !slices.ContainsFunc(f.calls, func(c []string) bool { return len(c) > 1 && c[0] == "review" && c[1] == "skip-notes" }) {
		t.Fatalf("the review station was not asked: %v", f.calls)
	}
	if !strings.Contains(r.Now, "goes on without fixing the review's notes") {
		t.Fatalf("decide do answered %+v", r)
	}
}

func TestAPersonApprovingIsOfferedToHaveTheNotesFixedFirst(t *testing.T) {
	f := newFx(t)
	f.cell(ticket, map[string]any{"stage": "awaiting-human", "risk": "High"})
	f.write(ticket, "build.json", map[string]any{"loop": 0})
	f.write(ticket, "review/decision.json", map[string]any{"outcome": "AWAITING_HUMAN", "round": 1, "head": "abc",
		"findings": f.p.Path(".factory", "worktrees", ticket, "review", "round-1", "findings.md")})
	f.write(ticket, "review/round-1/findings.md", "# Findings\n")
	f.write(ticket, "review/round-1/packet.json", map[string]any{"ticket_id": ticket, "round": 1, "risk": "High", "head": "abc",
		"panel": []any{map[string]any{"role": "architecture", "focus": "", "model": "opus"}}})
	f.write(ticket, "review/round-1/votes/architecture.json", map[string]any{"reviewer": "architecture", "vote": "APPROVE", "findings": []any{
		map[string]any{"severity": "note", "title": "Name the limit", "detail": "It reads as a bare number.", "file": "app/a.py"}}})
	item := f.one(ticket)
	if !slices.Equal(keys(item), []string{"approve", "fix-notes", "send-back"}) {
		t.Fatalf("offered: %v", keys(item))
	}
	if o := optionOf(item, "fix-notes"); o.Label != "Have the notes fixed first" || !strings.Contains(o.Does, "using no round") {
		t.Fatalf("fix-notes: %+v", o)
	}
}
