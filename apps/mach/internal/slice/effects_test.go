package slice

import (
	"encoding/json/v2"
	"go/parser"
	"go/token"
	"reflect"
	"strings"
	"testing"
)

const effectsHead = "| Shipped rule | Effect | In this slice | Note |\n|---|---|---|---|\n"

func effectsSpec(section string) string {
	return "# SLICE-009: Returns\n\n## Summary\n\n- **Actor:** Member\n\n" + section + "\n## Open questions\n\n- None.\n"
}

func effectsTable(rows ...string) string {
	return "## Effects on shipped behaviour\n\n" + effectsHead + strings.Join(rows, "\n") + "\n"
}

func effectCodes(problems []EffectProblem) []string {
	codes := []string{}
	for _, p := range problems {
		codes = append(codes, p.Code)
	}
	return codes
}

func has(list []string, s string) bool { return contains(list, s) }

// From tests/test_effects.py GrammarTest.
func TestEffectsGrammar(t *testing.T) {
	t.Parallel()
	absent := ParseEffects(effectsSpec(""))
	if absent.Present || absent.None || len(absent.Rows) != 0 || len(absent.Problems) != 0 {
		t.Errorf("absent section: %+v", absent)
	}
	none := ParseEffects(effectsSpec("## Effects on shipped behaviour\n\nNone.\n"))
	if !none.Present || !none.None || len(none.Rows) != 0 || len(none.Problems) != 0 || none.Line != 7 {
		t.Errorf("None.: %+v", none)
	}

	example := ParseEffects(effectsSpec(effectsTable("| SLICE-003/FR-02 | kept | AC-04 | A returned item is not overdue. |",
		"| SLICE-003/R3 | replaced | FR-05 | |", "| SLICE-002/INV-01 | retired | | The product manager's reason. |",
		"| SLICE-004/FR-11 | changed | INV-02 | |")))
	if len(example.Problems) != 0 || example.None {
		t.Fatalf("the design example: %+v", example.Problems)
	}
	type got struct{ slice, rule, effect, in, note string }
	var rows []got
	for _, r := range example.Rows {
		in := "<nil>"
		if r.InSlice != nil {
			in = *r.InSlice
		}
		rows = append(rows, got{r.SliceID, r.RuleID, r.Effect, in, r.Note})
	}
	want := []got{{"SLICE-003", "FR-02", "kept", "AC-04", "A returned item is not overdue."}, {"SLICE-003", "R3", "replaced", "FR-05", ""},
		{"SLICE-002", "INV-01", "retired", "<nil>", "The product manager's reason."}, {"SLICE-004", "FR-11", "changed", "INV-02", ""}}
	if !reflect.DeepEqual(rows, want) || example.Rows[0].Line != 11 {
		t.Errorf("rows %+v, first on line %d", rows, example.Rows[0].Line)
	}

	if note := ParseEffects(effectsSpec(effectsTable(`| SLICE-002/INV-01 | retired | | Either a \| b. |`))).Rows[0].Note; note != "Either a | b." {
		t.Errorf("an escaped bar: %q", note)
	}
}

func TestEffectsEveryProblem(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"| SLICE-003/FR-02 | kept | AC-04 |":          "effects-row",
		"| SLICE-3/FR-02 | kept | AC-04 | |":          "effects-rule",
		"| SLICE-003/AC-02 | kept | AC-04 | |":        "effects-rule",
		"| SLICE-003/FR-02 | dropped | AC-04 | |":     "effects-unknown-effect",
		"| SLICE-003/FR-02 | Kept | AC-04 | |":        "effects-unknown-effect",
		"| SLICE-003/FR-02 | kept | | |":              "effects-kept-scenario",
		"| SLICE-003/FR-02 | kept | FR-04 | |":        "effects-wrong-id",
		"| SLICE-003/FR-02 | changed | | |":           "effects-replacement",
		"| SLICE-003/FR-02 | replaced | AC-01 | |":    "effects-wrong-id",
		"| SLICE-003/FR-02 | retired | FR-01 | why |": "effects-wrong-id",
		"| SLICE-003/FR-02 | retired | | |":           "effects-retired-note",
	}
	for row, code := range cases {
		parsed := ParseEffects(effectsSpec(effectsTable(row)))
		if !has(effectCodes(parsed.Problems), code) || len(parsed.Rows) != 0 {
			t.Errorf("%s: wanted %s, got %v and rows %v", row, code, effectCodes(parsed.Problems), parsed.Rows)
		}
		for _, p := range parsed.Problems {
			if p.Line != 11 {
				t.Errorf("%s: a problem on line %d", row, p.Line)
			}
		}
	}
}

