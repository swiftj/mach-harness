package build

// build.py's join, from what landing returned: join_record, fold_lane_test_time, aside_words, lanes_passed_alone,
// add_join_task, and the lanes in the report: joined_suite_run, lanes_timing, report_lanes.

import (
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"mach/station/internal/pyjson"
)

// floatOf is float(value or 0) for a JSON number.
func floatOf(value any) float64 {
	if !pyjson.Truthy(value) {
		return 0
	}
	switch x := value.(type) {
	case int64:
		return float64(x)
	case float64:
		return x
	case bool:
		return 1
	case string:
		Raise(&ValueError{Msg: "could not convert string to float: " + pyjson.PyRepr(x)})
	}
	Raise(&pyException{"TypeError", "float() argument must be a string or a real number"})
	return 0
}

// FoldLaneTestTime is fold_lane_test_time(cell, views): every lane's whole-suite runs and focused runs, added to build.json's
// once (lanes_folded).
func FoldLaneTestTime(cell *Cell, order []string, views map[string]*Cell) {
	whole := needWholeSuiteRecord(cell)
	focused := pyjson.Dict(cell.State.Get("test_time"))
	if focused == nil {
		focused = pyjson.NewMap()
	}
	sorted := append([]string{}, order...)
	sort.Strings(sorted)
	for _, name := range sorted {
		if containsValue(pyjson.List(orList(cell.State.Get("lanes_folded"))), name) {
			continue
		}
		lane := views[name]
		own := pyjson.Dict(lane.State.Get("whole_suite"))
		if own == nil {
			own = pyjson.NewMap()
		}
		whole.Set("runs", int64(pyInt(orZero(whole.Get("runs")))+pyInt(orZero(own.Get("runs")))))
		whole.Set("seconds_total", pyjson.Round(floatOf(whole.Get("seconds_total"))+floatOf(own.Get("seconds_total")), 1))
		needFoldLaneHeavy(whole, own)
		spent := pyjson.Dict(lane.State.Get("test_time"))
		if spent == nil {
			spent = pyjson.NewMap()
		}
		focused.Set("focused_runs", int64(pyInt(orZero(focused.Get("focused_runs")))+pyInt(orZero(spent.Get("focused_runs")))))
		focused.Set("focused_seconds", pyjson.Round(floatOf(focused.Get("focused_seconds"))+floatOf(spent.Get("focused_seconds")), 1))
		appendTo(cell.State, "lanes_folded", name)
	}
	cell.State.Set("test_time", focused)
}

