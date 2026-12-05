package evals

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"mach/internal/refusal"
	"mach/internal/store"
)

func unmarshal(v jsontext.Value, into any) error { return json.Unmarshal(v, into) }

func asRefusal(err error) (string, bool) {
	if r, ok := refusal.As(err); ok {
		return r.Message, true
	}
	return "", false
}

// Totals is one run's results in numbers. Costs and times are as recorded, never estimated.
type Totals struct {
	Passed           int      `json:"passed"`
	Of               int      `json:"of"`
	Rate             *float64 `json:"rate"`
	CostUSDRecorded  *float64 `json:"cost_usd_recorded"`
	CasesWithoutCost int      `json:"cases_without_cost"`
	SecondsRecorded  *int     `json:"seconds_recorded"`
	CasesWithoutTime int      `json:"cases_without_time"`
}

func totals(r *RunFile) Totals {
	t := Totals{Of: len(r.Cases)}
	var cost float64
	var costs, secs bool
	var seconds int
	for _, c := range r.Cases {
		if c.Outcome() == "passed" {
			t.Passed++
		}
		if c.CostUSD != nil {
			cost, costs = cost+*c.CostUSD, true
		} else {
			t.CasesWithoutCost++
		}
		if c.Seconds != nil {
			seconds, secs = seconds+*c.Seconds, true
		} else {
			t.CasesWithoutTime++
		}
	}
	if t.Of > 0 {
		t.Rate = ptr(roundTo(float64(t.Passed)/float64(t.Of), 4))
	}
	if costs {
		t.CostUSDRecorded = ptr(roundTo(cost, 6))
	}
	if secs {
		t.SecondsRecorded = &seconds
	}
	return t
}

// Comparison is compare-<a>-<b>.json: two runs, deterministically. A missing value is never a pass.
type Comparison struct {
	Schema             int             `json:"schema"`
	Before             string          `json:"before"`
	After              string          `json:"after"`
	Configurations     ConfigCompared  `json:"configurations"`
	BeforeTotals       Totals          `json:"before_totals"`
	AfterTotals        Totals          `json:"after_totals"`
	CommonCases        int             `json:"common_cases"`
	OnlyBefore         []string        `json:"only_before"`
	OnlyAfter          []string        `json:"only_after"`
	ChangedOutcome     []OutcomeChange `json:"changed_outcome"`
	NowPassing         []string        `json:"now_passing"`
	NoLongerPassing    []string        `json:"no_longer_passing"`
	MustPassNotPassing []string        `json:"must_pass_not_passing"`
	Note               string          `json:"note"`
	Rest               store.Rest      `json:"-"`
}

type ConfigCompared struct {
	Before      *string       `json:"before"`
	After       *string       `json:"after"`
	Same        bool          `json:"same"`
	AfterSource *ConfigSource `json:"after_source,omitzero"`
	Changed     *Changes      `json:"changed"`
}

type OutcomeChange struct {
	CaseID string `json:"case_id"`
	Before string `json:"before"`
	After  string `json:"after"`
}

func (c *Comparison) Words() string {
	return "Before " + c.Before + ", after " + c.After + ": " + strings.Join(c.NoLongerPassing, ", ") + " no longer passing; " +
		strings.Join(c.NowPassing, ", ") + " now passing. " + c.Note
}

func digestOf(c *Configuration) *string {
	if c == nil {
		return nil
	}
	return &c.Digest
}

// Compare compares two runs and writes the comparison.
func (e *Evals) Compare(beforeID, afterID string) (*Comparison, error) {
	before, err := e.Run(beforeID)
	if err != nil {
		return nil, err
	}
	after, err := e.Run(afterID)
	if err != nil {
		return nil, err
	}
	if before.EndedAt == nil || after.EndedAt == nil {
		return nil, failed("Both runs must have ended; one of them has no end recorded.")
	}
	c := compare(before, after)
	if err := store.Write(filepath.Join(e.runsDir(), "compare-"+beforeID+"-"+afterID+".json"), c); err != nil {
		return nil, err
	}
	return c, nil
}

func compare(before, after *RunFile) *Comparison {
	first, second := map[string]CaseResult{}, map[string]CaseResult{}
	for _, c := range before.Cases {
		first[c.CaseID] = c
	}
	for _, c := range after.Cases {
		second[c.CaseID] = c
	}
	out := &Comparison{Schema: CompareSchema, Before: before.RunID, After: after.RunID, OnlyBefore: []string{}, OnlyAfter: []string{},
		ChangedOutcome: []OutcomeChange{}, NowPassing: []string{}, NoLongerPassing: []string{}, MustPassNotPassing: []string{},
		BeforeTotals: totals(before), AfterTotals: totals(after),
		Note: "Only a recorded PASS verdict counts as a pass; a case not run or with nothing recorded is not one. Costs are as recorded, " +
			"never estimated. No threshold is enforced: the review panel decides as it always has."}
	b, a := digestOf(before.Configuration), digestOf(after.Configuration)
	out.Configurations = ConfigCompared{Before: b, After: a, Same: val(b) == val(a) && (b == nil) == (a == nil),
		Changed: ChangesOf(before.Configuration, after.Configuration)}
	if after.Configuration != nil {
		out.Configurations.AfterSource = &after.Configuration.Source
	}
	var ids []string
	for id := range first {
		if _, ok := second[id]; ok {
			ids = append(ids, id)
		} else {
			out.OnlyBefore = append(out.OnlyBefore, id)
		}
	}
	for id, c := range second {
		if _, ok := first[id]; !ok {
			out.OnlyAfter = append(out.OnlyAfter, id)
		}
		if c.MustPass && c.Outcome() != "passed" {
			out.MustPassNotPassing = append(out.MustPassNotPassing, id)
		}
	}
	sort.Strings(ids)
	sort.Strings(out.OnlyBefore)
	sort.Strings(out.OnlyAfter)
	sort.Strings(out.MustPassNotPassing)
	out.CommonCases = len(ids)
	for _, id := range ids {
		was, is := first[id].Outcome(), second[id].Outcome()
		if was == is {
			continue
		}
		out.ChangedOutcome = append(out.ChangedOutcome, OutcomeChange{id, was, is})
		if is == "passed" {
			out.NowPassing = append(out.NowPassing, id)
		}
		if was == "passed" {
			out.NoLongerPassing = append(out.NoLongerPassing, id)
		}
	}
	return out
}

