package merge

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"mach/internal/station/merge/record"
	"mach/internal/testkit"
)

// The approved fixture, merged by a person, lands as 0.38.1 landed it: the same change record (the prose word for
// word, the facts as data, besides the change's size that 0.52.0 adds), a merge commit on main, and cell.json at merged
// with nothing 0.38.1 wrote lost.
func TestThe0381ApprovedTicketMergesAsTheMergedFixtureRecords(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	before := f.cell()
	approved := f.head()
	done := f.result("run", id, "--by-person")
	if done.Status != "MERGED" || done.Revalidated != nil || done.ChangeRecord.Path != "docs/changes/LOCAL-001.md" {
		t.Fatalf("%+v", done)
	}
	if got := f.mainLog()[0]; got != "Merge LOCAL-001: Invite a teammate by email" {
		t.Fatalf("merge commit %q", got)
	}
	got := f.Read("docs/changes/LOCAL-001.md")
	want := testkit.Fixture(t, "merged").Read("docs/changes/LOCAL-001.md")
	prose := func(s string) string { return s[:strings.Index(s, record.FactsMark)] }
	size := strings.Index(got, "## Size\n")
	if size < 0 || done.Size == nil || done.Size.Product.Files != 1 || done.Size.Tests.Files != 2 || done.Size.Records.Files != 1 {
		t.Fatalf("the record has no Size section, or the answer's size is %+v", done.Size)
	}
	withoutSize := got[:size] + got[size+strings.Index(got[size:], "## Commits"):]
	if prose(withoutSize) != prose(want) {
		t.Errorf("the record's prose differs from 0.38.1's:\n%s", firstDiff(prose(withoutSize), prose(want)))
	}
	gotFacts, wantFacts := record.ReadFacts(got), record.ReadFacts(want)
	if sized, ok := gotFacts["size"].(map[string]any); !ok || sized["files"] != float64(done.Size.Files) {
		t.Errorf("the facts' size is %v, want the answer's totals", gotFacts["size"])
	}
	delete(gotFacts, "size")
	if gotFacts == nil || !reflect.DeepEqual(gotFacts, wantFacts) {
		t.Errorf("facts\n got %v\nwant %v", gotFacts, wantFacts)
	}
	cell := f.cell()
	if cell["stage"] != "merged" || cell["merged"].(map[string]any)["by_person"] != true || cell["merged"].(map[string]any)["landed_commit"] != f.head() {
		t.Fatalf("cell %v", cell["merged"])
	}
	entry := cell["change_record"].(map[string]any)
	if entry["parent"] != approved || entry["version"] != float64(2) || entry["sha256"] != record.Digest(got) {
		t.Fatalf("change_record %v", entry)
	}
	for key := range before {
		if _, ok := cell[key]; !ok {
			t.Errorf("cell.json lost %q", key)
		}
	}
	if !f.has(approved, "main") {
		t.Error("the approved commit is not on main")
	}
	f.refused("merge-refused", "run", id) // already merged
}

func (f *fx) has(commit, ref string) bool {
	_, err := f.gitOK("merge-base", "--is-ancestor", commit, ref)
	return err == nil
}

func (f *fx) gitOK(args ...string) (string, error) {
	res, err := gitRun(f.Dir, args...)
	return res, err
}

func firstDiff(a, b string) string {
	la, lb := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := 0; i < len(la) && i < len(lb); i++ {
		if la[i] != lb[i] {
			return "go:     " + la[i] + "\n0.38.1: " + lb[i]
		}
	}
	return "lengths differ"
}

func TestManualModeLeavesTheMergeToAPerson(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	f.config(`{"merge": {"mode": "manual"}}`)
	p := f.plan()
	if p.Allowed || p.Mode != "manual" || !p.ApprovalValid || !strings.Contains(p.Refusals[0], "a person merges this ticket") {
		t.Fatalf("%+v", p)
	}
	f.refused("merge-refused", "run", id)
	if f.mainLog()[0] == "Merge LOCAL-001: Invite a teammate by email" {
		t.Fatal("merged")
	}
	if !f.plan("--by-person").Allowed {
		t.Fatal("a person's merge is allowed")
	}
}

func TestARiskTierCanBeKeptForAPerson(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	f.config(`{"merge": {"mode": "auto", "auto": {"medium": false}}}`)
	if msg := f.refused("merge-refused", "run", id); !strings.Contains(msg, "Medium-risk tickets are merged by a person") {
		t.Fatal(msg)
	}
	if f.result("run", id, "--by-person").Status != "MERGED" {
		t.Fatal("not merged")
	}
}

