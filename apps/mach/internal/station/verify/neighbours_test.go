package verify

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"mach/internal/testkit"
	"strings"
	"testing"
)

// From tests/test_verify_neighbours.py (ChooseTest, VerifyNeighboursTest): neighbouring shipped scenarios, chosen by
// rule at start and proven again on the built result.

func scenarioOf(id string, covers ...string) shippedScenario {
	return shippedScenario{ID: id, Title: "Scenario " + id, Covers: covers, Steps: []Step{{Keyword: "Given", Text: "a workspace"}}}
}

func shippedOf(epic string, gone []string, count int) shippedSlice {
	s := shippedSlice{EpicID: epic, NotInForce: gone}
	for n := 1; n <= count; n++ {
		s.Scenarios = append(s.Scenarios, scenarioOf(fmt.Sprintf("AC-0%d", n), fmt.Sprintf("FR-0%d", n)))
	}
	return s
}

func chosenIDs(chosen []Neighbour) string {
	var out []string
	for _, c := range chosen {
		out = append(out, c.SliceID+" "+c.Scenario)
	}
	return strings.Join(out, ", ")
}

func TestDependenciesFirstThenTheMostRecentSlicesOneScenarioEachBeforeASecond(t *testing.T) {
	t.Parallel()
	table := map[string]shippedSlice{"SLICE-002": shippedOf("EPIC-001", nil, 3), "SLICE-003": shippedOf("EPIC-001", nil, 3),
		"SLICE-004": shippedOf("EPIC-001", nil, 3), "SLICE-009": shippedOf("EPIC-002", nil, 3)}
	chosen, _ := chooseNeighbours("SLICE-005", "EPIC-001", []string{"SLICE-002"}, nil, table, 4)
	eq(t, chosenIDs(chosen), "SLICE-002 AC-01, SLICE-004 AC-01, SLICE-003 AC-01, SLICE-002 AC-02")
	eq(t, chosen[0].Why, "this slice depends on it")
	eq(t, chosen[1].Why, "a recently shipped slice of the same epic")
	again, _ := chooseNeighbours("SLICE-005", "EPIC-001", []string{"SLICE-002"}, nil, table, 4)
	eq(t, chosenIDs(again), chosenIDs(chosen)) // the same inputs give the same choice
}

func TestASliceWhoseRuleThisSpecChangesReplacesOrRetiresIsLeftOutWhole(t *testing.T) {
	t.Parallel()
	table := map[string]shippedSlice{"SLICE-002": shippedOf("EPIC-001", nil, 3), "SLICE-003": shippedOf("EPIC-001", nil, 3), "SLICE-004": shippedOf("EPIC-001", nil, 3)}
	for _, effect := range []string{"changed", "replaced", "retired"} {
		chosen, skipped := chooseNeighbours("SLICE-005", "EPIC-001", []string{"SLICE-004"}, []effectRow{{"SLICE-004", "FR-02", effect}}, table, 5)
		has(t, chosenIDs(chosen), "SLICE-002")
		hasNot(t, chosenIDs(chosen), "SLICE-004")
		eq(t, skipped[0].SliceID, "SLICE-004")
		has(t, skipped[0].Why, "may rightly fail")
	}
}

func TestAScenarioCoveringAKeptRuleOrARuleNoLongerInForceIsSkipped(t *testing.T) {
	t.Parallel()
	table := map[string]shippedSlice{"SLICE-003": shippedOf("EPIC-001", []string{"FR-03"}, 3)}
	chosen, skipped := chooseNeighbours("SLICE-005", "EPIC-001", nil, []effectRow{{"SLICE-003", "FR-01", "kept"}}, table, 5)
	eq(t, chosenIDs(chosen), "SLICE-003 AC-02")
	eq(t, len(skipped), 2)
	eq(t, skipped[0].Scenario, "AC-01")
	has(t, skipped[0].Why, "keeps")
	eq(t, skipped[1].Scenario, "AC-03")
	has(t, skipped[1].Why, "no longer in force")
}

func TestNoEpicOrALimitOfZeroChoosesNothing(t *testing.T) {
	t.Parallel()
	table := map[string]shippedSlice{"SLICE-002": shippedOf("EPIC-001", nil, 3)}
	for _, c := range []struct {
		own, epic string
		deps      []string
		limit     int
	}{{"SLICE-005", "", []string{"SLICE-002"}, 2}, {"SLICE-005", "EPIC-001", []string{"SLICE-002"}, 0}, {"SLICE-002", "EPIC-001", nil, 2}} {
		chosen, skipped := chooseNeighbours(c.own, c.epic, c.deps, nil, table, c.limit)
		if len(chosen) != 0 || len(skipped) != 0 {
			t.Fatal(c, chosen, skipped) // a slice is never its own neighbour
		}
	}
}

