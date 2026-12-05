package record_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mach/internal/cli"
	"mach/internal/station/build"
	"mach/internal/station/build/core"
	"mach/internal/station/merge/record"
	"mach/internal/store"
	"mach/internal/testkit"
)

// The tests of 0.38.1's tests/test_readers_lanes.py ChangeRecordTest: the change record of a ticket built in lanes, each built
// through the real build station from the 0.38.1 lanes-open fixture (L1 done; L2 with T03 done and T04 open) or that
// fixture taken back to where `build start` left it.

const (
	ticket     = "LOCAL-001"
	laneHolder = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	redTest    = "import unittest\nfrom app.invite import invite\n\n# Proves FR-01 FR-02 FR-03 FR-04 FR-05 FR-07 INV-01 INV-02 INV-04\nclass T(unittest.TestCase):\n    def test_invite(self):\n        self.assertEqual(invite('a@example.com'), 'sent')\n"
	impl       = "def invite(email):\n    return 'sent'\n"
	releaseTst = "import unittest\nfrom app.release import release\n\n# AC-01 AC-02 AC-03 FR-06 FR-08 FR-09 INV-03\nclass S(unittest.TestCase):\n" +
		"    def test_release(self):\n        self.assertEqual(release(), 'released')\n"
	releaseSrc = "def release():\n    return 'released'\n"
	readme     = "# Sample\n\nAdmins can invite teammates.\n"
)

type scene struct {
	*testkit.Project
	t    *testing.T
	root string
}

// lanesScene is the lanes-open fixture with the build station's commands; planned takes it back to the lanes planned.
func lanesScene(t *testing.T, planned bool) *scene {
	t.Helper()
	p := testkit.Fixture(t, "lanes-open")
	p.Root = &cli.Command{Name: "mach", Sub: build.Commands(build.Needs{})}
	at := time.Date(2026, 12, 4, 13, 30, 0, 0, time.UTC)
	p.Now = func() time.Time { at = at.Add(time.Second); return at }
	sc := &scene{Project: p, t: t, root: p.Path(".factory", "worktrees", ticket)}
	if !planned {
		return sc
	}
	for _, lane := range []string{"L1", "L2"} {
		p.Git("worktree", "remove", "--force", sc.lane(lane))
		p.Git("branch", "-D", "mach-lane/"+ticket+"/"+lane)
		if err := os.RemoveAll(filepath.Join(sc.root, "lanes", lane)); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(sc.root, "build.json")
	rec, err := core.ReadRecord(path)
	if err != nil {
		t.Fatal(err)
	}
	l := rec.Lanes
	l.State, l.Fork, l.OpenedAt, l.Batches, l.Waiting = "planned", nil, "", nil, nil
	for i := range l.Lanes {
		l.Lanes[i].Status = "planned"
	}
	if err := store.Write(path, rec); err != nil {
		t.Fatal(err)
	}
	return sc
}

func (sc *scene) lane(name string) string { return filepath.Join(sc.root, "lanes", name, "repo") }
func (sc *scene) work() string            { return filepath.Join(sc.root, "repo") }

// do writes files in dir and runs the build station's step for the task.
func (sc *scene) do(dir, step, task string, files map[string]string, extra ...string) map[string]any {
	sc.t.Helper()
	for name, text := range files {
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			sc.t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			sc.t.Fatal(err)
		}
	}
	return sc.ok(append([]string{step, ticket, task}, extra...)...)
}

func (sc *scene) ok(args ...string) map[string]any {
	sc.t.Helper()
	m := map[string]any{}
	sc.Mach(append([]string{"build"}, args...)...).OK().Into(&m)
	return m
}

func (sc *scene) open() {
	sc.t.Helper()
	if got := sc.ok("lanes-open", ticket, "--holder", laneHolder); got["status"] != "OPEN" {
		sc.t.Fatalf("lanes-open: %v", got)
	}
}

func (sc *scene) finishT05() {
	sc.t.Helper()
	sc.do(sc.work(), "done", "T05", map[string]string{"README.md": readme})
	sc.ok("finish", ticket)
}

func (sc *scene) render() string {
	sc.t.Helper()
	head := strings.Repeat("a", 40)
	return record.Render(record.Input{Root: sc.root, Ticket: ticket, Cell: record.Load(filepath.Join(sc.root, "cell.json")),
		Commits: record.Commits{Approved: head, Base: head}})
}

func (sc *scene) report() map[string]any {
	sc.t.Helper()
	m := map[string]any{}
	if err := store.Read(filepath.Join(sc.root, "build-report.json"), &m); err != nil {
		sc.t.Fatal(err)
	}
	return m
}

