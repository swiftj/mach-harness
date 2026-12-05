package belt_test

import (
	"testing"

	"mach/internal/policies"
)

// `policy list` reads the committed packs and changes nothing; what it prints is the form the spec validator takes. From
// 0.38.1's tests/test_mach_policy_packs.py CellTest.
func TestPolicyListReadsTheCommittedPacksOnly(t *testing.T) {
	t.Parallel()
	p := fixture(t, "groomed")
	p.Write("policies/privacy/policy.md", "---\nid: POL-privacy\ntitle: Privacy\nowner: Data protection officer (@acme/privacy)\nstatus: active\n"+
		"applies-to:\n  - all\n---\n\n# Privacy\n\n- **POL-privacy-01:** An invitation email MUST name the workspace that sent it.\n")
	p.Commit("privacy pack")
	r := p.Mach("policy", "list").OK()
	shown := map[string]any{}
	r.Into(&shown)
	packs, _ := shown["packs"].([]any)
	if shown["reads_only"] != true || len(packs) != 1 || s(packs[0].(map[string]any), "id") != "POL-privacy" {
		t.Fatalf("policy list: %v", shown)
	}
	validator, err := policies.ShapePacks([]byte(r.Stdout))
	if err != nil || len(validator.Packs) != 1 || validator.Packs[0].Owner == nil || *validator.Packs[0].Owner != "Data protection officer (@acme/privacy)" {
		t.Fatalf("the validator's input: %+v %v", validator, err)
	}
	if p.Exists(".factory/local") {
		t.Fatal("policy list wrote machine-local state")
	}
}
