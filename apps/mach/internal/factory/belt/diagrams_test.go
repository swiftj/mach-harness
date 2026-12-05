package belt_test

import (
	"os"
	"slices"
	"strings"
	"testing"

	"mach/internal/adr"
)

// From 0.38.1's tests/test_diagrams.py NewTest: adr new draws a diagram under the decision, and refuses one the rules do not
// allow, writing nothing.

const dgFlow = "flowchart LR\n  Web[Web app] --> API[Invitations API]\n  API --> Store[(Invitations store)]"

var dgArgs = []string{"adr", "new", "--title", "Route invitations through one service", "--context", "Two parts send invitations today.",
	"--decision", "One invitations service sends them all."}

func TestADRNewDrawsTheDiagramUnderTheDecision(t *testing.T) {
	t.Parallel()
	p := fixture(t, "groomed")
	written := answer(p.Mach(append(slices.Clone(dgArgs), "--diagram", dgFlow)...))
	text := p.Read(s(written, "file"))
	if !strings.Contains(text, "One invitations service sends them all.\n\n```mermaid\n"+dgFlow+"\n```\n") {
		t.Fatalf("%s", text)
	}
	if rec := adr.Parse(text, s(written, "file")); rec.StatusText() != "proposed" || len(rec.Problems) != 0 {
		t.Fatalf("the file still reads as an ADR: %v", rec.Problems)
	}
}

func TestADRNewRefusesADiagramItDoesNotAllowAndWritesNothing(t *testing.T) {
	t.Parallel()
	p := fixture(t, "groomed")
	names := func() []string {
		entries, _ := os.ReadDir(p.Path("docs", "adr"))
		var out []string
		for _, e := range entries {
			out = append(out, e.Name())
		}
		return out
	}
	before := names()
	for _, tc := range []struct{ diagram, want string }{{"gantt\n  title When", "opens with 'gantt'"},
		{"```mermaid\n" + dgFlow + "\n```", "without the ``` lines"}, {dgFlow + "\n  click Web callback", "carries a click action"}} {
		if msg, _ := p.Mach(append(slices.Clone(dgArgs), "--diagram", tc.diagram)...).Refused("adr-diagram"); !strings.Contains(msg, tc.want) {
			t.Errorf("%s: %s", tc.want, msg)
		}
	}
	if !slices.Equal(names(), before) {
		t.Fatalf("%v, was %v", names(), before)
	}
}
