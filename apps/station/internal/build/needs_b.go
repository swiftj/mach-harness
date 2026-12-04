package build

// What PART B (build.py from "commands" to "lint and format checks") needs from the other parts. Each need is a variable
// of the Python function's type, same parameter order, a *pyjson.Map wherever Python passes or returns a dict, "" for a
// string that is None. Until the part that owns the Python fills it, each one refuses (or raises) with not-ported, so a
// command reaching it stops the way an unported command does; joining the parts is pointing each need at that part's
// exported function (needJudgeStep = JudgeStep, ...). The constants are copies of the owner's, to be pointed the same way.

import "mach/station/internal/pyjson"

// bStubbed is the refusal of a need not filled yet.
func bStubbed(name string) error { return notPorted(name) }

// ---- PART A: the time limit, flaky tests, the setup command, focused runs, the heavy tier, struggling tasks, the start's
// runners and estimate, try (changed_files ... task_completed).

// needMarkWholeSuiteDue is build.py mark_whole_suite_due(cell, merge).
var needMarkWholeSuiteDue = func(cell *Cell, merge *pyjson.Map) { Raise(bStubbed("mark_whole_suite_due")) }

// needLimitWords is build.py limit_words(cell, result, again, what="the whole suite").
var needLimitWords = func(cell *Cell, result *pyjson.Map, again, what string) string {
	Raise(bStubbed("limit_words"))
	return ""
}

// needRunSuiteToPass is build.py run_suite_to_pass(cell, step, task=None, light=None); nil task and light are None.
var needRunSuiteToPass = func(cell *Cell, step string, task, light *pyjson.Map) (*pyjson.Map, error) {
	return nil, bStubbed("run_suite_to_pass")
}

// needFlakyWords is build.py flaky_words(result).
var needFlakyWords = func(result *pyjson.Map) string { Raise(bStubbed("flaky_words")); return "" }

// needFlakyReport is build.py flaky_report(cell).
var needFlakyReport = func(cell *Cell) []*pyjson.Map { Raise(bStubbed("flaky_report")); return nil }

// needBaselineRun is build.py baseline_run(cell).
var needBaselineRun = func(cell *Cell) (*pyjson.Map, error) { return nil, bStubbed("baseline_run") }

// needCalibrateTestFile is build.py calibrate_test_file(cell).
var needCalibrateTestFile = func(cell *Cell) (*pyjson.Map, error) { return nil, bStubbed("calibrate_test_file") }

// needRunThisTasksTests is build.py run_this_tasks_tests(cell, files); nil is None.
var needRunThisTasksTests = func(cell *Cell, files []string) (*pyjson.Map, error) {
	return nil, bStubbed("run_this_tasks_tests")
}

// needSuiteMode is build.py suite_mode(cell).
var needSuiteMode = func(cell *Cell) string { Raise(bStubbed("suite_mode")); return "" }

// needRememberPythonCheck is build.py remember_python_check(cell, check).
var needRememberPythonCheck = func(cell *Cell, check *pyjson.Map) { Raise(bStubbed("remember_python_check")) }

// needFocusedPlan is build.py focused_plan(cell, files, strict): (the plan, nil for None; the words).
var needFocusedPlan = func(cell *Cell, files []string, strict bool) ([]*pyjson.Map, string) {
	Raise(bStubbed("focused_plan"))
	return nil, ""
}

// needRunFocused is build.py run_focused(cell, plan, account=True).
var needRunFocused = func(cell *Cell, plan []*pyjson.Map, account bool) (*pyjson.Map, error) {
	return nil, bStubbed("run_focused")
}

// needCountFocused is build.py count_focused(cell, seconds).
var needCountFocused = func(cell *Cell, seconds any) { Raise(bStubbed("count_focused")) }

// needFocusedOnlySince is build.py focused_only_since(cell).
var needFocusedOnlySince = func(cell *Cell) []string { Raise(bStubbed("focused_only_since")); return nil }

// needJudgeStep is build.py judge_step(cell, step, task, files).
var needJudgeStep = func(cell *Cell, step string, task *pyjson.Map, files []string) (*pyjson.Map, error) {
	return nil, bStubbed("judge_step")
}

