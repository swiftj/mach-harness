package slice

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	principleIDRE  = regexp.MustCompile(`^PP-\d{2,}$`)
	PrincipleRowRE = regexp.MustCompile(`^[-*+]\s+\*\*(PP-\d{2,})\*\*\s+\(revision (\d{1,6})\):\s+"(.*)"\s+\*\*(Applies|Does not apply|Exception):\*\*\s*(.*)$`)
	// A principle a slice predates because one of them came into the project when another project was brought in. It
	// claims neither that the principle applies nor that it does not. Only bringing in a project writes it, in one of
	// two fixed sentences.
	NotAssessedRowRE = regexp.MustCompile(`^[-*+]\s+\*\*(PP-\d{2,})\*\*\s+\(revision (\d{1,6})\):\s+"(.*)"\s+\*\*Not assessed:\*\*\s*(.*)$`)
	notAssessedWhy   = []struct {
		how string
		re  *regexp.Regexp
	}{
		{"principle_came", regexp.MustCompile(`^(?P<id>PP-\d{2,}) came with the project (?P<project>\S.*?), brought in here on (?P<day>\d{4}-\d{2}-\d{2}), after this slice was written\.$`)},
		{"slice_came", regexp.MustCompile(`^This slice came with the project (?P<project>\S.*?), brought in here on (?P<day>\d{4}-\d{2}-\d{2}), which did not have (?P<id>PP-\d{2,})\.$`)},
	}
	upheldIDRE     = regexp.MustCompile(`^(?:FR|INV|AC)-\d{2,}$`)
	integerRE      = regexp.MustCompile(`^-?[0-9]+$`)
	principleWords = map[string]string{"Applies": "applies", "Does not apply": "does_not_apply", "Exception": "exception"}
)

// Principle is one of the project's product principles, as a spec is checked against it.
type Principle struct {
	ID        string `json:"id"`
	Statement string `json:"statement"`
	Status    string `json:"status"` // active or retired
	Revision  int    `json:"revision"`
}

// PrincipleAnswer is a spec's answer to one principle.
type PrincipleAnswer struct {
	ID        string   `json:"id"`
	Revision  int      `json:"revision"`
	Statement string   `json:"statement"`
	Answer    string   `json:"answer"` // applies, does_not_apply or exception
	UpheldBy  []string `json:"upheld_by"`
	Reason    *string  `json:"reason"`
}

// NotAssessed is a principle a slice predates (one of the two fixed sentences, read).
type NotAssessed struct {
	ID        string `json:"id"`
	Revision  int    `json:"revision"`
	Statement string `json:"statement"`
	Reason    string `json:"reason"`
	How       string `json:"how"` // principle_came or slice_came
	Project   string `json:"project"`
	Day       string `json:"day"`
}

// NotAssessedReason reads the fixed sentence of a Not assessed row: how, the project and the day. ok is false when
// the reason is neither sentence or names another principle than its row.
func NotAssessedReason(id, reason string) (how, project, day string, ok bool) {
	reason = strings.TrimSpace(reason)
	for _, w := range notAssessedWhy {
		match := w.re.FindStringSubmatch(reason)
		if match != nil && match[w.re.SubexpIndex("id")] == id {
			return w.how, match[w.re.SubexpIndex("project")], match[w.re.SubexpIndex("day")], true
		}
	}
	return "", "", "", false
}

