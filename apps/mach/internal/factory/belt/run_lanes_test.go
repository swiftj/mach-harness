package belt_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mach/internal/factory/belt"
	"mach/internal/factory/decide/explain"
	"mach/internal/station/build/core"
	"mach/internal/store"
	"mach/internal/testkit"
)

// The tests of 0.38.1's tests/test_run_lanes.py: the belt's lanes commands (lanes-start, lanes-join, lanes-hand-back) and the
// routing sheet's build-lanes step, against the real build station, from the 0.38.1 lanes-open fixture (L1 done, L2
// with T03 done and T04 open) or that fixture taken back to where `build start` left it, the lanes planned.

const (
	laneHolder = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" // the fixture's driver
	otherDrv   = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	releaseSrc = "def release():\n    return 'released'\n"
	releaseTst = "import unittest\nfrom app.release import release\n\n# AC-01 AC-02 AC-03 FR-06 FR-08 FR-09 INV-03\nclass S(unittest.TestCase):\n" +
		"    def test_release(self):\n        self.assertEqual(release(), 'released')\n"
)

type laneStep struct {
	task, step string
	files      map[string]string
}

var (
	laneL1 = []laneStep{{"T01", "red", map[string]string{"tests/test_invite.py": redTest}}, {"T02", "green", map[string]string{"app/invite.py": impl}}}
	laneL2 = []laneStep{{"T03", "red", map[string]string{"tests/test_release.py": releaseTst}}, {"T04", "green", map[string]string{"app/release.py": releaseSrc}}}
)

// lanesFixture is the lanes-open fixture with the belt's commands and the explanation's lanes line, its clock a little
// after the fixture's records were written, so its lanes are live.
func lanesFixture(t *testing.T) *testkit.Project {
	t.Helper()
	n := needs()
	n.LanesLine = explain.LanesLine
	p := on(t, testkit.Fixture(t, "lanes-open"), n)
	at := time.Date(2026, 12, 4, 13, 30, 0, 0, time.UTC)
	p.Now = func() time.Time { at = at.Add(time.Second); return at }
	return p
}

// later moves the project's clock on.
func later(p *testkit.Project, d time.Duration) {
	at := p.Now().Add(d)
	p.Now = func() time.Time { at = at.Add(time.Second); return at }
}

// lanesPlanned is the fixture taken back to where `build start` left it: the lanes planned, nothing handed out, no lane
// working copy or branch. three splits L2 in two (L2: T03, L3: T04), with T05 after the lanes as before.
func lanesPlanned(t *testing.T, three bool) *testkit.Project {
	t.Helper()
	p := lanesFixture(t)
	for _, lane := range []string{"L1", "L2"} {
		p.Git("worktree", "remove", "--force", laneDir(p, lane))
		p.Git("branch", "-D", "mach-lane/"+ticketID+"/"+lane)
		if err := os.RemoveAll(p.Path(".factory", "worktrees", ticketID, "lanes", lane)); err != nil {
			t.Fatal(err)
		}
	}
	path := p.Path(".factory", "worktrees", ticketID, "build.json")
	rec, err := core.ReadRecord(path)
	if err != nil {
		t.Fatal(err)
	}
	l := rec.Lanes
	l.State, l.Fork, l.OpenedAt, l.Batches, l.Waiting = "planned", nil, "", nil, nil
	for i := range l.Lanes {
		l.Lanes[i].Status = "planned"
	}
	if three {
		l.Lanes = []core.LaneEntry{l.Lanes[0],
			{Lane: "L2", Tasks: []string{"T03"}, Files: []string{"tests/test_release.py"}, Status: "planned", Branch: "mach-lane/" + ticketID + "/L2"},
			{Lane: "L3", Tasks: []string{"T04"}, Files: []string{"app/release.py"}, Status: "planned", Branch: "mach-lane/" + ticketID + "/L3"}}
	}
	for _, id := range []string{"T01", "T02", "T03", "T04"} {
		task := rec.Task(id)
		task.Status, task.Commit, task.FilesChanged, task.At, task.Lane, task.LaneCommit, task.RanOn, task.TestRun = "pending", nil, nil, "", "", "", "", nil
	}
	rec.TestFiles, rec.Suite = nil, "green"
	if err := store.Write(path, rec); err != nil {
		t.Fatal(err)
	}
	return p
}

func laneDir(p *testkit.Project, lane string) string {
	return p.Path(".factory", "worktrees", ticketID, "lanes", lane, "repo")
}

func laneFile(p *testkit.Project, lane string) string {
	return p.Path(".factory", "worktrees", ticketID, "lanes", lane, "lane.json")
}