func (sc *scene) editReport(change func(map[string]any)) {
	sc.t.Helper()
	m := sc.report()
	change(m)
	if err := store.Write(filepath.Join(sc.root, "build-report.json"), m); err != nil {
		sc.t.Fatal(err)
	}
}

func finishedInTwoLanes(t *testing.T) *scene {
	sc := lanesScene(t, false)
	sc.do(sc.lane("L2"), "green", "T04", map[string]string{"app/release.py": releaseSrc})
	sc.ok("join", ticket)
	sc.finishT05()
	return sc
}

func joinedWithAnInteraction(t *testing.T, finish bool) *scene {
	sc := lanesScene(t, true)
	sc.open()
	sc.do(sc.lane("L1"), "red", "T01", map[string]string{"tests/test_invite.py": redTest})
	sc.do(sc.lane("L1"), "green", "T02", map[string]string{"app/invite.py": "import os\nos.environ['MACH_MODE'] = 'invite'\n\n" + impl})
	sc.do(sc.lane("L2"), "red", "T03", map[string]string{"tests/test_release.py": releaseTst})
	sc.do(sc.lane("L2"), "green", "T04", map[string]string{"app/release.py": "import os\n\ndef release():\n    return os.environ.get('MACH_MODE', 'released')\n"})
	if got := sc.ok("join", ticket); got["status"] != "INTERACTION" {
		t.Fatalf("join: %v", got)
	}
	if finish {
		sc.do(sc.work(), "green", "J-T01", map[string]string{"app/invite.py": impl})
		sc.finishT05()
	}
	return sc
}

// finishedAfterAHandBack: L2 handed back with T03 done, joined (T03's test waits for T04), then T04 and the fix task
// on the ticket's branch.
func finishedAfterAHandBack(t *testing.T) *scene {
	sc := lanesScene(t, false)
	sc.ok("hand-back", ticket, "--lane", "L2", "--reason", "T04 needs app/invite.py, which L1 owns")
	if got := sc.ok("join", ticket); got["status"] != "INTERACTION" {
		t.Fatalf("join: %v", got)
	}
	sc.do(sc.work(), "green", "T04", map[string]string{"app/release.py": releaseSrc})
	sc.ok("green", ticket, "J-T01", "--already-done", "T04 made the whole suite pass")
	sc.finishT05()
	return sc
}

func says(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("the record does not say %q", want)
		}
	}
}

func saysNot(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if strings.Contains(text, want) {
			t.Errorf("the record says %q", want)
		}
	}
}

// 0.38.1's tests/test_readers_lanes.py ChangeRecordTest.test_two_lanes_joined: the lanes, what each held, the join, the time,
// nothing set aside; the same files give the same record.
func TestTheChangeRecordOfABuildInTwoLanes(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	sc := finishedInTwoLanes(t)
	text := sc.render()
	lanes := sc.report()["lanes"].(map[string]any)
	join := lanes["join"].(map[string]any)
	says(t, text, "Built in 2 lanes at the same time, each in its own worktree from commit `"+lanes["fork"].(string)+"`, then joined onto the ticket's "+
		"branch, one commit per task in the plan's order, ending at commit `"+join["tip"].(string)+"`.")
	for _, line := range []string{"- Lane L1 held T01, T02.", "- Lane L2 held T03, T04.", "- After the lanes, on the ticket's branch: T05.",
		"- The whole test suite on the joined result: passed."} {
		says(t, text, line+"\n")
	}
	says(t, text, "- Time: the lanes took ", " of wall time, and their own times add up to ", ". The whole build took ",
		"A summed time is not what a build one task at a time would have taken; that build was not run.",
		"Overrides the builder recorded, each with its reason:\n\n- None.")
	saysNot(t, text, "set aside", "- Time: the lanes took not recorded")
	if strings.Index(text, "Built in 2 lanes") > strings.Index(text, "Overrides the builder recorded") {
		t.Error("the lanes are said before the overrides")
	}
	if sc.render() != text {
		t.Error("the same files give the same record")
	}

	// Times not recorded are said so.
	sc.editReport(func(r map[string]any) {
		timing := r["timing"].(map[string]any)
		timing["lanes"], timing["elapsed_seconds"], timing["steps"] = map[string]any{}, nil, []any{}
	})
	says(t, sc.render(), "- Time: the lanes took not recorded of wall time, and their own times add up to not recorded. The whole build took "+
		"not recorded from start to finish, and its tasks' recorded times add up to not recorded.")

	// A deviation the record does not know is shown with its words, made inert.
	sc.editReport(func(r map[string]any) {
		r["deviations"] = append(r["deviations"].([]any),
			map[string]any{"task": nil, "type": "test-command-changed", "by": "build station", "detail": "From `make test` to `make check`: the suite moved. @octocat #3"},
			map[string]any{"task": "T04", "type": "tasks-handed-back", "lane": "L2", "detail": "T04 went back to the ticket's builder."})
	})
	text = sc.render()
	says(t, text, "- no task, test-command-changed, recorded by the build station: From 'make test' to 'make check': the suite moved. @​octocat #​3",
		"- T04 (lane L2), tasks-handed-back: T04 went back to the ticket's builder.")
}

