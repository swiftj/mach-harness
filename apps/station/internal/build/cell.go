package build

// The Cell class: one ticket's state in the project (cell.json, build.json, the settings), and find_project.

import (
	"strings"

	"mach/station/internal/pyjson"
	"mach/station/internal/workspace"
)

// CellKind is what a subclass of Cell changes (Lane, Checkout): where it works and what saving, ticking and the
// all-done hint do. A Cell whose Kind is nil is the ticket's own cell. Code that asks `isinstance(cell, Lane)` asks
// `_, ok := cell.Kind.(*LaneKind)` of the type the lanes' author defines.
type CellKind interface {
	Work(c *Cell) string
	Save(c *Cell) error
	SaveInfo(c *Cell) error
	Tick(c *Cell, taskID string) error
	AllDoneHint(c *Cell) string
}

// Cell is build.py's Cell. Info, Config and State are the dicts the Python holds (cell.json, .factory/config.json and
// build.json), kept as *pyjson.Map so order and number types survive a save; change them in place and call Save or
// SaveInfo, as the Python does.
type Cell struct {
	Project   string // the project's folder (absolute, as str(Path) prints it)
	TicketID  string
	Root      string // <project>/.factory/worktrees/<ticket>
	Info      *pyjson.Map
	Config    *pyjson.Map
	StatePath string
	State     *pyjson.Map

	Lane      *string     // the lane a Lane works in; nil for the cell's own checkout (Python's class attribute lane = None)
	Recovered *pyjson.Map // a task an interrupted step committed, recorded when this lane was opened
	FreshMain *pyjson.Map // what the last bring_up_to_date took "main" to be (freshest_main)
	Parent    *Cell       // a Lane's or Checkout's cell (Lane.cell); nil for the cell itself
	Kind      CellKind    // nil for the cell itself
}

// NewCell is Cell(project, ticket_id): refuses a ticket ID that cannot name a folder (bad-ticket-id) and a ticket with no
// cell.json object (no-cell).
func NewCell(project, ticketID string) (*Cell, error) {
	if !TicketIDRe.MatchString(ticketID) {
		return nil, Refuse("'"+ticketID+"' is not a usable ticket ID.", "bad-ticket-id")
	}
	c := &Cell{Project: project, TicketID: ticketID}
	c.Root = pyjson.Join(project, ".factory", "worktrees", ticketID)
	c.Info = pyjson.Dict(LoadJSON(pyjson.Join(c.Root, "cell.json"), nil))
	if c.Info == nil {
		return nil, Refuse("MACH has no work on this machine for "+ticketID+". Groom the ticket with the intent skill first.", "no-cell")
	}
	c.Config = pyjson.Dict(LoadJSON(pyjson.Join(project, ".factory", "config.json"), pyjson.NewMap()))
	if c.Config == nil {
		c.Config = pyjson.NewMap()
	}
	c.StatePath = pyjson.Join(c.Root, "build.json")
	c.State = LoadMap(c.StatePath)
	return c, nil
}

// Work is the `work` property: the checkout the ticket's changes are made in.
func (c *Cell) Work() string {
	if c.Kind != nil {
		return c.Kind.Work(c)
	}
	if isolation, _ := c.Info.Get("isolation").(string); isolation == "worktree" {
		return pyjson.Join(c.Root, "repo")
	}
	return c.Project
}

// GitHome is the `git_home` property: where the Git that holds the ticket's branch runs (the ticket's clone when its
// checkout is a clone, else the project, whose refs a worktree shares).
func (c *Cell) GitHome() string {
	if isolation, _ := c.Info.Get("isolation").(string); isolation == "worktree" {
		return workspace.GitHome(c.Project, c.Work())
	}
	return c.Project
}

// Section is section(name): config[name] when it is a dict, else a new empty one.
func (c *Cell) Section(name string) *pyjson.Map {
	if m := pyjson.Dict(c.Config.Get(name)); m != nil {
		return m
	}
	return pyjson.NewMap()
}