// JoinRecord is join_record(cell, record, views, result, started_at, stray_saved): design 8.1 step 5, from what landing
// returned. order is the views' lane names in their order.
func JoinRecord(cell *Cell, record *pyjson.Map, order []string, views map[string]*Cell, result *pyjson.Map, startedAt string, straySaved []*pyjson.Map) int {
	t := cell.TicketID
	aside := pyjson.NewMap() // lane -> item, in landing's order
	for _, item := range mapItems(orList(result.Get("set_aside"))) {
		aside.Set(pyjson.PyStr(key(item, "lane")), item)
	}
	landed := map[string]*pyjson.Map{}
	for _, item := range mapItems(orList(result.Get("landed"))) {
		landed[hashKey(key(item, "task"))] = item
	}
	own := map[string]*pyjson.Map{}
	for _, name := range order {
		for _, task := range mapItems(orList(views[name].State.Get("tasks"))) {
			own[hashKey(key(task, "id"))] = task
		}
	}
	testFiles := pyjson.List(orList(cell.State.Get("test_files")))
	handed := pyjson.NewMap() // lane -> [task ids]
	for _, task := range cell.Tasks() {
		name := LaneOf(cell, pyjson.PyStr(key(task, "id")))
		if name == "" {
			continue
		}
		if aside.Has(name) {
			task.Update(pyjson.M("lane", name, "set_aside", true))
			continue
		}
		built := own[hashKey(key(task, "id"))]
		if built == nil {
			built = pyjson.NewMap()
		}
		if pyjson.Equal(LaneRecordOf(record, name).Get("status"), "handed-back") && !pyjson.Equal(built.Get("status"), "done") {
			task.Update(pyjson.M("lane", name, "handed_back", true, "status", "pending"))
			ids, _ := handed.SetDefault(name, []any{}).([]any)
			handed.Set(name, append(ids, key(task, "id")))
			continue
		}
		for _, k := range built.Keys() {
			if k != "commit" {
				task.Set(k, built.Get(k))
			}
		}
		task.Set("lane", name)
		if pyjson.Truthy(built.Get("commit")) {
			task.Set("lane_commit", built.Get("commit"))
			var commit any
			if item := landed[hashKey(key(task, "id"))]; item != nil {
				commit = item.Get("commit")
			}
			task.Set("commit", commit)
		} else {
			task.Set("commit", nil)
		}
		if err := cell.Tick(pyjson.PyStr(key(task, "id"))); err != nil {
			Raise(err)
		}
	}
	for _, entry := range recordLanes(record) {
		name := pyjson.PyStr(key(entry, "lane"))
		state := views[name].State
		if !aside.Has(name) {
			for _, item := range pyjson.List(orList(state.Get("deviations"))) {
				deviation := pyjson.Dict(item)
				if deviation == nil {
					Raise(&pyException{"TypeError", "a deviation is not a mapping"})
				}
				copied := deviation.Copy()
				copied.Set("lane", name)
				appendTo(cell.State, "deviations", copied)
			}
			testFiles = append(testFiles, pyjson.List(orList(state.Get("test_files")))...)
		}
		laneTasks := mapItems(orList(state.Get("tasks")))
		var runs []any
		for _, task := range laneTasks {
			if run := pyjson.Dict(task.Get("test_run")); run != nil {
				if _, ok := pyjson.Number(run.Get("seconds")); ok {
					runs = append(runs, run.Get("seconds"))
				}
			}
		}
		var changed []any
		for _, task := range laneTasks {
			changed = append(changed, pyjson.List(orList(task.Get("files_changed")))...)
		}
		commits := []any{}
		for _, task := range laneTasks {
			files := task.Get("files_changed")
			if !pyjson.Truthy(files) {
				files = []any{}
			}
			commits = append(commits, pyjson.M("task", key(task, "id"), "lane_commit", task.Get("commit"), "files", files))
		}
		status := "joined"
		if aside.Has(name) {
			status = "set-aside"
		} else if pyjson.Equal(entry.Get("status"), "handed-back") {
			status = "handed-back"
		}
		entry.Update(pyjson.M("status", status, "handed_at", state.Get("handed_at"), "opened_at", state.Get("opened_at"),
			"started_at", state.Get("started_at"), "finished_at", state.Get("finished_at"), "worktree_seconds", state.Get("worktree_seconds"),
			"test_seconds", round1(pySum(runs)), "files_changed", sortedStrings(changed), "commits", commits))
	}
	for _, name := range aside.Keys() {
		item := aside.Get(name).(*pyjson.Map)
		because := item.Get("because")
		if !pyjson.Truthy(because) {
			because = []any{}
		}
		seen := map[string]bool{}
		var parts []string
		for _, b := range mapItems(because) {
			words := AsideWords(b)
			if !seen[words] {
				seen[words] = true
				parts = append(parts, words)
			}
		}
		words := strings.Join(parts, "; ")
		if words == "" {
			words = "it could not land as it was"
		}
		commits := append([]any{}, pyjson.List(orList(item.Get("lane_commits")))...)
		var kept string
		if pyjson.Truthy(item.Get("kept_as")) {
			keptAs := pyjson.PyStr(key(item, "kept_as"))
			shown := commits
			if len(shown) == 0 {
				shown = []any{item.Get("tip")}
			}
			kept = "Nothing is lost: its work is kept under " + keptAs + " (at " + first10(item.Get("tip")) + "); " + BringBackWords(cell, keptAs, shown) + "."
			item.Set("bring_back", `git -C "`+cell.Work()+`" cherry-pick <commit>`)
		} else if pyjson.Truthy(item.Get("tip")) {
			kept = "Nothing is lost: its branch " + pyjson.PyStr(LaneRecordOf(record, name).Get("branch")) + " is kept as it is, at " + first10(item.Get("tip")) + "."
		} else {
			kept = "It had no commits to keep."
		}
		cell.Deviation(nil, "lane-set-aside", "Lane "+name+" was set aside: "+words+". Its tasks ("+joinStrs(pyjson.List(orList(item.Get("tasks"))), ", ")+") are built "+
			"again on the ticket's branch, one at a time, on top of what landed, where every gate sees it. "+kept)
		lastDeviation(cell).Update(pyjson.M("lane", name, "because", because, "kept_as", item.Get("kept_as"), "tip", item.Get("tip"),
			"lane_commits", commits, "by", "build station"))
	}
	moved := pyjson.Dict(result.Get("moved_branch"))
	if moved != nil && moved.Len() == 0 {
		moved = nil // `if moved:` on an empty dict
	}
	if moved != nil {
		hit := []string{}
		for _, name := range aside.Keys() {
			for _, b := range mapItems(orList(aside.Get(name).(*pyjson.Map).Get("because"))) {
				if pyjson.Equal(b.Get("why"), "branch-moved") {
					hit = append(hit, name)
					break
				}
			}
		}
		sort.Strings(hit)
		shas := append([]any{}, pyjson.List(orList(moved.Get("commits")))...)
		shownShas := shas
		if len(shownShas) > 10 {
			shownShas = shownShas[:10]
		}
		cut := make([]string, len(shownShas))
		for i, s := range shownShas {
			str, ok := s.(string)
			if !ok {
				Raise(&pyException{"TypeError", "a commit is not a str"})
			}
			cut[i] = pyjson.Slice(str, 0, 10)
		}
		more := ""
		if len(shas) > 10 {
			more = " and " + strconv.Itoa(len(shas)-10) + " more"
		}
		files := append([]any{}, pyjson.List(orList(moved.Get("files")))...)
		shownFiles := files
		if len(shownFiles) > 10 {
			shownFiles = shownFiles[:10]
		}
		changing := joinStrs(shownFiles, ", ")
		if changing == "" {
			changing = "no file"
		}
		said := "The ticket's branch moved while the lanes were open: " + strconv.Itoa(len(shas)) + " commit(s) were made on it (" + strings.Join(cut, ", ") +
			more + "), changing " + changing + ". They are kept as they are, and the lanes landed on top " +
			"of them, on " + pyjson.Slice(pyjson.PyStr(moved.Get("to")), 0, 10) + "; the whole suite ran on the result."
		if len(hit) > 0 {
			said += " Lane(s) " + strings.Join(hit, ", ") + " changed a file those commits changed, so they were set aside and their tasks are built " +
				"again on the ticket's branch, on top of those commits."
		} else {
			said += " No lane changed a file those commits changed."
		}
		cell.Deviation(nil, "lanes-landed-on-moved-branch", said)
		lastDeviation(cell).Update(pyjson.M("commits", shas, "files", files, "from", moved.Get("from"), "to", moved.Get("to"), "lanes_set_aside", hit,
			"by", "build station"))
	}
	for _, name := range handed.Keys() {
		ids := handed.Get(name).([]any)
		entry := LaneRecordOf(record, name)
		back := pyjson.Dict(entry.SetDefault("handed_back", pyjson.NewMap()))
		if back == nil {
			Raise(&pyException{"TypeError", "handed_back is not a dict"})
		}
		back.Set("built_in_cell", ids)
		cell.Deviation(nil, "lane-handed-back-joined", "Lane "+name+" was handed back: its finished tasks landed at the join, and "+
			joinStrs(ids, ", ")+" are built on the ticket's branch, one at a time, after it.")
		lastDeviation(cell).Update(pyjson.M("lane", name, "tasks", ids, "by", "build station"))
	}
	cell.State.Set("test_files", sortedStrings(testFiles))
	FoldLaneTestTime(cell, order, views)
	suite := pyjson.NewMap()
	if given := result.Get("suite"); pyjson.Truthy(given) {
		suite = pyjson.Dict(given).Copy()
	}
	interaction := result.Get("interaction")
	interactionMap := pyjson.Dict(interaction)
	orInteraction := func() *pyjson.Map { return OrEmpty(interaction) }
	var waitingIDs []any
	for _, name := range handed.Keys() {
		waitingIDs = append(waitingIDs, handed.Get(name).([]any)...)
	}
	if pyjson.Equal(result.Get("status"), "JOINED") {
		cell.State.Set("suite", "green")
	} else {
		cell.State.Set("suite", "red")
		var named any = []any{}
		if interactionMap != nil {
			if given := interactionMap.Get("lanes_named"); pyjson.Truthy(given) {
				named = given
			}
		}
		involved := []any{}
		for _, item := range mapItems(named) {
			involved = append(involved, item.Get("lane"))
		}
		if len(involved) == 0 {
			involved = append(involved, pyjson.List(orList(orInteraction().Get("lanes")))...)
		}
		files := append([]any{}, pyjson.List(orList(orInteraction().Get("fix_files")))...)
		AddJoinTask(cell, record, files)
		failing := pyjson.List(orList(orInteraction().Get("failing")))
		var landedLanes []string
		for _, entry := range recordLanes(record) {
			if name := pyjson.PyStr(key(entry, "lane")); !aside.Has(name) {
				landedLanes = append(landedLanes, name)
			}
		}
		alone := LanesPassedAlone(views, record, landedLanes)
		opening := "The lanes' finished work landed, but the whole suite fails on the joined result"
		if alone == true && len(waitingIDs) == 0 {
			opening = "Every landed lane's own suite was passing at its end, but the whole suite fails on the joined result"
		}
		said := opening
		if len(failing) > 0 {
			shown := failing
			if len(shown) > 10 {
				shown = shown[:10]
			}
			said += ": " + joinStrs(shown, ", ")
		}
		lanesWords := joinStrs(involved, ", ")
		if lanesWords == "" {
			lanesWords = "not named by the output"
		}
		said += ". Lanes involved: " + lanesWords + ". "
		if len(waitingIDs) > 0 {
			said += "Tasks handed back to the ticket's builder (" + joinStrs(waitingIDs, ", ") + ") come before " + JoinTask + " and may be what is missing; if " + JoinTask + " has " +
				"nothing left to change when it is reached, complete it with build.py green " + t + " " + JoinTask + " --already-done " +
				"\"<which task made the suite pass>\". "
		}
		said += JoinTask + " makes them pass together; every test is committed and frozen."
		cell.Deviation(JoinTask, "lanes-interaction", said)
		lastDeviation(cell).Update(pyjson.M("failing", failing, "lanes", involved, "lanes_named", named, "lanes_passed_alone", alone,
			"output_tail", pyjson.PyStr(orStr(orInteraction().Get("output_tail"))), "by", "build station"))
	}
	waitingSet := map[string]bool{}
	for _, id := range waitingIDs {
		waitingSet[hashKey(id)] = true
	}
	withoutCommit := []any{}
	for _, item := range pyjson.List(orList(result.Get("tasks_without_commit"))) {
		if !waitingSet[hashKey(item)] {
			withoutCommit = append(withoutCommit, item)
		}
	}
	var orderList []any
	for _, item := range mapItems(orList(result.Get("landed"))) {
		orderList = append(orderList, key(item, "task"))
	}
	seconds := result.Get("seconds")
	if !pyjson.Truthy(seconds) {
		seconds = pyjson.NewMap()
	}
	join := pyjson.M("state", "joined", "started_at", startedAt, "finished_at", NowISO(), "status", result.Get("status"), "fork", result.Get("fork"),
		"base", result.Get("base"), "moved_branch", result.Get("moved_branch"),
		"tip", result.Get("tip"), "branch_moved", result.Get("branch_moved"), "resumed", result.Get("resumed"),
		"order", orEmptyList(orderList), "landed", orEmptyValue(result.Get("landed")),
		"tasks_without_commit", withoutCommit,
		"set_aside", orEmptyValue(result.Get("set_aside")), "handed_back", handed,
		"suite", suite, "interaction", interaction, "removed", orEmptyValue(result.Get("removed")), "left", orEmptyValue(result.Get("left")),
		"seconds", seconds,
		"landing_seconds", OrEmpty(result.Get("seconds")).Get("land"))
	record.Set("join", join)
	if len(straySaved) > 0 {
		var saved []any
		for _, item := range straySaved {
			picked := pyjson.NewMap()
			for _, k := range []string{"lane", "ref", "commit", "paths"} {
				picked.Set(k, key(item, k))
			}
			saved = append(saved, picked)
		}
		join.Set("files_set_aside", saved)
	}
	record.Set("state", "joined")
	if record.Has("waiting") {
		record.Set("waiting", nil)
	}
	record.Pop("join_running")
	if err := SaveShared(cell); err != nil {
		Raise(err)
	}
	for _, name := range aside.Keys() {
		item := aside.Get(name).(*pyjson.Map)
		lane := name
		Telemetry(cell.Root, "gate.evaluated", "build", func() any {
			because := pyjson.List(orList(item.Get("because")))
			first := pyjson.NewMap()
			if len(because) > 0 {
				first = pyjson.Dict(because[0])
			}
			return pyjson.M("gate", "build.join", "outcome", "refuse", "reason_code", "lane-set-aside", "overridden_by_reason", false, "lane", lane,
				"why", first.Get("why"))
		})
	}
	if moved != nil {
		Telemetry(cell.Root, "gate.evaluated", "build", func() any {
			return pyjson.M("gate", "build.join", "outcome", "pass", "reason_code", "landed-on-moved-branch", "overridden_by_reason", false,
				"commits", len(pyjson.List(orList(moved.Get("commits")))))
		})
	}
	passed := pyjson.Equal(result.Get("status"), "JOINED")
	landedCount := len(pyjson.List(orList(result.Get("landed"))))
	Telemetry(cell.Root, "gate.evaluated", "build", func() any {
		outcome, reason := "pass", any(nil)
		if !passed {
			outcome, reason = "refuse", "lanes-interaction"
		}
		return pyjson.M("gate", "build.join", "outcome", outcome, "reason_code", reason, "overridden_by_reason", false,
			"landed", landedCount, "set_aside", aside.Len())
	})
	following := cell.NextTask()
	asideOut := []any{}
	for _, name := range aside.Keys() {
		item := aside.Get(name).(*pyjson.Map)
		out := pyjson.M("lane", name, "tasks", item.Get("tasks"), "because", item.Get("because"))
		if pyjson.Truthy(item.Get("kept_as")) {
			commits := item.Get("lane_commits")
			if !pyjson.Truthy(commits) {
				commits = []any{}
			}
			out.Update(pyjson.M("kept_as", key(item, "kept_as"), "lane_commits", commits, "tip", item.Get("tip"), "bring_back", item.Get("bring_back")))
		}
		asideOut = append(asideOut, out)
	}
	answer := pyjson.M("status", map[bool]string{true: "JOINED", false: "INTERACTION"}[passed], "landed", landedCount, "set_aside", asideOut)
	if moved != nil {
		answer.Set("moved_branch", moved)
	}
	handedOut := []any{}
	for _, name := range handed.Keys() {
		handedOut = append(handedOut, pyjson.M("lane", name, "tasks", handed.Get(name)))
	}
	answer.Set("handed_back", handedOut)
	suiteOut := pyjson.NewMap()
	for _, k := range []string{"passed", "exit_code", "seconds", "command", "ran_on"} {
		suiteOut.Set(k, suite.Get(k))
	}
	answer.Set("suite", suiteOut)
	var interactionOut any
	if !passed {
		got := orInteraction()
		interactionOut = pyjson.M("failing", got.Get("failing"), "lanes_named", got.Get("lanes_named"), "task", JoinTask,
			"files", got.Get("fix_files"), "output_tail", pyjson.PyStr(orStr(got.Get("output_tail"))))
	}
	answer.Set("interaction", interactionOut)
	answer.Set("left", orEmptyValue(result.Get("left")))
	answer.Set("files_set_aside", mapsToAny(straySaved))
	next := "build.py finish " + t
	if following != nil {
		next = "The ticket's build continues on its branch: build.py next " + t
	}
	answer.Set("next", next)
	Answer(answer, true)
	return 0
}

