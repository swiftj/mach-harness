package studio

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/store"
	"mach/internal/studio/brief"
	"mach/internal/studio/product"
	"mach/internal/studio/shape"
	"mach/internal/testkit"
	"mach/internal/work"
)

// Sizing, the map, settling, applying, a change to a shipped rule and the chain (0.38.1: shape_route.py), through the
// whole tree.

// TestAMapIsRecordedSettledAndAppliedWithItsRefusals: a map needs a route; a map that does not carry the brief's
// outcomes, cites lines it does not have or breaks the route is refused and not recorded; an outcome no slice carries
// is settled before anything is made; applying makes the epics and draft slices once, each recording what it serves.
// (MapTest)
func TestAMapIsRecordedSettledAndAppliedWithItsRefusals(t *testing.T) {
	t.Parallel()
	s := shapeProject(t, nil)
	s.projectAndEpic()
	s.goFor("IDEA-001", severalBrief)
	if msg := s.refused(shape.CodeNoRoute, "idea", "map", "IDEA-001", "--from", s.mapFile(severalMap())); !strings.Contains(msg, "has not been sized") {
		t.Fatalf("not sized: %q", msg)
	}
	s.ok("idea", "size", "IDEA-001")
	for _, c := range []struct {
		change func(m obj)
		want   string
	}{
		{func(m obj) { delete(mapSlice(m, 0), "outcomes") }, "'outcomes' lists the brief's outcomes"},
		{func(m obj) { mapSlice(m, 0)["outcomes"] = []any{"O-9"} }, "O-9 is not an outcome of the brief"},
		{func(m obj) { mapSlice(m, 0)["cites"] = []any{"9-900"} }, "the brief has"},
		{func(m obj) { mapSlice(m, 1)["epic"] = "E1"; m["epics"] = m["epics"].([]any)[:1] }, "more than one epic"},
	} {
		m := severalMap()
		c.change(m)
		if msg := s.mapRefused("IDEA-001", m); !strings.Contains(msg, c.want) {
			t.Errorf("want %q in %q", c.want, msg)
		}
	}
	if s.Exists(".factory/studio/draft/product/ideas/IDEA-001.map.json") {
		t.Fatal("a refused map was recorded")
	}

	partial := severalMap()
	partial["epics"] = partial["epics"].([]any)[:1]
	partial["slices"] = []any{mapSlice(partial, 0), obj{"key": "S2", "title": "Renew from the catalogue", "scope": "One loan, from the catalogue",
		"epic": "EPIC-001", "depends_on": []any{"S1"}, "outcomes": []any{"O-1"}, "cites": []any{"9"}}}
	recorded := s.recordMap("IDEA-001", partial)
	if !slices.Equal(strs(recorded["not_covered"]), []string{"O-2"}) || recorded["can_apply"] != false {
		t.Fatalf("recorded: %v", recorded)
	}
	if kind := at(s.ok("status"), "ideas", "ideas").([]any)[0].(obj)["next"].(obj)["kind"]; kind != "settle" {
		t.Fatalf("status next: %v", kind)
	}
	if msg := s.refused(shape.CodeNotSettled, "idea", "apply", "IDEA-001"); !strings.Contains(msg, "Nothing was made") {
		t.Fatalf("apply unsettled: %q", msg)
	}
	for _, c := range []struct{ outcome, as, code, want string }{
		{"O-1", "later", shape.CodeMapRefused, "already carried by S1"},
		{"O-2", "slice:S9", shape.CodeMapRefused, "has no slice S9"},
		{"O-2", "never", shape.CodeMapRefused, "not a way to settle"},
		{"O-7", "later", shape.CodeNotOutcome, "not an outcome of"},
	} {
		if msg := s.refused(c.code, "idea", "settle", "IDEA-001", "--outcome", c.outcome, "--as", c.as, "--reason", "Why."); !strings.Contains(msg, c.want) {
			t.Errorf("%v: %q", c, msg)
		}
	}
	settled := s.ok("idea", "settle", "IDEA-001", "--outcome", "O-2", "--as", "slice:S2", "--reason", "The catalogue says why.")
	if settled["can_apply"] != true || at(settled, "settled", "as") != "slice" {
		t.Fatalf("settled: %v", settled)
	}
	if kind := at(s.ok("status"), "ideas", "ideas").([]any)[0].(obj)["next"].(obj)["kind"]; kind != "apply" {
		t.Fatalf("status next: %v", kind)
	}
	if got := strs(mapSlice(s.ok("idea", "map-status", "IDEA-001")["map"].(obj), 1)["outcomes"]); !slices.Equal(got, []string{"O-1", "O-2"}) {
		t.Fatalf("map-status: %v", got)
	}

	applied := s.ok("idea", "apply", "IDEA-001")
	madeEpics, madeSlices := strs(at(applied, "made", "epics")), strs(at(applied, "made", "slices"))
	// The fixture spec shipped as SLICE-001 names SLICE-002 to SLICE-004 as deferred work, so the first free is 005.
	if !slices.Equal(madeEpics, []string{"EPIC-002"}) || !slices.Equal(madeSlices, []string{"SLICE-005", "SLICE-006"}) || applied["stage"] != "shaped" {
		t.Fatalf("applied: %v", applied)
	}
	var epic product.Epic
	if err := store.Read(s.Path(".factory/studio/draft/product/epics/EPIC-002.json"), &epic); err != nil || epic.Serves == nil ||
		epic.Serves.Idea != "IDEA-001" || !slices.Equal(epic.Serves.Outcomes, []string{"O-1"}) {
		t.Fatalf("the epic made: %+v %v", epic, err)
	}
	if strings.Contains(s.Read(".factory/studio/draft/product/epics/EPIC-001.json"), "serves") {
		t.Fatal("an existing epic the map names was changed")
	}
	second := s.workOrder("SLICE-006")
	if second.Serves == nil || second.Serves.Idea != "IDEA-001" || !slices.Equal(second.Serves.Outcomes, []string{"O-1", "O-2"}) || second.EpicID != "EPIC-001" ||
		!slices.Equal(second.Dependencies, []string{"SLICE-005"}) || second.Status != product.Draft {
		t.Fatalf("the second slice: %+v", second)
	}
	if r := s.idea("IDEA-001"); r.Stage != "shaped" || !slices.Equal(r.Made.Epics, madeEpics) || !slices.Equal(r.Made.Slices, madeSlices) {
		t.Fatalf("the record: %+v", r)
	}
	if v := s.ok("validate"); v["valid"] != true {
		t.Fatalf("validate: %v", v)
	}

	// Applying again makes nothing twice; nothing more can be mapped, settled, decided or sized.
	again := s.ok("idea", "apply", "IDEA-001")
	if len(strs(at(again, "made", "epics")))+len(strs(at(again, "made", "slices"))) != 0 || !slices.Equal(strs(at(again, "kept", "slices")), madeSlices) {
		t.Fatalf("again: %v", again)
	}
	if here := s.slicesHere(); !slices.Equal(here, madeSlices) {
		t.Fatalf("slices: %v", here)
	}
	if msg := s.refused("shaped", "idea", "map", "IDEA-001", "--from", s.mapFile(severalMap())); !strings.Contains(msg, "already shaped") {
		t.Fatalf("map again: %q", msg)
	}
	if msg := s.refused(shape.CodeMapApplied, "idea", "settle", "IDEA-001", "--outcome", "O-2", "--as", "later", "--reason", "x"); !strings.Contains(msg, "already been applied") {
		t.Fatalf("settle again: %q", msg)
	}
	if msg := s.refused("shaped", "verdict", "record", "IDEA-001", "--decision", "no", "--reason", "No."); !strings.Contains(msg, "already shaped") {
		t.Fatalf("verdict again: %q", msg)
	}
	if msg := s.refused("shaped", "idea", "size", "IDEA-001"); !strings.Contains(msg, "already shaped") {
		t.Fatalf("size again: %q", msg)
	}
}

