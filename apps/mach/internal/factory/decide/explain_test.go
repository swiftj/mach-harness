package decide

import (
	"strings"
	"testing"

	"mach/internal/factory/decide/explain"
)

// Written from 0.38.1 tests/test_explain.py (and the explain part of test_readers_lanes.py and
// test_security_exception.py): why a ticket failed, was sent back or waits, from its own records; nothing written.

func (f *fx) explain(id string) *explain.Report {
	f.t.Helper()
	before := snapshot(f.t, f.p.Dir)
	var r explain.Report
	f.p.Mach("explain", id).OK().Into(&r)
	if !mapsEqual(before, snapshot(f.t, f.p.Dir)) {
		f.t.Fatal("explain changed a file")
	}
	return &r
}

func TestAFailedVerificationNamesTheRuleItsEvidenceAndTheRounds(t *testing.T) {
	f := newFx(t)
	f.cell(ticket, map[string]any{"stage": "built"})
	f.write(ticket, "build.json", map[string]any{"loop": 0, "tasks": []any{}})
	f.write(ticket, "spec.json", map[string]any{"scenarios": []any{map[string]any{"id": "AC-02", "title": "A refund is shown"}}})
	f.write(ticket, "evidence/findings.md", "x")
	f.write(ticket, "evidence/summary.json", map[string]any{"status": "FAIL_WITH_EVIDENCE", "review_loop": 0, "checks": map[string]any{
		"AC-02": map[string]any{"result": "fail", "kind": "scenario", "note": "No refund row.", "evidence": []string{"ac-02.png"}}},
		"suite": map[string]any{"passed": false, "exit_code": 1, "log": "suite.log"}, "evidence_mode": map[string]any{"mode": "headless", "said": "No screen.", "why": "CI."}})
	r := f.explain(ticket)
	if r.HeadlineCode != "verification_failed" || r.RoundsUsed != 1 || r.MaxRounds != 3 || explain.Val(r.FindingsFile) != "evidence/findings.md" {
		t.Fatalf("%+v", r)
	}
	c := r.Causes[0]
	if explain.Val(c.ID) != "AC-02" || explain.Val(c.Requirement.Text) != "A refund is shown" || explain.Val(c.File) != "evidence/ac-02.png" || explain.Val(c.Detail) != "No refund row." {
		t.Errorf("%+v", c)
	}
	if r.Causes[1].Detail == nil || !strings.Contains(*r.Causes[1].Detail, "exit code 1") {
		t.Error(r.Causes[1])
	}
	if r.VerificationEvidence == nil || explain.Val(r.VerificationEvidence.Said) != "No screen." {
		t.Error("a change verified without screenshots says so")
	}
	if r.LastFailure == nil || explain.Val(r.LastFailure.Station) != "verify" {
		t.Errorf("%+v", r.LastFailure)
	}
	words := r.Words()
	for _, want := range []string{"LOCAL-001: Verification failed. Stage: built.", "- [verification] AC-02: A refund is shown", "Rounds: in round 1 of 3.", "Where: LOCAL-001: stage built"} {
		if !strings.Contains(words, want) {
			t.Errorf("missing %q in\n%s", want, words)
		}
	}
}

