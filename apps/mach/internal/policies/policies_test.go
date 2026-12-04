package policies

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mach/internal/adr"
	"mach/internal/config"
	"mach/internal/refusal"
	"mach/internal/testkit"
)

const (
	owner      = "Data protection officer (@acme/privacy)"
	statement1 = "An invitation email MUST name the workspace that sent it."
	statement2 = "Personal data MUST NOT be sent to a service outside the EU region."
)

func fixture(t *testing.T) string {
	data, err := os.ReadFile("testdata/SLICE-001-invite-teammate.md")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

type pack struct {
	name, status, owner, title string
	applies, statements        []string
}

func packText(p pack) string {
	if p.name == "" {
		p.name = "privacy"
	}
	if p.status == "" {
		p.status = "active"
	}
	if p.owner == "" {
		p.owner = owner
	}
	if p.title == "" {
		p.title = "Privacy"
	}
	if p.applies == nil {
		p.applies = []string{"all"}
	}
	if p.statements == nil {
		p.statements = []string{statement1, statement2}
	}
	lines := []string{"---", "id: POL-" + p.name, "title: " + p.title, "owner: " + p.owner, "status: " + p.status, "applies-to:"}
	for _, item := range p.applies {
		lines = append(lines, "  - "+item)
	}
	lines = append(lines, "---", "", "# "+p.title, "")
	for i, s := range p.statements {
		lines = append(lines, fmt.Sprintf("- **POL-%s-%02d:** %s", p.name, i+1, s))
	}
	return strings.Join(append(lines, ""), "\n")
}

// packsFor is the validator's input for these packs ({pack name: text}), as ForValidator gives it.
func packsFor(texts ...[2]string) *Packs {
	files := map[string]string{}
	var folders []string
	for _, t := range texts {
		files["policies/"+t[0]+"/policy.md"] = t[1]
		folders = append(folders, t[0])
	}
	packs, problems := ReadFolder(files, "policies", folders)
	return ForValidator(Listing{Dir: "policies", Packs: packs, Problems: problems})
}

func shortOf(text string) string { return adr.Digest(text)[:12] }

func withSection(text, body string) string {
	return strings.Replace(text, "## Dependencies and permissions", "## Policies\n\n"+strings.TrimSpace(body)+"\n\n## Dependencies and permissions", 1)
}

func followed(text, packText string) string {
	return withSection(text, "- **POL-privacy** (sha256 "+shortOf(packText)+"): Followed.")
}

type concernOpts struct{ resolution, statement, owner, ident string }

func concern(text string, o concernOpts) string {
	if o.resolution == "" {
		o.resolution = "open."
	}
	if o.statement == "" {
		o.statement = statement2
	}
	if o.owner == "" {
		o.owner = owner
	}
	if o.ident == "" {
		o.ident = "POL-privacy-02"
	}
	return withSection(text, fmt.Sprintf("- **POL-privacy** (sha256 %s): Concerns.\n  - **%s**: \"%s\" **Cannot be met:** The email service sits outside the EU. "+
		"**Owner:** %s. **Resolution:** %s", shortOf(packText(pack{})), o.ident, o.statement, o.owner, o.resolution))
}

// check is the spec validator's part for policies: the section parsed and checked.
func check(text string, packs *Packs, ready bool) ([]Problem, Answers) {
	a := ParseSection(text)
	return CheckSection(a, packs, SpecWords(text), ready), a
}

func codes(found []Problem, severity string) []string {
	var out []string
	for _, f := range found {
		if f.Severity == severity && !slices.Contains(out, f.Code) {
			out = append(out, f.Code)
		}
	}
	slices.Sort(out)
	return out
}

func errs(found []Problem) []string { return codes(found, "error") }

// tests/test_mach_policy_packs.py::ReaderTest

func TestAGoodPack(t *testing.T) {
	p := Parse(packText(pack{}), "policies/privacy/policy.md", "privacy")
	if len(p.Problems) != 0 || !p.Binding || p.IDText() != "POL-privacy" || p.OwnerRole != "Data protection officer" || *p.OwnerHandle != "@acme/privacy" {
		t.Fatalf("%+v", p)
	}
	if p.Statements[0].ID != "POL-privacy-01" || p.Statements[1].ID != "POL-privacy-02" {
		t.Fatal(p.Statements)
	}
	if Parse(packText(pack{status: "retired"}), "p", "privacy").Binding {
		t.Error("a retired pack binds nothing")
	}
	if Parse(packText(pack{owner: "Brand team"}), "p", "privacy").OwnerHandle != nil {
		t.Error("a GitHub handle is optional")
	}
}

func TestEveryProblemIsNamed(t *testing.T) {
	problems := func(text, name string) string {
		return strings.Join(Parse(text, "policies/"+name+"/policy.md", name).Problems, " | ")
	}
	cases := map[string]string{
		"has no header": "# Privacy\n",
		"a pack in the folder 'privacy' is POL-privacy": strings.Replace(packText(pack{}), "id: POL-privacy", "id: POL-other", 1),
		"no 'owner' field":               strings.Replace(packText(pack{}), "owner: "+owner+"\n", "", 1),
		"not active or retired":          packText(pack{status: "draft"}),
		"is not path:<glob>":             packText(pack{applies: []string{"everything"}}),
		"no uppercase RFC 2119 keyword":  packText(pack{statements: []string{"Invitations name the workspace."}}),
		"more than one sentence":         packText(pack{statements: []string{"Invitations MUST name it. They MUST be short."}}),
		"a double quotation mark":        packText(pack{statements: []string{`An email MUST say "hello".`}}),
		"has no statements":              packText(pack{statements: []string{}}),
		"is not numbered POL-privacy-NN": packText(pack{}) + "- **POL-brand-01:** Logos MUST be blue.\n",
		"appears twice":                  packText(pack{}) + "- **POL-privacy-01:** " + statement1 + "\n",
		"not a role or team":             packText(pack{owner: "@only-a-handle"}),
		"looks like a statement":         packText(pack{}) + "- **POL-privacy-03** missing its colon.\n",
	}
	for want, text := range cases {
		if got := problems(text, "privacy"); !strings.Contains(got, want) {
			t.Errorf("%s: %s", want, got)
		}
	}
	if got := problems(packText(pack{name: "9lives"}), "9lives"); !strings.Contains(got, "folder name") {
		t.Error(got)
	}
}

func TestAFolderWithoutPolicyMDAndAMalformedPackAreProblemsNeverSkipped(t *testing.T) {
	packs, found := ReadFolder(map[string]string{"policies/privacy/policy.md": packText(pack{statements: []string{}})}, "policies", []string{"privacy", "brand"})
	if !slices.Contains(found, "policies/brand: the folder has no policy.md") || !slices.ContainsFunc(found, func(p string) bool { return strings.Contains(p, "has no statements") }) {
		t.Fatal(found)
	}
	given := ForValidator(Listing{Packs: packs, Problems: found})
	if len(given.Packs) != 0 {
		t.Fatal("a malformed pack is never given to the validator as a pack")
	}
	if got, _ := check(fixture(t), given, false); !slices.Contains(errs(got), "policy-problem") {
		t.Fatal(got)
	}
}

func TestSelectionByAllTopicAndAppNeverByPathWhileTheSpecIsWritten(t *testing.T) {
	words := SpecWords(fixture(t))
	because := func(applies ...string) []string {
		return Applies(Parse(packText(pack{applies: applies}), "p", "privacy"), words, "")
	}
	for _, c := range []struct {
		applies string
		want    []string
	}{{"all", []string{"all"}}, {"topic:email", []string{"topic:email"}}, {"topic:email-address", []string{"topic:email-address"}},
		{"topic:payments", nil}, {"path:app/**", nil}} {
		if got := because(c.applies); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v", c.applies, got)
		}
	}
	if got := Applies(Parse(packText(pack{applies: []string{"app:web"}}), "p", "privacy"), words, "web"); !slices.Equal(got, []string{"app:web"}) {
		t.Error(got)
	}
	if slices.Contains(SpecWords(withSection(fixture(t), "- **POL-payments** (sha256 000000000000): Followed.")), "payments") {
		t.Error("the Policies section does not select its own packs")
	}
}

