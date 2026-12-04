package build

// build.py's set-commands, up to "lanes (M22)": a build's test, lint, format and setup commands given or changed while
// it is building (or built), and what that does to a built ticket.

import (
	"bytes"
	"fmt"
	"strings"

	"mach/station/internal/pyjson"
)

// TestRunKeys is TEST_RUN_KEYS: the keys a change of test command makes stale (how one test file, and one test, are run).
var TestRunKeys = []string{"test_file_cmd", "test_one", "test_file_check", "focused"}

// CommandKeys is COMMAND_KEYS: the commands a lane takes from build.json.
var CommandKeys = append([]string{"test_cmd", "lint_cmd", "format_cmd"}, TestRunKeys...)

// BuiltStands is BUILT_STANDS.
const BuiltStands = "The build's finish stands: the whole suite passed with the new command on exactly the code that was built. Its report now " +
	"names the new command and the change, so verification runs the new command and review sees why it changed."

// BuiltReopened is BUILT_REOPENED.
const BuiltReopened = "The build's finish no longer stands: the new command does not pass on the code that was built, so the ticket is back to building " +
	"with the suite red (or not known, if the command cannot run yet), and its build report is marked reopened so nothing trusts " +
	"it. Nothing is lost: every task and commit stays as it was. The builder carries on from build.py next, makes the whole suite " +
	"pass with the new command, and finishes again. No review round is used."

// CommandTaskText and LintTaskText are COMMAND_TASK_TEXT and LINT_TASK_TEXT.
const (
	CommandTaskText = "Make the whole suite pass with the new test command"
	LintTaskText    = "Make the linter pass with the new lint command"
)

// whitespaceWords is " ".join((value or "").split()).
func whitespaceWords(p *string) string { return strings.Join(pyjson.Split(Str(p)), " ") }

// decidedBy is the person's record set-commands adds ({"by", "recorded_by"}), or an empty map without one.
func decidedBy(person string, args *Args) *pyjson.Map {
	if person == "" {
		return pyjson.NewMap()
	}
	via := args.Via
	if via == "" {
		via = "terminal"
	}
	recordedBy, ok := SetByVia[via]
	if !ok {
		Raise(&ValueError{Msg: "KeyError: " + pyjson.PyRepr(via)})
	}
	return pyjson.M("by", person, "recorded_by", recordedBy)
}

// withLanesLock is `with (lanes_lock(cell) if locked else contextlib.ExitStack()): body()`.
func withLanesLock(cell *Cell, locked bool, body func() error) error {
	if locked {
		return lanesLock(cell, body)
	}
	return body()
}