func writeIn(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// buildLane does a lane's steps as its builder would: the files in the lane's working copy, then the build station's
// step for the task.
func buildLane(t *testing.T, p *testkit.Project, lane string, steps []laneStep, extra ...string) {
	t.Helper()
	for _, st := range steps {
		writeIn(t, laneDir(p, lane), st.files)
		answer(p.Mach(append([]string{"build", st.step, ticketID, st.task}, extra...)...))
	}
}

func laneHolderOf(t *testing.T, p *testkit.Project, lane string) string {
	t.Helper()
	var l struct {
		Holder string `json:"holder"`
	}
	if err := store.Read(laneFile(p, lane), &l); err != nil {
		t.Fatal(err)
	}
	return l.Holder
}

// age makes a record (a lane's state, a claim) look idle for minutes.
func age(t *testing.T, p *testkit.Project, minutes int, paths ...string) {
	t.Helper()
	old := store.Stamp(p.Now().Add(-time.Duration(minutes) * time.Minute))
	for _, path := range paths {
		m := map[string]any{}
		if err := store.Read(path, &m); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"last_step_at", "handed_at", "at", "renewed_at"} {
			if _, ok := m[key]; ok {
				m[key] = old
			}
		}
		if err := store.Write(path, m); err != nil {
			t.Fatal(err)
		}
	}
}

func laneNames(v any) []string {
	var out []string
	list, _ := v.([]any)
	for _, item := range list {
		out = append(out, s(item.(map[string]any), "lane"))
	}
	return out
}

func laneStrs(v any) []string {
	out := []string{}
	list, _ := v.([]any)
	for _, item := range list {
		out = append(out, item.(string))
	}
	return out
}

func has(t *testing.T, said, want string) {
	t.Helper()
	if !strings.Contains(said, want) {
		t.Errorf("%q does not say %q", said, want)
	}
}

// 0.38.1's tests/test_run_lanes.py DigestTest: the digest says how the lanes stand only for a build that has them.
func TestTheDigestSaysHowTheLanesStandOnlyForABuildInLanes(t *testing.T) {
	t.Parallel()
	n := needs()
	n.LanesLine = explain.LanesLine
	plain := on(t, testkit.Fixture(t, "building"), n)
	digest := answer(plain.Mach("next", ticketID))["digest"].(map[string]any)
	if _, ok := digest["lanes"]; ok {
		t.Errorf("a build without lanes has no lanes key: %v", digest)
	}
	for _, key := range []string{"where", "needs_person", "time_and_cost", "elapsed_seconds", "waiting_seconds", "cost_usd"} {
		if _, ok := digest[key]; !ok {
			t.Errorf("the digest has no %s: %v", key, digest)
		}
	}

	p := lanesPlanned(t, false)
	planned := answer(p.Mach("next", ticketID))["digest"].(map[string]any)
	has(t, s(planned, "lanes"), "planned in 2 lanes")
	answer(p.Mach("lanes-start", ticketID, "--holder", laneHolder))
	open := answer(p.Mach("next", ticketID, "--holder", laneHolder))["digest"].(map[string]any)
	has(t, s(open, "lanes"), "The build is at its lanes: 2 lanes")
}

// 0.38.1's tests/test_run_lanes.py JoinTest.test_joined: a join before every lane is done is sent back to lanes-start; once
// joined, four task commits landed and the build goes on; a second join is refused.
func TestLanesJoinedThroughTheBelt(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	p := lanesFixture(t)
	early := answer(p.Mach("lanes-join", ticketID))
	if s(early, "status") != "REFUSED" || s(early, "code") != "lanes-not-done" || s(early, "then") != "lanes-start" || early["needs"] != nil {
		t.Fatalf("early: %v", early)
	}
	buildLane(t, p, "L2", laneL2[1:])
	joined := answer(p.Mach("lanes-join", ticketID, "--holder", laneHolder))
	if s(joined, "status") != "JOINED" || s(joined, "then") != "next" || joined["landed"] != 4.0 || len(joined["set_aside"].([]any)) != 0 ||
		joined["fix_task"] != nil || joined["needs"] != nil {
		t.Fatalf("joined: %v", joined)
	}
	if s(joined, "reason") != "4 task commit(s) landed on the ticket's branch, in plan order; the whole suite passed on the joined result." {
		t.Errorf("reason: %s", s(joined, "reason"))
	}
	after := answer(p.Mach("next", ticketID, "--holder", laneHolder))
	if s(after, "action") != "build" || !strings.Contains(s(after, "agent_type"), "builder") {
		t.Errorf("after the join: %v", after)
	}
	again := answer(p.Mach("lanes-join", ticketID))
	if s(again, "status") != "REFUSED" || s(again, "code") != "already-joined" || s(again, "then") != "next" {
		t.Fatalf("again: %v", again)
	}
}

