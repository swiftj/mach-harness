package intake

import (
	"encoding/json/jsontext"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	"mach/internal/factory/intake/schedule"
	"mach/internal/refusal"
	"mach/internal/store"
	teams "mach/internal/team" // "team" is a test helper in this package
)

// Pull is the one command that takes in what is ready and hands the batch to the Factory: reconcile (take in every slice
// marked ready and record the plan), choose (the next batch with the schedule, over the tickets in the line that can move
// and then the slices the plan marks dispatchable), and hand over to the supervisor, or dispatch by the engineer's command
// and run the batch here. It adds no scheduling rule of its own. 0.38.1: skills/run/scripts/pull.py.

const (
	firstTime = "Agents now build here on their own: they run this repository's tests and scripts as you, with no operating-system sandbox. " +
		"/mach stop stops them."
	runsHere   = "This batch runs here, in this conversation."
	dryRunNote = "This was a dry run: nothing was handed to the Factory."
)

// PullRequest is what a person asked of one pull.
type PullRequest struct {
	Limit      int
	LimitGiven bool
	Sequential bool
	Here       bool
	DryRun     bool
	First      []string
}

// Taken is what intake took in, for pull's report.
type Taken struct {
	Created     []Created   `json:"created"`
	Updated     []Updated   `json:"updated"`
	Applied     []Updated   `json:"applied"`
	Withdrawn   []Withdrawn `json:"withdrawn"`
	NeedsPerson []Updated   `json:"needs_person"`
	Notes       []string    `json:"notes"`
	Refused     []string    `json:"refused"`
}

// StartNow is a ticket that starts now, here or by the Factory.
type StartNow struct {
	TicketID *string `json:"ticket_id"`
	SliceID  *string `json:"slice_id"`
	How      string  `json:"how"` // carried on, dispatched, would be dispatched
	Until    *string `json:"until"`
	By       string  `json:"by"` // factory or here
}

// Wait is a ticket or slice that waits, and why.
type Wait struct {
	TicketID  *string  `json:"ticket_id"`
	SliceID   *string  `json:"slice_id"`
	Rule      string   `json:"rule"`
	Why       string   `json:"why"`
	After     []string `json:"after"`
	InThisRun bool     `json:"in_this_run"`
	By        string   `json:"by,omitzero"`
	Then      string   `json:"then"`
}

// ForAPerson is a ticket whose next step is a person's.
type ForAPerson struct {
	TicketID   *string `json:"ticket_id"`
	SliceID    *string `json:"slice_id"`
	Stage      *string `json:"stage"`
	Needs      string  `json:"needs"`
	Why        string  `json:"why"`
	StillMoves bool    `json:"still_moves,omitzero"`
}

// Parked is a ticket a person parked, which the pull left alone.
type Parked struct {
	TicketID string  `json:"ticket_id"`
	SliceID  *string `json:"slice_id"`
	By       string  `json:"by"`
	At       string  `json:"at"`
	Why      string  `json:"why"`
	Then     string  `json:"then"`
}

// PullDispatch is what the pull's dispatch did.
type PullDispatch struct {
	Dispatched []Dispatched      `json:"dispatched"`
	Refused    []DispatchRefused `json:"refused"`
	Problem    *string           `json:"problem"`
	Replaced   []string          `json:"replaced,omitzero"`
}

// PullReport is the whole pull, as the run skill says it and the Factory Floor reads it.
type PullReport struct {
	DryRun                 bool                `json:"dry_run"`
	Ceiling                schedule.Ceiling    `json:"ceiling"`
	TakenIn                Taken               `json:"taken_in"`
	NotAccepted            []NotAccepted       `json:"not_accepted"`
	StartNow               []StartNow          `json:"start_now"`
	Waits                  []Wait              `json:"waits"`
	ForAPerson             []ForAPerson        `json:"for_a_person"`
	Parked                 []Parked            `json:"parked"`
	Dispatch               PullDispatch        `json:"dispatch"`
	Factory                map[string]any      `json:"factory"`
	PutFirst               []PutFirst          `json:"put_first"`
	Run                    []string            `json:"run"`
	Workflow               string              `json:"workflow"`
	WorkflowArgs           map[string]any      `json:"workflow_args"`
	RunOne                 *string             `json:"run_one"`
	NothingToRun           bool                `json:"nothing_to_run"`
	AllReadyBuiltElsewhere bool                `json:"all_ready_built_elsewhere"`
	FactoryStarted         bool                `json:"factory_started"`
	FirstTime              bool                `json:"first_time"`
	NeedsYou               []jsontext.Value    `json:"needs_you"`
	FreshRounds            map[string][]string `json:"fresh_rounds,omitzero"`
	AppsReplaced           []string            `json:"apps_replaced,omitzero"`
	Unpushed               *teams.Unpushed     `json:"unpushed,omitzero"` // tickets merged here that origin's main lacks
	InWords                []string            `json:"in_words"`
}

