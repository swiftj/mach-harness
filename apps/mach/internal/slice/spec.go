// Package slice checks a slice specification (specs/slices/SLICE-NNN-name.md) against MACH's template and grammar:
// its sections and their order, the EARS requirements, the decision matrix (complete, without conflicts, expanded into
// test cases), the scenarios, traceability, and the optional sections a spec has only when they apply (effects on
// shipped behaviour, principles, policies, amendments). It also holds the one parser of '## Effects on shipped
// behaviour', which merge and the current-behaviour view read too.
//
// Analyze is pure: the caller gives the spec's text and everything it is checked against (the other specs, the
// principles, the shipped rules, the policy packs). Only the command (Commands) reads files.
package slice

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"mach/internal/policies"
)

var requiredSections = []string{
	"Summary", "Scope", "Preconditions", "Invariants", "Functional requirements", "Acceptance criteria",
	"Dependencies and permissions", "Assumptions", "Accepted defaults", "Open questions",
}

var requiredSubsections = []struct {
	parent string
	names  []string
}{
	{"Scope", []string{"In scope", "Out of scope"}},
	{"Acceptance criteria", []string{"Decision matrix", "Scenarios"}},
}

// optionalSections are sections a spec has only when they apply, each with the required section it follows.
// Amendments is MACH's record of the decisions a person made in the Factory that amended the spec: a record, never
// requirements, so no ID in it defines or covers anything and its words are not read for placeholders.
var optionalSections = []struct{ name, after string }{
	{"Effects on shipped behaviour", "Acceptance criteria"},
	{"Principles", "Acceptance criteria"},
	{"Policies", "Acceptance criteria"},
	{"Amendments", "Open questions"},
}

var recordSections = []string{"Amendments"}

// SectionOrder is the order every section, required or optional, appears in.
var SectionOrder = func() []string {
	var order []string
	for _, required := range requiredSections {
		order = append(order, required)
		for _, o := range optionalSections {
			if o.after == required {
				order = append(order, o.name)
			}
		}
	}
	return order
}()

const (
	maxCombinations = 4096
	maxMissingShown = 5
)

var (
	filenameRE     = regexp.MustCompile(`^(SLICE-\d{3,})-[a-z0-9]+(?:-[a-z0-9]+)*\.md$`)
	titleRE        = regexp.MustCompile(`^(SLICE-\d{3,}): (\S.*)$`)
	HeadingRE      = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*$`)
	FenceRE        = regexp.MustCompile("^\\s*(```|~~~)")
	BulletRE       = regexp.MustCompile(`^[-*+]\s+(.*)$`)
	invRE          = regexp.MustCompile(`^[-*+]\s+\*\*(INV-\d{2,}):\*\*\s+(\S.*)$`)
	frRE           = regexp.MustCompile(`^[-*+]\s+\*\*(FR-\d{2,}):\*\*\s+(\S.*)$`)
	FieldRE        = regexp.MustCompile(`^[-*+]\s+\*\*([A-Za-z ]+):\*\*\s*(.*)$`)
	labelRE        = regexp.MustCompile(`^\[([^\]]+)\]\s+(\S.*)$`)
	deferredRE     = regexp.MustCompile(`\(Deferred to (SLICE-\d{3,})\)\.?$`)
	pointerLineRE  = regexp.MustCompile(`^\s*[-*+]\s+(.*?)\s*\(Deferred to (SLICE-\d{3,})\)\.?\s*$`)
	failureRE      = regexp.MustCompile(`(?i)\(failure:\s*(FR-\d{2,}(?:\s*,\s*FR-\d{2,})*)\)\.?$`)
	sliceFirstRE   = regexp.MustCompile(`^(SLICE-\d{3,}) \(built and merged first\)\.?$`) // another slice is no outside service that can fail
	defaultIDsRE   = regexp.MustCompile(`\(((?:FR|INV)-\d{2,}(?:\s*,\s*(?:FR|INV)-\d{2,})*)\)\.?$`)
	scenarioRE     = regexp.MustCompile(`^(AC-\d{2,}): (\S.*)$`)
	coversRE       = regexp.MustCompile(`^[-*+]\s+\*\*Covers:\*\*\s*(.*)$`)
	stepRE         = regexp.MustCompile(`^[-*+]\s+\*\*(Given|When|Then|And|But)\*\*\s+(\S.*)$`)
	reqIDRE        = regexp.MustCompile(`^(?:FR|INV)-\d{2,}$`)
	multiActorRE   = regexp.MustCompile(`(?i)\b(?:and|or)\b|[/,&]`)
	parentheticRE  = regexp.MustCompile(`\([^)]*\)`)
	wordRE         = regexp.MustCompile(`[a-z0-9]+`)
	quotedRE       = regexp.MustCompile(`"[^"]*"|“[^”]*”`)
	inlineCodeRE   = regexp.MustCompile("`[^`]*`")
	placeholderRE  = regexp.MustCompile(`<[A-Za-z][^<>\n]*>`) // not one that starts <http:// or <https:// (placeholder)
	markerRE       = regexp.MustCompile(`\b(TBD|TODO|FIXME)\b`)
	followUpRE     = regexp.MustCompile(`(?i)\bFollow up:\s*`)
	absoluteRE     = regexp.MustCompile(`\b(MUST|SHALL|REQUIRED)\b`)
	softRE         = regexp.MustCompile(`\b(SHOULD|MAY|RECOMMENDED|OPTIONAL)\b`)
	nonEARSRE      = regexp.MustCompile(`\b(MUST|SHOULD|MAY|REQUIRED|RECOMMENDED|OPTIONAL)\b`)
	shallRE        = regexp.MustCompile(`\bSHALL\b`)
	normativeRE    = regexp.MustCompile(`(?i)\b(must|should|shall)\b`)
	errorCodeRE    = regexp.MustCompile(`\b[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+\b`)
	statusCodeRE   = regexp.MustCompile(`(?i)\b(?:return|returns|returning|respond|responds|responding)(?:\s+with)?\s+(?:an?\s+)?([1-5]\d\d)\b`)
	sliceMentionRE = regexp.MustCompile(`\bSLICE-\d{3,}\b`)
)

var wordStoplist = map[string]bool{"able": true, "each": true, "from": true, "have": true, "into": true, "only": true, "page": true,
	"slice": true, "that": true, "them": true, "their": true, "this": true, "user": true, "users": true, "when": true, "will": true, "with": true}

var vagueTerms = []string{
	"adequate", "and/or", "appropriate", "appropriately", "as needed", "as necessary", "as soon as possible", "easily", "easy",
	"efficient", "efficiently", "etc", "fast", "flexible", "if possible", "intuitive", "normally", "quickly", "reasonable",
	"robust", "seamless", "seamlessly", "sufficient", "typically", "user-friendly", "usually",
}

var implementationTerms = []string{
	"api", "cache", "cron", "database", "db", "endpoint", "http", "https", "json", "kafka", "microservice", "payload", "redis",
	"schema", "sql", "status code", "ttl",
}

