package review

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mach/internal/work"
)

// fixNotes is a verified ticket of tier risk under review.fix_notes = level, its first round started.
func fixNotes(t *testing.T, risk, level string) *rig {
	t.Helper()
	return begin(t, risk, map[string]any{"review": map[string]any{"fix_notes": level}})
}

func (r *rig) ticket() *work.Ticket {
	r.t.Helper()
	tk, err := work.At(r.Dir, ticket, work.Env{Now: func() time.Time { return time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC) }})
	if err != nil {
		r.t.Fatal(err)
	}
	return tk
}

func (r *rig) notesPass() map[string]any {
	r.t.Helper()
	pass, _ := r.cellJSON()["notes_pass"].(map[string]any)
	return pass
}

func (r *rig) roundsFile() string {
	data, _ := os.ReadFile(filepath.Join(r.cell, "rounds.json"))
	return string(data)
}

// approvedWithNotes casts an approving round with one important note, one nit and one advisory-free note from product.
func (r *rig) approvedWithNotes() {
	r.t.Helper()
	r.vote("architecture", note(map[string]any{"title": "Name the retry limit", "file": "app/invite.py", "line": 4}))
	r.vote("security")
	r.vote("product", note(map[string]any{"title": "Spelling in the README", "weight": "nit"}))
}

func TestAnApprovedRoundWithImportantNotesGoesBackToTheBuilderOnceUsingNoRound(t *testing.T) {
	t.Parallel()
	r := fixNotes(t, "", "important")
	rounds := r.roundsFile()
	r.approvedWithNotes()
	out := r.tally()
	eq(t, out["outcome"].(string), NotesToFix, "outcome")
	has(t, out["next"].(string), "This is not a rejection and uses no round")
	has(t, out["next"].(string), "build revise "+ticket+" --findings")
	d := r.roundDecision()
	eq(t, d["outcome"].(string), NotesToFix, "the round's outcome")
	eq(t, d["approved_as"].(string), "APPROVED", "the approval is recorded, not in force")
	notes := d["notes_pass"].(map[string]any)["notes"].([]any)
	eq(t, len(notes), 1, "only the important note goes to the builder at the level important")
	eq(t, notes[0].(map[string]any)["seat"].(string), "architecture", "its seat")
	cell := r.cellJSON()
	eq(t, cell["stage"].(string), "built", "back to the build station")
	eq(t, cell["review"].(string), NotesToFix, "the cell's review outcome")
	pass := r.notesPass()
	eq(t, pass["status"].(string), work.NotesToFix, "status")
	eq(t, pass["label"].(string), "1", "the round it came from")
	eq(t, pass["level"].(string), "important", "the level in force")
	eq(t, num(pass["notes"]), 1, "how many notes")
	text, err := os.ReadFile(filepath.Join(r.round, NotesFile))
	if err != nil {
		t.Fatal(err)
	}
	has(t, string(text), "The review panel approved round 1.")
	has(t, string(text), "**Name the retry limit** (architecture, important; `app/invite.py:4`)")
	has(t, string(text), "build answer-note "+ticket+" <n> --reason")
	if strings.Contains(string(text), "Spelling in the README") {
		t.Fatal("a nit went to the builder at the level important")
	}
	findings, _ := os.ReadFile(filepath.Join(r.round, "findings.md"))
	has(t, string(findings), "This is not a rejection and uses no round.")
	eq(t, r.roundsFile(), rounds, "no round is granted or counted")
	for _, e := range r.log() {
		if e["type"] == "review.decided" {
			eq(t, e["data"].(map[string]any)["decision"].(string), NotesToFix, "the lifecycle's decision")
		}
	}
	got, _ := os.ReadFile(filepath.Join(r.cell, "lifecycle.jsonl"))
	if strings.Contains(string(got), `"human-approval"`) {
		t.Fatal("a person's approval was asked for while the notes are being fixed")
	}
}

