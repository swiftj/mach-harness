package shape

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"mach/internal/work"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"mach/internal/cli"
	"mach/internal/gitx"
	"mach/internal/refusal"
	"mach/internal/slice"
	"mach/internal/store"
)

// A change to what has shipped (M16 part B): a new idea that starts from one shipped rule, its lookups holding that
// rule, the rules of the slices that declared an effect on it and the rules it took the place of, with a starter brief
// in the brief's grammar for the product manager to fill in. It then goes through the same check, verdict and sizing
// as any idea. 0.38.1: shape_route.py cmd_idea_change.

const starterBrief = `# Brief: %[1]s

## Problem

<why %[2]s should change, in the product manager's words>

## Who has it

<who runs into the rule as it is today>

## Outcomes

- **O-1:** <what will be true once it changes>
  - How we would know: <a measure or an observable change>

## Not doing

<what stays as it is>

## Assumptions

None.

## Open questions

None.

## Risks

None.

## What it touches

- Capabilities: %[3]s
- Shipped rules: %[2]s
`

var (
	specHeaderRE = regexp.MustCompile(`^> Epic: (.{1,200}) \((EPIC-[0-9]{3,})(?:, issue #[0-9]{1,9})?\)\. Slice issue: (?:#[0-9]{1,9}|none)\.`)
	notPlainRE   = regexp.MustCompile(`[^A-Za-z0-9 .'&/-]`)
)

// shippedRule is one rule of a shipped spec, with what other shipped slices declared about it.
type shippedRule struct {
	key, sliceID, text, epicID, epicTitle string
	inForce                               bool
	confirmedBy                           [][2]string // slice, scenario: slices that declared it kept
	takesPlaceOf                          []string    // the rules this one replaced or changed
	supersededBy                          []string    // the rules that took its place
}

// shippedView is the shipped rules with the effects their slices declared, read from the specs at the integration
// branch's local head. 0.38.1 compiled it with current.py compile_view; this reads the same effect rows through the
// validator's own reading of a spec, in slice order, and takes the rules and whether each is in force from
// shipped.read. A rule's epic title is the one the latest spec of its epic names in its header line, as compile_view
// titled an epic.
func (s *Studio) shippedView(ctx context.Context) (string, map[string]*shippedRule, []string) {
	commit, shipped := s.shipped(ctx)
	records := map[string]*shippedRule{}
	var order []string
	paths := map[string]string{}
	for _, r := range shipped {
		sliceID := strings.SplitN(r.Rule, "/", 2)[0]
		records[r.Rule] = &shippedRule{key: r.Rule, sliceID: sliceID, epicID: deref(r.EpicID), inForce: r.InForce}
		order = append(order, r.Rule)
		if r.Path != "" {
			paths[sliceID] = r.Path
		}
	}
	if commit == "" {
		return commit, records, order
	}
	known := make([]slice.ShippedRule, 0, len(order))
	for _, key := range order {
		known = append(known, slice.ShippedRule{Rule: key})
	}
	repo := gitx.At(s.Project)
	epicTitles := map[string]string{} // an epic -> the title the latest spec of it names
	sliceIDs := sortedKeys(paths)
	slices.SortStableFunc(sliceIDs, func(a, b string) int { return idNumber(a) - idNumber(b) }) // current.py order
	for _, sliceID := range sliceIDs {
		text, err := repo.Raw(ctx, "show", commit+":"+paths[sliceID])
		if err != nil {
			continue
		}
		lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
		for i, line := range lines {
			if strings.HasPrefix(line, "# ") {
				if i+2 < len(lines) && lines[i+1] == "" {
					if m := specHeaderRE.FindStringSubmatch(lines[i+2]); m != nil {
						epicTitles[m[2]] = m[1]
						lines = append(lines[:i+1], lines[i+3:]...)
					}
				}
				break
			}
		}
		_, model := slice.Analyze(strings.Join(lines, "\n"), path.Base(paths[sliceID]), slice.Options{})
		if model == nil {
			continue
		}
		texts := map[string]string{}
		for _, inv := range model.Invariants {
			texts[inv.ID] = inv.Text
		}
		for _, fr := range model.FunctionalRequirement {
			texts[fr.ID] = fr.Text
		}
		if model.DecisionMatrix != nil {
			for _, rule := range model.DecisionMatrix.Rules {
				texts[rule.ID] = matrixText(rule, model.DecisionMatrix.Conditions)
			}
		}
		for id, t := range texts {
			if r := records[sliceID+"/"+id]; r != nil {
				r.text = shownText(t)
			}
		}
		// The effect rows count only when the section is declared and every row checks out against the shipped rules,
		// as current.py applied them.
		parsed := slice.ParseEffects(strings.Join(lines, "\n"))
		own := sortedKeys(texts)
		for _, sc := range model.Scenarios {
			if sc.ID != nil {
				own = append(own, *sc.ID)
			}
		}
		problems := append(parsed.Problems, slice.CheckEffects(parsed, known, sliceID, own, nil)...)
		if !parsed.Present || parsed.None || len(problems) > 0 {
			continue
		}
		for _, row := range parsed.Rows {
			target := records[row.ShippedRule]
			if target == nil {
				continue
			}
			// A rule an earlier slice already replaced or retired is a conflict for a person to read; a later slice
			// saying it is kept confirms nothing (current.py compile_view).
			if row.Effect == "kept" && len(target.supersededBy) > 0 {
				continue
			}
			switch row.Effect {
			case "kept":
				target.confirmedBy = append(target.confirmedBy, [2]string{sliceID, deref(row.InSlice)})
			case "retired":
				target.supersededBy = append(target.supersededBy, "")
			default:
				if row.InSlice == nil {
					continue
				}
				replacement := records[sliceID+"/"+*row.InSlice]
				if replacement == nil {
					continue
				}
				target.supersededBy = append(target.supersededBy, replacement.key)
				replacement.takesPlaceOf = append(replacement.takesPlaceOf, target.key)
			}
		}
	}
	for _, r := range records {
		r.epicTitle = epicTitles[r.epicID]
	}
	return commit, records, order
}

