package build

// build.py from spec_excerpt to cmd_update: what `next` gives the builder, and bringing main in between tasks (next and update).

import (
	"strconv"
	"strings"

	"mach/station/internal/pyjson"
)

// SpecExcerpt is spec_excerpt(cell, ids): the requirements, scenarios and decision-matrix rules of spec.json the IDs name.
func SpecExcerpt(cell *Cell, ids []string) *pyjson.Map {
	spec := OrEmpty(LoadJSON(pyjson.Join(cell.Root, "spec.json"), pyjson.NewMap()))
	wanted := func(v any) bool {
		s, ok := v.(string)
		return ok && bContains(ids, s)
	}
	requirements := []any{}
	for _, key := range []string{"invariants", "functional_requirements"} {
		for _, e := range pyList(spec.Get(key)) {
			if wanted(bDict(e).Get("id")) {
				requirements = append(requirements, e)
			}
		}
	}
	scenarios := []any{}
	for _, s := range pyList(spec.Get("scenarios")) {
		if wanted(bDict(s).Get("id")) {
			scenarios = append(scenarios, s)
		}
	}
	excerpt := pyjson.M("requirements", requirements, "scenarios", scenarios)
	matrix := OrEmpty(spec.Get("decision_matrix"))
	var rules []*pyjson.Map
	for _, raw := range pyList(matrix.Get("rules")) {
		rule := bDict(raw)
		for _, covered := range pyList(rule.Get("covers")) {
			if wanted(covered) {
				rules = append(rules, rule)
				break
			}
		}
	}
	if len(rules) > 0 {
		ruleIDs := []any{}
		for _, rule := range rules {
			ruleIDs = append(ruleIDs, Key(rule, "id"))
		}
		cases := 0
		for _, raw := range pyList(matrix.Get("cases")) {
			if containsValue(ruleIDs, bDict(raw).Get("rule")) {
				cases++
			}
		}
		excerpt.Set("matrix", pyjson.M("rules", ruleIDs, "cases", cases, "read", "decision_matrix.cases in spec.json"))
	}
	return excerpt
}

// bDict is `e` for e.get(...) where e must be a dict: the dict, or the AttributeError Python raises.
func bDict(v any) *pyjson.Map {
	if m := pyjson.Dict(v); m != nil {
		return m
	}
	Raise(&ValueError{Msg: "AttributeError: " + pyjson.PyRepr(v) + " has no attribute 'get'"})
	return nil
}

// MainWords is main_words(cell, synced): what an answer says about main beyond the merge itself; empty when nothing.
func MainWords(cell *Cell, synced *pyjson.Map) *pyjson.Map {
	fresh := cell.FreshMain
	if fresh == nil {
		fresh = pyjson.NewMap()
	}
	var words []string
	if pyjson.Truthy(fresh.Get("said")) {
		words = append(words, pyjson.PyStr(fresh.Get("said")))
	}
	if pyjson.Truthy(fresh.Get("note")) && !pyjson.Truthy(fresh.Get("source")) && !(pyjson.Truthy(synced) && pyjson.Truthy(synced.Get("note"))) {
		words = append(words, pyjson.PyStr(fresh.Get("note")))
	}
	if len(words) == 0 {
		return pyjson.NewMap()
	}
	return pyjson.M("main_note", strings.Join(words, " "))
}

// MainTips is main_tips(cell): the project's own folder's HEAD and, when its branch has an upstream, that upstream's commit
// as last fetched.
func MainTips(cell *Cell) []string {
	both := Git(cell.Project, "rev-parse", "--verify", "-q", "HEAD", "HEAD@{upstream}")
	if fields := pyjson.Split(both.Stdout); both.ReturnCode == 0 && len(fields) == 2 {
		return fields
	}
	return []string{pyjson.Strip(Git(cell.Project, "rev-parse", "--verify", "-q", "HEAD").Stdout)}
}