func TestOnlyAnApprovedTicketWithAnyRequiredSignOffMerges(t *testing.T) {
	t.Parallel()
	f := fixture(t, "awaiting-human")
	msg := f.refused("merge-refused", "run", id)
	if !strings.Contains(msg, "Only an approved ticket can be merged") || !strings.Contains(msg, "no approval on record") {
		t.Fatal(msg)
	}
	f.edit(f.cellDir("review", "decision.json"), func(m map[string]any) { m["outcome"] = "APPROVED" })
	f.edit(f.cellDir("cell.json"), func(m map[string]any) { m["stage"] = "approved" })
	if msg := f.refused("merge-refused", "run", id); !strings.Contains(msg, "requires a person's approval and none is recorded") {
		t.Fatal(msg)
	}
}

func TestTheProjectsOwnFolderMustBeCleanAndOnMain(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	f.Write("scratch.txt", "x")
	f.Write("app/__pycache__/a.pyc", "x")
	if msg := f.refused("merge-refused", "run", id); !strings.Contains(msg, "uncommitted changes (scratch.txt)") {
		t.Fatal(msg)
	}
	os.Remove(f.Path("scratch.txt"))
	f.Git("checkout", "-q", "-b", "other")
	if msg := f.refused("merge-refused", "run", id); !strings.Contains(msg, "not on main") {
		t.Fatal(msg)
	}
}

func TestACommitAddedAfterApprovalVoidsIt(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	approved := f.head()
	f.commitWork("app/extra.py", "SNEAKY = True\n")
	p := f.plan()
	if p.Allowed || p.ApprovalValid || !p.ApprovalVoid || f.cell()["stage"] != "approved" {
		t.Fatalf("plan %+v", p)
	}
	if msg := f.refused("approval-void", "run", id); !strings.Contains(msg, "something was added after review") {
		t.Fatal(msg)
	}
	cell := f.cell()
	if cell["stage"] != "built" || cell["review"] != "VOID" || cell["verification"] != nil {
		t.Fatalf("cell %v %v", cell["stage"], cell["review"])
	}
	if _, ok := cell["verification"]; !ok {
		t.Error("verification is written as null, as 0.38.1 wrote it")
	}
	d := f.decision()
	if d["outcome"] != "VOID" || d["void"].(map[string]any)["branch_commit"] != f.head() {
		t.Fatalf("decision %v", d)
	}
	kept := f.json(f.cellDir("review", "round-2", "decision.json"))
	if kept["outcome"] != "VOID" || kept["outcome_before_void"] != "APPROVED" || kept["head"] != approved {
		t.Fatalf("round %v", kept)
	}
	if f.json(f.cellDir("build-report.json"))["head"] != f.head() {
		t.Error("the build report's head is the commit verified next")
	}
	var seen []string
	for _, e := range f.events() {
		seen = append(seen, e["type"].(string))
	}
	if !reflect.DeepEqual(seen, []string{"station.entered", "gate.evaluated", "station.exited"}) {
		t.Fatalf("log %v", seen)
	}
	exited := f.events()[2]["data"].(map[string]any)
	if exited["outcome"] != "approval-void" || exited["stage"] != "built" {
		t.Fatalf("exited %v", exited)
	}
}

func TestMainMovedCleanlyIsBroughtUpToDateTestedAndMerged(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	approved := f.head()
	f.commitMain(map[string]string{"app/later.py": "VALUE = 1\n"})
	if !f.plan().BehindMain {
		t.Fatal("not behind")
	}
	done := f.result("run", id)
	if done.Status != "MERGED" || done.Revalidated == nil || done.LandedCommit == approved || f.runs() != 1 {
		t.Fatalf("%+v", done)
	}
	entry := f.cell()["change_record"].(map[string]any)
	if entry["parent"] != done.Revalidated.Head || entry["commit"] != done.LandedCommit {
		t.Fatalf("the record sits on the brought-up-to-date commit: %v", entry)
	}
	if !f.Exists("app/later.py") || !f.Exists("docs/changes/LOCAL-001.md") {
		t.Fatal("main lacks the change")
	}
	if !strings.Contains(f.Read("docs/changes/LOCAL-001.md"), "- Brought up to date with the main branch (at `") {
		t.Error("the record names the commit it was tested again on")
	}
	if g := f.gates("merge.landed_overlap"); len(g) != 1 || g[0]["outcome"] != "pass" {
		t.Fatalf("overlap %v", g)
	}
}

