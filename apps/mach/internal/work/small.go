package work

import (
	"fmt"
	"regexp"
	"strings"

	"encoding/json/jsontext"

	"mach/internal/config"
	"mach/internal/risk"
	"mach/internal/slice"
	"mach/internal/store"
)

// A small change (M18): whether a change is small, decided by fixed rules, never by a model or a person. It is small
// only when every rule holds; the first rule that does not, in the order below, decides, and its one fixed sentence is
// the reason. Nothing takes an override. Missing data is never evidence: a spec with no Summary yet is not "not small".

// KindSmall is cell.json's "kind" for a small change.
const KindSmall = "small"

// SmallLabel is the label that grooms an engineer's ticket with the short interview.
const SmallLabel = "small-change"

// SpecRules are the rules read from a spec, in the order they decide; PlanRules those a plan adds.
var (
	SpecRules  = []string{"actor", "capability", "requirements", "scenarios", "matrix", "changed-rules", "retired-rule", "principle-exception", "policy-concern", "permission", "unshipped-dependency", "risk"}
	PlanRules  = []string{"contract", "high-risk-file", "adr"}
	SmallRules = append(append(append([]string{}, SpecRules...), "questions"), PlanRules...)
)

const smallLead = "This is not a small change: "

var smallSentences = map[string]string{
	"actor":                smallLead + "a small change has one actor, and this one names more than one.",
	"capability":           smallLead + "a small change belongs to one epic, and this one spans more than one.",
	"requirements":         smallLead + "a small change has at most {requirements} functional requirements, and this one has more.",
	"scenarios":            smallLead + "a small change has at most {scenarios} scenarios, and this one has more.",
	"matrix":               smallLead + "a small change has one decision matrix, and this one has more.",
	"changed-rules":        smallLead + "a small change changes or replaces at most {changed_shipped_rules} shipped rule{s}, and this one changes more.",
	"retired-rule":         smallLead + "a small change retires no shipped rule, and this one retires one.",
	"principle-exception":  smallLead + "a small change makes no exception to a product principle, and this one makes one.",
	"policy-concern":       smallLead + "a small change raises no policy concern, open or accepted, and this one raises one.",
	"permission":           smallLead + "a small change needs no new permission, and this one names one.",
	"unshipped-dependency": smallLead + "a small change depends on no slice that has not shipped, and this one does.",
	"risk":                 smallLead + "a small change is Low or Medium risk, and this one is High.",
	"questions":            smallLead + "a small change needs at most {questions} questions, and this one needs more.",
	"contract":             smallLead + "a small change changes no existing contract, and the plan changes one.",
	"high-risk-file":       smallLead + "a small change touches no file in a high-risk area, and the plan touches one.",
	"adr":                  smallLead + "a small change proposes no architecture decision, and the plan proposes one.",
}

// SmallSentence is the sentence when every rule holds.
const SmallSentence = "This is a small change: every rule for a small change holds."

// Limits are intent.small_change.
type Limits struct {
	Requirements, Scenarios, Questions, ChangedShippedRules int
}

var defaultLimits = Limits{Requirements: 3, Scenarios: 4, Questions: 5, ChangedShippedRules: 1}

// SmallLimits is intent.small_change: each limit a whole number within its bounds. A value that cannot be used reads as
// its default, with a note, so a typo never loosens a rule. The changed-rules limit can be lowered, never raised.
func SmallLimits(cfg *config.Config) (Limits, []string) {
	limits, notes := defaultLimits, []string(nil)
	section := cfg.Intent.SmallChange
	given := map[string]*int{"requirements": &limits.Requirements, "scenarios": &limits.Scenarios, "questions": &limits.Questions,
		"changed_shipped_rules": &limits.ChangedShippedRules}
	bounds := map[string][2]int{"requirements": {1, 10}, "scenarios": {1, 10}, "questions": {1, 10}, "changed_shipped_rules": {0, 1}}
	values := map[string]int{"requirements": section.Requirements, "scenarios": section.Scenarios, "questions": section.Questions,
		"changed_shipped_rules": section.ChangedShippedRules}
	defaults := map[string]int{"requirements": 3, "scenarios": 4, "questions": 5, "changed_shipped_rules": 1}
	for _, key := range []string{"requirements", "scenarios", "questions", "changed_shipped_rules"} {
		value, b := values[key], bounds[key]
		if value >= b[0] && value <= b[1] {
			*given[key] = value
			continue
		}
		*given[key] = defaults[key]
		notes = append(notes, fmt.Sprintf("intent.small_change.%s in .factory/config.json must be a whole number from %d to %d; it was not, so %d is used.",
			key, b[0], b[1], defaults[key]))
	}
	return limits, notes
}