// StaleConflict is stale_conflict(cell, conflict): a conflict found between tasks, with no resolution under way, while the
// project's own folder has moved on since: it is tried again.
func StaleConflict(cell *Cell, conflict *pyjson.Map) bool {
	if pyjson.Dict(conflict.Get("resolving")) != nil {
		return false
	}
	local := pyjson.Strip(Git(cell.Project, "rev-parse", "--verify", "-q", "HEAD").Stdout)
	return local != "" && !pyjson.Equal(local, conflict.Get("main_commit"))
}

// stepWords is f"{STEP_FOR[task['kind']]}": a kind STEP_FOR does not have is the KeyError Python raises.
func stepFor(task *pyjson.Map) string {
	step, ok := StepFor[pyjson.PyStr(Key(task, "kind"))]
	if _, isString := Key(task, "kind").(string); !ok || !isString {
		Raise(&ValueError{Msg: "KeyError: " + pyjson.PyRepr(task.Get("kind"))})
	}
	return step
}

// BetweenTasksRefusal is between_tasks_refusal(cell): why main cannot be brought in between tasks now; "" (None) when it can.
func BetweenTasksRefusal(cell *Cell) string {
	record := LaneRecord(cell)
	if record != nil && pyjson.Equal(record.Get("state"), "open") {
		return "The ticket's lanes are open, and each lane was forked from the ticket's branch, so main is not brought in now. The lanes " +
			"are joined first; then build.py next " + cell.TicketID + " brings main in before the next task."
	}
	if dirty := needChangedFiles(cell); len(dirty) > 0 {
		task := cell.NextTask()
		step := "its step"
		if task != nil {
			step = "its step (build.py " + stepFor(task) + " " + cell.TicketID + " " + pyjson.PyStr(Key(task, "id")) + ")"
		}
		return "A task's changes are not committed yet (" + strings.Join(bHead(dirty, 5), ", ") + "), so main is not brought in now. Finish the task with " +
			step + " first, then run build.py update " + cell.TicketID + "."
	}
	if pyjson.Equal(cell.State.Get("suite"), "red") {
		task := cell.NextTask()
		named := "the next [impl] task"
		if task != nil {
			named = pyjson.PyStr(Key(task, "id")) + " [" + pyjson.PyStr(Key(task, "kind")) + "]"
		}
		return "The last [test] task's new test is seen failing and " + named + " makes it pass, so main is not brought in now: a merge would " +
			"split the red-to-green pair. Do " + named + " first, then run build.py update " + cell.TicketID + "."
	}
	return ""
}

// UpdateBetweenTasks is update_between_tasks(cell, asked=False): bring main into the ticket's branch between tasks, the same
// merge, record and refusals as at the start. nil (None) when nothing was merged.
func UpdateBetweenTasks(cell *Cell, asked bool) (*pyjson.Map, error) {
	if !UpdateFromMainEnabled(cell) || !pyjson.Equal(cell.Info.Get("isolation"), "worktree") {
		return nil, nil
	}
	conflict := pyjson.Dict(cell.Info.Get("main_conflict"))
	if conflict != nil && !(pyjson.Equal(conflict.Get("during"), "between tasks") && StaleConflict(cell, conflict)) {
		main := conflict.Get("source")
		if !pyjson.Truthy(main) {
			main = conflict.Get("main")
		}
		if !pyjson.Truthy(main) {
			main = MainName(cell)
		}
		files := bHead(pyList(conflict.Get("files")), 10)
		names := make([]string, len(files))
		for i, name := range files {
			names[i] = pyjson.PyStr(name)
		}
		joined := strings.Join(names, ", ")
		if joined == "" {
			joined = "some files"
		}
		return nil, Refuse("A conflict with "+pyjson.PyStr(main)+" is recorded for this ticket ("+joined+"), "+
			"so no task is given until it is resolved. The builder resolves it: build.py resolve-main "+cell.TicketID+" (it also takes a "+
			"merge a person already made), then build.py next "+cell.TicketID+". It uses no round.", "main-conflict")
	}
	if !asked {
		if pyjson.Equal(cell.State.Get("suite"), "red") {
			return nil, nil
		}
		if record := LaneRecord(cell); record != nil && pyjson.Equal(record.Get("state"), "open") {
			return nil, nil
		}
		if conflict == nil && !(FetchMainEnabled(cell) && FetchDue(cell, "between tasks")) {
			if pyjson.Equal(bAnyList(MainTips(cell)), cell.State.Get("main_seen")) {
				return nil, nil
			}
		}
		if len(needChangedFiles(cell)) > 0 {
			return nil, nil
		}
	}
	fetchAs := ""
	if asked {
		fetchAs = "update"
	}
	synced, err := BringUpToDate(cell, "between tasks", bInt(bFirstTruthy(cell.State.Get("loop"), int64(0))), nil, fetchAs)
	if err != nil {
		return nil, err
	}
	cell.State.Set("main_seen", bAnyList(MainTips(cell)))
	if synced != nil {
		if asked {
			synced.Set("asked", true)
		}
		bAppendTo(cell.State, "main_merges", synced)
		needMarkWholeSuiteDue(cell, synced)
	}
	return synced, cell.Save()
}

