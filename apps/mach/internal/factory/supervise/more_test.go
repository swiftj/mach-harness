package supervise

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mach/internal/factory/models"
	"mach/internal/factory/supervise/executor"
	"mach/internal/factory/supervise/policy"
	"mach/internal/station/observe/evals"
	"mach/internal/store"
)

func TestARunThatEndedOnSomethingNotAboutTheWorkStartsAgainLater(t *testing.T) {
	w := newWorld(t)
	w.enable(nil)
	w.ticket("2", "SLICE-001", Supervisor, "planned", "build", "Low")
	id := w.pass().Started[0].ExecutionID
	w.m.end(w.p.Dir, id, executor.Exited, 1)
	home, _ := executor.Folder(w.p.Dir, id)
	_ = os.WriteFile(filepath.Join(home, "stderr.log"), []byte("Error: read ECONNRESET\n"), 0o600)
	pass := w.pass()
	a := w.state().Attempts["2"]
	if a == nil || a.Count != 0 || a.Interrupted == nil || a.Interrupted.Code != "network" || a.Interrupted.RetryAt == nil {
		t.Fatalf("no attempt counted, the same step again later: %+v", a)
	}
	if len(pass.Started) != 0 || !slices.ContainsFunc(pass.Held, func(h Held) bool { return strings.Contains(h.Why, "starts the same step again at") }) {
		t.Errorf("it waits for its time to start again: %+v", pass.Held)
	}
	// After the last start again the ticket stops for a person, saying why.
	st := w.line.read()
	st.Supervisor.Attempts["2"].Interrupted.Tries = pickupTries
	past := "2020-01-01T00:00:00Z"
	st.Supervisor.Attempts["2"].Interrupted.RetryAt = &past
	_ = store.Write(w.line.path(), st)
	again := w.pass().Started[0].ExecutionID
	w.m.end(w.p.Dir, again, executor.Exited, 1)
	home, _ = executor.Folder(w.p.Dir, again)
	_ = os.WriteFile(filepath.Join(home, "stderr.log"), []byte("ECONNRESET"), 0o600)
	w.line.next["2"] = ""
	w.pass()
	if p := w.state().Parked["2"]; p == nil || p.Code != "not-the-work" {
		t.Fatalf("parked after the last try: %+v", w.state().Parked)
	}
}

func TestATicketTheScheduleHoldsWaitsForALaterPass(t *testing.T) {
	w := newWorld(t)
	var asked []string
	w.needs.HeldBeside = func(_ context.Context, _, ticket string, running []string, maxParallel, maxHigh int) string {
		asked = append(asked, ticket+":"+strings.Join(running, ","))
		if len(running) > 0 {
			return "it shares src/app.py with " + running[0] + ", which is in the line"
		}
		return ""
	}
	w.p.Root.Sub = Commands(w.needs, w.m.system())
	w.enable(nil)
	w.ticket("2", "SLICE-001", Supervisor, "planned", "build", "High")
	w.ticket("3", "SLICE-002", Supervisor, "planned", "build", "High")
	pass := w.pass()
	if len(pass.Started) != 1 || !slices.ContainsFunc(pass.Held, func(h Held) bool { return h.TicketID == "3" && strings.Contains(h.Why, "shares src/app.py with 2") }) {
		t.Fatalf("the schedule's rule holds it: %+v", pass)
	}
	if !slices.Equal(asked, []string{"2:", "3:2"}) {
		t.Errorf("asked with what runs: %v", asked)
	}
}