// 0.38.1's tests/test_readers_lanes.py ChangeRecordTest.test_a_lane_set_aside: the lane set aside, why, and that its tasks were
// built again on the ticket's branch; the builder's override and the station's own record listed with their reasons.
func TestTheChangeRecordOfALaneSetAside(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	sc := lanesScene(t, true)
	sc.open()
	sc.do(sc.lane("L1"), "red", "T01", map[string]string{"tests/test_invite.py": redTest})
	sc.do(sc.lane("L1"), "green", "T02", map[string]string{"app/invite.py": impl, "app/util.py": "def tidy(x):\n    return x\n"}, "--allow-extra", "a helper both lanes need")
	sc.do(sc.lane("L2"), "red", "T03", map[string]string{"tests/test_release.py": releaseTst})
	sc.do(sc.lane("L2"), "green", "T04", map[string]string{"app/release.py": releaseSrc, "app/util.py": "def tidy(x):\n    return x.strip()\n"}, "--allow-extra", "a helper")
	sc.ok("join", ticket)
	sc.do(sc.work(), "red", "T03", map[string]string{"tests/test_release.py": releaseTst})
	sc.do(sc.work(), "green", "T04", map[string]string{"app/release.py": releaseSrc})
	sc.finishT05()
	text := sc.render()
	says(t, text, "- Lane L2 held T03, T04. It was set aside at the join (it and lane L1 both changed app/util.py), so its commits were not "+
		"landed; its tasks were then built again one at a time on the ticket's branch, after the join.",
		"Overrides the builder recorded, and what the build station recorded itself, each with its reason:",
		"- T02 (lane L1), files-outside-plan: app/util.py: a helper both lanes need",
		"- no task, lane-set-aside, recorded by the build station: Lane L2 was set aside:")
	if record.ReadFacts(text) == nil {
		t.Error("the facts for release qualification are read from the record")
	}
}

// 0.38.1's tests/test_readers_lanes.py ChangeRecordTest: a failure only the joined result showed, the fix task that made the
// lanes pass together, and a fix task not done.
func TestTheChangeRecordOfLanesThatFailedTogether(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	sc := joinedWithAnInteraction(t, true)
	text := sc.render()
	var fix string
	for _, task := range sc.report()["tasks"].([]any) {
		if m := task.(map[string]any); m["id"] == "J-T01" {
			fix, _ = m["commit"].(string)
		}
	}
	says(t, text, "- The whole test suite on the joined result: failed.", "- The whole suite failed on the joined result: test_release.S.test_release",
		". It held the work of lanes L1 and L2. ", "The build station added J-T01, which made them pass together, at commit `"+fix+"`.",
		"- J-T01, lanes-interaction, recorded by the build station: Every landed lane's own suite was passing at its end")
	if before, _, _ := strings.Cut(text, "Overrides the builder recorded"); strings.Contains(before, "Every lane passed its own suite, but") {
		t.Error("the record's own words claim only what was recorded")
	}
	sc.editReport(func(r map[string]any) {
		for _, task := range r["tasks"].([]any) {
			if m := task.(map[string]any); m["id"] == "J-T01" {
				m["status"] = "pending"
			}
		}
	})
	says(t, sc.render(), "The build station added J-T01 to make them pass together; it is pending.")
}

// 0.38.1's tests/test_readers_lanes.py ChangeRecordTest: a lane handed back is named with its reason and where each of its tasks
// was built; a report from before handed_back was recorded on the lane is read from the deviations.
func TestTheChangeRecordOfALaneHandedBack(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	sc := finishedAfterAHandBack(t)
	text := sc.render()
	says(t, text, "- Lane L2 held T03, T04. It was handed back to the ticket's builder before it finished, because \"T04 needs app/invite.py, which L1 owns\": "+
		"T03 landed from the lane at the join, and T04 was then built on the ticket's branch, one at a time, after the join.",
		"- Lane L1 held T01, T02.\n", "- The whole suite failed on the joined result: ",
		". It held the work of lane L1 and what lane L2 finished before it was handed back (T03). ", "- no task (lane L2), lane-handed-back:")
	saysNot(t, text, "Every lane passed its own suite")

	sc.editReport(func(r map[string]any) {
		for _, task := range r["tasks"].([]any) {
			if m := task.(map[string]any); m["id"] == "T04" {
				m["status"] = "pending"
			}
		}
		for _, lane := range r["lanes"].(map[string]any)["lanes"].([]any) {
			delete(lane.(map[string]any), "handed_back") // only the deviations say it now
		}
	})
	says(t, sc.render(), "It was handed back to the ticket's builder before it finished, because \"T04 needs app/invite.py, which L1 owns\": T03 landed from the "+
		"lane at the join, and T04 is to be built on the ticket's branch after the join; it is pending.")
}

