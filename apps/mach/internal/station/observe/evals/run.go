package evals

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"mach/internal/gitx"
	"mach/internal/store"
)

const (
	clonePrefix    = "mach-eval-"
	confirmMinutes = 10
	minCaseUSD     = 1.0
	maxCaseUSD     = 500.0 // the supervisor's own per-execution maximum
	stopBefore     = "review"
)

// minutes bounds: default, lowest, highest, as the supervisor bounds one execution.
var minutesDefault, minutesLow, minutesHigh = 120, 5, 720

var plannedStages = []string{"planned", "building", "built", "verified", "awaiting-human", "approved", "pr-open", "merged"}

var identity = [][2]string{{"user.name", "MACH eval"}, {"user.email", "mach-eval@localhost.invalid"}, {"commit.gpgsign", "false"}}

// CaseResult is one case of a run, in run.json. A value not recorded is nil.
type CaseResult struct {
	CaseID           string         `json:"case_id"`
	BaseCommit       *string        `json:"base_commit,omitzero"`
	TicketID         *string        `json:"ticket_id"`
	ExecutionID      *string        `json:"execution_id"`
	SessionID        *string        `json:"session_id"`
	Planned          *bool          `json:"planned"`
	Built            *bool          `json:"built"`
	Verdict          *string        `json:"verdict"`
	Rounds           *int           `json:"rounds"`
	Deviations       *int           `json:"deviations"`
	DeviationTypes   *[]string      `json:"deviation_types"`
	Stage            *string        `json:"stage"`
	Seconds          *int           `json:"seconds"`
	CostUSD          *float64       `json:"cost_usd"`
	How              *string        `json:"how"`
	RefusedTools     []string       `json:"refused_tools"`
	NotRun           *string        `json:"not_run"`
	SpendingLimitUSD *float64       `json:"spending_limit_usd,omitzero"`
	MustPass         bool           `json:"must_pass"`
	Kept             string         `json:"kept,omitzero"`
	provenance       jsontext.Value // carried to the run record, not kept per case
	Rest             store.Rest     `json:"-"`
}

// Outcome is one word for a case's result. Only a recorded PASS verdict is a pass; anything missing is never one.
func (r CaseResult) Outcome() string {
	switch {
	case r.NotRun != nil && *r.NotRun != "":
		return "not run"
	case val(r.Verdict) == "PASS":
		return "passed"
	case val(r.Verdict) == "FAIL_WITH_EVIDENCE":
		return "verification failed"
	case val(r.Verdict) == "INCOMPLETE_EVIDENCE":
		return "evidence incomplete"
	case r.Built != nil && *r.Built:
		return "built, not verified"
	case r.Planned != nil && *r.Planned:
		return "planned, not built"
	case r.Planned != nil:
		return "not planned"
	}
	return "not recorded"
}

// RunFile is run.json.
type RunFile struct {
	Schema           int            `json:"schema"`
	RunID            string         `json:"run_id"`
	StartedAt        string         `json:"started_at"`
	EndedAt          *string        `json:"ended_at"`
	By               string         `json:"by"`
	BudgetUSD        float64        `json:"budget_usd"`
	PerCaseUSD       float64        `json:"per_case_usd"`
	MaxMinutes       int            `json:"max_minutes"`
	Configuration    *Configuration `json:"configuration"`
	Provenance       jsontext.Value `json:"provenance"`
	Cases            []CaseResult   `json:"cases"`
	StoppedEarly     *string        `json:"stopped_early"`
	Kept             []string       `json:"kept"`
	Replay           string         `json:"replay"`
	SpentUSDRecorded *float64       `json:"spent_usd_recorded,omitzero"`
	CasesWithoutCost *int           `json:"cases_without_cost,omitzero"`
	Rest             store.Rest     `json:"-"`
}

func (e *Evals) runIDs() []string {
	entries, _ := os.ReadDir(e.runsDir())
	var ids []string
	for _, d := range entries {
		if d.IsDir() && runIDRE.MatchString(d.Name()) {
			ids = append(ids, d.Name())
		}
	}
	sort.Strings(ids)
	return ids
}

// Run reads one run.
func (e *Evals) Run(id string) (*RunFile, error) {
	if !runIDRE.MatchString(id) {
		return nil, failed("'%s' is not a run ID (eval-YYYYMMDDTHHMMSSZ-xxxx).", id)
	}
	var r RunFile
	if err := store.Read(filepath.Join(e.runsDir(), id, "run.json"), &r); err != nil || r.Schema != RunSchema {
		return nil, failed("There is no readable eval run '%s'.", id)
	}
	return &r, nil
}

