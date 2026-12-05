package build

import (
	"encoding/json/v2"
	"mach/internal/testkit"
	"os"
	"slices"
	"strings"
	"testing"

	"mach/internal/station/build/core"
)

// tests/test_build.py StepTest

func TestOrderAndStepKindAreEnforced(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.put(map[string]string{"app/invite.py": impl})
	if !strings.Contains(f.refused("plan-order", "build", "green", ticket, "T02"), "The next task is T01 [test], not T02") {
		t.Fatal("plan order")
	}
	if !strings.Contains(f.refused("wrong-step", "build", "green", ticket, "T01"), "complete it with 'red', not 'green'") {
		t.Fatal("wrong step")
	}
	f.refused("unknown-task", "build", "red", ticket, "T99")
}

func TestRedNeedsAChangeInsideThePlanAndAFailingTest(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.refused("changed-no-files", "build", "red", ticket, "T01")
	f.put(map[string]string{"tests/test_invite.py": redTest, "app/invite.py": impl})
	if !strings.Contains(f.refused("scope", "build", "red", ticket, "T01"), "files the plan did not give it: app/invite.py") {
		t.Fatal("scope")
	}
	os.Remove(f.work + "/app/invite.py")
	f.put(map[string]string{"tests/test_invite.py": "import unittest\n\n# FR-01 FR-02 FR-03 FR-04 FR-05 FR-07 INV-01 INV-02 INV-04\nclass T(unittest.TestCase):\n    def test_nothing(self):\n        pass\n"})
	if !strings.Contains(f.refused("red-before-green", "build", "red", ticket, "T01"), "never seen failing") {
		t.Fatal("a passing test")
	}
	before := f.log()[0]
	f.put(map[string]string{"tests/test_invite.py": redTest})
	var a StepAnswer
	f.Mach("build", "red", ticket, "T01").OK().Into(&a)
	if a.Suite != "red" || a.Next != "T02 [impl]" {
		t.Fatalf("red answered %+v", a)
	}
	if f.log()[1] != before || f.log()[0] != "test(SLICE-001): T01 Table-driven test of rules R1 to R5 — tests/test_invite.py [LOCAL-001]" {
		t.Fatalf("the branch: %v", f.log()[:2])
	}
	rec := f.build().Record
	if strings.Join(rec.TestFiles, ",") != "tests/test_invite.py" || rec.Tasks[0].FirstRun != "fail" {
		t.Fatalf("test_files %v first_run %q", rec.TestFiles, rec.Tasks[0].FirstRun)
	}
	if !strings.Contains(f.read("plan.md"), "- [x] T01 [test]") {
		t.Fatal("plan.md is not ticked")
	}
}

func TestATestTaskRunsOnlyItsNewTestWhereThatIsTrusted(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	var check map[string]any
	core.Decode(f.build().Record.TestFileCheck, &check)
	if check["trusted"] != true || !strings.Contains(*f.build().Record.TestFileCmd, "{files}") {
		t.Fatalf("the check %v", check)
	}
	f.through("T01", "T02")
	tasks := f.build().Record.Tasks
	if tasks[0].TestRun.Scope != "new tests only" || tasks[1].TestRun.Scope != "whole suite" {
		t.Fatalf("scopes %q %q", tasks[0].TestRun.Scope, tasks[1].TestRun.Scope)
	}
}

func TestTheWholeSuiteRunsWhereASingleFileRunIsNotTrusted(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.edit(func(r *core.Record) { r.TestFileCmd = nil })
	f.through("T01", "T01")
	if f.build().Record.Tasks[0].TestRun.Scope != "whole suite" {
		t.Fatal("the red did not run the whole suite")
	}
}

const mixedTests = "import unittest\nfrom app.invite import invite\n\nclass S(unittest.TestCase):\n" +
	"    def test_already_true(self):\n        \"\"\"AC-01 AC-02 AC-03 FR-06 FR-08 FR-09 INV-03\"\"\"\n        self.assertEqual(invite('x'), 'sent')\n" +
	"    def test_not_built_yet(self):\n        from app.invite import release\n        self.assertEqual(release('x'), 'released')\n"

