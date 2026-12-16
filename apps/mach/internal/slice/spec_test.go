package slice

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const fixtureName = "SLICE-001-invite-teammate.md"

func fixture(t testing.TB) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", fixtureName))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// swap replaces the first old in text with new; the test fails if the fixture no longer holds old.
func swap(t testing.TB, text, old, new string) string {
	t.Helper()
	if !strings.Contains(text, old) {
		t.Fatalf("the fixture no longer contains: %s", old)
	}
	return strings.Replace(text, old, new, 1)
}

// severities is each rule found, with its severity (the last one found for a rule wins, as in the Python tests).
func severities(findings []Finding) map[string]string {
	out := map[string]string{}
	for _, f := range findings {
		out[f.Rule] = f.Severity
	}
	return out
}

func errorRules(findings []Finding) []string {
	out := []string{}
	for _, f := range findings {
		if f.Severity == "error" {
			out = append(out, f.Rule)
		}
	}
	return out
}

// From tests/test_validate_slice.py FixtureTest.
func TestFixtureHasNoFindingsAndExpands(t *testing.T) {
	t.Parallel()
	good := fixture(t)
	if findings := Validate(good, fixtureName, Options{Ready: true}); len(findings) != 0 {
		t.Fatalf("the example spec has findings: %+v", findings)
	}
	_, m := Analyze(good, fixtureName, Options{})
	matrix := m.DecisionMatrix
	if matrix == nil || matrix.Complete == nil || !*matrix.Complete || len(matrix.Rules) != 5 || len(matrix.Cases) != 16 || matrix.Cases[0].ID != "R1-1" {
		t.Fatalf("the matrix: %+v", matrix)
	}
	if m.SliceID != "SLICE-001" {
		t.Error(m.SliceID)
	}
	want := []ExternalDependency{{Name: "Email delivery service, which sends the invitation email", FailureRequirements: []string{"FR-06"}}}
	if !reflect.DeepEqual(m.ExternalDependencies, want) {
		t.Errorf("dependencies: %+v", m.ExternalDependencies)
	}
	var deferred []string
	for _, d := range m.OutOfScope {
		deferred = append(deferred, d.DeferredTo)
	}
	if !reflect.DeepEqual(deferred, []string{"SLICE-002", "SLICE-003", "SLICE-004"}) {
		t.Errorf("deferred: %v", deferred)
	}
	if !reflect.DeepEqual(m.AcceptedDefaults[0].Requirements, []string{"INV-03"}) {
		t.Errorf("defaults: %+v", m.AcceptedDefaults)
	}
	if r := matrix.Rules[1]; !reflect.DeepEqual(r.Conditions["Admin active"], []string{"Yes"}) || len(r.Conditions["Seat available"]) != 2 {
		t.Errorf("R2's conditions: %+v", r.Conditions)
	}
}