// 0.38.1's tests/test_run_lanes.py JoinTest: lanes that pass alone and fail together get a fix task the ticket's builder does
// next; a lane that changed another lane's file is set aside and its tasks built on the ticket's branch.
func TestWhatAJoinThatDidNotLandEverythingSays(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	t.Run("interaction", func(t *testing.T) {
		t.Parallel()
		p := lanesPlanned(t, false)
		answer(p.Mach("lanes-start", ticketID, "--holder", laneHolder))
		noisy := "import os\nos.environ['MACH_MODE'] = 'invite'\n\n" + impl
		buildLane(t, p, "L1", []laneStep{laneL1[0], {"T02", "green", map[string]string{"app/invite.py": noisy}}})
		buildLane(t, p, "L2", []laneStep{laneL2[0], {"T04", "green", map[string]string{"app/release.py": "import os\n\ndef release():\n    return os.environ.get('MACH_MODE', 'released')\n"}}})
		joined := answer(p.Mach("lanes-join", ticketID))
		if s(joined, "status") != "INTERACTION" || s(joined, "then") != "next" || s(joined, "fix_task") != "J-T01" || len(joined["failing"].([]any)) == 0 {
			t.Fatalf("joined: %v", joined)
		}
		has(t, s(joined, "reason"), "the lanes do not pass together")
		has(t, s(joined, "reason"), "a fix task, J-T01, was added for the ticket's builder")
		if s(answer(p.Mach("next", ticketID, "--holder", laneHolder)), "action") != "build" {
			t.Error("the ticket's builder goes on")
		}
		if got := s(answer(p.Mach("build", "next", ticketID)), "task"); got != "J-T01" {
			t.Errorf("the next task is %s", got)
		}
	})
	t.Run("set aside", func(t *testing.T) {
		t.Parallel()
		p := lanesPlanned(t, false)
		answer(p.Mach("lanes-start", ticketID, "--holder", laneHolder))
		buildLane(t, p, "L1", laneL1[:1])
		buildLane(t, p, "L1", []laneStep{{"T02", "green", map[string]string{"app/invite.py": impl, "app/util.py": "def tidy(x):\n    return x\n"}}}, "--allow-extra", "a helper")
		buildLane(t, p, "L2", laneL2[:1])
		buildLane(t, p, "L2", []laneStep{{"T04", "green", map[string]string{"app/release.py": releaseSrc, "app/util.py": "def tidy(x):\n    return x.strip()\n"}}}, "--allow-extra", "a helper")
		joined := answer(p.Mach("lanes-join", ticketID))
		aside, _ := joined["set_aside"].([]any)
		if len(aside) != 1 {
			t.Fatalf("joined: %v", joined)
		}
		item := aside[0].(map[string]any)
		if s(item, "lane") != "L2" || !slices.Equal(laneStrs(item["tasks"]), []string{"T03", "T04"}) || s(item, "kept_as") != "refs/mach/lanes-set-aside/LOCAL-001/L2/1" {
			t.Errorf("set aside: %v", item)
		}
		has(t, s(joined, "reason"), "lane L2 was set aside: it changed a file another lane changed, so its tasks (T03, T04) are built again on the ticket's branch")
		if s(answer(p.Mach("next", ticketID, "--holder", laneHolder)), "action") != "build" || s(answer(p.Mach("build", "next", ticketID)), "task") != "T03" {
			t.Error("its tasks are built on the ticket's branch")
		}
	})
}

// 0.38.1's tests/test_run_lanes.py JoinTest: a lane whose record does not match its commits, and stray files in a lane, are
// never for a person: the join goes on and says what it kept, and where.
func TestALaneTheJoinCannotTakeWholeIsNotForAPerson(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	t.Run("record not matching its commits", func(t *testing.T) {
		t.Parallel()
		p := lanesFixture(t)
		buildLane(t, p, "L2", laneL2[1:])
		rec, err := core.ReadRecord(p.Path(".factory", "worktrees", ticketID, "build.json"))
		if err != nil {
			t.Fatal(err)
		}
		side := p.Path(".factory", "side")
		p.Git("worktree", "add", "-q", "--detach", side, *rec.Lanes.Fork)
		writeIn(t, side, map[string]string{"README.md": "# Other\n"})
		p.GitIn(side, "commit", "-qam", "base elsewhere")
		writeIn(t, side, map[string]string{"README.md": "# Other, changed\n"})
		p.GitIn(side, "commit", "-qam", "change elsewhere")
		stray := strings.TrimSpace(p.GitIn(side, "rev-parse", "HEAD"))
		lane, err := core.ReadRecord(laneFile(p, "L2"))
		if err != nil {
			t.Fatal(err)
		}
		lane.Task("T04").Commit = &stray
		if err := store.Write(laneFile(p, "L2"), lane); err != nil {
			t.Fatal(err)
		}
		joined := answer(p.Mach("lanes-join", ticketID))
		if s(joined, "status") != "JOINED" || joined["needs"] != nil || s(joined, "then") != "next" || joined["landed"] != 2.0 {
			t.Fatalf("joined: %v", joined)
		}
		has(t, s(joined, "reason"), "lane L2 was set aside: its recorded commits were not one chain from the fork point, so its tasks (T03, T04) are built "+
			"again on the ticket's branch, one at a time; nothing is lost: its commits are kept under refs/mach/lanes-set-aside/LOCAL-001/L2/1")
		if s(answer(p.Mach("next", ticketID, "--holder", laneHolder)), "action") != "build" {
			t.Error("the ticket goes on in the ticket's folder")
		}
	})
	t.Run("stray files", func(t *testing.T) {
		t.Parallel()
		p := lanesFixture(t)
		buildLane(t, p, "L2", laneL2[1:])
		writeIn(t, laneDir(p, "L2"), map[string]string{"app/stray.py": "X = 1\n"})
		joined := answer(p.Mach("lanes-join", ticketID))
		if s(joined, "status") != "JOINED" || joined["needs"] != nil || s(joined, "then") != "next" || joined["landed"] != 4.0 {
			t.Fatalf("joined: %v", joined)
		}
		has(t, s(joined, "reason"), "lane L2's uncommitted files (app/stray.py) were set aside under refs/mach/lane-files/LOCAL-001/L2/1, not landed")
		files, _ := joined["files_set_aside"].([]any)
		if len(files) != 1 || s(files[0].(map[string]any), "ref") != "refs/mach/lane-files/LOCAL-001/L2/1" {
			t.Errorf("files set aside: %v", joined["files_set_aside"])
		}
	})
}

