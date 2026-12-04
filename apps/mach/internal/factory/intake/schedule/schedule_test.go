package schedule

import (
	"slices"
	"strings"
	"testing"

	"mach/internal/config"
)

func line(id string, risk string, files ...string) Facts {
	f := Facts{TicketID: id, Phase: "line", Files: files}
	if risk != "" {
		f.Risk = &risk
	}
	return f
}

func started(d Decision) []string {
	var out []string
	for _, s := range d.Start {
		out = append(out, s.TicketID)
	}
	return out
}

func heldRule(d Decision, id string) string {
	for _, h := range d.Held {
		if h.TicketID == id {
			return h.Rule
		}
	}
	return ""
}

func TestTheCeilingHoldsTheRest(t *testing.T) {
	d := Decide([]Facts{line("1", "Low", "a"), line("2", "Low", "b"), line("3", "Low", "c")}, nil, 2, 2)
	if got := started(d); !slices.Equal(got, []string{"1", "2"}) {
		t.Fatalf("started %v", got)
	}
	if heldRule(d, "3") != "ceiling" {
		t.Fatalf("held: %+v", d.Held)
	}
}

func TestADependencyWaitsAndAParkedOneSaysSo(t *testing.T) {
	f := line("2", "Low", "b")
	f.WaitsFor, f.WaitsParked = []string{"1", "7"}, []string{"7"}
	d := Decide([]Facts{f}, nil, 4, 3)
	if heldRule(d, "2") != "dependency" || !strings.Contains(d.Held[0].Why, "#7, parked") || !strings.Contains(d.Held[0].Why, "1 to be integrated") {
		t.Fatalf("held: %+v", d.Held)
	}
}

// The owner's decision of 2026-12-04: a tier not known yet takes an ordinary place; only a recorded High counts against
// factory.max_parallel_high. (0.38.1 counted an unknown tier as High.)
func TestOnlyARecordedHighTakesAHighRiskPlace(t *testing.T) {
	running := []Facts{line("1", "High", "a")}
	d := Decide([]Facts{line("2", "", "b"), line("3", "High", "c")}, running, 4, 1)
	if !slices.Contains(started(d), "2") {
		t.Fatalf("a ticket of unknown tier must start: %+v", d)
	}
	if heldRule(d, "3") != "high-risk" || strings.Contains(d.Held[0].Why, "not known") {
		t.Fatalf("held: %+v", d.Held)
	}
	// An unknown tier running does not hold a High one back either.
	d = Decide([]Facts{line("5", "High", "e")}, []Facts{line("4", "", "d")}, 4, 1)
	if !slices.Contains(started(d), "5") {
		t.Fatalf("%+v", d)
	}
}

func TestFilesInCommonRunOneAfterTheOther(t *testing.T) {
	d := Decide([]Facts{line("1", "Low", "app.py", "x"), line("2", "Low", "app.py")}, nil, 4, 3)
	if heldRule(d, "2") != "overlap" || !strings.Contains(d.Held[0].Why, "app.py") {
		t.Fatalf("%+v", d.Held)
	}
	d = Decide([]Facts{line("1", "Low", "a"), {TicketID: "2", Phase: "line"}}, nil, 4, 3)
	if heldRule(d, "2") != "overlap" {
		t.Fatalf("no touch map runs alone: %+v", d)
	}
}

func TestAPreparedTicketGoesAsFarAsTheBuild(t *testing.T) {
	d := Decide([]Facts{{TicketID: "9", Phase: "prepare"}}, nil, 4, 3)
	if len(d.Start) != 1 || d.Start[0].Until == nil || *d.Start[0].Until != "build" {
		t.Fatalf("%+v", d)
	}
}

func TestParkedAndClaimedAreHeldFirst(t *testing.T) {
	p := line("1", "Low", "a")
	p.Parked = &Parked{By: "Dana", At: "2026-12-01T09:00:00Z", Why: "later"}
	c := line("2", "Low", "b")
	c.Claimed = &Claimed{Step: "build", At: "09:00", LapsesAt: "10:30"}
	d := Decide([]Facts{p, c}, []Facts{{TicketID: "8", Phase: "line", Parked: &Parked{}}}, 1, 1)
	if heldRule(d, "1") != "parked" || heldRule(d, "2") != "claimed" || !strings.Contains(d.Held[0].Why, "Dana parked it on 2026-12-01") {
		t.Fatalf("%+v", d.Held)
	}
}

func TestSimulateOrdersBatches(t *testing.T) {
	b := line("2", "Low", "b")
	b.WaitsFor = []string{"1"}
	s := Simulate([]Facts{line("1", "Low", "a"), b}, nil, 4, 3)
	if len(s.Batches) != 2 || s.Batches[0][0] != "1" || s.Batches[1][0] != "2" || len(s.Never) != 0 {
		t.Fatalf("%+v", s)
	}
}

func TestCeilings(t *testing.T) {
	f := config.Default().Factory
	c, _ := Ceilings(f, 9, true, false, false)
	if c.InForce != 4 || c.ClampedFrom == nil || *c.ClampedFrom != 9 {
		t.Fatalf("%+v", c)
	}
	c, _ = Ceilings(f, 6, true, false, true)
	if c.InForce != 6 || !c.RaisedByPerson {
		t.Fatalf("%+v", c)
	}
	c, _ = Ceilings(f, 20, true, false, true)
	if c.InForce != MaxByPerson {
		t.Fatalf("%+v", c)
	}
	c, _ = Ceilings(f, 0, false, true, false)
	if c.InForce != 1 || c.High != 1 {
		t.Fatalf("%+v", c)
	}
	if _, err := Ceilings(f, 0, false, false, true); err == nil {
		t.Fatal("--by-person without --limit must be refused")
	}
	if _, err := Ceilings(f, 0, true, false, false); err == nil {
		t.Fatal("--limit 0 must be refused")
	}
}
