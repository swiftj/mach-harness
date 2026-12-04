package build

// build.py from failure_excerpt to done_step: the red, green and done steps.

import (
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"mach/station/internal/pyjson"
)

// FailureExcerpt is failure_excerpt(output, stems): the part of a failing run that concerns the test just written.
func FailureExcerpt(output string, stems []string) string {
	least := -1
	for _, stem := range stems {
		if stem == "" {
			continue
		}
		if i := strings.Index(output, stem); i >= 0 {
			at := utf8.RuneCountInString(output[:i]) // str.find counts code points
			if least < 0 || at < least {
				least = at
			}
		}
	}
	if least < 0 {
		return bLast(pyjson.Strip(output), 600)
	}
	start := max(0, least-200)
	return pyjson.Strip(pyjson.Slice(output, start, start+800))
}

// stems is [Path(name).stem for name in files].
func stems(files []string) []string {
	out := make([]string, len(files))
	for i, name := range files {
		out[i] = bPathStem(name)
	}
	return out
}

// testFilesWith is sorted(set(cell.state.get("test_files", [])) | set(files)).
func testFilesWith(cell *Cell, files []string) []any {
	all := append(bStrList(cell.State.GetOr("test_files", []any{})), files...)
	return bAnyList(SortedSet(all))
}