// ReadPrinciples reads the principles a spec is checked against from a principles file's JSON: Product Studio's draft
// (product/principles.json), the published form, or a ticket's copy. Each has a "principles" list; a bare list is
// read too. Every principle needs a unique PP-NN id, a statement, a status (active or retired) and a whole-number
// revision of at least 1.
func ReadPrinciples(data []byte) ([]Principle, error) {
	shapeErr := errors.New("each principle needs a unique PP-NN id, a statement, a status (active or retired) and a revision")
	var items []jsontext.Value
	switch jsontext.Value(data).Kind() {
	case '{':
		var given struct {
			Principles *[]jsontext.Value `json:"principles"`
		}
		if err := json.Unmarshal(data, &given); err != nil || given.Principles == nil {
			return nil, errors.New("expected a JSON object with a 'principles' list")
		}
		items = *given.Principles
	case '[':
		if err := json.Unmarshal(data, &items); err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("expected a JSON object with a 'principles' list")
	}
	out := []Principle{}
	seen := map[string]bool{}
	for _, item := range items {
		var p struct {
			ID        *string        `json:"id"`
			Statement *string        `json:"statement"`
			Status    *string        `json:"status"`
			Revision  jsontext.Value `json:"revision"`
		}
		if item.Kind() != '{' || json.Unmarshal(item, &p) != nil || p.ID == nil || p.Statement == nil || p.Status == nil {
			return nil, shapeErr
		}
		// The revision must be written as a whole number: 1, never 1.0 or "1".
		revision, err := strconv.Atoi(string(p.Revision))
		if !principleIDRE.MatchString(*p.ID) || seen[*p.ID] || strings.TrimSpace(*p.Statement) == "" ||
			(*p.Status != "active" && *p.Status != "retired") || !integerRE.Match(p.Revision) || err != nil || revision < 1 {
			return nil, shapeErr
		}
		seen[*p.ID] = true
		out = append(out, Principle{ID: *p.ID, Statement: *p.Statement, Status: *p.Status, Revision: revision})
	}
	return out, nil
}

// checkPrinciples checks the spec's answer to each product principle. Every row is checked on its own: Applies names
// IDs this spec defines; Does not apply and Exception give a reason. With the principles given, every active one is
// answered, its statement quoted exactly and its current revision named. A Not assessed row is listed apart, never
// among the answers, and is a warning while its statement and revision are current. rows is nil when the spec has no
// such section.
func checkPrinciples(s *section, principles []Principle, requirements map[string]int, scenarioIDs map[string]bool, r *report) ([]PrincipleAnswer, []NotAssessed) {
	known := map[string]Principle{}
	var active []Principle
	for _, p := range principles {
		known[p.ID] = p
		if p.Status == "active" {
			active = append(active, p)
		}
	}
	if s == nil {
		if len(active) > 0 {
			ids := make([]string, len(active))
			for i, p := range active {
				ids[i] = p.ID
			}
			r.error(0, "principle-unanswered", "Missing section '## Principles'. The project has product principles ("+strings.Join(ids, ", ")+
				"), and the spec answers each one. See references/spec-structure.md.")
		}
		return nil, nil
	}
	rows := []PrincipleAnswer{}
	var notAssessed []NotAssessed
	lines := map[string]int{}
	define := func(id string, line int) {
		if first, ok := lines[id]; ok {
			r.error(line, "duplicate-id", fmt.Sprintf("%s is already defined on line %d.", id, first))
			return
		}
		lines[id] = line
	}
	given := principles != nil
	nothing := false
	for _, c := range contentLines(s) {
		match := PrincipleRowRE.FindStringSubmatch(c.text)
		if match == nil {
			if unassessed := NotAssessedRowRE.FindStringSubmatch(c.text); unassessed != nil {
				if na, ok := checkNotAssessed(c.n, unassessed, known, given, define, r); ok {
					notAssessed = append(notAssessed, na)
				}
				continue
			}
			if b := BulletRE.FindStringSubmatch(c.text); b != nil && IsNone(b[1]) {
				nothing = true
				continue
			}
			r.error(c.n, "principle-format", "Each principle is one line: '- **PP-01** (revision 1): \"<its statement>\" **Applies:** INV-01, AC-02.', "+
				"with **Does not apply:** or **Exception:** and a reason in place of **Applies:** when that is the answer.")
			continue
		}
		id, statement, value := match[1], match[3], strings.TrimSpace(match[5])
		revision, _ := strconv.Atoi(match[2])
		define(id, c.n)
		row := PrincipleAnswer{ID: id, Revision: revision, Statement: statement, Answer: principleWords[match[4]], UpheldBy: []string{}}
		if row.Answer == "applies" {
			var named []string
			for _, item := range strings.Split(strings.TrimRight(value, "."), ",") {
				if item = strings.TrimSpace(item); item != "" {
					named = append(named, item)
				}
			}
			if len(named) == 0 {
				r.error(c.n, "principle-applies", id+": say which invariant, requirement or scenario in this slice upholds it, such as 'INV-01, AC-02'.")
			}
			for _, item := range named {
				_, defined := requirements[item]
				switch {
				case !upheldIDRE.MatchString(item):
					r.error(c.n, "principle-applies", fmt.Sprintf("%s: '%s' is not an INV-NN, FR-NN or AC-NN ID.", id, item))
				case !defined && !scenarioIDs[item]:
					r.error(c.n, "principle-applies", fmt.Sprintf("%s names %s, which this spec does not define.", id, item))
				default:
					row.UpheldBy = append(row.UpheldBy, item)
				}
			}
		} else {
			if strings.TrimSpace(strings.TrimRight(value, ".")) == "" || IsNone(value) {
				kind := "the product manager's reason, in their words"
				if row.Answer == "does_not_apply" {
					kind = "why it does not apply, in one sentence"
				}
				r.error(c.n, "principle-reason", fmt.Sprintf("%s: give %s.", id, kind))
			}
			if value != "" {
				row.Reason = &value
			}
		}
		rows = append(rows, row)
		if !given {
			continue
		}
		current, ok := known[id]
		switch {
		case !ok:
			r.error(c.n, "principle-unknown", id+" is not one of the project's product principles.")
		case current.Status == "retired":
			r.warning(c.n, "principle-retired", id+" is retired; take its row out.")
		default:
			if statement != current.Statement {
				r.error(c.n, "principle-quote", fmt.Sprintf("%s's statement is not quoted exactly. It reads: \"%s\"", id, current.Statement))
			}
			if revision != current.Revision {
				r.error(c.n, "principle-revision", fmt.Sprintf("%s was answered under revision %d; it is now revision %d. Check the answer still "+
					"holds, then name the current revision and quote its statement.", id, revision, current.Revision))
			}
		}
	}
	if (len(rows) > 0 || len(notAssessed) > 0) && nothing {
		r.error(s.line, "principle-format", "'## Principles' lists principles, so it cannot also say '- None.'.")
	}
	if len(rows) == 0 && len(notAssessed) == 0 && !nothing {
		r.error(s.line, "empty-section", "'## Principles' needs a row for each principle, or '- None.' when the project has none.")
	}
	for _, p := range active {
		if _, ok := lines[p.ID]; !ok {
			r.error(s.line, "principle-unanswered", p.ID+" is not answered. Add its row: does it apply, not apply, or is this slice an exception?")
		}
	}
	return rows, notAssessed
}

