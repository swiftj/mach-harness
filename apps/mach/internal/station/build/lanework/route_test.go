package lanework

import (
	"context"
	"encoding/json/jsontext"
	"slices"
	"strings"
	"testing"

	"mach/internal/config"
	"mach/internal/station/build/core"
	"mach/internal/station/build/landing"
	"mach/internal/station/build/report"
	"mach/internal/store"
	"mach/internal/testkit"
	workpkg "mach/internal/work"
)

// 0.38.1: test_build_lanes.py LaneGatesTest (where a step works) and TwoLanesTest: a task's step works in its lane's
// view while the lanes are open; a step in the ticket's own working copy is refused then; a lane's task before the
// lanes open is refused with what to do.
func TestRouteSendsEachTaskToWhereItIsBuilt(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	b := open(t, p)
	if LaneOf(b, "T04") != "L2" || LaneOf(b, "T05") != "" {
		t.Error("lane of")
	}
	view, err := Route(b, "T04", holder, "green", hooks)
	if err != nil || view.Kind != core.LaneBuild || view.LaneName != "L2" || view.Work() != laneWork(p, "L2") {
		t.Fatalf("T04 is built in L2: %v %v", view, err)
	}
	if laneRecord(t, p, "L2").LastStepAt == "2026-12-04T13:27:38+00:00" {
		t.Error("a lane's step records that the lane is alive")
	}
	_, err = Route(open(t, p), "T05", "", "done", hooks)
	said := refused(t, err, "lanes-open")
	contains(t, said, "mach build next "+ticket+" --lane <L>")
	if view, err := Route(open(t, p), "T99", "", "done", hooks); err != nil || view.Kind != core.TicketBuild {
		t.Error("an unknown task is left to the step to refuse")
	}
	if view, err := Route(view, "T03", "", "red", hooks); err != nil || view.LaneName != "L2" {
		t.Error("a lane's own view stays")
	}

	q := planned(t, false)
	_, err = Route(open(t, q), "T01", "", "red", hooks)
	contains(t, refused(t, err, "lanes-not-open"), LanesNext)
	if view, err := Route(open(t, q), "T03", "", "red", hooks); err != nil || view.Kind != core.TicketBuild {
		t.Error("only the next task is refused before the lanes open")
	}
}

// 0.38.1: build.py open_lane's refusals.
func TestOpenLaneRefusals(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	_, err := OpenLane(open(t, p), "L9", "", "next", hooks)
	contains(t, refused(t, err, "unknown-lane"), "L1, L2")
	q := planned(t, false)
	_, err = OpenLane(open(t, q), "L1", "", "next", hooks)
	refused(t, err, "lane-not-open")
	r := testkit.Fixture(t, "building")
	b, _ := core.OpenIn(context.Background(), r.Dir, ticket, core.Options{Now: r.Now})
	_, err = OpenLane(b, "L1", "", "next", hooks)
	refused(t, err, "no-lanes")
	if view, err := Route(b, "T03", "", "red", hooks); err != nil || view != b {
		t.Error("a build without lanes is its own place")
	}
}

// 0.38.1: build.py lane_next.
func TestALanesNextTaskAndLaneDone(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	h := hooks
	h.BriefPath = func(b *core.Build) string { return b.File("build-brief.md") }
	h.SpecExcerpt = func(b *core.Build, ids []string) any { return ids }
	a, err := LaneNext(open(t, p), "L2", holder, h)
	if err != nil {
		t.Fatal(err)
	}
	if a.Task != "T04" || a.CompleteWith != "green" || a.Progress != "1 of 2 done in lane L2" || a.Workdir != laneWork(p, "L2") || a.Brief == nil {
		t.Errorf("next: %+v", a)
	}
	if ids, _ := a.Spec.([]string); !slices.Equal(ids, []string{"FR-06", "FR-08"}) {
		t.Errorf("spec: %v", a.Spec)
	}
	done, err := LaneNext(open(t, p), "L1", holder, hooks)
	if err != nil || done.Status != "LANE_DONE" || done.Next != core.LaneDoneNext {
		t.Errorf("L1: %+v %v", done, err)
	}
	contains(t, done.Words(), "Lane L1 is done")
}

