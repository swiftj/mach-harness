package intake

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json/v2"
	"fmt"
	"io"
	"mach/internal/work"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"mach/internal/factory/intake/specs"
	"mach/internal/gitx"
	"mach/internal/issues"
	"mach/internal/store"
)

// DepState is one dependency of a slice as the plan sees it.
type DepState struct {
	SliceID    *string `json:"slice_id"`
	Issue      *int    `json:"issue,omitzero"`
	Name       string  `json:"name"`
	Integrated bool    `json:"integrated"`
	State      string  `json:"state"`
	From       string  `json:"from,omitzero"` // a person's amendment added it
	Unknown    bool    `json:"unknown,omitzero"`
	// Proposed: it is a slice product has shared and not marked ready yet (0.53.0). The slice waits for it, as for any
	// slice not shipped; it is not unknown.
	Proposed bool `json:"proposed,omitzero"`
}

// proposedState is a dependency's state while it is a proposal.
const proposedState = "proposed (product has not marked it ready yet)"

// proposedDep is the dependency as the ledger last saw it on GitHub when it is a proposal: its name ("#12 (SLICE-012)")
// and slice ID ("" when its marker names none); ok false when it is not one.
func proposedDep(led *Ledger, d Dep) (string, string, bool) {
	if d.Issue != nil {
		if p := led.Proposed[fmt.Sprint(*d.Issue)]; p != nil {
			if p.SliceID != nil {
				return fmt.Sprintf("#%d (%s)", *d.Issue, *p.SliceID), *p.SliceID, true
			}
			return fmt.Sprintf("#%d", *d.Issue), "", true
		}
		return "", "", false
	}
	if d.SliceID != nil {
		for _, n := range sortedMapKeys(led.Proposed) {
			if p := led.Proposed[n]; p.SliceID != nil && *p.SliceID == *d.SliceID {
				return fmt.Sprintf("#%s (%s)", n, *p.SliceID), *p.SliceID, true
			}
		}
	}
	return "", "", false
}

// ParkedRow is who parked a ticket, when and why.
type ParkedRow struct {
	By    string `json:"by"`
	At    string `json:"at"`
	Why   string `json:"why"`
	Words string `json:"words"`
}

// Row is one slice's state in the plan, and the reasons for it.
type Row struct {
	SliceID             string     `json:"slice_id"`
	Title               *string    `json:"title"`
	Issue               *int       `json:"issue"`
	Epic                EpicRef    `json:"epic"`
	Revision            int        `json:"revision"`
	TicketID            *string    `json:"ticket_id"`
	Source              string     `json:"source"`
	DependsOn           []DepState `json:"depends_on"`
	Reasons             []string   `json:"reasons"`
	Stale               []string   `json:"stale"`
	NeedsPerson         bool       `json:"needs_person"`
	Dispatchable        bool       `json:"dispatchable"`
	Stage               *string    `json:"stage"`
	Holds               []string   `json:"holds"`
	Refusals            []string   `json:"refusals"`
	State               string     `json:"state"` // completed, active, ready, blocked
	Interrupted         bool       `json:"interrupted,omitzero"`
	Abandoned           bool       `json:"abandoned,omitzero"`
	Elsewhere           bool       `json:"elsewhere,omitzero"`
	IntegratedCommit    *string    `json:"integrated_commit,omitzero"`
	Parked              *ParkedRow `json:"parked,omitzero"`
	WaitingFor          string     `json:"waiting_for,omitzero"`
	WaitsForDependency  bool       `json:"waits_for_dependency,omitzero"`
	Question            bool       `json:"question,omitzero"`
	Baseline            string     `json:"baseline,omitzero"`
	BeingBuiltElsewhere string     `json:"being_built_elsewhere,omitzero"`
	Held                string     `json:"held,omitzero"`
	Warnings            []string   `json:"warnings,omitzero"`
	StandIn             string     `json:"stand_in,omitzero"` // pull's dry run: a ready folder's slice with no ticket yet
}

// PutFirst is where one slice a person put first stands.
type PutFirst struct {
	SliceID string `json:"slice_id"`
	State   string `json:"state"`
	First   bool   `json:"first"`
	Words   string `json:"words"`
}

// Runnable is dispatched work the line can move now.
type Runnable struct {
	SliceID  string  `json:"slice_id"`
	TicketID *string `json:"ticket_id"`
	Next     string  `json:"next"`
}

// ParkedTicket is a ticket a person parked.
type ParkedTicket struct {
	SliceID  string  `json:"slice_id"`
	TicketID *string `json:"ticket_id"`
	ParkedRow
}

// Plan is the dependency-aware execution plan: every slice's state, and why.
type Plan struct {
	Source                 map[string]any `json:"source"`
	SourceProblems         []string       `json:"source_problems"`
	Notes                  []string       `json:"notes"`
	LastIntake             *string        `json:"last_intake"`
	IntakeIsCurrent        bool           `json:"intake_is_current"`
	Limits                 map[string]int `json:"limits"`
	Counts                 map[string]int `json:"counts"`
	Cycles                 [][]string     `json:"cycles"`
	Order                  []string       `json:"order"`
	Dispatchable           []string       `json:"dispatchable"`
	WaitingForAPlace       []string       `json:"waiting_for_a_place"`
	NeedsPerson            []string       `json:"needs_person"`
	BeingBuiltElsewhere    []string       `json:"being_built_elsewhere"`
	AllReadyBuiltElsewhere bool           `json:"all_ready_built_elsewhere"`
	Runnable               []Runnable     `json:"runnable"`
	Parked                 []ParkedTicket `json:"parked"`
	Slices                 []*Row         `json:"slices"`
	PutFirst               []PutFirst     `json:"put_first,omitzero"`
	FactoryStarted         bool           `json:"factory_started"`
	integrationHead        string
	branch                 string
}

