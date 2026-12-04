package build

// build.py's "lanes (M22)", the classes and the routing: Lane and Checkout, check_holder, open_lane, route, lane_next,
// plan_lanes_at_start, registered_worktree and lane_prompt.

import (
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"mach/station/internal/lanes"
	"mach/station/internal/pyjson"
)

// laneCommandKeys is COMMAND_KEYS (build.py's set-commands part): ("test_cmd", "lint_cmd", "format_cmd") + TEST_RUN_KEYS.
var laneCommandKeys = []string{"test_cmd", "lint_cmd", "format_cmd", "test_file_cmd", "test_one", "test_file_check", "focused"}

// LaneKind is what makes a *Cell build.py's Lane: its folder lanes/<L>/, its worktree repo/ there, and its state lane.json.
type LaneKind struct {
	Folder string
}

// CheckoutKind is what makes a *Cell build.py's Checkout: the cell's settings and state with another checkout.
type CheckoutKind struct {
	WorkDir string
}

// NewLane is Lane(cell, name): the cell with its worktree, state and saving changed to the lane's. The lane's state is
// lane.json; when build.json records command changes, the commands are taken from build.json.
func NewLane(cell *Cell, name string) *Cell {
	folder := filepath.Join(cell.Root, "lanes", name)
	lane := &Cell{Project: cell.Project, TicketID: cell.TicketID, Root: cell.Root, Info: cell.Info, Config: cell.Config,
		Parent: cell, Kind: &LaneKind{Folder: folder}}
	laneName := name
	lane.Lane = &laneName
	lane.StatePath = filepath.Join(folder, "lane.json")
	lane.State = LoadMap(lane.StatePath)
	if pyjson.Truthy(lane.State) && pyjson.Truthy(cell.State.Get("command_changes")) {
		for _, k := range laneCommandKeys {
			if cell.State.Has(k) {
				lane.State.Set(k, cell.State.Get(k))
			} else {
				lane.State.Pop(k)
			}
		}
	}
	return lane
}

// IsLane is isinstance(cell, Lane).
func IsLane(cell *Cell) bool {
	_, ok := cell.Kind.(*LaneKind)
	return ok
}

// LaneFolder is a lane's folder (lane.folder); "" for a cell that is not a lane.
func LaneFolder(cell *Cell) string {
	if kind, ok := cell.Kind.(*LaneKind); ok {
		return kind.Folder
	}
	return ""
}

func laneName(cell *Cell) string {
	if cell.Lane == nil {
		return ""
	}
	return *cell.Lane
}

func (k *LaneKind) Work(c *Cell) string { return filepath.Join(k.Folder, "repo") }

// Save is Lane.save: lane.json written under the lanes' lock, merged with what is on disk now; a lane whose every task is
// done is marked done, and a lane of this ticket that waits says so again.
func (k *LaneKind) Save(c *Cell) error {
	return FileLock(LanesLockPath(c.Root), func() error {
		c.State = MergeLaneState(c.State, LoadMap(c.StatePath))
		c.State.Set("updated_at", NowISO())
		tasks := pyjson.List(orList(c.State.Get("tasks")))
		finished := false
		if pyjson.Equal(c.State.Get("status"), "open") && len(tasks) > 0 && allTasksDone(tasks) {
			c.State.Set("status", "done")
			c.State.Set("finished_at", NowISO())
			c.State.Set("final_suite", c.State.Get("suite"))
			finished = true
		}
		if err := WriteJSON(c.StatePath, c.State); err != nil {
			return err
		}
		if finished {
			RefreshWaitingOnDisk(c)
		}
		return nil
	})
}

func allTasksDone(tasks []any) bool {
	for _, item := range tasks {
		task := pyjson.Dict(item)
		if task == nil {
			Raise(&ValueError{Msg: "AttributeError: a task is not a dict"})
		}
		if !pyjson.Equal(task.Get("status"), "done") {
			return false
		}
	}
	return true
}

func (k *LaneKind) SaveInfo(c *Cell) error {
	return Refuse("A lane never writes cell.json.", "lane-state")
}

func (k *LaneKind) Tick(c *Cell, taskID string) error { return nil }

