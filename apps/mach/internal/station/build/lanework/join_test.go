package lanework

import (
	"mach/internal/testkit"
	"os"
	"slices"
	"strings"
	"testing"

	"mach/internal/station/build/core"
	"mach/internal/station/build/landing"
	"mach/internal/store"
)

// 0.38.1: test_build_lanes.py JoinRefusedTest: a lane whose record does not match its commits is set aside, its work
// kept under its ref; the join never stops for it.
func TestALaneWhoseRecordDoesNotMatchItsCommitsIsSetAside(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	p := fixture(t)
	build(t, p, "L2", "T04", map[string]string{"app/release.py": release})
	fork := *disk(t, p).Lanes.Fork
	side := p.Path(".factory", "side")
	p.Git("worktree", "add", "-q", "--detach", side, fork)
	put(t, side, map[string]string{"README.md": "# Other\n"})
	p.GitIn(side, "commit", "-qam", "base elsewhere")
	put(t, side, map[string]string{"README.md": "# Other, changed\n"})
	p.GitIn(side, "commit", "-qam", "change elsewhere")
	stray := p.GitIn(side, "rev-parse", "HEAD")
	b := open(t, p)
	lane, _ := b.Lane("L2")
	lane.Record.Task("T04").Commit = &stray
	if err := store.Write(lane.Path, lane.Record); err != nil {
		t.Fatal(err)
	}
	a, err := Join(open(t, p), hooks)
	if err != nil || a.Status != landing.Joined || a.Landed != 2 {
		t.Fatalf("answer: %+v %v", a, err)
	}
	if len(a.SetAside) != 1 || a.SetAside[0].Lane != "L2" || a.SetAside[0].Because[0].Why != landing.LaneHistory {
		t.Fatalf("set aside: %+v", a.SetAside)
	}
	if p.Git("show", *a.SetAside[0].KeptAs+":app/release.py") != strings.TrimSpace(release) {
		t.Error("the lane's real work is kept under its ref")
	}
	if next := disk(t, p).NextTask(); next.ID != "T03" {
		t.Errorf("its tasks are built one at a time on the ticket's branch: %s", next.ID)
	}
}

