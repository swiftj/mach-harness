package build

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"mach/internal/cli"
	"mach/internal/work"

	"mach/internal/station/build/core"
	"mach/internal/station/build/lanework"
	"mach/internal/station/build/suite"
)

// Tests first (0.50.6). A build no longer has to alternate a test and its code. Every test may be written before any
// code, at once, against the stubs the plan's first task creates; then the code is written, in lanes. Two things in
// the steps make that possible:
//
//   - a step is judged by its own tests and by nothing that was passing before: a test whose code is still to come
//     (an [impl] task not done yet names one of its FRs or ACs) may be failing, and is expected to (expectedRed);
//   - test files written ahead for test tasks still open are not the open task's changes: they stay in the working
//     copy, uncommitted, until their own task's step commits them (writtenAhead).
//
// The whole suite still has to pass where it always did: when the lanes are joined and at the finish, where a
// failure opens a repair task. So a wrong judgement here costs a repair, never a restart.

// planTasks are every task of the ticket's plan with its status as this working copy knows it: in a lane, the
// ticket's tasks with the lane's own progress laid over them.
func planTasks(b *core.Build) []core.Task {
	if b.Kind != core.LaneBuild || b.Parent == nil || b.Parent.Record == nil {
		return b.Record.Tasks
	}
	mine := map[string]core.Task{}
	for _, t := range b.Record.Tasks {
		mine[t.ID] = t
	}
	all := slices.Clone(b.Parent.Record.Tasks)
	for i, t := range all {
		if own, ok := mine[t.ID]; ok {
			all[i] = own
		}
	}
	return all
}

// behaviours are the FRs and ACs a task names: what ties a test to the code that makes it pass.
func behaviours(t core.Task) []string {
	var out []string
	for _, id := range t.IDs {
		if strings.HasPrefix(id, "FR-") || strings.HasPrefix(id, "AC-") {
			out = append(out, id)
		}
	}
	return out
}

func shares(a, b []string) bool {
	for _, id := range a {
		if slices.Contains(b, id) {
			return true
		}
	}
	return false
}

// expectedRed are the test files that may still be failing once task is completed: those of a [test] task that names
// an FR or AC which an [impl] task other than this one, not done yet, also names. Their code is still to come.
func expectedRed(b *core.Build, task *core.Task) map[string]bool {
	return expectedRedAmong(planTasks(b), task.ID)
}

// expectedRedAmong is expectedRed over a list of tasks, with the task of that ID counted as done.
func expectedRedAmong(tasks []core.Task, doneID string) map[string]bool {
	var pending [][]string
	for _, t := range tasks {
		if t.Kind == "impl" && !t.Done() && t.ID != doneID {
			pending = append(pending, behaviours(t))
		}
	}
	red := map[string]bool{}
	for _, t := range tasks {
		if t.Kind != "test" {
			continue
		}
		ids := behaviours(t)
		for _, p := range pending {
			if shares(ids, p) {
				for _, f := range append(slices.Clone(t.Files), t.FilesChanged...) {
					red[f] = true
				}
				break
			}
		}
	}
	return red
}

// writtenAhead are the changed files that belong to a [test] task other than the open one that is not done yet: a
// test written before its turn, at the same time as the others. It is left for its own task's step.
func writtenAhead(b *core.Build, task *core.Task, files []string) (own, ahead []string) {
	theirs := map[string]bool{}
	for _, t := range b.Record.Tasks {
		if t.Kind == "test" && !t.Done() && t.ID != task.ID {
			for _, f := range t.Files {
				theirs[f] = true
			}
		}
	}
	for _, f := range task.Files {
		delete(theirs, f)
	}
	for _, f := range files {
		if theirs[f] {
			ahead = append(ahead, f)
		} else {
			own = append(own, f)
		}
	}
	return own, ahead
}

// redAsExpected judges a step whose run did not pass: it holds when every failing test the run names is in a file
// whose code is still to come. The words are for the step's note. Where the run's failing tests cannot be read at all
// while code is still to come, the step holds too, said plainly: the join and the finish run the whole suite, and a
// failure there is repaired in place.
func (s *station) redAsExpected(b *core.Build, task *core.Task, run *suite.Run) (note string, ok bool) {
	return judgeRed(s.suite(b), expectedRed(b, task), run, b.Record.TestFiles)
}

