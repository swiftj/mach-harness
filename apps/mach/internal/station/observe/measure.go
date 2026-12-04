package observe

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// What collect uses when its flags do not say otherwise.
const (
	HistoryDepth         = 20   // the most recently finished tickets analysed
	MinTickets           = 5    // fewer analysed tickets than this is not enough data to propose anything
	MinTicketsPerPattern = 2    // a group of findings is a pattern only in at least this many tickets
	MinShare             = 0.15 // and in at least this share of those analysed
	maxExamples          = 3
	maxNoteSamples       = 60
	// slowShare: a test file is slow in a ticket when it took at least this share of that ticket's last whole run.
	slowShare = 0.1
)

// The scorecard's targets: the measure is met when its value is past the target in the direction given.
var targets = map[string]struct {
	sign  string
	limit float64
}{"average_rounds": {"<", 1.3}, "first_pass_rate": {">", 0.85}, "escalation_rate": {"<", 0.05}, "tests_failing_first_share": {">", 0.9}}

// Measure is one scorecard entry. Value is nil when there was nothing to measure, never zero.
type Measure struct {
	Value  *float64 `json:"value"`
	Target *string  `json:"target"`
	Met    *bool    `json:"met"`
	Basis  string   `json:"basis"`
}

// Scorecard is each measure by name.
type Scorecard map[string]Measure

func round(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}

func rate(part, whole float64) *float64 {
	if whole == 0 {
		return nil
	}
	v := part / whole
	return &v
}

// plain is a count as a person reads it: 7, not 7.0.
func plain(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func measure(name string, value *float64, basis string) Measure {
	m := Measure{Basis: basis}
	if value != nil {
		v := round(*value, 3)
		m.Value = &v
	}
	if t, ok := targets[name]; ok {
		target := t.sign + " " + plain(t.limit)
		m.Target = &target
		if value != nil {
			met := *value < t.limit
			if t.sign == ">" {
				met = *value > t.limit
			}
			m.Met = &met
		}
	}
	return m
}

func scorecard(records []Run) Scorecard {
	var merged []Run
	for _, r := range records {
		if r.merged() {
			merged = append(merged, r)
		}
	}
	var rounds, counted, first float64
	for _, r := range merged {
		if n := r.number("rounds"); n != nil {
			rounds += *n
			counted++
		}
		if r.is("first_pass") {
			first++
		}
	}
	var escalated, abandoned, failing, passing, deviations float64
	for _, r := range records {
		if r.is("escalated") {
			escalated++
		}
		if r.outcome() == "abandoned" {
			abandoned++
		}
		failing += r.count("tests_seen_failing_first")
		passing += r.count("tests_passing_on_first_run")
		deviations += float64(len(r.items("deviations")))
	}
	total, m := float64(len(records)), float64(len(merged))
	return Scorecard{
		"average_rounds": measure("average_rounds", rate(rounds, counted),
			fmt.Sprintf("%s judging rounds over %d merged tickets", plain(rounds), int(counted))),
		"first_pass_rate": measure("first_pass_rate", rate(first, m),
			fmt.Sprintf("%d of %d merged tickets passed on the first round", int(first), int(m))),
		"escalation_rate": measure("escalation_rate", rate(escalated, total),
			fmt.Sprintf("%d of %d tickets were escalated to a person", int(escalated), int(total))),
		"abandonment_rate": measure("abandonment_rate", rate(abandoned, total),
			fmt.Sprintf("%d of %d tickets were abandoned", int(abandoned), int(total))),
		"tests_failing_first_share": measure("tests_failing_first_share", rate(failing, failing+passing),
			fmt.Sprintf("%s of %s recorded test tasks were seen failing before the code was written", plain(failing), plain(failing+passing))),
		"deviations_per_ticket": measure("deviations_per_ticket", rate(deviations, total),
			fmt.Sprintf("%d deviations over %d tickets", int(deviations), int(total))),
	}
}

// Pattern is one kind of problem that recurs across tickets.
type Pattern struct {
	Kind     string   `json:"kind"` // review-blocker, deviation or verify-failure
	Key      string   `json:"key"`
	Tickets  []string `json:"tickets"`
	Count    int      `json:"count"`
	Examples []string `json:"examples"`
	Share    float64  `json:"share"`
}

// groups gathers occurrences of one kind of problem by key, remembering the tickets they came from.
type groups struct {
	kind  string
	order []string
	by    map[string]*Pattern
}

func newGroups(kind string) *groups { return &groups{kind: kind, by: map[string]*Pattern{}} }

func (g *groups) add(key, ticket, example string) {
	p := g.by[key]
	if p == nil {
		p = &Pattern{Kind: g.kind, Key: key, Tickets: []string{}, Examples: []string{}}
		g.by[key] = p
		g.order = append(g.order, key)
	}
	p.Count++
	if !slices.Contains(p.Tickets, ticket) {
		p.Tickets = append(p.Tickets, ticket)
	}
	if example != "" {
		example = ticket + ": " + example
	} else {
		example = ticket
	}
	example = short(example, 160)
	if len(p.Examples) < maxExamples && !slices.Contains(p.Examples, example) {
		p.Examples = append(p.Examples, example)
	}
}

// listed is every group with its share of the analysed tickets: most tickets first, then most occurrences, then key.
func (g *groups) listed(analyzed int) []Pattern {
	out := make([]Pattern, 0, len(g.order))
	for _, k := range g.order {
		p := *g.by[k]
		p.Share = round(float64(len(p.Tickets))/float64(analyzed), 3)
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if len(a.Tickets) != len(b.Tickets) {
			return len(a.Tickets) > len(b.Tickets)
		}
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		return a.Key < b.Key
	})
	return out
}

