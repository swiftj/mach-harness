package slice

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// A slice spec's `## Effects on shipped behaviour` says what the slice does to behaviour that has already shipped. Its
// grammar is fixed so the validator, the current-behaviour view and merge read the same thing; nothing else parses the
// section. It holds either the single line "None." or one table:
//
//	| Shipped rule | Effect | In this slice | Note |
//	|---|---|---|---|
//	| SLICE-003/FR-02 | kept | AC-04 | A returned item is not overdue. |
//	| SLICE-003/R3 | replaced | FR-05 | |
//	| SLICE-002/INV-01 | retired | | The product manager's reason. |
//
// ParseEffects and CheckEffects are pure: they read no file and run nothing.

// EffectsHeading is the section's heading, exactly.
const EffectsHeading = "Effects on shipped behaviour"

const noneLine = "None."

var (
	effectColumns     = []string{"Shipped rule", "Effect", "In this slice", "Note"}
	effectKinds       = []string{"kept", "changed", "replaced", "retired"}
	shippedRuleRE     = regexp.MustCompile(`^(SLICE-[0-9]{3,})/(INV-[0-9]{2,}|FR-[0-9]{2,}|R[0-9]+)$`)
	effectRuleIDRE    = regexp.MustCompile(`^(?:INV-[0-9]{2,}|FR-[0-9]{2,}|R[0-9]+)$`)
	effectScenarioRE  = regexp.MustCompile(`^AC-[0-9]{2,}$`)
	nearEffectsRE     = regexp.MustCompile(`(?i)^effects\s+on\s+shipped\s+behaviou?r\b`)
	nearNoneRE        = regexp.MustCompile(`(?i)^\**\s*none\s*\.?\s*\**$`)
	separatorCellRE   = regexp.MustCompile(`^:?-+:?$`)
	effectsTableWidth = len(effectColumns)
)

// Effects is the section as read.
type Effects struct {
	Present  bool            `json:"present"` // the spec has the section (a spec from before M13 has none)
	None     bool            `json:"none"`    // it is the single line "None."
	Line     int             `json:"line"`    // the heading's line; 0 when absent
	Rows     []EffectRow     `json:"rows"`    // only well-formed rows; a duplicate shipped rule stays listed
	Problems []EffectProblem `json:"problems"`
}

// EffectRow is one row of the table.
type EffectRow struct {
	Line        int     `json:"line"`
	ShippedRule string  `json:"shipped_rule"` // SLICE-003/FR-02
	SliceID     string  `json:"slice_id"`
	RuleID      string  `json:"rule_id"`
	Effect      string  `json:"effect"`   // kept, changed, replaced or retired
	InSlice     *string `json:"in_slice"` // null for a retired row
	Note        string  `json:"note"`
}

// EffectProblem is one thing wrong with the section: the spec line it is about (0 for the whole spec), a code a
// validator uses as its rule name, and plain words. Severity is "warning" only for effects-ships-first.
type EffectProblem struct {
	Line     int    `json:"line"`
	Code     string `json:"code"`
	Message  string `json:"message"`
	Severity string `json:"severity,omitempty"`
}

// Describe is the problem as one line of text.
func (p EffectProblem) Describe() string {
	if p.Line != 0 {
		return fmt.Sprintf("line %d: %s", p.Line, p.Message)
	}
	return p.Message
}

func (e *Effects) problem(line int, code, message string) {
	e.Problems = append(e.Problems, EffectProblem{Line: line, Code: code, Message: message})
}

type numbered struct {
	n    int
	text string
}

