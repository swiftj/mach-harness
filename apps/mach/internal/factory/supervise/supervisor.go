package supervise

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"mach/internal/config"
	"mach/internal/factory/models"
	"mach/internal/factory/supervise/executor"
	"mach/internal/factory/supervise/policy"
	"mach/internal/factory/supervise/provenance"
	"mach/internal/gitx"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/work"
)

// Supervisor is who the events and the slices' ownership name for unattended work.
const Supervisor = "supervisor"

// MergeWait is why an approved ticket waits on a machine that does not merge unattended.
const MergeWait = "it is approved and waits for a person to merge it"

// neverRetried are stations whose effects reach beyond the ticket: an unknown outcome goes to a person.
var neverRetried = map[string]bool{"merge": true, "cleanup": true}

// quietNeeds are stops nobody has to act on: no message.
var quietNeeds = map[string]bool{"": true, "nothing": true, "worker-in-cell": true, "taken-over": true}

// 0.38.1 pickup.TRIES and WAITS: a run that ended on something not about the work starts again, up to three times,
// after 1, 5 and then 15 minutes.
const pickupTries = 3

var pickupWaits = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute}

func refusalf(code, format string, args ...any) error { return refusal.Newf(code, format, args...) }

// Pass is what one supervisor pass did and decided.
type Pass struct {
	At             string             `json:"at"`
	State          string             `json:"state"` // disabled, cannot-start, paused, observe, supervised
	Autonomy       string             `json:"autonomy"`
	Why            string             `json:"why,omitzero"`
	Recovered      []Recovered        `json:"recovered"`
	Dispatched     []DispatchedSlice  `json:"dispatched"`
	Started        []Start            `json:"started"`
	Held           []Held             `json:"held"`
	Running        []string           `json:"running"`
	Notes          []string           `json:"notes"`
	FactoryStarted bool               `json:"factory_started"`
	Intake         jsontext.Value     `json:"intake,omitzero"`
	Monitoring     *Taken             `json:"monitoring,omitzero"`
	Limits         *PlanLimits        `json:"limits,omitzero"`
	NeedsPerson    []string           `json:"needs_person,omitzero"`
	Parked         map[string]*Parked `json:"parked,omitzero"`
	ObserveDue     bool               `json:"observe_due,omitzero"`
	GivenBack      []string           `json:"given_back,omitzero"`
}

// Recovered is an execution an earlier pass or supervisor left, and what was found.
type Recovered struct {
	ExecutionID string `json:"execution_id"`
	TicketID    string `json:"ticket_id"`
	Found       string `json:"found"`
}

// Start is an execution started, or why it was not.
type Start struct {
	Started     bool   `json:"started,omitzero"`
	TicketID    string `json:"ticket_id"`
	SliceID     string `json:"slice_id,omitzero"`
	ExecutionID string `json:"execution_id,omitzero"`
	SessionID   string `json:"session_id,omitzero"`
	Why         string `json:"why,omitzero"`
}

func refs(ticket, execution string) map[string]string {
	r := map[string]string{"cell": ".factory/worktrees/" + ticket + "/cell.json"}
	if execution != "" {
		r["execution"] = ".factory/local/executions/" + execution + "/"
	}
	return r
}

func common(rec *Execution) Event {
	return Event{TicketID: rec.TicketID, SliceID: deref(rec.SliceID), ExecutionID: rec.ExecutionID, Refs: refs(rec.TicketID, rec.ExecutionID)}
}

func emit(l Ledger, base Event, kind string, data map[string]any) {
	base.Type, base.Data = kind, data
	l.Emit(base)
}

func orNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// capInfo is where the limit on tickets at once comes from.
type capInfo struct {
	Project       int  `json:"project"`
	MachinePolicy *int `json:"machine_policy"`
	InForce       int  `json:"in_force"`
}

// capLine holds the line to the limit on tickets at once in force on this machine: the smaller of the project's
// setting and this machine's policy. Every plan made after it reports as free what the supervisor may actually use.
func (f *Factory) capLine(pol policy.Policy) capInfo {
	info := capInfo{Project: f.Line.MaxParallel()}
	if v, ok := pol.Limits["max_parallel"]; ok && pol.Source == policy.LocalFile {
		m := int(v)
		info.MachinePolicy = &m
		f.Line.SetMaxParallel(min(f.Line.MaxParallel(), m))
	}
	info.InForce = f.Line.MaxParallel()
	return info
}

func (f *Factory) places() int { return f.Line.MaxParallel() }

// attach marks everything the ledger records from here on as this supervisor's doing.
func (f *Factory) attach(pol policy.Policy) {
	f.Line.Attribute(pol.RunnerID, Supervisor)
	f.capLine(pol)
}

func (f *Factory) audit() policy.Audit {
	cfg, err := config.Load(f.Project)
	if err != nil {
		return policy.Audit{State: "missing", Reason: err.Error()}
	}
	a := work.Audit(f.ctx(), f.Project, cfg, f.now())
	return policy.Audit{State: a.State, Tier: deref(a.Tier), Reason: a.Reason}
}

// authorize is asked by intake immediately before it dispatches, and by start before it launches. The answer comes
// from the disk, not from memory.
func (f *Factory) authorize() (bool, string) {
	pol := f.Policy()
	if ok, why := pol.MayExecute(); !ok {
		return false, why
	}
	if !f.Lease.Owned() {
		return false, "this supervisor does not own the project"
	}
	a := f.audit()
	if a.State != "ok" && a.State != "off" {
		why := "the readiness audit is " + a.State
		if a.State == "stale" && a.Reason != "" {
			why += " (" + a.Reason + ")"
		}
		return false, why
	}
	return true, ""
}

// ---- one pass ----

// Tick is one pass, its messages sent after the ledger is released.
func (f *Factory) Tick() (*Pass, error) {
	defer f.sendMessages()
	pass, err := f.onePass()
	if err == nil {
		f.retryMessages(pass)
	}
	return pass, err
}

