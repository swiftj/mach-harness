package build

import (
	"mach/internal/testkit"
	"slices"
	"strings"
	"testing"

	"fmt"
	"mach/internal/station/build/checks"
	"mach/internal/station/build/core"
	"mach/internal/station/build/report"
	"mach/internal/work"
)

// tests/test_build.py FinishTest

func TestFinishRefusesUnfinishedWork(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.through("T01", "T02")
	f.put(map[string]string{"notes.txt": "x"})
	words := f.refused(NotFinished, "build", "finish", ticket)
	for _, want := range []string{"Tasks not done: T03, T04, T05", "Uncommitted changes in the ticket's working copy: notes.txt",
		"stash push --include-untracked", "nothing is lost", "No test names these spec IDs:"} {
		if !strings.Contains(words, want) {
			t.Fatalf("the refusal lacks %q: %s", want, words)
		}
	}
	if !strings.Contains(words, "INV-03") || !strings.Contains(words, "FR-06") {
		t.Fatalf("the untraced IDs: %s", words)
	}
	if f.gate("build.finish")["reason_code"] != NotFinished {
		t.Fatalf("the finish's gate: %v", f.gate("build.finish"))
	}
}

func TestFinishWritesTheReport(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.through("T01", "T05")
	var a BuiltAnswer
	f.Mach("build", "finish", ticket).OK().Into(&a)
	if a.Status != "BUILT" || a.Tasks != 5 || a.SeenFailingFirst != 2 || a.Deviations != 0 || a.Lint != "none configured" {
		t.Fatalf("finish answered %+v", a)
	}
	r, _, err := report.Read(f.build().Root())
	if err != nil {
		t.Fatal(err)
	}
	files := slices.Clone(r.FilesChanged)
	slices.Sort(files)
	if strings.Join(files, ",") != "README.md,app/invite.py,tests/test_invite.py,tests/test_scenarios.py" {
		t.Fatalf("files_changed %v", files)
	}
	if r.ReviewLoop != 0 || r.HumanReviewRequired || !r.Tests.Passed {
		t.Fatalf("the report %+v", r)
	}
	if f.cell().Stage != work.Built {
		t.Fatal("the ticket is not built")
	}
	if !strings.Contains(f.refused("wrong-stage", "build", "red", ticket, "T01"), "already built") {
		t.Fatal("a step after the finish")
	}
	f.refused("wrong-stage", "build", "finish", ticket)
	if f.events("station.exited")[len(f.events("station.exited"))-1].Data["outcome"] != "built" {
		t.Fatal("no station.exited built")
	}
}

func TestTheBuildReportSaysWhereTheTimeWent(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.through("T01", "T05")
	f.Mach("build", "finish", ticket).OK()
	r, _, _ := report.Read(f.build().Root())
	var shape []string
	for _, s := range r.Timing.Steps {
		shape = append(shape, s.Task+":"+s.Kind+":"+work.Val(s.Tests))
		if s.TestSeconds == nil || s.SinceStep == nil {
			t.Fatalf("a step without its times: %+v", s)
		}
	}
	if strings.Join(shape, ",") != "T01:test:new tests only,T02:impl:whole suite,T03:test:new tests only,T04:impl:whole suite,T05:docs:whole suite" {
		t.Fatalf("steps %v", shape)
	}
	if r.Tests.ReusedFrom != "T05" || !r.Tests.Passed {
		t.Fatalf("the final run %+v", r.Tests)
	}
	if !strings.Contains(r.Timing.Note, "includes any time the build sat idle") {
		t.Fatal("the timing's note")
	}
}

func TestTheFinalRunIsMadeAgainWhenTheCodeIsNotWhatTheLastStepRan(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.through("T01", "T05")
	f.put(map[string]string{"NOTES.txt": "a commit that no task made\n"})
	f.GitIn(f.work, "add", "NOTES.txt")
	f.GitIn(f.work, "commit", "-q", "-m", "stray")
	f.Mach("build", "finish", ticket).OK()
	r, _, _ := report.Read(f.build().Root())
	if r.Tests.ReusedFrom != "" || r.Tests.RanOn == "" || r.Tests.Log != report.SuiteLog {
		t.Fatalf("the final run %+v", r.Tests)
	}
	if !strings.Contains(f.read(report.SuiteLog), "exit code: 0") {
		t.Fatal("the suite's log")
	}
}

func TestTheReportCountsNewTestsSeenFailingOneByOne(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.through("T01", "T05")
	f.Mach("build", "finish", ticket).OK()
	r, _, _ := report.Read(f.build().Root())
	if strings.Join(r.NewTestsFirstRun.CheckedTasks, ",") != "T01,T03" || r.NewTestsFirstRun.SeenFailing < 2 || len(r.NewTestsFirstRun.AlreadyPassing) != 0 {
		t.Fatalf("new_tests_first_run %+v", r.NewTestsFirstRun)
	}
}