// pySum is sum(values) of JSON numbers: an int while every value is an int (0 for none), else a float.
func pySum(values []any) any {
	var whole int64
	var total float64
	isFloat := false
	for _, value := range values {
		var add float64
		switch x := value.(type) {
		case int64:
			if !isFloat {
				whole += x
				continue
			}
			add = float64(x)
		case bool:
			n := int64(0)
			if x {
				n = 1
			}
			if !isFloat {
				whole += n
				continue
			}
			add = float64(n)
		case float64:
			if !isFloat {
				isFloat, total = true, float64(whole)
			}
			add = x
		default:
			Raise(&pyException{"TypeError", "unsupported operand type(s) for +"})
		}
		total += add
	}
	if !isFloat {
		return whole
	}
	return total
}

// round1 is round(value, 1): an int stays an int.
func round1(value any) any {
	if f, ok := value.(float64); ok {
		return pyjson.Round(f, 1)
	}
	return value
}

// orStr is `value or ""`.
func orStr(value any) any {
	if !pyjson.Truthy(value) {
		return ""
	}
	return value
}

// orEmptyValue is `value or []`.
func orEmptyValue(value any) any {
	if !pyjson.Truthy(value) {
		return []any{}
	}
	return value
}

// AsideWords is aside_words(because): why a lane was set aside, in words, from one of landing's reasons.
func AsideWords(because *pyjson.Map) string {
	why, other, name := because.Get("why"), pyjson.PyStr(because.Get("other")), pyjson.PyStr(because.Get("file"))
	shortList := func(value any, n int) string {
		items := pyjson.List(orList(value))
		if len(items) > n {
			items = items[:n]
		}
		parts := make([]string, len(items))
		for i, c := range items {
			parts[i] = first10(c)
		}
		return strings.Join(parts, ", ")
	}
	switch {
	case pyjson.Equal(why, "same-file"):
		return "it and lane " + other + " both changed " + name + ", so the plan's claim that they are independent was false"
	case pyjson.Equal(why, "frozen-test"):
		return "it and lane " + other + " both touched " + name + ", a test file one of them holds, so the plan's claim that they are independent was false"
	case pyjson.Equal(why, "case-clash"):
		return "its file " + name + " and a file of lane " + other + " differ only by letter case, which one checkout cannot hold"
	case pyjson.Equal(why, "file-folder"):
		return name + " is a file in one of it and lane " + other + " and a folder in the other, which one checkout cannot hold"
	case pyjson.Equal(why, "branch-moved"):
		return "a commit made on the ticket's branch while the lanes were open (" + shortList(because.Get("commits"), 5) + ") also changed " +
			name + ", and that commit is kept"
	case pyjson.Equal(why, "did-not-apply"):
		return "its commit " + first10(because.Get("commit")) + " did not apply on the landed work as exactly itself"
	case pyjson.Equal(why, "unrecorded-commits"):
		return "its branch held commits no task recorded (" + shortList(because.Get("commits"), 5) + ")"
	case pyjson.Equal(why, "lane-history"):
		return "its recorded commits were not one chain from the fork point (" + pyjson.PyStr(because.Get("detail")) + ")"
	}
	if detail := because.Get("detail"); pyjson.Truthy(detail) {
		return pyjson.PyStr(detail)
	}
	if pyjson.Truthy(why) {
		return pyjson.PyStr(why)
	}
	return "it could not land as it was"
}