func (e *Evals) lastRun() *RunFile {
	ids := e.runIDs()
	for i := len(ids) - 1; i >= 0; i-- {
		if r, err := e.Run(ids[i]); err == nil && r.EndedAt != nil {
			return r
		}
	}
	return nil
}

// Pending is the plan waiting for a person's yes: its code, when it expires, and the plan.
type Pending struct {
	Code      string     `json:"code"`
	ExpiresAt string     `json:"expires_at"`
	Plan      Plan       `json:"plan"`
	Rest      store.Rest `json:"-"`
}

func (e *Evals) pendingPath() string { return filepath.Join(e.runsDir(), "pending.json") }

// StatusAnswer is the suite, the last run, and what changed in the configuration since.
type StatusAnswer struct {
	Cases               CaseCounts    `json:"cases"`
	Collectable         []string      `json:"collectable"`
	Configuration       ConfigSummary `json:"configuration"`
	LastRun             *LastRun      `json:"last_run"`
	ChangedSinceLastRun *Changes      `json:"changed_since_last_run"`
	Evaluated           bool          `json:"evaluated"`
	PlannedRunWaiting   *Waiting      `json:"planned_run_waiting"`
	Next                string        `json:"next"`
	StartsNothing       bool          `json:"starts_nothing"`
}

type CaseCounts struct {
	Total    int            `json:"total"`
	MustPass int            `json:"must_pass"`
	Runnable int            `json:"runnable"`
	ByKind   map[string]int `json:"by_kind"`
}

type ConfigSummary struct {
	Digest  string       `json:"digest"`
	Install string       `json:"install"`
	Source  ConfigSource `json:"source"`
}

type LastRun struct {
	RunID               string  `json:"run_id"`
	EndedAt             *string `json:"ended_at"`
	ConfigurationDigest string  `json:"configuration_digest"`
	Cases               int     `json:"cases"`
	Passed              int     `json:"passed"`
}

type Waiting struct {
	ExpiresAt string `json:"expires_at"`
	Cases     int    `json:"cases"`
}

func (s *StatusAnswer) Words() string {
	return fmt.Sprintf("%d case(s), %d must pass. Configuration %s. %s", s.Cases.Total, s.Cases.MustPass, s.Configuration.Digest[:min(12, len(s.Configuration.Digest))], s.Next)
}

// Status reads the suite and the runs; it starts nothing.
func (e *Evals) Status(ctx context.Context, ticket string) (*StatusAnswer, error) {
	out := &StatusAnswer{Cases: CaseCounts{ByKind: map[string]int{}}, Collectable: []string{}, StartsNothing: true}
	known := map[string]bool{}
	for _, id := range e.CaseIDs() {
		c := e.caseOrNil(id)
		if c == nil {
			continue
		}
		out.Cases.Total++
		out.Cases.ByKind[c.Kind]++
		if c.MustPass {
			out.Cases.MustPass++
		}
		if c.BaseCommit != nil {
			out.Cases.Runnable++
		}
		if c.Source.TicketID != nil {
			known[*c.Source.TicketID] = true
		}
	}
	collectable := map[string]bool{}
	for _, r := range e.runsLog() {
		if o, _ := r.str("outcome"); o == "merged" && !known[r.TicketID] {
			collectable[r.TicketID] = true
		}
	}
	out.Collectable = sortedKeys(collectable)
	current, err := e.Configure(ctx, ticket)
	if err != nil {
		return nil, err
	}
	out.Configuration = ConfigSummary{current.Digest, current.Install, current.Source}
	last := e.lastRun()
	if last != nil {
		out.ChangedSinceLastRun = ChangesOf(last.Configuration, current)
		lr := &LastRun{RunID: last.RunID, EndedAt: last.EndedAt, Cases: len(last.Cases)}
		if last.Configuration != nil {
			lr.ConfigurationDigest = last.Configuration.Digest
		}
		for _, c := range last.Cases {
			if c.Outcome() == "passed" {
				lr.Passed++
			}
		}
		out.LastRun = lr
		out.Evaluated = lr.ConfigurationDigest == current.Digest
	}
	var pending Pending
	if found, _ := store.ReadOr(e.pendingPath(), &pending); found {
		if t, ok := store.Time(pending.ExpiresAt); ok && t.After(e.Env.Now()) {
			out.PlannedRunWaiting = &Waiting{pending.ExpiresAt, len(pending.Plan.WillRun)}
		}
	}
	switch {
	case out.Cases.Total == 0:
		out.Next = "There are no cases yet. Collect them from merged tickets' archives (mach observe eval collect)."
	case out.Evaluated:
		out.Next = "The configuration is the one the last run used; nothing has changed since it was evaluated."
	case last == nil:
		out.Next = "No eval run has been made. A run is a person's decision: plan one with mach observe eval run --plan --budget <USD>."
	default:
		out.Next = "The configuration changed since the last run. A new run is a person's decision: plan one with mach observe eval run --plan --budget <USD>."
	}
	return out, nil
}