// 0.38.1's tests/test_run_lanes.py HandBackTest: a lane handed back counts as done, its tasks are built by the ticket's builder
// after the join, a second hand-back is refused back to lanes-start, and a driver whose lanes were taken over cannot
// hand one back.
func TestALaneHandedBackThroughTheBelt(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	p := lanesPlanned(t, false)
	answer(p.Mach("lanes-start", ticketID, "--holder", laneHolder))
	buildLane(t, p, "L1", laneL1)
	handed := answer(p.Mach("lanes-hand-back", ticketID, "--lane", "L2", "--reason", "it needs a file of another lane", "--holder", laneHolder))
	if s(handed, "status") != "HANDED_BACK" || s(handed, "lane") != "L2" || len(laneStrs(handed["finished"])) != 0 ||
		!slices.Equal(laneStrs(handed["handed_back"]), []string{"T03", "T04"}) || s(handed, "then") != "lanes-start" {
		t.Fatalf("handed: %v", handed)
	}
	if s(handed, "reason") != "Lane L2 was handed back to the ticket's builder: its tasks T03, T04 are built one at a time after the join." {
		t.Errorf("reason: %s", s(handed, "reason"))
	}
	found := answer(p.Mach("next", ticketID, "--holder", laneHolder))
	has(t, s(found, "reason"), "Every lane is built or handed back; the lanes are joined next")
	has(t, s(found, "reason"), "Handed back to the ticket's builder, to be built one task at a time after the join: L2.")
	var statuses []string
	for _, v := range found["lanes"].([]any) {
		statuses = append(statuses, s(v.(map[string]any), "status"))
	}
	if !slices.Equal(statuses, []string{"done", "handed-back"}) {
		t.Errorf("lanes: %v", statuses)
	}
	if got := answer(p.Mach("lanes-start", ticketID, "--holder", laneHolder)); s(got, "then") != "lanes-join" {
		t.Errorf("lanes-start: %v", got)
	}
	again := answer(p.Mach("lanes-hand-back", ticketID, "--lane", "L2", "--reason", "again"))
	if s(again, "status") != "REFUSED" || s(again, "code") != "already-handed-back" || s(again, "then") != "lanes-start" {
		t.Errorf("again: %v", again)
	}
	if got := answer(p.Mach("lanes-join", ticketID, "--holder", laneHolder)); s(got, "status") != "JOINED" {
		t.Fatalf("join: %v", got)
	}
	if s(answer(p.Mach("next", ticketID, "--holder", laneHolder)), "action") != "build" || s(answer(p.Mach("build", "next", ticketID)), "task") != "T03" {
		t.Error("the handed-back tasks are built by the ticket's builder")
	}

	q := lanesPlanned(t, false)
	answer(q.Mach("lanes-start", ticketID, "--holder", laneHolder))
	answer(q.Mach("lanes-start", ticketID, "--holder", otherDrv, "--take-over"))
	old := answer(q.Mach("lanes-hand-back", ticketID, "--lane", "L1", "--reason", "x", "--holder", laneHolder))
	if s(old, "status") != "REFUSED" || s(old, "needs") != "taken-over" {
		t.Errorf("the old driver's part stops; it is never told to wait: %v", old)
	}
}

// 0.38.1's tests/test_run_lanes.py TestCommandTest: with no test command known the build start is refused, and the routing sheet
// sends the builder back with the way forward, never a stop; once one is given nothing more is said.
func TestNoTestCommandSendsTheBuilderBackWithTheWayForward(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	p := fixture(t, "planned")
	audit(p)
	first := answer(p.Mach("next", ticketID))
	if s(first, "action") != "build" || s(first, "prompt") == "" || strings.Contains(s(first, "prompt"), "--test-cmd") {
		t.Fatalf("a build without the refusal: %v", first)
	}
	head := strings.TrimSpace(p.Git("rev-parse", "HEAD"))
	p.Record(".factory/audit-report.json", map[string]any{"timestamp": store.Stamp(p.Now()), "head": head, "readiness_tier": "Gold",
		"blockers": []string{}, "commands": map[string]any{"test": map[string]any{"command": nil}, "lint": map[string]any{"command": nil}}})
	p.Mach("build", "start", ticketID).Refused("no-test-command")
	found := answer(p.Mach("next", ticketID))
	if s(found, "action") != "build" || found["stop"] != false {
		t.Fatalf("never a stop: %v", found)
	}
	has(t, s(found, "prompt"), "start "+ticketID+" --test-cmd \"<command>\"")
	has(t, s(found, "reason"), "the builder sets one and the build carries on")
	answer(p.Mach("build", "start", ticketID, "--test-cmd", testCmd))
	if after := answer(p.Mach("next", ticketID)); strings.Contains(s(after, "prompt"), "test command") {
		t.Errorf("once given, nothing more is said: %s", s(after, "prompt"))
	}
}

