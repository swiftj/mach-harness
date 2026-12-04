package landing

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/proc"
	"mach/internal/refusal"
	"mach/internal/station/build/core"
	"mach/internal/workspace"
)

// Written from tests/test_landing.py.

func TestTwoLanesLandOneCommitPerTaskInPlanOrder(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	tasks := s.buildLanes(two, nil)
	r := s.join(tasks, laneTests(two), joinOptions{})
	same(t, "status", r.Status, Joined)
	same(t, "tasks", tasksOf(r), []string{"T01", "T02", "T03", "T04"})
	var lanes []string
	for i, item := range r.Landed {
		lanes = append(lanes, item.Lane)
		same(t, "lane commit", item.LaneCommit, tasks[i].LaneCommit)
		pid, _ := (&Lander{}).PatchID(s.ctx, s.p.Dir, tasks[i].LaneCommit)
		same(t, "patch id", str(item.PatchID), pid)
	}
	same(t, "lanes", lanes, []string{"L1", "L2", "L1", "L2"})
	landed := s.history(s.cell, "")
	same(t, "history", landed, s.sequential(two)) // same messages, same trees, one parent each: no merge commit
	for i, e := range landed {
		same(t, "message", e.message, message(two[i].task, two[i].kind, two[i].what))
		if strings.Contains(e.message, "cherry picked") {
			t.Error(e.message)
		}
	}
	same(t, "tip", s.head(s.cell, "HEAD"), str(r.Tip))
	same(t, "ticket head", str(r.TicketHead), str(r.Tip))
	same(t, "branch moved", r.BranchMoved, true)
	same(t, "suite", []any{r.Suite.RanOn, r.Suite.Where, r.Suite.Passed}, []any{str(r.Tip), "join worktree", true})
	same(t, "set aside", r.SetAside, []SetAside{})
	if r.Interaction != nil {
		t.Error("an interaction")
	}
	same(t, "status", s.git(s.cell, "status", "--porcelain").Stdout, "")
	if exists(filepath.Join(s.cell, ".claude")) {
		t.Error("the ticket's working copy is no longer sparse")
	}
	s.assertClean()
	want := []string{s.joinRepo, joinBranch}
	for _, lane := range []string{"L1", "L2"} {
		want = append(want, s.folders[lane], s.branches[lane])
	}
	same(t, "removed", sorted(r.Removed...), sorted(want...))
	same(t, "left", r.Left, []string{})
	var steps []string
	for k := range r.Seconds {
		steps = append(steps, k)
	}
	same(t, "seconds", sorted(steps...), sorted("check", "land", "suite", "fast_forward", "cleanup"))
}

func TestThreeLanes(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	r := s.join(s.buildLanes(three, nil), laneTests(three), joinOptions{})
	same(t, "status", r.Status, Joined)
	same(t, "lanes", r.Lanes, []string{"L1", "L2", "L3"})
	same(t, "tasks", tasksOf(r), []string{"T01", "T02", "T03", "T04", "T05", "T06", "T07"})
	same(t, "history", s.history(s.cell, ""), s.sequential(three))
	s.assertClean()
}

func TestPlanOrderIsKeptWhenLanesFinishOutOfOrder(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	r := s.join(s.buildLanes(three, []string{"L3", "L2", "L1"}), laneTests(three), joinOptions{})
	same(t, "status", r.Status, Joined)
	same(t, "tasks", tasksOf(r), []string{"T01", "T02", "T03", "T04", "T05", "T06", "T07"})
	same(t, "history", s.history(s.cell, ""), s.sequential(three))
}

func TestALaneWithNoCommits(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	plan := append(slices.Clone(two), planned{"T05", "L3", "docs", "Nothing to change", map[string]string{"docs/x.md": "x\n"}})
	tasks := s.buildLanes(plan, nil, "T05")
	same(t, "no commit", tasks[4].LaneCommit, "")
	r := s.join(tasks, laneTests(plan), joinOptions{})
	same(t, "status", r.Status, Joined)
	same(t, "without", r.TasksWithoutCommit, []string{"T05"})
	same(t, "tasks", tasksOf(r), []string{"T01", "T02", "T03", "T04"})
	same(t, "history", s.history(s.cell, ""), s.sequential(plan, "T05"))
	s.assertClean()
}

func TestOneLaneIsRefusedAndChangesNothing(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	plan := []planned{two[0], two[2]}
	r := s.join(s.buildLanes(plan, nil), laneTests(plan), joinOptions{})
	same(t, "status", r.Status, Refused)
	same(t, "code", r.Refused.Code, "one-lane")
	s.assertUntouched()
	if exists(s.joinRepo) || !exists(s.folders["L1"]) || !slices.Contains(s.branchList(), s.branches["L1"]) {
		t.Error("something was changed")
	}
	same(t, "nothing", s.join(nil, nil, joinOptions{}).Refused.Code, "one-lane")
}

