package build

// build.py's "the join (design 8)": cmd_join, set_aside_lane_files and join_refused. What the join records from landing's
// result (join_record) and the lanes' report are in join_record.go.

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"mach/station/internal/landing"
	"mach/station/internal/pyjson"
)

// joinLimitCode is LIMIT_CODE (build.py's "the time limit for one whole-suite run").
const joinLimitCode = "suite-time-limit"

// hostname is platform.node().
var hostname = func() string {
	name, err := os.Hostname()
	if err != nil {
		return ""
	}
	return name
}

// CmdJoin is cmd_join: land every lane's commits on the ticket's branch, one per task in plan order, and run the whole suite
// on the result. The landing itself is landing.JoinLanes; this turns the facts it returns into state, the report and the
// build.join gate event.
func CmdJoin(cell *Cell, args *Args) (int, error) {
	if err := cell.RequireStarted(); err != nil {
		return 0, err
	}
	if err := Sibling(cell.Project, "landing"); err != nil {
		return 0, err
	}
	t := cell.TicketID
	code := 0
	err := LanesLock(cell, func() error {
		record := LaneRecord(cell)
		if record == nil || !pyjson.Equal(record.Get("state"), "open") {
			var state any = "none"
			if record != nil {
				state = record.GetOr("state", "none")
			}
			if pyjson.Equal(state, "joined") {
				return Refuse("The lanes of "+t+" are already joined. The build continues on the ticket's branch: build.py next "+t, "already-joined")
			}
			return Refuse("There are no open lanes to join for "+t+" (lanes: "+pyjson.PyStr(state)+"). The build continues on the ticket's branch: "+
				"build.py next "+t, "lanes-not-open")
		}
		entries := recordLanes(record)
		var order []string
		views := map[string]*Cell{}
		handedBack := map[string]bool{}
		for _, entry := range entries {
			name := pyjson.PyStr(key(entry, "lane"))
			if _, seen := views[name]; !seen {
				order = append(order, name)
			}
			views[name] = NewLane(cell, name)
		}
		for _, entry := range entries {
			if pyjson.Equal(entry.Get("status"), "handed-back") {
				handedBack[pyjson.PyStr(key(entry, "lane"))] = true
			}
		}
		var unfinished []string
		for _, name := range order {
			if !pyjson.Equal(views[name].State.Get("status"), "done") && !handedBack[name] {
				unfinished = append(unfinished, name)
			}
		}
		if len(unfinished) > 0 {
			return Refuse("Not every lane is done ("+strings.Join(unfinished, ", ")+" still open), so the lanes cannot be joined yet. The line starts "+
				"a builder for each again: build.py lanes-open "+t+" --holder <holder>. A lane that cannot finish is handed "+
				"back to the ticket's builder instead: build.py hand-back "+t+" --lane <L> --reason \"<why>\".", "lanes-not-done")
		}
		var edited []string
		for _, name := range pyjson.Splitlines(Git(cell.Work(), "diff", "--name-only", "HEAD").Stdout) {
			if pyjson.Strip(name) != "" && !IsByproduct(name) {
				edited = append(edited, name)
			}
		}
		if len(edited) > 0 {
			shown := edited
			if len(shown) > 5 {
				shown = shown[:5]
			}
			branch := "its branch"
			if given := cell.Info.Get("branch"); pyjson.Truthy(given) {
				branch = pyjson.PyStr(given)
			}
			return Refuse("The ticket's own checkout has uncommitted changes to tracked files ("+strings.Join(shown, ", ")+"), so the ticket's branch "+
				"cannot be moved to the landed work. Nothing was landed, and every lane's work is kept. A person either commits them "+
				"on "+branch+" in "+cell.Work()+" (the join then lands the lanes on top of that commit, "+
				"and sets aside any lane that changed the same file) or "+SetAsideHint(cell.Work(), t, "before the join")+
				"; then run build.py join "+t+" again.", "cell-dirty")
		}
		startedAt := NowISO()
		record.Set("join_started_at", startedAt)
		record.Set("join_running", pyjson.M("since", startedAt, "pid", os.Getpid(), "host", hostname()))
		if err := SaveShared(cell); err != nil {
			return err
		}
		Telemetry(cell.Root, "gate.evaluated", "build", func() any {
			return pyjson.M("gate", "build.join", "outcome", "pass", "reason_code", "join-started", "overridden_by_reason", false, "lanes", len(views))
		})
		straySaved := []*pyjson.Map{}
		for _, name := range order {
			lane := views[name]
			var stray []string
			if pyjson.IsDir(lane.Work()) {
				stray = needChangedFiles(lane)
			}
			if len(stray) > 0 {
				item, err := SetAsideLaneFiles(cell, name, lane, stray)
				if err != nil {
					refusal, ok := AsBuildError(err)
					if !ok {
						return err
					}
					code = JoinRefused(cell, record, pyjson.M("status", "REFUSED", "refused", pyjson.M("code", refusal.Code, "reason", refusal.Message), "left", []any{}), nil)
					return nil
				}
				straySaved = append(straySaved, item)
			}
		}
		own := map[string]*pyjson.Map{}
		for _, name := range order {
			for _, task := range mapItems(orList(views[name].State.Get("tasks"))) {
				own[hashKey(key(task, "id"))] = task
			}
		}
		var tasks []*pyjson.Map
		for _, task := range cell.Tasks() {
			id := pyjson.PyStr(key(task, "id"))
			lane := LaneOf(cell, id)
			if lane == "" {
				continue
			}
			built := own[hashKey(key(task, "id"))]
			var laneCommit any
			if built != nil && pyjson.Equal(built.Get("status"), "done") {
				laneCommit = built.Get("commit")
			}
			tasks = append(tasks, pyjson.M("task", key(task, "id"), "lane", lane, "lane_commit", laneCommit))
		}
		joinRepo := filepath.Join(cell.Root, "lanes", "join", "repo")
		if err := os.MkdirAll(filepath.Dir(joinRepo), 0o777); err != nil {
			Raise(err)
		}
		runSuite := func(folder string) (*pyjson.Map, error) {
			target := cell
			if filepath.Clean(folder) != filepath.Clean(cell.Work()) {
				target = NewCheckout(cell, folder)
			}
			ran, err := needRunSuiteToPass(target, "join", nil)
			if err != nil {
				refusal, ok := AsBuildError(err)
				if !ok {
					return nil, err
				}
				return nil, landing.NewLandingError(refusal.Message, refusal.Code, "", nil)
			}
			if pyjson.Equal(ran.Get("exit_code"), 124) {
				return nil, landing.NewLandingError(needLimitWords(cell, ran, "run build.py join "+t+" again", "the whole suite"), joinLimitCode, "", nil)
			}
			return ran, nil
		}
		testFiles := map[string][]string{}
		laneFolders := map[string]string{}
		for _, name := range order {
			files := []string{}
			for _, item := range pyjson.List(orList(views[name].State.Get("test_files"))) {
				files = append(files, pyjson.PyStr(item))
			}
			testFiles[name] = files
			laneFolders[name] = views[name].Work()
		}
		laneBranches := map[string]string{}
		for _, entry := range entries {
			laneBranches[pyjson.PyStr(key(entry, "lane"))] = laneBranch(cell, entry)
		}
		fork := ""
		if given := record.Get("fork"); pyjson.Truthy(given) {
			fork = pyjson.PyStr(given)
		}
		result, err := landing.JoinLanes(cell.GitHome(), cell.Work(), joinRepo, "mach-lane/"+t+"/join", fork, tasks, testFiles, runSuite,
			landing.JoinOpts{LaneFolders: laneFolders, LaneBranches: laneBranches, MoveOnRed: true, KeepRef: func(name string) string { return SetAsideRef(cell, name) }})
		if err != nil {
			Raise(err)
		}
		if pyjson.Equal(result.Get("status"), "REFUSED") {
			code = JoinRefused(cell, record, result, straySaved)
			return nil
		}
		code = JoinRecord(cell, record, order, views, result, startedAt, straySaved)
		return nil
	})
	return code, err
}

