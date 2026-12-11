package belt

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// A stop that waits for a person names the run skill's pages to read, and every page it names is one the skill has.
func TestAStopNamesThePagesToRead(t *testing.T) {
	for needs, want := range map[string][]string{
		"human-approval": {"references/decisions.md"},
		"answers":        {"references/decisions.md"},
		"parked":         {"references/decisions.md"},
		"adr-decision":   {"references/adr.md", "references/decisions.md"},
		"adr-baseline":   {"references/adr.md", "references/decisions.md"},
		"nothing":        nil,
		"worker-in-cell": nil,
		"taken-over":     nil,
		"interrupted":    nil,
	} {
		got := pagesFor(stop("LOCAL-001", nil, needs, "why"))
		if !slices.Equal(got, want) {
			t.Errorf("needs %s reads %v, want %v", needs, got, want)
		}
		for _, page := range got {
			if _, err := os.Stat(filepath.Join("..", "..", "..", "..", "..", "skills", "run", page)); err != nil {
				t.Errorf("needs %s names %s, which the run skill does not have", needs, page)
			}
		}
	}
	if got := pagesFor(workStep("LOCAL-001", nil, "build", "why")); got != nil {
		t.Errorf("a step of work reads %v", got)
	}
}