// 0.38.1's tests/test_run_lanes.py TwoDriversTest: a live lane holds the ticket against a supervised driver even after the claim
// went stale; a person's driver takes live lanes over and the old builders stop; a dead lane builder is taken over by
// the next driver and resumes; an interrupted conversation carries on with its own lanes.
func TestTwoDriversAndTheLanes(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	claimPath := func(p *testkit.Project) string { return p.Path(".factory", "worktrees", ticketID, "claim.json") }
	opened := func(t *testing.T) *testkit.Project {
		p := lanesPlanned(t, false)
		if got := answer(p.Mach("next", ticketID, "--holder", laneHolder)); s(got, "action") != "build-lanes" {
			t.Fatalf("next: %v", got)
		}
		if got := answer(p.Mach("lanes-start", ticketID, "--holder", laneHolder)); s(got, "status") != "OPEN" {
			t.Fatalf("lanes-start: %v", got)
		}
		return p
	}
	supervised := func(p *testkit.Project, executions map[string]any, mine string) {
		p.Record(".factory/intake/ledger.json", map[string]any{"supervisor": map[string]any{"executions": executions}})
		p.Env["MACH_EXECUTION_ID"] = mine
	}

	t.Run("a live lane stops a supervised driver after the claim went stale", func(t *testing.T) {
		t.Parallel()
		p := opened(t)
		supervised(p, map[string]any{"x222222222222": map[string]any{"ticket_id": ticketID, "state": "started", "runner_id": "r-1"}}, "x222222222222")
		first := answer(p.Mach("next", ticketID, "--holder", otherDrv))
		if s(first, "action") != "stop" || s(first, "needs") != "worker-in-cell" {
			t.Fatalf("the claim is fresh: %v", first)
		}
		age(t, p, 91, claimPath(p))
		stopped := answer(p.Mach("next", ticketID, "--holder", otherDrv))
		other, _ := stopped["other_claim"].(map[string]any)
		if s(stopped, "action") != "stop" || s(stopped, "needs") != "worker-in-cell" || other == nil || !slices.Equal(laneStrs(other["lanes"]), []string{"L1", "L2"}) ||
			s(other, "step") != "build-lanes" {
			t.Fatalf("stopped: %v", stopped)
		}
		has(t, s(stopped, "reason"), "Another worker is building lanes L1, L2 of this ticket")
		has(t, s(stopped, "reason"), "A person who names this ticket takes them over at once.")
		if strings.Contains(flat(stopped), laneHolder) {
			t.Error("never the holder")
		}
		if got := answer(p.Mach("next", ticketID)); s(got, "needs") != "worker-in-cell" {
			t.Errorf("without a holder: %v", got)
		}
		held := answer(p.Mach("lanes-start", ticketID, "--holder", otherDrv))
		if s(held, "status") != "WAIT" || s(held, "code") != "worker-in-cell" || s(held, "needs") != "worker-in-cell" || s(held, "then") != "wait" {
			t.Errorf("lanes-start: %v", held)
		}
		if laneHolderOf(t, p, "L1") != laneHolder {
			t.Error("no lane was handed to the second driver")
		}
		if got := answer(p.Mach("lanes-join", ticketID, "--holder", otherDrv)); s(got, "needs") != "worker-in-cell" {
			t.Errorf("lanes-join: %v", got)
		}
		st := answer(p.Mach("status"))
		if !slices.Contains(laneStrs(st["being_worked_on"]), ticketID) {
			t.Errorf("status: %v", st)
		}
		for _, row := range st["tickets"].([]any) {
			if r := row.(map[string]any); s(r, "ticket_id") == ticketID {
				claim, _ := r["claim"].(map[string]any)
				if claim == nil || !slices.Equal(laneStrs(claim["lanes"]), []string{"L1", "L2"}) {
					t.Errorf("the status says lane builders are at work: %v", r)
				}
			}
		}
		delete(p.Env, "MACH_EXECUTION_ID")
		p.Env["MACH_EXECUTION_ID"] = ""
		if got := answer(p.Mach("next", ticketID, "--holder", laneHolder)); s(got, "action") != "build-lanes" {
			t.Errorf("the driver whose lanes they are carries on: %v", got)
		}
	})

	t.Run("a person's driver takes live lanes over", func(t *testing.T) {
		t.Parallel()
		p := opened(t)
		taken := answer(p.Mach("next", ticketID, "--holder", otherDrv, "--by-person"))
		said := strings.Join(laneStrs(taken["warnings"]), "\n")
		if s(taken, "action") != "build-lanes" || !strings.Contains(said, "L1, L2") || !strings.Contains(said, "taken them over") {
			t.Fatalf("taken: %v", taken)
		}
		if strings.Contains(flat(taken), laneHolder) {
			t.Error("never the holder")
		}
		got := answer(p.Mach("lanes-start", ticketID, "--holder", otherDrv))
		if !slices.Equal(laneNames(got["lanes"]), []string{"L1", "L2"}) || laneHolderOf(t, p, "L1") != otherDrv {
			t.Fatalf("lanes-start: %v", got)
		}
		msg, _ := p.Mach("build", "next", ticketID, "--lane", "L1", "--holder", laneHolder).Refused("taken-over")
		has(t, msg, "taken over")
		if got := answer(p.Mach("next", ticketID, "--holder", laneHolder)); s(got, "needs") != "taken-over" {
			t.Errorf("the old driver stops at its next step: %v", got)
		}
	})

	t.Run("a person's take-over", func(t *testing.T) {
		t.Parallel()
		p := opened(t)
		if got := answer(p.Mach("next", ticketID, "--holder", otherDrv, "--take-over")); s(got, "action") != "build-lanes" {
			t.Fatalf("next: %v", got)
		}
		got := answer(p.Mach("lanes-start", ticketID, "--holder", otherDrv, "--take-over"))
		if !slices.Equal(laneNames(got["lanes"]), []string{"L1", "L2"}) || laneHolderOf(t, p, "L2") != otherDrv {
			t.Fatalf("lanes-start: %v", got)
		}
		if got := answer(p.Mach("next", ticketID, "--holder", laneHolder)); s(got, "needs") != "taken-over" {
			t.Errorf("the first driver's part stops: %v", got)
		}
	})

	t.Run("a dead lane builder is taken over and resumes", func(t *testing.T) {
		t.Parallel()
		p := opened(t)
		buildLane(t, p, "L1", laneL1[:1])
		writeIn(t, laneDir(p, "L1"), map[string]string{"app/invite.py": "def invite(email):\n"})
		age(t, p, 91, claimPath(p), laneFile(p, "L1"), laneFile(p, "L2"))
		if got := answer(p.Mach("next", ticketID, "--holder", otherDrv)); s(got, "action") != "build-lanes" {
			t.Fatalf("idle past factory.claim_minutes, the next driver takes it: %v", got)
		}
		got := answer(p.Mach("lanes-start", ticketID, "--holder", otherDrv))
		var done []float64
		for _, l := range got["lanes"].([]any) {
			done = append(done, l.(map[string]any)["done"].(float64))
		}
		if !slices.Equal(laneNames(got["lanes"]), []string{"L1", "L2"}) || !slices.Equal(done, []float64{1, 0}) || laneHolderOf(t, p, "L1") != otherDrv {
			t.Fatalf("lanes-start: %v", got)
		}
		if task := s(answer(p.Mach("build", "next", ticketID, "--lane", "L1")), "task"); task != "T02" {
			t.Fatalf("it resumes where it stopped: %s", task)
		}
		buildLane(t, p, "L1", laneL1[1:])
		buildLane(t, p, "L2", laneL2)
		if got := answer(p.Mach("lanes-join", ticketID, "--holder", otherDrv)); s(got, "status") != "JOINED" {
			t.Fatalf("join: %v", got)
		}
	})

	t.Run("an interrupted conversation carries on with its own lanes", func(t *testing.T) {
		t.Parallel()
		p := opened(t)
		buildLane(t, p, "L2", laneL2[:1])
		if got := answer(p.Mach("next", ticketID, "--holder", laneHolder)); s(got, "action") != "build-lanes" {
			t.Fatalf("next: %v", got)
		}
		got := answer(p.Mach("lanes-start", ticketID, "--holder", laneHolder))
		var done []float64
		for _, l := range got["lanes"].([]any) {
			done = append(done, l.(map[string]any)["done"].(float64))
		}
		if !slices.Equal(laneNames(got["lanes"]), []string{"L1", "L2"}) || !slices.Equal(done, []float64{0, 1}) {
			t.Fatalf("lanes-start: %v", got)
		}
	})
}