func TestTheStepRunsAgainOnTheNextModelAndItIsRecorded(t *testing.T) {
	w := newWorld(t)
	w.enable(nil)
	w.ticket("2", "SLICE-001", Supervisor, "spec-ready", "plan", "Low")
	w.steps["2"] = Step{Stage: "spec-ready", Action: "plan", Model: "fable", ModelTier: "planning"}
	id := w.pass().Started[0].ExecutionID
	w.m.end(w.p.Dir, id, executor.Exited, 1)
	home, _ := executor.Folder(w.p.Dir, id)
	_ = os.WriteFile(filepath.Join(home, "stream.jsonl"), []byte(`{"type":"result","is_error":true,"subtype":"error_during_execution","result":"API Error: 429 rate_limit_error"}`+"\n"), 0o600)
	w.line.next["2"] = ""
	w.pass()
	rec := w.state().Executions[id]
	if rec.ModelRefused == nil || rec.ModelRefused.Asked != "fable" || deref(rec.ModelRefused.Next) != "opus" || rec.ModelRefused.Attributed != "the model the step started on" {
		t.Fatalf("recorded: %+v", rec.ModelRefused)
	}
	if w.state().Attempts["2"] != nil {
		t.Error("no attempt is counted: the ticket's work was not at fault")
	}
	if models.Effective(w.p.Dir, "fable", "", time.Now()).Model != "opus" {
		t.Error("the next run starts on the next model down")
	}
}

func TestServeTicksUntilDisabledAndWakesOnANote(t *testing.T) {
	w := newWorld(t)
	w.enable(nil)
	f := w.factory()
	served, err := f.Serve(50*time.Millisecond, 2, "background", 0, "factory start")
	if err != nil {
		t.Fatal(err)
	}
	if served.Served != 2 || served.Stopped != "the requested number of passes was made" || f.Lease.Read() != nil {
		t.Fatalf("%+v", served)
	}
	w.p.Mach("factory", "disable").OK()
	served, _ = w.factory().Serve(50*time.Millisecond, 0, "background", 0, "")
	if served.Served != 0 || !strings.Contains(served.Stopped, "not enabled") {
		t.Errorf("a disabled Factory serves nothing: %+v", served)
	}
	if w.factory().Wake("post-merge") {
		t.Error("a hook's note is left only for an enabled Factory")
	}
}

func TestASessionSupervisorEndsWithItsSessionAndPausesItsWork(t *testing.T) {
	w := newWorld(t)
	w.enable(nil)
	served, _ := w.factory().Serve(50*time.Millisecond, 1, "session", 999999, "pull")
	if served.Served != 0 || !strings.Contains(served.Stopped, "session") {
		t.Errorf("no session, no supervisor: %+v", served)
	}
	w.m.alive[31337] = "claude"
	w.ticket("2", "SLICE-001", Supervisor, "planned", "build", "Low")
	f := w.factory()
	go func() {
		time.Sleep(400 * time.Millisecond)
		w.m.mu.Lock()
		delete(w.m.alive, 31337)
		w.m.mu.Unlock()
	}()
	served, err := f.Serve(100*time.Millisecond, 0, "session", 31337, "pull")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(served.Stopped, "session it belonged to ended") || len(served.PausedForSessionEnd) != 1 {
		t.Fatalf("its work is paused: %+v", served)
	}
	if executor.PausedHow(w.p.Dir, served.PausedForSessionEnd[0].ExecutionID) != executor.SessionEnded {
		t.Error("its folder says so")
	}
}

func TestCarryOnGivesReleasedTicketsToASupervisorThatWillRunThem(t *testing.T) {
	w := newWorld(t)
	w.enable(nil)
	w.ticket("2", "SLICE-001", "engineer", "planned", "build", "Low")
	f := w.factory()
	out := f.CarryOn([]string{"2", "LOCAL-009"}, true, "decide")
	if out.Supervisor != "none" || out.WhyNot == nil || *out.WhyNot != NoSession || len(out.Given) != 0 {
		t.Fatalf("no session, no supervisor, nothing given: %+v", out)
	}
	w.m.session = 777
	out = w.factory().CarryOn([]string{"2", "LOCAL-009"}, true, "decide")
	if out.Supervisor != "started" || !slices.Equal(out.Given, []string{"2"}) || len(out.NotGiven) != 1 || !slices.Equal(w.m.started, []string{"session"}) {
		t.Fatalf("given and started: %+v", out)
	}
	if w.line.read().Slices["SLICE-001"].Owner != Supervisor {
		t.Error("the slice is the supervisor's now")
	}
	if out := w.factory().CarryOn(nil, false, "decide"); out.Supervisor != "none" || *out.WhyNot != NoneRunning {
		t.Errorf("the browser app's process starts nothing: %+v", out)
	}
}