func TestSeats(t *testing.T) {
	for _, c := range []struct {
		applies, want []string
	}{{[]string{"topic:privacy"}, []string{"security"}}, {[]string{"topic:brand", "topic:security"}, []string{"security", "product"}}, {[]string{"all"}, []string{"all"}}} {
		if got := Seats(Pack{AppliesTo: c.applies}); !slices.Equal(got, c.want) {
			t.Errorf("%v: %v", c.applies, got)
		}
	}
}

func TestTheStarterTemplateIsAGoodPack(t *testing.T) {
	data, err := os.ReadFile("../../../../templates/policies/security/policy.md")
	if err != nil {
		t.Skip("the starter template is not beside this checkout")
	}
	p := Parse(string(data), "policies/security/policy.md", "security")
	if len(p.Problems) != 0 || !slices.Equal(Seats(p), []string{"security"}) {
		t.Fatalf("%+v", p)
	}
}

// tests/test_mach_policy_packs.py::ValidatorTest (the policies part; the rest of the validator is internal/slice's)

func TestWithoutPacksNothingChanges(t *testing.T) {
	for _, given := range []*Packs{nil, packsFor()} {
		found, a := check(fixture(t), given, false)
		if len(errs(found)) != 0 || a.Present() {
			t.Fatal(found)
		}
	}
}