// From tests/test_validate_slice.py MutationTest: each broken spec is caught under the documented rule code.
func TestEachMutationIsReported(t *testing.T) {
	t.Parallel()
	good := fixture(t)
	s := func(old, new string) string { return swap(t, good, old, new) }
	cases := []struct {
		rule, severity, text, name string
	}{
		{"filename", "error", good, "invite.md"},
		{"title", "error", s("# SLICE-001:", "# SLICE-009:"), fixtureName},
		{"missing-section", "error", s("## Preconditions", "## Prerequisites"), fixtureName},
		{"extra-section", "warning", good + "\n## Notes\n\n- Something.\n", fixtureName},
		{"summary-format", "error", s("- **Trigger:** The admin submits one email address on the Members page\n", ""), fixtureName},
		{"single-actor", "warning", s("- **Actor:** Workspace admin", "- **Actor:** Workspace admin or owner"), fixtureName},
		{"template-residue", "error", s("## Summary", "## Summary\n\n<!-- fill in -->"), fixtureName},
		{"placeholder", "error", s("- The workspace's purchased seat count is known", "- <State that must be true>"), fixtureName},
		{"deferred-pointer", "error", s(" (Deferred to SLICE-002)", ""), fixtureName},
		{"inv-keyword", "error", s("An invitation link MUST stop", "An invitation link SHOULD stop"), fixtureName},
		{"rfc2119-case", "error", s("the system SHALL reserve one seat", "the system shall reserve one seat"), fixtureName},
		{"fr-keyword", "error", s("the system SHALL reserve one seat", "the system SHALL reserve one seat and MAY notify the owner"), fixtureName},
		{"ears-label", "error", s("**FR-01:** [Event-driven]", "**FR-01:** [State-driven]"), fixtureName},
		{"ears-pattern", "error", s("When a seat is reserved for an invitee, the system", "When a seat is reserved for an invitee the system"), fixtureName},
		{"ears-atomic", "error", s("the system SHALL release the reserved seat.", "the system SHALL release the reserved seat and SHALL tell the admin."), fixtureName},
		{"implementation-detail", "warning", s("the system SHALL release the reserved seat.", "the system SHALL release the reserved seat in the database."), fixtureName},
		{"vague-term", "warning", s("to the invitee within 60 seconds.", "to the invitee quickly."), fixtureName},
		{"unparsed-line", "error", s("- **FR-09:**", "- FR-09:"), fixtureName},
		{"duplicate-id", "error", s("- **FR-09:**", "- **FR-08:**"), fixtureName},
		{"matrix-incomplete", "error", s("| R4   | Yes          | Yes         | No                        | No             | Rejected with \"All seats are in use. Add seats to invite more people.\" | None | FR-04, INV-01 |\n", ""), fixtureName},
		{"matrix-conflict", "error", s("| R2   | Yes          | No ", "| R2   | -            | No "), fixtureName},
		{"matrix-value", "error", swap(t, s("| Seat available |", "| Seat available (Yes / No) |"), "| R5   | Yes          | Yes         | No                        | Yes ", "| R5   | Yes          | Yes         | No                        | Maybe "), fixtureName},
		{"matrix-empty-cell", "error", s("| Invitation sent | One seat reserved; invitation email sent to the invitee |", "| Invitation sent |  |"), fixtureName},
		{"matrix-rule-id", "error", s("| R5   |", "| Rule5 |"), fixtureName},
		{"message-missing", "warning", s(`Rejected with "Enter a valid email address."`, "Rejected"), fixtureName},
		{"scenario-steps", "error", s("- **And** the email service is not responding\n", "- **When** the email service stops responding\n"), fixtureName},
		{"scenario-format", "error", s("#### AC-02: Invitation link expires", "#### Invitation link expires"), fixtureName},
		{"trace-uncovered", "error", s("- **Covers:** INV-03", "- **Covers:** FR-01"), fixtureName},
		{"trace-undefined", "error", s("- **Covers:** INV-03", "- **Covers:** INV-03, FR-42"), fixtureName},
		{"dependency-failure", "error", s(" (failure: FR-06)", ""), fixtureName},
		{"dependencies-format", "error", s("- **Required permissions:** Workspace admin role in the invited workspace\n", ""), fixtureName},
		{"defaults-format", "error", s("they are sent (INV-03).", "they are sent."), fixtureName},
		{"open-question-format", "error", s("## Open questions\n\n- None.", "## Open questions\n\n- What is the seat price?"), fixtureName},
		{"empty-section", "error", s("## Assumptions\n\n- The Members page already shows the seat count; found in docs/members-page.md.", "## Assumptions\n"), fixtureName},
	}
	for _, c := range cases {
		if got := severities(Validate(c.text, c.name, Options{}))[c.rule]; got != c.severity {
			t.Errorf("%s: got %q, wanted %q", c.rule, got, c.severity)
		}
	}
}

