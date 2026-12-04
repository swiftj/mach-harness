package build

import (
	"encoding/json/jsontext"
	"fmt"
	"strings"

	"mach/internal/cli"
	"mach/internal/proc"
	"mach/internal/refusal"
	"mach/internal/station/build/brief"
	"mach/internal/station/build/checks"
	"mach/internal/station/build/core"
	"mach/internal/station/build/lanework"
	"mach/internal/station/build/report"
	"mach/internal/station/build/suite"
	"mach/internal/store"
	"mach/internal/work"
)

// What set-commands says of a built ticket whose commands changed.
const (
	BuiltStands = "The build's finish stands: the whole suite passed with the new command on exactly the code that was built. Its report now " +
		"names the new command and the change, so verification runs the new command and review sees why it changed."
	BuiltReopened = "The build's finish no longer stands: the new command does not pass on the code that was built, so the ticket is back to " +
		"building with the suite red (or not known, if the command cannot run yet), and its build report is marked reopened so nothing trusts " +
		"it. Nothing is lost: every task and commit stays as it was. The builder carries on from " + core.Cmd + " next, makes the whole suite " +
		"pass with the new command, and finishes again. No review round is used."
	// The text of the task set-commands adds when every task is done and the new command does not pass.
	CommandTaskText = "Make the whole suite pass with the new test command"
	LintTaskText    = "Make the linter pass with the new lint command"
)

// setByVia is who recorded a command a person gave, by where they decided.
var setByVia = map[string]string{"terminal": "an agent, on the person's instruction in conversation", "floor": "a person, in the Factory Floor"}

// CommandsArgs are what set-commands is given: the commands (nil for one not given), why, and who.
type CommandsArgs struct {
	Test, Lint, Format, Setup *string
	Reason                    string
	By                        *string
	Via                       string
}

// Changed is one command changed: which, and its old and new values.
type Changed struct {
	Command string  `json:"command"`
	Old     *string `json:"old"`
	New     string  `json:"new"`
}

// SetupSaid is what set-commands did with the setup command.
type SetupSaid struct {
	Command string   `json:"command"`
	Changed bool     `json:"changed"`
	Ran     bool     `json:"ran"`
	Passed  *bool    `json:"passed,omitzero"`
	Seconds *float64 `json:"seconds,omitzero"`
	Output  string   `json:"output,omitzero"`
	Note    string   `json:"note,omitzero"`
	Next    string   `json:"next,omitzero"`
}

// SuiteSaid is the whole suite run with a new test command, or why it was not run.
type SuiteSaid struct {
	NotRun     string   `json:"not_run,omitzero"`
	Passed     *bool    `json:"passed,omitzero"`
	ExitCode   *int     `json:"exit_code,omitzero"`
	Seconds    *float64 `json:"seconds,omitzero"`
	Command    string   `json:"command,omitzero"`
	Scope      string   `json:"scope,omitzero"`
	Stopped    string   `json:"stopped,omitzero"`
	OutputTail string   `json:"output_tail,omitzero"`
}

// CommandsAnswer is set-commands' answer.
type CommandsAnswer struct {
	Status           string           `json:"status"` // "COMMANDS_SET", "UNCHANGED", "SETUP_FAILED"
	TicketID         string           `json:"ticket_id"`
	TestCmd          *string          `json:"test_cmd,omitzero"`
	LintCmd          *string          `json:"lint_cmd,omitzero"`
	FormatCmd        *string          `json:"format_cmd,omitzero"`
	Changed          []Changed        `json:"changed,omitzero"`
	Unchanged        []string         `json:"unchanged,omitzero"`
	Recorded         string           `json:"recorded"`
	NewTestsRunAlone *suite.FileCheck `json:"new_tests_run_alone,omitzero"`
	Suite            *SuiteSaid       `json:"suite,omitzero"`
	Next             string           `json:"next"`
	Build            string           `json:"build,omitzero"`
	Stage            work.Stage       `json:"stage,omitzero"`
	Lint             *report.Check    `json:"lint,omitzero"`
	TaskAdded        string           `json:"task_added,omitzero"`
	SetupCmd         string           `json:"setup_cmd,omitzero"`
	Setup            *SetupSaid       `json:"setup,omitzero"`
}

func (a *CommandsAnswer) Words() string {
	out := []string{a.Recorded}
	if a.Build != "" {
		out = append(out, a.Build)
	}
	if a.Setup != nil && a.Setup.Next != "" {
		out = append(out, a.Setup.Next)
	}
	return lines(append(out, "Next: "+a.Next)...)
}

