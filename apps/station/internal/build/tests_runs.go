package build

import "mach/station/internal/pyjson"

// build.py from "the time limit for one whole-suite run": the limit, whole_suite records, duration and limit words.

// SuiteLimit is suite_limit(cell): how long one whole-suite run may take in this build, in seconds.
func SuiteLimit(cell *Cell) int { Raise(notPorted("suite_limit")); return 0 }

// RecordWholeRun is record_whole_run(cell, result): count a whole-suite run in this checkout's whole_suite record.
func RecordWholeRun(cell *Cell, result *pyjson.Map) { Raise(notPorted("record_whole_run")) }
