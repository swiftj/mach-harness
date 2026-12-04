package build

// build.py's "a task that needs many tries".

import (
	"strconv"
	"strings"

	"mach/station/internal/pyjson"
)

// NotAnAttempt is NOT_AN_ATTEMPT: refusals that do not count as a try of the task.
var NotAnAttempt = map[string]bool{LimitCode: true, "checkout-not-set-up": true, "command-missing": true, "command-unparsable": true,
	"no-test-command": true, "setup-failed": true, "lane-taken-over": true, "taken-over": true, "command-env-missing": true}

// TaskOpenSince is task_open_since(cell, task): when this task became the open one: the last done task's moment, or the
// start when none is done.
func TaskOpenSince(cell *Cell, task *pyjson.Map) any {
	var moments []string
	for _, raw := range pyList(cell.State.Get("tasks")) {
		t := OrEmpty(raw)
		if pyjson.Equal(t.Get("status"), "done") && pyjson.Truthy(t.Get("at")) {
			moments = append(moments, pyjson.PyStr(t.Get("at")))
		}
	}
	if len(moments) > 0 {
		best := moments[0]
		for _, moment := range moments[1:] {
			if moment > best {
				best = moment
			}
		}
		return best
	}
	for _, k := range []string{"handed_at", "started_at"} {
		if v := cell.State.Get(k); pyjson.Truthy(v) {
			return v
		}
	}
	return cell.State.Get("opened_at")
}

// RefusedAttempt is refused_attempt(cell, task, exc): a refused green or done, counted on the task, kept on disk with this
// checkout's test-time records, and, once the task has been refused StrugglingTries times, said in one more sentence.
// Returns the refusal to return.
func RefusedAttempt(cell *Cell, task *pyjson.Map, exc *BuildError) error {
	if NotAnAttempt[exc.Code] {
		KeepTestRecords(cell, task)
		return exc
	}
	at := NowISO()
	attempts := pyjson.Dict(task.Get("attempts"))
	if attempts == nil {
		attempts = pyjson.NewMap()
	}
	attempts.Set("green_failed", orZeroInt(attempts.Get("green_failed"))+1)
	attempts.SetDefault("first_at", at)
	attempts.Set("last_at", at)
	since := TaskOpenSince(cell, task)
	if !pyjson.Truthy(since) {
		since = attempts.Get("first_at")
	}
	seconds := 0.0
	if s, ok := needSecondsBetween(since, at); ok {
		seconds = s
	}
	attempts.Set("seconds", seconds)
	task.Set("attempts", attempts)
	KeepTestRecords(cell, task)
	tries := attempts.Get("green_failed").(int64)
	if tries < StrugglingTries {
		return exc
	}
	if tries == StrugglingTries {
		Telemetry(cell.Root, "gate.evaluated", "build", func() any {
			return withLane(cell, pyjson.M("gate", "build.task", "outcome", "pass", "reason_code", "struggling", "overridden_by_reason", false,
				"task", key(task, "id"), "tries", tries))
		})
	}
	message, tail, _ := strings.Cut(exc.Message, "\n")
	words := " " + pyjson.PyStr(key(task, "id")) + " has now been refused " + strconv.FormatInt(tries, 10) + " times, over " +
		DurationWords(attempts.Get("seconds")) + ". If the plan asks for something that does not fit, it can be sent back for a new plan " +
		`(cell.py replan ` + cell.TicketID + ` --reason "<why>"), or a person can look at it; otherwise fix what the output shows and run this step again.`
	if tail != "" {
		tail = "\n" + tail
	}
	return Refuse(message+words+tail, exc.Code)
}

// KeepTestRecords is keep_test_records(cell, task): on a refused step, write what the step learned about test time and the
// task's attempts to the state file as it is on disk, and nothing else the refused step changed. Never fails.
func KeepTestRecords(cell *Cell, task *pyjson.Map) {
	_ = Catch(func() error {
		value := LoadJSON(cell.StatePath, pyjson.NewMap())
		if !pyjson.Truthy(value) {
			value = pyjson.NewMap()
		}
		disk := pyjson.Dict(value)
		if disk == nil || !pyjson.Truthy(disk.Get("tasks")) {
			return nil
		}
		for _, k := range []string{"whole_suite", "test_time", "focused", "test_file_cmd", "test_one", "test_file_check"} {
			if cell.State.Has(k) {
				disk.Set(k, cell.State.Get(k))
			}
		}
		for _, raw := range pyList(disk.Get("tasks")) {
			if item := pyjson.Dict(raw); item != nil && pyjson.Equal(item.Get("id"), task.Get("id")) && task.Has("attempts") {
				item.Set("attempts", task.Get("attempts"))
			}
		}
		if isLane(cell) {
			cell.State = disk
			return cell.Save()
		}
		disk.Set("updated_at", NowISO())
		return needWriteJSON(cell.StatePath, disk)
	})
}

// StrugglingTasks is struggling_tasks(cell): the tasks refused StrugglingTries times or more.
func StrugglingTasks(cell *Cell) []string {
	out := []string{}
	for _, raw := range pyList(cell.State.Get("tasks")) {
		t := OrEmpty(raw)
		if orZeroInt(OrEmpty(t.Get("attempts")).Get("green_failed")) >= StrugglingTries {
			out = append(out, pyjson.PyStr(key(t, "id")))
		}
	}
	return out
}