// CmdRed is cmd_red: a [test] task's new test, seen failing.
func CmdRed(cell *Cell, args *Args) (int, error) {
	taskID := Str(args.Task)
	cell, err := needRoute(cell, taskID, Str(args.Holder), "red")
	if err != nil {
		return 0, err
	}
	recovered, err := needReachedByRecovery(cell, taskID, "red")
	if err != nil {
		return 0, err
	}
	if recovered != nil {
		return needRecoveredAnswer(cell, recovered)
	}
	task, err := needTake(cell, taskID, "red")
	if err != nil {
		return 0, err
	}
	files := needChangedFiles(cell)
	id := pyjson.PyStr(Key(task, "id"))
	if Given(args.WrittenEarly) {
		// An earlier task committed this task's test along with its own. Nothing is left to write; record the slip for the reviewers.
		if len(files) > 0 {
			return 0, Refuse("--written-early is for a test that is already committed, but "+id+" has uncommitted changes: "+strings.Join(files, ", ")+".", "written-early-has-changes")
		}
		if !pyjson.Truthy(cell.State.Get("test_files")) {
			return 0, Refuse("--written-early needs an earlier committed test; none has been committed yet.", "written-early-no-test")
		}
		cell.Deviation(Key(task, "id"), "test-written-early", *args.WrittenEarly)
		task.Update(pyjson.M("status", "done", "commit", nil, "files_changed", []any{}, "first_run", "not-run", "at", NowISO(),
			"loop", cell.State.GetOr("loop", int64(0)), "note", "No change: its test was committed by an earlier task. "+*args.WrittenEarly))
		return finishWithoutCommit(cell, task, "red", "not-run")
	}
	if err := needCheckScope(cell, task, files, args); err != nil {
		return 0, err
	}
	if pyjson.Truthy(task.Get("ids")) && !pyjson.Truthy(cell.State.Get("hardening")) {
		// The finish check needs every spec ID named by a test. Checked here too, while this test can still be edited.
		ids := bStrList(task.Get("ids"))
		missing, respelled, err := UnnamedIDs(cell, ids, append(bStrList(cell.State.GetOr("test_files", []any{})), files...))
		if err != nil {
			return 0, err
		}
		if len(missing) > 0 {
			also := ""
			if len(respelled) > 0 {
				also = " (found in another spelling: " + strings.Join(respelled, ", ") + ")"
			}
			return 0, Refuse(id+": the plan gives this test "+strings.Join(ids, ", ")+", but no test names "+strings.Join(missing, ", ")+
				also+". "+IDSpelling+" Add it to the test you just wrote, then run this step again.", "red-ids-not-named")
		}
	}
	// A test task asks one thing: does the new test fail? Where this cell has checked that a test file can be run on its own,
	// only the new test files are run.
	mine, err := needRunThisTasksTests(cell, files)
	if err != nil {
		return 0, err
	}
	if mine != nil {
		needCountFocused(cell, Key(mine, "seconds"))
		failed, passed := pyList(Key(mine, "failed")), pyList(Key(mine, "passed"))
		task.Set("tests_first_run", pyjson.M("failed", Key(mine, "failed"), "passed", Key(mine, "passed")))
		output := pyjson.PyStr(Key(mine, "output"))
		exit := 0
		if pyjson.Truthy(Key(mine, "failed")) {
			exit = 1
		}
		result := pyjson.M("exit_code", exit, "seconds", Key(mine, "seconds"), "passed", !pyjson.Truthy(Key(mine, "failed")), "output", Key(mine, "output"),
			"output_tail", OutputExcerpt(output, ExcerptLimit), "scope", "new tests only", "one_at_a_time", true)
		note := "Seen failing before the implementation."
		if pyjson.Truthy(Key(mine, "passed")) {
			shown := make([]string, 0, 8)
			for _, name := range bHead(passed, 8) {
				shown = append(shown, pyjson.PyStr(name))
			}
			names := strings.Join(shown, ", ")
			if len(passed) > 8 {
				names += " and " + strconv.Itoa(len(passed)-8) + " more"
			}
			if !Given(args.Covered) {
				return 0, Refuse(id+": "+strconv.Itoa(len(passed))+" of this task's "+strconv.Itoa(len(passed)+len(failed))+" new test(s) already pass before any code is written "+
					"("+names+"), so they were never seen failing. Either they do not exercise new behavior, or earlier work already satisfies them. If earlier "+
					"work satisfies them, rerun with --covered \"<which task and why>\"; the reviewers are told.", "red-before-green")
			}
			cell.Deviation(Key(task, "id"), "test-passed-first-run", *args.Covered+" (passing on first run: "+names+")")
			if !pyjson.Truthy(Key(mine, "failed")) {
				note = "Passed on its first run: " + *args.Covered
			} else {
				note = strconv.Itoa(len(failed)) + " seen failing; " + strconv.Itoa(len(passed)) + " passed on first run: " + *args.Covered
			}
		} else if Given(args.Covered) {
			note += " (--covered was given but not needed: every new test fails, so nothing was recorded for it.)"
		}
		if pyjson.Truthy(Key(mine, "failed")) {
			cell.State.Set("suite", "red")
		}
		cell.State.Set("test_files", testFilesWith(cell, files))
		if pyjson.Truthy(Key(mine, "failed")) {
			task.Set("first_run", "fail")
			task.Set("failure_tail", FailureExcerpt(output, stems(files)))
		} else {
			task.Set("first_run", "pass")
			task.Set("failure_tail", "")
		}
		return 0, needComplete(cell, task, files, result, note)
	}
	// Every runner whose single-file run this build trusts: only the new test files. A pass alone, or no trusted run, falls back
	// to the whole suite, judged exactly as before.
	alone, _ := needFocusedPlan(cell, files, true)
	var result *pyjson.Map
	if len(alone) > 0 {
		if result, err = needRunFocused(cell, alone, true); err != nil {
			return 0, err
		}
		result.Set("scope", needScopeNew)
		if pyjson.Equal(Key(result, "exit_code"), 124) {
			return 0, Refuse(id+": "+needLimitWords(cell, result, "run this step again", "the run of the new tests"), needLimitCode)
		}
		if pyjson.Truthy(Key(result, "passed")) {
			result = nil
		}
	}
	if result == nil {
		if result, err = RunTests(cell); err != nil {
			return 0, err
		}
		result.Set("scope", needScopeWhole)
		if pyjson.Equal(Key(result, "exit_code"), 124) {
			return 0, Refuse(id+": "+needLimitWords(cell, result, "run this step again", "the whole suite"), needLimitCode)
		}
	}
	note := "Seen failing before the implementation."
	output := pyjson.PyStr(Key(result, "output"))
	if pyjson.Truthy(Key(result, "passed")) {
		if !Given(args.Covered) {
			return 0, Refuse(id+": the suite passes with the new test, so the test was never seen failing. Either it does not exercise new behavior "+
				"(check that it runs and asserts what the task says), or earlier work already satisfies it. If earlier work satisfies it, "+
				"rerun with --covered \"<which task and why>\"; the reviewers are told.", "red-before-green")
		}
		cell.Deviation(Key(task, "id"), "test-passed-first-run", *args.Covered)
		note = "Passed on its first run: " + *args.Covered
	} else {
		// A red only counts if the new test took part in it.
		var named []string
		for _, name := range files {
			if stem := bPathStem(name); bPathSuffix(name) != "" && stem != "__init__" && stem != "conftest" {
				named = append(named, stem)
			}
		}
		named = SortedSet(named)
		mentioned := false
		for _, stem := range named {
			if strings.Contains(output, stem) {
				mentioned = true
				break
			}
		}
		if len(named) > 0 && !mentioned {
			if !Given(args.UnrelatedFailure) {
				return 0, Refuse(id+": the suite fails, but its output never mentions the test you wrote ("+strings.Join(named, ", ")+"), so it may be failing before it "+
					"reaches that test: a wrong test command, a folder the runner cannot load, or an unrelated error. Read the output below. If the test "+
					"command is wrong, give the right one and run this step again ("+SetCommandsHint(cell.TicketID)+"); the test you wrote is kept. "+
					"If the project's layout is wrong, that is a plan defect to report. If the failure really is your test's, rerun with "+
					"--unrelated-failure \"<how you know>\"; the reviewers are told.\n"+pyjson.PyStr(Key(result, "output_tail")), "red-attribution")
			}
			cell.Deviation(Key(task, "id"), "red-not-attributed", *args.UnrelatedFailure)
		}
		cell.State.Set("suite", "red")
	}
	cell.State.Set("test_files", testFilesWith(cell, files))
	if pyjson.Truthy(Key(result, "passed")) {
		task.Set("first_run", "pass")
		task.Set("failure_tail", "")
	} else {
		task.Set("first_run", "fail")
		task.Set("failure_tail", FailureExcerpt(output, stems(files)))
	}
	return 0, needComplete(cell, task, files, result, note)
}

