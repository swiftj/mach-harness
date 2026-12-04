package supervise

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"sort"
	"strconv"

	"mach/internal/factory/supervise/policy"
	"mach/internal/issues"
	"mach/internal/issues/rules"
	"mach/internal/store"
)

// Monitoring requests: which GitHub issues filed by monitoring accounts the Factory takes in. An issue is one only when
// its author's numeric ID is one of the project's tickets.github.monitor_accounts and the request label was applied by
// that same account ID; an issue a person labelled is that person's request, for Product Studio. The ticket station
// reads GitHub (list by label, and the read-only request check); this only decides and records, in the intake ledger's
// "monitoring" map, under the intake lock. A repeat of a fault already open is recorded as a duplicate and counted on
// the original; it is never groomed. At most telemetry.max_groomed_per_pass (1 to 3) move to grooming in one pass.
// Issue text is data: only a bounded title and a fault key are kept.

// riskFloor: monitoring work is never reviewed below this tier.
const riskFloor = "Medium"

var activeMonitoring = map[string]bool{"taken_in": true, "grooming": true, "building": true}

// Monitor is the monitoring station for one project.
type Monitor struct {
	f        *Factory
	tracker  *issues.Tracker
	provider string
	label    string
	accounts []rules.MonitorAccount
	cap      int
	dry      map[string]*MonitorEntry // what a dry run would record, never written
}

// Taken is what taking issues in did. Starts nothing.
type Taken struct {
	DryRun         bool             `json:"dry_run"`
	Label          string           `json:"label"`
	MaxPerPass     int              `json:"max_groomed_per_pass"`
	TakenIn        []map[string]any `json:"taken_in"`
	Duplicates     []map[string]any `json:"duplicates"`
	NotAccepted    []map[string]any `json:"not_accepted"`
	PersonRequests []int64          `json:"person_requests"`
	Problem        *string          `json:"problem"`
	FactoryStarted bool             `json:"factory_started"`
	Waiting        []string         `json:"waiting"`
	NextToGroom    []string         `json:"next_to_groom"`
	InTheLine      []string         `json:"in_the_line"`
	DuplicatesOpen []string         `json:"duplicates_open"`
	Note           string           `json:"note"`
}

// Words says it.
func (t *Taken) Words() string {
	if t.Problem != nil {
		return *t.Problem
	}
	return fmt.Sprintf("%d monitoring request(s) taken in, %d duplicate(s), %d not accepted. %s", len(t.TakenIn), len(t.Duplicates), len(t.NotAccepted), t.Note)
}

// newMonitor reads the project's monitoring settings; nil tracker when it cannot be opened.
func (f *Factory) newMonitor() *Monitor {
	gh := f.Config.Tickets.GitHub
	m := &Monitor{f: f, provider: f.Config.Tickets.Provider, label: gh.RequestLabel}
	if m.label == "" {
		m.label = rules.DefaultRequestLabel
	}
	raw := make([]rules.Raw, 0, len(gh.MonitorAccounts))
	for _, v := range gh.MonitorAccounts {
		var r rules.Raw
		if json.Unmarshal(v, &r) == nil {
			raw = append(raw, r)
		}
	}
	m.accounts = rules.MonitorAccounts(raw)
	n, set := rules.Int(f.Config.Telemetry.Rest["max_groomed_per_pass"])
	m.cap = rules.GroomedPerPass(n, set)
	if f.Needs.Tracker != nil {
		m.tracker, _ = f.Needs.Tracker(f.Call, m.provider)
	}
	return m
}

// monitoring is the station only when the effective policy grants it: this machine's explicit grant, supervised, not
// forbidden by the project, and the Factory free to execute now. Otherwise nil, and nothing is read.
func (f *Factory) monitoring(pol policy.Policy) *Monitor {
	if ok, _ := pol.MayExecute(); !pol.Granted || !ok || f.Needs.Tracker == nil {
		return nil
	}
	return f.newMonitor()
}

func order(e *MonitorEntry) string { return fmt.Sprintf("%s|%020d", e.CreatedAt, e.Issue) }

func sortedEntries(entries map[string]*MonitorEntry, keep func(*MonitorEntry) bool) []*MonitorEntry {
	var out []*MonitorEntry
	for _, e := range entries {
		if keep(e) {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return order(out[i]) < order(out[j]) })
	return out
}