func TestTheLandedCommitsKeepTheirAuthors(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	r := s.join(s.buildLanes(two, nil), laneTests(two), joinOptions{})
	for _, item := range r.Landed {
		same(t, "author", s.git(s.cell, "log", "-1", "--format=%an %ae %aI", item.Commit).Stdout, s.git(s.p.Dir, "log", "-1", "--format=%an %ae %aI", item.LaneCommit).Stdout)
	}
}

// ---------------------------------------------------------------- set aside

func TestASecretlySharedFileSetsTheLaterLaneAside(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	plan := []planned{two[0], two[1],
		{"T03", "L1", "impl", "Alpha", map[string]string{"app/alpha.py": implOf("alpha", "a"), "app/util.py": "X = 1\n"}},
		{"T04", "L2", "impl", "Beta", map[string]string{"app/beta.py": implOf("beta", "b"), "app/util.py": "X = 2\n"}}}
	tasks := s.buildLanes(plan, []string{"L2", "L1"}) // the later lane finished first: still the one set aside
	r := s.join(tasks, laneTests(plan), joinOptions{})
	same(t, "status", r.Status, Joined)
	kept := keptPrefix + "/L2/1"
	tip := tasks[3].LaneCommit
	same(t, "set aside", r.SetAside, []SetAside{{Lane: "L2", Tasks: []string{"T02", "T04"}, LaneCommits: []string{tasks[1].LaneCommit, tasks[3].LaneCommit},
		Because: []Because{{Other: "L1", File: "app/util.py", Why: SameFile}}, Tip: &tip, KeptAs: &kept}})
	same(t, "kept", s.head(s.p.Dir, kept), tasks[3].LaneCommit) // nothing set aside is lost: its tip is kept
	same(t, "tasks", tasksOf(r), []string{"T01", "T03"})
	same(t, "history", s.history(s.cell, ""), s.sequential(plan, "T02", "T04"))
	same(t, "util", s.git(s.cell, "show", "HEAD:app/util.py").Stdout, "X = 1\n")
	if exists(filepath.Join(s.cell, "app", "beta.py")) || exists(filepath.Join(s.cell, "tests", "test_beta.py")) {
		t.Error("something of the set-aside lane landed")
	}
	s.assertClean() // its lane is not kept beyond the join; its commits are named in the result
}

func TestALaneThatChangedAnotherLanesTestFile(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	plan := []planned{two[0], two[1], two[2], {"T04", "L2", "impl", "Beta", map[string]string{"app/beta.py": implOf("beta", "b"),
		"tests/test_alpha.py": testOf("alpha", "alpha", "a") + "# weakened\n"}}}
	tasks := s.buildLanes(plan, nil)
	frozen := s.git(s.p.Dir, "show", tasks[0].LaneCommit+":tests/test_alpha.py").Stdout
	r := s.join(tasks, laneTests(plan), joinOptions{})
	same(t, "status", r.Status, Joined)
	same(t, "lane", lanesOf(r), []string{"L2"})
	same(t, "because", r.SetAside[0].Because, []Because{{Other: "L1", File: "tests/test_alpha.py", Why: FrozenTest}})
	same(t, "frozen", s.git(s.cell, "show", "HEAD:tests/test_alpha.py").Stdout, frozen) // never altered by landing
}

func TestAnExtraTestFileBothLanesWrote(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	plan := []planned{{"T01", "L1", "test", "Alpha rules", map[string]string{"tests/test_alpha.py": testOf("alpha", "alpha", "a"), "tests/test_helpers_extra.py": "# one\n"}},
		two[1], two[2], {"T04", "L2", "impl", "Beta", map[string]string{"app/beta.py": implOf("beta", "b"), "tests/test_helpers_extra.py": "# two\n"}}}
	r := s.join(s.buildLanes(plan, nil), laneTests(plan), joinOptions{})
	same(t, "because", r.SetAside[0].Because, []Because{{Other: "L1", File: "tests/test_helpers_extra.py", Why: FrozenTest}})
	same(t, "kept", s.git(s.cell, "show", "HEAD:tests/test_helpers_extra.py").Stdout, "# one\n")
}

func TestAnEarlierLaneTouchingALaterLanesTestSetsTheLaterAside(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	plan := []planned{two[0], two[1], {"T03", "L1", "impl", "Alpha", map[string]string{"app/alpha.py": implOf("alpha", "a"), "tests/test_beta.py": testOf("beta", "beta", "b")}}, two[3]}
	r := s.join(s.buildLanes(plan, nil), map[string][]string{"L1": {"tests/test_alpha.py"}, "L2": {"tests/test_beta.py"}}, joinOptions{})
	same(t, "aside", lanesOf(r), []string{"L2"})
	same(t, "tasks", tasksOf(r), []string{"T01", "T03"})
}

