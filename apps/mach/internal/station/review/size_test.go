package review

import (
	"strings"
	"testing"
)

// The packet says how big the change is by kind of file, with the product files in the order of the plan's tasks,
// and a change within the project's size for one review is not large.
func TestThePacketCarriesTheChangesSize(t *testing.T) {
	t.Parallel()
	r := begin(t, "", nil)
	p := r.packet()
	size, ok := p["size"].(map[string]any)
	if !ok {
		t.Fatalf("the packet has no size: %v", p["size"])
	}
	totals := size["totals"].(map[string]any)
	product := totals["product"].(map[string]any)
	if num(product["files"]) != 1 || num(product["lines"]) == 0 || num(totals["files"]) < num(product["files"]) {
		t.Fatalf("totals %v", totals)
	}
	byTask := size["product_by_task"].([]any)
	first := byTask[0].(map[string]any)
	eq(t, first["task"].(string), "T02", "the first task with product code")
	eq(t, first["files"].([]any)[0].(map[string]any)["path"].(string), "app/invite.py", "its file")
	eq(t, num(size["large_change_lines"]), 2000, "the default size for one review")
	if _, ok := p["large"]; ok {
		t.Error("a change within the size is marked large")
	}
	has(t, size["sentence"].(string), "of product code in 1 file.")
}

// Past review.large_change_lines the packet says the change is large, and a person's approval records the size it
// approved and says, in one sentence, that it is past the project's size for one review. It is never refused.
func TestALargeChangeIsApprovedWithItsSizeSaid(t *testing.T) {
	t.Parallel()
	r := awaiting(t, map[string]any{"review": map[string]any{"large_change_lines": 1}})
	eq(t, r.packet()["large"].(bool), true, "large")
	done := r.ok("approve-human", ticket, "--by", "Dana Smith")
	eq(t, done["outcome"].(string), "APPROVED", "approved all the same")
	words := done["size_words"].(string)
	has(t, words, "of product code in 1 file")
	has(t, words, "past the project's size for one review (1 line of product code): the reviewer's guide in the pull request, or the change record, gives a reading order.")
	size := r.decision()["human_approval"].(map[string]any)["size"].(map[string]any)
	if num(size["product_files"]) != 1 || num(size["product_lines"]) == 0 || num(size["total_lines"]) < num(size["product_lines"]) || size["large"] != true {
		t.Fatalf("human_approval.size %v", size)
	}
}

// A change within the size records its size too, and the sentence says only the size.
func TestAnApprovalRecordsTheSizeItApproved(t *testing.T) {
	t.Parallel()
	r := awaiting(t, nil)
	done := r.ok("approve-human", ticket, "--by", "Dana Smith")
	words := done["size_words"].(string)
	has(t, words, "The change is ")
	if strings.Contains(words, "past") || strings.Contains(words, "reading order") {
		t.Fatalf("size_words %q", words)
	}
	if _, ok := r.decision()["human_approval"].(map[string]any)["size"].(map[string]any)["large"]; ok {
		t.Error("a change within the size is not marked large")
	}
}
