package studio

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/slice"
	"mach/internal/studio/projects"
	"mach/internal/studio/shape/tracker"
)

// What bringing in a project writes into the specs that came, as the spec check reads it: a Not assessed row stands
// for a principle the slice predates (a warning, never an answer), and an effects row naming a rule of a slice that
// came with it and ships first is a warning in Product Studio. (tests/test_project_import_seamless.py
// NotAssessedRowTest, EffectsPendingTest)

const versionsStatement = "A published version MUST NOT be edited in place."

func withPrinciples(text, rows string) string {
	return strings.Replace(text, "## Dependencies and permissions", "## Principles\n\n"+rows+"\n## Dependencies and permissions", 1)
}

func ruleFindings(findings []slice.Finding, prefix string) []string {
	var out []string
	for _, f := range findings {
		if strings.HasPrefix(f.Rule, prefix) {
			out = append(out, f.Severity+" "+f.Rule)
		}
	}
	return out
}

// The validator's side: a Not assessed row's two fixed sentences pass as a warning and are never counted as an
// answer; anything else, or a statement or revision that is not current, is an error. (NotAssessedRowTest)
func TestANotAssessedRowIsOneOfTwoSentences(t *testing.T) {
	t.Parallel()
	principles := []slice.Principle{{ID: "PP-01", Statement: versionsStatement, Status: "active", Revision: 1}}
	check := func(row string) ([]string, *slice.Model) {
		findings, model := slice.Analyze(withPrinciples(spec(t, "SLICE-001", "Invite a teammate"), row+"\n"), "SLICE-001-invite-a-teammate.md",
			slice.Options{Principles: principles})
		return ruleFindings(findings, "principle"), model
	}
	for _, reason := range []string{
		"PP-01 came with the project Lending Circle, Préstamos, brought in here on 2026-11-24, after this slice was written.",
		"This slice came with the project Lending, brought in here on 2026-11-24, which did not have PP-01.",
	} {
		found, model := check(`- **PP-01** (revision 1): "` + versionsStatement + `" **Not assessed:** ` + reason)
		if strings.Join(found, ",") != "warning principle-not-assessed" || len(model.NotAssessed) != 1 || model.NotAssessed[0].Reason != reason {
			t.Errorf("%q: %v, %+v", reason, found, model.NotAssessed)
		}
		if model.Principles != nil && len(*model.Principles) != 0 {
			t.Errorf("a Not assessed row counted as an answer: %+v", model.Principles)
		}
	}
	for _, row := range []string{
		`- **PP-01** (revision 1): "` + versionsStatement + `" **Not assessed:** We did not look at it.`,
		`- **PP-01** (revision 1): "` + versionsStatement + `" **Not assessed:** PP-02 came with the project X, brought in here on 2026-11-24, after this slice was written.`,
		`- **PP-01** (revision 2): "` + versionsStatement + `" **Not assessed:** PP-01 came with the project X, brought in here on 2026-11-24, after this slice was written.`,
		`- **PP-01** (revision 1): "Something else." **Not assessed:** PP-01 came with the project X, brought in here on 2026-11-24, after this slice was written.`,
	} {
		if found, _ := check(row); !slices.ContainsFunc(found, func(f string) bool { return strings.HasPrefix(f, "error ") }) {
			t.Errorf("%q passed: %v", row, found)
		}
	}
}

// Product Studio's side, through slice check: the rows an import wrote stand as warnings; the same row copied into a
// slice of this project's own is refused, because no import wrote it. (NotAssessedRowTest)
func TestNotAssessedRowsStandOnlyWhereAnImportWroteThem(t *testing.T) {
	t.Parallel()
	p := studioWith(t, tracker.NewFake("", "pm"))
	ok(t, p, "project", "init", "--name", "Workbench", "--vision", "Benches.", "--outcome", "People find a bench.")
	ok(t, p, "principle", "add", "--title", "Plain words", "--statement", "Every message SHALL use words a member knows.", "--reason", "Clarity.")
	ok(t, p, "epic", "add", "--title", "Rooms", "--criterion", "A room has benches.")
	ok(t, p, "slice", "new", "--epic", "EPIC-001", "--title", "Add a room")
	path, err := filepath.Abs(filepath.Join("projects", "testdata", "lending-0381.zip"))
	if err != nil {
		t.Fatal(err)
	}
	var in projects.Imported
	p.Mach("studio", "project", "import", path).OK().Into(&in)
	came := movedIDs(&in)["SLICE-001"]
	if len(in.NotAssessed) == 0 {
		t.Fatalf("no Not assessed rows were written: %+v", in.Shared)
	}
	spec := p.Read(".factory/studio/draft/specs/slices/" + came + "-invite-teammate.md")
	row := ""
	for _, line := range strings.Split(spec, "\n") {
		if strings.Contains(line, "**Not assessed:**") {
			row = line
		}
	}
	if row == "" {
		t.Fatalf("%s's spec has no Not assessed row", came)
	}
	// The archive's own principle (PP-01 there, numbered on here) its 0.38.1 spec never answered: the product manager
	// answers it, as the interview would. The Not assessed row for this project's own principle stays.
	theirs := movedIDs(&in)["PP-01"]
	file := ".factory/studio/draft/specs/slices/" + came + "-invite-teammate.md"
	p.Write(file, strings.Replace(spec, "## Principles\n\n", "## Principles\n\n"+answered(theirs)+"\n", 1))
	checked := ok(t, p, "slice", "check", came)
	if strings.Contains(strings.Join(anyStrings(checked["errors"]), " "), "principle-not-assessed") ||
		!strings.Contains(strings.Join(anyStrings(checked["warnings"]), " "), "is not assessed for this slice yet") {
		t.Fatalf("the import's row: %v", checked)
	}

	// The same row, copied into this project's own slice, is not an import's: refused.
	written(t, p, "SLICE-001", "Add a room")
	own := ".factory/studio/draft/specs/slices/SLICE-001-add-a-room.md"
	p.Write(own, withPrinciples(p.Read(own), row+"\n"))
	r := p.Mach("studio", "slice", "check", "SLICE-001")
	if !strings.Contains(r.Stdout, "[principle-not-assessed]") {
		t.Fatalf("a copied row stood: %s", r.Stdout)
	}
}

