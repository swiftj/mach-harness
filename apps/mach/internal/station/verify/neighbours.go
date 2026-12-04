package verify

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"mach/internal/slice"
)

// The neighbouring shipped scenarios a verification proves again (M15; 0.38.1 neighbours.py). At start, up to
// verify.neighbours scenarios that shipped with other slices of the same epic are chosen by rule, never by a model:
//
//  1. Slices whose rule this spec changes, replaces or retires are left out whole: their old scenarios may rightly fail.
//  2. A scenario covering a rule this spec keeps is left out: this slice's own scenario proves it.
//  3. A scenario covering a rule no longer in force is left out.
//  4. The slices this one depends on first (nearest by slice ID), then the other shipped slices of the same epic, most
//     recently shipped (highest slice ID) first.
//  5. Round robin: one scenario from each slice before a second from any, each slice's in AC order, up to the limit.

const (
	neighboursDefault = 2
	neighboursMaximum = 10
	oldTemplateValue  = 2 // what templates/config.json shipped as verify.neighbours before 0.29.0
	stepLimit         = 400
	titleLimit        = 200
	skippedShown      = 20
)

var (
	sliceNumberRE = regexp.MustCompile(`^SLICE-([0-9]{3,})$`)
	// headerRE is the header line intake puts under a handed-over spec's title (0.38.1 intake.HEADER_RE).
	headerRE = regexp.MustCompile(`^> Epic: (.{1,200}) \((EPIC-[0-9]{3,})(?:, issue #([0-9]{1,9}))?\)\. Slice issue: (?:#([0-9]{1,9})|none)\.` +
		`(?: Serves: (IDEA-[0-9]{3,}) (O-[1-9][0-9]{0,3}(?:, O-[1-9][0-9]{0,3}){0,49})\.)?$`)
)

func sliceNumber(id string) int {
	if m := sliceNumberRE.FindStringSubmatch(id); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 0
}

// neighboursSetting is verify.neighbours: a whole number from 0 to 10. Missing reads as 2; anything else unusable
// reads as 2 too, with a note, so a typo never switches the check off.
func neighboursSetting(s settings) (int, string) {
	if !s.neighboursSet {
		return neighboursDefault, ""
	}
	var n float64
	text := strings.TrimSpace(string(s.neighbours))
	if jsontext.Value(text).Kind() == '0' && json.Unmarshal(s.neighbours, &n) == nil && !strings.ContainsAny(text, ".eE") && n >= 0 && n <= neighboursMaximum {
		return int(n), ""
	}
	return neighboursDefault, fmt.Sprintf("verify.neighbours in .factory/config.json must be a whole number from 0 to %d; it was not, so %d is used.",
		neighboursMaximum, neighboursDefault)
}

// shippedScenario is one scenario of a shipped slice.
type shippedScenario struct {
	ID     string
	Title  string
	Covers []string
	Steps  []Step
}

// shippedSlice is one shipped slice as choose reads it.
type shippedSlice struct {
	EpicID     string
	Scenarios  []shippedScenario
	NotInForce []string
}

// effectRow is a row of this spec's '## Effects on shipped behaviour'.
type effectRow struct{ SliceID, RuleID, Effect string }