func TestTheNeighboursSetting(t *testing.T) {
	t.Parallel()
	read := func(raw string) (int, string) {
		s := settings{}
		if raw != "" {
			s.neighboursSet, s.neighbours = true, jsontext.Value(raw)
		}
		return neighboursSetting(s)
	}
	for raw, want := range map[string]int{"": 2, "0": 0, "4": 4} {
		n, note := read(raw)
		eq(t, n, want)
		eq(t, note, "")
	}
	for _, bad := range []string{"-1", "11", `"3"`, "true", "null", "2.5"} {
		n, note := read(bad)
		eq(t, n, 2)
		has(t, note, "whole number")
	}
}

// shipping is a stand-in for the Factory's current-behaviour view: the ticket's own spec shipped again as the slices
// given, each in an epic.
type shipping struct {
	commit, branch string
	specs          map[string]ShippedSpec
	notes          []string
}

func (s *shipping) view(context.Context, string) (ShippedView, error) {
	return ShippedView{Commit: s.commit, Branch: s.branch, Notes: s.notes, Specs: s.specs, NotInForce: map[string][]string{}}, nil
}

func (f *fx) ship(epic string, numbers ...int) *shipping {
	f.t.Helper()
	text := f.read(f.cell("spec.md"))
	s := &shipping{commit: strings.Repeat("ab", 20), branch: "main", specs: map[string]ShippedSpec{}}
	for _, n := range numbers {
		id := fmt.Sprintf("SLICE-%03d", n)
		s.specs[id] = ShippedSpec{Path: "specs/slices/" + id + "-invite-teammate.md", Text: strings.ReplaceAll(text, "SLICE-001", id), EpicID: epic}
	}
	f.needs.ShippedSpecs = s.view
	f.rebuild()
	return s
}

func (f *fx) inEpic(risk string, dependsOn ...string) {
	if dependsOn == nil {
		dependsOn = []string{}
	}
	f.setCell(map[string]any{"product": map[string]any{"slice_id": "SLICE-001", "epic_id": "EPIC-001", "depends_on": dependsOn}, "risk": risk})
}

func TestStartListsTheNeighboursWithTheShippedScenarioTextAndRecordsTheChoice(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	s := f.ship("EPIC-001", 2, 3, 4)
	f.inEpic("High", "SLICE-002")
	started := f.start()
	eq(t, join(ids(started["prove"])), join(append(append([]string{}, targets...), "NEIGHBOUR-1", "NEIGHBOUR-2")))
	prove := map[string]map[string]any{}
	for _, item := range started["prove"].([]any) {
		prove[item.(map[string]any)["id"].(string)] = item.(map[string]any)
	}
	first := prove["NEIGHBOUR-1"]
	eq(t, first["kind"], any("neighbour"))
	eq(t, first["slice_id"], any("SLICE-002"))
	eq(t, first["scenario"], any("AC-01"))
	eq(t, first["why"], any("this slice depends on it"))
	eq(t, prove["NEIGHBOUR-2"]["slice_id"], any("SLICE-004"))
	step := first["steps"].([]any)[1].(map[string]any)
	eq(t, step["keyword"], any("When"))
	eq(t, step["text"], any(`the admin invites "sam@example.com"`))
	near := started["neighbours"].(map[string]any)
	eq(t, near["commit"], any(s.commit))
	eq(t, near["epic_id"], any("EPIC-001"))
	eq(t, near["limit"], any(float64(2)))
	if _, ok := started["neighbours_note"]; ok {
		t.Fatal("a note with neighbours chosen")
	}
	eq(t, len(f.results().Neighbours.Chosen), 2)
	for _, c := range append(append([]string{}, targets...), "NEIGHBOUR-1", "NEIGHBOUR-2") {
		f.record(c)
	}
	done, _ := f.finish()
	eq(t, done["status"], any(Pass))
	sum := f.summary()
	eq(t, sum.Checks["NEIGHBOUR-1"].Kind, "neighbour")
	eq(t, val(sum.NeighbourSummary.Commit), s.commit)
	eq(t, *sum.NeighbourSummary.Checks[1].Result, "pass")
	eq(t, sum.NeighbourSummary.Checks[1].SliceID, "SLICE-004")
	eq(t, len(sum.NeighbourFailures), 0)
}