// SmallSentenceOf is the one fixed sentence for a rule ("" rule: the change is small).
func SmallSentenceOf(rule string, l Limits) string {
	if rule == "" {
		return SmallSentence
	}
	s := ""
	if l.ChangedShippedRules != 1 {
		s = "s"
	}
	return strings.NewReplacer("{requirements}", fmt.Sprint(l.Requirements), "{scenarios}", fmt.Sprint(l.Scenarios),
		"{questions}", fmt.Sprint(l.Questions), "{changed_shipped_rules}", fmt.Sprint(l.ChangedShippedRules), "{s}", s).Replace(smallSentences[rule])
}

var placeholderRE = regexp.MustCompile(`\\\{[a-z_]+\\\}`)

// SentenceIn finds the rule whose fixed sentence a text quotes (whatever limits filled it in), and the sentence as
// quoted: how Product Studio reads which rule the Factory named in its question on a slice's issue.
func SentenceIn(text string) (rule, quoted string) {
	for _, r := range SmallRules {
		pattern := regexp.QuoteMeta(smallSentences[r])
		pattern = strings.ReplaceAll(pattern, regexp.QuoteMeta("{s}"), "s?")
		pattern = placeholderRE.ReplaceAllString(pattern, "[0-9]{1,2}")
		if found := regexp.MustCompile(pattern).FindString(text); found != "" {
			return r, found
		}
	}
	return "", ""
}

// Verdict is whether a change is small, and the rule that decided.
type Verdict struct {
	Verdict  string         `json:"verdict"` // "small" or "not small"
	Small    bool           `json:"small"`
	Rule     *string        `json:"rule"`
	Sentence string         `json:"sentence"`
	Failed   []string       `json:"failed"`
	HighRisk []HighRiskFile `json:"high_risk,omitzero"`
}

// HighRiskFile is a file in a high-risk area, and why.
type HighRiskFile struct {
	File string `json:"file"`
	Why  string `json:"why"`
	Code string `json:"code,omitzero"` // the risk rule's code (0.50.0)
}

// VerdictOf is the verdict for the rules that failed, in order.
func VerdictOf(failed []string, l Limits) Verdict {
	if failed == nil {
		failed = []string{}
	}
	if len(failed) == 0 {
		return Verdict{Verdict: "small", Small: true, Sentence: SmallSentence, Failed: failed}
	}
	rule := failed[0]
	return Verdict{Verdict: "not small", Rule: &rule, Sentence: SmallSentenceOf(rule, l), Failed: failed}
}

// SpecModel is the part of a spec's model (validate_slice's export) this package reads. The rest is kept in Rest.
type SpecModel struct {
	SliceID string `json:"slice_id"`
	Title   string `json:"title"`
	Summary *struct {
		Actor *string    `json:"actor"`
		Rest  store.Rest `json:"-"`
	} `json:"summary,omitzero"`
	Invariants             []SpecItem        `json:"invariants,omitzero"`
	FunctionalRequirements []SpecItem        `json:"functional_requirements,omitzero"`
	Scenarios              []SpecItem        `json:"scenarios,omitzero"`
	DecisionMatrix         *Matrix           `json:"decision_matrix,omitzero"`
	OpenQuestions          []jsontext.Value  `json:"open_questions,omitzero"`
	Effects                []slice.EffectRow `json:"effects,omitzero"`
	Principles             []struct {
		Answer string     `json:"answer"`
		Rest   store.Rest `json:"-"`
	} `json:"principles,omitzero"`
	Policies []struct {
		Answer   string         `json:"answer"`
		Concerns jsontext.Value `json:"concerns,omitzero"`
		Rest     store.Rest     `json:"-"`
	} `json:"policies,omitzero"`
	RequiredPermissions  *string `json:"required_permissions,omitzero"`
	ExternalDependencies []struct {
		Name string     `json:"name"`
		Rest store.Rest `json:"-"`
	} `json:"external_dependencies,omitzero"`
	Risk    *string    `json:"risk,omitzero"`
	AppType *string    `json:"app_type,omitzero"`
	Rest    store.Rest `json:"-"`
}