// 0.38.1: test_build_lanes.py HandBackTest.
func TestALaneThatCannotFinishHandsItsTasksBackAndNothingIsLost(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	_, err := HandBack(open(t, p), HandBackFlags{Lane: "L2"})
	refused(t, err, "no-reason")
	_, err = HandBack(open(t, p), HandBackFlags{Lane: "L2", Reason: "x", Holder: another})
	refused(t, err, "lane-taken-over")
	_, err = HandBack(open(t, p), HandBackFlags{Lane: "L1", Reason: "x"})
	refused(t, err, "lane-done")
	a, err := HandBack(open(t, p), HandBackFlags{Lane: "L2", Reason: "  It needs  app/invite.py,\nwhich lane L1 owns. ", Holder: holder})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(a.Finished, []string{"T03"}) || !slices.Equal(a.HandedBack, []string{"T04"}) {
		t.Fatalf("answer: %+v", a)
	}
	contains(t, a.Next, "Every lane is done or handed back: "+open(t, p).Command()+" join "+ticket)
	rec := disk(t, p)
	hb := handedBackOf(rec.Lanes.Entry("L2"))
	if rec.Lanes.Entry("L2").Status != "handed-back" || hb == nil || hb.Reason != "It needs app/invite.py, which lane L1 owns." || *hb.SuiteThen != "red" {
		t.Fatalf("entry: %+v", hb)
	}
	if d := deviation(rec, "lane-handed-back"); d == nil || d.Lane != "L2" {
		t.Errorf("deviation: %+v", d)
	}
	_, err = OpenLane(open(t, p), "L2", holder, "green", hooks)
	refused(t, err, "lane-handed-back")
	_, err = HandBack(open(t, p), HandBackFlags{Lane: "L2", Reason: "again"})
	refused(t, err, "already-handed-back")

	// T03's test needs T04's code, so the joined suite fails until T04 is built; the join says the handed-back task comes first.
	j, err := Join(open(t, p), hooks)
	if err != nil || j.Status != landing.Interaction || j.Landed != 3 {
		t.Fatalf("join: %+v %v", j, err)
	}
	contains(t, deviation(disk(t, p), "lanes-interaction").Detail, "Tasks handed back to the ticket's builder (T04) come before J-T01")
	if len(j.HandedBack) != 1 || !slices.Equal(j.HandedBack[0].Tasks, []string{"T04"}) {
		t.Errorf("handed back: %+v", j.HandedBack)
	}
	rec = disk(t, p)
	if t3, t4 := rec.Task("T03"), rec.Task("T04"); !t3.Done() || t4.Done() || !t4.HandedBack {
		t.Errorf("T03 %+v, T04 %+v", t3, t4)
	}
	if next := rec.NextTask(); next.ID != "T04" {
		t.Errorf("the handed-back task comes next: %s", next.ID)
	}
	if hb := handedBackOf(rec.Lanes.Entry("L2")); !slices.Equal(hb.BuiltInCell, []string{"T04"}) || rec.Lanes.Entry("L2").Status != "handed-back" {
		t.Errorf("entry after the join: %+v", hb)
	}
	if deviation(rec, "lane-handed-back-joined") == nil {
		t.Error("the join says what happens to them")
	}
}

// 0.38.1: test_build_lanes.py HandBackTest.test_a_lane_with_nothing_finished_is_handed_back_whole and
// test_before_the_lanes_open_the_refusal_names_the_way_to_build_in_order.
func TestHandBackBeforeAnythingIsBuilt(t *testing.T) {
	t.Parallel()
	p := planned(t, false)
	_, err := HandBack(open(t, p), HandBackFlags{Lane: "L1", Reason: "x"})
	contains(t, refused(t, err, "lanes-not-open"), "--grant 1")
	if _, err := LanesOpen(open(t, p), LanesOpenFlags{Holder: holder}, hooks); err != nil {
		t.Fatal(err)
	}
	a, err := HandBack(open(t, p), HandBackFlags{Lane: "L2", Reason: "It cannot start."})
	if err != nil || len(a.Finished) != 0 || !slices.Equal(a.HandedBack, []string{"T03", "T04"}) {
		t.Fatalf("answer: %+v %v", a, err)
	}
	contains(t, a.Next, "A lane builder stops here and reports")
}

