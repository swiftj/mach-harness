package schedule

import (
	"context"
	"encoding/json/v2"
	"strings"
	"testing"
	"time"

	"mach/internal/store"
	"mach/internal/testkit"
)

// 0.38.1's tests/test_run_lanes.py TwoDriversTest: the schedule holds a ticket whose lanes another driver's builders are at
// work in, by the same rule as the routing sheet (LanesHeld); a person who names it starts it with a warning; the
// driver whose lanes they are, and lanes idle past factory.claim_minutes, hold nothing. Never the holder.
func TestLiveLanesHoldATicketInTheScheduleByTheSameRuleAsNext(t *testing.T) {
	t.Parallel()
	const (
		ticket = "LOCAL-001"
		mine   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" // the fixture's driver, whose lanes they are
		other  = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	)
	p := testkit.Fixture(t, "lanes-open") // L2 live (L1 is done), and no claim: only the lane holds it
	now := time.Date(2026, 12, 4, 13, 30, 0, 0, time.UTC)
	run := func(holder string, person bool) *Report {
		t.Helper()
		rep, err := Run(context.Background(), Request{Project: p.Dir, Tickets: []string{ticket}, Holder: holder, Person: person, Now: now})
		if err != nil {
			t.Fatal(err)
		}
		if data, _ := json.Marshal(rep); strings.Contains(string(data), mine) {
			t.Errorf("the holder is in the report: %s", data)
		}
		return rep
	}

	held := run(other, false)
	if len(held.Start) != 0 || len(held.Held) != 1 || held.Held[0].TicketID != ticket || held.Held[0].Rule != "claimed" ||
		!strings.Contains(held.Held[0].Why, "another worker is building its lane(s) L2, since") {
		t.Fatalf("another driver's schedule: %+v", held)
	}
	if c := LanesHeld(p.Dir, ticket, other, nil, 90, now); c == nil || c.Step != "build-lanes" || strings.Join(c.Lanes, ",") != "L2" {
		t.Errorf("the routing sheet's rule: %+v", c)
	}
	if rep := run(mine, false); len(rep.Start) != 1 || rep.Start[0].TicketID != ticket {
		t.Errorf("the driver whose lanes they are is not held by them: %+v", rep)
	}
	if rep := run("", false); len(rep.Held) != 1 || rep.Held[0].Rule != "claimed" {
		t.Errorf("without a holder, any live lane holds it: %+v", rep)
	}
	named := run(other, true)
	if len(named.Start) != 1 || named.Start[0].TicketID != ticket || len(named.Start[0].Warnings) == 0 ||
		!strings.Contains(named.Start[0].Warnings[0], "lane(s) L2") {
		t.Errorf("a person's schedule starts it with a warning: %+v", named)
	}

	for _, lane := range []string{"L1", "L2"} {
		path := p.Path(".factory", "worktrees", ticket, "lanes", lane, "lane.json")
		m := map[string]any{}
		if err := store.Read(path, &m); err != nil {
			t.Fatal(err)
		}
		old := store.Stamp(now.Add(-91 * time.Minute))
		for _, key := range []string{"last_step_at", "handed_at"} {
			if _, ok := m[key]; ok {
				m[key] = old
			}
		}
		if err := store.Write(path, m); err != nil {
			t.Fatal(err)
		}
	}
	if rep := run(other, false); len(rep.Start) != 1 {
		t.Errorf("lanes idle past factory.claim_minutes hold nothing: %+v", rep)
	}
}
