package checks

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/station/build/core"
	"mach/internal/station/build/report"
	"mach/internal/testkit"
)

// From LaneLintTest: a lane's green is held by lint too, and lint runs in the lane's working copy.
func TestALanesGreenIsHeldByLintToo(t *testing.T) {
	p := testkit.Fixture(t, "lanes-open")
	p.Program("lint-standin", lintBody)
	set(t, p, func(r *core.Record) {
		r.LintCmd = s("lint-standin")
		_ = r.SetExtra("lint_at_start", report.LintAtStart{Command: "lint-standin", Status: "pass", At: "x"})
	})
	lane, err := open(t, p).Lane("L2")
	if err != nil {
		t.Fatal(err)
	}
	if LintCmd(lane) != "lint-standin" || LintStartState(lane) != "pass" {
		t.Fatalf("a lane reads the ticket's lint: %q %q", LintCmd(lane), LintStartState(lane))
	}
	put(t, lane.Work(), map[string]string{"app/release.py": "# BAD\n"})
	_, err = ChecksAtGreen(lane, lane.Record.Task("T04"))
	contains(t, refused(t, err, "lint-red"), "the lint command", "app/release.py:1: error: BAD is not allowed")
	answer, err := Lint(lane)
	if err != nil || !answer.Failed() || answer.Lint.Status != "fail" || answer.Workdir != lane.Work() {
		t.Fatalf("%+v %v", answer, err)
	}
	put(t, lane.Work(), map[string]string{"app/release.py": "x = 1\n"})
	if note, err := ChecksAtGreen(lane, lane.Record.Task("T04")); err != nil || note != " Lint passed." {
		t.Fatalf("%q %v", note, err)
	}
}

// From tests/test_build_checks.py LintAtGreenTest: lint that passed at the start holds a green until it passes.
func TestLintThatPassedAtTheStartHoldsAGreen(t *testing.T) {
	p := building(t)
	b := open(t, p)
	b.Record.LintCmd = s("lint-standin")
	said, err := RecordChecksAtStart(b, "")
	if err != nil {
		t.Fatal(err)
	}
	if said.LintAtStart == nil || said.LintAtStart.Status != "pass" || said.FormatCmd != nil {
		t.Fatalf("%+v", said)
	}
	if err := b.Save(); err != nil {
		t.Fatal(err)
	}
	b = open(t, p)
	if LintStartState(b) != "pass" {
		t.Fatalf("lint_at_start: %v", LintAtStart(b))
	}
	task := b.Record.Task("T03")
	put(t, workOf(p), map[string]string{"tests/test_scenarios.py": "# BAD\n"})
	_, err = ChecksAtGreen(b, task)
	contains(t, refused(t, err, "lint-red"), "the lint command (lint-standin)", "nothing was committed", "It passed when this build started",
		"tests/test_scenarios.py:1: error: BAD is not allowed", "mach build lint LOCAL-001")
	put(t, workOf(p), map[string]string{"tests/test_scenarios.py": "# fine\n"})
	note, err := ChecksAtGreen(b, task)
	if err != nil || note != " Lint passed." {
		t.Fatalf("%q %v", note, err)
	}
	// A changed lint command was not checked at the start: it does not hold the task.
	b.Record.LintCmd = s("lint-standin --strict")
	if LintStartState(b) != "unknown" {
		t.Error("a changed command's start state is unknown")
	}
}

func TestLintAlreadyFailingAtTheStartNeverHoldsTheTicket(t *testing.T) {
	p := building(t)
	put(t, workOf(p), map[string]string{"app/legacy.py": "# BAD\n"})
	b := open(t, p)
	b.Record.LintCmd = s("lint-standin")
	said, err := RecordChecksAtStart(b, "")
	if err != nil || said.LintAtStart.Status != "fail" {
		t.Fatalf("%+v %v", said, err)
	}
	note, err := ChecksAtGreen(b, b.Record.Task("T03"))
	if err != nil {
		t.Fatal(err)
	}
	contains(t, note, "already failing when this build started, so green does not hold the task")
	answer, err := Lint(b)
	if err != nil || !answer.Failed() || answer.Lint.Note != LintFailingAtStart {
		t.Fatalf("%+v %v", answer, err)
	}
}