// LanesPassedAlone is lanes_passed_alone(views, record, landed_lanes): true when every landed lane's own suite was recorded
// passing at its end, false when one was not, nil (None) when that was not recorded for every lane.
func LanesPassedAlone(views map[string]*Cell, record *pyjson.Map, landedLanes []string) any {
	var states []any
	for _, name := range landedLanes {
		entry := LaneRecordOf(record, name)
		own := pyjson.NewMap()
		if lane, ok := views[name]; ok {
			own = lane.State
		}
		var state any
		if pyjson.Equal(entry.Get("status"), "handed-back") {
			state = OrEmpty(entry.Get("handed_back")).Get("suite_then")
		} else {
			state = own.Get("final_suite")
		}
		states = append(states, state)
	}
	for _, state := range states {
		if state == nil {
			return nil
		}
	}
	for _, state := range states {
		if !pyjson.Equal(state, "green") {
			return false
		}
	}
	return true
}

// AddJoinTask is add_join_task(cell, record, files): J-T01 [impl], after the last task of the lanes part.
func AddJoinTask(cell *Cell, record *pyjson.Map, files []any) {
	tasks := cell.Tasks()
	for _, task := range tasks {
		if pyjson.Equal(key(task, "id"), JoinTask) {
			return
		}
	}
	var laneIDs []any
	for _, entry := range recordLanes(record) {
		laneIDs = append(laneIDs, pyjson.List(orList(entry.Get("tasks")))...)
	}
	last := len(tasks) - 1
	found := false
	for index, task := range tasks {
		if containsValue(laneIDs, key(task, "id")) {
			last, found = index, true
		}
	}
	_ = found
	text := "Make the lanes pass together"
	if len(files) > 0 {
		quoted := make([]string, len(files))
		for i, name := range files {
			quoted[i] = "`" + pyjson.PyStr(name) + "`"
		}
		text += " — " + strings.Join(quoted, ", ")
	}
	list := pyjson.List(cell.State.Get("tasks"))
	at := last + 1
	if at < 0 {
		at = 0 // list.insert(0, ...) for an index of -1 + 1
	}
	inserted := append(append(append([]any{}, list[:at]...), pyjson.M("id", JoinTask, "kind", "impl", "text", text, "ids", []any{}, "files", files,
		"status", "pending", "added_by", "join")), list[at:]...)
	cell.State.Set("tasks", inserted)
	plan := filepath.Join(cell.Root, "plan.md")
	if !pyjson.IsFile(plan) {
		return
	}
	content, err := pyjson.ReadText(plan)
	if err != nil {
		Raise(err)
	}
	lines := strings.Split(content, "\n")
	index := last
	if index < 0 {
		index += len(inserted)
	}
	previous := key(pyjson.Dict(inserted[index]), "id")
	where := -1
	for index, line := range lines {
		if match := TaskRe.FindStringSubmatch(line); match != nil && pyjson.Equal(match[2], previous) {
			where = index
			break
		}
	}
	line := "- [ ] " + JoinTask + " [impl] " + text
	if where < 0 {
		lines = append(lines, line)
	} else {
		lines = append(lines[:where+1], append([]string{line}, lines[where+1:]...)...)
	}
	if err := WriteText(plan, strings.Join(lines, "\n")); err != nil {
		Raise(err)
	}
}