// SpecItem is an identified item of a spec.
type SpecItem struct {
	ID   string     `json:"id"`
	Rest store.Rest `json:"-"`
}

// Matrix is a spec's decision matrix.
type Matrix struct {
	Rules []SpecItem       `json:"rules"`
	Cases []jsontext.Value `json:"cases"`
	Rest  store.Rest       `json:"-"`
}

// IDs is every ID the spec defines: invariants, functional requirements, scenarios and decision matrix rules.
func (m *SpecModel) IDs() []string {
	var ids []string
	for _, list := range [][]SpecItem{m.Invariants, m.FunctionalRequirements, m.Scenarios} {
		for _, item := range list {
			if item.ID != "" {
				ids = append(ids, item.ID)
			}
		}
	}
	if m.DecisionMatrix != nil {
		for _, r := range m.DecisionMatrix.Rules {
			if r.ID != "" {
				ids = append(ids, r.ID)
			}
		}
	}
	return ids
}

// Wanted is the IDs a plan must give to its tests: invariants, functional requirements and scenarios.
func (m *SpecModel) Wanted() []string {
	var ids []string
	for _, list := range [][]SpecItem{m.Invariants, m.FunctionalRequirements, m.Scenarios} {
		for _, item := range list {
			if item.ID != "" {
				ids = append(ids, item.ID)
			}
		}
	}
	return ids
}

var (
	multiActorRE    = regexp.MustCompile(`(?i)\b(?:and|or)\b|[/,&]`)
	parentheticalRE = regexp.MustCompile(`\([^)]*\)`)
	sliceMentionRE  = regexp.MustCompile(`\bSLICE-\d{3,}\b`)
	noneWordRE      = regexp.MustCompile(`(?i)^\s*none\b`)
	matrixHeadRE    = regexp.MustCompile(`(?i)^###\s+decision matrix\s*$`)
)

// matrixTables is how many tables '### Decision matrix' holds.
func matrixTables(text string) int {
	count, inside, previous, fenced := 0, false, false, false
	for _, line := range strings.Split(text, "\n") {
		if FenceRE.MatchString(line) {
			fenced = !fenced
			continue
		}
		if !fenced && strings.HasPrefix(line, "#") {
			if m := headingRE.FindStringSubmatch(strings.TrimRight(line, " \t\r")); m != nil {
				inside = len(m[1]) == 3 && matrixHeadRE.MatchString(strings.TrimRight(line, " \t\r"))
				previous = false
				continue
			}
		}
		if !inside {
			continue
		}
		table := strings.HasPrefix(strings.TrimSpace(line), "|")
		if table && !previous {
			count++
		}
		previous = table
	}
	return count
}

// SmallFacts is what a spec is judged with besides its model and text.
type SmallFacts struct {
	Epics         []string // the epics the change belongs to
	Risks         []string // every tier that applies; any High decides
	DependsOn     []string // the slices the work order depends on
	ShippedSlices []string // the slices that have shipped; an unknown never counts as shipped
}

