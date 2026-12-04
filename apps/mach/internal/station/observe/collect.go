package observe

import (
	"encoding/json/jsontext"
	"fmt"
	"sort"
	"strings"

	"mach/internal/cli"
	"mach/internal/store"
	"mach/internal/work"
)

// Options are collect's thresholds.
type Options struct {
	HistoryDepth         int     // how many of the most recently finished tickets to analyse
	MinTickets           int     // fewer analysed tickets than this is not enough data to propose anything
	MinShare             float64 // a pattern must occur in at least this share of the analysed tickets
	MinTicketsPerPattern int     // and in at least this many tickets
}

// Defaults are collect's thresholds when its flags do not change them.
func Defaults() Options {
	return Options{HistoryDepth: HistoryDepth, MinTickets: MinTickets, MinShare: MinShare, MinTicketsPerPattern: MinTicketsPerPattern}
}

// Metrics is metrics.json: what collect found over the most recently finished tickets.
type Metrics struct {
	GeneratedAt        string                `json:"generated_at"`
	Sample             Sample                `json:"sample"`
	Scorecard          Scorecard             `json:"scorecard"`
	PatternThresholds  Thresholds            `json:"pattern_thresholds"`
	Patterns           []Pattern             `json:"patterns"`
	SlowTests          []SlowTest            `json:"slow_tests"`
	BlockersByReviewer []ReviewerBlockers    `json:"blockers_by_reviewer"`
	ReviewerNotes      Notes                 `json:"reviewer_notes"`
	ByRisk             map[string]*Breakdown `json:"by_risk"`
	ByAppType          map[string]*Breakdown `json:"by_app_type"`
	OpenCells          OpenCells             `json:"open_cells"`
	Audit              *Audit                `json:"audit"`
	Bands              Bands                 `json:"bands"`
	Rest               store.Rest            `json:"-"`
}

// Sample is which finished tickets were analysed.
type Sample struct {
	TicketsAnalyzed       int        `json:"tickets_analyzed"`
	TicketsOnRecord       int        `json:"tickets_on_record"`
	TicketIDs             []string   `json:"ticket_ids"`
	IDRange               *IDRange   `json:"id_range"`
	DateRange             *DateRange `json:"date_range"`
	SkippedMalformedLines int        `json:"skipped_malformed_lines"`
	HistoryDepth          int        `json:"history_depth"`
	MinTickets            int        `json:"min_tickets"`
	EnoughData            bool       `json:"enough_data"`
	RunsSHA256            string     `json:"runs_sha256"`
	Rest                  store.Rest `json:"-"`
}

type IDRange struct {
	First string `json:"first"`
	Last  string `json:"last"`
}

type DateRange struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type Thresholds struct {
	MinTickets int     `json:"min_tickets"`
	MinShare   float64 `json:"min_share"`
}

// ReviewerBlockers is how many blockers one review seat raised, and in which tickets.
type ReviewerBlockers struct {
	Reviewer string   `json:"reviewer"`
	Tickets  []string `json:"tickets"`
	Count    int      `json:"count"`
	Share    float64  `json:"share"`
}

// Notes are the reviewers' non-blocking notes: never blockers, read by the observer for themes that keep coming up.
type Notes struct {
	Count      int            `json:"count"`
	ByReviewer map[string]int `json:"by_reviewer"`
	Samples    []Note         `json:"samples"`
}

type Note struct {
	Ticket   string  `json:"ticket"`
	Reviewer string  `json:"reviewer"`
	Title    string  `json:"title"`
	File     *string `json:"file"`
}

// OpenCells is the tickets in progress, by stage, and those blocked waiting for a person.
type OpenCells struct {
	Total   int            `json:"total"`
	ByStage map[string]int `json:"by_stage"`
	Blocked []string       `json:"blocked"`
}

// Audit is the last readiness audit, as its report holds it.
type Audit struct {
	ReadinessScore jsontext.Value `json:"readiness_score"`
	ReadinessTier  jsontext.Value `json:"readiness_tier"`
	Timestamp      jsontext.Value `json:"timestamp"`
}

func (m *Metrics) Words() string {
	s := m.Sample
	var b strings.Builder
	fmt.Fprintf(&b, "%d finished tickets analysed of %d on record", s.TicketsAnalyzed, s.TicketsOnRecord)
	if s.IDRange != nil {
		fmt.Fprintf(&b, " (%s to %s)", s.IDRange.First, s.IDRange.Last)
	}
	b.WriteString(".\n")
	if !s.EnoughData {
		fmt.Fprintf(&b, "That is not enough to propose anything: %d are needed.\n", s.MinTickets)
	}
	names := make([]string, 0, len(m.Scorecard))
	for n := range m.Scorecard {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		e := m.Scorecard[n]
		value := "nothing to measure"
		if e.Value != nil {
			value = plain(*e.Value)
		}
		fmt.Fprintf(&b, "- %s: %s", n, value)
		if e.Target != nil {
			fmt.Fprintf(&b, " (target %s", *e.Target)
			if e.Met != nil && *e.Met {
				b.WriteString(", met)")
			} else if e.Met != nil {
				b.WriteString(", not met)")
			} else {
				b.WriteString(")")
			}
		}
		b.WriteString("\n")
	}
	for _, p := range m.Patterns {
		fmt.Fprintf(&b, "Pattern %s: %s in %s\n", p.Kind, p.Key, strings.Join(p.Tickets, ", "))
	}
	for _, t := range m.SlowTests {
		fmt.Fprintf(&b, "Slow tests: %s in %s\n", t.File, strings.Join(t.Tickets, ", "))
	}
	if m.Bands.Say != nil {
		b.WriteString(*m.Bands.Say + "\n")
	}
	fmt.Fprintf(&b, "Written to .factory/observations/metrics.json.")
	return b.String()
}