// joinedRedAsExpected is redAsExpected for the lanes' joined result: every task built in a lane is done by then, so
// only the tests of code that comes after the lanes may still fail. Without it a plan whose last code is after the
// lanes would get a fix task at every join.
func joinedRedAsExpected(b *core.Build, run *suite.Run) bool {
	tasks := slices.Clone(b.Record.Tasks)
	for i := range tasks {
		if lanework.LaneOf(b, tasks[i].ID) != "" {
			tasks[i].Status = "done"
		}
	}
	_, ok := judgeRed(suite.New(b, SuiteHooks()), expectedRedAmong(tasks, ""), run, b.Record.TestFiles)
	return ok
}

// judgeRed is redAsExpected's rule over a set of test files still expected to fail.
func judgeRed(tests *suite.Suite, expected map[string]bool, run *suite.Run, testFiles []string) (note string, ok bool) {
	if len(expected) == 0 || run == nil || run.TimedOut() {
		return "", false
	}
	failing := tests.FailingTests(run.Output)
	if failing == nil {
		return fmt.Sprintf(" The run did not pass and MACH could not read which tests failed. Tests whose code is still to come are expected "+
			"to fail (%d test %s), so the step holds; the whole suite is run when the lanes are joined and at the finish.",
			len(expected), plural(len(expected), "file", "files")), true
	}
	var mine []string
	for _, f := range failing {
		switch {
		case f.File != "" && expected[f.File]:
		case f.File == "" && f.Folder != "" && folderAllExpected(f.Folder, expected, testFiles):
		default:
			mine = append(mine, strings.TrimSpace(f.Name+" "+f.File))
		}
	}
	if len(mine) > 0 {
		return "", false
	}
	return fmt.Sprintf(" Its own tests pass and nothing that passed before is broken; %d %s still failing, as expected: their code is still to come.",
		len(failing), plural(len(failing), "test is", "tests are")), true
}

