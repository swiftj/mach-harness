package build

// build.py from own_changes to cmd_finish: what this ticket changed, where the build's time went, and the finish.

import (
	"sort"
	"strings"

	"mach/station/internal/claim"
	"mach/station/internal/lifecycle"
	"mach/station/internal/pyjson"
)

// OwnChanges is own_changes(cell): what this ticket's build changed, without what came in from main: {"base", "paths" (nil
// for "everything since base"), "note"}.
func OwnChanges(cell *Cell) *pyjson.Map {
	baselineValue := Key(cell.State, "baseline")
	baseline := pyjson.PyStr(baselineValue)
	if pyjson.Strip(Git(cell.Work(), "rev-list", "--first-parent", "--merges", baseline+"..HEAD").Stdout) == "" {
		return pyjson.M("base", baselineValue, "paths", nil, "note", nil)
	}
	mainHead := pyjson.Strip(Git(cell.Project, "rev-parse", "HEAD").Stdout)
	base := ""
	if mainHead != "" {
		base = pyjson.Strip(Git(cell.Work(), "merge-base", "HEAD", mainHead).Stdout)
	}
	if base == "" {
		base = baseline
	}
	// The branch may hold a newer main than the project's own folder: the newest main commit it was brought up to date with is
	// the base then.
	var merges []*pyjson.Map
	for _, raw := range pyList(cell.State.Get("main_merges")) {
		if item := pyjson.Dict(raw); item != nil {
			merges = append(merges, item)
		}
	}
	for i := len(merges) - 1; i >= 0; i-- {
		newer := bStrOr(merges[i].Get("main_commit"))
		if newer != "" && newer != base && isAncestor(cell, newer) && IsAncestor(cell, base, newer) {
			base = newer
			break
		}
	}
	touched := map[string]bool{}
	for _, sha := range pyjson.Split(Git(cell.Work(), "rev-list", "--first-parent", "--no-merges", baseline+"..HEAD").Stdout) {
		for _, name := range bLines(Git(cell.Work(), "diff-tree", "--no-commit-id", "--name-only", "-r", sha).Stdout) {
			touched[name] = true
		}
	}
	paths := []string{}
	if len(touched) > 0 {
		names := make([]string, 0, len(touched))
		for name := range touched {
			names = append(names, name)
		}
		sort.Strings(names)
		paths = bLines(Git(cell.Work(), append([]string{"diff", "--name-only", base + "..HEAD", "--"}, names...)...).Stdout)
	}
	return pyjson.M("base", base, "paths", bAnyList(paths),
		"note", "Main was merged into the branch during the build, so this ticket's changes are its own commits' files compared with "+bFirst(base, 10)+".")
}

// DiffArgs is diff_args(changes): git diff arguments for this ticket's own changes.
func DiffArgs(changes *pyjson.Map) []string {
	base := pyjson.PyStr(Key(changes, "base"))
	paths := changes.Get("paths")
	if paths == nil {
		return []string{base + "..HEAD"}
	}
	if list := bStrList(paths); len(list) > 0 {
		return append([]string{base + "..HEAD", "--"}, list...)
	}
	return []string{base + ".." + base}
}

// UIFindings is ui_findings(cell, changes): added lines in interface files that hard-code styling.
func UIFindings(cell *Cell, changes *pyjson.Map) []string {
	diff := Git(cell.Work(), append([]string{"diff", "--unified=0"}, DiffArgs(changes)...)...).Stdout
	findings := []string{}
	current := ""
	for _, line := range pyjson.Splitlines(diff) {
		if strings.HasPrefix(line, "+++ b/") {
			current = line[6:]
		} else if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") && UIFileRe.MatchString(current) {
			shown := bFirst(pyjson.Strip(pyjson.Slice(line, 1, pyjson.End)), 100)
			if InlineStyleRe.MatchString(line) {
				findings = append(findings, current+": inline style: "+shown)
			} else if HexColorSearch(line) {
				findings = append(findings, current+": hard-coded color: "+shown)
			}
		}
	}
	return bHead(findings, 50)
}