func TestEachNewTestIsJudgedOnItsOwn(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.through("T01", "T02")
	f.put(map[string]string{"tests/test_scenarios.py": mixedTests})
	words := f.refused("red-before-green", "build", "red", ticket, "T03")
	if !strings.Contains(words, "1 of this task's 2 new test(s) already pass before any code is written (S.test_already_true)") {
		t.Fatalf("the refusal: %s", words)
	}
	f.Mach("build", "red", ticket, "T03", "--covered", "T02 already sends the invitation.").OK()
	task := f.build().Record.Tasks[2]
	var first map[string][]string
	core.Decode(task.TestsFirstRun, &first)
	if strings.Join(first["failed"], ",") != "S.test_not_built_yet" || strings.Join(first["passed"], ",") != "S.test_already_true" {
		t.Fatalf("tests_first_run %v", first)
	}
	if task.FirstRun != "fail" || task.TestRun.Scope != "new tests only" {
		t.Fatalf("task %+v", task)
	}
	d := f.build().Record.Deviations
	if last := d[len(d)-1]; last.Type != "test-passed-first-run" || !strings.Contains(last.Detail, "S.test_already_true") {
		t.Fatalf("deviation %+v", last)
	}
}

func TestCoveredGivenForTestsThatAllFailIsSaidNotRecorded(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.put(map[string]string{"tests/test_invite.py": redTest})
	var a StepAnswer
	f.Mach("build", "red", ticket, "T01", "--covered", "I thought earlier work covered it.").OK().Into(&a)
	if !strings.Contains(a.Note, "--covered was given but not needed") || len(f.build().Record.Deviations) != 0 {
		t.Fatalf("red answered %+v", a)
	}
}

func TestRedMustInvolveTheNewTest(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.edit(func(r *core.Record) {
		cmd := `python3 -c 'import sys; print("ImportError: Start directory is not importable"); sys.exit(1)'`
		r.TestCmd, r.TestFileCmd = &cmd, nil
	})
	f.put(map[string]string{"tests/test_invite.py": redTest})
	words := f.refused("red-attribution", "build", "red", ticket, "T01")
	if !strings.Contains(words, "never mentions the test you wrote (test_invite)") || !strings.Contains(words, "Start directory is not importable") ||
		!strings.Contains(words, "set-commands LOCAL-001") {
		t.Fatalf("the refusal: %s", words)
	}
	f.Mach("build", "red", ticket, "T01", "--unrelated-failure", "The runner prints only a summary line.").OK()
	if f.build().Record.Deviations[0].Type != "red-not-attributed" {
		t.Fatal("the override is not recorded")
	}
}

func TestGreenNeedsPassingTestsAndUntouchedCommittedTests(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.through("T01", "T01")
	f.put(map[string]string{"app/invite.py": "def invite(email):\n    return 'nope'\n"})
	if !strings.Contains(f.refused("suite-red", "build", "green", ticket, "T02"), "nothing was committed") {
		t.Fatal("a failing green")
	}
	f.put(map[string]string{"tests/test_invite.py": strings.ReplaceAll(redTest, "'sent'", "'nope'")})
	commits := len(f.log())
	if !strings.Contains(f.refused("frozen-tests", "build", "green", ticket, "T02"), "changes tests that are already committed: tests/test_invite.py") {
		t.Fatal("frozen tests")
	}
	if len(f.log()) != commits {
		t.Fatal("a refused step committed")
	}
	var a StepAnswer
	f.Mach("build", "green", ticket, "T02", "--amend-test", "The expected word was wrong in T01.").OK().Into(&a)
	if a.Suite != "green" || f.build().Record.Deviations[0].Type != "test-amended" || !strings.HasPrefix(f.log()[0], "feat(SLICE-001): T02 Invitation service") {
		t.Fatalf("green answered %+v", a)
	}
	// A refused green is counted on the task.
	if f.build().Record.Tasks[1].Attempts == nil || f.build().Record.Tasks[1].Attempts.GreenFailed < 1 {
		t.Fatalf("attempts %+v", f.build().Record.Tasks[1].Attempts)
	}
}

