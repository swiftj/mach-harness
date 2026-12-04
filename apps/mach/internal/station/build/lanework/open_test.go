package lanework

import (
	"context"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mach/internal/station/build/core"
	"mach/internal/store"
	"mach/internal/testkit"
	"mach/internal/workspace"
)

// 0.38.1: test_build_lanes.py WorkspaceStartTest.test_a_bad_start_makes_nothing (the other two: the first lanes-open
// below, and a lane made again at its own tip).
func TestABadStartMakesNoLaneWorkingCopy(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	lane := p.Path("lane")
	if err := workspace.Create(context.Background(), p.Dir, lane, "mach-lane/T-1/L1", "no-such-commit"); err == nil {
		t.Fatal("made")
	}
	if p.Exists("lane") || strings.TrimSpace(p.Git("branch", "--list", "mach-lane/*")) != "" {
		t.Error("nothing is left")
	}
}

func openLanes(t *testing.T, _ any, b *core.Build, f LanesOpenFlags) *LanesOpenAnswer {
	t.Helper()
	a, err := LanesOpen(b, f, hooks)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// 0.38.1: test_build_lanes.py TwoLanesTest (the opening): the first lanes-open makes each lane's sparse working copy on
// its own branch at the ticket's last commit, writes each lane.json, and says how to start each builder.
func TestTheFirstLanesOpenMakesEachLaneFromTheForkPoint(t *testing.T) {
	t.Parallel()
	p := planned(t, false)
	fork := p.GitIn(work(p), "rev-parse", "HEAD")
	a, err := LanesOpen(open(t, p), LanesOpenFlags{Holder: holder}, hooks)
	if err != nil {
		t.Fatal(err)
	}
	if a.Status != "OPEN" || !slices.Equal(lanesOf(a), []string{"L1", "L2"}) || a.Fork != fork {
		t.Fatalf("answer: %+v", a)
	}
	l := a.Lanes[0]
	if l.AgentType != "mach-builder" || l.Model == "" || l.Workdir != laneWork(p, "L1") || l.Branch != "mach-lane/"+ticket+"/L1" {
		t.Errorf("lane: %+v", l)
	}
	contains(t, l.Prompt, "mach build next "+ticket+" --lane L1 --holder "+holder)
	contains(t, a.Why, "2 lane(s) to start now")
	if p.GitIn(laneWork(p, "L1"), "rev-parse", "HEAD") != fork {
		t.Error("a lane starts at the fork point")
	}
	if _, err := os.Stat(laneWork(p, "L1") + "/.claude"); !os.IsNotExist(err) {
		t.Error("a lane's working copy is sparse: never .claude/")
	}
	lane := laneRecord(t, p, "L1")
	if lane.Status != "open" || *lane.Holder != holder || lane.Fork != fork || lane.Suite != "green" || !slices.Equal(lane.TaskIDs(), []string{"T01", "T02"}) {
		t.Errorf("lane.json: %+v", lane)
	}
	if lane.WholeSuite == nil || lane.WholeSuite.Runs != 0 || lane.WorktreeSecs == nil {
		t.Errorf("whole suite %+v, worktree seconds %v", lane.WholeSuite, lane.WorktreeSecs)
	}
	rec := disk(t, p)
	if rec.Lanes.State != "open" || *rec.Lanes.Fork != fork || rec.Lanes.Entry("L2").Status != "open" {
		t.Errorf("build.json lanes: %+v", rec.Lanes)
	}
	batches := batchesOf(rec.Lanes)
	if len(batches) != 1 || !slices.Equal(batches[0].Lanes, []string{"L1", "L2"}) || batches[0].Granted != 3 {
		t.Errorf("batches: %+v", batches)
	}
	if string(rec.Lanes.Waiting) != "null" {
		t.Errorf("every lane started records none waiting: %s", rec.Lanes.Waiting)
	}

	// Asked again by the same holder: its lanes are handed to it again, nothing made twice.
	again := openLanes(t, p, open(t, p), LanesOpenFlags{Holder: holder})
	if !slices.Equal(lanesOf(again), []string{"L1", "L2"}) {
		t.Errorf("again: %v", lanesOf(again))
	}
}

// 0.38.1: test_build_lanes.py TakeOverTest and ResumeTest: a lane at work for another holder is left to it (lane-held),
// taken over on a person's word, and from then on its earlier holder is refused plainly.
func TestALaneHeldByAnotherHolderIsTakenOverOnlyOnAPersonsWord(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	_, err := LanesOpen(open(t, p), LanesOpenFlags{Holder: another}, hooks)
	contains(t, refused(t, err, "lane-held"), "L2")
	a := openLanes(t, p, open(t, p), LanesOpenFlags{Holder: another, TakeOver: true})
	if !slices.Equal(lanesOf(a), []string{"L2"}) {
		t.Fatalf("taken over: %v", lanesOf(a))
	}
	lane := laneRecord(t, p, "L2")
	if *lane.Holder != another || len(lane.EarlierHolders) != 1 || !strings.Contains(string(lane.EarlierHolders[0]), holder) {
		t.Errorf("lane.json: %v %s", *lane.Holder, lane.EarlierHolders)
	}
	_, err = OpenLane(open(t, p), "L2", holder, "red", hooks)
	contains(t, refused(t, err, "lane-taken-over"), "carries on from mach build next "+ticket+" --lane L2")
	if _, err := OpenLane(open(t, p), "L2", another, "red", hooks); err != nil {
		t.Errorf("the new holder works on: %v", err)
	}
}

// 0.38.1: test_build_lanes.py ResumeTest.test_another_holder_takes_a_lane_once_it_is_stale_or_on_a_persons_word.
func TestAStaleLaneIsHandedToTheNextHolder(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	later(p, 2*time.Hour) // past factory.claim_minutes
	a := openLanes(t, p, open(t, p), LanesOpenFlags{Holder: another})
	if !slices.Equal(lanesOf(a), []string{"L2"}) {
		t.Fatalf("handed: %v", lanesOf(a))
	}
	// A run known to have ended is carried on at once.
	q := fixture(t)
	if a := openLanes(t, q, open(t, q), LanesOpenFlags{Holder: another, CarryOnFrom: []string{holder}}); len(a.Lanes) != 1 {
		t.Fatalf("carried on: %v", lanesOf(a))
	}
	if !strings.Contains(string(laneRecord(t, q, "L2").EarlierHolders[0]), "carried on from a run known to have ended") {
		t.Error("the earlier holder is recorded with why")
	}
}

// 0.38.1: test_build_lanes.py ResumeTest.test_a_missing_worktree_is_made_again_on_its_committed_work and
// NoDeadEndTest.test_a_lane_folder_deleted_by_hand_is_made_again.
func TestAMissingLaneWorkingCopyIsMadeAgainOnItsCommittedWork(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	tip := p.Git("rev-parse", "mach-lane/"+ticket+"/L2")
	if err := os.RemoveAll(laneWork(p, "L2")); err != nil {
		t.Fatal(err)
	}
	a := openLanes(t, p, open(t, p), LanesOpenFlags{Holder: holder})
	if !slices.Equal(lanesOf(a), []string{"L2"}) {
		t.Fatalf("handed: %v", lanesOf(a))
	}
	if p.GitIn(laneWork(p, "L2"), "rev-parse", "HEAD") != tip {
		t.Error("made again at its own tip")
	}
	if !laneRecord(t, p, "L2").Task("T03").Done() {
		t.Error("its done task stays done")
	}
}

// 0.38.1: test_build_lanes.py ResumeTest.test_a_lost_branch_is_put_back_at_the_lanes_last_commit.
func TestALostLaneBranchIsPutBackAtItsLastCommit(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	last := *laneRecord(t, p, "L2").Task("T03").Commit
	p.Git("worktree", "remove", "--force", laneWork(p, "L2"))
	p.Git("branch", "-D", "mach-lane/"+ticket+"/L2")
	openLanes(t, p, open(t, p), LanesOpenFlags{Holder: holder})
	if p.GitIn(laneWork(p, "L2"), "rev-parse", "HEAD") != last {
		t.Error("the branch is put back at the lane's last recorded commit")
	}
}

// 0.38.1: test_build_lanes.py ResumeTest.test_a_folder_that_is_not_the_lanes_worktree_is_left_for_a_person.
func TestAFolderThatIsNotTheLanesWorkingCopyIsLeftForAPerson(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	p.Git("worktree", "remove", "--force", laneWork(p, "L2"))
	put(t, laneWork(p, "L2"), map[string]string{"mine.txt": "a person's\n"})
	_, err := LanesOpen(open(t, p), LanesOpenFlags{Holder: holder}, hooks)
	contains(t, refused(t, err, "lane-folder-unknown"), "Move that folder aside")
	if p.Read(".factory/worktrees/"+ticket+"/lanes/L2/repo/mine.txt") != "a person's\n" {
		t.Error("nothing in it is touched")
	}
}

// 0.38.1: test_build_lanes.py NoDeadEndTest.test_a_lane_branch_checked_out_elsewhere_goes_on_on_a_new_branch.
func TestALaneBranchCheckedOutElsewhereGoesOnOnANewBranch(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	branch := "mach-lane/" + ticket + "/L2"
	p.Git("worktree", "remove", "--force", laneWork(p, "L2"))
	elsewhere := p.Path("..", "persons-copy")
	p.Git("worktree", "add", "-q", elsewhere, branch)
	a := openLanes(t, p, open(t, p), LanesOpenFlags{Holder: holder})
	if len(a.Lanes) != 1 || a.Lanes[0].Branch != branch+"-2" {
		t.Fatalf("lanes: %+v", a.Lanes)
	}
	rec := disk(t, p)
	if rec.Lanes.Entry("L2").Branch != branch+"-2" || deviation(rec, "lane-worktree-remade") == nil {
		t.Errorf("entry %+v", rec.Lanes.Entry("L2"))
	}
	if lane := laneRecord(t, p, "L2"); lane.Branch != branch+"-2" || len(lane.Remade) != 1 {
		t.Errorf("lane.json: %s %s", lane.Branch, lane.Remade)
	}
}

// 0.38.1: test_build_lanes.py NoDeadEndTest.test_a_lane_left_by_another_build_is_made_fresh_and_kept.
func TestALaneLeftByAnotherBuildIsMadeFreshAndKept(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	// The lanes as an earlier start left them, this build planned again from the start.
	b := open(t, p)
	b.Record.StartedAt = "2026-12-04T13:29:00+00:00"
	b.Record.Lanes.State, b.Record.Lanes.Fork = "planned", nil
	for i := range b.Record.Lanes.Lanes {
		b.Record.Lanes.Lanes[i].Status = "planned"
	}
	if err := b.Save(); err != nil {
		t.Fatal(err)
	}
	put(t, laneWork(p, "L2"), map[string]string{"draft.py": "x = 1\n"})
	a := openLanes(t, p, open(t, p), LanesOpenFlags{Holder: holder})
	if !slices.Equal(a.MadeFresh, []string{"L1", "L2"}) || len(a.Lanes) != 2 {
		t.Fatalf("answer: %+v", a)
	}
	rec := disk(t, p)
	var made []MadeFresh
	if !restGet(rec.Lanes.Entry("L2").Rest, "made_fresh", &made) || len(made) != 1 || made[0].Ref == nil || made[0].FilesRef == nil || made[0].StateFile == nil {
		t.Fatalf("made_fresh: %s", rec.Lanes.Entry("L2").Rest)
	}
	if p.Git("rev-parse", "--verify", "-q", *made[0].Ref) == "" || !p.Exists(".factory/worktrees/"+ticket+"/"+*made[0].StateFile) {
		t.Error("its commits and its record are kept")
	}
	if laneRecord(t, p, "L2").Task("T03").Done() {
		t.Error("the lane starts fresh")
	}
	if d := deviation(rec, "lane-made-fresh"); d == nil || !strings.Contains(d.Detail, "Nothing was lost") {
		t.Errorf("deviation: %+v", d)
	}
}

// 0.38.1: test_build_lanes.py CapTest.test_with_two_other_tickets_building_the_plan_is_built_in_order and
// test_a_grant_below_two_builds_in_order: fewer than two places at the first opening builds the plan one task at a time.
func TestFewerThanTwoPlacesBuildsThePlanOneTaskAtATime(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		settings string
		others   []string
		grant    *int
	}{
		"others hold the places": {`{"factory": {"max_builders": 3}}`, []string{"OTHER-1", "OTHER-2"}, nil},
		"a grant of one":         {"", nil, ptr(1)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := planned(t, false)
			if c.settings != "" {
				settings(t, p, c.settings)
			}
			for _, o := range c.others {
				otherBuilding(t, p, o)
			}
			a := openLanes(t, p, open(t, p), LanesOpenFlags{Holder: holder, Grant: c.grant})
			if a.Status != "SEQUENTIAL" || len(a.Lanes) != 0 {
				t.Fatalf("answer: %+v", a)
			}
			rec := disk(t, p)
			if rec.Lanes.State != "sequential" || rec.Lanes.Entry("L1").Status != "sequential" || deviation(rec, "lanes-sequential") == nil {
				t.Errorf("record: %+v", rec.Lanes)
			}
			var cause string
			restGet(rec.Lanes.Rest, "cause", &cause)
			if cause != "no-free-places" {
				t.Errorf("cause %q", cause)
			}
			if LaneOf(open(t, p), "T01") != "" {
				t.Error("built one task at a time: no task is a lane's")
			}
			again := openLanes(t, p, open(t, p), LanesOpenFlags{Holder: holder})
			if again.Status != "SEQUENTIAL" || again.Why != a.Why {
				t.Errorf("again: %+v", again)
			}
		})
	}
}

