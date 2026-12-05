package review

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/config"
	"mach/internal/work"
)

func awaiting(t *testing.T, cfg map[string]any) *rig {
	t.Helper()
	r := begin(t, "High", cfg)
	r.cast()
	eq(t, r.tally()["outcome"].(string), "AWAITING_HUMAN", "outcome")
	return r
}

func TestApproveHumanIsRefusedUnlessThePanelApprovedAndAPersonIsNeeded(t *testing.T) {
	t.Parallel()
	r := verified(t)
	waiting := "not waiting for a person's approval"
	has(t, r.refused("not-awaiting-human", "approve-human", ticket, "--by", "Dana Smith"), waiting)
	r.start()
	has(t, r.refused("not-awaiting-human", "approve-human", ticket, "--by", "Dana Smith"), waiting)
	r.cast()
	eq(t, r.tally()["outcome"].(string), "APPROVED", "outcome")
	has(t, r.refused("not-awaiting-human", "approve-human", ticket, "--by", "Dana Smith"), waiting)
	eq(t, r.decision()["human_approval"], any(nil), "no approval")
	gate := r.log()[len(r.log())-1]
	eq(t, gate["station"].(string), "human-approval", "refused under the person's station")
}

func TestASignOffIsRecordedAndApprovesTheTicket(t *testing.T) {
	t.Parallel()
	r := awaiting(t, nil)
	has(t, r.refused("by-missing", "approve-human", ticket, "--by", " D "), "--by must name the person")
	eq(t, r.cellJSON()["stage"].(string), "awaiting-human", "a refusal changes nothing")
	done := r.ok("approve-human", ticket, "--by", "  Dana   Smith ", "--note", " Checked the billing path. ")
	eq(t, done["approved_by"].(string), "Dana Smith", "who")
	has(t, done["next"].(string), "feature/LOCAL-001 may be merged")
	d := r.decision()
	approval := d["human_approval"].(map[string]any)
	eq(t, d["outcome"].(string), "APPROVED", "outcome")
	eq(t, approval["note"].(string), "Checked the billing path.", "note")
	eq(t, approval["recorded_by"].(string), "an agent, on the person's instruction in conversation", "terminal by default")
	eq(t, r.roundDecision()["outcome"].(string), "APPROVED", "the round agrees")
	eq(t, r.cellJSON()["stage"].(string), "approved", "stage")
	r.refused("not-awaiting-human", "approve-human", ticket, "--by", "Dana Smith")
}

func TestAnApprovalMadeInTheFactoryFloorSaysSo(t *testing.T) {
	t.Parallel()
	r := awaiting(t, nil)
	r.ok("approve-human", ticket, "--by=Dana Smith", "--via=floor")
	eq(t, r.decision()["human_approval"].(map[string]any)["recorded_by"].(string), "a person, in the Factory Floor", "floor")
}

func TestApproveHumanIsRefusedWhenTheCodeChangedAfterTheVote(t *testing.T) {
	t.Parallel()
	r := awaiting(t, nil)
	r.commitInWork(map[string]string{"late.txt": "late\n"})
	has(t, r.refused("code-changed", "approve-human", ticket, "--by", "Dana Smith"), "code changed after the panel voted")
}