func (s *station) runSetCommands(c *cli.Call, o *Options) (any, error) {
	b, err := s.open(c, o.Ticket)
	if err != nil {
		return nil, err
	}
	if !o.Reason.Set {
		return nil, cli.Usagef("--reason is required")
	}
	return s.SetCommands(b, CommandsArgs{Test: o.TestCmd.Given(), Lint: o.LintCmd.Given(), Format: o.FormatCmd.Given(), Setup: o.SetupCmd.Given(),
		Reason: o.Reason.Value, By: o.By.Given(), Via: o.Via})
}

// SetCommands gives a build in progress its test, lint, format or setup command, or changes it, recorded as a deviation
// for the reviewers; nothing is restarted (0.38.1 cmd_set_commands_with_setup and cmd_set_commands). The setup command
// is run at once in the ticket's working copy (in each lane's at its next step while the lanes are open). A build that
// is already built keeps its finish when the new commands pass on exactly the code that was built, and goes back to
// building otherwise.
func (s *station) SetCommands(b *core.Build, args CommandsArgs) (*CommandsAnswer, error) {
	others := args.Test != nil || args.Lint != nil || args.Format != nil
	if args.Setup == nil && !others && b.Started() {
		return nil, refusal.New("nothing-to-set", "Name the command to set: --test-cmd \"<command>\", --lint-cmd \"<command>\", --format-cmd "+
			"\"<command>\", --setup-cmd \"<command>\", or more than one. "+core.SetCommandsHint(b.ID))
	}
	if !b.Started() {
		flag := "--test-cmd"
		if args.Setup != nil {
			flag = "--setup-cmd"
		}
		return nil, refusal.Newf("not-started", "Building has not started for %s, so there is no build to give a command to. Pass it to the start: "+
			"%s start %s %s \"<command>\"", b.ID, b.Command(), b.ID, flag)
	}
	reason := strings.Join(strings.Fields(args.Reason), " ")
	if reason == "" {
		return nil, refusal.New("no-reason", "--reason is required: say truly why the build needs this command (where it comes from, or why the one "+
			"recorded is wrong). It goes to the reviewers.")
	}
	person := ""
	if args.By != nil {
		person = strings.Join(strings.Fields(*args.By), " ")
		if len([]rune(person)) < 2 {
			return nil, refusal.New("person-missing", "--by must name the person who gave the command.")
		}
	}
	via := args.Via
	if via == "" {
		via = "terminal"
	}
	if _, ok := setByVia[via]; !ok {
		return nil, cli.Usagef("--via is terminal or floor, not '%s'", via)
	}
	var answer *CommandsAnswer
	if others {
		var err error
		if answer, err = s.setCommands(b, args, reason, person, via); err != nil {
			return nil, err
		}
	}
	if args.Setup == nil {
		return answer, nil
	}
	return s.setSetup(b, *args.Setup, reason, person, via, answer)
}

// decided is the person's part of a change record: who gave the command and who recorded it.
func decided(person, via string) map[string]string {
	if person == "" {
		return nil
	}
	return map[string]string{"by": person, "recorded_by": setByVia[via]}
}

// commandChange is one entry of build.json's command_changes.
type commandChange struct {
	At         string     `json:"at"`
	Changed    []Changed  `json:"changed"`
	Reason     string     `json:"reason"`
	Loop       int        `json:"loop"`
	By         string     `json:"by,omitzero"`
	RecordedBy string     `json:"recorded_by,omitzero"`
	Rest       store.Rest `json:"-"`
}

// recordDeviation records a command's change for the reviewers, with the change's details on the deviation.
func recordDeviation(b *core.Build, kind, detail string, extra map[string]any, person, via string) {
	d := b.Deviation("", kind, detail)
	for k, v := range extra {
		setRest(&d.Rest, k, v)
	}
	for k, v := range decided(person, via) {
		setRest(&d.Rest, k, v)
	}
}