// 0.38.1: test_build_lanes.py CapTest.test_another_tickets_live_lanes_count_one_place_each.
func TestAnotherTicketsLiveLanesCountOnePlaceEach(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	stamp := store.Stamp(p.Now())
	put(t, p.Path(".factory", "worktrees", "OTHER-1"), map[string]string{"cell.json": `{"stage": "building"}`,
		"lanes/L1/lane.json": `{"status": "open", "holder": "x", "last_step_at": "` + stamp + `"}`,
		"lanes/L2/lane.json": `{"status": "open", "handed_at": "` + stamp + `"}`,
		"lanes/L3/lane.json": `{"status": "done", "last_step_at": "` + stamp + `"}`})
	put(t, p.Path(".factory", "worktrees", "OTHER-2"), map[string]string{"cell.json": `{"stage": "verifying"}`,
		"claim.json": `{"stage": "building", "at": "` + stamp + `"}`})
	used, others := OthersUsing(open(t, p), 90)
	if used != 2 || len(others) != 1 || others[0] != (OtherTicket{"OTHER-1", 2}) {
		t.Errorf("used %d by %+v", used, others)
	}
	at := LanesAtWork(p.Path(".factory", "worktrees", "OTHER-1"), 90, p.Now())
	if len(at) != 2 || at[0].Lane != "L1" || *at[0].Holder != "x" || *at[1].LastStepAt != stamp {
		t.Errorf("at work: %+v", at)
	}
	room := Room(open(t, p))
	if room.Used != 2 || room.MaxBuilders != 6 || room.MaxLanes != 3 || room.ClaimLimit != 90 {
		t.Errorf("room: %+v", room)
	}
	if got := LiveLanes(p.Path(".factory", "worktrees", ticket), 90, p.Now().Add(3*time.Hour)); len(got) != 0 {
		t.Errorf("stale lanes are not live: %v", got)
	}
}

