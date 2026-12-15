package supervise

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"mach/internal/factory/models"
	"mach/internal/factory/supervise/executor"
	"mach/internal/factory/supervise/policy"
	"mach/internal/factory/supervise/service"
	"mach/internal/gitx"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/team"
)

// The Factory's lifecycle on one machine:
//
//	status    what is in force here and what the supervisor is doing. Changes nothing, ever.
//	start     one step: the checks run, the authorization is written for this machine and folder, and a supervisor is
//	          started that runs in the background until stopped. Run again, it changes only what was asked for.
//	pause     no new work is dispatched or started. Work already running finishes its run.
//	resume    readiness is checked again, dispatch continues, and the supervisor is started or woken.
//	disable   automatic execution is revoked here; hooks and any persistent service are removed. It sticks: pull never
//	          turns it back on.
//	stop      running executions are told to stop now, and the supervisor exits. The authorization stays.
//
// Nothing here runs because MACH was installed or a project cloned.

// What a person types.
const (
	StopCommand   = "/mach stop"
	EnableCommand = "/mach factory start"
	ResumeCommand = "/mach resume"
)

// MonitoringStatement is what `factory start` says about monitoring requests, in exactly these words.
var MonitoringStatement = map[bool]string{
	false: "Does not take issues from monitoring accounts. Those wait for an engineer.",
	true: "Also takes issues filed by the monitoring accounts this project lists (tickets.github.monitor_accounts) and grooms them without a person, " +
		"at most 3 per pass. Each answer is recorded as decided without a product manager; anything about money, access, deletion or conflicting rules " +
		"stops for a person. Builds only what grooming rates below High risk, and within this machine's risk limit. The issue text comes from outside " +
		"the team; it is treated as data.",
}

// ObserveLifted is said when a person's start set this machine from observe to supervised.
const ObserveLifted = "This machine was set to observe only; MACH set it to supervised, as you asked for the work to run."

// personStarts are a person's word that the work runs.
var personStarts = []string{"pull", "decide", "resume", "factory start"}

// notTheSupervisorsChecks: a live supervisor is woken; the service is the person's own choice.
var notTheSupervisorsChecks = map[string]bool{"ownership": true, "persistent_service": true}

// Described is what a status says of the authorization in force.
type Described struct {
	MonitoringRequests bool               `json:"monitoring_requests"`
	Enabled            bool               `json:"enabled"`
	Paused             bool               `json:"paused"`
	Autonomy           string             `json:"autonomy"`
	AutoSync           bool               `json:"auto_sync"`
	AllowMerge         bool               `json:"allow_merge"`
	Persistent         bool               `json:"persistent"`
	MaxRisk            string             `json:"max_risk"`
	Limits             map[string]float64 `json:"limits"`
	AllowedTools       []string           `json:"allowed_tools"`
	ExcludedSlices     []string           `json:"excluded_slices"`
	SourceBranch       string             `json:"source_branch"`
	RunnerID           string             `json:"runner_id"`
	Machine            string             `json:"machine"`
	EnabledBy          string             `json:"enabled_by"`
	EnabledAt          string             `json:"enabled_at"`
}

func describe(p policy.Policy) *Described {
	return &Described{MonitoringRequests: p.MonitoringRequests != nil && *p.MonitoringRequests, Enabled: p.Enabled, Paused: p.Paused, Autonomy: p.Autonomy,
		AutoSync: p.AutoSync, AllowMerge: p.AllowMerge, Persistent: p.Persistent, MaxRisk: p.MaxRisk, Limits: p.Limits, AllowedTools: p.AllowedTools,
		ExcludedSlices: p.ExcludedSlices, SourceBranch: p.SourceBranch, RunnerID: p.RunnerID, Machine: p.Machine, EnabledBy: p.EnabledBy, EnabledAt: p.EnabledAt}
}

// turnedOffByAPerson: a valid authorization that says enabled: false. Only a person's disable writes that.
func turnedOffByAPerson(raw policy.Policy) bool {
	return raw.Source == policy.LocalFile && !raw.Enabled
}

// WhyNot is why the Factory may not work here now, in one sentence that says what changes it; "" when it may.
func WhyNot(raw, pol policy.Policy) string {
	switch {
	case raw.Source == policy.InvalidFile:
		if len(raw.Problems) > 0 {
			return raw.Problems[0]
		}
		return "The Factory's authorization on this machine cannot be used."
	case raw.Source != policy.LocalFile:
		return "The Factory has not been turned on here yet. /mach pull turns it on and hands it ready work."
	case turnedOffByAPerson(raw):
		return "A person turned the Factory off on this machine. " + EnableCommand + " turns it back on."
	}
	section := pol.RestrictedByProject
	mentions := func(what string) bool {
		for _, s := range section {
			if strings.Contains(s, what) {
				return true
			}
		}
		return false
	}
	switch {
	case !pol.Enabled:
		if mentions("factory.supervisor") {
			return "This project does not allow a supervisor: factory.supervisor is false in .factory/config.json. " +
				"Its tickets run in the conversation (/mach <ticket>, or /mach pull --here)."
		}
		if len(section) > 0 {
			return section[0]
		}
		return "The Factory is off on this machine."
	case pol.Paused:
		return "The Factory is paused on this machine. " + ResumeCommand + " carries on."
	case len(pol.SecurityReviewProblems) > 0:
		return pol.SecurityReviewProblems[0]
	case pol.Autonomy != "supervised":
		if mentions("autonomy_ceiling") {
			return "This project's settings keep the Factory to observing (factory.autonomy_ceiling is observe in .factory/config.json), so it " +
				"starts no work. Its tickets run in the conversation (/mach <ticket>, or /mach pull --here)."
		}
		return "The Factory is set to observe on this machine, so it starts no work. " + EnableCommand + " --autonomy supervised lets it run work."
	}
	return ""
}

func (f *Factory) effective(raw policy.Policy) policy.Policy {
	return policy.Effective(raw, f.settings())
}

// heldOnlyByMachineObserve: this machine's own autonomy setting (observe) is the one thing between a person and the
// supervisor starting.
func (f *Factory) heldOnlyByMachineObserve(raw policy.Policy) bool {
	if raw.Source != policy.LocalFile || !raw.Enabled || raw.Autonomy != "observe" {
		return false
	}
	would := raw
	would.Autonomy = "supervised"
	return WhyNot(would, f.effective(would)) == ""
}