var (
	findingRE = regexp.MustCompile(`^\s*([A-Za-z][A-Za-z0-9_.-]*)\s*(?:\(([^)]*)\))?\s*:`)
	acRE      = regexp.MustCompile(`(?i)^AC-?\d+`)
	ruleRE    = regexp.MustCompile(`(?i)^R\d+$`)
	holdRE    = regexp.MustCompile(`(?i)^H-`)
)

// FindingKind is what a verification finding is about, from the way the verify station words it:
// "AC-06 (scenario): ...", "R5 (matrix rule): ...", "H-edge (holdout): ...".
func FindingKind(finding string) string {
	if m := findingRE.FindStringSubmatch(finding); m != nil {
		target, kind := m[1], strings.ToLower(words(m[2]))
		switch {
		case kind == "scenario" || kind == "matrix rule" || kind == "holdout":
			return kind
		case acRE.MatchString(target):
			return "scenario"
		case ruleRE.MatchString(target):
			return "matrix rule"
		case holdRE.MatchString(target):
			return "holdout"
		}
	}
	lowered := strings.ToLower(finding)
	switch {
	case strings.Contains(lowered, "test suite"):
		return "test suite"
	case strings.Contains(lowered, "contract"):
		return "contract"
	}
	return "other"
}

// groupFindings is the three kinds of pattern, and the blockers by reviewer.
func groupFindings(records []Run) (kinds []*groups, reviewers *groups) {
	blockers, deviations, verify := newGroups("review-blocker"), newGroups("deviation"), newGroups("verify-failure")
	reviewers = newGroups("reviewer")
	for _, r := range records {
		for _, item := range r.items("blockers") {
			b := object(item)
			if b == nil {
				continue
			}
			reviewer := strings.ToLower(words(str(b["reviewer"])))
			if reviewer == "" {
				reviewer = "unknown"
			}
			rule, title := strings.ToLower(words(str(b["rule"]))), words(str(b["title"]))
			if rule == "" {
				rule = "(no rule) " + reviewer
			}
			blockers.add(rule, r.TicketID, title)
			reviewers.add(reviewer, r.TicketID, title)
		}
		for _, item := range r.items("deviations") {
			d := object(item)
			if d == nil {
				continue
			}
			kind := strings.ToLower(words(str(d["type"])))
			// no-baseline only says the project had no test suite yet: a starting condition, not a habit.
			if kind == "no-baseline" {
				continue
			}
			if kind == "" {
				kind = "unknown"
			}
			deviations.add(kind, r.TicketID, words(str(d["detail"])))
		}
		for _, item := range r.items("verify_findings") {
			if f := words(str(item)); f != "" {
				verify.add(FindingKind(f), r.TicketID, f)
			}
		}
	}
	return []*groups{blockers, deviations, verify}, reviewers
}

