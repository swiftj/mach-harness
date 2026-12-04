package build

// build.py's lanes and lanes-open commands, and what they call: lane_status, next_ref, set_aside_ref, bring_back_words,
// not_this_build, make_lane_fresh, checked_out_elsewhere, remake_worktree, lane_whole_suite.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"mach/station/internal/landing"
	"mach/station/internal/pyjson"
	"mach/station/internal/workspace"
)

// pyException is a Python exception no `except (OSError, ValueError)` catches (AttributeError, TypeError, KeyError), for
// what build.py would fail on with a traceback.
type pyException struct{ Name, Msg string }

func (e *pyException) Error() string  { return e.Name + ": " + e.Msg }
func (e *pyException) PyName() string { return e.Name }

// appendTo is `d.setdefault(k, []).append(item)`.
func appendTo(d *pyjson.Map, k string, item any) {
	list, ok := d.SetDefault(k, []any{}).([]any)
	if !ok {
		Raise(&pyException{"AttributeError", "'" + k + "' is not a list"})
	}
	d.Set(k, append(list, item))
}

// lastDeviation is cell.state["deviations"][-1].
func lastDeviation(cell *Cell) *pyjson.Map {
	list := pyjson.List(cell.State.Get("deviations"))
	if len(list) == 0 {
		Raise(&pyException{"IndexError", "list index out of range"})
	}
	m := pyjson.Dict(list[len(list)-1])
	if m == nil {
		Raise(&pyException{"AttributeError", "a deviation is not a dict"})
	}
	return m
}

// strs is a list of JSON values as str() prints each.
func strs(items []any) []string {
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = pyjson.PyStr(item)
	}
	return out
}

// joinStrs is ", ".join(items) for a list that must hold only strings (else Python's TypeError).
func joinStrs(items []any, sep string) string {
	out := make([]string, len(items))
	for i, item := range items {
		s, ok := item.(string)
		if !ok {
			Raise(&pyException{"TypeError", fmt.Sprintf("sequence item %d: expected str instance", i)})
		}
		out[i] = s
	}
	return strings.Join(out, sep)
}

func toAnyList(items []string) []any {
	out := make([]any, len(items))
	for i, s := range items {
		out[i] = s
	}
	return out
}

func mapsToAny(items []*pyjson.Map) []any {
	out := make([]any, len(items))
	for i, m := range items {
		out[i] = m
	}
	return out
}

// first10 is str(value)[:10].
func first10(value any) string { return pyjson.Slice(pyjson.PyStr(value), 0, 10) }

// planOf is record["plan"], a dict.
func planOf(record *pyjson.Map) *pyjson.Map {
	plan := pyjson.Dict(key(record, "plan"))
	if plan == nil {
		Raise(&pyException{"AttributeError", "the lane plan is not a dict"})
	}
	return plan
}

// CmdLanes is cmd_lanes: the lane plan and each lane's status; reads only.
func CmdLanes(cell *Cell, args *Args) (int, error) {
	if err := cell.RequireStarted(); err != nil {
		return 0, err
	}
	record := LaneRecord(cell)
	t := cell.TicketID
	if record == nil {
		Answer(pyjson.M("ticket_id", t, "state", "none", "lanes", []any{}, "why", "This build has no lanes: its plan is built one task at a time."), true)
		return 0, nil
	}
	minutes := ClaimLimit(cell.Config)
	lanesOut := []any{}
	var statuses []string
	for _, entry := range recordLanes(record) {
		name := pyjson.PyStr(key(entry, "lane"))
		lane := NewLane(cell, name)
		done := 0
		for _, task := range mapItems(orList(lane.State.Get("tasks"))) {
			if pyjson.Equal(task.Get("status"), "done") {
				done++
			}
		}
		var workdir any
		if pyjson.IsDir(lane.Work()) {
			workdir = lane.Work()
		}
		last := lane.State.Get("last_step_at")
		if !pyjson.Truthy(last) {
			last = lane.State.Get("handed_at")
		}
		live := pyjson.Equal(lane.State.Get("status"), "open") && Fresh(last, minutes)
		status := LaneStatus(cell, entry)
		statuses = append(statuses, status)
		lanesOut = append(lanesOut, pyjson.M("lane", key(entry, "lane"), "tasks", key(entry, "tasks"), "files", key(entry, "files"), "status", status,
			"done", done, "workdir", workdir, "branch", entry.Get("branch"), "live", live, "last_step_at", lane.State.Get("last_step_at")))
	}
	plan := planOf(record)
	before := pyjson.List(orList(plan.Get("before")))
	beforeDone := true
	for _, task := range cell.Tasks() {
		if containsValue(before, key(task, "id")) && !pyjson.Equal(key(task, "status"), "done") {
			beforeDone = false
			break
		}
	}
	state := record.Get("state")
	var upcoming string
	switch {
	case pyjson.Equal(state, "planned"):
		upcoming = "build.py next " + t
		if beforeDone {
			upcoming = "build.py lanes-open " + t + " --holder <holder>"
		}
	case pyjson.Equal(state, "open"):
		upcoming = "build.py join " + t
		for _, status := range statuses {
			if status != "done" && status != "handed-back" {
				upcoming = "build.py lanes-open " + t + " --holder <holder>"
				break
			}
		}
	default:
		upcoming = "build.py next " + t
	}
	Answer(pyjson.M("ticket_id", t, "state", state, "setting", record.Get("setting"), "fork", record.Get("fork"),
		"ready", pyjson.Equal(state, "planned") && beforeDone, "before", plan.Get("before"), "after", plan.Get("after"),
		"lanes", lanesOut, "why", record.Get("why"), "next", upcoming), true)
	return 0, nil
}