// finishWithoutCommit is the end both --written-early and --already-done share: the task done with no commit, ticked, saved,
// reported, and the DONE answer.
func finishWithoutCommit(cell *Cell, task *pyjson.Map, step string, firstRun any) (int, error) {
	if cell.Lane != nil {
		task.Set("lane", *cell.Lane)
	}
	if err := cell.Tick(pyjson.PyStr(Key(task, "id"))); err != nil {
		return 0, err
	}
	if err := cell.Save(); err != nil {
		return 0, err
	}
	cell.ReportOverrides(Key(task, "id"))
	Telemetry(cell.Root, "build.task_completed", "build", func() any { return needTaskCompleted(cell, task, step, firstRun, "") })
	following := cell.NextTask()
	var next any
	if following != nil {
		next = pyjson.PyStr(Key(following, "id")) + " [" + pyjson.PyStr(Key(following, "kind")) + "]"
	} else {
		next = cell.AllDoneHint()
	}
	Answer(pyjson.M("status", "DONE", "task", Key(task, "id"), "commit", nil, "note", Key(task, "note"), "suite", Key(cell.State, "suite"), "next", next), true)
	return 0, nil
}

// UnnamedIDs is unnamed_ids(cell, wanted, names): the spec IDs among wanted that none of the given test files names exactly
// as the spec writes them, and, of those, the ones that appear in another spelling (fr02, FR_02, ac01).
func UnnamedIDs(cell *Cell, wanted, names []string) (missing, respelled []string, err error) {
	var text strings.Builder
	for _, name := range SortedSet(names) {
		path := pyjson.Join(cell.Work(), name)
		if !pyjson.IsFile(path) {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, err
		}
		text.WriteString(pyjson.UniversalNewlines(pyjson.DecodeReplace(data)))
	}
	all := text.String()
	missing, respelled = []string{}, []string{}
	for _, identifier := range wanted {
		if !bWordSearch(all, identifier) {
			missing = append(missing, identifier)
		}
	}
	for _, identifier := range missing {
		if respelledSearch(all, identifier) {
			respelled = append(respelled, identifier)
		}
	}
	return missing, respelled, nil
}

