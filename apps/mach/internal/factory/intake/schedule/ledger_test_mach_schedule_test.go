package schedule

import (
	"context"
	"strings"
	"testing"

	"mach/internal/testkit"
)

// 0.38.1 tests/test_mach_schedule.py SupervisorUsesTheSameRuleTest: the supervisor holds a ticket beside its running
// executions by the schedule's own rule (High-risk ceiling, files in common), and only by those two.
func TestTheSupervisorsHoldIsTheSchedulesRule(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	cell := func(ticket, risk string, files ...string) {
		p.Record(".factory/worktrees/"+ticket+"/cell.json", map[string]any{"ticket_id": ticket, "stage": "planned", "risk": risk})
		rows := ""
		for _, f := range files {
			rows += "| `" + f + "` | modify | T01 |\n"
		}
		p.Write(".factory/worktrees/"+ticket+"/plan.md", "# Plan\n\n## Tasks\n\n- [ ] T01 [test] A test (FR-01)\n\n"+
			"## File touch map\n\n| File | Change | Tasks |\n|------|--------|-------|\n"+rows)
	}
	cell("1", "High", "a.py")
	cell("2", "High", "b.py")
	cell("3", "Low", "a.py")
	cell("4", "Low", "c.py")
	cell("5", "", "d.py") // no tier recorded yet
	ctx := context.Background()
	cases := []struct {
		ticket  string
		running []string
		high    int
		want    string // a word of the reason; "" when nothing holds it
	}{
		{"2", []string{"1"}, 1, "High"},
		{"2", []string{"1"}, 2, ""},
		{"3", []string{"1"}, 3, "a.py"},
		{"4", []string{"1", "2", "3"}, 1, ""}, // the ceiling on places is not this rule's
		// The owner's decision of 2026-12-04 (0.38.1 counted an unknown tier as High): a ticket with no tier yet takes an
		// ordinary place, beside High work as anything else, and holds no High-risk place itself.
		{"5", []string{"1"}, 1, ""},
		{"2", []string{"5"}, 1, ""},
	}
	for _, c := range cases {
		got := HeldBeside(ctx, p.Dir, c.ticket, c.running, 4, c.high)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s beside %v (High ceiling %d): %q, want %q", c.ticket, c.running, c.high, got, c.want)
		}
	}
}