// Words is the report in plain words.
func (r *PullReport) Words() string { return strings.Join(r.InWords, "\n") }

// carrying is where each of these tickets (given a fresh set of rounds after using all of them) really carries on:
// "factory" only while an execution runs here for the batch handed over, "here" when it is in this run, else nothing
// (the next start carries it on). 0.38.1: run.py cmd_pull, for fresh_words.
func (r *PullReport) carrying(tickets []string) map[string]string {
	f := r.Factory
	handed, _ := f["handed_over"].(bool)
	running := handed && f["supervisor"] != nil && f["supervisor"] != "none" && truthy(f["execution_running"])
	out := map[string]string{}
	for _, t := range tickets {
		switch {
		case running && slices.Contains(stringsOf(f["tickets"]), t):
			out[t] = "factory"
		case slices.Contains(r.Run, t):
			out[t] = "here"
		}
	}
	return out
}

// truthy is a value of the report's factory part as Python's truth reads it: the supervisor's own answers come in as
// JSON (already_running is the running supervisor's record, not a flag).
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case map[string]any:
		return len(x) > 0
	case []any:
		return len(x) > 0
	case []string:
		return len(x) > 0
	}
	return true
}

var naturalRE = regexp.MustCompile(`(\d+)`)

// LineTickets is every ticket with a cell, in natural order: the tickets in the line.
func LineTickets(project string) []string {
	entries, _ := os.ReadDir(store.In(project).Tickets())
	var names []string
	for _, e := range entries {
		if isFile(store.In(project).Ticket(e.Name(), "cell.json")) {
			names = append(names, e.Name())
		}
	}
	slices.SortFunc(names, naturalCompare)
	return names
}

func (l *Line) simulatedIntake(first []string) (Taken, *Plan, error) {
	led := l.Read()
	found := l.Discover(led, true)
	rows := map[string]*row{}
	for _, r := range found.rows {
		rows[r.SliceID] = r
	}
	taken := Taken{Created: []Created{}, Updated: []Updated{}, Applied: []Updated{}, Withdrawn: found.Withdrawn, NeedsPerson: []Updated{},
		Notes: found.Notes, Refused: found.Refused}
	standIns := map[string]bool{}
	for _, c := range found.Slices {
		if c.Status == "modified" {
			taken.Updated = append(taken.Updated, Updated{SliceID: c.SliceID, FromRevision: c.WasRevision, ToRevision: ptr(c.Revision), Effect: c.Work})
		}
		if c.Status != "new" {
			continue
		}
		r := rows[c.SliceID]
		ticket := ""
		if r.Source == "github" && r.Issue != nil {
			ticket = fmt.Sprint(*r.Issue)
		}
		cr := Created{SliceID: c.SliceID, Revision: c.Revision, Issue: c.Issue, TicketID: nilIfEmpty(ticket)}
		taken.Created = append(taken.Created, cr)
		e := &Entry{SliceID: c.SliceID, Definition: Definition{Source: r.Source, Repository: r.Repository, Issue: r.Issue, Title: r.Title, Epic: r.Epic,
			Revision: r.Revision, Digest: r.Digest, SpecSHA256: r.SpecSHA, Depends: nonNil(r.Depends), Order: r.Order, ReadyAt: r.ReadyAt, Available: true},
			LastReasons: []string{}, History: []jsontext.Value{}}
		if ticket == "" {
			ticket = c.SliceID // a folder's slice has no ticket until intake files one; its slice ID stands in for it here
			standIns[c.SliceID] = true
		}
		e.TicketID = ptr(ticket)
		led.Slices[c.SliceID] = e
	}
	plan, err := l.PlanFor(led, false, first)
	if err != nil {
		return taken, nil, err
	}
	for _, r := range plan.Slices {
		if standIns[r.SliceID] {
			r.TicketID, r.StandIn = nil, r.SliceID
		}
	}
	return taken, plan, nil
}