// 0.38.1: test_build_lanes.py TwoLanesTest.test_a_build_in_two_lanes, from the lanes open: L2 finishes, the join lands
// every task in plan order on the ticket's branch, the whole suite passes there, and the lanes are cleaned away.
func TestABuildInTwoLanesIsJoinedInPlanOrder(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	p := fixture(t)
	build(t, p, "L2", "T04", map[string]string{"app/release.py": release})
	if got := laneRecord(t, p, "L2"); got.Status != "done" || got.FinalSuite == nil || *got.FinalSuite != "green" {
		t.Fatalf("L2 marks itself done when its last task is: %s %v", got.Status, got.FinalSuite)
	}
	b := open(t, p)
	a, err := Join(b, hooks)
	if err != nil {
		t.Fatal(err)
	}
	if a.Status != landing.Joined || a.Landed != 4 || !a.Suite.Passed {
		t.Fatalf("joined: %+v", a)
	}
	contains(t, a.Next, "mach build next "+ticket) // T05 is after the lanes
	log := branchLog(p)
	for i, want := range []string{"T04", "T03", "T02", "T01"} {
		contains(t, log[i], want)
	}
	rec := disk(t, p)
	if rec.Lanes.State != "joined" || rec.Suite != "green" {
		t.Errorf("state %s, suite %s", rec.Lanes.State, rec.Suite)
	}
	for _, id := range []string{"T01", "T02", "T03", "T04"} {
		task := rec.Task(id)
		if !task.Done() || task.Lane == "" || task.LaneCommit == "" || task.Commit == nil || *task.Commit == task.LaneCommit {
			t.Errorf("%s: %+v", id, task)
		}
	}
	if !slices.Equal(rec.TestFiles, []string{"tests/test_invite.py", "tests/test_release.py"}) {
		t.Errorf("test files: %v", rec.TestFiles)
	}
	j := joinOf(rec.Lanes)
	if j == nil || j.Status != landing.Joined || len(j.Order) != 4 || j.Suite == nil || !j.Suite.Passed {
		t.Fatalf("join record: %+v", j)
	}
	for _, e := range rec.Lanes.Lanes {
		var joined EntryJoined
		if e.Status != "joined" || !restGet(e.Rest, "commits", &joined.Commits) || len(joined.Commits) != 2 {
			t.Errorf("lane entry %s: %s %s", e.Lane, e.Status, e.Rest)
		}
	}
	if _, ok := rec.Lanes.Rest["join_running"]; ok {
		t.Error("join_running is removed once the join has its result")
	}
	plan := p.Read(".factory/worktrees/" + ticket + "/plan.md")
	for _, id := range []string{"T01", "T02", "T03", "T04"} {
		contains(t, plan, "- [x] "+id)
	}
	if _, err := os.Stat(laneWork(p, "L1")); !os.IsNotExist(err) {
		t.Error("a landed lane's working copy is removed")
	}
	if strings.TrimSpace(p.Git("branch", "--list", "mach-lane/*")) != "" {
		t.Errorf("lane branches left: %s", p.Git("branch", "--list", "mach-lane/*"))
	}
	if rec.WholeSuite == nil || !slices.Contains(rec.LanesFolded, "L1") || !slices.Contains(rec.LanesFolded, "L2") {
		t.Errorf("each lane's test time is folded in once: %v", rec.LanesFolded)
	}

	// The finish straight after reuses the join's run, which ran on exactly this code.
	b = open(t, p)
	reused := JoinedSuiteRun(b)
	if reused == nil || reused.ReusedFrom != "join" || !reused.Passed {
		t.Fatalf("reused: %+v", reused)
	}
	timing := TimingOf(rec.Lanes)
	if len(timing.Lanes) != 2 || timing.Lanes[0].FinishedAt == nil {
		t.Errorf("timing: %+v", timing)
	}
	if LanesTiming(b) == nil {
		t.Error("the joined lanes' timing is given to the report")
	}
	// A commit after the join: the run is not reused.
	put(t, work(p), map[string]string{"README.md": "# changed\n"})
	p.GitIn(work(p), "commit", "-qam", "later")
	if JoinedSuiteRun(open(t, p)) != nil {
		t.Error("a run on other code is never reused")
	}

	_, err = Join(open(t, p), hooks)
	refused(t, err, "already-joined")
}

// 0.38.1: test_build_lanes.py ResumeTest.test_a_join_refused_at_the_door_never_says_it_started.
func TestAJoinOfLanesNotDoneIsRefusedAndNeverSaysItStarted(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	_, err := Join(open(t, p), hooks)
	contains(t, refused(t, err, "lanes-not-done"), "L2")
	if _, ok := disk(t, p).Lanes.Rest["join_started_at"]; ok {
		t.Error("a join refused at the door never records its start")
	}
}

// 0.38.1: test_build_lanes.py NoDeadEndTest.test_uncommitted_changes_in_the_cell_name_both_ways_on.
func TestUncommittedChangesInTheTicketsCopyStopTheJoinAndNameBothWaysOn(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	build(t, p, "L2", "T04", map[string]string{"app/release.py": release})
	put(t, work(p), map[string]string{"README.md": "# edited\n"})
	_, err := Join(open(t, p), hooks)
	said := refused(t, err, "cell-dirty")
	contains(t, said, "commits them on feature/"+ticket)
	contains(t, said, "stash push --include-untracked")
}

// 0.38.1: test_build_lanes.py ResumeTest.test_stray_files_in_a_lane_are_set_aside_by_the_station_and_the_join_goes_on.
func TestStrayFilesInALaneAreKeptUnderARefAndTheJoinGoesOn(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	p := fixture(t)
	build(t, p, "L2", "T04", map[string]string{"app/release.py": release})
	put(t, laneWork(p, "L1"), map[string]string{"notes.txt": "scratch\n"})
	a, err := Join(open(t, p), hooks)
	if err != nil || a.Status != landing.Joined {
		t.Fatal(a, err)
	}
	if len(a.FilesSetAside) != 1 || a.FilesSetAside[0].Ref != "refs/mach/lane-files/"+ticket+"/L1/1" || !slices.Equal(a.FilesSetAside[0].Paths, []string{"notes.txt"}) {
		t.Fatalf("files set aside: %+v", a.FilesSetAside)
	}
	if p.Git("show", a.FilesSetAside[0].Ref+":notes.txt") != "scratch" {
		t.Error("the file is kept under the ref")
	}
	rec := disk(t, p)
	if d := deviation(rec, "lane-files-set-aside"); d == nil || d.Lane != "L1" {
		t.Errorf("deviation: %+v", d)
	}
	if j := joinOf(rec.Lanes); len(j.FilesSetAside) != 1 || j.FilesSetAside[0].BringBack != "" {
		t.Errorf("join record: %+v", j.FilesSetAside)
	}
}