func (s *station) setCommands(b *core.Build, args CommandsArgs, reason, person, via string) (*CommandsAnswer, error) {
	type given struct {
		kind  string
		value string
	}
	var commands []given
	for _, g := range []struct {
		kind  string
		value *string
	}{{"test", args.Test}, {"lint", args.Lint}, {"format", args.Format}} {
		if g.value != nil {
			commands = append(commands, given{g.kind, *g.value})
		}
	}
	for _, g := range commands {
		if strings.TrimSpace(g.value) == "" {
			return nil, refusal.Newf("command-empty", "--%s-cmd is empty. Name the command the build runs.", g.kind)
		}
		if _, err := proc.Split(g.value); err != nil {
			return nil, refusal.Newf("command-unparsable", "--%s-cmd cannot be read as a command (%v): check its quotes. Nothing was changed.", g.kind, err)
		}
	}
	stage := b.Info.Stage
	built := stage == work.Built
	if stage != work.Building && !built {
		return nil, refusal.Newf("wrong-stage", "%s is not building (stage: %s), so there is no build in progress to change.", b.ID, stage)
	}
	if built {
		if judged := judgedSinceBuilt(b); judged != "" {
			return nil, refusal.Newf("wrong-stage", "%s is built and %s has already judged this build under the commands its report names, so "+
				"changing them now would leave that judgement standing on a command it never ran. Its commands change while it is building, "+
				"which it is again in a revision round (%s revise), when a round's findings send it back.", b.ID, judged, core.Cmd)
		}
		if dirty := b.ChangedFiles(); len(dirty) > 0 {
			return nil, refusal.Newf("uncommitted-changes", "%s is built, and its working copy has uncommitted changes (%s), so the suite cannot be "+
				"run on exactly the code that was built. Nothing was changed. A person %s; then run %s set-commands %s again.", b.ID,
				strings.Join(head(dirty, 5), ", "), core.SetAsideHint(b.Work(), b.ID, "after the build"), b.Command(), b.ID)
		}
	}
	var (
		lanesOpen   bool
		changed     []Changed
		unchanged   []string
		calibration *suite.FileCheck
		ran         *SuiteSaid
		lint        *report.Check
		fixTask     string
		outcome     string
	)
	body := func() error {
		record := lanework.Record(b)
		lanesOpen = record != nil && record.State == "open"
		at := b.Stamp()
		changed, unchanged = nil, nil
		changedTest, changedLint := false, false
		for _, g := range commands {
			value := strings.TrimSpace(g.value)
			slot := commandSlot(b.Record, g.kind)
			old := *slot
			if old != nil && *old == value {
				unchanged = append(unchanged, g.kind)
				continue
			}
			*slot = &value
			during := "first build"
			switch {
			case built:
				during = "built, before verification"
			case b.Record.Loop != 0:
				during = fmt.Sprintf("revision round %d", b.Record.Loop)
			case record != nil:
				during = "lanes " + record.State
			}
			verb := "changed"
			if old == nil || *old == "" {
				verb = "set"
			}
			recordDeviation(b, g.kind+"-command-set", fmt.Sprintf("The %s command was %s while building (%s): %s -> %s. Reason: %s", g.kind, verb,
				during, quoted(old), quoted(value), reason), map[string]any{"command": g.kind, "old": old, "new": value, "reason": reason,
				"during": during, "at": at}, person, via)
			changed = append(changed, Changed{Command: g.kind, Old: old, New: value})
			changedTest = changedTest || g.kind == "test"
			changedLint = changedLint || g.kind == "lint"
		}
		if changedTest {
			b.Record.TestFileCmd, b.Record.TestOne, b.Record.TestFileCheck, b.Record.Focused = nil, nil, nil, nil
			tests := s.suite(b)
			check, err := tests.CalibrateTestFile()
			if err != nil {
				return err
			}
			calibration = &check
			b.Record.TestFileCheck = core.Raw(check)
			tests.RememberPythonCheck(check)
			if lanesOpen {
				ran = &SuiteSaid{NotRun: "The lanes are open: each lane's next step runs its tests with the new command, in its own working copy."}
			} else if ran, err = s.suiteWithNewCommand(b, tests); err != nil {
				return err
			}
		}
		if built && changedLint && b.Record.LintCmd != nil {
			lint = lintWithNewCommand(b)
		}
		if len(changed) == 0 {
			return nil
		}
		entry := commandChange{At: at, Changed: changed, Reason: reason, Loop: b.Record.Loop}
		if d := decided(person, via); d != nil {
			entry.By, entry.RecordedBy = d["by"], d["recorded_by"]
		}
		b.Record.CommandChanges = append(b.Record.CommandChanges, core.Raw(entry))
		testsPass := ran == nil || ran.Passed != nil && *ran.Passed
		lintFailed := lint != nil && lint.Status == "fail"
		if built {
			var err error
			if testsPass && !lintFailed {
				outcome, err = finishWithNewCommands(b, changed, reason, at, ran, lint)
			} else {
				outcome, err = reopenForCommands(b, ran, lint)
			}
			if err != nil {
				return err
			}
		}
		suiteNow := b.Record.Suite
		if !lanesOpen && (lintFailed || (suiteNow == "red" || suiteNow == "unknown") && changedTest) {
			var err error
			if fixTask, err = addCommandTask(b); err != nil {
				return err
			}
		}
		brief.Ensure(b, nil) // the brief names the commands
		return b.Save()
	}
	var err error
	if lanework.Record(b) != nil {
		err = b.WithLanesLock(true, body)
	} else {
		err = body()
	}
	if err != nil {
		return nil, err
	}
	if len(changed) > 0 {
		var kinds []string
		for _, c := range changed {
			kinds = append(kinds, c.Command)
		}
		code := "commands-set"
		b.Log().Gate("build", "build.set-commands", "pass", &code, true, map[string]any{"commands": kinds})
	}
	if outcome == "reopened" {
		b.Log().Enter("build", map[string]any{"stage": "building", "reopened": "commands-changed", "tasks": len(b.Record.Tasks)})
	}
	var next string
	switch {
	case fixTask != "":
		what := "the whole suite does not pass with the new command"
		if b.Record.Suite == "green" {
			what = "the linter does not pass with the new lint command"
		}
		next = fmt.Sprintf("Now %s, and every task of the plan is done, so %s was added: make it pass, then complete it with %s green %s %s (it may "+
			"change any file; committed tests are frozen as always, and --amend-test \"<why>\" records a test that is truly wrong). If nothing needs "+
			"to change once the command can run, complete it with %s green %s %s --already-done \"<why>\". Then %s finish %s.", what, fixTask,
			b.Command(), b.ID, fixTask, b.Command(), b.ID, fixTask, b.Command(), b.ID)
	case outcome == "stands":
		next = "The build's finish stands. Hand the ticket to the verify station, which runs the new command: mach verify start " + b.ID + "."
	case lanesOpen:
		next = fmt.Sprintf("Carry on where the build is: each lane's builder from %s next %s --lane <L>; the next step in every lane runs the tests "+
			"with the new command.", b.Command(), b.ID)
	default:
		next = fmt.Sprintf("Carry on from where the build is: %s next %s. Nothing done is undone, and the next whole-suite run uses the new command.",
			b.Command(), b.ID)
	}
	a := &CommandsAnswer{Status: "UNCHANGED", TicketID: b.ID, TestCmd: b.Record.TestCmd, LintCmd: b.Record.LintCmd, FormatCmd: b.Record.FormatCmd,
		Changed: nonNil(changed), Unchanged: nonNil(unchanged), Recorded: "Nothing was recorded: the command is already the one given.",
		NewTestsRunAlone: calibration, Next: next, TaskAdded: fixTask}
	if len(changed) > 0 {
		a.Status = "COMMANDS_SET"
		a.Recorded = "A deviation for the reviewers and the change record, with the old and the new command, the reason and when."
		a.Suite = ran
	}
	if built && len(changed) > 0 {
		a.Build = BuiltReopened
		if outcome == "stands" {
			a.Build = BuiltStands
		}
		a.Stage = b.Info.Stage
		a.Lint = lint
	}
	return a, nil
}