// liftMachineObserve: on a person's start, set this machine's autonomy to supervised when observe is all that holds
// the Factory, and record it. Returns the sentence to say; "" when nothing was changed.
func (f *Factory) liftMachineObserve(via string) string {
	raw := f.readPolicy()
	if !f.heldOnlyByMachineObserve(raw) {
		return ""
	}
	raw.Autonomy = "supervised"
	if policy.Save(f.ctx(), f.Project, raw.Record) != nil {
		return ""
	}
	if f.Line != nil {
		_ = f.Line.Locked(f.ctx(), "activation", func(l Ledger) error {
			f.Line.Attribute(raw.RunnerID, "engineer")
			emit(l, Event{}, "factory.activated", map[string]any{"autonomy": "supervised", "by": f.person(), "via": via, "limits": raw.Limits,
				"allow_merge": raw.AllowMerge, "persistent": raw.Persistent, "backlog": nil, "excluded_slices": raw.ExcludedSlices})
			return nil
		})
	}
	return ObserveLifted
}

func (f *Factory) person() string {
	if name, _ := gitx.At(f.Project).Out(f.ctx(), "config", "user.name"); name != "" {
		return name
	}
	for _, v := range []string{"USER", "LOGNAME", "USERNAME"} {
		if name := f.getenv(v); name != "" {
			return name
		}
	}
	return "a person"
}

// ---- status ----

// SupervisorView is what status says of the supervisor process.
type SupervisorView struct {
	Running       bool    `json:"running"`
	Pid           *int    `json:"pid"`
	Since         *string `json:"since"`
	LastHeartbeat *string `json:"last_heartbeat"`
	LastPass      *string `json:"last_pass"`
	Lifetime      *string `json:"lifetime"` // session: tied to the Claude Code session that started it; background: runs until stopped
	SessionPid    *int    `json:"session_pid"`
	StartedBy     *string `json:"started_by"`
	Log           string  `json:"log"`
}

// ExecutionView is one running execution.
type ExecutionView struct {
	ExecutionID string  `json:"execution_id"`
	TicketID    string  `json:"ticket_id"`
	SliceID     *string `json:"slice_id"`
	State       string  `json:"state"`
	StartedAt   *string `json:"started_at"`
	SessionID   string  `json:"session_id"`
	Attempt     int     `json:"attempt"`
}

// PlanView is the plan as status shows it, with where the limit on tickets at once comes from.
type PlanView struct {
	*Plan
	MaxParallelFrom capInfo `json:"max_parallel_from"`
}

// NoLongerWaiting is a ticket parked for a person whose work has since left the line.
type NoLongerWaiting struct {
	TicketID     string `json:"ticket_id"`
	Outcome      string `json:"outcome"`
	ParkedReason string `json:"parked_reason"`
	InWords      string `json:"in_words"`
}

// Status is everything about the Factory on this machine, as `factory status` answers and the Factory Floor reads it.
type Status struct {
	Factory             string                `json:"factory"` // disabled, paused, observe, supervised
	EnabledHere         bool                  `json:"enabled_here"`
	TurnedOffByAPerson  bool                  `json:"turned_off_by_a_person"`
	InWords             string                `json:"in_words"`
	WhyNot              *string               `json:"why_not"`
	Policy              *Described            `json:"policy"`
	Problems            []string              `json:"problems"`
	ConsentOutdated     bool                  `json:"consent_outdated,omitzero"`
	RestrictedByProject []string              `json:"restricted_by_project"`
	Supervisor          SupervisorView        `json:"supervisor"`
	Executions          []ExecutionView       `json:"executions"`
	WaitingForAPerson   map[string]*Parked    `json:"waiting_for_a_person"`
	NoLongerWaiting     []NoLongerWaiting     `json:"no_longer_waiting"`
	Plan                *PlanView             `json:"plan"`
	GitHooks            []string              `json:"git_hooks"`
	PersistentService   service.AgentState    `json:"persistent_service"`
	CannotStart         *executor.CannotStart `json:"cannot_start"`
	Models              string                `json:"models,omitzero"`
	FactoryStarted      bool                  `json:"factory_started"`
	// Unpushed is the tickets merged on main here (merge.method "local") that origin's main does not have, as the last
	// fetch left it; absent when there are none. Said once, never a stop. The Factory Floor reads it.
	Unpushed *team.Unpushed `json:"unpushed,omitzero"`
}

// Words says it.
func (s *Status) Words() string {
	said := s.InWords
	if s.WhyNot != nil && !strings.Contains(said, *s.WhyNot) {
		said += " " + *s.WhyNot
	}
	if len(s.Executions) > 0 {
		var tickets []string
		for _, e := range s.Executions {
			tickets = append(tickets, e.TicketID)
		}
		said += " Running now: " + strings.Join(tickets, ", ") + "."
	}
	if s.Models != "" {
		said += " " + s.Models
	}
	if s.Unpushed != nil {
		said += " " + s.Unpushed.InWords
	}
	return said
}

func (f *Factory) agent() service.Agent {
	program, _ := f.Sys.Program()
	return service.Agent{Home: f.Sys.Home(), Getenv: f.getenv, Program: program, Project: f.Project}
}