// 0.38.1: test_build_lanes.py CapTest.test_three_lanes_and_a_grant_of_two_come_in_batches and test_the_setting_caps_the_lanes;
// test_faster_builder.py WaitingLanesTest.test_the_lane_limit_of_one_ticket_is_named.
func TestLanesComeInBatchesWithinTheLimits(t *testing.T) {
	t.Parallel()
	p := planned(t, true)
	a := openLanes(t, p, open(t, p), LanesOpenFlags{Holder: holder, Grant: ptr(2)})
	if !slices.Equal(lanesOf(a), []string{"L1", "L2"}) {
		t.Fatalf("first batch: %v", lanesOf(a))
	}
	contains(t, a.Why, "1 more after them")
	contains(t, a.Why, "the line granted 2")
	build(t, p, "L2", "T03", map[string]string{"tests/test_release.py": releaseTest})
	b := open(t, p)
	second := openLanes(t, p, b, LanesOpenFlags{Holder: holder, Grant: ptr(2)})
	if !slices.Contains(lanesOf(second), "L3") {
		t.Fatalf("second batch: %v", lanesOf(second))
	}
	if len(batchesOf(disk(t, p).Lanes)) != 2 {
		t.Error("each batch is recorded")
	}

	q := planned(t, true)
	settings(t, q, `{"build": {"max_lanes": 2}}`)
	openLanes(t, q, open(t, q), LanesOpenFlags{Holder: holder})
	w := waitingOf(disk(t, q).Lanes)
	if w == nil || w.Why != "Lane L3 waits for one of this ticket's lanes to finish: build.max_lanes lets 2 lanes of one ticket run at once, and L1 and L2 are at work." {
		t.Errorf("waiting: %+v", w)
	}
}

