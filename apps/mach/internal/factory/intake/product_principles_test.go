package intake

import (
	"testing"

	"mach/internal/issues/rules"
	"mach/internal/testkit"
)

// 0.38.1's tests/test_mach_product_principles.py::IntakeTest, 0.38.1's tests/test_mach_technical_needs.py::IntakeTest: the published
// principles (product/ready/PRINCIPLES/) and technical needs (product/ready/NEEDS/) sit beside the slices' ready
// folders, and intake never takes either for a slice nor lists it as not accepted.
func TestThePrinciplesAndNeedsFoldersAreNotSlices(t *testing.T) {
	t.Parallel()
	principles := []rules.Principle{{ID: "PP-01", Title: "Versions stay as published", Statement: "A published version MUST NOT be edited in place.",
		Reason: "Readers rely on what they saw.", Status: "active", Revision: 1}}
	needs := []rules.Need{{NeedID: "TN-01", Kind: "people", Statement: "About two hundred staff use it from two offices, busiest on Monday mornings.",
		Why: "It sets the size.", Status: "active", Revision: 1}}
	cases := []struct {
		name, path string
		record     map[string]any
	}{
		{"principles", "product/ready/PRINCIPLES/principles.json",
			map[string]any{"schema_version": 1, "revision": 1, "sha256": rules.PrinciplesSHA256(principles), "principles": principles}},
		{"needs", "product/ready/NEEDS/needs.json",
			map[string]any{"schema_version": 1, "revision": 1, "sha256": rules.NeedsSHA256(needs), "needs": needs, "none": []string{}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p := testkit.New(t)
			readyFolder(t, p, "SLICE-001", []string{})
			p.Record(c.path, c.record)
			p.Commit("Ready a slice and the " + c.name)
			p.Root = tree(standIns())
			var rep Report
			p.Mach("product", "intake").OK().Into(&rep)
			if len(rep.Created) != 1 || rep.Created[0].SliceID != "SLICE-001" {
				t.Errorf("created %+v", rep.Created)
			}
			if len(rep.NotAccepted) != 0 {
				t.Errorf("not accepted %+v", rep.NotAccepted)
			}
		})
	}
}
