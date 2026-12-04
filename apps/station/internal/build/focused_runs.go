package build

// build.py's "focused runs and checkpoints (0.36.0)", second half: each runner's check, the focused plan and run, when the
// whole suite is due, and judge_step.

import (
	"sort"
	"strconv"
	"strings"

	"mach/station/internal/pyjson"
)

// FocusedAllowed is focused_allowed(cell): only after a passing baseline, and never for a hardening ticket.
func FocusedAllowed(cell *Cell) bool {
	if pyjson.Truthy(needRecorded(cell, "hardening")) {
		return false
	}
	baseline := pyjson.Dict(needRecorded(cell, "baseline_run"))
	return baseline != nil && baseline.Get("passed") == true
}

// FocusedRecord is focused_record(cell): build.json's `focused`, made empty when there is none.
func FocusedRecord(cell *Cell) *pyjson.Map {
	record := pyjson.Dict(cell.State.Get("focused"))
	if record == nil {
		record = pyjson.NewMap()
		cell.State.Set("focused", record)
	}
	return record
}

// RememberPythonCheck is remember_python_check(cell, check): the Python runner's check in build.json's `focused`.
func RememberPythonCheck(cell *Cell, check *pyjson.Map) {
	entry := pyjson.M("trusted", pyjson.Truthy(check.Get("trusted")))
	if pyjson.Truthy(check.Get("trusted")) {
		for _, k := range []string{"command", "checked_with", "seconds"} {
			entry.Set(k, check.Get(k))
		}
	} else {
		why := check.Get("why")
		if !pyjson.Truthy(why) {
			why = "it was not checked"
		}
		entry.Set("why", why)
	}
	FocusedRecord(cell).Set("python", entry)
}

// CommittedTestsOf is committed_tests_of(cell, kind): committed test files of one runner that this checkout holds.
func CommittedTestsOf(cell *Cell, kind string) []string {
	var listed []string
	for _, name := range strings.Split(Git(cell.Work(), "ls-files").Stdout, "\n") {
		if name != "" {
			listed = append(listed, name)
		}
	}
	sort.Strings(listed)
	out := []string{}
	for _, name := range listed {
		if pyjson.IsFile(pyjson.Join(cell.Work(), name)) && TestKind(cell, name, true) == kind {
			out = append(out, name)
		}
	}
	return out
}

func runnerName(kind string) string {
	if name, ok := RunnerNames[kind]; ok {
		return name
	}
	return kind
}

// CalibrateKind is calibrate_kind(cell, kind): check once whether one runner's single-file run can be trusted here. Kept in
// build.json's `focused`.
func CalibrateKind(cell *Cell, kind string) (*pyjson.Map, error) {
	if kind == "python" {
		check, err := CalibrateTestFile(cell)
		if err != nil {
			return nil, err
		}
		cell.State.Set("test_file_check", check)
		RememberPythonCheck(cell, check)
		return pyjson.Dict(key(FocusedRecord(cell), "python")), nil
	}
	name := runnerName(kind)
	var entry *pyjson.Map
	if kind == "unknown" {
		entry = pyjson.M("trusted", false, "why", "no runner here can run such a test file on its own")
	} else {
		known := CommittedTestsOf(cell, kind)
		entry = pyjson.M("trusted", false, "why", "no "+name+" test file is committed yet to check a run of one file against")
		if len(known) > 0 {
			commands, why := RunnerCommands(cell, kind, []string{known[0]})
			if commands == nil {
				entry = pyjson.M("trusted", false, "why", why)
			} else {
				tried, err := RunFocused(cell, commands, false)
				if err != nil {
					b, ok := AsBuildError(err)
					if !ok {
						return nil, err
					}
					tried = nil
					entry = pyjson.M("trusted", false, "why", "the command that runs one "+name+" test file could not run ("+b.Message+")")
				}
				if tried != nil && pyjson.Truthy(tried.Get("passed")) && !NothingRanRe.MatchString(pyjson.PyStr(orEmptyString(tried.Get("output")))) {
					entry = pyjson.M("trusted", true, "command", tried.Get("command"), "checked_with", known[0], "seconds", tried.Get("seconds"))
				} else if tried != nil {
					entry = pyjson.M("trusted", false, "why", known[0]+" passes in the whole suite but not when run on its own ("+pyjson.PyStr(tried.Get("command"))+")")
				}
			}
		}
	}
	if !pyjson.Truthy(entry.Get("trusted")) {
		entry.Set("why", pyjson.PyStr(entry.Get("why"))+"; set "+FocusedSetting)
	}
	FocusedRecord(cell).Set(kind, entry)
	return entry, nil
}

// orEmptyString is `v or ""`.
func orEmptyString(v any) any {
	if !pyjson.Truthy(v) {
		return ""
	}
	return v
}

