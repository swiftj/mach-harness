package intake

import (
	"strings"
	"testing"

	"mach/internal/store"
	"mach/internal/testkit"
)

// Ready folders carry no shared record of an epic: each product manager's EPIC-001 is what their own computer numbered
// first. Intake takes in the first slice and refuses the folder whose EPIC-001 has another title, saying so, so the
// Factory never treats two epics as one. From 0.38.1's tests/test_team_ids.py FolderEpicTest.
func TestOneEpicIDWithTwoTitlesInReadyFoldersIsRefused(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	readyFolder(t, p, "SLICE-001", []string{})
	readyFolder(t, p, "SLICE-002", []string{})
	var record map[string]any
	if err := store.Read(p.Path("product/ready/SLICE-002/slice.json"), &record); err != nil {
		t.Fatal(err)
	}
	record["epic"] = map[string]string{"epic_id": "EPIC-001", "title": "Billing"} // the other computer's EPIC-001
	p.Record("product/ready/SLICE-002/slice.json", record)
	p.Commit("Ready two slices from two computers")
	p.Root = tree(standIns())
	var rep Report
	p.Mach("product", "intake").OK().Into(&rep)
	led := open(t, p, standIns()).Read()
	if len(led.Slices) != 1 || led.Slices["SLICE-001"] == nil {
		t.Fatalf("taken in: %v", led.Slices)
	}
	var reason string
	for _, n := range rep.NotAccepted {
		if n.SliceID != nil && *n.SliceID == "SLICE-002" {
			reason = n.Reason
		}
	}
	if !strings.Contains(reason, `its epic is EPIC-001 "Billing", but SLICE-001's epic EPIC-001 is "Team membership"`) {
		t.Fatalf("not accepted: %+v", rep.NotAccepted)
	}
}
