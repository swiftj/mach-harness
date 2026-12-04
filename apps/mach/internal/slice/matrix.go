package slice

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

var (
	ruleIDRE         = regexp.MustCompile(`^R\d+$`)
	declaredValuesRE = regexp.MustCompile(`^(.*?)\s*\(([^()]*/[^()]*)\)$`)
	orRE             = regexp.MustCompile(`(?i)\s+or\s+`)
)

// Matrix is the decision matrix as read, every rule expanded into the cases it decides.
type Matrix struct {
	Conditions []Condition `json:"conditions"`
	Rules      []Rule      `json:"rules"`
	Complete   *bool       `json:"complete"` // null when there are too many combinations to check
	Cases      []Case      `json:"cases"`
}

// Condition is one condition column and every value it can take.
type Condition struct {
	Name   string   `json:"name"`
	Values []string `json:"values"`
}

// Rule is one row: the values of each condition it matches.
type Rule struct {
	ID              string              `json:"id"`
	Conditions      map[string][]string `json:"conditions"`
	ExpectedOutcome string              `json:"expected_outcome"`
	SideEffects     string              `json:"side_effects"`
	Covers          []string            `json:"covers"`
}

// Case is one combination of condition values a rule decides: a test case (R2-1, R2-2, ...).
type Case struct {
	ID              string            `json:"id"`
	Rule            string            `json:"rule"`
	Conditions      map[string]string `json:"conditions"`
	ExpectedOutcome string            `json:"expected_outcome"`
	SideEffects     string            `json:"side_effects"`
	Covers          []string          `json:"covers"`
}

type matrixRow struct {
	line                 int
	rule                 string
	sets                 []map[string]bool
	outcome, sideEffects string
	covers               []string
}

type rawRow struct {
	line                 int
	rule                 string
	cells                []string
	outcome, sideEffects string
	covers               []string
}

func splitOr(text string) []string {
	var parts []string
	for _, p := range orRE.Split(text, -1) {
		if p = strings.TrimSpace(p); p != "" {
			parts = append(parts, p)
		}
	}
	return parts
}

// cellValues is the values a cell names ("A or B", "not A"); none for "-".
func cellValues(text string) []string {
	value := strings.TrimSpace(text)
	if value == "-" {
		return nil
	}
	if strings.HasPrefix(strings.ToLower(value), "not ") {
		value = value[4:]
	}
	return splitOr(value)
}

// matchValues reads "A or B" against a condition's values, longest first so a value that itself holds " or " is one
// value. It returns the values matched and the first part that matches none ("" when all do).
func matchValues(text string, domain []string) ([]string, string) {
	known := map[string]string{}
	for _, v := range domain {
		known[strings.Join(strings.Fields(v), " ")] = v
	}
	parts := splitOr(text)
	var matched []string
	for start := 0; start < len(parts); {
		found := false
		for end := len(parts); end > start; end-- {
			candidate := strings.Join(strings.Fields(strings.ToLower(strings.Join(parts[start:end], " or "))), " ")
			if v, ok := known[candidate]; ok {
				matched = append(matched, v)
				start, found = end, true
				break
			}
		}
		if !found {
			return matched, parts[start]
		}
	}
	return matched, ""
}

