package build

// build.py from cmd_add_task to cmd_edit_task: the tasks a revision round adds, and rewriting one before any step on it.

import (
	"fmt"
	"regexp"
	"strings"

	"mach/station/internal/adr"
	"mach/station/internal/pyjson"
)

// adrFiles is [name for name in files if adr.in_folder(name[2:] if name.startswith("./") else name, folder)].
func adrFiles(cell *Cell, files []string) []string {
	folder := AdrFolder(cell)
	var decisions []string
	for _, name := range files {
		if adr.InFolder(strings.TrimPrefix(name, "./"), folder) {
			decisions = append(decisions, name)
		}
	}
	return decisions
}

// fileList is `", ".join(f"`{name}`" for name in files)`.
func fileList(files []string) string {
	quoted := make([]string, len(files))
	for i, name := range files {
		quoted[i] = "`" + name + "`"
	}
	return strings.Join(quoted, ", ")
}

// notRevising refuses add-task and edit-task outside a revision round.
func revising(cell *Cell) bool {
	loop := cell.State.GetOr("loop", int64(0))
	return !pyjson.Equal(loop, int64(0)) && pyjson.Equal(cell.Info.Get("stage"), "building")
}

// CmdAddTask is cmd_add_task: a task added during a revision round.
func CmdAddTask(cell *Cell, args *Args) (int, error) {
	if err := cell.RequireStarted(); err != nil {
		return 0, err
	}
	loop := cell.State.GetOr("loop", int64(0))
	if !revising(cell) {
		return 0, Refuse("Tasks are added only during a revision round. The plan comes from the intent skill; if it is wrong, report a plan defect instead.", "not-revising")
	}
	if decisions := adrFiles(cell, args.File); len(decisions) > 0 {
		return 0, Refuse("A task may not change architecture decision records ("+strings.Join(bHead(decisions, 3), ", ")+"): only people change an ADR.", "adr-files")
	}
	prefix := "R" + pyjson.PyStr(loop) + "-"
	count := 0
	for _, task := range cell.Tasks() {
		id, ok := Key(task, "id").(string)
		if !ok {
			Raise(&ValueError{Msg: "AttributeError: a task's id has no attribute 'startswith'"})
		}
		if strings.HasPrefix(id, prefix) {
			count++
		}
	}
	taskID := fmt.Sprintf("%sT%02d", prefix, count+1)
	text := strings.Join(pyjson.Split(Str(args.Text)), " ")
	if err := CheckTaskIDs(cell, taskID, text, "build.py add-task "+cell.TicketID+" --kind "+args.Kind+" --text \"<text>\""); err != nil {
		return 0, err
	}
	tasks := pyjson.List(Key(cell.State, "tasks"))
	cell.State.Set("tasks", append(tasks, pyjson.M("id", taskID, "kind", args.Kind, "text", text, "ids", bAnyList(SortedSet(IDFindAll(text))),
		"files", bAnyList(SortedSet(args.File)), "status", "pending")))
	plan := pyjson.Join(cell.Root, "plan.md")
	if pyjson.IsFile(plan) {
		body, err := pyjson.ReadText(plan)
		if err != nil {
			return 0, err
		}
		line := "- [ ] " + taskID + " [" + args.Kind + "] " + text
		if len(args.File) > 0 {
			line += " — " + fileList(args.File)
		}
		marker := "\n## File touch map"
		if strings.Contains(body, marker) {
			body = strings.Replace(body, marker, line+"\n"+marker, 1)
		} else {
			body = strings.TrimRight(body, "\n") + "\n" + line + "\n"
		}
		if err := WriteText(plan, body); err != nil {
			return 0, err
		}
	}
	if err := cell.Save(); err != nil {
		return 0, err
	}
	Answer(pyjson.M("status", "ADDED", "task", taskID, "kind", args.Kind), true)
	return 0, nil
}

// SpecIDs is spec_ids(cell): the requirement IDs the ticket's spec holds; ok false (None) when spec.json cannot be read.
func SpecIDs(cell *Cell) (ids []string, ok bool) {
	spec := pyjson.Dict(LoadJSON(pyjson.Join(cell.Root, "spec.json"), nil))
	if spec == nil {
		return nil, false
	}
	var found []string
	for _, key := range []string{"invariants", "functional_requirements", "scenarios"} {
		for _, raw := range pyList(spec.Get(key)) {
			if e := pyjson.Dict(raw); e != nil && pyjson.Truthy(e.Get("id")) {
				found = append(found, pyjson.PyStr(Key(e, "id")))
			}
		}
	}
	return SortedSet(found), true
}

