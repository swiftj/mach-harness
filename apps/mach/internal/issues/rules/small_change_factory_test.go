package rules

import (
	"strings"
	"testing"
)

// From 0.38.1's tests/test_small_change_factory.py::HandoffRulesTest: the slice issue's marker and the approval comment carry a
// small change's record as identifiers, beside the approved text's SHA-256, never inside it; a slice that is not small
// is written and read as before; a record out of its form is refused; an approval of another kind is not accepted.

const (
	handoffWhy  = "## Why\n\nA reason.\n"
	handoffBody = "# SLICE-004: A spec\n"
	handoffWhen = "2026-11-22T10:00:00Z"
)

func sp(s string) *string { return &s }

func smallFix() *Small {
	return &Small{Kind: "small", Change: "fix", ShippedRule: sp("SLICE-003/FR-02")}
}

func smallAdjustment() *Small { return &Small{Kind: "small", Change: "adjustment"} }

func TestASmallChangeRoundTripsThroughTheMarkerAndTheApproval(t *testing.T) {
	t.Parallel()
	byRule, asked := smallAdjustment(), smallFix()
	byRule.Widened = &Widened{Rule: sp("requirements"), At: handoffWhen}
	asked.Widened = &Widened{At: handoffWhen}
	for _, record := range []*Small{smallFix(), smallAdjustment(), byRule, asked} {
		body := must(SliceIssueBody(SliceBodyFields{SliceID: "SLICE-004", Revision: 2, Epic: 7, Depends: []int{5}, Why: handoffWhy, Spec: handoffBody,
			Jira: "ABC-12", Small: record}))
		parsed := ParseSliceBody(body)
		if parsed == nil || !parsed.Intact || !parsed.Small.Equal(record) || *parsed.Why != handoffWhy || *parsed.Spec != handoffBody || *parsed.Jira != "ABC-12" {
			t.Fatalf("%+v from\n%s", parsed, body)
		}
		// The text's hashes are the text's alone: the kind is beside them.
		if parsed.SpecSHA256 != SHA256Hex(handoffBody) || parsed.WhySHA256 != SHA256Hex(handoffWhy) {
			t.Fatalf("the kind is inside the hashes: %+v", parsed)
		}
		approval := must(ApprovalComment(ApprovalFields{SliceID: "SLICE-004", Revision: 2, Login: "ada-pm", SpecSHA256: parsed.SpecSHA256,
			WhySHA256: parsed.WhySHA256, Jira: "ABC-12", Small: record}))
		if found := Approvals(approval); len(found) != 1 || !found[0].Small.Equal(record) {
			t.Fatalf("%+v", found)
		}
		if !strings.Contains(approval, "- Small change: ") {
			t.Fatalf("no visible line:\n%s", approval)
		}
	}
	body := must(SliceIssueBody(SliceBodyFields{SliceID: "SLICE-004", Revision: 1, Epic: 7, Why: handoffWhy, Spec: handoffBody, Small: asked}))
	if !strings.Contains(body, " kind=small change=fix rule=SLICE-003/FR-02 widened=asked@2026-11-22T10:00:00Z -->") {
		t.Fatalf("%s", body)
	}
}

func TestASliceThatIsNotSmallIsHandedOverAsBefore(t *testing.T) {
	t.Parallel()
	body := must(SliceIssueBody(SliceBodyFields{SliceID: "SLICE-004", Revision: 1, Epic: 7, Why: handoffWhy, Spec: handoffBody}))
	if strings.Contains(body, "kind=") || ParseSliceBody(body).Small != nil {
		t.Fatalf("%s", body)
	}
	approval := must(ApprovalComment(ApprovalFields{SliceID: "SLICE-004", Revision: 1, Login: "ada-pm", SpecSHA256: strings.Repeat("0", 64),
		WhySHA256: strings.Repeat("1", 64)}))
	if strings.Contains(approval, "kind=") || strings.Contains(approval, "Small change") || Approvals(approval)[0].Small != nil {
		t.Fatalf("%s", approval)
	}
}