func TestATestThatPassesTheFirstTimeNeedsAReason(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.through("T01", "T02")
	f.put(map[string]string{"app/invite.py": impl2})
	f.refused("scope", "build", "red", ticket, "T03")
	f.GitIn(f.work, "checkout", "-q", "--", "app/invite.py")
	f.put(map[string]string{"tests/test_scenarios.py": "import unittest\nfrom app.invite import invite\n\nclass S(unittest.TestCase):\n    def test_again(self):\n        \"\"\"AC-01 AC-02 AC-03 FR-06 FR-08 FR-09 INV-03\"\"\"\n        self.assertEqual(invite('x'), 'sent')\n"})
	if !strings.Contains(f.refused("red-before-green", "build", "red", ticket, "T03"), "rerun with --covered") {
		t.Fatal("--covered")
	}
	var a StepAnswer
	f.Mach("build", "red", ticket, "T03", "--covered", "T02 already implements sending.").OK().Into(&a)
	rec := f.build().Record
	if a.Suite != "green" || rec.Tasks[2].FirstRun != "pass" || rec.Deviations[0].Type != "test-passed-first-run" {
		t.Fatalf("red answered %+v", a)
	}
}

func TestATestCommittedByAnEarlierTaskIsRecordedNotPadded(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.refused("written-early-no-test", "build", "red", ticket, "T01", "--written-early", "x")
	f.through("T01", "T02")
	f.put(map[string]string{"tests/test_scenarios.py": "x = 1\n"})
	f.refused("written-early-has-changes", "build", "red", ticket, "T03", "--written-early", "T01 wrote it")
	os.Remove(f.work + "/tests/test_scenarios.py")
	commits := len(f.log())
	var a StepAnswer
	f.Mach("build", "red", ticket, "T03", "--written-early", "T01 committed the scenario tests.").OK().Into(&a)
	if a.Commit != nil || a.Next != "T04 [impl]" || len(f.log()) != commits {
		t.Fatalf("red answered %+v", a)
	}
	rec := f.build().Record
	if rec.Tasks[2].FirstRun != "not-run" || rec.Deviations[0].Type != "test-written-early" {
		t.Fatalf("task %+v", rec.Tasks[2])
	}
}

func TestDoneKeepsAGreenSuiteGreen(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.through("T01", "T04")
	f.put(map[string]string{"README.md": "# Sample\n\nInvitations.\n", "app/invite.py": "broken("})
	f.refused("scope", "build", "done", ticket, "T05")
	if !strings.Contains(f.refused("suite-broken", "build", "done", ticket, "T05", "--allow-extra", "x"), "this change broke it") {
		t.Fatal("a broken suite at done")
	}
	f.GitIn(f.work, "checkout", "-q", "--", "app/invite.py")
	f.Mach("build", "done", ticket, "T05").OK()
	if !strings.HasPrefix(f.log()[0], "docs(SLICE-001): T05") {
		t.Fatalf("the branch: %s", f.log()[0])
	}
	var next NextAnswer
	f.Mach("build", "next", ticket).OK().Into(&next)
	if next.Status != "ALL_TASKS_DONE" {
		t.Fatalf("next: %+v", next)
	}
}

func TestStepsKeepByproductsOutOfTheChange(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	os.Remove(f.work + "/.gitignore")
	f.GitIn(f.work, "commit", "-qam", "the project forgot to ignore by-products")
	junk := map[string]string{"app/__pycache__/invite.cpython-312.pyc": "x", ".pytest_cache/v/cache/lastfailed": "{}", ".coverage": "x",
		"tests/__pycache__/t.pyc": "x"}
	f.put(junk)
	f.refused("changed-no-files", "build", "red", ticket, "T01")
	f.through("T01", "T05")
	f.put(junk)
	f.Mach("build", "finish", ticket).OK()
	for _, name := range strings.Fields(f.GitIn(f.work, "ls-files")) {
		if strings.Contains(name, "pycache") || strings.Contains(name, "coverage") {
			t.Fatalf("a by-product was committed: %s", name)
		}
	}
}

