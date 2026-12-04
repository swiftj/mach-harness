package supervise

import (
	"context"
	"encoding/json/jsontext"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"mach/internal/cli"
	"mach/internal/factory/supervise/executor"
	"mach/internal/factory/supervise/policy"
	"mach/internal/factory/supervise/service"
	"mach/internal/store"
	"mach/internal/testkit"
)

// ---- a stand-in for the intake line: the real ledger file, its events appended to events.jsonl ----

type sliceEntry struct {
	SliceID      string         `json:"slice_id"`
	TicketID     *string        `json:"ticket_id"`
	Owner        string         `json:"owner"`
	DispatchedAt *string        `json:"dispatched_at"`
	Integrated   jsontext.Value `json:"integrated,omitzero"`
	Revision     *int64         `json:"revision"`
	Digest       string         `json:"digest,omitzero"`
	SpecSHA256   string         `json:"spec_sha256,omitzero"`
	Rest         store.Rest     `json:"-"`
}

type sourceEntry struct {
	Commit string     `json:"commit"`
	Branch string     `json:"branch"`
	Rest   store.Rest `json:"-"`
}

type ledgerFile struct {
	SchemaVersion int                      `json:"schema_version"`
	Source        *sourceEntry             `json:"source"`
	Slices        map[string]*sliceEntry   `json:"slices"`
	Supervisor    State                    `json:"supervisor"`
	Monitoring    map[string]*MonitorEntry `json:"monitoring,omitzero"`
	Rest          store.Rest               `json:"-"`
}

type fakeLedger struct {
	line    *fakeLine
	file    *ledgerFile
	pending []Event
}

func (l *fakeLedger) Supervisor() *State { return &l.file.Supervisor }
func (l *fakeLedger) Slices() []LineSlice {
	var out []LineSlice
	for _, key := range sortedKeys(l.file.Slices) {
		s := l.file.Slices[key]
		out = append(out, LineSlice{SliceID: key, TicketID: deref(s.TicketID), Owner: s.Owner, Dispatched: s.DispatchedAt != nil,
			Integrated: len(s.Integrated) > 0 && string(s.Integrated) != "null" && string(s.Integrated) != "false", Revision: s.Revision,
			Digest: s.Digest, SpecSHA256: s.SpecSHA256})
	}
	return out
}
func (l *fakeLedger) SetOwner(key, owner string) {
	if s := l.file.Slices[key]; s != nil {
		s.Owner = owner
	}
}
func (l *fakeLedger) Source() (string, string) {
	if l.file.Source == nil {
		return "", ""
	}
	return l.file.Source.Commit, l.file.Source.Branch
}
func (l *fakeLedger) Emit(e Event) {
	if e.ExecutionID == "" {
		e.ExecutionID = ""
	}
	l.pending = append(l.pending, e)
}
func (l *fakeLedger) Save() error {
	if err := store.Write(l.line.path(), l.file); err != nil {
		return err
	}
	l.line.mu.Lock()
	for _, e := range l.pending {
		e.Data = withAttribution(e.Data, l.line.runner, l.line.source)
		l.line.events = append(l.line.events, e)
	}
	l.line.mu.Unlock()
	l.pending = nil
	return nil
}
func (l *fakeLedger) Monitoring() map[string]*MonitorEntry {
	if l.file.Monitoring == nil {
		l.file.Monitoring = map[string]*MonitorEntry{}
	}
	return l.file.Monitoring
}

func withAttribution(data map[string]any, runner, source string) map[string]any {
	out := map[string]any{"_runner": runner, "_source": source}
	for k, v := range data {
		out[k] = v
	}
	return out
}

type fakeLine struct {
	project    string
	mu         sync.Mutex
	events     []Event
	max, high  int
	runner     string
	source     string
	next       map[string]string // ticket -> the step it is at, as the plan's runnable says it
	needsHuman map[string]bool
	dispatched []string
	refuse     error // what Dispatch answers
}

func (f *fakeLine) path() string {
	return filepath.Join(store.In(f.project).Factory(), "intake", "ledger.json")
}

