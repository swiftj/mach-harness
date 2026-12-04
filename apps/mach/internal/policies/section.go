package policies

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// The spec's answer to the packs: its '## Policies' section, parsed and checked here and nowhere else.

var (
	PackRowRE  = regexp.MustCompile(`^[-*+]\s+\*\*(POL-[A-Za-z0-9-]+)\*\*\s+\(sha256 ([0-9a-f]{12})\):\s+(Followed|Concerns)\.?\s*$`)
	ConcernRE  = regexp.MustCompile(`^[-*+]\s+\*\*(POL-[A-Za-z0-9-]+)\*\*:\s+"(.*)"\s+\*\*Cannot be met:\*\*\s*(.*?)\s*\*\*Owner:\*\*\s*(.*?)\s*\*\*Resolution:\*\*\s*(.*?)\s*$`)
	acceptedRE = regexp.MustCompile(`^accepted by ([^"*]{2,200}?) on (\d{4}-\d{2}-\d{2}): "([^"]+)"\.?$`)
	checkTail  = regexp.MustCompile(`\s\((` + regexp.QuoteMeta(CheckedOwner) + `|` + regexp.QuoteMeta(CheckedList) + `|` + regexp.QuoteMeta(NotChecked) + `)\)$`)
	noneRE     = regexp.MustCompile(`(?i)^[-*+]\s+none\.?$`)
	headingRE  = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*$`)
	sectionFen = regexp.MustCompile("^\\s*(```|~~~)")
)

// Resolution is how a concern stands: "open", "spec_changed" or "accepted" (with who, when, their words, and how the
// name was checked; OwnerCheck is "" for a line written by hand).
type Resolution struct {
	State      string
	By, On     string
	Words      string
	OwnerCheck string
}

// Concern is one statement of a pack the spec says it cannot meet.
type Concern struct {
	StatementID string
	Statement   string
	Why         string
	Owner       string
	Resolution  *Resolution // nil when it cannot be read
	Line        int
}

// Row is one pack's answer: Followed, or Concerns with the concerns under it.
type Row struct {
	Pack     string
	Short    string // the first 12 hex characters of the pack's digest the spec answered
	Answer   string // "followed" or "concerns"
	Line     int
	Concerns []Concern
}

// Answers is a spec's '## Policies' section as rows. Grammar holds its problems of form only; CheckSection compares it
// with the packs.
type Answers struct {
	present bool
	Line    int // the section's heading line; 0 when there is none
	None    bool
	Rows    []Row
	Grammar []Problem
}

// Present reports whether the spec has a '## Policies' section.
func (a Answers) Present() bool { return a.present }

// Problem is one finding about a spec's Policies section.
type Problem struct {
	Severity string `json:"severity"` // "error" or "warning"
	Line     int    `json:"line"`
	Code     string `json:"code"`
	Message  string `json:"message"`
}

// sectionSpan is the 0-based [start, end) of the '## Policies' section, its heading included, outside fences.
func sectionSpan(lines []string) (int, int, bool) {
	start, fenced := -1, false
	for i, line := range lines {
		if sectionFen.MatchString(line) {
			fenced = !fenced
			continue
		}
		if fenced {
			continue
		}
		h := headingRE.FindStringSubmatch(line)
		if h == nil {
			continue
		}
		if start >= 0 && len(h[1]) <= 2 {
			return start, i, true
		}
		if start < 0 && len(h[1]) == 2 && strings.ToLower(strings.TrimSpace(h[2])) == "policies" {
			start = i
		}
	}
	return start, len(lines), start >= 0
}