// tests/test_build.py AlreadyDoneTest

// throughCoveredScenarios has T02 implement everything, so the T03 scenarios pass at once and T04 has nothing left.
func throughCoveredScenarios(t *testing.T, scenario string) *fixture {
	f := started(t)
	f.through("T01", "T01")
	f.put(map[string]string{"app/invite.py": impl2})
	f.Mach("build", "green", ticket, "T02").OK()
	f.put(map[string]string{"tests/test_scenarios.py": scenario})
	f.Mach("build", "red", ticket, "T03", "--covered", "T02 already implements release.").OK()
	return f
}

func TestATaskAlreadyImplementedCompletesWithoutACommit(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := throughCoveredScenarios(t, scenarioTest)
	f.refused("changed-no-files", "build", "green", ticket, "T04")
	commits := f.log()
	var a StepAnswer
	f.Mach("build", "green", ticket, "T04", "--already-done", "T02 implemented release() together with invite().").OK().Into(&a)
	if a.Commit != nil || a.Suite != "green" || a.Next != "T05 [docs]" || !slices.Equal(f.log(), commits) {
		t.Fatalf("green answered %+v", a)
	}
	rec := f.build().Record
	task := rec.Tasks[3]
	if !task.Done() || task.Commit != nil || len(task.FilesChanged) != 0 || task.TestRun.ExitCode != 0 || !strings.Contains(task.Note, "already implemented") {
		t.Fatalf("task %+v", task)
	}
	var types []string
	for _, d := range rec.Deviations {
		types = append(types, *d.Task+":"+d.Type)
	}
	if strings.Join(types, ",") != "T03:test-passed-first-run,T04:impl-already-done" {
		t.Fatalf("deviations %v", types)
	}
	gates := f.events("gate.evaluated")
	last := gates[len(gates)-2:]
	if last[0].Data["gate"] != "build.green" || last[0].Data["reason_code"] != "changed-no-files" ||
		last[1].Data["gate"] != "changed-no-files" || last[1].Data["outcome"] != "override" || last[1].Data["reason_code"] != "impl-already-done" {
		t.Fatalf("gates %v %v", last[0].Data, last[1].Data)
	}
	completed := f.events("build.task_completed")
	if c := completed[len(completed)-1].Data; c["task"] != "T04" || c["step"] != "green" || c["commit"] != nil {
		t.Fatalf("task_completed %v", c)
	}
	if strings.Contains(f.read("lifecycle.jsonl"), "together with invite") {
		t.Fatal("the reason went to the lifecycle log")
	}
	f.put(map[string]string{"README.md": readme})
	f.Mach("build", "done", ticket, "T05").OK()
	var built BuiltAnswer
	f.Mach("build", "finish", ticket).OK().Into(&built)
	if built.Deviations != 2 {
		t.Fatalf("finish answered %+v", built)
	}
	var r map[string]any
	if err := json.Unmarshal([]byte(f.read("build-report.json")), &r); err != nil {
		t.Fatal(err)
	}
	if done, _ := r["impls_already_done"].([]any); len(done) != 1 || done[0] != "T04" {
		t.Fatalf("impls_already_done %v", r["impls_already_done"])
	}
}

func TestAlreadyDoneIsRefusedWhenTheTaskChangedFiles(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := throughCoveredScenarios(t, scenarioTest)
	f.put(map[string]string{"app/invite.py": impl2 + "\n# more\n"})
	if !strings.Contains(f.refused("already-done-has-changes", "build", "green", ticket, "T04", "--already-done", "x"), "has uncommitted changes: app/invite.py") {
		t.Fatal("changes")
	}
	f.put(map[string]string{"app/other.py": "x = 1\n"})
	f.refused("already-done-has-changes", "build", "green", ticket, "T04", "--already-done", "x", "--allow-extra", "y")
	rec := f.build().Record
	if rec.Tasks[3].Done() || len(rec.Deviations) != 1 {
		t.Fatal("an override was recorded")
	}
}

