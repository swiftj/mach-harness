package work

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/refusal"
	"mach/internal/store"
)

var (
	// TicketIDRE is the form of a ticket's ID, which is also its folder's name.
	TicketIDRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*(?:\.[A-Za-z0-9_-]+)*$`)
	sliceIDRE  = regexp.MustCompile(`^SLICE-\d{3,}$`)
)

// ExecutionEnv is set by the Factory's executor for work it supervises; it is absent when a person drives.
const ExecutionEnv = "MACH_EXECUTION_ID"

// ExecutionProjectEnv is set beside ExecutionEnv: the folder of the one project the execution works in. Every mach
// command inside the execution is refused for any other project (the command tree checks it once).
const ExecutionProjectEnv = "MACH_EXECUTION_PROJECT"

// Env is what a ticket's code takes from the outside world: the clock and the environment. A command passes its
// *cli.Call's (EnvOf); a test passes its own.
type Env struct {
	Now    func() time.Time
	Getenv func(string) string
}

// EnvOf is a command's clock and environment.
func EnvOf(c *cli.Call) Env { return Env{Now: c.Now, Getenv: c.Env} }

func (e Env) now() time.Time {
	if e.Now == nil {
		return time.Now().UTC()
	}
	return e.Now().UTC()
}

func (e Env) getenv(name string) string {
	if e.Getenv == nil {
		return os.Getenv(name)
	}
	return e.Getenv(name)
}

// Supervised reports whether this runs inside an execution the Factory supervises, where no person is present to decide.
func (e Env) Supervised() bool { return e.getenv(ExecutionEnv) != "" }

// stamp is cell.json's time form, "2026-12-04T09:15:02+00:00".
func (e Env) stamp() string { return store.Stamp(e.now()) }

// Ticket is one ticket's folder in a project. It is cheap: nothing is read until asked for.
type Ticket struct {
	Project string // the project's own folder, absolute
	ID      string
	Dir     string // .factory/worktrees/<ID>
	Env     Env
}

// CheckID refuses a ticket ID that cannot be a folder's name.
func CheckID(id string) error {
	if !TicketIDRE.MatchString(id) || strings.HasSuffix(id, ".lock") {
		return refusal.Newf("ticket-id-invalid", "'%s' is not a usable ticket ID.", id).
			Then("Use letters, digits, '-', '_' and '.', such as LOCAL-001 or GIT-1042.")
	}
	return nil
}

// At is the ticket id in project, whether or not MACH has started it.
func At(project, id string, env Env) (*Ticket, error) {
	if err := CheckID(id); err != nil {
		return nil, err
	}
	return &Ticket{Project: project, ID: id, Dir: store.In(project).Ticket(id), Env: env}, nil
}

// Find is a ticket MACH has started on this machine (its cell.json exists); refused under no-cell otherwise.
func Find(c *cli.Call, id string) (*Ticket, error) { return FindIn(c.Project, id, EnvOf(c)) }

// FindIn is Find without a command.
func FindIn(project, id string, env Env) (*Ticket, error) {
	t, err := At(project, id, env)
	if err != nil {
		return nil, err
	}
	if !t.Started() {
		return nil, noCell(id)
	}
	return t, nil
}

func noCell(id string) error {
	return refusal.Newf("no-cell", "MACH has no work on this machine for %s.", id).Then(fmt.Sprintf("Run: mach intent open %s", id))
}

// Path is a file in the ticket's folder.
func (t *Ticket) Path(name ...string) string {
	return filepath.Join(append([]string{t.Dir}, name...)...)
}

// Started reports whether the ticket's cell.json is there.
func (t *Ticket) Started() bool {
	info, err := os.Stat(t.Path("cell.json"))
	return err == nil && info.Mode().IsRegular()
}

// Cell reads cell.json.
func (t *Ticket) Cell() (*Cell, error) {
	var c Cell
	if err := store.Read(t.Path("cell.json"), &c); err != nil {
		if store.Missing(err) {
			return nil, noCell(t.ID)
		}
		return nil, fmt.Errorf("reading the record of %s: %w", t.ID, err)
	}
	return &c, nil
}

// Update changes cell.json under its lock: it is read afresh, changed, stamped with updated_at and written whole. If
// change returns an error nothing is written. A ticket with no cell.json is refused under no-cell.
func (t *Ticket) Update(change func(*Cell) error) (*Cell, error) {
	if !t.Started() {
		return nil, noCell(t.ID)
	}
	var c Cell
	err := store.Update(t.Path("cell.json"), &c, func(c *Cell) error {
		if err := change(c); err != nil {
			return err
		}
		c.UpdatedAt = t.Env.stamp()
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// create writes a new cell.json for a ticket being opened.
func (t *Ticket) create(c *Cell) error {
	c.UpdatedAt = t.Env.stamp()
	return store.Write(t.Path("cell.json"), c)
}

// Move sets the ticket's stage, refusing a move the line does not make (stage-not-allowed) and one from a stage the
// ticket is no longer at (moved: another station moved it first).
func (t *Ticket) Move(from, to Stage) (*Cell, error) {
	return t.Update(func(c *Cell) error {
		if c.Stage != from {
			return refusal.Newf("moved", "%s moved on meanwhile: it is '%s' now, not '%s'. Nothing was changed.", t.ID, c.Stage, from)
		}
		if !CanMove(from, to) {
			return refusal.Newf("stage-not-allowed", "%s is '%s', and the line does not move a ticket from there to '%s'. Nothing was changed.", t.ID, from, to)
		}
		c.Stage = to
		return nil
	})
}

// Work is the folder the ticket's code, contracts and spec are written in: its own working copy, or the project's own
// folder for a project without Git history.
func (t *Ticket) Work(c *Cell) string {
	if c.Isolation == "worktree" {
		return t.Path("repo")
	}
	return t.Project
}

// Log is the ticket's lifecycle log.
func (t *Ticket) Log() *Log { return &Log{Dir: t.Dir, Env: t.Env} }

// Config is the project's settings; an unreadable settings file is refused, never guessed past.
func (t *Ticket) Config() (*config.Config, error) { return loadConfig(t.Project) }

func loadConfig(project string) (*config.Config, error) {
	c, err := config.Load(project)
	if err != nil {
		return nil, refusal.Newf("config-unreadable", "The project's settings cannot be read: %v", err).
			Then("Fix .factory/config.json, then run this again.")
	}
	return c, nil
}

// BuildState is the few fields of the build station's build.json this package reads.
type BuildState struct {
	Loop  int             `json:"loop"`
	Tasks []BuildTask     `json:"tasks"`
	Lanes *BuildLanesNote `json:"lanes"`
	Rest  store.Rest      `json:"-"`
}

// BuildTask is a task the build station recorded.
type BuildTask struct {
	ID     string     `json:"id"`
	Commit string     `json:"commit"`
	Rest   store.Rest `json:"-"`
}

// BuildLanesNote is where a build in lanes forked from its branch.
type BuildLanesNote struct {
	Fork string     `json:"fork"`
	Rest store.Rest `json:"-"`
}

// Build reads build.json; a build that never started, or a record that cannot be read, is the zero state and false.
func (t *Ticket) Build() (BuildState, bool) {
	var b BuildState
	found, err := store.ReadOr(t.Path("build.json"), &b)
	if err != nil {
		return BuildState{}, false
	}
	return b, found
}

// Judged reports whether the ticket has been through a judging round: its rounds then stand, and its plan is not set
// aside.
func (t *Ticket) Judged() bool {
	b, _ := t.Build()
	return b.Loop > 0 || exists(t.Path("review")) || exists(t.Path("evidence", "summary.json"))
}

// BuildingStarted reports whether the build station has started on this ticket.
func (t *Ticket) BuildingStarted(stage Stage) bool {
	b, _ := t.Build()
	return stage.In(Building, Built) || len(b.Tasks) > 0
}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// List is every ticket started in a project, by ID.
func List(project string, env Env) ([]*Ticket, error) {
	entries, err := os.ReadDir(store.In(project).Tickets())
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var found []*Ticket
	for _, e := range entries {
		if t, err := At(project, e.Name(), env); err == nil && e.IsDir() && t.Started() {
			found = append(found, t)
		}
	}
	return found, nil
}

// person checks a person's name for a decision: refused inside a supervised execution (unattended says what a person
// does instead) and when no name is given.
func person(env Env, by, unattended string) (string, error) {
	if env.Supervised() {
		return "", refusal.New("person-only", unattended)
	}
	name := strings.Join(strings.Fields(by), " ")
	if len([]rune(name)) < 2 {
		return "", refusal.New("person-missing", "--by must name the person who decided.")
	}
	return name, nil
}

// recordedVia is where a person's decision was made, in words for the record.
var recordedVia = map[string]string{"terminal": "an agent, on the person's instruction in conversation", "floor": "a person, in the Factory Floor"}

func via(where string) (string, error) {
	if where == "" {
		where = "terminal"
	}
	if _, ok := recordedVia[where]; !ok {
		return "", refusal.Newf("via-unknown", "--via is terminal or floor, not '%s'.", where)
	}
	return where, nil
}

func words(s string) string { return strings.Join(strings.Fields(s), " ") }

func Cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