// ParseEffects reads the section from a spec's text. A section with any problem must not be applied.
func ParseEffects(text string) Effects {
	e := Effects{Rows: []EffectRow{}, Problems: []EffectProblem{}}
	line, body, found := effectsSection(lines(text), &e)
	if !found {
		return e
	}
	e.Present, e.Line = true, line
	body = withoutComments(body)

	var noneLines []int
	var tables [][]numbered
	previousTable, inFence := false, false
	for _, item := range body {
		stripped := strings.TrimSpace(item.text)
		if fenceRE.MatchString(item.text) {
			inFence = !inFence
			e.problem(item.n, "effects-content", "The section holds only '"+noneLine+"' or one table; a code block is not read.")
			previousTable = false
			continue
		}
		if inFence {
			continue
		}
		if stripped == "" {
			previousTable = false
			continue
		}
		if headingRE.MatchString(stripped) {
			e.problem(item.n, "effects-content", "The section holds only '"+noneLine+"' or one table, with no headings inside it.")
			previousTable = false
			continue
		}
		if strings.HasPrefix(stripped, "|") {
			if !previousTable {
				tables = append(tables, nil)
			}
			tables[len(tables)-1] = append(tables[len(tables)-1], numbered{item.n, stripped})
			previousTable = true
			continue
		}
		previousTable = false
		switch {
		case stripped == noneLine:
			noneLines = append(noneLines, item.n)
		case nearNoneRE.MatchString(stripped):
			e.problem(item.n, "effects-none", "Write exactly '"+noneLine+"' (the word None and a full stop) when the slice changes no shipped behaviour.")
		default:
			e.problem(item.n, "effects-content",
				fmt.Sprintf("The section holds only '%s' or one table; this line is neither: '%s'.", noneLine, clip(stripped, 80)))
		}
	}
	if len(noneLines) > 1 {
		e.problem(noneLines[1], "effects-none", "'"+noneLine+"' is written once.")
	}
	if len(noneLines) > 0 && len(tables) > 0 {
		e.problem(tables[0][0].n, "effects-none-and-table", fmt.Sprintf("The section has both '%s' and a table. Keep the table if the slice "+
			"affects shipped behaviour, otherwise only '%s'.", noneLine, noneLine))
	}
	if len(tables) > 1 {
		e.problem(tables[1][0].n, "effects-tables", "The section holds one table. Put every row in the first table.")
	}
	e.None = len(noneLines) > 0 && len(tables) == 0
	if len(noneLines) == 0 && len(tables) == 0 {
		onlyHeadings := true
		for _, p := range e.Problems {
			if p.Code != "effects-heading" && p.Code != "effects-duplicate" {
				onlyHeadings = false
			}
		}
		if onlyHeadings {
			e.problem(line, "effects-empty", "The section is empty. Write '"+noneLine+"' if the slice changes no shipped behaviour, otherwise the "+
				"table. Silence is never read as no effects.")
		}
		return e
	}
	if len(tables) == 0 {
		return e
	}
	rows := tables[0]
	header := splitRow(rows[0].text)
	good := len(header) == effectsTableWidth
	for i := 0; good && i < len(header); i++ {
		good = strings.EqualFold(header[i], effectColumns[i])
	}
	if !good {
		e.problem(rows[0].n, "effects-header", "The table's header row is exactly: | "+strings.Join(effectColumns, " | ")+" |")
		return e
	}
	separatorOK := len(rows) >= 2
	if separatorOK {
		cells := splitRow(rows[1].text)
		separatorOK = len(cells) == effectsTableWidth
		for _, cell := range cells {
			separatorOK = separatorOK && separatorCellRE.MatchString(cell)
		}
	}
	if !separatorOK {
		e.problem(rows[min(1, len(rows)-1)].n, "effects-separator", "The second table row is the separator: |---|---|---|---|")
		return e
	}
	if len(rows) < 3 {
		e.problem(rows[0].n, "effects-no-rows", "The table has no rows. Add one row per shipped rule this slice affects, or write '"+
			noneLine+"' instead of the table.")
		return e
	}
	seen := map[string]int{}
	for _, item := range rows[2:] {
		row, ok := e.row(item.n, splitRow(item.text))
		if !ok {
			continue
		}
		if first, dup := seen[row.ShippedRule]; dup {
			e.problem(item.n, "effects-duplicate-rule", fmt.Sprintf("%s is already named on line %d. Name each shipped rule once, with one effect.",
				row.ShippedRule, first))
		} else {
			seen[row.ShippedRule] = item.n
		}
		e.Rows = append(e.Rows, row)
	}
	return e
}

