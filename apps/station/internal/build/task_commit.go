package build

// build.py's "try" section after changed_files, up to "commands": committing a task, its scope and secrets gates, taking a
// task, its commit message, and recovering a step that stopped after its commit.

import (
	"os"
	"regexp"
	"strconv"
	"strings"

	"mach/station/internal/adr"
	"mach/station/internal/lifecycle"
	"mach/station/internal/pyjson"
	"mach/station/internal/scan"
	"mach/station/internal/workspace"
)

// Commit is commit(cell, files, message): stage the task's files and commit them; the new HEAD.
func Commit(cell *Cell, files []string, message string) (string, error) {
	if Git(cell.Work(), append([]string{"add", "-A", "--"}, files...)...).ReturnCode != 0 {
		return "", Refuse("git could not stage the task's files.", "git-stage-failed")
	}
	done := Git(cell.Work(), "commit", "-q", "-m", message)
	if done.ReturnCode != 0 {
		said := pyjson.Strip(done.Stderr)
		if said == "" {
			said = pyjson.Strip(done.Stdout)
		}
		return "", Refuse("git commit failed: "+said, "git-commit-failed")
	}
	return pyjson.Strip(Git(cell.Work(), "rev-parse", "HEAD").Stdout), nil
}

func firstN(items []string, n int) []string { return items[:min(n, len(items))] }

// CheckScope is check_scope(cell, task, files, args): a task may change only the files the plan gave it, and never a
// committed test unless it says so. No task changes an architecture decision record, and no override allows it.
func CheckScope(cell *Cell, task *pyjson.Map, files []string, args *Args) error {
	id := pyjson.PyStr(key(task, "id"))
	if len(files) == 0 {
		return Refuse(id+" changed no files. Do the task's work in "+cell.Work()+" first.", "changed-no-files")
	}
	var config []string
	for _, name := range files {
		if workspace.Protected(name) {
			config = append(config, name)
		}
	}
	if len(config) > 0 {
		return Refuse(id+" writes Claude Code configuration ("+strings.Join(firstN(config, 3), ", ")+"), which a ticket's workspace never holds. "+
			"Remove it; a person makes that change outside the factory. No override allows it.", "claude-config")
	}
	folder := AdrFolder(cell)
	var decisions []string
	for _, name := range files {
		if adr.InFolder(name, folder) {
			decisions = append(decisions, name)
		}
	}
	if len(decisions) > 0 {
		return Refuse(id+" changes architecture decision records ("+strings.Join(firstN(decisions, 3), ", ")+"). Only people change an ADR, by pull request; "+
			"no override allows it. Undo those changes. If the code cannot follow an ADR, stop and report it.", "adr-files")
	}
	if lane := laneName(cell); lane != "" {
		other := map[string]bool{}
		for _, name := range needForeignFiles(cell) {
			other[name] = true
		}
		var foreign []string
		for _, name := range files {
			if other[name] {
				foreign = append(foreign, name)
			}
		}
		foreign = sortedUnique(foreign)
		if len(foreign) > 0 {
			return Refuse(id+" is in lane "+lane+" but changes files the plan gives another lane: "+strings.Join(firstN(foreign, 5), ", ")+". "+
				"Lanes are built at the same time from the same starting point, so a lane never changes another lane's file, and "+
				"no override allows it (neither --allow-extra nor --amend-test). Undo those changes. If this lane cannot be built "+
				"without them, the plan's claim that its lanes are independent is wrong for it. Hand the lane's remaining tasks back "+
				"to the ticket's builder, who builds them one at a time after the join and may change any file their plan gives them: "+
				"build.py hand-back "+cell.TicketID+" --lane "+lane+" --reason \"<which file, and why>\". This lane's committed "+
				"work is kept and lands at the join. Report it too, naming the file, so the plan is put right.", "lane-scope")
		}
	}
	kind := pyjson.PyStr(key(task, "kind"))
	var frozen []string
	if kind != "test" {
		committed := map[string]bool{}
		for _, name := range stringsOf(cell.State.GetOr("test_files", []any{})) {
			committed[name] = true
		}
		for _, name := range files {
			if committed[name] {
				frozen = append(frozen, name)
			}
		}
		frozen = sortedUnique(frozen)
	}
	if len(frozen) > 0 {
		if !Given(args.AmendTest) {
			return Refuse(id+" is a ["+kind+"] task but it changes tests that are already committed: "+strings.Join(frozen, ", ")+". "+
				"Make the code satisfy the tests, not the reverse. If a test is genuinely wrong, rerun with --amend-test \"<why>\"; the reason goes to the reviewers.",
				"frozen-tests")
		}
		cell.Deviation(key(task, "id"), "test-amended", strings.Join(frozen, ", ")+": "+*args.AmendTest)
	}
	allowed := map[string]bool{}
	for _, name := range stringsOf(orNil(task.Get("files"))) {
		allowed[name] = true
	}
	installed := needInstalledFiles(task) // what build.py install changed for this task needs no reason
	var extra []string
	for _, name := range files {
		if len(allowed) > 0 && !allowed[name] && !installed[name] && !inList(frozen, name) {
			extra = append(extra, name)
		}
	}
	if len(extra) > 0 {
		if !Given(args.AllowExtra) {
			return Refuse(id+" changed files the plan did not give it: "+strings.Join(extra, ", ")+". Its files are: "+strings.Join(sortedKeys(allowed), ", ")+". "+
				"Undo the extra changes, or if they are truly needed rerun with --allow-extra \"<why>\"; the reason goes to the reviewers.", "scope")
		}
		cell.Deviation(key(task, "id"), "files-outside-plan", strings.Join(extra, ", ")+": "+*args.AllowExtra)
	}
	return CheckSecrets(cell, task, files, args)
}

