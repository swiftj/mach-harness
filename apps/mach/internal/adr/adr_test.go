package adr

import (
	"context"
	"encoding/json/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"mach/internal/config"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/testkit"
)

func adrText(title, status string, applies []string, extra string) string {
	head := []string{"---", "status: " + status, "date: 2026-11-01"}
	if applies != nil {
		head = append(head, "applies-to:")
		for _, item := range applies {
			head = append(head, "  - "+item)
		}
	}
	return strings.Join(append(head, "---", "", "# "+title, "", "## Context and Problem Statement", "", "Plain text."+extra, ""), "\n")
}

var pythonADR = adrText("Write the service in Python", "accepted", []string{"path:app/**"}, "")

func hasProblem(problems []string, want string) bool {
	return slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, want) })
}

// tests/test_adr.py::ParseTest

func TestAWellFormedAcceptedADRBinds(t *testing.T) {
	t.Parallel()
	r := Parse(pythonADR, "docs/adr/0001-use-python.md")
	if r.IDText() != "ADR-0001" || r.StatusText() != "accepted" || r.TitleText() != "Write the service in Python" ||
		!slices.Equal(r.AppliesTo, []string{"path:app/**"}) || len(r.Problems) != 0 || !r.Binding {
		t.Fatalf("%+v", r)
	}
	r = Parse(adrText("Use UTC everywhere", "accepted", nil, ""), "docs/adr/0002-utc.md")
	if !slices.Equal(r.AppliesTo, []string{"all"}) || r.AppliesToGiven || !r.Binding {
		t.Fatalf("missing applies-to means all: %+v", r)
	}
}

func TestStatuses(t *testing.T) {
	t.Parallel()
	cases := map[string][2]string{"proposed": {"proposed", ""}, "deprecated": {"deprecated", ""}, "rejected": {"rejected", ""},
		"superseded by ADR-0009": {"superseded", "ADR-0009"}, "superseded by [ADR-0009](0009-x.md)": {"superseded", "ADR-0009"}}
	for given, want := range cases {
		r := Parse(adrText("A decision here", given, nil, ""), "docs/adr/0003-x.md")
		if r.StatusText() != want[0] || r.SupersededByText() != want[1] || r.Binding {
			t.Errorf("%s: %+v", given, r)
		}
	}
}

func TestMalformedADRsAreProblemsNeverSilentlyAccepted(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"not one of":                      adrText("A decision here", "Accepted!", nil, ""),
		"no header":                       "# A decision\n\nstatus: accepted\n",
		"not closed":                      "---\nstatus: accepted\n# A decision\n",
		"no 'status' field":               "---\ndate: 2026-01-01\n---\n\n# A decision\n",
		"tab":                             "---\nstatus:\taccepted\n---\n\n# A decision\n",
		"not 'key: value'":                "---\nstatus: accepted\nthis is not a field\n---\n\n# A decision\n",
		"belongs to no field":             "---\n  - path:app/**\nstatus: accepted\n---\n\n# A decision\n",
		"names 'status' twice":            "---\nstatus: proposed\nstatus: accepted\n---\n\n# A decision\n",
		"MACH reads 'applies-to'":         "---\nstatus: accepted\napplies_to: all\n---\n\n# A decision\n",
		"is empty":                        "---\nstatus: accepted\napplies-to:\n---\n\n# A decision\n",
		"the app type must be one of":     adrText("A decision", "accepted", []string{"app:website"}, ""),
		"is not path:<glob>":              adrText("A decision", "accepted", []string{"module:billing"}, ""),
		"uses only *, ** and ?":           adrText("A decision", "accepted", []string{"path:src/{a,b}/**"}, ""),
		"relative to the repository":      adrText("A decision", "accepted", []string{"path:/etc/**"}, ""),
		"'.' or '..'":                     adrText("A decision", "accepted", []string{"path:../x/**"}, ""),
		"a topic is one lowercase word":   adrText("A decision", "accepted", []string{"topic:Data Base"}, ""),
		"has no title":                    "---\nstatus: accepted\n---\n\nNo heading here.\n",
		"a list in brackets must end":     "---\nstatus: accepted\napplies-to: [topic:testing\n---\n\n# Broken\n",
		"larger than 200 KB":              adrText("Big", "accepted", nil, strings.Repeat("x", MaxBytes)),
		"must be NNNN-title.md":           "", // the name, below
		"a fenced heading is not a title": "---\nstatus: accepted\n---\n\n```\n# not this\n```\n",
	}
	for want, text := range cases {
		name := "docs/adr/0004-x.md"
		switch want {
		case "must be NNNN-title.md":
			text, name = pythonADR, "docs/adr/4-x.md"
		case "a fenced heading is not a title":
			want = "has no title"
		}
		r := Parse(text, name)
		if r.Binding || !hasProblem(r.Problems, want) {
			t.Errorf("%s: %v", want, r.Problems)
		}
	}
}

