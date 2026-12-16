package rules

import (
	"strings"
	"testing"
)

// TestAProposalIsToldFromAReadySliceByItsMarker: a shared draft's body carries the marker with stage=proposed, reads
// back intact with its why and spec, and is not a ready slice's body; a placeholder holds its line alone; text changed
// by hand is not intact; a slice marked ready has no stage.
func TestAProposalIsToldFromAReadySliceByItsMarker(t *testing.T) {
	t.Parallel()
	body := must(ProposalIssueBody(ProposalBodyFields{SliceID: "SLICE-064", Revision: 1, Epic: 12, Depends: []int{7}, Why: "Admins wait.\n", Spec: "# SLICE-064: X\n"}))
	if !strings.Contains(body, " stage=proposed -->\n") || !strings.Contains(body, ProposalLead) || !strings.Contains(body, ProposalSpecHeading) {
		t.Fatalf("body: %q", body)
	}
	m := ParseSliceBody(body)
	if m == nil || m.Stage != StageProposed || !m.Intact || *m.Why != "Admins wait.\n" || *m.Spec != "# SLICE-064: X\n" || m.Epic != 12 || m.Depends[0] != 7 {
		t.Fatalf("read back: %+v", m)
	}
	if m := ParseSliceBody(strings.Replace(body, "Admins wait.", "Admins wait a day.", 1)); m == nil || m.Intact {
		t.Fatalf("changed by hand reads as intact: %+v", m)
	}
	empty := must(ProposalIssueBody(ProposalBodyFields{SliceID: "SLICE-065", Revision: 1, Epic: 12}))
	if m := ParseSliceBody(empty); m == nil || !m.Intact || *m.Why != "" || *m.Spec != "" || !strings.HasSuffix(empty, PlaceholderLine) {
		t.Fatalf("placeholder: %q %+v", empty, m)
	}
	if m := ParseSliceBody(strings.TrimSuffix(empty, "\n")); m == nil || !m.Intact {
		t.Fatal("a placeholder whose last newline GitHub dropped is still intact")
	}
	ready := must(SliceIssueBody(SliceBodyFields{SliceID: "SLICE-064", Revision: 1, Epic: 12, Why: "w\n", Spec: "s\n"}))
	if m := ParseSliceBody(ready); m == nil || m.Stage != "" || !m.Intact {
		t.Fatalf("a ready slice: %+v", m)
	}
	adopted := must(AdoptedIssueBody("SLICE-011", 12, "", "# SLICE-011: Old\n"))
	if m := ParseSliceBody(adopted); m == nil || m.Stage != StageAdopted || !m.Intact || *m.Spec != "# SLICE-011: Old\n" {
		t.Fatalf("adopted: %+v", m)
	}
	if _, err := SliceMarker(SliceMarkerFields{SliceID: "SLICE-001", Revision: 1, Epic: 1, SpecSHA256: SHA256Hex(""), WhySHA256: SHA256Hex(""), Stage: "ready"}); err == nil {
		t.Fatal("a stage that is not proposed or adopted was written")
	}
}

// TestAProposalOpensAsADraft: the take check names a proposal, with its text, and never an approval; an adopted
// slice opens with its text and nobody named as approving it.
func TestAProposalOpensAsADraft(t *testing.T) {
	t.Parallel()
	body := must(ProposalIssueBody(ProposalBodyFields{SliceID: "SLICE-064", Revision: 1, Epic: 12, Why: "w\n", Spec: "s\n"}))
	take := SliceTakeCheck(Issue{State: "open", Labels: []string{SliceLabel, ProposedLabel}, Body: body}, nil)
	if take.Problem != "proposed" || take.Spec == nil || *take.Spec != "s\n" || take.ApprovedBy != "" {
		t.Fatalf("take: %+v", take)
	}
	adopted := must(AdoptedIssueBody("SLICE-011", 12, "", "s\n"))
	take = SliceTakeCheck(Issue{State: "open", Labels: []string{SliceLabel}, Body: adopted}, nil)
	if take.Problem != "" || take.Spec == nil || take.ApprovedBy != "" {
		t.Fatalf("adopted: %+v", take)
	}
}

func TestAnAssignmentIsGitHubLoginsOnly(t *testing.T) {
	t.Parallel()
	args, err := AssignArgs("acme/app", 41, []string{"pm-two"}, []string{"pm-one"})
	if err != nil || strings.Join(args, " ") != "issue edit 41 --repo acme/app --add-assignee pm-two --remove-assignee pm-one" {
		t.Fatalf("%v %v", args, err)
	}
	for _, bad := range [][]string{{"--repo=x"}, {"a b"}, {""}} {
		if _, err := AssignArgs("acme/app", 41, bad, nil); err == nil {
			t.Errorf("%q was taken as a login", bad)
		}
	}
	if _, err := AssignArgs("acme/app", 41, nil, nil); err == nil {
		t.Error("an assignment that changes nothing was written")
	}
}
