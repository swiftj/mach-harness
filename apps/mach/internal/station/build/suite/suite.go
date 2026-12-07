// Package suite is how the build station runs a project's tests: the whole suite and its time limit, the run again of a
// failure outside the ticket (suspected flaky tests), the setup command, the focused runs that judge one task (a test
// file, or one test, run on its own) and their calibration, the heavy tier left out of checkpoints, each run's slowest
// test files, and what a refused step keeps.
//
// Every function works on one build as the station holds it (a *core.Build: the ticket's, a lane's, or the join's
// working copy). A Suite is that build with the two things this package takes from others:
//
//	s := suite.New(b, suite.Hooks{TestsIn: pysource.TestsIn, TicketFiles: ...})
//	run, err := s.JudgeStep("green", task, files)   // the ticket's tests, or the whole suite when it is due
//
// Nothing here prints, exits or reads the clock or the environment of this process: the build gives them.
package suite

import (
	"fmt"
	"math"
	"strings"
	"time"

	"mach/internal/num"
	"mach/internal/refusal"
	"mach/internal/station/build/core"
	"mach/internal/store"
)

// Hooks are what this package needs from parts of the station written elsewhere.
type Hooks struct {
	// TestsIn is each test in a Python test file ("Class.test_name", or "test_name" at module level) with a
	// fingerprint of its code; false when the file cannot be read as Python. 0.38.1: build.py tests_in (pysource).
	TestsIn func(source string) (map[string]string, bool)
	// TicketFiles are the files this ticket's build has changed so far, committed or not, that exist now, with what
	// main brought left out. 0.38.1: build.py ticket_files. Nil, or an error, is "nothing of the ticket's yet".
	TicketFiles func(b *core.Build) ([]string, error)
}

// Suite is one build's tests.
type Suite struct {
	B     *core.Build
	Hooks Hooks
}

// New is the tests of a build (the ticket's, a lane's, or a working copy's view).
func New(b *core.Build, h Hooks) *Suite { return &Suite{B: b, Hooks: h} }

// Of is the same Suite for another view of the build (a lane, the join's working copy).
func (s *Suite) Of(b *core.Build) *Suite { return &Suite{B: b, Hooks: s.Hooks} }

// The scope a step's run had, as task.test_run.scope records it.
const (
	ScopeNew    = "new tests only"
	ScopeTicket = "the ticket's tests"
	ScopeWhole  = "whole suite"
)

// The time limit for one whole-suite run. audit.timeouts.test, when the project sets it, is used as written. When it
// does not, the limit for this build is three times what the baseline took, and never under 300 seconds
// (whole_suite.limit_seconds). Before the baseline has run, the audit's own measured run sets it the same way, and with
// nothing measured the first run may take 900 seconds. A run the limit stopped (exit code 124) is never called a
// failing test: every step that meets one says it was stopped, by what, and what to set.
const (
	DefaultTestLimit  = 300
	FirstRunLimit     = 900
	LimitWarningShare = 0.6
	LimitCode         = "suite-time-limit"
)

// Run is one run of tests: the whole suite, a focused run, or a checkpoint's lighter run.
type Run struct {
	Command      string  `json:"command"` // the test command, even when its runner's report flags were added
	ExitCode     int     `json:"exit_code"`
	Passed       bool    `json:"passed"`
	Seconds      float64 `json:"seconds"`
	OutputTail   string  `json:"output_tail"`
	Output       string  `json:"-"`
	LimitSeconds int     `json:"limit_seconds"`

	Scope    string `json:"scope,omitzero"`     // set by JudgeStep
	WhyWhole string `json:"why_whole,omitzero"` // why the whole suite ran at a green or done step
	// SinceWords is a failing checkpoint's sentence naming the tasks that ran only the ticket's tests since the last whole
	// run (and the heavy tier's sentence); HeavyWords is the heavy tier's sentence said once.
	SinceWords string `json:"-"`
	HeavyWords string `json:"-"`

	Heavy          *HeavyUse   `json:"heavy,omitzero"`
	Slowest        *Slowest    `json:"slowest,omitzero"`
	SuspectedFlaky *FlakyEntry `json:"suspected_flaky,omitzero"`
	// RanTwice says a failure outside the ticket was run once more and failed again.
	RanTwice string `json:"ran_twice,omitzero"`
}

// TimedOut reports whether the time limit stopped the run.
func (r *Run) TimedOut() bool { return r.ExitCode == 124 }

func runOf(res *core.Result) *Run {
	return &Run{Command: res.Command, ExitCode: res.ExitCode, Passed: res.Passed, Seconds: res.Seconds, OutputTail: res.OutputTail, Output: res.Output}
}

func seconds(n int) time.Duration { return time.Duration(n) * time.Second }

// RunTests is one whole-suite run. light is a checkpoint's plan for the heavy tier (CheckpointLight): its command, when
// it has one, runs instead of the test command. A run of the test command itself may carry the runner's report flags
// (ReportFlags); the result names the test command, and holds what the run printed without them.
// 0.38.1: build.py run_tests.
func (s *Suite) RunTests(light *Light) (*Run, error) { return s.runTests(light, false) }