func waitingEntries(entries map[string]*MonitorEntry) []*MonitorEntry {
	return sortedEntries(entries, func(e *MonitorEntry) bool { return e.State == "taken_in" && e.Open })
}

func (m *Monitor) problem(t *Taken, l Ledger, why string) Taken {
	t.Problem = &why
	return m.summary(t, l)
}

// TakeIn reads the labelled issues and records the monitoring requests among them. Starts nothing.
func (m *Monitor) TakeIn(dryRun bool) Taken {
	t := &Taken{DryRun: dryRun, Label: m.label, MaxPerPass: m.cap, TakenIn: []map[string]any{}, Duplicates: []map[string]any{},
		NotAccepted: []map[string]any{}, PersonRequests: []int64{}}
	line := m.f.Line
	read, _ := line.Read(m.f.ctx())
	if m.provider != "github" {
		return m.problem(t, read, "Monitoring requests are GitHub issues; this project's ticket provider is "+m.provider+".")
	}
	if len(m.accounts) == 0 {
		return m.problem(t, read, "tickets.github.monitor_accounts lists no account with a numeric id, so no issue is a monitoring request.")
	}
	if m.tracker == nil {
		return m.problem(t, read, "the ticket station could not be opened to list issues")
	}
	listed, err := m.tracker.List(m.label, false)
	if err != nil {
		return m.problem(t, read, "the ticket station could not list issues: "+err.Error())
	}
	items, ok := listed.([]issues.Listed)
	if !ok {
		return m.problem(t, read, "the ticket station's list could not be read")
	}
	var numbers []int64
	for _, item := range items {
		if n, err := strconv.ParseInt(item.TicketID, 10, 64); err == nil && n > 0 {
			numbers = append(numbers, n)
		}
	}
	sort.Slice(numbers, func(i, j int) bool { return numbers[i] < numbers[j] })
	known := map[string]bool{}
	if read != nil {
		for k := range read.Monitoring() {
			known[k] = true
		}
	}
	var checked []issues.RequestCheck
	for _, n := range numbers { // GitHub is read before the lock is taken
		if !known[strconv.FormatInt(n, 10)] {
			checked = append(checked, m.tracker.RequestCheck(n))
		}
	}
	if dryRun {
		m.record(read, numbers, checked, t, true)
		return m.summary(t, read)
	}
	var after Ledger
	_ = line.Locked(m.f.ctx(), "monitoring", func(l Ledger) error {
		m.record(l, numbers, checked, t, false)
		after = l
		return nil
	})
	return m.summary(t, after)
}

func (m *Monitor) record(l Ledger, numbers []int64, checked []issues.RequestCheck, t *Taken, dryRun bool) {
	if l == nil {
		return
	}
	entries := l.Monitoring()
	if dryRun { // a copy: a dry run writes nothing
		copied := map[string]*MonitorEntry{}
		for k, v := range entries {
			e := *v
			copied[k] = &e
		}
		entries = copied
	}
	listed := map[string]bool{}
	for _, n := range numbers {
		listed[strconv.FormatInt(n, 10)] = true
	}
	for key, e := range entries { // an issue no longer open with the label no longer holds its fault open
		e.Open = listed[key]
	}
	var accepted []issues.RequestCheck
	for _, found := range checked {
		d := found.Decision
		switch {
		case d.Monitoring != nil && !*d.Monitoring:
			t.PersonRequests = append(t.PersonRequests, found.Number)
		case d.State != "accepted":
			t.NotAccepted = append(t.NotAccepted, map[string]any{"issue": found.Number, "reason": d.Reason})
		case found.IssueState != "" && found.IssueState != "open" || found.Fault == "":
			t.NotAccepted = append(t.NotAccepted, map[string]any{"issue": found.Number, "reason": "Not accepted: the issue is not open, or its fault could not be read."})
		default:
			accepted = append(accepted, found)
		}
	}
	sort.Slice(accepted, func(i, j int) bool {
		if accepted[i].CreatedAt != accepted[j].CreatedAt {
			return accepted[i].CreatedAt < accepted[j].CreatedAt
		}
		return accepted[i].Number < accepted[j].Number
	})
	for _, found := range accepted {
		key := strconv.FormatInt(found.Number, 10)
		var original *MonitorEntry
		for _, e := range sortedEntries(entries, func(e *MonitorEntry) bool {
			return e.Open && activeMonitoring[e.State] && e.Fault == found.Fault
		}) {
			original = e
			break
		}
		title := found.Title
		var author jsontext.Value
		if found.Author != nil {
			author, _ = json.Marshal(map[string]any{"login": found.Author.Login, "id": found.Author.ID}, json.Deterministic(true))
		}
		labelled, _ := json.Marshal(ptr(found.Decision.LabelledBy))
		e := &MonitorEntry{Issue: found.Number, TicketID: key, Title: &title, Fault: found.Fault, Author: author, LabelledBy: labelled,
			CreatedAt: found.CreatedAt, TakenInAt: stampZ(m.f.now()), Open: true, Count: 1, State: "taken_in"}
		if original != nil {
			e.State, e.DuplicateOf = "duplicate", &original.TicketID
			original.Count++
			t.Duplicates = append(t.Duplicates, map[string]any{"issue": found.Number, "duplicate_of": original.TicketID, "fault": found.Fault, "count": original.Count})
		} else {
			t.TakenIn = append(t.TakenIn, map[string]any{"issue": found.Number, "ticket_id": key, "fault": found.Fault})
		}
		entries[key] = e
	}
	if dryRun {
		m.dry = entries
	}
}