func TestALaneClashingOnlyWithASetAsideLaneStillLands(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	plan := []planned{two[0], two[1],
		{"T03", "L1", "impl", "Alpha", map[string]string{"app/alpha.py": implOf("alpha", "a"), "app/util.py": "X = 1\n"}},
		{"T04", "L2", "impl", "Beta", map[string]string{"app/beta.py": implOf("beta", "b"), "app/util.py": "X = 2\n", "app/other.py": "Y = 2\n"}},
		three[4],
		{"T07", "L3", "impl", "Gamma", map[string]string{"app/gamma.py": implOf("gamma", "c"), "app/other.py": "Y = 3\n"}}}
	r := s.join(s.buildLanes(plan, nil), laneTests(plan), joinOptions{})
	same(t, "status", r.Status, Joined)
	same(t, "aside", lanesOf(r), []string{"L2"})
	same(t, "tasks", tasksOf(r), []string{"T01", "T03", "T05", "T07"})
}

func TestATestFileInheritedFromTheForkIsNoLanesOwn(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	plan := []planned{two[0], two[1], two[2], {"T04", "L2", "impl", "Beta", map[string]string{"app/beta.py": implOf("beta", "b"), "tests/test_base.py": "# amended\n"}}}
	tests := map[string][]string{}
	for lane, files := range laneTests(plan) {
		tests[lane] = append([]string{"tests/test_base.py"}, files...)
	}
	same(t, "aside", s.join(s.buildLanes(plan, nil), tests, joinOptions{}).SetAside, []SetAside{})
}

func TestNamesACheckoutCannotHoldSetTheLaterLaneAside(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		file, why string
		files     map[string]string
	}{
		"case":   {"app/Alpha.py", CaseClash, map[string]string{"app/beta.py": implOf("beta", "b"), "app/Alpha.py": "X = 2\n"}},
		"folder": {"app/alpha.py", FileFolder, map[string]string{"app/beta.py": implOf("beta", "b"), "app/alpha.py/extra.py": "X = 2\n"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newScene(t)
			plan := []planned{two[0], two[1], two[2], {"T04", "L2", "impl", "Beta", c.files}}
			r := s.join(s.buildLanes(plan, nil), laneTests(plan), joinOptions{})
			same(t, "status", r.Status, Joined)
			same(t, "aside", lanesOf(r), []string{"L2"})
			same(t, "because", r.SetAside[0].Because, []Because{{Other: "L1", File: c.file, Why: c.why}})
		})
	}
}

func TestUnrepresentableNames(t *testing.T) {
	t.Parallel()
	same(t, "both", Unrepresentable([]string{"a/B.py", "c"}, []string{"a/b.py", "c/d.py", "e"}), []Unheld{{"a/B.py", CaseClash}, {"c", FileFolder}})
	same(t, "none", Unrepresentable([]string{"a/b.py"}, []string{"a/b.py", "a/c.py"}), []Unheld(nil))
}

func TestOverlapsReadsOnly(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	tasks := s.buildLanes(two, nil)
	refs := s.git(s.p.Dir, "for-each-ref").Stdout
	found, err := (&Lander{}).Overlaps(s.ctx, s.p.Dir, s.fork, []LaneWork{{"L1", []string{tasks[0].LaneCommit}}, {"L2", []string{tasks[1].LaneCommit}}},
		map[string][]string{"L1": {"tests/test_beta.py"}, "L2": {}})
	if err != nil {
		t.Fatal(err)
	}
	same(t, "found", found, []Clash{{Lane: "L2", Other: "L1", File: "tests/test_beta.py", Why: FrozenTest}})
	same(t, "refs", s.git(s.p.Dir, "for-each-ref").Stdout, refs)
	same(t, "worktrees", s.worktrees(), sorted(s.p.Dir, s.cell, s.folders["L1"], s.folders["L2"]))
}

// ---------------------------------------------------------------- the joined suite fails

var pluginPlan = []planned{
	{"T01", "L1", "test", "Alpha plugin", map[string]string{"tests/test_alpha.py": "import os, unittest\n\nclass T(unittest.TestCase):\n    def test_only_alpha(self):\n" +
		"        self.assertEqual(sorted(n for n in os.listdir('app/plugins') if n != '__init__.py' and n.endswith('.py')), ['alpha.py'])\n"}},
	{"T02", "L2", "test", "Beta plugin", map[string]string{"tests/test_beta.py": "import os, unittest\n\nclass T(unittest.TestCase):\n    def test_only_beta(self):\n" +
		"        self.assertEqual(sorted(n for n in os.listdir('app/plugins') if n != '__init__.py' and n.endswith('.py')), ['beta.py'])\n"}},
	{"T03", "L1", "impl", "Alpha", map[string]string{"app/plugins/alpha.py": "NAME = 'alpha'\n"}},
	{"T04", "L2", "impl", "Beta", map[string]string{"app/plugins/beta.py": "NAME = 'beta'\n"}},
}

func TestEachLanePassesAlone(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.buildLanes(pluginPlan, nil)
	for lane, folder := range s.folders {
		if r, _ := suite(s.ctx, folder); !r.Passed {
			t.Errorf("%s: %s", lane, r.Output)
		}
	}
}

