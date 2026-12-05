package supervise

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mach/internal/factory/supervise/executor"
	"mach/internal/factory/supervise/policy"
	"mach/internal/refusal"
	"mach/internal/store"
)

func TestAFreshCloneIsDisabledAndAskingChangesNothing(t *testing.T) {
	w := newWorld(t)
	s, err := w.factory().Status()
	if err != nil {
		t.Fatal(err)
	}
	if s.Factory != "disabled" || s.EnabledHere || s.Policy != nil || s.Supervisor.Running {
		t.Fatalf("a fresh clone is disabled: %+v", s)
	}
	if !strings.Contains(*s.WhyNot, "/mach pull turns it on") {
		t.Errorf("it says what turns it on: %s", *s.WhyNot)
	}
	if w.p.Exists(".factory/local/runner.json") || len(w.line.events) > 0 || len(w.m.started) > 0 {
		t.Error("asking changed something")
	}
	pass := w.pass()
	if pass.State != "disabled" || len(w.m.launched) > 0 {
		t.Errorf("a disabled Factory starts nothing: %+v", pass)
	}
}

func TestSupervisedRunsApprovedEligibleWorkAndStopsAtTheGate(t *testing.T) {
	w := newWorld(t)
	w.enable(nil)
	w.ticket("2", "SLICE-001", Supervisor, "spec-ready", "plan", "Medium")
	w.ticket("3", "SLICE-002", "engineer", "spec-ready", "plan", "Medium")
	pass := w.pass()
	if pass.State != "supervised" || len(pass.Started) != 1 || pass.Started[0].TicketID != "2" {
		t.Fatalf("the supervisor's own ticket starts: %+v", pass)
	}
	if !slices.ContainsFunc(pass.Held, func(h Held) bool { return h.TicketID == "3" && strings.Contains(h.Why, "engineer is moving") }) {
		t.Errorf("an engineer's ticket is left alone: %+v", pass.Held)
	}
	rec := w.state().Executions[pass.Started[0].ExecutionID]
	if rec == nil || rec.State != Begun || rec.WrapperPid == nil || deref(rec.ActionAtStart) != "plan" || rec.Provenance == nil {
		t.Fatalf("the execution is recorded as started: %+v", rec)
	}
	for _, kind := range []string{"work.claimed", "execution.started"} {
		if w.line.count(kind) != 1 {
			t.Errorf("one %s event: %v", kind, w.line.types())
		}
	}
	// What the wrapper will run is restricted, names only the ticket, and allows MACH's one program.
	var spec executor.Spec
	home, _ := executor.Folder(w.p.Dir, rec.ExecutionID)
	if err := store.Read(filepath.Join(home, "spec.json"), &spec); err != nil {
		t.Fatal(err)
	}
	line := strings.Join(spec.Argv, " ")
	for _, want := range []string{"--restricted", "--strict-mcp-config", "--permission-mode default", "--permission-prompts none", `"tickets":["2"]`,
		"--allowedTools", executor.MachRule(w.p.Dir)} {
		if !strings.Contains(line, want) {
			t.Errorf("the command holds %q: %s", want, line)
		}
	}
	if strings.Contains(line, "--max-budget-usd") {
		t.Error("no spending limit was set, so none is passed")
	}
	// A second pass while it runs starts nothing new for the same ticket.
	again := w.pass()
	if len(again.Started) != 0 || len(w.m.launched) != 1 {
		t.Errorf("repeated passes never duplicate work: %+v", again)
	}
}

func TestObserveStartsNoAgent(t *testing.T) {
	w := newWorld(t)
	w.enable(func(r *policy.Record) { r.Autonomy = "observe" })
	w.ticket("2", "SLICE-001", Supervisor, "spec-ready", "plan", "Low")
	pass := w.pass()
	if pass.State != "observe" || len(w.m.launched) != 0 || len(pass.Held) == 0 {
		t.Fatalf("observe holds everything: %+v", pass)
	}
}