// 0.38.1's tests/test_run_lanes.py TwoDriversTest: a supervised execution carries on its ended predecessor's lanes at once, each
// from where it stopped, and never one still running or another machine's.
func TestAnExecutionCarriesOnTheLanesOfOneThatEnded(t *testing.T) {
	t.Parallel()
	earlier := belt.ExecutionHolder("x111111111111")
	ledger := func(p *testkit.Project, mine, earlierState, runner string) {
		p.Record(".factory/intake/ledger.json", map[string]any{"supervisor": map[string]any{"executions": map[string]any{
			"x111111111111": map[string]any{"ticket_id": ticketID, "state": earlierState, "runner_id": runner},
			mine:            map[string]any{"ticket_id": ticketID, "state": "started", "runner_id": "r-1"}}}})
		p.Env["MACH_EXECUTION_ID"] = mine
	}
	start := func(t *testing.T) *testkit.Project {
		p := lanesPlanned(t, false)
		ledger(p, "x111111111111", "started", "r-1")
		if got := s(answer(p.Mach("where")), "holder"); got != earlier {
			t.Fatalf("an execution's holder is its own, the same each time: %s", got)
		}
		answer(p.Mach("lanes-start", ticketID, "--holder", earlier))
		return p
	}

	p := start(t)
	buildLane(t, p, "L1", laneL1[:1]) // then the execution was killed mid-lanes; the ledger records it as ended
	ledger(p, "x222222222222", "unknown", "r-1")
	mine := s(answer(p.Mach("where")), "holder")
	if mine != belt.ExecutionHolder("x222222222222") {
		t.Fatalf("where: %s", mine)
	}
	found := answer(p.Mach("next", ticketID, "--holder", mine))
	if s(found, "action") != "build-lanes" {
		t.Fatalf("no worker-in-cell: its predecessor is known to have ended: %v", found)
	}
	has(t, s(found, "reason"), "Carried on from this ticket's earlier Factory execution, which has ended")
	got := answer(p.Mach("lanes-start", ticketID, "--holder", mine))
	var done []float64
	for _, l := range got["lanes"].([]any) {
		done = append(done, l.(map[string]any)["done"].(float64))
	}
	if !slices.Equal(laneNames(got["lanes"]), []string{"L1", "L2"}) || !slices.Equal(done, []float64{1, 0}) {
		t.Fatalf("each from where it stopped: %v", got)
	}
	var l1 struct {
		HandedAt       string `json:"handed_at"`
		EarlierHolders []struct {
			Holder string `json:"holder"`
			Until  string `json:"until"`
			Why    string `json:"why"`
		} `json:"earlier_holders"`
	}
	if err := store.Read(laneFile(p, "L1"), &l1); err != nil {
		t.Fatal(err)
	}
	if len(l1.EarlierHolders) != 1 || l1.EarlierHolders[0].Holder != earlier || l1.EarlierHolders[0].Until != l1.HandedAt ||
		l1.EarlierHolders[0].Why != "carried on from a run known to have ended" {
		t.Errorf("earlier holders: %+v", l1)
	}

	for _, tc := range []struct{ state, runner string }{{"started", "r-1"}, {"finished", "r-2"}} {
		q := start(t)
		ledger(q, "x222222222222", tc.state, tc.runner)
		mine := s(answer(q.Mach("where")), "holder")
		if got := answer(q.Mach("next", ticketID, "--holder", mine)); s(got, "needs") != "worker-in-cell" {
			t.Errorf("%v: %v", tc, got)
		}
		if got := answer(q.Mach("lanes-start", ticketID, "--holder", mine)); s(got, "code") != "worker-in-cell" {
			t.Errorf("%v: %v", tc, got)
		}
		if laneHolderOf(t, q, "L1") != earlier {
			t.Errorf("%v: the lane was handed on", tc)
		}
	}
}

