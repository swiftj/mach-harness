// Package schedule decides which of several tickets may start now, and why the others wait. It reads; it starts and
// writes nothing. The rule is one pure function, Decide, used by the `schedule` command, the belt workflow, pull and the
// supervisor.
//
// Rules, applied in the order the tickets were given:
//
//  0. a ticket a person parked is held ("parked"), whatever else holds;
//  1. a ticket already running is skipped; for the Factory's own choice, one another worker has a fresh claim on, or
//     whose lanes another worker's builders are at work in, is held ("claimed");
//  2. ceiling: running plus started never exceeds the ceiling in force;
//  3. dependency: a ticket waits while a ticket it depends on is not integrated;
//  4. High risk: among tickets in the line, at most the High-risk ceiling run at once. Only a ticket whose record says
//     High counts (the owner's decision of 2026-12-04: a tier not known yet takes an ordinary place, where 0.38.1 counted
//     it as High); a ticket found to be High while it holds a place keeps it;
//  5. file overlap: a ticket in the line does not start while a running or just-started ticket in the line has a file
//     in common with it.
//
// A ticket in "prepare" (no plan yet) may start only as far as the build station (until "build"). The same inputs always
// give the same answer.
//
// 0.38.1: skills/run/scripts/schedule.py and run.py cmd_schedule.
package schedule

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"mach/internal/config"
	"mach/internal/refusal"
	"mach/internal/station/build"
	"mach/internal/store"
	"mach/internal/work"
)

const (
	// MaxByPerson is the most a person may raise the ceiling to for one run; also the belt's own maximum.
	MaxByPerson = 8
	filesNamed  = 5
)