func TestPlacesAreLimitedByTheMachineAndTheProject(t *testing.T) {
	w := newWorld(t)
	w.enable(func(r *policy.Record) { r.Limits["max_parallel"] = 1 })
	w.ticket("2", "SLICE-001", Supervisor, "spec-ready", "plan", "Low")
	w.ticket("3", "SLICE-002", Supervisor, "spec-ready", "plan", "Low")
	pass := w.pass()
	if len(pass.Started) != 1 || !slices.ContainsFunc(pass.Held, func(h Held) bool { return strings.Contains(h.Why, "all 1 place(s) are in use") }) {
		t.Fatalf("one place on this machine: %+v", pass)
	}
}

func TestRiskAboveTheLocalCeilingWaitsForAPerson(t *testing.T) {
	w := newWorld(t)
	w.enable(func(r *policy.Record) { r.MaxRisk = "Medium" })
	w.ticket("2", "SLICE-001", Supervisor, "spec-ready", "plan", "High")
	pass := w.pass()
	if len(pass.Started) != 0 || w.state().Parked["2"] == nil || !strings.Contains(w.state().Parked["2"].Reason, "High") {
		t.Fatalf("a High-risk ticket waits on a Medium machine: %+v %+v", pass, w.state().Parked)
	}
}

func TestAnApprovedTicketWaitsForAPersonToMergeAndIsSaidOnce(t *testing.T) {
	w := newWorld(t)
	w.enable(func(r *policy.Record) { r.AllowMerge = false })
	w.ticket("2", "SLICE-001", Supervisor, "approved", "merge", "Low")
	w.pass()
	w.pass()
	if len(w.m.launched) != 0 || w.line.count("human.required") != 1 {
		t.Fatalf("said once, nothing started: %v", w.line.types())
	}
}

func TestRunsAndMoneyPerDayAreLimited(t *testing.T) {
	w := newWorld(t)
	w.enable(func(r *policy.Record) {
		r.Limits["max_budget_usd_per_day"] = 10
		r.Limits["max_budget_usd_per_run"] = 4
	})
	f := w.factory()
	pol := f.Policy()
	s := &State{}
	s.Fill()
	budget, why := f.allowance(s, pol)
	if why != "" || budget == nil || *budget != 4 {
		t.Fatalf("the per-run limit when the day has room: %v %q", budget, why)
	}
	now := stampZ(time.Now())
	spent, given := 3.0, 4.0
	s.Executions["xaaaaaaaaaaaa"] = &Execution{State: Finished, StartedAt: &now, CostUSD: &spent}
	s.Executions["xbbbbbbbbbbbb"] = &Execution{State: Begun, StartedAt: &now, BudgetUSD: &given} // running: counts at its whole limit
	budget, why = f.allowance(s, pol)
	if why != "" || budget == nil || *budget != 3 {
		t.Fatalf("a run is given no more than the day has left: %v %q", budget, why)
	}
	more := 2.5
	s.Executions["xcccccccccccc"] = &Execution{State: Finished, StartedAt: &now, CostUSD: &more}
	if _, why = f.allowance(s, pol); !strings.Contains(why, "the limit of $10 in 24 hours is reached") {
		t.Errorf("too little left is the daily budget reached: %q", why)
	}
	w.enable(func(r *policy.Record) { r.Limits["max_runs_per_day"] = 2 })
	if _, why = w.factory().allowance(s, w.factory().Policy()); !strings.Contains(why, "2 executions in 24 hours") {
		t.Errorf("runs per day: %q", why)
	}
}

func TestFailuresAreRetriedWithinTheLimitThenAPersonIsAsked(t *testing.T) {
	w := newWorld(t)
	w.enable(nil)
	w.ticket("2", "SLICE-001", Supervisor, "planned", "build", "Low")
	first := w.pass().Started[0].ExecutionID
	w.m.end(w.p.Dir, first, executor.Exited, 1) // ended, and the ticket did not move
	w.pass()
	if a := w.state().Attempts["2"]; a == nil || a.Count != 1 || w.state().Parked["2"] != nil {
		t.Fatalf("one attempt counted: %+v", a)
	}
	second := ""
	for id, rec := range w.state().Executions {
		if rec.Live() {
			second = id
		}
	}
	if second == "" {
		t.Fatal("it was started again within the limit")
	}
	w.m.end(w.p.Dir, second, executor.Exited, 1)
	w.pass()
	if p := w.state().Parked["2"]; p == nil || !strings.Contains(p.Reason, "2 execution(s) ended without moving it") {
		t.Fatalf("after max_attempts a person is asked: %+v", w.state().Parked)
	}
}

