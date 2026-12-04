package observe

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"mach/internal/config"
	"mach/internal/store"
)

// Control bands (M15). Detection is arithmetic and nothing else: the same runs.jsonl always gives the same answer.
// Each scorecard measure becomes one value per finished ticket, in the order the tickets closed. The band is the mean
// and sample standard deviation of up to `window` values just before the most recent `recent` ones; the rules are
// checked at each of those recent tickets. The rules are the four zone rules of the Western Electric Company, as the
// NIST/SEMATECH e-Handbook of Statistical Methods lists them (section 6.3.2): one point beyond 3 sigma; 2 of the last 3
// beyond 2 sigma on one side; 4 of the last 5 beyond 1 sigma on one side; 8 in a row on one side of the centre line.
// The handbook's trend rules are not used. Nothing here starts an agent, files a ticket or changes a setting.

const (
	// NotEnough is a measure's state while too few tickets have finished for a band.
	NotEnough = "not enough finished tickets yet"
	// SayLine is the one fixed line said when a measure is outside its band.
	SayLine          = "A Factory measure is outside its control band: %s. /mach bands shows the tickets behind it."
	minDismissReason = 10
	maxDismissReason = 500
	method           = "Western Electric zone rules (NIST/SEMATECH e-Handbook of Statistical Methods, section 6.3.2) over a " +
		"baseline of the tickets just before the most recent ones: mean and sample standard deviation."
)

func bandsLogPath(project string) string { return filepath.Join(folder(project), "bands-log.jsonl") }
func bandsDismissedPath(project string) string {
	return filepath.Join(folder(project), "bands-dismissed.json")
}

// Directions says which way is better for each measure: a signal in the better direction is only recorded (tier 1).
var Directions = map[string]string{"average_rounds": "lower", "first_pass_rate": "higher", "escalation_rate": "lower",
	"abandonment_rate": "lower", "tests_failing_first_share": "higher", "deviations_per_ticket": "lower"}

var tierActions = []string{"record", "say", "observe-pass"}

// weRule is one zone rule: of the last span tickets, need must be beyond sigmas standard deviations on one side
// (0 sigmas: the centre line).
type weRule struct{ span, need, sigmas int }

var weRules = map[int]weRule{1: {1, 1, 3}, 2: {3, 2, 2}, 3: {5, 4, 1}, 4: {8, 8, 0}}

var weText = map[int]string{
	1: "one ticket beyond 3 standard deviations from the baseline mean",
	2: "2 of the last 3 tickets beyond 2 standard deviations, on the same side",
	3: "4 of the last 5 tickets beyond 1 standard deviation, on the same side",
	4: "8 tickets in a row on the same side of the baseline mean",
}

// BandSettings is observe.bands: the window, the rules' tiers and what each tier does.
type BandSettings struct {
	Enabled   bool                `json:"-"`
	Window    int                 `json:"window"`
	MinSample int                 `json:"min_sample"`
	Recent    int                 `json:"recent"`
	Measures  []string            `json:"-"`
	Rules     map[string]int      `json:"rules"`
	Tiers     map[string][]string `json:"tiers"`
}

