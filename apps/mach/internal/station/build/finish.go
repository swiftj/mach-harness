package build

import (
	"encoding/json/jsontext"
	"fmt"
	"slices"
	"strings"

	"mach/internal/cli"
	"mach/internal/refusal"
	"mach/internal/station/build/checks"
	"mach/internal/station/build/core"
	"mach/internal/station/build/lanework"
	"mach/internal/station/build/mainline"
	"mach/internal/station/build/report"
	"mach/internal/station/build/suite"
	"mach/internal/store"
	"mach/internal/work"
)

// NotFinished is the refusal code of a finish that found problems; a finish stopped by the time limit is refused under
// suite.LimitCode.
const NotFinished = "not-finished"

// BuiltAnswer is what finish answers once the build report is written.
type BuiltAnswer struct {
	Status              string   `json:"status"` // "BUILT"
	Report              string   `json:"report"`
	Diff                string   `json:"diff"`
	Tasks               int      `json:"tasks"`
	SeenFailingFirst    int      `json:"tests_seen_failing_first"`
	Deviations          int      `json:"deviations"`
	StylingFindings     int      `json:"styling_findings"`
	Lint                string   `json:"lint"`
	HumanReviewRequired bool     `json:"human_review_required"`
	Format              string   `json:"format,omitzero"`
	Installed           []string `json:"installed,omitzero"`
	SuspectedFlaky      []string `json:"suspected_flaky,omitzero"`
	// ApprovalStands is, after a notes pass that changed no code, the approval in force again (0.54.0).
	ApprovalStands string `json:"approval_stands,omitzero"`
	Next           string `json:"next"`
}

func (a *BuiltAnswer) Words() string {
	return lines(fmt.Sprintf("Built: %d tasks, %s.", a.Tasks, a.Diff), "The build report is "+a.Report+".", "Next: "+a.Next)
}

func (s *station) runFinish(c *cli.Call, o *Options) (any, error) {
	b, err := s.open(c, o.Ticket)
	if err != nil {
		return nil, err
	}
	return s.Finish(b, o.EntryPoints, c.Dir)
}