func TestTheJoinedSuiteFailingLeavesTheTicketBranchWhereItWas(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	tasks := s.buildLanes(pluginPlan, nil)
	r := s.join(tasks, laneTests(pluginPlan), joinOptions{})
	same(t, "status", r.Status, Interaction)
	s.assertUntouched()
	same(t, "moved", r.BranchMoved, false)
	same(t, "head", str(r.TicketHead), s.fork)
	same(t, "suite", []any{r.Suite.Passed, r.Suite.RanOn}, []any{false, str(r.Tip)})
	if str(r.Tip) == s.fork {
		t.Error("nothing landed")
	}
	i := r.Interaction
	same(t, "failing", i.Failing, []string{"tests.test_alpha.T.test_only_alpha", "tests.test_beta.T.test_only_beta"})
	same(t, "named", i.LanesNamed, []LaneNamed{{"L1", []string{"tests/test_alpha.py"}}, {"L2", []string{"tests/test_beta.py"}}})
	same(t, "lanes", i.Lanes, []string{"L1", "L2"})
	same(t, "fix files", i.FixFiles, []string{"app/plugins/alpha.py", "app/plugins/beta.py"})
	if !strings.Contains(i.OutputTail, "test_only_alpha") {
		t.Error(i.OutputTail)
	}
	// The landed work is kept for the fix: the join's working copy at the tip, and every lane's branch.
	same(t, "join head", s.head(s.joinRepo, "HEAD"), str(r.Tip))
	for _, branch := range s.branches {
		if !slices.Contains(s.branchList(), branch) {
			t.Errorf("%s is gone", branch)
		}
	}
	// The station decides what comes next; moving the branch is one call, and a join run again starts over.
	again := s.join(tasks, laneTests(pluginPlan), joinOptions{})
	same(t, "again", again.Status, Interaction)
	same(t, "landed once", len(s.history(s.joinRepo, "")), 4)
	if err := (&Lander{}).FastForward(s.ctx, s.cell, str(again.Tip)); err != nil {
		t.Fatal(err)
	}
	same(t, "moved", s.head(s.cell, "HEAD"), str(again.Tip))
}

func TestMovingOnRedAsSection83WordsIt(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	r := s.join(s.buildLanes(pluginPlan, nil), laneTests(pluginPlan), joinOptions{moveOnRed: true})
	same(t, "status", r.Status, Interaction)
	same(t, "moved", r.BranchMoved, true)
	same(t, "head", s.head(s.cell, "HEAD"), str(r.Tip))
	same(t, "history", s.history(s.cell, ""), s.sequential(pluginPlan))
	s.assertClean()
}

// ---------------------------------------------------------------- refusals and lanes that do not apply

func TestACherryPickThatDoesNotApply(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	one := s.commitTask(s.openLane("L1"), "T01", "test", "One", map[string]string{"README.md": "# One\n"})
	other := s.commitTask(s.openLane("L2"), "T02", "test", "Two", map[string]string{"README.md": "# Two\n"})
	_, _, err := (&Lander{}).Land(s.ctx, s.p.Dir, s.joinRepo, joinBranch, s.fork, []string{one, other})
	e := AsError(err)
	if e == nil {
		t.Fatalf("landed: %v", err)
	}
	same(t, "error", []any{e.Code, e.Commit, e.Left}, []any{"cherry-pick-failed", other, []string{}})
	if exists(s.joinRepo) || slices.Contains(s.branchList(), joinBranch) {
		t.Error("the join's working copy or branch is left")
	}
	s.assertUntouched()
}

func TestACherryPickFailingInTheJoinSetsItsLaneAside(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	tasks := s.buildLanes(two, nil)
	bad := tasks[2].LaneCommit
	runner := func(ctx context.Context, dir string, env []string, input *string, args ...string) proc.Result {
		if args[0] == "cherry-pick" && args[len(args)-1] == bad {
			return proc.Result{Code: 1, Stderr: "error: could not apply"}
		}
		return RunGit(ctx, dir, env, input, args...)
	}
	r := s.join(tasks, laneTests(two), joinOptions{git: runner})
	same(t, "status", r.Status, Joined) // a commit that does not apply sets its lane aside; it never stops the join
	same(t, "aside", lanesOf(r), []string{"L1"})
	same(t, "why", []string{r.SetAside[0].Because[0].Why, r.SetAside[0].Because[0].Commit, str(r.SetAside[0].KeptAs)}, []string{DidNotApply, bad, keptPrefix + "/L1/1"})
	same(t, "tasks", tasksOf(r), []string{"T02", "T04"})
	same(t, "kept", s.head(s.p.Dir, keptPrefix+"/L1/1"), bad) // the set-aside lane's commits are kept
	same(t, "history", s.history(s.cell, ""), s.sequential(two, "T01", "T03"))
	s.assertClean()
}

