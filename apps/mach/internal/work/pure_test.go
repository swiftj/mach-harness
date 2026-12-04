package work

import (
	"encoding/json/v2"
	"strings"
	"testing"

	"mach/internal/config"
)

// From tests/test_effects.py.

const effectsTable = `# SLICE-004: Returns

## Effects on shipped behaviour

| Shipped rule | Effect | In this slice | Note |
|---|---|---|---|
| SLICE-003/FR-02 | kept | AC-04 | A returned item is not overdue. |
| SLICE-003/R3 | replaced | FR-05 | |
| SLICE-002/INV-01 | retired | | The product manager's reason \| with a bar. |

## Next
`

func codes(problems []Problem) []string {
	var out []string
	for _, p := range problems {
		out = append(out, p.Code)
	}
	return out
}

func TestEffectsGrammar(t *testing.T) {
	if e := ParseEffects("# Spec\n"); e.Present {
		t.Error("an absent section is present")
	}
	if e := ParseEffects("## Effects on shipped behaviour\n\nNone.\n"); !e.None || len(e.Problems) != 0 {
		t.Errorf("None.: %+v", e)
	}
	e := ParseEffects(effectsTable)
	if len(e.Problems) != 0 || len(e.Rows) != 3 || e.Rows[1].Effect != "replaced" || e.Rows[2].InSlice != nil {
		t.Fatalf("%+v", e)
	}
	if e.Rows[2].Note != "The product manager's reason | with a bar." {
		t.Errorf("an escaped bar: %q", e.Rows[2].Note)
	}
	cases := map[string]string{
		"| SLICE-3/FR-02 | kept | AC-04 | |":          "effects-rule",
		"| SLICE-003/FR-02 | kept | | |":              "effects-kept-scenario",
		"| SLICE-003/FR-02 | kept | FR-01 | |":        "effects-wrong-id",
		"| SLICE-003/FR-02 | changed | | |":           "effects-replacement",
		"| SLICE-003/FR-02 | retired | | |":           "effects-retired-note",
		"| SLICE-003/FR-02 | moved | | |":             "effects-unknown-effect",
		"| SLICE-003/FR-02 | kept |":                  "effects-row",
		"| SLICE-003/FR-02 | retired | FR-01 | why |": "effects-wrong-id",
	}
	for row, code := range cases {
		text := "## Effects on shipped behaviour\n\n| Shipped rule | Effect | In this slice | Note |\n|---|---|---|---|\n" + row + "\n"
		if got := codes(ParseEffects(text).Problems); !contains(got, code) {
			t.Errorf("%s: %v, want %s", row, got, code)
		}
	}
	structure := map[string]string{
		"## Effects on shipped behaviour\n":                                                                                 "effects-empty",
		"## Effects on shipped behaviour\n\nNone.\nNone.\n":                                                                 "effects-none",
		"## Effects on shipped behaviour\n\nnone\n":                                                                         "effects-none",
		"## Effects on shipped behaviour\n\nSomething else.\n":                                                              "effects-content",
		"## Effects on shipped behaviour\n\n| A | B |\n|---|---|\n":                                                         "effects-header",
		"## Effects on shipped behavior\n\nNone.\n":                                                                         "effects-heading",
		"## Effects on shipped behaviour\n\nNone.\n\n## Effects on shipped behaviour\n\nNone.\n":                            "effects-duplicate",
		"## Effects on shipped behaviour\n\nNone.\n\n| Shipped rule | Effect | In this slice | Note |\n|---|---|---|---|\n": "effects-none-and-table",
		"## Effects on shipped behaviour\n\n| Shipped rule | Effect | In this slice | Note |\n|---|---|---|---|\n":          "effects-no-rows",
		"## Effects on shipped behaviour\n\n```\nNone.\n```\n":                                                              "effects-content",
	}
	for text, code := range structure {
		if got := codes(ParseEffects(text).Problems); !contains(got, code) {
			t.Errorf("%q: %v, want %s", text, got, code)
		}
	}
	dup := "## Effects on shipped behaviour\n\n| Shipped rule | Effect | In this slice | Note |\n|---|---|---|---|\n" +
		"| SLICE-003/FR-02 | kept | AC-04 | |\n| SLICE-003/FR-02 | kept | AC-05 | |\n"
	if e := ParseEffects(dup); len(e.Rows) != 2 || !contains(codes(e.Problems), "effects-duplicate-rule") {
		t.Errorf("%+v", e)
	}
	// A comment is not part of the grammar; nothing fails on any text.
	if e := ParseEffects("## Effects on shipped behaviour\n\n<!-- hint -->\nNone.\n"); !e.None || len(e.Problems) != 0 {
		t.Errorf("%+v", e)
	}
	ParseEffects("## Effects on shipped behaviour\n|")
}