func TestAlreadyDoneIsRefusedWhenNoCommittedTestNamesAnID(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := throughCoveredScenarios(t, scenarioTest)
	f.edit(func(r *core.Record) { r.Tasks[3].IDs = append(r.Tasks[3].IDs, "FR-99") })
	if !strings.Contains(f.refused("already-done-not-covered", "build", "green", ticket, "T04", "--already-done", "x"), "none names FR-99") {
		t.Fatal("not covered")
	}
}

func TestRedRefusesATestThatLeavesOutOrRespellsAnID(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.through("T01", "T01")
	f.put(map[string]string{"app/invite.py": impl2})
	f.Mach("build", "green", ticket, "T02").OK()
	f.put(map[string]string{"tests/test_scenarios.py": strings.Replace(scenarioTest, "FR-06 ", "fr06 ", 1)})
	words := f.refused("red-ids-not-named", "build", "red", ticket, "T03", "--covered", "T02 already implements release.")
	if !strings.Contains(words, "no test names FR-06 (found in another spelling: FR-06)") || !strings.Contains(words, "FR-02, not fr02 or FR_02") {
		t.Fatalf("the refusal: %s", words)
	}
	f.put(map[string]string{"tests/test_scenarios.py": scenarioTest})
	f.Mach("build", "red", ticket, "T03", "--covered", "T02 already implements release.").OK()
}

func TestAlreadyDoneIsRefusedWhenTheSuiteFails(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.through("T01", "T01")
	if !strings.Contains(f.refused("suite-red", "build", "green", ticket, "T02", "--already-done", "x"), "so the task is not already done") {
		t.Fatal("a failing suite")
	}
	if rec := f.build().Record; rec.Tasks[1].Done() || len(rec.Deviations) != 0 {
		t.Fatal("something was recorded")
	}
}

func TestAlreadyDoneIsForGreenAlone(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	for _, step := range [][2]string{{"red", "T01"}, {"done", "T05"}} {
		if code := f.Mach("build", step[0], ticket, step[1], "--already-done", "x").Code; code != 2 {
			t.Fatalf("%s --already-done ended with %d", step[0], code)
		}
	}
	f.refused("wrong-step", "build", "green", ticket, "T01", "--already-done", "x")
}

// tests/test_build.py AlreadyDoneWithoutIdsTest

func TestAlreadyDoneIsRefusedWhenThePlanGivesTheTaskNoIDs(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := throughCoveredScenarios(t, scenarioTest)
	f.edit(func(r *core.Record) { r.Tasks[3].IDs = []string{} })
	if !strings.Contains(f.refused("already-done-no-ids", "build", "green", ticket, "T04", "--already-done", "x"), "gives none") {
		t.Fatal("no IDs")
	}
}

// tests/test_build.py RefusalCodeTest

func TestRefusalsAreLoggedWithTheirOwnCode(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.Mach("build", "start", ticket)
	f.Mach("build", "red", ticket, "T01")
	f.Mach("build", "red", ticket, "T99")
	f.put(map[string]string{"app/invite.py": impl})
	f.Mach("build", "green", ticket, "T01")
	f.Mach("build", "finish", ticket)
	f.Mach("build", "revise", ticket)
	f.Mach("build", "next", ticket, "--lane", "L9") // next is not a gate: never logged
	want := [][2]string{{"build.start", "already-started"}, {"build.red", "changed-no-files"}, {"build.red", "unknown-task"},
		{"build.green", "wrong-step"}, {"build.finish", "not-finished"}, {"build.revise", "wrong-stage"}}
	if got := f.refusedCodes(); !slices.Equal(got, want) {
		t.Fatalf("logged refusals %v", got)
	}
}