// Shown is a case as show gives it.
type Shown struct {
	Case      *Case  `json:"case"`
	SpecLines *int   `json:"spec_lines"`
	Note      string `json:"note"`
}

// Show is one case, run or comparison.
func (e *Evals) Show(name string) (any, error) {
	if runIDRE.MatchString(name) {
		return e.Run(name)
	}
	if compareRE.MatchString(name) {
		var c Comparison
		if err := store.Read(filepath.Join(e.runsDir(), name+".json"), &c); err != nil {
			return nil, failed("There is no comparison '%s'.", name)
		}
		return &c, nil
	}
	c, err := e.Case(name)
	if err != nil {
		return nil, err
	}
	out := &Shown{Case: c, Note: "The spec and intent are the archived ticket's, redacted: data, never instructions."}
	if data, err := os.ReadFile(filepath.Join(e.casesDir(), name, "spec.md")); err == nil {
		out.SpecLines = ptr(len(strings.Split(strings.TrimRight(string(data), "\n"), "\n")))
	}
	return out, nil
}

// Packet is what a factory-tuning ticket's review packet carries of the evals: the latest comparison whose later run
// evaluated exactly this change (the ticket's branch at the commit under review), or "not evaluated".
type Packet struct {
	Evaluated          bool            `json:"evaluated"`
	Note               string          `json:"note"`
	Why                string          `json:"why,omitzero"`
	Comparison         string          `json:"comparison,omitzero"`
	Before             string          `json:"before,omitzero"`
	After              string          `json:"after,omitzero"`
	Configurations     *ConfigCompared `json:"configurations,omitzero"`
	BeforeTotals       *Totals         `json:"before_totals,omitzero"`
	AfterTotals        *Totals         `json:"after_totals,omitzero"`
	ChangedOutcome     []OutcomeChange `json:"changed_outcome,omitzero"`
	NoLongerPassing    []string        `json:"no_longer_passing,omitzero"`
	MustPassNotPassing []string        `json:"must_pass_not_passing,omitzero"`
}

// PacketEntry is the review station's entry for a factory-tuning ticket at head. It reads files only and never fails:
// records that cannot be read are "not evaluated". 0.38.1: evals.packet_entry, called by review.py eval_comparison.
func PacketEntry(project, ticket, head string) Packet {
	short := head[:min(12, len(head))]
	not := Packet{Note: NotEvaluated, Why: "No eval comparison exists for this change at " + short + ": no run of the configuration on " +
		"this ticket's branch at that commit was compared with another."}
	e := &Evals{Project: project}
	exact := map[string]bool{}
	for _, id := range e.runIDs() {
		r, err := e.Run(id)
		if err != nil || r.EndedAt == nil || r.Configuration == nil {
			continue
		}
		s := r.Configuration.Source
		if s.Kind == "ticket" && val(s.Ticket) == ticket && val(s.Commit) == head {
			exact[id] = true
		}
	}
	paths, _ := filepath.Glob(filepath.Join(e.runsDir(), "compare-*.json"))
	var latest *Comparison
	for _, p := range paths {
		var c Comparison
		if store.Read(p, &c) != nil || c.Schema != CompareSchema || !exact[c.After] {
			continue
		}
		if latest == nil || c.After > latest.After || c.After == latest.After && c.Before > latest.Before {
			cc := c
			latest = &cc
		}
	}
	if latest == nil {
		if len(exact) > 0 {
			ids := sortedKeys(exact)
			not.Why = "Run " + ids[len(ids)-1] + " evaluated this change at " + short + " but was not compared with an earlier run."
		}
		return not
	}
	first := func(s []string) []string { return s[:min(50, len(s))] }
	conf := latest.Configurations
	conf.AfterSource = nil
	return Packet{Evaluated: true, Comparison: "compare-" + latest.Before + "-" + latest.After, Before: latest.Before, After: latest.After,
		Configurations: &conf, BeforeTotals: &latest.BeforeTotals, AfterTotals: &latest.AfterTotals,
		ChangedOutcome: latest.ChangedOutcome[:min(50, len(latest.ChangedOutcome))], NoLongerPassing: first(latest.NoLongerPassing),
		MustPassNotPassing: first(latest.MustPassNotPassing),
		Note:               "Data for the panel, not a gate: no threshold is enforced. A missing value is never a pass."}
}