// Finish is every check at the end of a build, then the build report (0.38.1 cmd_finish): every task done and committed,
// the whole suite passing (or the last step's whole run on exactly this code reused), every spec ID named by a test,
// lint and the format check. A finish with problems is refused under not-finished and says each one; when only lint or
// the format check fails, it opens a fix task. entryPoints is a note for the verifier, read from dir when relative.
func (s *station) Finish(b *core.Build, entryPoints, dir string) (*BuiltAnswer, error) {
	if err := b.RequireStarted(); err != nil {
		return nil, err
	}
	if b.Info.Stage == work.Built {
		return nil, refusal.New("wrong-stage", "This ticket is already built.")
	}
	if record := lanework.Record(b); record != nil && record.State == "open" {
		return nil, lanework.LanesOpenRefusal(b)
	}
	var problems []string
	var pending []string
	for _, t := range b.Record.Tasks {
		if !t.Done() {
			pending = append(pending, t.ID)
		}
	}
	if len(pending) > 0 {
		problems = append(problems, "Tasks not done: "+strings.Join(pending, ", ")+".")
	}
	problems = append(problems, notesProblems(b)...)
	dirty := b.ChangedFiles()
	if len(dirty) > 0 {
		problems = append(problems, fmt.Sprintf("Uncommitted changes in the ticket's working copy: %s. Every change belongs to a task, and every task "+
			"is committed. If a task needs them, its step was not run: run it. If the plan left them out, report a plan defect (in a revision round, "+
			"%s add-task gives them a task). Otherwise a person %s.", strings.Join(head(dirty, 8), ", "), core.Cmd,
			core.SetAsideHint(b.Work(), b.ID, "after the tasks")))
	}
	tests := s.suite(b)
	var final *report.Tests
	var ran *suite.Run
	if len(dirty) == 0 && len(pending) == 0 {
		final = report.ReusableSuiteRun(b)
	}
	if final == nil {
		earlier := focusedOnlySince(b)
		var err error
		if ran, err = tests.RunSuiteToPass("finish", nil, nil); err != nil {
			return nil, err
		}
		ran.Scope = suite.ScopeWhole
		if !ran.Passed && !ran.TimedOut() && len(earlier) > 0 {
			ran.SinceWords = fmt.Sprintf(" Since the last whole run, %s ran only the ticket's tests, so a change there may be what broke a test "+
				"outside them: look there first.", strings.Join(earlier, ", "))
		}
		kept, err := report.TestsOf(ran)
		if err != nil {
			return nil, err
		}
		final = &kept
	}
	stopped := ran != nil && ran.TimedOut()
	if stopped {
		problems = append(problems, tests.LimitWords(ran, fmt.Sprintf("run %s finish %s again", b.Command(), b.ID), "the whole suite"))
	} else if ran != nil && !ran.Passed {
		problems = append(problems, "The test suite does not pass:"+spaced(ran.RanTwice)+ran.SinceWords+"\n"+ran.OutputTail)
	}
	var style []string // lint and format problems: with every other check passing, the finish opens a fix task for them
	lint, err := finishLint(b, &style)
	if err != nil {
		return nil, err
	}
	formatting, err := checks.FormatCheck(b)
	if err != nil {
		return nil, err
	}
	if formatting.Status == "fail" {
		style = append(style, checks.FormatProblem(formatting))
	}
	if wanted, ok := specIDs(b); ok && !b.Record.Hardening {
		if untraced, respelled := unnamedIDs(b, wanted, b.Record.TestFiles); len(untraced) > 0 {
			also := ""
			if len(respelled) > 0 {
				also = " (found in another spelling: " + strings.Join(respelled, ", ") + ")"
			}
			problems = append(problems, "No test names these spec IDs: "+strings.Join(untraced, ", ")+also+". "+IDSpelling)
		}
	}
	// openedTask is the task this finish opened for a builder to carry on with (a style fix or a repair): the line
	// reads it from the gate's record and runs a builder again instead of stopping for a person.
	var openedTask any
	if len(style) > 0 && len(problems) == 0 {
		opened, err := checks.OpenStyleFixTask(b, lint.Status == "fail", formatting.Status == "fail")
		if err != nil {
			return nil, err
		}
		style = append(style, opened)
		openedTask = b.Record.Tasks[len(b.Record.Tasks)-1].ID
	}
	problems = append(problems, style...)
	// Every task done and committed, and the suite fails: the build repairs itself in place. The station opens a
	// repair task and a builder carries on from here; nothing is set aside and nobody is asked. After MaxRepairs in
	// one round a person says whether to go on (--repair), so a build that cannot be repaired does not run for ever.
	suiteFails := ran != nil && !ran.Passed && !stopped
	if suiteFails && len(pending) == 0 && len(dirty) == 0 {
		if checks.Repairs(b) < checks.MaxRepairs {
			opened, err := checks.OpenRepairTask(b, false)
			if err != nil {
				return nil, err
			}
			problems = append(problems, opened)
			openedTask = b.Record.Tasks[len(b.Record.Tasks)-1].ID
		} else {
			problems = append(problems, fmt.Sprintf("%d repair tasks in this round have not made the suite pass, so the station opened no more by "+
				"itself. Nothing built is set aside. On a person's word, %s repair %s opens another and the build carries on.",
				checks.MaxRepairs, b.Command(), b.ID))
		}
	}
	if len(problems) > 0 {
		if err := b.Save(); err != nil {
			return nil, err
		}
		code := NotFinished
		if stopped {
			code = suite.LimitCode
		}
		b.Gate("build.finish", "refuse", code, false, map[string]any{"problems": len(problems), "tasks_pending": len(pending), "opened_task": openedTask})
		return nil, refusal.New(code, "Not finished:\n- "+strings.Join(problems, "\n- "))
	}
	return s.writeReport(b, final, ran, lint, formatting, entryPoints, dir)
}