// checkNotAssessed checks one Not assessed row: one of the two fixed sentences naming its own principle and, with the
// principles given, its statement quoted exactly and its revision current. It passes as a warning; anything else about
// it is an error.
func checkNotAssessed(n int, match []string, known map[string]Principle, given bool, define func(string, int), r *report) (NotAssessed, bool) {
	id, statement, reason := match[1], match[3], strings.TrimSpace(match[4])
	revision, _ := strconv.Atoi(match[2])
	define(id, n)
	how, project, day, ok := NotAssessedReason(id, reason)
	if !ok {
		r.error(n, "principle-not-assessed", fmt.Sprintf("%s: 'Not assessed' is written only by bringing in a project, in its own words. Answer %s: "+
			"does it apply, not apply, or is this slice an exception?", id, id))
		return NotAssessed{}, false
	}
	na := NotAssessed{ID: id, Revision: revision, Statement: statement, Reason: reason, How: how, Project: project, Day: day}
	if !given {
		return na, true
	}
	current, found := known[id]
	switch {
	case !found:
		r.error(n, "principle-unknown", id+" is not one of the project's product principles.")
		return na, true
	case current.Status == "retired":
		r.warning(n, "principle-retired", id+" is retired; take its row out.")
		return na, true
	case statement != current.Statement:
		r.error(n, "principle-quote", fmt.Sprintf("%s's statement is not quoted exactly. It reads: \"%s\"", id, current.Statement))
	case revision != current.Revision:
		r.error(n, "principle-revision", fmt.Sprintf("%s changed after this row was written (revision %d; it is now revision %d). Answer it: does "+
			"it apply, not apply, or is this slice an exception?", id, revision, current.Revision))
	default:
		r.warning(n, "principle-not-assessed", fmt.Sprintf("%s is not assessed for this slice yet: %s Answer it when this slice is next changed: "+
			"does it apply, not apply, or is this slice an exception?", id, reason))
	}
	return na, true
}
