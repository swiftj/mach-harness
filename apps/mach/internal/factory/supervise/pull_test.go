package supervise

import (
	"encoding/json/v2"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"mach/internal/factory/supervise/policy"
	"mach/internal/store"
)

// From 0.38.1's tests/test_mach_pull.py HandOverTest, the supervisor's side of pull's hand-over: what Ready says, what Take
// writes, and how CarryOn starts or wakes the supervisor. Pull's own report is intake's.

// startedSupervisor is one detached start of `factory serve`, as the stand-in machine saw it.
type startedSupervisor struct {
	lifetime   string
	sessionPid int
	startedBy  string
}

// pullFactory is the Factory for one pull, with env as the command's environment, the project's clock, and every
// supervisor start recorded in started.
func (w *world) pullFactory(env map[string]string, started *[]startedSupervisor) *Factory {
	w.t.Helper()
	sys := w.m.system()
	inner := sys.StartSupervisor
	sys.StartSupervisor = func(program, project, lifetime string, sessionPid int, startedBy string, getenv func(string) string, environ []string) (int, error) {
		if started != nil {
			*started = append(*started, startedSupervisor{lifetime, sessionPid, startedBy})
		}
		return inner(program, project, lifetime, sessionPid, startedBy, getenv, environ)
	}
	c := w.call()
	c.Env = func(name string) string { return env[name] }
	c.Now = w.p.Now
	f, err := Open(c, w.needs, sys)
	if err != nil {
		w.t.Fatal(err)
	}
	return f
}

// reown gives these slices to the supervisor under the line's lock, as intake does for a pull.
func (w *world) reown(h *HandOver, slices ...string) []string {
	w.t.Helper()
	var given []string
	if err := w.line.Locked(w.call(), "pull", func(l Ledger) error { given = h.Reown(l, slices); return nil }); err != nil {
		w.t.Fatal(err)
	}
	return given
}

func (w *world) owners() map[string]string {
	out := map[string]string{}
	for key, s := range w.line.read().Slices {
		out[key] = s.Owner
	}
	return out
}

// liveLease writes a supervisor's lease on this machine whose process is alive (this test's own).
func (w *world) liveLease(lifetime string, sessionPid *int, startedBy string) {
	w.t.Helper()
	w.p.Record(".factory/local/supervisor.json", LeaseRecord{Instance: "running", RunnerID: ptr("r"), Pid: os.Getpid(), Host: "test-machine",
		StartedAt: "2026-11-24T08:00:00Z", HeartbeatAt: "x", ExpiresAt: "2099-01-01T00:00:00Z", Lifetime: ptr(lifetime), SessionPid: sessionPid,
		StartedBy: ptr(startedBy)})
}

func (w *world) settings(cfg string) {
	w.t.Helper()
	w.p.Write(".factory/config.json", cfg+"\n")
}

