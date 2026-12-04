package brief

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"mach/internal/scan"
	"mach/internal/slice"
)

// A brief and a case (Shape, M16 part A), checked against their grammar. Pure: everything from outside is an input
// (the shipped rules, the IDs an earlier revision removed, the brief's model for the case). It checks structure and
// completeness, never scores an idea, and never recommends a verdict. 0.38.1: validate_brief.py.
//
//	# Brief: <title>
//	## Problem / ## Who has it / ## Outcomes / ## Not doing / ## Assumptions / ## Open questions / ## Risks / ## What it touches
//
//	# Case: <title>
//	## As the customer would hear it / ## Hard questions

// Finding is one thing a check says, with the rule tests and agents go by.
type Finding = slice.Finding

var (
	BriefSections = []string{"Problem", "Who has it", "Outcomes", "Not doing", "Assumptions", "Open questions", "Risks", "What it touches"}
	briefRequired = []string{"Problem", "Who has it", "Outcomes", "Assumptions", "What it touches"}
	noneAllowed   = []string{"Not doing", "Assumptions", "Open questions", "Risks"}
	CaseSections  = []string{"As the customer would hear it", "Hard questions"}

	briefTitleRE   = regexp.MustCompile(`^# Brief:[ \t]*(\S.*?)\s*$`)
	caseTitleRE    = regexp.MustCompile(`^# Case:[ \t]*(\S.*?)\s*$`)
	headingRE      = regexp.MustCompile(`^(#{1,6})[ \t]+(.*?)\s*$`)
	outcomeLineRE  = regexp.MustCompile(`^- \*\*(O-[1-9][0-9]{0,3}):\*\*[ \t]+(\S.*?)\s*$`)
	howRE          = regexp.MustCompile(`^  - How we would know:[ \t]*(.*?)\s*$`)
	assumptionRE   = regexp.MustCompile(`^- \*\*(A-[1-9][0-9]{0,3}):\*\*[ \t]+(\S.*?)\s*$`)
	confirmedRE    = regexp.MustCompile(`\(confirmed by ([^()]{1,80}?) on ([0-9]{4}-[0-9]{2}-[0-9]{2})\)$`)
	questionRE     = regexp.MustCompile(`^- \*\*(Q-[1-9][0-9]{0,2}):\*\*[ \t]+(\S.*?)\s*$`)
	answerRE       = regexp.MustCompile(`^  - (Answer|Not answered)(?::[ \t]*(.*?)|\.)\s*$`)
	idLikeRE       = regexp.MustCompile(`^- \*\*[A-Za-z]{1,3}[- ]?[0-9]`)
	itemRE         = regexp.MustCompile(`^- (\S.*?)\s*$`)
	capabilitiesRE = regexp.MustCompile(`^- Capabilities:[ \t]*(.*?)\s*$`)
	shippedRulesRE = regexp.MustCompile(`^- Shipped rules:[ \t]*(.*?)\s*$`)
	capabilityRE   = regexp.MustCompile(`^([^(),]{1,80}?)(?:[ \t]*\((EPIC-[0-9]{3,})\))?$`)
	briefRuleRE    = regexp.MustCompile(`^SLICE-[0-9]{3,}/(?:INV-[0-9]{2,}|FR-[0-9]{2,}|R[0-9]+)$`)
	placeholderRE  = regexp.MustCompile(`<[a-z][^<>]{0,80}>`)
	noneRE         = regexp.MustCompile(`(?i)^\**\s*none\s*\.?\s*\**$`)
	refRE          = regexp.MustCompile(`\b([OA]-[1-9][0-9]{0,3})\b`)
	notWrittenRE   = regexp.MustCompile(`(?i)^(?:not written(?: yet)?|tbd|todo|to do|to be decided|unknown|none|n/a|\?+|-+|…|\.\.\.)\.?$`)
	guessWords     = []string{"we assume", "assume", "assumes", "assumed", "assuming", "presumably", "probably", "we believe", "we think", "surely", "obviously", "everyone knows"}
	measureWords   = []string{"fall", "falls", "fell", "rise", "rises", "drop", "drops", "grow", "grows", "fewer", "more", "less", "under", "over", "at least", "at most", "none",
		"no longer", "every", "each", "all", "percent", "rate", "count", "counted", "number of", "share of", "within", "per", "a week", "a month", "a day", "a quarter",
		"see", "seen", "observe", "observed", "report", "reports", "survey", "complaint", "complaints", "call", "calls", "ticket", "tickets", "time to", "minute", "minutes", "hour", "hours", "day", "days"}
)