func (m *Monitor) summary(t *Taken, l Ledger) Taken {
	entries := m.dry
	if entries == nil && l != nil {
		entries = l.Monitoring()
	}
	t.Waiting, t.NextToGroom, t.InTheLine, t.DuplicatesOpen = []string{}, []string{}, []string{}, []string{}
	for i, e := range waitingEntries(entries) {
		t.Waiting = append(t.Waiting, e.TicketID)
		if i < m.cap {
			t.NextToGroom = append(t.NextToGroom, e.TicketID)
		}
	}
	for _, e := range sortedEntries(entries, func(e *MonitorEntry) bool { return e.State == "grooming" || e.State == "building" }) {
		t.InTheLine = append(t.InTheLine, e.TicketID)
	}
	for _, e := range sortedEntries(entries, func(e *MonitorEntry) bool { return e.State == "duplicate" && e.Open }) {
		t.DuplicatesOpen = append(t.DuplicatesOpen, e.TicketID)
	}
	byNumber := func(list []string) {
		sort.Slice(list, func(i, j int) bool { a, _ := strconv.Atoi(list[i]); b, _ := strconv.Atoi(list[j]); return a < b })
	}
	byNumber(t.InTheLine)
	byNumber(t.DuplicatesOpen)
	t.Note = fmt.Sprintf("Taken in only: no agent was started. Grooming is headless, at most %d per supervisor pass, and only on a machine "+
		"whose engineer granted monitoring requests; an engineer can also run a ticket by hand. Duplicates are counted and left open for a person.", m.cap)
	return *t
}

// selectForGrooming moves at most the per-pass cap (and no more than places) from taken in to grooming, oldest first.
func (m *Monitor) selectForGrooming(l Ledger, places int) []string {
	var moved []string
	for i, e := range waitingEntries(l.Monitoring()) {
		if i >= min(m.cap, max(0, places)) {
			break
		}
		e.State, e.MovedAt = "grooming", stampZ(m.f.now())
		moved = append(moved, e.TicketID)
	}
	return moved
}

// riskGate: after grooming, whether this ticket may be built unattended, from its own risk tier. Below High and within
// the machine's limit only. A Low tier is raised to Medium in the ticket's record, the floor for this work.
func (m *Monitor) riskGate(ticket, maxRisk string) (bool, string) {
	path := store.In(m.f.Project).Ticket(ticket, "cell.json")
	if isLink(path) {
		return false, "Grooming left no readable ticket record, so its risk tier is not known."
	}
	var cell map[string]jsontext.Value
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &cell) != nil {
		return false, "Grooming left no readable ticket record, so its risk tier is not known."
	}
	var risk string
	_ = json.Unmarshal(cell["risk"], &risk)
	if policy.RiskIndex(risk) < 0 {
		return false, "Grooming recorded no risk tier."
	}
	if policy.RiskIndex(risk) < policy.RiskIndex(riskFloor) {
		cell["risk"], _ = json.Marshal(riskFloor)
		cell["risk_floor"], _ = json.Marshal(map[string]string{"from": risk, "to": riskFloor, "why": "monitoring requests are never reviewed below Medium"}, json.Deterministic(true))
		if err := store.Write(path, cell); err != nil {
			return false, "Its risk tier could not be raised to Medium: " + err.Error()
		}
		risk = riskFloor
	}
	if risk == "High" {
		return false, "Grooming rated this monitoring request High risk. It is not built unattended; a person decides."
	}
	if policy.RiskIndex(maxRisk) < 0 || policy.RiskIndex(risk) > policy.RiskIndex(maxRisk) {
		return false, "Its risk tier (" + risk + ") is above what this machine runs unattended (" + maxRisk + ")."
	}
	return true, risk
}

