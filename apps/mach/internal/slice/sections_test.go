package slice

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"mach/internal/policies"
)

const (
	statement = "A published version MUST NOT be edited in place."
	second    = "An invitation MUST name the person who sent it."
)

func principle(id, text, status string, revision int) Principle {
	return Principle{ID: id, Statement: text, Status: status, Revision: revision}
}

func withRows(spec string, rows ...string) string {
	return strings.Replace(spec, "## Dependencies and permissions", "## Principles\n\n"+strings.Join(rows, "\n")+"\n\n## Dependencies and permissions", 1)
}

func row(id string, revision int, text, answer, value string) string {
	return fmt.Sprintf(`- **%s** (revision %d): "%s" **%s:** %s`, id, revision, text, answer, value)
}

func applies() string { return row("PP-01", 1, statement, "Applies", "INV-02, AC-01.") }

// From tests/test_mach_product_principles.py ValidatorTest.
func TestPrinciples(t *testing.T) {
	t.Parallel()
	spec := fixture(t)
	check := func(text string, principles []Principle) ([]string, *Model, []Finding) {
		findings, m := Analyze(text, fixtureName, Options{Principles: principles, Ready: true})
		return errorRules(findings), m, findings
	}
	if errs, m, _ := check(spec, nil); len(errs) != 0 || m.Principles != nil {
		t.Errorf("a project without principles: %v", errs)
	}
	if errs, _, _ := check(spec, []Principle{principle("PP-01", statement, "retired", 1)}); len(errs) != 0 {
		t.Errorf("only a retired principle: %v", errs)
	}
	if errs, _, _ := check(spec, []Principle{principle("PP-01", statement, "active", 1)}); !reflect.DeepEqual(errs, []string{"principle-unanswered"}) {
		t.Errorf("unanswered: %v", errs)
	}
	both := []Principle{principle("PP-01", statement, "active", 1), principle("PP-02", second, "active", 1)}
	errs, _, findings := check(withRows(spec, applies()), both)
	if !reflect.DeepEqual(errs, []string{"principle-unanswered"}) || !strings.Contains(findings[len(findings)-1].Message+findingsText(findings), "PP-02 is not answered") {
		t.Errorf("PP-02 unanswered: %v", errs)
	}
	errs, m, _ := check(withRows(spec, applies(), row("PP-02", 1, second, "Does not apply", "This slice sends no invitation text.")), both)
	reason := "This slice sends no invitation text."
	want := []PrincipleAnswer{
		{ID: "PP-01", Revision: 1, Statement: statement, Answer: "applies", UpheldBy: []string{"INV-02", "AC-01"}},
		{ID: "PP-02", Revision: 1, Statement: second, Answer: "does_not_apply", UpheldBy: []string{}, Reason: &reason},
	}
	if len(errs) != 0 || m.Principles == nil || !reflect.DeepEqual(*m.Principles, want) {
		t.Errorf("both answered: %v %+v", errs, m.Principles)
	}

	one := []Principle{principle("PP-01", statement, "active", 1)}
	for text, want := range map[string][]string{
		withRows(spec, row("PP-01", 1, "A published version MUST NOT change.", "Applies", "INV-02, AC-01.")): {"principle-quote"},
		withRows(spec, row("PP-01", 1, statement, "Applies", "INV-09, AC-01.")):                              {"principle-applies"},
		withRows(spec, row("PP-01", 1, statement, "Applies", "R1.")):                                         {"principle-applies"},
		withRows(spec, row("PP-01", 1, statement, "Does not apply", "")):                                     {"principle-reason"},
		withRows(spec, row("PP-01", 1, statement, "Exception", "None.")):                                     {"principle-reason"},
		withRows(spec, applies(), "- PP-02 applies too."):                                                    {"principle-format"},
		withRows(spec, applies(), applies()):                                                                 {"duplicate-id"},
		withRows(spec, applies(), row("PP-07", 1, second, "Applies", "INV-02.")):                             {"principle-unknown"},
		withRows(spec, row("PP-01", 1, statement, "Exception", "Admins asked for corrections in place.")):    {},
	} {
		if errs, _, _ := check(text, one); !reflect.DeepEqual(errs, want) {
			t.Errorf("%s: %v, wanted %v", text[strings.Index(text, "## Principles"):strings.Index(text, "## Dependencies")], errs, want)
		}
	}
	errs, _, findings = check(withRows(spec, applies()), []Principle{principle("PP-01", statement, "active", 2)})
	if !reflect.DeepEqual(errs, []string{"principle-revision"}) || !strings.Contains(findingsText(findings), "answered under revision 1; it is now revision 2") {
		t.Errorf("revision: %v", errs)
	}
	errs, _, findings = check(withRows(spec, applies()), []Principle{principle("PP-01", statement, "retired", 1)})
	if len(errs) != 0 || severities(findings)["principle-retired"] != "warning" {
		t.Errorf("retired: %v", errs)
	}

	// Without the principles a section is still checked on its own.
	if errs, m, _ := check(withRows(spec, applies()), nil); len(errs) != 0 || !reflect.DeepEqual((*m.Principles)[0].UpheldBy, []string{"INV-02", "AC-01"}) {
		t.Errorf("on its own: %v", errs)
	}
	if errs, _, _ := check(withRows(spec, row("PP-01", 1, statement, "Applies", "FR-99.")), nil); !reflect.DeepEqual(errs, []string{"principle-applies"}) {
		t.Errorf("on its own, unknown ID: %v", errs)
	}
	if errs, _, _ := check(withRows(spec, "- None."), nil); len(errs) != 0 {
		t.Errorf("None.: %v", errs)
	}
	moved := strings.Replace(spec, "## Open questions", "## Principles\n\n"+applies()+"\n\n## Open questions", 1)
	if errs, _, _ := check(moved, one); !contains(errs, "section-order") {
		t.Errorf("the section sits after acceptance criteria: %v", errs)
	}
}