func TestAReviewRejectionNamesSeatRuleFileAndASecurityVeto(t *testing.T) {
	f := newFx(t)
	f.cell(ticket, map[string]any{"stage": "building"})
	f.write(ticket, "build.json", map[string]any{"loop": 1})
	f.write(ticket, "review/round-1/findings.md", "x")
	f.write(ticket, "review/round-1/votes/security.json", map[string]any{"reviewer": "security", "findings": []any{
		map[string]any{"severity": "blocker", "title": "Token in log", "detail": "The token is logged.", "rule": "INV-03", "file": "app/log.py", "line": 12,
			"class": "security", "impact": "high"}}})
	f.write(ticket, "review/decision.json", map[string]any{"outcome": "REJECTED", "round": 1})
	r := f.explain(ticket)
	c := r.Causes[0]
	if r.HeadlineCode != "review_rejected" || c.Seat != "security" || explain.Val(c.Rule) != "INV-03" || explain.Val(c.File) != "app/log.py" || *c.Line != 12 || !c.Veto ||
		explain.Val(c.Ref) != "1/security/1" || explain.Val(c.Detail) != "Token in log. The token is logged." {
		t.Errorf("%+v", c)
	}
	if !strings.Contains(r.Words(), ", security seat, security veto") {
		t.Error(r.Words())
	}
	// Approved over it: the blocker is outvoted, reported apart, and nothing failed.
	f.write(ticket, "review/decision.json", map[string]any{"outcome": "APPROVED", "round": 1, "exceptions": []any{
		map[string]any{"round": "1", "seat": "security", "index": 1, "by": "Dana Smith", "reason": "Test token.", "expires": "2026-01-01"}}})
	r = f.explain(ticket)
	if r.HeadlineCode != "nothing_failed" || len(r.OutvotedBlockers) != 1 || !r.OutvotedBlockers[0].Outvoted || r.OutvotedBlockers[0].Veto || !r.OutvotedBlockers[0].Excepted {
		t.Errorf("%+v", r)
	}
	if len(r.SecurityExceptions) != 1 || !r.SecurityExceptions[0].Expired || !r.SecurityExceptions[0].InForce {
		t.Errorf("%+v", r.SecurityExceptions)
	}
}

func TestABlockedTicketSaysItHasNoRoundsLeftAndAPersonsSendBackGivesTheirReason(t *testing.T) {
	f := newFx(t)
	f.cell(ticket, map[string]any{"stage": "blocked"})
	f.write(ticket, "build.json", map[string]any{"loop": 2, "tasks": []any{map[string]any{"id": "T01", "commit": "abc"}}})
	f.write(ticket, "review/decision.json", map[string]any{"outcome": "REJECTED", "round": 3, "rejected_by": "a person", "human_send_back": map[string]any{"reason": "The copy is wrong."}})
	f.write(ticket, "review/round-3/person-findings.md", "x")
	r := f.explain(ticket)
	if r.HeadlineCode != "escalated" || r.RoundsLeft != 0 || r.Causes[0].Kind != "blocked" || explain.Val(r.Causes[1].Detail) != "The copy is wrong." ||
		explain.Val(r.FindingsFile) != "review/round-3/person-findings.md" {
		t.Errorf("%+v", r)
	}
	if !strings.Contains(explain.Val(r.Causes[0].Detail), "It failed round 3 and had no rounds left") {
		t.Error(explain.Val(r.Causes[0].Detail))
	}
}

func TestWaitingAndUnknownAndFinishedTickets(t *testing.T) {
	f := newFx(t)
	f.cell(ticket, map[string]any{"stage": "awaiting-human"})
	f.write(ticket, "review/decision.json", map[string]any{"outcome": "AWAITING_HUMAN", "round": 1, "human_approval_reasons": []string{"High risk"}})
	r := f.explain(ticket)
	if r.HeadlineCode != "waiting_for_person" || r.Causes[0].Reasons[0] != "High risk" || r.Digest.NeedsPerson != explain.NeedsText["human-approval"] {
		t.Errorf("%+v", r)
	}
	if msg := f.refusedCode("unknown-ticket", "explain", "NOPE-1"); !strings.Contains(msg, "No work, archive, run record, local ticket or inbox record exists for NOPE-1") {
		t.Error(msg)
	}
	f.p.Write(".factory/archive/runs.jsonl", `{"ticket_id": "DONE-1", "outcome": "merged", "rounds": 1, "archive": null, "archive_kept": {"reason": "cleanup.archive is none."}}`+"\n")
	r = f.explain("DONE-1")
	if r.HeadlineCode != "finished" || !strings.Contains(r.Evidence, "The evidence files were not kept after cleanup (cleanup.archive). cleanup.archive is none.") {
		t.Errorf("%+v", r)
	}
	f.p.Write(".factory/archive/OLD-1.tar.gz", "not opened")
	if r = f.explain("OLD-1"); r.HeadlineCode != "archived" || explain.Val(r.Archive) != ".factory/archive/OLD-1.tar.gz" {
		t.Errorf("%+v", r)
	}
}