// shownText is a rule's text as the current view shows it: control and format characters taken out, whitespace
// folded, at most 400 characters. 0.38.1: explain.py clean.
func shownText(text string) string {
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
	folded := strings.Join(strings.Fields(b.String()), " ")
	if runes := []rune(folded); len(runes) > 400 {
		return string(runes[:399]) + "…"
	}
	return folded
}

// matrixText is a decision rule in words: the conditions it narrows, and what happens. 0.38.1: current.py _matrix_text.
func matrixText(rule slice.Rule, conditions []slice.Condition) string {
	every := map[string][]string{}
	for _, c := range conditions {
		every[c.Name] = c.Values
	}
	var parts []string
	for _, c := range conditions { // the matrix's own column order
		if values, ok := rule.Conditions[c.Name]; ok && !slices.Equal(values, every[c.Name]) {
			parts = append(parts, c.Name+" "+strings.Join(values, " or "))
		}
	}
	text := strings.Join(parts, ", ")
	if text == "" {
		text = "In every case"
	}
	text += ": " + rule.ExpectedOutcome
	if side := strings.TrimSpace(rule.SideEffects); side != "" && strings.TrimRight(strings.ToLower(side), ".") != "none" {
		text += " (side effects: " + side + ")"
	}
	return text
}

// lineage is every older rule a rule's place came down from, nearest first.
func lineage(records map[string]*shippedRule, key string) []string {
	var found []string
	seen := map[string]bool{key: true}
	queue := append([]string{}, records[key].takesPlaceOf...)
	for len(queue) > 0 {
		step := queue[0]
		queue = queue[1:]
		if seen[step] || records[step] == nil {
			continue
		}
		seen[step] = true
		found = append(found, step)
		queue = append(queue, records[step].takesPlaceOf...)
	}
	return found
}

func plainWords(text string, limit int) string {
	return work.Cut(strings.TrimSpace(notPlainRE.ReplaceAllString(strings.Join(strings.Fields(text), " "), "")), limit)
}