func TestALinterWhoseToolsAreMissingStopsTheStart(t *testing.T) {
	p := building(t)
	p.Program("nolint", `echo 'The lint tools are not installed. Run npm install first.'; exit 1`)
	b := open(t, p)
	b.Record.LintCmd = s("nolint")
	_, err := RecordChecksAtStart(b, "")
	contains(t, refused(t, err, "checkout-not-set-up"), "so the working copy is not set up", "The lint tools are not installed", "--setup-cmd")
	if found, _ := b.Record.Extra("lint_at_start", new(report.LintAtStart)); found {
		t.Error("nothing is recorded for a working copy that is not set up")
	}
	b.Record.LintCmd = s("no-such-linter-anywhere")
	_, err = RecordChecksAtStart(b, "")
	contains(t, refused(t, err, "checkout-not-set-up"), "no-such-linter-anywhere", "No setup command is recorded")
}

// From LintCommandTest: lint reports both checks and changes nothing.
func TestLintReportsBothChecksAndChangesNothing(t *testing.T) {
	p := building(t)
	set(t, p, func(r *core.Record) { r.LintCmd, r.FormatCmd = s("lint-standin"), s("format-standin") })
	b := open(t, p)
	messy := "x = 1   \n# BAD\n"
	put(t, workOf(p), map[string]string{"tests/test_scenarios.py": messy})
	answer, err := Lint(b)
	if err != nil {
		t.Fatal(err)
	}
	if !answer.Failed() || answer.Lint.Status != "fail" || answer.Format.Status != "fail" || answer.Workdir != workOf(p) {
		t.Fatalf("%+v", answer)
	}
	if !slices.Equal(answer.Format.WouldChange, []string{"tests/test_scenarios.py"}) {
		t.Errorf("would change %v", answer.Format.WouldChange)
	}
	contains(t, answer.Lint.OutputTail, "BAD is not allowed")
	if got := readFile(t, filepath.Join(workOf(p), "tests/test_scenarios.py")); got != messy {
		t.Errorf("the check changed the file: %q", got)
	}
	if got := strings.Fields(p.GitIn(workOf(p), "status", "--porcelain")); !slices.Equal(got, []string{"??", "tests/test_scenarios.py"}) {
		t.Errorf("status %v", got)
	}
	put(t, workOf(p), map[string]string{"tests/test_scenarios.py": "x = 1\n"})
	if answer, err = Lint(b); err != nil || answer.Failed() || answer.Status != "PASS" {
		t.Fatalf("%+v %v", answer, err)
	}
	if answer.Words() == "" {
		t.Error("no words")
	}
}

func TestLintWithNothingRecordedSaysHowToRecordOne(t *testing.T) {
	p := building(t)
	answer, err := Lint(open(t, p))
	if err != nil || answer.Status != "NONE" || answer.Failed() {
		t.Fatalf("%+v %v", answer, err)
	}
	contains(t, answer.Note, "mach build set-commands LOCAL-001 --lint-cmd")
}

// From FormatCommandTest: format formats the task's files and puts back others.
func TestFormatFormatsTheTasksFilesAndPutsBackOthers(t *testing.T) {
	p := building(t)
	w := workOf(p)
	put(t, w, map[string]string{"app/messy.py": "X = 1   \n"})
	p.GitIn(w, "add", "app/messy.py")
	p.GitIn(w, "commit", "-q", "-m", "a messy file from main")
	set(t, p, func(r *core.Record) { r.FormatCmd = s("format-standin"); r.Baseline = p.GitIn(w, "rev-parse", "HEAD") })
	put(t, w, map[string]string{"tests/test_scenarios.py": "x = 1  \ny = 2  \n"})
	b := open(t, p)
	answer, err := Format(b, "T03")
	if err != nil {
		t.Fatal(err)
	}
	if answer.Status != "FORMATTED" || !slices.Equal(answer.Formatted, []string{"tests/test_scenarios.py"}) || !slices.Equal(answer.Restored, []string{"app/messy.py"}) {
		t.Fatalf("%+v", answer)
	}
	contains(t, answer.RestoredNote, "app/messy.py")
	contains(t, answer.Committed, "Nothing", "mach build red LOCAL-001 T03")
	if got := readFile(t, filepath.Join(w, "tests/test_scenarios.py")); got != "x = 1\ny = 2\n" {
		t.Errorf("not formatted: %q", got)
	}
	if got := readFile(t, filepath.Join(w, "app/messy.py")); got != "X = 1   \n" {
		t.Errorf("not put back: %q", got)
	}
	if !strings.Contains(p.GitIn(w, "log", "-1", "--format=%s"), "messy") {
		t.Error("format committed something")
	}
}

