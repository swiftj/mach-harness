package record

import (
	"slices"
	"strings"
	"testing"
)

// tests/test_design_mocks.py::ChangeRecordTest: the change record lists each design mock with its SHA-256, what it
// is for, whether it binds, and the verifier's result with the differences seen.
func TestTheRecordListsEachMocksHashAndResult(t *testing.T) {
	t.Parallel()
	digest := strings.Repeat("c", 64)
	lines := mockLines(text{}, Of(map[string]any{
		"MOCK-1": map[string]any{"sha256": digest, "for": "AC-02", "binding": true, "result": "differs",
			"differences": []any{"The Send button is missing."}},
		"MOCK-2": map[string]any{"sha256": "nope", "for": nil, "binding": false, "result": "matches"},
	}))
	joined := strings.Join(lines, "\n")
	for _, want := range []string{"- MOCK-1: SHA-256 `" + digest + "`, for AC-02, binding: differs. The Send button is missing.",
		"- MOCK-2: SHA-256 (not recorded), for the whole slice: matches."} {
		if !slices.Contains(lines, want) {
			t.Errorf("missing %q in\n%s", want, joined)
		}
	}
	if got := mockLines(text{}, Of(nil)); len(got) != 0 {
		t.Errorf("no mocks gave %q", got)
	}
}
