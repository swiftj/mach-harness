package synth

import (
	"bytes"
	"encoding/json"
	"path/filepath"

	"mach/observer/internal/testkit"
)

// Verifying: two tickets at the live edge of the history, so the Factory Floor's "what is happening
// now" can be seen (Options.Verifying):
//
//   - SYN-VERIFY1: built in round 1, and the verify station is at work on it when the history ends,
//     four of its checks recorded so far and its verdict not reached;
//   - SYN-BACK1: verification failed in round 1 (AC-02), and the build station has just taken it up
//     again for its revision (round 2) when the history ends.
//
// Every record is one a station writes, in its own shape. Off by default, so every recorded history
// stays as it was.

const (
	verifyingTicket = "SYN-VERIFY1"
	backTicket      = "SYN-BACK1"
)

func (w *world) verifyingOn() bool { return w.o.Verifying && w.an == nil }

// builtOnce is a ticket groomed, planned and built in round 1, from `from` (a fraction of the history).
func builtOnce(from float64, risk string) []m15Rec {
	step := 0.0015
	at := func(i int) float64 { return from + float64(i)*step }
	return []m15Rec{
		{at(0), "station.entered", "groom", 1, 0, map[string]any{"stage": "interview"}},
		{at(1), "gate.evaluated", "groom", 1, 0, map[string]any{"gate": "groom.finalize", "outcome": "pass", "reason_code": nil, "overridden_by_reason": false}},
		{at(2), "station.exited", "groom", 1, 0, map[string]any{"outcome": "spec-ready", "stage": "spec-ready"}},
		{at(3), "station.entered", "plan", 1, 0, map[string]any{"stage": "spec-ready"}},
		{at(4), "gate.evaluated", "plan", 1, 0, map[string]any{"gate": "plan.check", "outcome": "pass", "reason_code": nil, "overridden_by_reason": false}},
		{at(5), "station.exited", "plan", 1, 0, map[string]any{"outcome": "planned", "stage": "planned", "app_type": "web", "risk": risk, "contracts": 1, "tasks": 2}},
		{at(6), "station.entered", "build", 1, 1, map[string]any{"stage": "building"}},
		{at(7), "station.exited", "build", 1, 1, map[string]any{"outcome": "built", "stage": "built"}},
	}
}

func verifyCheck(f float64, visit, round int, item, result string) m15Rec {
	return m15Rec{f, "verify.check_recorded", "verify", visit, round, map[string]any{"item": item, "kind": "scenario", "result": result, "evidence": []any{}}}
}

// writeVerifying writes the two cells (live folders).
func (g *gen) writeVerifying() error {
	w := g.w
	if !w.verifyingOn() {
		return nil
	}
	verifying := append(builtOnce(0.975, "Medium"), m15Rec{0.9935, "station.entered", "verify", 1, 1, map[string]any{"stage": "built"}})
	for i, item := range []string{"AC-01", "AC-02", "AC-03", "AC-04"} {
		verifying = append(verifying, verifyCheck(0.994+float64(i)*0.0008, 1, 1, item, "pass"))
	}
	back := append(builtOnce(0.97, "Medium"), m15Rec{0.986, "station.entered", "verify", 1, 1, map[string]any{"stage": "built"}})
	back = append(back,
		verifyCheck(0.987, 1, 1, "AC-01", "pass"),
		verifyCheck(0.9875, 1, 1, "AC-02", "fail"),
		m15Rec{0.988, "gate.evaluated", "verify", 1, 1, map[string]any{"gate": "verify.verdict", "outcome": "refuse", "reason_code": "FAIL_WITH_EVIDENCE", "overridden_by_reason": false}},
		m15Rec{0.9882, "station.exited", "verify", 1, 1, map[string]any{"outcome": "FAIL_WITH_EVIDENCE", "stage": "built"}},
		m15Rec{0.997, "station.entered", "build", 2, 2, map[string]any{"stage": "building", "revision": 1, "findings_copied": true}},
	)
	cells := []struct {
		ticket, stage, slice string
		loop                 int
		recs                 []m15Rec
	}{
		{verifyingTicket, "built", "SLICE-098", 0, verifying},
		{backTicket, "building", "SLICE-099", 1, back},
	}
	for _, c := range cells {
		var log bytes.Buffer
		for i, r := range c.recs {
			log.Write(testkit.Record{Seq: i + 1, At: isoMS(w.ms(w.endT * r.f)), Ticket: c.ticket, Type: r.typ, Station: r.station, Visit: r.visit,
				Round: r.round, Data: r.data}.Line())
			g.cnt.add("cell-lifecycle", r.typ, 1)
		}
		info := map[string]any{"ticket_id": c.ticket, "stage": c.stage, "created_at": isoS(w.ms(w.endT * c.recs[0].f)), "round": c.loop + 1, "mode": "headless",
			"risk_tier": "Medium", "app_type": "web", "slice_id": c.slice, "branch": "feature/" + c.ticket, "title": "Invoices in the customer's currency",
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
		if err := g.put(filepath.Join(dir, "lifecycle.jsonl"), log.Bytes()); err != nil {
			return err
		}
	}
	w.feature["verifying_ticket"] = verifyingTicket
	w.feature["back_to_build_ticket"] = backTicket
	return nil
}
