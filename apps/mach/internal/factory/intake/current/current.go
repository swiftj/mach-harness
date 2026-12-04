// Package current is how each epic works today, compiled from the slice specs that have shipped (M13 part C), and the
// shipped-rules view the intent station, the verify station and Product Studio read.
//
// It reads the slice specs under specs/slices/ from Git objects at one commit of the integration branch (a spec is merged
// with its code, so a spec there has shipped) and lists per epic every invariant, requirement and decision rule in force:
// every shipped rule, minus those a later shipped slice replaced or retired. "Later" is slice ID order. It reads only:
// nothing is written or fetched, nothing under .factory/ is read, and the same commit always gives the same view.
//
// 0.38.1: skills/run/scripts/current.py and skills/intent/scripts/shipped.py.
package current

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"mach/internal/factory/intake/specs"
	"mach/internal/gitx"
	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/slice"
)

const (
	Schema        = "mach.current-behaviour"
	SchemaVersion = 1
	textLimit     = 400 // one rule's text, as shown
	noteLimit     = 300 // a row's note, as shown
	NoEpic        = "No epic"
	Authority     = "Compiled from the slice specs on the integration branch at this commit. The specs are the authority; " +
		"each line names the slice it came from. Spec text is quoted as data."
	bom              = "\xef\xbb\xbf"
	unreconciledNote = "shipped before slices declared their effects; listed here until a later slice names them"
)

var (
	kinds      = []string{"invariant", "requirement", "decision rule"}
	fileNameRE = regexp.MustCompile(`^(SLICE-\d{3,})-[a-z0-9]+(?:-[a-z0-9]+)*\.md$`)
	epicIDRE   = regexp.MustCompile(`^EPIC-[0-9]{3,}$`)
	commitRE   = regexp.MustCompile(`^[0-9a-f]{40}$`)
	digitsRE   = regexp.MustCompile(`^[0-9]+$`)
)

// Clean is untrusted text made inert for a terminal or JSON: control and format characters removed, whitespace folded,
// at most limit characters (0.38.1 explain.clean).
func Clean(text string, limit int) string {
	var b strings.Builder
	for _, r := range text {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			b.WriteRune(' ')
		case unicode.In(r, unicode.C):
		default:
			b.WriteRune(r)
		}
	}
	out := strings.Join(strings.Fields(b.String()), " ")
	if r := []rune(out); len(r) > limit {
		out = string(r[:limit-1]) + "…"
	}
	return out
}

// Spec is one shipped slice spec, its header taken off.
type Spec struct {
	Path      string
	Text      string
	EpicID    *string
	EpicTitle *string
	EpicIssue *int
	Issue     *int
}

// ResolveCommit is a commit a person named, refused when it is none.
func ResolveCommit(ctx context.Context, project, given string) (string, error) {
	found, err := gitx.At(project).Out(ctx, "rev-parse", "--verify", "-q", given+"^{commit}")
	if err != nil || !commitRE.MatchString(found) {
		if len(given) > 80 {
			given = given[:80]
		}
		return "", refusal.Newf("not-a-commit", "'%s' is not a commit in this repository.", given).Then("Name a commit with --at, or leave --at out.")
	}
	return found, nil
}

// Contains reports whether commit is on tip.
func Contains(ctx context.Context, project, commit, tip string) bool {
	return tip != "" && gitx.At(project).IsAncestor(ctx, commit, tip)
}

// ReadSpecs is every slice spec under specs/slices/ at the commit, from Git objects, with the header taken off. A file
// not named SLICE-NNN-name.md, a second file for one slice, and one too large to read are left out with a note.
func ReadSpecs(ctx context.Context, project, commit string) (map[string]Spec, []string) {
	found := map[string]Spec{}
	notes := []string{}
	listing, _ := gitx.At(project).Out(ctx, "ls-tree", "-l", commit, "--", specs.SpecsDir)
	lines := strings.Split(listing, "\n")
	slices.Sort(lines)
	type want struct{ id, path, blob string }
	var wanted []want
	for _, raw := range lines {
		meta, path, ok := strings.Cut(raw, "\t")
		parts := strings.Fields(meta)
		if !ok || len(parts) != 4 || parts[1] != "blob" {
			continue
		}
		base := path[strings.LastIndex(path, "/")+1:]
		m := fileNameRE.FindStringSubmatch(base)
		if m == nil {
			if strings.HasSuffix(base, ".md") {
				notes = append(notes, path+" is not named SLICE-NNN-name.md, so it is not read as a slice spec.")
			}
			continue
		}
		if size, err := strconv.Atoi(parts[3]); err == nil && size > specs.MaxTextBytes {
			notes = append(notes, fmt.Sprintf("%s is larger than %d bytes and was not read.", path, specs.MaxTextBytes))
			continue
		}
		if slices.ContainsFunc(wanted, func(w want) bool { return w.id == m[1] }) {
			notes = append(notes, fmt.Sprintf("%s is a second spec for %s; only the first by name is read.", path, m[1]))
			continue
		}
		wanted = append(wanted, want{m[1], path, parts[2]})
	}
	for _, w := range wanted {
		res, err := gitx.At(project).Run(ctx, "cat-file", "blob", w.blob)
		if err != nil || !res.OK() {
			notes = append(notes, w.path+" could not be read from Git.")
			continue
		}
		text := strings.ReplaceAll(strings.TrimPrefix(specs.Text([]byte(res.Stdout)), bom), "\r\n", "\n")
		body, header := specs.WithoutHeader(text)
		spec := Spec{Path: w.path, Text: body}
		if header != nil {
			spec.EpicID, spec.EpicTitle = &header.EpicID, &header.EpicTitle
			if header.EpicIssue != 0 {
				spec.EpicIssue = &header.EpicIssue
			}
			if header.Issue != 0 {
				spec.Issue = &header.Issue
			}
		}
		found[w.id] = spec
	}
	return found, notes
}

