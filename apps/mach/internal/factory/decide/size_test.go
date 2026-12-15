package decide

import (
	"strings"
	"testing"
)

// A ticket awaiting a person's approval shows the size of the change in its situation, and past the project's size
// for one review, says where a reading order is. A round with no size in its packet shows none.
func TestWaitingForApprovalShowsTheChangesSize(t *testing.T) {
	f := newFx(t)
	f.cell(ticket, map[string]any{"stage": "awaiting-human"})
	findings(f, 1)
	if item := f.one(); item.Situation.Size != nil {
		t.Fatalf("a round without a size shows %+v", item.Situation.Size)
	}
	f.write(ticket, "review/round-1/packet.json", map[string]any{"ticket_id": ticket, "large": true,
		"size": map[string]any{"totals": map[string]any{"files": 257, "lines": 39000, "product": map[string]any{"files": 134, "lines": 7500}},
			"large_change_lines": 2000}})
	size := f.one().Situation.Size
	if size == nil || size.ProductLines != 7500 || size.ProductFiles != 134 || size.TotalLines != 39000 || !size.Large {
		t.Fatalf("size %+v", size)
	}
	if want := "The change is 7,500 lines of product code in 134 files, 39,000 lines in all, past the project's size for one review " +
		"(2,000 lines of product code)"; !strings.HasPrefix(size.Words, want) {
		t.Errorf("words %q", size.Words)
	}
}
