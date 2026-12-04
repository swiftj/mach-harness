package brief

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mach/internal/adr"
	"mach/internal/policies"
	"mach/internal/slice"
	"mach/internal/store"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/handoff"
	"mach/internal/work"
)

// What a slice is checked against, and the check itself (0.38.1: studio.py Studio.analyze and check_slice).

// shipped is the shipped rules at the integration branch's local head, read once per command.
func (e *env) shipped() work.Shipped {
	if e.n.Shipped == nil {
		return work.Shipped{Rules: []slice.ShippedRule{}, InForce: []work.InForceRule{},
			Notes: []string{"The shipped rules were not read: this program does not read the integration branch's specs here yet."}}
	}
	found := e.n.Shipped(e.c, e.c.Project)
	if found.Rules == nil {
		found.Rules = []slice.ShippedRule{}
	}
	if found.Notes == nil {
		found.Notes = []string{}
	}
	return found
}

// shippedIDs are the shipped rules' IDs (SLICE-NNN/ID).
func (e *env) shippedIDs() []string {
	var ids []string
	for _, r := range e.shipped().Rules {
		ids = append(ids, r.Rule)
	}
	return ids
}

// policyListing is the policy packs on the product manager's checkout (committed files). Reads only; a listing that
// cannot be read is an empty one with the problem.
func (e *env) policyListing() policies.Listing {
	found, err := policies.Read(e.c, e.c.Project, e.config().Policies, "")
	if err != nil {
		return policies.Listing{Dir: e.config().Policies.Dir, Packs: []policies.Pack{}, Problems: []string{err.Error()}}
	}
	return found
}

// principlesForCheck is what the spec validator is given: the principles, or nil for a project that has none.
func (e *env) principlesForCheck() ([]slice.Principle, error) {
	items, err := e.m.ReadPrinciples()
	if err != nil || len(items) == 0 {
		return nil, err
	}
	out := make([]slice.Principle, len(items))
	for i, p := range items {
		out[i] = slice.Principle{ID: p.ID, Statement: p.Statement, Status: p.Status, Revision: p.Revision}
	}
	return out, nil
}

// others are the other specs sharing the slice ID space: the project's own, every ticket's working copy's, and the
// draft's. A slice this workspace handed over (marked ready or taken, reopened or not) is one slice on both sides of the
// hand-off, whatever its file is called on each: a spec across the hand-off under a handed-over ID is that same slice,
// never a duplicate. Every other file with the spec's ID is another slice, and so a duplicate (0.38.1:
// cell.specs_sharing_ids with handoff.handed_over).
func (e *env) others(spec string) map[string]string {
	twins := handoff.LoadLedger(e.m.Home).HandedOver()
	draft := e.m.SpecsDir()
	inDraft := samePath(filepath.Dir(spec), draft)
	folders := []string{filepath.Join(e.m.Project, "specs", "slices"), draft}
	tickets, _ := filepath.Glob(filepath.Join(store.In(e.m.Project).Tickets(), "*", "repo", "specs", "slices")) // a ticket's working copy is its folder's repo
	slices.Sort(tickets)
	var near, across []string
	for _, folder := range append(folders, tickets...) {
		if info, err := os.Stat(folder); err != nil || !info.IsDir() || samePath(folder, filepath.Dir(spec)) {
			continue
		}
		if samePath(folder, draft) != inDraft {
			across = append(across, folder)
		} else {
			near = append(near, folder)
		}
	}
	found := slice.SiblingSpecs(spec, near)
	for _, folder := range across {
		paths, _ := filepath.Glob(filepath.Join(folder, "SLICE-*.md"))
		slices.Sort(paths)
		for _, path := range paths {
			name := filepath.Base(path)
			if _, seen := found[name]; seen || name == filepath.Base(spec) {
				continue
			}
			if m := product.SpecNameRE.FindStringSubmatch(name); m != nil && slices.Contains(twins, m[1]) {
				continue
			}
			data, _ := os.ReadFile(path)
			found[name] = strings.TrimPrefix(string(data), "\ufeff")
		}
	}
	return found
}

func samePath(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}