// needJudgedWords is build.py judged_words(result, whole, ticket).
var needJudgedWords = func(result *pyjson.Map, whole, ticket string) string { Raise(bStubbed("judged_words")); return "" }

// needHeavyWords is build.py heavy_words(result).
var needHeavyWords = func(result *pyjson.Map) string { Raise(bStubbed("heavy_words")); return "" }

// needRefusedAttempt is build.py refused_attempt(cell, task, exc): the error to raise (the refusal, or whatever keeping the
// task's records raised).
var needRefusedAttempt = func(cell *Cell, task *pyjson.Map, exc *BuildError) error { return bStubbed("refused_attempt") }

// needStrugglingTasks is build.py struggling_tasks(cell).
var needStrugglingTasks = func(cell *Cell) []string { Raise(bStubbed("struggling_tasks")); return nil }

// needRunnersAtStart is build.py runners_at_start(cell, tasks).
var needRunnersAtStart = func(cell *Cell, tasks []*pyjson.Map) (*pyjson.Map, error) {
	return nil, bStubbed("runners_at_start")
}

// needEstimateAtStart is build.py estimate_at_start(cell, fast); nil is None.
var needEstimateAtStart = func(cell *Cell, fast bool) (*pyjson.Map, error) { return nil, bStubbed("estimate_at_start") }

// needLimitAtStart is build.py limit_at_start(cell, baseline).
var needLimitAtStart = func(cell *Cell, baseline *pyjson.Map) (*pyjson.Map, error) {
	return nil, bStubbed("limit_at_start")
}

// needChangedFiles is build.py changed_files(cell).
var needChangedFiles = func(cell *Cell) []string { Raise(bStubbed("changed_files")); return nil }

// needCheckScope is build.py check_scope(cell, task, files, args).
var needCheckScope = func(cell *Cell, task *pyjson.Map, files []string, args *Args) error { return bStubbed("check_scope") }

// needTake is build.py take(cell, task_id, step).
var needTake = func(cell *Cell, taskID, step string) (*pyjson.Map, error) { return nil, bStubbed("take") }

// needRecoverInterrupted is build.py recover_interrupted(cell, step="next"); nil is None.
var needRecoverInterrupted = func(cell *Cell, step string) (*pyjson.Map, error) {
	return nil, bStubbed("recover_interrupted")
}

// needReachedByRecovery is build.py reached_by_recovery(cell, task_id, step); nil is None.
var needReachedByRecovery = func(cell *Cell, taskID, step string) (*pyjson.Map, error) {
	return nil, bStubbed("reached_by_recovery")
}

// needRecoveredAnswer is build.py recovered_answer(cell, task).
var needRecoveredAnswer = func(cell *Cell, task *pyjson.Map) (int, error) { return 0, bStubbed("recovered_answer") }

// needComplete is build.py complete(cell, task, files, result, note); nil result is None.
var needComplete = func(cell *Cell, task *pyjson.Map, files []string, result *pyjson.Map, note string) error {
	return bStubbed("complete")
}

// needTaskCompleted is build.py task_completed(cell, task, step, first_run, commit); commit "" is None.
var needTaskCompleted = func(cell *Cell, task *pyjson.Map, step string, firstRun any, commit string) *pyjson.Map {
	Raise(bStubbed("task_completed"))
	return nil
}

// Copies of PART A's constants: SCOPE_NEW, SCOPE_WHOLE, LIMIT_CODE, ALWAYS_WHOLE_SECONDS, CHECKPOINT_SHARE.
var (
	needScopeNew           = "new tests only"
	needScopeWhole         = "whole suite"
	needLimitCode          = "suite-time-limit"
	needAlwaysWholeSeconds = 5.0
	needCheckpointShare    = 10
)

// ---- PART C: lint and format checks, dependencies the plan adds (installs, entry points, the ADRs' report).

// needRecordChecksAtStart is build.py record_checks_at_start(cell, args).
var needRecordChecksAtStart = func(cell *Cell, args *Args) (*pyjson.Map, error) {
	return nil, bStubbed("record_checks_at_start")
}