// SecondsBetween is seconds_between(earlier, later): the seconds from one recorded moment to another, at least 0, rounded
// to a tenth; ok false (None) when either cannot be read as a moment. A naive moment is taken as UTC (Python would raise a
// TypeError for one naive and one aware moment; every moment the stations write is aware).
func SecondsBetween(earlier, later any) (float64, bool) {
	a, ok := claim.FromISOFormat(strings.ReplaceAll(pyjson.PyStr(earlier), "Z", "+00:00"))
	if !ok {
		return 0, false
	}
	b, ok := claim.FromISOFormat(strings.ReplaceAll(pyjson.PyStr(later), "Z", "+00:00"))
	if !ok {
		return 0, false
	}
	seconds := float64(b.Sub(a).Microseconds()) / 1e6
	return pyjson.Round(max(seconds, 0.0), 1), true
}

// secondsOrNone is seconds_between(...) as a JSON value.
func secondsOrNone(earlier, later any) any {
	if seconds, ok := SecondsBetween(earlier, later); ok {
		return seconds
	}
	return nil
}

// Timing is timing(cell, final): where the build's time went, from what each step recorded.
func Timing(cell *Cell, final *pyjson.Map) *pyjson.Map {
	steps := []*pyjson.Map{}
	previous := cell.State.Get("started_at")
	joined := needJoinedLanes(cell)
	chains := map[string]any{} // with lanes: the last recorded moment of each lane's own chain
	for _, task := range cell.Tasks() {
		run := pyjson.Dict(task.Get("test_run"))
		if run == nil {
			run = pyjson.NewMap()
		}
		at := task.Get("at")
		if joined == nil {
			var since any
			if pyjson.Truthy(previous) && pyjson.Truthy(at) {
				since = secondsOrNone(previous, at)
			}
			steps = append(steps, pyjson.M("task", task.Get("id"), "kind", task.Get("kind"), "loop", task.Get("loop"), "tests", run.Get("scope"),
				"test_seconds", run.Get("seconds"), "seconds_since_previous_step", since))
			previous = bFirstTruthy(at, previous)
			continue
		}
		// With lanes, "since the previous step" is measured within each chain. Never across lanes.
		var chain any
		if pyjson.Truthy(task.Get("lane")) && !pyjson.Truthy(task.Get("set_aside")) && !pyjson.Truthy(task.Get("handed_back")) {
			chain = task.Get("lane")
		}
		var before any
		if chain != nil {
			before = chains[pyjson.PyStr(chain)]
			if !pyjson.Truthy(before) {
				before = needLaneRecordOf(joined, pyjson.PyStr(chain)).Get("handed_at")
			}
		} else {
			before = previous
			joinAt := OrEmpty(joined.Get("join")).Get("finished_at")
			if pyjson.Truthy(joinAt) && pyjson.Truthy(at) && pyjson.PyStr(at) >= pyjson.PyStr(joinAt) &&
				(!pyjson.Truthy(before) || pyjson.PyStr(before) < pyjson.PyStr(joinAt)) {
				before = joinAt
			}
		}
		var since any
		if pyjson.Truthy(before) && pyjson.Truthy(at) {
			since = secondsOrNone(before, at)
		}
		step := pyjson.M("task", task.Get("id"), "kind", task.Get("kind"), "loop", task.Get("loop"), "tests", run.Get("scope"),
			"test_seconds", run.Get("seconds"), "seconds_since_previous_step", since)
		if chain != nil {
			step.Set("lane", chain)
			chains[pyjson.PyStr(chain)] = bFirstTruthy(at, before)
		} else {
			previous = bFirstTruthy(at, previous)
		}
		steps = append(steps, step)
	}
	baseline := pyjson.Dict(cell.State.Get("baseline_run"))
	if baseline == nil {
		baseline = pyjson.NewMap()
	}
	var measured []any
	for _, step := range steps {
		if v := step.Get("test_seconds"); bIsNumber(v) {
			measured = append(measured, v)
		}
	}
	reused := pyjson.Truthy(final.Get("reused_from"))
	var finalSeconds any
	if !reused {
		finalSeconds = final.Get("seconds")
	}
	var extra []any
	for _, v := range []any{baseline.Get("seconds"), finalSeconds} {
		if bIsNumber(v) {
			extra = append(extra, v)
		}
	}
	whole, newOnly := 0, 0
	for _, step := range steps {
		if pyjson.Equal(step.Get("tests"), "whole suite") {
			whole++
		}
		if pyjson.Equal(step.Get("tests"), "new tests only") {
			newOnly++
		}
	}
	alone := cell.State.Get("test_file_check")
	if !pyjson.Truthy(alone) {
		alone = pyjson.M("trusted", false)
	}
	measuredTime := pyjson.M(
		"started_at", cell.State.Get("started_at"), "finished_at", NowISO(), "elapsed_seconds", secondsOrNone(cell.State.Get("started_at"), NowISO()),
		"test_seconds_total", bRound1(bAdd(bSum(measured), bSum(extra))), "test_runs", len(measured)+len(extra),
		"whole_suite_runs", whole+len(extra),
		"new_tests_only_runs", newOnly,
		"baseline_test_seconds", baseline.Get("seconds"), "final_test_seconds", finalSeconds,
		"final_run_reused_from", final.Get("reused_from"),
		"new_tests_run_alone", alone,
		"note", "Elapsed time is the clock from start to finish and includes any time the build sat idle or was resumed later.",
		"steps", bMapList(steps))
	if joined != nil {
		joinedRun := OrEmpty(OrEmpty(joined.Get("join")).Get("suite")).Get("seconds")
		if bIsNumber(joinedRun) { // the joined suite run; a finish that reused it did not count it again
			measuredTime.Set("test_seconds_total", bRound1(bAdd(measuredTime.Get("test_seconds_total"), joinedRun)))
			measuredTime.Set("test_runs", bAdd(measuredTime.Get("test_runs"), int64(1)))
			measuredTime.Set("whole_suite_runs", bAdd(measuredTime.Get("whole_suite_runs"), int64(1)))
		}
		measuredTime.Set("lanes", needLanesTiming(joined))
	}
	// 0.36.0: every whole-suite run and every focused run as it was counted when it ran (lanes' runs added at the join).
	wholeSuite := pyjson.Dict(cell.State.Get("whole_suite"))
	if wholeSuite == nil {
		wholeSuite = pyjson.NewMap()
	}
	focused := pyjson.Dict(cell.State.Get("test_time"))
	if focused == nil {
		focused = pyjson.NewMap()
	}
	if runs := wholeSuite.Get("runs"); bIsInt(runs) {
		measuredTime.Set("whole_suite_runs", runs)
	}
	var wholeSeconds any
	if v := wholeSuite.Get("seconds_total"); bIsNumber(v) {
		wholeSeconds = v
	}
	measuredTime.Set("whole_suite_seconds", wholeSeconds)
	measuredTime.Set("focused_runs", bInt(bFirstTruthy(focused.Get("focused_runs"), int64(0))))
	measuredTime.Set("focused_seconds", pyjson.Round(bFloat(bFirstTruthy(focused.Get("focused_seconds"), int64(0))), 1))
	measuredTime.Set("struggling", bAnyList(needStrugglingTasks(cell)))
	measuredTime.Set("suite_mode", needSuiteMode(cell))
	return measuredTime
}