// Status reads only: asking never enables, wakes or dispatches anything.
func (f *Factory) Status() (*Status, error) {
	raw := f.readPolicy()
	pol := f.effective(raw)
	inForce := pol.Running()
	lease := f.Lease.Read()
	alive := f.Lease.Live(lease)
	state := &State{}
	if f.Line != nil {
		if l, err := f.Line.Read(f.ctx()); err == nil {
			state = l.Supervisor()
		}
	}
	state.Fill()
	mode := pol.Autonomy
	switch {
	case !inForce:
		mode = "disabled"
	case pol.Paused:
		mode = "paused"
	}
	disabledWords := "The Factory is off on this machine. Nothing runs unless an engineer runs it; /mach pull turns it on and hands it ready work."
	if turnedOffByAPerson(raw) {
		disabledWords = "A person turned the Factory off on this machine. Nothing runs unless an engineer runs it; " + EnableCommand + " turns it back on."
	}
	words := map[string]string{"disabled": disabledWords,
		"paused":     "The Factory is on but paused: nothing new is dispatched or started. " + ResumeCommand + " carries on.",
		"observe":    "Observe: slices marked ready are discovered, taken in and planned. No agent is started.",
		"supervised": "Supervised: the Factory runs ready work in the background and stops wherever a person is needed. " + StopCommand + " stops it."}
	s := &Status{Factory: mode, EnabledHere: inForce, TurnedOffByAPerson: turnedOffByAPerson(raw), InWords: words[mode], WhyNot: ptr(WhyNot(raw, pol)),
		Problems: raw.Problems, ConsentOutdated: raw.Outdated, RestrictedByProject: pol.RestrictedByProject, Executions: []ExecutionView{},
		WaitingForAPerson: map[string]*Parked{}, NoLongerWaiting: []NoLongerWaiting{}, GitHooks: service.HooksStatus(f.ctx(), f.Project),
		PersistentService: f.agent().Status(), CannotStart: executor.ReadCannotStart(f.Project), Models: models.Summary(f.Project, f.Config, f.now())}
	if s.Problems == nil {
		s.Problems = []string{}
	}
	if raw.Source == policy.LocalFile {
		s.Policy = describe(pol)
	}
	s.Supervisor = SupervisorView{Running: alive, Log: ".factory/local/supervisor.log", LastPass: ptr(state.LastTick)}
	if alive {
		lifetime := deref(lease.Lifetime)
		if lifetime == "" {
			lifetime = "background"
		}
		s.Supervisor.Pid, s.Supervisor.Since, s.Supervisor.LastHeartbeat = &lease.Pid, ptr(lease.StartedAt), ptr(lease.HeartbeatAt)
		s.Supervisor.Lifetime, s.Supervisor.SessionPid, s.Supervisor.StartedBy = &lifetime, lease.SessionPid, lease.StartedBy
	}
	for _, id := range sortedKeys(state.Executions) {
		if rec := state.Executions[id]; rec.Live() {
			s.Executions = append(s.Executions, ExecutionView{ExecutionID: id, TicketID: rec.TicketID, SliceID: rec.SliceID, State: rec.State,
				StartedAt: rec.StartedAt, SessionID: rec.SessionID, Attempt: rec.Attempt})
		}
	}
	settled := map[string]string{}
	if f.Line != nil {
		settled = f.Line.Settled(f.ctx(), sortedKeys(state.Parked))
		limit := f.capLine(pol) // the plan below shows the limit in force here, not only the project's
		if plan, err := f.Line.Plan(f.ctx(), nil, false); err == nil && plan != nil {
			s.Plan = &PlanView{Plan: plan, MaxParallelFrom: limit}
		}
	}
	for _, ticket := range sortedKeys(state.Parked) {
		if outcome, gone := settled[ticket]; gone {
			s.NoLongerWaiting = append(s.NoLongerWaiting, NoLongerWaiting{TicketID: ticket, Outcome: outcome, ParkedReason: state.Parked[ticket].Reason,
				InWords: ticket + "'s work left the line: it was " + outcome + "."})
		} else {
			s.WaitingForAPerson[ticket] = state.Parked[ticket]
		}
	}
	s.Unpushed, _ = team.ReadUnpushed(f.ctx(), f.Project, f.settings())
	return s, nil
}

// ---- start (= enable) ----

// EnableFlags is what `factory start` was asked for.
type EnableFlags struct {
	Autonomy           string
	Limits             map[string]*float64
	MaxRisk            string
	NoMerge            bool
	AllowTool          []string
	AutoSync           bool
	Hooks              bool
	Persistent         bool
	MonitoringRequests bool
}

// Summary is what the authorization lets the Factory do, in plain words.
type Summary struct {
	Autonomy                 string              `json:"autonomy"`
	WhatItDoes               string              `json:"what_it_does"`
	Merges                   string              `json:"merges"`
	Limits                   map[string]*float64 `json:"limits"`
	Spending                 string              `json:"spending"`
	MaxRisk                  string              `json:"max_risk"`
	ToolsEachExecutionMayUse []string            `json:"tools_each_execution_may_use"`
	EverythingElse           string              `json:"everything_else"`
	ExecutionBoundary        *string             `json:"execution_boundary"`
	RunsRepositoryCode       *string             `json:"runs_repository_code"`
	WhatAnExecutionCanDo     []string            `json:"what_an_execution_can_do"`
	Fetches                  string              `json:"fetches"`
	GitHooks                 string              `json:"git_hooks"`
	Persistent               string              `json:"persistent"`
	MonitoringRequests       string              `json:"monitoring_requests"`
	Stop                     string              `json:"stop"`
}

func summarize(project string, req policy.Request) Summary {
	supervised := req.Autonomy == "supervised"
	tools := policy.DefaultTools(project)
	for _, t := range req.ExtraTools {
		if !slices.Contains(tools, t) {
			tools = append(tools, t)
		}
	}
	limits := map[string]*float64{}
	for _, l := range policy.Limits {
		if v, asked := req.Limits[l.Name]; asked {
			limits[l.Name] = v
		} else {
			limits[l.Name] = l.Default
		}
	}
	s := Summary{Autonomy: req.Autonomy, Limits: limits, MaxRisk: req.MaxRisk, ToolsEachExecutionMayUse: []string{},
		EverythingElse: "Refused, and raised to a person. Nothing is granted quietly.", MonitoringRequests: MonitoringStatement[req.MonitoringRequests],
		Stop: StopCommand + " ends the Factory: running work stops where it is. /mach pull or /mach factory start starts it again."}
	if s.MaxRisk == "" {
		s.MaxRisk = "High"
	}
	s.WhatItDoes = "Discovers, takes in and plans approved work. Starts no agent."
	if supervised {
		s.WhatItDoes = "Runs approved, eligible work through the line in the background, and stops wherever a person is needed."
	}
	s.Merges = "Low and Medium risk merge once review approves, as this project's merge settings allow; High risk, and anything review " +
		"sends to a person, waits for a person."
	if req.AllowMerge != nil && !*req.AllowMerge {
		s.Merges = "Never merges: every ticket stops before the merge station for a person."
	}
	s.Spending = "Spending is limited as set."
	if limits["max_budget_usd_per_run"] == nil && limits["max_budget_usd_per_day"] == nil {
		s.Spending = "No spending limit unless one is set here or in the project's settings."
	}
	if supervised {
		s.ToolsEachExecutionMayUse = tools
		s.ExecutionBoundary = ptr("Each execution runs Claude Code in restricted mode, signed in with your own Claude Code login. Your own Claude settings and their " +
			"allow rules, your plugins, MCP servers, agents and hooks are not loaded; MACH is its only plugin. Only the built-in tools in the " +
			"list above exist in the run, the file tools stay inside this project, and anything that would need your approval is refused. " +
			"No API key, token or other credential from the supervisor's environment is passed to it. This bounds Claude's tools; it is not " +
			"a sandbox: allowed commands, including MACH's own program, run as you.")
		s.RunsRepositoryCode = ptr("Building and verifying run this repository's tests and build scripts on this machine, as you.")
		s.WhatAnExecutionCanDo = policy.ExecutionRisk(tools).Statement
	}
	s.Fetches = "Never fetches by itself."
	if req.AutoSync {
		s.Fetches = "Fetches from the shared repository on a timer. Never changes your checkout."
	}
	s.GitHooks = "No Git hooks."
	if req.Hooks {
		s.GitHooks = "Adds wake-up notes to post-merge, post-checkout and post-rewrite."
	}
	s.Persistent = "The supervisor runs in the background until stopped; no service is installed."
	if req.Persistent {
		s.Persistent = "Installs a per-user service that keeps the supervisor running without a Claude session."
	}
	return s
}

