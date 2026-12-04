package projects

import (
	"archive/zip"
	"bytes"
	"encoding/json/v2"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/studio/projects/archive"
	"mach/internal/testkit"
)

// The archive MACH 0.38.1 exported (testdata/lending-0381.zip: the project 'lending', epics EPIC-001 Loans and
// EPIC-002 Renewals, SLICE-001 and SLICE-002 ready to build with specs and whys, SLICE-003 a draft with a resume note,
// principle PP-01 published), and what 0.38.1's own import wrote for it (testdata/import-record-*.json).
const archive0381 = "testdata/lending-0381.zip"

func setup(t *testing.T) (*testkit.Project, *standIn) {
	t.Helper()
	p := testkit.New(t)
	s := newStandIn(t, p.Dir)
	p.Root = &cli.Command{Name: "mach", Sub: []*cli.Command{{Name: "studio", Sub: Commands(s.needs())}}}
	return p, s
}

func copyArchive(t *testing.T, p *testkit.Project) string {
	t.Helper()
	data, err := os.ReadFile(archive0381)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(filepath.Dir(p.Dir), "files", "lending-0381.zip")
	if err := writeWhole(target, data); err != nil {
		t.Fatal(err)
	}
	return target
}

func record0381(t *testing.T, name string) *ImportRecord {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	var r ImportRecord
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	return &r
}

func readRecord(t *testing.T, p *testkit.Project) *ImportRecord {
	t.Helper()
	records := readRecords(p.Dir)
	if len(records) != 1 {
		t.Fatalf("%d import records", len(records))
	}
	return records[0]
}

func sortedKeys(m map[string]string) []string { return keys(m) }

// Brought into an empty repository, the archive becomes the project with its own IDs; every slice a draft; the
// files placed, the record kept and every field of it the same as 0.38.1 wrote for the same archive.
func TestAn0381ArchiveImportsIntoANewProjectAs0381Did(t *testing.T) {
	t.Parallel()
	p, _ := setup(t)
	path := copyArchive(t, p)
	var done Imported
	p.Mach("studio", "project", "import", path, "--app").OK().Into(&done) // 0.38.1's answer was captured with --app
	want := record0381(t, "import-record-new.json")
	got := readRecord(t, p)
	if got.Mode != "new" || got.IntoProject != "lending" || !equalMaps(got.Map, want.Map) {
		t.Fatalf("map %v, want %v", got.Map, want.Map)
	}
	if strings.Join(sortedKeys(got.Targets), ",") != strings.Join(sortedKeys(want.Targets), ",") {
		t.Fatalf("targets %v\nwant %v", sortedKeys(got.Targets), sortedKeys(want.Targets))
	}
	if strings.Join(sortedKeys(got.Placed), ",") != strings.Join(sortedKeys(want.Placed), ",") {
		t.Fatalf("placed %v\nwant %v", sortedKeys(got.Placed), sortedKeys(want.Placed))
	}
	// The merged principle is logged under the same digest 0.38.1 logged it, so either can finish the other's import.
	if got.Placed["product/principles.json#PP-01"] != want.Placed["product/principles.json#PP-01"] {
		t.Fatalf("PP-01 placed as %s, 0.38.1 %s", got.Placed["product/principles.json#PP-01"], want.Placed["product/principles.json#PP-01"])
	}
	if !equalJSON(got.Order, want.Order) || !equalJSON(got.Notes, want.Notes) || !equalJSON(got.WasReady, want.WasReady) ||
		!equalJSON(got.Merges, want.Merges) || got.FinishedAt == nil {
		t.Fatalf("record: order %v notes %v was_ready %v merges %+v", got.Order, got.Notes, got.WasReady, got.Merges)
	}
	for _, id := range []string{"SLICE-001", "SLICE-002", "SLICE-003"} {
		o, ok := readObj(p.Path(".factory/studio/draft/product/slices/" + id + ".json"))
		if !ok || str(o, "status") != "draft" || o["spec_sha256"] != nil {
			t.Fatalf("%s: %v", id, o)
		}
	}
	session, _ := readObj(p.Path(".factory/studio/session.json"))
	if str(child(child(session, "notes"), "SLICE-003"), "note") != "Stopped at the second question." {
		t.Fatalf("resume note: %v", session)
	}
	ledger, _ := readObj(p.Path(".factory/studio/issues.json"))
	if strings.Join(strs(child(child(ledger, "order"), "EPIC-001")["slices"]), ",") != "SLICE-001,SLICE-002" {
		t.Fatalf("order: %v", ledger)
	}
	answer := map[string]any{}
	data, _ := os.ReadFile("testdata/import-new-answer.json")
	json.Unmarshal(data, &answer)
	if done.Note != answer["note"] {
		t.Fatalf("note %q\n0.38.1 %q", done.Note, answer["note"])
	}
	if strings.Join(done.After, "|") != strings.Join(strs(answer["after"]), "|") {
		t.Fatalf("after %q\n0.38.1 %q", done.After, answer["after"])
	}
	if done.ReadyInSource.Count != 2 || done.Placed["slices"] != 3 || done.Placed["principles"] != 1 {
		t.Fatalf("answer: %+v placed %v", done.ReadyInSource, done.Placed)
	}
	// Staging and the log are gone; the record stays.
	if p.Exists(".factory/studio/imports/"+got.ArchiveSHA256[:16]) || p.Exists(".factory/studio/imports/"+got.ArchiveSHA256[:16]+".placed") {
		t.Fatal("staging or the log is left")
	}
	// Brought in again: already, and nothing changes.
	var again Already
	p.Mach("studio", "project", "import", path).OK().Into(&again)
	if !again.Already || !strings.HasPrefix(again.Note, "Already brought in on ") {
		t.Fatalf("again: %+v", again)
	}
}