func TestStartMakesASessionSupervisorABackgroundOne(t *testing.T) {
	w := newWorld(t)
	w.enable(nil)
	w.m.alive[31337] = "claude"
	f := w.factory()
	f.Lease.Lifetime, f.Lease.SessionPid = "session", 31337
	if _, err := f.Lease.Acquire(LeaseSeconds); err != nil {
		t.Fatal(err)
	}
	out := w.factory().startBackground("factory start")
	if out.Supervisor != "converted" || len(w.m.started) != 0 {
		t.Fatalf("not doubled: %+v", out)
	}
	var note struct {
		Lifetime string `json:"lifetime"`
	}
	if store.Read(w.p.Path(".factory/local/lifetime.json"), &note) != nil || note.Lifetime != "background" {
		t.Error("asked to become a background one")
	}
	if !f.sessionOver() && f.Lease.Lifetime == "background" {
		return
	}
	t.Error("the supervisor takes the request")
}

func TestStatusSaysWhatTheFloorReads(t *testing.T) {
	w := newWorld(t)
	w.enable(nil)
	w.ticket("2", "SLICE-001", Supervisor, "planned", "build", "Low")
	w.pass()
	f := w.factory()
	if _, err := f.Lease.Acquire(LeaseSeconds); err != nil {
		t.Fatal(err)
	}
	var s map[string]any
	w.p.Mach("factory", "status").OK().Into(&s)
	sup := s["supervisor"].(map[string]any)
	if s["factory"] != "supervised" || sup["running"] != true || sup["lifetime"] != "background" || len(s["executions"].([]any)) != 1 {
		t.Fatalf("%v", s)
	}
	var stop map[string]any
	w.p.Mach("factory", "stop").OK().Into(&stop)
	if len(stop["stopped"].([]any)) != 1 || stop["supervisor_stopped"] != true || stop["note"] == "" {
		t.Errorf("%v", stop)
	}
}

func TestMonitoringRequestsAreGroomedThenBuiltOnlyBelowHigh(t *testing.T) {
	w := newWorld(t)
	f := w.factory()
	m := f.newMonitor()
	w.p.Record(".factory/worktrees/7/cell.json", map[string]any{"ticket_id": "7", "risk": "Low"})
	if ok, risk := m.riskGate("7", "High"); !ok || risk != "Medium" {
		t.Errorf("Low is raised to Medium before it is built: %v %s", ok, risk)
	}
	var cell map[string]any
	_ = store.Read(w.p.Path(".factory/worktrees/7/cell.json"), &cell)
	if cell["risk"] != "Medium" || cell["risk_floor"] == nil {
		t.Errorf("recorded on the ticket: %v", cell)
	}
	w.p.Record(".factory/worktrees/8/cell.json", map[string]any{"ticket_id": "8", "risk": "High"})
	if ok, why := m.riskGate("8", "High"); ok || !strings.Contains(why, "High risk") {
		t.Error("High is not built unattended")
	}
	if ok, _ := m.riskGate("7", "Low"); ok {
		t.Error("above the machine's limit")
	}
	if taken := m.TakeIn(true); taken.Problem == nil || !strings.Contains(*taken.Problem, "GitHub issues") {
		t.Errorf("monitoring requests are GitHub issues: %+v", taken)
	}
	// The cap and the places hold in a pass, oldest first.
	_ = w.line.Locked(context.Background(), "test", func(l Ledger) error {
		entries := l.Monitoring()
		for i, n := range []string{"30", "10", "20", "40"} {
			entries[n] = &MonitorEntry{TicketID: n, Issue: int64(i), CreatedAt: "2026-12-0" + string(rune('1'+i)) + "T00:00:00Z", Open: true, State: "taken_in"}
		}
		m.cap = 3
		if got := m.selectForGrooming(l, 2); !slices.Equal(got, []string{"30", "10"}) {
			t.Errorf("at most the places, oldest first: %v", got)
		}
		return nil
	})
}