func TestASmallChangeRecordOutOfItsFormIsRefused(t *testing.T) {
	t.Parallel()
	bad := map[string]*Small{
		"a fix without its rule":         {Kind: "small", Change: "fix"},
		"an adjustment naming a rule":    {Kind: "small", Change: "adjustment", ShippedRule: sp("SLICE-003/FR-02")},
		"another change":                 {Kind: "small", Change: "rewrite", ShippedRule: sp("SLICE-003/FR-02")},
		"a rule code that is not a code": {Kind: "small", Change: "fix", ShippedRule: sp("SLICE-003/FR-02"), Widened: &Widened{Rule: sp("Risk!"), At: handoffWhen}},
		"a time that is not a time":      {Kind: "small", Change: "fix", ShippedRule: sp("SLICE-003/FR-02"), Widened: &Widened{Rule: sp("risk"), At: "yesterday"}},
		"asked written as a rule":        {Kind: "small", Change: "fix", ShippedRule: sp("SLICE-003/FR-02"), Widened: &Widened{Rule: sp("asked"), At: handoffWhen}},
		"another kind":                   {Kind: "big", Change: "adjustment"},
	}
	for name, record := range bad {
		if IsSmallRecord(record) {
			t.Errorf("%s: taken as in its form", name)
		}
		if _, err := SliceIssueBody(SliceBodyFields{SliceID: "SLICE-004", Revision: 1, Epic: 7, Why: handoffWhy, Spec: handoffBody, Small: record}); err == nil {
			t.Errorf("%s: written into a marker", name)
		}
	}
	body := must(SliceIssueBody(SliceBodyFields{SliceID: "SLICE-004", Revision: 1, Epic: 7, Why: handoffWhy, Spec: handoffBody, Small: smallFix()}))
	if edited := strings.Replace(body, " rule=SLICE-003/FR-02", "", 1); ParseSliceBody(edited).Intact { // a fix with no rule
		t.Fatal("an edited marker is intact")
	}
}

func TestAnApprovalOfAnotherKindIsNotAccepted(t *testing.T) {
	t.Parallel()
	body := must(SliceIssueBody(SliceBodyFields{SliceID: "SLICE-004", Revision: 1, Epic: 7, Why: handoffWhy, Spec: handoffBody, Small: smallAdjustment()}))
	parsed := ParseSliceBody(body)
	issue := Issue{State: "open", Labels: []string{SliceLabel, ReadyLabel}, Body: body}
	id := int64(3001)
	events := []LabelEvent{{Event: "labeled", Label: ReadyLabel, Login: "ada-pm", ID: &id, Type: "User", At: handoffWhen}}
	comment := func(record *Small) []Comment {
		text := must(ApprovalComment(ApprovalFields{SliceID: "SLICE-004", Revision: 1, Login: "ada-pm", SpecSHA256: parsed.SpecSHA256,
			WhySHA256: parsed.WhySHA256, Small: record}))
		return []Comment{{Login: "ada-pm", ID: &id, Type: "User", CreatedAt: handoffWhen, UpdatedAt: handoffWhen, Body: text}}
	}
	perm := &Permission{RoleName: "write"}
	if d := SliceAcceptance(issue, events, comment(smallAdjustment()), perm, nil, false); d.State != "accepted" {
		t.Fatalf("%+v", d)
	}
	widened := smallAdjustment()
	widened.Widened = &Widened{Rule: sp("risk"), At: handoffWhen}
	for _, other := range []*Small{nil, widened} {
		if d := SliceAcceptance(issue, events, comment(other), perm, nil, false); d.State != "not_accepted" || d.Reason != SliceNotAccepted["small_changed"] {
			t.Errorf("approved as %+v: %+v", other, d)
		}
	}
}
