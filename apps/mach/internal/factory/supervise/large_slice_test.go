package supervise

import (
	"testing"

	"mach/internal/factory/decide/explain"
	"mach/internal/factory/supervise/executor"
)

// 0.52.0: a plan past the project's size for one review stops for a person (needs large-slice). Unattended, the ticket
// waits like any stop for a person: it is announced once, no attempt is counted, it is not stopped by the Factory, and
// it is not started again; the Factory moves on to other work.
func TestALargeSliceWaitsForAPersonAndIsNeverRetried(t *testing.T) {
	w := newWorld(t)
	c := w.messages(triggerHook)
	w.enable(nil)
	w.ticket("2", "SLICE-001", Supervisor, "spec-ready", "plan", "Low")
	w.ticket("3", "SLICE-002", Supervisor, "planned", "build", "Low")
	pass := w.pass()
	var planned string
	other := false
	for _, s := range pass.Started {
		if s.TicketID == "2" {
			planned = s.ExecutionID
		}
		other = other || s.TicketID == "3"
	}
	if planned == "" || !other {
		t.Fatalf("the plan was not started: %+v", pass.Started)
	}
	w.steps["2"] = Step{Stage: "planned", Action: "stop", Stop: true, Needs: "large-slice"}
	w.line.next["2"] = "stop"
	w.m.end(w.p.Dir, planned, executor.Exited, 0)
	w.pass()
	if want := expectedMessage("2", explain.NeedsText["large-slice"]); len(c.posts) != 1 || c.posts[0] != want {
		t.Fatalf("one message with the wait's words: %q", c.posts)
	}
	if s := w.state(); s.Attempts["2"] != nil || s.Parked["2"] != nil {
		t.Fatalf("attempts %v, stopped %v", s.Attempts["2"], s.Parked["2"])
	}
	for range 2 {
		for _, s := range w.pass().Started {
			if s.TicketID == "2" {
				t.Fatal("a ticket waiting for a person is started again")
			}
		}
	}
	if len(c.posts) != 1 {
		t.Fatalf("announced more than once: %q", c.posts)
	}
}