func TestANeighbourMustBeProvenAndOneThatFailsGoesBackWithItsOwnWording(t *testing.T) {
	testkit.NeedsPython(t)
	f := built(t)
	f.ship("EPIC-001", 2, 3)
	f.inEpic("High")
	f.start()
	for _, c := range append(append([]string{}, targets...), "NEIGHBOUR-1") {
		f.record(c)
	}
	_, msg := f.finish()
	has(t, msg, "Not proven yet: NEIGHBOUR-2")
	f.recordFail("NEIGHBOUR-2", "Followed the shipped steps; the Members page showed 3 of 5 seats, not 4 of 5.")
	done, _ := f.finish()
	eq(t, done["status"], any(FailWithEvidence))
	failures := strs(done["failures"])
	if !strings.HasPrefix(failures[0], "NEIGHBOUR-2: a shipped scenario of SLICE-002 (AC-01) no longer holds:") {
		t.Fatal(failures)
	}
	findings := f.read(f.ev(FindingsFile))
	has(t, findings, "## A shipped scenario no longer holds")
	has(t, findings, "product manager's decision")
	has(t, findings, "product-answer")
	eq(t, join(f.summary().NeighbourFailures), "SLICE-002")
	eq(t, f.cellJSON()["stage"], any("built"))
}

func TestASliceTheSpecChangesARuleOfIsNeverANeighbour(t *testing.T) {
	f := built(t)
	f.ship("EPIC-001", 2, 3, 4)
	f.inEpic("High")
	spec := f.read(f.cell("spec.md"))
	effects := "## Effects on shipped behaviour\n\n| Shipped rule | Effect | In this slice | Note |\n|---|---|---|---|\n" +
		"| SLICE-004/FR-01 | changed | FR-01 | The invitation is sent at once. |\n\n"
	changed := strings.Replace(spec, "## Effects on shipped behaviour\n\nNone.\n\n", effects, 1)
	if changed == spec {
		t.Fatal("the fixture's spec has no empty effects section")
	}
	f.write(f.cell("spec.md"), changed)
	var chosen []string
	for _, item := range f.start()["prove"].([]any) {
		if m := item.(map[string]any); m["kind"] == "neighbour" {
			chosen = append(chosen, m["slice_id"].(string)+" "+m["scenario"].(string))
		}
	}
	eq(t, join(chosen), "SLICE-003 AC-01,SLICE-002 AC-01")
}

func (f *fx) assertNoNeighbours(said string) {
	f.t.Helper()
	started := f.start()
	eq(f.t, join(ids(started["prove"])), join(targets))
	has(f.t, started["neighbours_note"].(string), said)
	if f.results().Neighbours != nil {
		f.t.Fatal("neighbours recorded with none chosen")
	}
}

func TestNoEpicMeansNoNeighbours(t *testing.T) {
	f := built(t)
	f.ship("EPIC-001", 2)
	f.setCell(map[string]any{"risk": "High"})
	f.assertNoNeighbours("belongs to no epic")
}

func TestBelowHighRiskNoNeighboursAreDrivenUnlessTheProjectSetsIt(t *testing.T) {
	f := built(t)
	f.ship("EPIC-001", 2, 3, 4)
	f.inEpic("Medium", "SLICE-002")
	f.assertNoNeighbours("driven again only for a High-risk change unless the project sets verify.neighbours, and this change is Medium risk")
	f.configure(map[string]any{"neighbours": 1}) // a project that sets it keeps its meaning at every risk
	eq(t, join(ids(f.start()["prove"])), join(append(append([]string{}, targets...), "NEIGHBOUR-1")))
	f.configure(map[string]any{"neighbours": 2, "proof": "tests"}) // nothing is driven when the tests are the proof
	started := f.start()
	eq(t, join(ids(started["prove"])), join(targets))
	has(t, started["neighbours_note"].(string), "proven by its tests")
}

func TestNothingShippedInTheEpicMeansNoNeighbours(t *testing.T) {
	f := built(t)
	f.ship("EPIC-002", 2)
	f.inEpic("High")
	f.assertNoNeighbours("is eligible")
}

func TestASettingOfZeroSwitchesItOff(t *testing.T) {
	f := built(t)
	f.ship("EPIC-001", 2)
	f.inEpic("High")
	f.configure(map[string]any{"neighbours": 0})
	f.assertNoNeighbours("verify.neighbours is 0")
}

func TestNoIntegrationBranchIsSaidOnce(t *testing.T) {
	f := built(t)
	s := f.ship("EPIC-001", 2)
	s.commit, s.notes = "", []string{"No integration branch 'no-such-branch' was found."}
	f.inEpic("High")
	f.assertNoNeighbours("No neighbouring shipped scenarios: No integration branch")
}

func TestWithoutTheCurrentBehaviourViewThereAreNoNeighbours(t *testing.T) {
	f := built(t)
	f.inEpic("High")
	f.assertNoNeighbours("not part of this program yet")
}

func TestTheEpicIsReadFromTheSpecsHeader(t *testing.T) {
	t.Parallel()
	eq(t, epicOfSpec("# SLICE-005: Title\n\n> Epic: Teams (EPIC-001, issue #9). Slice issue: #25.\n\nBody"), "EPIC-001")
	eq(t, epicOfSpec("# SLICE-005: Title\n\nBody"), "")
}