// chooseNeighbours is the rule itself. Pure: the same inputs give the same choice. The chosen have no IDs yet.
func chooseNeighbours(own, epicID string, dependsOn []string, rows []effectRow, shipped map[string]shippedSlice, limit int) ([]Neighbour, []Skipped) {
	skipped := []Skipped{}
	if limit <= 0 || epicID == "" {
		return []Neighbour{}, skipped
	}
	touchedSet := map[string]bool{}
	kept := map[[2]string]bool{}
	for _, r := range rows {
		if (r.Effect == "changed" || r.Effect == "replaced" || r.Effect == "retired") && r.SliceID != "" {
			touchedSet[r.SliceID] = true
		}
		if r.Effect == "kept" {
			kept[[2]string{r.SliceID, r.RuleID}] = true
		}
	}
	byNumber := func(list []string, desc bool) {
		sort.SliceStable(list, func(i, j int) bool {
			if desc {
				return sliceNumber(list[i]) > sliceNumber(list[j])
			}
			return sliceNumber(list[i]) < sliceNumber(list[j])
		})
	}
	var touched []string
	for s := range touchedSet {
		touched = append(touched, s)
	}
	sort.Strings(touched)
	byNumber(touched, false)
	for _, s := range touched {
		if _, ok := shipped[s]; ok {
			skipped = append(skipped, Skipped{SliceID: s, Why: "this spec changes, replaces or retires one of its rules, so its old scenarios may rightly fail"})
		}
	}
	depSet := map[string]bool{}
	for _, d := range dependsOn {
		if _, ok := shipped[d]; ok && d != own && !touchedSet[d] {
			depSet[d] = true
		}
	}
	var deps, recent []string
	for d := range depSet {
		deps = append(deps, d)
	}
	sort.Strings(deps)
	byNumber(deps, true)
	for id, spec := range shipped {
		if spec.EpicID == epicID && id != own && !touchedSet[id] && !depSet[id] {
			recent = append(recent, id)
		}
	}
	sort.Strings(recent)
	byNumber(recent, true)
	type queue struct {
		slice, why string
		items      []shippedScenario
	}
	var queues []queue
	add := func(ids []string, why string) {
		for _, id := range ids {
			spec := shipped[id]
			gone := map[string]bool{}
			for _, r := range spec.NotInForce {
				gone[r] = true
			}
			scenarios := append([]shippedScenario(nil), spec.Scenarios...)
			sort.SliceStable(scenarios, func(i, j int) bool {
				if len(scenarios[i].ID) != len(scenarios[j].ID) {
					return len(scenarios[i].ID) < len(scenarios[j].ID)
				}
				return scenarios[i].ID < scenarios[j].ID
			})
			var eligible []shippedScenario
			for _, s := range scenarios {
				keeps, out := false, false
				for _, rule := range s.Covers {
					if kept[[2]string{id, rule}] {
						keeps = true
					}
					if gone[rule] {
						out = true
					}
				}
				switch {
				case keeps:
					skipped = append(skipped, Skipped{SliceID: id, Scenario: s.ID, Why: "it covers a rule this spec keeps, which this slice's own scenario proves"})
				case out:
					skipped = append(skipped, Skipped{SliceID: id, Scenario: s.ID, Why: "it covers a rule that is no longer in force"})
				case len(s.Steps) > 0:
					eligible = append(eligible, s)
				}
			}
			queues = append(queues, queue{id, why, eligible})
		}
	}
	add(deps, "this slice depends on it")
	add(recent, "a recently shipped slice of the same epic")
	chosen := []Neighbour{}
	for depth := 0; len(chosen) < limit; depth++ {
		more := false
		for _, q := range queues {
			if len(chosen) >= limit {
				break
			}
			if len(q.items) > depth {
				more = true
				s := q.items[depth]
				var epic *string
				if e := shipped[q.slice].EpicID; e != "" {
					epic = &e
				}
				covers := append([]string{}, s.Covers...)
				chosen = append(chosen, Neighbour{SliceID: q.slice, EpicID: epic, Scenario: s.ID, Title: s.Title, Covers: covers, Steps: s.Steps, Why: q.why})
			}
		}
		if !more {
			break
		}
	}
	if len(skipped) > skippedShown {
		skipped = skipped[:skippedShown]
	}
	return chosen, skipped
}

// epicOfSpec is the epic named in a handed-over spec's header line (0.38.1 intake.without_header).
func epicOfSpec(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "# ") {
			if len(lines) > i+2 && lines[i+1] == "" {
				if m := headerRE.FindStringSubmatch(lines[i+2]); m != nil {
					return m[2]
				}
			}
			return ""
		}
	}
	return ""
}

// shown is spec text for the terminal and JSON: control characters out, one line, bounded.
func shown(text string, limit int) string {
	clean := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
	return cut(strings.Join(strings.Fields(clean), " "), limit)
}

