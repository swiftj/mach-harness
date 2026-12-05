package brief

import (
	"slices"
	"strings"
	"testing"
)

var shippedRules = []ShippedRuleState{{"SLICE-004/FR-02", true}, {"SLICE-004/FR-03", true}, {"SLICE-007/INV-01", true}, {"SLICE-002/FR-01", false}}

const briefText = `# Brief: Let members renew a loan themselves

## Problem

A member who wants more time with a book has to call or come in.

## Who has it

Members with items on loan. Desk staff at Central.

## Outcomes

- **O-1:** Members renew without calling the library.
  - How we would know: renewal calls at Central fall from about 40 a week to under 15 within two months.
- **O-2:** Members are not surprised by a renewal that was refused.
  - How we would know: complaints about unexpected fines after a refused renewal fall to none in a quarter.

## Not doing

Changing how many times a loan can be renewed.

## Assumptions

- **A-1:** Most renewal calls are for items nobody is waiting for. (assumed, not confirmed)
- **A-2:** Members who renew already sign in to the catalogue. (confirmed by the head of lending services on 2026-11-18)

## Open questions

None.

## Risks

A branch loses sight of items it wanted back for a display.

## What it touches

- Capabilities: Lending (EPIC-001), Member account
- Shipped rules: SLICE-004/FR-02, SLICE-007/INV-01
`

const caseText = `# Case: Let members renew a loan themselves

## As the customer would hear it

You can now renew a loan from your account, at any hour, without calling us. If you cannot renew, the page tells you why.

## Hard questions

- **Q-1:** Who would not want this?
  - Answer: Desk staff at the small branches, who use renewal calls to check on older members.
- **Q-2:** What does it cost if A-1 is wrong?
  - Answer: Calls fall less than we hope, and O-1 is not met.
- **Q-3:** What would make us stop?
  - Not answered: the product manager wants the first month's numbers first.
`

func edit(t *testing.T, text, old, replacement string) string {
	t.Helper()
	if !strings.Contains(text, old) {
		t.Fatalf("%q is not in the text", old)
	}
	return strings.Replace(text, old, replacement, 1)
}

func rulesOf(found []Finding, severity string) []string {
	var out []string
	for _, f := range found {
		if f.Severity == severity && !slices.Contains(out, f.Rule) {
			out = append(out, f.Rule)
		}
	}
	slices.Sort(out)
	return out
}

func hasError(t *testing.T, text, rule string, removed ...string) Finding {
	t.Helper()
	found, _ := Analyze(text, shippedRules, removed)
	for _, f := range found {
		if f.Severity == "error" && f.Rule == rule {
			return f
		}
	}
	t.Fatalf("no %s in %v", rule, found)
	return Finding{}
}

// TestBrief: the brief's grammar, its model, and every rule (0.38.1 BriefTest).
func TestBrief(t *testing.T) {
	t.Parallel()
	found, model := Analyze(briefText, shippedRules, nil)
	if len(found) != 0 {
		t.Fatalf("the brief passes: %v", found)
	}
	if *model.Title != "Let members renew a loan themselves" || len(model.Outcomes) != 2 || !strings.HasPrefix(*model.Outcomes[0].HowWeWouldKnow, "renewal calls at") {
		t.Fatalf("model: %+v", model)
	}
	a := model.Assumptions
	if *a[0].State != "assumed" || *a[1].State != "confirmed" || *a[1].ConfirmedBy != "the head of lending services" || *a[1].ConfirmedOn != "2026-11-18" {
		t.Fatalf("assumptions: %+v", a)
	}
	if c := model.Touches.Capabilities; c[0].Name != "Lending" || *c[0].EpicID != "EPIC-001" || c[1].EpicID != nil || len(model.Touches.ShippedRules) != 2 {
		t.Fatalf("touches: %+v", model.Touches)
	}
	if !slices.Equal(model.Sections, BriefSections) {
		t.Fatalf("sections: %v", model.Sections)
	}
	for _, name := range briefRequired {
		start := strings.Index(briefText, "## "+name)
		end := strings.Index(briefText[start+3:], "\n## ")
		cut := briefText[:start]
		if end >= 0 {
			cut += briefText[start+3+end+1:]
		}
		hasError(t, cut, "brief-missing-section")
	}
	hasError(t, edit(t, briefText, "Members with items on loan. Desk staff at Central.", "None."), "brief-empty-section")
	none := edit(t, briefText, "Changing how many times a loan can be renewed.", "None.")
	none = edit(t, none, "- Shipped rules: SLICE-004/FR-02, SLICE-007/INV-01", "- Shipped rules: None.")
	if found, model := Analyze(none, shippedRules, nil); len(rulesOf(found, "error")) != 0 || model.NotDoing != nil {
		t.Fatalf("None. where the grammar allows it: %v", found)
	}
	for _, how := range []string{"  - How we would know: not written yet", "  - How we would know:", "  - How we would know: TBD"} {
		f := hasError(t, edit(t, briefText, "  - How we would know: complaints about unexpected fines after a refused renewal fall to none in a quarter.", how), "brief-outcome-how")
		if !strings.Contains(f.Message, "O-2 has no way to know it happened") {
			t.Fatal(f.Message)
		}
	}
	vague, _ := Analyze(edit(t, briefText, "complaints about unexpected fines after a refused renewal fall to none in a quarter.", "members feel happier."), shippedRules, nil)
	if !slices.Contains(rulesOf(vague, "warning"), "brief-how-vague") || len(rulesOf(vague, "error")) != 0 {
		t.Fatalf("a vague how is a warning: %v", vague)
	}
	hasError(t, edit(t, briefText, "- **O-2:**", "- **O-1:**"), "brief-duplicate-id")
	for _, bad := range []string{"- **O1:**", "- **O-01:**", "- **o-2:**"} {
		hasError(t, edit(t, briefText, "- **O-2:**", bad), "brief-malformed-id")
	}
	hasError(t, edit(t, briefText, "SLICE-007/INV-01", "SLICE-7/INV-1"), "brief-malformed-id")
	if f := hasError(t, briefText, "brief-id-reused", "O-2"); !strings.Contains(f.Message, "O-2 was taken out of an earlier revision") {
		t.Fatal(f.Message)
	}
	hasError(t, edit(t, briefText, " (assumed, not confirmed)", ""), "brief-assumption-state")
	hasError(t, edit(t, briefText, "SLICE-007/INV-01", "SLICE-002/FR-01"), "brief-rule-not-in-force")
	hasError(t, edit(t, briefText, "SLICE-007/INV-01", "SLICE-009/FR-01"), "brief-rule-not-shipped")
	if found, _ := Analyze(briefText, nil, nil); len(found) != 0 {
		t.Fatalf("shipped rules not given are not checked: %v", found)
	}
	if f := hasError(t, edit(t, briefText, "Members renew without calling the library.", "Members renew through the renewal API endpoint."), "brief-technology"); !strings.Contains(f.Message, "names technology (api, endpoint)") {
		t.Fatal(f.Message)
	}
	token := "ghp_" + "A1b2C3d4E5f6G7h8I9j0K1l2M3n4O5p6Q7r8"
	if f := hasError(t, edit(t, briefText, "Desk staff at Central.", "Desk staff at Central. Their token is "+token+"."), "brief-secret"); strings.Contains(f.Message, token) {
		t.Fatal("a secret's value is never repeated")
	}
	warned := edit(t, briefText, "## Open questions\n\nNone.", "## Open questions\n\n- What does a member see when a renewal is refused?")
	warned = edit(t, warned, "has to call or come in.", "probably has to call or come in.")
	found, model = Analyze(warned, shippedRules, nil)
	if len(rulesOf(found, "error")) != 0 || !slices.Equal(rulesOf(found, "warning"), []string{"brief-hidden-assumption", "brief-open-question"}) || len(model.OpenQuestions) != 1 {
		t.Fatalf("warnings never errors: %v", found)
	}
	hasError(t, edit(t, briefText, "# Brief: Let members", "# Idea: Let members"), "brief-title")
	hasError(t, edit(t, briefText, "## Risks", "## Dangers"), "brief-heading")
	hasError(t, briefText+"\n## Problem\n\nAgain.\n", "brief-duplicate-section")
	hasError(t, edit(t, briefText, "A branch loses sight", "<what could go wrong> A branch loses sight"), "brief-placeholder")
	hasError(t, "", "brief-title")
}

