package work

import (
	"fmt"
	"regexp"
	"strings"
)

// A slice spec's `## Effects on shipped behaviour` (M13): what the slice does to behaviour that has already shipped.
// Its grammar is fixed so the validator, the current-behaviour view and everything after read the same thing; nothing
// else parses the section. It holds either the single line `None.` or one table:
//
//	| Shipped rule | Effect | In this slice | Note |
//	|---|---|---|---|
//	| SLICE-003/FR-02 | kept | AC-04 | A returned item is not overdue. |
//
// ParseEffects and CheckEffects are pure: they never read a file, run Git or fail.

const (
	effectsHeading = "Effects on shipped behaviour"
	noneLine       = "None."
)

var (
	effectColumns   = []string{"Shipped rule", "Effect", "In this slice", "Note"}
	effectKinds     = []string{"kept", "changed", "replaced", "retired"}
	shippedRuleRE   = regexp.MustCompile(`^(SLICE-[0-9]{3,})/(INV-[0-9]{2,}|FR-[0-9]{2,}|R[0-9]+)$`)
	ruleOnlyRE      = regexp.MustCompile(`^(?:INV-[0-9]{2,}|FR-[0-9]{2,}|R[0-9]+)$`)
	scenarioIDRE    = regexp.MustCompile(`^AC-[0-9]{2,}$`)
	headingRE       = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*$`)
	fenceRE         = regexp.MustCompile("^\\s*(```|~~~)")
	separatorCellRE = regexp.MustCompile(`^:?-+:?$`)
	nearHeadingRE   = regexp.MustCompile(`(?i)^effects\s+on\s+shipped\s+behaviou?r\b`)
	nearNoneRE      = regexp.MustCompile(`(?i)^\**\s*none\s*\.?\s*\**$`)
)

// Problem is one thing wrong in a spec: the line it is about (0 for the whole spec), a short code a validator uses as
// its rule's name, and plain words. Severity is "" for an error and "warning" for a warning.
type Problem struct {
	Line     int    `json:"line"`
	Code     string `json:"code"`
	Message  string `json:"message"`
	Severity string `json:"severity,omitzero"`
}

// Describe is a problem as one line of plain text.
func (p Problem) Describe() string {
	if p.Line != 0 {
		return fmt.Sprintf("line %d: %s", p.Line, p.Message)
	}
	return p.Message
}

// EffectRow is one well-formed row of the table.
type EffectRow struct {
	Line        int     `json:"line"`
	ShippedRule string  `json:"shipped_rule"`
	SliceID     string  `json:"slice_id"`
	RuleID      string  `json:"rule_id"`
	Effect      string  `json:"effect"`
	InSlice     *string `json:"in_slice"`
	Note        string  `json:"note"`
}

// Effects is the section as read: whether the spec has it, whether it is the single line None., the heading's line,
// the well-formed rows and every problem. A section with any problem must not be applied.
type Effects struct {
	Present  bool        `json:"present"`
	None     bool        `json:"none"`
	Line     *int        `json:"line"`
	Rows     []EffectRow `json:"rows"`
	Problems []Problem   `json:"problems"`
}

// splitRow is a Markdown table row's cells, trimmed; `\|` is a literal bar inside a cell.
func splitRow(line string) []string {
	text := strings.TrimSpace(line)
	text = strings.TrimPrefix(text, "|")
	if strings.HasSuffix(text, "|") && !strings.HasSuffix(text, `\|`) {
		text = text[:len(text)-1]
	}
	var cells []string
	var cell strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] == '|' && (i == 0 || text[i-1] != '\\') {
			cells = append(cells, cell.String())
			cell.Reset()
			continue
		}
		cell.WriteByte(text[i])
	}
	cells = append(cells, cell.String())
	for i, c := range cells {
		cells[i] = strings.ReplaceAll(strings.TrimSpace(c), `\|`, "|")
	}
	return cells
}

type numbered struct {
	n    int
	text string
}