func TestEffectsCheck(t *testing.T) {
	no := false
	shipped := []ShippedRule{{Rule: "SLICE-003/FR-02"}, {Rule: "SLICE-003/R3", InForce: &no,
		SupersededBy: []Supersedes{{Effect: "replaced", By: "SLICE-005/FR-01", SliceID: "SLICE-005"}}}}
	parsed := ParseEffects(effectsTable)
	problems := CheckEffects(parsed, shipped, "SLICE-004", []string{"AC-04"}, []ShippedRule{{Rule: "SLICE-002/INV-01", SliceID: "SLICE-002"}})
	got := codes(problems)
	for _, want := range []string{"effects-not-in-force", "effects-not-in-this-slice", "effects-ships-first"} {
		if !contains(got, want) {
			t.Errorf("%v lacks %s", got, want)
		}
	}
	for _, p := range problems {
		if p.Code == "effects-not-in-force" && !strings.Contains(p.Message, "replaced by SLICE-005/FR-01") {
			t.Error(p.Message)
		}
		if p.Code == "effects-ships-first" && p.Severity != "warning" {
			t.Error("ships-first is a warning")
		}
	}
	if got := codes(CheckEffects(parsed, nil, "SLICE-003", nil, nil)); !contains(got, "effects-own-slice") || !contains(got, "effects-not-shipped") {
		t.Errorf("%v", got)
	}
}

// From tests/test_small_change.py (RulesTest, SettingsTest, PlanTest, RecordTest).

func TestSmallRules(t *testing.T) {
	l := defaultLimits
	small := func(m *SpecModel, text string, f SmallFacts) Verdict { return JudgeSpec(m, text, f, l) }
	base := func() *SpecModel {
		m := &SpecModel{SliceID: "SLICE-009"}
		m.FunctionalRequirements = []SpecItem{{ID: "FR-01"}}
		return m
	}
	if v := small(base(), "", SmallFacts{}); !v.Small || v.Sentence != SmallSentence {
		t.Errorf("%+v", v)
	}
	var two SpecModel
	if err := json.Unmarshal([]byte(`{"slice_id": "SLICE-009", "summary": {"actor": "Admin or member (of a team, or not)"}}`), &two); err != nil {
		t.Fatal(err)
	}
	if v := small(&two, "", SmallFacts{}); Val(v.Rule) != "actor" {
		t.Errorf("two actors: %+v", v)
	}
	two.Summary.Actor = Str("Admin (owner or deputy)")
	if v := small(&two, "", SmallFacts{}); !v.Small {
		t.Errorf("one actor with a bracket: %+v", v)
	}
	cases := []struct {
		rule string
		m    func() *SpecModel
		text string
		f    SmallFacts
	}{
		{"capability", base, "", SmallFacts{Epics: []string{"E1", "E2"}}},
		{"requirements", func() *SpecModel {
			m := base()
			m.FunctionalRequirements = make([]SpecItem, 4)
			return m
		}, "", SmallFacts{}},
		{"matrix", base, "### Decision matrix\n\n| a |\n\ntext\n\n| b |\n", SmallFacts{}},
		{"changed-rules", func() *SpecModel {
			m := base()
			m.Effects = []EffectRow{{Effect: "changed"}, {Effect: "replaced"}}
			return m
		}, "", SmallFacts{}},
		{"retired-rule", func() *SpecModel { m := base(); m.Effects = []EffectRow{{Effect: "retired"}}; return m }, "", SmallFacts{}},
		{"permission", func() *SpecModel { m := base(); m.RequiredPermissions = Str("Admin role"); return m }, "", SmallFacts{}},
		{"unshipped-dependency", base, "", SmallFacts{DependsOn: []string{"SLICE-002"}}},
		{"risk", base, "", SmallFacts{Risks: []string{"Medium", "High"}}},
	}
	for _, c := range cases {
		if v := small(c.m(), c.text, c.f); v.Small || Val(v.Rule) != c.rule {
			t.Errorf("%s: %+v", c.rule, v)
		}
	}
	if v := small(base(), "", SmallFacts{DependsOn: []string{"SLICE-002"}, ShippedSlices: []string{"SLICE-002"}}); !v.Small {
		t.Error("a shipped dependency")
	}
	if v := small(base(), "", SmallFacts{Risks: []string{"High"}, Epics: []string{"E1", "E2"}}); Val(v.Rule) != "capability" || len(v.Failed) != 2 {
		t.Errorf("the first rule decides: %+v", v)
	}
	for _, rule := range SmallRules {
		s := SmallSentenceOf(rule, l)
		if got, quoted := SentenceIn("The Factory says: " + s + " Thanks."); got != rule || quoted != s {
			t.Errorf("%s: %s %q", rule, got, quoted)
		}
	}
	if !IsShippedRule("SLICE-003/FR-02") || IsShippedRule("SLICE-003/AC-02") {
		t.Error("IsShippedRule")
	}
}