// IntegrationHead is the local integration branch's head the plan was made at.
func (p *Plan) IntegrationHead() string { return p.integrationHead }

// Row is a slice's row, nil when the plan has none.
func (p *Plan) Row(sliceID string) *Row {
	for _, r := range p.Slices {
		if r.SliceID == sliceID {
			return r
		}
	}
	return nil
}

type depName struct {
	name  string
	found string // the slice in the ledger, "" when this Factory does not have it
	dep   Dep
	added string // a person's amendment added it: where it came from
}

func resolveDep(d Dep, entries map[string]*Entry) (string, string) {
	if d.SliceID != nil {
		if entries[*d.SliceID] != nil {
			return *d.SliceID, *d.SliceID
		}
		return *d.SliceID, ""
	}
	issue := deref(d.Issue)
	for _, key := range sortedKeys(entries) {
		e := entries[key]
		if e.Issue != nil && *e.Issue == issue {
			return fmt.Sprintf("#%d (%s)", issue, key), key
		}
		for _, h := range e.History {
			var past struct {
				Issue *int `json:"issue"`
			}
			if json.Unmarshal(h, &past) == nil && past.Issue != nil && *past.Issue == issue {
				return fmt.Sprintf("#%d (%s)", issue, key), key
			}
		}
	}
	return fmt.Sprintf("#%d", issue), ""
}

func sortedKeys(entries map[string]*Entry) []string {
	keys := make([]string, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b string) int {
		if x, y := specs.Number(a), specs.Number(b); x != y {
			return x - y
		}
		return strings.Compare(a, b)
	})
	return keys
}

// dependsInForce is a slice's dependencies: those Product Studio handed over, then those its ticket's amendments added.
func (l *Line) dependsInForce(key string, e *Entry, entries map[string]*Entry) []depName {
	var out []depName
	known := map[string]bool{}
	for _, d := range e.Depends {
		name, found := resolveDep(d, entries)
		out = append(out, depName{name: name, found: found, dep: d})
		if d.SliceID != nil {
			known[*d.SliceID] = true
		} else if found != "" {
			known[found] = true
		}
	}
	ticket := e.Ticket()
	if ticket == "" || !work.TicketIDRE.MatchString(ticket) {
		return out
	}
	c := l.readCell(ticket)
	if c == nil || (c.Product != nil && c.Product.SliceID != "" && c.Product.SliceID != key) {
		return out
	}
	for _, a := range c.DependenciesInForce() {
		if a.SliceID == key || known[a.SliceID] {
			continue
		}
		d := Dep{SliceID: ptr(a.SliceID)}
		name, found := resolveDep(d, entries)
		out = append(out, depName{name: name, found: found, dep: d, added: a.Source()})
	}
	return out
}

// findCycles is every dependency cycle, each listed once starting from its lowest-numbered slice.
func findCycles(graph map[string][]string) [][]string {
	var cycles [][]string
	seenCycles := map[string]bool{}
	state := map[string]int{}
	byNumber := func(l []string) []string {
		out := slices.Clone(l)
		slices.SortFunc(out, func(a, b string) int { return specs.Number(a) - specs.Number(b) })
		return out
	}
	var visit func(node string, stack []string)
	visit = func(node string, stack []string) {
		state[node] = 1
		for _, dep := range byNumber(graph[node]) {
			if _, ok := graph[dep]; !ok {
				continue
			}
			switch state[dep] {
			case 1:
				i := slices.Index(stack, dep)
				cycle := slices.Clone(stack[i:])
				start := 0
				for j, n := range cycle {
					if specs.Number(n) < specs.Number(cycle[start]) {
						start = j
					}
				}
				ordered := append(slices.Clone(cycle[start:]), cycle[:start]...)
				if k := strings.Join(ordered, ","); !seenCycles[k] {
					seenCycles[k] = true
					cycles = append(cycles, ordered)
				}
			case 0:
				visit(dep, append(slices.Clone(stack), dep))
			}
		}
		state[node] = 2
	}
	nodes := make([]string, 0, len(graph))
	for n := range graph {
		nodes = append(nodes, n)
	}
	for _, n := range byNumber(nodes) {
		if state[n] == 0 {
			visit(n, []string{n})
		}
	}
	return cycles
}