// respelledSearch is re.search(rf"(?<![A-Za-z0-9]){prefix}[-_ ]?{number}(?![0-9])", text, re.IGNORECASE), where prefix and
// number are the ID's parts either side of its first hyphen. Go's regexp has no look-around, so the match is tried by hand at
// every place, the parts compared as literals (as they are for every ID the plan and spec use: letters and digits).
func respelledSearch(text, identifier string) bool {
	parts := strings.Split(identifier, "-")
	if len(parts) < 2 {
		Raise(&ValueError{Msg: "IndexError: list index out of range"})
	}
	prefix, number := []rune(parts[0]), []rune(parts[1])
	runes := []rune(text)
	matchAt := func(at int, part []rune) bool {
		if at+len(part) > len(runes) {
			return false
		}
		for i, r := range part {
			if !bFoldEqual(runes[at+i], r) {
				return false
			}
		}
		return true
	}
	for start := 0; start <= len(runes); start++ {
		if start > 0 && bAlnumCI(runes[start-1]) {
			continue
		}
		if !matchAt(start, prefix) {
			continue
		}
		after := start + len(prefix)
		var tries []int
		if after < len(runes) && strings.ContainsRune("-_ ", runes[after]) {
			tries = append(tries, after+1)
		}
		tries = append(tries, after)
		for _, at := range tries {
			if !matchAt(at, number) {
				continue
			}
			end := at + len(number)
			if end < len(runes) && runes[end] >= '0' && runes[end] <= '9' {
				continue
			}
			return true
		}
	}
	return false
}

// IDSpelling is ID_SPELLING.
const IDSpelling = "Write each ID exactly as the spec does, with its capitals and hyphen (FR-02, not fr02 or FR_02), in the test's docstring or a comment: " +
	"a function name cannot hold a hyphen, so an ID in a name alone is not counted."

// CommittedText is committed_text(cell, names): the committed (HEAD) contents of the given files, joined.
func CommittedText(cell *Cell, names []string) string {
	var parts []string
	for _, name := range names {
		shown := Git(cell.Work(), "show", "HEAD:"+name)
		if shown.ReturnCode == 0 {
			parts = append(parts, shown.Stdout)
		}
	}
	return strings.Join(parts, "\n")
}

// GreenAlreadyDone is green_already_done(cell, task, files, reason): an [impl] task whose code an earlier task already wrote.
func GreenAlreadyDone(cell *Cell, task *pyjson.Map, files []string, reason string) (int, error) {
	id := pyjson.PyStr(Key(task, "id"))
	if len(files) > 0 {
		return 0, Refuse("--already-done is for an [impl] task that has nothing left to change, but "+id+" has uncommitted changes: "+
			strings.Join(files, ", ")+". Complete it with 'green' without the flag.", "already-done-has-changes")
	}
	ids := bStrList(task.Get("ids"))
	if addedBy := task.Get("added_by"); len(ids) == 0 && !pyjson.Equal(addedBy, "join") && !pyjson.Equal(addedBy, "set-commands") {
		return 0, Refuse("--already-done needs the plan to give "+id+" the spec IDs it implements, so that their tests can be checked; "+
			"it gives none. Do the task's work, or report a plan defect.", "already-done-no-ids")
	}
	tests := CommittedText(cell, bStrList(cell.State.GetOr("test_files", []any{})))
	var untested []string
	for _, identifier := range ids {
		if !bWordSearch(tests, identifier) {
			untested = append(untested, identifier)
		}
	}
	if len(untested) > 0 {
		return 0, Refuse("--already-done is accepted only when committed tests already name every ID "+id+" carries; none names "+
			strings.Join(untested, ", ")+". The work is not proven done: do the task's work.", "already-done-not-covered")
	}
	result, err := needJudgeStep(cell, "green", task, files)
	if err != nil {
		return 0, err
	}
	if !pyjson.Truthy(Key(result, "passed")) {
		return 0, Refuse(id+": "+needJudgedWords(result, "the suite does not pass", "the ticket's tests do not pass")+", so the task is "+
			"not already done."+bStrOr(result.Get("since_words"))+"\n"+pyjson.PyStr(Key(result, "output_tail")), "suite-red")
	}
	cell.State.Set("suite", "green")
	cell.Deviation(Key(task, "id"), "impl-already-done", reason)
	task.Update(pyjson.M("status", "done", "commit", nil, "files_changed", []any{}, "at", NowISO(), "loop", cell.State.GetOr("loop", int64(0)),
		"test_run", pyjson.M("exit_code", Key(result, "exit_code"), "seconds", Key(result, "seconds"), "scope", Key(result, "scope")),
		"note", "No change: an earlier task already implemented it; "+needJudgedWords(result, "suite green. ", "the ticket's tests pass. ")+
			reason+needFlakyWords(result)+needHeavyWords(result)))
	return finishWithoutCommit(cell, task, "green", nil)
}