// commandSlot is where build.json keeps a command of this kind.
func commandSlot(rec *core.Record, kind string) **string {
	switch kind {
	case "test":
		return &rec.TestCmd
	case "lint":
		return &rec.LintCmd
	case "format":
		return &rec.FormatCmd
	}
	return &rec.SetupCmd
}

// suiteWithNewCommand runs the whole suite with a new test command, on the working copy as it is.
func (s *station) suiteWithNewCommand(b *core.Build, tests *suite.Suite) (*SuiteSaid, error) {
	ran, err := tests.RunTests(nil)
	if err != nil {
		r, ok := refusal.As(err)
		if !ok {
			return nil, err
		}
		b.Record.Suite = "unknown"
		return &SuiteSaid{NotRun: "The new command cannot run yet (" + r.Message + "). That is fine for a build that installs its own test tool: " +
			"each step that needs the tests runs them, and says so if they still cannot run."}, nil
	}
	b.Record.Suite = "red"
	if ran.Passed {
		b.Record.Suite = "green"
	}
	passed, code, secs := ran.Passed, ran.ExitCode, ran.Seconds
	said := &SuiteSaid{Passed: &passed, ExitCode: &code, Seconds: &secs, Command: ran.Command,
		Scope: "whole suite, on the working copy as it is now, uncommitted files included"}
	if ran.TimedOut() {
		said.Stopped = tests.LimitWords(ran, "carry on; the next step runs it again", "the whole suite")
	} else if !ran.Passed {
		said.OutputTail = ran.OutputTail
	}
	return said, nil
}