// Collect measures the most recently finished tickets and writes metrics.json.
func Collect(project string, o Options, env work.Env) (*Metrics, error) {
	if o.HistoryDepth < 1 || o.MinTickets < 1 || o.MinTicketsPerPattern < 1 || o.MinShare < 0 || o.MinShare > 1 {
		return nil, &cli.Usage{Message: "--history-depth, --min-tickets and --min-tickets-per-pattern must be at least 1, and --min-share between 0 and 1."}
	}
	runs, skipped := readRuns(project)
	selected := recent(runs, o.HistoryDepth)
	analyzed := len(selected)
	m := &Metrics{
		GeneratedAt: store.Stamp(env.Now()),
		Sample: Sample{TicketsAnalyzed: analyzed, TicketsOnRecord: len(runs), TicketIDs: []string{}, SkippedMalformedLines: skipped,
			HistoryDepth: o.HistoryDepth, MinTickets: o.MinTickets, EnoughData: analyzed >= o.MinTickets, RunsSHA256: digest(selected)},
		Scorecard:         scorecard(selected),
		PatternThresholds: Thresholds{o.MinTicketsPerPattern, o.MinShare},
		Patterns:          []Pattern{},
		SlowTests:         []SlowTest{},
		ByRisk:            breakdown(selected, "risk"),
		ByAppType:         breakdown(selected, "app_type"),
		OpenCells:         openCells(project, env),
		Audit:             auditSummary(project),
		// M15: the control bands over every finished ticket on record. A breach is evidence a proposal may cite.
		Bands: BandsOf(project),
	}
	var dated []string
	for _, r := range selected {
		m.Sample.TicketIDs = append(m.Sample.TicketIDs, r.TicketID)
		if !r.closed().IsZero() {
			dated = append(dated, str(r.fields["closed_at"]))
		}
	}
	if analyzed > 0 {
		m.Sample.IDRange = &IDRange{selected[0].TicketID, selected[analyzed-1].TicketID}
	}
	if len(dated) > 0 {
		m.Sample.DateRange = &DateRange{dated[0], dated[len(dated)-1]}
	}
	kinds, reviewers := groupFindings(selected)
	// With too few tickets, a group that recurs is not yet a pattern: none is reported.
	if m.Sample.EnoughData {
		m.Patterns = patterns(kinds, analyzed, o.MinTicketsPerPattern, o.MinShare)
		m.SlowTests = slowTests(selected, analyzed, o.MinTicketsPerPattern, o.MinShare)
	}
	m.BlockersByReviewer = []ReviewerBlockers{}
	for _, g := range reviewers.listed(max(analyzed, 1)) {
		m.BlockersByReviewer = append(m.BlockersByReviewer, ReviewerBlockers{g.Key, g.Tickets, g.Count, g.Share})
	}
	m.ReviewerNotes = notes(selected)
	if err := store.Write(metricsPath(project), m); err != nil {
		return nil, fmt.Errorf("writing the metrics: %w", err)
	}
	return m, nil
}

// notes are the reviewers' non-blocking notes: counted by seat, with the most recent as samples.
func notes(records []Run) Notes {
	n := Notes{ByReviewer: map[string]int{}, Samples: []Note{}}
	for _, r := range records {
		for _, item := range r.items("notes") {
			o := object(item)
			title := words(str(o["title"]))
			if o == nil || title == "" {
				continue
			}
			reviewer := strings.ToLower(words(str(o["reviewer"])))
			if reviewer == "" {
				reviewer = "unknown"
			}
			note := Note{Ticket: r.TicketID, Reviewer: reviewer, Title: short(title, 160)}
			if f := words(str(o["file"])); f != "" {
				note.File = &f
			}
			n.Samples = append(n.Samples, note)
			n.ByReviewer[reviewer]++
		}
	}
	n.Count = len(n.Samples)
	if len(n.Samples) > maxNoteSamples {
		n.Samples = n.Samples[len(n.Samples)-maxNoteSamples:]
	}
	return n
}

// openCells reads every started ticket's cell.json through the work package; one that cannot be read is counted as
// unreadable.
func openCells(project string, env work.Env) OpenCells {
	out := OpenCells{ByStage: map[string]int{}, Blocked: []string{}}
	tickets, _ := work.List(project, env)
	for _, t := range tickets {
		cell, err := t.Cell()
		if err != nil {
			out.ByStage["unreadable"]++
			continue
		}
		stage := words(string(cell.Stage))
		if stage == "" {
			stage = "unknown"
		}
		out.ByStage[stage]++
		if stage == string(work.Blocked) {
			id := words(cell.TicketID)
			if id == "" {
				id = t.ID
			}
			out.Blocked = append(out.Blocked, id)
		}
	}
	for _, n := range out.ByStage {
		out.Total += n
	}
	return out
}

func auditSummary(project string) *Audit {
	var report map[string]jsontext.Value
	if err := store.Read(auditPath(project), &report); err != nil || report == nil {
		return nil
	}
	null := jsontext.Value("null")
	or := func(v jsontext.Value) jsontext.Value {
		if len(v) == 0 {
			return null
		}
		return v
	}
	return &Audit{or(report["readiness_score"]), or(report["readiness_tier"]), or(report["timestamp"])}
}