func TestALandedCopyWhoseChangeDiffersSetsItsLaneAside(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	tasks := s.buildLanes(two, nil)
	runner := func(ctx context.Context, dir string, env []string, input *string, args ...string) proc.Result {
		done := RunGit(ctx, dir, env, input, args...)
		if args[0] == "cherry-pick" && args[len(args)-1] == tasks[1].LaneCommit {
			put(t, dir, map[string]string{"app/smuggled.py": "TOKEN = 'x'\n"})
			RunGit(ctx, dir, nil, nil, "add", "-A")
			RunGit(ctx, dir, nil, nil, "commit", "-q", "--amend", "--no-edit")
		}
		return done
	}
	r := s.join(tasks, laneTests(two), joinOptions{git: runner})
	same(t, "status", r.Status, Joined)
	same(t, "aside", []string{r.SetAside[0].Lane, r.SetAside[0].Because[0].Why, r.SetAside[0].Because[0].Commit}, []string{"L2", DidNotApply, tasks[1].LaneCommit})
	same(t, "tasks", tasksOf(r), []string{"T01", "T03"})
	if s.git(s.cell, "cat-file", "-e", "HEAD:app/smuggled.py").OK() {
		t.Error("a line no gate scanned landed")
	}
	s.assertClean()
}

func TestALaneBranchWithACommitNoTaskRecorded(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	tasks := s.buildLanes(two, nil)
	extra := s.commitTask(s.folders["L2"], "T99", "docs", "By hand", map[string]string{"docs/hand.md": "x\n"})
	r := s.join(tasks, laneTests(two), joinOptions{})
	same(t, "status", r.Status, Joined)
	a := r.SetAside[0]
	same(t, "aside", []any{a.Lane, a.Because[0].Why, a.Because[0].Commits, str(a.Tip), str(a.KeptAs)}, []any{"L2", Unrecorded, []string{extra}, extra, keptPrefix + "/L2/1"})
	same(t, "kept", s.git(s.p.Dir, "show", keptPrefix+"/L2/1:docs/hand.md").Stdout, "x\n") // the unrecorded work is kept
	same(t, "tasks", tasksOf(r), []string{"T01", "T03"})
	s.assertClean()
}

func TestLaneCommitsOutOfTheirOwnOrder(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	tasks := s.buildLanes(two, nil)
	tasks[0].LaneCommit, tasks[2].LaneCommit = tasks[2].LaneCommit, tasks[0].LaneCommit
	r := s.join(tasks, laneTests(two), joinOptions{})
	same(t, "aside", []string{r.SetAside[0].Lane, r.SetAside[0].Because[0].Why}, []string{"L1", LaneHistory})
	same(t, "tasks", tasksOf(r), []string{"T02", "T04"})
}

func TestATicketBranchThatMovedLandsOnItsHead(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	tasks := s.buildLanes(two, nil)
	person := s.commitTask(s.cell, "T00", "docs", "In the cell", map[string]string{"docs/cell.md": "x\n"})
	r := s.join(tasks, laneTests(two), joinOptions{})
	same(t, "status", r.Status, Joined)
	same(t, "moved", r.MovedBranch, &MovedBranch{From: s.fork, To: person, Commits: []string{person}, Files: []string{"docs/cell.md"}})
	same(t, "base", str(r.Base), person)
	same(t, "aside", r.SetAside, []SetAside{})
	var got, want []string
	for _, e := range s.history(s.cell, person) {
		got = append(got, e.message)
	}
	for _, e := range s.sequential(two) {
		want = append(want, e.message)
	}
	same(t, "on top of the person's commit", got, want)
	same(t, "count", strings.TrimSpace(s.git(s.cell, "rev-list", "--count", s.fork+"..HEAD").Stdout), "5")
	s.assertClean()
}

func TestAMovedBranchTouchingALanesFileSetsThatLaneAside(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	tasks := s.buildLanes(two, nil)
	person := s.commitTask(s.cell, "T00", "docs", "In the cell", map[string]string{"app/beta.py": "def beta():\n    return 'mine'\n"})
	r := s.join(tasks, laneTests(two), joinOptions{})
	same(t, "status", r.Status, Joined)
	same(t, "aside", lanesOf(r), []string{"L2"})
	same(t, "because", r.SetAside[0].Because, []Because{{Why: BranchMoved, File: "app/beta.py", Commits: []string{person}}})
	same(t, "tasks", tasksOf(r), []string{"T01", "T03"})
	same(t, "never undone", s.git(s.cell, "show", "HEAD:app/beta.py").Stdout, "def beta():\n    return 'mine'\n")
	same(t, "kept", s.head(s.p.Dir, keptPrefix+"/L2/1"), tasks[3].LaneCommit)
}

func TestAJoinThatStoppedAfterLandingOnAMovedBranchFinishes(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	tasks := s.buildLanes(two, nil)
	person := s.commitTask(s.cell, "T00", "docs", "In the cell", map[string]string{"docs/cell.md": "x\n"})
	died := crashes(func() {
		s.join(tasks, laneTests(two), joinOptions{git: crashing(func(a []string, n int) string {
			if a[0] == "merge" && a[1] == "--ff-only" {
				return "after"
			}
			return ""
		})})
	})
	if !died || s.head(s.cell, "HEAD") == person {
		t.Fatal("the join did not stop after the fast-forward")
	}
	r := s.join(tasks, laneTests(two), joinOptions{})
	same(t, "finished", []any{r.Status, r.Resumed, str(r.Base)}, []any{Joined, true, person})
	var got, want []string
	for _, e := range s.history(s.cell, person) {
		got = append(got, e.message)
	}
	for _, e := range s.sequential(two) {
		want = append(want, e.message)
	}
	same(t, "history", got, want)
}