// lintWithNewCommand runs a built ticket's new lint command on the code that was built.
func lintWithNewCommand(b *core.Build) *report.Check {
	command := work.Val(b.Record.LintCmd)
	ran, err := b.RunCommand(command, checks.LintTimeout, "")
	if err != nil {
		note := err.Error()
		if r, ok := refusal.As(err); ok {
			note = r.Message
		}
		return &report.Check{Status: "unverified", Command: &command, Note: note}
	}
	code, secs := ran.ExitCode, ran.Seconds
	c := &report.Check{Status: "fail", Command: &command, ExitCode: &code, Seconds: &secs}
	if ran.Passed {
		c.Status = "pass"
	} else {
		c.OutputTail = ran.OutputTail
	}
	return c
}

// judgedSinceBuilt is the station that has already judged this build (its report's head), or "".
func judgedSinceBuilt(b *core.Build) string {
	r, found, err := report.Read(b.Root())
	if err != nil || !found || r.Head == "" {
		return ""
	}
	for _, name := range []string{"summary.json", "results.json"} {
		var evidence struct {
			Head string     `json:"head"`
			Rest store.Rest `json:"-"`
		}
		if store.Read(b.File("evidence", name), &evidence) == nil && evidence.Head == r.Head {
			return "verification"
		}
	}
	return ""
}

// finishWithNewCommands brings build-report.json up to date for a built ticket whose new commands pass on exactly the
// code that was built: its finish stands.
func finishWithNewCommands(b *core.Build, changed []Changed, reason, at string, ran *SuiteSaid, lint *report.Check) (string, error) {
	r, found, err := report.Read(b.Root())
	if err != nil {
		return "", err
	}
	if !found {
		r = &report.Report{}
	}
	if ran != nil && ran.Passed != nil && *ran.Passed {
		r.Tests = report.Tests{Command: ran.Command, ExitCode: *ran.ExitCode, Passed: true, Seconds: *ran.Seconds, Scope: suite.ScopeWhole,
			RanOn: b.Head(), Note: "Run when the command was changed after the tasks were done, on exactly the code that was built."}
	}
	if lint != nil {
		r.Lint = lint.Reported()
	}
	r.Deviations = nonNil(b.Record.Deviations)
	r.CommandChanges = nonNil(b.Record.CommandChanges)
	r.CommandsChangedAfterFinish = append(r.CommandsChangedAfterFinish, core.Raw(map[string]any{"at": at, "changed": changed, "reason": reason,
		"outcome": "the finish stands"}))
	return "stands", report.Write(b.Root(), r)
}

// reopenForCommands sends a built ticket whose new commands do not pass back to building, its report marked reopened.
func reopenForCommands(b *core.Build, ran *SuiteSaid, lint *report.Check) (string, error) {
	r, found, err := report.Read(b.Root())
	if err != nil {
		return "", err
	}
	if found {
		var passed, status any
		if ran != nil && ran.Passed != nil {
			passed = *ran.Passed
		}
		if lint != nil {
			status = lint.Status
		}
		r.Status = "REOPENED"
		r.Reopened = jsontext.Value(core.Raw(map[string]any{"at": b.Stamp(), "why": "The test or lint command was changed after the tasks were done, " +
			"and the new one does not pass on the code that was built.", "tests_passed": passed, "lint": status}))
		if err := report.Write(b.Root(), r); err != nil {
			return "", err
		}
	}
	return "reopened", b.UpdateInfo(func(c *work.Cell) error { c.Stage = work.Building; return nil })
}