func TestTheFirstPullWritesTheAuthorizationAndStartsASessionSupervisor(t *testing.T) {
	w := newWorld(t)
	w.m.session = 777
	w.ticket("1", "SLICE-001", "engineer", "planned", "build", "Low")
	w.ticket("2", "SLICE-002", "engineer", "planned", "build", "Low")
	var started []startedSupervisor
	f := w.pullFactory(nil, &started)
	h := f.NewHandOver(false)
	if why := h.Ready(); why != "" {
		t.Fatalf("ready: %q", why)
	}
	if w.p.Exists(".factory/local/runner.json") {
		t.Fatal("asking writes nothing")
	}
	if err := h.Take(); err != nil || !h.FirstTime {
		t.Fatalf("take: %v, first time %v", err, h.FirstTime)
	}
	// The authorization: supervised, merging as the project allows, High at most, the default tools, no spending limit, by pull.
	pol := f.readPolicy()
	if pol.Source != policy.LocalFile || !pol.Enabled || pol.Autonomy != "supervised" || !pol.AllowMerge || pol.MaxRisk != "High" ||
		pol.EnabledBy != "pull" || !slices.Equal(pol.AllowedTools, policy.DefaultTools(w.p.Dir)) {
		t.Fatalf("authorization: %+v", pol)
	}
	if want := map[string]float64{"max_execution_minutes": 120, "max_attempts": 2, "poll_seconds": 300}; !maps.Equal(pol.Limits, want) {
		t.Errorf("limits: %v", pol.Limits)
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(w.p.Read(".factory/local/runner.json")), &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["execution_risk_accepted"]; ok {
		t.Error("a pull accepts no execution risk for anyone")
	}
	if w.line.count("factory.activated") != 1 {
		t.Fatalf("events: %v", w.line.types())
	}
	if e := w.line.last("factory.activated"); e.Data["by"] != "pull" || e.Data["via"] != "pull" {
		t.Errorf("activated by pull via pull: %v", e.Data)
	}
	if ok, why := h.Authorize(); !ok {
		t.Fatalf("intake's guarded dispatch is authorized from the disk: %s", why)
	}
	if given := w.reown(h, "SLICE-001", "SLICE-002"); !slices.Equal(given, []string{"SLICE-001", "SLICE-002"}) {
		t.Fatalf("reowned: %v", given)
	}
	if got := w.owners(); got["SLICE-001"] != Supervisor || got["SLICE-002"] != Supervisor {
		t.Fatalf("owners: %v", got)
	}
	// M23 2.4 (as the owner changed it): a pull's supervisor belongs to this Claude Code session.
	out := h.CarryOn()
	if out.Supervisor != "started" || out.Pid == nil || out.Lifetime != "session" ||
		!slices.Equal(started, []startedSupervisor{{"session", 777, "pull"}}) {
		t.Fatalf("started tied to the session: %+v, %+v", out, started)
	}
	// 0.37.0: a supervisor started a moment ago runs no execution yet, so nothing is said to have started.
	if got := h.Executing(); len(got) != 0 {
		t.Errorf("nothing executes yet: %v", got)
	}
	// The next pull says nothing about a first time and writes nothing again.
	again := w.pullFactory(nil, nil).NewHandOver(false)
	if why := again.Ready(); why != "" {
		t.Fatalf("ready again: %q", why)
	}
	if err := again.Take(); err != nil || again.FirstTime || w.line.count("factory.activated") != 1 {
		t.Errorf("a second pull is no first time: %v %v %v", err, again.FirstTime, w.line.types())
	}
}

func TestALiveSupervisorIsWokenNotStartedAgain(t *testing.T) {
	w := newWorld(t)
	w.enable(nil)
	w.ticket("1", "SLICE-001", "engineer", "planned", "build", "Low")
	w.liveLease("background", nil, "factory start")
	var started []startedSupervisor
	f := w.pullFactory(nil, &started) // no session: none is needed to hand a batch to a supervisor already running
	h := f.NewHandOver(false)
	if why := h.Ready(); why != "" {
		t.Fatalf("ready: %q", why)
	}
	out := h.CarryOn()
	pid := os.Getpid()
	if out.Supervisor != "woken" || out.Pid == nil || *out.Pid != pid || len(started) != 0 {
		t.Fatalf("woken: %+v, started %v", out, started)
	}
	want := Running{Lifetime: "background", Since: ptr("2026-11-24T08:00:00Z"), Pid: pid, StartedBy: ptr("factory start")}
	if a := out.AlreadyRunning; a == nil || a.Lifetime != want.Lifetime || deref(a.Since) != *want.Since || a.Pid != pid || deref(a.StartedBy) != "factory start" {
		t.Fatalf("already running: %+v", out.AlreadyRunning)
	}
	var wake map[string]string
	if err := store.Read(store.In(w.p.Dir).Local("wake"), &wake); err != nil || wake["event"] != "carry-on" {
		t.Errorf("the wake note: %v %v", wake, err)
	}
	// One started from another Claude Code session that is still open is handed the batch the same way.
	w.liveLease("session", &pid, "pull")
	out = w.pullFactory(nil, &started).NewHandOver(false).CarryOn()
	if out.Supervisor != "woken" || out.AlreadyRunning == nil || out.AlreadyRunning.Lifetime != "session" || len(started) != 0 {
		t.Errorf("a session supervisor is woken: %+v", out)
	}
}

func TestARunningFactoryIsSaidEvenWithNothingNewToHandIt(t *testing.T) {
	w := newWorld(t)
	w.liveLease("background", nil, "factory start")
	note := w.pullFactory(nil, nil).NewHandOver(false).Running()
	if note == nil || note.AlreadyRunning.Lifetime != "background" || deref(note.AlreadyRunning.Since) != "2026-11-24T08:00:00Z" ||
		note.AlreadyRunning.Pid != os.Getpid() || deref(note.AlreadyRunning.StartedBy) != "factory start" || note.RunningWords == "" {
		t.Fatalf("running: %+v", note)
	}
	if w.p.Exists(".factory/local/runner.json") {
		t.Error("saying so writes nothing")
	}
}

// Not handed over: the one reason, and the batch runs in the conversation. Nothing is written and no supervisor started.
func TestTheBatchRunsHereForTheFailingChecksOwnReason(t *testing.T) {
	for _, c := range []struct {
		name, config string
		here         bool
		session      int
		words        string
	}{
		{"no session to tie it to", `{"build": {"require_audit": false}}`, false, 0, NoSessionPull},
		{"a project that forbids a supervisor", `{"build": {"require_audit": false}, "factory": {"supervisor": false}}`, false, 777,
			"factory.supervisor is false"},
		{"a failing check", `{"build": {"require_audit": true}}`, false, 777, "There is no readiness audit report."},
		{"a project that keeps the Factory to observing", `{"build": {"require_audit": false}, "factory": {"autonomy_ceiling": "observe"}}`, false, 777,
			"factory.autonomy_ceiling is observe"},
		{"--here", `{"build": {"require_audit": false}}`, true, 777, "You asked for this batch to run here (--here)."},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			w.settings(c.config)
			w.m.session = c.session
			w.ticket("1", "SLICE-001", "engineer", "planned", "build", "Low")
			var started []startedSupervisor
			h := w.pullFactory(nil, &started).NewHandOver(c.here)
			why := h.Ready()
			if !strings.Contains(why, c.words) {
				t.Fatalf("the reason: %q", why)
			}
			if c.session == 0 && strings.Contains(why, "/mach") {
				t.Errorf("no other command is suggested (0.37.0): %q", why)
			}
			if w.p.Exists(".factory/local/runner.json") || len(started) != 0 || w.line.count("factory.activated") != 0 {
				t.Error("nothing is turned on for a batch that runs here")
			}
			if w.owners()["SLICE-001"] != "engineer" {
				t.Error("the ticket stays the engineer's")
			}
		})
	}
}