// TestTheRouteDecidesTheShapeOfTheMap: one slice holds exactly one slice; an epic keeps every slice in one epic; a
// brief changed after the map stops apply, and nothing is made. (MapTest)
func TestTheRouteDecidesTheShapeOfTheMap(t *testing.T) {
	t.Parallel()
	t.Run("one slice", func(t *testing.T) {
		t.Parallel()
		s := shapeProject(t, nil)
		s.projectAndEpic()
		s.sized("IDEA-001", oneBrief)
		two := oneMap()
		two["slices"] = append(two["slices"].([]any), obj{"key": "S2", "title": "Renew another", "scope": "One loan", "epic": "EPIC-001",
			"depends_on": []any{"S1"}, "outcomes": []any{"O-1"}, "cites": []any{"9-10"}})
		if msg := s.mapRefused("IDEA-001", two); !strings.Contains(msg, "exactly one slice") {
			t.Fatalf("%q", msg)
		}
		if out := s.recordMap("IDEA-001", oneMap()); out["can_apply"] != true {
			t.Fatalf("map: %v", out)
		}
		applied := s.ok("idea", "apply", "IDEA-001")
		if len(strs(at(applied, "made", "epics"))) != 0 || !slices.Equal(strs(at(applied, "made", "slices")), []string{"SLICE-005"}) {
			t.Fatalf("made: %v", applied["made"])
		}
		if r := s.idea("IDEA-001"); len(r.Made.Epics) != 0 || !slices.Equal(r.Made.Slices, []string{"SLICE-005"}) {
			t.Fatalf("record: %+v", r.Made)
		}
	})
	t.Run("an epic", func(t *testing.T) {
		t.Parallel()
		s := shapeProject(t, nil)
		s.projectAndEpic()
		s.sized("IDEA-001", epicBrief)
		m := severalMap()
		if msg := s.mapRefused("IDEA-001", m); !strings.Contains(msg, "every slice in the map is in one epic") {
			t.Fatalf("%q", msg)
		}
		mapSlice(m, 1)["epic"] = "E1"
		m["epics"] = m["epics"].([]any)[:1]
		if out := s.recordMap("IDEA-001", m); out["can_apply"] != true {
			t.Fatalf("map: %v", out)
		}
	})
	t.Run("a brief changed after the map", func(t *testing.T) {
		t.Parallel()
		s := shapeProject(t, nil)
		s.projectAndEpic()
		s.sized("IDEA-001", severalBrief)
		s.recordMap("IDEA-001", severalMap())
		s.writeBrief("IDEA-001", strings.Replace(severalBrief, "call or come in", "phone or visit", 1))
		if msg := s.refused("needs-go", "idea", "apply", "IDEA-001"); !strings.Contains(msg, "no longer holds") {
			t.Fatalf("%q", msg)
		}
		if here := s.slicesHere(); len(here) != 0 {
			t.Fatalf("made: %v", here)
		}
	})
}

