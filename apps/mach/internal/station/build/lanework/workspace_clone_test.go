package lanework

import (
	"context"
	"os"
	"strings"
	"testing"

	"mach/internal/station/build/landing"
	"mach/internal/testkit"
	"mach/internal/workspace"
)

// 0.38.1's tests/test_workspace_clone.py::CloneResumeTest: test_build_lanes.py ResumeTest on a ticket whose checkout is a plain
// clone, under a sandbox that refuses Git the project's .git/worktrees. A clone's lane branches and lanes' working copies
// are the clone's own, so what the original test does by hand with the project's Git is done here with the clone's.

// cloneFixture is the lanes-open fixture with the ticket's checkout made a clone: the ticket's branch checked out in the
// clone at the same commit, each lane's branch and sparse working copy in the clone's own Git at the lane's tip, the
// record told, and the project's .git/worktrees then made read-only, so nothing can be made there.
func cloneFixture(t *testing.T) *testkit.Project {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("as root, a read-only folder refuses nothing")
	}
	p := fixture(t)
	ctx := context.Background()
	branch := "feature/" + ticket
	tips := map[string]string{}
	for _, lane := range []string{"L1", "L2"} {
		tips[lane] = p.Git("rev-parse", "mach-lane/"+ticket+"/"+lane)
		p.Git("worktree", "remove", "--force", laneWork(p, lane))
	}
	p.Git("worktree", "remove", "--force", work(p))
	p.Git("worktree", "prune")
	if err := workspace.CreateClone(ctx, p.Dir, work(p), branch, ""); err != nil {
		t.Fatal(err)
	}
	for _, lane := range []string{"L1", "L2"} {
		name := "mach-lane/" + ticket + "/" + lane
		p.GitIn(work(p), "branch", name, tips[lane]) // a local clone holds every object of the project
		if err := workspace.Create(ctx, work(p), laneWork(p, lane), name, ""); err != nil {
			t.Fatal(err)
		}
		p.Git("update-ref", "-d", "refs/heads/"+name) // the project holds no lane branch of a clone
	}
	cell := p.Read(".factory/worktrees/" + ticket + "/cell.json")
	cell = strings.Replace(cell, `"checkout": "worktree"`, `"checkout": "clone"`, 1)
	put(t, p.Path(".factory", "worktrees", ticket), map[string]string{"cell.json": cell})
	folder := p.Path(".git", "worktrees")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(folder, 0o555)
	t.Cleanup(func() {
		_ = os.Chmod(folder, 0o755)
		if entries, _ := os.ReadDir(folder); len(entries) != 0 {
			t.Errorf("something was made in the project's .git/worktrees: %v", entries)
		}
		if !strings.Contains(p.Read(".factory/worktrees/"+ticket+"/cell.json"), `"checkout": "clone"`) {
			t.Error("the ticket stays a clone")
		}
	})
	if !workspace.IsClone(work(p)) || open(t, p).GitHome() != work(p) {
		t.Fatal("the ticket's checkout is a clone, and its Git is the clone's")
	}
	return p
}

// laneWorktrees is the lanes' working copies the clone's Git knows of.
func laneWorktrees(p *testkit.Project) []string {
	var found []string
	for _, line := range strings.Split(p.GitIn(work(p), "worktree", "list", "--porcelain"), "\n") {
		if strings.HasPrefix(line, "worktree ") && strings.Contains(line, "/lanes/") {
			found = append(found, line)
		}
	}
	return found
}

func TestOnACloneAMissingLaneWorkingCopyIsMadeAgainOnItsCommittedWork(t *testing.T) {
	t.Parallel()
	p := cloneFixture(t)
	p.GitIn(work(p), "worktree", "remove", "--force", laneWork(p, "L2"))
	_, err := OpenLane(open(t, p), "L2", holder, "next", hooks)
	contains(t, refused(t, err, "lane-not-open"), "has no working copy")
	openLanes(t, p, open(t, p), LanesOpenFlags{Holder: holder})
	if !p.Exists(".factory/worktrees/" + ticket + "/lanes/L2/repo/tests/test_release.py") {
		t.Error("made again on its committed work")
	}
	a, err := LaneNext(open(t, p), "L2", holder, hooks)
	if err != nil || a.Task != "T04" {
		t.Errorf("next: %+v %v", a, err)
	}
}

func TestOnACloneALostLaneBranchIsPutBackAndTheJoinLandsEverything(t *testing.T) {
	t.Parallel()
	p := cloneFixture(t)
	p.GitIn(work(p), "worktree", "remove", "--force", laneWork(p, "L2"))
	p.GitIn(work(p), "branch", "-D", "mach-lane/"+ticket+"/L2")
	openLanes(t, p, open(t, p), LanesOpenFlags{Holder: holder})
	if !p.Exists(".factory/worktrees/" + ticket + "/lanes/L2/repo/tests/test_release.py") {
		t.Error("no committed work is lost")
	}
	build(t, p, "L2", "T04", map[string]string{"app/release.py": release})
	a, err := Join(open(t, p), hooks)
	if err != nil || a.Landed != 4 {
		t.Fatalf("join: %+v %v", a, err)
	}
	for _, dir := range []string{p.Dir, work(p)} {
		if left := strings.TrimSpace(p.GitIn(dir, "branch", "--list", "mach-lane/*")); left != "" {
			t.Errorf("lane branches left in %s: %s", dir, left)
		}
	}
}

func TestOnACloneAFolderThatIsNotTheLanesWorkingCopyIsLeftForAPerson(t *testing.T) {
	t.Parallel()
	p := cloneFixture(t)
	p.GitIn(work(p), "worktree", "remove", "--force", laneWork(p, "L2"))
	put(t, laneWork(p, "L2"), map[string]string{"notes.txt": "mine\n"})
	_, err := LanesOpen(open(t, p), LanesOpenFlags{Holder: holder}, hooks)
	refused(t, err, "lane-folder-unknown")
	if p.Read(".factory/worktrees/"+ticket+"/lanes/L2/repo/notes.txt") != "mine\n" {
		t.Error("nothing in it is touched")
	}
}

func TestOnACloneAJoinStoppedWhileLandingStartsAgainFromTheForkPoint(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	p := cloneFixture(t)
	build(t, p, "L2", "T04", map[string]string{"app/release.py": release})
	b := open(t, p)
	fork := *b.Record.Lanes.Fork
	// An earlier join stopped part way: its working copy in the clone's Git, L1's commits copied onto it.
	joinRepo := b.File("lanes", "join", "repo")
	if err := workspace.Create(context.Background(), b.GitHome(), joinRepo, "mach-lane/"+ticket+"/join", fork); err != nil {
		t.Fatal(err)
	}
	for _, task := range laneRecord(t, p, "L1").Tasks {
		p.GitIn(joinRepo, "cherry-pick", *task.Commit)
	}
	a, err := Join(open(t, p), hooks)
	if err != nil || a.Status != landing.Joined || a.Landed != 4 {
		t.Fatalf("join: %+v %v", a, err)
	}
	if n := p.GitIn(work(p), "rev-list", "--count", fork+"..HEAD"); n != "4" {
		t.Errorf("%s commits after the fork point, want 4: nothing landed twice", n)
	}
	if left := laneWorktrees(p); len(left) != 0 {
		t.Errorf("lane working copies left: %v", left)
	}
	for _, dir := range []string{p.Dir, work(p)} {
		if left := strings.TrimSpace(p.GitIn(dir, "branch", "--list", "mach-lane/*")); left != "" {
			t.Errorf("lane branches left in %s: %s", dir, left)
		}
	}
}