// finishLint is the lint command's run at the finish; a failure that is not one the build started with is a style
// problem.
func finishLint(b *core.Build, style *[]string) (report.Check, error) {
	lint := report.Check{Command: b.Record.LintCmd, Status: "none configured"}
	command := work.Val(b.Record.LintCmd)
	if command == "" {
		return lint, nil
	}
	ran, err := b.RunCommand(command, checks.LintTimeout, "")
	if err != nil {
		r, ok := refusal.As(err)
		if !ok {
			return lint, err
		}
		return report.Check{Command: &command, Status: "unverified", Note: r.Message}, nil
	}
	code, secs, passed := ran.ExitCode, ran.Seconds, ran.Passed
	lint = report.Check{Command: &command, Status: "pass", ExitCode: &code, Passed: &passed, Seconds: &secs}
	switch {
	case !ran.Passed && checks.LintStartState(b) == "fail":
		lint.Status, lint.Note = "failing-at-start", checks.LintFailingAtStart
	case !ran.Passed:
		lint.Status, lint.OutputTail = "fail", ran.OutputTail
		*style = append(*style, "The linter reports problems:\n"+ran.OutputTail)
	}
	return lint, nil
}

// writeReport writes build-report.json and the suite's log, and moves the ticket to built.
func (s *station) writeReport(b *core.Build, final *report.Tests, ran *suite.Run, lint, formatting report.Check, entryPoints, dir string) (*BuiltAnswer, error) {
	// The verify station reuses this run when nothing changed after it: it needs the commit the suite ran on, and the
	// output beside the report (build-suite.log) so the reuse can show it.
	final.RanOn = b.Head()
	if ran != nil && ran.Output != "" {
		text := fmt.Sprintf("$ %s\n(in %s, at %s)\n\n%s\n\nexit code: %d\nseconds: %v\n", ran.Command, b.Work(), b.Stamp(),
			strings.TrimRight(ran.Output, " \t\r\n"), ran.ExitCode, ran.Seconds)
		if err := store.WriteFile(b.File(report.SuiteLog), []byte(text), 0o644); err != nil {
			return nil, err
		}
		final.Log = report.SuiteLog
	}
	changes := report.OwnChanges(b)
	stat := b.GitOut(b.Work(), append([]string{"diff", "--shortstat"}, report.DiffArgs(changes)...)...)
	var files []string
	for _, name := range strings.Split(b.Git(b.Work(), append([]string{"diff", "--name-only"}, report.DiffArgs(changes)...)...).Stdout, "\n") {
		if strings.TrimSpace(name) != "" {
			files = append(files, name)
		}
	}
	styling := report.UIFindings(b, changes)
	r := s.reportOf(b, *final, lint, changes, stat, files, styling)
	if b.Record.TestFileCmd != nil { // the checked way to run only some test files
		r.TestFileCommand = b.Record.TestFileCmd
	}
	if formatting.Command != nil { // only with a recorded format command
		f := formatting.Reported()
		r.Format = &f
	}
	if atStart := b.Record.LintAtStart; atStart != nil {
		copied := *atStart
		r.LintAtStart = &copied
	}
	if entryPoints != "" {
		r.EntryPoints = checks.KeepEntryPoints(b, entryPoints, dir)
	}
	r.CommandChanges = b.Record.CommandChanges // only when the commands changed while building
	r.Installs = checks.InstallsReport(b.Record)
	r.SuspectedFlaky = suite.FlakyReport(b.Record)
	if lanework.Record(b) != nil {
		lanework.ReportLanes(b, r)
	}
	notes := b.Record.NotesOpen()
	if notes {
		answered := *b.Record.NotesPass
		answered.Open = false
		r.NotesPass = &answered
	}
	if err := report.Write(b.Root(), r); err != nil {
		return nil, err
	}
	if err := b.UpdateInfo(func(c *work.Cell) error { c.Stage = work.Built; return nil }); err != nil {
		return nil, err
	}
	// The review's notes pass (0.54.0): the answers go to the review station. With no code changed, every note was
	// answered with a reason and the panel's approval is in force again: no new verification or review.
	restored := ""
	if notes {
		var err error
		if restored, err = finishNotes(b); err != nil {
			return nil, err
		}
	}
	if err := b.Save(); err != nil {
		return nil, err
	}
	b.Gate("build.finish", "pass", "", false, nil)
	exited := map[string]any{"outcome": "built", "stage": "built", "tasks": len(r.Tasks), "head": work.Short(r.Head),
		"deviations": len(r.Deviations), "tests_seen_failing_first": r.SeenFailingFirst}
	next := "Hand the ticket to the verify station. The builder does not verify or review its own work."
	if notes {
		exited["notes_pass"] = true
		if restored != "" {
			exited["outcome"], exited["stage"] = "notes-answered", string(work.Approved)
			next = fmt.Sprintf("Every note of round %s is answered with a reason and no code changed, so the panel's approval stands: the "+
				"ticket goes on to the merge.", b.Record.NotesPass.Round)
			if restored == "AWAITING_HUMAN" {
				exited["stage"] = string(work.AwaitingHuman)
				next = fmt.Sprintf("Every note of round %s is answered with a reason and no code changed, so the panel's approval stands: a "+
					"person approves the ticket before merge, with the notes and the builder's answers.", b.Record.NotesPass.Round)
			}
		} else {
			next = fmt.Sprintf("Hand the ticket to the verify station. The fix of the review's notes is verified, then reviewed again as a repeat "+
				"of round %s; it uses no round. The builder does not verify or review its own work.", b.Record.NotesPass.Round)
		}
	}
	b.Log().Exit("build", exited)
	a := &BuiltAnswer{Status: "BUILT", Report: b.File(report.File), Diff: stat, Tasks: len(r.Tasks), SeenFailingFirst: r.SeenFailingFirst,
		Deviations: len(r.Deviations), StylingFindings: len(styling), Lint: lint.Status, HumanReviewRequired: r.HumanReviewRequired,
		Next: next, ApprovalStands: restored}
	if formatting.Command != nil {
		a.Format = formatting.Status
	}
	for _, item := range r.Installs {
		for _, p := range item.Packages {
			a.Installed = append(a.Installed, p.Name+"@"+p.Version)
		}
	}
	var flaky []string
	for _, entry := range r.SuspectedFlaky {
		for _, t := range entry.Tests {
			flaky = append(flaky, t.Name)
		}
	}
	if len(flaky) > 0 {
		a.SuspectedFlaky = sortedSet(flaky)
	}
	return a, nil
}