// bandSettings is observe.bands from the project's settings over the defaults, and every problem with what was given.
// A map or list the file gives replaces the default whole: a rules map naming only rule 1 applies only rule 1.
func bandSettings(project string) (BandSettings, []string) {
	d := config.Default().Observe.Bands
	defaults := BandSettings{Enabled: d.Enabled, Window: d.Window, MinSample: d.MinSample, Recent: d.Recent,
		Measures: d.Measures, Rules: d.Rules, Tiers: d.Tiers}
	cfg, err := config.Load(project)
	if err != nil {
		return defaults, []string{"The settings file cannot be read: " + err.Error()}
	}
	b := cfg.Observe.Bands
	s := BandSettings{Enabled: b.Enabled, Window: b.Window, MinSample: b.MinSample, Recent: b.Recent, Measures: b.Measures,
		Rules: b.Rules, Tiers: b.Tiers}
	// config merges a map the file gives into the default one; the raw file says what was given.
	var raw struct {
		Observe struct {
			Bands map[string]jsontext.Value `json:"bands"`
		} `json:"observe"`
	}
	if data, err := os.ReadFile(store.In(project).Config()); err == nil && json.Unmarshal(data, &raw) == nil {
		given := raw.Observe.Bands
		if v, ok := given["rules"]; ok {
			s.Rules = nil
			_ = json.Unmarshal(v, &s.Rules)
		}
		if v, ok := given["tiers"]; ok {
			s.Tiers = nil
			_ = json.Unmarshal(v, &s.Tiers)
		}
	}
	var problems []string
	for key := range b.Rest {
		problems = append(problems, "observe.bands."+key+" is not a setting.")
	}
	sort.Strings(problems)
	for _, r := range []struct {
		name      string
		v, lo, hi int
	}{{"window", s.Window, 5, 500}, {"min_sample", s.MinSample, 5, 500}, {"recent", s.Recent, 1, 50}} {
		if r.v < r.lo || r.v > r.hi {
			problems = append(problems, fmt.Sprintf("observe.bands.%s must be a whole number from %d to %d.", r.name, r.lo, r.hi))
		}
	}
	if len(problems) == 0 && s.MinSample > s.Window {
		problems = append(problems, "observe.bands.min_sample cannot be more than observe.bands.window.")
	}
	known := true
	for _, m := range s.Measures {
		_, ok := Directions[m]
		known = known && ok
	}
	if len(s.Measures) == 0 || !known {
		problems = append(problems, "observe.bands.measures must list scorecard measures: "+strings.Join(measureNames(), ", ")+".")
	}
	rulesOK := s.Rules != nil
	for k, v := range s.Rules {
		rulesOK = rulesOK && (k == "1" || k == "2" || k == "3" || k == "4") && v >= 1 && v <= 3
	}
	if !rulesOK {
		problems = append(problems, `observe.bands.rules maps a rule ("1" to "4") to the tier it raises (1, 2 or 3).`)
	}
	tiersOK := len(s.Tiers) == 3
	for _, k := range []string{"1", "2", "3"} {
		actions, ok := s.Tiers[k]
		tiersOK = tiersOK && ok
		for _, a := range actions {
			tiersOK = tiersOK && slices.Contains(tierActions, a)
		}
	}
	if !tiersOK {
		problems = append(problems, `observe.bands.tiers names tiers "1", "2" and "3", each with actions from: `+strings.Join(tierActions, ", ")+".")
	}
	if len(problems) > 0 {
		return defaults, problems
	}
	return s, nil
}

func measureNames() []string {
	return []string{"average_rounds", "first_pass_rate", "escalation_rate", "abandonment_rate", "tests_failing_first_share", "deviations_per_ticket"}
}

type point struct {
	ticket string
	value  float64
}

// bandSeries is each measure as one value per ticket it counts, in closing order: the scorecard's own definitions,
// per ticket.
func bandSeries(records []Run) map[string][]point {
	s := map[string][]point{}
	for _, r := range records {
		t := r.TicketID
		if r.merged() {
			if n := r.number("rounds"); n != nil {
				s["average_rounds"] = append(s["average_rounds"], point{t, *n})
			}
			s["first_pass_rate"] = append(s["first_pass_rate"], point{t, one(r.is("first_pass"))})
		}
		s["escalation_rate"] = append(s["escalation_rate"], point{t, one(r.is("escalated"))})
		s["abandonment_rate"] = append(s["abandonment_rate"], point{t, one(r.outcome() == "abandoned")})
		failing, passing := r.count("tests_seen_failing_first"), r.count("tests_passing_on_first_run")
		if failing+passing != 0 {
			s["tests_failing_first_share"] = append(s["tests_failing_first_share"], point{t, failing / (failing + passing)})
		}
		s["deviations_per_ticket"] = append(s["deviations_per_ticket"], point{t, float64(len(r.items("deviations")))})
	}
	return s
}