// Plan is what a run would do: which cases, its ceiling, the boundary each case runs inside.
type Plan struct {
	WillRun            []Planned     `json:"will_run"`
	NotRunnable        []Blocked     `json:"not_runnable"`
	BudgetUSD          float64       `json:"budget_usd"`
	PerCaseUSD         float64       `json:"per_case_usd"`
	CeilingUSD         float64       `json:"ceiling_usd"`
	MaxMinutesPerCase  int           `json:"max_minutes_per_case"`
	TimeCeilingMinutes int           `json:"time_ceiling_minutes"`
	Configuration      ConfigSummary `json:"configuration"`
	Ticket             *string       `json:"ticket"`
	Boundary           Boundary      `json:"boundary"`
	Confinement        []string      `json:"confinement"`
	ExecutionRisk      []string      `json:"execution_risk"`
	Rest               store.Rest    `json:"-"`
}

type Planned struct {
	CaseID     string `json:"case_id"`
	BaseCommit string `json:"base_commit"`
	MustPass   bool   `json:"must_pass"`
	Kind       string `json:"kind"`
}

type Blocked struct {
	CaseID string `json:"case_id"`
	Why    string `json:"why"`
}

type Boundary struct {
	How                     string   `json:"how"`
	PermissionMode          string   `json:"permission_mode"`
	PermissionPrompts       string   `json:"permission_prompts"`
	Restricted              bool     `json:"restricted"`
	MCPServers              string   `json:"mcp_servers"`
	Tools                   []string `json:"tools"`
	SpendingLimitUSDPerCase float64  `json:"spending_limit_usd_per_case"`
	MinutesPerCase          int      `json:"minutes_per_case"`
	MachineAuthorization    string   `json:"machine_authorization"`
}

// Planning is the answer to run --plan: the plan, and the code a person's yes is given with.
type Planning struct {
	Plan
	SpendsNothing bool   `json:"spends_nothing"`
	ConfirmWith   string `json:"confirm_with"`
	ExpiresAt     string `json:"expires_at"`
	ToRun         string `json:"to_run"`
}

func (p *Planning) Words() string {
	return fmt.Sprintf("%d case(s) would run, at most %s US dollars. Nothing is spent until a person says yes.\n%s\nConfirm with: %s",
		len(p.WillRun), strconv.FormatFloat(p.CeilingUSD, 'f', -1, 64), strings.Join(p.ExecutionRisk, " "), p.ConfirmWith)
}

// PlanRequest is run --plan's flags.
type PlanRequest struct {
	Budget     float64
	Cases      []string
	Limit      int // 0 for none
	Ticket     string
	MaxMinutes int // 0 for the default
}

func roundTo(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}

func (e *Evals) selectCases(chosen []string, limit int) ([]*Case, []Blocked, error) {
	ids := e.CaseIDs()
	var unknown []string
	for _, c := range chosen {
		if !contains(ids, c) {
			unknown = append(unknown, c)
		}
	}
	if len(unknown) > 0 {
		return nil, nil, failed("No such case: %s. mach observe eval status lists the cases.", strings.Join(unknown[:min(5, len(unknown))], ", "))
	}
	if len(chosen) > 0 {
		seen := map[string]bool{}
		ids = nil
		for _, c := range chosen {
			if !seen[c] {
				seen[c] = true
				ids = append(ids, c)
			}
		}
	}
	var runnable []*Case
	blocked := []Blocked{}
	for _, id := range ids {
		c, err := e.Case(id)
		if err != nil {
			return nil, nil, err
		}
		if c.BaseCommit == nil {
			blocked = append(blocked, Blocked{id, "no base commit is recorded, so there is nothing to start from"})
			continue
		}
		runnable = append(runnable, c)
	}
	sort.SliceStable(runnable, func(i, j int) bool {
		if runnable[i].MustPass != runnable[j].MustPass {
			return runnable[i].MustPass
		}
		return runnable[i].CaseID < runnable[j].CaseID
	})
	if limit < 0 {
		return nil, nil, failed("--limit must be at least 1.")
	}
	if limit > 0 && len(runnable) > limit {
		runnable = runnable[:limit]
	}
	return runnable, blocked, nil
}