// 0.38.1's tests/test_readers_lanes.py ChangeRecordTest.test_a_command_set_during_the_build_is_named_with_old_new_reason_and_when.
func TestTheChangeRecordNamesACommandSetDuringTheBuild(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	sc := lanesScene(t, true)
	rec, err := core.ReadRecord(filepath.Join(sc.root, "build.json"))
	if err != nil {
		t.Fatal(err)
	}
	old := *rec.TestCmd
	newCmd := old + " -b"
	sc.ok("set-commands", ticket, "--test-cmd", newCmd, "--reason", "the project's tests say more with -b")
	sc.open()
	sc.do(sc.lane("L1"), "red", "T01", map[string]string{"tests/test_invite.py": redTest})
	sc.do(sc.lane("L1"), "green", "T02", map[string]string{"app/invite.py": impl})
	sc.do(sc.lane("L2"), "red", "T03", map[string]string{"tests/test_release.py": releaseTst})
	sc.do(sc.lane("L2"), "green", "T04", map[string]string{"app/release.py": releaseSrc})
	sc.ok("join", ticket)
	sc.finishT05()
	sc.editReport(func(r map[string]any) {
		r["deviations"] = append(r["deviations"].([]any), map[string]any{"task": nil, "type": "lint-command-set",
			"detail": "The lint command was set while building (first build): null -> \"ruff check\". Reason: lint", "command": "lint", "old": nil,
			"new": "ruff check", "reason": "the project lints with ruff", "during": "first build", "at": "2026-11-24T10:00:00Z"})
	})
	var at string
	for _, d := range sc.report()["deviations"].([]any) {
		if m := d.(map[string]any); m["type"] == "test-command-set" {
			at, _ = m["at"].(string)
		}
	}
	text := sc.render()
	says(t, text, "Commands set or changed during the build, as recorded:\n\n",
		"- The test command was changed at "+at+" (lanes planned): it was \""+old+"\", and is now \""+newCmd+"\". Reason: the project's tests say more with -b.",
		"- The lint command was set at 2026-11-24T10:00:00Z (first build): there was none before, and it is now \"ruff check\". Reason: the project lints with ruff.")
	if strings.Index(text, "Commands set or changed") > strings.Index(text, "Overrides the builder recorded") {
		t.Error("the commands are said before the overrides")
	}
}

// 0.38.1's tests/test_readers_lanes.py ChangeRecordTest.test_lanes_planned_but_not_run.
func TestTheChangeRecordOfLanesPlannedButNotRun(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	sc := lanesScene(t, true)
	if got := sc.ok("lanes-open", ticket, "--holder", laneHolder, "--grant", "1"); got["status"] != "SEQUENTIAL" {
		t.Fatalf("lanes-open: %v", got)
	}
	sc.do(sc.work(), "red", "T01", map[string]string{"tests/test_invite.py": redTest})
	sc.do(sc.work(), "green", "T02", map[string]string{"app/invite.py": impl})
	sc.do(sc.work(), "red", "T03", map[string]string{"tests/test_release.py": releaseTst})
	sc.do(sc.work(), "green", "T04", map[string]string{"app/release.py": releaseSrc})
	sc.finishT05()
	says(t, sc.render(), "Lanes were planned for this build but did not run: Only 1 builder(s) may run for this ticket now",
		"It was built one task at a time on the ticket's branch.")
}

// 0.38.1's tests/test_readers_lanes.py RecordOfAPlainBuildTest: the 0.38.1 ticket built one task at a time (the built fixture)
// gives a change record with no word of lanes, and the same files give the same record. (RecordWithoutLanesTest, the
// merge fixture with every round, is TestThe0381ApprovedTicketMergesAsTheMergedFixtureRecords in internal/station/merge.)
func TestTheChangeRecordOfABuildOneTaskAtATimeSaysNothingOfLanes(t *testing.T) {
	t.Parallel()
	p := testkit.Fixture(t, "built")
	sc := &scene{Project: p, t: t, root: p.Path(".factory", "worktrees", ticket)}
	if _, err := os.Stat(filepath.Join(sc.root, "build-report.json")); err != nil {
		t.Fatalf("the built fixture has no build report: %v", err)
	}
	text := sc.render()
	says(t, text, "Overrides the builder recorded")
	saysNot(t, text, "lane", "Lane", "Built in ", "Lanes were planned", "joined result")
	if sc.render() != text {
		t.Error("the same files give the same record")
	}
}
