package build

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"mach/internal/cli"
	"mach/internal/refusal"
	"mach/internal/station/build/brief"
	"mach/internal/station/build/core"
	"mach/internal/station/review"
	"mach/internal/store"
	"mach/internal/work"
)

// The review's notes pass at the build station (0.54.0): the panel approved a round with notes the project (or a person)
// asks to have fixed once. The revision starts like any other, on the same branch, but it is no new judging round: the
// build's loop stays as it is, so the review of the fix is a repeat of the round that approved, and the pass never
// counts toward review.max_loops. The builder answers every note, by changing the code (a task, as in any revision) or
// with its reason for leaving it; the finish records the answers with the review station. When every note is answered
// with a reason and no code changed, the panel's approval stands and the ticket goes on with no new verification or
// review.

// reasonLimit is the most a builder's reason for leaving a note may hold: one or two sentences.
const reasonLimit = 600

// reviseNotes starts the notes pass's revision.
func (s *station) reviseNotes(b *core.Build, waiting *review.NotesWaiting) (*ReviseAnswer, error) {
	pass := waiting.Pass
	data, err := os.ReadFile(waiting.File)
	if err != nil {
		return nil, fmt.Errorf("reading the notes to fix of round %s: %w", pass.Label, err)
	}
	name := "review-notes-" + pass.Label + ".md"
	if err := store.WriteFile(b.File(name), data, 0o644); err != nil {
		return nil, err
	}
	notes := []core.NoteRef{}
	for _, n := range waiting.Notes {
		notes = append(notes, core.NoteRef{N: n.N, Seat: n.Seat, Weight: n.Weight, Title: n.Title, File: n.File, Line: n.Line})
	}
	b.Record.NotesPass = &core.NotesWork{Round: pass.Label, Findings: name, Head: pass.Head, Loop: b.Record.Loop, Notes: notes,
		Answers: []core.NoteAnswer{}, Open: true}
	if err := b.UpdateInfo(func(c *work.Cell) error { c.Stage = work.Building; return nil }); err != nil {
		return nil, err
	}
	written := brief.Ensure(b, nil)
	if err := b.Save(); err != nil {
		return nil, err
	}
	if err := review.NotesFixing(b.Ticket); err != nil {
		return nil, err
	}
	b.Log().Enter("build", map[string]any{"stage": "building", "revision": b.Record.Loop, "notes_pass": true, "notes": len(notes)})
	copied := b.File(name)
	a := &ReviseAnswer{Status: "FIXING_NOTES", Loop: b.Record.Loop, Findings: &copied, NotesPass: true, Notes: len(notes),
		Next: fmt.Sprintf("The panel approved round %s, and the project asks to have its notes fixed once; this is not a rejection and uses "+
			"no round. Read %s first. For each note, either change the code (add a task with 'add-task' and work it with red, green and done, "+
			"as in any revision) and record %s answer-note %s <n> --changed, or leave the code as it is and record %s answer-note %s <n> "+
			"--reason \"<why, in one or two sentences>\": a note can be wrong or a matter of taste. Answer every note, then run %s finish %s.",
			pass.Label, copied, b.Command(), b.ID, b.Command(), b.ID, b.Command(), b.ID)}
	if written != nil {
		a.Brief = b.File(brief.File)
	}
	return a, nil
}

// NoteAnswered is the answer of answer-note.
type NoteAnswered struct {
	Status   string `json:"status"` // "ANSWERED"
	Note     int    `json:"note"`
	Changed  bool   `json:"changed"`
	Reason   string `json:"reason,omitzero"`
	Answered int    `json:"answered"`
	Notes    int    `json:"notes"`
	Next     string `json:"next"`
}

func (a *NoteAnswered) Words() string {
	how := "answered with a reason"
	if a.Changed {
		how = "answered by a change"
	}
	return lines(fmt.Sprintf("Note %d is %s (%d of %d answered).", a.Note, how, a.Answered, a.Notes), "Next: "+a.Next)
}

func (s *station) runAnswerNote(c *cli.Call, o *Options) (any, error) {
	b, err := s.open(c, o.Ticket)
	if err != nil {
		return nil, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(o.Task))
	if err != nil {
		return nil, cli.Usagef("name the note by its number: %s answer-note %s <n> --changed | --reason \"<why>\"", core.Cmd, o.Ticket)
	}
	if o.Changed == o.Reason.Set {
		return nil, cli.Usagef("give --changed, or --reason \"<why the code stays as it is>\", one of them")
	}
	return s.AnswerNote(b, n, o.Changed, o.Reason.Value)
}