// localStateIgnored: machine-local authorization must be impossible to commit. Make it so, then check.
func (f *Factory) localStateIgnored() bool {
	g := gitx.At(f.Project)
	if !g.Has(f.ctx(), "rev-parse", "--is-inside-work-tree") {
		return false
	}
	if !g.Has(f.ctx(), "check-ignore", "-q", ".factory/local/probe") {
		if common, err := g.Common(f.ctx()); err == nil {
			exclude := filepath.Join(common, "info", "exclude")
			existing, _ := os.ReadFile(exclude)
			if !slices.Contains(strings.Split(string(existing), "\n"), ".factory/local/") {
				text := string(existing)
				if text != "" && !strings.HasSuffix(text, "\n") {
					text += "\n"
				}
				_ = store.WriteFile(exclude, []byte(text+".factory/local/\n"), 0o644)
			}
		}
	}
	return g.Has(f.ctx(), "check-ignore", "-q", ".factory/local/probe")
}

func (f *Factory) checks(req policy.Request, probe bool) []policy.Check {
	integration := policy.Integration{Problems: []string{"Product intake is not available."}}
	if f.Line != nil {
		integration = f.Line.Integration(f.ctx())
	}
	return policy.Preflight(f.ctx(), policy.Inputs{Project: f.Project, Config: f.settings(), Request: req, Machine: f.Sys.Policy, Environ: f.environ(),
		HeadBranch: gitx.At(f.Project).Branch(f.ctx()), Audit: f.audit(), Integration: integration, IntakeProblem: f.IntakeProblem,
		Workflow: f.workflowInstalled(), LeaseHolder: f.Lease.Holder(), Ignored: f.localStateIgnored(), Probe: probe,
		Boundary: func() (executor.Boundary, error) { return executor.Plugin(f.Project, f.now()) },
		Probed: func(ok bool, stuck *executor.Reason) {
			// The probe is the real check: passed, no execution is known to be unable to start here; failed for a reason the
			// next execution would meet too, that is recorded, and pull runs its batches in the conversation meanwhile.
			if ok {
				executor.ClearCannotStart(f.Project)
			} else if stuck != nil {
				executor.RecordCannotStart(f.Project, stuck.Code, stuck.Why, "probe", f.now(), nil)
			}
		}})
}

func failed(results []policy.Check) []policy.Check {
	out := []policy.Check{}
	for _, c := range results {
		if c.Required && !c.OK && !notTheSupervisorsChecks[c.Check] {
			out = append(out, c)
		}
	}
	return out
}

func claudePath() string {
	if p, err := exec.LookPath("claude"); err == nil {
		return p
	}
	return "claude"
}

// writeAuthorization writes the authorization for this machine and folder, and records that it was written.
func (f *Factory) writeAuthorization(req policy.Request, enabledBy, via, runnerID string) (policy.Record, error) {
	line, err := f.requireLine()
	if err != nil {
		return policy.Record{}, err
	}
	branch := line.Integration(f.ctx()).Branch
	if branch == "" {
		branch = "main"
	}
	r, err := policy.Build(f.Sys.Policy, f.Project, req, enabledBy, claudePath(), branch, runnerID, f.now())
	if err != nil {
		return policy.Record{}, refusal.New("bad-limit", err.Error()+" Nothing was changed.").Then("Give a limit inside its range.")
	}
	if err := policy.Save(f.ctx(), f.Project, r); err != nil {
		return policy.Record{}, asRefusal(err)
	}
	policy.ForgetPending(f.Project)
	err = line.Locked(f.ctx(), "activation", func(l Ledger) error {
		line.Attribute(r.RunnerID, "engineer")
		emit(l, Event{}, "factory.activated", map[string]any{"autonomy": r.Autonomy, "by": r.EnabledBy, "via": via, "limits": r.Limits,
			"allow_merge": r.AllowMerge, "persistent": r.Persistent, "backlog": nil, "excluded_slices": r.ExcludedSlices})
		return nil
	})
	return r, err
}

func asRefusal(err error) error {
	if e, ok := err.(*policy.Error); ok {
		return refusal.New("policy-tracked", e.Message)
	}
	return err
}

// Enabled is what `factory start` did.
type Enabled struct {
	Ready             bool               `json:"ready"`
	Enabled           bool               `json:"enabled"`
	Updated           bool               `json:"updated,omitzero"`
	Factory           string             `json:"factory,omitzero"`
	Why               string             `json:"why,omitzero"`
	Failed            []policy.Check     `json:"failed,omitzero"`
	Policy            *Described         `json:"policy,omitzero"`
	Summary           Summary            `json:"summary"`
	Checks            []policy.Check     `json:"checks"`
	GitHooks          *service.Installed `json:"git_hooks,omitzero"`
	PersistentService map[string]string  `json:"persistent_service,omitzero"`
	Supervisor        string             `json:"supervisor,omitzero"`
	Pid               *int               `json:"pid,omitzero"`
	WhyNot            *string            `json:"why_not,omitzero"`
	AlreadyRunning    *Running           `json:"already_running,omitzero"`
	InWords           string             `json:"in_words,omitzero"`
	HeldBy            string             `json:"held_by,omitzero"`
	ObserveLifted     string             `json:"observe_lifted,omitzero"`
	Next              string             `json:"next,omitzero"`
	FactoryStarted    bool               `json:"factory_started"`
	Rest              store.Rest         `json:"-"` // what run.py added after a start: fresh_rounds, apps_replaced
}