func TestAPersonCanSendItBackWithTheirReason(t *testing.T) {
	t.Parallel()
	r := awaiting(t, nil)
	has(t, r.refused("by-missing", "send-back", ticket, "--by", " D ", "--reason", "The error text is wrong."), "--by must name the person")
	has(t, r.refused("reason-missing", "send-back", ticket, "--by", "Dana Smith", "--reason", " no "), "in the person's own words")
	eq(t, r.cellJSON()["stage"].(string), "awaiting-human", "a refused send-back changes nothing")
	done := r.ok("send-back", ticket, "--by", " Dana  Smith ", "--reason", " The error text must name the field. ")
	eq(t, done["sent_back_by"].(string), "Dana Smith", "who")
	eq(t, done["outcome"].(string), "REJECTED", "outcome")
	has(t, done["next"].(string), "build revise")
	d := r.decision()
	eq(t, d["rejected_by"].(string), "a person", "rejected by")
	eq(t, d["human_send_back"].(map[string]any)["reason"].(string), "The error text must name the field.", "reason")
	text, _ := os.ReadFile(d["findings"].(string))
	has(t, string(text), "The error text must name the field.")
	has(t, string(text), d["panel_findings"].(string))
	eq(t, r.cellJSON()["stage"].(string), "built", "stage")
	r.refused("not-awaiting-human", "send-back", ticket, "--by", "Dana Smith", "--reason", "Again, the same thing.")
	log, _ := os.ReadFile(filepath.Join(r.cell, "lifecycle.jsonl"))
	if strings.Contains(string(log), "must name the field") {
		t.Fatal("the person's reason is in the lifecycle log")
	}
	has(t, string(log), `"decision":"SENT_BACK"`)
	failure := mustTicket(t, r).LastFailure()
	eq(t, failure.Station, "person", "work reads it as a person's send-back")
}