// tamper rewrites one member of an archive in place, keeping its manifest as it was.
func tamper(t *testing.T, path, member string, change func([]byte) []byte) {
	t.Helper()
	r, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, f := range r.File {
		if f.Name != member {
			if err := w.Copy(f); err != nil {
				t.Fatal(err)
			}
			continue
		}
		rc, _ := f.Open()
		data, _ := io.ReadAll(rc)
		rc.Close()
		out, _ := w.Create(f.Name)
		out.Write(change(data))
	}
	w.Close()
	r.Close()
	os.WriteFile(path, buf.Bytes(), 0o644)
}

func equalJSON(a, b any) bool { return string(canonical(a)) == string(canonical(b)) }

// Joining a project that has its own epic and draft slice: every incoming ID takes the next free number, as 0.38.1
// numbered the same archive, and this project's own draft gets the Not assessed row for the principle that came.
func TestAn0381ArchiveJoinsAProjectAs0381Did(t *testing.T) {
	t.Parallel()
	p, _ := setup(t)
	d := draft{p}
	d.project("workbench", "Workbench")
	d.epic("workbench", "EPIC-001", "Rooms")
	d.slice("workbench", "SLICE-001", "EPIC-001", "Add a room", "interviewing")
	path := copyArchive(t, p)

	var plan Plan
	p.Mach("studio", "project", "import", path, "--plan").OK().Into(&plan)
	if plan.Mode != "join" || p.Exists(".factory/studio/draft/product/epics/EPIC-002.json") {
		t.Fatalf("the plan wrote or did not join: %+v", plan.Mode)
	}
	var done Imported
	p.Mach("studio", "project", "import", path).OK().Into(&done)
	want := record0381(t, "import-record-join.json")
	got := readRecord(t, p)
	if !equalMaps(got.Map, want.Map) {
		t.Fatalf("map %v, want %v", got.Map, want.Map)
	}
	if strings.Join(sortedKeys(got.Targets), ",") != strings.Join(sortedKeys(want.Targets), ",") {
		t.Fatalf("targets %v\nwant %v", sortedKeys(got.Targets), sortedKeys(want.Targets))
	}
	if len(got.NotAssessed) != 1 || got.NotAssessed[0].Slice != "SLICE-001" || got.NotAssessed[0].Principle != "PP-01" ||
		got.NotAssessed[0].How != "principle_came" || got.NotAssessed[0].Project != "Lending" {
		t.Fatalf("not assessed: %+v", got.NotAssessed)
	}
	spec := p.Read(".factory/studio/draft/specs/slices/SLICE-001-invite-teammate.md")
	if !strings.Contains(spec, `- **PP-01** (revision 1): "A published version MUST NOT be changed in place." **Not assessed:** PP-01 came with the project Lending`) {
		t.Fatalf("the row was not written:\n%s", spec)
	}
	for _, rel := range []string{"product/epics/EPIC-002.json", "product/slices/SLICE-004.json", "specs/slices/SLICE-003-invite-teammate.md"} {
		if !p.Exists(".factory/studio/draft/" + rel) {
			t.Fatalf("%s was not placed", rel)
		}
	}
	slice3, _ := readObj(p.Path(".factory/studio/draft/product/slices/SLICE-003.json"))
	if str(slice3, "project_id") != "workbench" || strings.Join(strs(slice3["dependencies"]), ",") != "SLICE-002" || str(slice3, "epic_id") != "EPIC-002" {
		t.Fatalf("SLICE-003 (was SLICE-002): %v", slice3)
	}
	answer := map[string]any{}
	data, _ := os.ReadFile("testdata/import-join-answer.json")
	json.Unmarshal(data, &answer)
	if strings.Join(done.After, "|") != strings.Join(strs(answer["after"]), "|") {
		t.Fatalf("after %q\n0.38.1 %q", done.After, answer["after"])
	}
	// What an ID was or became.
	var found Lookup
	p.Mach("studio", "project", "imports", "SLICE-001").OK().Into(&found)
	if found.Note != "SLICE-001 of 'Lending' is SLICE-002 here (brought in on "+first10(*got.FinishedAt)+")." {
		t.Fatalf("lookup: %q", found.Note)
	}
	// The row this import wrote is vouched for; one copied onto another slice is not.
	ok := NotAssessedProblems(p.Dir, "SLICE-001", []RowToCheck{{"PP-01", "principle_came", "Lending", got.Day}})
	copied := NotAssessedProblems(p.Dir, "SLICE-004", []RowToCheck{{"PP-01", "principle_came", "Lending", got.Day}})
	if len(ok) != 0 || len(copied) != 1 {
		t.Fatalf("vouched: %v, copied: %v", ok, copied)
	}
}

