package metrics

// ---- the catalog ----

// Def is one catalog entry. The JSON fields before M6.5 keep their names and meaning; the rest
// are added (M6_5_DESIGN.md section 3.1).
type Def struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Kind        string   `json:"kind"` // rate | mean | count | duration
	Unit        string   `json:"unit"`
	Numerator   string   `json:"numerator"`
	Denominator string   `json:"denominator"`
	Dimensions  []string `json:"dimensions"`
	Source      string   `json:"source"`
	Authority   string   `json:"authority"`
	Limitations string   `json:"limitations"`
	Avail       string   `json:"availability"` // M6.1 availability: yes | lifecycle | stream | no
	// Unavailable, when set, is why this observer returns no value at all.
	Unavailable string `json:"-"`
	// Deferred marks an Unavailable metric that has a source and is not computed yet.
	Deferred bool   `json:"-"`
	Target   string `json:"target,omitempty"` // observe parity: "< 1.3"
	Parity   string `json:"parity_with,omitempty"`

	// Partial, when set, is how this observer's value falls short of the catalog's definition.
	Partial string `json:"-"`
	// Split are dimensions written on numerator cells only: the denominator is the population
	// those cells divide (recoveries of one kind per execution claimed, tokens of one kind per
	// execution that used the model). A group by a split dimension takes its numerator from its
	// own cells and its denominator from the whole population matching the other keys.
	Split []string `json:"-"`
	// Distinct, when set, makes the denominator the number of distinct values of that dimension
	// among the counted cells (tickets), so a window or group counts each ticket once.
	Distinct string `json:"-"`
	// Stream is the source whose refused records are counted in this metric's coverage:
	// run | lifecycle | intake | record | stream | observer.
	Stream string `json:"-"`
	// Runs marks the observe station's scorecard metrics, computed from run records and so
	// answerable for the last N runs (last_runs).
	Runs bool `json:"-"`
	// Open marks duration metrics whose open members (started, not yet ended) are counted.
	Open bool `json:"-"`
	// CoverUnit, when set, is the population the coverage counts when it differs from the
	// denominator's (K2, K3: completed executions, while the denominator is execution-model pairs).
	CoverUnit string `json:"-"`
	// OtherUnit names exclusion reasons counted in another unit than the coverage's (reported, not
	// added to the eligible count).
	OtherUnit map[string]string `json:"-"`
}

const (
	notRecorded = "not recorded: neither MACH nor Claude Code records this"
	deferred    = "not computed by this observer yet"
)

// Dimensions every cell-attached metric carries where the cell is known: its risk and app type at
// the time of the event (empty is reported as the group "unknown"). Epic is kept only where the
// catalog lists it (T1, T2, C3, C4, W1, W2): on every metric it would multiply the cells by the
// number of epics.
var cellDims = []string{"risk", "app_type"}

func with(dims ...string) []string { return append(dims, cellDims...) }

var runDims = []string{"risk", "app_type", "outcome"}