// 0.38.1: test_build_lanes.py SharedFileTest: two lanes changed one file; the later is set aside, its tasks pending again,
// its work kept under a ref.
func TestTheLaterLaneOfASharedFileIsSetAsideAndBuiltAgainOnTheBranch(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	build(t, p, "L2", "T04", map[string]string{"app/release.py": release, "app/invite.py": "def invite(email):\n    return 'other'\n"})
	a, err := Join(open(t, p), hooks)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.SetAside) != 1 || a.SetAside[0].Lane != "L2" || a.SetAside[0].KeptAs == nil || a.SetAside[0].BringBack == "" {
		t.Fatalf("set aside: %+v", a.SetAside)
	}
	if a.Landed != 2 {
		t.Errorf("only L1 landed: %d", a.Landed)
	}
	rec := disk(t, p)
	for _, id := range []string{"T03", "T04"} {
		if task := rec.Task(id); task.Done() || !task.SetAside || task.Lane != "L2" {
			t.Errorf("%s: %+v", id, task)
		}
	}
	d := deviation(rec, "lane-set-aside")
	if d == nil {
		t.Fatal("no deviation")
	}
	contains(t, d.Detail, "it and lane L1 both changed app/invite.py")
	contains(t, d.Detail, "Nothing is lost: its work is kept under refs/mach/lanes-set-aside/"+ticket+"/L2/1")
	if entry := rec.Lanes.Entry("L2"); entry.Status != "set-aside" {
		t.Errorf("entry: %s", entry.Status)
	}
	if p.Git("rev-parse", "--verify", "-q", *a.SetAside[0].KeptAs) == "" {
		t.Error("the lane's tip is kept")
	}
	if next := open(t, p).Record.NextTask(); next == nil || next.ID != "T03" {
		t.Errorf("the set-aside lane's tasks come next: %v", next)
	}
}

// 0.38.1: test_build_lanes.py FrozenAcrossLanesTest.
func TestALaneTouchingAnotherLanesTestFileIsSetAside(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	build(t, p, "L2", "T04", map[string]string{"app/release.py": release, "tests/test_invite.py": inviteTest})
	a, err := Join(open(t, p), hooks)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.SetAside) != 1 || a.SetAside[0].Lane != "L2" || a.SetAside[0].Because[0].Why != landing.FrozenTest {
		t.Fatalf("set aside: %+v", a.SetAside)
	}
	contains(t, deviation(disk(t, p), "lane-set-aside").Detail, "a test file one of them holds")
}

