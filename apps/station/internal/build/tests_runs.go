package build

import (
	"strconv"
	"strings"

	"mach/station/internal/pyjson"
)

// build.py's "the time limit for one whole-suite run": the limit, the whole_suite record, duration and limit words.
//
// audit.timeouts.test, when the project sets it, is used as written. When it does not, the limit for this build is three
// times what the baseline took, and never under 300 seconds (whole_suite.limit_seconds). Before the baseline has run, the
// audit's own measured run sets it the same way, and with nothing measured the first run may take 900 seconds.

const (
	DefaultTestLimit  = 300
	FirstRunLimit     = 900
	LimitWarningShare = 0.6
	LimitCode         = "suite-time-limit"
)

// SetTestLimit is set_test_limit(cell): audit.timeouts.test when the project set it to a positive number of seconds, as
// int() makes it; 0 for None (every caller asks only whether it is truthy).
func SetTestLimit(cell *Cell) int {
	timeouts := pyjson.Dict(cell.Section("audit").Get("timeouts"))
	var value any
	if timeouts != nil {
		value = timeouts.Get("test")
	}
	if f, ok := pyjson.Number(value); ok && f > 0 {
		return int(pyIntOf(value))
	}
	return 0
}

// WholeSuiteRecord is whole_suite_record(cell): this checkout's whole_suite record, made empty when there is none yet.
func WholeSuiteRecord(cell *Cell) *pyjson.Map {
	record := pyjson.Dict(cell.State.Get("whole_suite"))
	if record == nil {
		record = pyjson.NewMap()
		cell.State.Set("whole_suite", record)
	}
	return record
}

// SuiteLimit is suite_limit(cell): how long one whole-suite run may take in this build, in seconds.
func SuiteLimit(cell *Cell) int {
	if given := SetTestLimit(cell); given != 0 {
		return given
	}
	var recordedLimit any
	if whole := pyjson.Dict(cell.State.Get("whole_suite")); whole != nil {
		recordedLimit = whole.Get("limit_seconds")
	}
	if f, ok := numOf(recordedLimit); ok && f > 0 {
		return int(pyIntOf(recordedLimit))
	}
	report := LoadJSON(pyjson.Join(cell.Project, ".factory", "audit-report.json"), pyjson.NewMap())
	if !pyjson.Truthy(report) {
		report = pyjson.NewMap()
	}
	var audited any = pyjson.NewMap()
	if m := pyjson.Dict(report); m != nil {
		audited = OrEmpty(m.Get("commands")).Get("test")
		if !pyjson.Truthy(audited) {
			audited = pyjson.NewMap()
		}
	}
	var seconds any
	if m := pyjson.Dict(audited); m != nil && pyjson.Equal(m.Get("status"), "pass") {
		seconds = m.Get("seconds")
	}
	if f, ok := numOf(seconds); ok && f > 0 {
		return max(DefaultTestLimit, int(pyjson.RoundInt(float64(3*f)+0.5)))
	}
	return FirstRunLimit
}

// LimitAfterBaseline is limit_after_baseline(cell, seconds): the project's setting, or three times the baseline.
func LimitAfterBaseline(cell *Cell, seconds any) int {
	if given := SetTestLimit(cell); given != 0 {
		return given
	}
	measured, ok := numOf(seconds)
	if !ok {
		measured = 0
	}
	return max(DefaultTestLimit, int(pyjson.RoundInt(float64(3*measured)+0.5)))
}

// RecordWholeRun is record_whole_run(cell, result): count a whole-suite run in this checkout's whole_suite record. A run
// the limit stopped counts, but does not say how long a full run takes, nor move the moment of the last full run.
func RecordWholeRun(cell *Cell, result *pyjson.Map) {
	record := WholeSuiteRecord(cell)
	record.Set("runs", orZeroInt(record.Get("runs"))+1)
	record.Set("seconds_total", pyjson.Round(orZeroFloat(record.Get("seconds_total"))+orZeroFloat(result.Get("seconds")), 1))
	if pyjson.Equal(result.Get("exit_code"), int64(124)) {
		return
	}
	record.Set("last_at", NowISO())
	record.Set("last_seconds", result.Get("seconds"))
	record.Set("last_passed", pyjson.Truthy(result.Get("passed")))
	record.Pop("after_main")
}

// orZeroInt is int(v or 0); orZeroFloat is float(v or 0).
func orZeroInt(v any) int64 {
	if !pyjson.Truthy(v) {
		return 0
	}
	return pyIntOf(v)
}

func orZeroFloat(v any) float64 {
	if !pyjson.Truthy(v) {
		return 0
	}
	return pyFloatOf(v)
}

// MarkWholeSuiteDue is mark_whole_suite_due(cell, merge): after main is brought into the branch between tasks, the next
// green or done step runs the whole suite.
func MarkWholeSuiteDue(cell *Cell, merge *pyjson.Map) {
	value := merge.Get("merge_commit")
	if !pyjson.Truthy(value) {
		value = true
	}
	WholeSuiteRecord(cell).Set("after_main", value)
}

// DurationWords is duration_words(seconds): 40 seconds, 4 minutes, 1 hour 5 minutes.
func DurationWords(seconds any) string {
	f, ok := numOf(seconds)
	if !ok {
		return "an unknown time"
	}
	if f < 1 {
		return "under a second"
	}
	whole := pyjson.RoundInt(f)
	if _, isInt := pyNum(seconds).(int64); isInt {
		whole = pyNum(seconds).(int64)
	}
	if whole < 90 {
		return strconv.FormatInt(whole, 10) + " second" + pluralS(whole)
	}
	minutes := pyjson.RoundInt(float64(whole) / 60.0)
	if minutes < 90 {
		return strconv.FormatInt(minutes, 10) + " minutes"
	}
	hours, rest := minutes/60, minutes%60
	out := strconv.FormatInt(hours, 10) + " hour" + pluralS(hours)
	if rest != 0 {
		out += " " + strconv.FormatInt(rest, 10) + " minute" + pluralS(rest)
	}
	return out
}

func pluralS(n int64) string {
	if n != 1 {
		return "s"
	}
	return ""
}

// LimitWords is limit_words(cell, result, again, what): what a step says when the time limit stopped its run. what is
// "the whole suite" where Python's default is used.
func LimitWords(cell *Cell, result *pyjson.Map, again, what string) string {
	var limit any = result.Get("limit_seconds")
	if !isNum(limit) {
		limit = int64(SuiteLimit(cell))
	}
	var last any
	if whole := pyjson.Dict(cell.State.Get("whole_suite")); whole != nil {
		last = whole.Get("last_seconds")
	}
	if !isNum(last) {
		last = nil
		if IsLane(cell) && cell.Parent != nil {
			if whole := pyjson.Dict(cell.Parent.State.Get("whole_suite")); whole != nil {
				last = whole.Get("last_seconds")
			}
		}
	}
	took := "No full run of the whole suite has finished in this build yet."
	if isNum(last) {
		took = "The last full run of the whole suite took " + DurationWords(last) + "."
	}
	suggest := MoreTime(limit, last)
	first, rest := what, ""
	if r := []rune(what); len(r) > 0 {
		first, rest = strings.ToUpper(string(r[0])), string(r[1:])
	}
	return first + rest + " was stopped at " + strconv.FormatInt(pyIntOf(limit), 10) + " seconds by the time limit for one run, so this is not a test failure and " +
		"nothing was judged or committed. " + took + " Give it more time: set audit.timeouts.test in .factory/config.json (to " +
		strconv.FormatInt(suggest, 10) + " seconds, say), then " + again + "."
}
