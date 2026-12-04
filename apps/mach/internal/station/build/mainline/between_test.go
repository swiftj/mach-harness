package mainline

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/station/build/core"
	"mach/internal/work"
)

// tests/test_main_between_tasks.py: main brought in between tasks (next) and on request (update), on 0.38.1's building
// fixture: T01 and T02 done, the suite green, T03 next.

const helper = "def helper():\n    return 'from ticket 13'\n"

func afterMain(b *core.Build) string {
	var s string
	if b.Record.WholeSuite == nil || !core.Decode(b.Record.WholeSuite.AfterMain, &s) {
		return ""
	}
	return s
}

func TestATicketMergedOnTheRemoteIsBroughtInAtTheNextTask(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "building")
	_, other := f.withRemote()
	beforeLocal := f.Git("rev-parse", "main")
	landed := f.landOnRemote(other, map[string]string{"app/helper.py": helper})
	b := f.open()
	backdateFetch(t, b, 11) // between tasks, the upstream is fetched at most once every 10 minutes
	synced, err := BringInBetweenTasks(b, false)
	if err != nil {
		t.Fatal(err)
	}
	said := NextSays(b, synced)
	contains(t, said.BroughtIn, "1 commit from origin/main")
	contains(t, said.BroughtIn, "the whole suite runs at the next green or done step")
	eq(t, said.Note, "Your local main is 1 commit behind origin/main; the ticket was brought up to date with origin/main.", "note")
	eq(t, f.read("app/helper.py"), helper, "ticket 13's code in the ticket's checkout")
	// The person's own main and checkout are not changed: only the remote-tracking ref moved.
	eq(t, f.Git("rev-parse", "main"), beforeLocal, "local main")
	eq(t, f.Exists("app/helper.py"), false, "helper in the project's own folder")
	eq(t, f.Git("rev-parse", "origin/main"), landed, "origin/main")
	m := synced
	eq(t, m.When, BetweenTasks, "when")
	eq(t, m.By, "build station", "by")
	eq(t, val(m.MainCommit), landed, "main_commit")
	eq(t, m.Source, "origin/main", "source")
	eq(t, m.LocalMain, beforeLocal, "local_main")
	eq(t, *m.LocalBehind, 1, "local_behind")
	eq(t, *m.Behind, 1, "behind")
	eq(t, f.lastSubject(), "Merge origin/main into feature/LOCAL-001 between tasks [LOCAL-001]", "commit message")
	// Recorded and saved: the merge, the whole suite due, main as seen, the fetch.
	saved := f.open()
	eq(t, len(saved.Record.MainMerges), 1, "main_merges")
	eq(t, saved.Record.MainMerges[0].MergeCommit, m.MergeCommit, "recorded merge")
	eq(t, afterMain(saved), m.MergeCommit, "whole_suite.after_main")
	eq(t, okIs(saved.Record.MainFetch, true), true, "main_fetch.ok")
	eq(t, len(saved.Record.MainSeen), 2, "main_seen holds HEAD and its upstream")
	eq(t, len(saved.Record.Tasks), 5, "tasks kept")
}

func TestNothingHappensWhenMainHasNotMoved(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "building")
	b := f.open()
	synced, err := BringInBetweenTasks(b, false)
	if err != nil || synced != nil {
		t.Fatalf("got %+v, %v", synced, err)
	}
	if NextSays(b, synced) != nil {
		t.Error("next says something about main")
	}
	b = f.open()
	eq(t, strings.Join(b.Record.MainSeen, " "), f.Git("rev-parse", "HEAD"), "main_seen")
	// Seen once, nothing more is done: no merge, and BringUpToDate is not reached (b.FreshMain stays unset).
	b = f.open()
	if synced, err := BringInBetweenTasks(b, false); err != nil || synced != nil || b.FreshMain != nil {
		t.Fatalf("got %+v, %v, %+v", synced, err, b.FreshMain)
	}
	eq(t, len(f.open().Record.MainMerges), 0, "main_merges")
}

func TestNothingHappensWithARemoteThatHasNotMoved(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "building")
	f.withRemote()
	b := f.open()
	backdateFetch(t, b, 11)
	if synced, err := BringInBetweenTasks(b, false); err != nil || synced != nil {
		t.Fatalf("got %+v, %v", synced, err)
	}
	eq(t, okIs(f.open().Record.MainFetch, true), true, "main_fetch.ok")
}

