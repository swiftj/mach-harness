package suite

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"mach/internal/station/build/core"
	"mach/internal/testkit"
)

// The flaky test: it fails while a flag file exists (removing the "once" flag as it fails, so it passes the next time,
// or keeping the "always" flag), and counts every run.
const flakyTest = `import os
import unittest

ONCE, ALWAYS, COUNT = %q, %q, %q


class F(unittest.TestCase):
    def test_sometimes(self):
        with open(COUNT, "a") as handle:
            handle.write("x")
        if os.path.exists(ALWAYS):
            self.fail("the clock moved")
        if os.path.exists(ONCE):
            os.remove(ONCE)
            self.fail("the clock moved")
`

type flags struct{ once, always, count string }

func (f flags) runs(t *testing.T) int {
	data, _ := os.ReadFile(f.count)
	return len(data)
}

// flakyBuild is the fixture with a flaky test committed on the ticket's branch before this step, outside the ticket's
// own files.
func flakyBuild(t *testing.T) (*testkit.Project, flags) {
	t.Helper()
	p := testkit.Fixture(t, "building")
	dir := t.TempDir()
	f := flags{filepath.Join(dir, "once"), filepath.Join(dir, "always"), filepath.Join(dir, "count")}
	put(t, work(p), map[string]string{"tests/test_flaky.py": fmt.Sprintf(flakyTest, f.once, f.always, f.count)})
	p.GitIn(work(p), "add", "tests/test_flaky.py")
	p.GitIn(work(p), "commit", "-q", "-m", "a test of the project's own")
	return p, f
}