// ReusableSuiteRun is reusable_suite_run(cell): the last step's whole-suite run when it ran on exactly the code committed
// now; else the join's own run (joined_suite_run); nil (None) for neither.
func ReusableSuiteRun(cell *Cell) (*pyjson.Map, error) {
	tasks := cell.Tasks()
	var last *pyjson.Map
	for i := len(tasks) - 1; i >= 0; i-- {
		if pyjson.Equal(tasks[i].Get("status"), "done") && pyjson.Truthy(tasks[i].Get("commit")) {
			last = tasks[i]
			break
		}
	}
	var run *pyjson.Map
	if last != nil {
		run = pyjson.Dict(last.Get("test_run"))
	}
	if run == nil || !pyjson.Equal(run.Get("scope"), "whole suite") || !pyjson.Equal(run.Get("exit_code"), int64(0)) ||
		!pyjson.Equal(run.Get("command"), cell.State.Get("test_cmd")) {
		return needJoinedSuiteRun(cell)
	}
	head := pyjson.Strip(Git(cell.Work(), "rev-parse", "HEAD").Stdout)
	if !pyjson.Equal(cell.State.Get("suite"), "green") || tasks[len(tasks)-1] != last || !pyjson.Equal(head, Key(last, "commit")) {
		return needJoinedSuiteRun(cell)
	}
	if last.Has("ran_on") && !pyjson.Equal(last.Get("ran_on"), head) {
		return needJoinedSuiteRun(cell)
	}
	return pyjson.M("command", Key(run, "command"), "exit_code", 0, "passed", true, "seconds", 0.0, "output_tail", "", "output", "",
		"scope", "whole suite", "reused_from", Key(last, "id"), "reused_run_seconds", run.Get("seconds"),
		"note", "Not run again: the whole suite passed on exactly this code when "+pyjson.PyStr(Key(last, "id"))+" was completed."), nil
}

