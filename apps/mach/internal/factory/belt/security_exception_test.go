package belt_test

import (
	"encoding/json/v2"
	"os"
	"testing"
)

// 0.38.1's tests/test_security_exception.py::MergeTest (the belt's part): an approved ticket whose security exception expired is
// a stop for a person, never a merge; a renewal in force sends it on to the merge again.
func TestAnExpiredSecurityExceptionIsAStopAndARenewalSendsItToTheMerge(t *testing.T) {
	t.Parallel()
	yesterday := "2026-12-03" // the fixture's clock is 2026-12-04
	cases := []struct {
		name          string
		items         []map[string]any
		action, needs string
	}{
		{"expired", []map[string]any{{"round": "2", "seat": "product", "index": 1, "by": "Dana Smith", "expires": yesterday}}, "stop", "security-exception-expired"},
		{"renewed", []map[string]any{{"round": "2", "seat": "product", "index": 1, "by": "Dana Smith", "expires": yesterday},
			{"round": "2", "seat": "product", "index": 1, "by": "Lee Park", "expires": "2026-12-11", "renews": 0}}, "merge", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := fixture(t, "approved")
			path := p.Path(".factory", "worktrees", ticketID, "review", "decision.json")
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			d := map[string]any{}
			if err := json.Unmarshal(data, &d); err != nil {
				t.Fatal(err)
			}
			head, _ := d["head"].(string)
			for _, item := range tc.items {
				item["head"] = head
			}
			d["exceptions"] = tc.items
			p.Record(".factory/worktrees/"+ticketID+"/review/decision.json", d)
			got := answer(p.Mach("next", ticketID))
			if s(got, "action") != tc.action || s(got, "needs") != tc.needs {
				t.Fatalf("next: action %q needs %q reason %q", s(got, "action"), s(got, "needs"), s(got, "reason"))
			}
		})
	}
}