// SetAsideLaneFiles is set_aside_lane_files(cell, landing, name, lane, stray): a lane's uncommitted files that no task
// holds, saved under a ref at the join and never landed; recorded as a deviation.
func SetAsideLaneFiles(cell *Cell, name string, lane *Cell, stray []string) (*pyjson.Map, error) {
	t := cell.TicketID
	prefix := "refs/mach/lane-files/" + t + "/" + name
	taken := pyjson.Split(Git(lane.Work(), "for-each-ref", "--format=%(refname)", prefix+"/").Stdout)
	ref := prefix + "/" + strconv.Itoa(len(taken)+1)
	saved, err := landing.SetAsideFiles(lane.Work(), stray, ref, "Uncommitted files in lane "+name+", set aside at the join ["+t+"]")
	if err != nil {
		var failed *landing.LandingError
		if !errors.As(err, &failed) {
			Raise(err)
		}
		shown := stray
		if len(shown) > 5 {
			shown = shown[:5]
		}
		return nil, Refuse("Lane "+name+" has uncommitted files no task holds ("+strings.Join(shown, ", ")+"), and the station could not save them, so the "+
			"join did not go on and nothing was changed: "+failed.Error()+". Run build.py join "+t+" again; if it fails the same way, "+
			"the Git error is in the lane's checkout at "+lane.Work()+".", "lane-files-not-saved")
	}
	where := `git -C "` + cell.Work() + `"`
	savedRef := pyjson.PyStr(saved.Get("ref"))
	paths := pyjson.List(saved.Get("paths"))
	item := pyjson.M("lane", name, "ref", saved.Get("ref"), "commit", saved.Get("commit"), "paths", saved.Get("paths"),
		"bring_back", where+" checkout "+savedRef+" -- <path>", "see", where+" show --stat "+savedRef)
	shownPaths := paths
	if len(shownPaths) > 10 {
		shownPaths = shownPaths[:10]
	}
	more := ""
	if len(paths) > 10 {
		more = " and " + strconv.Itoa(len(paths)-10) + " more"
	}
	cell.Deviation(nil, "lane-files-set-aside", "Lane "+name+" had uncommitted files that no task held ("+joinStrs(shownPaths, ", ")+more+"). The station saved them under "+
		savedRef+" (commit "+first10(saved.Get("commit"))+") and the join went on without them: they are not part of what landed. "+
		"To bring one back in the ticket's checkout: "+pyjson.PyStr(item.Get("bring_back"))+".")
	update := item.Copy()
	update.Set("by", "build station")
	lastDeviation(cell).Update(update)
	return item, nil
}