func TestMainMovedWithAConflictGoesToTheBuilder(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	approved := f.head()
	f.commitMain(map[string]string{"README.md": "# Sample\n\nmain rewrote this\n"})
	msg := f.refused("revalidation-conflict", "run", id)
	if !strings.Contains(msg, "conflicts in README.md") || !strings.Contains(msg, "The builder resolves the conflict next") || strings.Contains(msg, "A person") {
		t.Fatal(msg)
	}
	cell := f.cell()
	conflict := cell["main_conflict"].(map[string]any)
	if cell["stage"] != "built" || cell["review"] != "VOID" || conflict["during"] != "revalidate" || !reflect.DeepEqual(conflict["files"], []any{"README.md"}) {
		t.Fatalf("%v", cell)
	}
	if f.head() != approved || strings.TrimSpace(f.GitIn(f.work(), "status", "--porcelain")) != "" {
		t.Fatal("the merge was not undone")
	}
}

const outside = "F\n======\nFAIL: test_clock (test_clock.C.test_clock)\n----\nAssertionError: the clock ticked late\n\nFAILED (failures=1)"

func TestATestFailingInTheTicketsOwnFilesGoesBackToBuild(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	f.commitMain(map[string]string{"app/later.py": "VALUE = 1\n"})
	f.suite("FAILED tests/test_invite.py::test_invite - assert 'held' == 'sent'")
	if msg := f.refused("sent-back", "run", id); !strings.Contains(msg, "the test suite fails, so nothing was merged") {
		t.Fatal(msg)
	}
	if f.runs() != 1 || f.decision()["rejected_by"] != "merge station" || f.decision()["outcome"] != "REJECTED" || !f.Exists(".factory/worktrees/LOCAL-001/review/merge-findings.md") {
		t.Fatalf("runs %d %v", f.runs(), f.decision())
	}
	if f.cell()["stage"] != "built" || f.cell()["review"] != "REJECTED" {
		t.Fatal(f.cell()["stage"])
	}
}

func TestAFailureWhoseTestsCannotBeNamedGoesBackToBuild(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	f.commitMain(map[string]string{"app/later.py": "VALUE = 1\n"})
	f.suite("Segmentation fault")
	if msg := f.refused("sent-back", "run", id); !strings.Contains(msg, "goes back to the build station") || f.runs() != 1 {
		t.Fatal(msg)
	}
}

func TestAFailureOutsideThatPassesAgainMergesAsSuspectedFlaky(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	f.commitMain(map[string]string{"app/later.py": "VALUE = 1\n"})
	f.Write(".factory/worktrees/LOCAL-001/build.json", strings.Replace(f.Read(".factory/worktrees/LOCAL-001/build.json"), "{", `{"suspected_flaky": [{"test": "test_clock"}], `, 1))
	f.suite(outside, "pass")
	done := f.result("run", id)
	if done.Status != "MERGED" || f.runs() != 2 || done.SuspectedFlaky == nil {
		t.Fatalf("%+v runs %d", done, f.runs())
	}
	if !reflect.DeepEqual(done.SuspectedFlaky.Tests, []string{"test_clock.C.test_clock"}) || !reflect.DeepEqual(done.SuspectedFlaky.AlsoSuspectedByBuild, []string{"test_clock.C.test_clock"}) {
		t.Fatalf("%+v", done.SuspectedFlaky)
	}
	if g := f.gates("merge.rerun"); len(g) != 1 || g[0]["reason_code"] != "suspected-flaky" {
		t.Fatalf("%v", g)
	}
}

func stopped(t *testing.T) *fx {
	f := fixture(t, "approved")
	f.commitMain(map[string]string{"app/later.py": "VALUE = 1\n"})
	f.suite(outside, outside)
	done := f.result("run", id)
	if done.Status != "TESTS_FAILED_OUTSIDE" || f.runs() != 2 || !strings.Contains(done.Next, "retry-merge") {
		t.Fatalf("%+v", done)
	}
	return f
}

func TestASecondFailureOutsideStopsForAPersonWithNoRoundUsed(t *testing.T) {
	t.Parallel()
	f := stopped(t)
	cell := f.cell()
	retry := cell["merge_retry"].(map[string]any)
	if cell["stage"] != "approved" || !reflect.DeepEqual(retry["tests"], []any{"test_clock.C.test_clock"}) || retry["approved"] != f.decision()["head"] {
		t.Fatalf("%v", cell)
	}
	if f.decision()["outcome"] != "APPROVED" || f.Exists(".factory/worktrees/LOCAL-001/review/merge-findings.md") {
		t.Fatal("sent back")
	}
	if !strings.Contains(f.Read(".factory/worktrees/LOCAL-001/review/merge-retry.md"), "test_clock.C.test_clock") {
		t.Fatal("no findings for the person")
	}
	if msg := f.refused("merge-refused", "run", id); !strings.Contains(msg, "It waits for a person") {
		t.Fatal(msg)
	}
	if msg := f.refused("merge-refused", "run", id, "--retry"); !strings.Contains(msg, "--retry is a person's decision") {
		t.Fatal(msg)
	}
	if !f.plan("--by-person", "--retry").Allowed {
		t.Fatal("a person may try again")
	}
}