// TestCase: the case's sentences and hard questions (0.38.1 CaseTest).
func TestCase(t *testing.T) {
	t.Parallel()
	_, brief := Analyze(briefText, shippedRules, nil)
	caseRules := func(text, severity string) []string {
		found, _ := AnalyzeCase(text, &brief)
		return rulesOf(found, severity)
	}
	found, model := AnalyzeCase(caseText, &brief)
	if len(found) != 0 || model.CustomerSentences != 2 || model.Answered != 2 || model.NotAnswered != 1 || model.Open != 0 ||
		!strings.HasPrefix(*model.Customer, "You can now renew a loan from your account") {
		t.Fatalf("the case passes: %v %+v", found, model)
	}
	if !slices.Contains(caseRules(edit(t, caseText, "  - Not answered: the product manager wants the first month's numbers first.\n", ""), "error"), "case-unanswered") {
		t.Fatal("a question not answered")
	}
	if got := caseRules(edit(t, caseText, "Not answered: the product manager wants the first month's numbers first.", "Not answered."), "error"); len(got) != 0 {
		t.Fatalf("not answered on purpose: %v", got)
	}
	if !slices.Contains(caseRules(edit(t, caseText, "  - Answer: Calls fall", "  - Answer: Yes.\n  - Answer: Calls fall"), "error"), "case-answer-line") {
		t.Fatal("two answers")
	}
	sentences := "You can now renew a loan from your account, at any hour, without calling us. If you cannot renew, the page tells you why."
	for _, replacement := range []string{"None.", "renew online", "One. Two. Three. Four. Five. Six. Seven."} {
		if !slices.Contains(caseRules(edit(t, caseText, sentences, replacement), "error"), "case-sentences") {
			t.Errorf("sentences: %q", replacement)
		}
	}
	for rule, text := range map[string]string{
		"case-missing-section": caseText[:strings.Index(caseText, "## Hard questions")],
		"case-empty-section":   caseText[:strings.Index(caseText, "- **Q-1:**")],
		"case-duplicate-id":    edit(t, caseText, "- **Q-2:**", "- **Q-1:**"),
		"case-malformed-id":    edit(t, caseText, "- **Q-2:**", "- **Q2:**"),
		"case-title":           edit(t, caseText, "# Case:", "# Pitch:"),
		"case-secret":          edit(t, caseText, "older members.", "older members. AKIA"+"ABCDEFGHIJKLMNOP"),
	} {
		if !slices.Contains(caseRules(text, "error"), rule) {
			t.Errorf("%s", rule)
		}
	}
	if !slices.Contains(caseRules(edit(t, caseText, "A-1 is wrong", "A-7 is wrong"), "warning"), "case-unknown-id") {
		t.Error("a reference the brief does not hold")
	}
	if !slices.Contains(caseRules(edit(t, caseText, "without calling us.", "through our new API."), "warning"), "case-technology") {
		t.Error("technology in the case")
	}
}