// reportOf is the build report's body.
func (s *station) reportOf(b *core.Build, final report.Tests, lint report.Check, changes report.Changes, stat string, files, styling []string) *report.Report {
	rec := b.Record
	r := &report.Report{TicketID: b.ID, SliceID: b.Info.SliceID, Status: "BUILT", FinishedAt: b.Stamp(), Branch: b.Info.Branch,
		Baseline: rec.Baseline, Head: b.Head(), ReviewLoop: rec.Loop, Risk: b.Info.Risk, HumanReviewRequired: humanReview(b),
		Tests: final, Lint: lint.Reported(), Tasks: []report.TaskLine{}, Deviations: nonNil(rec.Deviations), FilesChanged: nonNil(files),
		Diff: stat, ComparedWith: changes.Base, TestFiles: nonNil(rec.TestFiles), StylingFindings: nonNil(styling),
		PassingOnFirstRun: []string{}, WrittenEarly: []string{}, ImplsAlreadyDone: []string{},
		NewTestsFirstRun: report.NewTestsFirstRun{AlreadyPassing: map[string]jsontext.Value{}, CheckedTasks: []string{}}}
	for i := range rec.Tasks {
		t := &rec.Tasks[i]
		r.Tasks = append(r.Tasks, report.LineOf(t))
		switch t.FirstRun {
		case "fail":
			r.SeenFailingFirst++
		case "pass":
			r.PassingOnFirstRun = append(r.PassingOnFirstRun, t.ID)
		case "not-run":
			r.WrittenEarly = append(r.WrittenEarly, t.ID)
		}
		var first struct {
			Failed []string       `json:"failed"`
			Passed jsontext.Value `json:"passed"`
		}
		if core.Decode(t.TestsFirstRun, &first) {
			r.NewTestsFirstRun.SeenFailing += len(first.Failed)
			if len(first.Passed) > 0 && string(first.Passed) != "[]" && string(first.Passed) != "null" {
				r.NewTestsFirstRun.AlreadyPassing[t.ID] = first.Passed
			}
			r.NewTestsFirstRun.CheckedTasks = append(r.NewTestsFirstRun.CheckedTasks, t.ID)
		}
	}
	for _, d := range rec.Deviations {
		if d.Type == "impl-already-done" && d.Task != nil && !slices.Contains(r.ImplsAlreadyDone, *d.Task) {
			r.ImplsAlreadyDone = append(r.ImplsAlreadyDone, *d.Task)
		}
	}
	slices.Sort(r.ImplsAlreadyDone)
	note := report.MainMergesNote
	if changes.Note != "" {
		note += " " + changes.Note
	}
	r.MainMerges = report.MainMerges{Enabled: mainline.Enabled(b), Merges: nonNil(rec.MainMerges), Note: note}
	r.Timing = report.TimingOf(b, final, lanework.LanesTiming(b))
	r.ADRs = report.ADRsReport(b)
	r.SecretScan = report.SecretScan{Enabled: b.Config.Security.Scan.Enabled, NotASecret: []report.NotASecret{}}
	for _, d := range rec.Deviations {
		if d.Type != "not-a-secret" {
			continue
		}
		var candidates []jsontext.Value
		if raw, ok := d.Rest["candidates"]; ok {
			_ = store.Unmarshal(raw, &candidates)
		}
		r.SecretScan.NotASecret = append(r.SecretScan.NotASecret, report.NotASecret{Task: d.Task, Reason: d.Detail, Candidates: nonNil(candidates)})
	}
	return r
}

