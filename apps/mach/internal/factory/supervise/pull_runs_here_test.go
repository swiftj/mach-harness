package supervise

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mach/internal/factory/supervise/executor"
	"mach/internal/store"
)

// From 0.38.1's tests/test_pull_runs_here.py, the supervisor's side: when no Factory execution can start on this machine (the
// organization's managed settings, or what an execution or the check with Claude Code recorded), pull's hand-over says
// so and hands nothing over, and a supervisor that took tickets gives them back and stops. Managed settings are read
// from the file MACH_MANAGED_SETTINGS names, never from this computer's own.

// managed is a managed settings file of the test's own, and the environment that names it.
func managed(t *testing.T, settings string) (string, map[string]string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "managed-settings.json")
	if err := os.WriteFile(path, []byte(settings), 0o644); err != nil {
		t.Fatal(err)
	}
	return path, map[string]string{executor.ManagedSettingsEnv: path}
}

func TestManagedSettingsThatSwitchOffPluginDirRunTheBatchHere(t *testing.T) {
	w := newWorld(t)
	w.m.session = 777
	for _, n := range []string{"1", "2", "3"} {
		w.ticket(n, "SLICE-00"+n, "engineer", "planned", "build", "Low")
	}
	path, env := managed(t, `{"disableSideloadFlags": true}`)
	var started []startedSupervisor
	h := w.pullFactory(env, &started).NewHandOver(false)
	why := h.Ready()
	if !strings.Contains(why, "managed settings switch off --plugin-dir (disableSideloadFlags in "+path) {
		t.Fatalf("the reason: %q", why)
	}
	if strings.Contains(why, "/mach") || strings.Contains(why, "--here") || strings.Contains(why, "factory disable") {
		t.Errorf("no other command is suggested: %q", why)
	}
	if h.CannotStart == nil || h.CannotStart.SeenIn != "managed-settings" || h.CannotStart.Code != "plugin-dir-refused" {
		t.Fatalf("cannot start: %+v", h.CannotStart)
	}
	if found := executor.ReadCannotStart(w.p.Dir); found == nil || found.Code != "plugin-dir-refused" || found.SeenIn != "managed-settings" {
		t.Fatalf("recorded: %+v", found)
	}
	if w.p.Exists(".factory/local/runner.json") || len(started) != 0 || len(h.Executing()) != 0 {
		t.Error("nothing is turned on for a Factory that cannot run, and nothing is said to run")
	}
	for key, owner := range w.owners() {
		if owner != "engineer" {
			t.Errorf("%s stays the engineer's: %s", key, owner)
		}
	}
	// The doctor reads the same settings the same way.
	if found, read := executor.SideloadSwitchedOff(func(n string) string { return env[n] }, nil); found != path || !slices.Equal(read, []string{path}) {
		t.Errorf("the doctor's reading: %q %v", found, read)
	}
	// Once the setting is lifted the next pull hands over again, and a record only the settings made goes with them.
	if err := os.WriteFile(path, []byte(`{"permissions": {}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if why := w.pullFactory(env, nil).NewHandOver(false).Ready(); why != "" {
		t.Fatalf("handed over again: %q", why)
	}
	if found := executor.ReadCannotStart(w.p.Dir); found != nil {
		t.Errorf("the record went with the setting: %+v", found)
	}
}

func TestAnExecutionThatCouldNotStartIsTheReasonUntilOneStarts(t *testing.T) {
	w := newWorld(t)
	w.m.session = 777
	ran := filepath.Join(t.TempDir(), "claude-ran")
	w.p.Program("claude", "touch '"+ran+"'\nexit 97") // the slow check would run it
	w.ticket("1", "SLICE-001", "engineer", "planned", "build", "Low")
	said := "This Claude Code does not offer --restricted, which every Factory execution needs."
	executor.RecordCannotStart(w.p.Dir, "flag-missing", said, "execution", w.p.Now(), nil)
	if why := w.pullFactory(nil, nil).NewHandOver(false).Ready(); why != said {
		t.Fatalf("the reason: %q", why)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("a pull never runs the slow check")
	}
	if found := executor.ReadCannotStart(w.p.Dir); found == nil || found.SeenIn != "execution" {
		t.Errorf("a pull never clears it: %+v", found)
	}
}

func TestAWorkingFactoryIsHandedTheBatchAndNothingIsSaidToRun(t *testing.T) {
	w := newWorld(t)
	w.m.session = 777
	for _, n := range []string{"1", "2", "3"} {
		w.ticket(n, "SLICE-00"+n, "engineer", "planned", "build", "Low")
	}
	var started []startedSupervisor
	h := w.pullFactory(nil, &started).NewHandOver(false)
	if why := h.Ready(); why != "" || h.CannotStart != nil {
		t.Fatalf("ready: %q", why)
	}
	if err := h.Take(); err != nil {
		t.Fatal(err)
	}
	if given := w.reown(h, "SLICE-001", "SLICE-002", "SLICE-003"); len(given) != 3 {
		t.Fatalf("given: %v", given)
	}
	if out := h.CarryOn(); out.Supervisor != "started" || len(started) != 1 {
		t.Fatalf("started: %+v", out)
	}
	for key, owner := range w.owners() {
		if owner != Supervisor {
			t.Errorf("%s is the supervisor's: %s", key, owner)
		}
	}
	if len(h.CameBack()) != 0 || len(h.Executing()) != 0 {
		t.Error("nothing came back, and nothing runs yet")
	}
}

// factoryWithBatch: two tickets handed to the supervisor by a pull, its authorization written.
func (w *world) factoryWithBatch() []string {
	w.t.Helper()
	w.m.session = 777
	w.ticket("1", "SLICE-001", "engineer", "planned", "build", "Low")
	w.ticket("2", "SLICE-002", "engineer", "planned", "build", "Low")
	h := w.pullFactory(nil, nil).NewHandOver(false)
	if why := h.Ready(); why != "" {
		w.t.Fatalf("ready: %q", why)
	}
	if err := h.Take(); err != nil {
		w.t.Fatal(err)
	}
	w.reown(h, "SLICE-001", "SLICE-002")
	return []string{"1", "2"}
}

func TestAnExecutionRefusedPluginDirGivesTheBatchBack(t *testing.T) {
	w := newWorld(t)
	tickets := w.factoryWithBatch()
	execution := "x0000000000cd"
	st := w.line.read()
	stage, action, started := "planned", "build", "2026-12-03T08:01:00Z"
	st.Supervisor.Executions[execution] = &Execution{ExecutionID: execution, TicketID: "1", SliceID: ptr("SLICE-001"), State: Begun,
		StartedAt: &started, RunnerID: w.pullFactory(nil, nil).readPolicy().RunnerID, Instance: "gone", SessionID: "s",
		StageAtStart: &stage, ActionAtStart: &action, Attempt: 1}
	if err := store.Write(w.line.path(), st); err != nil {
		t.Fatal(err)
	}
	home, _ := executor.Folder(w.p.Dir, execution)
	code := 1
	_ = store.Write(filepath.Join(home, "started.json"), executor.Started{ExecutionID: execution, WrapperPid: 1, StartedAt: started})
	_ = store.Write(filepath.Join(home, "result.json"), executor.Result{ExecutionID: execution, Ended: "exited", ExitCode: &code, EndedAt: "2026-12-03T08:01:02Z"})
	w.p.Write(".factory/local/executions/"+execution+"/stderr.log",
		"Error: --plugin-dir is disabled by your organization's managed settings (disableSideloadFlags).\n")
	pass := w.pass()
	if pass.State != "cannot-start" || !slices.Equal(sorted(pass.GivenBack), tickets) || len(w.m.launched) != 0 {
		t.Fatalf("given back: %+v", pass)
	}
	for key, owner := range w.owners() {
		if owner != "engineer" {
			t.Errorf("%s is given back as a person's take-over gives it: %s", key, owner)
		}
	}
	found := executor.ReadCannotStart(w.p.Dir)
	if found == nil || found.Code != "plugin-dir-refused" || found.SeenIn != "execution" || !slices.Equal(sorted(found.GivenBack), tickets) ||
		found.Told == nil || *found.Told {
		t.Fatalf("recorded: %+v", found)
	}
	held := w.state()
	if len(held.Attempts) != 0 || len(held.Parked) != 0 {
		t.Errorf("no attempt counted and nothing stopped for a person: %+v %+v", held.Attempts, held.Parked)
	}
	if rec := held.Executions[execution]; rec.CannotStart == nil || rec.CannotStart.Code != "plugin-dir-refused" {
		t.Errorf("the execution says why: %+v", rec)
	}
	// The next pull runs those tickets here, says once that they came back, and hands nothing over.
	h := w.pullFactory(nil, nil).NewHandOver(false)
	if why := h.Ready(); why != found.Why || h.CannotStart == nil {
		t.Fatalf("the reason: %q", why)
	}
	if back := h.CameBack(); !slices.Equal(sorted(back), tickets) {
		t.Fatalf("came back: %v", back)
	}
	if back := w.pullFactory(nil, nil).NewHandOver(false).CameBack(); len(back) != 0 {
		t.Errorf("said once: %v", back)
	}
}

func TestASupervisorUnderManagedSettingsGivesBackAndStops(t *testing.T) {
	w := newWorld(t)
	tickets := w.factoryWithBatch()
	_, env := managed(t, `{"disableSideloadFlags": true}`)
	f := w.pullFactory(env, nil)
	served, err := f.Serve(time.Hour, 5, "background", 0, "factory start")
	if err != nil {
		t.Fatal(err)
	}
	if served.Served != 1 || !strings.Contains(served.Stopped, "no execution can start here") {
		t.Fatalf("it stops itself on the first pass: %+v", served)
	}
	found := executor.ReadCannotStart(w.p.Dir)
	if found == nil || found.SeenIn != "managed-settings" || !slices.Equal(sorted(found.GivenBack), tickets) {
		t.Fatalf("recorded: %+v", found)
	}
	for key, owner := range w.owners() {
		if owner != "engineer" {
			t.Errorf("%s given back: %s", key, owner)
		}
	}
	if len(w.m.launched) != 0 || f.Lease.Read() != nil {
		t.Error("nothing started, and its lease released")
	}
}

func sorted(list []string) []string {
	out := append([]string{}, list...)
	slices.Sort(out)
	return out
}