// Order is the ready slices in the order they go into the line: oldest ready first, except that within one epic the
// product manager's order holds. first are slices a person put first for this one command, in their order.
func Order(ready []string, entries map[string]*Entry, first []string) []string {
	var ahead []string
	for _, k := range first {
		if slices.Contains(ready, k) && !slices.Contains(ahead, k) {
			ahead = append(ahead, k)
		}
	}
	if len(ahead) > 0 {
		var rest []string
		for _, k := range ready {
			if !slices.Contains(ahead, k) {
				rest = append(rest, k)
			}
		}
		return append(ahead, Order(rest, entries, nil)...)
	}
	epicOf := func(k string) string {
		e := entries[k].Epic
		if e.Issue != nil {
			return fmt.Sprintf("#%d", *e.Issue)
		}
		if e.EpicID != nil && *e.EpicID != "" {
			return *e.EpicID
		}
		return k
	}
	oldest := slices.Clone(ready)
	slices.SortStableFunc(oldest, func(a, b string) int {
		if c := strings.Compare(entries[a].ReadyAt, entries[b].ReadyAt); c != 0 {
			return c
		}
		return specs.Number(a) - specs.Number(b)
	})
	queues := map[string][]string{}
	for _, k := range oldest {
		queues[epicOf(k)] = append(queues[epicOf(k)], k)
	}
	for epic, keys := range queues {
		slices.SortStableFunc(keys, func(a, b string) int {
			pa, pb := entries[a].Order, entries[b].Order
			switch {
			case pa != nil && pb == nil:
				return -1
			case pa == nil && pb != nil:
				return 1
			case pa != nil && *pa != *pb:
				return *pa - *pb
			}
			return specs.Number(a) - specs.Number(b)
		})
		queues[epic] = keys
	}
	out := make([]string, 0, len(oldest))
	for _, k := range oldest {
		q := queues[epicOf(k)]
		out = append(out, q[0])
		queues[epicOf(k)] = q[1:]
	}
	return out
}

func isProposed(led *Ledger, d Dep) bool { _, _, ok := proposedDep(led, d); return ok }

func putFirst(key string, r *Row) PutFirst {
	if r == nil {
		return PutFirst{SliceID: key, State: "unknown", Words: fmt.Sprintf("%s is not a slice this Factory has taken in, so it was not put first. "+
			"Check the name with product status; everything else kept its order.", key)}
	}
	p := PutFirst{SliceID: key, State: r.State, First: r.State == "ready" && r.Dispatchable}
	switch {
	case r.State == "ready" && r.Dispatchable:
		p.Words = key + " goes ahead of the other ready slices."
	case r.State == "ready":
		p.Words = key + " is first among the ready slices, but every place in the line is in use. Put it first again on a later pull, once a place is free."
	case r.State == "blocked":
		p.Words = fmt.Sprintf("%s still waits, so it does not go first yet: %s Put it first again once nothing holds it.", key, strings.Join(r.Reasons, " "))
	case r.State == "active":
		p.Words = key + " is already in the line."
	default:
		p.Words = key + " is already built, so there is nothing to put first."
	}
	return p
}

// Plan is the execution plan, read only.
func (l *Line) Plan(first []string) (*Plan, error) { return l.PlanFor(nil, false, first) }