// TestAnApplyCutShortIsFinishedByTheNext: an apply that stopped after making the epics (one of them made but not yet
// recorded) and the first slice is finished by the next, which makes only what is missing. (MapTest)
func TestAnApplyCutShortIsFinishedByTheNext(t *testing.T) {
	t.Parallel()
	s := shapeProject(t, nil)
	s.applied(severalBrief, nil)
	// As the first run would have left it had it stopped making S2's slice, EPIC-003 made but its number not recorded.
	path := s.Path(".factory/studio/draft/product/ideas/IDEA-001.map.json")
	var data shape.IdeaMap
	if err := store.Read(path, &data); err != nil {
		t.Fatal(err)
	}
	data.Applied.Epics["E2"] = "trying"
	delete(data.Applied.Slices, "S2")
	if err := store.Write(path, &data); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(s.Path(".factory/studio/draft/product/slices/SLICE-006.json")); err != nil {
		t.Fatal(err)
	}
	r := s.idea("IDEA-001")
	r.Stage, r.Made = "decided", nil
	if err := store.Write(s.Path(".factory/studio/draft/product/ideas/IDEA-001.json"), r); err != nil {
		t.Fatal(err)
	}
	done := s.ok("idea", "apply", "IDEA-001")
	if !slices.Equal(strs(at(done, "made", "slices")), []string{"SLICE-006"}) || !slices.Equal(strs(at(done, "kept", "slices")), []string{"SLICE-005"}) ||
		len(strs(at(done, "made", "epics"))) != 0 || !slices.Equal(strs(at(done, "kept", "epics")), []string{"EPIC-002", "EPIC-003"}) {
		t.Fatalf("done: %v / %v", done["made"], done["kept"])
	}
	if r := s.idea("IDEA-001"); r.Stage != "shaped" || !slices.Equal(r.Made.Epics, []string{"EPIC-002", "EPIC-003"}) ||
		!slices.Equal(r.Made.Slices, []string{"SLICE-005", "SLICE-006"}) {
		t.Fatalf("record: %+v %+v", r.Stage, r.Made)
	}
}