func TestACleanExitThatMovedClearsTheAttemptCount(t *testing.T) {
	w := newWorld(t)
	w.enable(nil)
	w.ticket("2", "SLICE-001", Supervisor, "planned", "build", "Low")
	id := w.pass().Started[0].ExecutionID
	st := w.line.read()
	st.Supervisor.Attempts["2"] = &Attempt{Count: 1, At: "planned@build"}
	_ = store.Write(w.line.path(), st)
	w.m.end(w.p.Dir, id, executor.Exited, 0)
	w.steps["2"] = Step{Stage: "built", Action: "verify"}
	w.line.next["2"] = "" // nothing to run on this pass
	w.pass()
	if w.state().Attempts["2"] != nil || w.line.count("execution.completed") != 1 {
		t.Fatalf("moved and exited cleanly: %+v %v", w.state().Attempts, w.line.types())
	}
}

func TestABeltRunThatReportsStuckParksTheTicketAtOnce(t *testing.T) {
	w := newWorld(t)
	w.enable(nil)
	w.ticket("2", "SLICE-001", Supervisor, "verified", "review", "Low")
	id := w.pass().Started[0].ExecutionID
	w.m.end(w.p.Dir, id, executor.Exited, 0)
	home, _ := executor.Folder(w.p.Dir, id)
	_ = os.WriteFile(filepath.Join(home, "stream.jsonl"), []byte(`{"type":"result","is_error":false,"result":"{\"tickets\":[{\"ticket\":\"2\",\"outcome\":\"stuck\",\"stage\":\"verified\"}]}"}`+"\n"), 0o600)
	w.line.next["2"] = ""
	w.pass()
	if p := w.state().Parked["2"]; p == nil || !strings.Contains(p.Reason, "stuck") {
		t.Fatalf("stuck parks at once: %+v", w.state().Parked)
	}
}

func TestAClaimThatNeverStartedIsReleased(t *testing.T) {
	w := newWorld(t)
	w.enable(nil)
	st := w.line.read()
	st.Supervisor.Executions["x111111111111"] = &Execution{ExecutionID: "x111111111111", TicketID: "2", State: Claimed}
	_ = store.Write(w.line.path(), st)
	pass := w.pass()
	if w.state().Executions["x111111111111"].State != Released || len(pass.Recovered) != 1 || pass.Recovered[0].Found != "claimed, never started" {
		t.Fatalf("released: %+v", pass.Recovered)
	}
}

func TestALiveExecutionIsAdoptedNotRestarted(t *testing.T) {
	w := newWorld(t)
	w.enable(nil)
	w.ticket("2", "SLICE-001", Supervisor, "planned", "build", "Low")
	id := w.pass().Started[0].ExecutionID
	pass := w.pass() // another supervisor's pass: a new lease instance
	if len(pass.Started) != 0 || len(pass.Recovered) != 1 || pass.Recovered[0].Found != "still running" || len(w.m.launched) != 1 {
		t.Fatalf("adopted: %+v", pass)
	}
	if w.state().Executions[id].State != Begun {
		t.Error("it is still running")
	}
}

func TestAnUnknownOutcomeAtTheMergeStationIsNeverRetried(t *testing.T) {
	w := newWorld(t)
	w.enable(nil)
	w.ticket("2", "SLICE-001", Supervisor, "approved", "merge", "Low")
	id := w.pass().Started[0].ExecutionID
	w.m.mu.Lock()
	for pid := range w.m.alive {
		delete(w.m.alive, pid) // gone, with no result
	}
	w.m.mu.Unlock()
	w.pass()
	if p := w.state().Parked["2"]; p == nil || !strings.Contains(p.Reason, "never retried automatically") {
		t.Fatalf("merge is never retried: %+v", w.state().Parked)
	}
	if w.state().Executions[id].State != Unknown {
		t.Error("its outcome is unknown")
	}
}