// analyze is the spec validator with every folder that shares the slice ID space, the project's principles, the shipped
// rules (so '## Effects on shipped behaviour' is always required), the policy packs, the rules of slices that ship
// first, and the slice's dependencies.
func (e *env) analyze(spec string, ready bool) ([]slice.Finding, *slice.Model, string, error) {
	data, err := os.ReadFile(spec)
	if err != nil {
		return nil, nil, "", fmt.Errorf("reading the spec %s: %w", spec, err)
	}
	text := strings.TrimPrefix(string(data), "\ufeff")
	principles, err := e.principlesForCheck()
	if err != nil {
		return nil, nil, "", err
	}
	name := filepath.Base(spec)
	o := slice.Options{Others: e.others(spec), Ready: ready, Principles: principles, Shipped: e.shipped().Rules,
		Policies: policies.ForValidator(e.policyListing())}
	if m := product.SpecNameRE.FindStringSubmatch(name); m != nil && filepath.Dir(spec) == e.m.SpecsDir() {
		if s, err := e.m.ReadSlice(m[1]); err == nil {
			o.Dependencies = append([]string{}, s.Dependencies...)
		}
		if e.n.Import.Pending != nil {
			for _, rule := range e.n.Import.Pending(e.m.Project, m[1], e.shippedIDs()) {
				head, _, _ := strings.Cut(rule, "/")
				o.Pending = append(o.Pending, slice.ShippedRule{Rule: rule, SliceID: head})
			}
		}
	}
	findings, model := slice.Analyze(text, name, o)
	if e.app {
		for i := range findings {
			findings[i].Message = appFinding(findings[i].Message)
		}
	}
	return findings, model, text, nil
}

// The validator is shared with the Factory, so its findings name the terminal's commands and files. In the app those
// words become the page or button that does the same.
var appFindingWords = [][2]string{
	{" to accept it (policy accept), or", " to accept it on the slice's Principles and policies page, or"},
	{" See references/spec-structure.md.", ""},
	{"--by names the owner who accepted it, as", "Name who accepted it as"},
	{"--reason is the owner's own words,", "The reason is the owner's own words,"},
}

func appFinding(message string) string {
	for _, w := range appFindingWords {
		message = strings.ReplaceAll(message, w[0], w[1])
	}
	return message
}

var (
	specSectionRE = regexp.MustCompile(`^##\s+(.+?)\s*$`)
	specFenceRE   = regexp.MustCompile("^\\s*(```|~~~)")
)

type span struct {
	line  int
	title string
}

// sections is the spec's top-level sections and the line each starts on.
func sections(text string) []span {
	var out []span
	fenced := false
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		if specFenceRE.MatchString(line) {
			fenced = !fenced
			continue
		}
		if m := specSectionRE.FindStringSubmatch(line); m != nil && !fenced {
			out = append(out, span{i + 1, m[1]})
		}
	}
	return out
}

// Diagnostic is one finding with the section its line falls in.
type Diagnostic struct {
	Severity string  `json:"severity"`
	Rule     string  `json:"rule"`
	Line     *int    `json:"line"`
	Section  *string `json:"section"`
	Message  string  `json:"message"`
}

func diagnostics(text string, findings []slice.Finding) []Diagnostic {
	spans := sections(text)
	out := []Diagnostic{}
	for _, f := range findings {
		d := Diagnostic{Severity: f.Severity, Rule: f.Rule, Message: f.Message}
		if f.Line != 0 {
			line := f.Line
			d.Line = &line
			for _, s := range spans {
				if s.line <= f.Line {
					t := s.title
					d.Section = &t
				}
			}
		}
		out = append(out, d)
	}
	return out
}

// Check is a slice's check: its spec against the validator, its why, and whatever its origin asks of it.
type Check struct {
	SliceID        string          `json:"slice_id"`
	Spec           *string         `json:"spec"`
	Errors         []string        `json:"errors"`
	Warnings       []string        `json:"warnings"`
	Diagnostics    []Diagnostic    `json:"diagnostics"`
	OpenQuestions  []string        `json:"open_questions"`
	IntentProblems []string        `json:"intent_problems"`
	Counts         *Counts         `json:"counts,omitzero"`
	Title          *string         `json:"title,omitzero"`
	Shipped        *ShippedSummary `json:"shipped,omitzero"`
	Risk           *string         `json:"risk"`
	SmallChange    *SmallView      `json:"small_change,omitzero"`
	PRDProblems    []string        `json:"prd_problems"`
	ServesProblems []string        `json:"serves_problems,omitzero"`
	Ready          bool            `json:"ready"`
	Status         string          `json:"status,omitzero"`

	model *slice.Model
	text  string
}