// 0.38.1: test_faster_builder.py WaitingLanesTest.test_a_lane_that_waits_says_why_until_it_starts and
// test_a_hand_back_says_it_again.
func TestALaneThatWaitsSaysWhyUntilItStarts(t *testing.T) {
	t.Parallel()
	p := planned(t, true)
	settings(t, p, `{"factory": {"max_builders": 3}}`)
	otherBuilding(t, p, "OTHER-1")
	a := openLanes(t, p, open(t, p), LanesOpenFlags{Holder: holder})
	if !slices.Equal(lanesOf(a), []string{"L1", "L2"}) {
		t.Fatalf("lanes: %v", lanesOf(a))
	}
	w := waitingOf(disk(t, p).Lanes)
	if w == nil || !slices.Equal(w.Lanes, []string{"L3"}) || w.Granted != 2 || w.MaxBuilders != 3 || w.UsedByOthers != 1 ||
		!slices.Equal(w.OtherTickets, []string{"OTHER-1"}) {
		t.Fatalf("waiting: %+v", w)
	}
	want := "Lane L3 waits for a free builder place: 3 of 3 are in use, by ticket OTHER-1 and by lanes L1 and L2 of this ticket (factory.max_builders)."
	if w.Why != want {
		t.Errorf("why:\n%s\n%s", w.Why, want)
	}
	if strings.Contains(w.Why, "—") {
		t.Error("no em dash")
	}
	// L1 finishes: its place is free, and the sentence says so (the lane's own save refreshes build.json).
	build(t, p, "L1", "T01", map[string]string{"tests/test_invite.py": inviteTest})
	build(t, p, "L1", "T02", map[string]string{"app/invite.py": invite})
	w = waitingOf(disk(t, p).Lanes)
	if w == nil || w.Why != "Lane L3 waits to be started: a builder place is free again (2 of 3 in use, factory.max_builders), and the line starts it at its next lanes-start." {
		t.Fatalf("after L1: %+v", w)
	}
	// The line starts L3: nothing waits.
	again := openLanes(t, p, open(t, p), LanesOpenFlags{Holder: holder})
	if !slices.Contains(lanesOf(again), "L3") {
		t.Fatalf("again: %v", lanesOf(again))
	}
	if rec := disk(t, p); waitingOf(rec.Lanes) != nil || string(rec.Lanes.Waiting) != "null" {
		t.Errorf("waiting: %s", rec.Lanes.Waiting)
	}

	// A hand-back says it again.
	q := planned(t, true)
	settings(t, q, `{"factory": {"max_builders": 3}}`)
	otherBuilding(t, q, "OTHER-1")
	openLanes(t, q, open(t, q), LanesOpenFlags{Holder: holder})
	if _, err := HandBack(open(t, q), HandBackFlags{Lane: "L2", Reason: "It needs app/invite.py, which lane L1 owns."}); err != nil {
		t.Fatal(err)
	}
	contains(t, waitingOf(disk(t, q).Lanes).Why, "a builder place is free again")
}

