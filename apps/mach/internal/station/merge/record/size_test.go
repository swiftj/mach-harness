package record

import (
	"strings"
	"testing"

	"mach/internal/changesize"
)

// The record's Size section gives the numbers by kind of file, no file lists, and its facts carry the same totals,
// which release qualification's reader still accepts. Without a size there is no section and the fact is null.
func TestTheRecordSaysTheChangesSize(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	size := &changesize.Totals{Files: 257, Added: 38000, Deleted: 1000, Lines: 39000,
		Product: changesize.Count{Files: 134, Added: 7000, Deleted: 500, Lines: 7500},
		Tests:   changesize.Count{Files: 101, Added: 15000, Deleted: 200, Lines: 15200}}
	text := Render(Input{Root: root, Ticket: "LOCAL-014", Cell: Of(map[string]any{}), Size: size})
	for _, want := range []string{"## Size", "7,500 lines of product code in 134 files.",
		"- Product code: 7,500 lines in 134 files (7,000 added, 500 deleted)", "- Tests: 15,200 lines in 101 files (15,000 added, 200 deleted)",
		"- In all: 39,000 lines in 257 files (38,000 added, 1,000 deleted)"} {
		if !strings.Contains(text, want) {
			t.Errorf("the record lacks %q", want)
		}
	}
	facts := ReadFacts(text)
	if facts == nil {
		t.Fatal("the facts are not read back")
	}
	if got := facts["size"].(map[string]any)["product"].(map[string]any)["lines"]; got != float64(7500) {
		t.Errorf("size.product.lines = %v", got)
	}
	plain := Render(Input{Root: root, Ticket: "LOCAL-014", Cell: Of(map[string]any{})})
	if strings.Contains(plain, "## Size") || ReadFacts(plain) == nil || ReadFacts(plain)["size"] != nil {
		t.Error("a record with no size has a Size section, or a size fact")
	}
}
