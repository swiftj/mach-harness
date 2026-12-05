package decide

import (
	"slices"
	"strings"
	"testing"

	"mach/internal/factory/decide/explain"
	"mach/internal/factory/decide/notify"
)

// From 0.38.1's tests/test_amended_dependency.py (AmendedDependencyTest): a ticket whose build waits for a slice a person's
// amendment added is listed apart and needs nobody; named, it offers to build it now anyway or park it, neither
// recommended; building anyway is the person's word with their reason, recorded by the intent station (dependency-waive,
// whose record is work TestDependencyWaive), and nothing is sent for the wait.

func (f *fx) waitingForSLICE004() {
	f.cell(ticket, map[string]any{"stage": "planned"})
	f.steps[ticket] = explain.Step{Stage: explain.Ptr("planned"), Action: "stop", Stop: true, Needs: explain.Ptr("dependency"),
		Reason:   "SLICE-005 depends on SLICE-004, which is not merged yet: SLICE-004 (#13) is being built (added by amendment 1, decided by Erin Eng).",
		WaitsFor: []explain.Wait{{SliceID: "SLICE-004", TicketID: explain.Ptr("13"), State: "building", From: "added by amendment 1, decided by Erin Eng"}}}
}

func TestADependencyWaitOffersBuildAnywayAndParkNeitherRecommendedAndIsQuiet(t *testing.T) {
	f := newFx(t)
	f.waitingForSLICE004()
	l := f.decide()
	if slices.Contains(l.Order, ticket) || len(l.WaitingFor) != 1 || l.WaitingFor[0].TicketID != ticket {
		t.Fatalf("%+v", l)
	}
	item := f.one(ticket)
	var got []string
	for _, o := range item.Options {
		got = append(got, o.Key)
		if o.Recommended {
			t.Errorf("%s is recommended", o.Key)
		}
	}
	if !slices.Equal(got, []string{"build-anyway", "park"}) || item.State != "dependency" || item.Recommendation.Basis != "judgement" {
		t.Fatalf("%s %v %+v", item.State, got, item.Recommendation)
	}
	if !slices.Contains(notify.QuietNeeds, "dependency") {
		t.Error("a message is sent for a wait nobody has to act on")
	}
}

func TestBuildItNowAnywayIsThePersonsWordWithTheirReason(t *testing.T) {
	f := newFx(t)
	f.waitingForSLICE004()
	if msg := f.refusedDo("needs-reason", ticket, "build-anyway", "--by", "Erin Eng"); !strings.Contains(msg, "reason") {
		t.Error(msg)
	}
	if len(f.calls) != 0 {
		t.Fatalf("something was recorded: %v", f.calls)
	}
	done := f.do(ticket, "build-anyway", "--by", "Erin Eng", "--reason", "The seat count is behind a flag; build it now.")
	if !done.Done || !strings.Contains(done.Now, "Erin Eng's word is recorded") {
		t.Fatalf("%+v", done)
	}
	if len(f.calls) != 1 {
		t.Fatalf("%v", f.calls)
	}
	call := strings.Join(f.calls[0], " ")
	for _, want := range []string{"intent dependency-waive " + ticket, "--slice=SLICE-004", "--by=Erin Eng", "--why=The seat count is behind a flag; build it now."} {
		if !strings.Contains(call, want) {
			t.Errorf("%q lacks %q", call, want)
		}
	}
}