// JoinedSuiteRun is joined_suite_run(cell): the join's whole-suite run, when it ran on exactly the code that is the tip now
// and passed; nil otherwise.
func JoinedSuiteRun(cell *Cell) *pyjson.Map {
	record := JoinedLanes(cell)
	var join any
	if record != nil {
		join = record.Get("join")
	}
	suite := OrEmpty(OrEmpty(join).Get("suite"))
	if !pyjson.Truthy(suite.Get("passed")) || !pyjson.Equal(suite.Get("command"), cell.State.Get("test_cmd")) || !pyjson.Equal(cell.State.Get("suite"), "green") {
		return nil
	}
	if !pyjson.Equal(suite.Get("ran_on"), pyjson.Strip(Git(cell.Work(), "rev-parse", "HEAD").Stdout)) {
		return nil
	}
	return pyjson.M("command", key(suite, "command"), "exit_code", 0, "passed", true, "seconds", 0.0, "output_tail", "", "output", "",
		"scope", "whole suite", "reused_from", "join", "reused_run_seconds", suite.Get("seconds"),
		"note", "Not run again: the whole suite passed on exactly this code when the lanes were joined.")
}

// LanesTiming is lanes_timing(record): design 13.1, the lanes part's wall time against the sum of its lanes' times.
func LanesTiming(record *pyjson.Map) *pyjson.Map {
	perLane := []any{}
	var ends []string
	var elapsedAll, worktreeAll []any
	for _, entry := range recordLanes(record) {
		start := entry.Get("started_at")
		if !pyjson.Truthy(start) {
			start = entry.Get("handed_at")
		}
		var elapsed any
		if pyjson.Truthy(start) && pyjson.Truthy(entry.Get("finished_at")) {
			elapsed = needSecondsBetween(start, entry.Get("finished_at"))
		}
		item := pyjson.M("lane", key(entry, "lane"), "status", entry.Get("status"), "started_at", start, "finished_at", entry.Get("finished_at"),
			"elapsed_seconds", elapsed, "test_seconds", entry.Get("test_seconds"), "worktree_seconds", entry.Get("worktree_seconds"))
		perLane = append(perLane, item)
		if end := entry.Get("finished_at"); pyjson.Truthy(end) {
			s, ok := end.(string)
			if !ok {
				Raise(&pyException{"TypeError", "'>' not supported between instances"})
			}
			ends = append(ends, s)
		}
		if _, ok := pyjson.Number(elapsed); ok {
			elapsedAll = append(elapsedAll, elapsed)
		}
		worktreeAll = append(worktreeAll, orZero(entry.Get("worktree_seconds")))
	}
	var wall any
	if pyjson.Truthy(record.Get("opened_at")) && len(ends) > 0 {
		latest := ends[0]
		for _, end := range ends[1:] {
			if end > latest {
				latest = end
			}
		}
		wall = needSecondsBetween(record.Get("opened_at"), latest)
	}
	summedRounded := round1(pySum(elapsedAll))
	var ratio any
	if w, ok := pyjson.Number(wall); ok && pyjson.Truthy(wall) {
		s, _ := pyjson.Number(summedRounded)
		ratio = pyjson.Round(s/w, 2)
	}
	join := OrEmpty(record.Get("join"))
	return pyjson.M("wall_seconds", wall, "summed_lane_seconds", summedRounded, "ratio", ratio,
		"worktree_seconds", round1(pySum(worktreeAll)),
		"landing_seconds", join.Get("landing_seconds"), "joined_suite_seconds", OrEmpty(join.Get("suite")).Get("seconds"),
		"lanes", perLane,
		"note", "Wall time is from opening the lanes to the last lane done; the summed time adds each lane's own time, first to last "+
			"station call. The summed time is not what a build one task at a time would have taken, which was not run (it would "+
			"have read the ground once and run its tests alone). The measured facts are this ratio for the lanes part and the "+
			"build's elapsed time; nothing is claimed beyond them.")
}