// TestOutOfScopeAndLaterNeedAReason: leaving an outcome out of scope or for later needs the product manager's reason
// (the app's words say "your reason"); a map slice carrying it needs none. (SettleTest)
func TestOutOfScopeAndLaterNeedAReason(t *testing.T) {
	t.Parallel()
	s := shapeProject(t, nil)
	s.projectAndEpic()
	s.sized("IDEA-001", severalBrief)
	m := severalMap()
	mapSlice(m, 1)["outcomes"] = []any{"O-1"}
	s.recordMap("IDEA-001", m)
	for _, how := range []string{"out-of-scope", "later"} {
		for _, reason := range [][]string{nil, {"--reason", "   "}} {
			args := append([]string{"idea", "settle", "IDEA-001", "--outcome", "O-2", "--as", how}, reason...)
			if msg := s.refused(shape.CodeNeedsReason, args...); !strings.Contains(msg, "needs the product manager's reason") {
				t.Errorf("%s %v: %q", how, reason, msg)
			}
		}
		if msg := s.appRefusal("idea", "settle", "IDEA-001", "--outcome", "O-2", "--as", how); !strings.Contains(msg, "needs your reason") {
			t.Errorf("app %s: %q", how, msg)
		}
	}
	if got := strs(s.ok("idea", "map-status", "IDEA-001")["not_covered"]); !slices.Equal(got, []string{"O-2"}) {
		t.Fatalf("not covered: %v", got)
	}
	if out := s.ok("idea", "settle", "IDEA-001", "--outcome", "O-2", "--as", "later", "--reason", "After the summer."); at(out, "settled", "reason") != "After the summer." {
		t.Fatalf("settled: %v", out)
	}
	s.ok("idea", "settle", "IDEA-001", "--outcome", "O-2", "--as", "slice:S2") // a slice needs no reason
}