// effectsSection finds the section's heading line and its body, outside code fences, noting a misspelt or repeated
// heading.
func effectsSection(all []string, e *Effects) (line int, body []numbered, found bool) {
	open, inFence := false, false
	for i, raw := range all {
		n, text := i+1, trimRight(raw)
		if fenceRE.MatchString(text) {
			inFence = !inFence
			if open {
				body = append(body, numbered{n, text})
			}
			continue
		}
		var heading []string
		if !inFence {
			heading = headingRE.FindStringSubmatch(text)
		}
		if heading == nil {
			if open {
				body = append(body, numbered{n, text})
			}
			continue
		}
		level, title := len(heading[1]), strings.TrimSpace(heading[2])
		if open {
			if level <= 2 {
				open = false
			} else {
				body = append(body, numbered{n, text})
				continue
			}
		}
		exact := strings.EqualFold(title, EffectsHeading)
		switch {
		case exact && level == 2 && !found:
			line, found, open = n, true, true
		case exact && level == 2:
			e.problem(n, "effects-duplicate", fmt.Sprintf("'## %s' appears more than once. A spec has one such section; the one on line %d is read.",
				EffectsHeading, line))
		case exact || nearEffectsRE.MatchString(title):
			e.problem(n, "effects-heading", "Write this heading exactly as '## "+EffectsHeading+"' (a second-level heading, spelt 'behaviour'). "+
				"As written it is not read, so the slice declares no effects.")
		}
	}
	return line, body, found
}

// withoutComments takes HTML comments out of the body: template hints are the validator's to report, not part of the
// grammar.
func withoutComments(body []numbered) []numbered {
	kept := make([]numbered, 0, len(body))
	inComment := false
	for _, item := range body {
		text, out := item.text, ""
		for text != "" {
			if inComment {
				end := strings.Index(text, "-->")
				if end < 0 {
					text = ""
					break
				}
				text, inComment = text[end+3:], false
				continue
			}
			start := strings.Index(text, "<!--")
			if start < 0 {
				out += text
				break
			}
			out += text[:start]
			text, inComment = text[start+4:], true
		}
		kept = append(kept, numbered{item.n, trimRight(out)})
	}
	return kept
}

func (e *Effects) row(n int, cells []string) (EffectRow, bool) {
	if len(cells) != effectsTableWidth {
		e.problem(n, "effects-row", fmt.Sprintf("This row has %d cells. Each row has four: Shipped rule, Effect, In this slice, Note "+
			"(leave a cell empty, never out).", len(cells)))
		return EffectRow{}, false
	}
	shipped, effect, here, note := cells[0], cells[1], cells[2], cells[3]
	good := true
	match := shippedRuleRE.FindStringSubmatch(shipped)
	if match == nil {
		e.problem(n, "effects-rule", fmt.Sprintf("'%s' is not a shipped rule. Write SLICE-NNN/ followed by an INV-NN, FR-NN or RN of that "+
			"slice, such as SLICE-003/FR-02.", clip(shipped, 80)))
		good = false
	}
	switch effect {
	case "kept":
		if here == "" {
			e.problem(n, "effects-kept-scenario", "A kept row names the scenario in this slice (AC-NN) that proves the shipped rule still holds "+
				"with this slice's data.")
			good = false
		} else if !effectScenarioRE.MatchString(here) {
			e.problem(n, "effects-wrong-id", fmt.Sprintf("A kept row names a scenario (AC-NN) in 'In this slice', not '%s'.", clip(here, 40)))
			good = false
		}
	case "changed", "replaced":
		if here == "" {
			e.problem(n, "effects-replacement", fmt.Sprintf("A %s row names the invariant, requirement or decision rule in this slice "+
				"(INV-NN, FR-NN or RN) that takes the shipped rule's place.", effect))
			good = false
		} else if !effectRuleIDRE.MatchString(here) {
			e.problem(n, "effects-wrong-id", fmt.Sprintf("A %s row names an INV-NN, FR-NN or RN of this slice in 'In this slice', not '%s'.",
				effect, clip(here, 40)))
			good = false
		}
	case "retired":
		if here != "" {
			e.problem(n, "effects-wrong-id", fmt.Sprintf("A retired row leaves 'In this slice' empty (it has '%s'); nothing in this slice "+
				"takes the rule's place.", clip(here, 40)))
			good = false
		}
		if note == "" {
			e.problem(n, "effects-retired-note", "A retired row needs a Note: the product manager's reason, in their words.")
			good = false
		}
	default:
		e.problem(n, "effects-unknown-effect", fmt.Sprintf("'%s' is not an effect. Write one of: %s.", clip(effect, 40), strings.Join(effectKinds, ", ")))
		return EffectRow{}, false
	}
	if !good {
		return EffectRow{}, false
	}
	row := EffectRow{Line: n, ShippedRule: shipped, SliceID: match[1], RuleID: match[2], Effect: effect, Note: note}
	if here != "" {
		row.InSlice = &here
	}
	return row, true
}