// From tests/test_validate_slice.py OpenQuestionsTest.
func TestOpenQuestionsWarnUntilReady(t *testing.T) {
	t.Parallel()
	open := swap(t, fixture(t), "## Open questions\n\n- None.", "## Open questions\n\n- What is the seat price? Follow up: Finance team.")
	if got := severities(Validate(open, fixtureName, Options{}))["open-questions"]; got != "warning" {
		t.Errorf("drafting: %q", got)
	}
	if got := severities(Validate(open, fixtureName, Options{Ready: true}))["open-questions"]; got != "error" {
		t.Errorf("ready: %q", got)
	}
	_, m := Analyze(open, fixtureName, Options{})
	if !reflect.DeepEqual(m.OpenQuestions, []OpenQuestion{{"What is the seat price?", "Finance team"}}) {
		t.Errorf("%+v", m.OpenQuestions)
	}
}

// From tests/test_validate_slice.py RegistryTest (the folder reading is in commands_test.go).
func TestReservedIDForAnotherFeatureWarns(t *testing.T) {
	t.Parallel()
	other := "### Out of scope\n\n- Exporting invoices as PDF (Deferred to SLICE-001)\n"
	got := severities(Validate(fixture(t), fixtureName, Options{Others: map[string]string{"SLICE-007-billing.md": other}}))
	if got["reserved-id"] != "warning" {
		t.Errorf("%v", got)
	}
	got = severities(Validate(fixture(t), fixtureName, Options{Others: map[string]string{"SLICE-001-something-else.md": ""}}))
	if got["duplicate-slice-id"] != "error" {
		t.Errorf("%v", got)
	}
}

// From tests/test_validate_slice.py DocumentationTest: every rule code the validator uses is documented in the
// intent skill's references, as [code].
func TestEveryRuleCodeIsDocumented(t *testing.T) {
	t.Parallel()
	codes := map[string]bool{}
	fset := token.NewFileSet()
	files, _ := filepath.Glob("*.go")
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			var arg ast.Expr
			switch fn := call.Fun.(type) {
			case *ast.SelectorExpr:
				if (fn.Sel.Name == "error" || fn.Sel.Name == "warning") && len(call.Args) >= 2 {
					arg = call.Args[1]
				}
			case *ast.Ident:
				if fn.Name == "checkFields" && len(call.Args) >= 3 {
					arg = call.Args[2]
				}
			}
			if lit, ok := arg.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				code, _ := strconv.Unquote(lit.Value)
				codes[code] = true
			}
			return true
		})
	}
	references, _ := filepath.Glob(filepath.Join("..", "..", "..", "..", "skills", "intent", "references", "*.md"))
	var documented strings.Builder
	for _, p := range references {
		data, _ := os.ReadFile(p)
		documented.Write(data)
	}
	if len(codes) <= 35 {
		t.Fatalf("only %d codes found", len(codes))
	}
	var missing []string
	for code := range codes {
		if !strings.Contains(documented.String(), "["+code+"]") {
			missing = append(missing, code)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("not documented in skills/intent/references: %v", missing)
	}
}

// From tests/test_mach_technical_needs.py RulesTest (its validator part) and test_mach_product_principles.py.
func TestStatementAndNeedFindings(t *testing.T) {
	t.Parallel()
	found := NeedFindings("TN-01", "Data is kept in a SQL database for seven years.")
	if len(found) != 1 || found[0].Rule != "implementation-detail" || !strings.Contains(found[0].Message, "record it as a given") {
		t.Errorf("a need with technology: %+v", found)
	}
	if found := NeedFindings("TN-01", "People see their own invoices only."); len(found) != 0 {
		t.Errorf("%+v", found)
	}
	if found := NeedFindings("TN-01", "Invoices are kept in Postgres."); len(found) != 1 || !strings.Contains(found[0].Message, "postgres") {
		t.Errorf("a product name: %+v", found)
	}
	principle := StatementFindings("PP-01", "The cache MUST hold every version.")
	if !strings.Contains(principle[len(principle)-1].Message, "architecture decision (ADR)") {
		t.Errorf("%+v", principle)
	}
	rules := func(text string) []string {
		out := errorRules(StatementFindings("PP-01", text))
		sort.Strings(out)
		return out
	}
	for text, want := range map[string][]string{
		"A published version MUST NOT be edited in place.":        {},
		"A published version SHOULD NOT be edited in place.":      {"inv-keyword"},
		"A published version is never edited in place.":           {"inv-keyword"},
		"A published version MUST NOT be edited in the database.": {"implementation-detail"},
	} {
		if got := rules(text); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %v, wanted %v", text, got, want)
		}
	}
}