// suiteLock is the lock every run of the project's whole suite on this machine holds (store.RunLock): shared by the
// builds of every ticket and lane, and held alone by a run made again after a failure outside the ticket's changes.
func (s *Suite) suiteLock(alone bool) func() {
	unlock, err := store.RunLock(store.In(s.B.Project).Local("suite.lock"), alone)
	if err != nil {
		return func() {} // a lock that cannot be taken never holds a build
	}
	return unlock
}

// runTests is RunTests; alone waits for every other suite run on this machine to end and keeps new ones waiting, so
// the run has the machine to itself.
func (s *Suite) runTests(light *Light, alone bool) (*Run, error) {
	b := s.B
	command := str(b.Record.TestCmd)
	if command == "" {
		if b.Started() {
			return nil, refusal.New("no-test-command", "No test command is known for this build, so no step that runs the tests can be judged yet. "+
				"Give it one, and the build carries on from where it is, with nothing done undone.").Then(core.SetCommandsHint(b.ID))
		}
		return nil, refusal.New("no-test-command", "No test command is known.").
			Then(fmt.Sprintf(`Pass one to the start: %s start %s --test-cmd "<command>", or set build.commands.test in .factory/config.json.`, b.Command(), b.ID))
	}
	if _, err := s.EnsureSetup(SetupOptions{}); err != nil {
		return nil, err
	}
	limit := s.SuiteLimit()
	ran, lighter := command, ""
	var report *ReportPlan
	if light != nil && light.Command != nil {
		lighter = *light.Command
		ran = lighter
	} else {
		ran, report = s.ReportFlags(command)
	}
	before := s.reportsBefore(report)
	unlock := s.suiteLock(alone)
	res, err := b.RunCommand(ran, seconds(limit), "")
	unlock()
	if err != nil {
		return nil, err
	}
	run := runOf(res)
	run.Command = command
	if lighter != "" {
		run.Command = lighter
	}
	run.LimitSeconds = limit
	s.recordWholeRun(run)
	s.noteSuiteRun(run, report, before, light)
	return run, nil
}

// SetTestLimit is audit.timeouts.test when the project set it to a positive number of seconds; 0 otherwise.
func (s *Suite) SetTestLimit() int { return core.TestLimitSet(s.B.Config) }

// SuiteLimit is how long one whole-suite run may take in this build, in seconds. 0.38.1: build.py suite_limit.
func (s *Suite) SuiteLimit() int {
	if given := s.SetTestLimit(); given > 0 {
		return given
	}
	if w := s.B.Record.WholeSuite; w != nil && w.LimitSeconds != nil && *w.LimitSeconds > 0 {
		return *w.LimitSeconds
	}
	audited := core.ReadAuditReport(s.B.Project).Commands["test"]
	if audited.Status == "pass" && audited.Seconds != nil && *audited.Seconds > 0 {
		return threeTimes(*audited.Seconds)
	}
	return FirstRunLimit
}

// LimitAfterBaseline is the limit for the rest of the build once the baseline has run: the project's setting, or three
// times the baseline, never under 300 seconds. 0.38.1: build.py limit_after_baseline.
func (s *Suite) LimitAfterBaseline(baseline float64) int {
	if given := s.SetTestLimit(); given > 0 {
		return given
	}
	return threeTimes(baseline)
}

func threeTimes(x float64) int {
	return max(DefaultTestLimit, num.Whole(3*x+0.5))
}

// recordWholeRun counts a whole-suite run in this working copy's whole_suite record. A run the limit stopped counts, but
// says neither how long a full run takes nor moves the moment of the last full run. 0.38.1: build.py record_whole_run.
func (s *Suite) recordWholeRun(run *Run) {
	w := s.B.Record.Whole()
	w.Runs++
	w.SecondsTotal = core.Round1(w.SecondsTotal + run.Seconds)
	if run.TimedOut() {
		return
	}
	took, passed := run.Seconds, run.Passed
	w.LastAt, w.LastSeconds, w.LastPassed = s.B.Stamp(), &took, &passed
	w.AfterMain = nil
}

// MarkWholeSuiteDue records that main was brought into the branch between tasks (the merge commit, or "" for none
// known): the next green or done step runs the whole suite, since the ticket's tests alone cannot say whether what main
// brought still fits. 0.38.1: build.py mark_whole_suite_due.
func MarkWholeSuiteDue(rec *core.Record, mergeCommit string) {
	if mergeCommit != "" {
		rec.Whole().AfterMain = core.Raw(mergeCommit)
	} else {
		rec.Whole().AfterMain = core.Raw(true)
	}
}