// BroughtInWords is brought_in_words(record): one sentence on what a merge between tasks brought in.
func BroughtInWords(record *pyjson.Map) string {
	count := record.Get("behind")
	plural, were := "s", "were"
	if pyjson.Equal(count, int64(1)) {
		plural, were = "", "was"
	}
	return pyjson.PyStr(count) + " commit" + plural + " from " + pyjson.PyStr(bFirstTruthy(record.Get("source"), record.Get("main"))) +
		" (" + bFirst(pyjson.PyStr(record.Get("main_commit")), 10) + ") " + were + " brought into the ticket's branch before this task " +
		"(merge commit " + bFirst(pyjson.PyStr(record.Get("merge_commit")), 10) + "), so the whole suite runs at the next green or done step."
}

// CmdNext is cmd_next: the next task, after bringing main in when it moved.
func CmdNext(cell *Cell, args *Args) (int, error) {
	if err := cell.RequireStarted(); err != nil {
		return 0, err
	}
	if Given(args.Lane) {
		return needLaneNext(cell, *args.Lane, Str(args.Holder))
	}
	record := LaneRecord(cell)
	if record != nil && pyjson.Equal(record.Get("state"), "open") {
		return 0, Refuse(needLanesOpenRefusal(cell, record), "lanes-open")
	}
	building := pyjson.Equal(cell.Info.Get("stage"), "building")
	if building {
		if _, err := needRecoverInterrupted(cell, "next"); err != nil {
			return 0, err
		}
	}
	var synced *pyjson.Map
	if pyjson.Equal(cell.Info.Get("stage"), "building") {
		var err error
		if synced, err = UpdateBetweenTasks(cell, false); err != nil {
			return 0, err
		}
	}
	said := pyjson.NewMap()
	if synced != nil {
		main := pyjson.M("brought_in", BroughtInWords(synced))
		if pyjson.Truthy(synced.Get("note")) {
			main.Set("note", synced.Get("note"))
		}
		main.Set("merge_commit", Key(synced, "merge_commit"))
		said.Set("main", main)
	}
	if words := MainWords(cell, synced); words.Len() > 0 {
		main := pyjson.Dict(said.SetDefault("main", pyjson.NewMap()))
		var parts []string
		for _, part := range []any{main.Get("note"), words.Get("main_note")} {
			if pyjson.Truthy(part) {
				parts = append(parts, pyjson.PyStr(part))
			}
		}
		main.Set("note", strings.Join(parts, " "))
	}
	task := cell.NextTask()
	if record != nil && pyjson.Equal(record.Get("state"), "planned") && task != nil && needLaneOf(cell, pyjson.PyStr(Key(task, "id"))) != "" {
		lanes := []any{}
		for _, raw := range pyList(Key(record, "lanes")) {
			lanes = append(lanes, Key(bDict(raw), "lane"))
		}
		answer := pyjson.M("status", "LANES", "lanes", lanes)
		answer.Update(said)
		answer.Set("next", LanesNext)
		Answer(answer, true)
		return 0, nil
	}
	if task == nil {
		answer := pyjson.M("status", "ALL_TASKS_DONE")
		answer.Update(said)
		answer.Set("next", "build.py finish "+cell.TicketID)
		Answer(answer, true)
		return 0, nil
	}
	tasks := cell.Tasks()
	done := 0
	for _, t := range tasks {
		if pyjson.Equal(Key(t, "status"), "done") {
			done++
		}
	}
	brief, err := RefreshBrief(cell)
	if err != nil {
		return 0, err
	}
	files := Key(task, "files")
	if !pyjson.Truthy(files) {
		files = "The plan names no files for this task."
	}
	answer := pyjson.M("task", Key(task, "id"), "kind", Key(task, "kind"), "complete_with", stepFor(task), "text", Key(task, "text"),
		"files", files, "progress", strconv.Itoa(done)+" of "+strconv.Itoa(len(tasks))+" done",
		"suite", Key(cell.State, "suite"), "workdir", cell.Work())
	answer.Update(said)
	answer.Set("spec", SpecExcerpt(cell, bStrList(Key(task, "ids"))))
	if brief != nil {
		answer.Set("brief", pyjson.Join(cell.Root, Brief))
	} else {
		answer.Set("brief", bNoneIfEmpty(BriefPath(cell)))
	}
	answer.Set("adrs_for_task", bMapList(AdrsForTask(cell, task)))
	Answer(answer, false)
	return 0, nil
}