// Catalog is the metric catalog, in the shared contract's order.
var Catalog = []Def{
	{ID: "T1", Name: "Tickets merged", Kind: "count", Unit: "tickets", Numerator: "tickets merged", Denominator: "per period",
		Dimensions: []string{"risk", "app_type", "epic", "writer"}, Source: "the tickets' station histories", Authority: "authoritative", Limitations: "merged is not accepted by the product (see slices integrated)", Avail: "lifecycle", Stream: "lifecycle"},
	{ID: "T2", Name: "Slices integrated", Kind: "count", Unit: "slices", Numerator: "slices integrated", Denominator: "per period",
		Dimensions: []string{"epic", "risk", "app_type"}, Source: "MACH's work log", Authority: "authoritative", Limitations: "stamped when the plan noticed; a ticket that is not product work has no slice; risk and app type are the ticket's when the slice was integrated", Avail: "yes", Stream: "intake"},
	{ID: "C1", Name: "Station cycle time", Kind: "duration", Unit: "ms", Numerator: "the measured length of every visit, added up", Denominator: "visits with a measured length",
		Dimensions: with("station", "round", "change", "widened"), Source: "the tickets' station histories (a station started to the station finished)", Authority: "authoritative", Limitations: "tickets without a station history are left out; visits that were bounded, unknown or still open are counted apart, not averaged; a change is small or full, and widened, as its last grooming recorded it, and a small change that became a full slice counts as full", Avail: "lifecycle", Stream: "lifecycle", Open: true},
	{ID: "C2", Name: "Station visits per ticket", Kind: "mean", Unit: "visits", Numerator: "visits", Denominator: "tickets with a station history",
		Dimensions: with("station", "ticket", "change", "widened"), Source: "the tickets' station histories", Authority: "authoritative", Limitations: "a ticket counts once it recorded a visit in the window; by station, only the tickets that visited that station count", Avail: "lifecycle", Stream: "lifecycle", Distinct: "ticket"},
	{ID: "C3", Name: "Dispatch to merge", Kind: "duration", Unit: "ms", Numerator: "the time from dispatch to merge", Denominator: "merged product tickets",
		Dimensions: []string{"risk", "app_type", "epic"}, Source: "MACH's work log and the tickets' station histories", Authority: "authoritative", Limitations: "product tickets only; the start is to the whole second", Avail: "lifecycle", Stream: "lifecycle"},
	{ID: "C4", Name: "Ready to integrated", Kind: "duration", Unit: "ms", Numerator: "the time from a slice being ready (its dependencies met) to its integration", Denominator: "integrated slices",
		Dimensions: []string{"epic", "risk", "app_type"}, Source: "MACH's work log", Authority: "authoritative", Limitations: "includes the queue wait", Avail: "yes", Stream: "intake"},
	{ID: "W1", Name: "Dependency wait", Kind: "duration", Unit: "ms", Numerator: "the time from a slice being blocked by a dependency to the dependency being met", Denominator: "slices ever blocked",
		Dimensions: []string{"epic", "risk", "app_type"}, Source: "MACH's work log", Authority: "authoritative", Avail: "yes", Stream: "intake", Open: true,
		Partial: "each closed wait counts, not each slice: a slice blocked twice counts twice"},
	{ID: "W2", Name: "Queue wait (ready, not dispatched)", Kind: "duration", Unit: "ms", Numerator: "the time from a slice being ready to its dispatch", Denominator: "dispatched slices",
		Dimensions: []string{"epic", "risk", "app_type"}, Source: "MACH's work log", Authority: "authoritative", Limitations: "a wait for a free place and a wait for a person are not told apart (a slice waiting for a free place is not recorded); who writes the code is not known when a slice is dispatched", Avail: "yes", Stream: "intake"},
	{ID: "W2b", Name: "Execution-capacity wait", Kind: "duration", Unit: "ms", Numerator: "the time a ticket was held for a free place", Denominator: "tickets ever held for a free place",
		Dimensions: cellDims, Source: "put together by the observer from the scheduler's decisions", Authority: "reconstructed", Limitations: "recorded when the supervisor runs the work only; never assumed from silence; a slice held for a free place is not counted", Avail: "yes", Stream: "observer", Open: true,
		Partial: "each closed wait counts, not each ticket: a ticket held twice counts twice"},
	{ID: "W3", Name: "Wait for a person's approval", Kind: "duration", Unit: "ms", Numerator: "the time from the review asking for a person to the person's approval", Denominator: "rounds awaiting a person",
		Dimensions: cellDims, Source: "the tickets' station histories", Authority: "authoritative", Avail: "lifecycle", Stream: "lifecycle", Open: true},
	{ID: "W4", Name: "Supervisor start latency", Kind: "duration", Unit: "ms", Numerator: "the time from the supervisor claiming the work to its process starting", Denominator: "executions started",
		Dimensions: with("stage"), Source: "MACH's work log and the supervisor's record of each execution", Authority: "authoritative", Avail: "yes", Stream: "record", Open: true},
	{ID: "W5", Name: "Observation lag", Kind: "duration", Unit: "ms", Numerator: "the time from a process ending to MACH recording its execution complete", Denominator: "completed executions",
		Dimensions: with("stage"), Source: "the supervisor's record of each execution and MACH's work log", Authority: "authoritative", Limitations: "measures how often the supervisor looks, not work", Avail: "yes", Stream: "record"},
	{ID: "Q1", Name: "First-pass verification", Kind: "rate", Numerator: "tickets that passed verification in round 1", Denominator: "tickets with a round-1 verification",
		Dimensions: cellDims, Source: "the tickets' station histories", Authority: "authoritative", Avail: "lifecycle", Stream: "lifecycle",
		Partial: "each round-1 verdict counts, not each ticket: a verdict recorded twice in round 1 counts twice"},
	{ID: "Q2", Name: "First-pass rate (observe)", Kind: "rate", Numerator: "merged tickets that passed first time", Denominator: "merged tickets",
		Dimensions: runDims, Source: "the record MACH keeps of each finished ticket", Authority: "authoritative", Avail: "yes", Target: "> 0.85", Parity: "the observe station's first-pass rate", Stream: "run", Runs: true},
	{ID: "Q3", Name: "Average judging rounds (observe)", Kind: "mean", Unit: "rounds", Numerator: "judging rounds, added up", Denominator: "merged tickets with recorded rounds",
		Dimensions: runDims, Source: "the record MACH keeps of each finished ticket", Authority: "authoritative", Avail: "yes", Target: "< 1.3", Parity: "the observe station's average rounds", Stream: "run", Runs: true},
	{ID: "Q4", Name: "Verification failures by what failed", Kind: "count", Unit: "checks", Numerator: "failed checks", Denominator: "per period",
		Dimensions: with("target_kind"), Source: "the tickets' station histories (each check verification recorded)", Authority: "authoritative", Avail: "lifecycle", Stream: "lifecycle",
		Partial: "a count only: failed checks are not divided by failed verifications, and the observe station's grouping of findings is not computed"},
	{ID: "R1", Name: "Review rejection rate", Kind: "rate", Numerator: "review rounds rejected or escalated", Denominator: "decided rounds",
		Dimensions: with("round"), Source: "the tickets' station histories", Authority: "authoritative", Limitations: "not split by reviewer: a decision belongs to the round, not to one reviewer's vote", Avail: "lifecycle", Stream: "lifecycle"},
	{ID: "R2", Name: "Blockers by rule", Kind: "count", Unit: "findings", Numerator: "blocker findings", Denominator: "per period",
		Dimensions: with("rule", "seat"), Source: "put together by the observer from the review findings", Authority: "reconstructed", Avail: "yes", Stream: "observer",
		Partial: "a count only: blockers are not divided by rounds; the blockers a finished ticket's record counts are kept as a number only"},
	{ID: "R3", Name: "Security veto rate", Kind: "rate", Numerator: "decided rounds the security reviewer vetoed", Denominator: "decided rounds with a security reviewer",
		Dimensions: cellDims, Source: "the tickets' station histories", Authority: "authoritative", Avail: "lifecycle", Stream: "lifecycle"},
	{ID: "R4", Name: "Remediation time", Kind: "duration", Numerator: "the time from a rejection or failed verification to the next pass", Denominator: "remediated rounds", Source: "the tickets' station histories", Authority: "authoritative", Avail: "lifecycle", Unavailable: "not computed by this observer yet", Deferred: true},
	{ID: "R5", Name: "Escalation rate (observe)", Kind: "rate", Numerator: "tickets escalated", Denominator: "finished tickets",
		Dimensions: runDims, Source: "the record MACH keeps of each finished ticket", Authority: "authoritative", Avail: "yes", Target: "< 0.05", Parity: "the observe station's escalation rate", Stream: "run", Runs: true},
	{ID: "R6", Name: "Abandonment rate (observe)", Kind: "rate", Numerator: "tickets abandoned", Denominator: "finished tickets",
		Dimensions: runDims, Source: "the record MACH keeps of each finished ticket", Authority: "authoritative", Avail: "yes", Parity: "the observe station's abandonment rate", Stream: "run", Runs: true},
	{ID: "X1", Name: "Execution retries", Kind: "rate", Numerator: "failed executions", Denominator: "executions claimed",
		Dimensions: with("stage", "ticket"), Source: "MACH's work log", Authority: "authoritative", Avail: "yes", Stream: "intake"},
	{ID: "X2", Name: "Gate refusals", Kind: "rate", Numerator: "checks that refused the work", Denominator: "checks made",
		Dimensions: with("gate", "station", "reason_code"), Source: "the tickets' station histories", Authority: "authoritative", Limitations: "a refused command that crashed before its station could record it is not counted; a failed verification verdict counts as a refusal by the verification verdict", Avail: "lifecycle", Stream: "lifecycle"},
	{ID: "X3", Name: "Overrides", Kind: "rate", Numerator: "checks a person overrode", Denominator: "build tasks completed",
		Dimensions: with("gate", "reason_code"), Source: "the tickets' station histories", Authority: "authoritative", Limitations: "the reason given for an override stays in the build's report; by check, every build task completed is counted", Avail: "lifecycle", Stream: "lifecycle", Split: []string{"gate", "reason_code"}},
	{ID: "S1", Name: "Recovery events", Kind: "rate", Numerator: "recoveries the supervisor started", Denominator: "executions claimed",
		Dimensions: with("kind"), Source: "MACH's work log", Authority: "authoritative", Limitations: "the supervisor's routine looks are not counted; by sort of recovery, every execution claimed is counted", Avail: "yes", Stream: "intake", Split: []string{"kind"}},
	{ID: "S2", Name: "Outcome-unknown rate", Kind: "rate", Numerator: "executions whose outcome is unknown", Denominator: "executions claimed",
		Dimensions: cellDims, Source: "MACH's work log", Authority: "authoritative", Avail: "yes", Stream: "intake"},
	{ID: "S3", Name: "Executions that moved the ticket", Kind: "rate", Numerator: "executions that completed", Denominator: "executions that completed or failed",
		Dimensions: with("stage"), Source: "MACH's work log", Authority: "authoritative", Avail: "yes", Stream: "intake"},
	{ID: "S4", Name: "Tickets stopped for a person", Kind: "count", Unit: "events", Numerator: "times a ticket was stopped for a person", Denominator: "per period",
		Dimensions: cellDims, Source: "MACH's work log", Authority: "authoritative", Avail: "yes", Stream: "intake",
		Partial: "a count only: not divided by the tickets executed, and not grouped by why"},
	{ID: "S5", Name: "Refused tools", Kind: "count", Unit: "refusals", Numerator: "tools refused", Denominator: "per period",
		Dimensions: with("tool"), Source: "Claude Code's reports", Authority: "observed", Limitations: "the program's name only", Avail: "yes", Stream: "stream",
		Partial: "a count only: not divided by executions"},
	{ID: "S6", Name: "Workflows killed", Kind: "rate", Numerator: "workflows killed", Denominator: "workflows finished",
		Dimensions: with("stop_reason"), Source: "Claude Code's reports", Authority: "observed", Limitations: "a killed workflow's reported cost may be low", Avail: "stream", Stream: "stream",
		Partial: "each finished workflow counts, not each started one: a workflow with no recorded finish is not counted"},
	{ID: "K1", Name: "Recorded cost per execution", Kind: "mean", Unit: "usd", Numerator: "the cost Claude reported for each completed execution", Denominator: "executions with a recorded cost",
		Dimensions: with("stage", "ticket"), Source: "MACH's work log (as Claude reported it and MACH recorded it)", Authority: "authoritative", Limitations: "no cost when an execution had no result; the coverage says how many had one; a failed execution records no cost", Avail: "yes", Stream: "intake"},
	{ID: "K2", Name: "Recorded cost per model", Kind: "mean", Unit: "usd", Numerator: "the cost Claude reported for the model, per execution", Denominator: "executions that used the model",
		Dimensions: with("model"), Source: "Claude Code's reports", Authority: "observed", Limitations: "per execution, never per agent; the coverage counts completed executions with usage figures, the base counts each pair of an execution and a model with a cost", Avail: "yes", Stream: "stream", CoverUnit: "completed executions",
		OtherUnit: map[string]string{ExPairNoCost: "execution-model pairs"}},
	{ID: "K3", Name: "Tokens per model", Kind: "mean", Unit: "tokens", Numerator: "input, output and cached tokens for the model, per execution", Denominator: "executions that used the model",
		Dimensions: with("model", "token_kind"), Source: "Claude Code's reports", Authority: "observed", Limitations: "as for cost per model; by type of token, every execution that used the model is counted", Avail: "yes", Stream: "stream", Split: []string{"token_kind"}, CoverUnit: "completed executions"},
	{ID: "K4", Name: "Recorded cost per ticket", Kind: "mean", Unit: "usd", Numerator: "the recorded cost of the ticket's executions, added up", Denominator: "tickets with a recorded cost",
		Dimensions: with("ticket"), Source: "MACH's work log", Authority: "authoritative", Limitations: "leaves out work done by hand (no execution); includes other tickets' work run inside the execution (the belt's tuning ticket); in a window, a ticket counts once, with only the cost recorded in the window", Avail: "yes", Stream: "intake", Distinct: "ticket"},
	{ID: "K5", Name: "Cost per station or per agent", Kind: "mean", Source: "none", Avail: "no", Unavailable: "not available: Claude Code reports no cost per agent, and no price table is applied to tokens", Limitations: "never estimated"},
	{ID: "K6", Name: "Turns and duration per execution", Kind: "mean", Source: "Claude Code's reports", Avail: "no", Unavailable: "not recorded: Claude Code reports turns and duration for an execution's last turn only, so MACH does not record them; an execution's own length is listed with the executions"},
	{ID: "K7", Name: "Tokens per agent", Kind: "mean", Unit: "tokens", Numerator: "the tokens each agent reported when it finished", Denominator: "finished agents with a token total",
		Dimensions: with("station", "seat", "model", "phase"), Source: "Claude Code's reports", Authority: "observed", Limitations: "one total per agent, not split into input, output and cached; station and reviewer are read from the agent's label", Avail: "stream", Stream: "stream"},
	{ID: "K8", Name: "Agent time", Kind: "duration", Unit: "ms", Numerator: "the time from an agent starting to its finishing", Denominator: "finished agents",
		Dimensions: with("station", "seat", "model"), Source: "Claude Code's reports", Authority: "observed", Limitations: "clerks belong to no station; agents the observer closed when their process ended are counted as bounded", Avail: "stream", Stream: "stream", Open: true},
	{ID: "K9", Name: "Agent queue time", Kind: "duration", Unit: "ms", Numerator: "the time from an agent being queued to its starting", Denominator: "started agents",
		Dimensions: with("phase"), Source: "Claude Code's reports", Authority: "observed", Avail: "stream", Stream: "stream", Open: true},
	{ID: "K10", Name: "Tool calls per agent", Kind: "mean", Unit: "calls", Numerator: "the tool calls each agent reported when it finished", Denominator: "finished agents with a count",
		Dimensions: with("station", "model"), Source: "Claude Code's reports", Authority: "observed", Limitations: "a count only; which tools and how long each took are not recorded", Avail: "stream", Stream: "stream"},
	{ID: "G1", Name: "Tests seen failing first (observe)", Kind: "rate", Numerator: "tests seen failing before they passed", Denominator: "tests seen failing first, and tests that passed on their first run",
		Dimensions: runDims, Source: "the record MACH keeps of each finished ticket", Authority: "authoritative", Avail: "yes", Target: "> 0.9", Parity: "the observe station's tests seen failing first", Stream: "run", Runs: true},
	{ID: "G2", Name: "Deviations per ticket (observe)", Kind: "mean", Unit: "deviations", Numerator: "deviations", Denominator: "finished tickets",
		Dimensions: runDims, Source: "the record MACH keeps of each finished ticket", Authority: "authoritative", Limitations: "not split by sort of deviation: the observer keeps a count per finished ticket", Avail: "yes", Parity: "the observe station's deviations per ticket", Stream: "run", Runs: true},
	{ID: "G3", Name: "Evidence integrity", Kind: "rate", Numerator: "evidence whose file matches the hash MACH recorded", Denominator: "evidence MACH recorded",
		Dimensions: cellDims, Source: "put together by the observer", Authority: "reconstructed", Avail: "yes", Stream: "observer"},
	{ID: "G4", Name: "Post-merge faults", Kind: "rate", Source: "none", Avail: "no", Unavailable: "not available: no record links a fault found later to the change that caused it"},
}

