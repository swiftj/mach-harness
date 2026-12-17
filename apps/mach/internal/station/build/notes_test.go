package build

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/station/review"
	"mach/internal/testkit"
	"mach/internal/work"
)

// waitingNotes is the built fixture as the review station leaves it after round 1 approved with one note to fix:
// review/round-1's decision NOTES_TO_FIX (approved_as APPROVED), its notes file, and cell.json's notes_pass.
func waitingNotes(t *testing.T) (*fixture, string) {
	t.Helper()
	f := newFixture(t, "built")
	head := strings.TrimSpace(f.GitIn(f.work, "rev-parse", "HEAD"))
	folder := filepath.Join(".factory", "worktrees", ticket, "review", "round-1")
	notes := f.Path(folder, review.NotesFile)
	if err := os.MkdirAll(filepath.Dir(notes), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(notes, []byte("# Notes to fix\n\n1. **Name the limit** (architecture, important; `README.md`).\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	file := "README.md"
	decision := map[string]any{"ticket_id": ticket, "round": 1, "risk": "Medium", "outcome": review.NotesToFix, "approved_as": "APPROVED",
		"approvals": 3, "approvals_needed": 2, "votes": map[string]any{}, "blockers": 0, "security_veto": false, "security_blockers": 0,
		"human_approval_required": false, "human_approval_reasons": []string{}, "human_approval": nil, "head": head, "findings": nil,
		"decided_at": "2026-12-16T10:00:00Z",
		"notes_pass": map[string]any{"level": "important", "findings": notes,
			"notes": []any{map[string]any{"n": 1, "ref": "1/architecture/1", "seat": "architecture", "weight": "important", "title": "Name the limit", "file": file, "line": nil}}}}
	f.Record(filepath.Join(folder, "decision.json"), decision)
	f.Record(filepath.Join(".factory", "worktrees", ticket, "review", "decision.json"), decision)
	t2, err := work.At(f.Dir, ticket, work.Env{Now: f.Now})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := t2.Update(func(c *work.Cell) error {
		c.Review = review.NotesToFix
		c.NotesPass = &work.NotesPass{Round: 1, Label: "1", Notes: 1, Level: "important", Held: "APPROVED", Head: head,
			Findings: "review/round-1/" + review.NotesFile, Status: work.NotesToFix}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return f, head
}

func TestTheNotesPassIsARevisionThatUsesNoRound(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f, approved := waitingNotes(t)
	var r ReviseAnswer
	f.Mach("build", "revise", ticket, "--findings", f.Path(".factory", "worktrees", ticket, "review", "round-1", review.NotesFile)).OK().Into(&r)
	if r.Status != "FIXING_NOTES" || !r.NotesPass || r.Notes != 1 || r.Loop != 0 || r.RoundsLeft != nil {
		t.Fatalf("revise answered %+v", r)
	}
	if f.build().Record.Loop != 0 || f.cell().Stage != work.Building || f.cell().NotesPass.Status != work.NotesFixing {
		t.Fatalf("the build's loop is %d and the cell %s, %s", f.build().Record.Loop, f.cell().Stage, f.cell().NotesPass.Status)
	}
	if !isFile(f.build().File("review-notes-1.md")) {
		t.Fatal("the notes were not copied")
	}
	if _, err := os.Stat(f.build().File("rounds.json")); err == nil {
		t.Fatal("the notes pass wrote the ticket's rounds")
	}
	f.refused("reason-missing", "build", "answer-note", ticket, "1", "--reason", "no")
	f.refused("note-unknown", "build", "answer-note", ticket, "2", "--reason", "It stays as it is for now.")
	if !strings.Contains(f.refused("not-finished", "build", "finish", ticket), "Notes not answered: 1.") {
		t.Fatal("a finish with a note unanswered went through")
	}
	f.Mach("build", "answer-note", ticket, "1", "--changed").OK()
	if !strings.Contains(f.refused("not-finished", "build", "finish", ticket), "no code changed since the panel approved it") {
		t.Fatal("a note answered by a change went through with no change")
	}
	var added TaskAnswer
	f.Mach("build", "add-task", ticket, "--kind", "docs", "--text", "Name the limit (FR-01)", "--file", "README.md").OK().Into(&added)
	if added.Task != "R0-T01" {
		t.Fatalf("add-task answered %+v", added)
	}
	f.put(map[string]string{"README.md": "# Sample\n\nThe limit is three.\n"})
	f.Mach("build", "done", ticket, added.Task).OK()
	var built BuiltAnswer
	f.Mach("build", "finish", ticket).OK().Into(&built)
	if built.ApprovalStands != "" || !strings.Contains(built.Next, "verified, then reviewed again as a repeat of round 1") {
		t.Fatalf("finish answered %+v", built)
	}
	cell := f.cell()
	if cell.Stage != work.Built || cell.NotesPass.Status != work.NotesFixed || cell.NotesPass.Changed != 1 || f.build().Record.Loop != 0 {
		t.Fatalf("after the finish: %s %+v", cell.Stage, cell.NotesPass)
	}
	if strings.TrimSpace(f.GitIn(f.work, "rev-parse", "HEAD")) == approved {
		t.Fatal("the fix made no commit")
	}
}

func TestNotesAnsweredWithAReasonAndNoChangeKeepTheApproval(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f, _ := waitingNotes(t)
	f.Mach("build", "revise", ticket).OK()
	var answered NoteAnswered
	f.Mach("build", "answer-note", ticket, "1", "--reason", "The README already names the limit in its first line.").OK().Into(&answered)
	if answered.Answered != 1 || !strings.Contains(answered.Next, "finish") {
		t.Fatalf("answer-note answered %+v", answered)
	}
	var built BuiltAnswer
	f.Mach("build", "finish", ticket).OK().Into(&built)
	if built.ApprovalStands != "APPROVED" || !strings.Contains(built.Next, "the panel's approval stands") {
		t.Fatalf("finish answered %+v", built)
	}
	cell := f.cell()
	if cell.Stage != work.Approved || cell.Review != "APPROVED" || cell.NotesPass.Status != work.NotesAnswered || cell.NotesPass.Reasoned != 1 {
		t.Fatalf("after the finish: %s %s %+v", cell.Stage, cell.Review, cell.NotesPass)
	}
	exited := f.events("station.exited")
	if last := exited[len(exited)-1].Data; last["outcome"] != "notes-answered" || last["stage"] != "approved" {
		t.Fatalf("station.exited %v", last)
	}
	report := f.read("build-report.json")
	if !strings.Contains(report, "The README already names the limit in its first line.") {
		t.Fatal("the build report does not carry the answer")
	}
}