func TestAPackThatAppliesMustBeAnswered(t *testing.T) {
	given := packsFor([2]string{"privacy", packText(pack{})})
	found, _ := check(fixture(t), given, false)
	if !slices.Equal(errs(found), []string{"policy-unanswered"}) || !strings.Contains(found[0].Message, "Missing section '## Policies'") {
		t.Fatal(found)
	}
	topic := packsFor([2]string{"privacy", packText(pack{applies: []string{"topic:payments"}})})
	if found, _ := check(fixture(t), topic, false); len(errs(found)) != 0 {
		t.Fatal("a pack whose topic the spec never mentions does not apply", found)
	}
	found, a := check(followed(fixture(t), packText(pack{})), given, false)
	if len(errs(found)) != 0 {
		t.Fatal(found)
	}
	data, _ := json.Marshal(a.Export())
	if want := `[{"pack":"POL-privacy","sha256":"` + shortOf(packText(pack{})) + `","answer":"followed","concerns":[]}]`; string(data) != want {
		t.Fatalf("%s", data)
	}
}

func TestAnOpenConcernIsAWarningWhileDraftingAndAnErrorWhenReady(t *testing.T) {
	given := packsFor([2]string{"privacy", packText(pack{})})
	found, a := check(concern(fixture(t), concernOpts{}), given, false)
	if len(errs(found)) != 0 || !slices.Equal(codes(found, "warning"), []string{"policy-concern-open"}) || *a.Export()[0].Concerns[0].Resolution != "open" {
		t.Fatal(found)
	}
	if found, _ := check(concern(fixture(t), concernOpts{}), given, true); !slices.Contains(errs(found), "policy-concern-open") {
		t.Fatal(found)
	}
	if found, _ := check(concern(fixture(t), concernOpts{}), nil, true); !slices.Contains(errs(found), "policy-concern-open") {
		t.Fatal("rows are checked on their own too", found)
	}
}

