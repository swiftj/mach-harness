package projects

import (
	"errors"
	"strings"
	"testing"

	"mach/internal/studio/projects/archive"
)

func TestEachStrip(t *testing.T) {
	t.Parallel()
	idea := obj{"idea_id": "IDEA-001", "issue": 7.0, "source": obj{"kind": "request", "number": 42.0}, "verdict": obj{"decision": "go", "by": "ada-pm"},
		"lookback": obj{"outcomes": obj{"O-1": obj{"by": "ada-pm", "comment": obj{"issue": 7.0}, "note": "fine"}}}}
	got := stripIdea(idea)
	if _, has := got["issue"]; has || child(got, "verdict")["by"] != nil || str(child(got, "source"), "kind") != "moved" {
		t.Fatalf("idea: %v", got)
	}
	entry := child(child(child(got, "lookback"), "outcomes"), "O-1")
	if _, has := entry["comment"]; has || entry["by"] != nil || str(entry, "note") != "fine" {
		t.Fatalf("look-back: %v", entry)
	}
	if str(child(idea, "verdict"), "by") != "ada-pm" {
		t.Fatal("the record given was changed")
	}
	lookups := stripLookups(obj{"shipped_commit": "abc123", "similar": []any{obj{"idea": "IDEA-002"}, obj{"request": 4.0}}})
	if _, has := lookups["shipped_commit"]; has || len(list(lookups, "similar")) != 1 {
		t.Fatalf("lookups: %v", lookups)
	}
	if s := stripped("slice", obj{"origin": obj{}, "tracking": obj{}, "title": "x"}); len(s) != 1 {
		t.Fatalf("slice: %v", s)
	}
	if s := stripped("epic", obj{"tracking": obj{}, "title": "x"}); len(s) != 1 {
		t.Fatalf("epic: %v", s)
	}
	if s := stripped("design_map", obj{"published": obj{}, "revision": 1.0}); len(s) != 1 {
		t.Fatalf("design map: %v", s)
	}
}

func TestTheFirstThingThatDoesNotFitInPlainWords(t *testing.T) {
	t.Parallel()
	s := &Studio{}
	got := s.misfit("product/slices/SLICE-004.json: unknown dependency 'SLICE-009'", map[string]int{"SLICE-004": 41})
	want := "What GitHub holds and what is in this workspace do not fit together, so nothing was exported: SLICE-004 depends on SLICE-009, which is " +
		"neither in this workspace nor on GitHub. SLICE-004 came from GitHub (#41): the product manager who marked it ready can put it right in " +
		"Product Studio and mark it ready again, then export again, or export only what is here (project export --only-mine)."
	if got != want {
		t.Fatalf("%q", got)
	}
	got = s.misfit("product/slices/SLICE-002.json: epic_id is unknown", nil)
	if !strings.Contains(got, "SLICE-002 belongs to an epic that is neither in this workspace nor on GitHub. SLICE-002 is in this workspace") {
		t.Fatalf("%q", got)
	}
}

// An empty workspace on a repository whose project is on GitHub: the project comes from its issue, nothing here changes.
func TestAnEmptyWorkspaceExportsTheProjectFromGitHub(t *testing.T) {
	t.Parallel()
	p, s := setup(t)
	s.read = GitHubRead{Checked: true, Connected: true, Repository: "acme/lending",
		Projects:   []ProjectIssue{{Number: 1, State: "open", ID: "lending", Text: &ProjectText{Name: "Lending", Vision: "Borrow.", Outcomes: []string{"Books"}}}},
		Incomplete: []string{"mach:slice"}}
	var done Exported
	p.Mach("studio", "project", "export").OK().Into(&done)
	if strings.Join(done.FromGitHub.IDs, ",") != "project" || p.Exists(".factory/studio/draft/product/project.json") {
		t.Fatalf("from GitHub: %+v", done.FromGitHub)
	}
	if len(done.NotIncluded) != 1 || done.NotIncluded[0].What != "listing" || !strings.Contains(done.NotIncluded[0].Reason, "more slice issues") {
		t.Fatalf("listing: %+v", done.NotIncluded)
	}
	_, got, _, _ := archive.Default().Read(done.File)
	project, _ := decode(got["workspace/product/project.json"])
	if str(project, "name") != "Lending" || str(project, "status") != "draft" {
		t.Fatalf("project: %v", project)
	}
	// The project's record from its issue naming an account refuses, and says where to change it.
	s.read.Projects[0].Text.Vision = "Borrow, as @ada-pm said."
	p.Write(".factory/studio/issues.json", `{"approved_by": "ada-pm"}`)
	message, _ := p.Mach("studio", "project", "export").Refused(Refused)
	if !strings.HasPrefix(message, "The project's record on GitHub (the project's issue, #1) names the GitHub account ada-pm, and the archive must not") {
		t.Fatalf("%q", message)
	}
}

// The Not assessed rows an import wrote travel with the next export, vouched for in facts.json.
func TestNotAssessedRowsTravel(t *testing.T) {
	t.Parallel()
	p, _ := setup(t)
	d := draft{p}
	d.project("workbench", "Workbench")
	d.epic("workbench", "EPIC-001", "Rooms")
	d.slice("workbench", "SLICE-001", "EPIC-001", "Add a room", "interviewing")
	p.Mach("studio", "project", "import", copyArchive(t, p)).OK()
	var done Exported
	p.Mach("studio", "project", "export").OK().Into(&done)
	_, got, _, _ := archive.Default().Read(done.File)
	facts, _ := decode(got[archive.FactsName])
	rows := list(facts, "not_assessed")
	if len(rows) != 1 || str(rows[0].(map[string]any), "slice") != "SLICE-001" || str(rows[0].(map[string]any), "how") != "principle_came" {
		t.Fatalf("not assessed: %v", rows)
	}
}

// A slice number given out, then taken where the engineers number their own slices before the import finished:
// that slice takes the next free number, the import's own files under the old number move with it, and the record
// says so.
func TestANumberTakenMeanwhileIsGivenAnother(t *testing.T) {
	t.Parallel()
	p, s := setup(t)
	path := copyArchive(t, p)
	s.orderErr = errors.New("boom")
	p.Mach("studio", "project", "import", path)
	p.Write("specs/slices/SLICE-002-engineers-own.md", "# SLICE-002: The engineers' own\n")
	s.orderErr = nil
	var done Imported
	p.Mach("studio", "project", "import", path).OK().Into(&done)
	if len(done.RenumberedOnResume) != 1 || done.RenumberedOnResume[0].ID != "SLICE-002" || done.RenumberedOnResume[0].Now != "SLICE-004" {
		t.Fatalf("renumbered: %+v", done.RenumberedOnResume)
	}
	if p.Exists(".factory/studio/draft/product/slices/SLICE-002.json") || !p.Exists(".factory/studio/draft/product/slices/SLICE-004.json") ||
		!p.Exists(".factory/studio/draft/specs/slices/SLICE-004-invite-teammate.md") {
		t.Fatal("the files did not move with the number")
	}
	r := readRecord(t, p)
	if r.Map["SLICE-002"] != "SLICE-004" || !r.WasReady["SLICE-004"] || len(r.RenumberedOnResume) != 1 {
		t.Fatalf("record: %+v", r.Map)
	}
}