func TestAHeaderLineWithAListInBrackets(t *testing.T) {
	t.Parallel()
	r := Parse("---\nstatus: accepted\napplies-to: [app:api, topic:database]\n---\n\n# Use Postgres\n", "docs/adr/0005-pg.md")
	if !slices.Equal(r.AppliesTo, []string{"app:api", "topic:database"}) || !r.Binding {
		t.Fatalf("%+v", r)
	}
}

func TestServes(t *testing.T) {
	t.Parallel()
	data, _ := json.Marshal(Parse(pythonADR, "docs/adr/0001-use-python.md"))
	if strings.Contains(string(data), "serves") {
		t.Fatalf("an ADR without serves carries no key: %s", data)
	}
	want := []Served{{"TN-01", 2}, {"TN-04", 1}}
	for _, header := range []string{"serves: TN-01@2, TN-04@1", "serves: [TN-01@2, TN-04@1]", "serves:\n  - TN-01@2\n  - TN-04@1"} {
		r := Parse("---\nstatus: accepted\n"+header+"\n---\n\n# Use Postgres\n", "docs/adr/0005-pg.md")
		if !slices.Equal(r.Serves, want) || len(r.Problems) != 0 || !r.Binding {
			t.Errorf("%s: %+v", header, r)
		}
	}
	bad := map[string]string{"serves:": "'serves' is empty", "serves: TN-01": "is not a technical need at a revision", "serves: TN-1@2": "is not a technical need",
		"serves: TN-01@0": "is not a technical need", "serves: tn-01@2": "is not a technical need", "serves: ADR-0001@1": "is not a technical need",
		"serves: TN-01@1, TN-01@2": "names TN-01 twice"}
	for header, want := range bad {
		r := Parse("---\nstatus: accepted\n"+header+"\n---\n\n# Use Postgres\n", "docs/adr/0005-pg.md")
		if r.Binding || !hasProblem(r.Problems, want) {
			t.Errorf("%s: %v", header, r.Problems)
		}
	}
}

var day = time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)

func TestRenderWritesServesAndParsesBack(t *testing.T) {
	t.Parallel()
	text := Render(Draft{Title: "Keep data in PostgreSQL", AppliesTo: []string{"topic:storage"}, Context: "Why now here.", Options: []string{"PostgreSQL", "SQLite"},
		Decision: "PostgreSQL, for the reason given.", Consequences: []string{"Good."}, Serves: []string{"TN-02@3", "TN-05@1"}, Date: day})
	if !strings.Contains(text, "applies-to:\n  - topic:storage\nserves: TN-02@3, TN-05@1\n---") || !strings.Contains(text, "date: 2026-12-04") {
		t.Fatal(text)
	}
	r := Parse(text, "docs/adr/0001-pg.md")
	if !slices.Equal(r.Serves, []Served{{"TN-02", 3}, {"TN-05", 1}}) || len(r.Problems) != 0 {
		t.Fatalf("%+v", r)
	}
	if strings.Contains(Render(Draft{Title: "Keep data", Context: "Why now here.", Decision: "PostgreSQL."}), "serves:") {
		t.Fatal("no serves, no line")
	}
}