// JoinRefused is join_refused(cell, record, result, stray_saved): the join refused, nothing landed; recorded and said.
func JoinRefused(cell *Cell, record, result *pyjson.Map, straySaved []*pyjson.Map) int {
	refused := OrEmpty(result.Get("refused"))
	code := "landing-failed"
	if given := refused.Get("code"); pyjson.Truthy(given) {
		code = pyjson.PyStr(given)
	}
	left := result.Get("left")
	if !pyjson.Truthy(left) {
		left = []any{}
	}
	appendTo(record, "join_refusals", pyjson.M("at", NowISO(), "reason", code, "why", refused.Get("reason"), "commit", refused.Get("commit"), "left", left))
	record.Pop("join_running")
	if err := SaveShared(cell); err != nil {
		Raise(err)
	}
	Telemetry(cell.Root, "gate.evaluated", "build", func() any {
		return pyjson.M("gate", "build.join", "outcome", "refuse", "reason_code", code, "overridden_by_reason", false)
	})
	Answer(pyjson.M("status", "REFUSED", "landed", 0, "set_aside", []any{}, "suite", result.Get("suite"), "refused", refused, "left", left,
		"files_set_aside", mapsToAny(straySaved),
		"next", "Nothing was landed: the ticket's branch is where it was, and every lane and its work is kept. Put right what the "+
			"reason names, then run build.py join "+cell.TicketID+" again; the join starts over from the fork point."), true)
	return 1
}