func resolutionOf(value string) (*Resolution, string) {
	bare := strings.TrimSpace(value)
	switch strings.TrimSpace(strings.TrimRight(bare, ".")) {
	case "open":
		return &Resolution{State: "open"}, ""
	case "spec changed":
		return &Resolution{State: "spec_changed"}, ""
	}
	if m := acceptedRE.FindStringSubmatch(bare); m != nil {
		if _, err := time.Parse("2006-01-02", m[2]); err != nil {
			return nil, fmt.Sprintf("'%s' is not a date (YYYY-MM-DD)", m[2])
		}
		by := strings.TrimSpace(m[1])
		r := &Resolution{State: "accepted", By: by, On: m[2], Words: strings.TrimSpace(m[3])}
		// By keeps the bracketed words, so whoever reads the name reads how it was checked.
		if t := checkTail.FindStringSubmatch(by); t != nil {
			r.OwnerCheck = t[1]
		}
		return r, ""
	}
	return nil, `the resolution is 'open', 'spec changed', or 'accepted by <who> on <YYYY-MM-DD>: "<their words>"'`
}

// ParseSection reads the spec's '## Policies' section.
func ParseSection(text string) Answers {
	lines := splitLines(text)
	start, end, ok := sectionSpan(lines)
	a := Answers{present: ok}
	if !ok {
		return a
	}
	a.Line = start + 1
	problem := func(line int, code, message string) {
		a.Grammar = append(a.Grammar, Problem{Severity: "error", Line: line, Code: code, Message: message})
	}
	current := -1 // index into a.Rows
	for i := start + 1; i < end; i++ {
		line, number := strings.TrimSpace(lines[i]), i+1
		if line == "" {
			continue
		}
		if m := PackRowRE.FindStringSubmatch(line); m != nil {
			answer := "concerns"
			if m[3] == "Followed" {
				answer = "followed"
			}
			if !packIDRE.MatchString(m[1]) {
				problem(number, "policy-format", fmt.Sprintf("'%s' is not a pack ID such as POL-security.", cut(m[1], 60)))
			}
			a.Rows = append(a.Rows, Row{Pack: m[1], Short: m[2], Answer: answer, Line: number, Concerns: []Concern{}})
			current = len(a.Rows) - 1
			continue
		}
		if m := ConcernRE.FindStringSubmatch(line); m != nil {
			ident := m[1]
			if current < 0 {
				problem(number, "policy-format", fmt.Sprintf("The concern on %s must sit under its pack's line ('- **POL-<pack>** (sha256 ...): Concerns.').", ident))
				continue
			}
			row := &a.Rows[current]
			parts := statementIDRE.FindStringSubmatch(ident)
			if parts == nil || "POL-"+parts[1] != row.Pack {
				problem(number, "policy-format", fmt.Sprintf("'%s' is not a statement of %s (%s-NN), the pack it sits under.", cut(ident, 60), row.Pack, row.Pack))
				continue
			}
			if row.Answer == "followed" {
				problem(number, "policy-format", fmt.Sprintf("%s says Followed, so it has no concerns; say Concerns, or take this line out.", row.Pack))
			}
			why := strings.TrimSpace(m[3])
			owner := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(m[4]), "."))
			if strings.TrimSpace(strings.TrimRight(why, ".")) == "" {
				problem(number, "policy-reason", fmt.Sprintf("%s: say in one sentence why this slice cannot meet it.", ident))
			}
			resolution, wrong := resolutionOf(m[5])
			if wrong != "" {
				problem(number, "policy-resolution", fmt.Sprintf("%s: %s.", ident, wrong))
			}
			row.Concerns = append(row.Concerns, Concern{StatementID: ident, Statement: m[2], Why: why, Owner: owner, Resolution: resolution, Line: number})
			if owner == "" {
				problem(number, "policy-owner", fmt.Sprintf("%s: name the pack's owner after **Owner:**.", ident))
			}
			continue
		}
		if noneRE.MatchString(line) {
			a.None = true
			continue
		}
		problem(number, "policy-format", "Each pack is one line, '- **POL-security** (sha256 <first 12 hex characters>): Followed.', or "+
			"'...: Concerns.' followed by one line per concern: '- **POL-security-02**: \"<the statement, exactly>\" **Cannot be met:** "+
			"<one sentence>. **Owner:** <the pack's owner>. **Resolution:** open.'")
	}
	for _, row := range a.Rows {
		if row.Answer == "concerns" && len(row.Concerns) == 0 {
			problem(row.Line, "policy-format", fmt.Sprintf("%s says Concerns but lists none; say Followed, or list each concern under it.", row.Pack))
		}
	}
	if len(a.Rows) > 0 && a.None {
		problem(a.Line, "policy-format", "'## Policies' lists packs, so it cannot also say '- None.'.")
	}
	if len(a.Rows) == 0 && !a.None {
		problem(a.Line, "empty-section", "'## Policies' needs a line for each pack that applies, or '- None.' when none does.")
	}
	return a
}