func TestNoMergeInsideARedToGreenPair(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "building")
	f.onMain("later", map[string]string{"app/later.py": "VALUE = 1\n"})
	b := f.open()
	b.Record.Suite = "red"
	if synced, err := BringInBetweenTasks(b, false); err != nil || synced != nil {
		t.Fatalf("got %+v, %v", synced, err)
	}
	_, err := Update(b)
	text := refused(t, err, "not-between-tasks")
	contains(t, text, "would split the red-to-green pair")
	contains(t, text, "Do T03 [test] first, then run "+b.Command()+" update LOCAL-001")
	eq(t, f.exists("app/later.py"), false, "main's file")
	b.Record.Suite = "green"
	synced, err := BringInBetweenTasks(b, false)
	if err != nil || synced == nil {
		t.Fatalf("got %+v, %v", synced, err)
	}
	eq(t, f.exists("app/later.py"), true, "main's file")
}

func TestNoMergeWithUncommittedChanges(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "building")
	f.onMain("later", map[string]string{"app/later.py": "VALUE = 1\n"})
	f.put(map[string]string{"tests/test_scenarios.py": "import unittest\n"})
	b := f.open()
	if synced, err := BringInBetweenTasks(b, false); err != nil || synced != nil {
		t.Fatalf("got %+v, %v", synced, err)
	}
	_, err := Update(b)
	text := refused(t, err, "not-between-tasks")
	contains(t, text, "A task's changes are not committed yet (tests/test_scenarios.py)")
	contains(t, text, "mach build red LOCAL-001 T03")
	eq(t, f.exists("app/later.py"), false, "main's file")
}

func TestNoMergeWhileTheLanesAreOpen(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "building")
	f.onMain("later", map[string]string{"app/later.py": "VALUE = 1\n"})
	b := f.open()
	b.Record.Lanes = &core.Lanes{State: "open"}
	if synced, err := BringInBetweenTasks(b, false); err != nil || synced != nil {
		t.Fatalf("got %+v, %v", synced, err)
	}
	_, err := Update(b)
	text := refused(t, err, "not-between-tasks")
	contains(t, text, "The ticket's lanes are open")
	contains(t, text, "mach build next LOCAL-001 brings main in")
}

func TestTheSettingSwitchesItOffBetweenTasks(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "building")
	f.config(`{"update_from_main": false}`)
	f.onMain("later", map[string]string{"app/later.py": "VALUE = 1\n"})
	b := f.open()
	if synced, err := BringInBetweenTasks(b, false); err != nil || synced != nil {
		t.Fatalf("got %+v, %v", synced, err)
	}
	_, err := Update(b)
	contains(t, refused(t, err, "update-off"), "build.update_from_main is false")
}

func TestTheWholeSuiteIsDueAfterAMergeBetweenTasks(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "building")
	b := f.open()
	eq(t, afterMain(b), "", "after_main before")
	f.onMain("later", map[string]string{"app/later.py": "VALUE = 1\n"})
	synced, err := BringInBetweenTasks(b, false)
	if err != nil || synced == nil {
		t.Fatalf("got %+v, %v", synced, err)
	}
	eq(t, afterMain(f.open()), f.head(), "after_main")
}

func TestAConflictBetweenTasksIsTheBuildersToResolve(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "building")
	before := f.head()
	mainHead := f.onMain("main work", map[string]string{"app/invite.py": "def invite(email):\n    return 'queued'\n"})
	_, err := BringInBetweenTasks(f.open(), false)
	text := refused(t, err, "main-conflict")
	contains(t, text, "bringing the branch up to date conflicts in app/invite.py")
	contains(t, text, "then the build carries on from "+f.open().Command()+" next LOCAL-001")
	eq(t, f.head(), before, "head")
	eq(t, f.status(), "", "status")
	c := ConflictOf(f.cell())
	eq(t, c.During, BetweenTasks, "during")
	eq(t, c.MainCommit, mainHead, "main_commit")
	eq(t, c.BranchCommit, before, "branch_commit")
	eq(t, strings.Join(c.Files, ","), "app/invite.py", "files")
	eq(t, string(f.cell().Stage), "building", "stage")
	// Asked again, next refuses the same way and changes nothing.
	_, err = BringInBetweenTasks(f.open(), false)
	contains(t, refused(t, err, "main-conflict"), "mach build resolve-main LOCAL-001")

	hooks := Hooks{RunSuite: passing}
	started, err := ResolveMain(f.open(), ResolveOptions{}, hooks)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, started.(*StartedAnswer).During, BetweenTasks, "during")
	f.put(map[string]string{"app/invite.py": f.GitIn(f.work, "show", before+":app/invite.py") + "\n"})
	done, err := ResolveMain(f.open(), ResolveOptions{Done: true}, hooks)
	if err != nil {
		t.Fatal(err)
	}
	contains(t, done.(*ResolvedAnswer).Next, "mach build next gives the next task")
	eq(t, f.lastSubject(), "Merge main into feature/LOCAL-001 between tasks [LOCAL-001]", "commit message")
	if ConflictOf(f.cell()) != nil {
		t.Error("main_conflict still recorded")
	}
	b := f.open()
	m := b.Record.MainMerges[len(b.Record.MainMerges)-1]
	eq(t, m.When, BetweenTasks, "when")
	eq(t, m.By, "builder", "by")
	eq(t, val(m.MainCommit), mainHead, "main_commit")
	eq(t, afterMain(b), "", "the builder's --done ran the whole suite: nothing more is due")
	// The resolution is the merge: nothing more to bring in.
	if synced, err := BringInBetweenTasks(b, false); err != nil || synced != nil {
		t.Fatalf("got %+v, %v", synced, err)
	}
}