func TestADirtyTicketCheckout(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	tasks := s.buildLanes(two, nil)
	put(t, s.cell, map[string]string{"README.md": "changed\n"})
	same(t, "code", s.join(tasks, laneTests(two), joinOptions{}).Refused.Code, "cell-dirty")
	same(t, "head", s.head(s.cell, "HEAD"), s.fork)
}

func TestAJoinBranchHoldingOtherWorkIsLeftForAPerson(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	tasks := s.buildLanes(two, nil)
	s.p.Git("branch", joinBranch, s.fork)
	folder := filepath.Join(filepath.Dir(s.p.Dir), "someone")
	s.p.Git("worktree", "add", "-q", folder, joinBranch)
	s.commitTask(folder, "T42", "docs", "Someone's work", map[string]string{"docs/mine.md": "x\n"})
	s.p.Git("worktree", "remove", "--force", folder)
	mine := s.head(s.p.Dir, joinBranch)
	r := s.join(tasks, laneTests(two), joinOptions{})
	same(t, "code", r.Refused.Code, "join-branch-foreign")
	same(t, "kept", s.head(s.p.Dir, joinBranch), mine)
	s.assertUntouched()
}

func TestASuiteThatMovesTheCheckedOutCommit(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	tasks := s.buildLanes(two, nil)
	moving := func(ctx context.Context, folder string) (*core.Result, error) {
		RunGit(ctx, folder, nil, nil, "checkout", "-q", "--detach", "HEAD~1")
		return suite(ctx, folder)
	}
	r := s.join(tasks, laneTests(two), joinOptions{runSuite: moving})
	same(t, "code", r.Refused.Code, "suite-moved-head")
	s.assertUntouched()
	if exists(s.joinRepo) {
		t.Error("the join's working copy is left")
	}
}

func TestASuiteThatCannotRunStopsTheJoin(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	tasks := s.buildLanes(two, nil)
	for code, stop := range map[string]error{
		"test-time-limit": &Error{Code: "test-time-limit", Message: "The suite ran out of time."},
		"setup-failed":    refusal.New("setup-failed", "The setup command failed."),
	} {
		limited := func(ctx context.Context, folder string) (*core.Result, error) { return nil, stop }
		r := s.join(tasks, laneTests(two), joinOptions{runSuite: limited})
		same(t, "code", r.Refused.Code, code)
		s.assertUntouched()
		if exists(s.joinRepo) {
			t.Error("the join's working copy is left")
		}
	}
}

func TestFastForwardRefusesWhatIsNotAFastForward(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	tasks := s.buildLanes(two, nil)
	err := (&Lander{}).FastForward(s.ctx, s.folders["L1"], tasks[1].LaneCommit)
	same(t, "code", AsError(err).Code, "not-fast-forward")
	if err := (&Lander{}).FastForward(s.ctx, s.cell, s.fork); err != nil { // already there: nothing to do
		t.Error(err)
	}
}

// ---------------------------------------------------------------- interrupted

// crashThenFinish stops a join at one point (the process dies), runs it again, and checks it finished with four
// commits in plan order, none twice.
func crashThenFinish(t *testing.T, o joinOptions) (moved bool, r *Result) {
	s := newScene(t)
	tasks := s.buildLanes(two, nil)
	if !crashes(func() { s.join(tasks, laneTests(two), o) }) {
		t.Fatal("the join did not stop")
	}
	moved = s.head(s.cell, "HEAD") != s.fork
	if !moved {
		s.assertUntouched()
	}
	r = s.join(tasks, laneTests(two), joinOptions{})
	same(t, "status", r.Status, Joined)
	same(t, "history", s.history(s.cell, ""), s.sequential(two))
	same(t, "ran on", r.Suite.RanOn, s.head(s.cell, "HEAD"))
	s.assertClean()
	return moved, r
}

func at(command string, n int, moment string) func([]string, int) string {
	return func(a []string, count int) string {
		key := a[0]
		if key == "worktree" {
			key = a[0] + " " + a[1]
		}
		if key == command && (n == 0 || count == n) {
			return moment
		}
		return ""
	}
}