// SpecWords are the words a topic: pack is matched against: the whole spec except its own Policies section.
func SpecWords(text string) []string {
	lines := splitLines(text)
	if start, end, ok := sectionSpan(lines); ok {
		lines = append(append([]string{}, lines[:start]...), lines[end:]...)
	}
	return adrWords(strings.Join(lines, "\n"))
}

// CheckSection is the findings for a spec's Policies section. Rows are always checked on their own; with the packs
// (nil when they are not known here) every active pack that applies must be answered, quoted and owned exactly. An
// open concern is a warning while the spec is drafted and an error once it is ready.
func CheckSection(a Answers, packs *Packs, words []string, ready bool) []Problem {
	found := append([]Problem{}, a.Grammar...)
	add := func(severity string, line int, code, message string) {
		found = append(found, Problem{Severity: severity, Line: line, Code: code, Message: message})
	}
	seenPacks, seenStatements := map[string]int{}, map[string]int{}
	for _, row := range a.Rows {
		if at, ok := seenPacks[row.Pack]; ok {
			add("error", row.Line, "duplicate-id", fmt.Sprintf("%s is already answered on line %d.", row.Pack, at))
		} else {
			seenPacks[row.Pack] = row.Line
		}
		for _, c := range row.Concerns {
			if at, ok := seenStatements[c.StatementID]; ok {
				add("error", c.Line, "duplicate-id", fmt.Sprintf("%s already has a concern on line %d.", c.StatementID, at))
			} else {
				seenStatements[c.StatementID] = c.Line
			}
			if c.Resolution != nil && c.Resolution.State == "open" {
				severity := "warning"
				if ready {
					severity = "error"
				}
				owner := c.Owner
				if owner == "" {
					owner = "the owner"
				}
				add(severity, c.Line, "policy-concern-open", fmt.Sprintf("%s's concern is open: it waits for %s to accept it "+
					"(policy accept), or for the spec to change so the statement is met. A spec with an open concern is not ready.", c.StatementID, owner))
			}
		}
	}
	if packs == nil {
		return found
	}
	byID := map[string]Pack{}
	for _, p := range packs.Packs {
		byID[p.IDText()] = p
	}
	for _, problem := range packs.Problems {
		add("error", a.Line, "policy-problem", fmt.Sprintf("A policy pack cannot be read, so this spec cannot be checked against it: %s. "+
			"An engineer fixes it by pull request.", problem))
	}
	for _, row := range a.Rows {
		pack, ok := byID[row.Pack]
		if !ok {
			if packIDRE.MatchString(row.Pack) {
				add("error", row.Line, "policy-unknown", fmt.Sprintf("%s is not one of the project's policy packs.", row.Pack))
			}
			continue
		}
		if pack.StatusText() == "retired" {
			add("warning", row.Line, "policy-retired", fmt.Sprintf("%s is retired; take its line out.", row.Pack))
			continue
		}
		if now := short(pack.Digest); row.Short != now {
			add("error", row.Line, "policy-digest", fmt.Sprintf("%s was answered under an older version (sha256 %s); it is now "+
				"sha256 %s. Check the answer still holds against the pack as it is now, then name the new digest.", row.Pack, row.Short, now))
		}
		statements := map[string]string{}
		for _, s := range pack.Statements {
			statements[s.ID] = s.Text
		}
		for _, c := range row.Concerns {
			text, ok := statements[c.StatementID]
			if !ok {
				add("error", c.Line, "policy-unknown", fmt.Sprintf("%s is not a statement of %s.", c.StatementID, row.Pack))
				continue
			}
			if c.Statement != text {
				add("error", c.Line, "policy-quote", fmt.Sprintf("%s is not quoted exactly. It reads: \"%s\"", c.StatementID, text))
			}
			if c.Owner != "" && c.Owner != pack.OwnerText() {
				add("error", c.Line, "policy-owner", fmt.Sprintf("%s: the owner is %s, exactly as the pack names it.", c.StatementID, pack.OwnerText()))
			}
		}
	}
	for _, pack := range packs.Packs {
		if _, answered := seenPacks[pack.IDText()]; pack.StatusText() != "active" || answered {
			continue
		}
		if because := Applies(pack, words, ""); len(because) > 0 {
			where := ""
			if !a.present {
				where = "Missing section '## Policies'. "
			}
			add("error", a.Line, "policy-unanswered", fmt.Sprintf("%s%s applies to this slice (%s) and is not answered: "+
				"say Followed, or list each concern. See references/spec-structure.md.", where, pack.IDText(), strings.Join(because, ", ")))
		}
	}
	return found
}