func (f *fakeLine) read() *ledgerFile {
	lf := &ledgerFile{SchemaVersion: 2}
	_ = store.Read(f.path(), lf)
	if lf.Slices == nil {
		lf.Slices = map[string]*sliceEntry{}
	}
	lf.Supervisor.Fill()
	return lf
}

func (f *fakeLine) Locked(_ context.Context, _ string, change func(Ledger) error) error {
	l := &fakeLedger{line: f, file: f.read()}
	if err := change(l); err != nil {
		return err
	}
	return l.Save()
}
func (f *fakeLine) Read(context.Context) (Ledger, error) {
	return &fakeLedger{line: f, file: f.read()}, nil
}
func (f *fakeLine) Plan(_ context.Context, l Ledger, _ bool) (*Plan, error) {
	if l == nil {
		l, _ = f.Read(context.Background())
	}
	p := &Plan{Counts: map[string]int{}, Dispatchable: []string{}, WaitingForAPlace: []string{}, Runnable: []Runnable{}, NeedsPerson: []string{}}
	active := 0
	for _, s := range l.Slices() {
		if !s.Dispatched {
			p.Dispatchable = append(p.Dispatchable, s.SliceID)
			continue
		}
		if s.Integrated {
			continue
		}
		active++
		var c cellFacts
		_ = store.Read(store.In(f.project).Ticket(s.TicketID, "cell.json"), &c)
		p.Slices = append(p.Slices, PlanSlice{SliceID: s.SliceID, TicketID: s.TicketID, Stage: c.Stage, NeedsPerson: f.needsHuman[s.TicketID]})
		if next := f.next[s.TicketID]; next != "" && next != "stop" {
			p.Runnable = append(p.Runnable, Runnable{SliceID: s.SliceID, TicketID: s.TicketID, Next: next})
		}
	}
	p.Limits = PlanLimits{MaxParallel: f.max, MaxParallelHigh: f.high, Active: active, Free: max(0, f.max-active)}
	return p, nil
}
func (f *fakeLine) Reconcile(context.Context) (jsontext.Value, error) {
	return jsontext.Value(`{"created":[]}`), nil
}
func (f *fakeLine) Dispatch(_ context.Context, ids []string, by string, authorize func() (bool, string)) (*Dispatched, error) {
	if f.refuse != nil {
		return nil, f.refuse
	}
	if ok, why := authorize(); !ok {
		return &Dispatched{Refused: []RefusedSlice{{SliceID: ids[0], Why: []string{why}}}}, nil
	}
	f.dispatched = append(f.dispatched, ids...)
	return &Dispatched{}, nil
}
func (f *fakeLine) Integration(context.Context) policy.Integration {
	return policy.Integration{Branch: "main", Problems: []string{}}
}
func (f *fakeLine) Settled(context.Context, []string) map[string]string { return map[string]string{} }
func (f *fakeLine) MaxParallel() int                                    { return f.max }
func (f *fakeLine) SetMaxParallel(n int)                                { f.max = n }
func (f *fakeLine) MaxParallelHigh() int                                { return f.high }
func (f *fakeLine) Attribute(runner, source string)                     { f.runner, f.source = runner, source }

func (f *fakeLine) types() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, e := range f.events {
		out = append(out, e.Type)
	}
	return out
}

func (f *fakeLine) last(kind string) *Event {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.events) - 1; i >= 0; i-- {
		if f.events[i].Type == kind {
			e := f.events[i]
			return &e
		}
	}
	return nil
}

func (f *fakeLine) count(kind string) int {
	n := 0
	for _, t := range f.types() {
		if t == kind {
			n++
		}
	}
	return n
}

// ---- a stand-in machine: processes that exist only in the test ----

type fakeMachine struct {
	mu         sync.Mutex
	alive      map[int]string // pid -> its command line
	terminated []int
	launched   []string // execution IDs
	started    []string // supervisors started: their lifetimes
	nextPid    int
	session    int // the Claude Code process the commands run in; 0 for none
}

func newMachine() *fakeMachine { return &fakeMachine{alive: map[int]string{}, nextPid: 50000} }