func TestInterrupted(t *testing.T) {
	t.Parallel()
	t.Run("while reading the lanes", func(t *testing.T) {
		t.Parallel()
		if moved, _ := crashThenFinish(t, joinOptions{git: crashing(at("diff-tree", 3, "before"))}); moved {
			t.Error("moved")
		}
	})
	t.Run("after making the join branch", func(t *testing.T) {
		t.Parallel()
		crashThenFinish(t, joinOptions{git: crashing(func(a []string, n int) string {
			if a[0] == "branch" && len(a) == 3 {
				return "after"
			}
			return ""
		})})
	})
	t.Run("after making the join worktree", func(t *testing.T) {
		t.Parallel()
		crashThenFinish(t, joinOptions{make: func(ctx context.Context, project, repo, branch string) error {
			if err := workspace.Create(ctx, project, repo, branch, ""); err != nil {
				return err
			}
			panic(crash{"after worktree"})
		}})
	})
	t.Run("after landing one commit", func(t *testing.T) {
		t.Parallel()
		crashThenFinish(t, joinOptions{git: crashing(at("cherry-pick", 1, "after"))})
	})
	t.Run("after landing two of four commits", func(t *testing.T) {
		t.Parallel()
		crashThenFinish(t, joinOptions{git: crashing(at("cherry-pick", 2, "after"))})
	})
	t.Run("in the middle of a cherry-pick", func(t *testing.T) {
		t.Parallel()
		crashThenFinish(t, joinOptions{git: crashing(at("cherry-pick", 3, "before"))})
	})
	t.Run("during the suite", func(t *testing.T) {
		t.Parallel()
		crashThenFinish(t, joinOptions{runSuite: func(context.Context, string) (*core.Result, error) { panic(crash{"suite"}) }})
	})
	t.Run("just before the fast-forward", func(t *testing.T) {
		t.Parallel()
		if moved, _ := crashThenFinish(t, joinOptions{git: crashing(at("merge", 0, "before"))}); moved {
			t.Error("moved")
		}
	})
	t.Run("just after the fast-forward", func(t *testing.T) {
		t.Parallel()
		moved, r := crashThenFinish(t, joinOptions{git: crashing(at("merge", 0, "after"))})
		same(t, "resumed", []any{moved, r.Resumed, r.Suite.Where}, []any{true, true, "cell checkout"})
		same(t, "tasks", tasksOf(r), []string{"T01", "T02", "T03", "T04"})
	})
	t.Run("during cleanup", func(t *testing.T) {
		t.Parallel()
		moved, r := crashThenFinish(t, joinOptions{git: crashing(at("worktree remove", 2, "before"))})
		same(t, "resumed", []bool{moved, r.Resumed}, []bool{true, true})
	})
	t.Run("an earlier join worktree left half made", func(t *testing.T) {
		t.Parallel()
		s := newScene(t)
		tasks := s.buildLanes(two, nil)
		put(t, s.joinRepo, map[string]string{"stray.txt": "x\n"}) // a folder, not a registered working copy
		same(t, "status", s.join(tasks, laneTests(two), joinOptions{}).Status, Joined)
		s.assertClean()
	})
}

// ---------------------------------------------------------------- remove

func TestRemoveNeverRemovesWorkThatHasNotLanded(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	tasks := s.buildLanes(two, nil)
	put(t, s.folders["L1"], map[string]string{"app/half.py": "x = \n"}) // a half-written file in a landed lane
	r := s.join(tasks, laneTests(two), joinOptions{})
	same(t, "status", r.Status, Joined)
	if !exists(s.folders["L1"]) || len(r.Left) != 2 {
		t.Fatalf("left %v", r.Left)
	}
	if !strings.Contains(r.Left[0], "uncommitted work that has not landed: app/half.py") || !strings.Contains(r.Left[1], "used by worktree") {
		t.Errorf("left %v", r.Left) // its branch stays with its working copy
	}
	if slices.Contains(r.Removed, s.folders["L1"]) || slices.Contains(r.Removed, s.branches["L1"]) || !slices.Contains(r.Removed, s.branches["L2"]) {
		t.Errorf("removed %v", r.Removed)
	}
	left, err := Remove(s.ctx, s.p.Dir, []string{s.folders["L1"]}, []string{s.branches["L1"]}, str(r.Tip))
	if err != nil || len(left) != 2 {
		t.Errorf("left %v %v", left, err)
	}
	left, _ = Remove(s.ctx, s.p.Dir, []string{s.folders["L1"]}, []string{s.branches["L1"]}, "") // a person said to discard it
	same(t, "left", left, []string{})
	s.assertClean()
}

func TestABranchWithCommitsThatDidNotLandStays(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	tasks := s.buildLanes(two, nil)
	left, err := Remove(s.ctx, s.p.Dir, nil, []string{s.branches["L1"]}, s.fork)
	if err != nil || len(left) != 1 || !strings.Contains(left[0], "commits that have not landed") || !strings.Contains(left[0], tasks[0].LaneCommit[:10]) {
		t.Errorf("left %v %v", left, err)
	}
	if !slices.Contains(s.branchList(), s.branches["L1"]) {
		t.Error("removed")
	}
}

func TestRemoveOnlyLaneFoldersAndLaneBranches(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	left, _ := Remove(s.ctx, s.p.Dir, []string{filepath.Join(filepath.Dir(s.p.Dir), "elsewhere"), s.p.Path(".factory", "config.json")},
		[]string{"main", "feature/" + ticket}, "")
	same(t, "left", len(left), 4)
	same(t, "branches", s.branchList(), []string{"feature/" + ticket, "main"})
	if !exists(s.p.Dir) {
		t.Error("the project is gone")
	}
}

func TestWhatIsAlreadyGoneIsNotAProblem(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	left, err := Remove(s.ctx, s.p.Dir, []string{filepath.Join(s.cellRoot, "lanes", "L9", "repo")}, []string{"mach-lane/" + ticket + "/L9"}, "")
	if err != nil || len(left) != 0 {
		t.Errorf("left %v %v", left, err)
	}
}

