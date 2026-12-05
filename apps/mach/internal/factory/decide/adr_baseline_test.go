package decide

import (
	"slices"
	"strings"
	"testing"

	"mach/internal/adr"
	"mach/internal/factory/decide/explain"
)

// From 0.38.1's tests/test_adr_baseline.py StopTest: a ticket the belt stops at the ADR baseline (needs "adr-baseline", the
// required topics with no accepted ADR) is offered what the run skill accepts and nothing is recommended; explain names
// the missing topics. The belt's step is the stand-in fx gives, as the belt's next answers it for this stop.

var baselineTopics = []string{"language", "framework", "storage", "testing", "deployment", "coding-standards"}

func baselineStopped(t *testing.T) *fx {
	f := newFx(t)
	f.cell(ticket, map[string]any{"stage": "spec-ready"})
	stage, needs := "spec-ready", "adr-baseline"
	f.steps[ticket] = explain.Step{Stage: &stage, Action: "stop", Stop: true, Needs: &needs, MissingTopics: baselineTopics,
		Reason: "The project's basic technical decisions are not all written down as accepted ADRs on the main branch. Missing: language (language and runtime)."}
	return f
}

func TestTheBaselineWalkthroughOffersWhatTheScriptsAcceptAndRecommendsNothing(t *testing.T) {
	f := baselineStopped(t)
	item := f.one()
	if item.State != "adr-baseline" {
		t.Fatalf("%s", item.State)
	}
	if want := []string{"draft", "new", "run"}; !slices.Equal(keys(item), want) {
		t.Fatalf("%v", keys(item))
	}
	if want := []string{"adr baseline", `adr new "<decision>"`, ticket}; !slices.Equal(routes(item), want) {
		t.Fatalf("%v", routes(item))
	}
	if park := optionOf(item, "park"); park == nil || explain.Val(park.Route) != "park "+ticket+` "<why>"` {
		t.Fatalf("park: %+v", park)
	}
	if item.Recommendation.Basis != "judgement" {
		t.Fatalf("%+v", item.Recommendation)
	}
	for _, o := range item.Options {
		if o.Recommended {
			t.Errorf("%s is recommended", o.Key)
		}
	}
	if got := item.Situation.MissingTopics; len(got) != len(baselineTopics) || got[0] != (Topic{Topic: "language", Description: adr.DescribeTopic("language")}) {
		t.Fatalf("%+v", got)
	}
}

func TestExplainNamesTheRequiredTopicsWithNoAcceptedADR(t *testing.T) {
	f := baselineStopped(t)
	r := f.explain(ticket)
	if r.ADRs == nil || !slices.Equal(r.ADRs.BaselineMissing, baselineTopics) {
		t.Fatalf("%+v", r.ADRs)
	}
	if words := r.Words(); !strings.Contains(words, "required topics with no accepted ADR") {
		t.Fatalf("%s", words)
	}
}