// 0.38.1: test_build_lanes.py InteractionTest: every lane passes alone, the joined suite fails; J-T01 is added after the
// lanes part, in build.json and plan.md, and the deviation says so.
func TestLanesThatFailTogetherGetAFixTask(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	clash := releaseTest + "\n    def test_alone(self):\n        import os\n        self.assertFalse(os.path.exists('app/invite.py'))\n"
	build(t, p, "L2", "T04", map[string]string{"app/release.py": release, "tests/test_release.py": clash})
	a, err := Join(open(t, p), hooks)
	if err != nil {
		t.Fatal(err)
	}
	if a.Status != landing.Interaction || a.Interaction == nil || a.Interaction.Task != JoinTask || a.Suite.Passed {
		t.Fatalf("answer: %+v", a)
	}
	rec := disk(t, p)
	if rec.Suite != "red" {
		t.Errorf("suite %s", rec.Suite)
	}
	ids := rec.TaskIDs()
	if !slices.Equal(ids, []string{"T01", "T02", "T03", "T04", JoinTask, "T05"}) {
		t.Errorf("tasks: %v", ids)
	}
	if jt := rec.Task(JoinTask); jt.Kind != "impl" || jt.AddedBy != "join" || jt.Done() {
		t.Errorf("J-T01: %+v", jt)
	}
	plan := p.Read(".factory/worktrees/" + ticket + "/plan.md")
	i, j := strings.Index(plan, "T04 [impl]"), strings.Index(plan, "- [ ] J-T01 [impl] Make the lanes pass together")
	if i < 0 || j < i || j > strings.Index(plan, "T05 [docs]") {
		t.Errorf("plan.md:\n%s", plan)
	}
	d := deviation(rec, "lanes-interaction")
	if d == nil || d.Task == nil || *d.Task != JoinTask {
		t.Fatalf("deviation: %+v", d)
	}
	contains(t, d.Detail, "Every landed lane's own suite was passing at its end")
	if string(d.Rest["lanes_passed_alone"]) != "true" {
		t.Errorf("lanes_passed_alone: %s", d.Rest["lanes_passed_alone"])
	}
	if joinOf(rec.Lanes).Status != landing.Interaction || rec.Lanes.State != "joined" {
		t.Error("the lanes are joined all the same")
	}
}

// 0.38.1: test_fast_builds.py JoinTimeLimitTest.test_a_join_stopped_by_the_limit_lands_nothing_and_says_so.
func TestAJoinStoppedByTheTimeLimitLandsNothingAndSaysSo(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	p := fixture(t)
	build(t, p, "L2", "T04", map[string]string{"app/release.py": release})
	b := open(t, p)
	cmd := `python3 -c "import time; time.sleep(5)"`
	b.Record.TestCmd = &cmd
	b.Record.Whole().LimitSeconds = ptr(1)
	if err := b.Save(); err != nil {
		t.Fatal(err)
	}
	head := p.GitIn(work(p), "rev-parse", "HEAD")
	a, err := Join(open(t, p), hooks)
	said := refused(t, err, LimitCode)
	contains(t, said, "join "+ticket+" again")
	if a == nil || a.Status != landing.Refused || a.Landed != 0 {
		t.Fatalf("answer: %+v", a)
	}
	if p.GitIn(work(p), "rev-parse", "HEAD") != head {
		t.Error("nothing landed")
	}
	rec := disk(t, p)
	var refusals []JoinRefusal
	if !restGet(rec.Lanes.Rest, "join_refusals", &refusals) || len(refusals) != 1 || refusals[0].Reason != LimitCode {
		t.Errorf("join_refusals: %s", rec.Lanes.Rest["join_refusals"])
	}
	if rec.Lanes.State != "open" {
		t.Error("the lanes stay open")
	}
}

// 0.38.1: test_fast_builds.py JoinTimeLimitTest.test_a_lane_s_last_step_runs_the_whole_suite_and_the_join_counts_the_lanes_runs
// (the counting): every lane's whole-suite runs and focused runs are added to build.json's, once.
func TestTheJoinCountsTheLanesRunsOnce(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	b := open(t, p)
	before := b.Record.Whole().Runs
	l1, _ := b.Lane("L1")
	l2, _ := b.Lane("L2")
	l1.Record.WholeSuite = &core.WholeSuite{Runs: 2, SecondsTotal: 1.5}
	l2.Record.WholeSuite = &core.WholeSuite{Runs: 1, SecondsTotal: 0.5}
	l1.Record.TestTime = &core.TestTime{FocusedRuns: 3, FocusedSeconds: 0.3}
	views := map[string]*core.Build{"L1": l1, "L2": l2}
	foldLaneTestTime(b, views)
	foldLaneTestTime(b, views)
	if w := b.Record.WholeSuite; w.Runs != before+3 {
		t.Errorf("runs %d", w.Runs)
	}
	if b.Record.TestTime.FocusedRuns < 3 || !slices.Equal(b.Record.LanesFolded, []string{"L1", "L2"}) {
		t.Errorf("test time %+v, folded %v", b.Record.TestTime, b.Record.LanesFolded)
	}
}