func TestServesFlags(t *testing.T) {
	t.Parallel()
	record := func(id, status string, serves ...Served) *Record {
		return &Record{ID: ptr(id), File: "docs/adr/" + id[4:] + "-x.md", Status: ptr(status), Serves: serves}
	}
	needs := []Need{{"TN-01", 2, "active"}, {"TN-02", 1, "retired"}}
	records := []*Record{record("ADR-0001", "accepted", Served{"TN-01", 1}), record("ADR-0002", "proposed", Served{"TN-02", 1}),
		record("ADR-0003", "proposed", Served{"TN-09", 1}), record("ADR-0004", "accepted", Served{"TN-01", 2}),
		record("ADR-0005", "rejected", Served{"TN-01", 1}), record("ADR-0006", "superseded", Served{"TN-09", 1}),
		record("ADR-0007", "accepted", Served{"TN-01", 3}), record("ADR-0008", "accepted")}
	flags := ServesFlags(records, needs)
	var got []string
	for _, f := range flags {
		got = append(got, *f.ID+" "+f.NeedID+" "+f.Change)
		if !strings.Contains(f.Say, "nothing is reopened or blocked") {
			t.Error(f.Say)
		}
	}
	want := []string{"ADR-0001 TN-01 older-revision", "ADR-0002 TN-02 retired", "ADR-0003 TN-09 missing", "ADR-0007 TN-01 unknown-revision"}
	if !slices.Equal(got, want) || *flags[0].PublishedRevision != 2 || flags[2].PublishedRevision != nil {
		t.Fatalf("%v", got)
	}
	if !strings.Contains(flags[0].Say, "ADR-0001 serves TN-01 at revision 1; the published need is at revision 2.") {
		t.Error(flags[0].Say)
	}
	if ServesFlags(records, nil) != nil {
		t.Error("an unreadable needs file judges nothing")
	}
	if f := ServesFlags(records[:1], []Need{}); len(f) != 1 || f[0].Change != "missing" {
		t.Error("no needs published: every served need is missing")
	}
}