func TestAConflictIsTriedAgainWhenMainMovesOn(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "building")
	ticketVersion := f.read("app/invite.py")
	f.onMain("main work", map[string]string{"app/invite.py": "def invite(email):\n    return 'queued'\n"})
	if _, err := BringInBetweenTasks(f.open(), false); err == nil {
		t.Fatal("no conflict")
	}
	f.onMain("main puts the ticket's version back", map[string]string{"app/invite.py": ticketVersion})
	b := f.open()
	synced, err := BringInBetweenTasks(b, false)
	if err != nil || synced == nil {
		t.Fatalf("got %+v, %v", synced, err)
	}
	if NextSays(b, synced) == nil {
		t.Error("next says nothing of the merge")
	}
	if ConflictOf(f.cell()) != nil {
		t.Error("main_conflict still recorded")
	}
}

func TestUpdateMergesOrSaysItIsUpToDate(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "building")
	answer, err := Update(f.open())
	if err != nil {
		t.Fatal(err)
	}
	eq(t, answer.Status, "UP_TO_DATE", "status")
	contains(t, answer.Next, "already holds main")
	mainHead := f.onMain("later", map[string]string{"app/later.py": "VALUE = 1\n"})
	answer, err = Update(f.open())
	if err != nil {
		t.Fatal(err)
	}
	eq(t, answer.Status, "MERGED", "status")
	contains(t, answer.BroughtIn, "1 commit from main")
	if strings.Contains(answer.BroughtIn, "before this task") {
		t.Errorf("brought_in: %s", answer.BroughtIn)
	}
	eq(t, answer.Record.When, BetweenTasks, "when")
	eq(t, val(answer.Record.MainCommit), mainHead, "main_commit")
	var asked bool
	core.Decode(answer.Record.Rest[mergeAsked], &asked)
	eq(t, asked, true, "asked")
	b := f.open()
	eq(t, b.Record.MainMerges[len(b.Record.MainMerges)-1].MergeCommit, f.head(), "recorded")
	eq(t, afterMain(b), f.head(), "after_main")
	if synced, err := BringInBetweenTasks(b, false); err != nil || synced != nil {
		t.Fatalf("next finds more to bring in: %+v, %v", synced, err)
	}
}

func TestUpdateIsRefusedOutsideABuild(t *testing.T) {
	t.Parallel()
	_, err := Update(newFixture(t, "planned").open())
	contains(t, refused(t, err, "not-started"), "Building has not started")
	_, err = Update(newFixture(t, "built").open())
	text := refused(t, err, "wrong-stage")
	contains(t, text, "is not being built now (its stage is 'built')")
	contains(t, text, "mach build revise")
}

func TestTheRemoteAheadIsUsedAtUpdate(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "building")
	_, other := f.withRemote()
	landed := f.landOnRemote(other, map[string]string{"app/helper.py": helper})
	answer, err := Update(f.open()) // fetched at once: update does not wait for the pace
	if err != nil {
		t.Fatal(err)
	}
	eq(t, answer.Status, "MERGED", "status")
	eq(t, answer.Note, "Your local main is 1 commit behind origin/main; the ticket was brought up to date with origin/main.", "note")
	eq(t, val(answer.Record.MainCommit), landed, "main_commit")
	eq(t, f.exists("app/helper.py"), true, "helper in the ticket's checkout")
	eq(t, f.Exists("app/helper.py"), false, "helper in the project's own folder")
}