// Counts are how many of each a spec holds.
type Counts struct {
	Invariants             int `json:"invariants"`
	FunctionalRequirements int `json:"functional_requirements"`
	MatrixRules            int `json:"matrix_rules"`
	Scenarios              int `json:"scenarios"`
}

// ShippedSummary is what a spec's effects were checked against.
type ShippedSummary struct {
	Commit *string  `json:"commit"`
	Branch *string  `json:"branch"`
	Rules  int      `json:"rules"`
	Notes  []string `json:"notes"`
}

func questionText(q slice.OpenQuestion) string {
	if s := strings.TrimSpace(q.Question); s != "" {
		return s
	}
	return "(unnamed open question)"
}

// checkSlice is a slice's check. It records nothing; slice check records what it decides.
func (e *env) checkSlice(s *product.Slice, ready bool) (*Check, error) {
	id := s.SliceID
	result := &Check{SliceID: id, Errors: []string{}, Warnings: []string{}, Diagnostics: []Diagnostic{}, OpenQuestions: []string{},
		IntentProblems: []string{}, PRDProblems: []string{}}
	spec, err := e.m.SpecOf(id)
	if err != nil {
		return nil, err
	}
	if spec == "" {
		result.Errors = append(result.Errors, e.say(fmt.Sprintf("No spec yet. Write it to %s/%s-<short-name>.md", e.m.SpecsDir(), id), "No spec yet."))
	} else {
		result.Spec = &spec
		findings, model, text, err := e.analyze(spec, ready)
		if err != nil {
			return nil, err
		}
		result.model, result.text = model, text
		name := filepath.Base(spec)
		for _, d := range diagnostics(text, findings) {
			if d.Rule != "open-questions" {
				result.Diagnostics = append(result.Diagnostics, d)
			}
		}
		for _, f := range findings {
			if f.Rule == "open-questions" {
				continue
			}
			where := name + ": "
			if f.Line != 0 {
				where = fmt.Sprintf("%s:%d: ", name, f.Line)
			}
			line := fmt.Sprintf("%s%s [%s]", where, f.Message, f.Rule)
			if f.Severity == "error" {
				result.Errors = append(result.Errors, line)
			} else {
				result.Warnings = append(result.Warnings, line)
			}
		}
		if model.SliceID != "" && model.SliceID != id {
			result.Errors = append(result.Errors, fmt.Sprintf("%s: the spec's title names %s, not %s.", name, model.SliceID, id))
		}
		if len(model.NotAssessed) > 0 { // M21: a Not assessed row stands only when bringing in a project wrote it
			var problems []string
			if e.n.Import.NotAssessedProblems != nil {
				var rows []NotAssessedRow
				for _, row := range model.NotAssessed {
					rows = append(rows, NotAssessedRow{ID: row.ID, How: row.How, Project: row.Project, Day: row.Day})
				}
				problems = e.n.Import.NotAssessedProblems(e.m.Project, id, rows)
			} else {
				for _, row := range model.NotAssessed {
					problems = append(problems, fmt.Sprintf("%s's 'Not assessed' row was not written by bringing in a project, so it does not stand. Answer the principle.", row.ID))
				}
			}
			refused := map[string]bool{}
			for _, p := range problems {
				result.Errors = append(result.Errors, fmt.Sprintf("%s: %s [principle-not-assessed]", name, p))
				head, _, _ := strings.Cut(p, "'")
				refused[head] = true
			}
			said := func(t string) bool {
				for ident := range refused {
					if strings.Contains(t, ": "+ident+" is not assessed for this slice yet") {
						return true
					}
				}
				return false
			}
			result.Warnings = slices.DeleteFunc(result.Warnings, said)
			result.Diagnostics = slices.DeleteFunc(result.Diagnostics, func(d Diagnostic) bool {
				return d.Rule == "principle-not-assessed" && said(": "+d.Message)
			})
		}
		for _, q := range model.OpenQuestions {
			result.OpenQuestions = append(result.OpenQuestions, questionText(q))
		}
		matrix := 0
		if model.DecisionMatrix != nil {
			matrix = len(model.DecisionMatrix.Rules)
		}
		result.Counts = &Counts{Invariants: len(model.Invariants), FunctionalRequirements: len(model.FunctionalRequirement), MatrixRules: matrix,
			Scenarios: len(model.Scenarios)}
		title := model.Title
		result.Title = &title
		found := e.shipped()
		result.Shipped = &ShippedSummary{Commit: found.Commit, Branch: found.Branch, Rules: len(found.Rules), Notes: found.Notes}
	}
	problems, risk := checkIntent(e.m.IntentPath(id), []string{"Slice", "Status"})
	for _, p := range problems {
		p = strings.ReplaceAll(p, "assets/intent-template.md before finalizing", "the intent template before approving")
		if e.app && strings.HasPrefix(p, e.m.IntentPath(id)) {
			p = "The slice's why is not written yet."
		}
		result.IntentProblems = append(result.IntentProblems, p)
	}
	if risk != "" {
		result.Risk = &risk
	}
	if s.Kind == product.KindSmall {
		view, err := e.smallView(s, result.model, result.text, risk, true)
		if err != nil {
			return nil, err
		}
		result.SmallChange = view
	}
	prdProblems, err := e.prdSliceProblems(s)
	if err != nil {
		return nil, err
	}
	result.PRDProblems = prdProblems
	if s.Serves != nil { // M16 B: a slice made from an idea names the outcomes it serves in its why
		if e.n.IdeaProblems == nil {
			return nil, notJoined("shaping (a slice made from an idea)")
		}
		problems, err := e.n.IdeaProblems(e.c, s)
		if err != nil {
			return nil, err
		}
		if problems == nil {
			problems = []string{}
		}
		result.ServesProblems = problems
	}
	result.Ready = len(result.Errors) == 0 && len(result.OpenQuestions) == 0 && len(result.IntentProblems) == 0 && len(result.PRDProblems) == 0 &&
		len(result.ServesProblems) == 0
	return result, nil
}

