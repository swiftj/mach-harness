package joined

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"slices"

	"mach/internal/cli"
	"mach/internal/factory/intake"
	"mach/internal/factory/supervise"
	"mach/internal/factory/supervise/policy"
	"mach/internal/store"
)

// The supervisor's view of the intake line (supervise.Line and supervise.Ledger) over intake's own Line and Ledger. The
// supervisor's state is the ledger's "supervisor" section and its "monitoring" map, read and written with the rest of
// the ledger, under intake's lock and through intake's event log, so there is one record and one order of events. The
// types differ only in form; nothing here decides anything.

// superviseLine is the intake line as the supervisor uses it.
type superviseLine struct{ l *intake.Line }

func (a superviseLine) Locked(_ context.Context, purpose string, change func(supervise.Ledger) error) error {
	return a.l.Locked(purpose, func() error {
		w := &superviseLedger{l: a.l, led: a.l.Read()}
		if err := change(w); err != nil {
			return err
		}
		return w.Save()
	})
}

func (a superviseLine) Read(context.Context) (supervise.Ledger, error) {
	return &superviseLedger{l: a.l, led: a.l.Read()}, nil
}

func (a superviseLine) Plan(_ context.Context, l supervise.Ledger, record bool) (*supervise.Plan, error) {
	var led *intake.Ledger
	if w, ok := l.(*superviseLedger); ok && w != nil {
		w.flush()
		led = w.led
	}
	p, err := a.l.PlanFor(led, record, nil)
	if err != nil {
		return nil, err
	}
	out := &supervise.Plan{Counts: p.Counts, Dispatchable: lineStrings(p.Dispatchable), WaitingForAPlace: lineStrings(p.WaitingForAPlace),
		Runnable: []supervise.Runnable{}, NeedsPerson: lineStrings(p.NeedsPerson), IntakeIsCurrent: p.IntakeIsCurrent,
		Limits: supervise.PlanLimits{MaxParallel: p.Limits["max_parallel"], MaxParallelHigh: p.Limits["max_parallel_high"], Active: p.Limits["active"],
			Free: p.Limits["free"]}}
	for _, r := range p.Runnable {
		out.Runnable = append(out.Runnable, supervise.Runnable{SliceID: r.SliceID, TicketID: lineDeref(r.TicketID), Next: r.Next})
	}
	for _, r := range p.Slices {
		rev := int64(r.Revision)
		out.Slices = append(out.Slices, supervise.PlanSlice{SliceID: r.SliceID, TicketID: lineDeref(r.TicketID), Stage: lineDeref(r.Stage),
			EpicID: lineDeref(r.Epic.EpicID), Issue: lineInt64(r.Issue), Revision: &rev, NeedsPerson: r.NeedsPerson})
	}
	return out, nil
}

// reconciledKeys are the parts of intake's summary a supervisor's pass reports (0.38.1 supervisor.py tick).
var reconciledKeys = []string{"created", "updated", "applied", "needs_person", "not_accepted", "refused"}

func (a superviseLine) Reconcile(context.Context) (jsontext.Value, error) {
	rec, err := a.l.Reconcile(nil)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(rec.Intake)
	if err != nil {
		return nil, err
	}
	all := map[string]jsontext.Value{}
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, err
	}
	part := map[string]jsontext.Value{}
	for _, k := range reconciledKeys {
		if v, ok := all[k]; ok {
			part[k] = v
		} else {
			part[k] = jsontext.Value("null")
		}
	}
	return json.Marshal(part, json.Deterministic(true))
}

func (a superviseLine) Dispatch(_ context.Context, sliceIDs []string, by string, authorize func() (bool, string)) (*supervise.Dispatched, error) {
	res, err := a.l.Dispatch(intake.DispatchRequest{Slices: sliceIDs, By: by, Authorize: func(*intake.Plan) (bool, string) { return authorize() }})
	if err != nil {
		return nil, err
	}
	out := &supervise.Dispatched{}
	for _, d := range res.Dispatched {
		out.Dispatched = append(out.Dispatched, supervise.DispatchedSlice{SliceID: d.SliceID, TicketID: d.TicketID})
	}
	for _, r := range res.Refused {
		out.Refused = append(out.Refused, supervise.RefusedSlice{SliceID: r.SliceID, Why: r.Why})
	}
	return out, nil
}

