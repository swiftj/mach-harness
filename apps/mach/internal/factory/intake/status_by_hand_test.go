package intake

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/store"
	"mach/internal/testkit"
)

// For work a person drove in the conversation, the slices' issues are brought level when a slice's ticket reaches
// merged, blocked or gone; each such stage is looked at once (status_synced), and an ordinary step reads the ledger and
// the tickets' cell.json and nothing else: no plan, no call to GitHub. From 0.38.1's tests/test_status_by_hand.py ByHandTest.
// Whether a step or status calls this (a person's yes, a supervised execution's no) is the belt's:
// internal/factory/belt TestThePersonsNextAndStatusTellTheSlicesIssues. The write that closes a shipped slice's issue is
// the ticket station's slice-status (internal/issues TestSliceStatusShippedClosesAndCommentsCanBeOff).
func TestTheSlicesIssuesAreToldOncePerStageForWorkAPersonDrove(t *testing.T) {
	p := testkit.Fixture(t, "factory-enabled")
	calls := filepath.Join(t.TempDir(), "gh-calls")
	p.Program("gh", `echo "$*" >> '`+calls+`'; exit 1`)
	l := open(t, p, standIns())
	ghCalls := func() int {
		data, _ := os.ReadFile(calls)
		return strings.Count(string(data), "\n")
	}

	// Every slice's ticket is still being worked on: nothing is due, nothing is read beyond the records.
	if due := l.StatusDue(l.Read()); len(due) != 0 {
		t.Fatalf("due while building: %v", due)
	}
	if synced, _, err := l.SyncStatus(); synced || err != nil || ghCalls() != 0 {
		t.Fatalf("an ordinary step: synced %v, err %v, %d gh calls", synced, err, ghCalls())
	}

	// Ticket 2 says merged, though the main branch does not hold it: looked at once, then not again until its stage changes.
	setStage(t, p, "2", "merged")
	if due := l.StatusDue(l.Read()); due["2"] != "merged" {
		t.Fatalf("due: %v", due)
	}
	if synced, _, err := l.SyncStatus(); !synced || err != nil {
		t.Fatalf("merged: synced %v, err %v", synced, err)
	}
	if got := l.Read().StatusSynced; got["2"] != "merged" || len(got) != 1 {
		t.Fatalf("status_synced: %v", got)
	}
	if synced, _, _ := l.SyncStatus(); synced {
		t.Fatal("looked at again with its stage unchanged")
	}

	// Its ticket cleaned up before anything looked: gone is a stage of its own, looked at once.
	if err := os.RemoveAll(p.Path(".factory", "worktrees", "3")); err != nil {
		t.Fatal(err)
	}
	if due := l.StatusDue(l.Read()); due["3"] != "gone" || due["2"] != "" {
		t.Fatalf("after cleanup: %v", due)
	}
	if synced, _, _ := l.SyncStatus(); !synced || l.Read().StatusSynced["3"] != "gone" {
		t.Fatalf("after cleanup: %v", l.Read().StatusSynced)
	}
	if synced, _, _ := l.SyncStatus(); synced {
		t.Fatal("a cleaned-up ticket looked at twice")
	}

	// Ticket 4 merged into the main branch by hand: its issue is told it shipped, once.
	landed := strings.TrimSpace(p.Git("rev-parse", "feature/4"))
	p.Git("merge", "-q", "--no-ff", "-m", "Merge feature/4", "feature/4")
	merge := strings.TrimSpace(p.Git("rev-parse", "HEAD"))
	setStage(t, p, "4", "merged", map[string]any{"commit": merge, "landed_commit": landed, "method": "local"})
	shippedWrites := func() []*StatusWrite {
		var found []*StatusWrite
		for _, w := range l.Read().Status {
			if w.Moment == "shipped" {
				found = append(found, w)
			}
		}
		return found
	}
	if synced, _, _ := l.SyncStatus(); !synced {
		t.Fatal("a merged slice not told")
	}
	// The fixture has no GitHub remote: the write is queued once, tried, and given up (no retry can fix that).
	if found := shippedWrites(); len(found) != 1 || found[0].Issue != 4 {
		t.Fatalf("shipped writes: %+v", found)
	}
	l.SyncStatus()
	if found := shippedWrites(); len(found) != 1 {
		t.Fatalf("told twice: %+v", found)
	}

	// 0.38.1 as it is (intake.py status_due and sync_status): once the slice is recorded on the main branch, its ticket
	// is never due again, so status_synced never needs to hold it. A write still waiting is due under "" until it is
	// sent or given up, and each step that syncs tries it once more: it never stays waiting unnoticed.
	led := l.Read()
	if _, held := led.StatusSynced["4"]; held || led.Slices[sliceOfTicket(led, "4")].Integrated == nil {
		t.Fatalf("ticket 4 integrated and not in status_synced: %v", led.StatusSynced)
	}
	// Here GitHub is not set up, which no retry fixes: the write was given up at once. One that failed for a reason a
	// retry can fix (the network) waits instead; put it back to waiting, as such a failure leaves it.
	if w := shippedWrites()[0]; w.State != "gave_up" || l.StatusDue(led)[""] != "" {
		t.Fatalf("given up, nothing due: %+v %v", w, l.StatusDue(led))
	}
	if err := l.Locked("test", func() error {
		led := l.Read()
		for _, w := range led.Status {
			if w.Moment == "shipped" {
				w.State, w.GaveUpAt, w.Kind = "pending", "", ptr("network")
			}
		}
		return l.Save(led)
	}); err != nil {
		t.Fatal(err)
	}
	if due := l.StatusDue(l.Read()); len(due) != 1 || due[""] != "pending" {
		t.Fatalf("only the waiting write is due: %v", due)
	}
	before := shippedWrites()[0].Attempts
	if synced, _, _ := l.SyncStatus(); !synced {
		t.Fatal("the waiting write was not tried again")
	}
	if w := shippedWrites()[0]; w.Attempts != before+1 || w.State == "pending" && l.StatusDue(l.Read())[""] != "pending" {
		t.Fatalf("tried once more: %+v", w)
	}
	if _, held := l.Read().StatusSynced["4"]; held {
		t.Fatal("an integrated slice's ticket is not recorded as looked at")
	}
}

func sliceOfTicket(led *Ledger, ticket string) string {
	for id, e := range led.Slices {
		if e.TicketID != nil && *e.TicketID == ticket {
			return id
		}
	}
	return ""
}

func setStage(t *testing.T, p *testkit.Project, ticket, stage string, merged ...map[string]any) {
	t.Helper()
	path := p.Path(".factory", "worktrees", ticket, "cell.json")
	var cell map[string]any
	if err := store.Read(path, &cell); err != nil {
		t.Fatal(err)
	}
	cell["stage"] = stage
	for _, m := range merged {
		cell["merged"] = m
	}
	p.Record(".factory/worktrees/"+ticket+"/cell.json", cell)
}