func TestAcceptedAndSpecChangedResolutions(t *testing.T) {
	given := packsFor([2]string{"privacy", packText(pack{})})
	accepted := concern(fixture(t), concernOpts{resolution: `accepted by Data protection officer on 2026-11-20: "Accepted for the pilot only."`})
	found, a := check(accepted, given, true)
	if len(errs(found)) != 0 {
		t.Fatal(found)
	}
	got := a.Export()[0].Concerns[0]
	if got.StatementID != "POL-privacy-02" || got.Statement != statement2 || *got.Why != "The email service sits outside the EU." || *got.Owner != owner ||
		*got.Resolution != "accepted" || got.By != "Data protection officer" || got.On != "2026-11-20" || got.Words != "Accepted for the pilot only." || got.OwnerCheck != "" {
		t.Fatalf("%+v", got)
	}
	if found, _ := check(concern(fixture(t), concernOpts{resolution: "spec changed."}), given, true); len(errs(found)) != 0 {
		t.Fatal(found)
	}
	for _, bad := range []string{"maybe later.", `accepted by X on 2026-13-40: "Words here ok."`} {
		if found, _ := check(concern(fixture(t), concernOpts{resolution: bad}), given, false); !slices.Contains(errs(found), "policy-resolution") {
			t.Errorf("%s: %v", bad, found)
		}
	}
}

func TestQuoteOwnerDigestUnknownAndRetired(t *testing.T) {
	given := packsFor([2]string{"privacy", packText(pack{})})
	for code, o := range map[string]concernOpts{"policy-quote": {statement: "Personal data MUST stay home."}, "policy-owner": {owner: "Somebody"},
		"policy-unknown": {ident: "POL-privacy-09"}} {
		if found, _ := check(concern(fixture(t), o), given, false); !slices.Contains(errs(found), code) {
			t.Errorf("%s: %v", code, found)
		}
	}
	changed := packText(pack{statements: []string{statement1, statement2, "A log line MUST NOT hold an email address."}})
	found, _ := check(followed(fixture(t), packText(pack{})), packsFor([2]string{"privacy", changed}), false)
	if i := slices.IndexFunc(found, func(p Problem) bool { return p.Code == "policy-digest" }); i < 0 || !strings.Contains(found[i].Message, "answered under an older version") {
		t.Fatal(found)
	}
	unknown := withSection(fixture(t), "- **POL-brand** (sha256 000000000000): Followed.")
	if found, _ := check(unknown, packsFor([2]string{"privacy", packText(pack{applies: []string{"topic:payments"}})}), false); !slices.Contains(errs(found), "policy-unknown") {
		t.Fatal(found)
	}
	retired := packText(pack{status: "retired"})
	found, _ = check(followed(fixture(t), retired), packsFor([2]string{"privacy", retired}), false)
	if len(errs(found)) != 0 || !slices.Equal(codes(found, "warning"), []string{"policy-retired"}) {
		t.Fatal(found)
	}
}

func TestTheGrammarOnItsOwn(t *testing.T) {
	short := shortOf(packText(pack{}))
	grammar := func(body string) []string {
		found, _ := check(withSection(fixture(t), body), nil, false)
		return errs(found)
	}
	cases := map[string]string{
		"- POL-privacy is followed.":                          "policy-format",
		"- **POL-privacy** (sha256 " + short + "): Concerns.": "policy-format",
		"- **POL-privacy** (sha256 " + short + "): Followed.\n  - **POL-privacy-02**: \"" + statement2 + "\" **Cannot be met:** x. **Owner:** " + owner + ". **Resolution:** open.": "policy-format",
		"- **POL-privacy** (sha256 " + short + "): Concerns.\n  - **POL-brand-02**: \"" + statement2 + "\" **Cannot be met:** x. **Owner:** " + owner + ". **Resolution:** open.":   "policy-format",
		"- **POL-privacy** (sha256 " + short + "): Concerns.\n  - **POL-privacy-02**: \"" + statement2 + "\" **Cannot be met:** **Owner:** " + owner + ". **Resolution:** open.":    "policy-reason",
		"- **POL-privacy** (sha256 " + short + "): Followed.\n- **POL-privacy** (sha256 " + short + "): Followed.":                                                                  "duplicate-id",
		"- **POL-privacy-02**: \"x\" **Cannot be met:** y. **Owner:** z. **Resolution:** open.":                                                                                     "policy-format",
		"- None.\n- **POL-privacy** (sha256 " + short + "): Followed.":                                                                                                              "policy-format",
	}
	for body, code := range cases {
		if got := grammar(body); !slices.Contains(got, code) {
			t.Errorf("%s: %v", body, got)
		}
	}
	empty := strings.Replace(fixture(t), "## Dependencies and permissions", "## Policies\n\n## Dependencies and permissions", 1)
	if found, _ := check(empty, nil, false); !slices.Contains(errs(found), "empty-section") {
		t.Fatal(found)
	}
	if got := grammar("- None."); len(got) != 0 {
		t.Fatal(got)
	}
	fenced := strings.Replace(fixture(t), "## Dependencies and permissions", "```\n## Policies\n```\n\n## Dependencies and permissions", 1)
	if ParseSection(fenced).Present() {
		t.Fatal("a heading inside a fence is not the section")
	}
}