// CmdGreen is cmd_green: an [impl] task's change, with the tests passing.
func CmdGreen(cell *Cell, args *Args) (int, error) {
	return stepWithAttempts(cell, args, "green", GreenStep)
}

// CmdDone is cmd_done: a [contract], [refactor] or [docs] task's change.
func CmdDone(cell *Cell, args *Args) (int, error) {
	return stepWithAttempts(cell, args, "done", DoneStep)
}

// stepWithAttempts is cmd_green's and cmd_done's shared shape: route, recovery, take, then the step, a refusal counted on the
// task (refused_attempt).
func stepWithAttempts(cell *Cell, args *Args, step string, run func(cell *Cell, task *pyjson.Map, args *Args) (int, error)) (int, error) {
	taskID := Str(args.Task)
	cell, err := needRoute(cell, taskID, Str(args.Holder), step)
	if err != nil {
		return 0, err
	}
	recovered, err := needReachedByRecovery(cell, taskID, step)
	if err != nil {
		return 0, err
	}
	if recovered != nil {
		return needRecoveredAnswer(cell, recovered)
	}
	task, err := needTake(cell, taskID, step)
	if err != nil {
		return 0, err
	}
	code, err := run(cell, task, args)
	if refusal, ok := AsBuildError(err); ok {
		return 0, needRefusedAttempt(cell, task, refusal)
	}
	return code, err
}

// GreenStep is green_step(cell, task, args).
func GreenStep(cell *Cell, task *pyjson.Map, args *Args) (int, error) {
	files := needChangedFiles(cell)
	if Given(args.AlreadyDone) {
		return GreenAlreadyDone(cell, task, files, *args.AlreadyDone)
	}
	if err := needCheckScope(cell, task, files, args); err != nil {
		return 0, err
	}
	result, err := needJudgeStep(cell, "green", task, files)
	if err != nil {
		return 0, err
	}
	if !pyjson.Truthy(Key(result, "passed")) {
		twice := ""
		if v := result.Get("ran_twice"); pyjson.Truthy(v) {
			twice = " " + pyjson.PyStr(v)
		}
		return 0, Refuse(pyjson.PyStr(Key(task, "id"))+": "+needJudgedWords(result, "the suite does not pass yet", "the ticket's tests do not pass yet")+", so "+
			"nothing was committed."+twice+bStrOr(result.Get("since_words"))+"\n"+pyjson.PyStr(Key(result, "output_tail")), "suite-red")
	}
	checked, err := needChecksAtGreen(cell, task) // the lint command (and, for a fix task, the format check); refuses before any commit
	if err != nil {
		return 0, err
	}
	cell.State.Set("suite", "green")
	return 0, needComplete(cell, task, files, result, needJudgedWords(result, "Suite green.", "The ticket's tests pass; the whole suite runs at the next checkpoint.")+
		needFlakyWords(result)+needHeavyWords(result)+checked)
}

// DoneStep is done_step(cell, task, args).
func DoneStep(cell *Cell, task *pyjson.Map, args *Args) (int, error) {
	files := needChangedFiles(cell)
	if err := needCheckScope(cell, task, files, args); err != nil {
		return 0, err
	}
	var result *pyjson.Map
	note := "Committed while tests are still red for the next implementation task."
	suite := Key(cell.State, "suite")
	if pyjson.Equal(suite, "green") {
		var err error
		if result, err = needJudgeStep(cell, "done", task, files); err != nil {
			return 0, err
		}
		if !pyjson.Truthy(Key(result, "passed")) {
			twice := ""
			if v := result.Get("ran_twice"); pyjson.Truthy(v) {
				twice = " " + pyjson.PyStr(v)
			}
			return 0, Refuse(pyjson.PyStr(Key(task, "id"))+": "+needJudgedWords(result, "the suite was green and this change broke it",
				"the ticket's tests were passing and this change broke them")+", so nothing was committed."+twice+
				bStrOr(result.Get("since_words"))+"\n"+pyjson.PyStr(Key(result, "output_tail")), "suite-broken")
		}
		note = needJudgedWords(result, "Suite still green.", "The ticket's tests still pass; the whole suite runs at the next checkpoint.") + needFlakyWords(result) +
			needHeavyWords(result)
	} else if pyjson.Equal(suite, "unknown") {
		note = "Committed before the suite exists."
	}
	return 0, needComplete(cell, task, files, result, note)
}