// productTerms are products and vendors a product manager is likely to name in a technical need. Needs only: a spec or
// a principle is held to implementationTerms alone. Unambiguous names only, so a plain word is never refused.
var productTerms = []string{
	"angular", "aws", "azure", "cassandra", "django", "docker", "dynamodb", "elasticsearch", "firebase", "gcp", "golang", "graphql",
	"javascript", "kotlin", "kubernetes", "lambda", "laravel", "mariadb", "mongo", "mongodb", "mysql", "next.js", "nextjs", "node.js",
	"nodejs", "oauth", "postgres", "postgresql", "rabbitmq", "s3", "saml", "snowflake", "sqlite", "supabase", "terraform",
	"typescript", "vercel", "vue",
}

// The five EARS patterns, in the order they are tried.
var earsPatterns = func() []struct {
	name string
	re   *regexp.Regexp
} {
	tail := `the [^,]+? SHALL(?: NOT)? \S.*\.["”]?$`
	return []struct {
		name string
		re   *regexp.Regexp
	}{
		{"event-driven", regexp.MustCompile(`^When \S.*?, ` + tail)},
		{"state-driven", regexp.MustCompile(`^While \S.*?, ` + tail)},
		{"unwanted-behavior", regexp.MustCompile(`^If \S.*?, then ` + tail)},
		{"optional-feature", regexp.MustCompile(`^Where \S.*?, ` + tail)},
		{"ubiquitous", regexp.MustCompile(`^The [^,]+? SHALL(?: NOT)? \S.*\.["”]?$`)},
	}
}()

var patternNames = map[string]string{
	"ubiquitous": "Ubiquitous", "event-driven": "Event-driven", "state-driven": "State-driven",
	"unwanted-behavior": "Unwanted behavior", "optional-feature": "Optional feature",
}

var patternLabelOrder = []string{"ubiquitous", "event-driven", "state-driven", "unwanted-behavior", "optional-feature"}

var earsHints = map[string]string{
	"When":  "Event-driven form: 'When <trigger>, the <system> SHALL <response>.'",
	"While": "State-driven form: 'While <state>, the <system> SHALL <response>.'",
	"If":    "Unwanted-behavior form: 'If <condition>, then the <system> SHALL <response>.'",
	"Where": "Optional-feature form: 'Where <feature is included>, the <system> SHALL <response>.'",
	"The":   "Ubiquitous form: 'The <system> SHALL <response>.'",
}

var stepOrder = map[string]int{"Given": 0, "When": 1, "Then": 2}

// Finding is one thing the validator says about a spec. Rule is the code agents and tests go by.
type Finding struct {
	Severity string `json:"severity"` // "error" or "warning"
	Line     int    `json:"line"`     // 0: about the whole spec
	Rule     string `json:"rule"`
	Message  string `json:"message"`
}

type report struct{ findings []Finding }

func (r *report) error(line int, rule, message string) {
	r.findings = append(r.findings, Finding{"error", line, rule, message})
}

func (r *report) warning(line int, rule, message string) {
	r.findings = append(r.findings, Finding{"warning", line, rule, message})
}

type section struct {
	title    string
	level    int
	line     int
	body     []numbered
	children []*section
}

// Options is what a spec is checked against. A nil list means "not known here", which is not the same as an empty one.
type Options struct {
	// Others are the other specs sharing this ID space, by file name; a text may be "" where only the name is known.
	Others map[string]string
	// Ready also fails the spec while open questions remain.
	Ready bool
	// Principles are the project's product principles; nil: a Principles section is checked on its own and no answer
	// is required.
	Principles []Principle
	// Shipped are the shipped rules; nil: '## Effects on shipped behaviour' is not required. Given, even empty, the
	// section is required.
	Shipped []ShippedRule
	// Pending are rules of slices that have not shipped yet and ship before this one (Product Studio only).
	Pending []ShippedRule
	// Policies are the project's policy packs; nil: a Policies section is checked on its own.
	Policies *policies.Packs
	// Dependencies are the slice IDs this slice depends on, where the caller knows them (Product Studio); nil checks
	// nothing of the kind.
	Dependencies []string
	// Held are the slice IDs an issue on GitHub holds, with the title it holds, where the caller knows them (Product
	// Studio, 0.53.0): an Out of scope item reserving one of them for another feature is said at once.
	Held map[string]string
	// NextFree is the next free slice ID, named when a reservation clashes (Product Studio, 0.53.0); "" names none.
	NextFree string
}

// Model is the spec as read: what `--export` prints, every decision rule expanded into test cases.
type Model struct {
	SliceID               string               `json:"slice_id"`
	Title                 string               `json:"title"`
	Summary               *Summary             `json:"summary,omitzero"`
	InScope               []string             `json:"in_scope"`
	OutOfScope            []Deferred           `json:"out_of_scope"`
	Preconditions         []string             `json:"preconditions"`
	Invariants            []Statement          `json:"invariants"`
	FunctionalRequirement []Requirement        `json:"functional_requirements"`
	DecisionMatrix        *Matrix              `json:"decision_matrix,omitzero"`
	Scenarios             []Scenario           `json:"scenarios"`
	Principles            *[]PrincipleAnswer   `json:"principles,omitzero"`              // only when the spec has the section
	NotAssessed           []NotAssessed        `json:"principles_not_assessed,omitzero"` // only when there is one
	Effects               *[]EffectRow         `json:"effects,omitzero"`                 // only when the spec has the section; [] for 'None.'
	Policies              *[]policies.Answer   `json:"policies,omitzero"`                // only when the spec has the section
	ExternalDependencies  []ExternalDependency `json:"external_dependencies"`
	RequiredPermissions   string               `json:"required_permissions"`
	Assumptions           []string             `json:"assumptions"`
	AcceptedDefaults      []AcceptedDefault    `json:"accepted_defaults"`
	OpenQuestions         []OpenQuestion       `json:"open_questions"`
}

type Summary struct {
	Actor   string `json:"actor,omitzero"`
	Trigger string `json:"trigger,omitzero"`
	Outcome string `json:"outcome,omitzero"`
}

type Deferred struct {
	Feature    string `json:"feature"`
	DeferredTo string `json:"deferred_to"`
}

type Statement struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type Requirement struct {
	ID      string  `json:"id"`
	Pattern *string `json:"pattern"` // the EARS pattern it is written in; null when it matches none
	Text    string  `json:"text"`
}

type Scenario struct {
	ID     *string  `json:"id"` // null when the heading is not 'AC-NN: Title'
	Title  string   `json:"title"`
	Covers []string `json:"covers"`
	Steps  []Step   `json:"steps"`
}

type Step struct {
	Keyword string `json:"keyword"`
	Text    string `json:"text"`
}

type ExternalDependency struct {
	Name                string   `json:"name"`
	FailureRequirements []string `json:"failure_requirements"`
}