func TestLocalMainAheadIsUsedAsBefore(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "building")
	f.withRemote()
	local := f.onMain("not pushed", map[string]string{"app/later.py": "VALUE = 1\n"})
	answer, err := Update(f.open())
	if err != nil {
		t.Fatal(err)
	}
	eq(t, val(answer.Record.MainCommit), local, "main_commit")
	eq(t, answer.Record.Source, "", "source")
	eq(t, answer.Note+answer.MainNote, "", "notes")
	eq(t, f.lastSubject(), "Merge main into feature/LOCAL-001 between tasks [LOCAL-001]", "commit message")
}

func TestDivergedMainsUseLocalMainAndSaySo(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "building")
	_, other := f.withRemote()
	f.landOnRemote(other, map[string]string{"app/helper.py": helper})
	local := f.onMain("not pushed", map[string]string{"app/later.py": "VALUE = 1\n"})
	answer, err := Update(f.open())
	if err != nil {
		t.Fatal(err)
	}
	eq(t, val(answer.Record.MainCommit), local, "main_commit")
	eq(t, answer.Note, "Your local main and origin/main have diverged, so the build uses your local main.", "note")
	eq(t, f.exists("app/helper.py"), false, "the remote's file")
}

func TestAnUnreachableRemoteIsSaidOnceAndNotTriedAgainFor30Minutes(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "building")
	remote, _ := f.withRemote()
	if err := os.Rename(remote, filepath.Join(filepath.Dir(remote), "gone.git")); err != nil { // no network: the fetch fails
		t.Fatal(err)
	}
	local := f.onMain("later", map[string]string{"app/later.py": "VALUE = 1\n"})
	b := f.open()
	backdateFetch(t, b, 11)
	synced, err := BringInBetweenTasks(b, false)
	if err != nil {
		t.Fatal(err)
	}
	said := NextSays(b, synced)
	contains(t, said.Note, "MACH could not reach origin to see whether origin/main has moved")
	contains(t, said.Note, "so the build uses your local main; it tries again in 30 minutes")
	eq(t, val(synced.MainCommit), local, "main_commit")
	fetch := f.open().Record.MainFetch
	eq(t, okIs(fetch, false), true, "main_fetch.ok")
	eq(t, fetch.Said, true, "main_fetch.said")

	// Not tried again for 30 minutes, and not said again.
	b = f.open()
	backdateFetch(t, b, 29)
	at := b.Record.MainFetch.At
	f.onMain("later 2", map[string]string{"app/later2.py": "VALUE = 2\n"})
	synced, err = BringInBetweenTasks(b, false)
	if err != nil || synced == nil {
		t.Fatalf("got %+v, %v", synced, err)
	}
	eq(t, f.open().Record.MainFetch.At, at, "not fetched again")
	eq(t, NextSays(b, synced).Note, "", "said again")

	b = f.open()
	backdateFetch(t, b, 31)
	at = b.Record.MainFetch.At
	f.onMain("later 3", map[string]string{"app/later3.py": "VALUE = 3\n"})
	synced, err = BringInBetweenTasks(b, false)
	if err != nil || synced == nil {
		t.Fatalf("got %+v, %v", synced, err)
	}
	if f.open().Record.MainFetch.At == at {
		t.Error("not tried again after 30 minutes")
	}
	eq(t, NextSays(b, synced).Note, "", "still unreachable: said once only")
}

func TestFetchMainFalseTurnsTheFetchOff(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "building")
	_, other := f.withRemote()
	f.landOnRemote(other, map[string]string{"app/helper.py": helper})
	before := f.Git("rev-parse", "origin/main")
	f.config(`{"fetch_main": false}`)
	answer, err := Update(f.open())
	if err != nil {
		t.Fatal(err)
	}
	eq(t, answer.Status, "UP_TO_DATE", "status")
	eq(t, f.Git("rev-parse", "origin/main"), before, "nothing fetched")
	eq(t, f.exists("app/helper.py"), false, "the remote's file")
}

func TestTheFactoryKeepsThePaceOfItsOwnFetches(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "planned") // a ticket that waits: no build yet
	_, other := f.withRemote()
	landed := f.landOnRemote(other, map[string]string{"app/helper.py": helper})
	b := f.open()
	pace := &core.MainFetch{}
	fresh, kept, err := FreshestMainPaced(b, BetweenTasks, pace)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, fresh.Commit, landed, "the remote's commit")
	eq(t, val(fresh.Source), "origin/main", "source")
	eq(t, okIs(kept, true), true, "the pace to keep")
	_, err = os.Stat(b.Path)
	eq(t, os.IsNotExist(err), true, "no build.json written for a ticket with no build")
	// Within 10 minutes, the caller's pace holds the fetch back; the last one's answer stands.
	f.landOnRemote(other, map[string]string{"app/helper2.py": helper})
	fresh, again, err := FreshestMainPaced(f.open(), BetweenTasks, kept)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, again.At, kept.At, "not fetched again")
	eq(t, fresh.Commit, landed, "the remote's commit as last fetched")
}