// TestHighRiskAreasAreTheScanRuleOnWhatTheRulesSlicesChanged: the high-risk areas are the security scan's rule on the
// files each touched rule's slice changed when it merged; counted, never part of the rule above a small change; with
// nothing on this computer to say which files changed, not determined, never read as none. (HighRiskTest)
func TestHighRiskAreasAreTheScanRuleOnWhatTheRulesSlicesChanged(t *testing.T) {
	t.Parallel()
	s := shapeProject(t, nil)
	s.ship("SLICE-002", shippedSpec(t, "SLICE-002", effectsOnSlice001), "src/auth/login.py", "src/billing/invoice.py", "src/catalogue/search.py")
	sized := s.sized("IDEA-001", briefWith(2, "Lending (EPIC-001), Member account", "SLICE-002/FR-01, SLICE-001/FR-01"))
	if at(sized, "counted", "high_risk_areas") != 2.0 || sized["route"] != "several-epics" {
		t.Fatalf("sized: %v", sized["counted"])
	}
	areas := at(sized, "high_risk", "areas").([]any)
	var names []string
	for _, a := range areas {
		a := a.(obj)
		names = append(names, a["area"].(string))
		if len(strs(a["files"])) != 1 || !slices.Equal(strs(a["rules"]), []string{"SLICE-002/FR-01"}) {
			t.Errorf("area: %v", a)
		}
	}
	if joined := strings.Join(names, " | "); !strings.Contains(joined, "sign-in") || !strings.Contains(joined, "billing") {
		t.Fatalf("areas: %v", names)
	}
	if basis := at(sized, "high_risk", "basis").(string); !strings.Contains(basis, "integration branch") {
		t.Fatalf("basis: %q", basis)
	}

	// No commit on this computer to read the slices' changes from: not determined, and never a small change.
	p := testkit.New(t)
	inForce := true
	p.Root = &cli.Command{Name: "mach", Sub: Commands(Needs{Shipped: func(context.Context, string) work.Shipped {
		return shippedOnly("SLICE-001/FR-01", "SLICE-001/INV-02", &inForce)
	}, RiskFor: riskFor})}
	none := &shaping{Project: p}
	out := none.sized("IDEA-001", briefWith(1, "Lending (EPIC-001)", "SLICE-001/FR-01"))
	if at(out, "counted", "high_risk_areas") != nil || !slices.Equal(strs(at(out, "high_risk", "not_determined")), []string{"SLICE-001/FR-01"}) ||
		!strings.Contains(at(out, "high_risk", "not_determined_note").(string), "Not determined") || out["route"] != "one-slice" {
		t.Fatalf("not determined: %v / %v", out["route"], out["high_risk"])
	}
	if out := none.sized("IDEA-002", noRuleBrief); at(out, "counted", "high_risk_areas") != 0.0 || out["route"] != "small-change" {
		t.Fatalf("no rules: %v / %v", out["route"], out["counted"])
	}
}

// shippedOnly is shipped rules with no commit to read their slices from.
func shippedOnly(rule1, rule2 string, inForce *bool) work.Shipped {
	epic := "EPIC-001"
	return work.Shipped{Rules: []work.ShippedRule{{Rule: rule1, InForce: inForce}, {Rule: rule2, InForce: inForce}},
		InForce: []work.InForceRule{{Rule: rule1, EpicID: &epic, Status: "in force"}, {Rule: rule2, EpicID: &epic, Status: "in force"}}}
}