type AcceptedDefault struct {
	Default      string   `json:"default"`
	Requirements []string `json:"requirements"`
}

type OpenQuestion struct {
	Question string `json:"question"`
	FollowUp string `json:"follow_up"`
}

// Errors counts the findings that are errors.
func Errors(findings []Finding) int {
	n := 0
	for _, f := range findings {
		if f.Severity == "error" {
			n++
		}
	}
	return n
}

// Validate is Analyze's findings alone.
func Validate(text, fileName string, o Options) []Finding {
	findings, _ := Analyze(text, fileName, o)
	return findings
}

// Analyze checks a spec named fileName (its base name, SLICE-NNN-name.md) and returns its findings, ordered by line
// with errors first, and the spec as read.
func Analyze(text, fileName string, o Options) ([]Finding, *Model) {
	r := &report{}
	all := lines(text)
	root, prose := parse(all, r)
	sections := flatten(root)
	sliceID, title := checkTitle(fileName, sections, r)
	found := checkStructure(sections, r)
	m := &Model{SliceID: sliceID, Title: title}

	names := make([]string, 0, len(o.Others))
	for name := range o.Others {
		names = append(names, name)
	}
	sort.Strings(names)
	otherIDs := map[string]string{}
	for _, name := range names {
		if match := filenameRE.FindStringSubmatch(name); match != nil {
			if _, ok := otherIDs[match[1]]; !ok {
				otherIDs[match[1]] = name
			}
		}
	}
	if other, ok := otherIDs[sliceID]; ok && sliceID != "" {
		r.error(0, "duplicate-slice-id", fmt.Sprintf("%s is already used by %s. Give this spec a slice ID no other spec uses.", sliceID, other))
	}
	reserved := collectReservations(o.Others, names)
	for _, res := range reserved[sliceID] {
		if title != "" && !shareWords(res.feature, title) {
			r.warning(0, "reserved-id", fmt.Sprintf("%s reserved %s for '%s', but this spec is titled '%s'. Confirm this spec is that feature, "+
				"or choose a new ID.", res.spec, sliceID, res.feature, title))
		}
	}

	openQuestions := found["Open questions"]
	skipMarkers := map[int]bool{}
	if openQuestions != nil {
		for _, b := range openQuestions.body {
			skipMarkers[b.n] = true
		}
	}
	records := map[int]bool{}
	for _, name := range recordSections {
		if s := found[name]; s != nil {
			for _, b := range s.body {
				records[b.n] = true
			}
		}
	}
	var readable []numbered
	for _, p := range prose {
		if !records[p.n] {
			readable = append(readable, p)
		}
	}
	checkPlaceholders(readable, skipMarkers, r)

	requirements := map[string]int{}
	var requirementOrder []string
	define := func(id string, line int) {
		if first, ok := requirements[id]; ok {
			r.error(line, "duplicate-id", fmt.Sprintf("%s is already defined on line %d.", id, first))
			return
		}
		requirements[id] = line
		requirementOrder = append(requirementOrder, id)
	}
	var refs []ref
	if s := found["Summary"]; s != nil {
		m.Summary = checkSummary(s, r)
	}
	if s := found["Scope"]; s != nil {
		for _, name := range []string{"In scope", "Out of scope"} {
			if child := subsection(s, name); child != nil {
				requireBullets(child, name, r)
			}
		}
		if in := subsection(s, "In scope"); in != nil {
			m.InScope = bulletTexts(in)
		}
		if out := subsection(s, "Out of scope"); out != nil {
			m.OutOfScope = checkOutOfScope(out, sliceID, otherIDs, reserved, o, r)
		}
	}
	if s := found["Preconditions"]; s != nil {
		requireBullets(s, "Preconditions", r)
		m.Preconditions = bulletTexts(s)
	}
	if s := found["Invariants"]; s != nil {
		m.Invariants = checkInvariants(s, define, r)
	}
	if s := found["Functional requirements"]; s != nil {
		m.FunctionalRequirement = checkFunctional(s, define, r)
	}
	if s := found["Acceptance criteria"]; s != nil {
		if matrix := subsection(s, "Decision matrix"); matrix != nil {
			m.DecisionMatrix = checkMatrix(matrix, &refs, r)
		}
		if scenarios := subsection(s, "Scenarios"); scenarios != nil {
			m.Scenarios = checkScenarios(scenarios, &refs, r)
		}
		checkTraceability(requirements, requirementOrder, refs, r)
	}
	scenarioIDs := map[string]bool{}
	for _, s := range m.Scenarios {
		if s.ID != nil {
			scenarioIDs[*s.ID] = true
		}
	}
	rows, notAssessed := checkPrinciples(found["Principles"], o.Principles, requirements, scenarioIDs, r)
	if rows != nil {
		m.Principles = &rows
	}
	m.NotAssessed = notAssessed
	own := []string{}
	for id := range requirements {
		own = append(own, id)
	}
	if m.DecisionMatrix != nil {
		for _, rule := range m.DecisionMatrix.Rules {
			own = append(own, rule.ID)
		}
	}
	for id := range scenarioIDs {
		own = append(own, id)
	}
	m.Effects = checkEffects(text, o.Shipped, sliceID, own, o.Pending, r)
	m.Policies = checkPolicies(text, o.Policies, o.Ready, r)
	if s := found["Dependencies and permissions"]; s != nil {
		patterns := map[string]*string{}
		for _, fr := range m.FunctionalRequirement {
			patterns[fr.ID] = fr.Pattern
		}
		covered := map[string]bool{}
		for _, sc := range m.Scenarios {
			for _, id := range sc.Covers {
				covered[id] = true
			}
		}
		m.ExternalDependencies, m.RequiredPermissions = checkDependencies(s, patterns, covered, r)
	}
	if s := found["Assumptions"]; s != nil {
		requireBullets(s, "Assumptions", r)
		m.Assumptions = bulletTexts(s)
	}
	if s := found["Accepted defaults"]; s != nil {
		m.AcceptedDefaults = checkAcceptedDefaults(s, requirements, r)
	}
	if openQuestions != nil {
		m.OpenQuestions = checkOpenQuestions(openQuestions, o.Ready, r)
	}
	if o.Dependencies != nil && sliceID != "" {
		checkSliceMentions(all, sliceID, o.Dependencies, r)
	}
	findings := r.findings
	sort.SliceStable(findings, func(i, j int) bool {
		a, b := findings[i], findings[j]
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if (a.Severity == "error") != (b.Severity == "error") {
			return a.Severity == "error"
		}
		return a.Rule < b.Rule
	})
	if findings == nil {
		findings = []Finding{}
	}
	return findings, m
}

