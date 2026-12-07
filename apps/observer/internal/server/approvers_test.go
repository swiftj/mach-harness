package server

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/observer/internal/feedtest"
)

// The person who approved or sent back a change, by the name MACH recorded (the owner's decision of
// 2026-11-29), on GET /api/v1/cells/{ticket}: read from the ticket's decision files as review.py
// approve-human and send-back write them, or from a merged ticket's change record. The events keep
// the role only.

func approvalEvents(ticket string) []map[string]any {
	c := func(typ string, ms int64) *feedtest.Ev {
		return feedtest.New("cell-lifecycle", typ, ms).Ticket(ticket).ID("slice_id", "SLICE-009").Visit(ticket, "human-approval#1", 1)
	}
	return []map[string]any{
		c("station.entered", 1000).Data(map[string]any{"station": "human-approval", "stage": "awaiting-human", "action": "approve", "resumed": false, "unclosed_visit": nil, "head": "1111111", "counts": map[string]any{}}).Build(),
		c("human.approval_recorded", 2000).Data(map[string]any{"by_role": "person", "note_given": true, "decision": "APPROVED"}).Build(),
	}
}

func approversOf(t *testing.T, d map[string]any) []map[string]any {
	t.Helper()
	raw, ok := d["approvers"].([]any)
	if !ok {
		t.Fatalf("no approvers in %v", d)
	}
	out := make([]map[string]any, len(raw))
	for i, a := range raw {
		out[i] = a.(map[string]any)
	}
	return out
}

func TestTheApproverIsNamedFromTheDecisionFiles(t *testing.T) {
	h := start(t, config{events: feedtest.Scenario()})
	_, before := cellWith(t, h, "T-1")
	cell := filepath.Join(h.root, ".factory/worktrees/T-1")
	// Round 1: sent back by one person, with their reason; round 2 approved by another, with a note
	// that names the first (scrubbed: a name the records hold is never in free text).
	writeJSONFile(t, filepath.Join(cell, "review/round-1/decision.json"), map[string]any{"round": 1, "outcome": "REJECTED", "human_approval": nil,
		"human_send_back": map[string]any{"by": "Grace  Hopper", "reason": "The totals must round half up, as finance asked.", "recorded_at": "2026-11-28T11:16:00+00:00", "recorded_by": "terminal"}})
	writeJSONFile(t, filepath.Join(cell, "review/round-2/decision.json"), map[string]any{"round": 2, "outcome": "APPROVED",
		"human_approval": map[string]any{"by": "Ada Lovelace", "note": "Checked with Grace Hopper.", "recorded_at": "2026-11-29T07:29:00+00:00", "recorded_by": "factory floor"}})
	// A repeat of round 2 after a voided approval, approved with no note.
	writeJSONFile(t, filepath.Join(cell, "review/round-2.1/decision.json"), map[string]any{"round": 2, "outcome": "APPROVED",
		"human_approval": map[string]any{"by": "Ada Lovelace", "note": nil, "recorded_at": "2026-11-29T08:00:00+00:00"}})
	// Not a round folder: never read.
	writeJSONFile(t, filepath.Join(cell, "review/round-x/decision.json"), map[string]any{"human_approval": map[string]any{"by": "Nobody Here"}})
	d, _ := cellWith(t, h, "T-1")
	got := approversOf(t, d)
	if len(got) != 3 {
		t.Fatalf("three answers, oldest first: %v", got)
	}
	if got[0]["decision"] != "sent-back" || got[0]["by"] != "Grace Hopper" || got[0]["round"] != float64(1) || got[0]["note"] != "The totals must round half up, as finance asked." || got[0]["at"] != "2026-11-28T11:16:00+00:00" || got[0]["source"] != "cell" {
		t.Errorf("the send-back: %v", got[0])
	}
	if got[1]["decision"] != "approved" || got[1]["by"] != "Ada Lovelace" || got[1]["round"] != float64(2) || got[1]["repeat"] != float64(0) {
		t.Errorf("the approval: %v", got[1])
	}
	if n, _ := got[1]["note"].(string); strings.Contains(n, "Grace Hopper") || !strings.Contains(n, "Checked with") {
		t.Errorf("the note keeps its words and loses the name: %q", n)
	}
	if got[2]["repeat"] != float64(1) || got[2]["note"] != nil {
		t.Errorf("the repeat: %v", got[2])
	}
	// The events and every other part of the reply are as before.
	var a, b map[string]any
	json.Unmarshal(before, &a)
	_, after := cellWith(t, h, "T-1")
	json.Unmarshal(after, &b)
	delete(b["data"].(map[string]any), "approvers")
	delete(a["data"].(map[string]any), "cursor")
	delete(b["data"].(map[string]any), "cursor")
	ja, _ := json.Marshal(a["data"])
	jb, _ := json.Marshal(b["data"])
	if !bytes.Equal(ja, jb) {
		t.Errorf("the rest of the reply changed:\n%s\n%s", ja, jb)
	}
}