// TestSizingASmallChange: one outcome in one capability, at most the setting's shipped rules and nothing in a
// high-risk area is a small change; the other routes route as before; the limit comes from the settings, a value out
// of range read as the default with a note. (SmallRouteTest)
func TestSizingASmallChange(t *testing.T) {
	t.Parallel()
	s := shapeProject(t, nil)
	sized := s.sized("IDEA-001", smallBrief)
	if sized["route"] != "small-change" || sized["route_words"] != "a small change" ||
		sized["why"] != "The brief has one outcome in one capability, 1 shipped rule, at most 1, and nothing in a high-risk area, so the route is a small change." {
		t.Fatalf("small: %v / %v", sized["route"], sized["why"])
	}
	if s.idea("IDEA-001").Route.Route != "small-change" || !strings.Contains(sized["rule"].(string), "is a small change") || sized["settings_notes"] != nil {
		t.Fatalf("small: %v", sized)
	}
	if shown := s.ok("idea", "show", "IDEA-001"); at(shown, "route", "route") != "small-change" { // the record passes its own check
		t.Fatalf("show: %v", shown["route"])
	}
	for i, c := range []struct{ text, route, why string }{
		{oneBrief, "one-slice", "The brief has one outcome and 2 shipped rules, at most three, so the route is one slice."},
		{epicBrief, "epic", "The brief has 2 outcomes inside one capability, so the route is an epic."},
		{severalBrief, "several-epics", "The brief's outcomes are in 2 different capabilities, so the route is several epics."},
	} {
		id := []string{"IDEA-002", "IDEA-003", "IDEA-004"}[i]
		s.add("Another")
		if out := s.sized(id, c.text); out["route"] != c.route || out["why"] != c.why {
			t.Errorf("%s: %v / %v", c.route, out["route"], out["why"])
		}
	}

	q := shapeProject(t, nil)
	settings := func(value int) {
		q.Write(".factory/config.json", fmt.Sprintf(`{"intent": {"small_change": {"changed_shipped_rules": %d}}}`, value))
	}
	settings(0)
	if out := q.sized("IDEA-001", smallBrief); out["route"] != "one-slice" {
		t.Fatalf("limit 0: %v", out["route"])
	}
	q.add("Without a rule")
	if out := q.sized("IDEA-002", noRuleBrief); out["why"] != "The brief has one outcome in one capability, no shipped rule, and nothing in a high-risk area, so the route is a small change." {
		t.Fatalf("no rule: %v", out["why"])
	}
	settings(2) // out of range: read as the default, with a note
	q.add("Again")
	out := q.sized("IDEA-003", smallBrief)
	if out["route"] != "small-change" || !strings.Contains(strings.Join(strs(out["settings_notes"]), " "), "changed_shipped_rules") {
		t.Fatalf("out of range: %v / %v", out["route"], out["settings_notes"])
	}
}

// TestARuleWhoseSliceChangedAHighRiskFileIsNotASmallChange (SmallRouteTest)
func TestARuleWhoseSliceChangedAHighRiskFileIsNotASmallChange(t *testing.T) {
	t.Parallel()
	s := shapeProject(t, nil)
	s.ship("SLICE-002", shippedSpec(t, "SLICE-002", effectsOnSlice001), "src/auth/login.py")
	out := s.sized("IDEA-001", briefWith(1, "Lending (EPIC-001)", "SLICE-002/FR-01"))
	if out["route"] != "one-slice" || at(out, "counted", "high_risk_areas") != 1.0 {
		t.Fatalf("SLICE-002's rule: %v / %v", out["route"], out["counted"])
	}
	s.add("Another")
	if out := s.sized("IDEA-002", briefWith(1, "Lending (EPIC-001)", "SLICE-001/FR-01")); out["route"] != "small-change" {
		t.Fatalf("SLICE-001's rule: %v / %v", out["route"], out["counted"])
	}
}