// PlanFor is the plan for a ledger (nil: the one on disk). With record, state changes are written to the ledger and its
// event log, and the status writes they call for are queued. Deterministic: the same ledger, cells and Git history
// always give the same plan.
func (l *Line) PlanFor(led *Ledger, record bool, first []string) (*Plan, error) {
	if led == nil {
		led = l.Read()
	}
	if len(first) > 0 {
		first = ResolveNames(first, led)
	}
	source := l.Integration()
	ref := source.Ref
	entries := led.Slices
	keys := sortedKeys(entries)
	works := map[string]WorkState{}
	for _, k := range keys {
		works[k] = l.Work(entries[k].Ticket(), ref, entries[k].EarlierRuns, true)
	}
	inGit := specs.MergedInGit(l.Ctx, l.Project, ref)
	graph := map[string][]string{}
	names := map[string][]depName{}
	for _, k := range keys {
		names[k] = l.dependsInForce(k, entries[k], entries)
		graph[k] = []string{}
		for _, n := range names[k] {
			if n.found != "" {
				graph[k] = append(graph[k], n.found)
			}
		}
	}
	cycles := findCycles(graph)
	inCycle := map[string][]string{}
	for _, c := range cycles {
		for _, n := range c {
			inCycle[n] = c
		}
	}
	elsewhere := map[string]bool{}
	onMain := map[string]bool{}
	for _, k := range keys {
		e := entries[k]
		there := inGit.Has(k, e.SpecSHA256)
		onMain[k] = there
		st := works[k].Status
		elsewhere[k] = there && (st == "queued" || st == "unticketed" || st == "abandoned")
	}
	inShared := specs.InGit{}
	if source.HasRemote && source.Branch != "" {
		inShared = specs.MergedInGit(l.Ctx, l.Project, "refs/remotes/origin/"+source.Branch)
	}
	integrated := func(k string) bool {
		return (works[k].Status == "integrated" || onMain[k]) && entries[k].ProductPending == nil
	}
	rows := map[string]*Row{}
	for _, k := range keys {
		e, w := entries[k], works[k]
		r := &Row{SliceID: k, Title: e.Title, Issue: e.Issue, Epic: e.Epic, Revision: e.Revision, Source: e.Source, DependsOn: []DepState{},
			Reasons: []string{}, Stale: []string{}, Holds: []string{}, Refusals: []string{}, Stage: nilIfEmpty(w.Stage)}
		if t := e.Ticket(); t != "" {
			r.TicketID = ptr(t)
		}
		for _, n := range names[k] {
			switch {
			case n.found != "":
				done := integrated(n.found)
				state := works[n.found].Status
				if done {
					state = "integrated"
				} else if works[n.found].Parked != nil {
					state = "parked"
				}
				r.DependsOn = append(r.DependsOn, DepState{SliceID: ptr(n.found), Name: n.name, Integrated: done, State: state, From: n.added})
			case !inGit.Slices[deref(n.dep.SliceID)] && !inGit.Issues[deref(n.dep.Issue)] && isProposed(led, n.dep):
				name, sliceID, _ := proposedDep(led, n.dep)
				r.DependsOn = append(r.DependsOn, DepState{SliceID: nilIfEmpty(sliceID), Issue: n.dep.Issue, Name: name, State: proposedState, From: n.added,
					Proposed: true})
			case n.added != "":
				done := inGit.Slices[deref(n.dep.SliceID)]
				ds := DepState{SliceID: n.dep.SliceID, Name: n.name, Integrated: true, Unknown: !done, From: n.added,
					State: "merged (its spec is on the integration branch)"}
				if !done {
					ds.State = "not known to this Factory"
					r.Warnings = append(r.Warnings, fmt.Sprintf("%s, %s, is a slice this Factory has not taken in and whose spec is not on the integration branch, "+
						"so %s is not held back for it. If it is still to come, a person can undo that amendment, or take %s in first.", n.name, n.added, k, n.name))
				}
				r.DependsOn = append(r.DependsOn, ds)
			default:
				done := false
				if n.dep.SliceID != nil {
					done = inGit.Slices[*n.dep.SliceID]
				} else {
					done = inGit.Issues[deref(n.dep.Issue)]
				}
				state := "not taken in by this Factory"
				if done {
					state = "merged (its spec is on the integration branch)"
				}
				r.DependsOn = append(r.DependsOn, DepState{SliceID: n.dep.SliceID, Issue: n.dep.Issue, Name: n.name, Integrated: done, State: state})
			}
		}
		interrupted := w.Status == "active" && w.Stage == "interview" && e.DispatchedAt == nil && w.Parked == nil
		r.Interrupted = interrupted
		r.Abandoned = w.Status == "abandoned"
		switch {
		case elsewhere[k]:
			r.State, r.Elsewhere = "completed", true
			r.Reasons = append(r.Reasons, "Another Factory built it: its approved spec is on the integration branch.")
		case w.Status == "integrated":
			r.State, r.IntegratedCommit = "completed", nilIfEmpty(w.Commit)
			r.Reasons = append(r.Reasons, fmt.Sprintf("Its work is on the integration branch (%s).", work.Cut(w.Commit, 12)))
			if e.ProductPending != nil {
				r.Stale = append(r.Stale, "A newer revision is waiting; run intake to take it.")
			}
			if e.BuiltAgainst != nil {
				for _, dep := range sortedMapKeys(*e.BuiltAgainst) {
					rev := (*e.BuiltAgainst)[dep]
					if other := entries[dep]; other != nil && other.Revision != rev {
						r.Stale = append(r.Stale, fmt.Sprintf("Built against %s revision %d; %s is now revision %d.", dep, rev, dep, other.Revision))
					}
				}
			}
		case w.Status == "active" && w.Parked != nil:
			r.State = "active"
			p := w.Parked
			words := parkedWords(p.By, p.At, p.Why)
			r.Parked = &ParkedRow{By: p.By, At: p.At, Why: p.Why, Words: words}
			r.Reasons = append(r.Reasons, fmt.Sprintf("%s It is kept as it is at stage '%s', takes no place, and the Factory does not start it; "+
				"a person naming it carries it on.", words, w.Stage))
		case w.Status == "active" && !interrupted:
			r.State = "active"
			reason := fmt.Sprintf("In the line at stage '%s': next is %s.", w.Stage, orDefault(w.Next, "None"))
			if w.Next == "stop" && w.Reason != "" {
				reason += " " + w.Reason
			}
			r.Reasons = append(r.Reasons, reason)
			if w.Next == "stop" && w.Needs != "" && w.Needs != "nothing" && w.Needs != "dependency" {
				r.NeedsPerson, r.WaitingFor = true, w.Needs
			} else if w.Next == "stop" && w.Needs == "dependency" {
				r.WaitsForDependency = true
			}
			if w.Question != "" && w.QuestionSent {
				r.Question = true
			}
			if e.ProductPending != nil {
				var am *Amended
				am = e.ProductPending.Amended
				r.Stale = append(r.Stale, fmt.Sprintf("The slice changed to revision %d while this was being built.%s", e.ProductPending.Revision, amendedWords(k, am)))
				r.NeedsPerson = true
			}
			if w.HasCellProduct && deref(w.CellDigest) != e.Digest {
				r.Stale = append(r.Stale, "The ticket was opened for a different revision than the ledger records.")
				r.NeedsPerson = true
			}
			if w.BehindIntegration > 0 {
				r.Baseline = fmt.Sprintf("Its branch is %d commit(s) behind the integration branch; the build and merge stations bring it up to date.", w.BehindIntegration)
			}
		default:
			if w.Status == "abandoned" {
				r.Reasons = append(r.Reasons, fmt.Sprintf("Its work was abandoned. To try again: product intake --reissue %s.", k))
				r.Refusals = append(r.Refusals, r.Reasons[len(r.Reasons)-1])
				r.NeedsPerson = true
			}
			if w.Status == "merged-unverified" {
				r.Reasons = append(r.Reasons, fmt.Sprintf("Ticket %s reports a merge, but its commit is not on the integration branch.", deref(e.TicketID)))
				r.Refusals = append(r.Refusals, r.Reasons[len(r.Reasons)-1]+" Look at where it landed before building it again.")
				r.NeedsPerson = true
			}
			if e.PendingTicket || e.TicketID == nil {
				r.Reasons = append(r.Reasons, "Its ticket has not been filed yet. Run intake again.")
				r.Refusals = append(r.Refusals, r.Reasons[len(r.Reasons)-1])
			}
			if !e.Available {
				r.Reasons = append(r.Reasons, "It is not ready any more: "+deref(e.UnavailableReason))
				r.Refusals = append(r.Refusals, r.Reasons[len(r.Reasons)-1]+" The product manager approves it again in Product Studio; the next intake takes it in.")
			}
			if e.HeldBy != nil && e.DispatchedAt == nil {
				reason, line := l.heldReason(k, e.HeldBy)
				r.BeingBuiltElsewhere = line
				if reason != "" {
					r.Reasons = append(r.Reasons, reason)
					r.Held = reason
					r.Holds = append(r.Holds, heldWarning(k, e.HeldBy))
				}
			}
			if inShared.Has(k, e.SpecSHA256) && !onMain[k] {
				r.Reasons = append(r.Reasons, fmt.Sprintf("%s was already shipped from another Factory: it is on the shared '%s'. Update your main branch; "+
					"there is nothing to build.", k, source.Branch))
				r.Holds = append(r.Holds, fmt.Sprintf("%s is already on the shared '%s' from another Factory, and your main branch is behind it. This copy meets "+
					"it at the merge, which lands only what this copy still changes.", k, source.Branch))
			}
			if len(source.Problems) > 0 {
				r.Reasons = append(r.Reasons, source.Problems...)
				r.Refusals = append(r.Refusals, source.Problems...)
			}
			if c, ok := inCycle[k]; ok {
				path := strings.Join(append(slices.Clone(c), c[0]), " -> ")
				r.Reasons = append(r.Reasons, "It is part of a dependency cycle: "+path+".")
				r.Holds = append(r.Holds, fmt.Sprintf("%s is part of a dependency cycle (%s): its build may need work from the others in it.", k, path))
			}
			for _, d := range r.DependsOn {
				came := ""
				if d.From != "" {
					came = " It was " + d.From + "."
				}
				switch {
				case d.State == "not taken in by this Factory":
					r.Reasons = append(r.Reasons, fmt.Sprintf("It depends on %s, which this Factory has not taken in and which is not merged.", d.Name))
				case d.Proposed:
					r.Reasons = append(r.Reasons, fmt.Sprintf("It waits for %s, a slice product has shared as a proposal and not marked ready yet. "+
						"Once product marks it ready in Product Studio, the next intake takes it in.%s", d.Name, came))
				case d.State == "parked":
					ticket := deref(entries[deref(d.SliceID)].TicketID)
					shown := ticket
					if ticket != "" && strings.Trim(ticket, "0123456789") == "" {
						shown = "#" + ticket
					} else if ticket == "" {
						shown = d.Name
					}
					r.Reasons = append(r.Reasons, fmt.Sprintf("It waits for %s, parked.%s", shown, came))
				case !d.Integrated:
					r.Reasons = append(r.Reasons, fmt.Sprintf("It waits for %s to be merged (now %s).%s", d.Name, d.State, came))
				}
				if !d.Integrated {
					r.Holds = append(r.Holds, fmt.Sprintf("%s depends on %s, which is not merged yet: its build may fail or need %s's work until then.", k, d.Name, d.Name))
				}
			}
			r.State = "ready"
			if len(r.Reasons) > 0 {
				r.State = "blocked"
			}
			if r.State == "ready" {
				if len(r.DependsOn) > 0 {
					r.Reasons = append(r.Reasons, "Everything it depends on is merged.")
				} else {
					r.Reasons = append(r.Reasons, "It depends on nothing.")
				}
			}
			if interrupted {
				r.Reasons = append(r.Reasons, fmt.Sprintf("Its dispatch to ticket %s was cut short before its spec passed the intent station's gate; "+
					"dispatching it again finishes that ticket.", deref(e.TicketID)))
			}
		}
		rows[k] = r
	}
	var active, ready []string
	for _, k := range keys {
		if rows[k].State == "active" && rows[k].Parked == nil {
			active = append(active, k)
		}
		if rows[k].State == "ready" {
			ready = append(ready, k)
		}
	}
	free := max(0, l.maxPar-len(active))
	ready = Order(ready, entries, first)
	for i, k := range ready {
		rows[k].Dispatchable = i < free
		if i >= free {
			tail := "."
			if free > 0 {
				tail = " or taken by work ahead of it."
			}
			rows[k].Reasons = append(rows[k].Reasons, fmt.Sprintf("Ready, and waiting for a free place: %d of %d are in use%s", len(active)+free, l.maxPar, tail))
		}
	}
	if record {
		if err := l.record(led, rows); err != nil {
			return nil, err
		}
		l.signsOfLife(led, works)
	}
	p := &Plan{
		Source:         map[string]any{"branch": nilIfEmpty(source.Branch), "commit": nilIfEmpty(source.ProductCommit), "integration_head": nilIfEmpty(source.Commit)},
		SourceProblems: nonNil(source.Problems), Notes: nonNil(source.Notes),
		Limits: map[string]int{"max_parallel": l.maxPar, "max_parallel_high": l.MaxParallelHigh(), "active": len(active), "free": free},
		Counts: map[string]int{}, Cycles: [][]string{}, Order: nonNil(ready), Dispatchable: []string{}, WaitingForAPlace: []string{},
		NeedsPerson: []string{}, BeingBuiltElsewhere: []string{}, Runnable: []Runnable{}, Parked: []ParkedTicket{}, Slices: []*Row{},
		integrationHead: source.Commit, branch: source.Branch}
	if led.Source != nil {
		p.LastIntake = led.Source.Commit
	}
	p.IntakeIsCurrent = source.ProductCommit != "" && p.LastIntake != nil && *p.LastIntake == source.ProductCommit
	for _, c := range cycles {
		p.Cycles = append(p.Cycles, append(slices.Clone(c), c[0]))
	}
	for _, k := range ready {
		if rows[k].Dispatchable {
			p.Dispatchable = append(p.Dispatchable, k)
		} else {
			p.WaitingForAPlace = append(p.WaitingForAPlace, k)
		}
	}
	for _, k := range keys {
		r := rows[k]
		p.Counts[r.State]++
		p.Slices = append(p.Slices, r)
		if r.NeedsPerson {
			p.NeedsPerson = append(p.NeedsPerson, k)
		}
		if r.Held != "" {
			p.BeingBuiltElsewhere = append(p.BeingBuiltElsewhere, k)
		}
		if r.State == "active" && r.Parked == nil && works[k].Next != "" && works[k].Next != "stop" {
			p.Runnable = append(p.Runnable, Runnable{SliceID: k, TicketID: r.TicketID, Next: works[k].Next})
		}
		if r.Parked != nil {
			p.Parked = append(p.Parked, ParkedTicket{SliceID: k, TicketID: r.TicketID, ParkedRow: *r.Parked})
		}
	}
	p.AllReadyBuiltElsewhere = len(p.BeingBuiltElsewhere) > 0 && len(ready) == 0
	for _, k := range first {
		p.PutFirst = append(p.PutFirst, putFirst(k, rows[k]))
	}
	return p, nil
}

func sortedMapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// parkedWords is the sentence a person reads about a parked ticket (0.38.1 parking.words).
func parkedWords(by, at, why string) string {
	who := work.Cut(strings.Join(strings.Fields(by), " "), 80)
	if who == "" {
		who = "A person"
	}
	said := "Parked by " + who
	if when := work.Cut(at, 10); when != "" {
		said += " on " + when
	}
	if w := work.Cut(strings.Join(strings.Fields(why), " "), 300); w != "" {
		return said + ": " + w
	}
	return said + "."
}

// record writes state changes since the last recorded plan to the ledger and its log, and queues the status writes
// they call for.
func (l *Line) record(led *Ledger, rows map[string]*Row) error {
	changed := false
	for _, k := range sortedKeys(led.Slices) {
		e, r := led.Slices[k], rows[k]
		about := AboutEntry(e)
		var reasons []string
		for _, reason := range r.Reasons {
			if !strings.Contains(reason, "waiting for a free place") {
				reasons = append(reasons, reason)
			}
		}
		reasons = nonNil(reasons)
		before := deref(e.LastState)
		refs := []string{fmt.Sprintf("%s@r%d", k, e.Revision)}
		if e.Integrated != nil && !e.Integrated.Elsewhere && r.State == "active" {
			// A person sent the landed ticket back with a review from outside MACH (0.51.0): its work is being built
			// again. The issue says so now, and says shipped again when the fix lands, so both writes are made anew.
			e.Integrated = nil
			for _, moment := range []string{"building", "shipped"} {
				if e.Source == "github" && e.Issue != nil && e.Repository != nil {
					delete(led.Status, outboxKey(moment, *e.Repository, fmt.Sprint(*e.Issue), refs[0]))
				}
			}
			l.queueStatus(led, e, "building", refs, nil)
			changed = true
		}
		if r.State == "completed" && e.Integrated == nil {
			if r.Elsewhere {
				e.Integrated = &Integrated{VerifiedAt: l.now(), Elsewhere: true}
				l.Emit(led, "slice.integrated", about, map[string]any{"commit": nil, "elsewhere": true})
			} else {
				e.Integrated = &Integrated{Commit: r.IntegratedCommit, VerifiedAt: l.now()}
				l.Emit(led, "slice.integrated", about, map[string]any{"commit": r.IntegratedCommit})
				if e.ProductPending == nil {
					l.queueStatus(led, e, "shipped", refs, nil)
					l.queueEpicViews(led, e, refs)
				}
			}
			changed = true
		}
		if c := e.Claim; r.Abandoned && c != nil && c.CommentID != nil && c.Withdrawn == nil && e.Source == "github" {
			c.Withdrawn = ptr(l.now())
			l.queueWithdraw(led, e, *c.CommentID, "stopped")
			changed = true
		}
		if r.State == "ready" && before != "ready" {
			deps := []string{}
			for _, d := range r.DependsOn {
				deps = append(deps, orDefault(deref(d.SliceID), d.Name))
			}
			l.Emit(led, "dependency.resolved", about, map[string]any{"depends_on": deps})
		}
		if r.State == "blocked" && (before != "blocked" || !slices.Equal(e.LastReasons, reasons)) {
			l.Emit(led, "dependency.blocked", about, map[string]any{"reasons": reasons})
		}
		set := map[string]bool{}
		for _, s := range r.Stale {
			set[s] = true
		}
		if r.WaitingFor != "" {
			set["waiting for "+r.WaitingFor] = true
		}
		if r.NeedsPerson && r.State == "blocked" {
			for _, s := range reasons {
				set[s] = true
			}
		}
		attention := sortedMapKeys(set)
		if r.NeedsPerson && (e.LastAttention == nil || !slices.Equal(*e.LastAttention, attention)) {
			reason := strings.Join(attention, "; ")
			if reason == "" {
				reason = "A person is needed."
			}
			l.Emit(led, "human.required", about, map[string]any{"reason": reason})
		}
		if r.State == "active" && deref(r.Stage) == "blocked" {
			changed = l.queueStatus(led, e, "blocked", refs, nil) || changed
		}
		if r.State == "active" && r.Question {
			q := l.Work(e.Ticket(), "", e.EarlierRuns, false).Question
			changed = l.queueStatus(led, e, "question", refs, &q) || changed
		}
		var newAttention *[]string
		if r.NeedsPerson {
			newAttention = &attention
		}
		sameAttention := (e.LastAttention == nil) == (newAttention == nil) && (newAttention == nil || slices.Equal(*e.LastAttention, *newAttention))
		if before != r.State || !slices.Equal(e.LastReasons, reasons) || !sameAttention || e.LastState == nil {
			e.LastState, e.LastReasons, e.LastAttention = ptr(r.State), reasons, newAttention
			changed = true
		}
	}
	if changed || len(led.PendingEvents) > 0 {
		return l.Save(led)
	}
	return nil
}

