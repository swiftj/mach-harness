package belt_test

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"mach/internal/testkit"
)

// 0.38.1's tests/test_mach_product_isolation.py::LineIsUnchangedTest: the belt names the same next step, headless or not, for
// the ticket and for another, and the same status, whether or not an approved ready folder and an enabled machine-local
// Factory policy are present. Neither makes a ticket.
func TestTheLineIsUnchangedByProductWorkAndAnEnabledPolicy(t *testing.T) {
	t.Parallel()
	cases := map[string]func(t *testing.T) *testkit.Project{
		"no ticket":    func(t *testing.T) *testkit.Project { return on(t, testkit.New(t), needs()) },
		"an open one":  func(t *testing.T) *testkit.Project { return fixture(t, "groomed") },
		"a built one":  func(t *testing.T) *testkit.Project { return fixture(t, "built") },
		"a merged one": func(t *testing.T) *testkit.Project { return fixture(t, "merged") },
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := build(t)
			at := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
			p.Now = func() time.Time { return at }
			observe := func() []string {
				var out []string
				for _, args := range [][]string{{"next", ticketID}, {"next", ticketID, "--headless"}, {"next", "LOCAL-002"}, {"status"}} {
					r := p.Mach(args...)
					out = append(out, string(rune('0'+r.Code))+r.Stdout)
				}
				return out
			}
			hadTickets := p.Exists(".factory/tickets")
			before := observe()

			spec, why := "# SLICE-001: Invite member\n\nTest-only content; not a valid MACH intent spec.\n", "# Intent: Invite member\n"
			p.Write("product/ready/SLICE-001/spec.md", spec)
			p.Write("product/ready/SLICE-001/why.md", why)
			p.Record("product/ready/SLICE-001/slice.json", map[string]any{"schema_version": 1, "slice_id": "SLICE-001", "title": "Invite member", "revision": 1,
				"epic": map[string]string{"epic_id": "EPIC-001", "title": "Membership"}, "dependencies": []string{},
				"spec_sha256": readySHA(spec), "why_sha256": readySHA(why)})
			p.Record(".factory/local/runner.json", map[string]any{"schema_version": 1, "enabled": true, "paused": false, "auto_sync": true, "autonomy": "extended"})

			after := observe()
			for i := range before {
				if before[i] != after[i] {
					t.Errorf("changed:\n%s\n%s", before[i], after[i])
				}
			}
			if !hadTickets && p.Exists(".factory/tickets") {
				t.Error("a ticket was made")
			}
			if p.Exists(".factory/worktrees/LOCAL-002") {
				t.Error("LOCAL-002 was opened")
			}
		})
	}
}

func readySHA(text string) string { s := sha256.Sum256([]byte(text)); return hex.EncodeToString(s[:]) }