func TestTheSettingOffOrNoNotesAtTheLevelLetsTheRoundGoOn(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, risk, level, want string
		cfg                     map[string]any
	}{
		{"off by default", "", "", "APPROVED", nil},
		{"only nits at the level important", "", "important", "APPROVED", nil},
		{"a tier set to none overrides the project", "", "", "APPROVED", map[string]any{"fix_notes": "all", "medium": map[string]any{"fix_notes": "none"}}},
		{"an unknown value reads as none", "", "", "APPROVED", map[string]any{"fix_notes": "sometimes"}},
		{"all takes nits too", "", "all", NotesToFix, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cfg := c.cfg
			if cfg == nil && c.level != "" {
				cfg = map[string]any{"fix_notes": c.level}
			}
			var r *rig
			if cfg == nil {
				r = begin(t, c.risk, nil)
			} else {
				r = begin(t, c.risk, map[string]any{"review": cfg})
			}
			r.vote("architecture")
			r.vote("security")
			r.vote("product", note(map[string]any{"weight": "nit"}))
			eq(t, r.tally()["outcome"].(string), c.want, "outcome")
		})
	}
}

func TestAnsweringEveryNoteWithAReasonKeepsTheApprovalInForce(t *testing.T) {
	t.Parallel()
	r := fixNotes(t, "High", "important")
	r.approvedWithNotes()
	eq(t, r.tally()["outcome"].(string), NotesToFix, "outcome")
	eq(t, r.roundDecision()["approved_as"].(string), "AWAITING_HUMAN", "a High tier's approval needs a person")
	tk := r.ticket()
	head := r.GitIn(r.work, "rev-parse", "HEAD")
	done, err := RecordNoteAnswers(tk, []NoteAnswer{{N: 1, Reason: "The limit is named in the spec's own words already."}}, head, "")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, done.Restored, "AWAITING_HUMAN", "the earlier approval is in force again")
	eq(t, r.cellJSON()["stage"].(string), "awaiting-human", "a person approves it next")
	eq(t, r.notesPass()["status"].(string), work.NotesAnswered, "status")
	eq(t, num(r.notesPass()["answered_with_reason"]), 1, "answered with a reason")
	d := r.decision()
	eq(t, d["outcome"].(string), "AWAITING_HUMAN", "the latest decision")
	answers := d["notes_pass"].(map[string]any)["answers"].([]any)
	eq(t, answers[0].(map[string]any)["reason"].(string), "The limit is named in the spec's own words already.", "the answer is kept")
	r.ok("approve-human", ticket, "--by", "Dana Smith")
	eq(t, r.cellJSON()["stage"].(string), "approved", "approved by a person after the pass")
}

func TestTheFixIsReviewedAsARepeatOfTheRoundAndNewNotesStayNotes(t *testing.T) {
	t.Parallel()
	r := fixNotes(t, "", "important")
	r.edit("build-report.json", map[string]any{"review_loop": 2})
	r.start() // round 3: the ticket's last
	r.round = filepath.Join(r.cell, "review", "round-3")
	rounds := r.roundsFile()
	r.approvedWithNotes()
	eq(t, r.tally()["outcome"].(string), NotesToFix, "a last round's approval with notes goes to the notes pass, never a stop")
	approved := r.GitIn(r.work, "rev-parse", "HEAD")
	head := r.commitInWork(map[string]string{"app/limit.py": "RETRY_LIMIT = 3\n"})
	if _, err := RecordNoteAnswers(r.ticket(), []NoteAnswer{{N: 1, Changed: true}}, head, ""); err != nil {
		t.Fatal(err)
	}
	eq(t, r.notesPass()["status"].(string), work.NotesFixed, "status")
	r.reverify()
	started := r.start()
	eq(t, num(started["round"]), 3, "the same judging round")
	eq(t, num(started["max_rounds"]), 3, "no round granted")
	r.round = filepath.Join(r.cell, "review", "round-3.1")
	p := r.packet()
	eq(t, p["repeat_of"].(string), filepath.Join(r.cell, "review", "round-3"), "a repeat of the round that approved")
	eq(t, p["delta"].(map[string]any)["since_commit"].(string), approved, "the delta starts at the approved commit")
	pn := p["notes_pass"].(map[string]any)
	eq(t, pn["round"].(string), "3", "the notes' round")
	eq(t, pn["answers"].([]any)[0].(map[string]any)["changed"].(bool), true, "the builder's answer is shown")
	r.vote("architecture", note(map[string]any{"title": "Another thought"}))
	r.vote("security")
	r.vote("product")
	out := r.tally()
	eq(t, out["outcome"].(string), "APPROVED", "new notes stay notes once the pass is made")
	has(t, out["next"].(string), "Of the 1 notes from round 3, the builder changed the code for 1")
	e := r.roundDecision()["earlier_notes"].(map[string]any)
	eq(t, num(e["new_notes"]), 1, "new notes left as notes")
	eq(t, r.notesPass()["reviewed_in"].(string), "3.1", "reviewed in the repeat")
	eq(t, r.roundsFile(), rounds, "no round was granted or used")
	findings, _ := os.ReadFile(filepath.Join(r.round, "findings.md"))
	has(t, string(findings), "## The earlier notes and the builder's answers")
}