// DurationWords is a number of seconds as a person says it: 40 seconds, 4 minutes, 1 hour 5 minutes.
// 0.38.1: build.py duration_words.
func DurationWords(secs float64) string {
	if secs < 1 {
		return "under a second"
	}
	whole := num.Whole(secs)
	if whole < 90 {
		return fmt.Sprintf("%d second%s", whole, plural(whole))
	}
	minutes := num.Whole(float64(whole) / 60)
	if minutes < 90 {
		return fmt.Sprintf("%d minutes", minutes)
	}
	hours, rest := minutes/60, minutes%60
	out := fmt.Sprintf("%d hour%s", hours, plural(hours))
	if rest > 0 {
		out += fmt.Sprintf(" %d minute%s", rest, plural(rest))
	}
	return out
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// MoreTime is the limit MACH proposes after a whole suite was stopped by its limit, or ran close to it: 3 times the last
// full run, rounded up to a whole minute, or 3 times the limit when no full run is known (last 0). /mach decide proposes
// the same number. 0.38.1: build.py more_time.
func MoreTime(limit, last float64) int {
	base := limit
	if last > 0 {
		base = last
	}
	return int(math.Ceil(base*3/60) * 60)
}

// lastFullRun is how long the last full run of the whole suite took in this working copy, or in the ticket's build for
// a lane that has finished none.
func (s *Suite) lastFullRun() *float64 {
	if w := s.B.Record.WholeSuite; w != nil && w.LastSeconds != nil {
		return w.LastSeconds
	}
	if s.B.Kind == core.LaneBuild && s.B.Parent != nil {
		if w := s.B.Parent.Record.WholeSuite; w != nil && w.LastSeconds != nil {
			return w.LastSeconds
		}
	}
	return nil
}

// LimitWords is what a step says when the time limit stopped its run: not a test failure, how long the last full run
// took, and the setting to change. again is what to do then ("run this step again"); what names the run ("the whole
// suite" when empty). 0.38.1: build.py limit_words.
func (s *Suite) LimitWords(run *Run, again, what string) string {
	if what == "" {
		what = "the whole suite"
	}
	limit := run.LimitSeconds
	if limit <= 0 {
		limit = s.SuiteLimit()
	}
	last := s.lastFullRun()
	took := "No full run of the whole suite has finished in this build yet."
	lastSecs := 0.0
	if last != nil {
		took = fmt.Sprintf("The last full run of the whole suite took %s.", DurationWords(*last))
		lastSecs = *last
	}
	return fmt.Sprintf("%s was stopped at %d seconds by the time limit for one run, so this is not a test failure and nothing was judged or "+
		"committed. %s Give it more time: set audit.timeouts.test in .factory/config.json (to %d seconds, say), then %s.",
		upperFirst(what), limit, took, MoreTime(float64(limit), lastSecs), again)
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// parentRecord is, for a lane, the ticket's build.json, where the lane reads what its own record lacks; nil otherwise.
// 0.38.1: build.py recorded.
func (s *Suite) parentRecord() *core.Record {
	if s.B.Kind == core.LaneBuild && s.B.Parent != nil {
		return s.B.Parent.Record
	}
	return nil
}

// testFiles are the test files this build's test tasks committed (a lane's own, else the ticket's).
func (s *Suite) testFiles() []string {
	if s.B.Record.TestFiles != nil {
		return s.B.Record.TestFiles
	}
	if p := s.parentRecord(); p != nil {
		return p.TestFiles
	}
	return nil
}

// testFileCmd is the checked command that runs some Python test files ({files}), or "".
func (s *Suite) testFileCmd() string {
	if s.B.Record.TestFileCmd != nil {
		return *s.B.Record.TestFileCmd
	}
	if p := s.parentRecord(); p != nil {
		return str(p.TestFileCmd)
	}
	return ""
}

// hardening reports whether this is a hardening ticket's build.
func (s *Suite) hardening() bool {
	if s.B.Record.Hardening {
		return true
	}
	p := s.parentRecord()
	return p != nil && p.Hardening
}

// BaselineRecord is build.json's baseline_run, core's type.
type BaselineRecord = core.BaselineRun

// baselinePassed reports whether the start's baseline run passed (a lane reads the ticket's).
func (s *Suite) baselinePassed() bool {
	if base := s.B.Record.BaselineRun; base != nil {
		return base.Pass()
	}
	if p := s.parentRecord(); p != nil {
		return p.BaselineRun.Pass()
	}
	return false
}

// startedAt is when this build started (a lane's own, else the ticket's).
func (s *Suite) startedAt() string {
	if s.B.Record.StartedAt != "" {
		return s.B.Record.StartedAt
	}
	if p := s.parentRecord(); p != nil {
		return p.StartedAt
	}
	return ""
}

// SecondsBetween is the seconds from one record time to a later one, to a tenth, never below 0; false when either cannot
// be read. 0.38.1: build.py seconds_between.
func SecondsBetween(earlier, later string) (float64, bool) {
	a, okA := store.Time(earlier)
	b, okB := store.Time(later)
	if !okA || !okB {
		return 0, false
	}
	return core.Round1(max(b.Sub(a).Seconds(), 0)), true
}