// clip is the first n characters of s.
func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// ShippedRule is one rule that has shipped, as `mach current --json` lists it in "rules". A file of shipped rules may
// also list a rule as a plain string ("SLICE-003/FR-02"), which reads as a rule in force.
type ShippedRule struct {
	Rule         string       `json:"rule"`
	InForce      *bool        `json:"in_force,omitzero"`      // false: a later slice replaced or retired it
	SupersededBy []Supersedes `json:"superseded_by,omitzero"` // what took its place
	SliceID      string       `json:"slice_id,omitzero"`      // for a pending rule: the slice that ships it
}

// UnmarshalJSON reads a rule as an object or a plain string.
func (r *ShippedRule) UnmarshalJSON(data []byte) error {
	if jsontext.Value(data).Kind() == '"' {
		*r = ShippedRule{}
		return json.Unmarshal(data, &r.Rule)
	}
	type plain ShippedRule
	var p plain
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	if p.Rule == "" {
		return errors.New("a shipped rule has no 'rule'")
	}
	*r = ShippedRule(p)
	return nil
}

// Supersedes says what replaced or retired a shipped rule: {"effect", "by", "slice_id"}, or plain words.
type Supersedes struct {
	Effect  string `json:"effect,omitzero"`
	By      string `json:"by,omitzero"`
	SliceID string `json:"slice_id,omitzero"`
	Words   string `json:"-"` // when it was given as plain words
}