// 0.38.1's own records are read here: what an ID became, the rows vouched for, nothing reserved by a finished import.
func TestRecords0381WroteAreRead(t *testing.T) {
	t.Parallel()
	p, _ := setup(t)
	data, _ := os.ReadFile("testdata/import-record-join.json")
	p.Write(".factory/studio/imports/f3f2feb0dbd8f344.json", string(data))
	var found Lookup
	p.Mach("studio", "project", "imports", "EPIC-001").OK().Into(&found)
	if len(found.Found) != 1 || found.Found[0].To != "EPIC-002" {
		t.Fatalf("lookup: %+v", found)
	}
	var list ImportList
	p.Mach("studio", "project", "imports").OK().Into(&list)
	if len(list.Imports) != 1 || list.Imports[0].Counts["SLICE"] != 3 || *list.Imports[0].Mode != "join" {
		t.Fatalf("list: %+v", list)
	}
	if ReservedNumbers(p.Dir, "SLICE") != nil || UnfinishedImport(p.Dir) != nil {
		t.Fatal("a finished import holds numbers")
	}
	if rows := VouchedRows(p.Dir); len(rows) != 1 || rows[0].Slice != "SLICE-001" {
		t.Fatalf("vouched: %+v", rows)
	}
	// Read and written back, nothing of it is lost.
	r := readRecords(p.Dir)[0]
	back, err := canonicalRecord(r)
	if err != nil {
		t.Fatal(err)
	}
	if !equalJSONBytes(t, back, data) {
		t.Fatalf("written back differently:\n%s", back)
	}
}

func equalJSONBytes(t *testing.T, a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		t.Fatal("not JSON")
	}
	return equalJSON(x, y)
}