// LaneStatus is lane_status(cell, entry): build.json's status, or for an open lane its own lane.json's.
func LaneStatus(cell *Cell, entry *pyjson.Map) string {
	if pyjson.Equal(entry.Get("status"), "open") {
		value := LoadJSON(filepath.Join(cell.Root, "lanes", pyjson.PyStr(key(entry, "lane")), "lane.json"), pyjson.NewMap())
		own := OrEmpty(value).Get("status")
		if pyjson.Equal(own, "open") || pyjson.Equal(own, "done") {
			return own.(string)
		}
		return "open"
	}
	return pyjson.PyStr(entry.Get("status"))
}

// NextRef is next_ref(cell, prefix): the next free numbered ref under prefix.
func NextRef(cell *Cell, prefix string) string {
	taken := pyjson.Split(Git(cell.GitHome(), "for-each-ref", "--format=%(refname)", prefix+"/").Stdout)
	has := map[string]bool{}
	for _, ref := range taken {
		has[ref] = true
	}
	number := len(taken) + 1
	for has[prefix+"/"+strconv.Itoa(number)] {
		number++
	}
	return prefix + "/" + strconv.Itoa(number)
}

// SetAsideRef is set_aside_ref(cell, lane): where a set-aside lane's tip is kept.
func SetAsideRef(cell *Cell, lane string) string {
	return NextRef(cell, "refs/mach/lanes-set-aside/"+cell.TicketID+"/"+lane)
}

// BringBackWords is bring_back_words(cell, ref, commits).
func BringBackWords(cell *Cell, ref string, commits []any) string {
	where := `git -C "` + cell.Work() + `"`
	shownItems := commits
	if len(shownItems) > 10 {
		shownItems = shownItems[:10]
	}
	parts := make([]string, len(shownItems))
	for i, sha := range shownItems {
		parts[i] = first10(sha)
	}
	shown := strings.Join(parts, ", ")
	if len(commits) > 10 {
		shown += " and " + strconv.Itoa(len(commits)-10) + " more"
	}
	words := where + " log " + ref + " shows them"
	if shown != "" {
		words += " (" + shown + ")"
	}
	return words + "; " + where + " cherry-pick <commit> brings one back"
}

// sortedList is sorted(items) for strings, duplicates kept.
func sortedList(items []any) []string {
	out := make([]string, len(items))
	for i, item := range items {
		s, ok := item.(string)
		if !ok {
			Raise(&pyException{"TypeError", "'<' not supported between instances"})
		}
		out[i] = s
	}
	sort.Strings(out)
	return out
}