// parse reads the spec into its heading tree, and the lines outside code blocks with the section they are in.
func parse(all []string, r *report) (*section, []numbered) {
	root := &section{}
	stack := []*section{root}
	var prose []numbered
	inFence, inComment := false, false
	for i, raw := range all {
		n, line := i+1, trimRight(raw)
		if inComment {
			inComment = !strings.Contains(line, "-->")
			continue
		}
		if !inFence && strings.Contains(line, "<!--") {
			r.error(n, "template-residue", "Remove template comments ('<!-- ... -->') from the finished spec.")
			_, after, _ := strings.Cut(line, "<!--")
			inComment = !strings.Contains(after, "-->")
			continue
		}
		top := stack[len(stack)-1]
		if FenceRE.MatchString(line) {
			inFence = !inFence
			top.body = append(top.body, numbered{n, line})
			continue
		}
		if !inFence {
			if heading := HeadingRE.FindStringSubmatch(line); heading != nil {
				level := len(heading[1])
				for stack[len(stack)-1].level >= level {
					stack = stack[:len(stack)-1]
				}
				s := &section{title: heading[2], level: level, line: n}
				parent := stack[len(stack)-1]
				parent.children = append(parent.children, s)
				stack = append(stack, s)
				continue
			}
		}
		top.body = append(top.body, numbered{n, line})
		if !inFence {
			prose = append(prose, numbered{n, line})
		}
	}
	return root, prose
}

func flatten(s *section) []*section {
	var out []*section
	for _, child := range s.children {
		out = append(out, child)
		out = append(out, flatten(child)...)
	}
	return out
}

// contentLines are the section's own non-blank lines, trimmed.
func contentLines(s *section) []numbered {
	var out []numbered
	for _, b := range s.body {
		if t := strings.TrimSpace(b.text); t != "" {
			out = append(out, numbered{b.n, t})
		}
	}
	return out
}

func bullets(s *section) []numbered {
	var out []numbered
	for _, c := range contentLines(s) {
		if match := BulletRE.FindStringSubmatch(c.text); match != nil {
			out = append(out, numbered{c.n, strings.TrimSpace(match[1])})
		}
	}
	return out
}

func bulletTexts(s *section) []string {
	out := []string{}
	for _, b := range bullets(s) {
		if !IsNone(b.text) {
			out = append(out, b.text)
		}
	}
	return out
}

func subsection(s *section, title string) *section {
	for _, child := range s.children {
		if child.level == s.level+1 && strings.EqualFold(child.title, title) {
			return child
		}
	}
	return nil
}

func stripQuotes(text string) string { return quotedRE.ReplaceAllString(text, `""`) }

func significantWords(text string) map[string]bool {
	out := map[string]bool{}
	for _, w := range wordRE.FindAllString(strings.ToLower(text), -1) {
		if len(w) >= 4 && !wordStoplist[w] {
			out[strings.TrimRight(w, "s")] = true
		}
	}
	return out
}

func shareWords(a, b string) bool {
	words := significantWords(b)
	for w := range significantWords(a) {
		if words[w] {
			return true
		}
	}
	return false
}

func vagueWords(text string) []string {
	found := terms(stripQuotes(text), vagueTerms)
	sort.Strings(found)
	return found
}

func implementationWords(text string) []string {
	bare := stripQuotes(text)
	set := map[string]bool{}
	for _, t := range terms(bare, implementationTerms) {
		set[t] = true
	}
	for _, code := range errorCodeRE.FindAllString(bare, -1) {
		set[code] = true
	}
	for _, match := range statusCodeRE.FindAllStringSubmatch(bare, -1) {
		set["status "+match[1]] = true
	}
	return sortedKeys(set)
}

func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func checkVague(label, text string, line int, r *report) {
	if found := vagueWords(text); len(found) > 0 {
		r.warning(line, "vague-term", fmt.Sprintf("%s uses vague wording (%s). Replace it with a measurable condition or value.",
			label, strings.Join(found, ", ")))
	}
}

func checkImplementation(label, text string, line int, r *report) {
	if found := implementationWords(text); len(found) > 0 {
		r.warning(line, "implementation-detail", fmt.Sprintf("%s mentions implementation detail (%s). Describe the observable behavior; "+
			"engineering chooses the technical design.", label, strings.Join(found, ", ")))
	}
}

func lowercaseNormative(text string) []string {
	set := map[string]bool{}
	for _, match := range normativeRE.FindAllStringSubmatch(text, -1) {
		if match[1] != strings.ToUpper(match[1]) {
			set[strings.ToLower(match[1])] = true
		}
	}
	return sortedKeys(set)
}

func checkTitle(fileName string, sections []*section, r *report) (string, string) {
	nameID := ""
	if match := filenameRE.FindStringSubmatch(fileName); match != nil {
		nameID = match[1]
	} else {
		r.error(0, "filename", fmt.Sprintf("File name '%s' must look like 'SLICE-001-short-name.md': SLICE-, three or more digits, "+
			"a lowercase kebab-case name, and .md.", fileName))
	}
	var titles []*section
	for _, s := range sections {
		if s.level == 1 {
			titles = append(titles, s)
		}
	}
	if len(titles) != 1 {
		line := 1
		if len(titles) > 1 {
			line = titles[1].line
		}
		r.error(line, "title", "The spec must have exactly one '# SLICE-NNN: Title' heading.")
		return nameID, ""
	}
	match := titleRE.FindStringSubmatch(titles[0].title)
	if match == nil {
		r.error(titles[0].line, "title", "The H1 must read '# SLICE-NNN: Title', for example '# SLICE-001: Invite a teammate'.")
		return nameID, ""
	}
	if nameID != "" && match[1] != nameID {
		r.error(titles[0].line, "title", fmt.Sprintf("The H1 ID %s does not match the file name ID %s.", match[1], nameID))
	}
	return match[1], strings.TrimSpace(match[2])
}

func checkStructure(sections []*section, r *report) map[string]*section {
	canonical := map[string]string{}
	for _, name := range SectionOrder {
		canonical[strings.ToLower(name)] = name
	}
	found := map[string]*section{}
	for _, s := range sections {
		if s.level != 2 {
			continue
		}
		name, ok := canonical[strings.ToLower(s.title)]
		switch {
		case !ok:
			r.warning(s.line, "extra-section", fmt.Sprintf("'## %s' is not part of the template; downstream agents may ignore it.", s.title))
		case found[name] != nil:
			r.error(s.line, "duplicate-section", fmt.Sprintf("'## %s' appears more than once.", name))
		default:
			found[name] = s
		}
	}
	for _, name := range requiredSections {
		if found[name] == nil {
			r.error(0, "missing-section", fmt.Sprintf("Missing required section '## %s'.", name))
		}
	}
	var expected []string
	for _, name := range SectionOrder {
		if found[name] != nil {
			expected = append(expected, name)
		}
	}
	actual := append([]string(nil), expected...)
	sort.SliceStable(actual, func(i, j int) bool { return found[actual[i]].line < found[actual[j]].line })
	for i := range expected {
		if expected[i] != actual[i] {
			message := "Sections must appear in this order: " + strings.Join(requiredSections, ", ") + "."
			for _, o := range optionalSections {
				message += fmt.Sprintf(" '%s', when present, follows '%s'.", o.name, o.after)
			}
			r.error(found[actual[i]].line, "section-order", message)
			break
		}
	}
	for _, rs := range requiredSubsections {
		parent := found[rs.parent]
		if parent == nil {
			continue
		}
		var present []int
		for _, name := range rs.names {
			child := subsection(parent, name)
			if child == nil {
				r.error(parent.line, "missing-section", fmt.Sprintf("'## %s' needs a '### %s' subsection.", rs.parent, name))
				continue
			}
			present = append(present, child.line)
		}
		if !sort.IntsAreSorted(present) {
			r.error(parent.line, "section-order", fmt.Sprintf("Subsections of '## %s' must appear in this order: %s.", rs.parent, strings.Join(rs.names, ", ")))
		}
	}
	return found
}

