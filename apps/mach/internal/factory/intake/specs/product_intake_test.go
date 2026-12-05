package specs

import (
	"strings"
	"testing"
)

// 0.38.1's tests/test_mach_product_intake.py::RulesTest: the header line MACH writes under a committed spec's title is plain
// text (an epic title cannot open an HTML comment in it), and the approved text comes back from it exactly.
func TestTheSpecHeaderRoundTripsAndCarriesNoMarkup(t *testing.T) {
	spec := "# SLICE-007: Invite a teammate by email\n\n## Summary\n\nText.\n"
	header := Header(Epic{ID: "EPIC-002", Title: "Billing <!-- x --> (v2)", Issue: 41}, 57, nil)
	if header != "> Epic: Billing -- x -- v2 (EPIC-002, issue #41). Slice issue: #57." {
		t.Fatalf("%q", header)
	}
	text, err := WithHeader(spec, header)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, "<!--") {
		t.Fatalf("%q", text)
	}
	back, read := WithoutHeader(text)
	if back != spec || read == nil || read.EpicID != "EPIC-002" || read.EpicIssue != 41 || read.Issue != 57 {
		t.Fatalf("%q %+v", back, read)
	}
	if back, read := WithoutHeader(spec); back != spec || read != nil {
		t.Fatalf("%q %+v", back, read)
	}
}