// folderAllExpected reports whether every test file of the ticket in a failing package folder is one still expected
// to fail (a Go package fails as a whole).
func folderAllExpected(folder string, expected map[string]bool, testFiles []string) bool {
	prefix := ""
	if folder != "." {
		prefix = strings.TrimRight(folder, "/") + "/"
	}
	found := false
	in := func(name string) bool {
		return strings.HasPrefix(name, prefix) && !strings.Contains(name[len(prefix):], "/")
	}
	for name := range expected {
		if in(name) {
			found = true
		}
	}
	for _, name := range testFiles {
		if in(name) && !expected[name] {
			return false
		}
	}
	return found
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// testStretch are the test tasks to do now: the pending [test] tasks in a row from the next task on. Empty when the
// next task is not a test task, in a lane, or in a revision round (whose tasks answer findings one at a time).
func testStretch(b *core.Build) []core.Task {
	if b.Kind == core.LaneBuild || b.Record.Loop > 0 || b.Record.NotesOpen() {
		return nil
	}
	var out []core.Task
	started := false
	for _, t := range b.Record.Tasks {
		if t.Done() {
			if started {
				break
			}
			continue
		}
		if t.Kind != "test" {
			break
		}
		started = true
		out = append(out, t)
	}
	return out
}

// TestUnit is one test task handed out to be written at the same time as the others.
type TestUnit struct {
	Task    string   `json:"task"`
	Files   []string `json:"files"`
	IDs     []string `json:"ids"`
	Written bool     `json:"written"` // its files are already there: start no agent for it
	// Prompt is the whole of what its writer is told, in MACH's words: give it as it is.
	Prompt string `json:"prompt"`
}

// TestsAnswer is `build tests`' answer.
type TestsAnswer struct {
	Status string     `json:"status"` // "TESTS" or "NONE"
	Units  []TestUnit `json:"units"`
	Next   string     `json:"next"`
}

func (a *TestsAnswer) Words() string {
	if a.Status == "NONE" {
		return lines("No tests are to be written at the same time now.", "Next: "+a.Next)
	}
	return lines(fmt.Sprintf("%d test tasks are to be written at the same time.", len(a.Units)), "Next: "+a.Next)
}

// runTests hands out the test tasks to do now, to be written at the same time by one agent each, and records that it
// did, so the builder started afterwards carries on through them (its red step sees each test fail and commits it).
// A build with fewer than two test tasks in a row has nothing to hand out. It writes nothing but that record.
func (s *station) runTests(c *cli.Call, o *Options) (any, error) {
	b, err := s.open(c, o.Ticket)
	if err != nil {
		return nil, err
	}
	if err := b.RequireStarted(); err != nil {
		return nil, err
	}
	stretch := testStretch(b)
	carryOn := fmt.Sprintf("start the builder: %s next %s.", b.Command(), b.ID)
	if len(stretch) < 2 {
		return &TestsAnswer{Status: "NONE", Units: []TestUnit{}, Next: carryOn}, nil
	}
	out := &TestsAnswer{Status: "TESTS", Units: []TestUnit{}}
	spec := b.File("spec.json")
	plan := b.File("plan.md")
	var ids []string
	tests := s.suite(b)
	for _, t := range stretch {
		ids = append(ids, t.ID)
		// A task's line names every file the task has to do with: its test, and often the code written later or a document.
		// Its test is written when its test files are there (the files the red step would run: suite.TestKind). A task
		// that names no test file MACH knows is judged by every file it names, as before.
		mine, others := t.Files, []string(nil)
		if known := slices.DeleteFunc(slices.Clone(t.Files), func(f string) bool { return tests.TestKind(f, false) == "" }); len(known) > 0 {
			mine = known
			others = slices.DeleteFunc(slices.Clone(t.Files), func(f string) bool { return slices.Contains(known, f) })
		}
		u := TestUnit{Task: t.ID, Files: nonNilStrings(t.Files), IDs: nonNilStrings(t.IDs), Written: len(mine) > 0}
		for _, f := range mine {
			if _, err := os.Stat(filepath.Join(b.Work(), filepath.FromSlash(f))); err != nil {
				u.Written = false
			}
		}
		cases := ""
		if _, err := os.Stat(b.File(work.MatrixCasesFile)); err == nil && strings.Contains(strings.ToLower(t.Text), "decision matrix") {
			cases = fmt.Sprintf(" This is the decision matrix's test: build its table from %s and from nothing else (every case's conditions, "+
				"expected outcome, exact message and side effects), with one small function that turns a case into a call of the code under "+
				"test. Never retype, drop or merge a case.", b.File(work.MatrixCasesFile))
		}
		files := "the test file the task names (the plan gives it none: choose it as the project's tests are laid out)"
		if len(mine) > 0 {
			files = "`" + strings.Join(mine, "`, `") + "`"
		}
		if len(others) > 0 {
			// Not offered as the writer's own: another task's code or a shared document. A helper its test needs is still allowed.
			files += ". The task's line also names `" + strings.Join(others, "`, `") + "`: change one of those only if it is a helper or " +
				"fixture your test cannot do without, never the code the test checks or a document"
		}
		u.Prompt = fmt.Sprintf("You write the test of one task of MACH ticket %s, and nothing else: task %s, \"%s\". Other agents are writing the "+
			"ticket's other tests at this same moment in the same working copy, so keep strictly to your own files.\n\n"+
			"1. Work in %s. Create or change only %s. Touch no other file, write no implementation code, and run no git command at all.\n"+
			"2. Read %s and find %s: assert exactly what they say, every message character for character, every side effect, and that a "+
			"refusal changes nothing. Read %s for the names and signatures to call (its Interfaces section and this task's line); the code "+
			"they name exists as empty stubs, so call it as written there and invent no name.%s\n"+
			"3. Name each of %s in the test, in its name or in a comment beside it, spelled exactly so.\n"+
			"4. The test must fail now, because the stubs do nothing yet, and pass once the code is written. You may run your own test file "+
			"to see it fail; never run the whole suite. If a stub's name or signature is wrong for what the spec needs, do not work around "+
			"it: say so in your answer, with what it should be.\n"+
			"5. Answer with the files you wrote and, on one line each, any stub that is wrong.",
			b.ID, t.ID, strings.Join(strings.Fields(t.Text), " "), b.Work(), files, spec, strings.Join(t.IDs, ", "), plan, cases, strings.Join(t.IDs, ", "))
		out.Units = append(out.Units, u)
	}
	b.Record.TestsAtOnce = &core.TestsAtOnce{First: stretch[0].ID, Tasks: ids, At: b.Stamp()}
	if err := b.Save(); err != nil {
		return nil, err
	}
	out.Next = "start one agent for each unit whose test is not written yet (written: false), all in one message so they run at the same " +
		"time, each with its prompt as it is; when every one has answered, " + carryOn + " A test nobody wrote is written by the builder."
	return out, nil
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}