func TestEffectsStructure(t *testing.T) {
	t.Parallel()
	dup := ParseEffects(effectsSpec(effectsTable("| SLICE-003/FR-02 | kept | AC-04 | |", "| SLICE-003/FR-02 | replaced | FR-01 | |")))
	if !reflect.DeepEqual(effectCodes(dup.Problems), []string{"effects-duplicate-rule"}) || dup.Problems[0].Line != 12 ||
		!strings.Contains(dup.Problems[0].Message, "line 11") {
		t.Errorf("a duplicate shipped rule: %+v", dup.Problems)
	}
	both := ParseEffects(effectsSpec("## Effects on shipped behaviour\n\nNone.\n\n" + effectsHead + "| SLICE-003/FR-02 | kept | AC-04 | |\n"))
	if !has(effectCodes(both.Problems), "effects-none-and-table") || both.None {
		t.Errorf("table and None.: %+v", both)
	}
	exactly := map[string][]string{
		"## Effects on shipped behaviour\n\n":                   {"effects-empty"},
		"## Effects on shipped behaviour\n\nNone\n":             {"effects-none"},
		"## Effects on shipped behaviour\n\nNothing changes.\n": {"effects-content"},
		"## Effects on shipped behaviour\n\n```\nNone.\n```\n":  nil,
	}
	for section, want := range exactly {
		got := effectCodes(ParseEffects(effectsSpec(section)).Problems)
		if want != nil && !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %v, wanted %v", section, got, want)
		}
	}
	includes := map[string]string{
		"## Effects on shipped behaviour\n\n| Rule | Effect | Here | Note |\n|---|---|---|---|\n| SLICE-003/FR-02 | kept | AC-04 | |\n": "effects-header",
		"## Effects on shipped behaviour\n\n| Shipped rule | Effect | In this slice | Note |\n| SLICE-003/FR-02 | kept | AC-04 | |\n":   "effects-separator",
		"## Effects on shipped behaviour\n\n" + effectsHead:                                                                             "effects-no-rows",
		effectsTable("| SLICE-003/FR-02 | kept | AC-04 | |") + "\n" + effectsHead + "| SLICE-003/FR-03 | kept | AC-04 | |\n":            "effects-tables",
		"## Effects on shipped behaviour\n\n### More\n\nNone.\n":                                                                        "effects-content",
		"## Effects on shipped behaviour\n\nNone.\nNone.\n":                                                                             "effects-none",
		"## Effects on shipped behaviour\n\n```\nNone.\n```\n":                                                                          "effects-content",
		"## Effects on shipped behaviour\n\n<!-- x -->\n| a |\n|---|\n|b|\n":                                                            "effects-header",
	}
	for section, code := range includes {
		if got := effectCodes(ParseEffects(effectsSpec(section)).Problems); !has(got, code) {
			t.Errorf("%q: %v, wanted %s among them", section, got, code)
		}
	}
}

func TestEffectsHeadingsFencesAndComments(t *testing.T) {
	t.Parallel()
	wrong := ParseEffects(effectsSpec("## Effects on shipped behavior\n\nNone.\n"))
	if wrong.Present || !reflect.DeepEqual(effectCodes(wrong.Problems), []string{"effects-heading"}) {
		t.Errorf("a misspelt heading: %+v", wrong)
	}
	if level := ParseEffects(effectsSpec("### Effects on shipped behaviour\n\nNone.\n")); !reflect.DeepEqual(effectCodes(level.Problems), []string{"effects-heading"}) {
		t.Errorf("a third-level heading: %+v", level.Problems)
	}
	twice := ParseEffects(effectsSpec("## Effects on shipped behaviour\n\nNone.\n\n## Effects on shipped behaviour\n\n" + effectsHead))
	if !reflect.DeepEqual(effectCodes(twice.Problems), []string{"effects-duplicate"}) || !twice.None {
		t.Errorf("twice: %+v", twice)
	}
	if ParseEffects(effectsSpec("```\n## Effects on shipped behaviour\n\nNone.\n```\n")).Present {
		t.Error("a heading inside a code block is not the section")
	}
	commented := ParseEffects(effectsSpec("## Effects on shipped behaviour\n\n<!-- write None. or the table -->\nNone.\n"))
	if !commented.None || len(commented.Problems) != 0 {
		t.Errorf("a comment: %+v", commented)
	}
}

func TestEffectsTotal(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"", "## Effects on shipped behaviour", "|||", "## Effects on shipped behaviour\n|", strings.Repeat("\x00", 10)} {
		parsed := ParseEffects(text)
		if parsed.Problems == nil || parsed.Rows == nil {
			t.Errorf("%q: nil lists", text)
		}
	}
	if got := (EffectProblem{Line: 3, Message: "x"}).Describe(); got != "line 3: x" {
		t.Error(got)
	}
	if got := (EffectProblem{Message: "x"}).Describe(); got != "x" {
		t.Error(got)
	}
}