func (f *Factory) onePass() (*Pass, error) {
	pol := f.Policy()
	pass := &Pass{At: stampZ(f.now()), State: "disabled", Autonomy: pol.Autonomy, Recovered: []Recovered{}, Dispatched: []DispatchedSlice{},
		Started: []Start{}, Held: []Held{}, Running: []string{}, Notes: []string{}}
	if !pol.Running() {
		switch {
		case len(pol.Problems) > 0:
			pass.Why = pol.Problems[0]
		case len(pol.RestrictedByProject) > 0:
			pass.Why = pol.RestrictedByProject[0]
		default:
			pass.Why = "The Factory is not enabled on this machine."
		}
		return pass, nil
	}
	line, err := f.requireLine()
	if err != nil {
		return nil, err
	}
	if err := f.Lease.Heartbeat(LeaseSeconds); err != nil {
		return nil, err
	}
	f.attach(pol)
	if pol.AutoSync {
		if res, err := gitx.At(f.Project).Run(f.ctx(), "fetch", "origin"); err != nil || !res.OK() {
			pass.Notes = append(pass.Notes, "Could not reach the shared repository; using what was fetched before.") // offline is not an error
		}
	}
	var before string
	stopped := false
	err = line.Locked(f.ctx(), "supervisor", func(l Ledger) error {
		before, _ = l.Source()
		f.recover(l, pol, pass)
		f.learningDue(l, pass)
		if ok, _ := pol.MayExecute(); ok && f.cannotStartHere(l, pass) {
			stopped = true
		}
		return nil
	})
	if err != nil || stopped {
		return pass, err
	}
	if pass.Intake, err = line.Reconcile(f.ctx()); err != nil {
		if !isRefusal(err) {
			return nil, err
		}
		pass.Notes = append(pass.Notes, err.Error())
	}
	station := f.monitoring(pol)
	if station != nil { // only when this machine's effective policy grants monitoring requests
		taken := station.TakeIn(false)
		pass.Monitoring = &taken
	}
	var plan *Plan
	allowed, why := pol.MayExecute()
	err = line.Locked(f.ctx(), "supervisor", func(l Ledger) error {
		if after, branch := l.Source(); after != "" && after != before {
			emit(l, Event{Refs: map[string]string{"integration_branch": branch}}, "revision.discovered", map[string]any{"from_commit": orNil(before), "commit": after})
		}
		var err error
		if plan, err = line.Plan(f.ctx(), l, true); err != nil {
			return err
		}
		f.observe(l, plan)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if allowed {
		f.dispatch(pol, plan, pass)
	}
	err = line.Locked(f.ctx(), "supervisor", func(l Ledger) error {
		if allowed {
			var err error
			if plan, err = line.Plan(f.ctx(), l, true); err != nil {
				return err
			}
			f.startRunnable(l, pol, plan, pass)
			if station != nil {
				f.scheduleMonitoring(station, l, pol, pass)
			}
			pass.State, pass.FactoryStarted = "supervised", len(pass.Started) > 0
		} else {
			pass.State = "observe"
			if pol.Paused {
				pass.State = "paused"
			}
			for _, key := range plan.Dispatchable {
				pass.Held = append(pass.Held, Held{SliceID: key, Why: why})
			}
			for _, r := range plan.Runnable {
				pass.Held = append(pass.Held, Held{TicketID: r.TicketID, Why: why})
			}
		}
		pass.Held = append(pass.Held, waitingForAPlace(plan)...)
		pass.Limits = &plan.Limits
		f.decided(l, pass)
		s := l.Supervisor()
		s.LastTick = pass.At
		for _, rec := range s.Executions {
			if rec.Live() {
				pass.Running = append(pass.Running, rec.TicketID)
			}
		}
		sort.Strings(pass.Running)
		pass.NeedsPerson, pass.Parked = plan.NeedsPerson, s.Parked
		return nil
	})
	return pass, err
}

func isRefusal(err error) bool { _, ok := refusal.As(err); return ok }

// cannotStartHere: no execution can start on this machine (the organization's settings, or an execution or check that
// ended so). The tickets this supervisor took go back to the engineer, as a person's take-over gives them, the reason is
// recorded with them, and the supervisor stops. The next pull runs them in the conversation. Not while an execution is
// still running here: it settles first.
func (f *Factory) cannotStartHere(l Ledger, pass *Pass) bool {
	found := executor.CannotStartHere(f.Project, f.managedRefusal(), f.now())
	if found == nil {
		return false
	}
	for _, rec := range l.Supervisor().Executions {
		if rec.Live() {
			return false
		}
	}
	given := handBack(l, nil)
	if len(given) > 0 {
		earlier := found.GivenBack
		told := false
		found = executor.RecordCannotStart(f.Project, found.Code, found.Why, found.SeenIn, f.now(), func(c *executor.CannotStart) {
			c.GivenBack = unique(append(append([]string{}, earlier...), given...))
			c.GivenBackAt, c.Told = stampZ(f.now()), &told
		})
	}
	pass.State, pass.Why, pass.GivenBack = "cannot-start", found.Why, given
	for _, t := range given {
		pass.Held = append(pass.Held, Held{TicketID: t, Why: "no Factory execution can start here, so it went back to the engineer: " + found.Why})
	}
	f.decided(l, pass)
	return true
}

func unique(list []string) []string {
	var out []string
	for _, s := range list {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// managedRefusal is the managed settings' sentence, "" when they do not switch --plugin-dir off. Read here, the doctor's
// way (executor.SideloadSwitchedOff), unless a need gives the reading.
func (f *Factory) managedRefusal() string {
	if f.Needs.SideloadSwitchedOff != nil {
		path, key := f.Needs.SideloadSwitchedOff(f.getenv)
		return executor.ManagedRefusal(path, key)
	}
	path, _ := executor.SideloadSwitchedOff(f.getenv, f.Sys.ManagedSettings)
	return executor.ManagedRefusal(path, executor.SideloadKey)
}

// handBack gives the supervisor's slices back to the engineer, as a person's take-over does: these tickets', or (nil)
// every one it holds that is in the line. Returns the tickets given back.
func handBack(l Ledger, tickets []string) []string {
	given := []string{}
	for _, s := range l.Slices() {
		if s.Owner != Supervisor {
			continue
		}
		if tickets != nil && !slices.Contains(tickets, s.TicketID) {
			continue
		}
		if tickets == nil && (!s.Dispatched || s.Integrated) {
			continue
		}
		l.SetOwner(s.SliceID, "engineer")
		if s.TicketID != "" {
			given = append(given, s.TicketID)
		}
	}
	return given
}

func waitingForAPlace(plan *Plan) []Held {
	var held []Held
	why := fmt.Sprintf("it is ready and waits for a free place: %d of %d in use", plan.Limits.Active, plan.Limits.MaxParallel)
	for _, key := range plan.WaitingForAPlace {
		held = append(held, Held{SliceID: key, Why: why})
	}
	return held
}

// observe records each change of a ticket's stage, as the stations themselves recorded it.
func (f *Factory) observe(l Ledger, plan *Plan) {
	seen := l.Supervisor().Observed
	for _, row := range plan.Slices {
		if row.TicketID == "" || row.Stage == "" || seen[row.TicketID] == row.Stage {
			continue
		}
		emit(l, Event{SliceID: row.SliceID, EpicID: row.EpicID, Issue: row.Issue, Revision: row.Revision, TicketID: row.TicketID,
			Refs: refs(row.TicketID, "")}, "station.observed", map[string]any{"from_stage": orNil(seen[row.TicketID]), "stage": row.Stage})
		seen[row.TicketID] = row.Stage
	}
}

// decided says what was decided, once per distinct decision.
func (f *Factory) decided(l Ledger, pass *Pass) {
	d := &Decision{State: pass.State, Dispatched: []string{}, Started: []string{}, Held: pass.Held}
	if d.Held == nil {
		d.Held = []Held{}
	}
	for _, item := range pass.Dispatched {
		d.Dispatched = append(d.Dispatched, item.SliceID)
	}
	for _, item := range pass.Started {
		d.Started = append(d.Started, item.TicketID)
	}
	s := l.Supervisor()
	same := false
	if s.LastDecision != nil {
		a, _ := json.Marshal(decisionView(s.LastDecision))
		b, _ := json.Marshal(decisionView(d))
		same = string(a) == string(b)
	}
	if !same && (len(d.Dispatched) > 0 || len(d.Started) > 0 || len(d.Held) > 0 || s.LastDecision != nil) {
		s.LastDecision = d
		emit(l, Event{}, "scheduling.decided", map[string]any{"state": d.State, "dispatched": d.Dispatched, "started": d.Started, "held": d.Held})
	}
}

func decisionView(d *Decision) any {
	return struct {
		State      string   `json:"state"`
		Dispatched []string `json:"dispatched"`
		Started    []string `json:"started"`
		Held       []Held   `json:"held"`
	}{d.State, d.Dispatched, d.Started, d.Held}
}

// ---- recovery ----

func (f *Factory) outcome(id string) executor.Outcome {
	return executor.ReadOutcome(f.Project, id, f.Needs.NotTheWork)
}

func (f *Factory) wrapperAlive(pid *int, id string) bool {
	return executor.Alive(f.ctx(), f.Sys.Exec, pid, id)
}

// recover settles every execution not known to have ended: a claim that never started, one still running, one that
// ended (perhaps while no supervisor watched), and one gone without a result. The ticket's own records decide what it
// means.
func (f *Factory) recover(l Ledger, pol policy.Policy, pass *Pass) {
	s := l.Supervisor()
	for _, id := range sortedKeys(s.Executions) {
		rec := s.Executions[id]
		if !rec.Live() {
			continue
		}
		facts := f.outcome(id)
		adopted := rec.Instance != f.Lease.Instance
		recovery := func(kind string) {
			emit(l, Event{TicketID: rec.TicketID, SliceID: deref(rec.SliceID), ExecutionID: id}, "recovery.started", map[string]any{"kind": kind})
		}
		switch {
		case facts.Ended:
			if adopted {
				recovery("ended-while-unwatched")
			}
			f.finish(l, pol, rec, facts, true)
			pass.Recovered = append(pass.Recovered, Recovered{id, rec.TicketID, "ended"})
		case f.wrapperAlive(rec.WrapperPid, id) || f.wrapperAlive(facts.WrapperPid, id):
			if adopted {
				rec.Instance = f.Lease.Instance
				recovery("still-running")
				pass.Recovered = append(pass.Recovered, Recovered{id, rec.TicketID, "still running"})
			}
		case executor.PausedHow(f.Project, id) != "":
			// Stopped because its session ended or a person stopped the Factory, and its wrapper went before writing a result.
			how := executor.PausedHow(f.Project, id)
			recovery(how)
			facts.How = how
			if facts.EndedAt == "" {
				facts.EndedAt = stampZ(f.now())
			}
			f.finish(l, pol, rec, facts, true)
			found := "paused when its session ended"
			switch how {
			case executor.StoppedByPerson:
				found = "paused when a person stopped the Factory"
			case executor.TakenOver:
				found = "stopped when a person took its ticket over"
			}
			pass.Recovered = append(pass.Recovered, Recovered{id, rec.TicketID, found})
		case rec.State == Claimed && !facts.Started && rec.WrapperPid == nil:
			// Reserved, never launched: nothing ran, so nothing is uncertain. Give the place back.
			rec.State, rec.EndedAt = Released, stampZ(f.now())
			recovery("claim-never-started")
			pass.Recovered = append(pass.Recovered, Recovered{id, rec.TicketID, "claimed, never started"})
		default:
			recovery("outcome-unknown")
			f.finish(l, pol, rec, facts, false)
			pass.Recovered = append(pass.Recovered, Recovered{id, rec.TicketID, "outcome unknown"})
		}
	}
}

func sortedKeys[T any](m map[string]T) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (f *Factory) nextStep(ticket string) Step {
	if f.Needs.NextStep == nil {
		return Step{}
	}
	step, err := f.Needs.NextStep(f.ctx(), f.Project, ticket)
	if err != nil {
		return Step{}
	}
	return step
}

func (f *Factory) maxAttempts(pol policy.Policy) int {
	if v, ok := pol.Limits["max_attempts"]; ok {
		return int(v)
	}
	return 2
}

// finish closes an execution. Where the ticket now stands is read from its records, never from the run's own account.
func (f *Factory) finish(l Ledger, pol policy.Policy, rec *Execution, facts executor.Outcome, known bool) {
	s := l.Supervisor()
	ticket := rec.TicketID
	step := f.nextStep(ticket)
	moved := step.Stage != deref(rec.StageAtStart) || step.Action != deref(rec.ActionAtStart)
	var build *BuildAt
	if step.Stage == "building" {
		build = f.buildAt(ticket, rec.ExecutionID)
	}
	// A build moves within its stage: build tasks this execution completed are progress too.
	moved = moved || build != nil && build.TasksCompleted > 0
	rec.State = Finished
	if !known {
		rec.State = Unknown
	}
	rec.EndedAt = facts.EndedAt
	if rec.EndedAt == "" {
		rec.EndedAt = stampZ(f.now())
	}
	rec.How = "unknown"
	if known {
		rec.How = facts.How
	}
	rec.ExitCode, rec.CostUSD = facts.ExitCode, facts.CostUSD
	if facts.SessionID != "" {
		rec.SessionID = facts.SessionID
	}
	rec.RefusedTools = append([]string{}, facts.RefusedTools...)
	rec.StageAtEnd, rec.NextAtEnd, rec.Moved, rec.BuildAtEnd = ptr(step.Stage), ptr(step.Action), &moved, build
	base := common(rec)
	var claudeError any
	if facts.IsError != nil && *facts.IsError {
		claudeError = orNil(facts.Subtype)
	}
	failed := func(more map[string]any) map[string]any {
		data := map[string]any{"stage": orNil(step.Stage), "next": orNil(step.Action), "how": rec.How, "claude_error": claudeError,
			"exit_code": rec.ExitCode, "attempt": nil, "session_id": orNil(rec.SessionID)}
		for k, v := range more {
			data[k] = v
		}
		return data
	}
	if facts.Initialized {
		executor.ClearCannotStart(f.Project) // Claude Code started for real: nothing is known to stop the next execution here
	} else if known && facts.CannotStart != nil && !moved {
		// It could not start, for a reason the next execution would meet too: recorded for this machine, no attempt counted
		// and nothing stopped for a person. The next pass gives the supervisor's tickets back to the engineer and stops.
		executor.RecordCannotStart(f.Project, facts.CannotStart.Code, facts.CannotStart.Why, "execution", f.now(),
			func(c *executor.CannotStart) { c.ExecutionID = rec.ExecutionID })
		rec.State, rec.CannotStart = Finished, facts.CannotStart
		emit(l, base, "execution.failed", failed(map[string]any{"claude_error": nil, "cannot_start": facts.CannotStart}))
		return
	}
	if known && executor.Paused[facts.How] {
		// The session ended, a person stopped the Factory, or a person took the ticket over: the work paused. Nothing is
		// parked and no attempt counted. Merge and cleanup reach beyond the ticket, so one of those cut short goes to a person.
		byPerson, taken := facts.How == executor.StoppedByPerson, facts.How == executor.TakenOver
		because := "the Claude Code session ended"
		if taken {
			because = "a person took the ticket over"
		} else if byPerson {
			because = "a person stopped the Factory"
		}
		rec.State = Finished
		if neverRetried[deref(rec.ActionAtStart)] && !moved && !taken {
			emit(l, base, "execution.failed", failed(map[string]any{"claude_error": nil}))
			code := "outcome-unknown"
			if byPerson {
				code = ""
			}
			f.park(l, ticket, "The "+deref(rec.ActionAtStart)+" station was running when "+because+", and what it did is not known. It is never retried automatically.", base, code)
			return
		}
		emit(l, base, "execution.completed", map[string]any{"stage": orNil(step.Stage), "next": orNil(step.Action), "waiting_for": orNil(step.Needs),
			"how": rec.How, "exit_code": rec.ExitCode, "seen_to_end": false, "cost_usd": rec.CostUSD, "session_id": orNil(rec.SessionID),
			"refused_tools": rec.RefusedTools, "paused_because": because})
		return
	}
	if known && !moved && facts.ModelRefused != nil && f.modelRefused(l, rec, step, facts, base) {
		return // it runs again on the next model that can be used; no attempt is counted
	}
	if moved {
		if a := s.Attempts[ticket]; a != nil {
			a.Interrupted = nil // the work moved on: a later ending counts from one again
		}
	}
	if known && !moved && rec.StopRequestedAt == "" && facts.NotTheWork != "" {
		f.pickedUpAgain(l, rec, step, facts, base, facts.NotTheWork)
		return
	}
	var stuck []string
	if build == nil || build.TasksCompleted == 0 {
		stuck = f.notProgressing(s, rec, facts, known)
	}
	count := func() int {
		n := 1
		if a := s.Attempts[ticket]; a != nil {
			n = a.Count + 1
		}
		at := step.Stage + "@" + step.Action
		if a := s.Attempts[ticket]; a != nil {
			a.Count, a.At = n, at
		} else {
			s.Attempts[ticket] = &Attempt{Count: n, At: at}
		}
		return n
	}
	if stuck != nil {
		// A deterministic stop: running the same work again would stop in the same place. A person decides.
		n := count()
		emit(l, base, "execution.failed", failed(map[string]any{"attempt": n, "not_progressing": stuck[0]}))
		f.park(l, ticket, stuck[1], base, "no-progress")
		return
	}
	if moved || known && step.Action == "stop" {
		if known && rec.How == executor.Exited && rec.ExitCode != nil && *rec.ExitCode == 0 {
			delete(s.Attempts, ticket) // only a clean exit clears the count; a killed run that moved does not
		}
		emit(l, base, "execution.completed", map[string]any{"stage": orNil(step.Stage), "next": orNil(step.Action), "waiting_for": orNil(step.Needs),
			"how": rec.How, "exit_code": rec.ExitCode, "seen_to_end": known, "cost_usd": rec.CostUSD, "session_id": orNil(rec.SessionID),
			"refused_tools": rec.RefusedTools})
		if step.Stop && !quietNeeds[step.Needs] {
			f.outbox = append(f.outbox, message{"wait", ticket, step.Stage, step.Needs}) // it ended with the ticket waiting for a person
		}
		return
	}
	if len(rec.RefusedTools) > 0 {
		// It got nowhere and was refused something: never granted quietly. A person sees what was asked for and decides.
		f.park(l, ticket, "It made no progress and needed tools that are not allowed: "+strings.Join(rec.RefusedTools, ", ")+".", base, "tool-refused")
	}
	n := count()
	more := map[string]any{"attempt": n}
	if rec.ModelRefused != nil {
		more["model_refused"] = rec.ModelRefused
	}
	emit(l, base, "execution.failed", failed(more))
	if !known && neverRetried[deref(rec.ActionAtStart)] {
		f.park(l, ticket, "The "+deref(rec.ActionAtStart)+" station was running when its execution was lost, and what it did is not known. It is never retried automatically.",
			base, "outcome-unknown")
	} else if n >= f.maxAttempts(pol) {
		f.park(l, ticket, fmt.Sprintf("%d execution(s) ended without moving it past '%s'.", n, step.Stage), base, "no-progress")
	}
}

// modelRefused: the run ended because a model was refused or not available. The refused model is the one the error
// names, else the model the step started on, and the record says which. It is remembered on this machine for a bounded
// time, so the next run of this step starts on the next model down that is not known to fail. True when that changes
// the model this step runs on: the run is retried without counting an attempt.
func (f *Factory) modelRefused(l Ledger, rec *Execution, step Step, facts executor.Outcome, base Event) bool {
	r := facts.ModelRefused
	startedOn := deref(rec.ModelAtStart)
	asked, attributed := r.Model, "named in the error"
	if asked == "" {
		asked, attributed = models.Family(startedOn), "the model the step started on"
	}
	if asked == "" {
		return false // neither the error nor the step names a model: nothing honest to remember
	}
	var entry *models.Unusable
	_ = models.Update(f.Project, func(s *models.State) error {
		entry = s.Remember(asked, r.Code, r.Why, "execution "+rec.ExecutionID+", ticket "+rec.TicketID, f.now(), 0)
		return nil
	})
	note := &ModelRefusalNote{Asked: asked, Code: r.Code, Why: r.Why, Attributed: attributed}
	if entry != nil {
		note.Until = &entry.Until
	}
	rec.ModelRefused = note
	if entry == nil || startedOn == "" || models.Family(startedOn) != models.Family(asked) {
		return false
	}
	chosen := models.Effective(f.Project, startedOn, "", f.now())
	if !chosen.Changed() {
		return false
	}
	note.Next = &chosen.Model
	var claudeError any
	if facts.IsError != nil && *facts.IsError {
		claudeError = orNil(facts.Subtype)
	}
	emit(l, base, "execution.failed", map[string]any{"stage": orNil(step.Stage), "next": orNil(step.Action), "how": rec.How, "claude_error": claudeError,
		"exit_code": rec.ExitCode, "attempt": nil, "session_id": orNil(rec.SessionID), "model_refused": note})
	return true
}

func (f *Factory) pickupWhy(code string) string {
	if f.Needs.PickupWhy != nil {
		if why := f.Needs.PickupWhy(code); why != "" {
			return why
		}
	}
	return "its agent ended on something that is not about the work"
}

// pickedUpAgain: the run ended on something not about the work (the API or the network could not be reached, a rate or
// overload answer, a server error, or it was cut off). The same step starts again on a later pass, after 1, 5 and then
// 15 minutes, with no attempt counted. After the last of those the ticket is parked, saying when it stopped and why.
func (f *Factory) pickedUpAgain(l Ledger, rec *Execution, step Step, facts executor.Outcome, base Event, code string) {
	s := l.Supervisor()
	ticket := rec.TicketID
	entry := s.Attempts[ticket]
	if entry == nil {
		entry = &Attempt{At: step.Stage + "@" + step.Action}
		s.Attempts[ticket] = entry
	}
	tries := 1
	if entry.Interrupted != nil {
		tries = entry.Interrupted.Tries + 1
	}
	ended, ok := store.Time(rec.EndedAt)
	if !ok {
		ended = f.now()
	}
	what := deref(rec.ActionAtStart)
	if what == "" {
		what = step.Action
	}
	if what == "" {
		what = "current"
	}
	found := map[string]any{"code": code, "why": f.pickupWhy(code), "try": tries, "of": pickupTries}
	if tries <= pickupTries {
		retry := stampZ(ended.Add(pickupWaits[tries-1]))
		found["retry_at"] = retry
		entry.Interrupted = &Interrupted{Tries: tries, Code: code, RetryAt: &retry, Step: what, At: stampZ(ended)}
	} else {
		entry.Interrupted = &Interrupted{Tries: tries, Code: code, Step: what, At: stampZ(ended), Stopped: true}
	}
	var claudeError any
	if facts.IsError != nil && *facts.IsError {
		claudeError = orNil(facts.Subtype)
	}
	emit(l, base, "execution.failed", map[string]any{"stage": orNil(step.Stage), "next": orNil(step.Action), "how": rec.How, "claude_error": claudeError,
		"exit_code": rec.ExitCode, "attempt": nil, "session_id": orNil(rec.SessionID), "not_the_work": found})
	if tries > pickupTries {
		said := "The " + what + " step of " + ticket + " stopped at " + stampZ(ended) + " because " + f.pickupWhy(code) + ". It waits for a person."
		if f.Needs.SaidStopped != nil {
			said = f.Needs.SaidStopped(ticket, what, code, stampZ(ended), f.now())
		}
		f.parkCode(l, ticket, said, base, "not-the-work", true)
	}
}

// waitingToStartAgain is why a ticket whose run ended on something not about the work is not started yet.
func (f *Factory) waitingToStartAgain(s *State, ticket string) string {
	a := s.Attempts[ticket]
	if a == nil || a.Interrupted == nil || a.Interrupted.RetryAt == nil {
		return ""
	}
	due, ok := store.Time(*a.Interrupted.RetryAt)
	if !ok || !due.After(f.now()) {
		return ""
	}
	return fmt.Sprintf("its last run ended because %s; the Factory starts the same step again at %s (start %d of %d)",
		f.pickupWhy(a.Interrupted.Code), due.UTC().Format("15:04 UTC"), a.Interrupted.Tries, pickupTries)
}

// learningDue: an observe pass that is due is separate work, never part of a ticket's execution. No setting authorizes
// the supervisor to run one, so a due pass is left for a person: said once for each count since the last pass.
func (f *Factory) learningDue(l Ledger, pass *Pass) {
	if f.Needs.ObserveDue == nil {
		return
	}
	due := f.Needs.ObserveDue(f.ctx(), f.Project)
	if !due.Due {
		return
	}
	pass.ObserveDue = true
	s := l.Supervisor()
	if s.ObserveReported == nil || *s.ObserveReported != due.FinishedSinceLastPass {
		n := due.FinishedSinceLastPass
		s.ObserveReported = &n
		emit(l, Event{}, "human.required", map[string]any{"reason": fmt.Sprintf("An observe pass is due: %d tickets have finished since the last one (a pass every %d). "+
			"The supervisor does not run it or any factory-tuning ticket it files: a person runs the observe skill "+
			"and decides whether its ticket goes through the line.", n, due.Every)})
	}
}

// buildAt is where the build stands, from the ticket's own records: the next task in build.json, and the last build
// gate that refused during this execution (from lifecycle.jsonl, which names the execution).
func (f *Factory) buildAt(ticket, execution string) *BuildAt {
	var build struct {
		Tasks []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"tasks"`
	}
	if store.Read(store.In(f.Project).Ticket(ticket, "build.json"), &build) != nil {
		return nil
	}
	at := &BuildAt{}
	for _, t := range build.Tasks {
		if t.Status != "done" {
			id := t.ID
			at.Task = &id
			break
		}
	}
	type entry struct {
		Type        string `json:"type"`
		Station     string `json:"station"`
		ExecutionID string `json:"execution_id"`
		Data        *struct {
			Outcome    string  `json:"outcome"`
			Gate       *string `json:"gate"`
			ReasonCode *string `json:"reason_code"`
			Task       *string `json:"task"`
		} `json:"data"`
	}
	events, _, _ := store.Events[entry](store.In(f.Project).Ticket(ticket, "lifecycle.jsonl"))
	for _, e := range events {
		if e.Data == nil || e.ExecutionID != execution {
			continue
		}
		if e.Type == "build.task_completed" {
			at.TasksCompleted++
		}
		if e.Type == "gate.evaluated" && e.Station == "build" && e.Data.Outcome == "refuse" {
			at.Refusal = &BuildRefusal{Gate: e.Data.Gate, ReasonCode: e.Data.ReasonCode, Task: e.Data.Task}
		}
	}
	return at
}

// notProgressing is why this execution shows the ticket cannot progress without a person, from recorded facts only:
// the belt's own result says it is stuck; or the build stands on the same task, refused by the same gate for the same
// reason, as at the end of this ticket's previous execution. nil otherwise; else {code, sentence}.
func (f *Factory) notProgressing(s *State, rec *Execution, facts executor.Outcome, known bool) []string {
	if !known {
		return nil
	}
	if facts.Workflow != nil {
		for _, item := range facts.Workflow.Tickets {
			if item.Ticket == rec.TicketID && item.Outcome == "stuck" {
				where := item.Stage
				if where == "" {
					where = deref(rec.StageAtEnd)
				}
				if where == "" {
					where = "its current stage"
				}
				return []string{"workflow-stuck", "The belt workflow reported it stuck at '" + where + "': the same station ran without moving it on. Retrying would repeat it."}
			}
		}
	}
	here := rec.BuildAtEnd
	if here == nil || here.Refusal == nil {
		return nil
	}
	var previous *Execution
	for _, other := range s.Executions {
		if other == rec || other.TicketID != rec.TicketID || (other.State != Finished && other.State != Unknown) || other.EndedAt > rec.EndedAt {
			continue
		}
		if previous == nil || other.EndedAt > previous.EndedAt {
			previous = other
		}
	}
	if previous == nil || previous.BuildAtEnd == nil {
		return nil
	}
	p := previous.BuildAtEnd
	if deref(p.Task) == deref(here.Task) && p.Refusal.same(here.Refusal) {
		return []string{"same-refusal", fmt.Sprintf("Two executions in a row stopped at build task %s, refused by %s (%s). Retrying would repeat it; the plan or the code needs a person.",
			deref(here.Task), deref(here.Refusal.Gate), deref(here.Refusal.ReasonCode))}
	}
	return nil
}

// park takes a ticket out of automatic execution until a person says to carry on. code picks the message's fixed
// sentence, never reason; "" when the person who parked it is already here.
func (f *Factory) park(l Ledger, ticket, reason string, base Event, code string) {
	f.parkCode(l, ticket, reason, base, code, false)
}

func (f *Factory) parkCode(l Ledger, ticket, reason string, base Event, code string, keepCode bool) {
	s := l.Supervisor()
	if s.Parked[ticket] != nil {
		return
	}
	p := &Parked{Reason: reason, At: stampZ(f.now())}
	if keepCode {
		p.Code = code
	}
	s.Parked[ticket] = p
	emit(l, base, "human.required", map[string]any{"reason": reason})
	if code != "" {
		f.outbox = append(f.outbox, message{"parked", ticket, f.stageOf(ticket), code})
	}
}

type cellFacts struct {
	Stage string `json:"stage"`
	Risk  string `json:"risk"`
}

func (f *Factory) cell(ticket string) cellFacts {
	var c cellFacts
	_ = store.Read(store.In(f.Project).Ticket(ticket, "cell.json"), &c)
	return c
}

func (f *Factory) stageOf(ticket string) string { return f.cell(ticket).Stage }

func (f *Factory) riskOf(ticket string) string {
	if r := f.cell(ticket).Risk; policy.RiskIndex(r) >= 0 {
		return r
	}
	return ""
}

// ---- messages to a channel ----

func (f *Factory) sendMessages() {
	queued := f.outbox
	f.outbox = nil
	if f.notifier == nil {
		return
	}
	for _, m := range queued {
		func() {
			defer func() { _ = recover() }()
			if m.kind == "parked" {
				f.notifier.Parked(m.ticket, m.stage, m.value)
			} else {
				f.notifier.Wait(m.ticket, m.stage, m.value)
			}
		}()
	}
}

// retryMessages: the next occasion for a message that failed is each pass, for a wait still at the same stage.
func (f *Factory) retryMessages(pass *Pass) {
	if f.notifier == nil || pass.State == "disabled" {
		return
	}
	toMerge := map[string]bool{}
	for _, h := range pass.Held {
		if h.Why == MergeWait {
			toMerge[h.TicketID] = true
		}
	}
	defer func() { _ = recover() }()
	f.notifier.Retry(func(ticket, stage string) bool {
		if pass.Parked[ticket] != nil || toMerge[ticket] {
			return f.stageOf(ticket) == stage
		}
		step := f.nextStep(ticket)
		return step.Stop && !quietNeeds[step.Needs] && step.Stage == stage
	})
}

// ---- scheduling ----

func isNumber(p *float64) bool { return p != nil && !math.IsNaN(*p) }

// allowance is the spending limit the next execution may be given (nil: no limit), or why none may start in this 24
// hours. Each limit is optional. The run's limit is the per-run limit, cut down to what the day has left; with a
// daily limit and no per-run one, it is what the day has left. What the day has left is the per-day limit less what
// executions in the last 24 hours cost, where an execution still running (or whose cost was never reported) counts at
// the whole limit it was given: Claude Code stops it there. Below the lowest per-run limit a person can set, nothing
// is started.
func (f *Factory) allowance(s *State, pol policy.Policy) (*float64, string) {
	runs, hasRuns := pol.Limits["max_runs_per_day"]
	day, hasDay := pol.Limits["max_budget_usd_per_day"]
	perRun, hasPerRun := pol.Limits["max_budget_usd_per_run"]
	since := f.now().Add(-24 * time.Hour)
	var recent, counted []*Execution
	for _, id := range sortedKeys(s.Executions) {
		rec := s.Executions[id]
		at, ok := store.Time(deref(rec.StartedAt))
		if rec.StartedAt != nil && ok && at.After(since) {
			recent = append(recent, rec)
			counted = append(counted, rec)
		} else if rec.Live() {
			counted = append(counted, rec)
		}
	}
	if hasRuns && float64(len(recent)) >= runs {
		return nil, fmt.Sprintf("the limit of %g executions in 24 hours is reached", runs)
	}
	if !hasDay {
		if hasPerRun {
			return &perRun, ""
		}
		return nil, ""
	}
	spent, committed := 0.0, 0.0
	for _, rec := range counted {
		if !rec.Live() && isNumber(rec.CostUSD) {
			spent += math.Max(*rec.CostUSD, 0)
			continue
		}
		if isNumber(rec.BudgetUSD) && *rec.BudgetUSD > 0 {
			committed += *rec.BudgetUSD
		} else if hasPerRun {
			committed += perRun
		}
	}
	left := math.Floor((day-spent-committed)*100+1e-6) / 100 // whole cents, rounded down
	if left < policy.MinRunBudgetUSD {
		held := fmt.Sprintf("$%.2f spent", spent)
		if committed > 0 {
			held += fmt.Sprintf(", $%.2f committed to executions still running or of unknown cost", committed)
		}
		return nil, fmt.Sprintf("the limit of $%g in 24 hours is reached (%s; a run is not started with less than $%g)", day, held, policy.MinRunBudgetUSD)
	}
	if hasPerRun && perRun <= left {
		return &perRun, ""
	}
	return &left, ""
}

// dispatch: what intake's plan marks dispatchable, through its guarded dispatch, which checks eligibility again and asks
// authorize itself.
func (f *Factory) dispatch(pol policy.Policy, plan *Plan, pass *Pass) {
	excluded := pol.ExcludedSlices
	for _, key := range plan.Dispatchable {
		if slices.Contains(excluded, key) {
			pass.Held = append(pass.Held, Held{SliceID: key, Why: "it was already waiting when the Factory was enabled, and was left to the engineer"})
			continue
		}
		if l, err := f.Line.Read(f.ctx()); err == nil {
			if _, over := f.allowance(l.Supervisor(), pol); over != "" {
				pass.Held = append(pass.Held, Held{SliceID: key, Why: over})
				continue
			}
		}
		done, err := f.Line.Dispatch(f.ctx(), []string{key}, Supervisor, f.authorize)
		if err != nil {
			pass.Held = append(pass.Held, Held{SliceID: key, Why: err.Error()})
			continue
		}
		pass.Dispatched = append(pass.Dispatched, done.Dispatched...)
		for _, r := range done.Refused {
			pass.Held = append(pass.Held, Held{SliceID: r.SliceID, Why: strings.Join(r.Why, " ")})
		}
	}
}

func (f *Factory) live(s *State) []*Execution {
	var out []*Execution
	for _, id := range sortedKeys(s.Executions) {
		if rec := s.Executions[id]; rec.Live() {
			out = append(out, rec)
		}
	}
	return out
}

// heldBeside is why this ticket may not start beside the executions running now, by the schedule's own rule.
func (f *Factory) heldBeside(ticket string, live []*Execution) string {
	if f.Needs.HeldBeside == nil {
		return ""
	}
	var running []string
	for _, rec := range live {
		if rec.TicketID != ticket {
			running = append(running, rec.TicketID)
		}
	}
	high := min(max(f.Line.MaxParallelHigh(), 1), f.Line.MaxParallel())
	return f.Needs.HeldBeside(f.ctx(), f.Project, ticket, running, f.Line.MaxParallel(), high)
}

// startRunnable starts an execution for each runnable ticket this supervisor owns.
func (f *Factory) startRunnable(l Ledger, pol policy.Policy, plan *Plan, pass *Pass) {
	s := l.Supervisor()
	owners := map[string]string{}
	for _, sl := range l.Slices() {
		owners[sl.SliceID] = sl.Owner
	}
	byTicket := map[string]PlanSlice{}
	for _, row := range plan.Slices {
		if row.TicketID != "" {
			byTicket[row.TicketID] = row
		}
	}
	for _, item := range plan.Runnable {
		ticket, key := item.TicketID, item.SliceID
		live := f.live(s)
		running := false
		for _, rec := range live {
			running = running || rec.TicketID == ticket
		}
		if running {
			continue
		}
		var reason string
		var budget *float64
		switch {
		case owners[key] != Supervisor:
			reason = "an engineer is moving this ticket by hand"
		case slices.Contains(pol.ExcludedSlices, key):
			reason = "it was left to the engineer when the Factory was enabled"
		case s.Parked[ticket] != nil:
			reason = "waiting for a person: " + s.Parked[ticket].Reason
		case byTicket[ticket].NeedsPerson:
			reason = "the plan says a person is needed"
		case f.waitingToStartAgain(s, ticket) != "":
			reason = f.waitingToStartAgain(s, ticket)
		case len(live) >= f.places():
			reason = fmt.Sprintf("all %d place(s) are in use", f.places())
		case f.riskOf(ticket) != "" && policy.RiskIndex(f.riskOf(ticket)) > policy.RiskIndex(pol.MaxRisk):
			risk := f.riskOf(ticket)
			reason = "its risk tier is " + risk + ", above the " + pol.MaxRisk + " this machine allows unattended"
			f.park(l, ticket, "Its risk tier ("+risk+") is above what this machine runs unattended ("+pol.MaxRisk+").", Event{TicketID: ticket, SliceID: key}, "risk")
			_ = l.Save()
		default:
			if beside := f.heldBeside(ticket, live); beside != "" {
				reason = beside // the schedule's High-risk or file-overlap rule; tried again on a later pass
			} else {
				budget, reason = f.allowance(s, pol)
			}
		}
		until := ""
		if !pol.AllowMerge {
			until = "merge"
		}
		if reason == "" && until != "" && item.Next == until {
			// Approved, and this machine does not merge unattended: say so once, claim nothing.
			reason = MergeWait
			if s.Told[ticket] != until {
				s.Told[ticket] = until
				emit(l, Event{TicketID: ticket, SliceID: key, Refs: refs(ticket, "")}, "human.required",
					map[string]any{"reason": "It is approved. This machine does not merge unattended, so a person merges it."})
				_ = l.Save()
				f.outbox = append(f.outbox, message{"parked", ticket, f.stageOf(ticket), "merge"})
			}
		}
		if reason != "" {
			pass.Held = append(pass.Held, Held{TicketID: ticket, SliceID: key, Why: reason})
			continue
		}
		started := f.start(l, pol, ticket, key, budget, "")
		if started.Started {
			pass.Started = append(pass.Started, started)
		} else {
			pass.Held = append(pass.Held, Held{TicketID: started.TicketID, SliceID: started.SliceID, Why: started.Why})
		}
	}
}

func newExecutionID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "x" + hex.EncodeToString(b[:])
}

func newSessionID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// start claims, checks everything once more, then starts. The claim is on disk before any process exists. budget is
// the run's spending limit (nil for none). firstStop stops the belt earlier than usual (a monitoring ticket's first
// execution stops before build).
func (f *Factory) start(l Ledger, pol policy.Policy, ticket, sliceID string, budget *float64, firstStop string) Start {
	s := l.Supervisor()
	step := f.nextStep(ticket)
	id := newExecutionID()
	until := firstStop
	if until == "" && !pol.AllowMerge {
		until = "merge"
	}
	attempt := 1
	if a := s.Attempts[ticket]; a != nil {
		attempt = a.Count + 1
	}
	rec := &Execution{ExecutionID: id, TicketID: ticket, SliceID: ptr(sliceID), State: Claimed, ClaimedAt: stampZ(f.now()), RunnerID: pol.RunnerID,
		Instance: f.Lease.Instance, SessionID: newSessionID(), StageAtStart: ptr(step.Stage), ActionAtStart: ptr(step.Action), Until: ptr(until),
		Attempt: attempt, BudgetUSD: budget, ModelAtStart: ptr(step.Model)}
	if step.ModelAsked != "" {
		rec.ModelChange = &ModelChange{Tier: ptr(step.ModelTier), Asked: step.ModelAsked, Used: step.Model, Why: step.ModelWhy}
	}
	s.Executions[id] = rec
	base := Event{TicketID: ticket, SliceID: sliceID, ExecutionID: id}
	emit(l, base, "work.claimed", map[string]any{"stage": orNil(step.Stage), "next": orNil(step.Action), "attempt": attempt})
	_ = l.Save()
	held := func(why string) Start {
		rec.State, rec.EndedAt, rec.How = Released, stampZ(f.now()), "not-started"
		_ = l.Save()
		return Start{TicketID: ticket, SliceID: sliceID, Why: why}
	}
	allowed, why := f.authorize()
	if allowed && (step.Action == "" || step.Action == "stop" || until != "" && step.Action == until) {
		reason := step.Reason
		if reason == "" {
			reason = step.Action
		}
		allowed, why = false, "the line has stopped for this ticket ("+reason+")"
	}
	if !allowed {
		return held(why)
	}
	boundary, err := executor.Plugin(f.Project, f.now()) // MACH is the run's only plugin; restricted mode ignores .claude
	if err != nil {
		return held("MACH could not be prepared as the run's plugin: " + err.Error())
	}
	var maxParallel *float64
	if v, ok := pol.Limits["max_parallel"]; ok {
		maxParallel = &v
	}
	var source provenance.SourceIn
	source.Commit, _ = l.Source()
	for _, sl := range l.Slices() {
		if sl.SliceID == sliceID && sliceID != "" {
			source.Revision, source.Digest, source.SpecSHA256 = sl.Revision, sl.Digest, sl.SpecSHA256
		}
	}
	allowMerge := pol.AllowMerge
	captured := provenance.Capture(f.ctx(), f.Project, boundary.PluginDir, boundary.Kind,
		provenance.PolicyIn{Autonomy: pol.Autonomy, MaxRisk: pol.MaxRisk, AllowMerge: &allowMerge, MaxParallel: maxParallel, AllowedTools: pol.AllowedTools},
		ticket, source)
	rec.Provenance, _ = json.Marshal(captured.Provenance)
	rec.ProvenanceWhy = captured.ProvenanceReason
	argv, err := executor.Command(pol.Claude, boundary.Workflow, []string{ticket}, until, executor.PlaceFor(f.Project, id), pol.AllowedTools, budget, rec.SessionID, boundary)
	if err != nil {
		return held(err.Error())
	}
	// A supervisor tied to a session gives its runs the same tie: each ends when the session is gone.
	var watch *executor.Watch
	if f.Lease.Lifetime == "session" && f.Lease.SessionPid > 0 {
		pid := f.Lease.SessionPid
		watch = &executor.Watch{SessionPid: &pid}
	}
	tied := watch != nil
	rec.TiedToSession = &tied
	minutes := 120.0
	if v, ok := pol.Limits["max_execution_minutes"]; ok {
		minutes = v
	}
	if _, err := executor.Prepare(f.Project, id, argv, minutes, watch, f.now()); err != nil {
		return held("the execution could not be prepared: " + err.Error())
	}
	program, err := f.Sys.Program()
	if err != nil {
		return held("MACH could not find its own program to start the execution: " + err.Error())
	}
	pid, err := f.Sys.Launch(f.Project, id, program, f.environ())
	if err != nil {
		return held("the execution could not be started: " + err.Error())
	}
	rec.WrapperPid = &pid
	rec.State, rec.StartedAt = Begun, ptr(stampZ(f.now()))
	data := map[string]any{"session_id": rec.SessionID, "until": orNil(until), "workflow": boundary.Workflow,
		"limits": map[string]any{"minutes": minutes, "budget_usd": budget}, "provenance": captured.Provenance}
	if captured.ProvenanceReason != "" {
		data["provenance_reason"] = captured.ProvenanceReason
	}
	if rec.ModelChange != nil {
		data["model_change"] = rec.ModelChange
		mc := rec.ModelChange
		_ = models.Update(f.Project, func(s *models.State) error { // the record of a change made; never stops the start
			s.RecordChange(deref(mc.Tier), mc.Asked, mc.Used, mc.Why, "execution "+id+", ticket "+ticket, f.now())
			return nil
		})
	}
	base.Refs = refs(ticket, id)
	emit(l, base, "execution.started", data)
	_ = l.Save()
	return Start{Started: true, TicketID: ticket, SliceID: sliceID, ExecutionID: id, SessionID: rec.SessionID}
}

// ---- stopping ----

// Stopped is one execution a stop signalled.
type Stopped struct {
	ExecutionID string `json:"execution_id"`
	TicketID    string `json:"ticket_id"`
	Signalled   bool   `json:"signalled"`
}

// StopExecutions: a person stopped the Factory. Each running execution is stopped, marked "stopped-by-person": not
// parked, no attempt counted; the next pass records it and carries the ticket on (a run cut short at merge or cleanup
// goes to a person). With only, just that execution stops, and its ticket waits for a person while the Factory goes
// on. With only and takenOver, a person took that execution's ticket over: it stops marked "taken-over-by-person", and
// its slice moves to the engineer so the supervisor does not start it again.
func (f *Factory) StopExecutions(only string, takenOver bool) ([]Stopped, error) {
	line, err := f.requireLine()
	if err != nil {
		return nil, err
	}
	stopped := []Stopped{}
	err = line.Locked(f.ctx(), "supervisor", func(l Ledger) error {
		s := l.Supervisor()
		for _, id := range sortedKeys(s.Executions) {
			rec := s.Executions[id]
			if !rec.Live() || only != "" && id != only {
				continue
			}
			rec.StopRequestedAt = stampZ(f.now())
			var signalled bool
			switch {
			case only != "" && takenOver:
				signalled = executor.MarkedStop(f.ctx(), f.Sys.Exec, f.Project, rec.WrapperPid, id, executor.TakenOverMark)
				rec.TakenOverAt = stampZ(f.now())
				handBack(l, []string{rec.TicketID})
			case only != "":
				// One run stopped while the Factory goes on: held for a person, or the supervisor would start it again at once.
				signalled = executor.Stop(f.ctx(), f.Sys.Exec, f.Project, rec.WrapperPid, id)
				f.park(l, rec.TicketID, "Its execution was stopped by a person. What it had done by then is not known; check the ticket before resuming.",
					Event{TicketID: rec.TicketID, SliceID: deref(rec.SliceID), ExecutionID: id}, "")
			default:
				signalled = executor.MarkedStop(f.ctx(), f.Sys.Exec, f.Project, rec.WrapperPid, id, executor.StopMark)
			}
			stopped = append(stopped, Stopped{ExecutionID: id, TicketID: rec.TicketID, Signalled: signalled})
		}
		return nil
	})
	return stopped, err
}

// LiveExecution is the execution running on a ticket here now: the ledger records it as claimed or started and its
// wrapper is alive. "" when none is. For decide, status and the schedule.
func (f *Factory) LiveExecution(ticket string) string {
	if f.Line == nil {
		return ""
	}
	l, err := f.Line.Read(f.ctx())
	if err != nil {
		return ""
	}
	for _, rec := range f.live(l.Supervisor()) {
		if rec.TicketID == ticket && f.wrapperAlive(rec.WrapperPid, rec.ExecutionID) {
			return rec.ExecutionID
		}
	}
	return ""
}

// ---- running continuously ----

func (f *Factory) wakeMark() string {
	path := f.local("wake")
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	data, _ := os.ReadFile(path)
	return info.ModTime().String() + "\n" + string(data)
}

// stopAsked reports whether a person stopped the Factory after this supervisor started.
func (f *Factory) stopAsked(since time.Time) bool {
	info, err := os.Stat(f.local("stop"))
	return err == nil && info.ModTime().After(since)
}

// sessionOver: for a supervisor tied to a session, whether that Claude Code process has ended. A request to become a
// background one (factory start, lifetime.json) is taken here, and the tie dropped.
func (f *Factory) sessionOver() bool {
	if f.Lease.Lifetime != "session" {
		return false
	}
	var request struct {
		Lifetime string `json:"lifetime"`
		By       string `json:"by"`
	}
	if store.Read(f.local("lifetime.json"), &request) == nil && request.Lifetime == "background" {
		f.Lease.Lifetime, f.Lease.SessionPid = "background", 0
		if request.By != "" {
			f.Lease.StartedBy = request.By
		}
		_ = f.Lease.Heartbeat(LeaseSeconds) // the lease says so at once; runs it started stop watching the session too
		return false
	}
	return !f.Sys.Exec.Alive(f.Lease.SessionPid)
}

// pauseForSessionEnd: the session ended. Every running execution is stopped, marked so its end is recorded as
// "session-ended"; the next supervisor records each, and a pull carries it on where it stopped.
func (f *Factory) pauseForSessionEnd() []Stopped {
	ended := []Stopped{}
	l, err := f.Line.Read(f.ctx())
	if err != nil {
		return ended
	}
	for _, rec := range f.live(l.Supervisor()) {
		ended = append(ended, Stopped{ExecutionID: rec.ExecutionID, TicketID: rec.TicketID,
			Signalled: executor.MarkedStop(f.ctx(), f.Sys.Exec, f.Project, rec.WrapperPid, rec.ExecutionID, executor.SessionMark)})
	}
	return ended
}

// Served is how a supervisor's run ended.
type Served struct {
	Served              int       `json:"served"`
	Stopped             string    `json:"stopped"`
	Lifetime            string    `json:"lifetime,omitzero"`
	PausedForSessionEnd []Stopped `json:"paused_for_session_end,omitzero"`
}

// Words says it.
func (s *Served) Words() string {
	return fmt.Sprintf("The supervisor made %d pass(es) and stopped: %s.", s.Served, s.Stopped)
}

// Serve makes passes until the Factory is disabled here, a person stops it, the process is told to stop (the context
// ends), or another supervisor takes over; a "session" supervisor also ends when the Claude Code process sessionPid
// ends, after pausing its work. interval 0 is the policy's poll_seconds; maxTicks 0 is no limit.
func (f *Factory) Serve(interval time.Duration, maxTicks int, lifetime string, sessionPid int, startedBy string) (*Served, error) {
	pol := f.Policy()
	if !pol.Running() {
		return &Served{Stopped: "the Factory is not enabled on this machine"}, nil
	}
	if _, err := f.requireLine(); err != nil {
		return nil, err
	}
	if lifetime == "session" && (sessionPid <= 0 || !f.Sys.Exec.Alive(sessionPid)) {
		return &Served{Stopped: "the Claude Code session this supervisor belongs to is not running"}, nil
	}
	f.Lease.RunnerID, f.Lease.Lifetime, f.Lease.StartedBy = pol.RunnerID, lifetime, startedBy
	if lifetime == "session" {
		f.Lease.SessionPid = sessionPid
	}
	_ = os.Remove(f.local("lifetime.json")) // an older request to become a background one belongs to an earlier supervisor
	wait := interval
	if wait <= 0 {
		wait = 300 * time.Second
		if v, ok := pol.Limits["poll_seconds"]; ok {
			wait = time.Duration(v * float64(time.Second))
		}
	}
	leaseFor := max(LeaseSeconds, int(wait.Seconds())*3)
	takenOver, err := f.Lease.Acquire(leaseFor)
	if err != nil {
		return nil, err
	}
	began := time.Now()
	defer f.Lease.Release()
	if takenOver != nil {
		_ = f.Line.Locked(f.ctx(), "supervisor", func(l Ledger) error {
			f.attach(pol)
			emit(l, Event{}, "recovery.started", map[string]any{"kind": "took-over-from-dead-supervisor", "previous_pid": takenOver.Pid,
				"previous_heartbeat": takenOver.HeartbeatAt})
			return nil
		})
	}
	ticks, why := 0, "asked to stop"
	var paused []Stopped
	ctx := f.ctx()
loop:
	for ctx.Err() == nil {
		if f.sessionOver() {
			why, paused = "the Claude Code session it belonged to ended: its work is paused, and the next /mach pull carries it on", f.pauseForSessionEnd()
			break
		}
		if f.stopAsked(began) {
			why = "a person stopped the Factory"
			break
		}
		pass, err := f.Tick()
		if err != nil {
			if errors.Is(err, errLostLease) {
				why = errLostLease.Message
				break
			}
			if r, ok := refusal.As(err); ok {
				why = r.Message
				break
			}
			return nil, err
		}
		ticks++
		switch {
		case pass.State == "disabled":
			why = "the Factory was disabled"
			break loop
		case pass.State == "cannot-start":
			why = "no execution can start here (" + pass.Why + "); its tickets went back to the engineer, and /mach pull runs them in the conversation"
			break loop
		case maxTicks > 0 && ticks >= maxTicks:
			why = "the requested number of passes was made"
			break loop
		}
		woken := f.wakeMark()
		deadline, beat := time.Now().Add(wait), time.Now()
		for time.Now().Before(deadline) && ctx.Err() == nil {
			timer := time.NewTimer(min(time.Second, max(50*time.Millisecond, time.Until(deadline))))
			select {
			case <-ctx.Done():
			case <-timer.C:
			}
			timer.Stop()
			if f.wakeMark() != woken || f.sessionOver() || f.stopAsked(began) {
				break // a Git hook, a pull or a person said to look now; or the session ended; or a person stopped it
			}
			if time.Since(beat) >= 30*time.Second {
				if err := f.Lease.Heartbeat(leaseFor); err != nil {
					why = errLostLease.Message
					break loop
				}
				beat = time.Now()
			}
		}
	}
	return &Served{Served: ticks, Stopped: why, Lifetime: f.Lease.Lifetime, PausedForSessionEnd: paused}, nil
}

// Once is a single pass by a process that owns the project only while it runs.
func (f *Factory) Once() (*Pass, error) {
	pol := f.Policy()
	if !pol.Running() {
		return f.Tick()
	}
	f.Lease.RunnerID = pol.RunnerID
	if _, err := f.Lease.Acquire(LeaseSeconds); err != nil {
		return nil, err
	}
	defer f.Lease.Release()
	return f.Tick()
}

// Wake leaves a note that something changed. Called by Git hooks; starts nothing and never fails loudly.
func (f *Factory) Wake(event string) bool {
	if !f.readPolicy().Running() {
		return false
	}
	return f.wakeNote(cutTo(event, 40)) == nil
}

func cutTo(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// wakeNote tells a live supervisor to look again now; unique each time, so two wakes in one second are both seen.
func (f *Factory) wakeNote(why string) error {
	var n [4]byte
	_, _ = rand.Read(n[:])
	return policy.WritePrivate(f.local("wake"), map[string]string{"event": cutTo(why, 40), "at": stampZ(f.now()), "n": hex.EncodeToString(n[:])})
}