func TestTheFolderNamesFilesAndNumbers(t *testing.T) {
	t.Parallel()
	files := map[string]string{"docs/adr/0001-a.md": adrText("First decision", "accepted", nil, ""), "docs/adr/0001-b.md": adrText("Second decision", "accepted", nil, ""),
		"docs/adr/12-bad.md": adrText("Badly named", "accepted", nil, ""), "docs/adr/README.md": "# About ADRs\n", "docs/adr/template.md": "x",
		"docs/adr/0003-old.md": adrText("Old decision", "superseded by ADR-0042", nil, ""), "docs/adr/sub/0009-deep.md": adrText("Nested decision", "accepted", nil, "")}
	records, problems := ReadFolder(files, "docs/adr", nil)
	var names []string
	for _, r := range records {
		names = append(names, r.File)
		if r.Binding {
			t.Errorf("%s binds", r.File)
		}
	}
	if !slices.Equal(names, []string{"docs/adr/0001-a.md", "docs/adr/0001-b.md", "docs/adr/0003-old.md", "docs/adr/12-bad.md"}) {
		t.Fatal(names)
	}
	text := strings.Join(problems, "\n")
	for _, want := range []string{"docs/adr/0001-a.md: another file has the same number: docs/adr/0001-b.md", "docs/adr/12-bad.md: the file name must be NNNN-title.md",
		"superseded by ADR-0042, which does not exist", "/mach adr renumber docs/adr/0001-b.md"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
}

func TestGlobs(t *testing.T) {
	t.Parallel()
	cases := []struct {
		pattern, path string
		want          bool
	}{{"app/**", "app/invite.py", true}, {"app/**", "app/x/y.py", true}, {"app/**", "apps/x.py", false}, {"app/*.py", "app/x/y.py", false},
		{"**/*.sql", "db/migrations/1.sql", true}, {"**/*.sql", "top.sql", true}, {"services/api", "services/api/main.go", true},
		{"services/api/", "services/api/main.go", true}, {"src/?.ts", "src/a.ts", true}, {"src/?.ts", "src/ab.ts", false}, {"app/**", "./app/x.py", true}}
	for _, c := range cases {
		if got := GlobMatch(c.pattern, c.path); got != c.want {
			t.Errorf("%s %s: %v", c.pattern, c.path, got)
		}
	}
}

func TestTheFolderSetting(t *testing.T) {
	t.Parallel()
	if f, p := FolderOf(config.Default().ADR); f != "docs/adr" || p != "" {
		t.Fatal(f, p)
	}
	if f, p := FolderOf(config.ADR{Dir: "architecture/decisions/"}); f != "architecture/decisions" || p != "" {
		t.Fatal(f, p)
	}
	for _, bad := range []string{"/etc", "../x", ".factory/adr", "", "a\\b", "c:/x"} {
		if f, p := FolderOf(config.ADR{Dir: bad}); f != "docs/adr" || !strings.Contains(p, "adr.dir") {
			t.Errorf("%q: %s %s", bad, f, p)
		}
	}
}

func TestTextShownToAModelIsBoundedAndInert(t *testing.T) {
	t.Parallel()
	text := Bounded("a\x1b[31m\x07b"+strings.Repeat("x", 7000), TextLimit)
	if strings.ContainsAny(text, "\x1b\x07") || !strings.Contains(text, "[cut here") || len(text) > TextLimit+200 {
		t.Fatal(len(text))
	}
}

func TestSetStatusChangesOnlyTheStatusLine(t *testing.T) {
	t.Parallel()
	text := Render(Draft{Title: "Use SQLite for invitations", AppliesTo: []string{"path:app/**"}, Context: "Why now.", Decision: "Chosen.", Date: day})
	accepted, err := SetStatus(text, "accepted")
	if err != nil || strings.Replace(accepted, "status: accepted", "status: proposed", 1) != text {
		t.Fatal(err, accepted)
	}
	if !Parse(accepted, "docs/adr/0002-x.md").Binding {
		t.Fatal("not binding")
	}
	if _, err := SetStatus("# no header\n", "accepted"); !refusal.Is(err, "adr-unreadable") {
		t.Fatal(err)
	}
}

func TestWordsAndNamedFiles(t *testing.T) {
	t.Parallel()
	words := Words("Store the e-mail Address in SQLite.")
	for _, w := range []string{"e-mail", "e", "mail", "mail-address", "sqlite"} {
		if !slices.Contains(words, w) {
			t.Errorf("%s not in %v", w, words)
		}
	}
	got := NamedFiles("Edit biome.json and src/db/schema.sql. See https://example.com/a.html, version 1.2.3 and v2.0.1; /etc/passwd; app/models")
	if !slices.Equal(got, []string{"biome.json", "src/db/schema.sql", "app/models"}) {
		t.Fatal(got)
	}
	records := []*Record{Parse(pythonADR, "docs/adr/0001-use-python.md")}
	hits := GoverningNamed(records, "The form lives in app/invite.py.", nil)
	if len(hits) != 1 || hits[0].ADR != "ADR-0001" || !slices.Equal(hits[0].Files, []string{"app/invite.py"}) {
		t.Fatal(hits)
	}
	if len(GoverningNamed(records, "The form lives in app/invite.py.", []string{"ADR-0001"})) != 0 || len(GoverningNamed(records, "No file here.", nil)) != 0 {
		t.Fatal("an excepted ADR, or no file named, says nothing")
	}
	if ids := IDs("Follows ADR-0007 and ADR-0002, and ADR-0007 again"); !slices.Equal(ids, []string{"ADR-0002", "ADR-0007"}) {
		t.Fatal(ids)
	}
}

func TestSelect(t *testing.T) {
	t.Parallel()
	records := []*Record{Parse(pythonADR, "docs/adr/0001-use-python.md"),
		Parse(adrText("Postgres", "accepted", []string{"topic:database", "app:api"}, ""), "docs/adr/0002-pg.md"),
		Parse(adrText("Draft", "proposed", nil, ""), "docs/adr/0003-draft.md")}
	got := Select(records, Selection{Files: []string{"app/a.py", "app/b.py"}, AppType: "api", Named: []string{"ADR-0003"}, BindingOnly: true})
	if len(got) != 2 || !slices.Equal(got[0].Because, []string{"path:app/** (app/a.py and 1 more)"}) || !slices.Equal(got[1].Because, []string{"app:api"}) {
		t.Fatalf("%+v", got)
	}
	got = Select(records, Selection{Named: []string{"ADR-0003"}})
	if len(got) != 1 || got[0].Because[0] != "all" {
		t.Fatalf("%+v", got)
	}
}

// tests/test_adr_baseline.py::RequiredTopicsTest

var defaults = []string{"language", "framework", "storage", "testing", "deployment", "coding-standards"}

func TestRequiredTopics(t *testing.T) {
	t.Parallel()
	if topics, problems := RequiredTopics(config.Default().ADR); !slices.Equal(topics, defaults) || problems != nil {
		t.Fatal(topics, problems)
	}
	for _, topic := range defaults {
		label := TopicLabel(topic)
		if !strings.HasPrefix(DescribeTopic(topic), strings.ToUpper(label[:1])+label[1:]) {
			t.Error(topic)
		}
	}
	if DescribeTopic("security") != AddedTopic || TopicLabel("security") != "added by this project" {
		t.Error("an added topic")
	}
	if topics, _ := RequiredTopics(config.ADR{RequiredTopics: append(slices.Clone(defaults), "security")}); !slices.Equal(topics, append(slices.Clone(defaults), "security")) {
		t.Error(topics)
	}
	if topics, _ := RequiredTopics(config.ADR{RequiredTopics: []string{}}); len(topics) != 0 {
		t.Error("an empty list requires nothing")
	}
	topics, problems := RequiredTopics(config.ADR{RequiredTopics: []string{"language", "Data Store"}})
	if !slices.Equal(topics, []string{"language", "Data Store"}) || !strings.Contains(problems[0], `"Data Store", which is not a topic`) {
		t.Fatal(topics, problems)
	}
}

func TestAnEmptyListInTheSettingsFileRequiresNothing(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	p.Write(".factory/config.json", `{"adr": {"required_topics": []}}`)
	c, err := config.Load(p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if topics, _ := RequiredTopics(c.ADR); len(topics) != 0 {
		t.Fatal(topics)
	}
}

// tests/test_adr_baseline.py::CoverageTest

func cover(p *testkit.Project, name, status string, topics ...string) {
	var applies []string
	for _, topic := range topics {
		applies = append(applies, "topic:"+topic)
	}
	p.Write("docs/adr/"+name, adrText("The project's basic technical decisions", status, applies, ""))
	p.Commit("ADR " + name)
}

func coverage(t *testing.T, p *testkit.Project, c config.ADR) Coverage {
	t.Helper()
	cov, err := CoverageAt(context.Background(), p.Dir, c, "")
	if err != nil {
		t.Fatal(err)
	}
	return cov
}

func TestCoverage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	p := testkit.New(t)
	c := config.Default().ADR
	if got := coverage(t, p, c).Missing; !slices.Equal(got, defaults) {
		t.Fatal("nothing covers a project without a baseline", got)
	}
	cover(p, "0005-baseline.md", "accepted", defaults[:2]...)
	cov := coverage(t, p, c)
	if !slices.Equal(cov.Missing, defaults[2:]) || !slices.Equal(cov.Topics[0].CoveredBy, []string{"ADR-0005"}) {
		t.Fatal(cov)
	}
	// What does not cover: proposed, malformed, all, and a file only in the working tree.
	cover(p, "0006-proposed.md", "proposed", "storage")
	p.Write("docs/adr/0007-broken.md", "---\nstatus: accepted\napplies-to: [topic:testing\n---\n\n# Broken\n")
	p.Commit("broken")
	cover(p, "0008-everything.md", "accepted")
	p.Write("docs/adr/0009-local.md", adrText("Only on this disk", "accepted", []string{"topic:deployment"}, ""))
	if got := coverage(t, p, c).Missing; !slices.Equal(got, defaults[2:]) {
		t.Fatal(got)
	}
	// An ADR that says a topic does not apply covers it.
	if err := os.Remove(p.Path("docs/adr/0009-local.md")); err != nil {
		t.Fatal(err)
	}
	p.Write("docs/adr/0010-no-storage.md", adrText("This library stores no data", "accepted", []string{"topic:storage"}, ""))
	p.Commit("no storage")
	if got := coverage(t, p, c).Missing; !slices.Equal(got, []string{"testing", "deployment", "coding-standards"}) {
		t.Fatal(got)
	}
	cover(p, "0011-rest.md", "accepted", "testing", "deployment", "coding-standards")
	if !coverage(t, p, c).Covered {
		t.Fatal("covered")
	}
	extended := config.ADR{Dir: "docs/adr", RequiredTopics: append(slices.Clone(defaults), "security")}
	if got := coverage(t, p, extended).Missing; !slices.Equal(got, []string{"security"}) {
		t.Fatal(got)
	}
	stop, err := BaselineStop(ctx, p.Dir, extended, nil)
	if err != nil || stop == nil || !strings.Contains(stop.Reason, "security (added by this project)") || stop.Command != BaselineCommand {
		t.Fatal(stop, err)
	}
	if stop, _ := BaselineStop(ctx, p.Dir, config.ADR{Dir: "docs/adr", RequiredTopics: []string{}}, nil); stop != nil {
		t.Fatal("an empty list holds nothing")
	}
	if stop, _ := BaselineStop(ctx, p.Dir, extended, []string{"factory-tuning"}); stop != nil {
		t.Fatal("factory-tuning tickets are never held")
	}
	if stop, _ := BaselineStop(ctx, p.Dir, extended, []string{"repo-hardening"}); stop == nil {
		t.Fatal("other labels are held")
	}
}

// tests/test_adr_floor_parity.py::FloorParity

func TestFloorParity(t *testing.T) {
	t.Parallel()
	var expected struct {
		Dir  string `json:"dir"`
		ADRs []struct {
			File         string   `json:"file"`
			ID           *string  `json:"id"`
			Number       *int     `json:"number"`
			Title        *string  `json:"title"`
			Status       *string  `json:"status"`
			SupersededBy *string  `json:"superseded_by"`
			Topics       []string `json:"topics"`
			Binding      bool     `json:"binding"`
			ProblemCount int      `json:"problem_count"`
		} `json:"adrs"`
		Missing   []string            `json:"missing"`
		CoveredBy map[string][]string `json:"covered_by"`
	}
	if err := store.Read("testdata/adr-parity/expected.json", &expected); err != nil {
		t.Fatal(err)
	}
	records, _ := ReadFolder(FilesOnDisk("testdata/adr-parity", expected.Dir), expected.Dir, nil)
	if len(records) != len(expected.ADRs) {
		t.Fatalf("%d records, %d expected", len(records), len(expected.ADRs))
	}
	eq := func(a, b *string) bool { return deref(a) == deref(b) && (a == nil) == (b == nil) }
	for i, want := range expected.ADRs {
		r := records[i]
		var topics []string
		for _, item := range r.AppliesTo {
			if topic, ok := strings.CutPrefix(item, "topic:"); ok && IsTopic(topic) {
				topics = append(topics, topic)
			}
		}
		numberOK := (r.Number == nil) == (want.Number == nil) && (r.Number == nil || *r.Number == *want.Number)
		if r.File != want.File || !eq(r.ID, want.ID) || !numberOK || !eq(r.Title, want.Title) || !eq(r.Status, want.Status) ||
			!eq(r.SupersededBy, want.SupersededBy) || !slices.Equal(topics, want.Topics) || r.Binding != want.Binding || len(r.Problems) != want.ProblemCount {
			t.Errorf("%s: got %+v (%v)", want.File, r, r.Problems)
		}
	}
	// The fixture is a folder, not a project: read with no commit, as a project with no commit is.
	listing := Listing{Dir: expected.Dir}
	listing.ADRs, listing.Problems = records, nil
	cov := CoverageOf(config.Default().ADR, listing)
	if !slices.Equal(cov.Missing, expected.Missing) {
		t.Fatal(cov.Missing)
	}
	for _, row := range cov.Topics {
		if !slices.Equal(row.CoveredBy, expected.CoveredBy[row.Topic]) && !(len(row.CoveredBy) == 0 && len(expected.CoveredBy[row.Topic]) == 0) {
			t.Errorf("%s: %v", row.Topic, row.CoveredBy)
		}
	}
}

func TestAProjectWithNoCommitReadsItsWorkingTree(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("testdata/adr-parity")); err != nil {
		t.Fatal(err)
	}
	l, err := MainListing(context.Background(), dir, config.Default().ADR, "")
	if err != nil || l.Source != "working-tree" || len(l.ADRs) == 0 {
		t.Fatal(l, err)
	}
}