func TestSmallSettings(t *testing.T) {
	cfg := config.Default()
	if l, notes := SmallLimits(cfg); l != defaultLimits || notes != nil {
		t.Errorf("%+v %v", l, notes)
	}
	cfg.Intent.SmallChange.Requirements, cfg.Intent.SmallChange.ChangedShippedRules = 2, 5
	l, notes := SmallLimits(cfg)
	if l.Requirements != 2 || l.ChangedShippedRules != 1 || len(notes) != 1 {
		t.Errorf("%+v %v", l, notes)
	}
	cfg.Intent.SmallChange.ChangedShippedRules = 0
	if l, _ := SmallLimits(cfg); !strings.Contains(SmallSentenceOf("changed-rules", l), "at most 0 shipped rules") {
		t.Error(SmallSentenceOf("changed-rules", l))
	}
}

func TestSmallPlanRules(t *testing.T) {
	riskFor := func(_, f string) (string, string) {
		if strings.HasPrefix(f, "auth/") {
			return "High", "authentication"
		}
		return "Low", ""
	}
	if v := JudgePlan("", []string{"app.py"}, nil, nil, riskFor, defaultLimits); !v.Small {
		t.Error("small")
	}
	if v := JudgePlan("", []string{"auth/login.py"}, nil, nil, riskFor, defaultLimits); Val(v.Rule) != "high-risk-file" || v.HighRisk[0].Why != "authentication" {
		t.Errorf("%+v", v)
	}
	if v := JudgePlan("", nil, []string{"api.yaml"}, []string{"docs/adr/0002.md"}, riskFor, defaultLimits); Val(v.Rule) != "contract" || len(v.Failed) != 2 {
		t.Errorf("%+v", v)
	}
	w := Widening(VerdictOf([]string{"adr"}, defaultLimits), "2026-12-04T09:00:00+00:00", "check-plan")
	if Val(w.Rule) != "adr" || w.Reason != SmallSentenceOf("adr", defaultLimits) || w.By != "check-plan" {
		t.Errorf("%+v", w)
	}
}

// From the dependency tests (tests/test_build_install.py's plan part).

func TestPlanDependencies(t *testing.T) {
	plan := "## Tasks\n\n- [ ] T02 [impl] x\n- [ ] T03 [impl] y\n\n## Dependencies\n\n<!-- a hint -->\n" +
		"- T02: `zod@3.23.8`\n- T02: `@scope/pkg@1.0.0` (dev)\n- T03: `httpx==0.27.2` (uv, in services/api)\n"
	deps, problems := ParseDependencies(plan)
	if len(problems) != 0 || len(deps) != 3 || deps[1].Name != "@scope/pkg" || !deps[1].Dev || deps[2].Manager != "uv" || deps[2].Folder != "services/api" {
		t.Fatalf("%+v %v", deps, problems)
	}
	bad := "## Dependencies\n\n- T02: `zod@^3.0.0`\n- T02: `zod@latest`\n- T02: `zod`\n- T09: `a@1.0.0`\n- T02: `b@1.0.0` (weird)\n- just words\n- None.\n"
	got := DependencyProblems("- [ ] T02 [impl] x\n" + bad)
	if len(got) != 6 {
		t.Errorf("%d problems: %v", len(got), got)
	}
	twice := DependencyProblems("- [ ] T02 [impl] x\n## Dependencies\n\n- T02: `zod@1.0.0`\n- T02: `Zod@1.0.0`\n")
	if len(twice) != 1 || !strings.Contains(twice[0], "twice") {
		t.Errorf("%v", twice)
	}
	if len(Declared(plan, "T02")) != 2 || Declared(bad, "T02") != nil {
		t.Error("Declared")
	}
	if cmd := strings.Join(InstallCommand("poetry", deps[:1], true), " "); cmd != "poetry add --group dev zod==3.23.8" {
		t.Error(cmd)
	}
}