func one(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// RuleSignal is one zone rule the ticket at a point completes: on which side (1 above, -1 below) and the positions of
// the tickets beyond the line.
type RuleSignal struct {
	Rule, Side int
	Hits       []int
}

// RuleSignals is every rule the value at point completes against a baseline mean and standard deviation. The ticket
// itself must be one of those beyond the line. With no spread in the baseline, any value off the mean is beyond every
// line.
func RuleSignals(values []float64, point int, mean, sd float64) []RuleSignal {
	var found []RuleSignal
	for _, rule := range []int{1, 2, 3, 4} {
		w := weRules[rule]
		if point-w.span+1 < 0 {
			continue
		}
		for _, side := range []int{1, -1} {
			beyond := func(x float64) bool { return (x-mean)*float64(side) > float64(w.sigmas)*sd }
			if !beyond(values[point]) {
				continue
			}
			var hits []int
			for i := point - w.span + 1; i <= point; i++ {
				if beyond(values[i]) {
					hits = append(hits, i)
				}
			}
			if len(hits) >= w.need {
				found = append(found, RuleSignal{rule, side, hits})
			}
		}
	}
	return found
}

// Signal is a rule a ticket completed, in the bands' answer and log.
type Signal struct {
	Rule      int      `json:"rule"`
	RuleText  string   `json:"rule_text"`
	Ticket    string   `json:"ticket"`
	Side      string   `json:"side"`      // above or below
	Direction string   `json:"direction"` // worse or better
	Tier      int      `json:"tier"`
	Tickets   []string `json:"tickets"`
}

type bandState struct {
	mean, sd         float64
	baseline, recent []point
	signals          []Signal
	tier             int
}

// bandAt is the band and its signals when the first end values were all there was; nil below the minimum sample.
func bandAt(series []point, end int, s BandSettings, direction string) *bandState {
	if end < s.MinSample+1 {
		return nil
	}
	recentN := min(s.Recent, end-s.MinSample)
	start := end - recentN
	baseline := series[max(0, start-s.Window):start]
	var mean float64
	for _, p := range baseline {
		mean += p.value
	}
	mean /= float64(len(baseline))
	var sd float64
	if len(baseline) > 1 {
		var sq float64
		for _, p := range baseline {
			sq += (p.value - mean) * (p.value - mean)
		}
		sd = math.Sqrt(sq / float64(len(baseline)-1))
	}
	values := make([]float64, end)
	for i := range values {
		values[i] = series[i].value
	}
	st := &bandState{mean: mean, sd: sd, baseline: baseline, recent: series[start:end], signals: []Signal{}}
	for at := start; at < end; at++ {
		for _, rs := range RuleSignals(values, at, mean, sd) {
			worse := (rs.Side > 0) == (direction == "lower")
			tier := 1
			if worse {
				t, ok := s.Rules[strconv.Itoa(rs.Rule)]
				if !ok {
					continue // the settings do not apply this rule
				}
				tier = t
			}
			sig := Signal{Rule: rs.Rule, RuleText: weText[rs.Rule], Ticket: series[at].ticket, Side: "above", Direction: "better", Tier: tier}
			if rs.Side < 0 {
				sig.Side = "below"
			}
			if worse {
				sig.Direction = "worse"
				st.tier = max(st.tier, tier)
			}
			for _, i := range rs.Hits {
				sig.Tickets = append(sig.Tickets, series[i].ticket)
			}
			st.signals = append(st.signals, sig)
		}
	}
	return st
}

// bandEpisode is when the current breach began (the ticket that first put the measure outside its band, in this run of
// breaches) and the ticket at which it last reached its present tier.
func bandEpisode(series []point, s BandSettings, direction string, tier int) (since, tierSince string) {
	end := len(series)
	since, tierSince = series[end-1].ticket, series[end-1].ticket
	rising := true
	for ; end >= 1; end-- {
		st := bandAt(series, end, s, direction)
		if st == nil || st.tier == 0 {
			break
		}
		since = series[end-1].ticket
		if rising && st.tier >= tier {
			tierSince = series[end-1].ticket
		} else {
			rising = false
		}
	}
	return since, tierSince
}

// runPositions is each ticket's place among the non-empty lines of runs.jsonl, the count last-pass.json's runs_total
// is taken from.
func runPositions(project string) map[string]int {
	data, err := os.ReadFile(runsPath(project))
	if err != nil {
		return nil
	}
	positions, count := map[string]int{}, 0
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		count++
		var fields map[string]jsontext.Value
		if json.Unmarshal([]byte(line), &fields) == nil {
			if id := str(fields["ticket_id"]); fields["ticket_id"].Kind() == '"' {
				positions[strings.TrimSpace(id)] = count
			}
		}
	}
	return positions
}

