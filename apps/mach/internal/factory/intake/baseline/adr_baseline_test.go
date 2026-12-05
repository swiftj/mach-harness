package baseline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"
	"testing"

	"mach/internal/adr"
	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/issues/rules"
	"mach/internal/testkit"
)

// From 0.38.1's tests/test_adr_baseline.py NeedsEvidenceTest and DesignEvidenceTest: the product manager's published technical
// needs and brought-in designs as evidence for `adr baseline`, read again on every run from the main branch and never
// recorded, and neither covering a topic.

var defaultTopics = []string{"language", "framework", "storage", "testing", "deployment", "coding-standards"}

const secretToken = "ghp_abcdefghijklmnopqrstuvwxyz0123"

// repoOf is a committed repository with files, `.factory` ignored as the installed block ignores it, and `adr baseline`
// on its command tree.
func repoOf(t *testing.T, files map[string]string) *testkit.Project {
	t.Helper()
	p := testkit.New(t)
	p.Root = &cli.Command{Name: "mach", Sub: Commands(nil)}
	p.Write(".gitignore", ".factory/\n")
	for name, text := range files {
		p.Write(name, text)
	}
	p.Commit("first")
	return p
}

func tn(id, kind, statement string, revision int, status string) rules.Need {
	n := rules.Need{NeedID: id, Kind: kind, Statement: statement, Why: "Because the product needs it.", Status: status, Revision: revision}
	if kind == "given" {
		by, on := "Head of IT", "2026-11-02"
		n.SaidBy, n.SaidOn = &by, &on
	}
	return n
}

func allKinds() []rules.Need {
	return []rules.Need{
		tn("TN-01", "people", "About 2,000 shop staff use it at once on Monday mornings.", 1, "active"),
		tn("TN-02", "data", "It keeps customer orders for seven years; card numbers never.", 1, "active"),
		tn("TN-03", "connections", "It must read stock levels from the warehouse system.", 1, "active"),
		tn("TN-04", "never", "An order must never be charged twice.", 1, "active"),
		tn("TN-05", "priority", "Safety wins over speed when they conflict.", 1, "active"),
		tn("TN-06", "given", "The organisation runs everything on Azure.", 1, "active"),
	}
}

// needsFile is the needs file Product Studio writes for these needs; sha overrides its SHA-256 when not "".
func needsFile(needs []rules.Need, revision int, sha string, none ...string) map[string]any {
	if sha == "" {
		sha = rules.NeedsSHA256(needs)
	}
	if none == nil {
		none = []string{}
	}
	return map[string]any{"schema_version": 1, "revision": revision, "sha256": sha, "needs": needs, "none": none}
}