func TestLoadPacks(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "packs.json")
	given := packsFor([2]string{"privacy", packText(pack{})})
	data, _ := json.Marshal(given)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadPacks(path)
	if err != nil || len(loaded.Packs) != 1 || loaded.Packs[0].OwnerText() != owner || len(loaded.Packs[0].Statements) != 2 {
		t.Fatalf("%+v %v", loaded, err)
	}
	if found, _ := check(fixture(t), loaded, false); !slices.Equal(errs(found), []string{"policy-unanswered"}) {
		t.Fatal(found)
	}
	for _, bad := range []string{`[]`, `{}`, `{"packs": [{"id": "privacy"}]}`, `{"packs": [], "problems": [1]}`,
		`{"packs": [{"id": "POL-x", "status": "active", "digest": "0123456789ab", "owner": "O", "statements": [{"id": 1}]}]}`} {
		if _, err := ShapePacks([]byte(bad)); err == nil {
			t.Errorf("%s was taken", bad)
		}
	}
	skipped, err := ShapePacks([]byte(`{"packs": [{"id": "POL-x", "status": "active", "digest": "0123456789ab", "owner": "O", "statements": [], "problems": ["bad"]}]}`))
	if err != nil || len(skipped.Packs) != 0 {
		t.Fatal("a pack with problems is left out", skipped, err)
	}
}

// tests/test_mach_policy_packs.py::AcceptTest

var on = time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)

func TestOnlyAnOpenConcernIsAcceptedInTheOwnersWords(t *testing.T) {
	text := concern(fixture(t), concernOpts{})
	accepted, checked, err := Accept(text, "POL-privacy-02", "Data protection officer", "Accepted for the pilot only.", on, nil)
	if err != nil || checked != NotChecked {
		t.Fatal("the owner names a team, which cannot be checked without GitHub", checked, err)
	}
	if !strings.Contains(accepted, `**Resolution:** accepted by Data protection officer (not checked against the owner) on 2026-11-20: "Accepted for the pilot only."`) {
		t.Fatal(accepted)
	}
	if len(OpenConcerns(accepted)) != 0 {
		t.Fatal("still open")
	}
	if found, a := check(accepted, packsFor([2]string{"privacy", packText(pack{})}), true); len(errs(found)) != 0 || a.Export()[0].Concerns[0].OwnerCheck != NotChecked {
		t.Fatal(found)
	}
	for _, c := range []struct{ text, id, reason string }{{accepted, "POL-privacy-02", "Accepted twice over."}, {text, "POL-privacy-01", "No concern on this one."},
		{text, "POL-privacy-02", `Short "quoted"`}} {
		if _, _, err := Accept(c.text, c.id, "Data protection officer", c.reason, on, nil); !refusal.Is(err, "policy-acceptance-invalid") {
			t.Errorf("%s %s: %v", c.id, c.reason, err)
		}
	}
}

