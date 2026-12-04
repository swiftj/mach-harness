package qualify

import (
	"strings"
	"testing"
)

// Written from 0.38.1 tests/test_operator_decision_joined.py QualifiedAsAmendedTest: a slice whose spec a person's
// decision amended in the line no longer has the text the product manager approved, yet release qualification still
// lists that approval, by the revision the change record names, and says the slice was amended since.
func TestReleaseQualificationListsTheApprovalOfTheRevisionThatWasAmended(t *testing.T) {
	cases := []struct {
		name    string
		amended bool
		subject string
	}{
		{"as approved", false, "SLICE-001 revision 1"},
		{"amended in the line", true, "SLICE-001 revision 1, amended since in the factory by a person's decision"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			approved, _ := withoutHeader(fixtureSpec(t))
			if tc.amended { // the contract engineer took FR-09 out, as the person decided
				spec := w.p.Read(specFile)
				line := "- **FR-09:**"
				at := strings.Index(spec, line)
				if at < 0 {
					t.Fatal("the fixture's spec has no FR-09")
				}
				end := at + strings.Index(spec[at:], "\n") + 1
				w.p.Write(specFile, spec[:at]+spec[end:])
				w.p.Git("commit", "-q", "-am", "SLICE-001 r1 + amendment 1")
			}
			w.ledger["SLICE-001"] = Slice{Revision: ptr(int64(1)), SpecSHA256: digest([]byte(approved)), ApprovedBy: ptr("ada-pm"), Integrated: &Integrated{}}
			commit := w.land(land{revision: 1})
			w.withIntegration()
			w.scan(commit, nil, nil, nil)
			w.qualify("SLICE-001", "--release", "r1")
			data := w.readiness("r1")
			if len(data.Slices) != 1 || data.Slices[0].ChangeRecord == nil {
				t.Fatalf("the change record counts: %+v", data.Slices)
			}
			var found []Approval
			for _, a := range data.HumanApprovals {
				if a.Kind == "product.slice_approval" {
					found = append(found, a)
				}
			}
			if len(found) != 1 || found[0].By == nil || *found[0].By != "ada-pm" || found[0].Subject != tc.subject {
				t.Errorf("%+v", found)
			}
		})
	}
	// A revision the change record does not name is not taken for it.
	t.Run("another revision", func(t *testing.T) {
		w := newWorld(t)
		w.ledger["SLICE-001"] = Slice{Revision: ptr(int64(2)), SpecSHA256: strings.Repeat("d", 64), ApprovedBy: ptr("ada-pm"), Integrated: &Integrated{}}
		commit := w.land(land{revision: 1})
		w.withIntegration()
		w.scan(commit, nil, nil, nil)
		w.qualify("SLICE-001", "--release", "r1")
		for _, a := range w.readiness("r1").HumanApprovals {
			if a.Kind == "product.slice_approval" {
				t.Errorf("an approval of another revision is listed: %+v", a)
			}
		}
	})
}