func TestPrincipleNotAssessed(t *testing.T) {
	t.Parallel()
	spec := fixture(t)
	reason := "PP-01 came with the project billing, brought in here on 2026-11-20, after this slice was written."
	text := withRows(spec, row("PP-01", 1, statement, "Not assessed", reason))
	findings, m := Analyze(text, fixtureName, Options{Principles: []Principle{principle("PP-01", statement, "active", 1)}})
	if len(errorRules(findings)) != 0 || severities(findings)["principle-not-assessed"] != "warning" {
		t.Errorf("%+v", findings)
	}
	want := []NotAssessed{{ID: "PP-01", Revision: 1, Statement: statement, Reason: reason, How: "principle_came", Project: "billing", Day: "2026-11-20"}}
	if !reflect.DeepEqual(m.NotAssessed, want) || m.Principles == nil || len(*m.Principles) != 0 {
		t.Errorf("%+v %+v", m.NotAssessed, m.Principles)
	}
	other := withRows(spec, row("PP-01", 1, statement, "Not assessed", "We did not look."))
	if errs := errorRules(Validate(other, fixtureName, Options{})); !reflect.DeepEqual(errs, []string{"empty-section", "principle-not-assessed"}) {
		t.Errorf("other words: %v", errs)
	}
	if how, project, _, ok := NotAssessedReason("PP-03", "This slice came with the project shop, brought in here on 2026-11-21, which did not have PP-03."); !ok || how != "slice_came" || project != "shop" {
		t.Error(how, project, ok)
	}
}

func TestReadPrinciples(t *testing.T) {
	t.Parallel()
	got, err := ReadPrinciples([]byte(`{"principles": [{"id": "PP-01", "title": "T", "statement": "It MUST hold.", "status": "active", "revision": 2}]}`))
	if err != nil || !reflect.DeepEqual(got, []Principle{principle("PP-01", "It MUST hold.", "active", 2)}) {
		t.Errorf("%+v %v", got, err)
	}
	for _, bad := range []string{`[1]`, `{"other": []}`, `{"principles": [{"id": "PP-1", "statement": "s", "status": "active", "revision": 1}]}`,
		`{"principles": [{"id": "PP-01", "statement": "s", "status": "active", "revision": 1.0}]}`,
		`{"principles": [{"id": "PP-01", "statement": "s", "status": "draft", "revision": 1}]}`,
		`{"principles": [{"id": "PP-01", "statement": " ", "status": "active", "revision": 1}]}`,
		`{"principles": [{"id": "PP-01", "statement": "s", "status": "active", "revision": 0}]}`,
		`{"principles": [{"id": "PP-01", "statement": "s", "status": "active", "revision": 1}, {"id": "PP-01", "statement": "s", "status": "active", "revision": 1}]}`} {
		if _, err := ReadPrinciples([]byte(bad)); err == nil {
			t.Errorf("%s was read", bad)
		}
	}
}

func findingsText(findings []Finding) string {
	var b strings.Builder
	for _, f := range findings {
		b.WriteString(f.Message + "\n")
	}
	return b.String()
}

const shippedHead = "| Shipped rule | Effect | In this slice | Note |\n|---|---|---|---|\n"

func withEffects(text string, rows ...string) string {
	body := "None.\n"
	if len(rows) > 0 {
		body = shippedHead + strings.Join(rows, "\n") + "\n"
	}
	return strings.Replace(text, "## Effects on shipped behaviour\n\nNone.\n", "## Effects on shipped behaviour\n\n"+body, 1)
}