// An import that stops part way (here: writing the order of each epic fails) is unfinished: it holds its numbers,
// export and another import are refused, and running it again finishes without placing anything twice. Set aside
// instead, its numbers are free and what it placed stays.
func TestAnImportThatStopsIsFinishedOrSetAside(t *testing.T) {
	t.Parallel()
	p, s := setup(t)
	path := copyArchive(t, p)
	s.orderErr = &os.PathError{Op: "write", Path: "issues.json", Err: errors.New("No space left on device")}
	message, _ := p.Mach("studio", "project", "import", path).Refused(Refused)
	if !strings.HasPrefix(message, "Bringing in stopped part way: no space left on device.") {
		t.Fatalf("stopped with %q", message)
	}
	if u := UnfinishedImport(p.Dir); u == nil || u.File != "lending-0381.zip" {
		t.Fatalf("unfinished: %+v", u)
	}
	if got := ReservedNumbers(p.Dir, "SLICE"); len(got) != 3 {
		t.Fatalf("reserved: %v", got)
	}
	message, _ = p.Mach("studio", "project", "export").Refused(Refused)
	if !strings.Contains(message, "Bringing in another project stopped part way here.") {
		t.Fatalf("export: %q", message)
	}
	s.orderErr = nil
	var done Imported
	p.Mach("studio", "project", "import", path).OK().Into(&done)
	if !done.Resumed || done.Placed["slices"] != 0 || done.AlreadyThere == 0 {
		t.Fatalf("resumed: %+v placed %v there %d", done.Resumed, done.Placed, done.AlreadyThere)
	}
	if UnfinishedImport(p.Dir) != nil || ReservedNumbers(p.Dir, "SLICE") != nil {
		t.Fatal("still unfinished")
	}

	// Another project, stopped again, and set aside.
	q, s2 := setup(t)
	other := copyArchive(t, q)
	s2.orderErr = errors.New("boom")
	q.Mach("studio", "project", "import", other)
	var aside SetAside
	q.Mach("studio", "project", "import", "--abandon").OK().Into(&aside)
	if !aside.SetAside || len(aside.BroughtIn) == 0 || len(aside.NumbersReleased["SLICE"]) != 3 {
		t.Fatalf("set aside: %+v", aside)
	}
	if UnfinishedImport(q.Dir) != nil || ReservedNumbers(q.Dir, "SLICE") != nil || !q.Exists(".factory/studio/draft/product/slices/SLICE-001.json") {
		t.Fatal("set aside wrongly")
	}
	var list ImportList
	q.Mach("studio", "project", "imports").OK().Into(&list)
	if len(list.Imports) != 1 || list.Imports[0].SetAsideAt == nil {
		t.Fatalf("list: %+v", list)
	}
	q.Mach("studio", "project", "import", "--abandon").Refused(Refused)
}

// A changed archive is refused with its sentence, and the destination is left exactly as it was.
func TestATamperedArchiveChangesNothing(t *testing.T) {
	t.Parallel()
	p, _ := setup(t)
	path := copyArchive(t, p)
	tamper(t, path, "workspace/specs/slices/SLICE-001-invite-teammate.md", func(text []byte) []byte { return append(text, '!') })
	message, _ := p.Mach("studio", "project", "import", path).Refused(Refused)
	if message != "lending-0381.zip has been changed since it was exported: workspace/specs/slices/SLICE-001-invite-teammate.md does not "+
		"match the archive's own list. Nothing was changed." {
		t.Fatalf("refused with %q", message)
	}
	noLeftovers(t, p.Path(".factory"))
	missing := filepath.Join(p.Dir, "nothing.zip")
	message, _ = p.Mach("studio", "project", "import", missing).Refused(Refused)
	if message != "There is no file at "+archive.Shown(missing)+". Nothing was changed." {
		t.Fatalf("missing: %q", message)
	}
}

// The same project twice, a project on GitHub that is not here yet, a supervised execution: each refused, nothing changed.
func TestImportRefusals(t *testing.T) {
	t.Parallel()
	p, s := setup(t)
	d := draft{p}
	d.project("lending", "Lending")
	path := copyArchive(t, p)
	message, _ := p.Mach("studio", "project", "import", path).Refused(Refused)
	if !strings.HasPrefix(message, "The archive is of the project 'lending', which is already here.") {
		t.Fatalf("same project: %q", message)
	}

	q, s2 := setup(t)
	s2.projects = GitHubProjects{Reachable: true, Projects: []int{12}}
	message, _ = q.Mach("studio", "project", "import", copyArchive(t, q)).Refused(Refused)
	if !strings.HasPrefix(message, "This repository already has a project on GitHub (#12)") {
		t.Fatalf("on GitHub: %q", message)
	}
	s2.projects = GitHubProjects{Reachable: true, Projects: []int{12, 19}}
	message, _ = q.Mach("studio", "project", "import", copyArchive(t, q)).Refused(Refused)
	if !strings.Contains(message, "(#12, #19)") {
		t.Fatalf("several: %q", message)
	}

	r, _ := setup(t)
	r.Env = map[string]string{"MACH_EXECUTION_ID": "run-1"}
	r.Mach("studio", "project", "import", copyArchive(t, r)).Refused(Unattended)
	r.Mach("studio", "project", "export").Refused(Unattended)
	_ = s
}