func patterns(kinds []*groups, analyzed, minTickets int, minShare float64) []Pattern {
	found := []Pattern{}
	if analyzed == 0 {
		return found
	}
	for _, g := range kinds {
		for _, p := range g.listed(analyzed) {
			if len(p.Tickets) >= minTickets && float64(len(p.Tickets))/float64(analyzed) >= minShare {
				found = append(found, p)
			}
		}
	}
	sort.SliceStable(found, func(i, j int) bool {
		a, b := found[i], found[j]
		if len(a.Tickets) != len(b.Tickets) {
			return len(a.Tickets) > len(b.Tickets)
		}
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Key < b.Key
	})
	return found
}

// Breakdown is how the tickets of one group (a risk, an app type) fared.
type Breakdown struct {
	Tickets       int      `json:"tickets"`
	Merged        int      `json:"merged"`
	FirstPass     int      `json:"first_pass"`
	FirstPassRate *float64 `json:"first_pass_rate"`
}

func breakdown(records []Run, field string) map[string]*Breakdown {
	out := map[string]*Breakdown{}
	for _, r := range records {
		name := r.text(field)
		if name == "" {
			name = "unknown"
		}
		b := out[name]
		if b == nil {
			b = &Breakdown{}
			out[name] = b
		}
		b.Tickets++
		if r.merged() {
			b.Merged++
			if r.is("first_pass") {
				b.FirstPass++
			}
		}
	}
	for _, b := range out {
		if v := rate(float64(b.FirstPass), float64(b.Merged)); v != nil {
			r := round(*v, 3)
			b.FirstPassRate = &r
		}
	}
	return out
}

// SlowTest is a test file that took a large share of the last whole run in several finished tickets: evidence for a
// "slow tests:" proposal, filed as a ticket of its own.
type SlowTest struct {
	File           string   `json:"file"`
	Tickets        []string `json:"tickets"`
	AverageSeconds float64  `json:"average_seconds"`
	AverageShare   float64  `json:"average_share"`
	ShareOfTickets float64  `json:"share_of_tickets"`
	Examples       []string `json:"examples"` // "T-1: 14 s of 61 s"
}

func secondsWords(s float64) string {
	if s < 10 {
		return strconv.FormatFloat(round(s, 1), 'f', -1, 64) + " s"
	}
	return strconv.Itoa(int(math.Round(s))) + " s"
}

func slowTests(records []Run, analyzed, minTickets int, minShare float64) []SlowTest {
	type group struct {
		SlowTest
		seconds, shares []float64
	}
	var order []string
	by := map[string]*group{}
	for _, r := range records {
		slow := object(r.fields["slow_tests"])
		total := num(slow["seconds"])
		if total == nil || *total == 0 {
			continue
		}
		for _, item := range list(slow["files"]) {
			f := object(item)
			seconds, name := num(f["seconds"]), words(str(f["file"]))
			if seconds == nil || name == "" || *seconds / *total < slowShare {
				continue
			}
			g := by[name]
			if g == nil {
				g = &group{SlowTest: SlowTest{File: name, Tickets: []string{}, Examples: []string{}}}
				by[name] = g
				order = append(order, name)
			}
			if slices.Contains(g.Tickets, r.TicketID) {
				continue
			}
			g.Tickets = append(g.Tickets, r.TicketID)
			g.seconds = append(g.seconds, *seconds)
			g.shares = append(g.shares, *seconds / *total)
			if len(g.Examples) < maxExamples {
				g.Examples = append(g.Examples, fmt.Sprintf("%s: %s of %s", r.TicketID, secondsWords(*seconds), secondsWords(*total)))
			}
		}
	}
	found := []SlowTest{}
	for _, name := range order {
		g := by[name]
		n := float64(len(g.Tickets))
		if len(g.Tickets) < minTickets || analyzed == 0 || n/float64(analyzed) < minShare {
			continue
		}
		var seconds, shares float64
		for i := range g.seconds {
			seconds += g.seconds[i]
			shares += g.shares[i]
		}
		s := g.SlowTest
		s.AverageSeconds, s.AverageShare, s.ShareOfTickets = round(seconds/n, 1), round(shares/n, 3), round(n/float64(analyzed), 3)
		found = append(found, s)
	}
	sort.SliceStable(found, func(i, j int) bool {
		a, b := found[i], found[j]
		if len(a.Tickets) != len(b.Tickets) {
			return len(a.Tickets) > len(b.Tickets)
		}
		if a.AverageShare != b.AverageShare {
			return a.AverageShare > b.AverageShare
		}
		return a.File < b.File
	})
	return found
}