// Plan shows what a run would do and its ceiling, and keeps it for a person's yes; it spends nothing.
func (e *Evals) Plan(ctx context.Context, q PlanRequest) (*Planning, error) {
	if err := e.personOnly("An eval run"); err != nil {
		return nil, err
	}
	if q.Budget <= 0 || math.IsNaN(q.Budget) || math.IsInf(q.Budget, 0) {
		return nil, failed("An eval run needs an explicit budget: --budget <US dollars> for the whole run.")
	}
	minutes := q.MaxMinutes
	if minutes == 0 {
		minutes = minutesDefault
	}
	if minutes < minutesLow || minutes > minutesHigh {
		return nil, failed("--max-minutes must be from %d to %d.", minutesLow, minutesHigh)
	}
	cases, blocked, err := e.selectCases(q.Cases, q.Limit)
	if err != nil {
		return nil, err
	}
	if len(cases) == 0 {
		var why []string
		for _, b := range blocked[:min(5, len(blocked))] {
			why = append(why, b.CaseID+": "+b.Why)
		}
		if len(why) == 0 {
			why = []string{"there are no cases. Collect them first (mach observe eval collect)"}
		}
		return nil, failed("No case can run: %s.", strings.Join(why, "; "))
	}
	share := roundTo(min(q.Budget/float64(len(cases)), maxCaseUSD), 2)
	if share < minCaseUSD {
		return nil, failed("A budget of %s US dollars over %d case(s) is less than %s per case. Raise it or run fewer cases (--limit).",
			strconv.FormatFloat(q.Budget, 'f', -1, 64), len(cases), strconv.FormatFloat(minCaseUSD, 'f', -1, 64))
	}
	if e.Needs.DefaultTools == nil || e.Needs.ExecutionRisk == nil {
		return nil, notJoined("the Factory's execution policy")
	}
	config, err := e.Configure(ctx, q.Ticket)
	if err != nil {
		return nil, err
	}
	tools := e.Needs.DefaultTools()
	p := Plan{NotRunnable: blocked, BudgetUSD: q.Budget, PerCaseUSD: share, CeilingUSD: roundTo(min(q.Budget, share*float64(len(cases))), 2),
		MaxMinutesPerCase: minutes, TimeCeilingMinutes: minutes * len(cases),
		Configuration: ConfigSummary{config.Digest, config.Install, config.Source},
		Boundary: Boundary{How: "the supervisor's executor: one claude -p per case, the belt workflow stopped before review",
			PermissionMode: "default", PermissionPrompts: "none (refused, never asked)", Restricted: true, MCPServers: "none",
			Tools: tools, SpendingLimitUSDPerCase: share, MinutesPerCase: minutes,
			MachineAuthorization: "not read: the Factory's machine-local policy file is never used, and nothing is enabled"},
		Confinement: []string{
			"Each case runs in a new throwaway clone under the system's temporary folder, never in this project's folder.",
			"The clone is filled by one git fetch from this folder; it has no remote, and git's transports are switched off in it afterwards (protocol.allow never), so nothing can be pushed or fetched.",
			"The clone's tickets use the local Markdown queue, its merge mode is manual and the supervisor and notifications are off in it; the replay stops before review, so nothing is reviewed or merged.",
			"The clone is removed when the case ends, unless --keep is given.",
		},
		ExecutionRisk: e.Needs.ExecutionRisk(tools)}
	if q.Ticket != "" {
		p.Ticket = &q.Ticket
	}
	for _, c := range cases {
		p.WillRun = append(p.WillRun, Planned{c.CaseID, *c.BaseCommit, c.MustPass, c.Kind})
	}
	code := make([]byte, 3)
	if _, err := rand.Read(code); err != nil {
		return nil, err
	}
	pending := Pending{Code: hex.EncodeToString(code), ExpiresAt: e.stamp(e.Env.Now().Add(confirmMinutes * time.Minute)), Plan: p}
	if err := store.Write(e.pendingPath(), &pending); err != nil {
		return nil, err
	}
	return &Planning{Plan: p, SpendsNothing: true, ConfirmWith: pending.Code, ExpiresAt: pending.ExpiresAt,
		ToRun: fmt.Sprintf("Only after the person has read this, including execution_risk, and said yes: mach observe eval run --confirm <code> "+
			"--accept-execution-risk. The code is used once and expires in %d minutes.", confirmMinutes)}, nil
}