// tests/test_adr_settle.py::SettleTextTest

var points = []string{"Which Python versions are supported and tested", "Whether type checking is used"}

var draft = Render(Draft{Title: "Use Python and the standard library", AppliesTo: []string{"topic:language"}, Context: "Written down for the baseline.",
	Options: []string{"Python"}, Decision: "The code is Python and uses only the standard library.", Consequences: []string{"Good, because it has no dependencies."},
	Evidence: []string{"pyproject.toml: manifest", ".python-version: runtime version file (3.12)"}, OpenPoints: points, Date: day})

func settle(t *testing.T, text string, s Settlement) string {
	t.Helper()
	out, _, err := Settle(text, s)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAPointLeavesTheOpenListAndItsAnswerJoinsTheDecision(t *testing.T) {
	t.Parallel()
	if !slices.Equal(OpenPoints(draft), points) {
		t.Fatal(OpenPoints(draft))
	}
	text, point, err := Settle(draft, Settlement{Point: 1, Answer: "3.9 to 3.12, and CI tests both ends."})
	if err != nil || point != points[0] || !slices.Equal(OpenPoints(text), points[1:]) {
		t.Fatal(err, point, text)
	}
	parts, _ := DecisionPartsOf(text)
	if parts.Decision != "The code is Python and uses only the standard library." ||
		!slices.Equal(parts.Settled, []string{"Which Python versions are supported and tested: 3.9 to 3.12, and CI tests both ends."}) {
		t.Fatalf("%+v", parts)
	}
	if !strings.Contains(text, "- .python-version: runtime version file (3.12)") || len(Parse(text, "docs/adr/0001-x.md").Problems) != 0 {
		t.Fatal("the evidence is kept and the file reads")
	}
	last := settle(t, text, Settlement{Point: 1, Answer: "No: there is no type checker, and none is adopted now."})
	if len(OpenPoints(last)) != 0 || strings.Contains(last, OpenPointsMark) || !strings.Contains(last, "## More Information\n\nEvidence in the repository") ||
		strings.Index(last, SettledMark) > strings.Index(last, "### Consequences") {
		t.Fatal(last)
	}
}

func TestARevisedDecisionAndAPointNotDecided(t *testing.T) {
	t.Parallel()
	text := settle(t, draft, Settlement{Point: 2, Answer: "Not now; revisit when the API grows.", NotDecided: true,
		Decision: "The code is Python 3.9 or later and uses only the standard library."})
	parts, _ := DecisionPartsOf(text)
	if parts.Decision != "The code is Python 3.9 or later and uses only the standard library." || len(parts.Settled) != 0 ||
		!slices.Equal(parts.NotDecided, []string{"Whether type checking is used: Not now; revisit when the API grows."}) || !strings.Contains(text, NotDecidedMark) {
		t.Fatalf("%+v", parts)
	}
}

func TestTheMoreInformationSectionGoesWhenNothingIsLeftInIt(t *testing.T) {
	t.Parallel()
	d := Render(Draft{Title: "Keep no data", AppliesTo: []string{"topic:storage"}, Context: "Written down for the baseline.", Options: []string{"None"},
		Decision: "The library keeps no data.", Consequences: []string{"Good."}, OpenPoints: []string{"Whether a cache is used"}, Date: day})
	if text := settle(t, d, Settlement{Point: 1, Answer: "No cache."}); strings.Contains(text, "## More Information") {
		t.Fatal(text)
	}
}

func TestSettleRefusals(t *testing.T) {
	t.Parallel()
	none := Render(Draft{Title: "Keep no data", Context: "Why now here.", Options: []string{"A"}, Decision: "Chosen here.", Consequences: []string{"Good."}, Date: day})
	cases := []struct {
		code, want string
		text       string
		s          Settlement
	}{
		{"adr-no-such-point", "no open point 3", draft, Settlement{Point: 3, Answer: "An answer."}},
		{"adr-no-such-point", "no open point 0", draft, Settlement{Point: 0, Answer: "An answer."}},
		{"adr-not-proposed", "not proposed", strings.Replace(draft, "status: proposed", "status: accepted", 1), Settlement{Point: 1, Answer: "An answer."}},
		{"adr-no-open-points", "no open points left", none, Settlement{Point: 1, Answer: "An answer."}},
		{"adr-unreadable", "cannot be read", "# no header\n", Settlement{Point: 1, Answer: "An answer."}},
		{"adr-answer-missing", "--answer", draft, Settlement{Point: 1}},
		{"adr-decision-short", "--decision", draft, Settlement{Point: 1, Answer: "An answer.", Decision: "Short"}},
	}
	for _, c := range cases {
		_, _, err := Settle(c.text, c.s)
		if r, ok := refusal.As(err); !ok || r.Code != c.code || !strings.Contains(r.Message, c.want) {
			t.Errorf("%s: %v", c.want, err)
		}
	}
}

func TestAcceptWaitsForTheLastPointAndNeverTakesAnEmptyDecision(t *testing.T) {
	t.Parallel()
	_, err := AcceptText(draft, "Ana")
	if r, ok := refusal.As(err); !ok || !strings.Contains(r.Message, "still lists 2 open point(s)") {
		t.Fatal(err)
	}
	text := settle(t, draft, Settlement{Point: 1, Answer: "3.12 only."})
	text = settle(t, text, Settlement{Point: 1, Answer: "Left for later.", NotDecided: true})
	accepted, err := AcceptText(text, "Ana")
	if err != nil || !Parse(accepted, "docs/adr/0001-x.md").Binding || !strings.Contains(accepted, "status: accepted\ndecision-makers: Ana\n") {
		t.Fatal(err, accepted)
	}
	empty := strings.Replace(text, "The code is Python and uses only the standard library.\n", "", 1)
	if _, err := AcceptText(empty, "Ana"); !refusal.Is(err, "adr-decision-empty") {
		t.Fatal(err)
	}
	if _, err := AcceptText(Render(Draft{Title: "Keep data", Date: day}), "Ana"); !refusal.Is(err, "adr-template-comment") {
		t.Fatal(err)
	}
}

// tests/test_diagrams.py::RulesTest

const flow = "flowchart LR\n  Web[Web app] --> API[Invitations API]\n  API --> Store[(Invitations store)]"

func TestASmallDiagramOfAnAllowedKindIsInOrder(t *testing.T) {
	t.Parallel()
	for _, kind := range DiagramKinds {
		if got := DiagramProblems("# Plan\n\n```mermaid\n"+kind+"\n  A --> B\n```\n", ""); len(got) != 0 {
			t.Errorf("%s: %v", kind, got)
		}
	}
	if got := DiagramProblems("# No picture here\n\n```python\nprint('```mermaid')\n```\n", ""); len(got) != 0 {
		t.Error("another language's block is not a diagram", got)
	}
	if got := DiagramProblems("~~~mermaid\n%% a comment first\nsequenceDiagram\n  A->>B: ask\n~~~\n", ""); len(got) != 0 {
		t.Error(got)
	}
	if got := DiagramProblems("```mermaid\nclassDiagram\n  class Store {\n    <<interface>>\n  }\n  A[one<br/>two]\n```\n", ""); len(got) != 0 {
		t.Error("a line break and a stereotype are not refused", got)
	}
}

func TestWhatIsRefusedAndInWhichWords(t *testing.T) {
	t.Parallel()
	var forty strings.Builder
	for n := range 40 {
		forty.WriteString("  A" + string(rune('a'+n%26)) + " --> B\n")
	}
	block := "```mermaid\n" + flow + "\n```\n"
	cases := map[string]string{
		"line 3: the mermaid block is never closed":           "# Plan\n\n```mermaid\nflowchart TD\n  A --> B\n",
		"opens with 'gantt', which is not a kind MACH allows": "```mermaid\ngantt\n  title Schedule\n```\n",
		"is empty": "```mermaid\n\n```\n",
		"has 41 lines, and at most 40 are allowed":              "```mermaid\nflowchart TD\n" + forty.String() + "```\n",
		"has a line over 200 characters":                        "```mermaid\nflowchart TD\n  A[" + strings.Repeat("x", 200) + "]\n```\n",
		"carries a click action":                                "```mermaid\nflowchart TD\n  A --> B\n  click A callback\n```\n",
		"carries a link":                                        "```mermaid\nflowchart TD\n  A[see https://example.com] --> B\n```\n",
		"carries a renderer directive":                          "```mermaid\n%%{init: {'securityLevel': 'loose'}}%%\nflowchart TD\n  A --> B\n```\n",
		"carries HTML other than a line break":                  "```mermaid\nflowchart TD\n  A[<img src=x>] --> B\n```\n",
		"3 diagrams, and at most 2 are allowed in one document": block + block + block,
	}
	for want, text := range cases {
		found := DiagramProblems(text, "plan.md")
		if !hasProblem(found, want) {
			t.Errorf("%s: %v", want, found)
		}
		for _, item := range found {
			if !strings.HasPrefix(item, "plan.md: ") {
				t.Errorf("not prefixed: %s", item)
			}
		}
	}
	if d, _ := Diagrams("x\n" + block); len(d) != 1 || d[0].Line != 2 || len(d[0].Body) != 3 {
		t.Fatal(d)
	}
}
