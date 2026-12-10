package build

import (
	"slices"
	"strings"
	"testing"

	"mach/internal/station/build/core"
	"mach/internal/testkit"
)

// Every test is written before any code, at the same time. A test written ahead for a task still open is left for its
// own step; a code task is completed when its own tests pass, with the tests of code still to come failing as
// expected; and the build finishes with the whole suite passing.
func TestEveryTestIsWrittenBeforeAnyCode(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	// Both test tasks' files, written at once before any step.
	f.put(map[string]string{"tests/test_invite.py": redTest, "tests/test_scenarios.py": scenarioTest})
	f.Mach("build", "red", ticket, "T01").OK()
	if left := f.GitIn(f.work, "status", "--porcelain"); !strings.Contains(left, "tests/test_scenarios.py") {
		t.Fatalf("the test written ahead for T03 was not left for its own step: %q", left)
	}
	// T02's code makes its own test pass; T03's test still fails, for want of T04's code.
	f.put(map[string]string{"app/invite.py": impl})
	var a StepAnswer
	f.Mach("build", "green", ticket, "T02").OK().Into(&a)
	if a.Suite != "red" || !(strings.Contains(a.Note, "as expected") || strings.Contains(a.Note, "expected to fail")) {
		t.Fatalf("T02 holds with T03's test still failing: %+v", a)
	}
	if left := f.GitIn(f.work, "status", "--porcelain"); !strings.Contains(left, "tests/test_scenarios.py") {
		t.Fatalf("T03's test was committed by another task: %q", left)
	}
	f.Mach("build", "red", ticket, "T03").OK() // already written; seen failing; committed now
	f.put(map[string]string{"app/invite.py": impl2})
	f.Mach("build", "green", ticket, "T04").OK().Into(&a)
	if a.Suite != "green" {
		t.Fatalf("with every code task done the suite is green: %+v", a)
	}
	f.put(map[string]string{"README.md": readme})
	f.Mach("build", "done", ticket, "T05").OK()
	f.Mach("build", "finish", ticket).OK()
}

// A code task whose own test fails is still refused: only tests whose code is still to come may be red.
func TestACodeTaskWhoseOwnTestFailsIsStillRefused(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.put(map[string]string{"tests/test_invite.py": redTest, "tests/test_scenarios.py": scenarioTest})
	f.Mach("build", "red", ticket, "T01").OK()
	f.put(map[string]string{"app/invite.py": "def invite(email):\n    return 'wrong'\n"})
	f.refused("suite-red", "build", "green", ticket, "T02")
}

// A test task's line may name more than its test: code written later, a document. Its test is written when its test
// files are there, whatever else the line names; and its writer is told which of the files are its tests.
func TestATestIsWrittenWhenItsTestFilesAreThere(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.edit(func(r *core.Record) {
		byID := map[string]core.Task{}
		for _, task := range r.Tasks {
			byID[task.ID] = task
		}
		first, second := byID["T01"], byID["T03"]
		first.Files = append(slices.Clone(first.Files), "app/later.py", "CLAUDE.md")
		second.Files = []string{"docs/cases.txt"} // no test file MACH knows: every file it names counts, as before
		r.Tasks = []core.Task{first, second, byID["T02"], byID["T04"], byID["T05"]}
	})
	var handed TestsAnswer
	f.Mach("build", "tests", ticket).OK().Into(&handed)
	if len(handed.Units) != 2 || handed.Units[0].Written || handed.Units[1].Written {
		t.Fatalf("nothing is written yet: %+v", handed)
	}
	if got := strings.Join(handed.Units[0].Files, ","); got != "tests/test_invite.py,app/later.py,CLAUDE.md" {
		t.Errorf("the unit still names every file of the task's line: %s", got)
	}
	prompt := handed.Units[0].Prompt
	if !strings.Contains(prompt, "Create or change only `tests/test_invite.py`.") || !strings.Contains(prompt, "also names `app/later.py`, `CLAUDE.md`") {
		t.Errorf("the writer is told which file is its test and which are not: %s", prompt)
	}
	if !strings.Contains(handed.Units[1].Prompt, "Create or change only `docs/cases.txt`. Touch no other file") {
		t.Errorf("a task with no test file MACH knows is told its files as before: %s", handed.Units[1].Prompt)
	}
	f.put(map[string]string{"tests/test_invite.py": redTest})
	f.Mach("build", "tests", ticket).OK().Into(&handed)
	if !handed.Units[0].Written || handed.Units[1].Written {
		t.Fatalf("T01's test is there, though the code and the document its line names are not; T03's file is not: %+v", handed.Units)
	}
	f.put(map[string]string{"docs/cases.txt": "cases\n"})
	f.Mach("build", "tests", ticket).OK().Into(&handed)
	if !handed.Units[1].Written {
		t.Fatalf("T03's only file is there: %+v", handed.Units[1])
	}
}

// A plan that puts its tests first: the builder is stopped at them, they are handed out to be written at the same
// time, and the builder started again carries on through them and the code.
func TestTestsInARowAreHandedOutAtOnceAndTheBuilderCarriesOn(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.edit(func(r *core.Record) { // the plan's tests first: T01, T03, then the code
		byID := map[string]core.Task{}
		for _, task := range r.Tasks {
			byID[task.ID] = task
		}
		r.Tasks = []core.Task{byID["T01"], byID["T03"], byID["T02"], byID["T04"], byID["T05"]}
	})
	var next NextAnswer
	f.Mach("build", "next", ticket).OK().Into(&next)
	if next.Status != "TESTS" || strings.Join(next.Lanes, ",") != "T01,T03" || !strings.Contains(next.Next, "build tests") {
		t.Fatalf("the builder is stopped at the tests: %+v", next)
	}
	var handed TestsAnswer
	f.Mach("build", "tests", ticket).OK().Into(&handed)
	if handed.Status != "TESTS" || len(handed.Units) != 2 || handed.Units[0].Written || !strings.Contains(handed.Units[1].Prompt, "run no git command") ||
		!strings.Contains(handed.Units[1].Prompt, "tests/test_scenarios.py") {
		t.Fatalf("%+v", handed)
	}
	// Their agents write both at once.
	f.put(map[string]string{"tests/test_invite.py": redTest, "tests/test_scenarios.py": scenarioTest})
	f.Mach("build", "next", ticket).OK().Into(&next)
	if next.Task != "T01" {
		t.Fatalf("handed out, the builder carries on: %+v", next)
	}
	f.Mach("build", "red", ticket, "T01").OK()
	f.Mach("build", "red", ticket, "T03").OK()
	f.put(map[string]string{"app/invite.py": impl})
	f.Mach("build", "green", ticket, "T02").OK()
	f.put(map[string]string{"app/invite.py": impl2})
	f.Mach("build", "green", ticket, "T04").OK()
	f.put(map[string]string{"README.md": readme})
	f.Mach("build", "done", ticket, "T05").OK()
	f.Mach("build", "finish", ticket).OK()
	f.Mach("build", "tests", ticket).OK().Into(&handed)
	if handed.Status != "NONE" {
		t.Fatalf("nothing is left to hand out: %+v", handed)
	}
}