func TestATicketWithNoDecisionHasNoApprovers(t *testing.T) {
	h := start(t, config{events: feedtest.Scenario()})
	d, _ := cellWith(t, h, "T-1")
	if _, ok := d["approvers"]; ok {
		t.Fatal("approvers on a ticket no person decided")
	}
	// A decision file with neither answer: nothing to say.
	writeJSONFile(t, filepath.Join(h.root, ".factory/worktrees/T-1/review/round-1/decision.json"), map[string]any{"round": 1, "outcome": "APPROVED", "human_approval": nil})
	if d, _ = cellWith(t, h, "T-1"); d["approvers"] != nil {
		t.Fatalf("approvers from a decision with no person: %v", d["approvers"])
	}
}

func TestAMergedTicketIsNamedFromItsChangeRecord(t *testing.T) {
	h := start(t, config{events: approvalEvents("T-9")})
	record := strings.Join([]string{"# T-9", "", "## For MACH", "", "Facts.", "", "<!-- mach:change-record version=2 -->", "```json",
		`{"ticket_id": "T-9", "review": {"round": 3, "human_approval": {"by": "Ada Lovelace", "recorded_at": "2026-11-29T07:29:00+00:00"}}}`, "```", ""}, "\n")
	os.MkdirAll(filepath.Join(h.root, "docs/changes"), 0o755)
	writeFile(t, filepath.Join(h.root, "docs/changes/T-9.md"), []byte(record))
	d, _ := cellWith(t, h, "T-9")
	got := approversOf(t, d)
	if len(got) != 1 || got[0]["by"] != "Ada Lovelace" || got[0]["round"] != float64(3) || got[0]["source"] != "change-record" || got[0]["note"] != nil {
		t.Fatalf("from the change record: %v", got)
	}
	// Another ticket's record is not this ticket's.
	writeFile(t, filepath.Join(h.root, "docs/changes/T-9.md"), []byte(strings.Replace(record, `"ticket_id": "T-9"`, `"ticket_id": "T-8"`, 1)))
	if d, _ = cellWith(t, h, "T-9"); d["approvers"] != nil {
		t.Fatalf("a record for another ticket: %v", d["approvers"])
	}
}

func TestTheSessionSaysWhereANameIsServed(t *testing.T) {
	h := start(t, config{events: feedtest.Scenario()})
	_, env, _ := h.do(t, "GET", "/api/v1/session", nil)
	data, _ := json.Marshal(env.Data)
	var s struct {
		DisplayPolicy struct {
			People   string           `json:"people"`
			Named    []map[string]any `json:"named"`
			FreeText struct {
				Catalog []map[string]any `json:"catalog_fields"`
			} `json:"free_text"`
		} `json:"display_policy"`
	}
	json.Unmarshal(data, &s)
	if s.DisplayPolicy.People != "role" || len(s.DisplayPolicy.Named) != 4 || s.DisplayPolicy.Named[0]["path"] != "approvers[].by" || s.DisplayPolicy.Named[1]["path"] != "parked.by" || s.DisplayPolicy.Named[2]["path"] != "risk_by_person[].by" ||
		s.DisplayPolicy.Named[3]["path"] != "items[].by" {
		t.Fatalf("display_policy: %s", data)
	}
	found := false
	for _, f := range s.DisplayPolicy.FreeText.Catalog {
		found = found || (f["route"] == "/api/v1/cells/{ticket}" && f["path"] == "approvers[].note")
	}
	if !found {
		t.Fatal("the approver's note is not declared as free text")
	}
}