func (m *fakeMachine) system() System {
	return System{
		Exec: executor.Machine{
			Alive: func(pid int) bool {
				m.mu.Lock()
				defer m.mu.Unlock()
				_, ok := m.alive[pid]
				return ok || pid == os.Getpid()
			},
			CommandOf: func(_ context.Context, pid int) string { m.mu.Lock(); defer m.mu.Unlock(); return m.alive[pid] },
			Terminate: func(pid int) error {
				m.mu.Lock()
				defer m.mu.Unlock()
				m.terminated = append(m.terminated, pid)
				delete(m.alive, pid)
				return nil
			},
			Now: time.Now,
		},
		Policy: policy.Machine{Host: func() string { return "test-machine" }, UID: os.Getuid},
		Procs: func(func(string) string) service.Processes {
			return service.Processes{Self: 10, ParentOf: func(_ context.Context, pid int) (int, string, bool) {
				if m.session > 0 && pid == 10 {
					return m.session, "zsh", true
				}
				if pid == m.session {
					return 1, "claude", true
				}
				return 1, "launchd", true
			}, CommandOf: func(context.Context, int) string { return "" }, Alive: func(int) bool { return true }, Getenv: func(string) string { return "" }}
		},
		Program: func() (string, error) { return "/bin/mach", nil },
		Home:    func() string { return filepath.Join(os.TempDir(), "mach-test-home-unused") },
		Launch: func(project, id, program string, environ []string) (int, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.nextPid++
			m.alive[m.nextPid] = program + " --project " + project + " factory exec " + id
			m.launched = append(m.launched, id)
			// The wrapper says it is ready, as the real one does once Claude Code runs.
			home, _ := executor.Folder(project, id)
			_ = store.Write(filepath.Join(home, "started.json"), executor.Started{ExecutionID: id, WrapperPid: m.nextPid, StartedAt: "2026-12-04T09:00:00Z"})
			return m.nextPid, nil
		},
		StartSupervisor: func(program, project, lifetime string, sessionPid int, startedBy string, _ func(string) string, _ []string) (int, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.nextPid++
			m.alive[m.nextPid] = program + " --project " + project + " factory serve"
			m.started = append(m.started, lifetime)
			return m.nextPid, nil
		},
	}
}

// end makes an execution's wrapper gone, leaving the result it wrote.
func (m *fakeMachine) end(project, id, how string, code int) {
	m.mu.Lock()
	for pid, line := range m.alive {
		if len(line) >= len(id) && line[len(line)-len(id):] == id {
			delete(m.alive, pid)
		}
	}
	m.mu.Unlock()
	home, _ := executor.Folder(project, id)
	_ = store.Write(filepath.Join(home, "started.json"), executor.Started{ExecutionID: id, WrapperPid: 1, StartedAt: "2026-12-04T09:00:00Z"})
	_ = store.Write(filepath.Join(home, "result.json"), executor.Result{ExecutionID: id, Ended: how, ExitCode: &code, EndedAt: stampZ(time.Now())})
}

// ---- the scratch project ----

type world struct {
	t     *testing.T
	p     *testkit.Project
	line  *fakeLine
	m     *fakeMachine
	steps map[string]Step
	audit string
	needs Needs
}

func newWorld(t *testing.T) *world {
	t.Helper()
	p := testkit.New(t)
	p.Write(".factory/config.json", `{"build": {"require_audit": false}}`+"\n")
	p.Write(".gitignore", ".factory/\n")
	p.Commit("Settings")
	w := &world{t: t, p: p, m: newMachine(), steps: map[string]Step{}}
	w.line = &fakeLine{project: p.Dir, max: 4, high: 3, next: map[string]string{}, needsHuman: map[string]bool{}}
	w.needs = Needs{
		Line: func(*cli.Call) (Line, error) { return w.line, nil },
		NextStep: func(_ context.Context, _, ticket string) (Step, error) {
			return w.steps[ticket], nil
		},
		NotTheWork: func(text string) string {
			if slices.Contains([]string{"ECONNRESET"}, text) || len(text) > 0 && contains(text, "ECONNRESET") {
				return "network"
			}
			return ""
		},
	}
	p.Root = &cli.Command{Name: "mach", Sub: Commands(w.needs, w.m.system())}
	w.installMACH()
	// No test reaches the machine's own Claude Code: one that is not expected answers nothing useful.
	p.Program("claude", "echo 'stand-in claude: not expected here' >&2\nexit 97")
	return w
}

