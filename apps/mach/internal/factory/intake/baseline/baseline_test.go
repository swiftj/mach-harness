package baseline

import (
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/testkit"
)

func project(t *testing.T) *testkit.Project {
	p := testkit.New(t)
	p.Root = &cli.Command{Name: "mach", Sub: Commands(nil)}
	p.Write("package.json", `{"dependencies": {"react": "^18.2.0", "pg": "8.11"}, "devDependencies": {"jest": "29"}, "scripts": {"test": "jest", "lint": "eslint ."}}`)
	p.Write("pyproject.toml", "[project]\nname = \"x\"\nrequires-python = \">=3.11\"\ndependencies = [\n  \"fastapi>=0.110\",\n  \"sqlalchemy\",\n]\n\n[project.scripts]\nx = \"x:main\"\n\n[tool.ruff]\nline-length = 100\n")
	p.Write("migrations/0001_init.sql", "create table t (id int);")
	p.Write("src/app_test.go", "package src")
	p.Write("Dockerfile", "FROM python:3.12\n")
	p.Commit("A project")
	return p
}

func TestTheBaselineGathersEvidenceOnceAndRecordsIt(t *testing.T) {
	t.Parallel()
	p := project(t)
	var a Answer
	p.Mach("adr", "baseline", "--no-documents").OK().Into(&a)
	if !a.RecordWritten || len(a.ToDraft) != 6 || !p.Exists(RecordPath) {
		t.Fatalf("%+v", a)
	}
	found := map[string]string{}
	for _, d := range a.ToDraft {
		var parts []string
		for _, e := range d.Evidence {
			parts = append(parts, e.Found+" "+e.Excerpt)
		}
		found[d.Topic] = strings.Join(parts, "; ")
	}
	for topic, want := range map[string]string{"framework": "React", "storage": "PostgreSQL", "testing": "Jest", "deployment": "container image",
		"coding-standards": "ruff settings", "language": "lockfile"} {
		if topic == "language" {
			want = "manifest"
		}
		if !strings.Contains(found[topic], want) {
			t.Errorf("%s: no %q in %s", topic, want, found[topic])
		}
	}
	if !strings.Contains(found["framework"], "FastAPI") || !strings.Contains(found["framework"], "[project.scripts]") || !strings.Contains(found["storage"], "migration or schema folder (1 file)") {
		t.Errorf("pyproject.toml was not read: %s / %s", found["framework"], found["storage"])
	}
	var again Answer
	p.Mach("adr", "baseline").OK().Into(&again)
	if again.RecordWritten || !again.ToDraft[0].ReusedFromRecord {
		t.Fatalf("the record was not reused: %+v", again.ToDraft[0])
	}
	if !strings.HasPrefix(again.Next, "Draft each topic") {
		t.Fatalf("%s", again.Next)
	}
}

func TestANeedsFileEditedByHandIsUsedForNothing(t *testing.T) {
	t.Parallel()
	p := project(t)
	p.Write(NeedsFile, `{"schema_version": 1, "revision": 1, "sha256": "`+strings.Repeat("a", 64)+`", "needs": [{"need_id": "TN-01", "kind": "data", "statement": "Keep EU data in the EU.", "why": "law", "status": "active", "revision": 1}], "none": []}`)
	p.Commit("Needs")
	var a Answer
	p.Mach("adr", "baseline", "--no-documents").OK().Into(&a)
	if a.NeedsProblem == nil || !strings.Contains(*a.NeedsProblem, "changed after the product manager published it") || len(a.Needs) != 0 {
		t.Fatalf("%v %v", a.NeedsProblem, a.Needs)
	}
}