// CheckTaskIDs is check_task_ids(cell, task_id, text, again): a revision task names only requirement IDs the spec has.
func CheckTaskIDs(cell *Cell, taskID, text, again string) error {
	named := SortedSet(IDFindAll(text))
	known, ok := SpecIDs(cell)
	if len(named) == 0 || !ok {
		return nil
	}
	var unknown []string
	for _, item := range named {
		if !bContains(known, item) {
			unknown = append(unknown, item)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	have := "The spec has no requirement IDs, so the task names none. "
	if len(known) > 0 {
		have = "The spec's IDs are: " + strings.Join(known, ", ") + ". "
	}
	return Refuse("The text of "+taskID+" names "+strings.Join(unknown, ", ")+", which the ticket's spec does not have, so nothing was changed. "+
		have+"Write the text again with IDs from the spec: "+again+".", "unknown-requirement-id")
}

// StartedTaskKeys is STARTED_TASK_KEYS.
var StartedTaskKeys = []string{"commit", "first_run", "tests_first_run", "test_run", "files_changed", "started_at"}

var revisionTaskRe = regexp.MustCompile(`\AR` + D + `+-T` + D + `+\n?\z`)

// CmdEditTask is cmd_edit_task: rewrite a revision task that is still pending, before any step was taken on it.
func CmdEditTask(cell *Cell, args *Args) (int, error) {
	if err := cell.RequireStarted(); err != nil {
		return 0, err
	}
	if !revising(cell) {
		return 0, Refuse("Tasks are edited only during a revision round, as they are added. The plan comes from the intent skill; if it is wrong, "+
			"report a plan defect instead.", "not-revising")
	}
	task, err := cell.Task(Str(args.Task))
	if err != nil {
		return 0, err
	}
	id, isString := Key(task, "id").(string)
	if !isString {
		Raise(&ValueError{Msg: "TypeError: expected string or bytes-like object"})
	}
	if !revisionTaskRe.MatchString(id) {
		return 0, Refuse(id+" is a task of the plan, not one added in a revision round, so it is not edited here. If it is wrong, "+
			"report a plan defect; in a revision round, build.py add-task adds the task it needs.", "not-a-revision-task")
	}
	started := pyjson.Equal(task.Get("status"), "done")
	if !started {
		for _, key := range StartedTaskKeys {
			if pyjson.Truthy(task.Get(key)) {
				started = true
				break
			}
		}
	}
	if started {
		what := "a step ran on it"
		if pyjson.Equal(task.Get("status"), "done") {
			what = "done"
		}
		return 0, Refuse(id+" has been worked on already ("+what+"), so its record "+
			"stays as it is. Add a task for what is still needed: build.py add-task "+cell.TicketID+" --kind "+pyjson.PyStr(Key(task, "kind"))+" --text \"<text>\".",
			"task-started")
	}
	var files []string
	if len(args.File) > 0 {
		files = SortedSet(args.File)
	} else {
		files = bStrList(task.Get("files"))
	}
	if decisions := adrFiles(cell, files); len(decisions) > 0 {
		return 0, Refuse("A task may not change architecture decision records ("+strings.Join(bHead(decisions, 3), ", ")+"): only people change an ADR.", "adr-files")
	}
	text := strings.Join(pyjson.Split(Str(args.Text)), " ")
	if text == "" {
		return 0, Refuse("--text is empty. Give "+id+" the text it should have.", "text-empty")
	}
	if err := CheckTaskIDs(cell, id, text, "build.py edit-task "+cell.TicketID+" "+id+" --text \"<text>\""); err != nil {
		return 0, err
	}
	beforeText := task.Get("text")
	beforeFiles := pyList(task.Get("files"))
	ids := bAnyList(SortedSet(IDFindAll(text)))
	task.Update(pyjson.M("text", text, "ids", ids, "files", bAnyList(files)))
	plan := pyjson.Join(cell.Root, "plan.md")
	if pyjson.IsFile(plan) {
		line := "- [ ] " + id + " [" + pyjson.PyStr(Key(task, "kind")) + "] " + text
		if len(files) > 0 {
			line += " — " + fileList(files)
		}
		pattern := regexp.MustCompile(`(?m)^[ \t]*[-*+][ \t]+\[ \][ \t]+` + regexp.QuoteMeta(id) + `[ \t]+\[` + W + `+\][^\n]*$`)
		body, err := pyjson.ReadText(plan)
		if err != nil {
			return 0, err
		}
		if at := pattern.FindStringIndex(body); at != nil {
			body = body[:at[0]] + line + body[at[1]:]
		}
		if err := WriteText(plan, body); err != nil {
			return 0, err
		}
	}
	detail := id + " was rewritten before any step on it: " + pyjson.Dumps(beforeText) + " -> " + pyjson.Dumps(text)
	if !pyjson.Equal(beforeFiles, bAnyList(files)) {
		detail += "; files " + pyjson.PyRepr(beforeFiles) + " -> " + pyjson.PyRepr(bAnyList(files))
	}
	cell.Deviation(Key(task, "id"), "task-edited", detail+".")
	if err := cell.Save(); err != nil {
		return 0, err
	}
	Answer(pyjson.M("status", "EDITED", "task", Key(task, "id"), "kind", Key(task, "kind"), "text", text, "ids", Key(task, "ids"), "files", bAnyList(files)), false)
	return 0, nil
}