// Marking ready in one step what was ready in the old repository: dependencies first, stopping at the first that is
// refused and saying what is left; asked again, it carries on.
func TestReadyInOneStep(t *testing.T) {
	t.Parallel()
	p, s := setup(t)
	path := copyArchive(t, p)
	s.refuse["SLICE-002"] = "SLICE-002 has open questions."
	var done Imported
	p.Mach("studio", "project", "import", path, "--ready").OK().Into(&done)
	if done.Ready == nil || done.Ready.Complete || *done.Ready.StoppedAt.Slice != "SLICE-002" || strings.Join(done.Ready.Left, ",") != "SLICE-002" {
		t.Fatalf("ready: %+v", done.Ready)
	}
	if strings.Join(s.marked, ",") != "SLICE-001" || !strings.Contains(done.Note, "Stopped at SLICE-002: SLICE-002 has open questions.") {
		t.Fatalf("marked %v; note %q", s.marked, done.Note)
	}
	delete(s.refuse, "SLICE-002")
	var ready ReadyAll
	p.Mach("studio", "project", "imports", "ready").OK().Into(&ready)
	if !ready.Complete || strings.Join(ready.AlreadyReady, ",") != "SLICE-001" || len(ready.MarkedReady) != 1 || strings.Join(ready.NotReadyInSource, ",") != "SLICE-003" {
		t.Fatalf("again: %+v", ready)
	}
}

// Another person's work is renumbered here: the records of projects brought in follow the new number, and the
// lookup answers through the chain.
func TestRenamedHere(t *testing.T) {
	t.Parallel()
	p, _ := setup(t)
	p.Mach("studio", "project", "import", copyArchive(t, p)).OK()
	changed, err := RenamedHere(p.Dir, "SLICE-002", "SLICE-007", "2026-12-05T10:00:00Z")
	if err != nil || len(changed) != 1 {
		t.Fatalf("changed %v: %v", changed, err)
	}
	r := readRecord(t, p)
	if r.Map["SLICE-002"] != "SLICE-007" || !r.WasReady["SLICE-007"] || r.Facts.Slices["SLICE-007"].Was == nil {
		t.Fatalf("record: %+v", r)
	}
	var found Lookup
	p.Mach("studio", "project", "imports", "SLICE-002").OK().Into(&found)
	if !strings.Contains(found.Note, "SLICE-002 here was given a new number, SLICE-007") {
		t.Fatalf("lookup: %q", found.Note)
	}
}

func TestPrincipleRows(t *testing.T) {
	t.Parallel()
	row := notAssessedRow(principleItem{ID: "PP-02", Revision: 3, Statement: "It MUST hold."}, principleCameReason("PP-02", "Lending", "2026-12-04"))
	for name, c := range map[string]struct{ text, want string }{
		"none replaced": {"# SLICE-001: X\n\n## Principles\n\n- None.\n\n## Policies\n", "# SLICE-001: X\n\n## Principles\n\n" + row + "\n\n## Policies\n"},
		"after the last": {"# SLICE-001: X\n\n## Principles\n\n- **PP-01** (revision 1): \"A\" **Applies:** yes\n\n## Policies\n",
			"# SLICE-001: X\n\n## Principles\n\n- **PP-01** (revision 1): \"A\" **Applies:** yes\n" + row + "\n\n## Policies\n"},
		"a new section": {"# SLICE-001: X\n\n## Summary\n\nS\n\n## Assumptions\n\n- None.\n", "# SLICE-001: X\n\n## Summary\n\nS\n\n## Principles\n\n" + row + "\n\n## Assumptions\n\n- None.\n"},
		"at the end":    {"# SLICE-001: X\n\n## Summary\n\nS\n", "# SLICE-001: X\n\n## Summary\n\nS\n\n## Principles\n\n" + row + "\n"},
	} {
		if got := withRows(c.text, []string{row}); got != c.want {
			t.Errorf("%s:\n%q\nwant\n%q", name, got, c.want)
		}
	}
	rows := principleRows("## Principles\n\n- **PP-01** (revision 2): \"A\" **Exception:** b\n" + row + "\n")
	if rows["PP-01"].answer != "Exception" || rows["PP-02"].answer != "Not assessed" || rows["PP-02"].revision != "3" {
		t.Fatalf("rows: %+v", rows)
	}
	keysSorted := keys(rows)
	sort.Strings(keysSorted)
	if strings.Join(keysSorted, ",") != "PP-01,PP-02" {
		t.Fatal(keysSorted)
	}
}