// Dismissal is a person's word that one breach does not matter, kept in bands-dismissed.json.
type Dismissal struct {
	Measure string     `json:"measure"`
	Since   string     `json:"since"`
	Tier    int        `json:"tier"`
	Reason  string     `json:"reason"`
	By      string     `json:"by"`
	At      string     `json:"at"`
	Rest    store.Rest `json:"-"`
}

type dismissedFile struct {
	Dismissed []jsontext.Value `json:"dismissed"`
	Rest      store.Rest       `json:"-"`
}

// dismissals is every dismissal on record, oldest first; an entry that is not one is left as it is and skipped.
func dismissals(project string) (dismissedFile, []Dismissal) {
	var f dismissedFile
	if _, err := store.ReadOr(bandsDismissedPath(project), &f); err != nil {
		return dismissedFile{}, nil
	}
	var out []Dismissal
	for _, v := range f.Dismissed {
		var d Dismissal
		if v.Kind() == '{' && store.Unmarshal(v, &d) == nil {
			out = append(out, d)
		}
	}
	return f, out
}

// Band is a measure's band: its mean, spread and the lines at 1, 2 and 3 standard deviations.
type Band struct {
	Mean              float64 `json:"mean"`
	StandardDeviation float64 `json:"standard_deviation"`
	Lower1Sigma       float64 `json:"lower_1_sigma"`
	Upper1Sigma       float64 `json:"upper_1_sigma"`
	Lower2Sigma       float64 `json:"lower_2_sigma"`
	Upper2Sigma       float64 `json:"upper_2_sigma"`
	Lower3Sigma       float64 `json:"lower_3_sigma"`
	Upper3Sigma       float64 `json:"upper_3_sigma"`
}

// BandSample is how many tickets a measure's band stands on, and which.
type BandSample struct {
	TicketsWithAValue int      `json:"tickets_with_a_value"`
	Baseline          *int     `json:"baseline,omitzero"`
	Recent            *int     `json:"recent,omitzero"`
	BaselineTickets   []string `json:"baseline_tickets,omitzero"`
	RecentTickets     []string `json:"recent_tickets,omitzero"`
}

// Breach is a measure outside its band: since which ticket, at which tier, and what that tier does.
type Breach struct {
	Since     string     `json:"since"`
	Tier      int        `json:"tier"`
	TierSince string     `json:"tier_since"`
	Actions   []string   `json:"actions"`
	Dismissed *Dismissed `json:"dismissed"`
}

// Dismissed is the part of a dismissal a breach shows.
type Dismissed struct {
	Reason string `json:"reason"`
	By     string `json:"by"`
	At     string `json:"at"`
}

// Value is one recent ticket's value of a measure.
type Value struct {
	Ticket string  `json:"ticket"`
	Value  float64 `json:"value"`
}

// MeasureBand is one watched measure against its band.
type MeasureBand struct {
	Direction    string     `json:"direction"` // "lower is better"
	Sample       BandSample `json:"sample"`
	State        string     `json:"state"` // inside, outside, "outside, dismissed" or NotEnough
	Note         string     `json:"note,omitzero"`
	Band         *Band      `json:"band,omitzero"`
	RecentValues []Value    `json:"recent_values,omitzero"`
	Signals      []Signal   `json:"signals,omitzero"`
	Breach       *Breach    `json:"breach,omitzero"`
}

// PassDue is a tier-3 breach that makes an observe pass due.
type PassDue struct {
	Measure   string `json:"measure"`
	Tier      int    `json:"tier"`
	Since     string `json:"since"`
	TierSince string `json:"tier_since"`
	Rules     []int  `json:"rules"`
}