// AnswerNote records the builder's answer to one note of the notes pass: it changed the code, or its reason for leaving
// it. Answering a note again replaces the earlier answer.
func (s *station) AnswerNote(b *core.Build, n int, changed bool, reason string) (*NoteAnswered, error) {
	if err := b.RequireStarted(); err != nil {
		return nil, err
	}
	pass := b.Record.NotesPass
	if !b.Record.NotesOpen() || b.Info.Stage != work.Building {
		return nil, refusal.New("no-notes-pass", "This ticket is not fixing a review's notes, so there is no note to answer. Findings of a rejected "+
			"round are answered with tasks, as the revision says.")
	}
	known := false
	for _, note := range pass.Notes {
		known = known || note.N == n
	}
	if !known {
		return nil, refusal.Newf("note-unknown", "There is no note %d: the notes are numbered 1 to %d in %s.", n, len(pass.Notes), b.File(pass.Findings))
	}
	reason = strings.Join(strings.Fields(reason), " ")
	if !changed && len([]rune(reason)) < 10 {
		return nil, refusal.New("reason-missing", "--reason must say, in one or two sentences, why the code stays as it is.")
	}
	if len([]rune(reason)) > reasonLimit {
		return nil, refusal.Newf("reason-too-long", "The reason must be one or two sentences, at most %d characters.", reasonLimit)
	}
	kept := []core.NoteAnswer{}
	for _, a := range pass.Answers {
		if a.N != n {
			kept = append(kept, a)
		}
	}
	answer := core.NoteAnswer{N: n, Changed: changed, At: b.Stamp()}
	if !changed {
		answer.Reason = reason
	}
	pass.Answers = append(kept, answer)
	if err := b.Save(); err != nil {
		return nil, err
	}
	left := unanswered(pass)
	next := fmt.Sprintf("Answer the notes still open (%s).", joinInts(left))
	if len(left) == 0 {
		next = fmt.Sprintf("Every note is answered: run %s finish %s.", b.Command(), b.ID)
	}
	return &NoteAnswered{Status: "ANSWERED", Note: n, Changed: changed, Reason: answer.Reason, Answered: len(pass.Notes) - len(left),
		Notes: len(pass.Notes), Next: next}, nil
}

// unanswered are the notes not answered yet, by number.
func unanswered(pass *core.NotesWork) []int {
	done := map[int]bool{}
	for _, a := range pass.Answers {
		done[a.N] = true
	}
	var out []int
	for _, n := range pass.Notes {
		if !done[n.N] {
			out = append(out, n.N)
		}
	}
	return out
}

func joinInts(ns []int) string {
	var parts []string
	for _, n := range ns {
		parts = append(parts, strconv.Itoa(n))
	}
	return strings.Join(parts, ", ")
}

// notesProblems are what stops the finish of a notes pass: a note not answered, or a note answered by a change when the
// code did not change since the panel approved.
func notesProblems(b *core.Build) []string {
	if !b.Record.NotesOpen() {
		return nil
	}
	pass := b.Record.NotesPass
	var out []string
	if left := unanswered(pass); len(left) > 0 {
		out = append(out, fmt.Sprintf("Notes not answered: %s. Answer each with %s answer-note %s <n> --changed, or --reason \"<why the code "+
			"stays as it is>\".", joinInts(left), b.Command(), b.ID))
	}
	if b.Head() == pass.Head {
		var claimed []int
		for _, a := range pass.Answers {
			if a.Changed {
				claimed = append(claimed, a.N)
			}
		}
		if len(claimed) > 0 {
			out = append(out, fmt.Sprintf("Notes %s are answered by a change, but no code changed since the panel approved it. Make the change "+
				"in a task, or answer them with --reason.", joinInts(claimed)))
		}
	}
	return out
}

// finishNotes records the answers of a finished notes pass with the review station. Restored is the approval in force
// again when no code changed ("" otherwise).
func finishNotes(b *core.Build) (string, error) {
	pass := b.Record.NotesPass
	answers := []review.NoteAnswer{}
	for _, a := range pass.Answers {
		answers = append(answers, review.NoteAnswer{N: a.N, Changed: a.Changed, Reason: a.Reason, At: a.At})
	}
	done, err := review.RecordNoteAnswers(b.Ticket, answers, b.Head(), b.Stamp())
	if err != nil {
		return "", err
	}
	pass.Open = false
	if cell, err := b.Ticket.Cell(); err == nil {
		b.Info = cell
	}
	return done.Restored, nil
}
