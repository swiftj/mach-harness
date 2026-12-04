package build

import "mach/station/internal/pyjson"

// What part A (the tests, runs, focused runs, heavy tier and try) calls of build.py that other parts own. Each is set by
// the part that ports the Python function named; until then it is nil.

// needRecorded is build.py recorded(cell, key): a value of the build's state; a lane reads what its own state lacks from
// build.json (nil is None).
var needRecorded func(cell *Cell, key string) any

// needTicketFiles is build.py ticket_files(cell): the files this ticket's build has changed so far that exist now. The
// error is what it raises (a refusal, or another exception).
var needTicketFiles func(cell *Cell) ([]string, error)

// needSecondsBetween is build.py seconds_between(earlier, later): the seconds between two recorded moments, rounded to
// one decimal; ok is false for None (a moment that cannot be read).
var needSecondsBetween func(earlier, later any) (seconds float64, ok bool)

// needInstalledFiles is build.py installed_files(task): the files `install` changed for this task.
var needInstalledFiles func(task *pyjson.Map) map[string]bool

// needWriteJSON is build.py write_json(path, data): a state file written whole and atomically (indent 2, ensure_ascii
// False, a newline).
var needWriteJSON func(path string, data any) error

// needLaneRecord is build.py lane_record(cell): build.json's lane record, or nil for a build without lanes (the core's
// LaneRecord, a stub until the lanes part replaces it).
var needLaneRecord func(cell *Cell) *pyjson.Map

// needLaneOf is build.py lane_of(cell, task_id): the lane a task is built in; "" for None.
var needLaneOf func(cell *Cell, taskID string) string

// needLanesOpenRefusal is build.py lanes_open_refusal(cell, record).
var needLanesOpenRefusal func(cell *Cell, record *pyjson.Map) string

// needNewLane is build.py Lane(cell, name): the lane's cell (its lane.json read, the commands taken from build.json).
var needNewLane func(cell *Cell, name string) *Cell

// needForeignFiles is build.py Lane.foreign_files(): every file the lane plan gives another lane.
var needForeignFiles func(lane *Cell) []string