var (
	prepareStages = []string{"", "interview", "spec-open", "spec-ready"}
	safeNameRE    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*(?:\.[A-Za-z0-9_-]+)*$`)
)

// Parked is who parked a ticket, when and why.
type Parked struct {
	By  string `json:"by"`
	At  string `json:"at"`
	Why string `json:"why"`
}

// Claimed is another worker's hold on a ticket, as anyone may be shown it: never the holder.
type Claimed struct {
	Step      string   `json:"step"`
	Stage     string   `json:"stage"`
	At        string   `json:"at"`
	RenewedAt string   `json:"renewed_at"`
	LapsesAt  string   `json:"lapses_at"`
	Lanes     []string `json:"lanes,omitempty"`
}

// Facts is what the schedule knows of one ticket, all read from the records.
type Facts struct {
	TicketID    string   `json:"ticket_id"`
	Stage       *string  `json:"stage"`
	Phase       string   `json:"phase"` // "prepare" before the plan exists, else "line"
	Risk        *string  `json:"risk"`  // Low, Medium, High; nil when not known yet
	Files       FileList `json:"files"` // nil: no file touch map could be read
	WaitsFor    []string `json:"waits_for"`
	WaitsParked []string `json:"-"`
	Parked      *Parked  `json:"-"`
	Claimed     *Claimed `json:"-"`
	Warnings    []string `json:"-"`
}

// FileList is a ticket's files from its touch map. Nil is written as null, as 0.38.1 writes it: no touch map could be
// read, which is not the same as a plan that touches no file.
type FileList []string

// MarshalJSON writes nil as null and the rest as a list.
func (l FileList) MarshalJSON() ([]byte, error) {
	if l == nil {
		return []byte("null"), nil
	}
	return json.Marshal([]string(l))
}

func (f Facts) line() bool { return f.Phase == "line" }

// high: only a ticket whose record says High takes a High-risk place.
func (f Facts) high() bool { return f.Risk != nil && *f.Risk == "High" }

// Start is a ticket that starts now; Until "build" for one that has no plan yet.
type Start struct {
	TicketID string   `json:"ticket_id"`
	Until    *string  `json:"until"`
	Given    string   `json:"given,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

// Held is a ticket that waits, with the rule, the reason and the tickets it waits for.
type Held struct {
	TicketID string   `json:"ticket_id"`
	Rule     string   `json:"rule"` // parked, claimed, ceiling, dependency, high-risk, overlap
	Why      string   `json:"why"`
	After    []string `json:"after"`
	Given    string   `json:"given,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

// Decision is which tickets start now and which wait.
type Decision struct {
	Start   []Start  `json:"start"`
	Held    []Held   `json:"held"`
	Running []string `json:"running"`
}

// Listed is names for a sentence: at most five, and how many more.
func Listed(names []string) string {
	if len(names) <= filesNamed {
		return strings.Join(names, ", ")
	}
	return strings.Join(names[:filesNamed], ", ") + fmt.Sprintf(" and %d more", len(names)-filesNamed)
}

// Number is a ticket as a person names it in a sentence: #17 for a numbered one, its ID otherwise.
func Number(ticket string) string {
	if ticket != "" && strings.Trim(ticket, "0123456789") == "" {
		return "#" + ticket
	}
	return ticket
}

func waitingParked(ticket string) string { return Number(ticket) + ", parked" }

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// ParkedWords is why a parked ticket is held, in one sentence: who parked it, when, why, and how it comes back.
func ParkedWords(p Parked, ticket string) string {
	by := cut(strings.Join(strings.Fields(p.By), " "), 80)
	if by == "" {
		by = "a person"
	}
	said := by + " parked it"
	if when := cut(p.At, 10); when != "" {
		said += " on " + when
	}
	if why := cut(strings.Join(strings.Fields(p.Why), " "), 300); why != "" {
		said += " (" + why + ")"
	}
	return said + fmt.Sprintf("; it takes no place and starts only once a person names it (/mach %s) or unparks it", ticket)
}

func overlapping(f Facts, line []Facts) (string, []string, bool) {
	if len(line) == 0 {
		return "", nil, false
	}
	var others []string
	for _, item := range line {
		others = append(others, item.TicketID)
	}
	if f.Files == nil {
		return fmt.Sprintf("its plan has no file touch map that could be read, so it runs on its own; %s is in the line", Listed(others)), others, true
	}
	mine := map[string]bool{}
	for _, name := range f.Files {
		mine[name] = true
	}
	for _, item := range line {
		if item.Files == nil {
			return item.TicketID + " has no file touch map that could be read, so it runs on its own", []string{item.TicketID}, true
		}
		var common []string
		for _, name := range item.Files {
			if mine[name] {
				common = append(common, name)
			}
		}
		slices.Sort(common)
		common = slices.Compact(common)
		if len(common) > 0 {
			return fmt.Sprintf("it shares files with %s: %s", item.TicketID, Listed(common)), []string{item.TicketID}, true
		}
	}
	return "", nil, false
}

// Decide is which tickets start now and which wait, with the reason and the tickets each waits for. Pure.
func Decide(tickets, running []Facts, ceiling, ceilingHigh int) Decision {
	ceiling = max(1, ceiling)
	ceilingHigh = max(1, min(ceilingHigh, ceiling))
	d := Decision{Start: []Start{}, Held: []Held{}, Running: []string{}}
	var busy []Facts
	for _, item := range running {
		d.Running = append(d.Running, item.TicketID)
		if item.Parked == nil {
			busy = append(busy, item) // a parked ticket takes no place
		}
	}
	seen := map[string]bool{}
	hold := func(id, rule, why string, after []string) {
		d.Held = append(d.Held, Held{TicketID: id, Rule: rule, Why: why, After: append([]string{}, after...)})
	}
	for _, f := range tickets {
		id := f.TicketID
		if slices.Contains(d.Running, id) || seen[id] {
			continue
		}
		seen[id] = true
		if f.Parked != nil {
			hold(id, "parked", ParkedWords(*f.Parked, id), nil)
			continue
		}
		if c := f.Claimed; c != nil {
			if len(c.Lanes) > 0 {
				hold(id, "claimed", fmt.Sprintf("another worker is building its lane(s) %s, since %s; they count as at work until %s, or until their lanes are done",
					strings.Join(c.Lanes, ", "), c.At, c.LapsesAt), nil)
			} else {
				hold(id, "claimed", fmt.Sprintf("another worker was handed its %s step at %s; the claim lapses at %s, or when the ticket moves to a new stage; "+
					"naming the ticket (/mach %s) takes it over", c.Step, c.At, c.LapsesAt, id), nil)
			}
			continue
		}
		if len(busy) >= ceiling {
			var names []string
			for _, b := range busy {
				names = append(names, b.TicketID)
			}
			hold(id, "ceiling", fmt.Sprintf("all %d place(s) are in use", ceiling), names)
			continue
		}
		if len(f.WaitsFor) > 0 {
			var idle, moving []string
			for _, name := range f.WaitsFor {
				if slices.Contains(f.WaitsParked, name) {
					idle = append(idle, waitingParked(name))
				} else {
					moving = append(moving, name)
				}
			}
			var parts []string
			if len(idle) > 0 {
				parts = append(parts, "it waits for "+strings.Join(idle, ", "))
			}
			if len(moving) > 0 {
				parts = append(parts, "it waits for "+Listed(moving)+" to be integrated")
			}
			hold(id, "dependency", strings.Join(parts, "; "), f.WaitsFor)
			continue
		}
		if f.line() {
			var line []Facts
			for _, b := range busy {
				if b.line() {
					line = append(line, b)
				}
			}
			if f.high() {
				var high []string
				for _, b := range line {
					if b.high() {
						high = append(high, b.TicketID)
					}
				}
				if len(high) >= ceilingHigh {
					hold(id, "high-risk", fmt.Sprintf("its risk tier is High, and %s already take(s) the %d place(s) for High-risk work", Listed(high), ceilingHigh), high)
					continue
				}
			}
			if why, after, ok := overlapping(f, line); ok {
				hold(id, "overlap", why, after)
				continue
			}
		}
		s := Start{TicketID: id}
		if !f.line() {
			s.Until = ptr("build")
		}
		d.Start = append(d.Start, s)
		busy = append(busy, f)
	}
	return d
}

func ptr[T any](v T) *T { return &v }

// HeldBeside is why a ticket may not start beside the tickets running now, by the same rule Decide applies: High-risk
// work beyond the High-risk ceiling, or a file in common with a ticket in the line. "" when neither holds it. The ceiling
// on places is the caller's. The supervisor's Needs.HeldBeside is this function. 0.38.1: supervisor.py held_beside.
func HeldBeside(ctx context.Context, project, ticket string, running []string, maxParallel, maxHigh int) string {
	var busy []Facts
	for _, name := range running {
		if name != ticket {
			busy = append(busy, TicketFacts(ctx, project, name, nil))
		}
	}
	d := Decide([]Facts{TicketFacts(ctx, project, ticket, nil)}, busy, len(busy)+1, min(max(maxHigh, 1), max(maxParallel, 1)))
	for _, h := range d.Held {
		if h.Rule == "high-risk" || h.Rule == "overlap" {
			return h.Why
		}
	}
	return ""
}

// Simulated is the advisory order: batches that start one after another if each finished and was integrated.
type Simulated struct {
	Batches [][]string
	Never   []string
}

// Simulate is the order the tickets would start in, assuming every batch finishes before the next. Advisory.
func Simulate(tickets, running []Facts, ceiling, ceilingHigh int) Simulated {
	pending := slices.Clone(tickets)
	busy := slices.Clone(running)
	out := Simulated{Batches: [][]string{}, Never: []string{}}
	for len(pending) > 0 {
		d := Decide(pending, busy, ceiling, ceilingHigh)
		var names []string
		for _, s := range d.Start {
			names = append(names, s.TicketID)
		}
		if len(names) == 0 && len(busy) == 0 {
			break
		}
		if len(names) > 0 {
			out.Batches = append(out.Batches, names)
		}
		done := map[string]bool{}
		for _, n := range names {
			done[n] = true
		}
		for _, b := range busy {
			done[b.TicketID] = true
		}
		var next []Facts
		for _, f := range pending {
			if slices.Contains(names, f.TicketID) {
				continue
			}
			var waits []string
			for _, w := range f.WaitsFor {
				if !done[w] {
					waits = append(waits, w)
				}
			}
			f.WaitsFor = waits
			next = append(next, f)
		}
		pending, busy = next, nil
	}
	for _, f := range pending {
		out.Never = append(out.Never, f.TicketID)
	}
	return out
}

// Ceiling is the ceiling in force for one run, and where it comes from.
type Ceiling struct {
	Settings       int     `json:"settings"`
	High           int     `json:"high"`
	HighSettings   int     `json:"high_settings"`
	InForce        int     `json:"in_force"`
	RaisedByPerson bool    `json:"raised_by_person"`
	ClampedFrom    *int    `json:"clamped_from"`
	Note           *string `json:"note"`
}

// Ceilings is the ceiling in force. A lower limit is taken; a higher one is clamped to the settings, unless a person
// raised it for this run (byPerson), and never above MaxByPerson. limit 0 means none was given.
func Ceilings(f config.Factory, limit int, limitGiven, sequential, byPerson bool) (Ceiling, error) {
	settings := f.MaxParallel
	if settings < 1 {
		settings = config.Default().Factory.MaxParallel
	}
	high := f.MaxParallelHigh
	if high < 1 {
		high = config.Default().Factory.MaxParallelHigh
	}
	if limitGiven && limit < 1 {
		return Ceiling{}, refusal.Newf("bad-limit", "--limit must be a whole number of at least 1, not %d.", limit).Then("Give --limit a number from 1.")
	}
	if byPerson && !limitGiven {
		return Ceiling{}, refusal.New("bad-limit", "--by-person raises the limit given with --limit for this run; pass --limit too.").Then("Add --limit <n>.")
	}
	c := Ceiling{Settings: settings, HighSettings: high, InForce: settings}
	switch {
	case sequential:
		c.InForce, c.Note = 1, ptr("--sequential: one ticket at a time.")
	case limitGiven && byPerson:
		c.InForce = min(limit, MaxByPerson)
		c.RaisedByPerson = c.InForce > settings
		if limit > MaxByPerson {
			c.ClampedFrom = ptr(limit)
			c.Note = ptr(fmt.Sprintf("--limit %d is above the most a person may set for one run (%d); %d is in force.", limit, MaxByPerson, MaxByPerson))
		} else if c.RaisedByPerson {
			c.Note = ptr(fmt.Sprintf("A person raised the limit to %d for this run, above the settings ceiling of %d.", c.InForce, settings))
		}
	case limitGiven:
		c.InForce = min(limit, settings)
		if limit > settings {
			c.ClampedFrom = ptr(limit)
			c.Note = ptr(fmt.Sprintf("--limit %d is above the settings ceiling of %d; %d is in force. Only a person can raise it, for one run.", limit, settings, settings))
		}
	}
	c.High = min(high, c.InForce)
	return c, nil
}

// PlanFiles is every file a ticket's plan says it touches, or nil when there is no plan or it names no file.
func PlanFiles(ctx context.Context, project, ticket string) []string {
	data, err := readText(store.In(project).Ticket(ticket, "plan.md"))
	if err != nil {
		return nil
	}
	tasks, touch, err := build.ParsePlan(ctx, project, data)
	if err != nil {
		return nil
	}
	set := map[string]bool{}
	add := func(name string) {
		if name != "" {
			set[strings.TrimPrefix(name, "./")] = true
		}
	}
	for name := range touch {
		add(name)
	}
	for _, t := range tasks {
		for _, name := range t.Files {
			add(name)
		}
	}
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for name := range set {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

type cellView struct {
	Stage  *string       `json:"stage"`
	Risk   *string       `json:"risk"`
	Parked *work.Parking `json:"parked"`
	Rest   store.Rest    `json:"-"`
}

func readCell(project, ticket string) cellView {
	var c cellView
	_, _ = store.ReadOr(store.In(project).Ticket(ticket, "cell.json"), &c)
	return c
}

func parkedOf(c cellView) *Parked {
	if c.Parked == nil || c.Parked.At == "" {
		return nil
	}
	return &Parked{By: c.Parked.By, At: c.Parked.At, Why: c.Parked.Why}
}

// TicketFacts reads one ticket's facts from its records.
func TicketFacts(ctx context.Context, project, ticket string, waitsFor []string) Facts {
	c := readCell(project, ticket)
	f := Facts{TicketID: ticket, Phase: "line", WaitsFor: append([]string{}, waitsFor...)}
	stage := ""
	if c.Stage != nil {
		stage = *c.Stage
		f.Stage = c.Stage
	}
	if slices.Contains(prepareStages, stage) {
		f.Phase = "prepare"
	}
	if c.Risk != nil && slices.Contains([]string{"Low", "Medium", "High"}, *c.Risk) {
		f.Risk = c.Risk
	}
	f.Parked = parkedOf(c)
	if f.line() && f.Parked == nil {
		f.Files = PlanFiles(ctx, project, ticket)
	}
	for _, name := range waitsFor {
		if safeNameRE.MatchString(name) && parkedOf(readCell(project, name)) != nil {
			f.WaitsParked = append(f.WaitsParked, name)
		}
	}
	return f
}

// LanesHeld is the one rule for lanes another worker holds, shared by the routing sheet and this schedule: a lane whose
// builder is at work and whose holder is not holder (any holder when "") nor one of own. Nil when there is none.
func LanesHeld(project, ticket, holder string, own []string, minutes int, now time.Time) *Claimed {
	mine := map[string]bool{}
	for _, h := range own {
		mine[h] = true
	}
	if holder != "" {
		mine[holder] = true
	}
	var working []string
	var at, renewed, lapses string
	for _, lane := range build.LanesAtWork(store.In(project).Ticket(ticket), minutes, now) {
		if len(mine) > 0 && lane.Holder != nil && mine[*lane.Holder] {
			continue
		}
		working = append(working, lane.Lane)
		last := deref(lane.LastStepAt)
		first := deref(lane.HandedAt)
		if first == "" {
			first = last
		}
		if at == "" || first < at {
			at = first
		}
		if last > renewed {
			renewed = last
		}
		if l := (&work.Claim{At: last, RenewedAt: last}).LapsesAt(minutes); l > lapses {
			lapses = l
		}
	}
	if len(working) == 0 {
		return nil
	}
	return &Claimed{Step: "build-lanes", Stage: "building", At: at, RenewedAt: renewed, LapsesAt: lapses, Lanes: working}
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// ClaimedWarning is what a person is told first about a ticket they named that another worker has: the run takes it over.
func ClaimedWarning(ticket string, c *Claimed, now time.Time) string {
	if len(c.Lanes) > 0 {
		last := c.RenewedAt
		if last == "" {
			last = c.At
		}
		return fmt.Sprintf("Another worker's builders are building lane(s) %s of %s, last at %s. This run takes them over when it starts %s; they stop at their next step.",
			strings.Join(c.Lanes, ", "), ticket, work.Clock(last, now), ticket)
	}
	return fmt.Sprintf("Another worker was handed the %s step of %s at %s and may still be at work. This run takes it over when it starts %s; that worker is stopped at its next step.",
		c.Step, ticket, work.Clock(c.At, now), ticket)
}

// Request is one schedule asked for.
type Request struct {
	Project    string
	Config     *config.Config
	Tickets    []string
	Running    []string
	Limit      int
	LimitGiven bool
	Sequential bool
	ByPerson   bool
	DryRun     bool
	// Holder is the caller's own claim holder: a claim by another holder holds a ticket ("" holds on any fresh claim).
	Holder string
	// Supervised is the ticket a supervised Factory execution runs for, "" for none.
	Supervised string
	// Resolved is what was typed for each resolved ticket: typed -> ticket.
	Resolved map[string]string
	// Beside are the tickets of the supervisor's other live executions: they take no place here, but the High-risk and
	// file-overlap rules count them.
	Beside []string
	// Person: a person named these tickets. A claimed ticket, or one waiting on a dependency outside the run, then starts
	// with a warning, and a parked one is unparked by being named.
	Person bool
	// Waits is the dependency each ticket waits for (intake's plan, read only); nil for none known.
	Waits map[string][]string
	// DependenciesKnown: the project has an intake ledger.
	DependenciesKnown bool
	// Gone is the holders of a ticket's claim known to have stopped (an execution whose session ended): they hold nothing.
	Gone     func(ticket string) []string
	Workflow string
	Now      time.Time
	// NoClaims leaves claims out (a caller that reads them itself).
	NoClaims bool
}

// Report is the `schedule` command's answer.
type Report struct {
	Warnings          []string          `json:"warnings,omitempty"`
	Ceiling           Ceiling           `json:"ceiling"`
	Tickets           []Facts           `json:"tickets"`
	Start             []Start           `json:"start"`
	Held              []Held            `json:"held"`
	Running           []string          `json:"running"`
	SkippedAsRunning  []string          `json:"skipped_as_running"`
	Batches           [][]string        `json:"batches"`
	NeverStarts       []string          `json:"never_starts"`
	BatchesNote       string            `json:"batches_note"`
	Beside            []string          `json:"beside"`
	DependenciesKnown bool              `json:"dependencies_known"`
	Workflow          string            `json:"workflow"`
	WorkflowArgs      map[string]any    `json:"workflow_args"`
	DryRun            bool              `json:"dry_run"`
	Started           bool              `json:"started"`
	ResolvedFrom      map[string]string `json:"resolved_from,omitempty"`
}

func unique(l []string) []string {
	var out []string
	for _, s := range l {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// Run is the schedule for the tickets of a request. It prints and writes nothing.
func Run(ctx context.Context, r Request) (*Report, error) {
	if r.ByPerson && r.Supervised != "" {
		return nil, refusal.Newf("by-person-supervised", "--by-person is a person's word, and this runs inside a supervised Factory execution (for %s); the settings ceiling applies.", r.Supervised).
			Then("Run the schedule without --by-person.")
	}
	cfg := r.Config
	if cfg == nil {
		cfg = config.Default()
	}
	ceiling, err := Ceilings(cfg.Factory, r.Limit, r.LimitGiven, r.Sequential, r.ByPerson)
	if err != nil {
		return nil, err
	}
	tickets, running := unique(r.Tickets), unique(r.Running)
	var facts []Facts
	for _, name := range tickets {
		facts = append(facts, TicketFacts(ctx, r.Project, name, r.Waits[name]))
	}
	if !r.NoClaims {
		limit := work.ClaimMinutes(cfg)
		for i := range facts {
			f := &facts[i]
			if slices.Contains(running, f.TicketID) {
				continue
			}
			var held *Claimed
			if t, err := work.At(r.Project, f.TicketID, work.Env{Now: func() time.Time { return r.Now }}); err == nil {
				if c := t.CurrentClaim(limit); c != nil {
					gone := r.Gone != nil && slices.Contains(r.Gone(f.TicketID), c.Holder)
					if !gone && c.Holder != r.Holder {
						v := c.Public(limit)
						held = &Claimed{Step: v.Step, Stage: v.Stage, At: v.At, RenewedAt: v.RenewedAt, LapsesAt: v.LapsesAt}
					}
				}
			}
			if held == nil {
				held = LanesHeld(r.Project, f.TicketID, r.Holder, nil, limit, r.Now)
			}
			if held != nil && r.Person {
				f.Warnings = append(f.Warnings, ClaimedWarning(f.TicketID, held, r.Now))
			} else {
				f.Claimed = held
			}
		}
	}
	if r.Person {
		here := map[string]bool{}
		for _, n := range append(slices.Clone(tickets), running...) {
			here[n] = true
		}
		for i := range facts {
			f := &facts[i]
			if f.Parked != nil {
				f.Warnings = append(f.Warnings, fmt.Sprintf("%s is parked (%s); naming it in this run unparks it.", f.TicketID, ParkedWords(*f.Parked, f.TicketID)))
				f.Parked = nil
			}
			var outside, inside []string
			for _, name := range f.WaitsFor {
				if here[name] {
					inside = append(inside, name)
				} else {
					outside = append(outside, name)
				}
			}
			if len(outside) > 0 {
				var shown []string
				for _, name := range outside {
					if slices.Contains(f.WaitsParked, name) {
						shown = append(shown, waitingParked(name))
					} else {
						shown = append(shown, name)
					}
				}
				verb := "are"
				if len(outside) == 1 {
					verb = "is"
				}
				f.Warnings = append(f.Warnings, fmt.Sprintf("%s depends on %s, which %s not merged yet: its build may fail or need that work until then.", f.TicketID, Listed(shown), verb))
			}
			f.WaitsFor = inside
		}
	}
	var busy []Facts
	for _, name := range running {
		busy = append(busy, TicketFacts(ctx, r.Project, name, r.Waits[name]))
	}
	var peers []Facts
	peersHolding := 0
	for _, name := range unique(r.Beside) {
		if slices.Contains(tickets, name) || slices.Contains(running, name) {
			continue
		}
		p := TicketFacts(ctx, r.Project, name, nil)
		p.WaitsFor = nil
		if p.Phase == "prepare" {
			p.Phase, p.Files = "line", nil // no plan yet: its files are not known
		}
		if p.Parked == nil {
			peersHolding++
		}
		peers = append(peers, p)
	}
	d := Decide(facts, append(slices.Clone(busy), peers...), ceiling.InForce+peersHolding, ceiling.High)
	var stillRunning []string
	for _, name := range d.Running {
		if slices.Contains(running, name) {
			stillRunning = append(stillRunning, name)
		}
	}
	given := map[string]string{}
	for typed, ticket := range r.Resolved {
		given[ticket] = typed
	}
	said := map[string][]string{}
	var warnings []string
	for _, f := range facts {
		if len(f.Warnings) > 0 {
			said[f.TicketID] = f.Warnings
			warnings = append(warnings, f.Warnings...)
		}
	}
	for i := range d.Start {
		d.Start[i].Given, d.Start[i].Warnings = given[d.Start[i].TicketID], said[d.Start[i].TicketID]
	}
	for i := range d.Held {
		d.Held[i].Given, d.Held[i].Warnings = given[d.Held[i].TicketID], said[d.Held[i].TicketID]
	}
	var pending []Facts
	for _, f := range facts {
		if !slices.Contains(running, f.TicketID) {
			f.Claimed = nil // the advisory order leaves claims out: a claim lapses or ends with its stage
			pending = append(pending, f)
		}
	}
	sim := Simulate(pending, busy, ceiling.InForce, ceiling.High)
	args := map[string]any{}
	var toRun []string
	for _, name := range tickets {
		if !slices.Contains(stillRunning, name) {
			toRun = append(toRun, name)
		}
	}
	args["tickets"] = nonNil(toRun)
	if r.Person {
		args["named"] = true
	}
	if r.Sequential {
		args["sequential"] = true
	} else if r.LimitGiven {
		args["limit"] = r.Limit
		if r.ByPerson {
			args["by_person"] = true
		}
	}
	rep := &Report{Warnings: warnings, Ceiling: ceiling, Tickets: nonNil(facts), Start: d.Start, Held: d.Held, Running: nonNil(stillRunning),
		Batches: sim.Batches, NeverStarts: sim.Never,
		BatchesNote: "Advisory: the order if each batch finished and was integrated before the next. A prepared ticket is scheduled again once its plan is known.",
		Beside:      []string{}, DependenciesKnown: r.DependenciesKnown, Workflow: r.Workflow, WorkflowArgs: args, DryRun: r.DryRun}
	for _, name := range tickets {
		if slices.Contains(running, name) {
			rep.SkippedAsRunning = append(rep.SkippedAsRunning, name)
		}
	}
	rep.SkippedAsRunning = nonNil(rep.SkippedAsRunning)
	for _, p := range peers {
		rep.Beside = append(rep.Beside, p.TicketID)
	}
	for i := range rep.Tickets {
		if rep.Tickets[i].WaitsFor == nil {
			rep.Tickets[i].WaitsFor = []string{}
		}
	}
	return rep, nil
}

func nonNil[T any](l []T) []T {
	if l == nil {
		return []T{}
	}
	return l
}

func readText(path string) (string, error) {
	data, err := os.ReadFile(path)
	return strings.TrimPrefix(string(data), "\xef\xbb\xbf"), err
}