// SaveInfo writes cell.json: json.dumps(info, indent=2) (ASCII) and a newline, updated_at set first.
func (c *Cell) SaveInfo() error {
	if c.Kind != nil {
		return c.Kind.SaveInfo(c)
	}
	return c.saveInfoAsCell()
}

// saveInfoAsCell is Cell.save_info itself, which a Checkout inherits.
func (c *Cell) saveInfoAsCell() error {
	c.Info.Set("updated_at", NowISO())
	return WriteText(pyjson.Join(c.Root, "cell.json"), pyjson.DumpsWith(c.Info, pyjson.Options{Indent: 2, EnsureASCII: true})+"\n")
}

// Save writes build.json: json.dumps(state, indent=2, ensure_ascii=False) and a newline, updated_at set first.
func (c *Cell) Save() error {
	if c.Kind != nil {
		return c.Kind.Save(c)
	}
	return c.saveAsCell()
}

// saveAsCell is Cell.save itself, which a Checkout inherits.
func (c *Cell) saveAsCell() error {
	c.State.Set("updated_at", NowISO())
	return WriteText(c.StatePath, pyjson.Pretty(c.State)+"\n")
}

// Tick marks the task done in plan.md. A lane never writes plan.md.
func (c *Cell) Tick(taskID string) error {
	if c.Kind != nil {
		return c.Kind.Tick(c, taskID)
	}
	return TickPlan(c, taskID)
}

func (c *Cell) AllDoneHint() string {
	if c.Kind != nil {
		return c.Kind.AllDoneHint(c)
	}
	return c.allDoneHintAsCell()
}

// allDoneHintAsCell is Cell's own hint, which a Checkout inherits.
func (c *Cell) allDoneHintAsCell() string {
	return "All tasks are done. Run: build.py finish " + c.TicketID
}

// RequireStarted refuses a build that has not started (no tasks in build.json).
func (c *Cell) RequireStarted() error {
	if !pyjson.Truthy(c.State.Get("tasks")) {
		return Refuse("Building has not started for "+c.TicketID+". Run: build.py start "+c.TicketID, "not-started")
	}
	return nil
}

// Tasks is state["tasks"] as dicts. A missing list, or an item that is not a dict, is the KeyError or TypeError Python
// raises (Raise).
func (c *Cell) Tasks() []*pyjson.Map {
	if !c.State.Has("tasks") {
		Raise(&pyException{"KeyError", "'tasks'"})
	}
	list := pyjson.List(c.State.Get("tasks"))
	out := make([]*pyjson.Map, 0, len(list))
	for _, item := range list {
		m := pyjson.Dict(item)
		if m == nil {
			Raise(&pyException{"TypeError", "a task is not a dict"})
		}
		out = append(out, m)
	}
	return out
}

// Task is task(task_id): the task with that ID, or the unknown-task refusal naming every task.
func (c *Cell) Task(taskID string) (*pyjson.Map, error) {
	tasks := c.Tasks()
	for _, task := range tasks {
		if pyjson.Equal(key(task, "id"), taskID) {
			return task, nil
		}
	}
	ids := make([]string, len(tasks))
	for i, task := range tasks {
		ids[i] = pyjson.PyStr(key(task, "id"))
	}
	return nil, Refuse(taskID+" is not a task in this plan. Tasks: "+strings.Join(ids, ", ")+".", "unknown-task")
}

// NextTask is next_task(): the first task not done, or nil.
func (c *Cell) NextTask() *pyjson.Map {
	for _, task := range c.Tasks() {
		if !pyjson.Equal(key(task, "status"), "done") {
			return task
		}
	}
	return nil
}