func (a superviseLine) Integration(context.Context) policy.Integration {
	in := a.l.Integration()
	return policy.Integration{Branch: in.Branch, Problems: lineStrings(in.Problems)}
}

func (a superviseLine) Settled(_ context.Context, tickets []string) map[string]string {
	return a.l.Settled(tickets)
}
func (a superviseLine) MaxParallel() int     { return a.l.MaxParallel() }
func (a superviseLine) SetMaxParallel(n int) { a.l.SetMaxParallel(n) }
func (a superviseLine) MaxParallelHigh() int { return a.l.MaxParallelHigh() }

// Attribute: the events queued from now on carry this runner and source, as 0.38.1's supervisor set line.runner_id and
// line.event_source.
func (a superviseLine) Attribute(runnerID, source string) {
	a.l.RunnerID = nil
	if runnerID != "" {
		a.l.RunnerID = &runnerID
	}
	a.l.Source = source
}

// superviseLedger is intake's ledger as the supervisor reads and changes it. Its own sections are read once and written
// back into the ledger before every save.
type superviseLedger struct {
	l          *intake.Line
	led        *intake.Ledger
	state      *supervise.State
	monitoring map[string]*supervise.MonitorEntry
}

func (w *superviseLedger) Supervisor() *supervise.State {
	if w.state == nil {
		w.state = &supervise.State{}
		_ = store.Unmarshal(w.led.Supervisor, w.state)
		w.state.Fill()
	}
	return w.state
}

func (w *superviseLedger) Slices() []supervise.LineSlice {
	var out []supervise.LineSlice
	for _, key := range lineKeys(w.led.Slices) {
		e := w.led.Slices[key]
		rev := int64(e.Revision)
		out = append(out, supervise.LineSlice{SliceID: key, TicketID: lineDeref(e.TicketID), Owner: lineDeref(e.Owner), Dispatched: e.DispatchedAt != nil,
			Integrated: e.Integrated != nil, Revision: &rev, Digest: e.Digest, SpecSHA256: e.SpecSHA256})
	}
	return out
}

func (w *superviseLedger) SetOwner(sliceID, owner string) {
	if e := w.led.Slices[sliceID]; e != nil {
		e.Owner = &owner
	}
}

func (w *superviseLedger) Source() (string, string) {
	if w.led.Source == nil {
		return "", ""
	}
	return lineDeref(w.led.Source.Commit), lineDeref(w.led.Source.Branch)
}

// Emit queues the event through intake's own emit (its sequence, time, source commit, runner and source), with the
// execution and the references the supervisor names.
func (w *superviseLedger) Emit(e supervise.Event) {
	about := &intake.About{EpicID: lineStr(e.EpicID), SliceID: lineStr(e.SliceID), TicketID: lineStr(e.TicketID), Issue: lineInt(e.Issue), Revision: lineInt(e.Revision)}
	w.l.EmitAs(w.led, e.Type, about, lineSource(w.l), w.l.RunnerID, lineStr(e.ExecutionID), e.Data)
	if len(e.Refs) > 0 {
		if refs, err := json.Marshal(e.Refs, json.Deterministic(true)); err == nil {
			w.led.PendingEvents[len(w.led.PendingEvents)-1].Refs = refs
		}
	}
}

func (w *superviseLedger) Save() error {
	w.flush()
	return w.l.Save(w.led)
}

func (w *superviseLedger) Monitoring() map[string]*supervise.MonitorEntry {
	if w.monitoring == nil {
		w.monitoring = map[string]*supervise.MonitorEntry{}
		if raw, ok := w.led.Rest["monitoring"]; ok {
			_ = store.Unmarshal(raw, &w.monitoring)
			if w.monitoring == nil {
				w.monitoring = map[string]*supervise.MonitorEntry{}
			}
		}
	}
	return w.monitoring
}