func TestARefusedBuildGateAndOverridesAreReported(t *testing.T) {
	f := newFx(t)
	f.cell(ticket, map[string]any{"stage": "building"})
	f.lifecycle(ticket, map[string]any{"station": "build", "type": "gate.evaluated", "data": map[string]any{"gate": "build.edit-task", "outcome": "refuse", "task": "T02"}})
	f.write(ticket, "build-report.json", map[string]any{"deviations": []any{map[string]any{"task": "T01", "type": "test-amended", "detail": "The fixture moved."}}})
	r := f.explain(ticket)
	if r.HeadlineCode != "build_gate_refused" || !strings.Contains(explain.Val(r.Causes[0].Detail), "(edit task)") || explain.Val(r.Causes[0].Task) != "T02" ||
		len(r.Overrides) != 1 || !strings.Contains(r.Words(), "Gate overrides recorded by the builder: 1") {
		t.Errorf("%+v", r)
	}
}

func TestCleanStripsControlAndFormatCharacters(t *testing.T) {
	t.Parallel()
	got := explain.Clean("a\x1b[31mb‮c​d\te\n"+strings.Repeat("x", 10), 12)
	if got != "a[31mbcd e …" {
		t.Errorf("%q", got)
	}
}

func TestABuildInLanesSaysHowFarEachHasGot(t *testing.T) {
	f := newFx(t)
	f.cell(ticket, map[string]any{"stage": "building"})
	f.write(ticket, "build.json", map[string]any{"tasks": []any{map[string]any{"id": "T01", "status": "done"}, map[string]any{"id": "T03", "status": "done"}},
		"lanes": map[string]any{"state": "open", "lanes": []any{map[string]any{"lane": "L1", "tasks": []string{"T01", "T02"}}, map[string]any{"lane": "L2", "tasks": []string{"T03"}}}}})
	f.write(ticket, "lanes/L1/lane.json", map[string]any{"status": "open", "last_step_at": "2026-12-04T08:00:00Z", "tasks": []any{map[string]any{"status": "done"}, map[string]any{"status": "pending"}}})
	f.write(ticket, "lanes/L2/lane.json", map[string]any{"status": "done", "tasks": []any{map[string]any{"status": "done"}}})
	r := f.explain(ticket)
	want := "The build is at its lanes: 2 lanes, built at the same time (L1 1 of 2 done, L2 1 of 1 done (finished)). When every lane is done the line joins them."
	if r.Lanes == nil || r.Lanes.Summary != want || r.Digest.Lanes != want {
		t.Fatalf("%+v", r.Lanes)
	}
	words := r.Words()
	if strings.Count(words, "The build is at its lanes") != 1 || !strings.Contains(words, "- [lanes] L1 (T01, T02): 1 of 2 done, open, last step at 2026-12-04T08:00:00Z") {
		t.Error(words)
	}
	f.write(ticket, "build.json", map[string]any{"tasks": []any{map[string]any{"id": "T03", "status": "done"}}, "deviations": []any{
		map[string]any{"type": "lane-set-aside", "lane": "L2", "kept_as": "refs/x", "because": []any{map[string]any{"why": "same-file", "other": "L1", "file": "app/util.py"}}},
		map[string]any{"type": "test-command-changed", "by": "build station", "detail": "From make test to make check."}},
		"lanes": map[string]any{"state": "joined", "join": map[string]any{"tip": "abc123", "suite": map[string]any{"passed": true}},
			"lanes": []any{map[string]any{"lane": "L1", "tasks": []string{"T01"}}, map[string]any{"lane": "L2", "tasks": []string{"T03"}}}}})
	l := f.explain(ticket).Lanes
	if l.Summary != "The build ran in 2 lanes, joined at commit abc123; 1 lane set aside; the whole suite passed on the joined result." ||
		l.SetAside[0].Text != "Lane L2 was set aside at the join: it and lane L1 both changed app/util.py. Its commits were not landed; they are kept under refs/x; its tasks (T03) are built again on the ticket's branch, one at a time: 1 of 1 done." ||
		l.Recorded[0].Text != "The build station recorded test-command-changed: From make test to make check." {
		t.Errorf("%+v", l)
	}
	f.write(ticket, "build.json", map[string]any{"tasks": []any{}})
	if r := f.explain(ticket); r.Lanes != nil {
		t.Error("nothing is said for a build without lanes")
	}
}