func effectsSection(lines []string, problems *[]Problem) (int, []numbered, bool) {
	heading, open, found := 0, false, false
	var body []numbered
	inFence := false
	for i, raw := range lines {
		number, line := i+1, strings.TrimRight(raw, " \t\r\n\f\v")
		if fenceRE.MatchString(line) {
			inFence = !inFence
			if found && open {
				body = append(body, numbered{number, line})
			}
			continue
		}
		var m []string
		if !inFence {
			m = headingRE.FindStringSubmatch(line)
		}
		if m != nil {
			level, title := len(m[1]), strings.TrimSpace(m[2])
			if found && open {
				if level <= 2 {
					open = false
				} else {
					body = append(body, numbered{number, line})
					continue
				}
			}
			exact := strings.EqualFold(title, effectsHeading)
			switch {
			case exact && level == 2 && !found:
				heading, open, found = number, true, true
			case exact && level == 2:
				*problems = append(*problems, Problem{Line: number, Code: "effects-duplicate", Message: fmt.Sprintf(
					"'## %s' appears more than once. A spec has one such section; the one on line %d is read.", effectsHeading, heading)})
			case exact || nearHeadingRE.MatchString(title):
				*problems = append(*problems, Problem{Line: number, Code: "effects-heading", Message: fmt.Sprintf(
					"Write this heading exactly as '## %s' (a second-level heading, spelt 'behaviour'). As written it is not read, so the slice declares no effects.", effectsHeading)})
			}
			continue
		}
		if found && open {
			body = append(body, numbered{number, line})
		}
	}
	return heading, body, found
}

func withoutComments(body []numbered) []numbered {
	var kept []numbered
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
		kept = append(kept, numbered{item.n, strings.TrimRight(out, " \t")})
	}
	return kept
}

func effectRow(number int, cells []string, problems *[]Problem) *EffectRow {
	add := func(code, message string) {
		*problems = append(*problems, Problem{Line: number, Code: code, Message: message})
	}
	if len(cells) != len(effectColumns) {
		add("effects-row", fmt.Sprintf("This row has %d cells. Each row has four: Shipped rule, Effect, In this slice, Note (leave a cell empty, never out).", len(cells)))
		return nil
	}
	shipped, effect, here, note := cells[0], cells[1], cells[2], cells[3]
	good := true
	m := shippedRuleRE.FindStringSubmatch(shipped)
	if m == nil {
		add("effects-rule", fmt.Sprintf("'%s' is not a shipped rule. Write SLICE-NNN/ followed by an INV-NN, FR-NN or RN of that slice, such as SLICE-003/FR-02.", cut(shipped, 80)))
		good = false
	}
	if !contains(effectKinds, effect) {
		add("effects-unknown-effect", fmt.Sprintf("'%s' is not an effect. Write one of: kept, changed, replaced, retired.", cut(effect, 40)))
		return nil
	}
	switch effect {
	case "kept":
		if here == "" {
			add("effects-kept-scenario", "A kept row names the scenario in this slice (AC-NN) that proves the shipped rule still holds with this slice's data.")
			good = false
		} else if !scenarioIDRE.MatchString(here) {
			add("effects-wrong-id", fmt.Sprintf("A kept row names a scenario (AC-NN) in 'In this slice', not '%s'.", cut(here, 40)))
			good = false
		}
	case "changed", "replaced":
		if here == "" {
			add("effects-replacement", fmt.Sprintf("A %s row names the invariant, requirement or decision rule in this slice (INV-NN, FR-NN or RN) that takes the shipped rule's place.", effect))
			good = false
		} else if !ruleOnlyRE.MatchString(here) {
			add("effects-wrong-id", fmt.Sprintf("A %s row names an INV-NN, FR-NN or RN of this slice in 'In this slice', not '%s'.", effect, cut(here, 40)))
			good = false
		}
	default:
		if here != "" {
			add("effects-wrong-id", fmt.Sprintf("A retired row leaves 'In this slice' empty (it has '%s'); nothing in this slice takes the rule's place.", cut(here, 40)))
			good = false
		}
		if note == "" {
			add("effects-retired-note", "A retired row needs a Note: the product manager's reason, in their words.")
			good = false
		}
	}
	if !good || m == nil {
		return nil
	}
	return &EffectRow{Line: number, ShippedRule: shipped, SliceID: m[1], RuleID: m[2], Effect: effect, InSlice: Str(here), Note: note}
}