// Deviation is deviation(task_id, kind, detail): one recorded override in build.json's deviations. taskID is a string
// or nil (None).
func (c *Cell) Deviation(taskID any, kind, detail string) {
	list := c.State.SetDefault("deviations", []any{})
	items, ok := list.([]any)
	if !ok {
		Raise(&pyException{"AttributeError", "deviations is not a list"})
	}
	c.State.Set("deviations", append(items, pyjson.M("task", taskID, "type", kind, "detail", detail, "loop", c.State.GetOr("loop", int64(0)), "at", NowISO())))
}

// ReportOverrides is report_overrides(task_id): one gate.evaluated record for each override this step recorded.
func (c *Cell) ReportOverrides(taskID any) {
	_ = Catch(func() error { // except Exception: telemetry only
		loop := c.State.GetOr("loop", int64(0))
		for _, raw := range pyjson.List(c.State.Get("deviations")) {
			item := pyjson.Dict(raw)
			if item == nil {
				Raise(&pyException{"AttributeError", "a deviation is not a dict"})
			}
			if !pyjson.Equal(item.Get("task"), taskID) || !pyjson.Equal(item.Get("loop"), loop) {
				continue
			}
			Telemetry(c.Root, "gate.evaluated", "build", func() any {
				typ := item.Get("type")
				gate := typ
				if name, ok := typ.(string); ok {
					if mapped, ok := OverriddenGate[name]; ok {
						gate = mapped
					}
				}
				return pyjson.M("gate", gate, "outcome", "override", "reason_code", typ, "overridden_by_reason", true, "task", taskID)
			})
		}
		return nil
	})
}

// key is d[k]: the value, or the KeyError Python raises (Raise).
func key(d *pyjson.Map, k string) any {
	if !d.Has(k) {
		Raise(&pyException{"KeyError", pyjson.PyRepr(k)})
	}
	return d.Get(k)
}

// Key is d[k] for the other authors: the value, or the KeyError Python raises.
func Key(d *pyjson.Map, k string) any { return key(d, k) }

// OrEmpty is `(v or {})` followed by a dict method: a new empty dict for a falsy value, the dict itself, or (for a
// truthy value that is not a dict) the AttributeError Python raises.
func OrEmpty(v any) *pyjson.Map {
	if !pyjson.Truthy(v) {
		return pyjson.NewMap()
	}
	if m := pyjson.Dict(v); m != nil {
		return m
	}
	Raise(&pyException{"AttributeError", pyjson.PyRepr(v) + " has no attribute 'get'"})
	return nil
}

// FindProject is find_project(start): the project a folder belongs to (the folder above .factory/worktrees/<ticket> for
// a ticket's checkout, else the nearest folder with .factory, then with .git), or start itself.
func FindProject(start string) (string, error) {
	start, err := pyjson.Resolve(start)
	if err != nil {
		return "", err
	}
	parts := pathParts(start)
	for index := len(parts) - 2; index > 0; index-- {
		if parts[index] == "worktrees" && parts[index-1] == ".factory" {
			return joinParts(parts[:index-1]), nil
		}
	}
	for _, marker := range []string{".factory", ".git"} {
		for folder := start; ; {
			if pyjson.Exists(pyjson.Join(folder, marker)) {
				return folder, nil
			}
			parent := parentOf(folder)
			if parent == folder {
				break
			}
			folder = parent
		}
	}
	return start, nil
}

// pathParts is Path(p).parts for an absolute path: "/" and then each name.
func pathParts(p string) []string {
	out := []string{"/"}
	for _, part := range strings.Split(p, "/") {
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

// joinParts is str(Path(*parts)).
func joinParts(parts []string) string {
	if len(parts) == 0 {
		return "."
	}
	if parts[0] == "/" {
		return "/" + strings.Join(parts[1:], "/")
	}
	return pyjson.Join(parts[0], parts[1:]...)
}

func parentOf(p string) string {
	i := strings.LastIndex(p, "/")
	if i <= 0 {
		return "/"
	}
	return p[:i]
}