// NotThisBuild is not_this_build(cell, lane, entry, fork, branch): why a lane's folder, branch or lane.json belongs to
// another build of this ticket, or "" (None).
func NotThisBuild(cell, lane *Cell, entry *pyjson.Map, fork, branch string) string {
	state := lane.State
	t := cell.TicketID
	if pyjson.Truthy(state) {
		if pyjson.Truthy(state.Get("build")) && !pyjson.Equal(state.Get("build"), cell.State.Get("started_at")) {
			return "its record was made for a build of " + t + " started at " + pyjson.PyStr(state.Get("build")) + ", not this one (" +
				pyjson.PyStr(cell.State.Get("started_at")) + ")"
		}
		if pyjson.Truthy(state.Get("fork")) && !pyjson.Equal(state.Get("fork"), fork) {
			return "its record starts from " + first10(state.Get("fork")) + ", not from this build's fork point " + pyjson.Slice(fork, 0, 10)
		}
		var ids []any
		for _, task := range mapItems(orList(state.Get("tasks"))) {
			ids = append(ids, task.Get("id"))
		}
		planned := pyjson.List(orList(entry.Get("tasks")))
		if len(ids) > 0 && !pyjson.Equal(ids, planned) {
			return "its record holds the tasks " + strings.Join(strs(ids), ", ") + ", not this build's " + joinStrs(planned, ", ")
		}
		mineByID := map[string]*pyjson.Map{}
		for _, task := range mapItems(orList(cell.State.Get("tasks"))) {
			mineByID[hashKey(key(task, "id"))] = task
		}
		for _, task := range mapItems(orList(state.Get("tasks"))) {
			mine := mineByID[hashKey(task.Get("id"))]
			if pyjson.Truthy(mine) && (!pyjson.Equal(mine.Get("text"), task.Get("text")) ||
				!pyjson.Equal(toAnyList(sortedList(pyjson.List(orList(mine.Get("files"))))), toAnyList(sortedList(pyjson.List(orList(task.Get("files"))))))) {
				return "its task " + pyjson.PyStr(task.Get("id")) + " is not the task of that name in this build's plan"
			}
		}
		return ""
	}
	tip := pyjson.Strip(Git(cell.GitHome(), "rev-parse", "--verify", "-q", "refs/heads/"+branch).Stdout)
	if tip != "" && tip != fork {
		return "its branch " + branch + " is at " + pyjson.Slice(tip, 0, 10) + ", but this build has not handed the lane out yet and starts it from " +
			pyjson.Slice(fork, 0, 10)
	}
	return ""
}

// MakeLaneFresh is make_lane_fresh(cell, landing, lane, entry, branch, why): a lane that belongs to another build is set
// aside where it can be brought back, and starts fresh for this build.
func MakeLaneFresh(cell, lane *Cell, entry *pyjson.Map, branch, why string) error {
	name := pyjson.PyStr(key(entry, "lane"))
	t := cell.TicketID
	var filesRef any
	if pyjson.IsDir(lane.Work()) && RegisteredWorktree(cell, lane.Work(), branch) {
		stray := needChangedFiles(lane)
		if len(stray) > 0 {
			saved, err := landing.SetAsideFiles(lane.Work(), stray, NextRef(cell, "refs/mach/lane-files/"+t+"/"+name),
				"Uncommitted files in lane "+name+", set aside when the lane was made fresh ["+t+"]")
			if err != nil {
				Raise(err) // build.py lets a LandingError here through
			}
			filesRef = saved.Get("ref")
		}
	}
	tip := pyjson.Strip(Git(cell.GitHome(), "rev-parse", "--verify", "-q", "refs/heads/"+branch).Stdout)
	commits := []any{}
	if tip != "" {
		commits = toAnyList(pyjson.Split(Git(cell.Work(), "rev-list", "--reverse", tip, "--not", "HEAD").Stdout))
	}
	var ref any
	if tip != "" && len(commits) > 0 {
		kept := SetAsideRef(cell, name)
		ref = kept
		if Git(cell.GitHome(), "update-ref", kept, tip).ReturnCode != 0 {
			return Refuse("Lane "+name+"'s branch "+branch+" belongs to another build, and the station could not keep its tip "+pyjson.Slice(tip, 0, 10)+" under "+
				kept+", so nothing was changed. Run build.py lanes-open "+t+" again; if it fails the same way, the Git error "+
				"is in the project's repository.", "lane-not-kept")
		}
	}
	ours := pyjson.Exists(lane.Work()) && RegisteredWorktree(cell, lane.Work(), branch)
	folders, branches := []string{}, []string{}
	if ours {
		folders = append(folders, lane.Work())
	}
	if tip != "" {
		branches = append(branches, branch)
	}
	left, err := landing.Remove(cell.GitHome(), folders, branches, "")
	if err != nil {
		Raise(err)
	}
	if len(left) > 0 {
		words := "Lane " + name + " belongs to another build and could not be cleared for this one: " + strings.Join(left, "; ") + ". Its work is kept"
		if ref != nil {
			words += " under " + ref.(string)
		}
		return Refuse(words+". Run build.py lanes-open "+t+" again once that is put right.", "lane-not-cleared")
	}
	var stateFile any
	if pyjson.IsFile(lane.StatePath) {
		folder := filepath.Join(LaneFolder(lane), "set-aside")
		number := 1
		for pyjson.Exists(filepath.Join(folder, strconv.Itoa(number))) {
			number++
		}
		if err := os.MkdirAll(filepath.Join(folder, strconv.Itoa(number)), 0o777); err != nil {
			Raise(err)
		}
		target := filepath.Join(folder, strconv.Itoa(number), "lane.json")
		if err := os.Rename(lane.StatePath, target); err != nil {
			Raise(err)
		}
		relative, _ := RelativeTo(target, cell.Root)
		stateFile = relative
	}
	lane.State = pyjson.NewMap()
	at := NowISO()
	appendTo(entry, "made_fresh", pyjson.M("at", at, "why", "another-build", "detail", why, "ref", ref, "files_ref", filesRef, "state_file", stateFile,
		"commits", commits))
	var kept []string
	if ref != nil {
		kept = append(kept, "its "+strconv.Itoa(len(commits))+" commit(s) are kept under "+ref.(string)+": "+BringBackWords(cell, ref.(string), commits))
	}
	if filesRef != nil {
		kept = append(kept, "its uncommitted files are kept under "+pyjson.PyStr(filesRef)+`: git -C "`+cell.Work()+`" checkout `+pyjson.PyStr(filesRef)+" -- <path> brings one back")
	}
	if stateFile != nil {
		kept = append(kept, "its earlier record is kept at "+stateFile.(string))
	}
	said := "there was nothing of its own to keep"
	if len(kept) > 0 {
		said = strings.Join(kept, "; ")
	}
	cell.Deviation(nil, "lane-made-fresh", "Lane "+name+" was made fresh for this build, because "+why+". Nothing was lost: "+said+".")
	lastDeviation(cell).Update(pyjson.M("lane", name, "ref", ref, "files_ref", filesRef, "state_file", stateFile, "commits", commits, "by", "build station"))
	Telemetry(cell.Root, "gate.evaluated", "build", func() any {
		return pyjson.M("gate", "build.lanes-open", "outcome", "pass", "reason_code", "lane-made-fresh", "overridden_by_reason", false, "lane", name)
	})
	return nil
}