func shippedRule(name string, inForce bool, by string) ShippedRule {
	r := ShippedRule{Rule: name, InForce: &inForce}
	if by != "" {
		r.SupersededBy = []Supersedes{{Effect: "replaced", By: by, SliceID: strings.Split(by, "/")[0]}}
	}
	return r
}

// From tests/test_mach_shipped_effects.py ValidatorTest: the shipped rules are an input.
func TestShippedEffects(t *testing.T) {
	t.Parallel()
	spec := fixture(t)
	without := strings.Replace(spec, "## Effects on shipped behaviour\n\nNone.\n\n", "", 1)
	check := func(text string, shipped []ShippedRule) ([]string, *Model, []Finding) {
		text = strings.Replace(text, "# SLICE-001: Invite a teammate by email", "# SLICE-005: Invite a teammate by email", 1)
		findings, m := Analyze(text, "SLICE-005-invite-again.md", Options{Shipped: shipped})
		return errorRules(findings), m, findings
	}
	if findings, m := Analyze(without, fixtureName, Options{}); len(errorRules(findings)) != 0 || m.Effects != nil {
		t.Error("without the shipped rules a spec with no section is unchanged")
	}
	if findings, m := Analyze(spec, fixtureName, Options{}); len(errorRules(findings)) != 0 || m.Effects == nil || len(*m.Effects) != 0 {
		t.Error("'None.' is a section with no rows")
	}
	errs, _, findings := check(without, []ShippedRule{})
	if !reflect.DeepEqual(errs, []string{"effects-missing"}) || !strings.Contains(findingsText(findings), "No rule has shipped yet") {
		t.Errorf("required once given: %v", errs)
	}
	if errs, _, _ := check(spec, []ShippedRule{}); len(errs) != 0 {
		t.Errorf("None. with none shipped: %v", errs)
	}
	if errs, _, _ := check(withEffects(spec, "| SLICE-001/FR-01 | kept | AC-01 | Still holds. |"), []ShippedRule{}); !reflect.DeepEqual(errs, []string{"effects-not-shipped"}) {
		t.Errorf("a row with none shipped: %v", errs)
	}

	shipped := []ShippedRule{shippedRule("SLICE-001/FR-01", true, ""), shippedRule("SLICE-001/FR-02", true, ""),
		shippedRule("SLICE-001/R3", false, "SLICE-002/FR-01"), shippedRule("SLICE-001/INV-02", true, "")}
	good := withEffects(spec, "| SLICE-001/FR-01 | kept | AC-01 | A new invite still reserves a seat. |", "| SLICE-001/FR-02 | changed | FR-02 | |",
		"| SLICE-001/INV-02 | retired | | The product manager says duplicates are fine now. |")
	errs, m, _ := check(good, shipped)
	if len(errs) != 0 || m.Effects == nil || len(*m.Effects) != 3 || (*m.Effects)[2].InSlice != nil || *(*m.Effects)[1].InSlice != "FR-02" {
		t.Errorf("good rows: %v %+v", errs, m.Effects)
	}
	for code, line := range map[string]string{
		"effects-not-in-force":      "| SLICE-001/R3 | kept | AC-01 | x |",
		"effects-not-shipped":       "| SLICE-001/FR-99 | kept | AC-01 | x |",
		"effects-own-slice":         "| SLICE-005/FR-01 | kept | AC-01 | x |",
		"effects-not-in-this-slice": "| SLICE-001/FR-01 | replaced | FR-42 | |",
		"effects-wrong-id":          "| SLICE-001/FR-01 | replaced | AC-01 | |",
		"effects-kept-scenario":     "| SLICE-001/FR-01 | kept | | x |",
		"effects-retired-note":      "| SLICE-001/FR-01 | retired | | |",
	} {
		errs, _, findings := check(withEffects(spec, line), shipped)
		if !contains(errs, code) {
			t.Errorf("%s: %v", code, errs)
		}
		if code == "effects-not-in-force" && !strings.Contains(findingsText(findings), "replaced by SLICE-002/FR-01") {
			t.Error(findingsText(findings))
		}
	}

	// Without the list a present section is still checked on its own.
	for text, want := range map[string][]string{
		withEffects(spec, "| SLICE-001/FR-01 | kept | AC-01 | x |"):   {},
		withEffects(spec, "| SLICE-001/FR-01 | replaced | FR-42 | |"): {"effects-not-in-this-slice"},
		withEffects(spec, "| SLICE-005/FR-01 | kept | AC-01 | x |"):   {"effects-own-slice"},
	} {
		if errs, _, _ := check(text, nil); !reflect.DeepEqual(errs, want) {
			t.Errorf("on its own: %v, wanted %v", errs, want)
		}
	}
	if errs, _, _ := check(strings.Replace(spec, "\nNone.\n", "\nNothing changes.\n", 1), nil); !contains(errs, "effects-content") {
		t.Errorf("%v", errs)
	}
	broken := strings.Replace(spec, "## Effects on shipped behaviour", "## Effects on shipped behavior", 1)
	if errs, _, _ := check(broken, nil); !contains(errs, "effects-heading") {
		t.Errorf("%v", errs)
	}
	if errs, _, _ := check(broken, []ShippedRule{}); !contains(errs, "effects-missing") {
		t.Errorf("a misspelt heading is not the section: %v", errs)
	}

	principles := "## Principles\n\n- **PP-01** (revision 1): \"A published version MUST NOT be edited in place.\" **Applies:** INV-02.\n\n"
	right := strings.Replace(spec, "## Dependencies and permissions", principles+"## Dependencies and permissions", 1)
	if errs := errorRules(Validate(right, fixtureName, Options{})); len(errs) != 0 {
		t.Errorf("effects then principles: %v", errs)
	}
	wrong := strings.Replace(without, "## Dependencies and permissions", principles+"## Effects on shipped behaviour\n\nNone.\n\n## Dependencies and permissions", 1)
	if errs := errorRules(Validate(wrong, fixtureName, Options{})); !contains(errs, "section-order") {
		t.Errorf("principles then effects: %v", errs)
	}
}

