package build

// build.py's "try: the builder's own focused run": cmd_try and changed_files. The rest of that section (committing a task,
// its scope and secrets, recovering an interrupted step) is in task_commit.go.

import (
	"strings"

	"mach/station/internal/pyjson"
)

// CmdTry is cmd_try: run the focused command for the open task's changed test files (or the ticket's tests when it changed
// none), and say what it printed and how long it took. It records nothing, judges nothing, and never runs the whole suite.
func CmdTry(cell *Cell, args *Args) (int, error) {
	if err := cell.RequireStarted(); err != nil {
		return 0, err
	}
	record := needLaneRecord(cell)
	lanesOpen := record != nil && pyjson.Equal(record.Get("state"), "open")
	name := ""
	if Given(args.Lane) {
		name = *args.Lane
	} else if Given(args.Task) && lanesOpen {
		name = needLaneOf(cell, *args.Task)
	}
	where := cell
	if name != "" {
		if !lanesOpen {
			return 0, Refuse("The lanes of "+cell.TicketID+" are not open, so there is no lane "+name+" to try in. Run: build.py try "+cell.TicketID, "lanes-not-open")
		}
		lane := needNewLane(cell, name)
		if !pyjson.Truthy(lane.State.Get("tasks")) || !pyjson.IsDir(lane.Work()) {
			return 0, Refuse("Lane "+name+" of "+cell.TicketID+" has no worktree yet.", "lane-not-open")
		}
		where = lane
	} else if lanesOpen {
		if record == nil {
			record = pyjson.NewMap()
		}
		return 0, Refuse(needLanesOpenRefusal(cell, record)+" In a lane: build.py try "+cell.TicketID+" <task> (or --lane <L>).", "lanes-open")
	}
	var task *pyjson.Map
	if Given(args.Task) {
		var err error
		if task, err = where.Task(*args.Task); err != nil {
			return 0, err
		}
	} else {
		task = where.NextTask()
	}
	if _, err := EnsureSetup(where, false, false, false); err != nil {
		return 0, err
	}
	var changed []string
	for _, item := range ChangedFiles(where) {
		if TestKind(where, item, true) != "" {
			changed = append(changed, item)
		}
	}
	scope, files := ScopeTicket, TicketTestFiles(where, nil)
	if len(changed) > 0 {
		scope, files = ScopeNew, changed
	}
	plan, why, err := FocusedPlan(where, files, false)
	if err != nil {
		return 0, err
	}
	var id any
	if pyjson.Truthy(task) {
		id = key(task, "id")
	}
	answer := pyjson.M("task", id, "scope", scope, "files", anyStrings(files))
	if plan == nil {
		answer.Set("status", "NOT_RUN")
		answer.Set("why", why)
		answer.Set("next", "Nothing ran. The step itself (red, green or done) runs the tests it needs; do not run the project's whole test "+
			"command yourself.")
		Answer(answer, true)
		return 0, nil
	}
	result, err := RunFocused(where, plan, false)
	if err != nil {
		return 0, err
	}
	status := "FAILED"
	switch {
	case pyjson.Equal(result.Get("exit_code"), int64(124)):
		status = "STOPPED"
	case pyjson.Truthy(result.Get("passed")):
		status = "PASSED"
	}
	answer.Set("status", status)
	answer.Set("command", result.Get("command"))
	answer.Set("seconds", result.Get("seconds"))
	answer.Set("exit_code", result.Get("exit_code"))
	answer.Set("output", result.Get("output_tail"))
	answer.Set("next", "Nothing was recorded or judged. When the work is ready, complete the task with its step.")
	if status == "STOPPED" {
		answer.Set("why", LimitWords(where, result, "try again", "the run"))
	}
	Answer(answer, false)
	if pyjson.Truthy(result.Get("passed")) {
		return 0, nil
	}
	return 1, nil
}

// ChangedFiles is changed_files(cell): the checkout's changed and new files (git status), less what running a build
// leaves behind, in name order.
func ChangedFiles(cell *Cell) []string {
	out := Git(cell.Work(), "status", "--porcelain", "--untracked-files=all").Stdout
	var files []string
	for _, line := range pyjson.Splitlines(out) {
		name := pyjson.Slice(line, 3, pyjson.End)
		if strings.Contains(name, " -> ") {
			name = strings.SplitN(name, " -> ", 2)[1]
		}
		files = append(files, strings.Trim(pyjson.Strip(name), `"`))
	}
	kept := []string{}
	for _, name := range sortedUnique(files) {
		if !IsByproduct(name) {
			kept = append(kept, name)
		}
	}
	return kept
}