// Words says it.
func (e *Enabled) Words() string {
	if !e.Enabled {
		return "The Factory was not turned on: " + e.Why
	}
	return strings.TrimSpace(e.InWords + " " + e.Next)
}

// Start is `factory start` (= enable): one step. Run again while enabled, only what is asked for changes; after a
// disable it starts afresh. A grant an earlier MACH recorded is started afresh too, with the tools this version runs
// with, never by widening the old one.
func (f *Factory) Start(fl EnableFlags) (*Enabled, error) {
	if _, err := f.requireLine(); err != nil {
		return nil, err
	}
	raw := f.readPolicy()
	var previous *policy.Policy
	if raw.Source == policy.LocalFile && raw.Enabled {
		previous = &raw
	}
	base := policy.Record{}
	if previous != nil {
		base = previous.Record
	}
	// A person's start runs work: without --autonomy it is supervised, even where this machine was set to observe, when
	// that setting is all that holds it. Where the project keeps the Factory to observing, this machine's own setting is
	// left as it was, and the answer names the project's setting.
	machineOnly := previous != nil && f.heldOnlyByMachineObserve(raw)
	lifted := ""
	if fl.Autonomy == "" && base.Autonomy == "observe" && machineOnly {
		lifted = ObserveLifted
	}
	keepObserve := fl.Autonomy == "" && base.Autonomy == "observe" && !machineOnly
	req := policy.Request{Autonomy: fl.Autonomy, Limits: map[string]*float64{}, AutoSync: fl.AutoSync || base.AutoSync,
		Persistent: fl.Persistent || base.Persistent, Hooks: fl.Hooks, MaxRisk: fl.MaxRisk}
	if req.Autonomy == "" {
		req.Autonomy = "supervised"
		if keepObserve {
			req.Autonomy = "observe"
		}
	}
	for name, v := range base.Limits {
		value := v
		req.Limits[name] = &value
	}
	for name, v := range fl.Limits {
		req.Limits[name] = v
	}
	merge := previous == nil || base.AllowMerge
	if fl.NoMerge {
		merge = false
	}
	req.AllowMerge = &merge
	if req.MaxRisk == "" {
		req.MaxRisk = base.MaxRisk
	}
	defaults := policy.DefaultTools(f.Project)
	for _, t := range base.AllowedTools { // a person's own extra tools carry over; the default list is worked out afresh
		if !slices.Contains(defaults, t) {
			req.ExtraTools = append(req.ExtraTools, t)
		}
	}
	req.ExtraTools = append(req.ExtraTools, fl.AllowTool...)
	if fl.MonitoringRequests || base.MonitoringRequests != nil && *base.MonitoringRequests {
		if req.Autonomy != "supervised" {
			return nil, refusal.New("monitoring-needs-supervised", "--monitoring-requests needs --autonomy supervised: monitoring requests are groomed and built by executions. Nothing was changed.").
				Then("Run /mach factory start --autonomy supervised --monitoring-requests.")
		}
		req.MonitoringRequests = true
	}
	if _, err := policy.Build(f.Sys.Policy, f.Project, req, "check", "claude", "main", "", f.now()); err != nil {
		return nil, refusal.New("bad-limit", err.Error()+" Nothing was changed.").Then("Give a limit inside its range.")
	}
	results := f.checks(req, true)
	summary := summarize(f.Project, req)
	if bad := failed(results); len(bad) > 0 {
		return &Enabled{Why: bad[0].Detail, Failed: bad, Checks: results, Summary: summary}, nil
	}
	runner := ""
	if previous != nil {
		runner = previous.RunnerID
	} else if raw.Outdated {
		runner = raw.RunnerID // the same Factory on this machine, its consent given again
	}
	r, err := f.writeAuthorization(req, f.person(), "enable", runner)
	if err != nil {
		return nil, err
	}
	out := &Enabled{Ready: true, Enabled: true, Updated: previous != nil, Checks: results}
	if req.Hooks {
		program, _ := f.Sys.Program()
		installed, err := service.InstallHooks(f.ctx(), program, f.Project)
		if err == nil {
			out.GitHooks = &installed
		}
	} else {
		out.GitHooks = &service.Installed{Installed: service.HooksStatus(f.ctx(), f.Project)}
	}
	if req.Persistent && !f.agent().Status().Installed {
		installed, err := f.agent().Install(f.ctx())
		if err != nil {
			r.Persistent = false
			_ = policy.Save(f.ctx(), f.Project, r)
			installed = map[string]string{"error": err.Error()}
		}
		out.PersistentService = installed
	}
	started := f.startBackground("factory start")
	after := f.readPolicy()
	inForce := f.effective(after)
	held := WhyNot(after, inForce) // the project's own setting, said with where to change it
	if held != "" {
		req.Autonomy = inForce.Autonomy
		if req.Autonomy == "" {
			req.Autonomy = "observe"
		}
		summary = summarize(f.Project, req)
		out.Factory, out.Policy, out.HeldBy = inForce.Autonomy, describe(inForce), held
		out.Next = held
	} else {
		out.Factory, out.Policy = r.Autonomy, describe(policy.Policy{Record: r})
		out.Next = "The Factory is on for this machine only, and runs in the background until stopped. /mach pull hands it ready work; /mach factory stop stops it."
	}
	out.Summary, out.ObserveLifted = summary, lifted
	out.Supervisor, out.Pid, out.WhyNot, out.AlreadyRunning = started.Supervisor, started.Pid, started.WhyNot, started.AlreadyRunning
	words := held
	if words == "" {
		words = started.InWords
		if words == "" {
			words = deref(started.WhyNot)
		}
	}
	out.InWords = strings.TrimSpace(strings.Join(nonEmpty(lifted, words), " "))
	out.FactoryStarted = slices.Contains([]string{"started", "converted", "already-running", "service"}, started.Supervisor)
	return out, nil
}

func nonEmpty(parts ...string) []string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ---- starting or waking the supervisor ----