func TestEmergencyStopPausesTheWorkAndTheNextPassCarriesItOn(t *testing.T) {
	w := newWorld(t)
	w.enable(nil)
	w.ticket("2", "SLICE-001", Supervisor, "planned", "build", "Low")
	id := w.pass().Started[0].ExecutionID
	stop := w.p.Mach("factory", "stop").OK()
	var answer StopAnswer
	stop.Into(&answer)
	if len(answer.Stopped) != 1 || !answer.Stopped[0].Signalled || answer.Note == "" {
		t.Fatalf("the running execution is stopped: %s", stop.Stdout)
	}
	if executor.PausedHow(w.p.Dir, id) != executor.StoppedByPerson {
		t.Error("its folder says a person stopped it")
	}
	w.pass()
	rec := w.state().Executions[id]
	if rec.State != Finished || rec.How != executor.StoppedByPerson || w.state().Parked["2"] != nil || w.state().Attempts["2"] != nil {
		t.Fatalf("paused, not parked, no attempt: %+v", rec)
	}
	if e := w.line.last("execution.completed"); e == nil || e.Data["paused_because"] != "a person stopped the Factory" {
		t.Errorf("the pause is said: %+v", e)
	}
}

func TestOneExecutionStoppedWhileTheFactoryGoesOnWaitsForAPerson(t *testing.T) {
	w := newWorld(t)
	w.enable(nil)
	w.ticket("2", "SLICE-001", Supervisor, "planned", "build", "Low")
	id := w.pass().Started[0].ExecutionID
	w.p.Mach("stop", "--execution", id).OK()
	if w.state().Parked["2"] == nil {
		t.Fatal("the ticket waits for a person")
	}
}

func TestTwoSupervisorsCannotBothOwnAProject(t *testing.T) {
	w := newWorld(t)
	w.enable(nil)
	first := w.factory()
	if _, err := first.Lease.Acquire(LeaseSeconds); err != nil {
		t.Fatal(err)
	}
	second := w.factory()
	if _, err := second.Lease.Acquire(LeaseSeconds); !refusal.Is(err, "supervisor-running") {
		t.Fatalf("the second is refused: %v", err)
	}
	// A dead or expired owner is taken over.
	r := first.Lease.Read()
	r.ExpiresAt = "2020-01-01T00:00:00Z"
	_ = store.Write(first.Lease.Path, r)
	if previous, err := second.Lease.Acquire(LeaseSeconds); err != nil || previous == nil {
		t.Fatalf("an expired owner is taken over: %v", err)
	}
	if err := first.Lease.Heartbeat(LeaseSeconds); err == nil {
		t.Error("a supervisor that lost ownership stops")
	}
}

func TestNoExecutionCanStartHereGivesTheTicketsBack(t *testing.T) {
	w := newWorld(t)
	w.needs.SideloadSwitchedOff = func(func(string) string) (string, string) {
		return "/Library/Application Support/ClaudeCode/managed-settings.json", "disableSideloadFlags"
	}
	w.enable(nil)
	w.ticket("2", "SLICE-001", Supervisor, "planned", "build", "Low")
	pass := w.pass()
	if pass.State != "cannot-start" || !slices.Equal(pass.GivenBack, []string{"2"}) || len(w.m.launched) != 0 {
		t.Fatalf("its tickets go back: %+v", pass)
	}
	if found := executor.ReadCannotStart(w.p.Dir); found == nil || found.SeenIn != "managed-settings" || !slices.Equal(found.GivenBack, []string{"2"}) {
		t.Fatalf("recorded with the tickets: %+v", found)
	}
	h := w.factory().NewHandOver(false)
	if why := h.Ready(); !strings.Contains(why, "managed settings") || h.CannotStart == nil {
		t.Errorf("pull runs the batch in the conversation and says why: %q", why)
	}
	if back := h.CameBack(); !slices.Equal(back, []string{"2"}) || len(h.CameBack()) != 0 {
		t.Error("the tickets that came back are said once")
	}
}