// RunnerCheck is runner_check(cell, kind): this build's check of one runner, made now if the ticket has not needed that
// runner before.
func RunnerCheck(cell *Cell, kind string) (*pyjson.Map, error) {
	if known := pyjson.Dict(FocusedRecord(cell).Get(kind)); known != nil && known.Has("trusted") {
		return known, nil
	}
	if kind == "python" {
		if check := pyjson.Dict(needRecorded(cell, "test_file_check")); check != nil {
			RememberPythonCheck(cell, pyjson.Dict(needRecorded(cell, "test_file_check")))
			return pyjson.Dict(key(FocusedRecord(cell), "python")), nil
		}
	}
	return CalibrateKind(cell, kind)
}

// FocusedPlan is focused_plan(cell, files, strict): the commands that run only these test files, one per runner (and per
// folder a runner runs from), or nil (None) and why. strict (red): every file must be a test file.
func FocusedPlan(cell *Cell, files []string, strict bool) ([]*pyjson.Map, string, error) {
	if !FocusedAllowed(cell) {
		return nil, "no passing baseline to check a run of one test file against", nil
	}
	groups := map[string][]string{}
	for _, name := range sortedUnique(files) {
		if !pyjson.IsFile(pyjson.Join(cell.Work(), name)) {
			continue
		}
		kind := TestKind(cell, name, true)
		if kind == "" {
			if strict {
				return nil, name + " is not a test file", nil
			}
			continue
		}
		if kind == "unknown" {
			return nil, name + " looks like a test file that no runner here can run on its own; set " + FocusedSetting, nil
		}
		groups[kind] = append(groups[kind], name)
	}
	if len(groups) == 0 {
		return nil, "no test file to run", nil
	}
	plan := []*pyjson.Map{}
	for _, kind := range sortedKeys(groups) {
		check, err := RunnerCheck(cell, kind)
		if err != nil {
			return nil, "", err
		}
		if !pyjson.Truthy(check.Get("trusted")) {
			return nil, "a run of one " + runnerName(kind) + " test file cannot be trusted here: " + pyjson.PyStr(check.Get("why")), nil
		}
		commands, why := RunnerCommands(cell, kind, groups[kind])
		if commands == nil {
			return nil, why, nil
		}
		plan = append(plan, commands...)
	}
	return plan, "", nil
}

// RunFocused is run_focused(cell, plan, account): run a focused plan's commands one after another, each in its folder;
// one result. account counts it in test_time.
func RunFocused(cell *Cell, plan []*pyjson.Map, account bool) (*pyjson.Map, error) {
	timeout := SuiteLimit(cell)
	started := Monotonic()
	var outputs, ran []string
	var code int64
	for _, item := range plan {
		folder := ""
		prefix := ""
		if f := item.Get("folder"); pyjson.Truthy(f) {
			folder = FolderOf(cell, pyjson.PyStr(f))
			prefix = "(in " + pyjson.PyStr(f) + ") "
		}
		command := pyjson.PyStr(key(item, "command"))
		done, err := RunCommand(cell, command, timeout, folder)
		if err != nil {
			return nil, err
		}
		ran = append(ran, prefix+command)
		outputs = append(outputs, pyjson.PyStr(done.Get("output")))
		exit, _ := done.Get("exit_code").(int64)
		if exit != 0 && code == 0 {
			code = exit
		}
		if exit == 124 {
			break
		}
	}
	output := strings.Join(outputs, "\n")
	result := pyjson.M("command", strings.Join(ran, " && "), "exit_code", code, "passed", code == 0, "seconds", pyjson.Round(Monotonic()-started, 1),
		"output", output, "output_tail", OutputExcerpt(output, ExcerptLimit), "limit_seconds", timeout)
	if account {
		CountFocused(cell, result.Get("seconds"))
	}
	return result, nil
}

// CountFocused is count_focused(cell, seconds): count one focused run in this checkout's test_time.
func CountFocused(cell *Cell, seconds any) {
	record := pyjson.Dict(cell.State.Get("test_time"))
	if record == nil {
		record = pyjson.NewMap()
	}
	record.Set("focused_runs", orZeroInt(record.Get("focused_runs"))+1)
	record.Set("focused_seconds", pyjson.Round(orZeroFloat(record.Get("focused_seconds"))+orZeroFloat(seconds), 1))
	cell.State.Set("test_time", record)
}

// TicketTestFiles is ticket_test_files(cell, files): every file the ticket's test tasks committed so far, and the open
// task's changed test files.
func TicketTestFiles(cell *Cell, files []string) []string {
	names := stringsOf(orNil(needRecorded(cell, "test_files")))
	for _, name := range files {
		if TestKind(cell, name, true) != "" {
			names = append(names, name)
		}
	}
	return sortedUnique(names)
}

// IsLaneLastStep is is_lane_last_step(cell, task).
func IsLaneLastStep(cell *Cell, task *pyjson.Map) bool {
	if laneName(cell) == "" {
		return false
	}
	var pending []*pyjson.Map
	for _, t := range pyList(cell.State.Get("tasks")) {
		if m := OrEmpty(t); !pyjson.Equal(m.Get("status"), "done") {
			pending = append(pending, m)
		}
	}
	return len(pending) == 1 && pyjson.Equal(pending[0].Get("id"), task.Get("id"))
}

