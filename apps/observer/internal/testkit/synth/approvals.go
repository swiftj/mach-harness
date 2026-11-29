package synth

import (
	"bytes"
	"encoding/json"
	"path/filepath"

	"mach/observer/internal/testkit"
)

// Approvals: a person's two answers at the approval gate, with the name MACH records for each
// (Options.Approvals), so the Factory Floor's approver can be seen:
//
//   - SYN-APPROVE1: High risk, verified, approved by the review panel, then approved by a person with
//     a note; review/round-1/decision.json holds human_approval {by, note, recorded_at} as review.py
//     approve-human writes it;
//   - SYN-SENDBACK1: approved by the panel in round 1 and sent back by a person with their reason
//     (human_send_back), built and verified again in round 2, and waiting for that person's
//     approval when the history ends;
//   - SYN-APPROVE2: sent back by one person in round 1, built, verified and approved by the panel
//     again in round 2, then waiting for a person overnight (about 22 hours) and approved by another
//     person with no note: a gate reached again in a later round, decided the day after it was reached;
//   - SYN-SENDBACK2: approved by the panel and just sent back by a person with their reason when the
//     history ends, before the build station starts again;
//   - SYN-APPROVE3: approved by a person whose name MACH did not record (the decision file's
//     human_approval has no "by"), so the Factory Floor's "a person" can be seen.
//
// Every judged round's folder holds findings.md, and review/decision.json is the last round's
// decision, as review.py's tally writes them: a person is offered approval only after reading the
// panel's findings (run.py decide), so the round waiting for a person offers it.
//
// The name is invented ("Sam Rivera"); the lifecycle events carry the role only, as MACH writes
// them. Off by default; not with Analytics.

const (
	approvedTicket = "SYN-APPROVE1"
	sendBackTicket = "SYN-SENDBACK1"
	lateTicket     = "SYN-APPROVE2"
	justBackTicket = "SYN-SENDBACK2"
	nameless       = "SYN-APPROVE3"
	// SynthApprover is the invented name of the person who decides at the approval gate.
	SynthApprover = "Sam Rivera"
	// SynthApprover2 is the invented name of a second person, who approves SYN-APPROVE2.
	SynthApprover2 = "Priya Natarajan"
)

func (w *world) approvalsOn() bool { return w.o.Approvals && w.an == nil }

// judged is one judging round: verified (all checks proven) and approved by the panel, waiting for a person.
func judged(from float64, round, visit int) []m15Rec {
	step := 0.0006
	at := func(i int) float64 { return from + float64(i)*step }
	seats := []string{"architecture", "security", "product"}
	recs := []m15Rec{
		{at(0), "station.entered", "verify", visit, round, map[string]any{"stage": "built"}},
		verifyCheck(at(1), visit, round, "AC-01", "pass"),
		verifyCheck(at(2), visit, round, "AC-02", "pass"),
		{at(3), "gate.evaluated", "verify", visit, round, map[string]any{"gate": "verify.verdict", "outcome": "pass", "reason_code": "PASS", "overridden_by_reason": false}},
		{at(4), "station.exited", "verify", visit, round, map[string]any{"outcome": "PASS", "stage": "verified"}},
		{at(5), "station.entered", "review", visit, round, map[string]any{"stage": "verified", "round": round}},
		{at(6), "review.round_started", "review", visit, round, map[string]any{"round": round, "max_rounds": 3, "risk": "High", "tuning": false, "seats": seats,
			"models": map[string]any{"architecture": "claude-opus-5-5", "security": "claude-opus-5-5", "product": "claude-sonnet-5-5"}, "approvals_needed": 3, "human_approval_required": true, "delta": round > 1}},
	}
	votes := map[string]any{}
	for i, seat := range seats {
		votes[seat] = "APPROVE"
		recs = append(recs, m15Rec{at(7 + i), "review.verdict_submitted", "review", visit, round, map[string]any{"round": round, "seat": seat, "vote": "APPROVE", "blockers": 0, "notes": 1, "rules": []any{}}})
	}
	recs = append(recs,
		m15Rec{at(10), "review.decided", "review", visit, round, map[string]any{"round": round, "decision": "AWAITING_HUMAN", "approvals": 3, "needed": 3, "votes": votes,
			"blockers": 0, "security_veto": false, "human_approval_required": true}},
		m15Rec{at(11), "station.exited", "review", visit, round, map[string]any{"outcome": "AWAITING_HUMAN", "stage": "awaiting-human"}},
		m15Rec{at(12), "station.entered", "human-approval", visit, round, map[string]any{"stage": "awaiting-human"}},
	)
	return recs
}