func mustTicket(t *testing.T, r *rig) *work.Ticket {
	t.Helper()
	tk, err := work.FindIn(r.Dir, ticket, work.Env{Now: r.Now})
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

func TestSendingBackInTheLastRoundGivesTheBuilderOneMoreRound(t *testing.T) {
	t.Parallel()
	r := awaiting(t, map[string]any{"review": map[string]any{"max_loops": 1}})
	done := r.ok("send-back", ticket, "--by", "Dana Smith", "--reason", "The error text must name the field.")
	carried := done["carried_on"].(map[string]any)
	eq(t, num(carried["round"]), 2, "round")
	eq(t, num(carried["max_rounds"]), 2, "max rounds")
	if strings.Contains(done["next"].(string), "blocked-requires-sme") {
		t.Fatal("a send-back never stops the ticket")
	}
	eq(t, r.cellJSON()["stage"].(string), "built", "stage")
	guidance, _ := os.ReadFile(carried["guidance"].(string))
	has(t, string(guidance), "> The error text must name the field.")
}

// The merge station voided the approval: the re-review opens round-1.1 and the voided round is untouched.
func TestAVoidedApprovalIsKeptAndTheReReviewOpensANewFolder(t *testing.T) {
	t.Parallel()
	r := awaiting(t, nil)
	r.ok("approve-human", ticket, "--by", "Release Owner")
	approved := r.roundDecision()["head"].(string)
	has(t, r.refused("already-tallied", "tally", ticket), "already tallied")
	m, _ := r.submit("security").Refused("already-tallied")
	has(t, m, "already decided")
	head := r.commitInWork(map[string]string{"late.txt": "late\n"})
	if err := Void(mustTicket(t, r), VoidRecord{Reason: "The branch changed after it was approved.", BranchCommit: head}, "2026-12-04T10:00:00+00:00"); err != nil {
		t.Fatal(err)
	}
	kept := r.roundDecision()
	eq(t, kept["outcome"].(string)+"/"+kept["outcome_before_void"].(string), "VOID/APPROVED", "voided")
	eq(t, kept["void"].(map[string]any)["approved_commit"].(string), approved, "approved commit")
	keptBytes, _ := os.ReadFile(filepath.Join(r.round, "decision.json"))
	r.reverify()
	s := r.start()
	repeat := filepath.Join(r.cell, "review", "round-1.1")
	eq(t, num(s["round"]), 1, "the same judging round")
	eq(t, s["packet"].(string), filepath.Join(repeat, "packet.json"), "in its own folder")
	r.round = repeat
	eq(t, r.packet()["repeat_of"].(string), filepath.Join(r.cell, "review", "round-1"), "repeat of")
	r.cast()
	eq(t, r.tally()["outcome"].(string), "AWAITING_HUMAN", "outcome")
	after, _ := os.ReadFile(filepath.Join(r.cell, "review", "round-1", "decision.json"))
	eq(t, string(after), string(keptBytes), "the voided round is untouched")
	r.edit("cell.json", map[string]any{"stage": "verified"})
	eq(t, r.start()["packet"].(string), filepath.Join(r.cell, "review", "round-1.2", "packet.json"), "a decided repeat is not reused")
}

// secondRound is the ticket rejected in round 1, revised with a README change, and verified again.
func secondRound(t *testing.T) *rig {
	t.Helper()
	r := verified(t)
	r.start()
	r.cast("architecture", "security")
	done := r.tally()
	eq(t, done["outcome"].(string), "REJECTED", "round 1")
	r.commitInWork(map[string]string{"README.md": "# Sample\n\nAddresses are validated.\n"})
	r.edit("build-report.json", map[string]any{"review_loop": 1})
	r.edit("build.json", map[string]any{"loop": 1})
	r.reverify()
	r.round = filepath.Join(r.cell, "review", "round-2")
	eq(t, num(r.start()["round"]), 2, "round 2")
	return r
}

func TestRoundTwoCarriesTheDeltaAndRestrictsBlockers(t *testing.T) {
	t.Parallel()
	r := secondRound(t)
	p := r.packet()
	delta := p["delta"].(map[string]any)
	eq(t, delta["files_changed"].([]any)[0].(string), "README.md", "what changed")
	eq(t, len(delta["files_changed"].([]any)), 1, "only that")
	eq(t, delta["earlier_blocker_files"].([]any)[0].(string), "app/invite.py", "earlier blockers")
	text, _ := os.ReadFile(delta["diff"].(string))
	has(t, string(text), "Addresses are validated.")
	if strings.Contains(string(text), "def invite") {
		t.Fatal("the delta holds round one's work")
	}
	eq(t, len(p["paths"].(map[string]any)["earlier_findings"].([]any)), 1, "round one's findings")
	has(t, r.bad("findings-invalid", "architecture", findings(blocker(map[string]any{"file": "tests/test_invite.py", "line": 1}))),
		"did not change since the previous round and had no blocker then")
	eq(t, r.vote("architecture", blocker(map[string]any{"file": "README.md", "line": 1}))["vote"].(string), "REJECT", "a blocker in what changed")
	eq(t, r.vote("security", blocker(nil))["vote"].(string), "REJECT", "an earlier blocker raised again")
	eq(t, r.vote("product", note(map[string]any{"file": "tests/test_invite.py", "line": 1}),
		blocker(map[string]any{"file": "evidence/consumer-run.log", "line": 1, "rule": "AC-01"}))["vote"].(string), "REJECT", "notes are free, evidence always")
}

func TestALaterRoundCanRaiseANewHighSecurityBlockerOnAnyFile(t *testing.T) {
	t.Parallel()
	r := secondRound(t)
	sec := security("high", map[string]any{"file": "tests/test_invite.py", "line": 1, "rule": "REVIEW.md: no secrets"})
	has(t, r.bad("findings-invalid", "architecture", findings(blocker(map[string]any{"file": "tests/test_invite.py", "line": 1}))), "a high or critical security defect is the exception")
	medium := security("medium", map[string]any{"file": "tests/test_invite.py", "line": 1})
	has(t, r.bad("findings-invalid", "architecture", findings(medium)), "did not change since the previous round")
	r.vote("architecture", sec)
	stored := r.readJSON(filepath.Join(r.round, "votes", "architecture.json"))["findings"].([]any)[0].(map[string]any)
	eq(t, stored["new_in_delta"].(bool), true, "new in delta")
	r.vote("security")
	r.vote("product")
	done := r.tally()
	eq(t, done["outcome"].(string)+"/"+itoa(num(done["round"])), "REJECTED/2", "a failed round")
	text, _ := os.ReadFile(filepath.Join(r.round, "findings.md"))
	has(t, string(text), "Newly found in this round.")
}

// A person's start made while a review is under way reaches the tally: round 3 of 3 by the packet is round 1 now.
func TestAResetDuringTheReviewReachesTheTally(t *testing.T) {
	t.Parallel()
	r := verified(t)
	r.edit("build-report.json", map[string]any{"review_loop": 2})
	r.edit("build.json", map[string]any{"loop": 2})
	r.start()
	r.round = filepath.Join(r.cell, "review", "round-3")
	r.writeJSON(filepath.Join(r.cell, "rounds.json"), map[string]any{"rounds_base": 2, "extra_rounds": 0, "carried_on": []any{}})
	r.cast("architecture", "product")
	eq(t, r.tally()["outcome"].(string), "REJECTED", "round 1 of 3 now: not the last")
	text, _ := os.ReadFile(filepath.Join(r.round, "findings.md"))
	has(t, string(text), "round 1\n")
}

// Review escalates at round 3 of 3, and a person's carry-on (work's) gives round 4 of 4.
func TestEscalatedByReviewThenCarriedOn(t *testing.T) {
	t.Parallel()
	r := verified(t)
	r.edit("build-report.json", map[string]any{"review_loop": 2})
	r.edit("build.json", map[string]any{"loop": 2})
	r.start()
	r.round = filepath.Join(r.cell, "review", "round-3")
	r.cast("architecture", "product")
	done := r.tally()
	eq(t, done["outcome"].(string), "ESCALATE", "outcome")
	if strings.Contains(strings.ToLower(done["next"].(string)), "abandon") {
		t.Fatal("abandoning is never offered")
	}
	tk := mustTicket(t, r)
	carried, err := tk.CarryOn(config.Default(), work.CarryOnArgs{By: "Dana Smith", Guidance: "Name the field in the error."})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, carried.Round, 4, "round")
	eq(t, carried.MaxRounds, 4, "max rounds")
	eq(t, val(carried.Findings), filepath.Join(r.round, "findings.md"), "the findings the builder answers")
}