// Pull is the whole pull: reconcile, choose, hand over or dispatch here (each skipped or simulated with a dry run).
func (l *Line) Pull(req PullRequest) (*PullReport, error) {
	ceiling, err := schedule.Ceilings(l.config().Factory, req.Limit, req.LimitGiven, req.Sequential, false)
	if err != nil {
		return nil, err
	}
	var hand HandOver
	if l.n.HandOver != nil && !req.DryRun {
		hand = l.n.HandOver(l.call, l, req.Here)
	}
	var rep *PullReport
	if req.DryRun {
		taken, plan, err := l.simulatedIntake(req.First)
		if err != nil {
			return nil, err
		}
		if rep, err = l.choose(req, ceiling, taken, nil, plan, false, nil); err != nil {
			return nil, err
		}
	} else {
		err := l.Locked("pull", func() error {
			rec, err := l.Reconcile(req.First)
			if err != nil {
				return err
			}
			in := rec.Intake
			taken := Taken{Created: in.Created, Updated: in.Updated, Applied: in.Applied, Withdrawn: in.Withdrawn, NeedsPerson: in.NeedsPerson, Notes: in.Notes, Refused: in.Refused}
			rep, err = l.choose(req, ceiling, taken, in.NotAccepted, rec.Plan, true, hand)
			return err
		})
		if err != nil {
			return nil, err
		}
		if handed, _ := rep.Factory["handed_over"].(bool); handed {
			started := hand.CarryOn()
			if words, ok := started["in_words"]; ok {
				rep.Factory["running_words"] = words
				delete(started, "in_words")
			}
			for k, v := range started {
				rep.Factory[k] = v
			}
		} else if hand != nil {
			for k, v := range hand.Running() {
				rep.Factory[k] = v
			}
		}
		if hand != nil && hand.CannotStart() != "" {
			rep.Factory["cannot_start"] = hand.CannotStart()
			if back := hand.CameBack(); len(back) > 0 {
				rep.Factory["came_back"] = back
			}
		}
	}
	executing := []string{}
	if hand != nil && !req.DryRun {
		executing = nonNil(hand.Executing())
	}
	rep.Factory["executing"] = executing
	rep.Factory["execution_running"] = len(executing) > 0
	handed, _ := rep.Factory["handed_over"].(bool)
	rep.FirstTime = handed && hand != nil && hand.FirstTime()
	if hand != nil && hand.Lifted() != "" {
		rep.Factory["observe_lifted"] = hand.Lifted()
	}
	rep.FactoryStarted = handed && rep.Factory["supervisor"] != "none" && len(executing) > 0
	rep.NeedsYou = []jsontext.Value{}
	if l.n.NeedsYou != nil {
		rep.NeedsYou = nonNil(l.n.NeedsYou(l.call))
	}
	rep.InWords = pullWords(rep)
	return rep, nil
}