func TestWithoutClaudeCodeTheBatchRunsHere(t *testing.T) {
	w := newWorld(t)
	w.m.session = 777
	w.ticket("1", "SLICE-001", "engineer", "planned", "build", "Low")
	t.Setenv("PATH", "/usr/bin:/bin") // git, and no claude
	why := w.pullFactory(nil, nil).NewHandOver(false).Ready()
	if !strings.Contains(why, "Claude Code (the 'claude' command) is not on the PATH") || !strings.Contains(why, "then pull again") {
		t.Fatalf("the reason: %q", why)
	}
	if w.p.Exists(".factory/local/runner.json") {
		t.Error("nothing is written")
	}
}

func TestADisableWithNoAuthorizationHereStillSticks(t *testing.T) {
	w := newWorld(t)
	w.m.session = 777
	w.p.Mach("factory", "disable").OK()
	f := w.pullFactory(nil, nil)
	if raw := f.readPolicy(); raw.Source != policy.LocalFile || raw.Enabled {
		t.Fatalf("a valid record saying off: %+v", raw)
	}
	h := f.NewHandOver(false)
	if why := h.Ready(); why != "A person turned the Factory off on this machine. "+EnableCommand+" turns it back on." {
		t.Fatalf("pull never turns it back on: %q", why)
	}
	// One that cannot be used (written on another machine) is replaced by a valid one saying off.
	var raw map[string]any
	if err := json.Unmarshal([]byte(w.p.Read(".factory/local/runner.json")), &raw); err != nil {
		t.Fatal(err)
	}
	raw["machine"] = "someone-elses-laptop"
	w.p.Record(".factory/local/runner.json", raw)
	if got := w.pullFactory(nil, nil).readPolicy(); got.Source != policy.InvalidFile {
		t.Fatalf("another machine's: %+v", got.Source)
	}
	w.p.Mach("factory", "disable").OK()
	if got := w.pullFactory(nil, nil).readPolicy(); got.Source != policy.LocalFile || got.Enabled {
		t.Errorf("off again: %+v", got)
	}
}

func TestAPullLiftsThisMachinesObserveButNeverTheProjects(t *testing.T) {
	w := newWorld(t)
	w.m.session = 777
	w.enable(func(r *policy.Record) { r.Autonomy = "observe" })
	h := w.pullFactory(nil, nil).NewHandOver(false)
	if why := h.Ready(); why != "" {
		t.Fatalf("observe on this machine alone does not hold a person's pull: %q", why)
	}
	if err := h.Take(); err != nil || h.Lifted != ObserveLifted {
		t.Fatalf("said in one sentence: %v %q", err, h.Lifted)
	}
	if got := w.pullFactory(nil, nil).readPolicy(); got.Autonomy != "supervised" {
		t.Errorf("set to supervised: %+v", got.Autonomy)
	}
	if e := w.line.last("factory.activated"); e == nil || e.Data["autonomy"] != "supervised" {
		t.Errorf("recorded: %+v", e)
	}
	// The project's own ceiling still holds.
	w.enable(func(r *policy.Record) { r.Autonomy = "observe" })
	w.settings(`{"build": {"require_audit": false}, "factory": {"autonomy_ceiling": "observe"}}`)
	h = w.pullFactory(nil, nil).NewHandOver(false)
	if why := h.Ready(); !strings.Contains(why, "factory.autonomy_ceiling") {
		t.Fatalf("the project's restriction is the reason: %q", why)
	}
	if err := h.Take(); err != nil || h.Lifted != "" || w.pullFactory(nil, nil).readPolicy().Autonomy != "observe" {
		t.Error("the project's restriction holds")
	}
}