// Standing is whether a slice is on the integration branch exactly as the plan sees it, for the routing sheet.
type Standing struct {
	SliceID    string     `json:"slice_id"`
	Known      bool       `json:"known"`
	Integrated bool       `json:"integrated"`
	TicketID   *string    `json:"ticket_id"`
	Parked     *ParkedRow `json:"parked"`
	Status     *string    `json:"status"`
	Stage      *string    `json:"stage,omitzero"`
	Branch     *string    `json:"branch"`
}

// DependencyStanding is, for the routing sheet, whether each slice is merged as the plan sees it (its ticket's merge is
// on the branch, or its approved spec for this revision is), whether it is parked, and its ticket. Reads only, and never
// asks a ticket's next step. ref is a commit to look at in place of the local integration branch ("" for it).
func (l *Line) DependencyStanding(ids []string, ref string) map[string]Standing {
	led := l.Read()
	source := l.Integration()
	if ref == "" {
		ref = source.Ref
	}
	inGit := specs.MergedInGit(l.Ctx, l.Project, ref)
	out := map[string]Standing{}
	for _, id := range ids {
		e := led.Slices[id]
		if e == nil {
			out[id] = Standing{SliceID: id, Integrated: inGit.Slices[id], Branch: nilIfEmpty(source.Branch)}
			continue
		}
		w := l.Work(e.Ticket(), ref, e.EarlierRuns, false)
		s := Standing{SliceID: id, Known: true, Integrated: (w.Status == "integrated" || inGit.Has(id, e.SpecSHA256)) && e.ProductPending == nil,
			Status: ptr(w.Status), Stage: nilIfEmpty(w.Stage), Branch: nilIfEmpty(source.Branch)}
		if t := e.Ticket(); t != "" {
			s.TicketID = ptr(t)
		}
		if w.Status == "active" && w.Parked != nil {
			s.Parked = &ParkedRow{By: w.Parked.By, At: w.Parked.At, Why: w.Parked.Why, Words: parkedWords(w.Parked.By, w.Parked.At, w.Parked.Why)}
		}
		out[id] = s
	}
	return out
}