func TestPullNeverClaimsBackgroundWorkThatIsNotHappening(t *testing.T) {
	w := newWorld(t)
	w.enable(nil)
	w.ticket("2", "SLICE-001", Supervisor, "planned", "build", "Low")
	f := w.factory()
	if got := f.NewHandOver(false).Executing(); len(got) != 0 {
		t.Fatalf("nothing runs: %v", got)
	}
	// No session can be found: the batch runs here.
	if why := f.NewHandOver(false).Ready(); why != NoSessionPull {
		t.Fatalf("no session: %q", why)
	}
	w.m.session = 777
	if why := w.factory().NewHandOver(false).Ready(); why != "" {
		t.Fatalf("ready with a session: %q", why)
	}
	if why := w.factory().NewHandOver(true).Ready(); !strings.Contains(why, "--here") {
		t.Errorf("--here: %q", why)
	}
	// A recorded execution whose wrapper is gone is not said to run, even with a live supervisor.
	serving := w.factory()
	if _, err := serving.Lease.Acquire(LeaseSeconds); err != nil {
		t.Fatal(err)
	}
	pid := 4242
	st := w.line.read()
	st.Supervisor.Executions["x222222222222"] = &Execution{ExecutionID: "x222222222222", TicketID: "2", State: Begun, WrapperPid: &pid}
	_ = store.Write(w.line.path(), st)
	if got := w.factory().Executing(); len(got) != 0 {
		t.Fatalf("a wrapper that is gone runs nothing: %v", got)
	}
	w.m.alive[pid] = "/bin/mach factory exec x222222222222"
	if got := w.factory().Executing(); !slices.Equal(got, []string{"2"}) || w.factory().LiveExecution("2") != "x222222222222" {
		t.Errorf("a live wrapper is said: %v", got)
	}
}

func TestAPersonsDisableSticks(t *testing.T) {
	w := newWorld(t)
	w.enable(nil)
	w.p.Mach("factory", "disable").OK()
	f := w.factory()
	raw := f.readPolicy()
	if raw.Source != policy.LocalFile || raw.Enabled {
		t.Fatalf("a valid record saying off: %+v", raw)
	}
	h := f.NewHandOver(false)
	if why := h.Ready(); !strings.Contains(why, "turned the Factory off") {
		t.Fatalf("pull does not turn it back on: %q", why)
	}
	if err := h.Take(); err != nil || f.readPolicy().Enabled {
		t.Error("take never writes over a person's disable")
	}
}

func TestPauseAndResume(t *testing.T) {
	w := newWorld(t)
	w.enable(nil)
	w.p.Mach("pause").OK()
	if !w.factory().readPolicy().Paused || w.line.count("factory.paused") != 1 {
		t.Fatal("paused")
	}
	w.ticket("2", "SLICE-001", Supervisor, "planned", "build", "Low")
	if pass := w.pass(); pass.State != "paused" || len(w.m.launched) != 0 {
		t.Fatalf("a paused Factory starts nothing: %+v", pass)
	}
}

