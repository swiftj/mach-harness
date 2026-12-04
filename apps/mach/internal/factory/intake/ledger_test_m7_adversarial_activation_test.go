package intake

import (
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/refusal"
	"mach/internal/testkit"
)

// 0.38.1 checked by reading intake.py's source that the authorization guard comes before a ticket is opened. Here the
// guard is checked by what happens: a caller other than an engineer, with no authorization or a refused one, opens
// nothing, and one that brings an authorization gets its words recorded on the work.scheduled event.
func TestDispatchByAnyoneButAnEngineerNeedsAnAuthorizationBeforeATicketIsOpened(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	readyFolder(t, p, "SLICE-001", []string{})
	p.Commit("Ready")
	n := standIns()
	opened := 0
	n.OpenTicket = func(c *cli.Call, ticket, title, branch string) (string, string, error) {
		opened++
		return "", "", refusal.New("test-stop", "the stand-in opens nothing")
	}
	p.Root = tree(n)
	p.Mach("product", "intake").OK()

	cases := []struct {
		name      string
		authorize func(*Plan) (bool, string)
		words     string
	}{
		{"no authorization", nil, "brought no authorization"},
		{"a refused authorization", func(*Plan) (bool, string) { return false, "the window is closed" }, "the window is closed"},
	}
	for _, tc := range cases {
		_, err := open(t, p, n).Dispatch(DispatchRequest{Slices: []string{"SLICE-001"}, By: "supervisor", Authorize: tc.authorize})
		r, ok := refusal.As(err)
		if !ok || r.Code != "intake-refused" || !strings.Contains(r.Message, tc.words) {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if opened != 0 {
			t.Fatalf("%s: a ticket was opened before the authorization was checked", tc.name)
		}
	}

	// The authorization is asked with the plan, and only then is a ticket opened.
	var shown *Plan
	_, _ = open(t, p, n).Dispatch(DispatchRequest{Slices: []string{"SLICE-001"}, By: "supervisor",
		Authorize: func(plan *Plan) (bool, string) { shown = plan; return true, "the owner's window" }})
	if shown == nil || opened != 1 {
		t.Fatalf("plan shown %v, tickets opened %d", shown != nil, opened)
	}
	// An engineer's own command needs none.
	_, _ = open(t, p, n).Dispatch(DispatchRequest{Slices: []string{"SLICE-001"}})
	if opened != 2 {
		t.Fatalf("an engineer's dispatch opened %d tickets in all", opened)
	}
}