// JudgeSpec is the spec's rules of a small change. Pure.
func JudgeSpec(m *SpecModel, text string, f SmallFacts, l Limits) Verdict {
	var failed []string
	fail := func(rule string, when bool) {
		if when {
			failed = append(failed, rule)
		}
	}
	actor := ""
	if m.Summary != nil {
		actor = Val(m.Summary.Actor)
	}
	fail("actor", actor != "" && multiActorRE.MatchString(parentheticalRE.ReplaceAllString(actor, "")))
	epics := map[string]bool{}
	for _, e := range f.Epics {
		if e != "" {
			epics[e] = true
		}
	}
	fail("capability", len(epics) > 1)
	fail("requirements", len(m.FunctionalRequirements) > l.Requirements)
	fail("scenarios", len(m.Scenarios) > l.Scenarios)
	fail("matrix", matrixTables(text) > 1)
	changed, retired := 0, false
	for _, row := range m.Effects {
		switch row.Effect {
		case "changed", "replaced":
			changed++
		case "retired":
			retired = true
		}
	}
	fail("changed-rules", changed > l.ChangedShippedRules)
	fail("retired-rule", retired)
	exception := false
	for _, p := range m.Principles {
		exception = exception || p.Answer == "exception"
	}
	fail("principle-exception", exception)
	concern := false
	for _, p := range m.Policies {
		concern = concern || p.Answer == "concerns" || truthy(p.Concerns)
	}
	fail("policy-concern", concern)
	permissions := Val(m.RequiredPermissions)
	fail("permission", strings.TrimSpace(permissions) != "" && !noneWordRE.MatchString(permissions))
	named := map[string]bool{}
	for _, d := range f.DependsOn {
		named[d] = true
	}
	for _, d := range m.ExternalDependencies {
		for _, id := range sliceMentionRE.FindAllString(d.Name, -1) {
			named[id] = true
		}
	}
	delete(named, m.SliceID)
	unshipped := false
	for id := range named {
		unshipped = unshipped || !contains(f.ShippedSlices, id)
	}
	fail("unshipped-dependency", unshipped)
	high := false
	for _, r := range f.Risks {
		high = high || strings.TrimSpace(r) == risk.High
	}
	fail("risk", high)
	return VerdictOf(failed, l)
}

// truthy is Python's truth of a JSON value: not null, false, 0, "", [] or {}.
func truthy(v jsontext.Value) bool {
	switch s := strings.TrimSpace(string(v)); s {
	case "", "null", "false", "0", `""`, "[]", "{}":
		return false
	}
	return true
}

// JudgePlan is the plan's rules of a small change, once there is a plan: no existing contract changed, no file in a
// high-risk area (riskFor), no decision record proposed.
func JudgePlan(files, changedContracts, proposedADRs []string, riskFor func(file string) (string, string), l Limits) Verdict {
	return JudgePlanBy(files, changedContracts, proposedADRs, func(file string) risk.Judgement {
		tier, why := riskFor(file)
		return risk.Judgement{Tier: tier, Reason: why}
	}, l)
}

// JudgePlanBy is JudgePlan with the risk rule's whole judgement of each file (risk.Project.File), so each High file
// carries its code.
func JudgePlanBy(files, changedContracts, proposedADRs []string, judge func(file string) risk.Judgement, l Limits) Verdict {
	high := JudgeFiles(append(append([]string{}, files...), changedContracts...), judge)
	var failed []string
	if len(nonEmpty(changedContracts)) > 0 {
		failed = append(failed, "contract")
	}
	if len(high) > 0 {
		failed = append(failed, "high-risk-file")
	}
	if len(nonEmpty(proposedADRs)) > 0 {
		failed = append(failed, "adr")
	}
	v := VerdictOf(failed, l)
	if high == nil {
		high = []HighRiskFile{}
	}
	v.HighRisk = high
	return v
}

func nonEmpty(list []string) []string {
	var out []string
	for _, s := range list {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Widening is "widened" when a check found the change is not small: the rule, its fixed sentence, when, and by which
// check ("validate", "finalize", "check-plan", "interview").
func Widening(v Verdict, at, by string) *Widened {
	return &Widened{At: at, Reason: v.Sentence, Rule: v.Rule, By: by}
}

var shippedRuleNameRE = regexp.MustCompile(`^(SLICE-\d{3,})/((?:INV|FR)-\d{2,}|R\d+)$`)

// IsShippedRule reports whether a fix names a shipped rule: SLICE-NNN/ and an INV-NN, FR-NN or RN.
func IsShippedRule(s string) bool { return shippedRuleNameRE.MatchString(s) }