// ---------------------------------------------------------------- setting files aside

func plainRepo(t *testing.T, files map[string]string) (string, func(args ...string) proc.Result) {
	t.Helper()
	s := newScene(t) // for Git's settings; the repository here is a plain one beside it
	repo := filepath.Join(filepath.Dir(s.p.Dir), "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) proc.Result { return RunGit(context.Background(), repo, nil, nil, args...) }
	git("init", "-q", "-b", "main")
	put(t, repo, files)
	git("add", "-A")
	git("commit", "-qm", "base")
	return repo, git
}

func TestSetAsideFilesSavesUnderTheRefAndPutsTheCopyBackToItsHead(t *testing.T) {
	t.Parallel()
	repo, git := plainRepo(t, map[string]string{"kept.py": "A = 1\n", "gone.py": "B = 1\n", "other.py": "C = 1\n"})
	head := strings.TrimSpace(git("rev-parse", "HEAD").Stdout)
	put(t, repo, map[string]string{"kept.py": "A = 2\n", "new.py": "D = 1\n", "staged.py": "E = 1\n"})
	os.Remove(filepath.Join(repo, "gone.py"))
	git("add", "staged.py")
	put(t, repo, map[string]string{"other.py": "C = 2\n"}) // not named: left exactly as it is
	ref := "refs/mach/lane-files/T/L1/1"
	kept, err := SetAsideFiles(context.Background(), repo, []string{"gone.py", "kept.py", "new.py", "staged.py"}, ref, "saved [T]")
	if err != nil {
		t.Fatal(err)
	}
	same(t, "kept", []any{kept.Ref, kept.Paths}, []any{ref, []string{"gone.py", "kept.py", "new.py", "staged.py"}})
	same(t, "ref", strings.TrimSpace(git("rev-parse", ref).Stdout), kept.Commit)
	same(t, "parent", strings.TrimSpace(git("rev-parse", kept.Commit+"^").Stdout), head)
	for name, body := range map[string]string{"kept.py": "A = 2\n", "new.py": "D = 1\n", "staged.py": "E = 1\n"} {
		same(t, name, git("show", kept.Commit+":"+name).Stdout, body)
	}
	if git("cat-file", "-e", kept.Commit+":gone.py").OK() {
		t.Error("the deletion is not kept")
	}
	same(t, "head", strings.TrimSpace(git("rev-parse", "HEAD").Stdout), head) // nothing is committed on the branch
	same(t, "status", git("status", "--porcelain").Stdout, " M other.py\n")   // only the files not named are left changed
	kp, _ := os.ReadFile(filepath.Join(repo, "kept.py"))
	gp, _ := os.ReadFile(filepath.Join(repo, "gone.py"))
	same(t, "back", []string{string(kp), string(gp)}, []string{"A = 1\n", "B = 1\n"})
	if exists(filepath.Join(repo, "new.py")) || exists(filepath.Join(repo, "staged.py")) {
		t.Error("an untracked file is left")
	}
	git("checkout", ref, "--", "new.py")
	np, _ := os.ReadFile(filepath.Join(repo, "new.py"))
	same(t, "brought back", string(np), "D = 1\n")
}

func TestASaveThatFailsChangesNothing(t *testing.T) {
	t.Parallel()
	repo, _ := plainRepo(t, map[string]string{"a.py": "A = 1\n"})
	put(t, repo, map[string]string{"a.py": "A = 2\n"})
	_, err := SetAsideFiles(context.Background(), repo, []string{"a.py"}, "refs/mach/bad..ref", "saved [T]")
	same(t, "code", AsError(err).Code, "set-aside-failed")
	data, _ := os.ReadFile(filepath.Join(repo, "a.py"))
	same(t, "file", string(data), "A = 2\n")
}

// ---------------------------------------------------------------- reading a failing suite

func TestFailingTestsFromUnittestAndPytest(t *testing.T) {
	t.Parallel()
	out := "FAIL: test_a (tests.test_x.T)\n----\nERROR: test_b (tests.test_y.U)\nFAILED tests/test_z.py::T::test_c - AssertionError\nERROR tests/test_w.py\n"
	same(t, "failing", FailingTests(out), []string{"tests.test_x.T.test_a", "tests.test_y.U.test_b", "tests/test_z.py::T::test_c", "tests/test_w.py"})
	same(t, "3.11", FailingTests("FAIL: test_a (tests.test_x.T.test_a)\n"), []string{"tests.test_x.T.test_a"})
}

func TestATestModuleRunFromInsideItsFolderIsMatched(t *testing.T) {
	t.Parallel()
	haystack := strings.Join(FailingTests("FAIL: test_release (test_release.S.test_release)\nERROR: test_x (unit.test_deep.T)\n"), "\n")
	for name, want := range map[string]bool{"tests/test_release.py": true, "tests/unit/test_deep.py": true, "app/release.py": false, "tests/test_rel.py": false} {
		same(t, name, namedIn(name, haystack), want)
	}
}