// TestASmallChangeIsAppliedOnTheProductManagersWord: the map of a small change holds one slice; applying it needs the
// product manager's word on its kind and makes one draft small slice through slice new --small's own start; a fix is
// of the one rule the brief touches, which must be in force; the kind is only for a small change. (SmallRouteTest)
func TestASmallChangeIsAppliedOnTheProductManagersWord(t *testing.T) {
	t.Parallel()
	small := func(t *testing.T, text string) *shaping {
		s := shapeProject(t, nil)
		s.projectAndEpic()
		if out := s.sized("IDEA-001", text); out["route"] != "small-change" {
			t.Fatalf("size: %v", out)
		}
		return s
	}
	t.Run("an adjustment", func(t *testing.T) {
		t.Parallel()
		s := small(t, smallBrief)
		two := oneMap()
		two["slices"] = append(two["slices"].([]any), obj{"key": "S2", "title": "Say why it is refused", "scope": "One loan, from the loans page",
			"epic": "EPIC-001", "depends_on": []any{}, "outcomes": []any{"O-1"}, "cites": []any{"9-10"}})
		if msg := s.mapRefused("IDEA-001", two); !strings.Contains(msg, "The route is a small change, so the map holds exactly one slice") {
			t.Fatalf("%q", msg)
		}
		s.recordMap("IDEA-001", oneMap())
		if next := s.next("IDEA-001"); next["kind"] != "apply" || !strings.Contains(next["sentence"].(string), "--change fix|adjustment") {
			t.Fatalf("next: %v", next)
		}
		msg := s.refused(brief.CodeSmallChange, "idea", "apply", "IDEA-001")
		if !strings.Contains(msg, "which kind it is") || !strings.Contains(msg, "Nothing was made") || s.idea("IDEA-001").Stage != "decided" || len(s.slicesHere()) != 0 {
			t.Fatalf("no kind: %q", msg)
		}
		applied := s.ok("idea", "apply", "IDEA-001", "--change", "adjustment")
		if applied["stage"] != "shaped" || at(applied, "small_change", "change") != "adjustment" || at(applied, "small_change", "shipped_rule") != nil {
			t.Fatalf("applied: %v", applied)
		}
		w := s.workOrder(strs(at(applied, "made", "slices"))[0])
		if w.Kind != product.KindSmall || w.Small == nil || w.Small.Change != "adjustment" || w.Small.ShippedRule != nil || w.Widened != nil ||
			w.Status != product.Draft || w.Serves == nil || w.Serves.Idea != "IDEA-001" || !slices.Equal(w.Serves.Outcomes, []string{"O-1"}) {
			t.Fatalf("the slice: %+v", w)
		}
		again := s.ok("idea", "apply", "IDEA-001") // nothing new is made, so no kind is asked for
		if _, asked := again["small_change"]; asked || len(strs(at(again, "made", "slices"))) != 0 {
			t.Fatalf("again: %v", again)
		}
	})
	t.Run("a fix", func(t *testing.T) {
		t.Parallel()
		s := small(t, smallBrief)
		s.recordMap("IDEA-001", oneMap())
		applied := s.ok("idea", "apply", "IDEA-001", "--change", "fix")
		w := s.workOrder(strs(at(applied, "made", "slices"))[0])
		if w.Kind != product.KindSmall || w.Small.Change != "fix" || w.Small.ShippedRule == nil || *w.Small.ShippedRule != "SLICE-001/INV-02" {
			t.Fatalf("fix: %+v", w.Small)
		}
		for _, row := range s.ok("status")["slices"].([]any) {
			if row := row.(obj); row["slice_id"] == w.SliceID && row["kind"] != "small" {
				t.Fatalf("status: %v", row)
			}
		}
	})
	t.Run("a fix of no rule", func(t *testing.T) {
		t.Parallel()
		s := small(t, noRuleBrief)
		s.recordMap("IDEA-001", oneMap())
		if msg := s.refused(brief.CodeSmallChange, "idea", "apply", "IDEA-001", "--change", "fix"); !strings.Contains(msg, "touches none") {
			t.Fatalf("%q", msg)
		}
		if s.idea("IDEA-001").Stage != "decided" {
			t.Fatal("shaped by a refused apply")
		}
		if out := s.ok("idea", "apply", "IDEA-001", "--change", "adjustment"); at(out, "small_change", "change") != "adjustment" {
			t.Fatalf("adjustment: %v", out)
		}
	})
	t.Run("not a small change", func(t *testing.T) {
		t.Parallel()
		s := shapeProject(t, nil)
		s.projectAndEpic()
		s.sized("IDEA-001", oneBrief)
		s.recordMap("IDEA-001", oneMap())
		if msg := s.refused(brief.CodeSmallChange, "idea", "apply", "IDEA-001", "--change", "fix"); !strings.Contains(msg, "is for an idea whose route is a small change") {
			t.Fatalf("%q", msg)
		}
		applied := s.ok("idea", "apply", "IDEA-001")
		if _, ok := applied["small_change"]; ok || s.workOrder(strs(at(applied, "made", "slices"))[0]).Kind != "" {
			t.Fatalf("a one-slice route makes a full slice: %v", applied)
		}
	})
}