func rules(names ...string) []ShippedRule {
	out := []ShippedRule{}
	for _, n := range names {
		out = append(out, ShippedRule{Rule: n})
	}
	return out
}

// From tests/test_effects.py CheckTest.
func TestCheckEffects(t *testing.T) {
	t.Parallel()
	parsed := ParseEffects(effectsSpec(effectsTable("| SLICE-003/FR-02 | kept | AC-04 | |", "| SLICE-003/R3 | replaced | FR-05 | |",
		"| SLICE-002/INV-01 | retired | | why |")))
	shipped := rules("SLICE-003/FR-02", "SLICE-003/R3", "SLICE-002/INV-01")
	if found := CheckEffects(parsed, shipped, "SLICE-009", []string{"AC-04", "FR-05"}, nil); len(found) != 0 {
		t.Errorf("all found: %+v", found)
	}
	inForce := true
	for i := range shipped {
		shipped[i].InForce = &inForce
	}
	if found := CheckEffects(parsed, shipped, "", nil, nil); len(found) != 0 {
		t.Errorf("all in force: %+v", found)
	}

	found := CheckEffects(parsed, rules("SLICE-003/FR-02"), "", nil, nil)
	if !reflect.DeepEqual(effectCodes(found), []string{"effects-not-shipped", "effects-not-shipped"}) ||
		!strings.Contains(found[0].Message, "SLICE-003 has no R3") || !strings.Contains(found[1].Message, "no spec of SLICE-002 has shipped") {
		t.Errorf("not found: %+v", found)
	}

	var gone []ShippedRule
	if err := json.Unmarshal([]byte(`[{"rule": "SLICE-003/FR-02", "in_force": false, "superseded_by": [{"effect": "replaced", "by": "SLICE-005/FR-01", "slice_id": "SLICE-005"}]},
		{"rule": "SLICE-002/INV-01", "in_force": false, "superseded_by": [{"effect": "retired", "by": null, "slice_id": "SLICE-004"}]}]`), &gone); err != nil {
		t.Fatal(err)
	}
	two := ParseEffects(effectsSpec(effectsTable("| SLICE-003/FR-02 | kept | AC-04 | |", "| SLICE-002/INV-01 | kept | AC-04 | |")))
	found = CheckEffects(two, gone, "", nil, nil)
	if !reflect.DeepEqual(effectCodes(found), []string{"effects-not-in-force", "effects-not-in-force"}) ||
		!strings.Contains(found[0].Message, "replaced by SLICE-005/FR-01") || !strings.Contains(found[1].Message, "retired by SLICE-004") {
		t.Errorf("not in force: %+v", found)
	}

	own := ParseEffects(effectsSpec(effectsTable("| SLICE-009/FR-02 | kept | AC-04 | |", "| SLICE-003/R3 | replaced | FR-05 | |")))
	found = CheckEffects(own, rules("SLICE-009/FR-02", "SLICE-003/R3"), "SLICE-009", []string{"AC-04"}, nil)
	if !reflect.DeepEqual(effectCodes(found), []string{"effects-own-slice", "effects-not-in-this-slice"}) {
		t.Errorf("own slice and own IDs: %+v", found)
	}

	pending := []ShippedRule{{Rule: "SLICE-003/R3", SliceID: "SLICE-003"}}
	found = CheckEffects(own, rules(), "SLICE-009", nil, pending)
	if len(found) != 2 || found[1].Code != "effects-ships-first" || found[1].Severity != "warning" {
		t.Errorf("a rule that ships first: %+v", found)
	}
}

// The effects parser stays pure: it reads no file and runs nothing (test_effects.py test_pure).
func TestEffectsIsPure(t *testing.T) {
	t.Parallel()
	f, err := parser.ParseFile(token.NewFileSet(), "effects.go", nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	for _, imp := range f.Imports {
		switch strings.Trim(imp.Path.Value, `"`) {
		case "os", "os/exec", "io/fs", "mach/internal/proc", "mach/internal/gitx", "mach/internal/store":
			t.Errorf("effects.go imports %s", imp.Path.Value)
		}
	}
}

func TestReadShipped(t *testing.T) {
	t.Parallel()
	for text, n := range map[string]int{
		`{"schema": "mach.current-behaviour", "rules": [{"rule": "SLICE-000/FR-01", "in_force": true, "superseded_by": []}]}`: 1,
		`["SLICE-000/FR-01", "SLICE-000/FR-02"]`: 2, `[]`: 0,
	} {
		got, err := ReadShipped([]byte(text))
		if err != nil || len(got) != n || got == nil {
			t.Errorf("%s: %v %v", text, got, err)
		}
	}
	for _, bad := range []string{`{"rules": [3]}`, `{"other": []}`, `3`, `[{"in_force": true}]`, `not json`} {
		if _, err := ReadShipped([]byte(bad)); err == nil {
			t.Errorf("%s was read", bad)
		}
	}
}