func TestABlockerOnTheFixCountsAsAnyFailedRound(t *testing.T) {
	t.Parallel()
	r := fixNotes(t, "", "important")
	r.edit("build-report.json", map[string]any{"review_loop": 2})
	r.start()
	r.round = filepath.Join(r.cell, "review", "round-3")
	r.approvedWithNotes()
	r.tally()
	head := r.commitInWork(map[string]string{"app/limit.py": "RETRY_LIMIT = 3\n"})
	if _, err := RecordNoteAnswers(r.ticket(), []NoteAnswer{{N: 1, Changed: true}}, head, ""); err != nil {
		t.Fatal(err)
	}
	r.reverify()
	r.start()
	r.round = filepath.Join(r.cell, "review", "round-3.1")
	r.vote("architecture", blocker(map[string]any{"file": "app/limit.py", "line": 1}))
	r.vote("security")
	r.vote("product", blocker(map[string]any{"file": "app/limit.py", "line": 1}))
	eq(t, r.tally()["outcome"].(string), "ESCALATE", "the fix drew a blocker in the ticket's last round")
}

func TestAPersonCanLetItGoOnWithoutThePassOrAskForOne(t *testing.T) {
	t.Parallel()
	t.Run("skip", func(t *testing.T) {
		t.Parallel()
		r := fixNotes(t, "", "important")
		r.approvedWithNotes()
		r.tally()
		has(t, r.refused("by-missing", "skip-notes", ticket, "--by", "D"), "--by must name")
		out := r.ok("skip-notes", ticket, "--by", "Dana Smith")
		eq(t, out["outcome"].(string), "APPROVED", "the approval is in force")
		eq(t, r.cellJSON()["stage"].(string), "approved", "it goes on")
		eq(t, r.notesPass()["skipped_by"].(string), "Dana Smith", "who let it go on")
		eq(t, r.decision()["notes_pass"].(map[string]any)["skipped_by"].(string), "Dana Smith", "the decision says so")
		r.refused("no-notes-pass", "skip-notes", ticket, "--by", "Dana Smith")
	})
	t.Run("ask with the setting off", func(t *testing.T) {
		t.Parallel()
		r := begin(t, "High", nil)
		r.approvedWithNotes()
		eq(t, r.tally()["outcome"].(string), "AWAITING_HUMAN", "the setting is off")
		out := r.ok("fix-notes", ticket, "--by", "Dana Smith")
		eq(t, out["outcome"].(string), NotesToFix, "outcome")
		eq(t, r.cellJSON()["stage"].(string), "built", "back to the builder")
		eq(t, r.notesPass()["asked_by"].(string), "Dana Smith", "who asked")
		eq(t, r.roundDecision()["approved_as"].(string), "AWAITING_HUMAN", "the approval held")
		has(t, r.refused("not-awaiting-human", "fix-notes", ticket, "--by", "Dana Smith"), "not waiting for a person's approval")
	})
	t.Run("a send-back starts a fresh life", func(t *testing.T) {
		t.Parallel()
		r := fixNotes(t, "High", "important")
		r.approvedWithNotes()
		r.tally()
		head := r.GitIn(r.work, "rev-parse", "HEAD")
		if _, err := RecordNoteAnswers(r.ticket(), []NoteAnswer{{N: 1, Reason: "It is named already, in the spec's words."}}, head, ""); err != nil {
			t.Fatal(err)
		}
		r.ok("send-back", ticket, "--by", "Dana Smith", "--reason", "Please handle the empty list as well.")
		cell := r.cellJSON()
		if cell["notes_pass"] != nil || len(cell["notes_passes_before"].([]any)) != 1 {
			t.Fatalf("the pass was not kept with the earlier life: %v", cell["notes_passes_before"])
		}
	})
}