// 0.38.1: test_build_lanes.py NoStallTest.
func TestNoStall(t *testing.T) {
	t.Parallel()
	t.Run("a red suite builds the plan in order and records why", func(t *testing.T) {
		t.Parallel()
		p := planned(t, false)
		b := open(t, p)
		b.Record.Suite = "red"
		_ = b.Save()
		a := openLanes(t, p, open(t, p), LanesOpenFlags{Holder: holder})
		if a.Status != "SEQUENTIAL" || a.Recorded == "" {
			t.Fatalf("answer: %+v", a)
		}
		contains(t, a.Why, "test suite is red")
		if strings.Contains(a.Why, "set-commands") {
			t.Error("a red suite is not a missing command")
		}
		if d := deviation(disk(t, p), "lanes-sequential"); d == nil || string(d.Rest["cause"]) != `"suite-not-green"` {
			t.Errorf("deviation: %+v", d)
		}
	})
	t.Run("a suite not known names the command that gives one", func(t *testing.T) {
		t.Parallel()
		p := planned(t, false)
		b := open(t, p)
		b.Record.Suite = "unknown"
		_ = b.Save()
		contains(t, openLanes(t, p, open(t, p), LanesOpenFlags{Holder: holder}).Why, "mach build set-commands "+ticket)
	})
	t.Run("open lanes keep one builder when other tickets hold every place", func(t *testing.T) {
		t.Parallel()
		p := planned(t, true)
		settings(t, p, `{"factory": {"max_builders": 2}}`)
		if a := openLanes(t, p, open(t, p), LanesOpenFlags{Holder: holder}); !slices.Equal(lanesOf(a), []string{"L1", "L2"}) {
			t.Fatalf("first: %v", lanesOf(a))
		}
		build(t, p, "L1", "T01", map[string]string{"tests/test_invite.py": inviteTest})
		build(t, p, "L1", "T02", map[string]string{"app/invite.py": invite})
		build(t, p, "L2", "T03", map[string]string{"tests/test_release.py": releaseTest})
		otherBuilding(t, p, "OTHER-1")
		otherBuilding(t, p, "OTHER-2")
		a := openLanes(t, p, open(t, p), LanesOpenFlags{Holder: holder, Grant: ptr(0)})
		if a.Status != "OPEN" || !slices.Equal(lanesOf(a), []string{"L3"}) {
			t.Fatalf("the ticket's own place runs a lane: %+v", a)
		}
		if batches := batchesOf(disk(t, p).Lanes); batches[len(batches)-1].Granted != 1 {
			t.Errorf("granted: %+v", batches)
		}
	})
	t.Run("two lanes left and no place: one runs and the answer says why", func(t *testing.T) {
		t.Parallel()
		p := planned(t, true)
		settings(t, p, `{"factory": {"max_builders": 3}}`)
		if a := openLanes(t, p, open(t, p), LanesOpenFlags{Holder: holder, Grant: ptr(2)}); !slices.Equal(lanesOf(a), []string{"L1", "L2"}) {
			t.Fatalf("first: %v", lanesOf(a))
		}
		settings(t, p, `{"factory": {"max_builders": 1}}`)
		otherBuilding(t, p, "OTHER-1")
		a := openLanes(t, p, open(t, p), LanesOpenFlags{Holder: holder})
		if !slices.Equal(lanesOf(a), []string{"L1"}) {
			t.Fatalf("lanes: %+v", a)
		}
		contains(t, a.Why, "2 more after them")
		contains(t, a.Why, "Only 1 started because every builder's place on this machine is in use (build.max_lanes 3; factory.max_builders 1, "+
			"of which other tickets use 1): this ticket keeps its own place, so one lane runs now and the others follow as places come free.")
	})
	t.Run("another holder's builders at work and no place is a wait with nothing lost", func(t *testing.T) {
		t.Parallel()
		p := planned(t, true)
		openLanes(t, p, open(t, p), LanesOpenFlags{Holder: holder, Grant: ptr(2)})
		settings(t, p, `{"factory": {"max_builders": 2}}`)
		otherBuilding(t, p, "OTHER-1")
		_, err := LanesOpen(open(t, p), LanesOpenFlags{Holder: another}, hooks)
		said := refused(t, err, "no-free-place")
		contains(t, said, "this ticket already has builders at work: lane(s) L1")
		contains(t, said, "Nothing is lost.")
		if w := waitingOf(disk(t, p).Lanes); w == nil || !slices.Equal(w.Lanes, []string{"L3"}) {
			t.Errorf("waiting: %+v", w)
		}
	})
	t.Run("fewer lanes than are left says which limit", func(t *testing.T) {
		t.Parallel()
		p := planned(t, true)
		settings(t, p, `{"factory": {"max_builders": 3}}`)
		otherBuilding(t, p, "OTHER-1")
		a := openLanes(t, p, open(t, p), LanesOpenFlags{Holder: holder})
		contains(t, a.Why, "Only 2 of the 3 started now, because of the limits in force (build.max_lanes 3; factory.max_builders 3, of which other "+
			"tickets use 1); the others follow as places come free.")
	})
}