// policy pack texts, as tests/test_mach_policy_packs.py writes them.
const packOwner = "Data protection officer (@acme/privacy)"

func packText(applies ...string) string {
	if len(applies) == 0 {
		applies = []string{"all"}
	}
	lines := []string{"---", "id: POL-privacy", "title: Privacy", "owner: " + packOwner, "status: active", "applies-to:"}
	for _, a := range applies {
		lines = append(lines, "  - "+a)
	}
	lines = append(lines, "---", "", "# Privacy", "", "- **POL-privacy-01:** An invitation email MUST name the workspace that sent it.",
		"- **POL-privacy-02:** Personal data MUST NOT be sent to a service outside the EU region.", "")
	return strings.Join(lines, "\n")
}

func packsFor(t *testing.T, text string) (*policies.Packs, string) {
	t.Helper()
	packs, problems := policies.ReadFolder(map[string]string{"policies/privacy/policy.md": text}, "policies", []string{"privacy"})
	if len(packs) != 1 || len(packs[0].Problems) != 0 {
		t.Fatalf("the pack: %+v %v", packs, problems)
	}
	return policies.ForValidator(policies.Listing{Dir: "policies", Packs: packs, Problems: problems}), packs[0].Digest[:12]
}

func withPolicies(text, body string) string {
	return strings.Replace(text, "## Dependencies and permissions", "## Policies\n\n"+body+"\n\n## Dependencies and permissions", 1)
}

// From tests/test_mach_policy_packs.py ValidatorTest, the validator's side: the section's own grammar and check are
// the policies package's and are tested there.
func TestPoliciesSection(t *testing.T) {
	t.Parallel()
	spec := fixture(t)
	if findings, m := Analyze(spec, fixtureName, Options{}); len(errorRules(findings)) != 0 || m.Policies != nil {
		t.Error("without packs nothing changes")
	}
	given, digest := packsFor(t, packText())
	if errs := errorRules(Validate(spec, fixtureName, Options{Policies: given})); !reflect.DeepEqual(errs, []string{"policy-unanswered"}) {
		t.Errorf("an unanswered pack: %v", errs)
	}
	topic, _ := packsFor(t, packText("topic:payments"))
	if errs := errorRules(Validate(spec, fixtureName, Options{Policies: topic})); len(errs) != 0 {
		t.Errorf("a pack whose topic the spec never mentions: %v", errs)
	}
	followed := withPolicies(spec, "- **POL-privacy** (sha256 "+digest+"): Followed.")
	findings, m := Analyze(followed, fixtureName, Options{Policies: given})
	if len(errorRules(findings)) != 0 || m.Policies == nil || len(*m.Policies) != 1 || (*m.Policies)[0].Answer != "followed" || (*m.Policies)[0].Pack != "POL-privacy" {
		t.Errorf("followed: %v %+v", errorRules(findings), m.Policies)
	}
	if errs := errorRules(Validate(withPolicies(spec, "- None."), fixtureName, Options{})); len(errs) != 0 {
		t.Errorf("None.: %v", errs)
	}
	order := strings.Join(SectionOrder, "|")
	if !strings.Contains(order, "Acceptance criteria|Effects on shipped behaviour|Principles|Policies|Dependencies and permissions") {
		t.Error(order)
	}
	early := strings.Replace(spec, "## Effects on shipped behaviour", "## Policies\n\n- None.\n\n## Effects on shipped behaviour", 1)
	if errs := errorRules(Validate(early, fixtureName, Options{})); !contains(errs, "section-order") {
		t.Errorf("%v", errs)
	}
}
