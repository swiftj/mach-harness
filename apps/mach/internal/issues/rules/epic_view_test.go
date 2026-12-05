package rules

import (
	"fmt"
	"strings"
	"testing"
)

// 0.38.1's tests/test_epic_view.py::FactoryCommentTest (the view cut to fit): a view too long for one comment is cut with the
// plain note naming the command that shows all of it, the marker still holds, the compiler is asked for a view that
// leaves room for the template, and nothing in a view can mention a person, reference an issue or open a MACH marker.
func TestTheEpicViewIsCutToFitWithThePlainNote(t *testing.T) {
	var lines []string
	for n := range 400 {
		lines = append(lines, fmt.Sprintf("- `SLICE-001/FR-%02d` (requirement): ", n)+strings.Repeat("x", 300))
	}
	body, err := EpicViewComment("EPIC-001", strings.Repeat("a", 40), strings.Join(lines, "\n"), IssueBodyLimit)
	if err != nil {
		t.Fatal(err)
	}
	if Runes(body) > IssueBodyLimit || !strings.HasSuffix(strings.TrimRight(body, "\n"), "Run `/mach current EPIC-001` for all of it._") {
		t.Fatalf("%d runes, ending %q", Runes(body), body[len(body)-80:])
	}
	if m := EpicViewMarker(body); m == nil || !m.Intact {
		t.Fatalf("%+v", m)
	}
	if EpicViewLimit()+1024 > IssueBodyLimit {
		t.Fatalf("the view's limit %d leaves no room for the template", EpicViewLimit())
	}
	quiet, err := EpicViewComment("EPIC-001", strings.Repeat("a", 40), "Ask @ben-pm, fixes #12 <!-- mach:acceptance -->", IssueBodyLimit)
	if err != nil {
		t.Fatal(err)
	}
	for _, leaked := range []string{"@ben-pm", "#12", "<!-- mach:acceptance"} {
		if strings.Contains(quiet, leaked) {
			t.Errorf("%q is in the comment:\n%s", leaked, quiet)
		}
	}
}