func checkMatrix(s *section, refs *[]ref, r *report) *Matrix {
	var rows []numbered
	blocks, previousWasTable := 0, false
	for _, b := range s.body {
		isTable := strings.HasPrefix(strings.TrimSpace(b.text), "|")
		if isTable && !previousWasTable {
			blocks++
		}
		if isTable && blocks == 1 {
			rows = append(rows, b)
		}
		previousWasTable = isTable
	}
	if blocks > 1 {
		r.error(s.line, "matrix-format", "Use a single decision matrix table.")
	}
	if len(rows) < 3 {
		r.error(s.line, "matrix-missing", "The decision matrix needs a header row, a separator row, and at least one rule row.")
		return nil
	}
	header, separator := splitRow(rows[0].text), splitRow(rows[1].text)
	separatorOK := len(separator) == len(header)
	for _, cell := range separator {
		separatorOK = separatorOK && separatorCellRE.MatchString(cell)
	}
	if !separatorOK {
		r.error(rows[1].n, "matrix-format", "The second table row must be a separator such as '|---|---|'.")
		return nil
	}
	lowered := make([]string, len(header))
	for i, cell := range header {
		lowered[i] = strings.ToLower(cell)
	}
	if len(header) < 5 || lowered[0] != "rule" || lowered[len(header)-3] != "expected outcome" || lowered[len(header)-2] != "side effects" ||
		lowered[len(header)-1] != "covers" {
		r.error(rows[0].n, "matrix-format", "Matrix columns must be: Rule, one or more condition columns, Expected outcome, Side effects, Covers.")
		return nil
	}
	var conditions []string
	var declared [][]string
	for _, cell := range header[1 : len(header)-3] {
		var options []string
		match := declaredValuesRE.FindStringSubmatch(cell)
		if match != nil {
			for _, v := range strings.Split(match[2], "/") {
				if v = strings.TrimSpace(v); v != "" {
					options = append(options, v)
				}
			}
		}
		if match != nil && len(options) >= 2 {
			conditions = append(conditions, strings.TrimSpace(match[1]))
			declared = append(declared, options)
		} else {
			conditions = append(conditions, cell)
			declared = append(declared, nil)
		}
	}
	unique := map[string]bool{}
	empty := false
	for _, name := range conditions {
		unique[strings.ToLower(name)] = true
		empty = empty || name == ""
	}
	if empty || len(unique) != len(conditions) {
		r.error(rows[0].n, "matrix-format", "Each condition column needs a unique, non-empty name.")
	}

	var raws []rawRow
	ruleLines := map[string]int{}
	for _, row := range rows[2:] {
		cells := splitRow(row.text)
		if len(cells) != len(header) {
			r.error(row.n, "matrix-format", fmt.Sprintf("Row has %d cells; the header has %d.", len(cells), len(header)))
			continue
		}
		rule, values := cells[0], cells[1:len(cells)-3]
		outcome, sideEffects, covers := cells[len(cells)-3], cells[len(cells)-2], cells[len(cells)-1]
		if !ruleIDRE.MatchString(rule) {
			r.error(row.n, "matrix-rule-id", fmt.Sprintf("Rule ID '%s' must look like R1, R2, R3.", rule))
		} else if first, ok := ruleLines[rule]; ok {
			r.error(row.n, "duplicate-id", fmt.Sprintf("%s is already defined on line %d.", rule, first))
		} else {
			ruleLines[rule] = row.n
		}
		label := rule
		if label == "" {
			label = "Matrix row"
		}
		covered := parseCovers(label, covers, row.n, refs, r)
		emptyCell := outcome == "" || sideEffects == ""
		for _, v := range values {
			emptyCell = emptyCell || v == ""
		}
		if emptyCell {
			r.error(row.n, "matrix-empty-cell", fmt.Sprintf("%s: every cell needs a value. Use '-' when a condition does not matter and 'None' "+
				"when nothing changes.", rule))
			continue
		}
		checkVague(rule, outcome+" "+sideEffects, row.n, r)
		checkImplementation(rule, outcome+" "+sideEffects, row.n, r)
		lowerOutcome := strings.ToLower(outcome)
		if isNone(sideEffects) && !quotedRE.MatchString(outcome) && !strings.HasPrefix(lowerOutcome, "not possible") &&
			!strings.Contains(lowerOutcome, "no message") {
			r.warning(row.n, "message-missing", fmt.Sprintf("%s changes nothing, so it turns the action away, but its Expected outcome does not "+
				"quote what the user sees. Quote the exact message, or write 'No message shown' if the PM decided that.", rule))
		}
		trimmed := make([]string, len(values))
		for i, v := range values {
			trimmed[i] = strings.TrimSpace(v)
		}
		raws = append(raws, rawRow{row.n, rule, trimmed, outcome, sideEffects, covered})
	}

	// Each condition's values, lowercased, in the order first written, and how each is shown.
	domains := make([][]string, len(conditions))
	display := make([]map[string]string, len(conditions))
	for i, name := range conditions {
		names := map[string]string{}
		var order []string
		add := func(v string) {
			if _, ok := names[strings.ToLower(v)]; !ok {
				names[strings.ToLower(v)] = v
				order = append(order, strings.ToLower(v))
			}
		}
		if declared[i] != nil {
			for _, option := range declared[i] {
				add(option)
			}
			domains[i], display[i] = order, names
			continue
		}
		operands := map[string]bool{}
		for _, raw := range raws {
			for _, v := range cellValues(raw.cells[i]) {
				operands[strings.ToLower(v)] = true
			}
		}
		yesNo := len(operands) > 0
		for v := range operands {
			yesNo = yesNo && (v == "yes" || v == "no")
		}
		if yesNo {
			domains[i], display[i] = []string{"yes", "no"}, map[string]string{"yes": "Yes", "no": "No"}
			continue
		}
		for _, raw := range raws {
			if raw.cells[i] != "-" {
				add(raw.cells[i])
			}
		}
		if len(order) > 0 {
			shown := make([]string, len(order))
			for j, v := range order {
				shown[j] = names[v]
			}
			r.warning(rows[0].n, "matrix-partitions", fmt.Sprintf("Declare every value of '%s' in its header, such as '%s (%s)', so the validator "+
				"can confirm each value is covered.", name, name, strings.Join(shown, " / ")))
		} else {
			r.error(rows[0].n, "matrix-format", fmt.Sprintf("Condition '%s' is '-' in every rule. Remove the column.", name))
		}
		domains[i], display[i] = order, names
	}
	if len(raws) == 0 {
		return nil
	}
	for _, d := range domains {
		if len(d) == 0 {
			return nil
		}
	}
	shownValues := func(i int) []string {
		out := make([]string, len(domains[i]))
		for j, v := range domains[i] {
			out[j] = display[i][v]
		}
		return out
	}

	var parsed []matrixRow
nextRow:
	for _, raw := range raws {
		sets := make([]map[string]bool, len(raw.cells))
		for i, cell := range raw.cells {
			domain := domains[i]
			sets[i] = map[string]bool{}
			if cell == "-" {
				for _, v := range domain {
					sets[i][v] = true
				}
				continue
			}
			if contains(domain, strings.ToLower(cell)) {
				sets[i][strings.ToLower(cell)] = true
				continue
			}
			not, rest := false, cell
			if strings.HasPrefix(strings.ToLower(cell), "not ") {
				not, rest = true, cell[4:]
			}
			values, unmatched := matchValues(rest, domain)
			if unmatched != "" {
				r.error(raw.line, "matrix-value", fmt.Sprintf("%s: '%s' is not one of the values declared for %s: %s.",
					raw.rule, unmatched, conditions[i], strings.Join(shownValues(i), ", ")))
				continue nextRow
			}
			chosen := map[string]bool{}
			for _, v := range values {
				chosen[v] = true
			}
			for _, v := range domain {
				if chosen[v] != not {
					sets[i][v] = true
				}
			}
			if len(sets[i]) == 0 {
				r.error(raw.line, "matrix-value", fmt.Sprintf("%s: '%s' leaves no value for %s.", raw.rule, cell, conditions[i]))
				continue nextRow
			}
		}
		parsed = append(parsed, matrixRow{raw.line, raw.rule, sets, raw.outcome, raw.sideEffects, raw.covers})
	}

	for i := range parsed {
		for j := i + 1; j < len(parsed); j++ {
			first, second := parsed[i], parsed[j]
			if !overlaps(first.sets, second.sets) {
				continue
			}
			if strings.ToLower(first.outcome) == strings.ToLower(second.outcome) && strings.ToLower(first.sideEffects) == strings.ToLower(second.sideEffects) {
				r.warning(second.line, "matrix-redundant", fmt.Sprintf("%s overlaps %s with the same outcome and side effects. Merge them or make "+
					"their conditions exclusive.", second.rule, first.rule))
			} else {
				r.error(second.line, "matrix-conflict", fmt.Sprintf("%s and %s can match the same case but give different outcomes or side effects. "+
					"Make their conditions mutually exclusive.", first.rule, second.rule))
			}
		}
	}

	ordered := func(i int, chosen map[string]bool) []string {
		var out []string
		for _, v := range domains[i] {
			if chosen[v] {
				out = append(out, v)
			}
		}
		return out
	}
	m := &Matrix{Rules: []Rule{}, Cases: []Case{}}
	for i, name := range conditions {
		m.Conditions = append(m.Conditions, Condition{name, shownValues(i)})
	}
	for _, row := range parsed {
		rule := Rule{ID: row.rule, Conditions: map[string][]string{}, ExpectedOutcome: row.outcome, SideEffects: row.sideEffects, Covers: row.covers}
		for i, name := range conditions {
			values := []string{}
			for _, v := range ordered(i, row.sets[i]) {
				values = append(values, display[i][v])
			}
			rule.Conditions[name] = values
		}
		m.Rules = append(m.Rules, rule)
	}
	total := 1
	for _, d := range domains {
		total *= len(d)
		if total > maxCombinations {
			break
		}
	}
	if total > maxCombinations {
		r.warning(rows[0].n, "matrix-size", fmt.Sprintf("The conditions allow %d combinations, so completeness was not checked. Split the slice or "+
			"merge conditions.", combinations(domains)))
		return m
	}
	var missing [][]string
	product(domains, func(combo []string) {
		for _, row := range parsed {
			if covers(row.sets, combo) {
				return
			}
		}
		missing = append(missing, append([]string(nil), combo...))
	})
	complete := len(missing) == 0
	m.Complete = &complete
	if !complete {
		cases := summarizeMissing(missing, domains)
		describe := func(c []string) string {
			var parts []string
			for i, v := range c {
				if v != "-" {
					parts = append(parts, conditions[i]+"="+display[i][v])
				}
			}
			if len(parts) == 0 {
				return "every case"
			}
			return strings.Join(parts, ", ")
		}
		var shown []string
		for _, c := range cases[:min(len(cases), maxMissingShown)] {
			shown = append(shown, describe(c))
		}
		more := ""
		if len(cases) > maxMissingShown {
			more = fmt.Sprintf(" and %d more", len(cases)-maxMissingShown)
		}
		r.error(rows[0].n, "matrix-incomplete", fmt.Sprintf("No rule covers: %s%s. Add rules, using '-' for conditions that do not matter, or a "+
			"'Not possible:' rule if the PM confirms a case cannot happen.", strings.Join(shown, "; "), more))
	}
	for _, row := range parsed {
		choices := make([][]string, len(conditions))
		for i := range conditions {
			choices[i] = ordered(i, row.sets[i])
		}
		count := 0
		product(choices, func(combo []string) {
			count++
			c := Case{ID: fmt.Sprintf("%s-%d", row.rule, count), Rule: row.rule, Conditions: map[string]string{}, ExpectedOutcome: row.outcome,
				SideEffects: row.sideEffects, Covers: row.covers}
			for i, name := range conditions {
				c.Conditions[name] = display[i][combo[i]]
			}
			m.Cases = append(m.Cases, c)
		})
	}
	return m
}