// CheckedOutElsewhere is checked_out_elsewhere(cell, branch, repo): the folder of another worktree that has branch
// checked out, or "" (None).
func CheckedOutElsewhere(cell *Cell, branch, repo string) string {
	path := ""
	for _, line := range pyjson.Splitlines(Git(cell.GitHome(), "worktree", "list", "--porcelain").Stdout) {
		if rest, ok := strings.CutPrefix(line, "worktree "); ok {
			path = rest
		} else if line == "branch refs/heads/"+branch && path != "" && resolvePath(path) != resolvePath(repo) {
			return path
		}
	}
	return ""
}

// RemakeWorktree is remake_worktree(cell, lane, entry, branch, fork): a lane's missing worktree made again at its last
// recorded commit. Returns the branch and whether this call made it.
func RemakeWorktree(cell, lane *Cell, entry *pyjson.Map, branch, fork string) (string, bool, error) {
	home := cell.GitHome()
	Git(home, "worktree", "prune")
	name := pyjson.PyStr(key(entry, "lane"))
	var committed []string
	for _, task := range mapItems(orList(lane.State.Get("tasks"))) {
		if pyjson.Equal(task.Get("status"), "done") && pyjson.Truthy(task.Get("commit")) {
			committed = append(committed, pyjson.PyStr(key(task, "commit")))
		}
	}
	hasBranch := Git(home, "show-ref", "--verify", "-q", "refs/heads/"+branch).ReturnCode == 0
	elsewhere := ""
	if hasBranch {
		elsewhere = CheckedOutElsewhere(cell, branch, lane.Work())
	}
	if elsewhere != "" {
		start := fork
		if len(committed) > 0 {
			start = committed[len(committed)-1]
		}
		base, number := "mach-lane/"+cell.TicketID+"/"+name, 2
		for Git(home, "show-ref", "--verify", "-q", "refs/heads/"+base+"-"+strconv.Itoa(number)).ReturnCode == 0 {
			number++
		}
		old := branch
		branch = base + "-" + strconv.Itoa(number)
		if Git(home, "branch", branch, start).ReturnCode != 0 {
			return "", false, Refuse("Lane "+name+"'s branch "+old+" is checked out in "+elsewhere+", and Git could not make a new branch for the lane, so "+
				"nothing was changed. Run build.py lanes-open "+cell.TicketID+" again.", "lane-branch-failed")
		}
		entry.Set("branch", branch)
		lane.State.Set("branch", branch)
		appendTo(lane.State, "remade", pyjson.M("at", NowISO(), "branch", branch, "old_branch", old, "why", "checked-out-elsewhere"))
		cell.Deviation(nil, "lane-worktree-remade", "Lane "+name+"'s worktree was missing and its branch "+old+" is checked out in "+elsewhere+", which "+
			"is left as it is. The lane goes on on a new branch, "+branch+", made at its last recorded commit "+pyjson.Slice(start, 0, 10)+"; anything "+
			"committed on "+old+" since is kept there.")
		lastDeviation(cell).Update(pyjson.M("lane", name, "branch", branch, "old_branch", old, "by", "build station"))
		return branch, true, nil
	}
	if len(committed) > 0 && !hasBranch {
		last := committed[len(committed)-1]
		if Git(home, "cat-file", "-e", last+"^{commit}").ReturnCode == 0 && Git(home, "branch", branch, last).ReturnCode == 0 {
			hasBranch = true
		} else {
			lane.State.Set("restarted", pyjson.M("at", NowISO(), "why", "its branch "+branch+" and its commits were gone"))
			for _, task := range mapItems(orList(lane.State.Get("tasks"))) {
				for _, k := range task.Keys() {
					switch k {
					case "id", "kind", "text", "ids", "files":
					default:
						task.Pop(k)
					}
				}
				task.Set("status", "pending")
			}
			lane.State.Update(pyjson.M("status", "open", "deviations", []any{}, "test_files", append([]any{}, pyjson.List(orList(cell.State.Get("test_files")))...),
				"suite", "green"))
		}
	}
	return branch, !hasBranch, nil
}

