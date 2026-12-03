package server

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"mach/observer/internal/feedtest"
)

// 0.37.0: a ticket a person parked. The ticket's own reply names who parked it, by the name MACH
// recorded, with their words as free text; the events keep codes only; "Needs you" keeps the parked
// tickets apart, under "parked", and their options (Unpark) may be decided from the Floor.

func parkedEvents(ticket string) []map[string]any {
	c := func(typ string, ms int64) *feedtest.Ev {
		return feedtest.New("cell-lifecycle", typ, ms).Ticket(ticket).ID("slice_id", "SLICE-031").Visit(ticket, "build#2", 2)
	}
	return []map[string]any{
		c("station.entered", 1000).Data(map[string]any{"station": "build", "stage": "building", "action": "build", "resumed": false, "unclosed_visit": nil, "head": nil, "counts": map[string]any{}}).Build(),
		c("ticket.parked", 2000).Data(map[string]any{"by_role": "person", "via": "floor", "stage": "building", "reason_given": true}).Build(),
	}
}

func TestAParkedTicketIsNamedWithItsWords(t *testing.T) {
	events := parkedEvents("T-31")
	h := start(t, config{events: events})
	cell := filepath.Join(h.root, ".factory/worktrees/T-31")
	writeJSONFile(t, filepath.Join(cell, "cell.json"), map[string]any{"ticket_id": "T-31", "stage": "building",
		"parked": map[string]any{"by": "Dana  Smith", "at": "2026-12-02T09:15:00+00:00", "why": "Waits for the identity service; token ghp_abcdefghijklmnopqrstuvwxyz0123456789",
			"via": "floor", "stage": "building", "needs": nil}, "parkings": []any{}})
	d, body := cellWith(t, h, "T-31")
	p, ok := d["parked"].(map[string]any)
	if !ok {
		t.Fatalf("no parked record: %s", body)
	}
	if p["by"] != "Dana Smith" || p["at"] != "2026-12-02T09:15:00+00:00" || p["via"] != "floor" || p["stage"] != "building" || p["needs"] != nil {
		t.Errorf("parked: %v", p)
	}
	why, _ := p["why"].(string)
	if !strings.HasPrefix(why, "Waits for the identity service") || strings.Contains(why, "ghp_") {
		t.Errorf("the words are kept and scrubbed: %q", why)
	}
	// The list of cells carries the codes from the event, never the name or the words.
	cells := h.get(t, "/api/v1/cells")
	raw, _ := json.Marshal(cells)
	if !strings.Contains(string(raw), `"parked":{"at":`) || strings.Contains(string(raw), "Dana") || strings.Contains(string(raw), "identity service") {
		t.Errorf("cells: %s", raw)
	}
	// The session declares where the name and the words are served.
	s := h.get(t, "/api/v1/session")
	raw, _ = json.Marshal(s["display_policy"])
	if !strings.Contains(string(raw), `"path":"parked.by"`) || !strings.Contains(string(raw), `"path":"parked.why"`) {
		t.Errorf("display policy: %s", raw)
	}
}

func TestATicketNotParkedHasNoParkedRecord(t *testing.T) {
	h := start(t, config{events: feedtest.Scenario()})
	d, _ := cellWith(t, h, "T-1")
	if _, ok := d["parked"]; ok && d["parked"] != nil {
		t.Fatalf("parked on a ticket nobody parked: %v", d["parked"])
	}
	// A record without its moment is not a parking (parking.of).
	writeJSONFile(t, filepath.Join(h.root, ".factory/worktrees/T-1/cell.json"), map[string]any{"ticket_id": "T-1", "parked": map[string]any{"by": "Dana", "why": "x"}})
	if d, _ = cellWith(t, h, "T-1"); d["parked"] != nil {
		t.Fatalf("parked from a record with no moment: %v", d["parked"])
	}
}

const needsWithParked = `{"reads_only": true, "nothing_waiting": true, "order": [], "tickets": [], "data_fields": [], "data_note": "Data.",
	"parked": [{"ticket_id": "T-31", "state": "parked", "decide_command": "/mach decide T-31",
		"situation": {"summary": "Parked by Dana Smith on 2026-12-02: waits for the identity service.", "stage": "building"},
		"show_first": [],
		"options": [{"key": "unpark", "label": "Unpark", "does": "The ticket goes back to where it stopped.", "do": true, "confirm": false, "needs": [], "needs_reason": false, "recommended": false},
			{"key": "abandon", "label": "Abandon the ticket", "does": "Deletes its work.", "do": true, "confirm": true, "needs": [], "needs_reason": true, "recommended": false}]}]}`

func TestNeedsKeepsParkedTicketsApartAndOffersUnpark(t *testing.T) {
	actor := &fakeActor{needs: needsWithParked}
	h := start(t, config{act: actor, events: feedtest.Scenario()})
	got := h.get(t, "/api/v1/needs")
	if got["nothing_waiting"] != true || len(got["tickets"].([]any)) != 0 {
		t.Fatalf("a parked ticket is not something waiting for a person: %v", got)
	}
	parked, _ := got["parked"].([]any)
	if len(parked) != 1 || parked[0].(map[string]any)["ticket_id"] != "T-31" || parked[0].(map[string]any)["state"] != "parked" {
		t.Fatalf("parked: %v", got["parked"])
	}
	if resp, _, body := h.write(t, "/api/v1/needs/T-31/unpark", `{}`, nil); resp.StatusCode != 200 {
		t.Fatalf("unpark: %d %s", resp.StatusCode, body)
	}
	// Park takes the person's reason, passed on as --reason, with --via=floor.
	if resp, _, body := h.write(t, "/api/v1/needs/T-1/park", `{"reason": "Not before the release."}`, nil); resp.StatusCode != 200 {
		t.Fatalf("park: %d %s", resp.StatusCode, body)
	}
	d := actor.decisions[len(actor.decisions)-1]
	argv := strings.Join(d.Argv(""), " ")
	if argv != "decide do T-1 park --reason=Not before the release. --via=floor --json" {
		t.Fatalf("argv: %s", argv)
	}
	// An observer from before 0.37.0 read a list without "parked": an empty list, never an absent key.
	actor.needs = needsReply
	h.log.Append(feedtest.Scenario()[0])
	for i := 0; i < 100; i++ {
		if got = h.get(t, "/api/v1/needs"); len(got["tickets"].([]any)) == 1 {
			break
		}
	}
	if p, ok := got["parked"].([]any); !ok || len(p) != 0 {
		t.Fatalf("parked without MACH's key: %v", got["parked"])
	}
}