// Waits is, for each ticket the ledger knows, the tickets (or, with none yet, the slices) it waits for: the schedule's
// dependency facts. Read only; with no ledger there is nothing.
func (l *Line) Waits() (map[string][]string, bool, error) {
	if !isFile(l.LedgerPath()) {
		return map[string][]string{}, false, nil
	}
	p, err := l.Plan(nil)
	if err != nil {
		return nil, true, err
	}
	ticketOf := map[string]string{}
	for _, r := range p.Slices {
		ticketOf[r.SliceID] = deref(r.TicketID)
	}
	waits := map[string][]string{}
	for _, r := range p.Slices {
		if r.State == "completed" || r.TicketID == nil {
			continue
		}
		list := []string{}
		for _, d := range r.DependsOn {
			if d.Integrated {
				continue
			}
			name := ticketOf[deref(d.SliceID)]
			if name == "" {
				name = orDefault(deref(d.SliceID), d.Name)
			}
			list = append(list, name)
		}
		waits[*r.TicketID] = list
	}
	return waits, true, nil
}

// archivedCommits are the commits a cleaned-up ticket's archive says landed: only for a run record from before record
// version 2, which names no commit, and never an older life's archive by its file name when this one was not kept.
func (l *Line) archivedCommits(rec runRecord) []string {
	relative := ".factory/archive/" + rec.TicketID + ".tar.gz"
	if len(rec.Archive) > 0 {
		var s string
		if json.Unmarshal(rec.Archive, &s) != nil {
			return nil
		}
		relative = s
	}
	path := filepath.Join(l.Project, filepath.FromSlash(relative))
	archive := store.In(l.Project).Archive()
	if rel, err := filepath.Rel(archive, path); err != nil || strings.HasPrefix(rel, "..") {
		return nil
	}
	var cell struct {
		MergedAs string `json:"merged_as"`
		Merged   *struct {
			Commit       *string `json:"commit"`
			LandedCommit *string `json:"landed_commit"`
		} `json:"merged"`
	}
	var decision struct {
		Head string `json:"head"`
	}
	readArchived(path, "cell.json", &cell)
	readArchived(path, "review/decision.json", &decision)
	out := []string{cell.MergedAs}
	if cell.Merged != nil {
		out = append(out, deref(cell.Merged.Commit), deref(cell.Merged.LandedCommit))
	}
	return append(out, decision.Head)
}