// 0.38.1: test_build_lanes.py NoDeadEndTest: a step killed between its commit and its record is recovered by the next
// call in the lane, or by the line; a commit that is not the station's own is never recorded for a task, and never
// blocks.
func TestAStepKilledBetweenItsCommitAndItsRecordIsRecovered(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	b := open(t, p)
	lane, _ := b.Lane("L2")
	put(t, laneWork(p, "L2"), map[string]string{"app/release.py": release})
	commit, err := lane.Commit([]string{"app/release.py"}, lane.TaskMessage(lane.Record.Task("T04")))
	if err != nil {
		t.Fatal(err)
	}
	view, err := OpenLane(open(t, p), "L2", holder, "green", hooks)
	if err != nil {
		t.Fatal(err)
	}
	if view.Recovered == nil || view.Recovered.ID != "T04" {
		t.Fatalf("recovered: %+v", view.Recovered)
	}
	rec := laneRecord(t, p, "L2")
	task := rec.Task("T04")
	if !task.Done() || *task.Commit != commit || task.LaneCommit != commit || rec.Suite != "green" || rec.Status != "done" || len(task.Recovered) == 0 {
		t.Errorf("T04: %+v", task)
	}
	if d := deviation(rec, "step-recovered"); d == nil || d.Commit != commit || d.Lane != "L2" {
		t.Errorf("deviation: %+v", d)
	}
	if !strings.Contains(p.Read(".factory/worktrees/"+ticket+"/plan.md"), "- [ ] T04") {
		t.Error("a lane never ticks plan.md")
	}
	if !strings.Contains(p.Read(".factory/worktrees/"+ticket+"/lifecycle.jsonl"), `"step-recovered"`) {
		t.Error("the gate event is recorded")
	}

	// A commit that is not the station's: left as it is.
	q := fixture(t)
	put(t, laneWork(q, "L2"), map[string]string{"app/release.py": release})
	q.GitIn(laneWork(q, "L2"), "add", "-A")
	q.GitIn(laneWork(q, "L2"), "commit", "-qm", "my own work")
	view, err = OpenLane(open(t, q), "L2", holder, "green", hooks)
	if err != nil || view.Recovered != nil || laneRecord(t, q, "L2").Task("T04").Done() {
		t.Errorf("a commit that is not the station's is never recorded: %v %v", view.Recovered, err)
	}
}

// 0.38.1: test_build_lanes.py NoDeadEndTest.test_a_build_one_task_at_a_time_killed_between_its_commit_and_its_record.
func TestRecoveryOnTheTicketsOwnBranch(t *testing.T) {
	t.Parallel()
	p := testkit.Fixture(t, "building")
	b, _ := core.OpenIn(context.Background(), p.Dir, ticket, core.Options{Now: p.Now})
	put(t, work(p), map[string]string{"tests/test_scenarios.py": releaseTest})
	commit, err := b.Commit([]string{"tests/test_scenarios.py"}, b.TaskMessage(b.Record.Task("T03")))
	if err != nil {
		t.Fatal(err)
	}
	task, err := RecoverInterrupted(b, "next")
	if err != nil || task == nil || task.ID != "T03" {
		t.Fatalf("recovered: %v %v", task, err)
	}
	rec := disk(t, p)
	if !rec.Task("T03").Done() || *rec.Task("T03").Commit != commit || rec.Suite != "red" || !slices.Contains(rec.TestFiles, "tests/test_scenarios.py") {
		t.Errorf("record: %+v", rec.Task("T03"))
	}
	if !strings.Contains(p.Read(".factory/worktrees/"+ticket+"/plan.md"), "- [x] T03") {
		t.Error("the ticket's own build ticks plan.md")
	}
	if again, _ := RecoverInterrupted(open(t, p), "next"); again != nil {
		t.Error("recovered once")
	}
}