// 0.38.1: test_build_lanes.py WhenLanesDoNotApplyTest.test_a_revision_round_never_fans_out, and lanes-open's other
// refusals.
func TestLanesOpenRefusals(t *testing.T) {
	t.Parallel()
	p := planned(t, false)
	_, err := LanesOpen(open(t, p), LanesOpenFlags{Holder: "short"}, hooks)
	refused(t, err, "bad-holder")
	_, err = LanesOpen(open(t, p), LanesOpenFlags{Holder: holder, Grant: ptr(-1)}, hooks)
	refused(t, err, "bad-grant")
	put(t, work(p), map[string]string{"stray.txt": "x\n"})
	_, err = LanesOpen(open(t, p), LanesOpenFlags{Holder: holder}, hooks)
	contains(t, refused(t, err, "uncommitted-changes"), "stash push")
	b := open(t, p)
	b.Record.Loop = 1
	_ = b.Save()
	_, err = LanesOpen(open(t, p), LanesOpenFlags{Holder: holder}, hooks)
	refused(t, err, "wrong-stage")

	q := fixture(t)
	b = open(t, q)
	b.Record.Lanes.Plan.Before = []string{"T05"}
	_ = b.Save()
	_, err = LanesOpen(open(t, q), LanesOpenFlags{Holder: holder}, hooks)
	contains(t, refused(t, err, "lanes-not-ready"), "T05")

	r := fixture(t)
	build(t, r, "L2", "T04", map[string]string{"app/release.py": release})
	none := openLanes(t, r, open(t, r), LanesOpenFlags{Holder: holder})
	if none.Status != "NONE_LEFT" || !strings.Contains(none.Next, "join") {
		t.Errorf("every lane done: %+v", none)
	}
}

// 0.38.1: test_build_lanes.py ConcurrentLanesTest.test_two_drivers_opening_at_once_never_share_a_lane, and
// NoDeadEndTest.test_counting_places_and_recording_the_grant_are_one_step.
func TestTwoDriversOpeningAtOnceNeverShareALane(t *testing.T) {
	t.Parallel()
	p := planned(t, false)
	var wg sync.WaitGroup
	answers := make([]*LanesOpenAnswer, 2)
	errs := make([]error, 2)
	for i, h := range []string{holder, another} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			answers[i], errs[i] = LanesOpen(open(t, p), LanesOpenFlags{Holder: h}, hooks)
		}()
	}
	wg.Wait()
	handed := 0
	for i := range answers {
		if errs[i] != nil {
			refused(t, errs[i], "lane-held")
			continue
		}
		handed += len(answers[i].Lanes)
	}
	if handed != 2 {
		t.Errorf("each lane handed out once: %d", handed)
	}
}