// CarryOn is what carrying on did.
type CarryOn struct {
	Supervisor     string     `json:"supervisor"` // "started", "woken", "converted", "already-running", "service" or "none"
	Pid            *int       `json:"pid"`
	WhyNot         *string    `json:"why_not"`
	Lifetime       string     `json:"lifetime,omitzero"`
	AlreadyRunning *Running   `json:"already_running,omitzero"`
	Given          []string   `json:"given,omitzero"`
	NotGiven       []NotGiven `json:"not_given,omitzero"`
	ObserveLifted  string     `json:"observe_lifted,omitzero"`
	InWords        string     `json:"in_words,omitzero"`
}

// NotGiven is a released ticket kept where it is, and why.
type NotGiven struct {
	TicketID string `json:"ticket_id"`
	Why      string `json:"why"`
}

func none(why string) *CarryOn { return &CarryOn{Supervisor: "none", WhyNot: ptr(why)} }

// NoSession is said when no Claude Code session can be found to tie a background Factory to.
const NoSession = "this conversation runs the Factory. MACH could not find the Claude Code session to tie a background Factory to it (the " +
	"process list, ps, cannot be read here, as under Claude Code's sandbox), so the work is done here, batch after batch, until " +
	"nothing more can move. /mach factory start runs the Factory in the background instead."

// NoneRunning is said by the browser app's process, which has no session.
const NoneRunning = "No Factory is running here. /mach pull in Claude Code carries it on."

// NoSessionPull is pull's own reason for the same case: it names no other command, because the batch simply runs in
// the conversation.
const NoSessionPull = "MACH could not find this Claude Code session to tie a background Factory to it: the process list (ps) cannot be read " +
	"here, as under Claude Code's sandbox."

// RunningWords is one line about a supervisor that was already running when a pull or a start found it.
func RunningWords(r *Running, took bool) string {
	since := deref(r.Since)
	if since == "" {
		since = "earlier"
	}
	taken := ""
	if took {
		taken = " It has taken this batch."
	}
	if r.Lifetime == "session" {
		return "A Factory started from a Claude Code session is already running here (started " + since + ")." + taken +
			" It stops when that session ends; /mach factory start keeps it running in the background."
	}
	return "A Factory is already running here in the background (started " + since + ")." + taken + " /mach factory stop stops it."
}

// giveToSupervisor gives these tickets' slices in the line to the supervisor, whoever dispatched them: a person's
// decision released them. A ticket is kept where it is, with why, when a worker in a conversation holds a fresh claim
// on it, or when it is not from a slice (an engineer's own ticket, which the supervisor never runs).
func (f *Factory) giveToSupervisor(tickets []string) ([]string, []NotGiven) {
	given, kept := []string{}, []NotGiven{}
	if len(tickets) == 0 || f.Line == nil {
		return given, kept
	}
	_ = f.Line.Locked(f.ctx(), "activation", func(l Ledger) error {
		entries := map[string]LineSlice{}
		for _, s := range l.Slices() {
			if s.Dispatched {
				entries[s.TicketID] = s
			}
		}
		for _, ticket := range unique(tickets) {
			entry, ok := entries[ticket]
			if !ok {
				kept = append(kept, NotGiven{ticket, "it is an engineer's own ticket, which the Factory does not run: /mach " + ticket + " carries it on"})
				continue
			}
			if f.Needs.HeldByWorker != nil {
				if holder := f.Needs.HeldByWorker(f.ctx(), f.Project, ticket); holder != "" {
					kept = append(kept, NotGiven{ticket, holder + "; it is not given to the Factory while that worker has it. Say /mach " + ticket +
						" and MACH takes it over and builds it here"})
					continue
				}
			}
			if entry.Owner != Supervisor {
				l.SetOwner(entry.SliceID, Supervisor)
			}
			given = append(given, ticket)
		}
		return nil
	})
	return given, kept
}

// CarryOn wakes the live supervisor; with none live, starts one tied to this Claude Code session (start true, from a
// terminal), or, with start false (the browser app's process, which has no session), starts nothing. tickets are
// tickets a person's decision just released: only when a supervisor is running here or is about to be started do they
// become the supervisor's. It never fails for an ordinary reason (not on, turned off, paused, forbidden by the project,
// no session found): it answers "none" with the reason and what changes it.
func (f *Factory) CarryOn(tickets []string, start bool, startedBy string) *CarryOn {
	raw := f.readPolicy()
	reason := WhyNot(raw, f.effective(raw))
	lifted := ""
	if reason != "" && slices.Contains(personStarts, startedBy) && f.heldOnlyByMachineObserve(raw) {
		if lifted = f.liftMachineObserve(startedBy); lifted != "" {
			reason = ""
		}
	}
	if reason != "" {
		out := none(reason)
		if len(tickets) > 0 {
			out.Given, out.NotGiven = []string{}, []NotGiven{}
		}
		return out
	}
	if len(tickets) > 0 {
		willTake := f.Lease.Running() != nil || start && f.procs().SessionPid(f.ctx()) > 0
		given, kept := []string{}, []NotGiven{}
		if willTake {
			given, kept = f.giveToSupervisor(tickets)
		}
		if len(kept) > 0 && len(given) == 0 { // each stays where it is driven: no supervisor is started just for it
			return &CarryOn{Supervisor: "none", Given: given, NotGiven: kept, ObserveLifted: lifted}
		}
		out := f.CarryOn(nil, start, startedBy)
		out.Given, out.NotGiven = given, kept
		if lifted != "" {
			out.ObserveLifted = lifted
		}
		return out
	}
	_ = f.wakeNote("carry-on")
	if already := f.Lease.Running(); already != nil {
		pid := already.Pid
		return &CarryOn{Supervisor: "woken", Pid: &pid, AlreadyRunning: already, ObserveLifted: lifted}
	}
	if !start {
		return none(NoneRunning)
	}
	session := f.procs().SessionPid(f.ctx())
	if session == 0 {
		return none(NoSession)
	}
	pid, err := f.startSupervisor("session", session, startedBy)
	if err != nil {
		return none("MACH could not start the supervisor (" + err.Error() + "). /mach pull tries again; the work handed to the Factory waits for it.")
	}
	return &CarryOn{Supervisor: "started", Pid: &pid, Lifetime: "session", ObserveLifted: lifted}
}

