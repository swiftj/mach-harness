package rules

import (
	"slices"
	"strings"
	"testing"
)

// 0.38.1's tests/test_mach_product_order.py::TakeRulesTest
func TestSliceTakeCheck(t *testing.T) {
	why := "Teammates are invited by email, so a teammate joins without an admin.\n"
	spec := "# SLICE-007: Invite a teammate\n\nAn admin invites a teammate by email.\n"
	body := must(SliceIssueBody(SliceBodyFields{SliceID: "SLICE-007", Revision: 2, Epic: 41, Why: why, Spec: spec}))
	approvalAt := func(revision int) string {
		return must(ApprovalComment(ApprovalFields{SliceID: "SLICE-007", Revision: revision, Login: "ada-pm", SpecSHA256: SHA256Hex(spec), WhySHA256: SHA256Hex(why)}))
	}
	approval := approvalAt(2)
	issue := Issue{State: "OPEN", Labels: []string{SliceLabel, "mach:ready"}, Body: body}
	good := SliceTakeCheck(issue, []Comment{{Login: "ada-pm", Body: approval}})
	if good.Problem != "" || good.ApprovedBy != "ada-pm" || good.Spec == nil || *good.Spec != spec || good.Why == nil || *good.Why != why ||
		good.Marker == nil || good.Marker.Revision != 2 {
		t.Fatalf("%+v", good)
	}
	with := func(change func(*Issue)) Issue {
		i := issue
		i.Labels = slices.Clone(issue.Labels)
		change(&i)
		return i
	}
	cases := []struct {
		what     string
		issue    Issue
		comments []Comment
		want     string
	}{
		{"no slice label", with(func(i *Issue) { i.Labels = []string{"mach:ready"} }), nil, "not_ours"},
		{"not a body Product Studio wrote", with(func(i *Issue) { i.Body = "text" }), nil, "not_ours"},
		{"closed", with(func(i *Issue) { i.State = "CLOSED" }), nil, "shipped"},
		{"edited", with(func(i *Issue) { i.Body = strings.Replace(body, "teammate", "stranger", 1) }), nil, "edited"},
		{"approved by an account it does not name", issue, []Comment{{Login: "ben-pm", Body: approval}}, "no_approval"},
		{"an approval of an older revision", issue, []Comment{{Login: "ada-pm", Body: approvalAt(1)}}, "no_approval"},
	}
	for _, c := range cases {
		got := SliceTakeCheck(c.issue, c.comments)
		eq(t, got.Problem, c.want, c.what)
		if c.want != "" && (got.Spec != nil || got.Why != nil) {
			t.Errorf("%s: the text is given only when it can be taken", c.what)
		}
	}
}

// 0.38.1's tests/test_mach_product_order.py::TakeRulesTest
func TestEpicCriteriaAreReadFromAnEpicProductStudioWrote(t *testing.T) {
	criteria := []string{"Only invited people can join", "Admins see who joined"}
	body := must(EpicIssueBody("EPIC-001", criteria, []EpicTask{{Number: 5, SliceID: "SLICE-001"}}, true))
	if got := EpicCriteria(body); !slices.Equal(got, criteria) {
		t.Errorf("%v\n%s", got, body)
	}
	if got := EpicCriteria("## Done when\n- not ours\n"); len(got) != 0 {
		t.Errorf("a body without the epic's marker: %v", got)
	}
}