// decisionFile is a round's decision.json as review.py writes it, with a person's answer when given.
func decisionFile(round int, outcome string, approval, sendBack map[string]any) []byte {
	d := map[string]any{"round": round, "outcome": outcome, "risk": "High", "approvals": 3, "approvals_needed": 3, "human_approval_required": true,
		"human_approval_reasons": []any{"the change is High risk"}, "human_approval": approval}
	if sendBack != nil {
		d["human_send_back"] = sendBack
		d["rejected_by"] = "a person"
	}
	b, _ := json.MarshalIndent(d, "", "  ")
	return append(b, '\n')
}

// findingsFile is a round's findings.md as review.py's tally writes it: the panel's findings for a person to read.
func findingsFile(round int, outcome string) []byte {
	return []byte("# Review findings, round " + itoa(round) + " (synthetic)\n\nOutcome: " + outcome + ". 3 of 3 seats approved; no blocking finding.\n")
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// withFindings adds each judged round's findings.md and the top review/decision.json (the last round's), as the tally writes them.
func withFindings(files map[string][]byte, outcomes map[int]string) map[string][]byte {
	last := 0
	for round, outcome := range outcomes {
		files["review/round-"+itoa(round)+"/findings.md"] = findingsFile(round, outcome)
		if round > last {
			last = round
		}
	}
	if d, ok := files["review/round-"+itoa(last)+"/decision.json"]; ok {
		files["review/decision.json"] = d
	}
	return files
}

// voteFile is a seat's votes/<seat>.json as review.py writes it.
func voteFile(vote string, findings []map[string]any) []byte {
	if findings == nil {
		findings = []map[string]any{}
	}
	b, _ := json.MarshalIndent(map[string]any{"vote": vote, "findings": findings}, "", "  ")
	return append(b, '\n')
}

// writeApprovals writes the three cells (live folders).
func (g *gen) writeApprovals() error {
	w := g.w
	if !w.approvalsOn() {
		return nil
	}
	// Each judging round starts after the build before it ends (builtOnce spans 0.0105): times only go forward.
	approved := append(builtOnce(0.95, "High"), judged(0.961, 1, 1)...)
	approved = append(approved,
		m15Rec{0.9725, "human.approval_recorded", "human-approval", 1, 1, map[string]any{"round": 1, "decision": "APPROVED", "note_given": true}},
		m15Rec{0.9726, "station.exited", "human-approval", 1, 1, map[string]any{"outcome": "approved", "stage": "approved"}},
	)
	back := append(builtOnce(0.925, "High"), judged(0.936, 1, 1)...)
	back = append(back,
		m15Rec{0.948, "human.approval_recorded", "human-approval", 1, 1, map[string]any{"round": 1, "decision": "SENT_BACK", "note_given": true}},
		m15Rec{0.9481, "station.exited", "human-approval", 1, 1, map[string]any{"outcome": "sent-back", "stage": "built"}},
		m15Rec{0.952, "station.entered", "build", 2, 2, map[string]any{"stage": "building", "revision": 1, "findings_copied": true}},
		m15Rec{0.96, "station.exited", "build", 2, 2, map[string]any{"outcome": "built", "stage": "built"}},
	)
	back = append(back, judged(0.982, 2, 2)...)
	late := append(builtOnce(0.2, "High"), judged(0.211, 1, 1)...)
	late = append(late,
		m15Rec{0.22, "human.approval_recorded", "human-approval", 1, 1, map[string]any{"round": 1, "decision": "SENT_BACK", "note_given": true}},
		m15Rec{0.2201, "station.exited", "human-approval", 1, 1, map[string]any{"outcome": "sent-back", "stage": "built"}},
		m15Rec{0.223, "station.entered", "build", 2, 2, map[string]any{"stage": "building", "revision": 1, "findings_copied": true}},
		m15Rec{0.23, "station.exited", "build", 2, 2, map[string]any{"outcome": "built", "stage": "built"}},
	)
	late = append(late, judged(0.232, 2, 2)...)
	late = append(late,
		m15Rec{0.968, "human.approval_recorded", "human-approval", 2, 2, map[string]any{"round": 2, "decision": "APPROVED", "note_given": false}},
		m15Rec{0.9681, "station.exited", "human-approval", 2, 2, map[string]any{"outcome": "approved", "stage": "approved"}},
	)
	approvedAt := isoS(w.ms(w.endT * 0.9725))
	sentAt := isoS(w.ms(w.endT * 0.948))
	lateSentAt := isoS(w.ms(w.endT * 0.22))
	lateApprovedAt := isoS(w.ms(w.endT * 0.968))
	justBack := append(builtOnce(0.97, "High"), judged(0.981, 1, 1)...)
	justBack = append(justBack,
		m15Rec{0.995, "human.approval_recorded", "human-approval", 1, 1, map[string]any{"round": 1, "decision": "SENT_BACK", "note_given": true}},
		m15Rec{0.9951, "station.exited", "human-approval", 1, 1, map[string]any{"outcome": "sent-back", "stage": "built"}},
	)
	justBackAt := isoS(w.ms(w.endT * 0.995))
	noName := append(builtOnce(0.9, "High"), judged(0.911, 1, 1)...)
	noName = append(noName,
		m15Rec{0.921, "human.approval_recorded", "human-approval", 1, 1, map[string]any{"round": 1, "decision": "APPROVED", "note_given": false}},
		m15Rec{0.9211, "station.exited", "human-approval", 1, 1, map[string]any{"outcome": "approved", "stage": "approved"}},
	)
	noNameAt := isoS(w.ms(w.endT * 0.921))
	cells := []struct {
		ticket, stage, slice string
		loop                 int
		recs                 []m15Rec
		decisions            map[string][]byte
	}{
		{approvedTicket, "approved", "SLICE-080", 0, approved, withFindings(map[string][]byte{
			"review/round-1/decision.json": decisionFile(1, "APPROVED", map[string]any{"by": SynthApprover, "note": "Checked the totals with finance.", "recorded_at": approvedAt, "recorded_by": "factory floor"}, nil),
		}, map[int]string{1: "AWAITING_HUMAN"})},
		{sendBackTicket, "awaiting-human", "SLICE-081", 1, back, withFindings(map[string][]byte{
			"review/round-1/decision.json": decisionFile(1, "REJECTED", nil, map[string]any{"by": SynthApprover, "reason": "The totals must round half up, as finance asked.", "recorded_at": sentAt, "recorded_by": "terminal"}),
			"review/round-2/decision.json": decisionFile(2, "AWAITING_HUMAN", nil, nil),
		}, map[int]string{1: "AWAITING_HUMAN", 2: "AWAITING_HUMAN"})},
		{nameless, "approved", "SLICE-084", 0, noName, withFindings(map[string][]byte{
			"review/round-1/decision.json": decisionFile(1, "APPROVED", map[string]any{"note": nil, "recorded_at": noNameAt, "recorded_by": "terminal"}, nil),
		}, map[int]string{1: "AWAITING_HUMAN"})},
		{lateTicket, "approved", "SLICE-082", 1, late, withFindings(map[string][]byte{
			"review/round-1/decision.json": decisionFile(1, "REJECTED", nil, map[string]any{"by": SynthApprover, "reason": "Refunds over the daily limit need a second check.", "recorded_at": lateSentAt, "recorded_by": "terminal"}),
			"review/round-2/decision.json": decisionFile(2, "APPROVED", map[string]any{"by": SynthApprover2, "note": nil, "recorded_at": lateApprovedAt, "recorded_by": "factory floor"}, nil),
			// Round 1's votes, as review.py keeps them: a blocker the panel outvoted and a note, so the
			// Factory Floor's findings and seats have something to show.
			"review/round-1/votes/architecture.json": voteFile("APPROVE", nil),
			"review/round-1/votes/security.json": voteFile("APPROVE", []map[string]any{{"severity": "blocker", "rule": "SEC-4", "file": "src/refunds/limit.ts",
				"title": "The daily refund limit is read from the request, so a caller can raise it."}}),
			"review/round-1/votes/product.json": voteFile("APPROVE", []map[string]any{{"severity": "note", "rule": nil, "file": "src/refunds/RefundForm.tsx",
				"title": "The currency symbol sits after the amount for euro refunds."}}),
		}, map[int]string{1: "AWAITING_HUMAN", 2: "AWAITING_HUMAN"})},
		{justBackTicket, "built", "SLICE-083", 1, justBack, withFindings(map[string][]byte{
			"review/round-1/decision.json": decisionFile(1, "REJECTED", nil, map[string]any{"by": SynthApprover2, "reason": "The refund email must name the original order.", "recorded_at": justBackAt, "recorded_by": "factory floor"}),
		}, map[int]string{1: "AWAITING_HUMAN"})},
	}
	for _, c := range cells {
		var log bytes.Buffer
		for i, r := range c.recs {
			log.Write(testkit.Record{Seq: i + 1, At: isoMS(w.ms(w.endT * r.f)), Ticket: c.ticket, Type: r.typ, Station: r.station, Visit: r.visit,
				Round: r.round, Data: r.data}.Line())
			g.cnt.add("cell-lifecycle", r.typ, 1)
		}
		info := map[string]any{"ticket_id": c.ticket, "stage": c.stage, "created_at": isoS(w.ms(w.endT * c.recs[0].f)), "round": c.loop + 1, "mode": "headless",
			"risk_tier": "High", "app_type": "web", "slice_id": c.slice, "branch": "feature/" + c.ticket, "title": "Refunds in the customer's currency",
			"product": map[string]any{"slice_id": c.slice, "epic_id": "EPIC-001", "source": "folder", "revision": 1}, "synthetic": true}
		cellJSON, _ := json.MarshalIndent(info, "", "  ")
		dir := g.path(".factory", "worktrees", c.ticket)
		if err := g.put(filepath.Join(dir, "cell.json"), append(cellJSON, '\n')); err != nil {
			return err
		}
		build, _ := json.MarshalIndent(map[string]any{"loop": c.loop, "tasks": []any{}}, "", "  ")
		if err := g.put(filepath.Join(dir, "build.json"), append(build, '\n')); err != nil {
			return err
		}
		for rel, b := range c.decisions {
			if err := g.put(filepath.Join(dir, filepath.FromSlash(rel)), b); err != nil {
				return err
			}
		}
		if err := g.put(filepath.Join(dir, "lifecycle.jsonl"), log.Bytes()); err != nil {
			return err
		}
	}
	w.feature["approved_ticket"] = approvedTicket
	w.feature["sent_back_ticket"] = sendBackTicket
	w.feature["approved_after_send_back_ticket"] = lateTicket
	w.feature["just_sent_back_ticket"] = justBackTicket
	w.feature["approved_with_no_name_ticket"] = nameless
	return nil
}