// modelJSON is the spec's model as the validator exports it.
func modelJSON(model *slice.Model) any {
	if model == nil {
		return nil
	}
	data, err := json.Marshal(model)
	if err != nil {
		return nil
	}
	return jsonValue(data)
}

// ---- a slice's why (0.38.1: cell.py check_intent, the intent station's rule with Product Studio's header fields) ----

var (
	intentTitleRE   = regexp.MustCompile(`(?m)^# Intent: \S`)
	intentSections  = []string{"Why", "Goal ancestry", "Constraints", "Risk", "Deferred work"}
	riskTiers       = []string{"High", "Medium", "Low"}
	fieldRE         = regexp.MustCompile(`^[-*+]\s+\*\*([A-Za-z ]+):\*\*\s*(.*)$`)
	placeholderSpot = regexp.MustCompile(`<(?:[A-Za-z][^<>\n]*)>`)
	inlineCodeRE    = regexp.MustCompile("`[^`]*`")
	quotedRE        = regexp.MustCompile(`"[^"\n]*"`)
)

// markdownSections is a Markdown text's '## ' sections by title; "" is the text before the first.
func markdownSections(text string) map[string][]string {
	out := map[string][]string{"": nil}
	current, fenced := "", false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if specFenceRE.MatchString(line) {
			fenced = !fenced
		}
		if m := specSectionRE.FindStringSubmatch(line); m != nil && !fenced {
			current = m[1]
			if _, ok := out[current]; !ok {
				out[current] = []string{}
			}
			continue
		}
		out[current] = append(out[current], line)
	}
	return out
}

// fields is the '- **Name:** value' lines, the first of each name.
func fields(lines []string) map[string]string {
	found := map[string]string{}
	for _, line := range lines {
		if m := fieldRE.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			if _, ok := found[m[1]]; !ok {
				found[m[1]] = strings.TrimSpace(m[2])
			}
		}
	}
	return found
}

func hasContent(lines []string) bool {
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			return true
		}
	}
	return false
}