func checkPlaceholders(prose []numbered, skipMarkers map[int]bool, r *report) {
	for _, p := range prose {
		text := inlineCodeRE.ReplaceAllString(p.text, "")
		if placeholder := firstPlaceholder(stripQuotes(text)); placeholder != "" {
			r.error(p.n, "placeholder", fmt.Sprintf("Replace the template placeholder '%s'.", placeholder))
		}
		if marker := markerRE.FindStringSubmatch(text); marker != nil && !skipMarkers[p.n] {
			r.error(p.n, "placeholder", fmt.Sprintf("Resolve '%s', or move the open item to '## Open questions'.", marker[1]))
		}
	}
}

// firstPlaceholder is the first <Something> in text that is not a link (<https://...>); "" when there is none.
func firstPlaceholder(text string) string {
	for _, span := range placeholderRE.FindAllStringIndex(text, -1) {
		found := text[span[0]:span[1]]
		if !strings.HasPrefix(found, "<http://") && !strings.HasPrefix(found, "<https://") {
			return found
		}
	}
	return ""
}

func requireBullets(s *section, label string, r *report) {
	if len(bullets(s)) == 0 {
		r.error(s.line, "empty-section", fmt.Sprintf("'%s' needs at least one bullet. Use '- None.' if it is intentionally empty.", label))
	}
}

type fieldValue struct {
	line  int
	value string
}

func checkFields(s *section, fields []string, rule string, r *report) map[string]fieldValue {
	values := map[string]fieldValue{}
	quoted := make([]string, len(fields))
	for i, f := range fields {
		quoted[i] = fmt.Sprintf("'- **%s:** ...'", f)
	}
	expected := strings.Join(quoted, ", ")
	known := map[string]bool{}
	for _, f := range fields {
		known[f] = true
	}
	for _, c := range contentLines(s) {
		match := FieldRE.FindStringSubmatch(c.text)
		switch {
		case match == nil || !known[match[1]]:
			r.error(c.n, rule, fmt.Sprintf("%s lines must be one of: %s.", s.title, expected))
		case values[match[1]].line != 0:
			r.error(c.n, rule, fmt.Sprintf("'%s' appears more than once in %s.", match[1], s.title))
		default:
			values[match[1]] = fieldValue{c.n, strings.TrimSpace(match[2])}
		}
	}
	for _, f := range fields {
		v, ok := values[f]
		if !ok {
			r.error(s.line, rule, fmt.Sprintf("%s is missing '- **%s:** ...'.", s.title, f))
		} else if v.value == "" {
			r.error(v.line, rule, fmt.Sprintf("'%s' has no value. Write 'None.' if nothing applies.", f))
		}
	}
	return values
}

func checkSummary(s *section, r *report) *Summary {
	values := checkFields(s, []string{"Actor", "Trigger", "Outcome"}, "summary-format", r)
	if actor, ok := values["Actor"]; ok && multiActorRE.MatchString(parentheticRE.ReplaceAllString(actor.value, "")) {
		r.warning(actor.line, "single-actor", "Actor appears to name more than one persona. A slice has exactly one actor; move other roles to a later slice.")
	}
	return &Summary{Actor: values["Actor"].value, Trigger: values["Trigger"].value, Outcome: values["Outcome"].value}
}

type reservation struct{ spec, feature string }

// collectReservations are the IDs other specs reserve for future slices with '(Deferred to SLICE-NNN)'.
func collectReservations(others map[string]string, names []string) map[string][]reservation {
	reserved := map[string][]reservation{}
	for _, name := range names {
		for _, line := range lines(others[name]) {
			if match := pointerLineRE.FindStringSubmatch(line); match != nil {
				reserved[match[2]] = append(reserved[match[2]], reservation{name, strings.TrimSpace(match[1])})
			}
		}
	}
	return reserved
}

func checkOutOfScope(s *section, sliceID string, otherIDs map[string]string, reserved map[string][]reservation, o Options, r *report) []Deferred {
	next := ""
	if o.NextFree != "" {
		next = " The next free number is " + o.NextFree + "."
	}
	deferred := []Deferred{}
	for _, b := range bullets(s) {
		if IsNone(b.text) {
			continue
		}
		match := deferredRE.FindStringSubmatchIndex(b.text)
		feature := ""
		if match != nil {
			feature = strings.TrimSpace(b.text[:match[0]])
		}
		if match == nil || feature == "" {
			r.error(b.n, "deferred-pointer", "Each out-of-scope item must name the feature and end with '(Deferred to SLICE-NNN)', using the ID "+
				"reserved for the future slice.")
			continue
		}
		target := b.text[match[2]:match[3]]
		deferred = append(deferred, Deferred{Feature: feature, DeferredTo: target})
		if target == sliceID {
			r.error(b.n, "deferred-pointer", fmt.Sprintf("An out-of-scope item cannot be deferred to this slice (%s).", sliceID))
		} else if spec, ok := otherIDs[target]; ok {
			r.warning(b.n, "deferred-pointer", fmt.Sprintf("%s already has a spec (%s). Deferred items normally reserve a new ID; keep this pointer "+
				"only if that spec covers the feature.", target, spec))
		} else {
			for _, res := range reserved[target] {
				if !shareWords(feature, res.feature) {
					r.warning(b.n, "reserved-id", fmt.Sprintf("%s is already reserved by %s for '%s'. Point '%s' at a new ID unless both belong in "+
						"the same future slice.", target, res.spec, res.feature, feature)+next)
				}
			}
			if title, ok := o.Held[target]; ok && !shareWords(feature, title) {
				r.warning(b.n, "reserved-id", fmt.Sprintf("%s is already held on GitHub by a slice titled '%s'. Point '%s' at a new ID unless it is "+
					"that slice.", target, title, feature)+next)
			}
		}
	}
	return deferred
}

func checkInvariants(s *section, define func(string, int), r *report) []Statement {
	found := []Statement{}
	for _, c := range contentLines(s) {
		match := invRE.FindStringSubmatch(c.text)
		if match == nil {
			r.error(c.n, "unparsed-line", "Each invariant must be one line: '- **INV-01:** <subject> MUST <boundary>.'")
			continue
		}
		id, statement := match[1], match[2]
		define(id, c.n)
		found = append(found, Statement{id, statement})
		checkAbsolute(id, statement, c.n, r, "Invariants are absolute")
		checkVague(id, statement, c.n, r)
		checkImplementation(id, statement, c.n, r)
	}
	if len(found) == 0 {
		r.error(s.line, "empty-section", "Invariants needs at least one '- **INV-01:** ...' line.")
	}
	return found
}