func (e *Evals) takePending(code string) (*Plan, error) {
	var pending Pending
	found, err := store.ReadOr(e.pendingPath(), &pending)
	if !found || err != nil {
		return nil, failed("No planned run is waiting for a yes. Plan one first: mach observe eval run --plan --budget <USD>.")
	}
	if t, ok := store.Time(pending.ExpiresAt); !ok || e.Env.Now().After(t) {
		_ = os.Remove(e.pendingPath())
		return nil, failed("That plan has expired. Plan the run again and read what it shows.")
	}
	if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(code)), []byte(pending.Code)) != 1 {
		return nil, failed("That is not the code of the planned run. Nothing was run.")
	}
	_ = os.Remove(e.pendingPath())
	return &pending.Plan, nil
}

// RunRequest is run --confirm's flags.
type RunRequest struct {
	Code       string
	AcceptRisk bool
	Keep       bool
	Path       string // PATH, where claude is looked for
}

// RunAnswer is what a run did.
type RunAnswer struct {
	RunID            string        `json:"run_id"`
	Run              string        `json:"run"`
	Cases            []CaseSummary `json:"cases"`
	Passed           int           `json:"passed"`
	Of               int           `json:"of"`
	SpentUSDRecorded *float64      `json:"spent_usd_recorded"`
	StoppedEarly     *string       `json:"stopped_early"`
	Kept             []string      `json:"kept"`
	Next             string        `json:"next"`
}

type CaseSummary struct {
	CaseID   string   `json:"case_id"`
	Outcome  string   `json:"outcome"`
	MustPass bool     `json:"must_pass"`
	CostUSD  *float64 `json:"cost_usd"`
	Seconds  *int     `json:"seconds"`
	NotRun   *string  `json:"not_run"`
}

func (r *RunAnswer) Words() string {
	return fmt.Sprintf("Run %s: %d of %d passed. %s", r.RunID, r.Passed, r.Of, r.Next)
}

func summaryOf(c CaseResult) CaseSummary {
	return CaseSummary{c.CaseID, c.Outcome(), c.MustPass, c.CostUSD, c.Seconds, c.NotRun}
}