func (l *Line) choose(req PullRequest, ceiling schedule.Ceiling, taken Taken, notAccepted []NotAccepted, plan *Plan, real bool, hand HandOver) (*PullReport, error) {
	sliceOf := map[string]string{}
	ticketOf := map[string]string{}
	for _, r := range plan.Slices {
		if r.TicketID != nil {
			sliceOf[*r.TicketID] = r.SliceID
			ticketOf[r.SliceID] = *r.TicketID
		} else if r.StandIn != "" {
			ticketOf[r.SliceID] = r.StandIn
		}
	}
	cutShort := map[string]bool{}
	for _, r := range plan.Slices {
		if r.Interrupted && r.TicketID != nil {
			cutShort[*r.TicketID] = true
		}
	}
	runSkill := l.n.runSkill(l.Getenv)
	var movable []string
	forAPerson := []ForAPerson{}
	parked := []Parked{}
	for _, ticket := range LineTickets(l.Project) {
		if c := l.readCell(ticket); c != nil && c.IsParked() {
			p := c.Parked
			parked = append(parked, Parked{TicketID: ticket, SliceID: nilIfEmpty(sliceOf[ticket]), By: p.By, At: p.At, Why: p.Why,
				Then: fmt.Sprintf("naming it (%s %s) carries it on from where it stopped", runSkill, ticket)})
			continue
		}
		if cutShort[ticket] {
			continue
		}
		step := l.n.nextStep(l.Ctx, l.Project, ticket, true)
		if !step.Stop {
			movable = append(movable, ticket)
		} else if step.Needs != "" && step.Needs != "nothing" {
			forAPerson = append(forAPerson, ForAPerson{TicketID: ptr(ticket), SliceID: nilIfEmpty(sliceOf[ticket]), Stage: nilIfEmpty(step.Stage),
				Needs: step.Needs, Why: step.Reason})
		}
	}
	stopped, leftAlone := map[string]bool{}, map[string]bool{}
	for _, f := range forAPerson {
		stopped[deref(f.TicketID)] = true
	}
	for _, p := range parked {
		leftAlone[p.TicketID] = true
	}
	for _, r := range plan.Slices {
		t := deref(r.TicketID)
		if r.NeedsPerson && !stopped[t] && r.Parked == nil && !leftAlone[t] {
			reasons := slices.Clone(r.Stale)
			if r.State != "active" {
				reasons = append(reasons, r.Reasons...)
			}
			why := strings.Join(reasons, " ")
			if why == "" {
				why = "A person is needed."
			}
			forAPerson = append(forAPerson, ForAPerson{TicketID: r.TicketID, SliceID: ptr(r.SliceID), Stage: r.Stage, Needs: orDefault(r.WaitingFor, "person"),
				Why: why, StillMoves: slices.Contains(movable, t)})
		}
	}
	var offered []string
	for _, k := range plan.Dispatchable {
		if t, ok := ticketOf[k]; ok && !leftAlone[t] {
			offered = append(offered, k)
		}
	}
	candidates := slices.Clone(movable)
	sliceByTicket := map[string]string{}
	for _, k := range offered {
		candidates = append(candidates, ticketOf[k])
		sliceByTicket[ticketOf[k]] = k
	}
	decided := &schedule.Report{Start: []schedule.Start{}, Held: []schedule.Held{}}
	if len(candidates) > 0 {
		waits, known, err := l.Waits()
		if err != nil {
			return nil, err
		}
		var gone func(string) []string
		if l.n.StoppedHolders != nil {
			gone = func(t string) []string { return l.n.StoppedHolders(l.call, t) }
		}
		decided, err = schedule.Run(l.Ctx, schedule.Request{Project: l.Project, Config: l.config(), Tickets: candidates, Limit: req.Limit,
			LimitGiven: req.LimitGiven, Sequential: req.Sequential, DryRun: req.DryRun, Waits: waits, DependenciesKnown: known, Gone: gone,
			Workflow: l.n.workflow(l.Getenv), Now: l.Now()})
		if err != nil {
			return nil, err
		}
	}
	var toDispatch []string
	for _, s := range decided.Start {
		if k, ok := sliceByTicket[s.TicketID]; ok {
			toDispatch = append(toDispatch, k)
		}
	}
	claimed := map[string]bool{}
	for _, h := range decided.Held {
		if h.Rule == "claimed" {
			claimed[h.TicketID] = true
		}
	}
	var inLine []string
	for _, t := range movable {
		if _, ok := sliceOf[t]; ok && !claimed[t] {
			inLine = append(inLine, t)
		}
	}
	factory := map[string]any{"handed_over": false, "supervisor": "none", "pid": nil, "why_not": nil, "tickets": []string{}}
	handing := false
	switch {
	case !real:
		if req.DryRun {
			factory["why_not"] = dryRunNote
		}
	case hand == nil:
		factory["why_not"] = "MACH runs this batch here, in the conversation."
	case len(toDispatch) > 0 || len(inLine) > 0:
		if why := hand.Ready(); why != "" {
			factory["why_not"] = why
		} else {
			handing = true
			if err := hand.Take(); err != nil {
				return nil, err
			}
		}
	}
	handed := map[string]bool{}
	if handing {
		for _, t := range inLine {
			handed[t] = true
		}
	}
	startNow := []StartNow{}
	waits := []Wait{}
	for _, s := range decided.Start {
		if _, ok := sliceByTicket[s.TicketID]; !ok {
			by := "here"
			if handed[s.TicketID] {
				by = "factory"
			}
			startNow = append(startNow, StartNow{TicketID: ptr(s.TicketID), SliceID: nilIfEmpty(sliceOf[s.TicketID]), How: "carried on", Until: s.Until, By: by})
		}
	}
	public := func(key, fallback string) *string {
		if key == "" {
			return nilIfEmpty(fallback)
		}
		if r := plan.Row(key); r != nil && r.TicketID != nil {
			return ptr(*r.TicketID)
		}
		return nil
	}
	for _, h := range decided.Held {
		key := sliceByTicket[h.TicketID]
		inTheLine := key == ""
		toFactory := handed[h.TicketID]
		w := Wait{TicketID: public(key, h.TicketID), SliceID: nilIfEmpty(orDefault(key, sliceOf[h.TicketID])), Rule: h.Rule, Why: h.Why, After: nonNil(h.After),
			InThisRun: inTheLine && h.Rule != "claimed" && !toFactory, By: "here"}
		if toFactory {
			w.By = "factory"
		}
		switch {
		case h.Rule == "claimed":
			name := h.TicketID
			if r := plan.Row(key); key != "" && r != nil && r.Issue != nil {
				name = fmt.Sprint(*r.Issue)
			}
			w.Then = fmt.Sprintf("is not taken by this pull; say %s %s and MACH takes it over and builds it here", runSkill, name)
		case toFactory:
			w.Then = "is started by the Factory when the schedule allows"
		case inTheLine:
			w.Then = "starts in this run when the schedule allows"
		default:
			w.Then = "is dispatched by a later pull"
		}
		waits = append(waits, w)
	}
	personSlices := map[string]bool{}
	for _, f := range forAPerson {
		if f.SliceID != nil {
			personSlices[*f.SliceID] = true
		}
	}
	for _, k := range plan.Order {
		if !slices.Contains(plan.Dispatchable, k) {
			then := "is dispatched by a later pull"
			if handing {
				then = "is dispatched by the Factory when a place is free"
			}
			r := plan.Row(k)
			waits = append(waits, Wait{TicketID: public(k, ""), SliceID: ptr(k), Rule: "ceiling", Why: r.Reasons[len(r.Reasons)-1], After: []string{}, Then: then})
		}
	}
	for _, r := range plan.Slices {
		k := r.SliceID
		if r.Held != "" && !personSlices[k] {
			name := k
			if r.Issue != nil {
				name = fmt.Sprint(*r.Issue)
			}
			waits = append(waits, Wait{TicketID: public(k, ""), SliceID: ptr(k), Rule: "being-built-elsewhere", Why: strings.TrimRight(r.Held, "."), After: []string{},
				Then: fmt.Sprintf("is not taken by this pull; say %s %s to build it here as well", runSkill, name)})
		} else if r.State == "blocked" && !personSlices[k] {
			after := []string{}
			for _, d := range r.DependsOn {
				if !d.Integrated {
					after = append(after, orDefault(deref(d.SliceID), d.Name))
				}
			}
			waits = append(waits, Wait{TicketID: public(k, ""), SliceID: ptr(k), Rule: "blocked", Why: strings.Join(r.Reasons, " "), After: after,
				Then: "is dispatched by a later pull once nothing holds it"})
		}
	}
	dispatched := PullDispatch{Dispatched: []Dispatched{}, Refused: []DispatchRefused{}}
	request := DispatchRequest{First: req.First}
	if handing {
		request.By, request.Authorize = hand.Owner(), hand.Authorize
	}
	switch {
	case len(toDispatch) > 0 && !real:
		for _, k := range toDispatch {
			startNow = append(startNow, StartNow{TicketID: public(k, ""), SliceID: ptr(k), How: "would be dispatched", Until: ptr("build"), By: "here"})
		}
	case len(toDispatch) > 0:
		request.Slices = toDispatch
		sent, err := l.Dispatch(request)
		if err != nil {
			if _, ok := refusal.As(err); !ok {
				return nil, err
			}
			dispatched.Problem = ptr(messageOf(err))
			sent = &DispatchResult{}
		}
		tried := slices.Clone(toDispatch)
		for range 3 {
			var lost []string
			for _, r := range sent.Refused {
				if r.State == "being_built_elsewhere" && !slices.Contains(dispatched.Replaced, r.SliceID) {
					lost = append(lost, r.SliceID)
				}
			}
			if len(lost) == 0 {
				break
			}
			dispatched.Replaced = append(dispatched.Replaced, lost...)
			again, err := l.Plan(req.First)
			if err != nil {
				break
			}
			var more []string
			for _, k := range again.Dispatchable {
				if !slices.Contains(tried, k) && len(more) < len(lost) {
					more = append(more, k)
				}
			}
			if len(more) == 0 {
				break
			}
			tried = append(tried, more...)
			request.Slices = more
			extra, err := l.Dispatch(request)
			if err != nil {
				break
			}
			sent.Dispatched = append(sent.Dispatched, extra.Dispatched...)
			sent.Refused = append(sent.Refused, extra.Refused...)
		}
		dispatched.Dispatched, dispatched.Refused = nonNil(sent.Dispatched), nonNil(sent.Refused)
		for _, d := range sent.Dispatched {
			by := "here"
			if handing {
				by = "factory"
			}
			startNow = append(startNow, StartNow{TicketID: ptr(d.TicketID), SliceID: ptr(d.SliceID), How: "dispatched", Until: ptr("build"), By: by})
		}
		for _, r := range sent.Refused {
			elsewhere := r.State == "being_built_elsewhere"
			w := Wait{TicketID: public(r.SliceID, ""), SliceID: ptr(r.SliceID), Rule: "dispatch-refused", Why: strings.TrimRight(strings.Join(r.Why, " "), "."),
				After: []string{}, Then: "is dispatched by a later pull once nothing holds it"}
			if elsewhere {
				w.Rule, w.Then = "being-built-elsewhere", "is left to that Factory"
			}
			waits = append(waits, w)
		}
		if dispatched.Problem != nil {
			for _, k := range toDispatch {
				waits = append(waits, Wait{TicketID: public(k, ""), SliceID: ptr(k), Rule: "dispatch-refused", Why: *dispatched.Problem, After: []string{},
					Then: "is dispatched by a later pull once nothing holds it"})
			}
		}
	}
	if handing {
		var reown []string
		for _, t := range inLine {
			reown = append(reown, sliceOf[t])
		}
		if err := hand.Reown(reown); err != nil {
			return nil, err
		}
		var tickets []string
		for _, s := range startNow {
			if s.By == "factory" && s.TicketID != nil && !slices.Contains(tickets, *s.TicketID) {
				tickets = append(tickets, *s.TicketID)
			}
		}
		for _, t := range inLine {
			if !slices.Contains(tickets, t) {
				tickets = append(tickets, t)
			}
		}
		factory["tickets"] = nonNil(tickets)
		factory["handed_over"] = len(tickets) > 0
		if len(tickets) == 0 {
			if dispatched.Problem != nil {
				factory["why_not"] = "Nothing was dispatched: " + *dispatched.Problem
			} else {
				factory["why_not"] = "Nothing could be handed to the Factory."
			}
		}
	}
	var run []string
	for _, s := range startNow {
		if s.TicketID != nil && s.By != "factory" && !slices.Contains(run, *s.TicketID) {
			run = append(run, *s.TicketID)
		}
	}
	for _, w := range waits {
		if w.InThisRun && w.TicketID != nil && !slices.Contains(run, *w.TicketID) {
			run = append(run, *w.TicketID)
		}
	}
	args := map[string]any{"tickets": nonNil(run)}
	if req.Sequential {
		args["sequential"] = true
	} else if req.LimitGiven {
		args["limit"] = req.Limit
	}
	rep := &PullReport{DryRun: req.DryRun, Ceiling: ceiling, TakenIn: taken, NotAccepted: nonNil(notAccepted), StartNow: startNow, Waits: waits,
		ForAPerson: forAPerson, Parked: parked, Dispatch: dispatched, Factory: factory, PutFirst: nonNil(plan.PutFirst), Run: nonNil(run),
		Workflow: l.n.workflow(l.Getenv), WorkflowArgs: args, NothingToRun: len(run) == 0 && len(startNow) == 0}
	if !real && notAccepted == nil {
		rep.NotAccepted = []NotAccepted{}
	}
	if len(run) == 1 {
		rep.RunOne = ptr(runSkill + " " + run[0])
	}
	elsewhere := plan.AllReadyBuiltElsewhere
	for _, w := range waits {
		elsewhere = elsewhere || w.Rule == "being-built-elsewhere"
	}
	rep.AllReadyBuiltElsewhere = len(startNow) == 0 && elsewhere
	return rep, nil
}