func TestTermsKeepTheirBoundaries(t *testing.T) {
	t.Parallel()
	for text, want := range map[string][]string{
		"It is efficiently done":   {"efficiently"},
		"faster and fast-track":    {},
		"fast.":                    {"fast"},
		"and/or the easy way, etc": {"and/or", "easy", "etc"},
		`"quickly" is quoted`:      {},
	} {
		got := vagueWords(text)
		if got == nil {
			got = []string{}
		}
		sort.Strings(want)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %v, wanted %v", text, got, want)
		}
	}
	if got := implementationWords(`It returns 404 and ERR_NOT_FOUND from the API`); !reflect.DeepEqual(got, []string{"ERR_NOT_FOUND", "api", "status 404"}) {
		t.Errorf("%v", got)
	}
	if got := firstPlaceholder("see <https://example.com> and <Name here>"); got != "<Name here>" {
		t.Errorf("%q", got)
	}
}

func TestSliceMentions(t *testing.T) {
	t.Parallel()
	text := swap(t, fixture(t), "- The workspace's purchased seat count is known", "- The workspace's purchased seat count is known, as SLICE-005 and `SLICE-006` show; SLICE-005 again")
	var mentions []Finding
	for _, f := range Validate(text, fixtureName, Options{Dependencies: []string{}}) {
		if f.Rule == "undeclared-slice-dependency" {
			mentions = append(mentions, f)
		}
	}
	if len(mentions) != 1 || mentions[0].Severity != "warning" || !strings.Contains(mentions[0].Message, "SLICE-005") {
		t.Errorf("%+v", mentions)
	}
	if got := severities(Validate(text, fixtureName, Options{Dependencies: []string{"SLICE-005"}})); got["undeclared-slice-dependency"] != "" {
		t.Error("a declared dependency is named freely")
	}
	if got := severities(Validate(text, fixtureName, Options{})); got["undeclared-slice-dependency"] != "" {
		t.Error("without the dependencies nothing is checked")
	}
}

func TestDependencyOnAnotherSliceNamesNoFailure(t *testing.T) {
	t.Parallel()
	text := swap(t, fixture(t), "(failure: FR-06)", "(failure: FR-06); SLICE-002 (built and merged first)")
	findings, m := Analyze(text, fixtureName, Options{})
	if len(errorRules(findings)) != 0 || len(m.ExternalDependencies) != 2 || m.ExternalDependencies[1].Name != "SLICE-002 (built and merged first)" {
		t.Errorf("%v %+v", errorRules(findings), m.ExternalDependencies)
	}
}

// 0.53.0: an Out of scope item reserving an ID another spec reserved for something else, or one a slice on GitHub holds
// for something else, is said at once, naming the next free number; it stays a warning, as the reserved-id check is.
func TestAReservationThatClashesNamesTheNextFreeNumber(t *testing.T) {
	t.Parallel()
	text, id := fixture(t), "SLICE-002" // the fixture defers "Inviting many teammates at once from a file" to it
	findings := Validate(text, fixtureName, Options{Held: map[string]string{id: "Billing by the seat"}, NextFree: "SLICE-090"})
	found := false
	for _, f := range findings {
		if f.Rule == "reserved-id" && f.Severity == "warning" && strings.Contains(f.Message, "already held on GitHub") && strings.Contains(f.Message, "SLICE-090") {
			found = true
		}
	}
	if !found {
		t.Fatalf("not said: %+v", findings)
	}
	other := "### Out of scope\n\n- Billing by the seat (Deferred to " + id + ")\n"
	for _, f := range Validate(text, fixtureName, Options{Others: map[string]string{"SLICE-007-billing.md": other}, NextFree: "SLICE-090"}) {
		if f.Rule == "reserved-id" && f.Line != 0 && !strings.Contains(f.Message, "The next free number is SLICE-090.") {
			t.Errorf("the next free number is not named: %s", f.Message)
		}
	}
}
