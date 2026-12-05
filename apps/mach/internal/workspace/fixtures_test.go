package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/store"
	"mach/internal/testkit"
)

// The working copies MACH 0.38.1 left (testkit/fixtures), read and carried on.

// fixtureTicket is LOCAL-001 as its 0.38.1 cell.json describes it.
func fixtureTicket(t *testing.T, p *testkit.Project) Ticket {
	t.Helper()
	var cell struct {
		Isolation string     `json:"isolation"`
		Checkout  string     `json:"checkout"`
		Branch    string     `json:"branch"`
		Stage     string     `json:"stage"`
		Rest      store.Rest `json:"-"`
	}
	if err := store.Read(store.In(p.Dir).Ticket("LOCAL-001", "cell.json"), &cell); err != nil {
		t.Fatal(err)
	}
	return Ticket{ID: "LOCAL-001", Branch: cell.Branch, Checkout: CheckoutOf(cell.Isolation, cell.Checkout), Merged: cell.Stage == "merged"}
}

func listed(t *testing.T, p *testkit.Project) map[string]Checkout {
	t.Helper()
	found := map[string]Checkout{}
	for _, c := range List(ctx, p.Dir) {
		rel, err := filepath.Rel(p.Dir, c.Path)
		if err != nil {
			t.Fatal(err)
		}
		found[filepath.ToSlash(rel)] = c
	}
	return found
}

func TestFixtureBuildingCheckoutIsA0381SparseWorktree(t *testing.T) {
	t.Parallel()
	p := testkit.Fixture(t, "building")
	found := listed(t, p)
	repo := found[".factory/worktrees/LOCAL-001/repo"]
	if len(found) != 2 || found["."].Checkout != Main || repo.Checkout != Worktree || repo.Branch != "feature/LOCAL-001" {
		t.Fatalf("listed %+v", found)
	}
	work := repoOf(p, "LOCAL-001")
	if !IsSparse(ctx, work) {
		t.Error("the 0.38.1 working copy is sparse")
	}
	if got := strings.Fields(p.GitIn(work, "sparse-checkout", "list")); strings.Join(got, " ") != strings.Join(Patterns, " ") {
		t.Errorf("patterns %v, want %v", got, Patterns)
	}
	holdsNone(t, work)
	if ticket := fixtureTicket(t, p); ticket.Checkout != Worktree || ticket.Branch != "feature/LOCAL-001" {
		t.Errorf("%+v", ticket)
	}
}

func TestFixtureLanesOpenListsTheTicketsCopyAndBothLanes(t *testing.T) {
	t.Parallel()
	p := testkit.Fixture(t, "lanes-open")
	found := listed(t, p)
	want := map[string]string{
		".factory/worktrees/LOCAL-001/repo":          "feature/LOCAL-001",
		".factory/worktrees/LOCAL-001/lanes/L1/repo": "mach-lane/LOCAL-001/L1",
		".factory/worktrees/LOCAL-001/lanes/L2/repo": "mach-lane/LOCAL-001/L2",
	}
	if len(found) != len(want)+1 || found["."].Checkout != Main {
		t.Fatalf("listed %+v", found)
	}
	for path, branch := range want {
		if c := found[path]; c.Checkout != Worktree || c.Branch != branch || !IsSparse(ctx, p.Path(path)) {
			t.Errorf("%s: %+v", path, c)
		}
		holdsNone(t, p.Path(path))
	}
}

func TestFixtureRestoreAndAroundLeaveAnExistingCopyAlone(t *testing.T) {
	t.Parallel()
	p := testkit.Fixture(t, "building")
	ticket := fixtureTicket(t, p)
	work := repoOf(p, "LOCAL-001")
	head := p.GitIn(work, "rev-parse", "HEAD")
	if r, err := Restore(ctx, p.Dir, ticket, now); r != nil || err != nil {
		t.Fatalf("nothing to do while the copy is there: %+v %v", r, err)
	}
	ran := false
	if err := Around(ctx, p.Dir, ticket, true, now, nil, func() error { ran = true; return nil }); err != nil || !ran {
		t.Fatalf("around a worktree the step just runs: %v", err)
	}
	if p.GitIn(work, "rev-parse", "HEAD") != head {
		t.Error("the copy was changed")
	}
}

func TestFixtureRestoreMakesTheCopyAgainOnTheSameBranch(t *testing.T) {
	t.Parallel()
	p := testkit.Fixture(t, "building")
	ticket := fixtureTicket(t, p)
	work := repoOf(p, "LOCAL-001")
	head := p.GitIn(work, "rev-parse", "HEAD")
	if err := os.RemoveAll(work); err != nil {
		t.Fatal(err)
	}
	r, err := Restore(ctx, p.Dir, ticket, now)
	if err != nil || r == nil || r.Checkout != Worktree {
		t.Fatalf("%+v %v", r, err)
	}
	if p.GitIn(work, "rev-parse", "HEAD") != head || p.GitIn(work, "symbolic-ref", "--short", "HEAD") != "feature/LOCAL-001" {
		t.Error("made again on the branch at its last commit")
	}
	if !IsSparse(ctx, work) {
		t.Error("made again the sparse way")
	}
	holdsNone(t, work)
	clean(t, work)
}

func TestFixtureMergedCopyIsRemovedCleanly(t *testing.T) {
	t.Parallel()
	p := testkit.Fixture(t, "merged")
	ticket := fixtureTicket(t, p)
	if !ticket.Merged {
		t.Fatal("the fixture's ticket is merged")
	}
	if r, err := Restore(ctx, p.Dir, ticket, now); r != nil || err != nil {
		t.Errorf("a merged ticket is never given a copy again: %+v %v", r, err)
	}
	work := repoOf(p, "LOCAL-001")
	if err := Remove(ctx, p.Dir, work); err != nil {
		t.Fatal(err)
	}
	if present(work) || len(List(ctx, p.Dir)) != 1 || strings.Contains(p.Git("worktree", "list", "--porcelain"), "LOCAL-001") {
		t.Errorf("the copy is gone: %v", List(ctx, p.Dir))
	}
	if !p.Exists(".factory/worktrees/LOCAL-001/cell.json") {
		t.Error("the ticket's records stay")
	}
	if p.Git("branch", "--list", "feature/LOCAL-001") == "" {
		t.Error("removing the copy leaves the branch to cleanup")
	}
}