func TestFilesInTheFormatCommandAreExactlyTheTasksFiles(t *testing.T) {
	p := building(t)
	set(t, p, func(r *core.Record) { r.FormatCmd = s("format-standin {files}") })
	put(t, workOf(p), map[string]string{"tests/test_scenarios.py": "x = 1   \n", "tests/odd name.py": "y = 2\n"})
	answer, err := Format(open(t, p), "T03")
	if err != nil || !slices.Equal(answer.Formatted, []string{"tests/test_scenarios.py"}) {
		t.Fatalf("%+v %v", answer, err)
	}
	lines := strings.Split(strings.TrimSpace(readFile(t, os.Getenv("FORMAT_LOG"))), "\n")
	if last := lines[len(lines)-1]; last != "tests/odd name.py tests/test_scenarios.py" {
		t.Errorf("the command was given %q", last)
	}
	// With nothing changed, {files} names no file: nothing to format, nothing run.
	p.GitIn(workOf(p), "stash", "-u", "-q")
	answer, err = Format(open(t, p), "T03")
	if err != nil || answer.Status != "NOTHING_TO_FORMAT" {
		t.Fatalf("%+v %v", answer, err)
	}
}

func TestFormatRefusalsSayWhatToDoNext(t *testing.T) {
	p := building(t)
	put(t, workOf(p), map[string]string{"tests/test_scenarios.py": "x = 1\n"})
	_, err := Format(open(t, p), "T03")
	contains(t, refused(t, err, "no-format-command"), "mach build set-commands LOCAL-001 --format-cmd")
	set(t, p, func(r *core.Record) { r.FormatCmd = s("format-standin") })
	_, err = Format(open(t, p), "T04")
	contains(t, refused(t, err, "plan-order"), "T04 is not the open task", "mach build format LOCAL-001 T03")
	_, err = Format(open(t, p), "T09")
	refused(t, err, "unknown-task")
}

// From RemoveTest: a file is removed in the open task and committed by its step.
func TestAFileIsRemovedInTheOpenTask(t *testing.T) {
	p := building(t)
	w := workOf(p)
	b := open(t, p)
	removed, err := Remove(b, "T03", []string{"./app/invite.py"})
	if err != nil {
		t.Fatal(err)
	}
	if removed.Status != "REMOVED" || !slices.Equal(removed.Removed, []string{"app/invite.py"}) {
		t.Fatalf("%+v", removed)
	}
	if _, err := os.Stat(filepath.Join(w, "app/invite.py")); !os.IsNotExist(err) {
		t.Error("not removed")
	}
	contains(t, removed.Committed, "mach build red LOCAL-001 T03")
	_, err = Remove(b, "T03", []string{"app/invite.py"})
	contains(t, refused(t, err, "no-such-file"), "is not in the ticket's working copy")
	_, err = Remove(b, "T03", []string{"../../outside.txt"})
	contains(t, refused(t, err, "outside-checkout"), "is not inside the ticket's working copy")
	_, err = Remove(b, "T03", []string{".git/HEAD"})
	contains(t, refused(t, err, "outside-checkout"), "Git's records")
	_, err = Remove(b, "T03", []string{"app"})
	refused(t, err, "not-a-file")
	_, err = Remove(b, "T01", []string{"README.md"})
	contains(t, refused(t, err, "plan-order"), "is not the open task", "mach build remove LOCAL-001 T03 <file>")
	// Every file is checked before any is removed.
	_, err = Remove(b, "T03", []string{"README.md", "nothing.txt"})
	refused(t, err, "no-such-file")
	if _, err := os.Stat(filepath.Join(w, "README.md")); err != nil {
		t.Error("a file was removed though another was refused")
	}
}

