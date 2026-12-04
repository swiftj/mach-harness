package supervise

import (
	"sort"

	"mach/internal/factory/supervise/executor"
	"mach/internal/factory/supervise/policy"
)

// pullRequest is what a pull writes the first time it hands work over here: supervised, merging as the project's
// settings allow, no limit of this machine's own.
func pullRequest() policy.Request {
	merge := true
	return policy.Request{Autonomy: "supervised", Limits: map[string]*float64{}, AllowMerge: &merge}
}

// HandOver is pull's hand-over of a batch to a background Factory. pull asks Ready first: only when it says "" may the
// batch go to the supervisor; otherwise pull runs the batch in the conversation and says the reason. pull never says
// work has started in the background unless Executing names it.
//
//	Ready      "" when the batch may be handed over, or the one reason it is not, in the failing check's own sentence
//	Take       write the authorization here the first time (enabled_by "pull"); sets FirstTime
//	Authorize  the supervisor's authorization for intake's guarded dispatch, read from disk at that moment
//	Reown      give in-line slices the supervisor's ownership (the caller holds the intake lock)
//	CarryOn    start or wake the supervisor, once the intake lock is released
//	CameBack   tickets a supervisor gave back because no execution could start here, said once
//	Executing  the tickets an execution is really running on now
type HandOver struct {
	f           *Factory
	here        bool
	checked     bool
	reason      string
	liftObserve bool

	FirstTime   bool
	Lifted      string                // the sentence said when a pull set this machine from observe to supervised
	CannotStart *executor.CannotStart // why no Factory execution can start here, when that is the reason
}

// NewHandOver is the hand-over for one pull. here: the person asked for the batch to run in the conversation.
func (f *Factory) NewHandOver(here bool) *HandOver { return &HandOver{f: f, here: here} }

// Ready is "" when the batch may be handed to the supervisor, or the one reason it may not.
func (h *HandOver) Ready() string {
	if !h.checked {
		h.reason, h.checked = h.check(), true
	}
	return h.reason
}

func (h *HandOver) check() string {
	f := h.f
	if h.here {
		return "You asked for this batch to run here (--here)."
	}
	raw := f.readPolicy()
	pol := f.effective(raw)
	if s := policy.Section(f.Project); s.Supervisor != nil && !*s.Supervisor {
		return "This project does not allow a supervisor: factory.supervisor is false in .factory/config.json. MACH runs the batch here instead."
	}
	switch raw.Source {
	case policy.LocalFile:
		reason := WhyNot(raw, pol)
		if reason != "" && f.heldOnlyByMachineObserve(raw) {
			h.liftObserve, reason = true, "" // a person's pull: the work runs, and Take says so
		}
		if reason != "" {
			return reason
		}
	case policy.InvalidFile:
		return WhyNot(raw, pol) // an outdated consent is said here too: a person enables the Factory again
	default:
		// Nothing written yet: judge the authorization Take would write, through this project's own restrictions, before
		// anything is written or any ticket changes hands.
		r, err := policy.Build(f.Sys.Policy, f.Project, pullRequest(), "pull", "claude", "main", "", f.now())
		if err != nil {
			return err.Error()
		}
		would := policy.Policy{Record: r, Source: policy.LocalFile, Problems: []string{}}
		if reason := WhyNot(would, f.effective(would)); reason != "" {
			return reason
		}
	}
	// Can a Factory execution start here at all? The organization's managed settings (the doctor's own reading) and
	// what the last execution or check with Claude Code recorded; never the slow check itself, which asks the model.
	if found := executor.CannotStartHere(f.Project, f.managedRefusal(), f.now()); found != nil {
		h.CannotStart = found
		return found.Why
	}
	if bad := failed(f.checks(pullRequest(), false)); len(bad) > 0 {
		return bad[0].Detail
	}
	if f.Lease.Running() == nil && f.procs().SessionPid(f.ctx()) == 0 {
		return NoSessionPull // a supervisor started here is tied to this session, and none can be found
	}
	return ""
}