// IdeaChange starts a new idea from one shipped rule.
func (s *Studio) IdeaChange(c *cli.Call, rule, title string) (Answer, error) {
	rule = strings.TrimSpace(rule)
	if !shippedRuleRE.MatchString(rule) {
		return nil, refusal.Newf("not-a-rule", "'%s' is not a shipped rule's ID, such as SLICE-007/INV-01.", work.Cut(rule, 40)).Then("Name the rule as SLICE-NNN/INV-NN, FR-NN or RN.")
	}
	ideas, err := s.Ideas()
	if err != nil {
		return nil, err
	}
	commit, records, order := s.shippedView(c)
	entry := records[rule]
	if entry == nil {
		return nil, refusal.New("not-shipped", s.say(rule+" is not in any shipped spec on this computer's copy of the integration branch.",
			rule+" is not among the rules that have shipped, as this computer has them.")).Then("Name a rule that has shipped.")
	}
	if !entry.inForce {
		var now []string
		for _, by := range entry.supersededBy {
			if by != "" && !slices.Contains(now, by) {
				now = append(now, by)
			}
		}
		slices.Sort(now)
		if len(now) > 0 {
			return nil, refusal.Newf("not-in-force", "%s is no longer in force: %s took its place. Change that rule instead.", rule, strings.Join(now, ", ")).
				Then("Change " + now[0] + ".")
		}
		return nil, refusal.Newf("not-in-force", "%s is no longer in force: it was retired.", rule).Then("Name a rule in force.")
	}
	declared := map[string][]string{} // a slice that declared the rule kept -> its scenarios
	var declaredOrder []string
	for _, conf := range entry.confirmedBy {
		if _, ok := declared[conf[0]]; !ok {
			declaredOrder = append(declaredOrder, conf[0])
		}
		declared[conf[0]] = append(declared[conf[0]], conf[1])
	}
	type row struct {
		Rule string `json:"rule"`
		Note string `json:"note"`
	}
	rows := []row{{rule, strings.TrimSpace("The rule to change: " + entry.text)}}
	for _, key := range order {
		item := records[key]
		if scenarios, ok := declared[item.sliceID]; ok && item.inForce && key != rule {
			var named []string
			for _, sc := range scenarios {
				if sc != "" {
					named = append(named, sc)
				}
			}
			note := fmt.Sprintf("Its slice %s declared %s kept.", item.sliceID, rule)
			if len(named) > 0 {
				note = fmt.Sprintf("Its slice %s declared %s kept (%s).", item.sliceID, rule, strings.Join(named, ", "))
			}
			rows = append(rows, row{key, note})
		}
	}
	older := append([]string{}, entry.takesPlaceOf...)
	if more := lineage(records, rule); len(more) > len(entry.takesPlaceOf) {
		older = append(older, more...)
	}
	seen := map[string]bool{}
	for _, o := range older {
		if !seen[o] {
			seen[o] = true
			rows = append(rows, row{o, rule + " took its place."})
		}
	}
	if limit := LookupLimits["shipped_rules"]; len(rows) > limit {
		rows = rows[:limit]
	}
	raw, err := json.Marshal(map[string]any{"shipped_rules": rows})
	if err != nil {
		return nil, err
	}
	checked, problems := s.CheckLookups(c, ideas, raw)
	if len(problems) > 0 {
		return nil, refusal.New("lookups-not-recorded", "The lookups for the change could not be recorded:\n  "+strings.Join(first(problems, 10), "\n  ")).
			Then("Name another rule.")
	}
	if title == "" {
		title = "Change " + rule
	}
	if title, err = OneLineTitle(title); err != nil {
		return nil, err
	}
	name := plainWords(entry.epicTitle, 60)
	if name == "" {
		if m, err := s.memory(); err == nil && entry.epicID != "" {
			if e, err := m.ReadEpic(entry.epicID); err == nil {
				name = plainWords(e.Title, 60)
			}
		}
	}
	capability := "<the capability the rule belongs to>"
	switch {
	case name != "" && entry.epicID != "":
		capability = fmt.Sprintf("%s (%s)", name, entry.epicID)
	case name != "":
		capability = name
	}
	record, err := ideas.NewRecord(title, Source{Kind: "change", Rule: rule}, "")
	if err != nil {
		return nil, err
	}
	id := record.IdeaID
	err = ideas.Held(id, func() error {
		r, err := ideas.Load(id)
		if err != nil {
			return err
		}
		checked.SchemaVersion, checked.IdeaID, checked.RecordedAt, checked.ShippedCommit = 1, id, s.utcNow(), nilIfEmpty(commit)
		if err := store.Write(ideas.lookupsPath(id), checked); err != nil {
			return err
		}
		if text, _ := ideas.BriefText(id); text == nil {
			if err := os.WriteFile(ideas.BriefPath(id), []byte(fmt.Sprintf(starterBrief, title, rule, capability)), 0o644); err != nil {
				return err
			}
		}
		r.Stage = "exploring"
		return ideas.Save(r)
	})
	if err != nil {
		return nil, err
	}
	return Answer{"idea_id": id, "rule": rule, "stage": "exploring", "lookups": s.lookupsView(ideas, id),
		"brief": s.say(ideas.BriefPath(id), "the starter brief"), "note": DataNote,
		"next": s.say(fmt.Sprintf("Fill in the starter brief with the product manager, one open question at a time: why the rule should change and what "+
			"changes. Check it (brief check %s), then the case and their verdict, then size it (idea size %s).", id, id),
			"Fill in the starter brief with the product manager: why the rule should change and what changes. Then the case, "+
				"their verdict, and sizing, as for any idea."),
		"factory_authorized": false}, nil
}