// 0.38.1: test_build_lanes.py NoDeadEndTest.test_a_commit_made_in_the_cell_while_the_lanes_were_open_is_kept_and_the_lanes_land_on_it
// and test_a_cell_commit_touching_a_lanes_file_sets_that_lane_aside_and_it_is_built_on_top.
func TestACommitOnTheTicketsBranchWhileTheLanesWereOpenIsKept(t *testing.T) {
	t.Parallel()
	for _, touching := range []bool{false, true} {
		p := fixture(t)
		build(t, p, "L2", "T04", map[string]string{"app/release.py": release})
		file := "NOTES.md"
		if touching {
			file = "app/release.py"
		}
		put(t, work(p), map[string]string{file: "# by a person\n"})
		p.GitIn(work(p), "add", "-A")
		p.GitIn(work(p), "commit", "-qm", "a person's commit")
		a, err := Join(open(t, p), hooks)
		if err != nil {
			t.Fatal(err)
		}
		if a.MovedBranch == nil || len(a.MovedBranch.Commits) != 1 {
			t.Fatalf("moved: %+v", a)
		}
		d := deviation(disk(t, p), "lanes-landed-on-moved-branch")
		if d == nil {
			t.Fatal("no deviation")
		}
		if touching {
			if len(a.SetAside) != 1 || a.SetAside[0].Lane != "L2" {
				t.Errorf("set aside: %+v", a.SetAside)
			}
			contains(t, d.Detail, "Lane(s) L2 changed a file those commits changed")
		} else {
			contains(t, d.Detail, "No lane changed a file those commits changed.")
			contains(t, branchLog(p)[4], "a person's commit")
		}
	}
}

// 0.38.1: test_build_lanes.py SequentialAsBeforeTest (the settings), WhenLanesDoNotApplyTest and TwoLanesTest's small
// change: when start records a lane plan, and when it records none.
func TestWhenStartPlansLanes(t *testing.T) {
	t.Parallel()
	p := planned(t, false)
	lanesPlan := p.Read(".factory/worktrees/" + ticket + "/plan.md")
	plain := strings.NewReplacer("### Lanes\n", "", "### After the lanes\n", "").Replace(lanesPlan)
	openFresh := func() *core.Build {
		b, err := core.OpenIn(context.Background(), p.Dir, ticket, core.Options{Now: p.Now})
		if err != nil {
			t.Fatal(err)
		}
		b.Record.Lanes = nil
		return b
	}
	l := PlanAtStart(openFresh(), lanesPlan, false)
	if l == nil || l.State != "planned" || len(l.Lanes) != 2 || l.Fork != nil || l.Setting != 3 || !slices.Equal(l.Plan.After, []string{"T05"}) {
		t.Fatalf("planned: %+v", l)
	}
	if l.Lanes[0].Status != "planned" || l.Lanes[0].Branch != "mach-lane/"+ticket+"/L1" || !slices.Equal(l.Lanes[1].Tasks, []string{"T03", "T04"}) {
		t.Errorf("entry: %+v", l.Lanes)
	}
	if !strings.Contains(string(core.Raw(l)), `"fork":null`) {
		t.Errorf("written: %s", core.Raw(l))
	}
	cases := map[string]func(b *core.Build) (string, bool){
		"no additions": func(*core.Build) (string, bool) { return plain, false },
		"other sub-headings": func(*core.Build) (string, bool) {
			return strings.Replace(plain, "## Tasks\n", "## Tasks\n\n### Backend\n", 1), false
		},
		"no baseline":  func(*core.Build) (string, bool) { return lanesPlan, true },
		"max lanes 1":  func(b *core.Build) (string, bool) { b.Config.Build.MaxLanes = 1; return lanesPlan, false },
		"hardening":    func(b *core.Build) (string, bool) { b.Record.Hardening = true; return lanesPlan, false },
		"red suite":    func(b *core.Build) (string, bool) { b.Record.Suite = "red"; return lanesPlan, false },
		"small change": func(b *core.Build) (string, bool) { b.Info.Kind = "small"; return lanesPlan, false },
	}
	for name, change := range cases {
		b := openFresh()
		text, noBaseline := change(b)
		if got := PlanAtStart(b, text, noBaseline); got != nil {
			t.Errorf("%s: lanes planned: %+v", name, got)
		}
	}
	b := openFresh()
	b.Info.Kind, b.Info.Widened = "small", &workpkg.Widened{}
	if PlanAtStart(b, lanesPlan, false) == nil {
		t.Error("a small change widened is built in lanes")
	}
	// An `after` mark alone is the author's claim too.
	marked := strings.Replace(plain, "(FR-06, FR-08)", "(FR-06, FR-08) (after T03)", 1)
	if got := PlanAtStart(openFresh(), marked, false); got == nil || len(got.Lanes) < 2 {
		t.Errorf("a plan with an after mark only is built in lanes: %+v", got)
	}
}