// From FinishFixTaskTest: the finish opens a fix task when only lint or the format check fails, completed by green.
func TestTheFinishOpensAStyleFixTask(t *testing.T) {
	p := building(t)
	b := open(t, p)
	for i := range b.Record.Tasks {
		b.Record.Tasks[i].Status = "done"
	}
	b.Record.LintCmd, b.Record.FormatCmd = s("lint-standin"), s("format-standin")
	words, err := OpenStyleFixTask(b, true, false)
	if err != nil {
		t.Fatal(err)
	}
	contains(t, words, "only the lint command fails", "opened L-T01 [impl]", "mach build green LOCAL-001 L-T01", "mach build format LOCAL-001 L-T01")
	if err := b.Save(); err != nil {
		t.Fatal(err)
	}
	b = open(t, p)
	last := b.Record.Tasks[len(b.Record.Tasks)-1]
	if last.ID != "L-T01" || last.AddedBy != FixAddedBy || last.Kind != "impl" || last.TaskLoop == nil || *last.TaskLoop != 0 || b.Record.Loop != 0 {
		t.Fatalf("%+v", last)
	}
	d := b.Record.Deviations[len(b.Record.Deviations)-1]
	if d.Type != "lint-fix-task" || d.By != "build station" || string(d.Rest["opened_task"]) != `"L-T01"` || string(d.Rest["lint_failed"]) != "true" {
		t.Fatalf("%+v", d)
	}
	plan := readFile(t, b.File("plan.md"))
	if !strings.Contains(plan, "- [ ] L-T01 [impl] "+FixTaskText+"\n\n## File touch map") {
		t.Errorf("plan.md:\n%s", plan)
	}
	// The fix task's green needs the format check to pass too.
	put(t, workOf(p), map[string]string{"README.md": "# BAD\n"})
	_, err = ChecksAtGreen(b, &last)
	refused(t, err, "lint-red") // lint was not checked at the start: a fix task is held by it all the same
	put(t, workOf(p), map[string]string{"README.md": "# Sample    \n"})
	_, err = ChecksAtGreen(b, &last)
	contains(t, refused(t, err, "format-red"), "the format check does not", "would change files this ticket changed: README.md", "mach build format LOCAL-001 L-T01")
	if got := readFile(t, filepath.Join(workOf(p), "README.md")); got != "# Sample    \n" {
		t.Error("the check changed the file")
	}
	put(t, workOf(p), map[string]string{"README.md": "# Sample\n"})
	note, err := ChecksAtGreen(b, &last)
	if err != nil {
		t.Fatal(err)
	}
	contains(t, note, "The format check passed.")
	// Opened again while it still fails: L-T02.
	words, _ = OpenStyleFixTask(b, false, true)
	contains(t, words, "opened L-T02", "only the format check fails")
}

func TestFormatProblemWords(t *testing.T) {
	if got := FormatProblem(report.Check{Command: s("fmt"), Status: "fail", OutputTail: "boom"}); got != "The format command (fmt) did not succeed.\nboom" {
		t.Error(got)
	}
}

// ticket_files: what the ticket changed, committed or not, by-products left out.
func TestTicketFiles(t *testing.T) {
	p := building(t)
	put(t, workOf(p), map[string]string{"tests/test_scenarios.py": "x\n", "app/__pycache__/invite.cpython-312.pyc": "x"})
	files, err := TicketFiles(open(t, p))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(files, []string{"app/invite.py", "tests/test_invite.py", "tests/test_scenarios.py"}) {
		t.Errorf("%v", files)
	}
}

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{"a/b.py": "a/b.py", "odd name.py": "'odd name.py'", "it's": `'it'"'"'s'`, "": "''", "@types/node@1.0": "@types/node@1.0"} {
		if got := shellQuote(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