// 0.38.1: test_build_flaky.py FlakyTest.
func TestAFailureOutsideTheTicketThatPassesAgainIsSuspectedFlaky(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	p, f := flakyBuild(t)
	put(t, "/", map[string]string{f.once: ""})
	s := open(t, p)
	task := s.B.Record.Task("T04")
	run, err := s.RunSuiteToPass("green", task, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !run.Passed || run.SuspectedFlaky == nil || f.runs(t) != 2 {
		t.Fatalf("run: %+v, runs %d", run, f.runs(t))
	}
	words := FlakyWords(run)
	contains(t, words, "recorded as suspected flaky", "test_sometimes")
	if strings.Contains(words, "—") {
		t.Error("an em dash")
	}
	if err := s.B.Save(); err != nil {
		t.Fatal(err)
	}
	entries := FlakyReport(disk(t, p))
	if len(entries) != 1 {
		t.Fatalf("entries: %+v", entries)
	}
	e := entries[0]
	if e.Step != "green" || *e.Task != "T04" || e.FirstRun.Passed || !e.SecondRun.Passed || e.Command != "python3 -m unittest discover -s tests" {
		t.Fatalf("entry: %+v", e)
	}
	if len(e.Tests) != 1 || e.Tests[0].File != "tests/test_flaky.py" || !strings.Contains(e.Tests[0].Name, "test_sometimes") {
		t.Fatalf("tests: %+v", e.Tests)
	}
	contains(t, *e.FirstRun.OutputTail, "the clock moved")
	if e.RanOn == nil || *e.RanOn != s.B.Head() || e.SecondRun.OutputTail != nil {
		t.Errorf("entry: %+v", e)
	}
	if g := gates(t, p, "build.green"); len(g) == 0 || g[len(g)-1]["reason_code"] != "suspected-flaky" || g[len(g)-1]["outcome"] != "pass" {
		t.Errorf("gate: %v", g)
	}
}

func TestASecondFailureIsARealFailure(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	p, f := flakyBuild(t)
	put(t, "/", map[string]string{f.always: ""})
	s := open(t, p)
	run, err := s.RunSuiteToPass("green", s.B.Record.Task("T04"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if run.Passed || f.runs(t) != 2 || run.SuspectedFlaky != nil {
		t.Fatalf("%+v", run)
	}
	contains(t, run.RanTwice, "was run once more; it failed again, so it is a real failure")
	if len(FlakyReport(s.B.Record)) != 0 {
		t.Error("nothing recorded")
	}
}

func TestAFailureInTheTicketsOwnTestsIsNeverRunAgain(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	p, f := flakyBuild(t)
	put(t, "/", map[string]string{f.once: ""})
	put(t, work(p), map[string]string{"app/invite.py": "def invite(email):\n    return 'not sent'\n"})
	s := open(t, p)
	run, err := s.RunSuiteToPass("green", s.B.Record.Task("T04"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if run.Passed || f.runs(t) != 1 || run.RanTwice != "" {
		t.Fatalf("the ticket's own test failed too, so the suite ran once: %+v", run)
	}
}

func TestAFlakyTestFileTheTicketChangedIsItsOwn(t *testing.T) {
	t.Parallel()
	p, _ := flakyBuild(t)
	s := open(t, p)
	if !s.OutsideTicket([]FailingTest{{Name: "x", File: "tests/test_flaky.py"}}) {
		t.Error("a test of the project's own")
	}
	if s.OutsideTicket([]FailingTest{{Name: "x", File: "tests/test_invite.py"}}) {
		t.Error("a test file this ticket committed")
	}
	put(t, work(p), map[string]string{"tests/test_flaky.py": "# changed\n", "app/invite.py": "# changed\n"})
	if s.OutsideTicket([]FailingTest{{Name: "x", File: "tests/test_flaky.py"}}) {
		t.Error("a file this ticket changed, uncommitted")
	}
	if s.OutsideTicket([]FailingTest{{Name: "example.com/mod/app", Folder: "app"}}) {
		t.Error("a Go package folder it changed a file in")
	}
	if !s.OutsideTicket([]FailingTest{{Name: "example.com/mod/clock", Folder: "clock"}}) {
		t.Error("a package it did not touch")
	}
	s.Hooks.TicketFiles = func(*core.Build) ([]string, error) { return []string{"clock/clock.go"}, nil }
	if s.OutsideTicket([]FailingTest{{Name: "example.com/mod/clock", Folder: "clock"}}) {
		t.Error("a package the ticket's committed changes touched")
	}
}

// 0.38.1: test_build_flaky.py FailingTestsTest.
func TestFailingTestsOfEachRunner(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	put(t, dir, map[string]string{"tests/test_x.py": "", "pkg/tests/test_y.py": "", "go.mod": "module example.com/mod\n"})
	s := fakeIn(t, dir, nil)
	s.B.Git(dir, "init", "-q")
	for output, want := range map[string][]FailingTest{
		"FAILED tests/test_x.py::T::test_a - AssertionError\nERROR tests/test_x.py\n": {
			{Name: "tests/test_x.py::T::test_a", File: "tests/test_x.py"}, {Name: "tests/test_x.py", File: "tests/test_x.py"}},
		"FAIL: test_a (test_x.T)\n":                                         {{Name: "test_x.T.test_a", File: "tests/test_x.py"}},
		"ERROR: test_b (pkg.tests.test_y.T.test_b)\n":                       {{Name: "pkg.tests.test_y.T.test_b", File: "pkg/tests/test_y.py"}},
		" FAIL  src/clock.test.ts > clock > ticks\n":                        {{Name: "src/clock.test.ts > clock > ticks", File: "src/clock.test.ts"}},
		"  1) [chromium] › e2e/login.spec.ts:12:5 › signs in\n":             {{Name: "e2e/login.spec.ts > signs in", File: "e2e/login.spec.ts"}},
		"--- FAIL: TestTick (0.00s)\nFAIL\texample.com/mod/clock\t0.012s\n": {{Name: "example.com/mod/clock", Folder: "clock"}},
	} {
		if got := s.FailingTests(output); !reflect.DeepEqual(got, want) {
			t.Errorf("%q:\n got %+v\nwant %+v", output, got, want)
		}
	}
	for _, output := range []string{"Segmentation fault\n", "FAIL: test_a (nowhere.T)\n", "test clock::tick ... FAILED\n",
		"FAIL\tgithub.com/other/thing\t0.01s\n"} {
		if got := s.FailingTests(output); got != nil {
			t.Errorf("%q is not read: %+v", output, got)
		}
	}
}

// What the join copies: a lane's suspected flaky runs on its tasks are in the build's report once.
func TestFlakyReportReadsTheLanesTasks(t *testing.T) {
	t.Parallel()
	entry := FlakyEntry{Step: "green", Task: ptr("T01"), At: "x", Command: "c", Tests: []FailingTest{{Name: "n", File: "f"}}}
	rec := &core.Record{Tasks: []core.Task{{ID: "T01", SuspectFlaky: core.Raw([]FlakyEntry{entry})}}}
	rec.SuspectedFlaky = []FlakyEntry{entry}
	if got := FlakyReport(rec); len(got) != 1 || got[0].Step != "green" {
		t.Fatalf("%+v", got)
	}
}