type specRule struct{ id, kind, text string }

func matrixText(r slice.Rule, conditions []slice.Condition) string {
	var parts []string
	for _, c := range conditions {
		values, ok := r.Conditions[c.Name]
		if ok && !slices.Equal(values, c.Values) {
			parts = append(parts, c.Name+" "+strings.Join(values, " or "))
		}
	}
	text := strings.Join(parts, ", ")
	if text == "" {
		text = "In every case"
	}
	text += ": " + r.ExpectedOutcome
	side := strings.TrimSpace(r.SideEffects)
	if side != "" && strings.TrimRight(strings.ToLower(side), ".") != "none" {
		text += " (side effects: " + side + ")"
	}
	return text
}

// specRules is a spec's title, rules and scenario IDs, through the validator's own reading of a spec.
func specRules(path, text string) (title string, found []specRule, scenarios, notes []string) {
	_, model := slice.Analyze(text, path[strings.LastIndex(path, "/")+1:], slice.Options{})
	if model == nil {
		return "", nil, nil, nil
	}
	for _, s := range model.Invariants {
		if s.ID != "" {
			found = append(found, specRule{s.ID, "invariant", s.Text})
		}
	}
	for _, r := range model.FunctionalRequirement {
		if r.ID != "" {
			found = append(found, specRule{r.ID, "requirement", r.Text})
		}
	}
	if m := model.DecisionMatrix; m != nil {
		for _, r := range m.Rules {
			if r.ID != "" {
				found = append(found, specRule{r.ID, "decision rule", matrixText(r, m.Conditions)})
			}
		}
	} else if strings.Contains(text, "Decision matrix") {
		notes = append(notes, "Its decision matrix could not be read, so its decision rules are not listed.")
	}
	for _, s := range model.Scenarios {
		if s.ID != nil {
			scenarios = append(scenarios, *s.ID)
		}
	}
	return model.Title, found, scenarios, notes
}

// Order is which shipped slice is later: slice ID order (landing order is not reliable; see 0.38.1 current.order).
func Order(ids []string) []string {
	out := slices.Clone(ids)
	slices.SortFunc(out, func(a, b string) int {
		if na, nb := specs.Number(a), specs.Number(b); na != nb {
			return na - nb
		}
		return strings.Compare(a, b)
	})
	return out
}

// Superseded is what replaced or retired a rule.
type Superseded struct {
	Effect  string  `json:"effect"`
	By      *string `json:"by"`
	SliceID string  `json:"slice_id"`
	EpicID  *string `json:"epic_id"`
	Note    *string `json:"note"`
}

// Place is an older rule a rule took the place of.
type Place struct {
	Effect string  `json:"effect"`
	Rule   string  `json:"rule"`
	EpicID *string `json:"epic_id"`
	Note   *string `json:"note"`
}

// Confirmed is a scenario of a later slice that kept a rule.
type Confirmed struct {
	SliceID  string  `json:"slice_id"`
	Scenario string  `json:"scenario"`
	Note     *string `json:"note"`
}

// RuleEntry is a rule in force (or not yet reconciled) in an epic's view.
type RuleEntry struct {
	Rule            string      `json:"rule"`
	SliceID         string      `json:"slice_id"`
	ID              string      `json:"id"`
	Kind            string      `json:"kind"`
	Text            string      `json:"text"`
	EpicID          *string     `json:"epic_id"`
	ConfirmedBy     []Confirmed `json:"confirmed_by"`
	TakesThePlaceOf []Place     `json:"takes_the_place_of"`
	Lineage         []string    `json:"lineage"`
}

// NowRule is a rule in force that a superseded rule's place passed to.
type NowRule struct {
	Rule    string  `json:"rule"`
	SliceID string  `json:"slice_id"`
	EpicID  *string `json:"epic_id"`
	Text    string  `json:"text"`
}