func TestAProjectWithoutUpstreamLooksAgainAtThePace(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "building")
	b := f.open()
	backdateFetch(t, b, 11)
	fresh, err := FreshestMain(b, BetweenTasks)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, fresh.Commit, f.Git("rev-parse", "HEAD"), "local main")
	if fresh.Source != nil || fresh.Note != nil || fresh.Said != nil {
		t.Errorf("fresh: %+v", fresh)
	}
	fetch := f.open().Record.MainFetch
	eq(t, string(fetch.Upstream), "null", "upstream")
	eq(t, fetch.OK == nil, true, "ok")
}

// asClone makes the ticket's working copy a plain clone of the project on its branch, as workspace.isolation "clone"
// makes it.
func (f *fixture) asClone() {
	f.T.Helper()
	f.Git("worktree", "remove", "--force", f.work)
	f.GitIn(filepath.Dir(f.work), "clone", "-q", f.Dir, f.work)
	f.GitIn(f.work, "checkout", "-q", "feature/LOCAL-001")
	f.Write(".factory/config.json", `{"workspace": {"isolation": "clone"}}`)
	b := f.open()
	if err := b.UpdateInfo(func(c *work.Cell) error { c.Checkout = "clone"; return nil }); err != nil {
		f.T.Fatal(err)
	}
}

func TestACloneTakesTheRemotesCommitToo(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "building")
	_, other := f.withRemote()
	f.asClone()
	landed := f.landOnRemote(other, map[string]string{"app/helper.py": helper})
	b := f.open()
	backdateFetch(t, b, 11)
	synced, err := BringInBetweenTasks(b, false)
	if err != nil || synced == nil {
		t.Fatalf("got %+v, %v", synced, err)
	}
	contains(t, NextSays(b, synced).BroughtIn, "from origin/main")
	eq(t, val(synced.MainCommit), landed, "main_commit")
	eq(t, f.exists("app/helper.py"), true, "helper in the ticket's clone")
	eq(t, f.Exists("app/helper.py"), false, "helper in the project's own folder")
}

func TestACloneTakesAnUpstreamNotCalledOrigin(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "building")
	_, other := f.withRemote()
	f.Git("remote", "rename", "origin", "upstream")
	f.asClone()
	landed := f.landOnRemote(other, map[string]string{"app/helper.py": helper})
	answer, err := Update(f.open())
	if err != nil {
		t.Fatal(err)
	}
	eq(t, answer.Status, "MERGED", "status")
	eq(t, answer.Record.Source, "upstream/main", "source")
	eq(t, val(answer.Record.MainCommit), landed, "main_commit")
	eq(t, f.exists("app/helper.py"), true, "helper in the ticket's clone")
}

func TestFetchDue(t *testing.T) {
	t.Parallel()
	now := mustTime("2026-12-04T10:00:00+00:00")
	ok, failed := true, false
	cases := []struct {
		at   string
		ok   *bool
		when string
		due  bool
	}{
		{"", nil, BetweenTasks, true},
		{"2026-12-04T09:55:00+00:00", &ok, BetweenTasks, false},
		{"2026-12-04T09:50:00+00:00", &ok, BetweenTasks, true},
		{"2026-12-04T09:59:00+00:00", &ok, AtStart, true},
		{"2026-12-04T09:45:00+00:00", &failed, BetweenTasks, false},
		{"2026-12-04T09:45:00+00:00", &failed, AtRevise, false},
		{"2026-12-04T09:45:00+00:00", &failed, AtUpdate, true},
		{"2026-12-04T09:29:00+00:00", &failed, BetweenTasks, true},
		{"2026-12-04T11:00:00+00:00", nil, BetweenTasks, false}, // a time ahead of the clock counts as just now
		{"not a time", nil, BetweenTasks, true},
	}
	for _, c := range cases {
		if got := FetchDue(&core.MainFetch{At: c.at, OK: c.ok}, now, c.when); got != c.due {
			t.Errorf("at %s ok %v when %s: due %v", c.at, c.ok, c.when, got)
		}
	}
	eq(t, FetchDue(nil, now, BetweenTasks), true, "never fetched")
}