func TestTheNameIsCheckedAgainstTheOwnersLogins(t *testing.T) {
	logins := "Data protection officer (@Dana, @lee)"
	if got := OwnerLogins(logins); !slices.Equal(got, []string{"dana", "lee"}) {
		t.Fatal(got)
	}
	if OwnerLogins(owner) != nil {
		t.Fatal("a team cannot be checked")
	}
	for by, want := range map[string]string{"dana": CheckedOwner, "@LEE": CheckedOwner, "sam": CheckedList} {
		if got, err := OwnerCheck(logins, by, []string{"@sam"}); err != nil || got != want {
			t.Errorf("%s: %s %v", by, got, err)
		}
	}
	if _, err := OwnerCheck(logins, "mallory", nil); !refusal.Is(err, "policy-acceptance-invalid") {
		t.Fatal(err)
	}
	if got, _ := OwnerCheck(owner, "anyone", []string{"sam"}); got != "" {
		t.Fatal("a list names who may accept on any pack", got)
	}
	if _, err := AcceptBy(config.Policies{AcceptBy: []string{"ok", " "}}); !refusal.Is(err, "policy-setting") {
		t.Fatal(err)
	}
}

func TestReadingThePacksOfAProject(t *testing.T) {
	ctx := context.Background()
	p := testkit.New(t)
	c := config.Default().Policies
	p.Write("policies/privacy/policy.md", packText(pack{}))
	p.Write("policies/brand/README.md", "no pack here\n")
	p.Commit("packs")
	p.Write("policies/security/policy.md", packText(pack{name: "security", applies: []string{"topic:security"}}))
	found, err := Read(ctx, p.Dir, c, "")
	if err != nil || found.Source != "commit" || len(found.Packs) != 1 || found.Packs[0].Digest != adr.Digest(packText(pack{})) {
		t.Fatalf("only committed packs count: %+v %v", found, err)
	}
	if !slices.Contains(found.Problems, "policies/brand: the folder has no policy.md") {
		t.Fatal(found.Problems)
	}
	brief := ForInterview(found)
	if brief.Count != 1 || !strings.HasPrefix(*brief.Text, "<<<POLICY-PACKS-DATA commit=") || !strings.Contains(*brief.Text, "POL-privacy-02: "+statement2) {
		t.Fatalf("%+v", brief)
	}
	if folder, problem := FolderOf(config.Policies{Dir: "../out"}); folder != DefaultDir || problem == "" {
		t.Fatal(folder, problem)
	}
	if b := ForInterview(Listing{}); b.Text != nil || b.Count != 0 {
		t.Fatal(b)
	}
}

func TestDrift(t *testing.T) {
	text := followed(fixture(t), packText(pack{}))
	changed := packText(pack{statements: []string{statement1}})
	listing := func(texts ...[2]string) Listing {
		var packs []Pack
		for _, t := range texts {
			packs = append(packs, Parse(t[1], "policies/"+t[0]+"/policy.md", t[0]))
		}
		return Listing{Packs: packs}
	}
	if flags := Drift(text, listing([2]string{"privacy", packText(pack{})})); len(flags) != 0 {
		t.Fatal(flags)
	}
	flags := Drift(text, listing([2]string{"privacy", changed}, [2]string{"brand", packText(pack{name: "brand"})}))
	if len(flags) != 2 || flags[0].Change != "changed" || flags[1] != (Change{ID: "POL-brand", Change: "applies and was added or widened afterwards"}) {
		t.Fatalf("%+v", flags)
	}
	if flags = Drift(text, listing()); len(flags) != 1 || flags[0].Change != "no longer readable or removed" {
		t.Fatalf("%+v", flags)
	}
	if !strings.Contains(DriftText(flags), "POL-privacy no longer readable or removed") || DriftText(nil) != "" {
		t.Fatal(DriftText(flags))
	}
	if got := StatementIDs("Breaks POL-privacy-02 and POL-brand; POL-privacy-02 again."); !slices.Equal(got, []string{"POL-brand", "POL-privacy-02"}) {
		t.Fatal(got)
	}
}