// without is {k: v for k, v in d.items() if k not in keys}.
func without(d *pyjson.Map, keys ...string) *pyjson.Map {
	out := pyjson.NewMap()
	for _, k := range d.Keys() {
		skip := false
		for _, drop := range keys {
			if k == drop {
				skip = true
				break
			}
		}
		if !skip {
			out.Set(k, d.Get(k))
		}
	}
	return out
}

// CmdFinish is cmd_finish: every check at the end of a build, then the build report.
func CmdFinish(cell *Cell, args *Args) (int, error) {
	if err := cell.RequireStarted(); err != nil {
		return 0, err
	}
	if pyjson.Equal(cell.Info.Get("stage"), "built") {
		return 0, Refuse("This ticket is already built.", "wrong-stage")
	}
	if record := LaneRecord(cell); record != nil && pyjson.Equal(record.Get("state"), "open") {
		return 0, Refuse(needLanesOpenRefusal(cell, record), "lanes-open")
	}
	var problems []string
	var pending []string
	for _, task := range cell.Tasks() {
		if !pyjson.Equal(Key(task, "status"), "done") {
			pending = append(pending, pyjson.PyStr(Key(task, "id")))
		}
	}
	if len(pending) > 0 {
		problems = append(problems, "Tasks not done: "+strings.Join(pending, ", ")+".")
	}
	dirty := needChangedFiles(cell)
	if len(dirty) > 0 {
		problems = append(problems, "Uncommitted changes in the ticket's checkout: "+strings.Join(bHead(dirty, 8), ", ")+". Every change belongs to a task, and every task is committed. If "+
			"a task needs them, its step was not run: run it. If the plan left them out, report a plan defect (in a revision round, "+
			"build.py add-task gives them a task). Otherwise a person "+SetAsideHint(cell.Work(), cell.TicketID, "after the tasks")+".")
	}
	var tests *pyjson.Map
	var err error
	if len(dirty) == 0 && len(pending) == 0 {
		if tests, err = ReusableSuiteRun(cell); err != nil {
			return 0, err
		}
	}
	if tests == nil {
		earlier := needFocusedOnlySince(cell)
		if tests, err = needRunSuiteToPass(cell, "finish", nil, nil); err != nil {
			return 0, err
		}
		tests.Set("scope", needScopeWhole)
		if !pyjson.Truthy(Key(tests, "passed")) && !pyjson.Equal(Key(tests, "exit_code"), 124) && len(earlier) > 0 {
			tests.Set("since_words", " Since the last whole run, "+strings.Join(earlier, ", ")+" ran only the ticket's tests, so a change there may be what "+
				"broke a test outside them: look there first.")
		}
	}
	stopped := pyjson.Equal(Key(tests, "exit_code"), 124)
	if stopped {
		problems = append(problems, needLimitWords(cell, tests, "run build.py finish "+cell.TicketID+" again", "the whole suite"))
	} else if !pyjson.Truthy(Key(tests, "passed")) {
		twice := ""
		if v := tests.Get("ran_twice"); pyjson.Truthy(v) {
			twice = " " + pyjson.PyStr(v)
		}
		problems = append(problems, "The test suite does not pass:"+twice+bStrOr(tests.Get("since_words"))+"\n"+pyjson.PyStr(Key(tests, "output_tail")))
	}
	var style []string // lint and format check problems: with every other check passing, the finish opens a fix task for them
	lint := pyjson.M("command", cell.State.Get("lint_cmd"), "status", "none configured")
	if lintCmd := cell.State.Get("lint_cmd"); pyjson.Truthy(lintCmd) {
		ran, err := func() (*pyjson.Map, error) {
			ran, err := RunCommand(cell, pyjson.PyStr(lintCmd), needLintTimeout, "")
			if err != nil {
				return nil, err
			}
			if pyjson.Truthy(Key(ran, "passed")) {
				ran.Set("status", "pass")
			} else {
				ran.Set("status", "fail")
			}
			if !pyjson.Truthy(Key(ran, "passed")) && needLintStartState(cell) == "fail" {
				ran.Update(pyjson.M("status", "failing-at-start", "note", needLintFailingAtStart))
			} else if !pyjson.Truthy(Key(ran, "passed")) {
				style = append(style, "The linter reports problems:\n"+pyjson.PyStr(Key(ran, "output_tail")))
			}
			return ran, nil
		}()
		if err != nil {
			refusal, ok := AsBuildError(err)
			if !ok {
				return 0, err
			}
			ran = pyjson.M("command", lintCmd, "status", "unverified", "note", refusal.Message)
		}
		lint = ran
	}
	formatting, err := needFormatCheck(cell)
	if err != nil {
		return 0, err
	}
	if pyjson.Equal(Key(formatting, "status"), "fail") {
		style = append(style, needFormatProblem(formatting))
	}
	spec := OrEmpty(LoadJSON(pyjson.Join(cell.Root, "spec.json"), pyjson.NewMap()))
	var wanted []string
	for _, key := range []string{"invariants", "functional_requirements", "scenarios"} {
		for _, raw := range pyList(spec.Get(key)) {
			if e := bDict(raw); pyjson.Truthy(e.Get("id")) {
				wanted = append(wanted, pyjson.PyStr(Key(e, "id")))
			}
		}
	}
	untraced, respelled, err := UnnamedIDs(cell, wanted, bStrList(cell.State.GetOr("test_files", []any{})))
	if err != nil {
		return 0, err
	}
	if len(untraced) > 0 && !pyjson.Truthy(cell.State.Get("hardening")) {
		also := ""
		if len(respelled) > 0 {
			also = " (found in another spelling: " + strings.Join(respelled, ", ") + ")"
		}
		problems = append(problems, "No test names these spec IDs: "+strings.Join(untraced, ", ")+also+". "+IDSpelling)
	}
	if len(style) > 0 && len(problems) == 0 {
		opened, err := needOpenStyleFixTask(cell, pyjson.Equal(lint.Get("status"), "fail"), pyjson.Equal(Key(formatting, "status"), "fail"))
		if err != nil {
			return 0, err
		}
		style = append(style, opened)
	}
	problems = append(problems, style...)
	if len(problems) > 0 {
		if err := cell.Save(); err != nil {
			return 0, err
		}
		count, waiting := len(problems), len(pending)
		Telemetry(cell.Root, "gate.evaluated", "build", func() any {
			code := "not-finished"
			if stopped {
				code = needLimitCode
			}
			return pyjson.M("gate", "build.finish", "outcome", "refuse", "reason_code", code, "overridden_by_reason", false, "problems", count, "tasks_pending", waiting)
		})
		tail := ""
		if stopped {
			tail = "\nreason: " + needLimitCode
		}
		Print("NOT FINISHED:\n- " + strings.Join(problems, "\n- ") + tail)
		return 1, nil
	}
	// The verify station reuses this run when nothing changed after it: it needs the commit the suite ran on, and keeps the output
	// beside the report (build-suite.log) so the reuse can show it.
	tests.Set("ran_on", pyjson.Strip(Git(cell.Work(), "rev-parse", "HEAD").Stdout))
	if output := tests.Get("output"); pyjson.Truthy(output) {
		text := "$ " + pyjson.PyStr(Key(tests, "command")) + "\n(in " + cell.Work() + ", at " + NowISO() + ")\n\n" + pyjson.RStrip(pyjson.PyStr(output)) + "\n\n" +
			"exit code: " + pyjson.PyStr(Key(tests, "exit_code")) + "\nseconds: " + pyjson.PyStr(Key(tests, "seconds")) + "\n"
		if err := WriteText(pyjson.Join(cell.Root, SuiteLog), text); err != nil {
			return 0, err
		}
		tests.Set("log", SuiteLog)
	}
	baseline := Key(cell.State, "baseline")
	changes := OwnChanges(cell)
	stat := pyjson.Strip(Git(cell.Work(), append([]string{"diff", "--shortstat"}, DiffArgs(changes)...)...).Stdout)
	files := bLines(Git(cell.Work(), append([]string{"diff", "--name-only"}, DiffArgs(changes)...)...).Stdout)
	styling := UIFindings(cell, changes)
	report, err := finishReport(cell, tests, lint, baseline, changes, stat, files, styling)
	if err != nil {
		return 0, err
	}
	if isString(cell.State.Get("test_file_cmd")) { // the checked way to run only some test files
		report.Set("test_file_command", cell.State.Get("test_file_cmd"))
	}
	if pyjson.Truthy(formatting.Get("command")) { // only with a recorded format command
		report.Set("format", without(formatting, "output_tail"))
	}
	if pyjson.Dict(cell.State.Get("lint_at_start")) != nil {
		report.Set("lint_at_start", cell.State.Get("lint_at_start"))
	}
	points, err := needKeepEntryPoints(cell, Str(args.EntryPoints))
	if err != nil {
		return 0, err
	}
	if points != "" {
		report.Set("entry_points", points)
	}
	if v := cell.State.Get("command_changes"); pyjson.Truthy(v) { // only when the commands changed while building
		report.Set("command_changes", v)
	}
	installs := needInstallsReport(cell)
	if len(installs) > 0 { // only when build.py install ran
		report.Set("installs", bMapList(installs))
	}
	flaky := needFlakyReport(cell)
	if len(flaky) > 0 { // only when a run failed and then passed
		report.Set("suspected_flaky", bMapList(flaky))
	}
	if LaneRecord(cell) != nil {
		if err := needReportLanes(cell, report); err != nil {
			return 0, err
		}
	}
	if err := WriteText(pyjson.Join(cell.Root, "build-report.json"), pyjson.Pretty(report)+"\n"); err != nil {
		return 0, err
	}
	cell.Info.Set("stage", "built")
	if err := cell.Save(); err != nil {
		return 0, err
	}
	if err := cell.SaveInfo(); err != nil {
		return 0, err
	}
	Telemetry(cell.Root, "gate.evaluated", "build", func() any {
		return pyjson.M("gate", "build.finish", "outcome", "pass", "reason_code", nil, "overridden_by_reason", false)
	})
	Telemetry(cell.Root, "station.exited", "build", func() any {
		return pyjson.M("outcome", "built", "stage", "built", "tasks", len(pyList(Key(report, "tasks"))), "head", lifecycle.Short(Key(report, "head")),
			"deviations", len(pyList(Key(report, "deviations"))), "tests_seen_failing_first", Key(report, "tests_seen_failing_first"))
	})
	answer := pyjson.M("status", "BUILT", "report", pyjson.Join(cell.Root, "build-report.json"), "diff", stat, "tasks", len(pyList(Key(report, "tasks"))),
		"tests_seen_failing_first", Key(report, "tests_seen_failing_first"), "deviations", len(pyList(Key(report, "deviations"))),
		"styling_findings", len(styling), "lint", Key(lint, "status"), "human_review_required", Key(report, "human_review_required"))
	if pyjson.Truthy(formatting.Get("command")) {
		answer.Set("format", Key(formatting, "status"))
	}
	if len(installs) > 0 {
		installed := []any{}
		for _, item := range installs {
			for _, raw := range pyList(Key(item, "packages")) {
				p := bDict(raw)
				installed = append(installed, pyjson.PyStr(Key(p, "name"))+"@"+pyjson.PyStr(Key(p, "version")))
			}
		}
		answer.Set("installed", installed)
	}
	if len(flaky) > 0 {
		var names []string
		for _, entry := range flaky {
			for _, raw := range pyList(Key(entry, "tests")) {
				names = append(names, pyjson.PyStr(Key(bDict(raw), "name")))
			}
		}
		answer.Set("suspected_flaky", bAnyList(SortedSet(names)))
	}
	answer.Set("next", "Hand the ticket to the verify station. The builder does not verify or review its own work.")
	Answer(answer, true)
	return 0, nil
}