func (f *Factory) startSupervisor(lifetime string, sessionPid int, startedBy string) (int, error) {
	program, err := f.Sys.Program()
	if err != nil {
		return 0, err
	}
	return f.Sys.StartSupervisor(program, f.Project, lifetime, sessionPid, startedBy, f.getenv, f.environ())
}

// startBackground: `factory start` after the authorization is written, a supervisor that outlives the session. One
// already running is not doubled: a background one is reported; a session one is made a background one in place
// (lifetime.json, which it and the runs it started read within a second).
func (f *Factory) startBackground(startedBy string) *CarryOn {
	if already := f.Lease.Running(); already != nil {
		pid := already.Pid
		if already.Lifetime == "session" {
			_ = policy.WritePrivate(f.local("lifetime.json"), map[string]string{"lifetime": "background", "by": startedBy, "at": stampZ(f.now())})
			_ = f.wakeNote("background")
			return &CarryOn{Supervisor: "converted", Pid: &pid, AlreadyRunning: already,
				InWords: "The Factory that was running with a Claude Code session now runs in the background: it no longer stops when that " +
					"session ends. /mach factory stop stops it."}
		}
		return &CarryOn{Supervisor: "already-running", Pid: &pid, AlreadyRunning: already, InWords: RunningWords(already, false)}
	}
	if f.agent().Status().Installed {
		return &CarryOn{Supervisor: "service", InWords: "The persistent service runs the Factory in the background. /mach factory stop stops it."}
	}
	pid, err := f.startSupervisor("background", 0, startedBy)
	if err != nil {
		return none("MACH could not start the supervisor (" + err.Error() + "). /mach factory start tries again.")
	}
	return &CarryOn{Supervisor: "started", Pid: &pid, Lifetime: "background",
		InWords: "The Factory runs in the background on this machine, also after Claude Code closes. /mach factory stop stops it."}
}

// ---- the person's switches ----

func (f *Factory) change(kind string, data map[string]any) error {
	line, err := f.requireLine()
	if err != nil {
		return err
	}
	return line.Locked(f.ctx(), "activation", func(l Ledger) error {
		line.Attribute(f.readPolicy().RunnerID, "engineer")
		emit(l, Event{}, kind, data)
		return nil
	})
}

func (f *Factory) enabledPolicy(action string) (policy.Policy, error) {
	p := f.readPolicy()
	if p.Source != policy.LocalFile || !p.Enabled {
		if turnedOffByAPerson(p) {
			return p, refusal.Newf("factory-off", "A person turned the Factory off on this machine, so there is nothing to %s.", action).Then(EnableCommand + " turns it back on.")
		}
		if p.Outdated {
			return p, refusal.New("consent-outdated", policy.OutdatedConsent).Then(EnableCommand + " turns it on again.")
		}
		return p, refusal.Newf("factory-off", "The Factory is off on this machine, so there is nothing to %s.", action).Then("/mach pull turns it on and hands it ready work.")
	}
	return p, nil
}

func (f *Factory) stillRunning() []string {
	out := []string{}
	if f.Line == nil {
		return out
	}
	if l, err := f.Line.Read(f.ctx()); err == nil {
		for _, rec := range f.live(l.Supervisor()) {
			out = append(out, rec.TicketID)
		}
	}
	return out
}

// Paused is what pause did.
type Paused struct {
	Paused       bool     `json:"paused"`
	StillRunning []string `json:"still_running"`
	Note         string   `json:"note"`
}

// Words says it.
func (p *Paused) Words() string { return p.Note }

// Pause: no new work is dispatched or started.
func (f *Factory) Pause() (*Paused, error) {
	p, err := f.enabledPolicy("pause")
	if err != nil {
		return nil, err
	}
	if !p.Paused {
		p.Paused = true
		if err := policy.Save(f.ctx(), f.Project, p.Record); err != nil {
			return nil, asRefusal(err)
		}
		if err := f.change("factory.paused", map[string]any{"by": "engineer"}); err != nil {
			return nil, err
		}
	}
	running := f.stillRunning()
	note := "Nothing new will be dispatched or started."
	if len(running) > 0 {
		note = "Nothing new will be dispatched or started. Work already running finishes its run and stops at its next gate."
	}
	return &Paused{Paused: true, StillRunning: running, Note: note + " " + ResumeCommand + " carries on."}, nil
}

// Resumed is what resume did.
type Resumed struct {
	Resumed                bool           `json:"resumed"`
	Why                    string         `json:"why,omitzero"`
	Failed                 []policy.Check `json:"failed,omitzero"`
	Retrying               []string       `json:"retrying"`
	StillWaitingForAPerson []string       `json:"still_waiting_for_a_person"`
	CarryOn
	Rest store.Rest `json:"-"`
}

// Words says it.
func (r *Resumed) Words() string {
	if !r.Resumed {
		return r.Why
	}
	said := "The Factory carries on."
	if r.CarryOn.WhyNot != nil {
		said += " " + *r.CarryOn.WhyNot
	}
	return said
}