func TestAnOutdatedConsentIsSaidAndNeverWidened(t *testing.T) {
	w := newWorld(t)
	w.standInClaude()
	// What 0.38.1 recorded: Python's rules, and per-station rules, never the one program.
	w.enable(func(r *policy.Record) {
		r.AllowedTools = []string{"Workflow", "Skill", "Agent", "Read", "Write", "Edit", "Glob", "Grep", "Bash(python3 *)",
			"Bash(git status *)", "Bash(/opt/homebrew/bin/python3 *)", "Bash(" + filepath.Join(w.p.Dir, ".factory/bin/mach") + " build *)", "Bash(make test)"}
	})
	f := w.factory()
	raw := f.readPolicy()
	if raw.Source != policy.InvalidFile || !raw.Outdated || raw.Problems[0] != policy.OutdatedConsent {
		t.Fatalf("an outdated consent is not a grant: %+v", raw)
	}
	before := w.p.Read(".factory/local/runner.json")
	if pass := w.pass(); pass.State != "disabled" || pass.Why != policy.OutdatedConsent {
		t.Fatalf("the supervisor runs nothing on it: %+v", pass)
	}
	if why := f.NewHandOver(false).Ready(); why != policy.OutdatedConsent {
		t.Fatalf("pull says so and runs the batch here: %q", why)
	}
	s, _ := f.Status()
	if !s.ConsentOutdated || *s.WhyNot != policy.OutdatedConsent {
		t.Errorf("status says so: %+v", s)
	}
	if w.p.Read(".factory/local/runner.json") != before {
		t.Fatal("nothing was widened silently")
	}
	// A person's start gives it afresh, with the tools 0.50.0 runs with; their own extra tool is not carried over.
	out, err := w.factory().Start(EnableFlags{})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Enabled {
		t.Fatalf("start enables afresh: %s", out.Why)
	}
	after := w.factory().readPolicy()
	if after.Source != policy.LocalFile || !executor.AllowsMach(w.p.Dir, after.AllowedTools) || slices.Contains(after.AllowedTools, "Bash(python3 *)") ||
		slices.Contains(after.AllowedTools, "Bash(make test)") || after.RunnerID != raw.RunnerID {
		t.Errorf("enabled afresh: %+v", after.Record)
	}
}

func TestStartWritesTheGrantAndStartsABackgroundSupervisor(t *testing.T) {
	w := newWorld(t)
	w.standInClaude()
	ran := w.p.Mach("factory", "start", "--budget-per-day", "20").OK()
	var out Enabled
	ran.Into(&out)
	if !out.Enabled || out.Supervisor != "started" || !slices.Equal(w.m.started, []string{"background"}) {
		t.Fatalf("one step: %s", ran.Stdout)
	}
	r := w.factory().readPolicy()
	if r.EnabledBy == "" || r.Limits["max_budget_usd_per_day"] != 20 || !executor.AllowsMach(w.p.Dir, r.AllowedTools) {
		t.Fatalf("the grant: %+v", r.Record)
	}
	if w.line.count("factory.activated") != 1 {
		t.Error("recorded once")
	}
	if info, err := os.Stat(w.p.Path(".factory/local/runner.json")); err != nil || info.Mode().Perm() != 0o600 {
		t.Error("only this user can read or change it")
	}
	if bad := w.p.Mach("factory", "start", "--autonomy", "nonsense"); bad.Code != 2 {
		t.Errorf("a wrong autonomy is a usage error: %d", bad.Code)
	}
}

func TestAPersonsCommandIsRefusedInsideASupervisedExecution(t *testing.T) {
	w := newWorld(t)
	w.p.Env[executor.ExecutionEnv] = "x0123456789ab"
	w.p.Mach("factory", "start").Refused("person-only")
	w.p.Mach("resume").Refused("person-only")
}

func TestTheZeroThreeEightRecordsAreReadAndLoseNothing(t *testing.T) {
	// The factory-enabled fixture's ledger: its supervisor section and every other field survive a read and a write.
	w := newWorld(t)
	data, err := os.ReadFile(filepath.Join("..", "..", "testkit", "fixtures", "factory-enabled", ".factory", "intake", "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	w.p.Write(".factory/intake/ledger.json", string(data))
	lf := w.line.read()
	if lf.Slices["SLICE-001"].Owner != Supervisor || deref(lf.Slices["SLICE-001"].TicketID) != "2" {
		t.Fatalf("read as 0.38.1 wrote it: %+v", lf.Slices["SLICE-001"])
	}
	if err := store.Write(w.line.path(), lf); err != nil {
		t.Fatal(err)
	}
	var before, after map[string]any
	_ = store.Unmarshal(data, &before)
	_ = store.Read(w.line.path(), &after)
	for key := range before {
		if _, ok := after[key]; !ok {
			t.Errorf("%s was lost", key)
		}
	}
}