// checkAbsolute holds an absolute RFC 2119 statement (an invariant, a product principle) to its keywords.
func checkAbsolute(id, statement string, line int, r *report, lead string) {
	bare := stripQuotes(statement)
	if soft := softRE.FindStringSubmatch(bare); soft != nil {
		r.error(line, "inv-keyword", fmt.Sprintf("%s uses '%s'. %s: use MUST, MUST NOT, SHALL, SHALL NOT, or REQUIRED.", id, soft[1], lead))
	} else if !absoluteRE.MatchString(bare) {
		r.error(line, "inv-keyword", fmt.Sprintf("%s has no uppercase RFC 2119 keyword. Use MUST, MUST NOT, SHALL, SHALL NOT, or REQUIRED.", id))
	}
	if lowered := lowercaseNormative(bare); len(lowered) > 0 {
		r.warning(line, "rfc2119-case", fmt.Sprintf("%s uses lowercase '%s', which has no RFC 2119 force. Use uppercase or rephrase.",
			id, strings.Join(lowered, ", ")))
	}
}

// StatementFindings are what a product principle's statement is held to: the invariants' checks (an absolute RFC 2119
// keyword, no lowercase must or shall, no vague wording) and no technology. A technical rule is an ADR, so technology
// is an error here, not the warning it is in a spec.
func StatementFindings(id, statement string) []Finding {
	r := &report{}
	checkAbsolute(id, statement, 0, r, "A principle is absolute")
	checkVague(id, statement, 0, r)
	checkTechnology(id, statement, r, "A principle says what must hold for the people using the product; a technical rule is an architecture decision (ADR).")
	return r.findings
}

func checkTechnology(id, statement string, r *report, advice string) {
	if words := implementationWords(statement); len(words) > 0 {
		r.error(0, "implementation-detail", fmt.Sprintf("%s names technology (%s). %s", id, strings.Join(words, ", "), advice))
	}
}

// NeedFindings is what a technical need's statement is held to: no technology, products and vendors included. A need
// of kind `given` is not checked by its caller: it records a technology someone outside the product already decided.
func NeedFindings(id, statement string) []Finding {
	r := &report{}
	advice := "A technical need says what the product requires, without technology; if someone already decided the technology, record it as a given, with who said it."
	checkTechnology(id, statement, r, advice)
	if products := terms(stripQuotes(statement), productTerms); len(products) > 0 && len(r.findings) == 0 {
		sort.Strings(products)
		r.error(0, "implementation-detail", fmt.Sprintf("%s names technology (%s). %s", id, strings.Join(products, ", "), advice))
	}
	return r.findings
}

func classifyEARS(statement string) string {
	for _, p := range earsPatterns {
		if p.re.MatchString(statement) {
			return p.name
		}
	}
	return ""
}

func checkFunctional(s *section, define func(string, int), r *report) []Requirement {
	found := []Requirement{}
	for _, c := range contentLines(s) {
		match := frRE.FindStringSubmatch(c.text)
		if match == nil {
			r.error(c.n, "unparsed-line", "Each functional requirement must be one line: '- **FR-01:** [Pattern] <EARS statement>'.")
			continue
		}
		id, labeled := match[1], match[2]
		define(id, c.n)
		declared, statement := "", labeled
		if label := labelRE.FindStringSubmatch(labeled); label != nil {
			statement = label[2]
			want := strings.ToLower(strings.TrimSpace(label[1]))
			for key, name := range patternNames {
				if strings.ToLower(name) == want {
					declared = key
				}
			}
			if declared == "" {
				names := make([]string, len(patternLabelOrder))
				for i, key := range patternLabelOrder {
					names[i] = "[" + patternNames[key] + "]"
				}
				r.error(c.n, "ears-label", fmt.Sprintf("%s has an unknown label '[%s]'. Use one of: %s.", id, label[1], strings.Join(names, ", ")))
			}
		} else {
			r.error(c.n, "ears-label", fmt.Sprintf("%s needs a pattern label before the sentence, such as '[Event-driven]'.", id))
		}
		found = append(found, Requirement{ID: id, Text: statement})
		entry := &found[len(found)-1]
		bare := stripQuotes(statement)
		lowered := lowercaseNormative(bare)
		if contains(lowered, "shall") {
			r.error(c.n, "rfc2119-case", fmt.Sprintf("%s: write 'SHALL' in uppercase.", id))
			continue
		}
		if other := nonEARSRE.FindStringSubmatch(bare); other != nil {
			r.error(c.n, "fr-keyword", fmt.Sprintf("%s uses '%s'. Functional requirements use SHALL or SHALL NOT; put MUST rules in Invariants and "+
				"optional behavior in the Where pattern.", id, other[1]))
		}
		switch shalls := len(shallRE.FindAllString(bare, -1)); {
		case shalls == 0:
			r.error(c.n, "ears-atomic", fmt.Sprintf("%s has no SHALL. State exactly one response with SHALL or SHALL NOT.", id))
		case shalls > 1:
			r.error(c.n, "ears-atomic", fmt.Sprintf("%s has %d SHALL clauses. Split it into one requirement per response.", id, shalls))
		default:
			pattern := classifyEARS(statement)
			if pattern == "" {
				first, _, _ := strings.Cut(statement, " ")
				hint, ok := earsHints[strings.TrimRight(first, ",")]
				if !ok {
					hint = "Start with When, While, If, Where, or The."
				}
				r.error(c.n, "ears-pattern", fmt.Sprintf("%s does not match any of the five EARS patterns. %s See references/ears-syntax.md.", id, hint))
			} else {
				entry.Pattern = &pattern
				if declared != "" && declared != pattern {
					r.error(c.n, "ears-label", fmt.Sprintf("%s is labeled [%s] but is written in the %s form. Fix the label or the sentence.",
						id, patternNames[declared], patternNames[pattern]))
				}
			}
		}
		if len(lowered) > 0 {
			r.warning(c.n, "rfc2119-case", fmt.Sprintf("%s uses lowercase '%s', which has no RFC 2119 force. Use uppercase or rephrase.",
				id, strings.Join(lowered, ", ")))
		}
		checkVague(id, statement, c.n, r)
		checkImplementation(id, statement, c.n, r)
	}
	if len(found) == 0 {
		r.error(s.line, "empty-section", "Functional requirements needs at least one '- **FR-01:** ...' line.")
		return found
	}
	for _, fr := range found {
		if fr.Pattern != nil && *fr.Pattern == "unwanted-behavior" {
			return found
		}
	}
	r.warning(s.line, "ears-coverage", "No 'If <condition>, then the <system> SHALL <response>.' requirement. Confirm the slice's rejection and failure paths.")
	return found
}

