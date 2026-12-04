package decide

import (
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/issues"
	"mach/internal/station/audit"
	"mach/internal/work"
)

// A decision carried out by the real stations, through InTree: the intent station parks and unparks the ticket, and the
// park and unpark commands of this area do the same directly.
func TestAPersonParksAndUnparksThroughTheRealIntentStation(t *testing.T) {
	f := newFx(t)
	// The ticket station and the intent station as internal/joined makes them (joined imports this package, so it cannot
	// be imported here).
	tickets := issues.New()
	tickets.Needs.IsContract = audit.IsContract
	var root *cli.Command
	f.n.Station = InTree(func() *cli.Command { return root })
	root = &cli.Command{Name: "mach", Sub: append(append(Commands(f.n), work.Commands(work.Needs{Tracker: tickets.OpenCall, RiskFor: tickets.RiskFor})...),
		tickets.Commands()...)}
	f.p.Root = root
	f.awaiting(1)
	r := f.do(ticket, "park", "--by", "Dana Smith", "--reason", "Not this week.")
	if !r.Done || r.Station == nil || r.Station.Name != "intent" {
		t.Fatalf("%+v", r)
	}
	l := f.decide()
	if len(l.Parked) != 1 || len(l.Tickets) != 0 {
		t.Fatalf("parked: %+v", l)
	}
	f.p.Mach("unpark", ticket, "--by", "Dana Smith").OK()
	if l := f.decide(); len(l.Parked) != 0 || len(l.Tickets) != 1 {
		t.Fatalf("unparked: %+v", l)
	}
	var parked map[string]any
	f.p.Mach("park", ticket, "Back next week.", "--by", "Dana Smith").OK().Into(&parked)
	if parked["status"] != "PARKED" || !strings.Contains(parked["now"].(string), "LOCAL-001 is parked.") {
		t.Errorf("%v", parked)
	}
	f.refusedCode("no-cell", "park", "LOCAL-404", "why")
}