func TestTechnicalDocumentsAreNamedMappedAndCheckedWhole(t *testing.T) {
	t.Parallel()
	p := project(t)
	p.Write("docs/ARCHITECTURE.md", "# Architecture\n\nWe use PostgreSQL 16.\n\n## Deploy\n\nFly.io.\n")
	p.Commit("Docs")
	var a Answer
	p.Mach("adr", "baseline", "--from", "docs").OK().Into(&a)
	if a.Documents == nil || len(a.Documents.Named) != 1 || !strings.Contains(a.Next, "record one map") {
		t.Fatalf("%+v %s", a.Documents, a.Next)
	}
	bad := `{"topics": {"storage": {"state": "decided", "cites": [{"document": "DOC-01", "lines": ["90"]}], "summary": "PostgreSQL"}}}`
	p.Write("map.json", bad)
	msg, _ := p.Mach("adr", "baseline", "--map", "map.json").Refused("document-refused")
	if !strings.Contains(msg, "not in the map") || !strings.Contains(msg, "lines 90 do not exist") {
		t.Fatalf("%s", msg)
	}
	good := `{"topics": {"language": {"state": "silent"}, "framework": {"state": "silent"}, "testing": {"state": "silent"}, "coding-standards": {"state": "silent"},
		"storage": {"state": "decided", "cites": [{"document": "DOC-01", "lines": ["3"]}], "summary": "PostgreSQL 16"},
		"deployment": {"state": "partly", "cites": [{"document": "DOC-01", "lines": ["5-7"]}], "summary": "Fly.io", "missing": "regions"}},
		"other": [{"title": "One repository", "summary": "All code in one repository", "cites": [{"document": "DOC-01", "lines": ["1"]}], "applies_to": ["all"]}],
		"conflicts": [{"topic": "storage", "cites": [{"document": "DOC-01", "lines": ["3"]}], "against": "file:package.json", "note": "pg is 8.11."}]}`
	p.Write("map.json", good)
	var mapped Answer
	p.Mach("adr", "baseline", "--map", "map.json").OK().Into(&mapped)
	if !mapped.Documents.Fresh() && mapped.Documents.Map["fresh"] != true {
		t.Fatalf("%+v", mapped.Documents.Map)
	}
	var storage *ToDraft
	for _, d := range mapped.ToDraft {
		if d.Topic == "storage" {
			storage = d
		}
	}
	if storage == nil || storage.DocumentState == nil || *storage.DocumentState != "decided" || len(storage.OpenPointsFromDocument) != 1 ||
		!strings.Contains(storage.OpenPointsFromDocument[0], "disagree with package.json") {
		t.Fatalf("%+v", storage)
	}
	if len(mapped.Documents.Decisions) != 1 || mapped.Documents.Decisions[0]["state"] != "to-offer" {
		t.Fatalf("%+v", mapped.Documents.Decisions)
	}
	var declined Answer
	p.Mach("adr", "baseline", "--decline", "1").OK().Into(&declined)
	if declined.Documents.Decisions[0]["state"] != "declined" {
		t.Fatalf("%+v", declined.Documents.Decisions)
	}
	p.Write("docs/ARCHITECTURE.md", "# Architecture\n\nWe use MySQL.\n")
	var changed Answer
	p.Mach("adr", "baseline").OK().Into(&changed)
	if len(changed.Documents.Changed) != 1 || !strings.Contains(changed.Next, "documents.changed") {
		t.Fatalf("%+v", changed.Documents.Changed)
	}
}

func TestTheBaselineIsAnEngineersWork(t *testing.T) {
	t.Parallel()
	p := project(t)
	p.Env["MACH_EXECUTION_ID"] = "x0123456789ab"
	p.Mach("adr", "baseline").Refused("unattended")
}

func TestReadTOML(t *testing.T) {
	t.Parallel()
	got := readTOML("[tool.poetry.dependencies]\npython = \"^3.11\"\n\"django-x\" = { version = \"4.2\", extras = [\"a\"] }\n# c\n[dependency-groups]\ndev = [\n 'pytest', # t\n]\n")
	deps := tableOf(tableOf(tableOf(got["tool"])["poetry"])["dependencies"])
	if deps["python"] != "^3.11" || str(deps["django-x"]) != "4.2" {
		t.Fatalf("%v", deps)
	}
	if dev, _ := tableOf(got["dependency-groups"])["dev"].([]any); len(dev) != 1 || dev[0] != "pytest" {
		t.Fatalf("%v", got)
	}
}