func jsonText(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// publish commits the needs file as the product manager does.
func publish(p *testkit.Project, text string) {
	p.T.Helper()
	p.Write(NeedsFile, text)
	p.Commit("needs")
}

func report(p *testkit.Project) *Answer {
	p.T.Helper()
	var a Answer
	p.Mach("adr", "baseline").OK().Into(&a)
	return &a
}

func rowOf(t *testing.T, a *Answer, topic string) *ToDraft {
	t.Helper()
	for _, row := range a.ToDraft {
		if row.Topic == topic {
			return row
		}
	}
	t.Fatalf("no %s in to_draft", topic)
	return nil
}

func sourcesOf(t *testing.T, a *Answer, topic string) []string {
	t.Helper()
	found := []string{}
	for _, it := range rowOf(t, a, topic).Evidence {
		if it.Source != "" {
			found = append(found, it.Source)
		}
	}
	return found
}

func missingOf(t *testing.T, p *testkit.Project) []string {
	t.Helper()
	cfg, err := config.Load(p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	cov, err := adr.CoverageAt(context.Background(), p.Dir, cfg.ADR, "")
	if err != nil {
		t.Fatal(err)
	}
	return cov.Missing
}

func needIDs(needs []Need) []string {
	out := []string{}
	for _, n := range needs {
		out = append(out, n.NeedID)
	}
	return out
}

func TestEachKindOfNeedInformsTheTopicsItsTableNames(t *testing.T) {
	t.Parallel()
	p := repoOf(t, nil)
	publish(p, jsonText(t, needsFile(allKinds(), 3, "")))
	a := report(p)
	want := map[string][]string{"language": {"TN-05", "TN-06"}, "framework": {"TN-01", "TN-03", "TN-05", "TN-06"},
		"storage": {"TN-02", "TN-04", "TN-05", "TN-06"}, "testing": {"TN-04", "TN-06"},
		"deployment": {"TN-01", "TN-02", "TN-03", "TN-04", "TN-05", "TN-06"}, "coding-standards": {"TN-06"}}
	for topic, ids := range want {
		var sources []string
		for _, id := range ids {
			sources = append(sources, "need:"+id+" revision 1")
		}
		if got := sourcesOf(t, a, topic); !slices.Equal(got, sources) {
			t.Errorf("%s: %v, want %v", topic, got, sources)
		}
		if row := rowOf(t, a, topic); row.NoEvidence || !row.FromProduct {
			t.Errorf("%s: needs alone are evidence from the product: no_evidence %v from_product %v", topic, row.NoEvidence, row.FromProduct)
		}
	}
	storage := rowOf(t, a, "storage").Evidence[0]
	if deref(storage.File) != NeedsFile || storage.Found != "technical need (data)" || storage.Excerpt != "It keeps customer orders for seven years; card numbers never." {
		t.Errorf("%+v", storage)
	}
	given := rowOf(t, a, "coding-standards").Evidence[0]
	if given.SaidBy != "Head of IT" || given.SaidOn != "2026-11-02" || !strings.Contains(given.Found, "said by Head of IT on 2026-11-02") {
		t.Errorf("%+v", given)
	}
	if got := needIDs(a.Needs); !slices.Equal(got, []string{"TN-01", "TN-02", "TN-03", "TN-04", "TN-05", "TN-06"}) {
		t.Errorf("every active need once: %v", got)
	}
	if first := a.Needs[0]; first != (Need{NeedID: "TN-01", Kind: "people", Revision: 1, Statement: allKinds()[0].Statement}) {
		t.Errorf("%+v", first)
	}
	if a.NeedsPublished == nil || *a.NeedsPublished != (NeedsAt{File: NeedsFile, Revision: 3, SHA256: rules.NeedsSHA256(allKinds())}) {
		t.Errorf("%v", a.NeedsPublished)
	}
	if a.NeedsProblem != nil {
		t.Errorf("%s", *a.NeedsProblem)
	}
	if got := missingOf(t, p); !slices.Equal(got, defaultTopics) {
		t.Errorf("a need never covers a topic: %v", got)
	}
}

func TestAGivenInformsATopicTheProjectAdded(t *testing.T) {
	t.Parallel()
	p := repoOf(t, nil)
	p.Record(".factory/config.json", map[string]any{"adr": map[string]any{"required_topics": append(slices.Clone(defaultTopics), "security")}})
	publish(p, jsonText(t, needsFile(allKinds(), 3, "")))
	if got := sourcesOf(t, report(p), "security"); !slices.Equal(got, []string{"need:TN-06 revision 1"}) {
		t.Fatalf("%v", got)
	}
}

func TestRetiredNeedsAreNotEvidenceAndRevisionsAreNamed(t *testing.T) {
	t.Parallel()
	p := repoOf(t, nil)
	publish(p, jsonText(t, needsFile([]rules.Need{tn("TN-01", "data", "Orders are kept for seven years.", 2, "active"),
		tn("TN-02", "data", "Nothing personal is kept.", 1, "retired")}, 3, "")))
	a := report(p)
	if got := sourcesOf(t, a, "storage"); !slices.Equal(got, []string{"need:TN-01 revision 2"}) {
		t.Errorf("%v", got)
	}
	if got := needIDs(a.Needs); !slices.Equal(got, []string{"TN-01"}) {
		t.Errorf("%v", got)
	}
	if row := rowOf(t, a, "language"); !row.NoEvidence || row.FromProduct {
		t.Errorf("a topic no need informs is unchanged: %+v", row)
	}
}

func TestWithCodeEvidenceATopicIsNotFromProduct(t *testing.T) {
	t.Parallel()
	p := repoOf(t, map[string]string{"package.json": `{"engines": {"node": ">=20"}, "dependencies": {"next": "14.2.3", "pg": "8.11"}, "devDependencies": {"vitest": "1.6.0", "eslint": "8"}}`,
		"Dockerfile": "FROM node:20\n", "src/a.test.ts": "x\n"})
	publish(p, jsonText(t, needsFile(allKinds(), 3, "")))
	a := report(p)
	var found []string
	for _, it := range rowOf(t, a, "storage").Evidence {
		found = append(found, deref(it.File)+": "+it.Found)
	}
	if !slices.Contains(found, "package.json: storage named in dependencies: PostgreSQL") || !slices.Contains(found, NeedsFile+": technical need (data)") {
		t.Errorf("%v", found)
	}
	for _, row := range a.ToDraft {
		if row.FromProduct {
			t.Errorf("%s has code evidence, so it is not from the product", row.Topic)
		}
	}
}

func TestOnlyTheCommittedNeedsFileIsReadRedactedAndBounded(t *testing.T) {
	t.Parallel()
	p := repoOf(t, nil)
	p.Write(NeedsFile, jsonText(t, needsFile(allKinds(), 3, "")))
	a := report(p)
	if len(a.Needs) != 0 || a.NeedsPublished != nil {
		t.Fatalf("the working tree is never read: %v %v", a.Needs, a.NeedsPublished)
	}
	for _, row := range a.ToDraft {
		if !row.NoEvidence {
			t.Errorf("%s has evidence", row.Topic)
		}
	}
	secret := "token " + secretToken + " then " + strings.TrimSpace(strings.Repeat("long words ", 32))
	publish(p, jsonText(t, needsFile([]rules.Need{tn("TN-01", "data", secret, 1, "active")}, 3, "")))
	a = report(p)
	if strings.Contains(jsonText(t, a), secretToken) {
		t.Fatal("the secret is shown")
	}
	if len([]rune(a.Needs[0].Statement)) > needExcerpt || len([]rune(rowOf(t, a, "storage").Evidence[0].Excerpt)) > needExcerpt {
		t.Fatalf("not bounded: %d", len(a.Needs[0].Statement))
	}
}

func TestNoNeedsFileIsTodaysBaseline(t *testing.T) {
	t.Parallel()
	p := repoOf(t, map[string]string{"package.json": `{"dependencies": {"pg": "8"}}`, "Dockerfile": "FROM node:20\n"})
	a := report(p)
	if len(a.Needs) != 0 || a.NeedsPublished != nil || a.NeedsProblem != nil {
		t.Fatalf("%v %v %v", a.Needs, a.NeedsPublished, a.NeedsProblem)
	}
	record := LoadRecord(p.Dir)
	for _, row := range a.ToDraft {
		if row.FromProduct {
			t.Errorf("%s is from the product", row.Topic)
		}
		for _, it := range row.Evidence {
			if it.Source != "" {
				t.Errorf("%s: %+v", row.Topic, it)
			}
		}
		if jsonText(t, row.Evidence) != jsonText(t, record.Topics[row.Topic].Evidence) {
			t.Errorf("%s: the report's evidence is not the record's", row.Topic)
		}
	}
}

func TestAMalformedNeedsFileIsAProblemNeverUsedInPart(t *testing.T) {
	t.Parallel()
	good := needsFile(allKinds(), 3, "")
	with := func(key string, v any) string {
		m := map[string]any{}
		for k, x := range good {
			m[k] = x
		}
		m[key] = v
		return jsonText(t, m)
	}
	one := func(n rules.Need) []rules.Need { return []rules.Need{n} }
	noSaidBy := tn("TN-06", "given", "Azure.", 1, "active")
	noSaidBy.SaidBy = nil
	cases := map[string]string{
		"it is not JSON":                     "{not json",
		"it is not a JSON object":            "[]",
		"its schema_version is 2":            with("schema_version", 2),
		"its revision is not a whole number": with("revision", "3"),
		"its sha256 is not 64":               with("sha256", "abc"),
		"'needs' is not a list":              with("needs", map[string]any{}),
		"TN-02's kind is not one of":         with("needs", one(tn("TN-02", "database", "Postgres.", 1, "active"))),
		"need 1 has no need_id":              with("needs", one(tn("N-1", "data", "Kept.", 1, "active"))),
		"TN-01 appears twice":                with("needs", []rules.Need{tn("TN-01", "data", "Kept.", 1, "active"), tn("TN-01", "people", "Many.", 1, "active")}),
		"TN-06 is a given without said_by":   with("needs", one(noSaidBy)),
		"TN-01's status is neither":          with("needs", one(tn("TN-01", "data", "Kept.", 1, "draft"))),
		"TN-01 has no statement":             with("needs", one(tn("TN-01", "data", " ", 1, "active"))),
		"'none' is not a list of kinds":      with("none", []string{"database"}),
	}
	for want, text := range cases {
		t.Run(want, func(t *testing.T) {
			t.Parallel()
			p := repoOf(t, nil)
			publish(p, text)
			a := report(p)
			if a.NeedsProblem == nil || !strings.Contains(*a.NeedsProblem, want) || !strings.Contains(*a.NeedsProblem, NeedsFile) {
				t.Fatalf("%v", a.NeedsProblem)
			}
			if len(a.Needs) != 0 || a.NeedsPublished != nil {
				t.Fatalf("%v %v", a.Needs, a.NeedsPublished)
			}
			for _, row := range a.ToDraft {
				if !row.NoEvidence || row.FromProduct {
					t.Errorf("nothing is used in part: %+v", row)
				}
			}
		})
	}
}

func TestNeedsPublishedAfterTheRecordAreReadAndNeverRecorded(t *testing.T) {
	t.Parallel()
	p := repoOf(t, nil)
	report(p)
	record := p.Read(RecordPath)
	publish(p, jsonText(t, needsFile([]rules.Need{tn("TN-01", "data", "Orders are kept for seven years.", 1, "active")}, 3, "")))
	later := report(p)
	for _, row := range later.ToDraft {
		if !row.ReusedFromRecord {
			t.Errorf("%s was gathered again", row.Topic)
		}
	}
	if got := sourcesOf(t, later, "storage"); !slices.Equal(got, []string{"need:TN-01 revision 1"}) || !rowOf(t, later, "storage").FromProduct || later.RecordWritten {
		t.Fatalf("%v", got)
	}
	if p.Read(RecordPath) != record {
		t.Fatal("needs are never recorded")
	}
	publish(p, jsonText(t, needsFile([]rules.Need{tn("TN-01", "data", "Orders are kept for ten years.", 2, "active")}, 4, "")))
	if got := sourcesOf(t, report(p), "storage"); !slices.Equal(got, []string{"need:TN-01 revision 2"}) {
		t.Fatalf("a changed need is seen at its new revision: %v", got)
	}
	publish(p, jsonText(t, needsFile([]rules.Need{tn("TN-01", "data", "Orders are kept for ten years.", 2, "retired")}, 5, "")))
	if !rowOf(t, report(p), "storage").NoEvidence {
		t.Fatal("a retired need leaves the topic")
	}
}

// ---- brought-in designs ----

var designDoc = func() string {
	var b strings.Builder
	for n := 1; n <= 120; n++ {
		fmt.Fprintf(&b, "Line %d of the design.\n", n)
	}
	return b.String()
}()

func sha(text string) string { sum := sha256.Sum256([]byte(text)); return hex.EncodeToString(sum[:]) }

// designRecord is the design.json Product Studio writes for doc, with each override in place.
func designRecord(doc, ident string, override map[string]any) map[string]any {
	r := map[string]any{"schema_version": 1, "design_id": ident, "file": "design.md", "sha256": sha(doc), "lines": strings.Count(doc, "\n"),
		"topics": map[string]any{
			"storage":    map[string]any{"state": "decided", "lines": [][]int{{40, 52}, {60, 60}}, "summary": "Orders live in one relational database, kept seven years."},
			"testing":    map[string]any{"state": "partly", "lines": [][]int{{90, 95}}, "summary": "Every service has contract tests.", "missing": "Which runner, and where end-to-end tests live."},
			"deployment": map[string]any{"state": "silent"}},
		"other": []any{map[string]any{"lines": [][]int{{100, 110}}, "summary": "Search is a separate service.", "applies_to": []string{"topic:search"}}},
		"conflicts": []any{
			map[string]any{"n": 1, "lines": [][]int{{20, 21}}, "against": "TN-02", "note": "The design keeps card numbers.", "settled": "ask-engineer",
				"reason": "An engineer knows whether tokens replace them.", "by": "Priya", "at": "2026-11-20T10:00:00Z"},
			map[string]any{"n": 2, "lines": [][]int{{30, 30}}, "against": "PP-01", "note": "Batch jobs at night.", "settled": "stands",
				"reason": "Agreed with operations.", "by": "Priya", "at": "2026-11-20T10:05:00Z"}}}
	for k, v := range override {
		r[k] = v
	}
	return r
}

// bringIn writes a design's folder (doc "" for none) and commits it when commit is true.
func bringIn(t *testing.T, p *testkit.Project, ident, record, doc string, commit bool) {
	t.Helper()
	p.Write(designDir+"/"+ident+"/design.json", record)
	if doc != "" {
		p.Write(designDir+"/"+ident+"/design.md", doc)
	}
	if commit {
		p.Commit("design " + ident)
	}
}

func TestEachDesignStateGivesItsEvidenceAndTheReportCarriesTheDesign(t *testing.T) {
	t.Parallel()
	p := repoOf(t, nil)
	bringIn(t, p, "DES-01", jsonText(t, designRecord(designDoc, "DES-01", nil)), designDoc, true)
	a := report(p)
	if got := sourcesOf(t, a, "storage"); !slices.Equal(got, []string{"design:DES-01 lines 40-52, 60"}) {
		t.Errorf("%v", got)
	}
	storage := rowOf(t, a, "storage").Evidence[0]
	if deref(storage.File) != designDir+"/DES-01/design.md" || storage.Found != "brought-in design (decided)" ||
		storage.Excerpt != "Orders live in one relational database, kept seven years." || storage.Missing != "" {
		t.Errorf("%+v", storage)
	}
	testing_ := rowOf(t, a, "testing").Evidence[0]
	if testing_.Source != "design:DES-01 lines 90-95" || testing_.Missing != "Which runner, and where end-to-end tests live." || !strings.Contains(testing_.Found, "partly") {
		t.Errorf("%+v", testing_)
	}
	if len(rowOf(t, a, "deployment").Evidence) != 0 {
		t.Error("silent gives nothing")
	}
	for topic, want := range map[string][2]bool{"language": {false, true}, "framework": {false, true}, "storage": {true, false}, "testing": {true, false},
		"deployment": {false, true}, "coding-standards": {false, true}} {
		if row := rowOf(t, a, topic); [2]bool{row.FromProduct, row.NoEvidence} != want {
			t.Errorf("%s: from_product %v no_evidence %v", topic, row.FromProduct, row.NoEvidence)
		}
	}
	if len(a.Designs) != 1 {
		t.Fatalf("%+v", a.Designs)
	}
	shown := a.Designs[0]
	if shown.DesignID != "DES-01" || shown.SHA256 != sha(designDoc) || !mapsEqual(shown.Topics, map[string]string{"storage": "decided", "testing": "partly", "deployment": "silent"}) {
		t.Errorf("%+v", shown)
	}
	if len(shown.Other) != 1 || shown.Other[0]["lines"] != "100-110" || shown.Other[0]["summary"] != "Search is a separate service." {
		t.Errorf("%v", shown.Other)
	}
	if len(shown.AskEngineer) != 1 || shown.AskEngineer[0]["n"] != float64(1) || shown.AskEngineer[0]["against"] != "TN-02" || shown.AskEngineer[0]["lines"] != "20-21" {
		t.Errorf("only ask-engineer: %v", shown.AskEngineer)
	}
	if raw := jsonText(t, shown); strings.Contains(raw, `"evidence"`) {
		t.Errorf("the design's evidence is shown: %s", raw)
	}
	if len(a.DesignsProblems) != 0 || !strings.Contains(a.DataNote, "brought-in design") {
		t.Errorf("%v %s", a.DesignsProblems, a.DataNote)
	}
	if got := missingOf(t, p); !slices.Equal(got, defaultTopics) {
		t.Errorf("a design never covers a topic: %v", got)
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func TestWithCodeEvidenceNeedsAndDesignsJoin(t *testing.T) {
	t.Parallel()
	p := repoOf(t, map[string]string{"package.json": `{"dependencies": {"next": "14", "pg": "8"}, "devDependencies": {"vitest": "1", "eslint": "8"}}`,
		"Dockerfile": "FROM node:20\n"})
	publish(p, jsonText(t, needsFile(allKinds(), 3, "")))
	bringIn(t, p, "DES-01", jsonText(t, designRecord(designDoc, "DES-01", nil)), designDoc, true)
	a := report(p)
	for _, row := range a.ToDraft {
		if row.FromProduct {
			t.Errorf("%s has code evidence", row.Topic)
		}
	}
	want := []string{"need:TN-02 revision 1", "need:TN-04 revision 1", "need:TN-05 revision 1", "need:TN-06 revision 1", "design:DES-01 lines 40-52, 60"}
	if got := sourcesOf(t, a, "storage"); !slices.Equal(got, want) {
		t.Errorf("%v", got)
	}
}

func TestOnlyCommittedDesignsAreReadRedactedBoundedAndNeverRecorded(t *testing.T) {
	t.Parallel()
	p := repoOf(t, nil)
	bringIn(t, p, "DES-01", jsonText(t, designRecord(designDoc, "DES-01", nil)), designDoc, false)
	a := report(p)
	if len(a.Designs) != 0 || len(a.DesignsProblems) != 0 {
		t.Fatalf("the working tree is never read: %+v %+v", a.Designs, a.DesignsProblems)
	}
	record := p.Read(RecordPath)
	secret := "Keys like " + secretToken + " stay in the vault. " + strings.TrimSpace(strings.Repeat("more words ", 200))
	bringIn(t, p, "DES-01", jsonText(t, designRecord(designDoc, "DES-01", map[string]any{
		"topics": map[string]any{"storage": map[string]any{"state": "decided", "lines": [][]int{{1, 2}}, "summary": secret}}})), designDoc, true)
	later := report(p)
	if strings.Contains(jsonText(t, later), secretToken) {
		t.Fatal("the secret is shown")
	}
	if len([]rune(rowOf(t, later, "storage").Evidence[0].Excerpt)) > designText || !rowOf(t, later, "storage").FromProduct {
		t.Fatalf("%+v", rowOf(t, later, "storage"))
	}
	if p.Read(RecordPath) != record {
		t.Fatal("designs are never recorded")
	}
}

func TestABadDesignIsAProblemWithItsReasonAndNeverUsed(t *testing.T) {
	t.Parallel()
	good := jsonText(t, designRecord(designDoc, "DES-01", nil))
	longer := designDoc + "extra\n"
	firstConflict := designRecord(designDoc, "DES-01", nil)["conflicts"].([]any)[0].(map[string]any)
	unsettled := map[string]any{}
	for k, v := range firstConflict {
		unsettled[k] = v
	}
	unsettled["settled"] = nil
	cases := map[string][2]string{
		"its design.json is not JSON":                                      {"{nope", designDoc},
		"its document's SHA-256 is not the one recorded":                   {good, strings.Replace(designDoc, "Line 7 ", "Line seven ", 1)},
		"does not have the 120 lines recorded":                             {jsonText(t, designRecord(longer, "DES-01", map[string]any{"lines": 120})), longer},
		"its document design.md is not committed beside it":                {good, ""},
		"its design_id is not DES-01":                                      {jsonText(t, designRecord(designDoc, "DES-01", map[string]any{"design_id": "DES-02"})), designDoc},
		"topic storage's lines are not ranges inside the document":         {jsonText(t, designRecord(designDoc, "DES-01", map[string]any{"topics": map[string]any{"storage": map[string]any{"state": "decided", "lines": [][]int{{100, 130}}, "summary": "S."}}})), designDoc},
		"topic storage's state is not one of":                              {jsonText(t, designRecord(designDoc, "DES-01", map[string]any{"topics": map[string]any{"storage": map[string]any{"state": "maybe"}}})), designDoc},
		"topic testing is partly decided but does not say what is missing": {jsonText(t, designRecord(designDoc, "DES-01", map[string]any{"topics": map[string]any{"testing": map[string]any{"state": "partly", "lines": [][]int{{1, 1}}, "summary": "S."}}})), designDoc},
		"conflict 1 is not settled":                                        {jsonText(t, designRecord(designDoc, "DES-01", map[string]any{"conflicts": []any{unsettled}})), designDoc},
		"its schema_version is 2":                                          {jsonText(t, designRecord(designDoc, "DES-01", map[string]any{"schema_version": 2})), designDoc},
		"its file is not the plain name":                                   {jsonText(t, designRecord(designDoc, "DES-01", map[string]any{"file": "../secrets.md"})), designDoc},
	}
	for want, given := range cases {
		t.Run(want, func(t *testing.T) {
			t.Parallel()
			p := repoOf(t, nil)
			bringIn(t, p, "DES-01", given[0], given[1], true)
			a := report(p)
			if len(a.DesignsProblems) != 1 {
				t.Fatalf("%+v", a.DesignsProblems)
			}
			problem := a.DesignsProblems[0]
			if deref(problem.Design) != "DES-01" || problem.File != designDir+"/DES-01/design.json" ||
				!strings.Contains(problem.Problem, want) {
				t.Fatalf("%+v", problem)
			}
			if len(a.Designs) != 0 {
				t.Fatalf("%+v", a.Designs)
			}
			for _, row := range a.ToDraft {
				if !row.NoEvidence {
					t.Errorf("nothing is used in part: %+v", row)
				}
			}
		})
	}
}

func TestABadDesignLeavesAGoodOneInUseAndAMisnamedFolderIsReported(t *testing.T) {
	t.Parallel()
	p := repoOf(t, nil)
	bringIn(t, p, "DES-01", jsonText(t, designRecord(designDoc, "DES-01", nil)), designDoc, false)
	bringIn(t, p, "DES-02", jsonText(t, designRecord(designDoc, "DES-02", map[string]any{"sha256": strings.Repeat("cd", 32)})), designDoc, false)
	bringIn(t, p, "notes", jsonText(t, designRecord(designDoc, "notes", nil)), designDoc, true)
	a := report(p)
	if len(a.Designs) != 1 || a.Designs[0].DesignID != "DES-01" {
		t.Fatalf("%+v", a.Designs)
	}
	problems := map[string]string{}
	for _, pr := range a.DesignsProblems {
		problems[deref(pr.Design)] = pr.Problem
	}
	if len(problems) != 2 || !strings.Contains(problems["DES-02"], "document's SHA-256 is not the one recorded") ||
		!strings.Contains(problems["notes"], "is not named DES-NN") {
		t.Fatalf("%v", problems)
	}
}

func TestNoDesignIsTodaysBaseline(t *testing.T) {
	t.Parallel()
	p := repoOf(t, map[string]string{"package.json": `{"dependencies": {"pg": "8"}}`})
	a := report(p)
	if len(a.Designs) != 0 || len(a.DesignsProblems) != 0 || strings.Contains(a.DataNote, "brought-in design") {
		t.Fatalf("%+v %+v %s", a.Designs, a.DesignsProblems, a.DataNote)
	}
}

// Draft is what `adr new --baseline` lists: the recorded evidence, then the needs and designs read again, in the lines
// 0.38.1 wrote; and its refusals. From RecordTest.test_adr_new_baseline_refusals, ServesTest and DesignEvidenceTest.
func TestDraftListsTheEvidenceNeedsAndDesignLines(t *testing.T) {
	t.Parallel()
	p := repoOf(t, map[string]string{".python-version": "3.12\n"})
	ctx := context.Background()
	c := config.Default().ADR
	if _, err := Draft(ctx, p.Dir, c, "language", 0); err == nil || !strings.Contains(err.Error(), "No evidence is recorded for 'language' yet") {
		t.Fatalf("%v", err)
	}
	publish(p, jsonText(t, needsFile([]rules.Need{tn("TN-02", "data", "Orders are kept for seven years.", 1, "active"), tn("TN-06", "given", "Azure.", 1, "active")}, 3, "")))
	bringIn(t, p, "DES-01", jsonText(t, designRecord(designDoc, "DES-01", nil)), designDoc, true)
	report(p)
	if _, err := Draft(ctx, p.Dir, c, "security", 0); err == nil || !strings.Contains(err.Error(), "'security' is not one of the required topics") {
		t.Fatalf("%v", err)
	}
	language, err := Draft(ctx, p.Dir, c, "language", 0)
	if err != nil || !slices.Contains(language.Evidence, ".python-version: runtime version file (3.12)") {
		t.Fatalf("%v %v", err, language)
	}
	storage, err := Draft(ctx, p.Dir, c, "storage", 0)
	if err != nil || !slices.Contains(storage.Evidence, "need:TN-02 revision 1, technical need (data): Orders are kept for seven years.") ||
		!slices.ContainsFunc(storage.Evidence, func(s string) bool {
			return strings.HasPrefix(s, "need:TN-06 revision 1, technical need (given): said by Head of IT on 2026-11-02")
		}) {
		t.Fatalf("%v %v", err, storage)
	}
	testing_, err := Draft(ctx, p.Dir, c, "testing", 0)
	want := "design:DES-01 lines 90-95, brought-in design (partly): what is missing becomes an open point: Every service has contract tests. " +
		"Missing: Which runner, and where end-to-end tests live."
	if err != nil || !slices.Contains(testing_.Evidence, want) {
		t.Fatalf("%v %v", err, testing_)
	}
	if _, err := Draft(ctx, p.Dir, c, "", 1); err == nil || !strings.Contains(err.Error(), "No technical document is named") {
		t.Fatalf("%v", err)
	}
}