// CmdUpdate is cmd_update: bring main into the ticket's branch now, between tasks.
func CmdUpdate(cell *Cell, args *Args) (int, error) {
	if err := cell.RequireStarted(); err != nil {
		return 0, err
	}
	stage := cell.Info.Get("stage")
	if !pyjson.Equal(stage, "building") {
		return 0, Refuse(cell.TicketID+" is not being built now (its stage is '"+pyjson.PyStr(stage)+"'), so main is not brought in here. A revision brings main in "+
			"when it starts (build.py revise), and the merge station brings it in before landing.", "wrong-stage")
	}
	if !UpdateFromMainEnabled(cell) {
		return 0, Refuse("build.update_from_main is false in .factory/config.json, so the station does not bring main into the ticket's branch. "+
			"Set it to true (or remove it), then run build.py update "+cell.TicketID+" again.", "update-off")
	}
	if !pyjson.Equal(cell.Info.Get("isolation"), "worktree") {
		return 0, Refuse(cell.TicketID+" has no branch of its own, so there is nothing to bring main into: it is built in the project's own folder.",
			"no-worktree")
	}
	if refusal := BetweenTasksRefusal(cell); refusal != "" {
		return 0, Refuse(refusal, "not-between-tasks")
	}
	synced, err := UpdateBetweenTasks(cell, true)
	if err != nil {
		return 0, err
	}
	fresh := cell.FreshMain
	if fresh == nil {
		fresh = pyjson.NewMap()
	}
	var source string
	if v := bFirstTruthy(fresh.Get("source"), fresh.Get("main")); pyjson.Truthy(v) {
		source = pyjson.PyStr(v)
	} else {
		source = MainName(cell)
	}
	var answer *pyjson.Map
	if synced == nil {
		answer = pyjson.M("status", "UP_TO_DATE", "ticket_id", cell.TicketID, "main", source, "main_commit", bFirst(bStrOr(fresh.Get("commit")), 10),
			"next", "The ticket's branch already holds "+source+". If the code a task needs is still not in "+cell.Work()+", it is not on "+source+" "+
				"yet: carry on with build.py next "+cell.TicketID+", and run this again once it is.")
	} else {
		answer = pyjson.M("status", "MERGED", "ticket_id", cell.TicketID, "brought_in", strings.ReplaceAll(BroughtInWords(synced), " before this task", ""),
			"record", synced, "next", "Carry on with build.py next "+cell.TicketID+".")
		if pyjson.Truthy(synced.Get("note")) {
			answer.Set("note", synced.Get("note"))
		}
	}
	answer.Update(MainWords(cell, synced))
	Answer(answer, false)
	return 0, nil
}
