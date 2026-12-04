package build

// build.py's "the start: which runners, the limit, the estimate".

import (
	"strconv"
	"strings"

	"mach/station/internal/pyjson"
)

// RunnersAtStart is runners_at_start(cell, tasks): check, at the start, each runner the plan's test files need. What the
// start says: each runner's check, and one note when the whole suite will run at every step.
func RunnersAtStart(cell *Cell, tasks []*pyjson.Map) (*pyjson.Map, error) {
	var kinds []string
	for _, task := range tasks {
		for _, name := range stringsOf(orNil(task.Get("files"))) {
			if kind := TestKind(cell, name, false); kind != "" {
				kinds = append(kinds, kind)
			}
		}
	}
	needed := sortedUnique(kinds)
	for _, kind := range needed {
		if _, err := RunnerCheck(cell, kind); err != nil {
			return nil, err
		}
	}
	record := FocusedRecord(cell)
	var untrusted []string
	for _, kind := range needed {
		if !pyjson.Truthy(OrEmpty(record.Get(kind)).Get("trusted")) {
			untrusted = append(untrusted, kind)
		}
	}
	trustedAny := false
	for _, k := range record.Keys() {
		if entry := pyjson.Dict(record.Get(k)); entry != nil && pyjson.Truthy(entry.Get("trusted")) {
			trustedAny = true
			break
		}
	}
	var note any
	if len(untrusted) > 0 {
		names := make([]string, len(untrusted))
		for i, kind := range untrusted {
			names[i] = runnerName(kind)
		}
		note = "No focused run can be trusted for this plan's " + strings.Join(names, ", ") + " test files, so a step that changes them runs the whole suite, as " +
			"before 0.36.0. To make those steps fast, set " + FocusedSetting + "."
	} else if !trustedAny {
		note = "No focused run can be trusted in this project, so every step runs the whole suite, as before 0.36.0. To make steps fast, " +
			"set " + FocusedSetting + "."
	}
	return pyjson.M("runners", record.Copy(), "needed", anyStrings(needed), "note", note, "fast", len(untrusted) == 0 && trustedAny), nil
}

// EstimateAtStart is estimate_at_start(cell, fast): how long this build should spend on tests, and what the whole suite at
// every task would have cost; nil (None) when it cannot be said.
func EstimateAtStart(cell *Cell, fast bool) *pyjson.Map {
	record := pyjson.Dict(cell.State.Get("whole_suite"))
	if record == nil {
		record = pyjson.NewMap()
	}
	suite := pyNum(record.Get("last_seconds"))
	tasks := pyList(cell.State.Get("tasks"))
	if !isNum(suite) || len(tasks) == 0 {
		return nil
	}
	var one any
	for _, k := range FocusedRecord(cell).Keys() {
		entry := pyjson.Dict(FocusedRecord(cell).Get(k))
		if entry == nil || !pyjson.Truthy(entry.Get("trusted")) || !isNum(entry.Get("seconds")) {
			continue
		}
		value := pyNum(entry.Get("seconds"))
		if one == nil {
			one = value
		} else if a, _ := numOf(value); a > func() float64 { b, _ := numOf(one); return b }() {
			one = value
		}
	}
	if one == nil {
		one = suite
	}
	var tests int64
	for _, raw := range tasks {
		if pyjson.Equal(key(OrEmpty(raw), "kind"), "test") {
			tests++
		}
	}
	code := int64(len(tasks)) - tests
	var lanes int64
	if lanesRecord := pyjson.Dict(cell.State.Get("lanes")); lanesRecord != nil {
		lanes = int64(len(pyList(OrEmpty(lanesRecord).Get("lanes"))))
	}
	pythonAlone := pyjson.Truthy(OrEmpty(FocusedRecord(cell).Get("python")).Get("trusted"))
	fixed := int64(2) // the baseline, the finish, the join
	if lanes != 0 {
		fixed++
	}
	perTest := suite
	if pythonAlone {
		perTest = one
	}
	old := pyAdd(pyMul(suite, fixed+code), pyMul(tests, perTest))
	suiteValue, _ := numOf(suite)
	every := SuiteMode(cell) == "every-task" || !fast || suiteValue < AlwaysWholeSeconds
	var whole int64
	var expected any
	if every {
		whole, expected = fixed+code, old
	} else {
		working := pyMul(int64(len(tasks)), pyAdd(int64(AssumedTaskSeconds), one))
		checkpoints := code
		if suiteValue > 0 {
			checkpoints = min(code, pyIntOf(pyFloorDiv(working, pyMul(int64(CheckpointShare), suite))))
		}
		whole = fixed + checkpoints + lanes
		expected = pyAdd(pyMul(whole, suite), pyMul(tests+code-checkpoints, one))
	}
	oldRuns := fixed + code
	if !pythonAlone {
		oldRuns += tests
	}
	runs := "s"
	if whole == 1 {
		runs = ""
	}
	how := ", one at every step"
	if !every {
		how = ", the rest on the ticket's own tests"
	}
	says := strconv.Itoa(len(tasks)) + " tasks; one whole run of the tests takes " + DurationWords(suite) + ", so this build should spend about " +
		DurationWords(expected) + " on tests (" + strconv.FormatInt(whole, 10) + " whole run" + runs + how + "), where running the whole suite at every " +
		"task would cost about " + DurationWords(old) + " (" + strconv.FormatInt(oldRuns, 10) + " whole runs)."
	return pyjson.M("at", NowISO(), "tasks", int64(len(tasks)), "whole_suite_seconds", record.Get("last_seconds"), "expected_whole_runs", whole,
		"expected_test_seconds", pyRound1(expected), "old_way_seconds", pyRound1(old), "says", says)
}

// LimitAtStart is limit_at_start(cell, baseline): the limit for one whole run from now on, recorded in
// whole_suite.limit_seconds, and the start's warning when the baseline came near it.
func LimitAtStart(cell *Cell, baseline *pyjson.Map) *pyjson.Map {
	seconds := baseline.Get("seconds")
	limit := LimitAfterBaseline(cell, seconds)
	WholeSuiteRecord(cell).Set("limit_seconds", limit)
	setBy := "three times the baseline, and never under 300 seconds (audit.timeouts.test is not set)"
	if SetTestLimit(cell) != 0 {
		setBy = "audit.timeouts.test"
	}
	said := pyjson.M("limit_seconds", limit, "set_by", setBy)
	if value, ok := numOf(seconds); ok && value > float64(LimitWarningShare*float64(limit)) {
		share := pyjson.RoundInt(float64(100*value) / float64(limit))
		said.Set("warning", "The baseline took "+DurationWords(seconds)+", "+strconv.FormatInt(share, 10)+"% of the "+strconv.Itoa(limit)+"-second limit for one "+
			"whole run, so a slower run may be stopped by it: set audit.timeouts.test in .factory/config.json higher (to "+
			strconv.FormatInt(MoreTime(int64(limit), seconds), 10)+" seconds, say).")
	}
	return said
}