// laneDriver stands in for the belt workflow (workflows/belt.js) around the belt's commands, as 0.38.1's tests/test_run_lanes.py
// BeltLanesTest runs it with stand-in builders: one build-lanes step, every lane lanes-start lists started, lanes-start
// asked again until NONE_LEFT, a lane whose builder twice finishes no task handed back, then the join and the rest of
// the build. The stall and stop lanes are those builders: stall never gets anywhere, stop dies after one task once.
type laneDriver struct {
	t           *testing.T
	p           *testkit.Project
	stall, stop string
	stopped     bool
	stations    []string
	lanesAsked  [][]string
	asked       []string
	stalls      map[string]int
}

func (d *laneDriver) laneBuilder(lane string) bool {
	t, p := d.t, d.p
	steps := map[string]laneStep{}
	for _, st := range append(append([]laneStep{}, laneL1...), laneL2...) {
		steps[st.task] = st
	}
	steps["T05"] = laneStep{"T05", "done", map[string]string{"README.md": readme}}
	progressed, count := false, 0
	for lane != d.stall {
		got := answer(p.Mach("build", "next", ticketID, "--lane", lane, "--holder", laneHolder))
		if s(got, "status") == "LANE_DONE" {
			break
		}
		if lane == d.stop && count == 1 && !d.stopped {
			d.stopped = true
			break
		}
		st := steps[s(got, "task")]
		writeIn(t, s(got, "workdir"), st.files)
		answer(p.Mach("build", st.step, ticketID, st.task, "--holder", laneHolder))
		progressed, count = true, count+1
	}
	return progressed
}

func (d *laneDriver) cellBuilder() {
	t, p := d.t, d.p
	steps := map[string]laneStep{"T05": {"T05", "done", map[string]string{"README.md": readme}}}
	for _, st := range append(append([]laneStep{}, laneL1...), laneL2...) {
		steps[st.task] = st
	}
	for range 20 {
		got := p.Mach("build", "next", ticketID, "--holder", laneHolder)
		if got.Code != 0 {
			return
		}
		next := answer(got)
		switch s(next, "status") {
		case "LANES":
			return
		case "ALL_TASKS_DONE":
			answer(p.Mach("build", "finish", ticketID, "--holder", laneHolder))
			return
		}
		st := steps[s(next, "task")]
		writeIn(t, s(next, "workdir"), st.files)
		answer(p.Mach("build", st.step, ticketID, st.task, "--holder", laneHolder))
	}
	t.Fatal("the cell's builder did not finish")
}