// Bands is every watched measure's band, its signals and any breach, with what the tiers say to do.
type Bands struct {
	Enabled        *bool                  `json:"enabled"` // null when the settings are not valid
	Problems       []string               `json:"problems,omitzero"`
	Settings       *BandSettings          `json:"settings,omitzero"`
	Method         string                 `json:"method,omitzero"`
	Measures       map[string]MeasureBand `json:"measures"`
	Tier           int                    `json:"tier"`
	Say            *string                `json:"say"`
	ObservePassDue []PassDue              `json:"observe_pass_due"`
	Note           string                 `json:"note,omitzero"`
	// Recorded and Next are the bands command's: how many log lines it added, and what to do next.
	Recorded *int   `json:"recorded,omitzero"`
	Next     string `json:"next,omitzero"`
}

func (b Bands) Words() string {
	switch {
	case b.Enabled == nil:
		return b.Note + "\n- " + strings.Join(b.Problems, "\n- ")
	case !*b.Enabled:
		return b.Note
	}
	var lines []string
	if b.Say != nil {
		lines = append(lines, *b.Say)
	}
	names := make([]string, 0, len(b.Measures))
	for n := range b.Measures {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		m := b.Measures[n]
		line := fmt.Sprintf("%s: %s", n, m.State)
		if m.Breach != nil {
			line += fmt.Sprintf(" since %s, tier %d", m.Breach.Since, m.Breach.Tier)
		}
		lines = append(lines, line)
	}
	if b.Next != "" {
		lines = append(lines, b.Next)
	}
	return strings.Join(lines, "\n")
}

// BandsOf is every watched measure against its band over every finished ticket on record. It reads only.
func BandsOf(project string) Bands {
	s, problems := bandSettings(project)
	if len(problems) > 0 {
		return Bands{Problems: problems, Measures: map[string]MeasureBand{}, ObservePassDue: []PassDue{},
			Note: "The control band settings in .factory/config.json are not valid, so no band was computed."}
	}
	if !s.Enabled {
		off := false
		return Bands{Enabled: &off, Measures: map[string]MeasureBand{}, ObservePassDue: []PassDue{},
			Note: "Control bands are switched off (observe.bands.enabled)."}
	}
	runs, _ := readRuns(project)
	series := bandSeries(recent(runs, len(runs)))
	positions := runPositions(project)
	var last struct {
		RunsTotal jsontext.Value `json:"runs_total"`
	}
	_, _ = store.ReadOr(lastPassPath(project), &last)
	seen := 0
	if n := num(last.RunsTotal); n != nil && *n == math.Trunc(*n) {
		seen = int(*n)
	}
	_, dismissed := dismissals(project)
	on := true
	out := Bands{Enabled: &on, Settings: &s, Method: method, Measures: map[string]MeasureBand{}, ObservePassDue: []PassDue{}}
	var say []string
	for _, name := range s.Measures {
		values, direction := series[name], Directions[name]
		entry := MeasureBand{Direction: direction + " is better", Sample: BandSample{TicketsWithAValue: len(values)}}
		st := bandAt(values, len(values), s, direction)
		if st == nil {
			entry.State = NotEnough
			entry.Note = fmt.Sprintf("A band needs %d finished tickets with a value for this measure and one more to check; there are %d.",
				s.MinSample, len(values))
			out.Measures[name] = entry
			continue
		}
		nb, nr := len(st.baseline), len(st.recent)
		entry.Sample.Baseline, entry.Sample.Recent = &nb, &nr
		for _, p := range st.baseline {
			entry.Sample.BaselineTickets = append(entry.Sample.BaselineTickets, p.ticket)
		}
		for _, p := range st.recent {
			entry.Sample.RecentTickets = append(entry.Sample.RecentTickets, p.ticket)
			entry.RecentValues = append(entry.RecentValues, Value{p.ticket, round(p.value, 4)})
		}
		m, sd := st.mean, st.sd
		entry.Band = &Band{Mean: round(m, 4), StandardDeviation: round(sd, 4),
			Lower1Sigma: round(m-sd, 4), Upper1Sigma: round(m+sd, 4), Lower2Sigma: round(m-2*sd, 4), Upper2Sigma: round(m+2*sd, 4),
			Lower3Sigma: round(m-3*sd, 4), Upper3Sigma: round(m+3*sd, 4)}
		entry.Signals = st.signals
		entry.State = "inside"
		if st.tier > 0 {
			since, tierSince := bandEpisode(values, s, direction, st.tier)
			actions := s.Tiers[strconv.Itoa(st.tier)]
			breach := &Breach{Since: since, Tier: st.tier, TierSince: tierSince, Actions: actions}
			for i := len(dismissed) - 1; i >= 0; i-- {
				if d := dismissed[i]; d.Measure == name && d.Since == since {
					breach.Dismissed = &Dismissed{Reason: d.Reason, By: d.By, At: d.At}
					break
				}
			}
			if breach.Dismissed != nil {
				entry.State = "outside, dismissed"
			} else {
				entry.State = "outside"
				if slices.Contains(actions, "say") {
					say = append(say, name)
				}
				if slices.Contains(actions, "observe-pass") && positions[tierSince] > seen {
					var rules []int
					for _, sig := range st.signals {
						if sig.Direction == "worse" && !slices.Contains(rules, sig.Rule) {
							rules = append(rules, sig.Rule)
						}
					}
					sort.Ints(rules)
					out.ObservePassDue = append(out.ObservePassDue, PassDue{name, st.tier, since, tierSince, rules})
				}
			}
			entry.Breach = breach
		}
		out.Measures[name] = entry
	}
	for _, m := range out.Measures {
		if m.Breach != nil && m.Breach.Dismissed == nil {
			out.Tier = max(out.Tier, m.Breach.Tier)
		}
	}
	if len(say) > 0 {
		line := fmt.Sprintf(SayLine, strings.Join(say, ", "))
		out.Say = &line
	}
	return out
}

