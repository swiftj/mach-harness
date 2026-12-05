package suite

import (
	"encoding/json/jsontext"
	"mach/internal/testkit"
	"strings"
	"testing"

	"mach/internal/refusal"
	"mach/internal/station/build/core"
)

// A whole run counts in whole_suite, keeps the limit the start recorded, and reads the fixture's records.
func TestRunTestsCountsAWholeRun(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	_, s := building(t)
	before := *s.B.Record.WholeSuite
	run, err := s.RunTests(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !run.Passed || run.LimitSeconds != 300 || run.Command != "python3 -m unittest discover -s tests" {
		t.Fatalf("run: %+v", run)
	}
	w := s.B.Record.WholeSuite
	if w.Runs != before.Runs+1 || w.LastAt == before.LastAt || w.LastPassed == nil || !*w.LastPassed {
		t.Fatalf("whole_suite: %+v", w)
	}
	if run.Slowest != nil {
		t.Errorf("unittest gives nothing per file, so nothing is recorded: %+v", run.Slowest)
	}
	if _, ok := s.B.Record.WholeSuite.Rest["slowest"]; ok {
		t.Error("whole_suite.slowest was written for unittest")
	}
}

func TestNoTestCommandIsRefused(t *testing.T) {
	t.Parallel()
	_, s := building(t)
	s.B.Record.TestCmd = nil
	_, err := s.RunTests(nil)
	contains(t, refused(t, err, "no-test-command"), "set-commands LOCAL-001 --test-cmd")
}

// 0.38.1: test_fast_builds.py TimeLimitTest, StartTest (the baseline stopped by the limit).
func TestTheTimeLimitStopsARunWithoutCallingItAFailure(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	p, s := building(t)
	config(t, p, `{"audit": {"timeouts": {"test": 1}}}`)
	s = open(t, p)
	s.B.Record.TestCmd = ptr(sleepCmd)
	if got := s.SuiteLimit(); got != 1 {
		t.Fatalf("limit %d, want the setting's 1", got)
	}
	runs := s.B.Record.WholeSuite.Runs
	task := s.B.Record.Task("T04")
	s.B.Record.WholeSuite.LastSeconds, s.B.Record.WholeSuite.LastAt = ptr(100.0), "2026-12-04T08:00:00+00:00" // a checkpoint is due
	_, err := s.JudgeStep("green", task, []string{"app/invite.py"})
	words := refused(t, err, LimitCode)
	contains(t, words, "T04: The whole suite was stopped at 1 seconds by the time limit", "not a test failure",
		"The last full run of the whole suite took", "set audit.timeouts.test in .factory/config.json")
	if strings.Contains(words, "does not pass") {
		t.Error("a stopped run is not a failing suite")
	}
	if err := s.RefusedAttempt(task, err); !strings.Contains(err.Error(), "stopped at 1 seconds") {
		t.Fatalf("the refusal changed: %v", err)
	}
	rec := disk(t, p)
	if rec.Task("T04").Attempts != nil {
		t.Error("a stopped run is not one of the task's tries")
	}
	if rec.WholeSuite.Runs != runs+1 || rec.WholeSuite.LastPassed == nil || !*rec.WholeSuite.LastPassed {
		t.Errorf("the stopped run is counted, kept on refusal, and moves nothing else: %+v", rec.WholeSuite)
	}

	// The baseline stopped by the limit: building cannot start.
	s = open(t, p)
	s.B.Record.TestCmd = ptr(sleepCmd)
	_, err = s.BaselineRun()
	contains(t, refused(t, err, LimitCode), "The baseline could not finish", "stopped at 1 seconds by the time limit", "start again (mach build start LOCAL-001)")
}

func TestLimitWithoutASetting(t *testing.T) {
	t.Parallel()
	p, s := building(t)
	s.B.Record.WholeSuite = nil
	if got := s.SuiteLimit(); got != FirstRunLimit {
		t.Errorf("the audit measured nothing: %d, want 900", got)
	}
	config(t, p, `{}`)
	put(t, p.Path(".factory"), map[string]string{"audit-report.json": `{"commands": {"test": {"command": "x", "status": "pass", "seconds": 200}}}`})
	s = open(t, p)
	s.B.Record.WholeSuite = nil
	if got := s.SuiteLimit(); got != 600 {
		t.Errorf("three times the audit's 200 seconds: %d", got)
	}
	put(t, p.Path(".factory"), map[string]string{"audit-report.json": `{}`})
	if got := s.SuiteLimit(); got != FirstRunLimit {
		t.Errorf("nothing measured: %d", got)
	}
	if got := s.LimitAfterBaseline(150); got != 450 {
		t.Errorf("after a 150-second baseline: %d", got)
	}
	if got := MoreTime(300, 0); got != 900 {
		t.Errorf("more time with no full run: %d", got)
	}
	if got := MoreTime(300, 101); got != 360 {
		t.Errorf("more time after a 101-second run: %d", got)
	}
}

func TestDurationWords(t *testing.T) {
	t.Parallel()
	for secs, want := range map[float64]string{0.4: "under a second", 1: "1 second", 40: "40 seconds", 231.4: "4 minutes",
		5700: "1 hour 35 minutes", 7200: "2 hours"} {
		if got := DurationWords(secs); got != want {
			t.Errorf("%v: %q, want %q", secs, got, want)
		}
	}
}

// 0.38.1: test_fast_builds.py StartTest (the limit and its warning).
func TestLimitAtStart(t *testing.T) {
	t.Parallel()
	p, s := building(t)
	said := s.LimitAtStart(&Run{Seconds: 0.2})
	if said.LimitSeconds != 300 || said.Warning != "" || !strings.Contains(said.SetBy, "three times the baseline") {
		t.Fatalf("%+v", said)
	}
	if *s.B.Record.WholeSuite.LimitSeconds != 300 {
		t.Error("whole_suite.limit_seconds is the limit from now on")
	}
	config(t, p, `{"audit": {"timeouts": {"test": 2}}}`)
	s = open(t, p)
	said = s.LimitAtStart(&Run{Seconds: 1.5})
	if said.LimitSeconds != 2 || said.SetBy != "audit.timeouts.test" {
		t.Fatalf("%+v", said)
	}
	contains(t, said.Warning, "75% of the 2-second limit for one whole run", "audit.timeouts.test")
}

// 0.38.1: test_fast_builds.py CheckpointTest.
func TestJudgeStepRunsTheTicketsTestsAndTheWholeSuiteWhenDue(t *testing.T) {
	testkit.NeedsPython(t)
	t.Parallel()
	p, s := building(t)
	task := s.B.Record.Task("T04")
	slow := func(s *Suite, since string) {
		w := s.B.Record.WholeSuite
		w.LastSeconds, w.LastAt, w.LastPassed = ptr(100.0), since, ptr(true)
	}
	slow(s, s.B.Stamp())
	run, err := s.JudgeStep("green", task, []string{"app/invite.py"})
	if err != nil {
		t.Fatal(err)
	}
	if run.Scope != ScopeTicket || !run.Passed || !strings.Contains(run.Command, "-m unittest tests/test_invite.py") {
		t.Fatalf("not due: %+v", run)
	}
	if got := s.B.Record.TestTime.FocusedRuns; got != 2 {
		t.Errorf("the focused run is counted: %d", got)
	}
	if JudgedWords(run, "whole", "ticket") != "ticket" {
		t.Error("judged words")
	}

	runs := s.B.Record.WholeSuite.Runs
	slow(s, "2026-12-04T08:00:00+00:00") // over an hour before the fixture's clock: ten times 100 seconds have passed
	run, err = s.JudgeStep("green", task, []string{"app/invite.py"})
	if err != nil {
		t.Fatal(err)
	}
	if run.Scope != ScopeWhole || !strings.HasPrefix(run.WhyWhole, "a checkpoint: ") || s.B.Record.WholeSuite.Runs != runs+1 {
		t.Fatalf("due: %+v", run)
	}

	for name, change := range map[string]func(*Suite){
		"every-task":  func(s *Suite) { config(t, p, `{"build": {"suite": "every-task"}}`) },
		"last failed": func(s *Suite) { s.B.Record.WholeSuite.LastPassed = ptr(false) },
		"after main":  func(s *Suite) { MarkWholeSuiteDue(s.B.Record, "abc") },
		"under 5 s":   func(s *Suite) { s.B.Record.WholeSuite.LastSeconds = ptr(1.0) },
	} {
		config(t, p, `{}`)
		s := open(t, p)
		slow(s, s.B.Stamp())
		change(s)
		s = withRecord(t, p, s)
		if why := s.WholeSuiteDue(task); why == "" {
			t.Errorf("%s: the whole suite is due", name)
		}
	}
}

// withRecord is s opened again (settings read again) with the record s holds.
func withRecord(t *testing.T, p interface{ Path(...string) string }, s *Suite) *Suite {
	t.Helper()
	b, err := core.OpenIn(s.B.Ctx, s.B.Project, ticket, core.Options{Now: s.B.Now})
	if err != nil {
		t.Fatal(err)
	}
	b.Record = s.B.Record
	return New(b, s.Hooks)
}

// 0.38.1: test_fast_builds.py CheckpointTest (a failing checkpoint names the tasks that ran only the ticket's tests).
func TestAFailingCheckpointNamesTheTasksThatRanOnlyTheTicketsTests(t *testing.T) {
	t.Parallel()
	p, s := building(t)
	w := s.B.Record.WholeSuite
	w.LastSeconds, w.LastAt, w.LastPassed = ptr(100.0), "2026-12-04T08:00:00+00:00", ptr(true)
	t2 := s.B.Record.Task("T02")
	t2.TestRun.Scope, t2.At = ScopeTicket, "2026-12-04T08:30:00+00:00"
	put(t, work(p), map[string]string{"tests/test_scenarios.py": redScenarios})
	run, err := s.JudgeStep("green", s.B.Record.Task("T04"), []string{"app/invite.py"})
	if err != nil {
		t.Fatal(err)
	}
	if run.Passed || run.Scope != ScopeWhole {
		t.Fatalf("%+v", run)
	}
	contains(t, run.SinceWords, "Since the last whole run, T02 ran only the ticket's tests")
}

// 0.38.1: test_fast_builds.py StrugglingTest.
func TestATaskRefusedThreeTimesIsSaidToBeStrugglingOnce(t *testing.T) {
	t.Parallel()
	p, s := building(t)
	refuse := func() string {
		s := open(t, p)
		err := s.RefusedAttempt(s.B.Record.Task("T04"), refusalOf("suite-red", "T04: the suite does not pass yet, so nothing was committed.\nFAIL: x"))
		return err.Error()
	}
	first := refuse()
	if strings.Contains(first, "has now been refused") {
		t.Fatal(first)
	}
	refuse()
	third := refuse()
	contains(t, third, "T04 has now been refused 3 times, over", "mach intent replan LOCAL-001", "or a person can look at it")
	if !strings.HasSuffix(third, "\nFAIL: x") {
		t.Errorf("the output stays after the words: %q", third)
	}
	contains(t, refuse(), "refused 4 times")
	a := disk(t, p).Task("T04").Attempts
	if a == nil || a.GreenFailed != 4 || a.FirstAt == "" || a.LastAt == "" {
		t.Fatalf("attempts: %+v", a)
	}
	struggling := gates(t, p, "build.task")
	if len(struggling) != 1 || struggling[0]["reason_code"] != "struggling" || struggling[0]["task"] != "T04" || struggling[0]["outcome"] != "pass" {
		t.Fatalf("said once, nothing blocked: %v", struggling)
	}
	if got := StrugglingTasks(disk(t, p)); len(got) != 1 || got[0] != "T04" {
		t.Errorf("struggling: %v", got)
	}
	_ = s
}

func refusalOf(code, message string) error { return refusal.New(code, message) }

// MarkWholeSuiteDue without a merge commit records true.
func TestMarkWholeSuiteDue(t *testing.T) {
	t.Parallel()
	rec := &core.Record{}
	MarkWholeSuiteDue(rec, "")
	if string(rec.WholeSuite.AfterMain) != "true" {
		t.Errorf("after_main: %s", rec.WholeSuite.AfterMain)
	}
	MarkWholeSuiteDue(rec, "abc")
	if string(rec.WholeSuite.AfterMain) != `"abc"` {
		t.Errorf("after_main: %s", rec.WholeSuite.AfterMain)
	}
	var w core.WholeSuite
	w.AfterMain = jsontext.Value(`"abc"`)
	if !afterMain(&w) {
		t.Error("after_main set")
	}
}