// needChecksAtGreen is build.py checks_at_green(cell, task).
var needChecksAtGreen = func(cell *Cell, task *pyjson.Map) (string, error) { return "", bStubbed("checks_at_green") }

// needLintStartState is build.py lint_start_state(cell).
var needLintStartState = func(cell *Cell) string { Raise(bStubbed("lint_start_state")); return "" }

// needFormatCheck is build.py format_check(cell).
var needFormatCheck = func(cell *Cell) (*pyjson.Map, error) { return nil, bStubbed("format_check") }

// needFormatProblem is build.py format_problem(checked).
var needFormatProblem = func(checked *pyjson.Map) string { Raise(bStubbed("format_problem")); return "" }

// needOpenStyleFixTask is build.py open_style_fix_task(cell, lint_failed, format_failed).
var needOpenStyleFixTask = func(cell *Cell, lintFailed, formatFailed bool) (string, error) {
	return "", bStubbed("open_style_fix_task")
}

// needInstallsReport is build.py installs_report(cell).
var needInstallsReport = func(cell *Cell) []*pyjson.Map { Raise(bStubbed("installs_report")); return nil }

// needKeepEntryPoints is build.py keep_entry_points(cell, source): source "" is None; the answer "" is None.
var needKeepEntryPoints = func(cell *Cell, source string) (string, error) { return "", bStubbed("keep_entry_points") }

// needAdrsReport is build.py adrs_report(cell).
var needAdrsReport = func(cell *Cell) (*pyjson.Map, error) { return nil, bStubbed("adrs_report") }

// Copies of PART C's constants: LINT_TIMEOUT, LINT_FAILING_AT_START.
var (
	needLintTimeout        = 300
	needLintFailingAtStart = "The lint command was already failing when this build started, so no step is held for it; " +
		"the reviewers see its result."
)

// ---- PART D: lanes, the join (route, lane_next, the lane record's readers, write_json).

// needRoute is build.py route(cell, task_id, holder=None, step="next"): holder "" is None.
var needRoute = func(cell *Cell, taskID, holder, step string) (*Cell, error) { return nil, bStubbed("route") }

// needLaneOf is build.py lane_of(cell, task_id): "" is None.
var needLaneOf = func(cell *Cell, taskID string) string { Raise(bStubbed("lane_of")); return "" }

// needLanesOpenRefusal is build.py lanes_open_refusal(cell, record).
var needLanesOpenRefusal = func(cell *Cell, record *pyjson.Map) string { Raise(bStubbed("lanes_open_refusal")); return "" }

// needLaneNext is build.py lane_next(cell, name, holder=None): holder "" is None.
var needLaneNext = func(cell *Cell, name, holder string) (int, error) { return 0, bStubbed("lane_next") }

// needPlanLanesAtStart is build.py plan_lanes_at_start(cell, text, args); nil is None.
var needPlanLanesAtStart = func(cell *Cell, text string, args *Args) (*pyjson.Map, error) {
	return nil, bStubbed("plan_lanes_at_start")
}

// needJoinedLanes is build.py joined_lanes(cell); nil is None.
var needJoinedLanes = func(cell *Cell) *pyjson.Map { Raise(bStubbed("joined_lanes")); return nil }

// needLaneRecordOf is build.py lane_record_of(record, name).
var needLaneRecordOf = func(record *pyjson.Map, name string) *pyjson.Map { Raise(bStubbed("lane_record_of")); return nil }

// needLanesTiming is build.py lanes_timing(record).
var needLanesTiming = func(record *pyjson.Map) *pyjson.Map { Raise(bStubbed("lanes_timing")); return nil }

// needJoinedSuiteRun is build.py joined_suite_run(cell); nil is None.
var needJoinedSuiteRun = func(cell *Cell) (*pyjson.Map, error) { return nil, bStubbed("joined_suite_run") }

// needReportLanes is build.py report_lanes(cell, report).
var needReportLanes = func(cell *Cell, report *pyjson.Map) error { return bStubbed("report_lanes") }

// needWriteJSON is build.py write_json(path, data): whole and atomic.
var needWriteJSON = func(path string, data any) error { return bStubbed("write_json") }