// ReportLanes is report_lanes(cell, report): design 13.1, only when lanes were planned.
func ReportLanes(cell *Cell, report *pyjson.Map) {
	record := LaneRecord(cell)
	if record == nil {
		record = pyjson.NewMap()
	}
	if !pyjson.Equal(record.Get("state"), "joined") {
		report.Set("lanes", pyjson.M("state", record.Get("state"), "setting", record.Get("setting"), "why", record.Get("why"),
			"note", "Lanes were planned but did not run: the plan was built one task at a time on the ticket's branch."))
		return
	}
	byID := map[string]*pyjson.Map{}
	for _, task := range cell.Tasks() {
		byID[hashKey(key(task, "id"))] = task
	}
	for _, item := range mapItems(key(report, "tasks")) {
		task := byID[hashKey(key(item, "id"))]
		if task == nil {
			task = pyjson.NewMap()
		}
		if pyjson.Truthy(task.Get("lane")) {
			item.Update(pyjson.M("lane", task.Get("lane"), "lane_commit", task.Get("lane_commit"), "ran_on", task.Get("ran_on"),
				"set_aside", pyjson.Truthy(task.Get("set_aside")), "handed_back", pyjson.Truthy(task.Get("handed_back"))))
		}
	}
	join := OrEmpty(record.Get("join")).Copy()
	batches := mapItems(orList(record.Get("batches")))
	granted := []any{}
	for _, batch := range batches {
		granted = append(granted, batch.Get("granted"))
	}
	plan := planOf(record)
	planLanes := []any{}
	lanesOut := []any{}
	for _, entry := range recordLanes(record) {
		planLanes = append(planLanes, pyjson.M("lane", key(entry, "lane"), "tasks", key(entry, "tasks"), "files", key(entry, "files")))
		out := pyjson.NewMap()
		for _, k := range []string{"lane", "branch", "status", "tasks", "handed_at", "started_at", "finished_at", "test_seconds",
			"worktree_seconds", "files_changed", "commits", "handed_back"} {
			if entry.Has(k) || k != "handed_back" {
				out.Set(k, entry.Get(k))
			}
		}
		lanesOut = append(lanesOut, out)
	}
	reds := []any{}
	for _, task := range cell.Tasks() {
		if pyjson.Equal(task.Get("kind"), "test") && pyjson.Truthy(task.Get("lane")) && !pyjson.Truthy(task.Get("set_aside")) && !pyjson.Truthy(task.Get("handed_back")) {
			reds = append(reds, pyjson.M("task", key(task, "id"), "lane", task.Get("lane"), "seen_failing_on", task.Get("ran_on"), "first_run", task.Get("first_run")))
		}
	}
	report.Set("lanes", pyjson.M(
		"state", "joined", "setting", record.Get("setting"), "granted", granted,
		"fork", record.Get("fork"), "opened_at", record.Get("opened_at"), "batches", mapsToAny(batches),
		"plan", pyjson.M("before", plan.Get("before"), "after", plan.Get("after"), "joined_because", plan.Get("joined_because"), "lanes", planLanes),
		"lanes", lanesOut,
		"join", join,
		"reds", reds,
		"note", "Each lane's tests ran in its own worktree: the fork point plus that lane's earlier tasks. Each red was seen on the lane commit "+
			"named. The joined tip was run as a whole at the join; the commits between the fork point and the tip, landed in plan order "+
			"across lanes, were never run as such."))
}