func strp(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func emptyChoice(note string, limit int, epic string) *NeighbourChoice {
	return &NeighbourChoice{Chosen: []Neighbour{}, Skipped: []Skipped{}, Limit: limit, Note: &note, EpicID: strp(epic)}
}

// chooseNeighboursFor is what this verification proves again, read from the integration branch. Never fails: what
// cannot be read is no neighbours and a note that says why.
func (v *vt) chooseNeighboursFor(ctx context.Context) *NeighbourChoice {
	if v.testsOnly() {
		return emptyChoice("No neighbouring shipped scenarios: this ticket is proven by its tests, so nothing is driven.", 0, "")
	}
	// Before 0.29.0 every installed project's settings carried "neighbours": 2 from MACH's template, and MACH never
	// rewrites a project's settings. So 2 reads as not set (High risk only); any other number, or
	// "neighbours_every_risk": true beside it, is the project's own choice and applies at every risk.
	risk := val(v.cell.Risk)
	chosen := false
	if v.set.neighboursSet {
		var n float64
		isOld := json.Unmarshal(v.set.neighbours, &n) == nil && n == oldTemplateValue
		chosen = !isOld || v.set.neighboursEvery
	}
	if !chosen && risk != "High" {
		what := "not marked High risk"
		if risk != "" {
			what = risk + " risk"
		}
		return emptyChoice("No neighbouring shipped scenarios: they are driven again only for a High-risk change unless the project sets "+
			"verify.neighbours, and this change is "+what+".", 0, "")
	}
	limit, problem := neighboursSetting(v.set)
	if limit == 0 {
		return emptyChoice("No neighbouring shipped scenarios: verify.neighbours is 0 in .factory/config.json.", 0, "")
	}
	if v.n.ShippedSpecs == nil {
		return emptyChoice("No neighbouring shipped scenarios: the Factory's view of what has shipped is not part of this program yet.", limit, "")
	}
	specData, _ := readFile(v.t.Path("spec.md"))
	specText := strings.TrimPrefix(specData, "\ufeff")
	epic := ""
	var dependsOn []string
	if p := v.cell.Product; p != nil {
		epic = val(p.EpicID)
		dependsOn = p.DependsOn
	}
	if epic == "" {
		epic = epicOfSpec(specText)
	}
	if epic == "" {
		return emptyChoice("No neighbouring shipped scenarios: this slice belongs to no epic.", limit, "")
	}
	view, err := v.n.ShippedSpecs(ctx, v.t.Project)
	if err != nil {
		return emptyChoice("No neighbouring shipped scenarios: the shipped specs could not be read ("+err.Error()+").", limit, "")
	}
	if view.Commit == "" {
		said := strings.Join(view.Notes, " ")
		if said == "" {
			said = "no integration branch was found."
		}
		return emptyChoice("No neighbouring shipped scenarios: "+said, limit, epic)
	}
	own := val(v.cell.SliceID)
	table := map[string]shippedSlice{}
	for id, spec := range view.Specs {
		if id == own || !(spec.EpicID == epic || contains(dependsOn, id)) {
			continue
		}
		name := path.Base(spec.Path)
		if spec.Path == "" {
			name = id + ".md"
		}
		_, model := slice.Analyze(spec.Text, name, slice.Options{})
		var scenarios []shippedScenario
		if model != nil {
			for _, s := range model.Scenarios {
				if s.ID == nil {
					continue
				}
				steps := []Step{}
				for _, st := range s.Steps {
					steps = append(steps, Step{Keyword: st.Keyword, Text: shown(st.Text, stepLimit)})
				}
				scenarios = append(scenarios, shippedScenario{ID: *s.ID, Title: shown(s.Title, titleLimit), Covers: s.Covers, Steps: steps})
			}
		}
		table[id] = shippedSlice{EpicID: spec.EpicID, Scenarios: scenarios, NotInForce: view.NotInForce[id]}
	}
	var rows []effectRow
	for _, r := range slice.ParseEffects(specText).Rows {
		rows = append(rows, effectRow{r.SliceID, r.RuleID, r.Effect})
	}
	picked, skipped := chooseNeighbours(own, epic, dependsOn, rows, table, limit)
	for i := range picked {
		picked[i].ID = fmt.Sprintf("NEIGHBOUR-%d", i+1)
	}
	out := &NeighbourChoice{Chosen: picked, Skipped: skipped, Commit: strp(view.Commit), Branch: strp(view.Branch), EpicID: &epic, Limit: limit,
		SettingNote: problem}
	if len(picked) == 0 {
		note := fmt.Sprintf("No neighbouring shipped scenarios: no scenario of another shipped slice in %s is eligible at %s.", epic, cut(view.Commit, 12))
		out.Note = &note
	}
	return out
}

// neighbourSummary is which shipped scenarios were proven again, and how each came out.
func (v *vt) neighbourSummary(records map[string]Record) (*NeighbourSummary, []string) {
	near := v.res.Neighbours
	if near == nil || len(near.Chosen) == 0 {
		return nil, nil
	}
	s := &NeighbourSummary{Commit: near.Commit, Branch: near.Branch, EpicID: near.EpicID, Limit: near.Limit, Skipped: near.Skipped, Checks: []NeighbourCheck{}}
	if s.Skipped == nil {
		s.Skipped = []Skipped{}
	}
	failures := []string{}
	for _, item := range near.Chosen {
		c := NeighbourCheck{ID: item.ID, SliceID: item.SliceID, EpicID: item.EpicID, Scenario: item.Scenario, Title: item.Title, Why: item.Why}
		if r, ok := records[item.ID]; ok {
			result := r.Result
			c.Result = &result
			if result == "fail" {
				failures = append(failures, item.SliceID)
			}
		}
		s.Checks = append(s.Checks, c)
	}
	return s, failures
}

// val is the string a *string holds, "" for nil.
func val(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