func lookPath(name, pathList string) string {
	for _, dir := range filepath.SplitList(pathList) {
		if dir == "" {
			continue
		}
		p := filepath.Join(dir, name)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

// RunConfirmed runs exactly what the plan named, on a person's yes.
func (e *Evals) RunConfirmed(ctx context.Context, q RunRequest) (*RunAnswer, error) {
	if err := e.personOnly("An eval run"); err != nil {
		return nil, err
	}
	if !q.AcceptRisk {
		return nil, failed("An eval run starts model executions with no operating-system sandbox. Add --accept-execution-risk only " +
			"when the person has read the plan's execution_risk and accepts it.")
	}
	if e.Needs.DefaultTools == nil || e.Needs.MissingFlags == nil || e.Needs.Seed == nil || e.Needs.Execute == nil {
		return nil, notJoined("the Factory's executor")
	}
	plan, err := e.takePending(q.Code)
	if err != nil {
		return nil, err
	}
	config, err := e.Configure(ctx, val(plan.Ticket))
	if err != nil {
		return nil, err
	}
	if config.Digest != plan.Configuration.Digest {
		return nil, failed("The configuration changed since the run was planned, so it is not the one the person agreed to. Plan it again.")
	}
	if strings.Join(plan.Boundary.Tools, "\n") != strings.Join(e.Needs.DefaultTools(), "\n") {
		return nil, failed("The tool list is not the one the plan showed. Plan the run again.")
	}
	claude := lookPath("claude", q.Path)
	if claude == "" {
		return nil, failed("Claude Code (the 'claude' command) is not on the PATH.")
	}
	missing, problem := e.Needs.MissingFlags(ctx, claude, e.Project)
	if problem != "" || len(missing) > 0 {
		if problem == "" {
			problem = "This Claude Code lacks " + strings.Join(missing, ", ") + ", which the execution boundary depends on. Nothing was run."
		}
		return nil, failed("%s", problem)
	}
	lock := filepath.Join(e.runsDir(), ".running")
	if err := os.MkdirAll(e.runsDir(), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil, failed("Another eval run is under way in this project (.factory/evals/runs/.running). One at a time.")
	}
	if err != nil {
		return nil, err
	}
	fmt.Fprint(f, os.Getpid())
	f.Close()
	defer os.Remove(lock)

	suffix := make([]byte, 2)
	_, _ = rand.Read(suffix)
	now := e.Env.Now().UTC()
	runID := "eval-" + now.Format("20060102T150405Z") + "-" + hex.EncodeToString(suffix)
	record := &RunFile{Schema: RunSchema, RunID: runID, StartedAt: e.stamp(now), By: "a person's explicit command, confirmed with a code",
		BudgetUSD: plan.BudgetUSD, PerCaseUSD: plan.PerCaseUSD, MaxMinutes: plan.MaxMinutesPerCase, Configuration: config,
		Provenance: jsontext.Value("null"), Cases: []CaseResult{}, Kept: []string{},
		Replay: "from planning through verification; stopped before " + stopBefore}
	path := filepath.Join(e.runsDir(), runID, "run.json")
	if err := store.Write(path, record); err != nil {
		return nil, err
	}
	finish := func() error {
		record.EndedAt = ptr(e.stamp(e.Env.Now()))
		var spent float64
		var any bool
		without := 0
		for _, c := range record.Cases {
			if c.ExecutionID == nil {
				continue
			}
			if c.CostUSD != nil {
				spent, any = spent+*c.CostUSD, true
			} else {
				without++
			}
		}
		if any {
			record.SpentUSDRecorded = ptr(roundTo(spent, 6))
		}
		record.CasesWithoutCost = &without
		return store.Write(path, record)
	}
	spent := 0.0
	for _, item := range plan.WillRun {
		left := roundTo(plan.BudgetUSD-spent, 2)
		if left < minCaseUSD {
			record.Cases = append(record.Cases, CaseResult{CaseID: item.CaseID, MustPass: item.MustPass, NotRun: ptr("the run's budget was spent")})
			record.StoppedEarly = ptr("budget spent")
			continue
		}
		limit := roundTo(min(plan.PerCaseUSD, left), 2)
		c := e.caseOrNil(item.CaseID)
		if c == nil || val(c.BaseCommit) != item.BaseCommit {
			record.Cases = append(record.Cases, CaseResult{CaseID: item.CaseID, MustPass: item.MustPass,
				NotRun: ptr("the case was removed or changed after the run was planned")})
			_ = store.Write(path, record)
			continue
		}
		result := e.replay(ctx, c, plan, limit, claude, q.Keep)
		result.MustPass = item.MustPass
		if len(record.Provenance) == 0 || record.Provenance.Kind() == 'n' {
			if len(result.provenance) > 0 {
				record.Provenance = result.provenance
			}
		}
		if result.Kept != "" {
			record.Kept = append(record.Kept, result.Kept)
		}
		record.Cases = append(record.Cases, result)
		switch {
		case result.CostUSD != nil:
			spent += *result.CostUSD
		case result.ExecutionID != nil:
			spent += limit // an unrecorded cost counts as its whole limit
		}
		if err := store.Write(path, record); err != nil {
			return nil, err
		}
	}
	if err := finish(); err != nil {
		return nil, err
	}
	out := &RunAnswer{RunID: runID, Run: filepath.ToSlash(filepath.Join(".factory", "evals", "runs", runID, "run.json")), Cases: []CaseSummary{},
		Of: len(record.Cases), SpentUSDRecorded: record.SpentUSDRecorded, StoppedEarly: record.StoppedEarly, Kept: record.Kept,
		Next: "Compare it with an earlier run: mach observe eval compare <earlier-run> " + runID}
	for _, c := range record.Cases {
		out.Cases = append(out.Cases, summaryOf(c))
		if c.Outcome() == "passed" {
			out.Passed++
		}
	}
	return out, nil
}

var branchRE = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,100}$`)

// makeClone is a new folder under the system's temporary folder, outside the project, holding a repository fetched
// from it at base, with no remote and git's transports switched off.
func (e *Evals) makeClone(ctx context.Context, base string) (holder, clone string, err error) {
	holder, err = os.MkdirTemp(e.TempDir, clonePrefix)
	if err != nil {
		return "", "", err
	}
	if h, err := filepath.EvalSymlinks(holder); err == nil {
		holder = h
	}
	clone = filepath.Join(holder, "project")
	fail := func(err error) (string, string, error) {
		_ = os.RemoveAll(holder)
		return "", "", err
	}
	if inside(holder, e.Project) || inside(e.Project, holder) {
		return fail(failed("The temporary folder is inside the project (or the other way round); a replay never runs there."))
	}
	if err := os.Mkdir(clone, 0o755); err != nil {
		return fail(err)
	}
	branch := gitx.At(e.Project).Branch(ctx)
	if !branchRE.MatchString(branch) || strings.Contains(branch, "..") {
		branch = "main"
	}
	g := gitx.At(clone)
	steps := [][]string{{"init", "-q", "--template=", "-b", branch}}
	for _, kv := range identity {
		steps = append(steps, []string{"config", kv[0], kv[1]})
	}
	steps = append(steps, []string{"fetch", "-q", "--no-tags", e.Project, "+refs/heads/*:refs/eval-source/heads/*", "+refs/remotes/*:refs/eval-source/remotes/*"},
		[]string{"config", "protocol.allow", "never"}) // no transport at all from here on: nothing is fetched or pushed
	for _, s := range steps {
		if err := g.Do(ctx, s...); err != nil {
			return fail(failed("git %s failed in the replay's clone: %v", s[0], err))
		}
	}
	if !g.Has(ctx, "cat-file", "-e", base+"^{commit}") {
		return fail(failed("The base commit %s is not on any branch of this repository any more.", base[:min(12, len(base))]))
	}
	if err := g.Do(ctx, "checkout", "-q", "-B", branch, base); err != nil {
		return fail(failed("git checkout failed in the replay's clone: %v", err))
	}
	refs, _ := g.Lines(ctx, "for-each-ref", "--format=%(refname)", "refs/eval-source/")
	for _, r := range refs {
		_ = g.Do(ctx, "update-ref", "-d", r)
	}
	if remotes, _ := g.Out(ctx, "remote"); remotes != "" {
		return fail(failed("The clone has a remote; a replay never runs with one."))
	}
	return holder, clone, nil
}

// overlay lays the configuration under test over the case's base commit, with the eval's own safety settings, and
// commits it.
func (e *Evals) overlay(ctx context.Context, clone string, plan *Plan) error {
	dir, err := os.MkdirTemp(e.TempDir, clonePrefix+"conf-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if _, err := e.materialize(ctx, val(plan.Ticket), dir); err != nil {
		return err
	}
	for _, name := range RuleFiles {
		data, err := os.ReadFile(filepath.Join(dir, name))
		target := filepath.Join(clone, name)
		if err == nil {
			if err := store.WriteFile(target, data, 0o644); err != nil {
				return err
			}
		} else {
			_ = os.Remove(target)
		}
	}
	for _, name := range workingTreeFiles(clone) {
		_ = os.Remove(filepath.Join(clone, filepath.FromSlash(name)))
	}
	_ = filepath.WalkDir(filepath.Join(dir, ".claude"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		data, rerr := os.ReadFile(p)
		if rerr == nil {
			_ = store.WriteFile(filepath.Join(clone, rel), data, 0o644)
		}
		return nil
	})
	settings, _ := os.ReadFile(filepath.Join(dir, ".factory", "config.json"))
	if manifest, err := os.ReadFile(filepath.Join(dir, ".factory", ".mach-manifest.json")); err == nil {
		if err := store.WriteFile(filepath.Join(clone, ".factory", ".mach-manifest.json"), manifest, 0o644); err != nil {
			return err
		}
	}
	safe, err := evalSettings(settings)
	if err != nil {
		return err
	}
	if err := store.WriteFile(filepath.Join(clone, ".factory", "config.json"), append(safe, '\n'), 0o644); err != nil {
		return err
	}
	g := gitx.At(clone)
	for _, name := range append(append([]string(nil), RuleFiles...), ".claude", ".factory/config.json") {
		if !g.Has(ctx, "check-ignore", "-q", name) {
			_, _ = g.Run(ctx, "add", "-A", "--", name)
		}
	}
	if !g.Has(ctx, "diff", "--cached", "--quiet") {
		if err := g.Do(ctx, "commit", "-q", "-m", "MACH eval: the configuration under test"); err != nil {
			return failed("The configuration under test could not be committed in the clone: %v", err)
		}
	}
	return nil
}

func (e *Evals) replay(ctx context.Context, c *Case, plan *Plan, limit float64, claude string, keep bool) (r CaseResult) {
	r = CaseResult{CaseID: c.CaseID, BaseCommit: c.BaseCommit, RefusedTools: []string{}, SpendingLimitUSD: &limit}
	holder, clone, err := e.makeClone(ctx, *c.BaseCommit)
	if err != nil {
		r.NotRun = ptr(message(err))
		return r
	}
	defer func() {
		if keep {
			r.Kept = holder
		} else {
			e.removeClone(holder)
		}
	}()
	if err := e.overlay(ctx, clone, plan); err != nil {
		r.NotRun = ptr("the replay could not be prepared: " + message(err))
		return r
	}
	ticket, problem := e.Needs.Seed(ctx, clone, c, filepath.Join(e.casesDir(), c.CaseID))
	if ticket != "" {
		r.TicketID = &ticket
	}
	if problem != "" {
		r.NotRun, r.Planned, r.Built = &problem, ptr(false), ptr(false)
		return r
	}
	done, err := e.Needs.Execute(ctx, Execution{Clone: clone, Ticket: ticket, CaseID: c.CaseID, Claude: claude, Tools: plan.Boundary.Tools,
		LimitUSD: limit, Minutes: plan.MaxMinutesPerCase, Until: stopBefore})
	if done.ExecutionID != "" {
		r.ExecutionID = &done.ExecutionID
	}
	if done.SessionID != "" {
		r.SessionID = &done.SessionID
	}
	r.provenance = done.Provenance
	if err != nil {
		r.NotRun = ptr("the replay could not be run: " + message(err))
		return r
	}
	r.How, r.CostUSD, r.Seconds = done.How, done.CostUSD, done.Seconds
	if done.RefusedTools != nil {
		r.RefusedTools = done.RefusedTools
	}
	cellFacts(clone, ticket, &r)
	return r
}

func message(err error) string {
	if rf, ok := asRefusal(err); ok {
		return rf
	}
	return err.Error()
}

// cellFacts is what the replay's ticket records, read from the stations' own files. A value a file does not hold stays
// nil.
func cellFacts(clone, ticket string, r *CaseResult) {
	dir := store.In(clone).Ticket(ticket)
	var cell struct {
		Stage jsontext.Value `json:"stage"`
	}
	if err := store.Read(filepath.Join(dir, "cell.json"), &cell); err != nil {
		return
	}
	var stage string
	if cell.Stage.Kind() == '"' && unmarshal(cell.Stage, &stage) == nil {
		r.Stage = &stage
	}
	_, err := os.Stat(filepath.Join(dir, "plan.md"))
	r.Planned = ptr(err == nil && contains(plannedStages, stage))
	var report struct {
		Status     string            `json:"status"`
		ReviewLoop jsontext.Value    `json:"review_loop"`
		Deviations *[]jsontext.Value `json:"deviations"`
	}
	found := store.Read(filepath.Join(dir, "build-report.json"), &report) == nil
	r.Built = ptr(found && report.Status == "BUILT")
	if found {
		var loop float64
		if report.ReviewLoop.Kind() == '0' && unmarshal(report.ReviewLoop, &loop) == nil && loop == math.Trunc(loop) {
			r.Rounds = ptr(int(loop) + 1)
		}
		if report.Deviations != nil {
			r.Deviations = ptr(len(*report.Deviations))
			types := map[string]bool{}
			for _, d := range *report.Deviations {
				var dev struct {
					Type string `json:"type"`
				}
				if d.Kind() == '{' && unmarshal(d, &dev) == nil {
					types[cutRunes(dev.Type, 60)] = true
				}
			}
			r.DeviationTypes = ptr(sortedKeys(types))
		}
	}
	var summary struct {
		Status string `json:"status"`
	}
	if store.Read(filepath.Join(dir, "evidence", "summary.json"), &summary) == nil && contains(verdicts, summary.Status) {
		r.Verdict = &summary.Status
	}
}

// removeClone removes a replay's folder: only one this package made, under the temporary folder.
func (e *Evals) removeClone(holder string) {
	if strings.HasPrefix(filepath.Base(holder), clonePrefix) && inside(holder, e.TempDir) && !inside(e.TempDir, holder) {
		_ = os.RemoveAll(holder)
	}
}