// humanReview is cell.json's human_review_required, or a High-risk ticket.
func humanReview(b *core.Build) bool {
	required := b.Info.HumanReviewRequired
	return required != nil && *required || work.Val(b.Info.Risk) == "High"
}

// focusedOnlySince are the tasks that ran only the ticket's tests since the last whole run.
func focusedOnlySince(b *core.Build) []string {
	since := ""
	if w := b.Record.WholeSuite; w != nil {
		since = w.LastAt
	}
	var out []string
	for _, t := range b.Record.Tasks {
		if t.Done() && t.TestRun != nil && t.TestRun.Scope == suite.ScopeTicket && t.At >= since {
			out = append(out, t.ID)
		}
	}
	return out
}

// RepairAnswer is what `build repair` answers.
type RepairAnswer struct {
	Status string `json:"status"` // "REPAIR-OPEN"
	Task   string `json:"task"`
	By     string `json:"by"`
	Next   string `json:"next"`
}

func (a *RepairAnswer) Words() string {
	return lines("Repair task "+a.Task+" is open. Nothing built is set aside.", "Next: "+a.Next)
}

// runRepair opens a repair task on a person's word: the build's tasks are all done, something is still wrong (the
// suite, a file the plan left out, a line of the README), and the person wants it put right where the build stands.
// Nothing is set aside, no plan is written again, and no round is used. With a task still open that task's own step
// takes the change (--allow-extra, --amend-test), so there is nothing to open.
func (s *station) runRepair(c *cli.Call, o *Options) (any, error) {
	b, err := s.open(c, o.Ticket)
	if err != nil {
		return nil, err
	}
	if err := b.RequireStarted(); err != nil {
		return nil, err
	}
	if b.Info.Stage == work.Built {
		return nil, refusal.New("wrong-stage", "This ticket is already built.").
			Then("A person changes it from here in the walkthrough (/mach decide): send it back to the builder with what to change.")
	}
	if record := lanework.Record(b); record != nil && record.State == "open" {
		return nil, lanework.LanesOpenRefusal(b)
	}
	for _, t := range b.Record.Tasks {
		if !t.Done() {
			return nil, refusal.Newf("task-open", "%s is still open, so the repair goes in its own step: nothing more needs opening.", t.ID).
				Then(fmt.Sprintf(`Make the change and complete %s; where it touches a file the plan did not give it, add --allow-extra "<why>", and `+
					`for an existing test, --amend-test "<why>".`, t.ID))
		}
	}
	if _, err := checks.OpenRepairTask(b, true); err != nil {
		return nil, err
	}
	task := &b.Record.Tasks[len(b.Record.Tasks)-1]
	by := strings.TrimSpace(o.By.Value)
	if by == "" {
		by = "a person"
	}
	if words := strings.Join(strings.Fields(o.Guidance), " "); words != "" {
		task.Text += ". " + by + " said: " + words
	}
	if err := b.Save(); err != nil {
		return nil, err
	}
	return &RepairAnswer{Status: "REPAIR-OPEN", Task: task.ID, By: by,
		Next: fmt.Sprintf("a builder completes %s with %s green %s %s and runs %s finish %s.", task.ID, b.Command(), b.ID, task.ID, b.Command(), b.ID)}, nil
}