func TestALintFailureOpensAFixTaskAndStylingIsReported(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.edit(func(r *core.Record) { cmd := "python3 -c 'raise SystemExit(1)'"; r.LintCmd = &cmd })
	f.through("T01", "T04")
	f.put(map[string]string{"README.md": "x\n", "web/Card.tsx": "<div style={{color: \"red\"}}>\n<p className=\"t\" color=\"#3b82f6\">\n<a href=\"#top\">\n"})
	f.Mach("build", "done", ticket, "T05", "--allow-extra", "sample interface file").OK()
	words := f.refused(NotFinished, "build", "finish", ticket)
	if !strings.Contains(words, "The linter reports problems") || !strings.Contains(words, "L-T01") {
		t.Fatalf("the refusal: %s", words)
	}
	f.edit(func(r *core.Record) { cmd := "no-such-linter-xyz"; r.LintCmd = &cmd })
	f.put(map[string]string{"README.md": "x \n"})
	f.Mach("build", "green", ticket, "L-T01").OK()
	var a BuiltAnswer
	f.Mach("build", "finish", ticket).OK().Into(&a)
	if a.Lint != "unverified" || a.StylingFindings != 2 || a.Deviations != 2 {
		t.Fatalf("finish answered %+v", a)
	}
}

func TestFinishIsRefusedWhileTheLanesAreOpen(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "lanes-open")
	f.refused("lanes-open", "build", "finish", ticket)
}

// A finished build whose whole suite fails on a test outside its plan repairs itself in place: the finish opens a
// repair task, nothing built is set aside, a builder fixes it and finishes. No re-plan and no person.
func TestAFinishedBuildWithAFailingSuiteOpensARepairTaskAndCarriesOn(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.through("T01", "T05")
	// An earlier slice's test holds a list this ticket outdated; no task of the plan names either file.
	f.put(map[string]string{"ROUTES.txt": "home\n", "tests/test_route_list.py": "import unittest\n\nclass Routes(unittest.TestCase):\n    def test_every_route_is_listed(self):\n        self.assertEqual(open('ROUTES.txt').read().split(), ['home', 'invite'])\n"})
	f.GitIn(f.work, "add", "-A")
	f.GitIn(f.work, "commit", "-q", "-m", "an earlier slice's list")
	words := f.refused(NotFinished, "build", "finish", ticket)
	if !strings.Contains(words, "R-T01") || !strings.Contains(words, "nothing built is set aside") || !strings.Contains(words, "test_every_route_is_listed") {
		t.Fatalf("the refusal: %s", words)
	}
	done := 0
	for _, task := range f.build().Record.Tasks {
		if task.Done() {
			done++
		}
	}
	if done != 5 || len(f.build().Record.Tasks) != 6 {
		t.Fatalf("the five built tasks stand and one repair task is open: %d done of %d", done, len(f.build().Record.Tasks))
	}
	gates := f.events("gate.evaluated")
	if last := gates[len(gates)-1]; last.Data["gate"] != "build.finish" || last.Data["opened_task"] != "R-T01" {
		t.Fatalf("the gate says which task it opened: %v", last.Data)
	}
	f.put(map[string]string{"ROUTES.txt": "home\ninvite\n"})
	f.Mach("build", "green", ticket, "R-T01").OK()
	var a BuiltAnswer
	f.Mach("build", "finish", ticket).OK().Into(&a)
	if a.Status != "BUILT" || a.Tasks != 6 {
		t.Fatalf("finish answered %+v", a)
	}
}

// After three repairs in a round the station opens no more by itself; a person's word opens another.
func TestAPersonsWordOpensAnotherRepairTaskAfterTheStationsOwn(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	f := started(t)
	f.through("T01", "T05")
	f.put(map[string]string{"tests/test_always_red.py": "import unittest\n\nclass Red(unittest.TestCase):\n    def test_red(self):\n        self.fail('nothing fixes this')\n"})
	f.GitIn(f.work, "add", "-A")
	f.GitIn(f.work, "commit", "-q", "-m", "a test nothing fixes")
	f.edit(func(r *core.Record) {
		for i := 1; i <= checks.MaxRepairs; i++ {
			loop := r.Loop
			r.Tasks = append(r.Tasks, core.Task{ID: fmt.Sprintf("R-T%02d", i), Kind: "impl", Status: "done", AddedBy: checks.RepairAddedBy, TaskLoop: &loop, IDs: []string{}, Files: []string{}})
		}
	})
	words := f.refused(NotFinished, "build", "finish", ticket)
	if !strings.Contains(words, "repair "+ticket) || strings.Contains(words, "R-T04") {
		t.Fatalf("the refusal: %s", words)
	}
	var a RepairAnswer
	f.Mach("build", "repair", ticket, "--by", "Dana Smith", "--guidance", "Add the three routes to the route list test.").OK().Into(&a)
	if a.Status != "REPAIR-OPEN" || a.Task != "R-T04" {
		t.Fatalf("a person's word opens another: %+v", a)
	}
	tasks := f.build().Record.Tasks
	if last := tasks[len(tasks)-1]; last.Done() || !strings.Contains(last.Text, "Dana Smith said: Add the three routes") {
		t.Fatalf("the task carries the person's words: %+v", last)
	}
	f.refused("task-open", "build", "repair", ticket)
}