// CameBack is the tickets a supervisor gave back because no execution could start here, said once: the first pull
// after it marks them told. They run in the conversation like the rest of the batch.
func (h *HandOver) CameBack() []string {
	found := executor.ReadCannotStart(h.f.Project)
	if found == nil || found.Told != nil && *found.Told || len(found.GivenBack) == 0 {
		return []string{}
	}
	told := true
	executor.RecordCannotStart(h.f.Project, found.Code, found.Why, found.SeenIn, h.f.now(), func(c *executor.CannotStart) { c.Told = &told })
	return append([]string{}, found.GivenBack...)
}

// Executing is the tickets a Factory execution is running on here right now: the supervisor's lease is live and the
// execution's wrapper is alive. Only then may pull say work has started or carries on in the background.
func (h *HandOver) Executing() []string {
	return h.f.Executing()
}

// Executing is the tickets a Factory execution is running on here right now; for pull, decide and status.
func (f *Factory) Executing() []string {
	out := []string{}
	if f.Line == nil || f.Lease.Running() == nil {
		return out
	}
	l, err := f.Line.Read(f.ctx())
	if err != nil {
		return out // nothing known to run is nothing said to run
	}
	seen := map[string]bool{}
	for _, rec := range f.live(l.Supervisor()) {
		if !seen[rec.TicketID] && f.wrapperAlive(rec.WrapperPid, rec.ExecutionID) {
			seen[rec.TicketID] = true
			out = append(out, rec.TicketID)
		}
	}
	sort.Strings(out)
	return out
}

// Take writes the authorization the first time a pull hands work over here. Never over a person's disable.
func (h *HandOver) Take() error {
	raw := h.f.readPolicy()
	if raw.Source == policy.LocalFile {
		if h.liftObserve {
			h.Lifted = h.f.liftMachineObserve("pull")
		}
		return nil
	}
	if _, err := h.f.writeAuthorization(pullRequest(), "pull", "pull", raw.RunnerID); err != nil {
		return err
	}
	h.FirstTime = true
	return nil
}

// Authorize is asked by intake immediately before it dispatches. The answer comes from the disk, as the supervisor's
// own does.
func (h *HandOver) Authorize() (bool, string) {
	pol := h.f.Policy()
	ok, why := pol.MayExecute()
	if !ok {
		return false, why
	}
	if a := h.f.audit(); a.State != "ok" && a.State != "off" {
		return false, "the readiness audit is " + a.State
	}
	return true, "a person's pull on this machine, for the supervisor (" + why + ")"
}

// Reown gives these slices' tickets in the line to the supervisor. The caller holds the intake lock and saves l.
func (h *HandOver) Reown(l Ledger, sliceIDs []string) []string {
	given := []string{}
	for _, s := range l.Slices() {
		for _, key := range sliceIDs {
			if s.SliceID == key && s.Dispatched && s.Owner != Supervisor {
				l.SetOwner(key, Supervisor)
				given = append(given, key)
			}
		}
	}
	return given
}

// RunningNote is the supervisor running here now, with the line that says so.
type RunningNote struct {
	AlreadyRunning *Running `json:"already_running"`
	RunningWords   string   `json:"running_words"`
}

// Running is the supervisor running here now (took false: nothing was handed to it); nil when none is.
func (h *HandOver) Running() *RunningNote {
	if already := h.f.Lease.Running(); already != nil {
		return &RunningNote{AlreadyRunning: already, RunningWords: RunningWords(already, false)}
	}
	return nil
}

// CarryOn wakes the live supervisor, or starts one tied to this session, and says which.
func (h *HandOver) CarryOn() *CarryOn {
	out := h.f.CarryOn(nil, true, "pull")
	if out.AlreadyRunning != nil {
		out.InWords = RunningWords(out.AlreadyRunning, true)
	}
	return out
}