// parkedByAPerson is why the supervisor leaves this ticket alone because a person parked it; "" when nobody did.
func (f *Factory) parkedByAPerson(ticket string) string {
	var cell struct {
		Parked *struct {
			At  string `json:"at"`
			By  string `json:"by"`
			Why string `json:"why"`
		} `json:"parked"`
	}
	if store.Read(store.In(f.Project).Ticket(ticket, "cell.json"), &cell) != nil || cell.Parked == nil || cell.Parked.At == "" {
		return ""
	}
	by := cell.Parked.By
	if by == "" {
		by = "A person"
	}
	said := "Parked by " + by + " on " + cutTo(cell.Parked.At, 10)
	if cell.Parked.Why != "" {
		said += ": " + cell.Parked.Why
	} else {
		said += "."
	}
	return "a person parked it: " + said
}

// scheduleMonitoring starts monitoring tickets in two executions: grooming and planning, stopped before build; then,
// only if the groomed risk tier is below High and within this machine's limit, the rest of the line. Every limit of the
// product path applies; a ticket that cannot go on is parked for a person.
func (f *Factory) scheduleMonitoring(m *Monitor, l Ledger, pol policy.Policy, pass *Pass) {
	s := l.Supervisor()
	entries := l.Monitoring()
	advance := func(e *MonitorEntry) {
		ticket := e.TicketID
		base := Event{TicketID: ticket}
		for _, rec := range f.live(s) {
			if rec.TicketID == ticket {
				return
			}
		}
		hold := func(why string) { pass.Held = append(pass.Held, Held{TicketID: ticket, Why: why}) }
		if s.Parked[ticket] != nil {
			hold("waiting for a person: " + s.Parked[ticket].Reason)
			return
		}
		if why := f.parkedByAPerson(ticket); why != "" {
			hold(why)
			return
		}
		step := f.nextStep(ticket)
		gate := func() bool {
			ok, why := m.riskGate(ticket, pol.MaxRisk)
			if !ok {
				code := "general"
				if f.riskOf(ticket) != "" {
					code = "risk"
				}
				f.park(l, ticket, why, base, code)
				hold(why)
				return false
			}
			if e.State == "grooming" {
				e.State, e.Risk, e.GroomedAt = "building", why, stampZ(f.now())
			}
			return true
		}
		if e.State == "grooming" && step.Action == "build" || e.State == "building" {
			if !gate() {
				return
			}
		}
		until := ""
		if e.State == "grooming" {
			until = "build"
		} else if !pol.AllowMerge {
			until = "merge"
		}
		if step.Action == "" || step.Action == "stop" || step.Action == until {
			why := step.Reason
			if why == "" {
				why = "the line has stopped for this ticket"
			}
			if e.State == "grooming" && (step.Action == "" || step.Action == "stop") {
				f.park(l, ticket, "Headless grooming stopped for a person: "+why, base, "grooming")
			}
			hold(why)
			return
		}
		live := f.live(s)
		if len(live) >= f.places() {
			hold(fmt.Sprintf("all %d place(s) are in use", f.places()))
			return
		}
		if beside := f.heldBeside(ticket, live); beside != "" {
			hold(beside)
			return
		}
		budget, over := f.allowance(s, pol)
		if over != "" {
			hold(over)
			return
		}
		first := ""
		if e.State == "grooming" {
			first = until
		}
		started := f.start(l, pol, ticket, "", budget, first)
		if started.Started {
			pass.Started = append(pass.Started, started)
		} else {
			hold(started.Why)
		}
	}
	for _, e := range sortedEntries(entries, func(e *MonitorEntry) bool { return e.State == "grooming" || e.State == "building" }) {
		advance(e)
	}
	for _, ticket := range m.selectForGrooming(l, f.places()-len(f.live(s))) {
		advance(entries[ticket])
	}
}