// Answer is one row of the section as spec.json records it.
type Answer struct {
	Pack     string          `json:"pack"`
	SHA256   string          `json:"sha256"`
	Answer   string          `json:"answer"`
	Concerns []ConcernAnswer `json:"concerns"`
}

// ConcernAnswer is one concern as spec.json records it. By, On, Words and OwnerCheck are there only for an accepted
// concern (0.38.1 wrote owner_check as null for a line written by hand; it is left out here, which every reader takes
// the same way).
type ConcernAnswer struct {
	StatementID string  `json:"statement_id"`
	Statement   string  `json:"statement"`
	Why         *string `json:"why"`
	Owner       *string `json:"owner"`
	Resolution  *string `json:"resolution"`
	By          string  `json:"by,omitempty"`
	On          string  `json:"on,omitempty"`
	Words       string  `json:"words,omitempty"`
	OwnerCheck  string  `json:"owner_check,omitempty"`
}

// Export is the section's rows for spec.json.
func (a Answers) Export() []Answer {
	out := []Answer{}
	for _, row := range a.Rows {
		item := Answer{Pack: row.Pack, SHA256: row.Short, Answer: row.Answer, Concerns: []ConcernAnswer{}}
		for _, c := range row.Concerns {
			ca := ConcernAnswer{StatementID: c.StatementID, Statement: c.Statement, Why: orNil(c.Why), Owner: orNil(c.Owner)}
			if c.Resolution != nil {
				ca.Resolution = &c.Resolution.State
				if c.Resolution.State == "accepted" {
					ca.By, ca.On, ca.Words, ca.OwnerCheck = c.Resolution.By, c.Resolution.On, c.Resolution.Words, c.Resolution.OwnerCheck
				}
			}
			item.Concerns = append(item.Concerns, ca)
		}
		out = append(out, item)
	}
	return out
}

func orNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// OpenConcern is a concern still waiting for its owner, with the pack it belongs to.
type OpenConcern struct {
	Concern
	Pack string
}

// OpenConcerns are the spec's concerns whose resolution is open.
func OpenConcerns(text string) []OpenConcern {
	var open []OpenConcern
	for _, row := range ParseSection(text).Rows {
		for _, c := range row.Concerns {
			if c.Resolution != nil && c.Resolution.State == "open" {
				open = append(open, OpenConcern{Concern: c, Pack: row.Pack})
			}
		}
	}
	return open
}
