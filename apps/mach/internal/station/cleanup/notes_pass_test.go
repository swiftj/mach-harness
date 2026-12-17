package cleanup

import "testing"

// 0.54.0: the run record says the notes pass made for this landing, with the notes fixed and answered; it is no round,
// so rounds and first_pass are as they were. A ticket that had none has no notes_pass at all.
func TestTheRunRecordSaysTheNotesPass(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.mergedByTheLine()
	record := func() *RunRecord {
		opened, err := openCell(s.Dir, "LOCAL-001")
		if err != nil {
			t.Fatal(err)
		}
		return runRecord(opened, &Plan{Outcome: "merged"}, "2026-12-16T09:00:00Z", "x.tar.gz")
	}
	before := record()
	if before.NotesPass != nil {
		t.Fatalf("a ticket with no notes pass: %+v", before.NotesPass)
	}
	s.cell(map[string]any{"notes_pass": map[string]any{"round": 1, "label": "1", "notes": 3, "level": "important", "held": "APPROVED",
		"head": "abc", "findings": "review/round-1/notes-to-fix.md", "landing": 0, "at": "2026-12-16T08:00:00Z", "status": "fixed",
		"changed": 2, "answered_with_reason": 1}})
	got := record()
	if got.NotesPass == nil || !got.NotesPass.Made || got.NotesPass.Notes != 3 || got.NotesPass.Fixed != 2 || got.NotesPass.Answered != 1 {
		t.Fatalf("notes_pass %+v", got.NotesPass)
	}
	if got.Rounds != before.Rounds || got.FirstPass != before.FirstPass || got.ReviewRejections != before.ReviewRejections {
		t.Fatalf("the notes pass changed the rounds: %d/%v/%d, was %d/%v/%d", got.Rounds, got.FirstPass, got.ReviewRejections,
			before.Rounds, before.FirstPass, before.ReviewRejections)
	}
	s.cell(map[string]any{"notes_pass": map[string]any{"round": 1, "label": "1", "notes": 3, "level": "important", "landing": 0,
		"status": "skipped", "skipped_by": "Dana Smith"}})
	if got := record().NotesPass; got == nil || got.Made || !got.Skipped {
		t.Fatalf("a pass a person skipped: %+v", got)
	}
}
