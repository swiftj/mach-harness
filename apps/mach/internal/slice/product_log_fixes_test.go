package slice

import (
	"strings"
	"testing"
)

func mentionsOf(findings []Finding) []Finding {
	var out []Finding
	for _, f := range findings {
		if f.Rule == "undeclared-slice-dependency" {
			out = append(out, f)
		}
	}
	return out
}

// 0.38.1's tests/test_product_log_fixes.py::SliceMentionTest (log #27): a spec that names another slice it does not depend on
// is warned about, where the dependencies are known; a declared dependency, no list, deferred items and code say
// nothing.
func TestASpecNamingASliceItDoesNotDependOnIsWarnedAbout(t *testing.T) {
	t.Parallel()
	assumption := "## Assumptions\n\n"
	named := swap(t, fixture(t), assumption, assumption+"- The invitation uses the team list from SLICE-009 and SLICE-009's roles.\n")
	found := mentionsOf(Validate(named, fixtureName, Options{Dependencies: []string{}}))
	if len(found) != 1 || found[0].Severity != "warning" || !strings.Contains(found[0].Message, "names SLICE-009, which SLICE-001 does not depend on") {
		t.Fatalf("%+v", found)
	}
	if got := mentionsOf(Validate(named, fixtureName, Options{Dependencies: []string{"SLICE-009"}})); len(got) != 0 {
		t.Errorf("a declared dependency: %+v", got)
	}
	if got := mentionsOf(Validate(named, fixtureName, Options{})); len(got) != 0 {
		t.Errorf("no list of dependencies: %+v", got)
	}
	code := swap(t, fixture(t), assumption, assumption+"- Uses `SLICE-007` only as an example name.\n")
	if got := mentionsOf(Validate(code, fixtureName, Options{Dependencies: []string{}})); len(got) != 0 {
		t.Errorf("code: %+v", got)
	}
	// The fixture defers three items to SLICE-002, SLICE-003 and SLICE-004 under "Out of scope".
	if !strings.Contains(fixture(t), "(Deferred to SLICE-002)") {
		t.Fatal("the fixture no longer defers to another slice")
	}
	if got := mentionsOf(Validate(fixture(t), fixtureName, Options{Dependencies: []string{}})); len(got) != 0 {
		t.Errorf("deferred items: %+v", got)
	}
}