// standInClaude is a Claude Code that offers every flag the boundary needs and answers the readiness probe inside it.
func (w *world) standInClaude() {
	w.p.Program("claude", `case "$1" in
--help) echo "--restricted --strict-mcp-config --plugin-dir --permission-mode --permission-prompts --tools --allowedTools --disallowedTools --add-dir --max-budget-usd --session-id --output-format";;
*) echo '{"type":"system","subtype":"init","permissionMode":"default","mcp_servers":[],"tools":[],"skills":["mach-belt"]}'; echo '{"type":"result","subtype":"success","is_error":false}';;
esac`)
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// installMACH lays out a project install of MACH's files in .claude, as the installer writes them.
func (w *world) installMACH() {
	w.p.Write(".claude/skills/mach/SKILL.md", "---\nname: mach\ndescription: the run skill\n---\nRun /mach pull.\n")
	w.p.Write(".claude/skills/mach-build/SKILL.md", "---\nname: mach-build\ndescription: build\n---\nSee ${CLAUDE_SKILL_DIR}/../mach-verify/SKILL.md\n")
	w.p.Write(".claude/skills/mach-verify/SKILL.md", "---\nname: mach-verify\n---\nverify\n")
	w.p.Write(".claude/agents/mach-builder.md", "---\nname: mach-builder\n---\nThe builder.\n")
	w.p.Write(".claude/workflows/mach-belt.js", "export const meta = {\n  name: 'mach-belt',\n};\n// runs /mach-build then /mach\n")
}

func (w *world) call() *cli.Call {
	env := map[string]string{}
	return &cli.Call{Context: context.Background(), Project: w.p.Dir, Env: func(n string) string { return env[n] }, Environ: []string{"PATH=/usr/bin:/bin"},
		Now: time.Now, Dir: w.p.Dir}
}

func (w *world) factory() *Factory {
	w.t.Helper()
	f, err := Open(w.call(), w.needs, w.m.system())
	if err != nil {
		w.t.Fatal(err)
	}
	return f
}

// enable writes a grant for this machine and folder, as a person's start writes it.
func (w *world) enable(change func(*policy.Record)) {
	w.t.Helper()
	merge := true
	r, err := policy.Build(w.m.system().Policy, w.p.Dir, policy.Request{Autonomy: "supervised", AllowMerge: &merge}, "Dana Test", "claude", "main", "", time.Now())
	if err != nil {
		w.t.Fatal(err)
	}
	if change != nil {
		change(&r)
	}
	if err := policy.Save(context.Background(), w.p.Dir, r); err != nil {
		w.t.Fatal(err)
	}
}

// ticket puts a dispatched slice and its ticket in the line, owned by owner, at a stage, its next step next.
func (w *world) ticket(id, slice, owner, stage, next, risk string) {
	w.t.Helper()
	ledger := w.line.read()
	at := "2026-12-04T09:00:00Z"
	tid := id
	rev := int64(1)
	ledger.Slices[slice] = &sliceEntry{SliceID: slice, TicketID: &tid, Owner: owner, DispatchedAt: &at, Integrated: jsontext.Value("null"), Revision: &rev}
	if err := store.Write(w.line.path(), ledger); err != nil {
		w.t.Fatal(err)
	}
	cell := map[string]any{"ticket_id": id, "stage": stage}
	if risk != "" {
		cell["risk"] = risk
	}
	w.p.Record(".factory/worktrees/"+id+"/cell.json", cell)
	w.line.next[id] = next
	w.steps[id] = Step{Stage: stage, Action: next}
}

func (w *world) state() *State { return &w.line.read().Supervisor }

func (w *world) pass() *Pass {
	w.t.Helper()
	pass, err := w.factory().Once()
	if err != nil {
		w.t.Fatal(err)
	}
	return pass
}

func itoa(n int) string { return strconv.Itoa(n) }