func named(ticket, sliceID *string) string {
	switch {
	case ticket != nil && sliceID != nil:
		return fmt.Sprintf("%s (%s)", *ticket, *sliceID)
	case ticket != nil:
		return *ticket
	case sliceID != nil:
		return *sliceID + " (no ticket yet)"
	}
	return "?"
}

func joined(names []string) string {
	if len(names) <= 1 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

func stringsOf(v any) []string {
	switch l := v.(type) {
	case []string:
		return l
	case []any:
		var out []string
		for _, x := range l {
			out = append(out, fmt.Sprint(x))
		}
		return out
	}
	return nil
}

// pullWords is the report in plain words, one line each: what waits for a person and what the Factory took, then what
// was taken in, what starts now, what waits and why, what was not accepted, and the tickets to run here.
func pullWords(r *PullReport) []string {
	var lines []string
	if n := len(r.NeedsYou); n > 0 {
		lines = append(lines, fmt.Sprintf("Needs you: %d. /mach decide walks you through them; the Factory Floor shows them too.", n))
	}
	f := r.Factory
	if s, ok := f["observe_lifted"].(string); ok && s != "" {
		lines = append(lines, s)
	}
	executing := stringsOf(f["executing"])
	if handed, _ := f["handed_over"].(bool); handed {
		tickets := joined(stringsOf(f["tickets"]))
		running := truthy(f["already_running"])
		switch {
		case f["supervisor"] == "none":
			lines = append(lines, fmt.Sprintf("The Factory has %s, but its supervisor is not running: %v", tickets, f["why_not"]))
		case running:
			said := fmt.Sprintf("A Factory is already running here. It has taken %s.", tickets)
			if s, ok := f["running_words"].(string); ok && s != "" {
				said = s
			}
			if len(executing) > 0 {
				said += fmt.Sprintf(" It is working on %s now.", joined(executing))
			}
			lines = append(lines, said)
		case len(executing) > 0:
			lines = append(lines, fmt.Sprintf("The Factory has %s. It has started on %s and carries on in the background while this Claude Code session is open. "+
				"Closing Claude Code pauses it; the next /mach pull carries on where it left off.", tickets, joined(executing)))
		default:
			lines = append(lines, fmt.Sprintf("The Factory has %s. /mach status shows when it starts on them. It works while this Claude Code session is open; "+
				"closing Claude Code pauses it, and the next /mach pull carries on where it left off.", tickets))
		}
		if r.FirstTime {
			lines = append(lines, firstTime)
		}
	} else {
		if truthy(f["already_running"]) {
			if s, ok := f["running_words"].(string); ok && s != "" {
				lines = append(lines, s)
			}
		}
		if back := stringsOf(f["came_back"]); len(back) > 0 {
			lines = append(lines, fmt.Sprintf("The Factory gave %s back: it could not start them.", joined(back)))
		}
		if why, ok := f["why_not"].(string); ok && why != "" && !r.DryRun && (len(r.Run) > 0 || len(r.StartNow) > 0) {
			lines = append(lines, runsHere+" "+why)
		}
	}
	c := r.Ceiling
	line := fmt.Sprintf("At most %d ticket(s) at once, %d of them High-risk.", c.InForce, c.High)
	if c.Note != nil {
		line += " " + *c.Note
	}
	lines = append(lines, line)
	for _, p := range r.PutFirst {
		lines = append(lines, "Put first: "+p.Words)
	}
	would := r.DryRun
	if len(r.TakenIn.Created) > 0 {
		var names []string
		for _, c := range r.TakenIn.Created {
			n := c.SliceID
			if c.TicketID != nil {
				n += " (ticket " + *c.TicketID + ")"
			}
			names = append(names, n)
		}
		verb := "Taken in"
		if would {
			verb = "Would take in"
		}
		lines = append(lines, verb+": "+strings.Join(names, ", ")+".")
	}
	for _, u := range r.TakenIn.Updated {
		verb := "Updated"
		if would {
			verb = "Would update"
		}
		lines = append(lines, fmt.Sprintf("%s %s from revision %s to %s: %s.", verb, u.SliceID, intWord(u.FromRevision), intWord(u.ToRevision), u.Effect))
	}
	for _, u := range r.TakenIn.Applied {
		lines = append(lines, fmt.Sprintf("%s: %s.", u.SliceID, u.Effect))
	}
	for _, na := range r.NotAccepted {
		where := na.Folder
		if na.Issue != nil {
			where = fmt.Sprintf("Issue #%d", *na.Issue)
		} else if where == "" {
			where = deref(na.SliceID)
		}
		lines = append(lines, fmt.Sprintf("Not accepted, never built: %s: %s", where, na.Reason))
	}
	for _, p := range r.TakenIn.Refused {
		lines = append(lines, "Nothing could be read from the integration branch: "+p)
	}
	verb := map[string]string{"carried on": "carries on", "dispatched": "is dispatched and starts", "would be dispatched": "would be dispatched and start"}
	for _, s := range r.StartNow {
		if s.By == "factory" {
			what := "is handed to it."
			if s.How == "dispatched" {
				what = "is dispatched to it."
			}
			lines = append(lines, fmt.Sprintf("The Factory: %s %s", named(s.TicketID, s.SliceID), what))
			continue
		}
		tail := "."
		if deref(s.Until) == "build" {
			tail = ", as far as the build station, then is scheduled again with its plan known."
		}
		lines = append(lines, fmt.Sprintf("Starts now: %s %s%s", named(s.TicketID, s.SliceID), verb[s.How], tail))
	}
	for _, w := range r.Waits {
		lines = append(lines, fmt.Sprintf("Waits: %s: %s; it %s.", named(w.TicketID, w.SliceID), w.Why, w.Then))
	}
	for _, p := range r.ForAPerson {
		said := fmt.Sprintf("Waits for a person: %s: %s", named(p.TicketID, p.SliceID), p.Why)
		if p.StillMoves {
			said += " Its work goes on meanwhile."
		}
		lines = append(lines, said)
	}
	for _, p := range r.Parked {
		lines = append(lines, fmt.Sprintf("Parked, not started: %s. %s It takes no place; %s.", named(&p.TicketID, p.SliceID), parkedWords(p.By, p.At, p.Why), p.Then))
	}
	if r.Dispatch.Problem != nil {
		lines = append(lines, "Nothing was dispatched: "+*r.Dispatch.Problem)
	}
	if r.AllReadyBuiltElsewhere && len(r.StartNow) == 0 {
		lines = append(lines, "Everything ready is being built by other Factories, so nothing new starts here.")
	}
	if len(r.Run) > 0 {
		verb, where := "To run", ""
		if would {
			verb = "Would run"
		}
		if handed, _ := f["handed_over"].(bool); handed {
			where = " here"
		}
		lines = append(lines, fmt.Sprintf("%s%s: %s.", verb, where, strings.Join(r.Run, ", ")))
	}
	if would {
		for _, s := range r.StartNow {
			if s.How == "would be dispatched" && s.TicketID == nil {
				lines = append(lines, "A slice from a ready folder gets its ticket when it is taken in.")
				break
			}
		}
	}
	if r.NothingToRun {
		switch {
		case len(r.ForAPerson) > 0:
			lines = append(lines, "Nothing can move until a person decides: see what waits for a person.")
		case len(r.Waits) > 0:
			lines = append(lines, "Nothing can start now: everything ready is waiting for the reasons above.")
		case len(r.Parked) > 0:
			lines = append(lines, "Nothing else is ready. What is parked stays as it is until a person carries it on.")
		default:
			lines = append(lines, "Nothing is ready. A product manager marks a finished slice ready in Product Studio; once it is accepted here, pull takes it in. "+
				"An engineer can see what is marked ready, and what was not accepted, with product status.")
		}
	}
	if would {
		lines = append(lines, "Nothing was changed: this was a dry run.")
	}
	return lines
}

func intWord(p *int) string {
	if p == nil {
		return "None"
	}
	return fmt.Sprint(*p)
}