func combinations(domains [][]string) int {
	total := 1
	for _, d := range domains {
		total *= len(d)
	}
	return total
}

func overlaps(a, b []map[string]bool) bool {
	for i := range a {
		shared := false
		for v := range a[i] {
			if b[i][v] {
				shared = true
				break
			}
		}
		if !shared {
			return false
		}
	}
	return true
}

func covers(sets []map[string]bool, combo []string) bool {
	for i, v := range combo {
		if !sets[i][v] {
			return false
		}
	}
	return true
}

// product calls visit with every combination of one value from each list, the first list changing slowest.
func product(lists [][]string, visit func([]string)) {
	combo := make([]string, len(lists))
	var walk func(int)
	walk = func(i int) {
		if i == len(lists) {
			visit(combo)
			return
		}
		for _, v := range lists[i] {
			combo[i] = v
			walk(i + 1)
		}
	}
	walk(0)
}

// summarizeMissing merges missing cases that differ in one condition only and together take all its values into one
// case with "-" for that condition, until nothing more merges.
func summarizeMissing(missing [][]string, domains [][]string) [][]string {
	const sep = "\x00"
	cases := map[string]bool{}
	for _, c := range missing {
		cases[strings.Join(c, sep)] = true
	}
	for changed := true; changed; {
		changed = false
		for i, domain := range domains {
			groups := map[string]map[string]bool{}
			for key := range cases {
				c := strings.Split(key, sep)
				if c[i] == "-" {
					continue
				}
				v := c[i]
				c[i] = "-"
				merged := strings.Join(c, sep)
				if groups[merged] == nil {
					groups[merged] = map[string]bool{}
				}
				groups[merged][v] = true
			}
			for merged, values := range groups {
				all := true
				for _, v := range domain {
					all = all && values[v]
				}
				if !all {
					continue
				}
				c := strings.Split(merged, sep)
				for v := range values {
					c[i] = v
					delete(cases, strings.Join(c, sep))
				}
				cases[merged] = true
				changed = true
			}
		}
	}
	keys := make([]string, 0, len(cases))
	for k := range cases {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([][]string, len(keys))
	for i, k := range keys {
		out[i] = strings.Split(k, sep)
	}
	return out
}