// addCommandTask adds, when every task is done and the new command does not pass, an [impl] task (C-Tnn) so the
// builder can make it pass and commit that work. "" while a task is still to do: its own gates run the new command.
func addCommandTask(b *core.Build) (string, error) {
	if b.Record.NextTask() != nil {
		return "", nil
	}
	count := 0
	for _, t := range b.Record.Tasks {
		if t.AddedBy == "set-commands" {
			count++
		}
	}
	id := fmt.Sprintf("C-T%02d", count+1)
	text := CommandTaskText
	if b.Record.Suite == "green" {
		text = LintTaskText
	}
	loop := b.Record.Loop
	b.Record.Tasks = append(b.Record.Tasks, core.Task{ID: id, Kind: "impl", Text: text, IDs: []string{}, Files: []string{}, Status: "pending",
		AddedBy: "set-commands", TaskLoop: &loop})
	return id, addPlanLine(b, "- [ ] "+id+" [impl] "+text)
}

// setSetup records the setup command and runs it at once in the ticket's working copy (in each lane's at its next step
// while the lanes are open). earlier is the answer the other commands gave, when any were given.
func (s *station) setSetup(b *core.Build, given, reason, person, via string, earlier *CommandsAnswer) (*CommandsAnswer, error) {
	value := strings.TrimSpace(given)
	if value == "" {
		return nil, refusal.New("command-empty", "--setup-cmd is empty. Name the command that installs what the project needs.")
	}
	if _, err := proc.Split(value); err != nil {
		return nil, refusal.Newf("command-unparsable", "--setup-cmd cannot be read as a command (%v): check its quotes. Nothing was changed.", err)
	}
	if stage := b.Info.Stage; stage != work.Building && stage != work.Built {
		return nil, refusal.Newf("wrong-stage", "%s is not building (stage: %s), so there is no build in progress to change.", b.ID, stage)
	}
	var lanesOpen, changed bool
	body := func() error {
		record := lanework.Record(b)
		lanesOpen = record != nil && record.State == "open"
		old := b.Record.SetupCmd
		changed = old == nil || *old != value
		if !changed {
			return nil
		}
		at := b.Stamp()
		b.Record.SetupCmd = &value
		verb := "changed"
		if old == nil || *old == "" {
			verb = "set"
		}
		recordDeviation(b, "setup-command-set", fmt.Sprintf("The setup command was %s while building: %s -> %s. Reason: %s", verb, quoted(old),
			quoted(value), reason), map[string]any{"command": "setup", "old": old, "new": value, "reason": reason, "at": at}, person, via)
		entry := commandChange{At: at, Changed: []Changed{{Command: "setup", Old: old, New: value}}, Reason: reason, Loop: b.Record.Loop}
		if d := decided(person, via); d != nil {
			entry.By, entry.RecordedBy = d["by"], d["recorded_by"]
		}
		b.Record.CommandChanges = append(b.Record.CommandChanges, core.Raw(entry))
		return b.Save()
	}
	var err error
	if lanework.Record(b) != nil {
		err = b.WithLanesLock(true, body)
	} else {
		err = body()
	}
	if err != nil {
		return nil, err
	}
	setup := &SetupSaid{Command: value, Changed: changed}
	failed := ""
	if lanesOpen {
		setup.Note = "The lanes are open: each lane's working copy is set up with it at the lane's next step."
	} else {
		setup.Ran = true
		ran, err := s.suite(b).EnsureSetup(suite.SetupOptions{Force: true})
		if err != nil {
			r, ok := refusal.As(err)
			if !ok {
				return nil, err
			}
			failed = r.Message
			passed := false
			runes := []rune(failed)
			setup.Passed, setup.Output = &passed, string(runes[max(0, len(runes)-1500):])
		} else {
			passed := true
			setup.Passed = &passed
			if ran != nil {
				secs := ran.Seconds
				setup.Seconds = &secs
			}
		}
	}
	if failed != "" {
		already := " (it was already)"
		if changed {
			already = ""
		}
		setup.Next = "The setup command is recorded" + already + ", but it did not finish. Run it again with the same call once what stopped it is " +
			"put right (a network error, say), or change it: " + suite.SetupHint(b.ID) + ". The build carries on from where it is, and every step " +
			"that runs the tests sets the working copy up first."
	}
	a := earlier
	if a == nil {
		a = &CommandsAnswer{Status: "UNCHANGED", TicketID: b.ID, Recorded: "Nothing was recorded: the command is already the one given. It was run again.",
			Next: fmt.Sprintf("Carry on from where the build is: %s next %s.", b.Command(), b.ID)}
		if changed {
			a.Status = "COMMANDS_SET"
			a.Recorded = "A deviation for the reviewers and the change record, with the old and the new command, the reason and when."
		}
	}
	a.SetupCmd, a.Setup = value, setup
	if failed != "" {
		a.Status = "SETUP_FAILED"
	}
	return a, nil
}