// ParseEffects reads the section from a spec's text. Only well-formed rows are listed; a duplicate shipped rule is a
// problem but both rows stay listed.
func ParseEffects(text string) Effects {
	result := Effects{Rows: []EffectRow{}, Problems: []Problem{}}
	problems := &result.Problems
	heading, rawBody, found := effectsSection(strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), problems)
	if !found {
		return result
	}
	result.Present, result.Line = true, &heading
	body := withoutComments(rawBody)
	add := func(line int, code, message string) {
		*problems = append(*problems, Problem{Line: line, Code: code, Message: message})
	}

	var noneLines []int
	var tables [][]numbered
	previousTable, inFence := false, false
	for _, item := range body {
		stripped := strings.TrimSpace(item.text)
		switch {
		case fenceRE.MatchString(item.text):
			inFence = !inFence
			add(item.n, "effects-content", fmt.Sprintf("The section holds only '%s' or one table; a code block is not read.", noneLine))
			previousTable = false
		case inFence:
		case stripped == "":
			previousTable = false
		case headingRE.MatchString(stripped):
			add(item.n, "effects-content", fmt.Sprintf("The section holds only '%s' or one table, with no headings inside it.", noneLine))
			previousTable = false
		case strings.HasPrefix(stripped, "|"):
			if !previousTable {
				tables = append(tables, nil)
			}
			tables[len(tables)-1] = append(tables[len(tables)-1], numbered{item.n, stripped})
			previousTable = true
		default:
			previousTable = false
			switch {
			case stripped == noneLine:
				noneLines = append(noneLines, item.n)
			case nearNoneRE.MatchString(stripped):
				add(item.n, "effects-none", fmt.Sprintf("Write exactly '%s' (the word None and a full stop) when the slice changes no shipped behaviour.", noneLine))
			default:
				add(item.n, "effects-content", fmt.Sprintf("The section holds only '%s' or one table; this line is neither: '%s'.", noneLine, cut(stripped, 80)))
			}
		}
	}
	if len(noneLines) > 1 {
		add(noneLines[1], "effects-none", fmt.Sprintf("'%s' is written once.", noneLine))
	}
	if len(noneLines) > 0 && len(tables) > 0 {
		add(tables[0][0].n, "effects-none-and-table", fmt.Sprintf("The section has both '%s' and a table. Keep the table if the slice affects shipped behaviour, otherwise only '%s'.", noneLine, noneLine))
	}
	if len(tables) > 1 {
		add(tables[1][0].n, "effects-tables", "The section holds one table. Put every row in the first table.")
	}
	result.None = len(noneLines) > 0 && len(tables) == 0
	if len(noneLines) == 0 && len(tables) == 0 {
		onlyHeading := true
		for _, p := range *problems {
			if p.Code != "effects-heading" && p.Code != "effects-duplicate" {
				onlyHeading = false
			}
		}
		if onlyHeading {
			add(heading, "effects-empty", fmt.Sprintf("The section is empty. Write '%s' if the slice changes no shipped behaviour, otherwise the table. Silence is never read as no effects.", noneLine))
		}
		return result
	}
	if len(tables) == 0 {
		return result
	}
	rows := tables[0]
	header := splitRow(rows[0].text)
	if len(header) != len(effectColumns) || !equalFoldAll(header, effectColumns) {
		add(rows[0].n, "effects-header", "The table's header row is exactly: | "+strings.Join(effectColumns, " | ")+" |")
		return result
	}
	separatorOK := len(rows) >= 2
	if separatorOK {
		cells := splitRow(rows[1].text)
		separatorOK = len(cells) == len(effectColumns)
		for _, c := range cells {
			separatorOK = separatorOK && separatorCellRE.MatchString(c)
		}
	}
	if !separatorOK {
		add(rows[min(1, len(rows)-1)].n, "effects-separator", "The second table row is the separator: |---|---|---|---|")
		return result
	}
	if len(rows) < 3 {
		add(rows[0].n, "effects-no-rows", fmt.Sprintf("The table has no rows. Add one row per shipped rule this slice affects, or write '%s' instead of the table.", noneLine))
		return result
	}
	seen := map[string]int{}
	for _, item := range rows[2:] {
		row := effectRow(item.n, splitRow(item.text), problems)
		if row == nil {
			continue
		}
		if first, ok := seen[row.ShippedRule]; ok {
			add(item.n, "effects-duplicate-rule", fmt.Sprintf("%s is already named on line %d. Name each shipped rule once, with one effect.", row.ShippedRule, first))
		} else {
			seen[row.ShippedRule] = item.n
		}
		result.Rows = append(result.Rows, *row)
	}
	return result
}