// PendingDiff is pending_diff(cell, files): what is about to be committed, as a diff against HEAD: tracked files from git,
// new files as wholly added.
func PendingDiff(cell *Cell, files []string) string {
	tracked := map[string]bool{}
	if len(files) > 0 {
		for _, name := range pyjson.Splitlines(Git(cell.Work(), append([]string{"ls-files", "--"}, files...)...).Stdout) {
			tracked[name] = true
		}
	}
	var parts []string
	for _, name := range files {
		path := pyjson.Join(cell.Work(), name)
		if tracked[name] {
			parts = append(parts, Git(cell.Work(), "diff", "--unified=0", "--no-color", "--no-ext-diff", "HEAD", "--", name).Stdout)
			continue
		}
		info, err := os.Lstat(path)
		if !pyjson.IsFile(path) || (err == nil && info.Mode()&os.ModeSymlink != 0) {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if len(data) > 4_000_000 {
			data = data[:4_000_000]
		}
		if strings.Contains(string(data), "\x00") {
			continue
		}
		lines := pyjson.Splitlines(pyjson.DecodeReplace(data))
		var b strings.Builder
		b.WriteString("diff --git a/" + name + " b/" + name + "\nnew file mode 100644\n--- /dev/null\n+++ b/" + name + "\n@@ -0,0 +1," + strconv.Itoa(len(lines)) + " @@\n")
		for _, line := range lines {
			b.WriteString("+" + line + "\n")
		}
		parts = append(parts, b.String())
	}
	return strings.Join(parts, "")
}

// CheckSecrets is check_secrets(cell, task, files, args): no secret enters the branch. A candidate refuses the step unless
// the builder records why it is not a secret (--not-a-secret).
func CheckSecrets(cell *Cell, task *pyjson.Map, files []string, args *Args) error {
	if len(files) == 0 || !ScanEnabled(cell.Config) {
		return nil
	}
	found := scan.Secrets(PendingDiff(cell, files))
	candidates := pyList(key(found, "candidates"))
	if len(candidates) == 0 {
		return nil
	}
	var places []string
	for _, raw := range candidates[:min(10, len(candidates))] {
		item := OrEmpty(raw)
		places = append(places, pyjson.PyStr(key(item, "file"))+":"+pyjson.PyStr(key(item, "line"))+" ("+pyjson.PyStr(key(item, "kind"))+")")
	}
	placesText := strings.Join(places, "; ")
	if total, _ := numOf(key(found, "total")); total > 10 {
		placesText += "; and " + pyjson.PyStr(pyAdd(key(found, "total"), int64(-10))) + " more"
	}
	if !Given(args.NotASecret) {
		return Refuse(pyjson.PyStr(key(task, "id"))+": what is about to be committed looks like it holds a secret: "+placesText+". Nothing was committed. "+SecretRemedy,
			"secret-candidate")
	}
	reason := *args.NotASecret
	if len(scan.SecretsInText(reason)) > 0 {
		return Refuse("--not-a-secret: the reason itself looks like it holds a secret. Say why in words; never quote the value.", "secret-in-reason")
	}
	cell.Deviation(key(task, "id"), "not-a-secret", placesText+": "+reason)
	kept := []any{}
	for _, raw := range candidates {
		item := OrEmpty(raw)
		kept = append(kept, pyjson.M("file", key(item, "file"), "line", key(item, "line"), "kind", key(item, "kind")))
	}
	deviations := pyList(cell.State.Get("deviations"))
	OrEmpty(deviations[len(deviations)-1]).Set("candidates", kept)
	return nil
}

// Take is take(cell, task_id, step): the task a red, green or done step works on, refused out of order or with the wrong
// step; the checkout set up again first when it is due.
func Take(cell *Cell, taskID, step string) (*pyjson.Map, error) {
	if err := cell.RequireStarted(); err != nil {
		return nil, err
	}
	if pyjson.Equal(cell.Info.Get("stage"), "built") {
		return nil, Refuse("This ticket is already built. Start a revision round with 'revise' if review sent it back.", "wrong-stage")
	}
	task, err := cell.Task(taskID)
	if err != nil {
		return nil, err
	}
	if pyjson.Equal(key(task, "status"), "done") {
		return nil, Refuse(taskID+" is already done.", "task-already-done")
	}
	if first := cell.NextTask(); pyjson.Truthy(first) && !pyjson.Equal(key(first, "id"), taskID) {
		return nil, Refuse("Tasks are done in plan order. The next task is "+pyjson.PyStr(key(first, "id"))+" ["+pyjson.PyStr(key(first, "kind"))+"], not "+taskID+".", "plan-order")
	}
	kind := pyjson.PyStr(key(task, "kind"))
	want, ok := StepFor[kind]
	if !ok {
		Raise(&ValueError{Msg: "KeyError: " + pyjson.PyRepr(key(task, "kind"))})
	}
	if want != step {
		return nil, Refuse(taskID+" is a ["+kind+"] task: complete it with '"+want+"', not '"+step+"'.", "wrong-step")
	}
	if _, err := EnsureSetup(cell, true, false, false); err != nil { // the task may have changed a manifest or lockfile
		return nil, err
	}
	return task, nil
}

// taskIDListRe is task_message's r"\s*\((?:(?:(?:FR|INV|AC)-\d+|(?i:after)\s+(?:R\d+-)?T\d+)[,\s]*)+\)\s*$": the trailing ID
// list. Its `\s*$` takes a final newline too, so it is `\s*\z`.
var taskIDListRe = regexp.MustCompile(S + `*\((?:(?:(?:FR|INV|AC)-` + D + `+|(?i:after)` + S + `+(?:R` + D + `+-)?T` + D + `+)[,` + pyjson.SpaceClass + `]*)+\)` + S + `*\z`)

// TaskMessage is task_message(cell, task): the commit message this station gives a task's commit.
func TaskMessage(cell *Cell, task *pyjson.Map) string {
	text, ok := key(task, "text").(string)
	if !ok {
		Raise(&ValueError{Msg: "AttributeError: a task's text is not a string"})
	}
	summary := taskIDListRe.ReplaceAllLiteralString(strings.ReplaceAll(text, "`", ""), "")
	summary = strings.TrimRight(pyjson.Slice(strings.Join(pyjson.Split(summary), " "), 0, 64), " —-,;:")
	scope := cell.Info.Get("slice_id")
	if !pyjson.Truthy(scope) {
		scope = cell.TicketID
	}
	kind := pyjson.PyStr(key(task, "kind"))
	prefix, ok := CommitPrefix[kind]
	if !ok {
		Raise(&ValueError{Msg: "KeyError: " + pyjson.PyRepr(kind)})
	}
	return prefix + "(" + pyjson.PyStr(scope) + "): " + pyjson.PyStr(key(task, "id")) + " " + summary + " [" + cell.TicketID + "]"
}

// RecordedCommits is recorded_commits(cell): the commits this checkout's chain is recorded at, and, for a lane, the one its
// chain ends at now ("" for None).
func RecordedCommits(cell *Cell) (map[string]bool, string) {
	found := map[string]bool{}
	add := func(v any) {
		if s, ok := v.(string); ok {
			found[s] = true
		}
	}
	add(cell.State.Get("baseline"))
	add(cell.State.Get("fork"))
	last := ""
	lane := laneName(cell) != ""
	if lane {
		last, _ = cell.State.Get("fork").(string)
	}
	for _, raw := range pyList(cell.State.Get("tasks")) {
		task := OrEmpty(raw)
		for _, k := range []string{"commit", "lane_commit"} {
			if pyjson.Truthy(task.Get(k)) {
				add(task.Get(k))
			}
		}
		if lane && pyjson.Equal(task.Get("status"), "done") && pyjson.Truthy(task.Get("commit")) {
			last, _ = task.Get("commit").(string)
		}
	}
	for _, raw := range pyList(cell.State.Get("main_merges")) {
		if item := pyjson.Dict(raw); item != nil {
			add(item.Get("merge_commit"))
		}
	}
	join := pyjson.NewMap()
	if lanes := pyjson.Dict(cell.State.Get("lanes")); lanes != nil {
		join = OrEmpty(OrEmpty(lanes).Get("join"))
	}
	add(join.Get("tip"))
	add(join.Get("base"))
	add(join.Get("fork"))
	return found, last
}

// RecoverInterrupted is recover_interrupted(cell, step): a step killed after its commit and before its state was written
// left the commit on the branch and the task pending. When HEAD is exactly one commit past the recorded chain and that
// commit is this station's own commit for the next task, the task is recorded as done at it. The task recovered, or nil.
func RecoverInterrupted(cell *Cell, step string) (*pyjson.Map, error) {
	if !pyjson.Truthy(cell.State.Get("tasks")) || !pyjson.IsDir(cell.Work()) {
		return nil, nil
	}
	task := cell.NextTask()
	if task == nil {
		return nil, nil
	}
	head := pyjson.Strip(Git(cell.Work(), "rev-parse", "--verify", "-q", "HEAD").Stdout)
	known, last := RecordedCommits(cell)
	if head == "" || known[head] {
		return nil, nil
	}
	fields := pyjson.Split(Git(cell.Work(), "rev-list", "--parents", "-n", "1", head).Stdout)
	var parents []string
	if len(fields) > 1 {
		parents = fields[1:]
	}
	if len(parents) != 1 {
		return nil, nil
	}
	if laneName(cell) != "" {
		if parents[0] != last {
			return nil, nil
		}
	} else if !known[parents[0]] {
		return nil, nil
	}
	if pyjson.Strip(Git(cell.Work(), "log", "-1", "--format=%B", head).Stdout) != TaskMessage(cell, task) {
		return nil, nil
	}
	var files []string
	for _, name := range pyjson.Splitlines(Git(cell.Work(), "diff-tree", "--no-commit-id", "--name-only", "-r", "--no-renames", head).Stdout) {
		if name != "" {
			files = append(files, name)
		}
	}
	files = sortStrings(files)
	allowed := map[string]bool{}
	for _, name := range stringsOf(orNil(task.Get("files"))) {
		allowed[name] = true
	}
	foreign := map[string]bool{}
	if laneName(cell) != "" {
		for _, name := range needForeignFiles(cell) {
			foreign[name] = true
		}
	}
	if len(files) == 0 {
		return nil, nil
	}
	for _, name := range files {
		if (len(allowed) > 0 && !allowed[name]) || foreign[name] {
			return nil, nil
		}
	}
	at := NowISO()
	task.Update(pyjson.M("status", "done", "commit", head, "files_changed", anyStrings(files), "at", at, "loop", cell.State.GetOr("loop", int64(0)),
		"note", "Recovered: the step committed this task's work and stopped before recording it; recorded at that commit.",
		"recovered", pyjson.M("at", at, "commit", head)))
	if lane := laneName(cell); lane != "" {
		task.Update(pyjson.M("lane", lane, "lane_commit", head, "ran_on", head))
	}
	id := pyjson.PyStr(key(task, "id"))
	switch key(task, "kind") {
	case "test":
		cell.State.Set("test_files", anyStrings(sortedUnique(append(stringsOf(orNil(cell.State.Get("test_files"))), files...))))
		cell.State.Set("suite", "red")
	case "impl":
		cell.State.Set("suite", "green")
	}
	cell.Deviation(key(task, "id"), "step-recovered",
		id+" was committed ("+pyjson.Slice(head, 0, 10)+") by a step that stopped before it recorded the task; the station found its own "+
			"commit, one past the recorded chain, with this task's message and only this task's files, and recorded the task as "+
			"done at it. Its test run was not recorded.")
	deviations := pyList(cell.State.Get("deviations"))
	withLane(cell, OrEmpty(deviations[len(deviations)-1]).Update(pyjson.M("commit", head, "by", "build station")))
	if err := cell.Tick(id); err != nil {
		return nil, err
	}
	if err := cell.Save(); err != nil {
		return nil, err
	}
	Telemetry(cell.Root, "gate.evaluated", "build", func() any {
		return withLane(cell, pyjson.M("gate", "build."+step, "outcome", "pass", "reason_code", "step-recovered", "overridden_by_reason", false, "task", key(task, "id")))
	})
	Telemetry(cell.Root, "build.task_completed", "build", func() any {
		return TaskCompleted(cell, task, stepOf(task), nil, lifecycle.Short(head))
	})
	return task, nil
}

// stepOf is STEP_FOR[task["kind"]] (a KeyError raised for a kind it does not know).
func stepOf(task *pyjson.Map) string {
	step, ok := StepFor[pyjson.PyStr(key(task, "kind"))]
	if !ok {
		Raise(&ValueError{Msg: "KeyError: " + pyjson.PyRepr(key(task, "kind"))})
	}
	return step
}

// ReachedByRecovery is reached_by_recovery(cell, task_id, step): before a step, recover an interrupted earlier step (a
// lane did so when it was opened for this command). The task, when it is the one this step was asked for.
func ReachedByRecovery(cell *Cell, taskID, step string) (*pyjson.Map, error) {
	var found *pyjson.Map
	if isLane(cell) {
		found = cell.Recovered
	} else if pyjson.Truthy(cell.State.Get("tasks")) && pyjson.Equal(cell.Info.Get("stage"), "building") {
		var err error
		if found, err = RecoverInterrupted(cell, step); err != nil {
			return nil, err
		}
	}
	if found != nil && pyjson.Equal(found.Get("id"), taskID) {
		return found, nil
	}
	return nil, nil
}

// nextWords is the "next" of a step's answer: the next task, or the all-done hint.
func nextWords(cell *Cell) string {
	if following := cell.NextTask(); following != nil {
		return pyjson.PyStr(key(following, "id")) + " [" + pyjson.PyStr(key(following, "kind")) + "]"
	}
	return cell.AllDoneHint()
}

// RecoveredAnswer is recovered_answer(cell, task): the answer to a step run again on a task its interrupted run had
// already committed.
func RecoveredAnswer(cell *Cell, task *pyjson.Map) int {
	Answer(pyjson.M("status", "DONE", "task", key(task, "id"), "commit", pyjson.Slice(pyjson.PyStr(task.Get("commit")), 0, 10), "recovered", true,
		"note", task.Get("note"), "suite", cell.State.Get("suite"), "next", nextWords(cell)), true)
	return 0
}

// Complete is complete(cell, task, files, result, note): commit the task, record it done, and answer. result may be nil.
func Complete(cell *Cell, task *pyjson.Map, files []string, result *pyjson.Map, note string) error {
	sha, err := Commit(cell, files, TaskMessage(cell, task))
	if err != nil {
		return err
	}
	task.Update(pyjson.M("status", "done", "commit", sha, "files_changed", anyStrings(files), "note", note, "at", NowISO(), "loop", cell.State.GetOr("loop", int64(0))))
	if pyjson.Truthy(result) {
		scope := result.GetOr("scope", "whole suite")
		var command any
		if pyjson.Equal(scope, "whole suite") {
			command = result.Get("command")
		}
		task.Set("test_run", pyjson.M("exit_code", key(result, "exit_code"), "seconds", key(result, "seconds"), "scope", scope, "command", command))
	}
	if lane := laneName(cell); lane != "" {
		// The lane commit is exactly the tree this task's test run saw: the station commits what it ran the tests on.
		task.Update(pyjson.M("lane", lane, "lane_commit", sha, "ran_on", sha))
	}
	if err := cell.Tick(pyjson.PyStr(key(task, "id"))); err != nil {
		return err
	}
	if err := cell.Save(); err != nil {
		return err
	}
	cell.ReportOverrides(key(task, "id"))
	Telemetry(cell.Root, "build.task_completed", "build", func() any {
		return TaskCompleted(cell, task, stepOf(task), task.Get("first_run"), lifecycle.Short(sha))
	})
	Answer(pyjson.M("status", "DONE", "task", key(task, "id"), "commit", pyjson.Slice(sha, 0, 10), "note", note, "suite", key(cell.State, "suite"),
		"next", nextWords(cell)), true)
	return nil
}

// TaskCompleted is task_completed(cell, task, step, first_run, commit): the build.task_completed record.
func TaskCompleted(cell *Cell, task *pyjson.Map, step string, firstRun, commit any) *pyjson.Map {
	data := pyjson.M("task", key(task, "id"), "kind", key(task, "kind"), "step", step, "first_run", firstRun, "suite", cell.State.Get("suite"), "commit", commit)
	return withLane(cell, data)
}