func readArchived(path, name string, v any) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err != nil {
			return
		}
		_, after, _ := strings.Cut(h.Name, "/")
		if h.Typeflag == tar.TypeReg && (h.Name == name || after == name) {
			data, err := io.ReadAll(io.LimitReader(tr, 16<<20))
			if err == nil {
				_ = json.Unmarshal(data, v)
			}
			return
		}
	}
}

// ---- M20: a sign of life for a claim whose work is really moving ----

func (l *Line) aliveInterval() time.Duration {
	return time.Duration(max(24, l.cfgStale*12)) * time.Hour
}

var branchNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,200}$`)

func (l *Line) movedAt(e *Entry, w WorkState) string {
	var times []string
	if e.StageSeen != nil && e.StageSeen.At != nil {
		times = append(times, *e.StageSeen.At)
	}
	repo := store.In(l.Project).Ticket(e.Ticket(), "repo")
	named := branchNameRE.MatchString(w.Branch)
	ref := "HEAD"
	if named {
		ref = "refs/heads/" + w.Branch
	}
	where := ""
	if fi, err := os.Stat(repo); err == nil && fi.IsDir() {
		where = repo
	} else if named {
		where = l.Project
	}
	if where != "" {
		if out, err := gitx.At(where).Out(l.Ctx, "log", "-1", "--format=%ct", ref); err == nil {
			var n int64
			if _, err := fmt.Sscan(out, &n); err == nil {
				times = append(times, zstamp(time.Unix(n, 0)))
			}
		}
	}
	if len(times) == 0 {
		return ""
	}
	return min(slices.Max(times), l.now())
}

var zRE = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$`)

func (l *Line) seeStage(e *Entry, w WorkState) bool {
	if e.StageSeen != nil && deref(e.StageSeen.Stage) == w.Stage {
		return false
	}
	seen := &StageSeen{Stage: nilIfEmpty(w.Stage)}
	if e.StageSeen != nil {
		at := l.now()
		if zRE.MatchString(w.CellUpdatedAt) {
			at = min(w.CellUpdatedAt, at)
		}
		seen.At = &at
	}
	e.StageSeen = seen
	return true
}

func (l *Line) signsOfLife(led *Ledger, works map[string]WorkState) {
	changed := false
	interval := l.aliveInterval()
	for _, k := range sortedKeys(led.Slices) {
		e, w := led.Slices[k], works[k]
		c := e.Claim
		if w.Status != "active" || e.Source != "github" || e.Issue == nil || e.Repository == nil || e.Ticket() == "" || c == nil || c.Withdrawn != nil || c.Revision != e.Revision {
			continue
		}
		changed = l.seeStage(e, w) || changed
		changed = l.signOfLife(e, c, w, interval) || changed
	}
	if changed {
		_ = l.Save(led)
	}
}

func (l *Line) signOfLife(e *Entry, c *Claim, w WorkState, interval time.Duration) bool {
	alive := c.Alive
	if alive == nil {
		alive = &Alive{}
	}
	moved := l.movedAt(e, w)
	known := max(deref(c.At), deref(e.DispatchedAt), deref(alive.MovedAt), deref(alive.ActiveAt))
	current, dueBefore := l.now(), zstamp(l.Now().Add(-interval))
	if moved == "" || moved <= known || known >= dueBefore || deref(alive.PostedAt) >= dueBefore || deref(alive.NextAt) > current {
		return false
	}
	record := *alive
	record.CheckedAt, record.Kind, record.NextAt = &current, nil, nil
	t, err := l.tracker("github")
	var answer issues.SliceAlive
	if err == nil {
		answer, err = t.SliceAlive(int64(*e.Issue), issues.AliveRequest{Repository: *e.Repository, SliceID: e.SliceID, Token: l.claimToken(e.SliceID, true),
			Revision: e.Revision, MovedAt: moved, DueBefore: dueBefore, StaleBefore: l.staleBefore(), BranchActiveAt: l.branchActiveAt(*e.Issue)})
	}
	_, isRefusal := asRefusal(err)
	switch {
	case err == nil && answer.Status == "done":
		record.PostedAt, record.MovedAt, record.ActiveAt = &current, &moved, &moved
	case err == nil && answer.Status == "skipped" && (answer.Kind == "not_due" || answer.Kind == "no_progress"):
		if answer.ActiveAt != "" {
			record.ActiveAt = ptr(answer.ActiveAt)
		}
		if answer.AlivePostedAt != "" {
			record.PostedAt = ptr(answer.AlivePostedAt)
		}
	case (err == nil || isRefusal) && (answer.Status == "skipped" || answer.Status == "refused" || isRefusal):
		record.Kind = ptr(orDefault(answer.Kind, "refused"))
		record.NextAt = ptr(zstamp(l.Now().Add(interval)))
	default:
		kind := answer.Kind
		if !kindRE.MatchString(kind) {
			kind = "other"
		}
		record.Kind, record.FailedAt, record.NextAt = &kind, &current, ptr(zstamp(l.Now().Add(aliveRetry)))
	}
	c.Alive = &record
	return true
}

var kindRE = regexp.MustCompile(`^[a-z_]{1,20}$`)