// LaneWholeSuite is lane_whole_suite(cell): a new lane's whole_suite record.
func LaneWholeSuite(cell *Cell) *pyjson.Map {
	record := pyjson.NewMap()
	if given := pyjson.Dict(cell.State.Get("whole_suite")); given != nil {
		record = given.Copy()
	}
	record.Update(pyjson.M("runs", 0, "seconds_total", 0.0))
	record.Pop("heavy") // a lane counts its own heavy tier from nothing; the join adds it (fold_lane_heavy)
	return record
}

// handout is one lane handed out by lanes-open: (entry, lane, branch, seconds).
type handout struct {
	entry   *pyjson.Map
	lane    *Cell
	branch  string
	seconds any // nil or a float64
}

type madeWorktree struct {
	lane      *Cell
	branch    string
	newBranch bool
}

// CmdLanesOpen is cmd_lanes_open: make any missing lane worktree and say which lanes to start now.
func CmdLanesOpen(cell *Cell, args *Args) (int, error) {
	if err := cell.RequireStarted(); err != nil {
		return 0, err
	}
	t := cell.TicketID
	var (
		finished    bool
		code        int
		handed      []handout
		candidates  []*pyjson.Map
		room        int
		first       bool
		fork        string
		limitedBy   string
		ownPlace    bool
		madeFresh   []string
		holderValue string
	)
	err := LanesLock(cell, func() error {
		record := LaneRecord(cell)
		if record == nil {
			Answer(pyjson.M("status", "NONE_LEFT", "lanes", []any{}, "why", "This build has no lanes: its plan is built one task at a time.",
				"next", "build.py next "+t), true)
			finished = true
			return nil
		}
		if pyjson.Equal(record.Get("state"), "sequential") {
			Answer(pyjson.M("status", "SEQUENTIAL", "lanes", []any{}, "why", record.Get("why"), "next", "build.py next "+t), true)
			finished = true
			return nil
		}
		if pyjson.Equal(record.Get("state"), "joined") {
			Answer(pyjson.M("status", "NONE_LEFT", "lanes", []any{}, "why", "The lanes are joined.", "next", "build.py next "+t), true)
			finished = true
			return nil
		}
		holderValue = Str(args.Holder)
		if !HolderRe.MatchString(holderValue) {
			return Refuse("--holder must be the driver's holder token: 8 to 64 letters, digits, '-' or '_'.", "bad-holder")
		}
		if !pyjson.Equal(cell.Info.Get("stage"), "building") || pyjson.Truthy(cell.State.GetOr("loop", int64(0))) {
			return Refuse("Lanes open only in a ticket's first build, never in a revision round.", "wrong-stage")
		}
		beforeIDs := pyjson.List(orList(planOf(record).Get("before")))
		var before []string
		for _, task := range cell.Tasks() {
			if containsValue(beforeIDs, key(task, "id")) && !pyjson.Equal(key(task, "status"), "done") {
				before = append(before, pyjson.PyStr(key(task, "id")))
			}
		}
		if len(before) > 0 {
			return Refuse("The tasks before the lanes are not done yet ("+strings.Join(before, ", ")+"). The ticket's builder does them first: "+
				"build.py next "+t, "lanes-not-ready")
		}
		if args.Grant != nil && *args.Grant < 0 {
			return Refuse("--grant must be a whole number, 0 or more.", "bad-grant")
		}
		first = pyjson.Equal(record.Get("state"), "planned")
		if first {
			if _, err := needRecoverInterrupted(cell, "lanes-open"); err != nil {
				return err
			}
			suite := cell.State.Get("suite")
			if !pyjson.Equal(suite, "green") {
				why := "The ticket's test suite is " + pyjson.PyStr(suite) + " where the lanes would open, so no lane could start from a passing suite. The plan is " +
					"built one task at a time on the ticket's branch instead, as without lanes, and the ticket's builder makes the suite pass on the way: " +
					"build.py next " + t + " names the step."
				if !pyjson.Equal(suite, "red") {
					why += " If the suite is not known because the test command is missing or wrong: " + SetCommandsHint(t) + "."
				}
				code, finished = GoSequential(cell, record, why, 0, pyjson.M("suite", suite, "cause", "suite-not-green")), true
				return nil
			}
			dirty := needChangedFiles(cell)
			if len(dirty) > 0 {
				shown := dirty
				if len(shown) > 5 {
					shown = shown[:5]
				}
				return Refuse("The ticket's checkout has uncommitted changes ("+strings.Join(shown, ", ")+"), so the lanes cannot start from its last commit. Nothing "+
					"was opened. Every change belongs to a task: if a task before the lanes needs them, run its step "+
					"(build.py next "+t+"); otherwise a person "+SetAsideHint(cell.Work(), t, "before the lanes")+".", "uncommitted-changes")
			}
		}
		if given := record.Get("fork"); pyjson.Truthy(given) {
			fork = pyjson.PyStr(given)
		} else {
			fork = pyjson.Strip(Git(cell.Work(), "rev-parse", "HEAD").Stdout)
		}
		minutes := ClaimLimit(cell.Config)
		var held, done []string
		for _, entry := range recordLanes(record) {
			status := entry.Get("status")
			if pyjson.Equal(status, "joined") || pyjson.Equal(status, "set-aside") || pyjson.Equal(status, "handed-back") {
				continue
			}
			name := pyjson.PyStr(key(entry, "lane"))
			lane := NewLane(cell, name)
			branch := laneBranch(cell, entry)
			if stale := NotThisBuild(cell, lane, entry, fork, branch); stale != "" {
				if err := Sibling(cell.Project, "landing"); err != nil {
					return err
				}
				if err := MakeLaneFresh(cell, lane, entry, branch, stale); err != nil {
					return err
				}
				madeFresh = append(madeFresh, name)
			} else if pyjson.Truthy(lane.State.Get("tasks")) && pyjson.IsDir(lane.Work()) {
				if err := FileLock(LanesLockPath(cell.Root), func() error { _, err := needRecoverInterrupted(lane, "lanes-open"); return err }); err != nil {
					return err
				}
			}
			laneHolder := lane.State.Get("holder")
			last := lane.State.Get("last_step_at")
			if !pyjson.Truthy(last) {
				last = lane.State.Get("handed_at")
			}
			if pyjson.Equal(lane.State.Get("status"), "done") {
				done = append(done, name)
			} else if pyjson.Truthy(lane.State) && !pyjson.Equal(laneHolder, holderValue) && !args.TakeOver &&
				!containsValue(toAnyList(args.CarryOnFrom), laneHolder) && Fresh(last, minutes) {
				held = append(held, name)
			} else {
				candidates = append(candidates, entry)
			}
		}
		if len(candidates) == 0 {
			if pyjson.Dict(record.Get("waiting")) != nil {
				record.Set("waiting", nil)
				if err := SaveShared(cell); err != nil {
					return err
				}
			}
			if len(held) > 0 {
				return Refuse("Every lane left ("+strings.Join(held, ", ")+") is being built by another holder, whose builder called the station less "+
					"than factory.claim_minutes ("+strconv.Itoa(minutes)+") ago. This caller is not a person, so it starts no builder in them; a person who names "+
					"the ticket takes them over at once (run.py lanes-start, which passes --take-over for a person).", "lane-held")
			}
			if err := SaveShared(cell); err != nil {
				return err
			}
			Answer(pyjson.M("status", "NONE_LEFT", "lanes", []any{}, "why", "Every lane is done ("+strings.Join(done, ", ")+").",
				"next", "build.py join "+t), true)
			finished = true
			return nil
		}
		return BuildersLock(cell.Project, func() error {
			used, others := OthersUsing(cell, minutes)
			free := MaxBuilders(cell.Config) - used
			least := min(MaxLanes(cell.Config), free)
			if args.Grant != nil && int(*args.Grant) < least {
				least = int(*args.Grant)
			}
			room = least - len(held)
			limitedBy = "build.max_lanes " + strconv.Itoa(MaxLanes(cell.Config)) + "; factory.max_builders " + strconv.Itoa(MaxBuilders(cell.Config)) +
				", of which other tickets use " + strconv.Itoa(used)
			if args.Grant != nil {
				limitedBy += "; the line granted " + strconv.FormatInt(*args.Grant, 10)
			}
			if len(held) > 0 {
				limitedBy += "; " + strconv.Itoa(len(held)) + " of this ticket's lanes are at work for another holder"
			}
			ownPlace = room < 1 && len(held) == 0
			if ownPlace {
				room = 1
			}
			if first && min(room, len(candidates)) < 2 {
				why := "Only " + strconv.Itoa(max(room, 0)) + " builder(s) may run for this ticket now (" + limitedBy + "), so its plan is built one task at a time on the " +
					"ticket's branch, as without lanes."
				code, finished = GoSequential(cell, record, why, max(room, 0), pyjson.M("free_places", free, "others", mapsToAny(others), "cause", "no-free-places")), true
				return nil
			}
			counted := &placesUsed{used, others}
			if room < 1 {
				var names []string
				for _, entry := range candidates {
					names = append(names, pyjson.PyStr(key(entry, "lane")))
				}
				record.Set("waiting", WaitingRecord(cell, record, names, 0, counted))
				if err := SaveShared(cell); err != nil {
					return err
				}
				return Refuse("Every lane left that may start now waits for a place, and this ticket already has builders at work: lane(s) "+
					strings.Join(held, ", ")+", for another holder ("+limitedBy+"). Nothing is lost. Ask again when one is done or a place is free.", "no-free-place")
			}
			chosen := candidates
			if room < len(chosen) {
				chosen = chosen[:room]
			}
			var made []madeWorktree
			for _, entry := range chosen {
				name := pyjson.PyStr(key(entry, "lane"))
				lane := NewLane(cell, name)
				branch := laneBranch(cell, entry)
				var seconds any
				if pyjson.Exists(lane.Work()) {
					if !RegisteredWorktree(cell, lane.Work(), branch) {
						return Refuse(lane.Work()+" exists but is not this lane's worktree on "+branch+". Nothing was changed. Move that folder aside "+
							"(nothing in it is touched by the station), then run build.py lanes-open "+t+" again: the lane's "+
							"worktree is made again on its committed work.", "lane-folder-unknown")
					}
				} else {
					var newBranch bool
					var err error
					branch, newBranch, err = RemakeWorktree(cell, lane, entry, branch, fork)
					if err != nil {
						return err
					}
					if err := os.MkdirAll(LaneFolder(lane), 0o777); err != nil {
						Raise(err)
					}
					started := Monotonic()
					if err := workspace.Create(cell.GitHome(), lane.Work(), branch, fork); err != nil {
						var failed *workspace.WorkspaceError
						if !errors.As(err, &failed) {
							Raise(err)
						}
						for _, other := range made {
							workspace.Undo(cell.GitHome(), other.lane.Work(), other.branch, other.newBranch)
						}
						return Refuse("Lane "+name+"'s worktree could not be made, so no lane was opened. "+failed.Error(), "worktree-failed")
					}
					seconds = pyjson.Round(Monotonic()-started, 1)
					made = append(made, madeWorktree{lane, branch, newBranch})
					if pyjson.Truthy(lane.State.Get("tasks")) {
						if err := FileLock(LanesLockPath(cell.Root), func() error { _, err := needRecoverInterrupted(lane, "lanes-open"); return err }); err != nil {
							return err
						}
					}
				}
				handed = append(handed, handout{entry, lane, branch, seconds})
			}
			at := NowISO()
			for _, h := range handed {
				lane := h.lane
				if !pyjson.Truthy(lane.State.Get("tasks")) {
					wanted := pyjson.List(key(h.entry, "tasks"))
					state := pyjson.M("ticket_id", t, "lane", key(h.entry, "lane"), "branch", h.branch, "fork", fork, "status", "open",
						"opened_at", at, "made_at", at, "build", cell.State.Get("started_at"), "loop", 0, "hardening", false, "baseline", fork,
						"test_cmd", cell.State.Get("test_cmd"), "lint_cmd", cell.State.Get("lint_cmd"))
					for _, k := range []string{"test_file_cmd", "test_one", "test_file_check", "focused", "suite_mode"} {
						if cell.State.Has(k) {
							state.Set(k, pyjson.DeepCopy(cell.State.Get(k)))
						}
					}
					tasks := []any{}
					for _, task := range cell.Tasks() {
						if containsValue(wanted, key(task, "id")) {
							tasks = append(tasks, pyjson.DeepCopy(task))
						}
					}
					state.Update(pyjson.M("whole_suite", LaneWholeSuite(cell), "test_time", pyjson.M("focused_runs", 0, "focused_seconds", 0.0),
						"suite", "green", "test_files", append([]any{}, pyjson.List(orList(cell.State.Get("test_files")))...), "deviations", []any{},
						"tasks", tasks, "worktree_seconds", h.seconds, "started_at", nil, "last_step_at", nil))
					lane.State = state
				} else if h.seconds != nil {
					previous, _ := pyjson.Number(orZero(lane.State.Get("worktree_seconds")))
					lane.State.Set("worktree_seconds", pyjson.Round(previous+h.seconds.(float64), 1))
				}
				if laneHolder := lane.State.Get("holder"); pyjson.Truthy(laneHolder) && !pyjson.Equal(laneHolder, holderValue) {
					earlier := pyjson.M("holder", laneHolder, "until", at)
					if containsValue(toAnyList(args.CarryOnFrom), laneHolder) {
						earlier.Set("why", "carried on from a run known to have ended")
					}
					appendTo(lane.State, "earlier_holders", earlier)
				}
				status := "open"
				if pyjson.Equal(lane.State.Get("status"), "done") {
					status = "done"
				}
				lane.State.Update(pyjson.M("holder", holderValue, "handed_at", at, "branch", h.branch, "status", status))
				if err := WriteJSON(lane.StatePath, lane.State); err != nil {
					return err
				}
				h.entry.Set("status", "open")
				h.entry.Set("branch", h.branch)
			}
			if first {
				record.Update(pyjson.M("state", "open", "fork", fork, "opened_at", at))
			}
			var names []any
			for _, h := range handed {
				names = append(names, key(h.entry, "lane"))
			}
			appendTo(record, "batches", pyjson.M("at", at, "lanes", orEmptyList(names), "granted", room, "free_places", free, "others", mapsToAny(others)))
			var waiting []string
			for _, entry := range candidates[len(handed):] {
				waiting = append(waiting, pyjson.PyStr(key(entry, "lane")))
			}
			record.Set("waiting", WaitingRecord(cell, record, waiting, len(handed), counted))
			return SaveShared(cell)
		})
	})
	if err != nil {
		return 0, err
	}
	if finished {
		return code, nil
	}
	Telemetry(cell.Root, "gate.evaluated", "build", func() any {
		var names []any
		for _, h := range handed {
			names = append(names, key(h.entry, "lane"))
		}
		return pyjson.M("gate", "build.lanes-open", "outcome", "pass", "reason_code", nil, "overridden_by_reason", false,
			"lanes", orEmptyList(names), "granted", room, "first", first)
	})
	models := cell.Section("models")
	model := DefaultBuildModel
	if given, ok := models.Get("build").(string); ok && given != "" {
		model = given
	}
	agent := AgentType(cell.Project)
	lanesOut := []any{}
	for _, h := range handed {
		lanesOut = append(lanesOut, pyjson.M("lane", key(h.entry, "lane"), "tasks", key(h.entry, "tasks"), "workdir", h.lane.Work(), "branch", h.branch,
			"agent_type", agent, "model", model, "prompt", LanePrompt(cell, pyjson.PyStr(key(h.entry, "lane")), h.lane.Work(), holderValue)))
	}
	why := strconv.Itoa(len(handed)) + " lane(s) to start now, at once; "
	if len(candidates) > len(handed) {
		why += strconv.Itoa(len(candidates)-len(handed)) + " more after them. "
		why += FewerWords(len(handed), len(candidates), limitedBy, ownPlace)
	}
	why += "Each builder stops at LANE_DONE. When every lane is done: build.py join " + t + "."
	answer := pyjson.M("status", "OPEN", "lanes", lanesOut, "why", why, "fork", fork)
	if len(madeFresh) > 0 {
		answer.Set("made_fresh", madeFresh)
	}
	Answer(answer, true)
	return 0, nil
}

// laneBranch is `entry.get("branch") or f"mach-lane/{ticket}/{entry['lane']}"`.
func laneBranch(cell *Cell, entry *pyjson.Map) string {
	if branch := entry.Get("branch"); pyjson.Truthy(branch) {
		return pyjson.PyStr(branch)
	}
	return "mach-lane/" + cell.TicketID + "/" + pyjson.PyStr(key(entry, "lane"))
}

// orZero is `value or 0`.
func orZero(value any) any {
	if !pyjson.Truthy(value) {
		return int64(0)
	}
	return value
}

// orEmptyList is a list that is [] rather than None when nothing was added.
func orEmptyList(items []any) []any {
	if items == nil {
		return []any{}
	}
	return items
}