func TestRatings(t *testing.T) {
	t.Parallel()
	r := started(t)
	r.vote("architecture", blocker(nil), nit(1))
	r.vote("security")
	r.vote("product", important(nil))
	before, _ := os.ReadFile(filepath.Join(r.round, "votes", "architecture.json"))
	done := r.ok("rate", ticket, "--finding", "1/architecture/2", "--not-useful", "--by", "the tech lead")
	eq(t, done["status"].(string)+"/"+done["rating"].(string), "RATED/not-useful", "rated")
	r.ok("rate", ticket, "--finding", "1/product/1", "--useful")
	r.ok("rate", ticket, "--finding", "1/architecture/2", "--useful", "--by", "the tech lead")
	r.ok("rate", ticket, "--finding", "1/architecture/1", "--useful", "--by", "the product manager")
	after, _ := os.ReadFile(filepath.Join(r.round, "votes", "architecture.json"))
	eq(t, string(after), string(before), "a vote file is never rewritten")
	var got []string
	for _, item := range r.readJSON(filepath.Join(r.round, "ratings.json"))["ratings"].([]any) {
		m := item.(map[string]any)
		weight, _ := m["weight"].(string)
		got = append(got, strings.Join([]string{m["finding"].(string), m["rating"].(string), m["by"].(string), m["severity"].(string), weight}, "|"))
	}
	eq(t, strings.Join(got, " "), "1/product/1|useful|a person|note|important 1/architecture/2|useful|the tech lead|note|nit "+
		"1/architecture/1|useful|the product manager|blocker|", "ratings")

	has(t, r.refused("finding-unknown", "rate", ticket, "--finding", "first", "--useful"), "must be <round>/<seat>/<n>")
	has(t, r.refused("finding-unknown", "rate", ticket, "--finding", "1/security/1", "--useful"), "no finding 1/security/1")
	has(t, r.refused("finding-unknown", "rate", ticket, "--finding", "2/product/1", "--useful"), "no finding 2/product/1")
	r.Env["MACH_EXECUTION_ID"] = "x0123456789ab"
	has(t, r.refused("unattended", "rate", ticket, "--finding", "1/product/1", "--useful"), "a person's word")
}

func TestCopyFindingsIsNamedForItsLoop(t *testing.T) {
	t.Parallel()
	r := newRig(t, "stopped")
	path, err := CopyFindings(mustTicket(t, r), 3, filepath.Join(r.cell, "review", "round-2", "findings.md"))
	if err != nil {
		t.Fatal(err)
	}
	eq(t, path, filepath.Join(r.cell, "review-findings-3.md"), "path")
	text, _ := os.ReadFile(path)
	has(t, string(text), "Email is never validated")
}