// Lookup returns a catalog entry.
func Lookup(id string) (Def, bool) {
	for _, d := range Catalog {
		if d.ID == id {
			return d, true
		}
	}
	return Def{}, false
}

// Supports reports whether a metric is recorded by a dimension (period dimensions are universal).
func (d Def) Supports(dim string) bool {
	if dim == "day" || dim == "week" {
		return d.Unavailable == ""
	}
	for _, x := range d.Dimensions {
		if x == dim {
			return true
		}
	}
	return false
}

func (d Def) split(dim string) bool {
	for _, x := range d.Split {
		if x == dim {
			return true
		}
	}
	return false
}

// Status is the M6.5 availability: available | partial | deferred | not-recorded.
func (d Def) Status() (string, string) {
	switch {
	case d.Unavailable != "" && d.Deferred:
		return "deferred", d.Unavailable
	case d.Unavailable != "":
		return "not-recorded", d.Unavailable
	case d.Partial != "":
		return "partial", d.Partial
	}
	return "available", ""
}

// GroupDims is every dimension any metric can be grouped or filtered by.
func GroupDims() map[string]bool {
	out := map[string]bool{"day": true, "week": true}
	for _, d := range Catalog {
		for _, x := range d.Dimensions {
			out[x] = true
		}
	}
	return out
}