func contains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

type ref struct {
	id   string
	line int
}

func parseCovers(label, value string, line int, refs *[]ref, r *report) []string {
	var ids []string
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			ids = append(ids, item)
		}
	}
	if len(ids) == 0 {
		r.error(line, "trace-format", fmt.Sprintf("%s: Covers must list at least one FR-NN or INV-NN ID.", label))
	}
	valid := []string{}
	for _, id := range ids {
		if reqIDRE.MatchString(id) {
			*refs = append(*refs, ref{id, line})
			valid = append(valid, id)
		} else {
			r.error(line, "trace-format", fmt.Sprintf("%s: '%s' in Covers is not an FR-NN or INV-NN ID.", label, id))
		}
	}
	return valid
}

func checkSteps(label string, line int, steps []numbered, r *report) {
	if len(steps) == 0 {
		r.error(line, "scenario-steps", label+" has no Given, When, or Then steps.")
		return
	}
	var resolved []numbered
	for _, step := range steps {
		keyword := step.text
		if keyword == "And" || keyword == "But" {
			if len(resolved) == 0 {
				r.error(step.n, "scenario-steps", fmt.Sprintf("%s cannot start with %s; start with Given.", label, keyword))
				return
			}
			keyword = resolved[len(resolved)-1].text
		}
		resolved = append(resolved, numbered{step.n, keyword})
	}
	if resolved[0].text != "Given" {
		r.error(resolved[0].n, "scenario-steps", label+" must start with a Given step.")
	}
	whens, thens := 0, 0
	for _, s := range resolved {
		switch s.text {
		case "When":
			whens++
		case "Then":
			thens++
		}
	}
	if whens != 1 {
		r.error(line, "scenario-steps", fmt.Sprintf("%s has %d When steps. A scenario tests exactly one action; move setup into Given or split the scenario.",
			label, whens))
	}
	if thens == 0 {
		r.error(line, "scenario-steps", label+" needs at least one Then step.")
	}
	for i := 1; i < len(resolved); i++ {
		before, after := resolved[i-1].text, resolved[i].text
		if stepOrder[after] < stepOrder[before] {
			r.error(resolved[i].n, "scenario-steps", fmt.Sprintf("%s: %s cannot follow %s. Keep the order Given, When, Then.", label, after, before))
			break
		}
	}
}

func checkScenarios(s *section, refs *[]ref, r *report) []Scenario {
	for _, b := range bullets(s) {
		r.error(b.n, "scenario-format", "Put each scenario under its own '#### AC-NN: Title' heading.")
	}
	found := []Scenario{}
	ids := map[string]int{}
	for _, child := range s.children {
		if child.level != s.level+1 {
			continue
		}
		title := titleOf(child.title)
		entry := Scenario{Title: child.title, Covers: []string{}, Steps: []Step{}}
		label := "'" + child.title + "'"
		if title != nil {
			label = title[1]
			if first, ok := ids[label]; ok {
				r.error(child.line, "duplicate-id", fmt.Sprintf("%s is already defined on line %d.", label, first))
			} else {
				ids[label] = child.line
			}
			id := title[1]
			entry.ID, entry.Title = &id, title[2]
		} else {
			r.error(child.line, "scenario-format", "Scenario headings must read '#### AC-NN: Title'.")
		}
		coversLines := 0
		var steps []numbered
		for _, c := range contentLines(child) {
			if covers := coversRE.FindStringSubmatch(c.text); covers != nil {
				coversLines++
				entry.Covers = parseCovers(label, covers[1], c.n, refs, r)
				continue
			}
			if step := stepRE.FindStringSubmatch(c.text); step != nil {
				steps = append(steps, numbered{c.n, step[1]})
				entry.Steps = append(entry.Steps, Step{step[1], step[2]})
				checkImplementation(label, step[2], c.n, r)
				continue
			}
			r.error(c.n, "scenario-format", fmt.Sprintf("%s: each line must be '- **Covers:** ...' or a step starting with **Given**, **When**, "+
				"**Then**, **And**, or **But**.", label))
		}
		if coversLines != 1 {
			r.error(child.line, "trace-format", fmt.Sprintf("%s needs exactly one '- **Covers:** FR-NN, INV-NN' line.", label))
		}
		checkSteps(label, child.line, steps, r)
		found = append(found, entry)
	}
	if len(found) == 0 {
		r.error(s.line, "scenario-missing", "Add at least one '#### AC-01: Title' scenario.")
	}
	return found
}

func titleOf(heading string) []string { return scenarioRE.FindStringSubmatch(heading) }

func checkTraceability(requirements map[string]int, order []string, refs []ref, r *report) {
	referenced := map[string]bool{}
	for _, rf := range refs {
		referenced[rf.id] = true
		if _, ok := requirements[rf.id]; !ok {
			r.error(rf.line, "trace-undefined", fmt.Sprintf("%s is referenced but not defined in Invariants or Functional requirements.", rf.id))
		}
	}
	for _, id := range order {
		if !referenced[id] {
			r.error(requirements[id], "trace-uncovered", fmt.Sprintf("%s is not covered by any decision matrix rule or scenario.", id))
		}
	}
}

func checkDependencies(s *section, patterns map[string]*string, covered map[string]bool, r *report) ([]ExternalDependency, string) {
	values := checkFields(s, []string{"External dependencies", "Required permissions"}, "dependencies-format", r)
	deps := []ExternalDependency{}
	permissions := values["Required permissions"].value
	entry, ok := values["External dependencies"]
	if !ok || entry.value == "" || strings.HasPrefix(strings.ToLower(entry.value), "none") {
		return deps, permissions
	}
	for _, part := range strings.Split(entry.value, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if sliceFirstRE.MatchString(part) {
			deps = append(deps, ExternalDependency{Name: strings.TrimRight(part, "."), FailureRequirements: []string{}})
			continue
		}
		match := failureRE.FindStringSubmatchIndex(part)
		name := part
		if match != nil {
			name = strings.TrimRight(strings.TrimSpace(part[:match[0]]), ",")
		}
		if match == nil || name == "" {
			r.error(entry.line, "dependency-failure", fmt.Sprintf("Name the requirement that covers '%s' failing, such as '%s (failure: FR-NN)'. "+
				"Data the slice only reads belongs under Preconditions, not here.", part, strings.TrimRight(part, ".")))
			continue
		}
		var ids []string
		for _, item := range strings.Split(part[match[2]:match[3]], ",") {
			ids = append(ids, strings.ToUpper(strings.TrimSpace(item)))
		}
		for _, id := range ids {
			pattern, known := patterns[id]
			switch {
			case !known:
				r.error(entry.line, "dependency-failure", fmt.Sprintf("%s, named for '%s', is not a functional requirement in this spec.", id, name))
			case pattern != nil && *pattern != "unwanted-behavior":
				r.error(entry.line, "dependency-failure", fmt.Sprintf("%s is not an [Unwanted behavior] requirement, so it cannot describe '%s' failing.", id, name))
			case !covered[id]:
				r.error(entry.line, "dependency-failure", fmt.Sprintf("%s describes '%s' failing, but no scenario covers it. Add a scenario that shows the failure.", id, name))
			}
		}
		deps = append(deps, ExternalDependency{Name: name, FailureRequirements: ids})
	}
	return deps, permissions
}