func isString(v any) bool {
	_, ok := v.(string)
	return ok
}

// finishReport is the build report's dict as cmd_finish builds it, in its key order.
func finishReport(cell *Cell, tests, lint *pyjson.Map, baseline any, changes *pyjson.Map, stat string, files, styling []string) (*pyjson.Map, error) {
	tasks := cell.Tasks()
	taskRows := []any{}
	failingFirst, seenFailing := 0, 0
	alreadyPassing := pyjson.NewMap()
	checked, passingFirst, writtenEarly := []any{}, []any{}, []any{}
	for _, t := range tasks {
		row := pyjson.NewMap()
		for _, k := range []string{"id", "kind", "status", "commit", "note", "first_run", "loop"} {
			row.Set(k, t.Get(k))
		}
		taskRows = append(taskRows, row)
		if pyjson.Equal(t.Get("first_run"), "fail") {
			failingFirst++
		}
		firstRun := OrEmpty(t.Get("tests_first_run"))
		seenFailing += len(pyList(firstRun.Get("failed")))
		if pyjson.Truthy(firstRun.Get("passed")) {
			alreadyPassing.Set(pyjson.PyStr(Key(t, "id")), Key(bDict(Key(t, "tests_first_run")), "passed"))
		}
		if pyjson.Truthy(t.Get("tests_first_run")) {
			checked = append(checked, Key(t, "id"))
		}
		if pyjson.Equal(t.Get("first_run"), "pass") {
			passingFirst = append(passingFirst, Key(t, "id"))
		}
		if pyjson.Equal(t.Get("first_run"), "not-run") {
			writtenEarly = append(writtenEarly, Key(t, "id"))
		}
	}
	var already []string
	notASecret := []any{}
	for _, raw := range pyList(cell.State.Get("deviations")) {
		d := bDict(raw)
		if pyjson.Equal(d.Get("type"), "impl-already-done") && pyjson.Truthy(d.Get("task")) && !bContains(already, pyjson.PyStr(d.Get("task"))) {
			already = append(already, pyjson.PyStr(d.Get("task")))
		}
	}
	sort.Strings(already)
	note := "Each merge brought the latest commit in the project's own folder into the branch at the start of the build or of a revision. " +
		"A merge is not a task: what it brought came from main, so it is not in files_changed or diff and was not " +
		"scanned for secrets as this ticket's added lines."
	if pyjson.Truthy(changes.Get("note")) {
		note += " " + pyjson.PyStr(changes.Get("note"))
	}
	merges := cell.State.Get("main_merges")
	if !pyjson.Truthy(merges) {
		merges = []any{}
	}
	report := pyjson.M(
		"ticket_id", cell.TicketID, "slice_id", cell.Info.Get("slice_id"), "status", "BUILT", "finished_at", NowISO(),
		"branch", cell.Info.Get("branch"), "baseline", baseline, "head", pyjson.Strip(Git(cell.Work(), "rev-parse", "HEAD").Stdout),
		"review_loop", cell.State.GetOr("loop", int64(0)), "risk", cell.Info.Get("risk"),
		"human_review_required", pyjson.Truthy(cell.Info.Get("human_review_required")) || pyjson.Equal(cell.Info.Get("risk"), "High"),
		"tests", without(tests, "output_tail", "output"), "lint", without(lint, "output_tail", "output"),
		"tasks", taskRows,
		"tests_seen_failing_first", failingFirst,
		"new_tests_first_run", pyjson.M("seen_failing", seenFailing, "already_passing", alreadyPassing, "tasks_checked_test_by_test", checked),
		"tests_passing_on_first_run", passingFirst,
		"tests_written_early", writtenEarly,
		"impls_already_done", bAnyList(already),
		"deviations", cell.State.GetOr("deviations", []any{}), "files_changed", bAnyList(files), "diff", stat, "compared_with", Key(changes, "base"),
		"main_merges", pyjson.M("enabled", UpdateFromMainEnabled(cell), "merges", merges, "note", note),
		"test_files", cell.State.GetOr("test_files", []any{}), "styling_findings", bAnyList(styling))
	report.Set("timing", Timing(cell, tests))
	adrs, err := needAdrsReport(cell)
	if err != nil {
		return nil, err
	}
	report.Set("adrs", adrs)
	for _, raw := range pyList(cell.State.Get("deviations")) {
		d := bDict(raw)
		if pyjson.Equal(d.Get("type"), "not-a-secret") {
			candidates := d.Get("candidates")
			if !pyjson.Truthy(candidates) {
				candidates = []any{}
			}
			notASecret = append(notASecret, pyjson.M("task", d.Get("task"), "reason", d.Get("detail"), "candidates", candidates))
		}
	}
	report.Set("secret_scan", pyjson.M("enabled", ScanEnabled(cell.Config), "not_a_secret", notASecret))
	return report, nil
}