// logLine is one line of bands-log.jsonl: a signal or a breach, recorded once by its key.
type logLine struct {
	Key        string   `json:"key"`
	Measure    string   `json:"measure"`
	Rule       int      `json:"rule,omitzero"`
	Ticket     string   `json:"ticket,omitzero"`
	Side       string   `json:"side,omitzero"`
	Direction  string   `json:"direction,omitzero"`
	Since      string   `json:"since,omitzero"`
	Tier       int      `json:"tier"`
	TierSince  string   `json:"tier_since,omitzero"`
	Tickets    []string `json:"tickets,omitzero"`
	RecordedAt string   `json:"recorded_at"`
}

// RecordBands writes each signal (whose tier records) and each breach once to bands-log.jsonl, and says how many lines
// it added.
func RecordBands(project string, b Bands, stamp string) (int, error) {
	if b.Settings == nil {
		return 0, nil
	}
	type keyed struct {
		Key string `json:"key"`
	}
	old, _, err := store.Events[keyed](bandsLogPath(project))
	if err != nil {
		return 0, fmt.Errorf("reading the control bands' log: %w", err)
	}
	known := map[string]bool{}
	for _, e := range old {
		known[e.Key] = true
	}
	names := make([]string, 0, len(b.Measures))
	for n := range b.Measures {
		names = append(names, n)
	}
	sort.Strings(names)
	added := 0
	write := func(l logLine) error {
		if known[l.Key] {
			return nil
		}
		known[l.Key] = true
		added++
		l.RecordedAt = stamp
		return store.Append(bandsLogPath(project), l)
	}
	for _, name := range names {
		m := b.Measures[name]
		for _, s := range m.Signals {
			if !slices.Contains(b.Settings.Tiers[strconv.Itoa(s.Tier)], "record") {
				continue
			}
			key := fmt.Sprintf("signal:%s:%d:%s:%s", name, s.Rule, s.Side, s.Ticket)
			if err := write(logLine{Key: key, Measure: name, Rule: s.Rule, Ticket: s.Ticket, Side: s.Side, Direction: s.Direction,
				Tier: s.Tier, Tickets: s.Tickets}); err != nil {
				return added, err
			}
		}
		if br := m.Breach; br != nil {
			key := fmt.Sprintf("breach:%s:%s:%d", name, br.Since, br.Tier)
			if err := write(logLine{Key: key, Measure: name, Since: br.Since, Tier: br.Tier, TierSince: br.TierSince}); err != nil {
				return added, err
			}
		}
	}
	return added, nil
}
