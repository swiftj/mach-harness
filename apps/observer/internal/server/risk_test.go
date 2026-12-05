package server

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"mach/observer/internal/feedtest"
)

// 0.50.0: why a ticket is High risk. The ticket's own reply carries risk_reason and risk_by_person from its cell.json:
// the rule's reason and a person's why as free text, scrubbed; the person by the name MACH recorded; the file as a
// relative path or nothing. A ticket with neither record replies as before.

func TestWhyATicketIsHighRiskIsReadFromItsRecord(t *testing.T) {
	h := start(t, config{events: parkedEvents("T-32")})
	writeJSONFile(t, filepath.Join(h.root, ".factory/worktrees/T-32/cell.json"), map[string]any{"ticket_id": "T-32", "stage": "building", "risk": "High",
		"risk_reason": map[string]any{"tier": "High", "code": "database-schema", "reason": "It changes a database migration; token ghp_abcdefghijklmnopqrstuvwxyz0123456789",
			"set_by": "plan", "file": "db/migrations/0003_seats.sql", "at": "2026-12-02T09:15:00+00:00"},
		"risk_by_person": []any{
			map[string]any{"from": "High", "to": "Medium", "by": "Dana  Smith", "at": "2026-12-01T10:00:00+00:00", "why": "Only a label changes.", "via": "terminal",
				"lapsed": "the plan set High at 2026-12-02T09:15:00+00:00, above the High the person lowered"},
		}})
	d, body := cellWith(t, h, "T-32")
	rr, ok := d["risk_reason"].(map[string]any)
	if !ok {
		t.Fatalf("no risk_reason: %s", body)
	}
	if rr["tier"] != "High" || rr["code"] != "database-schema" || rr["set_by"] != "plan" || rr["file"] != "db/migrations/0003_seats.sql" || rr["at"] != "2026-12-02T09:15:00+00:00" {
		t.Errorf("risk_reason: %v", rr)
	}
	if why, _ := rr["reason"].(string); !strings.HasPrefix(why, "It changes a database migration") || strings.Contains(why, "ghp_") {
		t.Errorf("the reason is kept and scrubbed: %q", why)
	}
	people, _ := d["risk_by_person"].([]any)
	if len(people) != 1 {
		t.Fatalf("risk_by_person: %s", body)
	}
	p := people[0].(map[string]any)
	if p["by"] != "Dana Smith" || p["from"] != "High" || p["to"] != "Medium" || p["why"] != "Only a label changes." || p["via"] != "terminal" || p["lapsed"] != true {
		t.Errorf("risk_by_person[0]: %v", p)
	}
	// The list of cells carries neither the name nor the words.
	raw, _ := json.Marshal(h.get(t, "/api/v1/cells"))
	if strings.Contains(string(raw), "Dana") || strings.Contains(string(raw), "database migration") {
		t.Errorf("cells: %s", raw)
	}
	// The session declares where the name and the words are served.
	raw, _ = json.Marshal(h.get(t, "/api/v1/session")["display_policy"])
	for _, path := range []string{`"path":"risk_by_person[].by"`, `"path":"risk_reason.reason"`, `"path":"risk_by_person[].why"`} {
		if !strings.Contains(string(raw), path) {
			t.Errorf("display policy lacks %s: %s", path, raw)
		}
	}
}

func TestARiskRecordKeepsOnlyWhatItCanVouchFor(t *testing.T) {
	h := start(t, config{events: parkedEvents("T-33")})
	writeJSONFile(t, filepath.Join(h.root, ".factory/worktrees/T-33/cell.json"), map[string]any{"ticket_id": "T-33", "risk": "High",
		"risk_reason": map[string]any{"tier": "Very high", "code": "Not A Code!", "reason": "Grooming judged it High.", "set_by": "someone", "file": "../../etc/passwd", "at": "yesterday"}})
	d, body := cellWith(t, h, "T-33")
	rr, ok := d["risk_reason"].(map[string]any)
	if !ok {
		t.Fatalf("no risk_reason: %s", body)
	}
	for _, k := range []string{"tier", "code", "set_by", "file", "at"} {
		if rr[k] != nil {
			t.Errorf("%s served from a value it cannot vouch for: %v", k, rr[k])
		}
	}
	if rr["reason"] != "Grooming judged it High." {
		t.Errorf("reason: %v", rr["reason"])
	}
	if _, ok := d["risk_by_person"]; ok {
		t.Errorf("risk_by_person with none recorded: %v", d["risk_by_person"])
	}
}

func TestATicketWithNoRiskRecordRepliesAsBefore(t *testing.T) {
	h := start(t, config{events: feedtest.Scenario()})
	writeJSONFile(t, filepath.Join(h.root, ".factory/worktrees/T-1/cell.json"), map[string]any{"ticket_id": "T-1", "risk": "High"})
	d, _ := cellWith(t, h, "T-1")
	for _, k := range []string{"risk_reason", "risk_by_person"} {
		if _, ok := d[k]; ok {
			t.Errorf("%s on a ticket from before 0.50.0: %v", k, d[k])
		}
	}
}