// WholeSuiteDue is whole_suite_due(cell, task): why a green or done step runs the whole suite now, or "" (None) when the
// ticket's tests judge it.
func WholeSuiteDue(cell *Cell, task *pyjson.Map) string {
	if SuiteMode(cell) == "every-task" {
		return "build.suite is every-task"
	}
	if IsLaneLastStep(cell, task) {
		return "the last step of the lane"
	}
	record := pyjson.Dict(cell.State.Get("whole_suite"))
	if record == nil {
		record = pyjson.NewMap()
	}
	last := record.Get("last_seconds")
	lastValue, ok := numOf(last)
	if !ok {
		return "no whole run has finished in this build yet"
	}
	if record.Get("last_passed") == false {
		return "the last whole run failed"
	}
	if pyjson.Truthy(record.Get("after_main")) {
		return "main was brought into the branch since the last whole run"
	}
	if lastValue < AlwaysWholeSeconds {
		return "one whole run takes under " + strconv.Itoa(int(AlwaysWholeSeconds)) + " seconds"
	}
	from := record.Get("last_at")
	if !pyjson.Truthy(from) {
		from = needRecorded(cell, "started_at")
	}
	since, known := needSecondsBetween(from, NowISO())
	if !known || since >= float64(CheckpointShare*lastValue) {
		if known {
			return "a checkpoint: " + DurationWords(since) + " since the last whole run, which took " + DurationWords(last)
		}
		return "a checkpoint"
	}
	return ""
}

// FocusedOnlySince is focused_only_since(cell): the tasks that ran only the ticket's tests since the last whole run.
func FocusedOnlySince(cell *Cell) []string {
	record := pyjson.Dict(cell.State.Get("whole_suite"))
	if record == nil {
		record = pyjson.NewMap()
	}
	since := pyjson.PyStr(orEmptyString(record.Get("last_at")))
	out := []string{}
	for _, raw := range pyList(cell.State.Get("tasks")) {
		t := OrEmpty(raw)
		if pyjson.Equal(t.Get("status"), "done") && pyjson.Equal(OrEmpty(t.Get("test_run")).Get("scope"), ScopeTicket) &&
			pyjson.PyStr(orEmptyString(t.Get("at"))) >= since {
			out = append(out, pyjson.PyStr(key(t, "id")))
		}
	}
	return out
}

// JudgeStep is judge_step(cell, step, task, files): the run a green or done step is judged by: the ticket's tests, or the
// whole suite when it is due or nothing else can be trusted. A run the time limit stopped refuses with suite-time-limit.
func JudgeStep(cell *Cell, step string, task *pyjson.Map, files []string) (*pyjson.Map, error) {
	why := WholeSuiteDue(cell, task)
	var plan []*pyjson.Map
	if why == "" {
		var notFocused string
		var err error
		plan, notFocused, err = FocusedPlan(cell, TicketTestFiles(cell, files), false)
		if err != nil {
			return nil, err
		}
		if plan == nil {
			why = "no focused run can be trusted: " + notFocused
		}
	}
	if plan != nil {
		result, err := RunFocused(cell, plan, true)
		if err != nil {
			return nil, err
		}
		result.Set("scope", ScopeTicket)
		if pyjson.Equal(key(result, "exit_code"), int64(124)) {
			return nil, Refuse(pyjson.PyStr(key(task, "id"))+": "+LimitWords(cell, result, "run this step again", "the run of the ticket's tests"), LimitCode)
		}
		return result, nil
	}
	earlier := FocusedOnlySince(cell)
	light := CheckpointLight(cell, task, files)
	result, err := RunSuiteToPass(cell, step, task, light)
	if err != nil {
		return nil, err
	}
	result.Set("scope", ScopeWhole)
	result.Set("why_whole", why)
	NoteCheckpoint(cell, result, light, step, task)
	if pyjson.Equal(key(result, "exit_code"), int64(124)) {
		return nil, Refuse(pyjson.PyStr(key(task, "id"))+": "+LimitWords(cell, result, "run this step again", "the whole suite"), LimitCode)
	}
	if !pyjson.Truthy(key(result, "passed")) && len(earlier) > 0 {
		result.Set("since_words", " Since the last whole run, "+strings.Join(earlier, ", ")+" ran only the ticket's tests, so a change there may be what "+
			"broke a test outside them: look there first.")
	}
	if !pyjson.Truthy(key(result, "passed")) && HeavyWords(result) != "" {
		result.Set("since_words", pyjson.PyStr(orEmptyString(result.Get("since_words")))+HeavyWords(result))
	}
	return result, nil
}

// JudgedWords is judged_words(result, whole, ticket).
func JudgedWords(result *pyjson.Map, whole, ticket string) string {
	if pyjson.Equal(result.Get("scope"), ScopeWhole) {
		return whole
	}
	return ticket
}