// From tests/test_cell.py (CheckPlanTest's unreachable green) and tests/test_cell_lanes.py.

func TestUnreachableGreen(t *testing.T) {
	stuck := []string{
		"- [ ] T01 [test] Table (FR-01, FR-02)",
		"- [ ] T02 [test] Scenarios (AC-01, FR-06, FR-08, INV-03)",
		"- [ ] T03 [impl] Service (FR-01, FR-02, FR-06, INV-01)",
		"- [ ] T04 [impl] Route (FR-01, FR-08, INV-01)",
	}
	got := UnreachableGreen(stuck)
	if len(got) != 1 || !strings.Contains(got[0], "T04 [impl] implements FR-01, FR-08, but every [test] task for them (the last is T02) comes before T03 [impl]") {
		t.Errorf("%v", got)
	}
	fine := []string{"- [ ] T01 [test] a (FR-01)", "- [ ] T02 [impl] b (FR-01)", "- [ ] T03 [test] c (FR-02, FR-01)", "- [ ] T04 [impl] d (FR-02, FR-01, INV-01)"}
	if got := UnreachableGreen(fine); len(got) != 0 {
		t.Errorf("%v", got)
	}
}

func TestLaneParts(t *testing.T) {
	plan := "## Tasks\n\n### Before the lanes\n\n- [ ] T01 [test] a (FR-01)\n- [ ] T02 [impl] b (FR-01)\n\n### Lanes\n\n" +
		"- [ ] T03 [test] c (FR-02)\n- [ ] T04 [impl] d (FR-02) (after T03)\n\n```\n### not a heading\n```\n\n### After the lanes\n\n- [ ] T05 [docs] e\n\n## Next\n"
	r := readLaneParts(planTaskLines(plan))
	if !r.used || len(r.tasks) != 5 || r.tasks[0].part != "before" || r.tasks[3].after[0] != "T03" || r.tasks[4].part != "after" {
		t.Fatalf("%+v", r)
	}
	if p := laneProblems(r, nil); len(p) != 0 {
		t.Errorf("%v", p)
	}
	wrong := "## Tasks\n\n- [ ] T00 [test] z (FR-03)\n### Lanes\n\n- [ ] T01 [test] a (FR-01) (after T09)\n### Before the lanes\n\n- [ ] T02 [test] b (FR-02)\n### Odd\n"
	p := laneProblems(readLaneParts(planTaskLines(wrong)), map[string][]string{"T00": {"x.py"}})
	joined := strings.Join(p, "\n")
	for _, want := range []string{"is not one of the plan's parts", "comes after '### Lanes'", "comes before the first part heading", "(`x.py`)",
		"the plan has no task T09", "no [impl] task before the lanes"} {
		if !strings.Contains(joined, want) {
			t.Errorf("lacks %q:\n%s", want, joined)
		}
	}
	if old := readLaneParts(planTaskLines("## Tasks\n\n- [ ] T01 [test] a (FR-01)\n")); old.used {
		t.Error("a plan without parts uses them")
	}
}

func TestMarkdownAndAmendmentText(t *testing.T) {
	spec := "# S\n\n## Dependencies and permissions\n\n- **External dependencies:** None.\n\n## Amendments\n\nold\n"
	got := withDependencyLines(spec, []string{"SLICE-004"})
	if !strings.Contains(got, "- **External dependencies:** SLICE-004 (built and merged first)") {
		t.Error(got)
	}
	if withDependencyLines(got, []string{"SLICE-004"}) != got {
		t.Error("named twice")
	}
	if strings.Contains(stripAmendments(spec), "old") {
		t.Error("the amendments section stays")
	}
	entries := []Amendment{{N: 1, By: "Dana | Smith", At: "2026-12-04T09:00:00+00:00", Words: "<b>yes</b>", Summary: "s", BaseRevision: []byte("2")}}
	if out := withAmendments(spec, entries); !strings.Contains(out, "| 1 (r2) | 2026-12-04 | Dana / Smith | (b)yes(/b) | s |") {
		t.Error(out)
	}
	diff := unifiedDiff("a\nb\nc\n", "a\nB\nc\n", "specs/x.md", 1)
	if !strings.Contains(diff, "--- a/specs/x.md") || !strings.Contains(diff, "-b\n+B\n") {
		t.Error(diff)
	}
	if tableText(strings.Repeat("x", 700), 600) != strings.Repeat("x", 597)+"..." {
		t.Error("tableText")
	}
}