// 0.38.1: test_build_lanes.py SettingsTest and test_faster_builder.py MaxBuildersTest: the settings lanes read, in one
// place (core).
func TestTheLaneSettings(t *testing.T) {
	t.Parallel()
	read := func(js string) *config.Config {
		project := t.TempDir() // read as a command reads it: a setting of the wrong type keeps its default
		if err := store.WriteFile(store.In(project).Config(), []byte(js), 0o644); err != nil {
			t.Fatal(err)
		}
		c, err := config.Load(project)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	for js, want := range map[string][2]int{
		`{}`: {3, 6},
		`{"factory": {"max_parallel": 2}, "build": {"max_lanes": 4}}`: {4, 5},
		`{"build": {"max_lanes": 1}}`:                                 {1, 4},
		`{"factory": {"max_builders": 2, "max_parallel": 9}}`:         {3, 2},
		`{"factory": {"max_builders": 0}}`:                            {3, 6},
		`{"factory": {"max_builders": 2.5}}`:                          {3, 6},
	} {
		c := read(js)
		if got := [2]int{core.MaxLanes(c), core.MaxBuilders(c)}; got != want {
			t.Errorf("%s: %v, want %v", js, got, want)
		}
	}
}

// 0.38.1: build.py cmd_lanes.
func TestWhereTheLanesStand(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	a, err := Lanes(open(t, p))
	if err != nil {
		t.Fatal(err)
	}
	if a.State != "open" || len(a.Lanes) != 2 || a.Lanes[0].Status != "done" || a.Lanes[1].Status != "open" || !a.Lanes[1].Live || a.Lanes[1].Done != 1 {
		t.Fatalf("lanes: %+v", a)
	}
	contains(t, a.Next, "lanes-open")
	build(t, p, "L2", "T04", map[string]string{"app/release.py": release})
	a, _ = Lanes(open(t, p))
	contains(t, a.Next, "mach build join "+ticket)
	q := planned(t, false)
	a, _ = Lanes(open(t, q))
	if !*a.Ready || !strings.Contains(a.Next, "lanes-open") || a.Lanes[0].Workdir != nil {
		t.Errorf("planned: %+v", a)
	}
	r := testkit.Fixture(t, "building")
	b, _ := core.OpenIn(context.Background(), r.Dir, ticket, core.Options{Now: r.Now})
	if a, _ := Lanes(b); a.State != "none" || a.Why == nil {
		t.Errorf("none: %+v", a)
	}
}

// 0.38.1: build.py report_lanes: the finish's report of the lanes.
func TestTheReportOfTheLanes(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	build(t, p, "L2", "T04", map[string]string{"app/release.py": release})
	if _, err := Join(open(t, p), hooks); err != nil {
		t.Fatal(err)
	}
	b := open(t, p)
	rep := &report.Report{}
	for i := range b.Record.Tasks {
		rep.Tasks = append(rep.Tasks, report.LineOf(&b.Record.Tasks[i]))
	}
	ReportLanes(b, rep)
	var got ReportedLanes
	if !core.Decode(rep.Lanes, &got) || got.State != "joined" || len(got.Lanes) != 2 || len(got.Reds) != 2 || len(got.Granted) != 1 {
		t.Fatalf("report: %s", rep.Lanes)
	}
	var lane map[string]jsontext.Value
	_ = store.Unmarshal(got.Lanes[0], &lane)
	if _, ok := lane["handed_back"]; ok || string(lane["status"]) != `"joined"` || len(lane["commits"]) == 0 {
		t.Errorf("lane: %v", lane)
	}
	if rep.Tasks[0].Lane != "L1" || rep.Tasks[0].LaneCommit == nil || *rep.Tasks[0].SetAside {
		t.Errorf("task line: %+v", rep.Tasks[0])
	}
	if rep.Tasks[4].Lane != "" {
		t.Error("a task after the lanes has no lane")
	}

	q := planned(t, false)
	b = open(t, q)
	b.Record.Suite = "red"
	_ = b.Save()
	_, _ = LanesOpen(open(t, q), LanesOpenFlags{Holder: holder}, hooks)
	rep = &report.Report{}
	ReportLanes(open(t, q), rep)
	var not NotRun
	if !core.Decode(rep.Lanes, &not) || not.State != "sequential" || not.Why == nil {
		t.Errorf("not run: %s", rep.Lanes)
	}
}

// 0.38.1: build.py waiting_words, each of its sentences.
func TestTheWaitingWords(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		lanes, own   []string
		used         int
		others       []string
		cap, setting int
		want         string
	}{
		{[]string{"L3"}, []string{"L1", "L2"}, 0, nil, 6, 2,
			"Lane L3 waits for one of this ticket's lanes to finish: build.max_lanes lets 2 lanes of one ticket run at once, and L1 and L2 are at work."},
		{[]string{"L3", "L4"}, []string{"L1"}, 1, []string{"A"}, 3, 3,
			"Lanes L3 and L4 wait to be started: a builder place is free again (2 of 3 in use, factory.max_builders), and the line starts it at its next lanes-start."},
		{[]string{"L2"}, []string{"L1"}, 2, []string{"A", "B"}, 2, 3,
			"Lane L2 waits for a free builder place: all 2 are in use by tickets A and B, and this ticket keeps one place of its own for lane L1 (factory.max_builders)."},
		{[]string{"L2"}, nil, 3, []string{"A"}, 3, 3, "Lane L2 waits for a free builder place: 3 of 3 are in use, by ticket A (factory.max_builders)."},
	} {
		if got := waitingWords(c.lanes, c.own, c.used, c.others, c.cap, c.setting); got != c.want {
			t.Errorf("\n got %s\nwant %s", got, c.want)
		}
	}
}

// Every record this package writes reads back whole from the 0.38.1 fixture: nothing is lost on a read and a write.
func TestTheLanesRecordsOfTheFixtureReadAndWriteWhole(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	before := p.Read(".factory/worktrees/" + ticket + "/build.json")
	l := disk(t, p).Lanes
	if b := batchesOf(l); len(b) != 1 || b[0].Granted != 3 || b[0].FreePlaces != 6 {
		t.Errorf("batches: %+v", b)
	}
	if waitingOf(l) != nil || string(l.Waiting) != "null" {
		t.Errorf("waiting: %s", l.Waiting)
	}
	var plan map[string]jsontext.Value
	_ = store.Unmarshal([]byte(before), &plan)
	var lanes map[string]jsontext.Value
	_ = store.Unmarshal(plan["lanes"], &lanes)
	var again map[string]jsontext.Value
	_ = store.Unmarshal(core.Raw(l), &again)
	for k := range lanes {
		if _, ok := again[k]; !ok {
			t.Errorf("lost %s", k)
		}
	}
}