func (d *laneDriver) run() {
	t, p := d.t, d.p
	d.stalls = map[string]int{}
	for range 10 {
		step := answer(p.Mach("next", ticketID, "--holder", laneHolder))
		action := s(step, "action")
		if action == "verify" || action == "stop" {
			return
		}
		d.stations = append(d.stations, action)
		switch action {
		case "build":
			d.cellBuilder()
		case "build-lanes":
			for range 10 {
				got := answer(p.Mach("lanes-start", ticketID, "--holder", laneHolder))
				d.asked = append(d.asked, "lanes-start")
				if s(got, "status") != "OPEN" {
					break
				}
				names := laneNames(got["lanes"])
				d.lanesAsked = append(d.lanesAsked, names)
				for _, item := range got["lanes"].([]any) {
					l := item.(map[string]any)
					if !strings.Contains(s(l, "prompt"), "--holder "+laneHolder) || s(l, "workdir") != laneDir(p, s(l, "lane")) {
						t.Errorf("the lane's prompt and working copy: %v", l)
					}
				}
				for _, lane := range names {
					if d.laneBuilder(lane) {
						d.stalls[lane] = 0
						continue
					}
					if d.stalls[lane]++; d.stalls[lane] == 2 {
						got := answer(p.Mach("lanes-hand-back", ticketID, "--lane", lane, "--reason", "its builder stopped twice without finishing another task", "--holder", laneHolder))
						if s(got, "status") != "HANDED_BACK" {
							t.Fatalf("hand-back: %v", got)
						}
					}
				}
			}
			if got := answer(p.Mach("lanes-join", ticketID, "--holder", laneHolder)); s(got, "status") != "JOINED" && s(got, "status") != "INTERACTION" {
				t.Fatalf("join: %v", got)
			}
		default:
			t.Fatalf("unexpected step: %v", step)
		}
	}
	t.Fatalf("not finished after %v", d.stations)
}

// 0.38.1's tests/test_run_lanes.py BeltLanesTest: a ticket in lanes driven through the belt's commands, with a stand-in for the
// belt workflow and its builders: one build-lanes step between two builds, each lane started with its station's prompt,
// a lane whose builder gets nowhere handed back, and a builder that died started again in the next batch.
func TestLanesThroughTheBelt(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	t.Run("two lanes", func(t *testing.T) {
		t.Parallel()
		p := lanesPlanned(t, false)
		d := &laneDriver{t: t, p: p}
		d.run()
		if !slices.Equal(d.stations, []string{"build-lanes", "build"}) || len(d.lanesAsked) != 1 || !slices.Equal(d.lanesAsked[0], []string{"L1", "L2"}) {
			t.Fatalf("stations %v, lanes %v", d.stations, d.lanesAsked)
		}
		if c := cellOf(t, p, ticketID); c.Stage != "built" {
			t.Fatalf("stage %s", c.Stage)
		}
		log := strings.Split(strings.TrimSpace(p.GitIn(p.Path(".factory", "worktrees", ticketID, "repo"), "log", "--format=%s", "-5")), "\n")
		for i, want := range []string{"T05", "T04", "T03", "T02", "T01"} {
			has(t, log[i], want)
		}
	})
	t.Run("a lane whose builder gets nowhere", func(t *testing.T) {
		t.Parallel()
		p := lanesPlanned(t, false)
		d := &laneDriver{t: t, p: p, stall: "L2"}
		d.run()
		if !slices.Equal(d.stations, []string{"build-lanes", "build"}) || len(d.lanesAsked) != 2 {
			t.Fatalf("stations %v, lanes %v", d.stations, d.lanesAsked)
		}
		rec, err := core.ReadRecord(p.Path(".factory", "worktrees", ticketID, "build.json"))
		if err != nil {
			t.Fatal(err)
		}
		var statuses, kinds []string
		for _, e := range rec.Lanes.Lanes {
			statuses = append(statuses, e.Status)
		}
		for _, dv := range rec.Deviations {
			kinds = append(kinds, dv.Type)
		}
		if !slices.Equal(statuses, []string{"joined", "handed-back"}) || !slices.Contains(kinds, "lane-handed-back") {
			t.Errorf("lanes %v, deviations %v", statuses, kinds)
		}
		if c := cellOf(t, p, ticketID); c.Stage != "built" {
			t.Fatalf("the ticket's builder built L2's tasks after the join: stage %s", c.Stage)
		}
	})
	t.Run("batches and a builder that died", func(t *testing.T) {
		t.Parallel()
		p := lanesPlanned(t, true)
		writeIn(t, p.Path(".factory"), map[string]string{"config.json": `{"factory": {"max_builders": 2}}`})
		d := &laneDriver{t: t, p: p, stop: "L1"}
		d.run()
		if !slices.Equal(d.stations, []string{"build-lanes", "build"}) {
			t.Fatalf("one build-lanes step, however many batches: %v", d.stations)
		}
		var all []string
		for _, batch := range d.lanesAsked {
			if len(batch) > 2 {
				t.Errorf("more builders than the free places: %v", batch)
			}
			all = append(all, batch...)
		}
		if !slices.Equal(all, []string{"L1", "L2", "L1", "L3"}) {
			t.Errorf("lanes started: %v", d.lanesAsked)
		}
		if c := cellOf(t, p, ticketID); c.Stage != "built" {
			t.Fatalf("stage %s", c.Stage)
		}
	})
}
