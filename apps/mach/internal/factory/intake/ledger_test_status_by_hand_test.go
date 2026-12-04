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
// the tickets' cell.json and nothing else: no plan, no call to GitHub. From tests/test_status_by_hand.py ByHandTest.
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
	// The fixture has no GitHub remote, so the write waits in the ledger for the next pull, as one that failed would.
	if found := shippedWrites(); len(found) != 1 || found[0].Issue != 4 {
		t.Fatalf("shipped writes: %+v", found)
	}
	l.SyncStatus()
	if found := shippedWrites(); len(found) != 1 {
		t.Fatalf("told twice: %+v", found)
	}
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