// flush writes the supervisor's sections, as changed, back into the ledger.
func (w *superviseLedger) flush() {
	if w.state != nil {
		if data, err := store.Marshal(w.state); err == nil {
			v := jsontext.Value(data)
			if v.Compact() == nil {
				w.led.Supervisor = v
			}
		}
	}
	if w.monitoring != nil {
		if data, err := store.Marshal(w.monitoring); err == nil {
			v := jsontext.Value(data)
			if v.Compact() == nil {
				if w.led.Rest == nil {
					w.led.Rest = store.Rest{}
				}
				w.led.Rest["monitoring"] = v
			}
		}
	}
}

// lineSource is who the line's events are by: the part of MACH that set it, else intake.
func lineSource(l *intake.Line) string {
	if l.Source != "" {
		return l.Source
	}
	return "intake"
}

// handOver is the supervisor's hand-over (supervise.HandOver) as pull asks it (intake.HandOver). The supervisor here
// works on pull's own line, so what it writes while pull holds the intake lock goes through that hold.
type handOver struct {
	h    *supervise.HandOver
	f    *supervise.Factory
	line supervise.Line
}

func (a *handOver) Ready() string                         { return a.h.Ready() }
func (a *handOver) Take() error                           { return a.h.Take() }
func (a *handOver) Owner() string                         { return supervise.Supervisor }
func (a *handOver) Authorize(*intake.Plan) (bool, string) { return a.h.Authorize() }
func (a *handOver) CameBack() []string                    { return a.h.CameBack() }
func (a *handOver) Executing() []string                   { return a.h.Executing() }
func (a *handOver) FirstTime() bool                       { return a.h.FirstTime }
func (a *handOver) Lifted() string                        { return a.h.Lifted }

// Reown gives these slices' tickets to the supervisor. pull holds the intake lock on the same line: this is written
// through that hold.
func (a *handOver) Reown(sliceIDs []string) error {
	if len(sliceIDs) == 0 {
		return nil
	}
	return a.line.Locked(a.f.Call, "pull", func(l supervise.Ledger) error {
		a.h.Reown(l, sliceIDs)
		return nil
	})
}

// CarryOn is what starting or waking the supervisor did, as the fields of pull's factory part.
func (a *handOver) CarryOn() map[string]any { return lineFields(a.h.CarryOn()) }

// Running is what is said of a supervisor running here that was handed nothing this time; nil for none.
func (a *handOver) Running() map[string]any {
	if r := a.h.Running(); r != nil {
		return lineFields(r)
	}
	return nil
}

// CannotStart is why no Factory execution can start on this machine, when that is why the batch runs here.
func (a *handOver) CannotStart() string {
	if a.h.CannotStart != nil {
		return a.h.CannotStart.Why
	}
	return ""
}

// lineFields is an answer's JSON fields, as pull's factory part holds them.
func lineFields(v any) map[string]any {
	data, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	out := map[string]any{}
	if json.Unmarshal(data, &out) != nil {
		return nil
	}
	return out
}

// handOver is pull's hand-over: the supervisor of the call's project, working on pull's own line l. nil (no hand-over)
// when the supervisor cannot be opened: the batch then runs here, in the conversation, and pull says so.
func (f *Factory) handOver(c *cli.Call, l *intake.Line, here bool) intake.HandOver {
	line := superviseLine{l}
	needs := f.Supervise
	needs.Line = func(*cli.Call) (supervise.Line, error) { return line, nil }
	sup, err := supervise.Open(c, needs, f.System)
	if err != nil {
		return nil
	}
	return &handOver{h: sup.NewHandOver(here), f: sup, line: line}
}

func lineKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func lineDeref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

func lineStr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func lineInt(p *int64) *int {
	if p == nil {
		return nil
	}
	v := int(*p)
	return &v
}

func lineInt64(p *int) *int64 {
	if p == nil {
		return nil
	}
	v := int64(*p)
	return &v
}

func lineStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