func (k *LaneKind) AllDoneHint(c *Cell) string {
	return "Lane " + laneName(c) + " is done. " + LaneDoneNext
}

// ForeignFiles is Lane.foreign_files: every file the lane plan gives another lane.
func ForeignFiles(lane *Cell) []string {
	record := LaneRecord(lane.Parent)
	if record == nil {
		record = pyjson.NewMap()
	}
	seen := map[string]bool{}
	var out []string
	for _, entry := range mapItems(orList(record.Get("lanes"))) {
		if pyjson.Equal(entry.Get("lane"), laneName(lane)) {
			continue
		}
		for _, name := range pyjson.List(orList(entry.Get("files"))) {
			s, ok := name.(string)
			if !ok {
				Raise(&ValueError{Msg: "TypeError: a file is not a str"})
			}
			if !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
	}
	sort.Strings(out)
	return out
}

// Touch is Lane.touch: every build.py call in a lane records that the lane is alive.
func Touch(lane *Cell) error {
	lane.State.Set("last_step_at", NowISO())
	if !pyjson.Truthy(lane.State.Get("started_at")) {
		lane.State.Set("started_at", lane.State.Get("last_step_at"))
	}
	return lane.Save()
}

// NewCheckout is Checkout(cell, work): the cell's settings and state (shared) with another checkout.
func NewCheckout(cell *Cell, work string) *Cell {
	return &Cell{Project: cell.Project, TicketID: cell.TicketID, Root: cell.Root, Info: cell.Info, Config: cell.Config, State: cell.State,
		StatePath: cell.StatePath, Parent: cell, Kind: &CheckoutKind{WorkDir: work}}
}

func (k *CheckoutKind) Work(c *Cell) string { return k.WorkDir }

// asCell runs one of Cell's own methods on a Checkout (which changes only where it works).
func (k *CheckoutKind) asCell(c *Cell, run func() error) error {
	c.Kind = nil
	defer func() { c.Kind = k }()
	return run()
}

func (k *CheckoutKind) Save(c *Cell) error     { return k.asCell(c, c.Save) }
func (k *CheckoutKind) SaveInfo(c *Cell) error { return k.asCell(c, c.SaveInfo) }
func (k *CheckoutKind) Tick(c *Cell, taskID string) error {
	return k.asCell(c, func() error { return c.Tick(taskID) })
}
func (k *CheckoutKind) AllDoneHint(c *Cell) string {
	var hint string
	_ = k.asCell(c, func() error { hint = c.AllDoneHint(); return nil })
	return hint
}

// CheckHolder is check_holder(cell, lane, holder): a lane's command given --holder runs only for the lane's holder now.
func CheckHolder(cell, lane *Cell, holder *string) error {
	current := lane.State.Get("holder")
	if Given(holder) && pyjson.Truthy(current) && !pyjson.Equal(*holder, current) {
		handed := lane.State.Get("handed_at")
		when := "a later time"
		if pyjson.Truthy(handed) {
			when = pyjson.PyStr(handed)
		}
		name := laneName(lane)
		return Refuse("Lane "+name+" of "+cell.TicketID+" has been taken over: it was handed to another holder at "+
			when+", so this builder's work on it stops here. Stop and report, and leave the "+
			"lane's files as they are. Nothing is lost: every task this lane completed is committed on its branch and recorded, and "+
			"the new holder's builder carries on from build.py next "+cell.TicketID+" --lane "+name+".", "lane-taken-over")
	}
	return nil
}

// OpenLane is open_lane(cell, name, holder, step): the lane a builder works in, refused unless it is open and handed out
// (to holder, when the call names one); records the call.
func OpenLane(cell *Cell, name string, holder *string, step string) (*Cell, error) {
	record := LaneRecord(cell)
	t := cell.TicketID
	if record == nil {
		return nil, Refuse(t+" is not built in lanes; there is no lane "+name+". Run: build.py next "+t, "no-lanes")
	}
	entry := LaneRecordOf(record, name)
	if !pyjson.Truthy(entry) {
		return nil, Refuse(t+" has no lane "+name+". Its lanes: "+strings.Join(laneNames(record), ", ")+".", "unknown-lane")
	}
	status := entry.Get("status")
	if pyjson.Equal(record.Get("state"), "joined") || pyjson.Equal(status, "joined") || pyjson.Equal(status, "set-aside") {
		return nil, Refuse("Lane "+name+" of "+t+" has been joined; nothing more is built in it. Run: build.py next "+t, "lane-joined")
	}
	if pyjson.Equal(status, "handed-back") {
		why := OrEmpty(entry.Get("handed_back")).Get("reason")
		words := "it could not finish"
		if pyjson.Truthy(why) {
			words = pyjson.PyStr(why)
		}
		return nil, Refuse("Lane "+name+" of "+t+" was handed back to the ticket's builder ("+words+"), so nothing more is built in it. Stop and report. "+
			"Its finished tasks land at the join, and its other tasks are built on the ticket's branch, one at a time, after it.", "lane-handed-back")
	}
	if !pyjson.Equal(record.Get("state"), "open") || pyjson.Equal(status, "planned") {
		return nil, Refuse("Lane "+name+" of "+t+" is not open yet; the line opens it (build.py lanes-open).", "lane-not-open")
	}
	lane := NewLane(cell, name)
	if !pyjson.Truthy(lane.State.Get("tasks")) || !pyjson.IsDir(lane.Work()) {
		return nil, Refuse("Lane "+name+" of "+t+" has no worktree; the line makes it again with build.py lanes-open.", "lane-not-open")
	}
	if err := CheckHolder(cell, lane, holder); err != nil {
		return nil, err
	}
	err := FileLock(LanesLockPath(cell.Root), func() error {
		lane.State = MergeLaneState(lane.State, LoadMap(lane.StatePath))
		recovered, err := needRecoverInterrupted(lane, step)
		if err != nil {
			return err
		}
		lane.Recovered = recovered
		return Touch(lane)
	})
	if err != nil {
		return nil, err
	}
	if _, err := EnsureSetup(lane, true, false, false); err != nil {
		return nil, err
	}
	return lane, nil
}

// Route is route(cell, task_id, holder, step): where red, green and done work on a task, its lane while the lanes are open,
// else the cell.
func Route(cell *Cell, taskID string, holder *string, step string) (*Cell, error) {
	if IsLane(cell) {
		return cell, nil
	}
	record := LaneRecord(cell)
	if record == nil {
		return cell, nil
	}
	name := LaneOf(cell, taskID)
	if pyjson.Equal(record.Get("state"), "open") {
		if name == "" {
			known := false
			for _, task := range mapItems(orList(cell.State.Get("tasks"))) {
				if pyjson.Equal(key(task, "id"), taskID) {
					known = true
					break
				}
			}
			if !known {
				return cell, nil
			}
			return nil, Refuse(LanesOpenRefusal(cell, record), "lanes-open")
		}
		return OpenLane(cell, name, holder, step)
	}
	if pyjson.Equal(record.Get("state"), "planned") && name != "" {
		first := cell.NextTask()
		if first != nil && pyjson.Equal(key(first, "id"), taskID) {
			return nil, Refuse(taskID+" is built in lane "+name+", and the lanes are not open yet. "+LanesNext, "lanes-not-open")
		}
	}
	return cell, nil
}

// LaneNext is lane_next(cell, name, holder): `next --lane L`, the lane's next task or LANE_DONE.
func LaneNext(cell *Cell, name string, holder *string) (int, error) {
	lane, err := OpenLane(cell, name, holder, "next")
	if err != nil {
		return 0, err
	}
	task := lane.NextTask()
	if task == nil {
		Answer(pyjson.M("status", "LANE_DONE", "lane", name, "next", LaneDoneNext), true)
		return 0, nil
	}
	tasks := lane.Tasks()
	done := 0
	for _, t := range tasks {
		if pyjson.Equal(key(t, "status"), "done") {
			done++
		}
	}
	kind := key(task, "kind")
	step, ok := StepFor[pyjson.PyStr(kind)]
	if _, isStr := kind.(string); !isStr || !ok {
		Raise(&ValueError{Msg: "KeyError: " + pyjson.PyRepr(kind)})
	}
	var files any = key(task, "files")
	if !pyjson.Truthy(files) {
		files = "The plan names no files for this task."
	}
	var brief any
	if path := BriefPath(cell); path != "" {
		brief = path
	}
	ids := []string{}
	for _, id := range pyjson.List(key(task, "ids")) {
		ids = append(ids, pyjson.PyStr(id))
	}
	Answer(pyjson.M("task", key(task, "id"), "kind", kind, "complete_with", step, "text", key(task, "text"), "files", files,
		"progress", strconv.Itoa(done)+" of "+strconv.Itoa(len(tasks))+" done in lane "+name, "suite", key(lane.State, "suite"),
		"workdir", lane.Work(), "lane", name, "spec", needSpecExcerpt(cell, ids), "brief", brief, "adrs_for_task", AdrsForTask(cell, task)), false)
	return 0, nil
}

// PlanLanesAtStart is plan_lanes_at_start(cell, text, args): the lane plan `start` records, or nil (then nothing about lanes
// is written and the build is as before).
func PlanLanesAtStart(cell *Cell, text string, args *Args) *pyjson.Map {
	setting := MaxLanes(cell.Config)
	if setting < 2 || pyjson.Truthy(cell.State.Get("hardening")) || Given(args.NoBaseline) || !pyjson.Equal(cell.State.Get("suite"), "green") {
		return nil
	}
	if pyjson.Equal(cell.Info.Get("kind"), "small") && !pyjson.Truthy(cell.Info.Get("widened")) {
		return nil
	}
	if Sibling(cell.Project, "lanes") != nil {
		return nil
	}
	if !lanes.UsesAdditions(text) {
		return nil
	}
	tasks, touch := ParsePlan(text)
	copyTasks := func() []any {
		out := make([]any, len(tasks))
		for i, task := range tasks {
			out[i] = pyjson.DeepCopy(task)
		}
		return out
	}
	if len(lanes.Problems(text, copyTasks(), pyjson.DeepCopy(touch).(*pyjson.Map))) > 0 {
		return nil
	}
	lanePlan := lanes.Plan(text, copyTasks(), pyjson.DeepCopy(touch).(*pyjson.Map))
	planned := mapItems(lanePlan.Get("lanes"))
	if len(planned) < 2 {
		return nil
	}
	plan := pyjson.NewMap()
	for _, k := range []string{"before", "after", "joined_because", "single_reason"} {
		plan.Set(k, lanePlan.Get(k))
	}
	entries := []any{}
	for _, entry := range planned {
		entries = append(entries, pyjson.M("lane", key(entry, "lane"), "tasks", key(entry, "tasks"), "files", key(entry, "files"), "status", "planned",
			"branch", "mach-lane/"+cell.TicketID+"/"+pyjson.PyStr(key(entry, "lane"))))
	}
	return pyjson.M("state", "planned", "setting", setting, "planned_at", NowISO(), "fork", nil, "plan", plan, "lanes", entries)
}

// RegisteredWorktree is registered_worktree(cell, repo, branch): whether repo is a worktree Git knows, on branch.
func RegisteredWorktree(cell *Cell, repo, branch string) bool {
	listed := pyjson.Splitlines(Git(cell.GitHome(), "worktree", "list", "--porcelain").Stdout)
	paths := map[string]bool{}
	for _, line := range listed {
		if rest, ok := strings.CutPrefix(line, "worktree "); ok {
			paths[resolvePath(rest)] = true
		}
	}
	return paths[resolvePath(repo)] && pyjson.Strip(Git(repo, "symbolic-ref", "-q", "--short", "HEAD").Stdout) == branch
}

// resolvePath is str(Path(p).resolve()) (non-strict: what does not exist is kept as written).
func resolvePath(p string) string {
	resolved, err := pyjson.Resolve(p)
	if err != nil {
		return p
	}
	return resolved
}

// LanePrompt is lane_prompt(cell, name, work, holder).
func LanePrompt(cell *Cell, name, work, holder string) string {
	t := cell.TicketID
	return "Build lane " + name + " of MACH ticket " + t + ". Follow the build skill's section 'Building one lane': run " +
		"build.py next " + t + " --lane " + name + " --holder " + holder + ", give the same --holder " + holder + " to red, green, done and " +
		"hand-back, work only in " + work + ", and stop when it answers LANE_DONE."
}