// Resume checks readiness again, clears the tickets a person lets run again, and carries on.
func (f *Factory) Resume(retry []string, retryAll bool) (*Resumed, error) {
	p, err := f.enabledPolicy("resume")
	if err != nil {
		return nil, err
	}
	line, err := f.requireLine()
	if err != nil {
		return nil, err
	}
	merge := p.AllowMerge
	limits := map[string]*float64{}
	for k, v := range p.Limits {
		value := v
		limits[k] = &value
	}
	if bad := failed(f.checks(policy.Request{Autonomy: p.Autonomy, Limits: limits, AllowMerge: &merge}, false)); len(bad) > 0 {
		return &Resumed{Why: "Readiness was checked again and did not pass, so the Factory stays as it was: " + bad[0].Detail, Failed: bad,
			Retrying: []string{}, StillWaitingForAPerson: []string{}, CarryOn: CarryOn{Supervisor: "none"}}, nil
	}
	cleared := []string{}
	err = line.Locked(f.ctx(), "activation", func(l Ledger) error {
		s := l.Supervisor()
		wanted := retry
		if retryAll {
			wanted = sortedKeys(s.Parked)
		}
		for _, ticket := range wanted {
			if s.Parked[ticket] != nil {
				delete(s.Parked, ticket)
				delete(s.Attempts, ticket)
				cleared = append(cleared, ticket)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	wasPaused := p.Paused
	p.Paused = false
	if err := policy.Save(f.ctx(), f.Project, p.Record); err != nil {
		return nil, asRefusal(err)
	}
	if wasPaused || len(cleared) > 0 {
		if err := f.change("factory.resumed", map[string]any{"by": "engineer", "retrying": cleared}); err != nil {
			return nil, err
		}
	}
	started := f.CarryOn(nil, true, "resume")
	waiting := []string{}
	if l, err := line.Read(f.ctx()); err == nil {
		for _, t := range sortedKeys(l.Supervisor().Parked) {
			if !slices.Contains(cleared, t) {
				waiting = append(waiting, t)
			}
		}
	}
	return &Resumed{Resumed: true, Retrying: cleared, StillWaitingForAPerson: waiting, CarryOn: *started}, nil
}

// Disabled is what disable did.
type Disabled struct {
	Disabled                 bool      `json:"disabled"`
	WasEnabled               bool      `json:"was_enabled"`
	RecordedOff              bool      `json:"recorded_off"`
	Stopped                  []Stopped `json:"stopped"`
	StillRunning             []string  `json:"still_running"`
	GitHooksRemoved          []string  `json:"git_hooks_removed"`
	PersistentServiceRemoved bool      `json:"persistent_service_removed"`
	Note                     string    `json:"note"`
}

// Words says it.
func (d *Disabled) Words() string { return d.Note }

// Disable revokes automatic execution here, and it stays off: pull runs batches in the conversation until a person's
// start turns it back on.
func (f *Factory) Disable(stop bool) (*Disabled, error) {
	raw := f.readPolicy()
	stopped := []Stopped{}
	if stop && f.Line != nil {
		var err error
		if stopped, err = f.StopExecutions("", false); err != nil {
			return nil, err
		}
	}
	hooks := service.RemoveHooks(f.ctx(), f.Project)
	agent := f.agent().Remove(f.ctx())
	policy.ForgetPending(f.Project)
	wasEnabled := raw.Source == policy.LocalFile && raw.Enabled
	keptOff := true
	if raw.Source == policy.LocalFile {
		raw.Enabled, raw.Paused, raw.Persistent = false, false, false
		if err := policy.Save(f.ctx(), f.Project, raw.Record); err != nil {
			return nil, asRefusal(err)
		}
	} else {
		// No file, or one that cannot be used: a valid one saying off is written, so the person's word sticks here too.
		if isLink(policy.Path(f.Project)) {
			_ = os.Remove(policy.Path(f.Project)) // the link itself, never what it points to
		}
		branch := "main"
		if f.Line != nil {
			if b := f.Line.Integration(f.ctx()).Branch; b != "" {
				branch = b
			}
		}
		off, err := policy.Build(f.Sys.Policy, f.Project, policy.Request{Autonomy: "supervised"}, f.person(), claudePath(), branch, raw.RunnerID, f.now())
		if err == nil {
			off.Enabled, off.Paused, off.Persistent = false, false, false
			err = policy.Save(f.ctx(), f.Project, off)
		}
		keptOff = err == nil // tracked by Git, or the folder cannot be written: nothing here can turn the Factory on either
	}
	if wasEnabled && f.Line != nil {
		ids := []string{}
		for _, s := range stopped {
			ids = append(ids, s.ExecutionID)
		}
		_ = f.change("factory.disabled", map[string]any{"by": "engineer", "stopped": ids})
	}
	_ = policy.WritePrivate(f.local("wake"), map[string]string{"event": "disabled"}) // a running supervisor notices and exits
	running := f.stillRunning()
	note := "Automatic execution is revoked on this machine, and stays off: /mach pull runs batches in the conversation until " + EnableCommand + " turns it back on. "
	if len(running) > 0 {
		note += "Work already running finishes its run; nothing new starts."
	} else {
		note += "Nothing is running."
	}
	return &Disabled{Disabled: true, WasEnabled: wasEnabled, RecordedOff: keptOff, Stopped: stopped, StillRunning: running, GitHooksRemoved: hooks,
		PersistentServiceRemoved: agent, Note: note}, nil
}

// endSupervisor makes the running supervisor exit, whichever lifetime and whoever started it: a stop note it reads
// within a second, and, when it runs on this machine as `factory serve` for this project, a SIGTERM too.
func (f *Factory) endSupervisor() (*Running, bool) {
	running := f.Lease.Running()
	_ = policy.WritePrivate(f.local("stop"), map[string]string{"at": stampZ(f.now())})
	lease := f.Lease.Read()
	if running == nil || lease == nil || lease.Host != f.host() || lease.Pid == os.Getpid() {
		return running, false
	}
	command := f.Sys.Exec.CommandOf(f.ctx(), lease.Pid)
	if strings.Contains(command, "factory serve") && strings.Contains(command, f.Project) {
		return running, f.Sys.Exec.Terminate(lease.Pid) == nil
	}
	return running, false
}

// StopAnswer is what a stop did, as the Factory Floor reads it.
type StopAnswer struct {
	Stopped           []Stopped `json:"stopped"`
	SupervisorStopped bool      `json:"supervisor_stopped"`
	WasRunning        *Running  `json:"was_running"`
	Note              string    `json:"note"`
}

// Words says it.
func (s *StopAnswer) Words() string { return s.Note }

// Stop is the emergency stop, from any session or the browser app: running executions end now, and the Factory is not
// running afterwards. The authorization stays: the next pull or start starts it again. With only, just that execution
// ends and the supervisor goes on.
func (f *Factory) Stop(only string) (*StopAnswer, error) {
	stopped := []Stopped{}
	if f.Line != nil {
		var err error
		if stopped, err = f.StopExecutions(only, false); err != nil {
			return nil, err
		}
	} else if only != "" {
		return nil, notJoined("product intake (the Factory's intake line)")
	}
	if only != "" {
		return &StopAnswer{Stopped: stopped, Note: "That execution is stopped, and its ticket waits for a person while the Factory goes on with the rest: check it, then " +
			ResumeCommand + " --retry <ticket> lets it run again."}, nil
	}
	was, _ := f.endSupervisor()
	return &StopAnswer{Stopped: stopped, SupervisorStopped: was != nil, WasRunning: was,
		Note: "The Factory is stopped. Its work is paused where it was: /mach pull or /mach factory start starts the Factory again, " +
			"and it carries each ticket on from there (a run stopped while merging or cleaning up waits for a person)."}, nil
}