func checkAcceptedDefaults(s *section, requirements map[string]int, r *report) []AcceptedDefault {
	found := []AcceptedDefault{}
	items := bullets(s)
	if len(items) == 0 {
		r.error(s.line, "empty-section", "Accepted defaults needs at least one bullet. Use '- None.' if the PM accepted none.")
		return found
	}
	for _, b := range items {
		if IsNone(b.text) {
			continue
		}
		match := defaultIDsRE.FindStringSubmatchIndex(b.text)
		value := ""
		if match != nil {
			value = strings.TrimSpace(b.text[:match[0]])
		}
		if match == nil || value == "" {
			r.error(b.n, "defaults-format", "Each accepted default must end with the requirement IDs it produced, such as "+
				"'- Reset links expire 30 minutes after they are sent (INV-02).'")
			continue
		}
		var ids []string
		for _, item := range strings.Split(b.text[match[2]:match[3]], ",") {
			id := strings.TrimSpace(item)
			ids = append(ids, id)
			if _, ok := requirements[id]; !ok {
				r.error(b.n, "defaults-format", fmt.Sprintf("%s is not defined in Invariants or Functional requirements.", id))
			}
		}
		found = append(found, AcceptedDefault{Default: value, Requirements: ids})
	}
	return found
}

func checkOpenQuestions(s *section, ready bool, r *report) []OpenQuestion {
	found := []OpenQuestion{}
	items := bullets(s)
	if len(items) == 0 {
		r.error(s.line, "empty-section", "Open questions needs at least one bullet. Use '- None.' when nothing is open.")
		return found
	}
	var open []numbered
	for _, b := range items {
		if !IsNone(b.text) {
			open = append(open, b)
		}
	}
	for _, b := range open {
		at := followUpRE.FindStringIndex(b.text)
		if at == nil || strings.TrimSpace(b.text[at[1]:]) == "" {
			r.error(b.n, "open-question-format", "Each open question needs a follow-up note: '- <question> Follow up: <who or what can answer it>.'")
			continue
		}
		found = append(found, OpenQuestion{Question: strings.TrimSpace(b.text[:at[0]]), FollowUp: strings.TrimRight(strings.TrimSpace(b.text[at[1]:]), ".")})
	}
	if len(open) > 0 {
		message := fmt.Sprintf("%d open question(s) remain, so the spec is not ready for engineering. Answer them with the PM, then update the spec.", len(open))
		if ready {
			r.error(open[0].n, "open-questions", message)
		} else {
			r.warning(open[0].n, "open-questions", message)
		}
	}
	return found
}

// checkEffects reads '## Effects on shipped behaviour' with ParseEffects and nothing else; every problem it finds is an
// error. With the shipped rules (even none) the section is required and each row must name a rule that shipped and is
// still in force; with none shipped only 'None.' is valid. Without them a present section is checked on its own.
func checkEffects(text string, shipped []ShippedRule, sliceID string, own []string, pending []ShippedRule, r *report) *[]EffectRow {
	parsed := ParseEffects(text)
	var problems []EffectProblem
	for _, p := range parsed.Problems {
		if p.Code != "effects-duplicate" { // checkStructure reports a duplicate section
			problems = append(problems, p)
		}
	}
	if shipped != nil && !parsed.Present {
		count := "No rule has shipped yet, so the section is 'None.'."
		if len(shipped) > 0 {
			count = fmt.Sprintf("%d shipped rule(s) were read.", len(shipped))
		}
		r.error(0, "effects-missing", "Missing section '## Effects on shipped behaviour'. Write 'None.' if this slice changes no shipped behaviour, "+
			"otherwise one table row per shipped rule it touches; silence is never read as no effects. "+count+" See references/spec-structure.md.")
	}
	if parsed.Present {
		against, waiting := shipped, pending
		if shipped == nil { // every named rule is taken as shipped, so only this spec's own side is checked
			against, waiting = []ShippedRule{}, nil
			for _, row := range parsed.Rows {
				against = append(against, ShippedRule{Rule: row.ShippedRule})
			}
		}
		problems = append(problems, CheckEffects(parsed, against, sliceID, own, waiting)...)
	}
	sort.SliceStable(problems, func(i, j int) bool {
		if problems[i].Line != problems[j].Line {
			return problems[i].Line < problems[j].Line
		}
		return problems[i].Code < problems[j].Code
	})
	for _, p := range problems {
		if p.Severity == "warning" {
			r.warning(p.Line, p.Code, p.Message)
		} else {
			r.error(p.Line, p.Code, p.Message)
		}
	}
	if !parsed.Present {
		return nil
	}
	rows := parsed.Rows
	return &rows
}

// notADependency are the sections where naming another slice is no sign of a dependency: a deferred item points at a
// future slice, and the effects name rules already shipped.
var notADependency = map[string]bool{"Out of scope": true, "Effects on shipped behaviour": true, "Amendments": true}

// checkSliceMentions warns, once per slice, where the spec names another slice it does not depend on: the spec may
// rely on that slice's behaviour, and without the dependency it can be built before that slice is merged. Code, the
// title, deferred items and the effects are not read. Never an error.
func checkSliceMentions(all []string, sliceID string, dependencies []string, r *report) {
	declared := map[string]bool{sliceID: true}
	for _, d := range dependencies {
		declared[d] = true
	}
	said := map[string]bool{}
	fenced, skipSection, skipPart, titled := false, false, false, false
	for i, raw := range all {
		n := i + 1
		if FenceRE.MatchString(raw) {
			fenced = !fenced
			continue
		}
		if fenced {
			continue
		}
		if heading := HeadingRE.FindStringSubmatch(raw); heading != nil {
			level, name := len(heading[1]), strings.TrimSpace(heading[2])
			if level == 1 && !titled {
				titled = true
				continue
			}
			if level <= 2 {
				skipSection, skipPart = notADependency[name], false
			} else if level == 3 {
				skipPart = notADependency[name]
			}
			continue
		}
		if skipSection || skipPart || deferredRE.MatchString(strings.TrimSpace(raw)) {
			continue
		}
		for _, other := range sliceMentionRE.FindAllString(inlineCodeRE.ReplaceAllString(raw, ""), -1) {
			if declared[other] || said[other] {
				continue
			}
			said[other] = true
			r.warning(n, "undeclared-slice-dependency", fmt.Sprintf("This spec names %s, which %s does not depend on. If %s relies on what %s does, "+
				"add %s to its dependencies so it is not built before %s is merged.", other, sliceID, sliceID, other, other, other))
		}
	}
}
