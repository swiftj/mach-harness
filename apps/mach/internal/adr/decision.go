package adr

// ---------------------------------------------------------------- a decision's parts (adr.py's "settling" section, the part build.py reads)

import (
	"regexp"
	"strings"
)

var headingLevel12RE = regexp.MustCompile(`^#{1,2}` + ws)

// Parts is what decision_parts returns: the decision itself, the points settled with the engineer and those not
// decided, and the section's first line and the line its decision part ends before.
type Parts struct {
	Decision   string
	Settled    []string
	NotDecided []string
	Start      int
	End        int
}

// listAfter is _list_after(lines, mark, start, end): the line of a list's lead-in sentence (-1 for None) and the
// lines of its '- ' items (after at most one blank line).
func listAfter(lines []string, mark string, start, end int) (int, []int) {
	at := -1
	for index := start; index < end; index++ {
		if strings.HasPrefix(lines[index], mark) {
			at = index
			break
		}
	}
	if at < 0 {
		return -1, nil
	}
	items := []int{}
	index := at + 1
	if index < end && strip(lines[index]) == "" {
		index++
	}
	for index < end && strings.HasPrefix(lines[index], "- ") {
		items = append(items, index)
		index++
	}
	return at, items
}

// section is _section(lines, heading): the heading's line and the line its text ends before (the first '### ').
func section(lines []string, heading string) (int, int, error) {
	start := -1
	for index, line := range lines {
		if strip(line) == heading {
			start = index
			break
		}
	}
	if start < 0 {
		return 0, 0, &ADRError{Message: "it has no '" + heading + "' section"}
	}
	end := len(lines)
	for index := start + 1; index < len(lines); index++ {
		if headingLevel12RE.MatchString(lines[index]) {
			end = index
			break
		}
	}
	sub := end
	for index := start + 1; index < end; index++ {
		if strings.HasPrefix(lines[index], "### ") {
			sub = index
			break
		}
	}
	return start, sub, nil
}

// DecisionParts is decision_parts(text): `## Decision Outcome` read as the decision itself, the points settled with
// the engineer and those not decided. An *ADRError when the text has no such section.
func DecisionParts(text string) (*Parts, error) {
	lines := strings.Split(text, "\n")
	start, end, err := section(lines, "## Decision Outcome")
	if err != nil {
		return nil, err
	}
	settledAt, settled := listAfter(lines, SettledMark, start, end)
	notAt, notDecided := listAfter(lines, NotDecidedMark, start, end)
	stop := end
	if settledAt >= 0 || notAt >= 0 {
		stop = len(lines) + 1
		for _, index := range []int{settledAt, notAt} {
			if index >= 0 && index < stop {
				stop = index
			}
		}
	}
	parts := &Parts{Decision: strip(strings.Join(lines[start+1:stop], "\n")), Settled: []string{}, NotDecided: []string{}, Start: start, End: end}
	for _, index := range settled {
		parts.Settled = append(parts.Settled, lines[index][2:])
	}
	for _, index := range notDecided {
		parts.NotDecided = append(parts.NotDecided, lines[index][2:])
	}
	return parts, nil
}