// UnmarshalJSON reads an object or plain words.
func (s *Supersedes) UnmarshalJSON(data []byte) error {
	*s = Supersedes{}
	if jsontext.Value(data).Kind() == '"' {
		return json.Unmarshal(data, &s.Words)
	}
	var raw struct {
		Effect  *string `json:"effect"`
		By      *string `json:"by"`
		SliceID *string `json:"slice_id"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	for _, f := range []struct {
		to   *string
		from *string
	}{{&s.Effect, raw.Effect}, {&s.By, raw.By}, {&s.SliceID, raw.SliceID}} {
		if f.from != nil {
			*f.to = *f.from
		}
	}
	return nil
}

func (s Supersedes) words() string {
	switch {
	case s.Words != "":
		return s.Words
	case s.Effect == "retired":
		return "retired by " + s.SliceID
	}
	effect, by := s.Effect, s.By
	if effect == "" {
		effect = "replaced"
	}
	if by == "" {
		by = s.SliceID // 0.38.1 wrote "by None" here; the slice is the better words
	}
	if by == "" {
		return effect + " by a later slice"
	}
	return effect + " by " + by
}

// ReadShipped reads the shipped rules from a file's JSON: `mach current --json`'s whole output (an object with a
// "rules" list) or the list itself.
func ReadShipped(data []byte) ([]ShippedRule, error) {
	var given struct {
		Rules *[]ShippedRule `json:"rules"`
	}
	value := jsontext.Value(data)
	var rules []ShippedRule
	switch value.Kind() {
	case '{':
		if err := json.Unmarshal(data, &given); err != nil {
			return nil, err
		}
		if given.Rules == nil {
			return nil, errors.New("expected a JSON list of shipped rules, or an object with a 'rules' list, as `mach current --json` prints it")
		}
		rules = *given.Rules
	case '[':
		if err := json.Unmarshal(data, &rules); err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("expected a JSON list of shipped rules, or an object with a 'rules' list, as `mach current --json` prints it")
	}
	if rules == nil {
		rules = []ShippedRule{}
	}
	return rules, nil
}

// CheckEffects is what is wrong with the parsed rows against what has shipped. sliceID is this slice's own ID: a row
// may not name this slice's own rules. own are the IDs this spec holds (INV, FR, R and AC); the ID in 'In this slice'
// must be one of them; nil checks nothing of the kind. pending are rules of slices that have not shipped yet but ship
// before this one because this slice depends on them (a project brought in from another repository): a row naming one
// is a warning (effects-ships-first), checked again when this slice is built. Every other problem is an error.
func CheckEffects(e Effects, shipped []ShippedRule, sliceID string, own []string, pending []ShippedRule) []EffectProblem {
	problems := []EffectProblem{}
	known := map[string]ShippedRule{}
	slices := map[string]bool{}
	for _, r := range shipped {
		known[r.Rule] = r
		before, _, _ := strings.Cut(r.Rule, "/")
		slices[before] = true
	}
	waiting := map[string]ShippedRule{}
	for _, r := range pending {
		waiting[r.Rule] = r
	}
	var mine map[string]bool
	if own != nil {
		mine = map[string]bool{}
		for _, id := range own {
			mine[id] = true
		}
	}
	add := func(line int, code, message string) {
		problems = append(problems, EffectProblem{Line: line, Code: code, Message: message})
	}
	for _, row := range e.Rows {
		rule, line := row.ShippedRule, row.Line
		if sliceID != "" && row.SliceID == sliceID {
			add(line, "effects-own-slice", rule+" is a rule of this slice. The section names rules of slices that have already shipped.")
			continue
		}
		info, ok := known[rule]
		later, isPending := waiting[rule]
		switch {
		case !ok && isPending:
			first := later.SliceID
			if first == "" {
				first = row.SliceID
			}
			problems = append(problems, EffectProblem{Line: line, Code: "effects-ships-first", Severity: "warning",
				Message: fmt.Sprintf("%s has not shipped yet. %s ships before this slice, which depends on it, so this row is checked again "+
					"when this slice is built.", rule, first)})
		case !ok && slices[row.SliceID]:
			add(line, "effects-not-shipped", fmt.Sprintf("%s has no %s in its shipped spec.", row.SliceID, row.RuleID))
		case !ok:
			add(line, "effects-not-shipped", fmt.Sprintf("%s is not in any shipped spec: no spec of %s has shipped.", rule, row.SliceID))
		case info.InForce != nil && !*info.InForce:
			var words []string
			for _, s := range info.SupersededBy {
				if w := s.words(); w != "" {
					words = append(words, w)
				}
			}
			now := strings.Join(words, "; ")
			if now == "" {
				now = "a later slice replaced or retired it"
			}
			add(line, "effects-not-in-force", fmt.Sprintf("%s is no longer in force: %s. Name the rule in force instead.", rule, now))
		}
		if mine != nil && row.InSlice != nil && !mine[*row.InSlice] {
			add(line, "effects-not-in-this-slice", *row.InSlice+" is not in this slice's spec.")
		}
	}
	return problems
}