func TestTheGrantIsIgnoredInObserveAndHeldByTheProject(t *testing.T) {
	w := newWorld(t)
	yes := true
	w.enable(func(r *policy.Record) { r.MonitoringRequests = &yes })
	if !w.factory().Policy().Granted {
		t.Fatal("granted")
	}
	w.p.Write(".factory/config.json", `{"build": {"require_audit": false}, "factory": {"monitoring_requests": false}}`)
	if w.factory().Policy().Granted {
		t.Error("a tracked false holds a granted machine")
	}
	w.p.Write(".factory/config.json", `{"build": {"require_audit": false}}`)
	w.enable(func(r *policy.Record) { r.MonitoringRequests = &yes; r.Autonomy = "observe" })
	if w.factory().Policy().Granted {
		t.Error("ignored in observe")
	}
}

func TestOneSupervisedExecutionForTheEvals(t *testing.T) {
	w := newWorld(t)
	w.p.Program("claude", `echo '{"type":"system","subtype":"init","session_id":"s"}'
echo '{"type":"result","subtype":"success","is_error":false,"total_cost_usd":1.25,"result":"{}"}'`)
	out, err := EvalExecute(context.Background(), evals.Execution{Clone: w.p.Dir, Ticket: "LOCAL-001", CaseID: "case-1", Claude: "claude",
		Tools: EvalDefaultTools(), LimitUSD: 5, Minutes: 5, Until: "review"})
	if err != nil {
		t.Fatal(err)
	}
	if out.How == nil || *out.How != executor.Exited || out.CostUSD == nil || *out.CostUSD != 1.25 || out.Provenance == nil {
		t.Fatalf("%+v", out)
	}
	var spec executor.Spec
	home, _ := executor.Folder(w.p.Dir, out.ExecutionID)
	_ = store.Read(filepath.Join(home, "spec.json"), &spec)
	if line := strings.Join(spec.Argv, " "); !strings.Contains(line, "--max-budget-usd 5") || !strings.Contains(line, `"until":"review"`) ||
		!strings.Contains(line, executor.MachRule(w.p.Dir)) {
		t.Errorf("%s", line)
	}
	line, err := EvalLine(context.Background(), w.p.Dir)
	if err != nil || line.Count == 0 || line.Files["workflow:belt"] == "" {
		t.Errorf("%+v %v", line, err)
	}
}

func TestStatusCarriesTheMergedTicketsOnlyOnThisComputer(t *testing.T) {
	w := newWorld(t)
	w.p.Git("remote", "add", "origin", "git@github.com:acme/widgets.git")
	w.p.Git("update-ref", "refs/remotes/origin/main", "HEAD")
	w.p.Git("checkout", "--quiet", "-b", "landed-13")
	w.p.Write("landed-13.txt", "13\n")
	w.p.Commit("Work on 13")
	w.p.Git("checkout", "--quiet", "main")
	w.p.Git("merge", "--quiet", "--no-ff", "-m", "Merge 13: A change", "landed-13")
	var s Status
	w.p.Mach("factory", "status").OK().Into(&s)
	if s.Unpushed == nil || len(s.Unpushed.Tickets) != 1 || s.Unpushed.Tickets[0] != "13" || s.Unpushed.Commits != 2 {
		t.Fatalf("%+v", s.Unpushed)
	}
	if !strings.Contains(s.Words(), "1 merged ticket (13) is on main on this computer and not on GitHub. Push main,") {
		t.Fatal(s.Words())
	}
}