func equalFoldAll(a, b []string) bool {
	for i := range a {
		if !strings.EqualFold(a[i], b[i]) {
			return false
		}
	}
	return true
}

// ShippedRule is a rule that has shipped, as the current-behaviour view lists it. InForce false is a rule a later slice
// replaced or retired; SupersededBy says by what.
type ShippedRule struct {
	Rule         string       `json:"rule"`
	SliceID      string       `json:"slice_id,omitzero"`
	InForce      *bool        `json:"in_force,omitzero"`
	SupersededBy []Supersedes `json:"superseded_by,omitzero"`
}

// Supersedes is what took a shipped rule's place.
type Supersedes struct {
	Effect  string `json:"effect"`
	By      string `json:"by"`
	SliceID string `json:"slice_id"`
}

func (s Supersedes) words() string {
	if s.Effect == "retired" {
		return "retired by " + s.SliceID
	}
	effect := s.Effect
	if effect == "" {
		effect = "replaced"
	}
	return effect + " by " + s.By
}

// CheckEffects is the problems of the parsed rows against what has shipped. sliceID is this slice's own (a row may not
// name its own rules); ownIDs, when not nil, are the IDs this slice's spec holds, which 'In this slice' must name.
// pending are rules of slices that ship before this one because it depends on them: naming one is a warning
// (effects-ships-first), checked again when the slice is built. Every other problem is an error.
func CheckEffects(parsed Effects, shipped []ShippedRule, sliceID string, ownIDs []string, pending []ShippedRule) []Problem {
	var problems []Problem
	known := map[string]ShippedRule{}
	slicesShipped := map[string]bool{}
	for _, r := range shipped {
		known[r.Rule] = r
		slicesShipped[strings.SplitN(r.Rule, "/", 2)[0]] = true
	}
	waiting := map[string]ShippedRule{}
	for _, r := range pending {
		waiting[r.Rule] = r
	}
	for _, row := range parsed.Rows {
		rule, line := row.ShippedRule, row.Line
		if sliceID != "" && row.SliceID == sliceID {
			problems = append(problems, Problem{line, "effects-own-slice", rule + " is a rule of this slice. The section names rules of slices that have already shipped.", ""})
			continue
		}
		info, ok := known[rule]
		w, isWaiting := waiting[rule]
		switch {
		case !ok && isWaiting:
			first := w.SliceID
			if first == "" {
				first = row.SliceID
			}
			problems = append(problems, Problem{line, "effects-ships-first", fmt.Sprintf("%s has not shipped yet. %s ships before this slice, which depends on it, so this row is checked again when this slice is built.", rule, first), "warning"})
		case !ok && slicesShipped[row.SliceID]:
			problems = append(problems, Problem{line, "effects-not-shipped", fmt.Sprintf("%s has no %s in its shipped spec.", row.SliceID, row.RuleID), ""})
		case !ok:
			problems = append(problems, Problem{line, "effects-not-shipped", fmt.Sprintf("%s is not in any shipped spec: no spec of %s has shipped.", rule, row.SliceID), ""})
		case info.InForce != nil && !*info.InForce:
			var later []string
			for _, s := range info.SupersededBy {
				later = append(later, s.words())
			}
			now := strings.Join(later, "; ")
			if now == "" {
				now = "a later slice replaced or retired it"
			}
			problems = append(problems, Problem{line, "effects-not-in-force", fmt.Sprintf("%s is no longer in force: %s. Name the rule in force instead.", rule, now), ""})
		}
		if here := Val(row.InSlice); ownIDs != nil && here != "" && !contains(ownIDs, here) {
			problems = append(problems, Problem{line, "effects-not-in-this-slice", here + " is not in this slice's spec.", ""})
		}
	}
	return problems
}