// CmdSetCommands is cmd_set_commands: give a build in progress its test, lint or format command, or change it, recorded
// as a deviation for the reviewers; nothing is restarted.
func CmdSetCommands(cell *Cell, args *Args) (int, error) {
	if !pyjson.Truthy(cell.State.Get("tasks")) {
		return 0, Refuse("Building has not started for "+cell.TicketID+", so there is no build to give a command to. Pass it to the start: "+
			"build.py start "+cell.TicketID+" --test-cmd \"<command>\"", "not-started")
	}
	reason := whitespaceWords(args.Reason)
	if reason == "" {
		return 0, Refuse("--reason is required: say truly why the build needs this command (where it comes from, or why the one recorded is wrong). "+
			"It goes to the reviewers.", "no-reason")
	}
	person := whitespaceWords(args.By)
	if args.By != nil && pyjson.Len(person) < 2 {
		return 0, Refuse("--by must name the person who gave the command.", "person-missing")
	}
	decided := decidedBy(person, args)
	type givenCommand struct{ kind, value string }
	var given []givenCommand
	for _, item := range []struct {
		kind  string
		value *string
	}{{"test", args.TestCmd}, {"lint", args.LintCmd}, {"format", args.FormatCmd}} {
		if item.value != nil {
			given = append(given, givenCommand{item.kind, *item.value})
		}
	}
	if len(given) == 0 {
		return 0, Refuse("Name the command to set: --test-cmd \"<command>\", --lint-cmd \"<command>\", --format-cmd \"<command>\", or more than one. "+
			SetCommandsHint(cell.TicketID), "nothing-to-set")
	}
	for _, item := range given {
		if pyjson.Strip(item.value) == "" {
			return 0, Refuse("--"+item.kind+"-cmd is empty. Name the command the build runs.", "command-empty")
		}
		if _, err := pyjson.ShlexSplit(item.value); err != nil {
			return 0, Refuse("--"+item.kind+"-cmd cannot be read as a command ("+err.Error()+"): check its quotes. Nothing was changed.", "command-unparsable")
		}
	}
	stage := cell.Info.Get("stage")
	built := pyjson.Equal(stage, "built")
	if !pyjson.Equal(stage, "building") && !built {
		return 0, Refuse(cell.TicketID+" is not building (stage: "+pyjson.PyStr(stage)+"), so there is no build in progress to change.", "wrong-stage")
	}
	if built {
		if judged := JudgedSinceBuilt(cell); judged != "" {
			return 0, Refuse(cell.TicketID+" is built and "+judged+" has already judged this build under the commands its report names, so "+
				"changing them now would leave that judgement standing on a command it never ran. Its commands change while it is "+
				"building, which it is again in a revision round (build.py revise), when a round's findings send it back.", "wrong-stage")
		}
		if dirty := needChangedFiles(cell); len(dirty) > 0 {
			shown := dirty
			if len(shown) > 5 {
				shown = shown[:5]
			}
			return 0, Refuse(cell.TicketID+" is built, and its checkout has uncommitted changes ("+strings.Join(shown, ", ")+"), so the suite cannot be "+
				"run on exactly the code that was built. Nothing was changed. A person "+
				SetAsideHint(cell.Work(), cell.TicketID, "after the build")+"; then run build.py set-commands "+cell.TicketID+" again.",
				"uncommitted-changes")
		}
	}
	record := laneRecord(cell)
	var (
		lanesOpen          bool
		changed            []any
		unchanged          []string
		calibration, suite *pyjson.Map
		lint               *pyjson.Map
		fixTask, outcome   string
		changedTest        bool
	)
	err := withLanesLock(cell, record != nil, func() error {
		record = laneRecord(cell)
		lanesOpen = record != nil && pyjson.Equal(record.Get("state"), "open")
		at := NowISO()
		changed, unchanged = []any{}, []string{}
		for _, item := range given {
			key, newValue := item.kind+"_cmd", pyjson.Strip(item.value)
			old := cell.State.Get(key)
			if pyjson.Equal(old, newValue) {
				unchanged = append(unchanged, item.kind)
				continue
			}
			cell.State.Set(key, newValue)
			var during string
			switch {
			case built:
				during = "built, before verification"
			case pyjson.Truthy(cell.State.Get("loop")):
				during = "revision round " + pyjson.PyStr(cell.State.Get("loop"))
			case record != nil:
				during = "lanes " + pyjson.PyStr(record.Get("state"))
			default:
				during = "first build"
			}
			verb := "changed"
			if !pyjson.Truthy(old) {
				verb = "set"
			}
			cell.Deviation(nil, item.kind+"-command-set", "The "+item.kind+" command was "+verb+" while building ("+during+"): "+
				pyjson.Dumps(old)+" -> "+pyjson.Dumps(newValue)+". Reason: "+reason)
			lastDeviation(cell).Update(pyjson.M("command", item.kind, "old", old, "new", newValue, "reason", reason, "during", during, "at", at).Update(decided))
			changed = append(changed, pyjson.M("command", item.kind, "old", old, "new", newValue))
			if item.kind == "test" {
				changedTest = true
			}
		}
		changedLint := false
		for _, raw := range changed {
			if pyjson.Equal(pyjson.Dict(raw).Get("command"), "lint") {
				changedLint = true
			}
		}
		if changedTest {
			for _, key := range TestRunKeys {
				cell.State.Pop(key)
			}
			var err error
			if calibration, err = needCalibrateTestFile(cell); err != nil {
				return err
			}
			cell.State.Set("test_file_check", calibration)
			needRememberPythonCheck(cell, calibration)
			if lanesOpen {
				suite = pyjson.M("not_run", "The lanes are open: each lane's next step runs its tests with the new command, in its own worktree.")
			} else {
				ran, err := runTests(cell)
				if err != nil {
					exc, ok := AsBuildError(err)
					if !ok {
						return err
					}
					cell.State.Set("suite", "unknown")
					suite = pyjson.M("not_run", "The new command cannot run yet ("+exc.Message+"). That is fine for a build that installs its own test tool: each "+
						"step that needs the tests runs them, and says so if they still cannot run.")
				} else {
					passed := pyjson.Truthy(Key(ran, "passed"))
					if passed {
						cell.State.Set("suite", "green")
					} else {
						cell.State.Set("suite", "red")
					}
					suite = pyjson.M("passed", Key(ran, "passed"), "exit_code", Key(ran, "exit_code"), "seconds", Key(ran, "seconds"), "command", Key(ran, "command"),
						"scope", "whole suite, on the checkout as it is now, uncommitted files included")
					if pyjson.Equal(Key(ran, "exit_code"), int64(124)) {
						suite.Set("stopped", needLimitWords(cell, ran, "carry on; the next step runs it again", "the whole suite"))
					} else if !passed {
						suite.Set("output_tail", Key(ran, "output_tail"))
					}
				}
			}
		}
		if built && changedLint && pyjson.Truthy(cell.State.Get("lint_cmd")) {
			lintCmd := cell.State.Get("lint_cmd")
			ran, err := RunCommand(cell, commandText(lintCmd), 300, "")
			if err != nil {
				exc, ok := AsBuildError(err)
				if !ok {
					return err
				}
				lint = pyjson.M("status", "unverified", "command", lintCmd, "note", exc.Message)
			} else {
				status := "fail"
				if pyjson.Truthy(Key(ran, "passed")) {
					status = "pass"
				}
				lint = pyjson.M("status", status, "command", ran.Get("command"), "exit_code", ran.Get("exit_code"), "seconds", ran.Get("seconds"))
				if !pyjson.Truthy(Key(ran, "passed")) {
					lint.Set("output_tail", Key(ran, "output_tail"))
				}
			}
		}
		if len(changed) > 0 {
			changes, ok := cell.State.SetDefault("command_changes", []any{}).([]any)
			if !ok {
				Raise(&ValueError{Msg: "AttributeError: command_changes is not a list"})
			}
			cell.State.Set("command_changes", append(changes,
				pyjson.M("at", at, "changed", changed, "reason", reason, "loop", cell.State.GetOr("loop", int64(0))).Update(decided)))
			testsPass := suite == nil || suite.Get("passed") == true
			lintFailed := lint != nil && pyjson.Equal(lint.Get("status"), "fail")
			if built {
				if testsPass && !lintFailed {
					outcome = FinishWithNewCommands(cell, changed, reason, at, suite, lint)
				} else {
					outcome = ReopenForCommands(cell, suite, lint)
				}
			}
			suiteState := cell.State.Get("suite")
			if !lanesOpen && (lintFailed || ((pyjson.Equal(suiteState, "red") || pyjson.Equal(suiteState, "unknown")) && changedTest)) {
				fixTask = AddCommandTask(cell, lintFailed)
			}
			EnsureBrief(cell, nil) // the brief names the commands
			if record != nil {
				if err := saveShared(cell); err != nil {
					return err
				}
			} else if err := cell.Save(); err != nil {
				return err
			}
			if outcome == "reopened" {
				if err := cell.SaveInfo(); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	if len(changed) > 0 {
		Telemetry(cell.Root, "gate.evaluated", "build", func() any {
			commands := make([]any, len(changed))
			for i, raw := range changed {
				commands[i] = pyjson.Dict(raw).Get("command")
			}
			return pyjson.M("gate", "build.set-commands", "outcome", "pass", "reason_code", "commands-set", "overridden_by_reason", true, "commands", commands)
		})
	}
	if outcome == "reopened" {
		Telemetry(cell.Root, "station.entered", "build", func() any {
			return pyjson.M("stage", "building", "reopened", "commands-changed", "tasks", int64(len(pyjson.List(Key(cell.State, "tasks")))))
		})
	}
	var next string
	switch {
	case fixTask != "":
		what := "the whole suite does not pass with the new command"
		if pyjson.Equal(cell.State.Get("suite"), "green") {
			what = "the linter does not pass with the new lint command"
		}
		next = "Now " + what + ", and every task of the plan is done, so " + fixTask + " was added: make it pass, then complete it with build.py green " +
			cell.TicketID + " " + fixTask + " (it may change any file; committed tests " +
			"are frozen as always, and --amend-test \"<why>\" records a test that is truly wrong). If nothing needs to change once the command can " +
			"run, complete it with build.py green " + cell.TicketID + " " + fixTask + " --already-done \"<why>\". Then build.py finish " + cell.TicketID + "."
	case outcome == "stands":
		next = "The build's finish stands. Hand the ticket to the verify station, which runs the new command: verify.py start " + cell.TicketID + "."
	case lanesOpen:
		next = "Carry on where the build is: each lane's builder from build.py next " + cell.TicketID + " --lane <L>; the next step in every lane runs " +
			"the tests with the new command."
	default:
		next = "Carry on from where the build is: build.py next " + cell.TicketID + ". Nothing done is undone, and the next whole-suite run uses the new command."
	}
	status, recorded := "UNCHANGED", "Nothing was recorded: the command is already the one given."
	if len(changed) > 0 {
		status, recorded = "COMMANDS_SET", "A deviation for the reviewers and the change record, with the old and the new command, the reason and when."
	}
	answer := pyjson.M("status", status, "ticket_id", cell.TicketID, "test_cmd", cell.State.Get("test_cmd"), "lint_cmd", cell.State.Get("lint_cmd"))
	if pyjson.Truthy(cell.State.Get("format_cmd")) {
		answer.Set("format_cmd", cell.State.Get("format_cmd"))
	}
	var shownSuite, shownCalibration any
	if len(changed) > 0 && suite != nil {
		shownSuite = suite
	}
	if calibration != nil {
		shownCalibration = calibration
	}
	answer.Update(pyjson.M("changed", changed, "unchanged", unchanged, "recorded", recorded, "new_tests_run_alone", shownCalibration, "suite", shownSuite,
		"next", next))
	if built && len(changed) > 0 {
		if outcome == "stands" {
			answer.Set("build", BuiltStands)
		} else {
			answer.Set("build", BuiltReopened)
		}
		answer.Set("stage", cell.Info.Get("stage"))
		if lint != nil {
			answer.Set("lint", lint)
		}
	}
	if fixTask != "" {
		answer.Set("task_added", fixTask)
	}
	Answer(answer, false)
	return 0, nil
}

// CmdSetCommandsWithSetup is cmd_set_commands_with_setup: set-commands with --setup-cmd records the setup command and runs
// it at once in the ticket's checkout (in each lane's at its next step while lanes are open); any other command given
// with it is set by CmdSetCommands, whose answer carries this one's under "setup".
func CmdSetCommandsWithSetup(cell *Cell, args *Args) (int, error) {
	given := args.SetupCmd
	var others []string
	for _, item := range []struct {
		name  string
		value *string
	}{{"test_cmd", args.TestCmd}, {"lint_cmd", args.LintCmd}, {"format_cmd", args.FormatCmd}} {
		if item.value != nil {
			others = append(others, item.name)
		}
	}
	if given == nil && len(others) == 0 && pyjson.Truthy(cell.State.Get("tasks")) {
		var flags []string
		for _, name := range []string{"test_cmd", "lint_cmd", "format_cmd", "setup_cmd"} {
			if args.Has(name) {
				flags = append(flags, "--"+strings.ReplaceAll(name, "_", "-")+" \"<command>\"")
			}
		}
		return 0, Refuse("Name the command to set: "+strings.Join(flags, ", ")+", or more than one. "+SetCommandsHint(cell.TicketID), "nothing-to-set")
	}
	if given == nil {
		return CmdSetCommands(cell, args)
	}
	if !pyjson.Truthy(cell.State.Get("tasks")) {
		return 0, Refuse("Building has not started for "+cell.TicketID+", so there is no build to give a command to. Pass it to the start: "+
			"build.py start "+cell.TicketID+" --setup-cmd \"<command>\"", "not-started")
	}
	reason := whitespaceWords(args.Reason)
	if reason == "" {
		return 0, Refuse("--reason is required: say truly why the build needs this command (where it comes from, or why the one recorded is wrong). "+
			"It goes to the reviewers.", "no-reason")
	}
	person := whitespaceWords(args.By)
	if args.By != nil && pyjson.Len(person) < 2 {
		return 0, Refuse("--by must name the person who gave the command.", "person-missing")
	}
	newValue := pyjson.Strip(*given)
	if newValue == "" {
		return 0, Refuse("--setup-cmd is empty. Name the command that installs what the project needs.", "command-empty")
	}
	if _, err := pyjson.ShlexSplit(newValue); err != nil {
		return 0, Refuse("--setup-cmd cannot be read as a command ("+err.Error()+"): check its quotes. Nothing was changed.", "command-unparsable")
	}
	if stage := cell.Info.Get("stage"); !pyjson.Equal(stage, "building") && !pyjson.Equal(stage, "built") {
		return 0, Refuse(cell.TicketID+" is not building (stage: "+pyjson.PyStr(stage)+"), so there is no build in progress to change.", "wrong-stage")
	}
	var answer *pyjson.Map
	if len(others) > 0 {
		var out bytes.Buffer
		saved := Stdout
		Stdout = &out
		_, err := func() (int, error) {
			defer func() { Stdout = saved }()
			return CmdSetCommands(cell, args)
		}()
		if err != nil {
			return 0, err
		}
		value, err := pyjson.Loads(out.Bytes())
		if err != nil {
			Raise(err)
		}
		answer = pyjson.Dict(value)
		if state := pyjson.Dict(LoadJSON(cell.StatePath, pyjson.NewMap())); state.Len() > 0 { // as cmd_set_commands left it
			cell.State = state
		}
	}
	var lanesOpen, changed bool
	err := withLanesLock(cell, laneRecord(cell) != nil, func() error {
		record := laneRecord(cell)
		lanesOpen = record != nil && pyjson.Equal(record.Get("state"), "open")
		old := cell.State.Get("setup_cmd")
		changed = !pyjson.Equal(old, newValue)
		if !changed {
			return nil
		}
		at := NowISO()
		cell.State.Set("setup_cmd", newValue)
		decided := decidedBy(person, args)
		verb := "changed"
		if !pyjson.Truthy(old) {
			verb = "set"
		}
		cell.Deviation(nil, "setup-command-set", "The setup command was "+verb+" while building: "+
			pyjson.Dumps(old)+" -> "+pyjson.Dumps(newValue)+". Reason: "+reason)
		lastDeviation(cell).Update(pyjson.M("command", "setup", "old", old, "new", newValue, "reason", reason, "at", at).Update(decided))
		changes, ok := cell.State.SetDefault("command_changes", []any{}).([]any)
		if !ok {
			Raise(&ValueError{Msg: "AttributeError: command_changes is not a list"})
		}
		cell.State.Set("command_changes", append(changes, pyjson.M("at", at, "changed", []any{pyjson.M("command", "setup", "old", old, "new", newValue)},
			"reason", reason, "loop", cell.State.GetOr("loop", int64(0))).Update(decided)))
		return saveShared(cell)
	})
	if err != nil {
		return 0, err
	}
	setup := pyjson.M("command", newValue, "changed", changed)
	failed := ""
	if lanesOpen {
		setup.Set("ran", false)
		setup.Set("note", "The lanes are open: each lane's checkout is set up with it at the lane's next step.")
	} else {
		ran, err := ensureSetup(cell, true, true, false)
		if err != nil {
			exc, ok := AsBuildError(err)
			if !ok {
				return 0, err
			}
			failed = exc.Message
			setup.Update(pyjson.M("ran", true, "passed", false, "output", pyjson.Slice(failed, max(pyjson.Len(failed)-1500, 0), pyjson.End)))
		} else {
			var seconds any
			if ran != nil {
				seconds = ran.Get("seconds")
			}
			setup.Update(pyjson.M("ran", true, "passed", true, "seconds", seconds))
		}
	}
	if failed != "" {
		already := " (it was already)"
		if changed {
			already = ""
		}
		setup.Set("next", "The setup command is recorded"+already+", but it did not finish. Run it again with the same "+
			"call once what stopped it is put right (a network error, say), or change it: "+needSetupHint(cell.TicketID)+". The build "+
			"carries on from where it is, and every step that runs the tests sets the checkout up first.")
	}
	if answer.Len() == 0 {
		status, recorded := "UNCHANGED", "Nothing was recorded: the command is already the one given. It was run again."
		if changed {
			status, recorded = "COMMANDS_SET", "A deviation for the reviewers and the change record, with the old and the new command, the reason and when."
		}
		answer = pyjson.M("status", status, "ticket_id", cell.TicketID, "recorded", recorded,
			"next", "Carry on from where the build is: build.py next "+cell.TicketID+".")
	}
	answer.Set("setup_cmd", newValue)
	answer.Set("setup", setup)
	if failed != "" {
		answer.Set("status", "SETUP_FAILED")
		Answer(answer, false)
		return 1, nil
	}
	Answer(answer, false)
	return 0, nil
}

// JudgedSinceBuilt is judged_since_built(cell): which later station has already judged this build (its report's head),
// or "" (None).
func JudgedSinceBuilt(cell *Cell) string {
	head := OrEmpty(LoadJSON(pyjson.Join(cell.Root, "build-report.json"), pyjson.NewMap())).Get("head")
	for _, name := range []string{"summary.json", "results.json"} {
		record := LoadJSON(pyjson.Join(cell.Root, "evidence", name), pyjson.NewMap())
		if !pyjson.Truthy(record) {
			continue
		}
		if m := pyjson.Dict(record); m != nil && pyjson.Truthy(head) && pyjson.Equal(m.Get("head"), head) {
			return "verification"
		}
	}
	return ""
}

// writeReport writes build-report.json as Python's path.write_text(json.dumps(report, indent=2, ensure_ascii=False) + "\n").
func writeReport(path string, report *pyjson.Map) {
	if err := WriteText(path, pyjson.Pretty(report)+"\n"); err != nil {
		Raise(err)
	}
}

// FinishWithNewCommands is finish_with_new_commands(cell, changed, reason, at, suite, lint): a built cell whose new
// commands pass on exactly the code that was built; build-report.json is brought up to date. Returns "stands".
func FinishWithNewCommands(cell *Cell, changed []any, reason, at string, suite, lint *pyjson.Map) string {
	path := pyjson.Join(cell.Root, "build-report.json")
	report := OrEmpty(LoadJSON(path, pyjson.NewMap()))
	if suite != nil && pyjson.Truthy(suite.Get("passed")) {
		report.Set("tests", pyjson.M("command", suite.Get("command"), "exit_code", suite.Get("exit_code"), "passed", true, "seconds", suite.Get("seconds"),
			"scope", "whole suite", "ran_on", pyjson.Strip(Git(cell.Work(), "rev-parse", "HEAD").Stdout),
			"note", "Run when the command was changed after the tasks were done, on exactly the code that was built."))
	}
	if lint != nil {
		kept := pyjson.NewMap()
		for _, k := range lint.Keys() {
			if k != "output_tail" {
				kept.Set(k, lint.Get(k))
			}
		}
		report.Set("lint", kept)
	}
	report.Set("deviations", cell.State.GetOr("deviations", []any{}))
	commandChanges := cell.State.Get("command_changes")
	if !pyjson.Truthy(commandChanges) {
		commandChanges = []any{}
	}
	report.Set("command_changes", commandChanges)
	after, ok := report.SetDefault("commands_changed_after_finish", []any{}).([]any)
	if !ok {
		Raise(&ValueError{Msg: "AttributeError: commands_changed_after_finish is not a list"})
	}
	report.Set("commands_changed_after_finish", append(after, pyjson.M("at", at, "changed", changed, "reason", reason, "outcome", "the finish stands")))
	writeReport(path, report)
	return "stands"
}

// ReopenForCommands is reopen_for_commands(cell, suite, lint): a built cell whose new commands do not pass goes back to
// building, its report marked reopened. Returns "reopened".
func ReopenForCommands(cell *Cell, suite, lint *pyjson.Map) string {
	path := pyjson.Join(cell.Root, "build-report.json")
	report := OrEmpty(LoadJSON(path, pyjson.NewMap()))
	if report.Len() > 0 {
		report.Set("status", "REOPENED")
		report.Set("reopened", pyjson.M("at", NowISO(), "why", "The test or lint command was changed after the tasks were done, and the new one does not pass "+
			"on the code that was built.", "tests_passed", suite.Get("passed"), "lint", lint.Get("status")))
		writeReport(path, report)
	}
	cell.Info.Set("stage", "building")
	return "reopened"
}

// AddCommandTask is add_command_task(cell, lint_failed): when every task is done and the new command does not pass, an
// [impl] task (C-Tnn) so the builder can make it pass and commit that work. "" (None) while a task is still to do.
func AddCommandTask(cell *Cell, lintFailed bool) string {
	if cell.NextTask() != nil {
		return "" // a task is still to do: its own gates run the new command
	}
	count := 0
	for _, task := range cell.Tasks() {
		if pyjson.Equal(task.Get("added_by"), "set-commands") {
			count++
		}
	}
	taskID := fmt.Sprintf("C-T%02d", count+1)
	text := CommandTaskText
	if pyjson.Equal(cell.State.Get("suite"), "green") {
		text = LintTaskText
	}
	appendTask(cell, pyjson.M("id", taskID, "kind", "impl", "text", text, "ids", []any{}, "files", []any{}, "status", "pending",
		"added_by", "set-commands", "loop", cell.State.GetOr("loop", int64(0))))
	addPlanLine(cell, "- [ ] "+taskID+" [impl] "+text)
	return taskID
}