const (
	maxCustomerSentences = 6
	lineLimit            = 2000
	assumed              = "(assumed, not confirmed)"
)

type findings struct{ list []Finding }

func (f *findings) error(line int, rule, message string) {
	f.list = append(f.list, Finding{Severity: "error", Line: line, Rule: rule, Message: message})
}

func (f *findings) warning(line int, rule, message string) {
	f.list = append(f.list, Finding{Severity: "warning", Line: line, Rule: rule, Message: message})
}

type numbered struct {
	n    int
	text string
}

type section struct {
	title string
	line  int
	lines []numbered
}

func (s *section) content() []numbered {
	var out []numbered
	for _, l := range s.lines {
		if strings.TrimSpace(l.text) != "" {
			out = append(out, l)
		}
	}
	return out
}

func (s *section) text() string {
	var parts []string
	for _, l := range s.content() {
		parts = append(parts, l.text)
	}
	return strings.Join(parts, "\n")
}

func (s *section) isNone() bool {
	c := s.content()
	return len(c) == 1 && noneRE.MatchString(strings.TrimSpace(c[0].text))
}

func capitalize(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

// split is the title and the '## ' sections, in the grammar's order. Anything else at heading level is refused.
func split(text string, titleRE *regexp.Regexp, known []string, kind string, f *findings) (*string, map[string]*section) {
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"), "\n")
	var title *string
	sections := map[string]*section{}
	var current *section
	var order []string
	for i, line := range lines {
		number := i + 1
		if len([]rune(line)) > lineLimit {
			f.error(number, kind+"-line-length", fmt.Sprintf("Line %d is longer than %d characters. Break it up.", number, lineLimit))
			line = string([]rune(line)[:lineLimit])
		}
		heading := headingRE.FindStringSubmatch(line)
		if title == nil && current == nil {
			if strings.TrimSpace(line) == "" {
				continue
			}
			if m := titleRE.FindStringSubmatch(line); m != nil {
				t := m[1]
				title = &t
				continue
			}
			f.error(number, kind+"-title", fmt.Sprintf("The %s must open with '# %s: <title>' on its first line.", kind, capitalize(kind)))
			empty := ""
			title = &empty
			if heading == nil {
				continue
			}
		}
		if heading != nil {
			name := strings.TrimSpace(heading[2])
			if heading[1] != "##" || !slices.Contains(known, name) {
				var names []string
				for _, s := range known {
					names = append(names, "## "+s)
				}
				f.error(number, kind+"-heading", fmt.Sprintf("'%s' is not a section of the %s. Its sections are: %s.", cutRunes(strings.TrimSpace(line), 80), kind, strings.Join(names, ", ")))
				current = nil
				continue
			}
			if _, dup := sections[name]; dup {
				f.error(number, kind+"-duplicate-section", fmt.Sprintf("## %s appears twice. Keep one.", name))
				current = nil
				continue
			}
			if len(order) > 0 && slices.Index(known, name) < slices.Index(known, order[len(order)-1]) {
				f.error(number, kind+"-section-order", fmt.Sprintf("## %s comes before ## %s in the %s's order.", name, order[len(order)-1], kind))
			}
			current = &section{title: name, line: number}
			sections[name] = current
			order = append(order, name)
			continue
		}
		if current != nil {
			current.lines = append(current.lines, numbered{number, line})
		} else if strings.TrimSpace(line) != "" {
			f.error(number, kind+"-stray-text", fmt.Sprintf("Line %d sits outside any section. Put it under one of the %s's headings.", number, kind))
		}
	}
	if title == nil {
		f.error(0, kind+"-title", fmt.Sprintf("The %s is empty. It opens with '# %s: <title>'.", kind, capitalize(kind)))
	}
	return title, sections
}

func cutRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

type idAt struct {
	id   string
	line int
}

// checkIDs: IDs are unique and, once written in an earlier revision and taken out, never come back for something else.
func checkIDs(found []idAt, removed map[string]bool, f *findings) {
	seen := map[string]int{}
	last := map[string]int{"O": 0, "A": 0, "Q": 0}
	for _, item := range found {
		prefix, digits, _ := strings.Cut(item.id, "-")
		n, _ := strconv.Atoi(digits)
		if line, dup := seen[item.id]; dup {
			rule := "brief-duplicate-id"
			if prefix == "Q" {
				rule = "case-duplicate-id"
			}
			f.error(item.line, rule, fmt.Sprintf("%s is already used on line %d.", item.id, line))
			continue
		}
		seen[item.id] = item.line
		if removed[item.id] {
			f.error(item.line, "brief-id-reused", fmt.Sprintf("%s was taken out of an earlier revision of this brief, so it may not name something new. Give this one the next free number.", item.id))
		}
		if n < last[prefix] {
			rule := "brief-id-order"
			if prefix == "Q" {
				rule = "case-id-order"
			}
			f.warning(item.line, rule, fmt.Sprintf("%s comes after %s-%d. Keep them in order.", item.id, prefix, last[prefix]))
		}
		last[prefix] = max(last[prefix], n)
	}
}

func wordChar(r rune) bool { return r == '_' || r == '-' || unicode.IsLetter(r) || unicode.IsNumber(r) }

// phrases is each of the phrases that stands in the text as words of its own (not inside a longer word or a hyphenated
// one), lower-cased.
func phrases(text string, list []string) []string {
	lower := strings.ToLower(text)
	set := map[string]bool{}
	for _, p := range list {
		for from := 0; ; {
			i := strings.Index(lower[from:], p)
			if i < 0 {
				break
			}
			start, end := from+i, from+i+len(p)
			before, after := ' ', ' '
			if start > 0 {
				before = []rune(lower[:start])[len([]rune(lower[:start]))-1]
			}
			if end < len(lower) {
				after = []rune(lower[end:])[0]
			}
			if !wordChar(before) && !wordChar(after) {
				set[p] = true
				break
			}
			from = start + 1
		}
	}
	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func guesses(text string) []string { return phrases(text, guessWords) }

// measured reports whether a "how we would know" names a measure or an observable change: a number, or a word of one.
func measured(text string) bool {
	return strings.ContainsAny(text, "0123456789%") || len(phrases(text, measureWords)) > 0
}

// TechnologyWords is the technology a text names, as the spec validator finds it (its implementation words).
func TechnologyWords(text string) []string {
	const marker = " names technology ("
	for _, f := range slice.StatementFindings("X", text) {
		if f.Rule != "implementation-detail" {
			continue
		}
		if _, rest, ok := strings.Cut(f.Message, marker); ok {
			if words, _, ok := strings.Cut(rest, "). "); ok {
				return strings.Split(words, ", ")
			}
		}
	}
	return nil
}

func secrets(text, kind string, f *findings) {
	for i, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if kinds := scan.InText(cutRunes(line, lineLimit)); len(kinds) > 0 { // the kinds only, never the value
			f.error(i+1, kind+"-secret", fmt.Sprintf("Line %d holds text shaped like a secret (%s). Take it out; the %s is shared.", i+1, strings.Join(kinds, ", "), kind))
		}
	}
}

func placeholders(s *section, kind string, f *findings) {
	for _, l := range s.content() {
		if m := placeholderRE.FindString(l.text); m != "" {
			f.error(l.n, kind+"-placeholder", fmt.Sprintf("Line %d still holds a template placeholder (%s). Write it in your own words.", l.n, m))
		}
	}
}

func technology(label, text string, line int, f *findings, isError bool) {
	words := TechnologyWords(text)
	if len(words) == 0 {
		return
	}
	sort.Strings(words)
	message := fmt.Sprintf("%s names technology (%s). A brief says what will be true for people; how it is built is a decision for engineering (an ADR).",
		label, strings.Join(words, ", "))
	if isError {
		f.error(line, "brief-technology", message)
	} else {
		f.warning(line, "brief-technology", message)
	}
}

// BriefModel is a brief as read.
type BriefModel struct {
	Title         *string           `json:"title"`
	Problem       *string           `json:"problem"`
	WhoHasIt      *string           `json:"who_has_it"`
	Outcomes      []BriefOutcome    `json:"outcomes"`
	NotDoing      *string           `json:"not_doing"`
	Assumptions   []BriefAssumption `json:"assumptions"`
	OpenQuestions []string          `json:"open_questions"`
	Risks         *string           `json:"risks"`
	Touches       Touches           `json:"touches"`
	Sections      []string          `json:"sections"`
}

// BriefOutcome is one outcome: what will be true, and how we would know.
type BriefOutcome struct {
	ID             string  `json:"id"`
	Text           string  `json:"text"`
	HowWeWouldKnow *string `json:"how_we_would_know"`
	Line           int     `json:"line"`
}

// BriefAssumption is one assumption and its state: assumed, or confirmed by someone on a day.
type BriefAssumption struct {
	ID          string  `json:"id"`
	Text        *string `json:"text"`
	State       *string `json:"state"`
	ConfirmedBy *string `json:"confirmed_by"`
	ConfirmedOn *string `json:"confirmed_on"`
	Line        int     `json:"line"`
}

// Touches is what an idea touches: capabilities (with their epic when named) and shipped rules.
type Touches struct {
	Capabilities []Capability `json:"capabilities"`
	ShippedRules []string     `json:"shipped_rules"`
}

// Capability is one capability an idea touches.
type Capability struct {
	Name   string  `json:"name"`
	EpicID *string `json:"epic_id"`
}

// ShippedRuleState is a shipped rule as the current-behaviour view lists it, for the brief's check.
type ShippedRuleState struct {
	Rule    string
	InForce bool
}

type outcomeAt struct {
	BriefOutcome
	howLine int
}

func parseOutcomes(s *section, f *findings) []outcomeAt {
	var outcomes []outcomeAt
	var current *outcomeAt
	for _, l := range s.content() {
		if m := outcomeLineRE.FindStringSubmatch(l.text); m != nil {
			outcomes = append(outcomes, outcomeAt{BriefOutcome: BriefOutcome{ID: m[1], Text: m[2], Line: l.n}})
			current = &outcomes[len(outcomes)-1]
		} else if how := howRE.FindStringSubmatch(l.text); how != nil && current != nil {
			if current.howLine != 0 {
				f.error(l.n, "brief-outcome-line", fmt.Sprintf("%s has two 'How we would know' lines. Keep one.", current.ID))
				continue
			}
			h := how[1]
			current.HowWeWouldKnow, current.howLine = &h, l.n
		} else if idLikeRE.MatchString(l.text) {
			f.error(l.n, "brief-malformed-id", fmt.Sprintf("Line %d does not name an outcome as '- **O-1:** <what will be true>'.", l.n))
			current = nil
		} else {
			f.error(l.n, "brief-outcome-line", "Each outcome is one line, '- **O-1:** <what will be true>', followed by '  - How we would know: <a measure or an observable change>'.")
		}
	}
	if len(outcomes) == 0 {
		f.error(s.line, "brief-empty-section", "## Outcomes needs at least one '- **O-1:** ...' line.")
	}
	for i := range outcomes {
		item := &outcomes[i]
		if item.HowWeWouldKnow != nil && *item.HowWeWouldKnow != "" && notWrittenRE.MatchString(strings.TrimSpace(*item.HowWeWouldKnow)) {
			item.HowWeWouldKnow = nil
		}
		switch {
		case item.HowWeWouldKnow == nil || *item.HowWeWouldKnow == "":
			line := item.howLine
			if line == 0 {
				line = item.Line
			}
			f.error(line, "brief-outcome-how", fmt.Sprintf("%s has no way to know it happened. Say what you would see or count.", item.ID))
		case !measured(*item.HowWeWouldKnow):
			f.warning(item.howLine, "brief-how-vague", fmt.Sprintf("%s's 'how we would know' names no measure or observable change. Say what you would count or see.", item.ID))
		}
		technology(item.ID, item.Text, item.Line, f, true)
		if item.HowWeWouldKnow != nil && *item.HowWeWouldKnow != "" {
			technology(item.ID+"'s 'how we would know'", *item.HowWeWouldKnow, item.howLine, f, false)
		}
	}
	return outcomes
}

func parseAssumptions(s *section, f *findings) []BriefAssumption {
	if s.isNone() {
		return []BriefAssumption{}
	}
	found := []BriefAssumption{}
	for _, l := range s.content() {
		m := assumptionRE.FindStringSubmatch(l.text)
		if m == nil {
			if idLikeRE.MatchString(l.text) {
				f.error(l.n, "brief-malformed-id", fmt.Sprintf("Line %d does not name an assumption as '- **A-1:** <statement> (assumed, not confirmed)'.", l.n))
			} else {
				f.error(l.n, "brief-assumption-line", "Each assumption is one line, '- **A-1:** <statement> (assumed, not confirmed)' or '(confirmed by <who> on <YYYY-MM-DD>)'.")
			}
			continue
		}
		id, rest := m[1], m[2]
		item := BriefAssumption{ID: id, Line: l.n}
		var textOf string
		if strings.HasSuffix(rest, assumed) {
			textOf = strings.TrimSpace(strings.TrimSuffix(rest, assumed))
			state := "assumed"
			item.State = &state
		} else if c := confirmedRE.FindStringSubmatchIndex(rest); c != nil {
			textOf = strings.TrimSpace(rest[:c[0]])
			state, by, on := "confirmed", strings.TrimSpace(rest[c[2]:c[3]]), rest[c[4]:c[5]]
			item.State, item.ConfirmedBy, item.ConfirmedOn = &state, &by, &on
		} else {
			textOf = rest
			f.error(l.n, "brief-assumption-state", fmt.Sprintf("%s has no state. End it with '(assumed, not confirmed)', or '(confirmed by <who> on <YYYY-MM-DD>)' once someone has confirmed it.", id))
		}
		item.Text = &textOf
		if textOf == "" {
			f.error(l.n, "brief-assumption-line", id+" states nothing.")
		}
		found = append(found, item)
	}
	if len(found) == 0 {
		f.error(s.line, "brief-empty-section", "## Assumptions lists each assumption as '- **A-1:** ...', or says 'None.'.")
	}
	return found
}

func parseTouches(s *section, shipped []ShippedRuleState, f *findings) Touches {
	touches := Touches{Capabilities: []Capability{}, ShippedRules: []string{}}
	capsLine, rulesLine := 0, 0
	for _, l := range s.content() {
		caps, rulesM := capabilitiesRE.FindStringSubmatch(l.text), shippedRulesRE.FindStringSubmatch(l.text)
		switch {
		case caps != nil:
			if capsLine != 0 {
				f.error(l.n, "brief-touches-line", "'- Capabilities:' appears twice. Keep one line.")
				continue
			}
			capsLine = l.n
			for _, part := range strings.Split(caps[1], ",") {
				part = strings.TrimSpace(part)
				if part == "" {
					continue
				}
				m := capabilityRE.FindStringSubmatch(part)
				if m == nil || noneRE.MatchString(part) {
					f.error(l.n, "brief-capability", fmt.Sprintf("'%s' is not a capability's name, optionally followed by its epic, as 'Lending (EPIC-001)'.", cutRunes(part, 60)))
					continue
				}
				c := Capability{Name: strings.TrimSpace(m[1])}
				if m[2] != "" {
					e := m[2]
					c.EpicID = &e
				}
				touches.Capabilities = append(touches.Capabilities, c)
			}
		case rulesM != nil:
			if rulesLine != 0 {
				f.error(l.n, "brief-touches-line", "'- Shipped rules:' appears twice. Keep one line.")
				continue
			}
			rulesLine = l.n
			value := strings.TrimSpace(rulesM[1])
			if noneRE.MatchString(value) {
				continue
			}
			for _, rule := range strings.Split(value, ",") {
				rule = strings.TrimSpace(rule)
				switch {
				case !briefRuleRE.MatchString(rule):
					f.error(l.n, "brief-malformed-id", fmt.Sprintf("'%s' is not a shipped rule's ID, such as SLICE-004/FR-02.", cutRunes(rule, 60)))
				case slices.Contains(touches.ShippedRules, rule):
					f.warning(l.n, "brief-duplicate-rule", rule+" is listed twice.")
				default:
					touches.ShippedRules = append(touches.ShippedRules, rule)
					if shipped != nil {
						i := slices.IndexFunc(shipped, func(r ShippedRuleState) bool { return r.Rule == rule })
						if i < 0 {
							f.error(l.n, "brief-rule-not-shipped", rule+" is not in any shipped spec on the integration branch.")
						} else if !shipped[i].InForce {
							f.error(l.n, "brief-rule-not-in-force", rule+" has shipped but is no longer in force: a later slice changed it.")
						}
					}
				}
			}
		default:
			f.error(l.n, "brief-touches-line", "## What it touches holds two lines: '- Capabilities: <names>' and '- Shipped rules: <SLICE-NNN/FR-NN, ...>' (or 'None.').")
		}
	}
	if capsLine == 0 || len(touches.Capabilities) == 0 {
		line := capsLine
		if line == 0 {
			line = s.line
		}
		f.error(line, "brief-capability", "Name at least one capability the idea touches: '- Capabilities: <names>'.")
	}
	if rulesLine == 0 {
		f.error(s.line, "brief-touches-line", "Say which shipped rules it touches: '- Shipped rules: SLICE-NNN/FR-NN, ...', or 'None.'.")
	}
	return touches
}

func listItems(s *section, kind string, f *findings) []string {
	if s == nil || s.isNone() {
		return []string{}
	}
	items := []string{}
	for _, l := range s.content() {
		if m := itemRE.FindStringSubmatch(l.text); m != nil {
			items = append(items, m[1])
		} else if strings.HasPrefix(l.text, "  ") && len(items) > 0 {
			items[len(items)-1] += " " + strings.TrimSpace(l.text)
		} else {
			f.error(l.n, kind+"-list-line", fmt.Sprintf("## %s is a list: one '- ' line each, or 'None.'.", s.title))
		}
	}
	return items
}

func strp(s string) *string { return &s }

// Analyze checks a brief. shipped is the shipped rules as the current-behaviour view lists them; nil skips the
// shipped-rule check. removed are the O-N and A-N IDs an earlier revision held, which this one may not reuse.
func Analyze(text string, shipped []ShippedRuleState, removed []string) ([]Finding, BriefModel) {
	f := &findings{}
	title, sections := split(text, briefTitleRE, BriefSections, "brief", f)
	for _, name := range briefRequired {
		if sections[name] == nil {
			f.error(0, "brief-missing-section", fmt.Sprintf("## %s is missing. Every brief has it.", name))
		}
	}
	for _, name := range BriefSections {
		s := sections[name]
		if s == nil {
			continue
		}
		if len(s.content()) == 0 {
			extra := ""
			if slices.Contains(noneAllowed, name) {
				extra = " Write 'None.' if there is nothing to say."
			}
			f.error(s.line, "brief-empty-section", fmt.Sprintf("## %s is empty.%s", name, extra))
		} else if s.isNone() && !slices.Contains(noneAllowed, name) {
			f.error(s.line, "brief-empty-section", fmt.Sprintf("## %s cannot be 'None.'. Every brief says it.", name))
		}
		placeholders(s, "brief", f)
	}
	var outcomes []outcomeAt
	if s := sections["Outcomes"]; s != nil && len(s.content()) > 0 {
		outcomes = parseOutcomes(s, f)
	}
	assumptions := []BriefAssumption{}
	if s := sections["Assumptions"]; s != nil && len(s.content()) > 0 {
		assumptions = parseAssumptions(s, f)
	}
	touches := Touches{Capabilities: []Capability{}, ShippedRules: []string{}}
	if s := sections["What it touches"]; s != nil && len(s.content()) > 0 {
		touches = parseTouches(s, shipped, f)
	}
	questions := listItems(sections["Open questions"], "brief", f)
	for _, q := range questions {
		f.warning(sections["Open questions"].line, "brief-open-question", "An open question is still open: "+cutRunes(q, 120))
	}
	var ids []idAt
	for _, o := range outcomes {
		ids = append(ids, idAt{o.ID, o.Line})
	}
	for _, a := range assumptions {
		ids = append(ids, idAt{a.ID, a.Line})
	}
	removedSet := map[string]bool{}
	for _, r := range removed {
		removedSet[r] = true
	}
	checkIDs(ids, removedSet, f)
	var proseNames []string
	for _, name := range []string{"Problem", "Who has it", "Not doing", "Risks"} {
		if s := sections[name]; s != nil && !s.isNone() {
			proseNames = append(proseNames, name)
			technology("## "+name, s.text(), s.line, f, false)
		}
	}
	stated := append([]string{}, proseNames...)
	if sections["Outcomes"] != nil {
		stated = append(stated, "Outcomes")
	}
	for _, name := range stated {
		for _, l := range sections[name].content() {
			if words := guesses(l.text); len(words) > 0 {
				f.warning(l.n, "brief-hidden-assumption", fmt.Sprintf("Line %d in ## %s reads as an assumption (%s). List it under ## Assumptions with its state.", l.n, name, strings.Join(words, ", ")))
			}
		}
	}
	for _, a := range assumptions {
		t := ""
		if a.Text != nil {
			t = strings.ToLower(strings.TrimRight(strings.TrimSpace(*a.Text), "."))
		}
		if len([]rune(t)) < 12 {
			continue
		}
		for _, name := range stated {
			if strings.Contains(strings.ToLower(sections[name].text()), t) {
				f.warning(sections[name].line, "brief-hidden-assumption", fmt.Sprintf("%s is stated as a fact in ## %s. Keep it an assumption there.", a.ID, name))
			}
		}
	}
	secrets(text, "brief", f)
	model := BriefModel{Assumptions: assumptions, OpenQuestions: questions, Touches: touches, Outcomes: []BriefOutcome{}, Sections: []string{}}
	if title != nil && *title != "" {
		model.Title = title
	}
	textOf := func(name string, noneIsNil bool) *string {
		s := sections[name]
		if s == nil || (noneIsNil && s.isNone()) {
			return nil
		}
		return strp(s.text())
	}
	model.Problem, model.WhoHasIt = textOf("Problem", false), textOf("Who has it", false)
	model.NotDoing, model.Risks = textOf("Not doing", true), textOf("Risks", true)
	for _, o := range outcomes {
		model.Outcomes = append(model.Outcomes, o.BriefOutcome)
	}
	for _, name := range BriefSections {
		if sections[name] != nil {
			model.Sections = append(model.Sections, name)
		}
	}
	return f.list, model
}

// CaseModel is a case as read.
type CaseModel struct {
	Title             *string        `json:"title"`
	Customer          *string        `json:"customer"`
	CustomerSentences int            `json:"customer_sentences"`
	Questions         []CaseQuestion `json:"questions"`
	Answered          int            `json:"answered"`
	NotAnswered       int            `json:"not_answered"`
	Open              int            `json:"open"`
}

// CaseQuestion is one hard question and its answer: answered, not answered on purpose, or still open (state nil).
type CaseQuestion struct {
	ID       string  `json:"id"`
	Question string  `json:"question"`
	State    *string `json:"state"`
	Answer   *string `json:"answer"`
	Line     int     `json:"line"`
}

// sentenceEnds counts the sentence ends in a text: . ! or ?, closing quotes or brackets after it, then a space or the end.
func sentenceEnds(text string) int {
	r := []rune(text)
	count := 0
	for i := 0; i < len(r); i++ {
		if r[i] != '.' && r[i] != '!' && r[i] != '?' {
			continue
		}
		j := i + 1
		for j < len(r) && strings.ContainsRune("\"”’)", r[j]) {
			j++
		}
		if j == len(r) || unicode.IsSpace(r[j]) {
			count++
			i = j - 1
		}
	}
	return count
}

// AnalyzeCase checks a case. brief is the brief's model, so a question that names an outcome or assumption the brief
// does not hold is caught; nil skips that.
func AnalyzeCase(text string, brief *BriefModel) ([]Finding, CaseModel) {
	f := &findings{}
	title, sections := split(text, caseTitleRE, CaseSections, "case", f)
	for _, name := range CaseSections {
		if sections[name] == nil {
			f.error(0, "case-missing-section", fmt.Sprintf("## %s is missing. Every case has it.", name))
		}
	}
	customer := sections["As the customer would hear it"]
	sentences := 0
	said := ""
	if customer != nil {
		placeholders(customer, "case", f)
		var parts []string
		for _, l := range customer.content() {
			parts = append(parts, strings.TrimSpace(l.text))
		}
		said = strings.Join(parts, " ")
		sentences = sentenceEnds(said)
		switch {
		case said == "" || noneRE.MatchString(said):
			f.error(customer.line, "case-sentences", "Say the case in a few sentences, as the customer would hear it.")
		case sentences == 0:
			f.error(customer.line, "case-sentences", "The case as the customer would hear it is not written as sentences. End each with a full stop.")
		case sentences > maxCustomerSentences:
			f.error(customer.line, "case-sentences", fmt.Sprintf("The case as the customer would hear it runs to %d sentences. Say it in at most %d.", sentences, maxCustomerSentences))
		}
		if said != "" {
			if words := TechnologyWords(said); len(words) > 0 {
				sort.Strings(words)
				f.warning(customer.line, "case-technology", fmt.Sprintf("The case names technology (%s). Say it as the customer would hear it.", strings.Join(words, ", ")))
			}
		}
	}
	questions := []CaseQuestion{}
	if hard := sections["Hard questions"]; hard != nil {
		placeholders(hard, "case", f)
		current := -1
		for _, l := range hard.content() {
			asked, answer := questionRE.FindStringSubmatch(l.text), answerRE.FindStringSubmatch(l.text)
			switch {
			case asked != nil:
				questions = append(questions, CaseQuestion{ID: asked[1], Question: asked[2], Line: l.n})
				current = len(questions) - 1
			case answer != nil && current >= 0:
				q := &questions[current]
				if q.State != nil {
					f.error(l.n, "case-answer-line", q.ID+" has two answers. Keep one.")
					continue
				}
				state := "answered"
				if answer[1] != "Answer" {
					state = "not_answered"
				}
				value := strings.TrimSpace(answer[2])
				if state == "answered" && value == "" {
					f.error(l.n, "case-unanswered", q.ID+"'s answer is empty. Answer it, or mark it '  - Not answered: <why>'.")
				}
				q.State = &state
				if value != "" {
					q.Answer = &value
				}
			case idLikeRE.MatchString(l.text):
				f.error(l.n, "case-malformed-id", fmt.Sprintf("Line %d does not name a question as '- **Q-1:** <question>'.", l.n))
				current = -1
			default:
				f.error(l.n, "case-question-line", "Each hard question is '- **Q-1:** <question>', followed by '  - Answer: <answer>' or '  - Not answered: <why>'.")
			}
		}
		if len(questions) == 0 {
			f.error(hard.line, "case-empty-section", "## Hard questions needs at least one '- **Q-1:** ...' with its answer.")
		}
		var ids []idAt
		for _, q := range questions {
			if q.State == nil {
				f.error(q.Line, "case-unanswered", q.ID+" is not answered yet. Answer it, or mark it '  - Not answered: <why>' on purpose.")
			}
			ids = append(ids, idAt{q.ID, q.Line})
		}
		checkIDs(ids, nil, f)
		if brief != nil {
			known := map[string]bool{}
			for _, o := range brief.Outcomes {
				known[o.ID] = true
			}
			for _, a := range brief.Assumptions {
				known[a.ID] = true
			}
			for _, q := range questions {
				body := q.Question
				if q.Answer != nil {
					body += " " + *q.Answer
				}
				var refs []string
				for _, m := range refRE.FindAllStringSubmatch(body, -1) {
					if !known[m[1]] && !slices.Contains(refs, m[1]) {
						refs = append(refs, m[1])
					}
				}
				sort.Strings(refs)
				for _, ref := range refs {
					f.warning(q.Line, "case-unknown-id", fmt.Sprintf("%s names %s, which the brief does not hold.", q.ID, ref))
				}
			}
		}
	}
	secrets(text, "case", f)
	model := CaseModel{CustomerSentences: sentences, Questions: questions}
	if title != nil && *title != "" {
		model.Title = title
	}
	if customer != nil && said != "" {
		model.Customer = &said
	}
	for _, q := range questions {
		switch {
		case q.State == nil:
			model.Open++
		case *q.State == "answered":
			model.Answered++
		default:
			model.NotAnswered++
		}
	}
	return f.list, model
}