// answered is a row answering lending-0381.zip's principle (PP-01 there), under the ID it has here.
func answered(id string) string {
	return "- **" + id + "** (revision 1): \"A published version MUST NOT be changed in place.\" **Does not apply:** An invitation is not a published version."
}

func anyStrings(v any) []string {
	list, _ := v.([]any)
	var out []string
	for _, item := range list {
		if s, isString := item.(string); isString {
			out = append(out, s)
		}
	}
	return out
}

// An effects row naming a rule that has not shipped: a warning only where Product Studio knows that slice ships
// first (it came with this one from the old repository, and this one depends on it); anywhere else an error.
// (EffectsPendingTest. Its other two tests are of the engineers' ticket checks, not Product Studio's.)
func TestARuleOfASliceThatShipsFirstIsAWarning(t *testing.T) {
	t.Parallel()
	effects := "## Effects on shipped behaviour\n\n| Shipped rule | Effect | In this slice | Note |\n|---|---|---|---|\n" +
		"| SLICE-031/FR-02 | kept | AC-01 | The invitation still goes out. |\n"
	text := strings.Replace(spec(t, "SLICE-001", "Invite a teammate"), "## Effects on shipped behaviour\n\nNone.\n", effects, 1)
	if text == spec(t, "SLICE-001", "Invite a teammate") {
		t.Fatal("the fixture has no empty effects section")
	}
	pending, _ := slice.Analyze(text, "SLICE-001-x.md", slice.Options{Shipped: []slice.ShippedRule{}, Pending: []slice.ShippedRule{{Rule: "SLICE-031/FR-02", SliceID: "SLICE-031"}}})
	alone, _ := slice.Analyze(text, "SLICE-001-x.md", slice.Options{Shipped: []slice.ShippedRule{}})
	if got := ruleFindings(pending, "effects"); strings.Join(got, ",") != "warning effects-ships-first" {
		t.Fatalf("pending: %v", got)
	}
	if got := ruleFindings(alone, "effects"); strings.Join(got, ",") != "error effects-not-shipped" {
		t.Fatalf("not pending: %v", got)
	}

	// Through slice check: SLICE-002 came with SLICE-001 and depends on it, so naming SLICE-001's rule is a warning.
	p := studioWith(t, tracker.NewFake("", "pm"))
	path, err := filepath.Abs(filepath.Join("projects", "testdata", "lending-0381.zip"))
	if err != nil {
		t.Fatal(err)
	}
	p.Mach("studio", "project", "import", path).OK()
	second := ".factory/studio/draft/specs/slices/SLICE-002-invite-teammate.md"
	p.Write(second, withPrinciples(strings.Replace(p.Read(second), "## Effects on shipped behaviour\n\nNone.\n", strings.ReplaceAll(effects, "SLICE-031", "SLICE-001"), 1), answered("PP-01")+"\n"))
	r := p.Mach("studio", "slice", "check", "SLICE-002")
	if !strings.Contains(r.Stdout, "effects-ships-first") || strings.Contains(r.Stdout, "effects-not-shipped") {
		t.Fatalf("SLICE-002's check: %s", r.Stdout)
	}
	// SLICE-003 came too but does not depend on SLICE-001: there it is an error.
	ok(t, p, "slice", "set", "SLICE-003", "--depends-on", "none")
	written(t, p, "SLICE-003", "Renew a loan")
	third := ".factory/studio/draft/specs/slices/SLICE-003-renew-a-loan.md"
	p.Write(third, withPrinciples(strings.Replace(p.Read(third), "## Effects on shipped behaviour\n\nNone.\n", strings.ReplaceAll(effects, "SLICE-031", "SLICE-001"), 1), answered("PP-01")+"\n"))
	if r := p.Mach("studio", "slice", "check", "SLICE-003"); !strings.Contains(r.Stdout, "effects-not-shipped") {
		t.Fatalf("SLICE-003's check: %s", r.Stdout)
	}
}