func TestTryTheMergeAgainRunsTheTestsAgainAndMerges(t *testing.T) {
	t.Parallel()
	f := stopped(t)
	f.suite("pass")
	done := f.result("run", id, "--by-person", "--retry")
	if done.Status != "MERGED" || f.runs() != 1 {
		t.Fatalf("%+v", done)
	}
	if _, ok := f.cell()["merge_retry"]; ok || f.cell()["stage"] != "merged" {
		t.Fatal("still stopped")
	}
}

func TestTriedAgainAndFailingOutsideAgainCountsTheStops(t *testing.T) {
	t.Parallel()
	f := stopped(t)
	f.suite(outside, outside)
	if done := f.result("run", id, "--by-person", "--retry"); done.Status != "TESTS_FAILED_OUTSIDE" {
		t.Fatal(done.Status)
	}
	if f.cell()["merge_retry"].(map[string]any)["stops"] != float64(2) || f.cell()["stage"] != "approved" {
		t.Fatal(f.cell()["merge_retry"])
	}
}

func TestSendItBackToTheBuilderIsAPersonsDecision(t *testing.T) {
	t.Parallel()
	f := stopped(t)
	f.refused("not-a-person", "send-back", id)
	sent := f.result("send-back", id, "--by-person")
	if sent.Status != "SENT_BACK" || !strings.Contains(f.Read(".factory/worktrees/LOCAL-001/review/merge-findings.md"), "the clock ticked late") {
		t.Fatalf("%+v", sent)
	}
	if _, ok := f.cell()["merge_retry"]; ok || f.cell()["stage"] != "built" {
		t.Fatal("not sent back")
	}
	f.refused("no-stopped-merge", "send-back", id, "--by-person")
}

func TestACommitAddedAfterTheStopVoidsTheApproval(t *testing.T) {
	t.Parallel()
	f := stopped(t)
	f.commitWork("app/extra.py", "LATER = True\n")
	f.refused("approval-void", "run", id)
	if f.cell()["stage"] != "built" {
		t.Fatal(f.cell()["stage"])
	}
}

func TestFailingPlacesAndTouches(t *testing.T) {
	t.Parallel()
	output := "FAILED tests/test_a.py::test_one - assert 1 == 2\nFAIL: test_b (pkg.test_b.T.test_b)\n FAIL  src/c.test.ts > adds\n" +
		"--- FAIL: TestD (0.00s)\nFAIL\texample.com/app/internal/d\t0.01s\n"
	places := FailingPlaces(output)
	if !reflect.DeepEqual(places, []string{"tests/test_a.py", "pkg.test_b.T.test_b", "src/c.test.ts", "example.com/app/internal/d"}) {
		t.Fatal(places)
	}
	own := []string{"tests/test_a.py", "pkg/test_b.py", "src/c.test.ts", "internal/d/d.go"}
	for _, p := range places {
		if !Touches(p, own) {
			t.Error(p)
		}
	}
	if !Touches("test_b.T.test_b", []string{"pkg/test_b.py"}) || Touches("test_clock.C.test_clock", []string{"tests/test_invite.py", "app/invite.py"}) ||
		Touches("example.com/app/internal/e", []string{"internal/d/d.go"}) || len(FailingPlaces("Segmentation fault")) != 0 {
		t.Fatal("touches")
	}
}

func TestByPersonInsideAFactoryExecutionIsRefused(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	f.Env["MACH_EXECUTION_ID"] = "exec-1"
	f.refused("not-a-person", "run", id, "--by-person")
}

func TestAnExpiredSecurityExceptionStopsTheMerge(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	f.edit(f.cellDir("review", "decision.json"), func(m map[string]any) {
		m["exceptions"] = []any{map[string]any{"round": "2", "seat": "security", "index": 1, "expires": "2001-01-01"}}
	})
	if msg := f.refused("exception-expired", "run", id); !strings.Contains(msg, "2/security/1 expired on 2001-01-01") {
		t.Fatal(msg)
	}
}

func TestStatusShowsTheMergeState(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	var s Status
	f.Mach("merge", "status", id).OK().Into(&s)
	if s.Stage != "approved" || s.Method != "local" || s.BranchCommit != f.head() || s.ApprovedCommit == nil || *s.ApprovedCommit != f.head() {
		t.Fatalf("%+v", s)
	}
}

func TestATicketWithoutItsOwnBranchHasNothingToMerge(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	f.edit(f.cellDir("cell.json"), func(m map[string]any) { m["isolation"] = "none" })
	f.refused("no-branch", "plan", id)
	f.Mach("merge", "plan", "LOCAL-999").Refused("no-cell")
}