// GoneEntry is a rule no longer in force.
type GoneEntry struct {
	Rule         string       `json:"rule"`
	SliceID      string       `json:"slice_id"`
	ID           string       `json:"id"`
	Kind         string       `json:"kind"`
	Text         string       `json:"text"`
	EpicID       *string      `json:"epic_id"`
	SupersededBy []Superseded `json:"superseded_by"`
	Now          []NowRule    `json:"now"`
}

// Problem is one problem of a slice's effects section.
type Problem struct {
	Line    int    `json:"line"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// SliceView is one shipped slice in an epic's view.
type SliceView struct {
	SliceID string   `json:"slice_id"`
	Title   *string  `json:"title"`
	Issue   *int     `json:"issue"`
	Path    string   `json:"path"`
	Effects string   `json:"effects"` // declared, none, missing or problems
	Notes   []string `json:"notes"`
}

// NotApplied is a slice whose effects were not applied because its section has problems.
type NotApplied struct {
	SliceID  string    `json:"slice_id"`
	Problems []Problem `json:"problems"`
}

// EpicView is one epic's whole view.
type EpicView struct {
	EpicID           *string      `json:"epic_id"`
	Title            *string      `json:"title"`
	Issue            *int         `json:"issue"`
	Slices           []SliceView  `json:"slices"`
	InForce          []RuleEntry  `json:"in_force"`
	NotYetReconciled []RuleEntry  `json:"not_yet_reconciled"`
	NoLongerInForce  []GoneEntry  `json:"no_longer_in_force"`
	NotApplied       []NotApplied `json:"not_applied"`
	Conflicts        []string     `json:"conflicts"`
}

// SupersededRef is a rule's supersession as the rules list gives it.
type SupersededRef struct {
	Effect  string  `json:"effect"`
	By      *string `json:"by"`
	SliceID string  `json:"slice_id"`
}

// Rule is one shipped rule, as `current --json` lists it in "rules" and slice.ReadShipped reads it.
type Rule struct {
	Rule         string          `json:"rule"`
	SliceID      string          `json:"slice_id"`
	ID           string          `json:"id"`
	Kind         string          `json:"kind"`
	EpicID       *string         `json:"epic_id"`
	InForce      bool            `json:"in_force"`
	Reconciled   bool            `json:"reconciled"`
	SupersededBy []SupersededRef `json:"superseded_by"`
}

// View is every epic's rules in force and every shipped rule.
type View struct {
	Epics     []EpicView `json:"epics"`
	Rules     []Rule     `json:"rules"`
	Conflicts []string   `json:"conflicts"`
	Notes     []string   `json:"notes"`
}

type record struct {
	rule, sliceID, id, kind, text string
	epicID                        *string
	confirmed                     []Confirmed
	takes                         []Place
	superseded                    []Superseded
	named                         bool
}

type sliceState struct {
	view    SliceView
	epicID  *string
	title   *string
	issue   *int
	own     []string
	parsed  slice.Effects
	effects string
	probs   []Problem
}

func ptr[T any](v T) *T { return &v }

func sortRules(keys []string, records map[string]*record) []string {
	out := slices.Clone(keys)
	kindIndex := func(k string) int {
		if i := slices.Index(kinds, k); i >= 0 {
			return i
		}
		return len(kinds)
	}
	slices.SortFunc(out, func(a, b string) int {
		ra, rb := records[a], records[b]
		if x, y := specs.Number(ra.sliceID), specs.Number(rb.sliceID); x != y {
			return x - y
		}
		if c := strings.Compare(ra.sliceID, rb.sliceID); c != 0 {
			return c
		}
		if x, y := kindIndex(ra.kind), kindIndex(rb.kind); x != y {
			return x - y
		}
		if x, y := specs.Number(ra.id), specs.Number(rb.id); x != y {
			return x - y
		}
		return strings.Compare(ra.id, rb.id)
	})
	return out
}

// Compile is pure over the specs given: every epic's rules in force, and every shipped rule. Epics are in EPIC ID order
// with "No epic" last.
func Compile(found map[string]Spec) View {
	ids := make([]string, 0, len(found))
	for id := range found {
		ids = append(ids, id)
	}
	order := Order(ids)
	states := map[string]*sliceState{}
	records := map[string]*record{}
	for _, id := range order {
		spec := found[id]
		path := spec.Path
		if path == "" {
			path = id + ".md"
		}
		title, ruleList, scenarios, notes := specRules(path, spec.Text)
		st := &sliceState{epicID: spec.EpicID, title: spec.EpicTitle, issue: spec.EpicIssue, parsed: slice.ParseEffects(spec.Text)}
		st.view = SliceView{SliceID: id, Issue: spec.Issue, Path: spec.Path, Notes: append([]string{}, notes...)}
		if title != "" {
			st.view.Title = ptr(Clean(title, 200))
		}
		for _, r := range ruleList {
			st.own = append(st.own, r.id)
			key := id + "/" + r.id
			if _, dup := records[key]; dup {
				continue
			}
			records[key] = &record{rule: key, sliceID: id, id: r.id, kind: r.kind, text: Clean(r.text, textLimit), epicID: spec.EpicID}
		}
		st.own = append(st.own, scenarios...)
		states[id] = st
	}
	known := make([]slice.ShippedRule, 0, len(records))
	for key := range records {
		known = append(known, slice.ShippedRule{Rule: key})
	}
	slices.SortFunc(known, func(a, b slice.ShippedRule) int { return strings.Compare(a.Rule, b.Rule) })
	for _, id := range order {
		st := states[id]
		var problems []Problem
		for _, p := range st.parsed.Problems {
			problems = append(problems, Problem{p.Line, p.Code, p.Message})
		}
		for _, p := range slice.CheckEffects(st.parsed, known, id, st.own, nil) {
			problems = append(problems, Problem{p.Line, p.Code, p.Message})
		}
		slices.SortStableFunc(problems, func(a, b Problem) int {
			if a.Line != b.Line {
				return a.Line - b.Line
			}
			return strings.Compare(a.Code, b.Code)
		})
		for i := range problems {
			problems[i].Message = Clean(problems[i].Message, textLimit)
		}
		st.probs = problems
		switch {
		case len(problems) > 0:
			st.effects = "problems"
		case !st.parsed.Present:
			st.effects = "missing"
		case st.parsed.None:
			st.effects = "none"
		default:
			st.effects = "declared"
		}
		st.view.Effects = st.effects
	}

	type conflict struct {
		text  string
		epics []string
	}
	var conflicts []conflict
	epicKey := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	for _, id := range order {
		st := states[id]
		if st.effects != "declared" {
			continue
		}
		for _, row := range st.parsed.Rows {
			target, ok := records[row.ShippedRule]
			if !ok {
				continue
			}
			var note *string
			if n := Clean(row.Note, noteLimit); n != "" {
				note = &n
			}
			if len(target.superseded) > 0 {
				earlierSet := map[string]bool{}
				sliceSet := map[string]bool{id: true}
				epicSet := map[string]bool{epicKey(target.epicID): true, epicKey(st.epicID): true}
				for _, e := range target.superseded {
					earlierSet[e.SliceID], sliceSet[e.SliceID], epicSet[epicKey(e.EpicID)] = true, true, true
				}
				earlier := Order(keys(earlierSet))
				conflicts = append(conflicts, conflict{
					text:  fmt.Sprintf("%s says %s is %s, but %s already replaced or retired it.", id, target.rule, row.Effect, strings.Join(earlier, ", ")),
					epics: sortedKeys(epicSet)})
				if row.Effect == "kept" {
					continue
				}
			}
			target.named = true
			inSlice := ""
			if row.InSlice != nil {
				inSlice = *row.InSlice
			}
			switch row.Effect {
			case "kept":
				target.confirmed = append(target.confirmed, Confirmed{SliceID: id, Scenario: inSlice, Note: note})
			case "retired":
				target.superseded = append(target.superseded, Superseded{Effect: "retired", SliceID: id, EpicID: st.epicID, Note: note})
			default:
				replacement, ok := records[id+"/"+inSlice]
				if !ok {
					continue
				}
				target.superseded = append(target.superseded, Superseded{Effect: row.Effect, By: ptr(replacement.rule), SliceID: id, EpicID: st.epicID, Note: note})
				replacement.takes = append(replacement.takes, Place{Effect: row.Effect, Rule: target.rule, EpicID: target.epicID, Note: note})
			}
		}
	}

	inForce := func(key string) bool { return len(records[key].superseded) == 0 }
	nowOf := func(key string) []string {
		var found []string
		seen := map[string]bool{key: true}
		var queue []string
		for _, e := range records[key].superseded {
			if e.By != nil {
				queue = append(queue, *e.By)
			}
		}
		for len(queue) > 0 {
			step := queue[0]
			queue = queue[1:]
			if seen[step] {
				continue
			}
			seen[step] = true
			if inForce(step) {
				found = append(found, step)
			} else {
				for _, e := range records[step].superseded {
					if e.By != nil {
						queue = append(queue, *e.By)
					}
				}
			}
		}
		return sortRules(found, records)
	}
	lineage := func(key string) []string {
		found := []string{}
		seen := map[string]bool{key: true}
		var queue []string
		for _, p := range records[key].takes {
			queue = append(queue, p.Rule)
		}
		for len(queue) > 0 {
			step := queue[0]
			queue = queue[1:]
			if seen[step] {
				continue
			}
			seen[step] = true
			found = append(found, step)
			for _, p := range records[step].takes {
				queue = append(queue, p.Rule)
			}
		}
		return found
	}
	entry := func(key string) RuleEntry {
		r := records[key]
		e := RuleEntry{Rule: r.rule, SliceID: r.sliceID, ID: r.id, Kind: r.kind, Text: r.text, EpicID: r.epicID,
			ConfirmedBy: nonNil(r.confirmed), TakesThePlaceOf: nonNil(r.takes), Lineage: []string{}}
		if older := lineage(key); len(older) > len(r.takes) {
			e.Lineage = older
		}
		return e
	}
	gone := func(key string) GoneEntry {
		r := records[key]
		g := GoneEntry{Rule: r.rule, SliceID: r.sliceID, ID: r.id, Kind: r.kind, Text: r.text, EpicID: r.epicID, SupersededBy: nonNil(r.superseded), Now: []NowRule{}}
		for _, rule := range nowOf(key) {
			g.Now = append(g.Now, NowRule{Rule: rule, SliceID: records[rule].sliceID, EpicID: records[rule].epicID, Text: records[rule].text})
		}
		return g
	}

	groups := map[string][]string{}
	hasNone := false
	for _, id := range order {
		k := epicKey(states[id].epicID)
		if k == "" {
			hasNone = true
		}
		groups[k] = append(groups[k], id)
	}
	var epicKeys []string
	for k := range groups {
		if k != "" {
			epicKeys = append(epicKeys, k)
		}
	}
	epicKeys = Order(epicKeys)
	if hasNone {
		epicKeys = append(epicKeys, "")
	}
	allKeys := make([]string, 0, len(records))
	for k := range records {
		allKeys = append(allKeys, k)
	}
	view := View{Epics: []EpicView{}, Rules: []Rule{}, Conflicts: []string{}, Notes: []string{}}
	for _, k := range epicKeys {
		members := groups[k]
		ev := EpicView{Slices: []SliceView{}, InForce: []RuleEntry{}, NotYetReconciled: []RuleEntry{}, NoLongerInForce: []GoneEntry{},
			NotApplied: []NotApplied{}, Conflicts: []string{}}
		if k != "" {
			ev.EpicID = ptr(k)
		}
		var latest string
		for _, sid := range members {
			if states[sid].title != nil && *states[sid].title != "" {
				latest = sid
			}
		}
		switch {
		case latest != "":
			ev.Title = ptr(Clean(*states[latest].title, 200))
		case k == "":
			ev.Title = ptr(NoEpic)
		}
		for i := len(members) - 1; i >= 0; i-- {
			if states[members[i]].issue != nil {
				ev.Issue = states[members[i]].issue
				break
			}
		}
		memberSet := map[string]bool{}
		for _, sid := range members {
			memberSet[sid] = true
			v := states[sid].view
			v.Notes = nonNil(v.Notes)
			ev.Slices = append(ev.Slices, v)
		}
		var mine []string
		for _, key := range allKeys {
			if memberSet[records[key].sliceID] {
				mine = append(mine, key)
			}
		}
		mine = sortRules(mine, records)
		unreconciled := map[string]bool{}
		for _, key := range mine {
			if inForce(key) && states[records[key].sliceID].effects == "missing" && !records[key].named {
				unreconciled[key] = true
			}
		}
		for _, key := range mine {
			switch {
			case inForce(key) && unreconciled[key]:
				ev.NotYetReconciled = append(ev.NotYetReconciled, entry(key))
			case inForce(key):
				ev.InForce = append(ev.InForce, entry(key))
			default:
				ev.NoLongerInForce = append(ev.NoLongerInForce, gone(key))
			}
		}
		for _, sid := range members {
			if states[sid].effects == "problems" {
				ev.NotApplied = append(ev.NotApplied, NotApplied{SliceID: sid, Problems: states[sid].probs})
			}
		}
		for _, c := range conflicts {
			if slices.Contains(c.epics, k) {
				ev.Conflicts = append(ev.Conflicts, c.text)
			}
		}
		view.Epics = append(view.Epics, ev)
	}
	for _, key := range sortRules(allKeys, records) {
		r := records[key]
		row := Rule{Rule: key, SliceID: r.sliceID, ID: r.id, Kind: r.kind, EpicID: r.epicID, InForce: inForce(key),
			Reconciled: !(states[r.sliceID].effects == "missing" && !r.named), SupersededBy: []SupersededRef{}}
		for _, e := range r.superseded {
			row.SupersededBy = append(row.SupersededBy, SupersededRef{Effect: e.Effect, By: e.By, SliceID: e.SliceID})
		}
		view.Rules = append(view.Rules, row)
	}
	for _, c := range conflicts {
		view.Conflicts = append(view.Conflicts, c.text)
	}
	return view
}

func nonNil[T any](l []T) []T {
	if l == nil {
		return []T{}
	}
	return l
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func sortedKeys(m map[string]bool) []string { out := keys(m); slices.Sort(out); return out }

// Summary is one epic's line in the index.
type Summary struct {
	EpicID           *string `json:"epic_id"`
	Title            *string `json:"title"`
	Issue            *int    `json:"issue"`
	Slices           int     `json:"slices"`
	InForce          int     `json:"in_force"`
	NotYetReconciled int     `json:"not_yet_reconciled"`
	NoLongerInForce  int     `json:"no_longer_in_force"`
	NotApplied       int     `json:"not_applied"`
	Conflicts        int     `json:"conflicts"`
}

func summaryOf(e EpicView) Summary {
	return Summary{EpicID: e.EpicID, Title: e.Title, Issue: e.Issue, Slices: len(e.Slices), InForce: len(e.InForce),
		NotYetReconciled: len(e.NotYetReconciled), NoLongerInForce: len(e.NoLongerInForce), NotApplied: len(e.NotApplied), Conflicts: len(e.Conflicts)}
}

// Matches reports whether an epic is the one a person named: an EPIC-ID, an epic issue number, or "No epic".
func Matches(e EpicView, wanted string) bool {
	given := strings.TrimLeft(strings.TrimSpace(wanted), "#")
	if strings.EqualFold(given, "NO-EPIC") || strings.EqualFold(given, NoEpic) {
		return e.EpicID == nil
	}
	if epicIDRE.MatchString(strings.ToUpper(given)) {
		return e.EpicID != nil && *e.EpicID == strings.ToUpper(given)
	}
	if digitsRE.MatchString(given) {
		n, _ := strconv.Atoi(given)
		return e.Issue != nil && *e.Issue == n
	}
	return false
}

// Report is the `current` command's whole answer for one commit.
type Report struct {
	Schema              string   `json:"schema"`
	SchemaVersion       int      `json:"schema_version"`
	Commit              string   `json:"commit"`
	Branch              *string  `json:"branch"`
	OnIntegrationBranch bool     `json:"on_integration_branch"`
	Authority           string   `json:"authority"`
	Order               string   `json:"order"`
	Slices              int      `json:"slices"`
	Selection           string   `json:"selection"` // epic, all or index
	Epics               any      `json:"epics"`     // []EpicView, or []Summary for the index
	Rules               []Rule   `json:"rules"`
	Notes               []string `json:"notes"`

	full []EpicView
}

// Words is the report as plain text.
func (r *Report) Words() string { return Human(r) }

// Options is what the report selects.
type Options struct {
	Branch   string // "" when unknown
	Epic     string // one epic's full view
	All      bool   // every epic's full view
	OnBranch bool
}

// BuildReport is the command's whole answer for one commit. With an epic, that epic's full view; with All, every
// epic's; otherwise one summary per epic. Rules is always every shipped rule.
func BuildReport(ctx context.Context, project, commit string, o Options) *Report {
	found, notes := ReadSpecs(ctx, project, commit)
	view := Compile(found)
	selected := view.Epics
	if o.Epic != "" {
		var only []EpicView
		for _, e := range selected {
			if Matches(e, o.Epic) {
				only = append(only, e)
			}
		}
		selected = nonNil(only)
		if len(only) == 0 {
			notes = append(notes, fmt.Sprintf("No shipped slice spec at this commit names the epic '%s'.", Clean(o.Epic, 40)))
		}
	}
	r := &Report{Schema: Schema, SchemaVersion: SchemaVersion, Commit: commit, OnIntegrationBranch: o.OnBranch, Authority: Authority,
		Order: "slice ID order decides which shipped slice is later", Slices: len(found), Rules: view.Rules, full: selected}
	if o.Branch != "" {
		r.Branch = &o.Branch
	}
	switch {
	case o.Epic != "":
		r.Selection, r.Epics = "epic", selected
	case o.All:
		r.Selection, r.Epics = "all", selected
	default:
		r.Selection = "index"
		sums := []Summary{}
		for _, e := range selected {
			sums = append(sums, summaryOf(e))
		}
		r.Epics = sums
	}
	r.Notes = append(notes, view.Notes...)
	if !o.OnBranch {
		where := ""
		if o.Branch != "" {
			where = " '" + o.Branch + "'"
		}
		r.Notes = append(r.Notes, "This commit is not on the integration branch"+where+"; the view describes it as asked.")
	}
	if len(found) == 0 {
		r.Notes = append(r.Notes, "There are no slice specs under "+specs.SpecsDir+" at this commit.")
	}
	return r
}

// FullEpics is the selected epics' full views, whatever the selection.
func (r *Report) FullEpics() []EpicView { return r.full }

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func epicName(id, title *string, issue *int) string {
	if id == nil {
		return NoEpic
	}
	name := *id
	if title != nil && *title != "" {
		name += " " + *title
	}
	if issue != nil {
		name += fmt.Sprintf(" (issue #%d)", *issue)
	}
	return name
}

func where(epicID, home *string) string {
	if deref(epicID) == deref(home) && (epicID == nil) == (home == nil) {
		return ""
	}
	if epicID == nil {
		return " (" + NoEpic + ")"
	}
	return " (" + *epicID + ")"
}

func ruleLines(item RuleEntry, home *string) []string {
	lines := []string{fmt.Sprintf("- %s [%s] \"%s\"", item.Rule, item.Kind, item.Text)}
	for _, p := range item.TakesThePlaceOf {
		verb := "replaces"
		if p.Effect == "changed" {
			verb = "changes"
		}
		lines = append(lines, fmt.Sprintf("    %s %s%s", verb, p.Rule, where(p.EpicID, home)))
	}
	if len(item.Lineage) > 0 {
		lines = append(lines, "    earlier forms: "+strings.Join(item.Lineage, ", "))
	}
	for _, c := range item.ConfirmedBy {
		lines = append(lines, fmt.Sprintf("    confirmed by %s %s", c.SliceID, c.Scenario))
	}
	return lines
}

func goneLine(item GoneEntry, home *string) string {
	var parts []string
	for _, by := range item.SupersededBy {
		if by.Effect == "retired" {
			part := "retired by " + by.SliceID + where(by.EpicID, home)
			if by.Note != nil {
				part += fmt.Sprintf(": \"%s\"", *by.Note)
			}
			parts = append(parts, part)
		} else {
			parts = append(parts, fmt.Sprintf("%s by %s%s", by.Effect, deref(by.By), where(by.EpicID, home)))
		}
	}
	line := fmt.Sprintf("- %s [%s]: %s", item.Rule, item.Kind, strings.Join(parts, "; "))
	var later []string
	for _, n := range item.Now {
		direct := false
		for _, by := range item.SupersededBy {
			if by.By != nil && *by.By == n.Rule {
				direct = true
			}
		}
		if !direct {
			later = append(later, n.Rule)
		}
	}
	if len(later) > 0 {
		line += "; in force now: " + strings.Join(later, ", ")
	}
	return line
}

// EpicText is one epic's full view as plain lines.
func EpicText(e EpicView) []string {
	home := e.EpicID
	var ids []string
	for _, s := range e.Slices {
		ids = append(ids, s.SliceID)
	}
	lines := []string{fmt.Sprintf("%s: %d slice(s): %s", epicName(e.EpicID, e.Title, e.Issue), len(e.Slices), strings.Join(ids, ", "))}
	section := func(title string, items []RuleEntry) {
		if len(items) > 0 {
			lines = append(lines, title+":")
			for _, it := range items {
				lines = append(lines, ruleLines(it, home)...)
			}
		}
	}
	section("In force", e.InForce)
	section("Not yet reconciled ("+unreconciledNote+")", e.NotYetReconciled)
	if len(e.NoLongerInForce) > 0 {
		lines = append(lines, "No longer in force:")
		for _, it := range e.NoLongerInForce {
			lines = append(lines, goneLine(it, home))
		}
	}
	if len(e.NotApplied) > 0 {
		lines = append(lines, "Effects not applied (the section has problems):")
		for _, it := range e.NotApplied {
			for _, p := range it.Problems {
				lines = append(lines, fmt.Sprintf("- %s line %d: %s", it.SliceID, p.Line, p.Message))
			}
		}
	}
	if len(e.Conflicts) > 0 {
		lines = append(lines, "Conflicts (a later slice acted on a rule already replaced or retired):")
		for _, c := range e.Conflicts {
			lines = append(lines, "- "+c)
		}
	}
	for _, s := range e.Slices {
		for _, n := range s.Notes {
			lines = append(lines, fmt.Sprintf("- %s: %s", s.SliceID, n))
		}
	}
	if len(e.InForce)+len(e.NotYetReconciled)+len(e.NoLongerInForce) == 0 {
		lines = append(lines, "No rules.")
	}
	return lines
}

// Human is the report as plain text.
func Human(r *Report) string {
	at := "commit"
	if r.Branch != nil {
		at = *r.Branch
	}
	commit := r.Commit
	if len(commit) > 12 {
		commit = commit[:12]
	}
	lines := []string{fmt.Sprintf("Current behaviour at %s %s. %s", at, commit, Authority)}
	for _, n := range r.Notes {
		lines = append(lines, "Note: "+n)
	}
	if sums, ok := r.Epics.([]Summary); ok {
		if len(sums) > 0 {
			lines = append(lines, "")
		}
		for _, s := range sums {
			counts := fmt.Sprintf("%d slice(s), %d rule(s) in force", s.Slices, s.InForce)
			if s.NotYetReconciled > 0 {
				counts += fmt.Sprintf(", %d not yet reconciled", s.NotYetReconciled)
			}
			if s.NotApplied > 0 {
				counts += fmt.Sprintf(", %d slice(s) whose effects were not applied", s.NotApplied)
			}
			if s.Conflicts > 0 {
				counts += fmt.Sprintf(", %d conflict(s)", s.Conflicts)
			}
			lines = append(lines, fmt.Sprintf("- %s: %s", epicName(s.EpicID, s.Title, s.Issue), counts))
		}
		if len(sums) > 0 {
			lines = append(lines, "One epic: --epic <EPIC-ID or issue number>. Every epic in full: --all.")
		}
	} else {
		for _, e := range r.full {
			lines = append(lines, "")
			lines = append(lines, EpicText(e)...)
		}
	}
	return strings.Join(lines, "\n")
}

var mdSpecialRE = regexp.MustCompile("([\\\\`*_\\[\\]|#~])")

// md is spec text made inert for GitHub: cleaned, redacted and bounded, with no mention or reference that notifies or
// links, and no Markdown or HTML it could start.
func md(text string, limit int) string {
	quiet := rules.Quiet(text, limit)
	quiet = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(quiet)
	return mdSpecialRE.ReplaceAllString(strings.Join(strings.Fields(quiet), " "), `\$1`)
}

// EpicMarkdown is one epic's full view as Markdown of at most limit characters, carrying the commit it describes. When it
// does not fit, whole lines are dropped from the end and a note says it was cut and how to see all of it.
func EpicMarkdown(e EpicView, commit string, limit int) string {
	home := e.EpicID
	if len(commit) > 40 {
		commit = commit[:40]
	}
	head := []string{"### How " + md(epicName(e.EpicID, e.Title, e.Issue), 300) + " works today", "",
		"Compiled from the shipped slice specs at commit `" + commit + "`. The specs are the authority; each line names the slice it came from.", ""}
	var body []string
	section := func(title string, items []string) {
		if len(items) > 0 {
			body = append(body, "**"+title+"**", "")
			body = append(body, items...)
			body = append(body, "")
		}
	}
	ruleMD := func(it RuleEntry) string {
		line := fmt.Sprintf("- `%s` (%s): %s", it.Rule, it.Kind, md(it.Text, textLimit))
		for _, p := range it.TakesThePlaceOf {
			verb := "replaces"
			if p.Effect == "changed" {
				verb = "changes"
			}
			line += fmt.Sprintf(" (%s `%s`%s)", verb, p.Rule, where(p.EpicID, home))
		}
		for _, c := range it.ConfirmedBy {
			line += fmt.Sprintf(" (confirmed by %s %s)", c.SliceID, c.Scenario)
		}
		return line
	}
	var inForce, unreconciled, gone, notApplied, conflicts []string
	for _, it := range e.InForce {
		inForce = append(inForce, ruleMD(it))
	}
	for _, it := range e.NotYetReconciled {
		unreconciled = append(unreconciled, ruleMD(it))
	}
	for _, it := range e.NoLongerInForce {
		var parts []string
		for _, by := range it.SupersededBy {
			if by.Effect == "retired" {
				parts = append(parts, "retired by "+by.SliceID+where(by.EpicID, home))
			} else {
				parts = append(parts, fmt.Sprintf("%s by `%s`%s", by.Effect, deref(by.By), where(by.EpicID, home)))
			}
		}
		gone = append(gone, fmt.Sprintf("- `%s` (%s): %s", it.Rule, it.Kind, strings.Join(parts, "; ")))
	}
	for _, it := range e.NotApplied {
		for _, p := range it.Problems {
			notApplied = append(notApplied, fmt.Sprintf("- %s line %d: %s", it.SliceID, p.Line, md(p.Message, 300)))
		}
	}
	for _, c := range e.Conflicts {
		conflicts = append(conflicts, "- "+md(c, 300))
	}
	section("In force", inForce)
	section("Not yet reconciled ("+unreconciledNote+")", unreconciled)
	section("No longer in force", gone)
	section("Effects not applied (the section has problems)", notApplied)
	section("Conflicts", conflicts)
	if len(body) == 0 {
		body = []string{"No rules.", ""}
	}
	whole := strings.TrimRight(strings.Join(append(append([]string{}, head...), body...), "\n"), " \n\t") + "\n"
	if len([]rune(whole)) <= limit {
		return whole
	}
	target := NoEpic
	if e.EpicID != nil {
		target = *e.EpicID
	}
	note := "\n_This view was cut to fit. Run `/mach current " + target + "` for all of it._\n"
	kept := append([]string{}, head...)
	for _, line := range body {
		if len([]rune(strings.TrimRight(strings.Join(append(append([]string{}, kept...), line), "\n"), " \n\t")))+1+len([]rune(note)) > limit {
			break
		}
		kept = append(kept, line)
	}
	text := strings.TrimRight(strings.Join(kept, "\n"), " \n\t") + "\n" + note
	if r := []rune(text); len(r) > limit {
		return string(r[:limit])
	}
	return text
}