// leftover is a template comment or a placeholder still in a text (outside a diagram, where <<interface>> belongs).
func leftover(text string) []string {
	drawn := map[int]bool{}
	found, _ := adr.Diagrams(text)
	for _, d := range found {
		for offset := range d.Body {
			drawn[d.Line+offset+1] = true
		}
	}
	var problems []string
	for i, line := range strings.Split(text, "\n") {
		number := i + 1
		bare := quotedRE.ReplaceAllString(inlineCodeRE.ReplaceAllString(line, ""), `""`)
		switch {
		case strings.Contains(line, "<!--"):
			problems = append(problems, fmt.Sprintf("line %d: remove the template comment", number))
		case drawn[number]:
		default:
			if m := placeholderSpot.FindString(bare); m != "" && !strings.HasPrefix(m, "<http://") && !strings.HasPrefix(m, "<https://") {
				problems = append(problems, fmt.Sprintf("line %d: replace the placeholder %s", number, m))
			}
		}
	}
	return problems
}

// checkIntent checks a slice's why; it returns the problems and the risk tier.
func checkIntent(path string, header []string) ([]string, string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return []string{fmt.Sprintf("%s is missing. Write it from assets/intent-template.md before finalizing.", path)}, ""
	}
	text := strings.TrimPrefix(string(data), "\ufeff")
	problems := leftover(text)
	if !intentTitleRE.MatchString(text) {
		problems = append(problems, "the first heading must read '# Intent: <title>'")
	}
	secs := markdownSections(text)
	for _, name := range intentSections {
		lines, ok := secs[name]
		if !ok {
			problems = append(problems, fmt.Sprintf("missing section '## %s'", name))
		} else if !hasContent(lines) {
			problems = append(problems, fmt.Sprintf("'## %s' is empty; write '- None.' if nothing applies", name))
		}
	}
	head := fields(secs[""])
	for _, name := range header {
		if head[name] == "" {
			problems = append(problems, fmt.Sprintf("missing header line '- **%s:** ...'", name))
		}
	}
	risk := fields(secs["Risk"])
	tier := risk["Tier"]
	if !slices.Contains(riskTiers, tier) {
		problems = append(problems, "'## Risk' needs '- **Tier:** High', 'Medium' or 'Low'")
	}
	if risk["Reason"] == "" {
		problems = append(problems, "'## Risk' needs '- **Reason:** ...'")
	}
	for i, p := range problems {
		problems[i] = filepath.Base(path) + ": " + p
	}
	if !slices.Contains(riskTiers, tier) {
		tier = ""
	}
	return problems, tier
}

// recordShipped keeps the integration commit and the rule count a slice's spec was just checked against, outside the
// draft so the product records stay the same whatever repository they were made in.
func (e *env) recordShipped(sliceID string) error {
	found := e.shipped()
	var f ShippedChecks
	return store.Update(e.m.ShippedPath(), &f, func(f *ShippedChecks) error {
		f.SchemaVersion = 1
		if f.Slices == nil {
			f.Slices = map[string]ShippedCheck{}
		}
		f.Slices[sliceID] = ShippedCheck{Commit: found.Commit, Rules: len(found.Rules)}
		return nil
	})
}

// ShippedChecks is .factory/studio/shipped.json: what each slice's spec was last checked against. brief is its one
// writer (recordShipped). 0.38.1: studio.py record_shipped.
type ShippedChecks struct {
	SchemaVersion int                     `json:"schema_version"`
	Slices        map[string]ShippedCheck `json:"slices"`
	Rest          store.Rest              `json:"-"`
}

// ShippedCheck is the integration commit (null when there was none) and how many shipped rules a slice's spec was
// checked against.
type ShippedCheck struct {
	Commit *string    `json:"commit"`
	Rules  int        `json:"rules"`
	Rest   store.Rest `json:"-"`
}

// shippedChecked is what each slice's spec was last checked against.
func (e *env) shippedChecked(sliceID string) (string, bool) {
	var f ShippedChecks
	if _, err := store.ReadOr(e.m.ShippedPath(), &f); err != nil {
		return "", false
	}
	c, ok := f.Slices[sliceID]
	if !ok {
		return "", false
	}
	if c.Commit == nil {
		return "", true
	}
	return *c.Commit, true
}
